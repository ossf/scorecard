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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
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
