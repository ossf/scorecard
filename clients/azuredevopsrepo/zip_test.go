// Copyright 2024 OpenSSF Scorecard Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package azuredevopsrepo

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/microsoft/azure-devops-go-api/azuredevops/v7"
)

type listfileTest struct {
	predicate func(string) (bool, error)
	err       error
	outcome   []string
}

type getcontentTest struct {
	err      error
	filename string
	output   []byte
}

func isSortedString(x, y string) bool {
	return x < y
}

func setup(inputFile string) (zipHandler, error) {
	tempDir, err := os.MkdirTemp("", repoDir)
	if err != nil {
		return zipHandler{}, fmt.Errorf("test failed to create TempDir: %w", err)
	}
	tempFile, err := os.CreateTemp(tempDir, repoFilename)
	if err != nil {
		return zipHandler{}, fmt.Errorf("test failed to create TempFile: %w", err)
	}
	testFile, err := os.OpenFile(inputFile, os.O_RDONLY, 0o644)
	if err != nil {
		return zipHandler{}, fmt.Errorf("unable to open testfile: %w", err)
	}
	if _, err := io.Copy(tempFile, testFile); err != nil {
		return zipHandler{}, fmt.Errorf("unable to do io.Copy: %w", err)
	}
	zipHandler := zipHandler{
		tempDir:     tempDir,
		tempZipFile: tempFile.Name(),
		once:        new(sync.Once),
	}
	zipHandler.once.Do(func() {
		// We don't want to run the code in zipHandler.setup(), so if we execute zipHandler.once.Do() right
		// here, it won't get executed later when setup() is called.
	})
	return zipHandler, nil
}

func TestExtractZipTooLarge(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	zipFile, err := os.Create(filepath.Join(tempDir, "repo.zip"))
	if err != nil {
		t.Fatalf("os.Create: %v", err)
	}

	// A single entry one byte past the cap. Zeros deflate to a tiny archive, so
	// this stays small on disk while decompressing to more than maxSize.
	zw := zip.NewWriter(zipFile)
	w, err := zw.Create("bomb")
	if err != nil {
		t.Fatalf("zip.Create: %v", err)
	}
	if _, err := io.CopyN(w, zeroReader{}, maxSize+1); err != nil {
		t.Fatalf("write entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip.Close: %v", err)
	}
	if err := zipFile.Close(); err != nil {
		t.Fatalf("file.Close: %v", err)
	}

	handler := zipHandler{tempDir: tempDir, tempZipFile: zipFile.Name()}
	if err := handler.extractZip(); !errors.Is(err, errFileTooLarge) {
		t.Errorf("expected errFileTooLarge, got %v", err)
	}
}

// zeroReader is an infinite source of zero bytes, used to inflate a zip entry
// past the size cap without allocating the whole payload up front.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

//nolint:gocognit
func TestExtractZip(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		name            string
		inputFile       string
		listfileTests   []listfileTest
		getcontentTests []getcontentTest
	}{
		{
			name:      "Basic",
			inputFile: "testdata/basic.zip",
			listfileTests: []listfileTest{
				{
					// Returns all files in the zip.
					predicate: func(string) (bool, error) { return true, nil },
					outcome:   []string{"file0", "dir1/file1", "dir1/dir2/file2"},
				},
				{
					// Skips all files inside `dir1/dir2` directory.
					predicate: func(fn string) (bool, error) { return !strings.HasPrefix(fn, "dir1/dir2"), nil },
					outcome:   []string{"file0", "dir1/file1"},
				},
				{
					// Skips all files.
					predicate: func(fn string) (bool, error) { return false, nil },
					outcome:   []string{},
				},
			},
			getcontentTests: []getcontentTest{
				{
					filename: "file0",
					output:   []byte("content0\n"),
				},
				{
					filename: "dir1/file1",
					output:   []byte("content1\n"),
				},
				{
					filename: "dir1/dir2/file2",
					output:   []byte("content2\n"),
				},
				{
					filename: "does/not/exist",
					err:      os.ErrNotExist,
				},
			},
		},
	}

	for _, testcase := range testcases {
		t.Run(testcase.name, func(t *testing.T) {
			t.Parallel()

			// Setup
			handler, err := setup(testcase.inputFile)
			if err != nil {
				t.Fatalf("test setup failed: %v", err)
			}

			// Extract zip.
			if err := handler.extractZip(); err != nil {
				t.Fatalf("test failed: %v", err)
			}

			// Test ListFiles API.
			for _, listfiletest := range testcase.listfileTests {
				matchedFiles, err := handler.listFiles(listfiletest.predicate)
				if !errors.Is(err, listfiletest.err) {
					t.Errorf("test failed: expected - %v, got - %v", listfiletest.err, err)
					continue
				}
				if !cmp.Equal(listfiletest.outcome,
					matchedFiles,
					cmpopts.SortSlices(isSortedString)) {
					t.Errorf("test failed: expected - %q, got - %q", listfiletest.outcome, matchedFiles)
				}
			}

			// Test GetFileContent API.
			for _, getcontenttest := range testcase.getcontentTests {
				f, err := handler.getFile(getcontenttest.filename)
				if getcontenttest.err != nil && !errors.Is(err, getcontenttest.err) {
					t.Errorf("test failed: expected - %v, got - %v", getcontenttest.err, err)
				}
				if getcontenttest.err == nil {
					content, err := io.ReadAll(f)
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					if !cmp.Equal(getcontenttest.output, content) {
						t.Errorf("test failed: expected - %s, got - %s", string(getcontenttest.output), string(content))
					}
				}
			}

			// Test that files get deleted.
			if err := handler.cleanup(); err != nil {
				t.Errorf("test failed: %v", err)
			}
			if _, err := os.Stat(handler.tempDir); !os.IsNotExist(err) {
				t.Errorf("%v", err)
			}
			if len(handler.files) != 0 {
				t.Error("client.files not cleaned up!")
			}
		})
	}
}

// archiveServer serves archive for every request and returns a zipHandler
// initialized to download from it.
func archiveServer(t *testing.T, archive []byte) *zipHandler {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write(archive); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(ts.Close)
	return newTestZipHandler(t, ts.URL)
}

// newTestZipHandler returns a zipHandler built as newClient builds it, for
// the instance at baseURL.
func newTestZipHandler(t *testing.T, baseURL string) *zipHandler {
	t.Helper()
	orgURL := baseURL + "/org"
	z := newZipHandler(azuredevops.NewClient(azuredevops.NewPatConnection(orgURL, "token"), orgURL), baseURL)
	z.init(t.Context(), &Repo{organization: "org", project: "project", id: "id", commitSHA: testPinnedSHA})
	t.Cleanup(func() {
		if err := z.cleanup(); err != nil {
			t.Error(err)
		}
	})
	return z
}

func TestLocalPathHoldsOnlyListedFiles(t *testing.T) {
	t.Parallel()
	archive, err := os.ReadFile("testdata/basic.zip")
	if err != nil {
		t.Fatal(err)
	}
	z := archiveServer(t, archive)

	listed, err := z.listFiles(func(string) (bool, error) { return true, nil })
	if err != nil {
		t.Fatal(err)
	}
	path, err := z.getLocalPath()
	if err != nil {
		t.Fatal(err)
	}
	var onDisk []string
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(path, p)
		onDisk = append(onDisk, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(listed, onDisk, cmpopts.SortSlices(isSortedString)); diff != "" {
		t.Errorf("files in the local path differ from the listed files (-listed +on disk):\n%s", diff)
	}
}

// credentialRecorder records the Authorization header of each request a
// server receives.
type credentialRecorder struct {
	auth []string
	mu   sync.Mutex
}

func (c *credentialRecorder) record(r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.auth = append(c.auth, r.Header.Get("Authorization"))
}

func (c *credentialRecorder) received() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.auth...)
}

func TestCrossOriginArchiveRedirectDropsCredential(t *testing.T) {
	t.Parallel()
	archive, err := os.ReadFile("testdata/basic.zip")
	if err != nil {
		t.Fatal(err)
	}
	var atOrigin, atOther credentialRecorder
	// httptest servers differ by port, so the redirect leaves the origin.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atOther.record(r)
		if _, err := w.Write(archive); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(other.Close)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atOrigin.record(r)
		http.Redirect(w, r, other.URL+"/archive.zip", http.StatusFound)
	}))
	t.Cleanup(origin.Close)
	z := newTestZipHandler(t, origin.URL)

	files, err := z.listFiles(func(string) (bool, error) { return true, nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no files listed from the redirected archive")
	}
	if got := atOrigin.received(); len(got) != 1 || got[0] == "" {
		t.Fatalf("Authorization at the origin: got %q, want one credential", got)
	}
	if got := atOther.received(); len(got) != 1 || got[0] != "" {
		t.Errorf("Authorization at the redirect target: got %q, want one request without a credential", got)
	}
}

func TestArchiveNotFound(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		commitSHA string
		pinnedSHA string
		status    int
		wantErr   bool
	}{
		{name: "404, no commits", commitSHA: headCommit, status: http.StatusNotFound},
		{name: "400, no commits", commitSHA: headCommit, status: http.StatusBadRequest},
		{name: "404, HEAD pinned", commitSHA: headCommit, pinnedSHA: testPinnedSHA, status: http.StatusNotFound, wantErr: true},
		{name: "404, commit", commitSHA: testPinnedSHA, status: http.StatusNotFound, wantErr: true},
		{name: "500, no commits", commitSHA: headCommit, status: http.StatusInternalServerError, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, http.StatusText(tt.status), tt.status)
			}))
			t.Cleanup(ts.Close)
			z := newTestZipHandler(t, ts.URL)
			z.repourl.commitSHA, z.repourl.pinnedSHA = tt.commitSHA, tt.pinnedSHA

			files, err := z.listFiles(func(string) (bool, error) { return true, nil })
			if gotErr := err != nil; gotErr != tt.wantErr {
				t.Fatalf("listFiles() = %q, %v; want error: %t", files, err, tt.wantErr)
			}
			if len(files) != 0 {
				t.Errorf("listFiles() = %q, want no files", files)
			}
		})
	}
}
