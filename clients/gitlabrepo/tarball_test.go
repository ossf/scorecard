// Copyright 2021 Security Scorecard Authors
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

package gitlabrepo

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	gitlab "gitlab.com/gitlab-org/api/client-go"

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
	defer tempFile.Close()
	testFile, err := os.OpenFile(inputFile, os.O_RDONLY, 0o644)
	if err != nil {
		return tarballHandler{}, fmt.Errorf("unable to open testfile: %w", err)
	}
	defer testFile.Close()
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

func TestGetLocalPath(t *testing.T) {
	t.Parallel()

	handler, err := setup("testdata/basic.tar.gz")
	if err != nil {
		t.Fatalf("test setup failed: %v", err)
	}
	t.Cleanup(func() {
		if err := handler.cleanup(); err != nil {
			t.Errorf("cleanup failed: %v", err)
		}
	})
	if err := handler.extractTarball(); err != nil {
		t.Fatalf("extractTarball: %v", err)
	}

	localPath, err := handler.getLocalPath()
	if err != nil {
		t.Fatalf("getLocalPath: %v", err)
	}
	if !filepath.IsAbs(localPath) {
		t.Errorf("expected an absolute path, got %q", localPath)
	}
	// The returned directory must hold the extracted repo, so tools that
	// scan it (like osv-scanner) see the repo files and not the working dir.
	content, err := os.ReadFile(filepath.Join(localPath, "dir1", "dir2", "file2"))
	if err != nil {
		t.Fatalf("reading extracted file from local path: %v", err)
	}
	if string(content) != "content2\n" {
		t.Errorf("unexpected content: %q", content)
	}
}

func TestGetLocalPathSetupError(t *testing.T) {
	t.Parallel()

	errWant := errors.New("setup failed")
	handler := tarballHandler{
		once:     new(sync.Once),
		errSetup: errWant,
	}
	handler.once.Do(func() {})

	localPath, err := handler.getLocalPath()
	if !errors.Is(err, errWant) {
		t.Errorf("expected %v, got %v", errWant, err)
	}
	if localPath != "" {
		t.Errorf("expected empty path on error, got %q", localPath)
	}
}

func TestGetLocalPathTarballUnavailable(t *testing.T) {
	t.Parallel()

	// setup skipped a tarball it could not download or extract.
	handler := tarballHandler{once: new(sync.Once)}
	handler.once.Do(func() {})

	localPath, err := handler.getLocalPath()
	if !errors.Is(err, errTarballNotFound) {
		t.Errorf("expected %v, got %v", errTarballNotFound, err)
	}
	if localPath != "" {
		t.Errorf("expected empty path, got %q", localPath)
	}
}

func TestCloseRemovesExtractedTarball(t *testing.T) {
	t.Parallel()

	handler, err := setup("testdata/basic.tar.gz")
	if err != nil {
		t.Fatalf("test setup failed: %v", err)
	}
	if err := handler.extractTarball(); err != nil {
		t.Fatalf("extractTarball: %v", err)
	}
	localPath, err := handler.getLocalPath()
	if err != nil {
		t.Fatalf("getLocalPath: %v", err)
	}

	client := &Client{tarball: &handler}
	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(localPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("local path after Close: Stat error = %v, want not exist", err)
	}
}

// servedHandler returns a handler whose requests go to srv, for project 42
// initialized at commitSHA with HEAD pinned to pinnedSHA. The handler is
// cleaned up when the test ends.
func servedHandler(t *testing.T, srv *httptest.Server, commitSHA, pinnedSHA string) *tarballHandler {
	t.Helper()
	repourl := &Repo{host: "gitlab.example", commitSHA: commitSHA, pinnedSHA: pinnedSHA}
	h := &tarballHandler{baseURL: srv.URL}
	h.init(t.Context(), repourl, &gitlab.Project{ID: 42}, repourl.fileRef())
	t.Cleanup(func() {
		if err := h.cleanup(); err != nil {
			t.Error(err)
		}
	})
	return h
}

func TestSetupMissingArchive(t *testing.T) {
	t.Parallel()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name      string
		commitSHA string
		pinnedSHA string
		status    int
		wantErr   bool
	}{
		{name: "no commits, 404", commitSHA: clients.HeadSHA, status: http.StatusNotFound},
		{name: "no commits, 400", commitSHA: clients.HeadSHA, status: http.StatusBadRequest},
		{name: "HEAD with commits", commitSHA: clients.HeadSHA, pinnedSHA: sha, status: http.StatusNotFound, wantErr: true},
		{name: "commit SHA", commitSHA: sha, status: http.StatusNotFound, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, http.StatusText(tt.status), tt.status)
			}))
			t.Cleanup(srv.Close)
			h := servedHandler(t, srv, tt.commitSHA, tt.pinnedSHA)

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
			if tt.wantErr {
				if err == nil {
					t.Errorf("getLocalPath() = %q, nil error; want the download failure", path)
				}
				return
			}
			if err != nil {
				t.Fatalf("getLocalPath(): %v, want an empty directory", err)
			}
			entries, err := os.ReadDir(path)
			if err != nil {
				t.Fatalf("reading the local path: %v", err)
			}
			if len(entries) != 0 {
				t.Errorf("local path %s holds %d entries, want none", path, len(entries))
			}
		})
	}
}

// ciLintHandler returns a handler for a project with commits whose archive
// is testdata/basic.tar.gz and whose CI lint requests lint answers.
func ciLintHandler(t *testing.T, lint http.HandlerFunc) *tarballHandler {
	t.Helper()
	archive, err := os.ReadFile("testdata/basic.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/42/repository/archive.tar.gz", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write(archive); err != nil {
			t.Errorf("write archive: %v", err)
		}
	})
	mux.HandleFunc("GET /api/v4/projects/42/ci/lint", lint)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return servedHandler(t, srv, clients.HeadSHA, "0123456789abcdef0123456789abcdef01234567")
}

func TestSetupCILintWithoutMergedYAML(t *testing.T) {
	t.Parallel()
	// A project with no CI configuration gets a 200 response with lint
	// errors and no merged YAML.
	h := ciLintHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"valid":false,"merged_yaml":"","errors":["no CI configuration"],"warnings":[]}`)
	})

	files, err := h.listFiles(func(string) (bool, error) { return true, nil })
	if err != nil {
		t.Fatalf("listFiles(): %v", err)
	}
	want := []string{"file0", "dir1/file1", "dir1/dir2/file2", "gitlabscorecard_flattened_ci.yaml"}
	if !cmp.Equal(want, files, cmpopts.SortSlices(isSortedString)) {
		t.Errorf("listFiles() = %q, want %q", files, want)
	}
}

func TestSetupCILintFailure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		lint http.HandlerFunc
		name string
	}{
		{name: "401", lint: statusHandler(http.StatusUnauthorized)},
		{name: "403", lint: statusHandler(http.StatusForbidden)},
		{name: "404", lint: statusHandler(http.StatusNotFound)},
		{name: "503", lint: statusHandler(http.StatusServiceUnavailable)},
		{
			name: "dropped connection",
			lint: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "1024")
				fmt.Fprint(w, `{"merged_yaml":"stages: [build]\n",`)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				panic(http.ErrAbortHandler)
			},
		},
		{
			name: "invalid JSON body",
			lint: func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, "<html><body>Service temporarily unavailable</body></html>")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := ciLintHandler(t, tt.lint)

			files, err := h.listFiles(func(string) (bool, error) { return true, nil })
			if err != nil {
				t.Fatalf("listFiles(): %v, want no error for a failed CI lint request", err)
			}
			const ciFile = "gitlabscorecard_flattened_ci.yaml"
			if !slices.Contains(files, ciFile) {
				t.Fatalf("listFiles() = %q, want %s listed", files, ciFile)
			}
			f, err := h.getFile(ciFile)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			content, err := io.ReadAll(f)
			if err != nil {
				t.Fatal(err)
			}
			if len(content) != 0 {
				t.Errorf("%s = %q, want it empty", ciFile, content)
			}
		})
	}
}

func statusHandler(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"`+http.StatusText(status)+`"}`, status)
	}
}

type tarTestEntry struct {
	name     string
	body     string
	typeflag byte
}

func writeTestTarball(t *testing.T, entries []tarTestEntry) string {
	t.Helper()
	archivePath := filepath.Join(t.TempDir(), "test.tar.gz")
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: e.typeflag,
			Mode:     0o755,
			Size:     int64(len(e.body)),
		}
		if e.typeflag == tar.TypeReg {
			hdr.Mode = 0o644
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header %s: %v", e.name, err)
		}
		if e.typeflag == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatalf("write body %s: %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	return archivePath
}

func TestExtractTarballExistingDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		wantErr error
		want    map[string]string
		name    string
		entries []tarTestEntry
	}{
		{
			name: "duplicate directory entry",
			entries: []tarTestEntry{
				{name: "repo/dir/", typeflag: tar.TypeDir},
				{name: "repo/dir/a.txt", typeflag: tar.TypeReg, body: "a\n"},
				{name: "repo/dir/", typeflag: tar.TypeDir},
				{name: "repo/dir/b.txt", typeflag: tar.TypeReg, body: "b\n"},
			},
			want: map[string]string{"dir/a.txt": "a\n", "dir/b.txt": "b\n"},
		},
		{
			name: "case-colliding directory entries",
			entries: []tarTestEntry{
				{name: "repo/Dumps/", typeflag: tar.TypeDir},
				{name: "repo/Dumps/a.txt", typeflag: tar.TypeReg, body: "a\n"},
				{name: "repo/dumps/", typeflag: tar.TypeDir},
				{name: "repo/dumps/b.txt", typeflag: tar.TypeReg, body: "b\n"},
			},
			want: map[string]string{"Dumps/a.txt": "a\n", "dumps/b.txt": "b\n"},
		},
		{
			name: "regular file blocks directory entry",
			entries: []tarTestEntry{
				{name: "repo/foo", typeflag: tar.TypeReg, body: "file\n"},
				{name: "repo/foo/", typeflag: tar.TypeDir},
			},
			wantErr: os.ErrExist,
		},
		{
			name: "regular file blocks file parent",
			entries: []tarTestEntry{
				{name: "repo/foo", typeflag: tar.TypeReg, body: "file\n"},
				{name: "repo/foo/bar.txt", typeflag: tar.TypeReg, body: "bar\n"},
			},
			wantErr: os.ErrExist,
		},
		{
			name: "regular file blocks nested directory entry",
			entries: []tarTestEntry{
				{name: "repo/foo", typeflag: tar.TypeReg, body: "file\n"},
				{name: "repo/foo/sub/", typeflag: tar.TypeDir},
			},
			wantErr: os.ErrExist,
		},
		{
			name: "nested missing parent chain for file",
			entries: []tarTestEntry{
				{name: "repo/a/b/file.txt", typeflag: tar.TypeReg, body: "nested\n"},
			},
			want: map[string]string{"a/b/file.txt": "nested\n"},
		},
		{
			name: "nested missing parent chain for directory",
			entries: []tarTestEntry{
				{name: "repo/c/d/", typeflag: tar.TypeDir},
				{name: "repo/c/d/file.txt", typeflag: tar.TypeReg, body: "dirnested\n"},
			},
			want: map[string]string{"c/d/file.txt": "dirnested\n"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := tarballHandler{
				tempDir:     t.TempDir(),
				tempTarFile: writeTestTarball(t, tt.entries),
				once:        new(sync.Once),
			}
			h.once.Do(func() {})

			err := h.extractTarball()
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("extractTarball() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("extractTarball() unexpected error: %v", err)
			}
			for rel, wantBody := range tt.want {
				got, err := os.ReadFile(filepath.Join(h.tempDir, filepath.FromSlash(rel)))
				if err != nil {
					t.Fatalf("read %s: %v", rel, err)
				}
				if string(got) != wantBody {
					t.Errorf("%s = %q, want %q", rel, got, wantBody)
				}
			}
		})
	}
}

func TestExtractTarballSymlinkBlocksDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		entries []tarTestEntry
	}{
		{
			name:    "directory entry",
			entries: []tarTestEntry{{name: "repo/link/", typeflag: tar.TypeDir}},
		},
		{
			name:    "regular file parent",
			entries: []tarTestEntry{{name: "repo/link/evil.txt", typeflag: tar.TypeReg, body: "x\n"}},
		},
		{
			name:    "symlinked ancestor directory entry",
			entries: []tarTestEntry{{name: "repo/link/sub/", typeflag: tar.TypeDir}},
		},
		{
			name:    "symlinked ancestor file parent",
			entries: []tarTestEntry{{name: "repo/link/sub/evil.txt", typeflag: tar.TypeReg, body: "x\n"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tempDir := t.TempDir()
			outsideDir := t.TempDir()
			linkPath := filepath.Join(tempDir, "link")
			if err := os.Symlink(outsideDir, linkPath); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			h := tarballHandler{
				tempDir:     tempDir,
				tempTarFile: writeTestTarball(t, tt.entries),
				once:        new(sync.Once),
			}
			h.once.Do(func() {})

			if err := h.extractTarball(); !errors.Is(err, os.ErrExist) {
				t.Fatalf("extractTarball() error = %v, want %v", err, os.ErrExist)
			}
			entries, err := os.ReadDir(outsideDir)
			if err != nil {
				t.Fatalf("read outside dir: %v", err)
			}
			if len(entries) != 0 {
				t.Fatalf("outside dir modified: %v", entries)
			}
		})
	}
}
