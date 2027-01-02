// Copyright 2021 OpenSSF Scorecard Authors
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

package githubrepo

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/go-github/v82/github"

	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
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

func setup(inputFile string) (tarballHandler, error) {
	tempDir, err := os.MkdirTemp("", repoDir)
	if err != nil {
		return tarballHandler{}, fmt.Errorf("test failed to create TempDir: %w", err)
	}
	tempFile, err := os.CreateTemp(tempDir, repoFilename)
	if err != nil {
		return tarballHandler{}, fmt.Errorf("test failed to create TempFile: %w", err)
	}
	testFile, err := os.OpenFile(inputFile, os.O_RDONLY, 0o644)
	if err != nil {
		return tarballHandler{}, fmt.Errorf("unable to open testfile: %w", err)
	}
	if _, err := io.Copy(tempFile, testFile); err != nil {
		return tarballHandler{}, fmt.Errorf("unable to do io.Copy: %w", err)
	}
	tarballHandler := tarballHandler{
		tempDir:     tempDir,
		tempTarFile: tempFile.Name(),
		once:        new(sync.Once),
	}
	tarballHandler.once.Do(func() {
		// We don't want to run the code in tarballHandler.setup(), so if we execute tarballHandler.once.Do() right
		// here, it won't get executed later when setup() is called.
	})
	return tarballHandler, nil
}

//nolint:gocognit
func TestExtractTarball(t *testing.T) {
	t.Parallel()
	testcases := []struct {
		name            string
		inputFile       string
		listfileTests   []listfileTest
		getcontentTests []getcontentTest
	}{
		{
			name:      "Basic",
			inputFile: "testdata/basic.tar.gz",
			listfileTests: []listfileTest{
				{
					// Returns all files in the tarball.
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

			// Extract tarball.
			if err := handler.extractTarball(); err != nil {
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

// temporarily redirect default logger output somewhere else.
func setLogOutput(t *testing.T, w io.Writer) {
	t.Helper()
	old := log.Writer()
	log.SetOutput(w)
	t.Cleanup(func() { log.SetOutput(old) })
}

//nolint:paralleltest // modifying log output
func Test_setup_missing_tarball(t *testing.T) {
	tests := []struct {
		name      string
		repo      string
		noCommits bool
		wantErr   bool
	}{
		{
			name:      "org .github with no commits lists no files",
			repo:      ".github",
			noCommits: true,
		},
		{
			name:      "repo with no commits lists no files",
			repo:      "foo",
			noCommits: true,
		},
		{
			name:    "org .github with commits is an error",
			repo:    ".github",
			wantErr: true,
		},
		{
			name:    "repo with commits is an error",
			repo:    "foo",
			wantErr: true,
		},
	}
	// server always responds with bad request, as for a missing tarball
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(ts.Close)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := tarballHandler{
				httpClient: http.DefaultClient,
			}
			archiveURL := ts.URL + "/{archive_format}"
			r := github.Repository{
				Name:       &tt.repo,
				ArchiveURL: &archiveURL,
			}
			var buf bytes.Buffer
			setLogOutput(t, &buf)
			h.init(t.Context(), &r, clients.HeadSHA, tt.noCommits)
			t.Cleanup(func() {
				if err := h.cleanup(); err != nil {
					t.Error(err)
				}
			})
			files, err := h.listFiles(func(string) (bool, error) { return true, nil })
			if (err != nil) != tt.wantErr {
				t.Fatalf("listFiles() error = %v, wantErr %t", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, sce.ErrScorecardInternal) {
				t.Errorf("listFiles() error = %v, want %v", err, sce.ErrScorecardInternal)
			}
			if len(files) != 0 {
				t.Errorf("listFiles() = %q, want no files", files)
			}
			path, err := h.getLocalPath()
			switch {
			case tt.wantErr && err == nil:
				t.Errorf("getLocalPath() = %q, nil error; want the download failure", path)
			case !tt.wantErr && err != nil:
				t.Errorf("getLocalPath(): %v, want an empty directory", err)
			}
			if buf.Len() > 0 {
				t.Errorf("logged %q, want nothing", buf.String())
			}
		})
	}
}

func Test_setup_HTTP_failure_is_not_an_empty_repo(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			t.Parallel()
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				if _, err := w.Write([]byte(`{"message":"archive unavailable"}`)); err != nil {
					t.Errorf("write response: %v", err)
				}
			}))
			t.Cleanup(ts.Close)

			archiveURL := ts.URL + "/{archive_format}{/ref}"
			repo := github.Repository{ArchiveURL: &archiveURL}
			handler := tarballHandler{httpClient: ts.Client()}
			handler.init(t.Context(), &repo, clients.HeadSHA, false)
			files, err := handler.listFiles(func(string) (bool, error) { return true, nil })
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%d", status)) {
				t.Fatalf("expected HTTP %d error, got files %v and error %v", status, files, err)
			}
			if handler.tempDir != "" {
				t.Fatalf("HTTP failure created temporary archive directory %q", handler.tempDir)
			}
		})
	}
}

func TestLocalPathHoldsOnlyListedFiles(t *testing.T) {
	t.Parallel()
	archive, err := os.ReadFile("testdata/basic.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write(archive); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(ts.Close)

	h := tarballHandler{httpClient: ts.Client()}
	name := "repo"
	archiveURL := ts.URL + "/{archive_format}"
	h.init(t.Context(), &github.Repository{Name: &name, ArchiveURL: &archiveURL}, clients.HeadSHA, false)
	t.Cleanup(func() {
		if err := h.cleanup(); err != nil {
			t.Error(err)
		}
	})

	listed, err := h.listFiles(func(string) (bool, error) { return true, nil })
	if err != nil {
		t.Fatal(err)
	}
	path, err := h.getLocalPath()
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
