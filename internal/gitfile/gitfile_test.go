// Copyright 2025 OpenSSF Scorecard Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package gitfile

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/ossf/scorecard/v5/clients"
)

func TestHandler(t *testing.T) {
	t.Parallel()

	var (
		want         = []string{"example.txt"}
		wantContents = []byte("hello world!")
	)

	dir := setupGitRepo(t)

	var h Handler
	h.Init(t.Context(), dir, "HEAD")

	files, err := h.ListFiles(allFiles)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if d := cmp.Diff(want, files); d != "" {
		t.Errorf("-got,+want: %s", d)
	}

	r, err := h.GetFile("example.txt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	t.Cleanup(func() { r.Close() })

	contents, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if d := cmp.Diff(wantContents, contents); d != "" {
		t.Errorf("-got,+want: %s", d)
	}

	err = h.Cleanup()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// errEscapes is the text os.Root uses when a name resolves outside the root.
const errEscapes = "path escapes from parent"

func TestHandlerCommitSHA(t *testing.T) {
	t.Parallel()

	dir := setupGitRepo(t)
	r, err := git.PlainOpen(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	head, err := r.Head()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	headSHA := head.Hash().String()

	tests := []struct {
		wantErr   error
		name      string
		commitSHA string
	}{
		{name: "Head", commitSHA: clients.HeadSHA},
		{name: "FullSHA", commitSHA: headSHA},
		{name: "UppercaseSHA", commitSHA: strings.ToUpper(headSHA)},
		{name: "Empty", commitSHA: "", wantErr: clients.ErrInvalidCommitSHA},
		{name: "NonHex", commitSHA: strings.Repeat("z", 40), wantErr: clients.ErrInvalidCommitSHA},
		{name: "Short", commitSHA: headSHA[:8], wantErr: clients.ErrInvalidCommitSHA},
		{name: "InvalidSuffix", commitSHA: headSHA + "zz", wantErr: clients.ErrInvalidCommitSHA},
		{name: "Zero", commitSHA: strings.Repeat("0", 40), wantErr: clients.ErrInvalidCommitSHA},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var h Handler
			h.Init(context.Background(), dir, tt.commitSHA)
			t.Cleanup(func() {
				if err := h.Cleanup(); err != nil {
					t.Errorf("Cleanup() failed: %v", err)
				}
			})
			_, err := h.ListFiles(func(string) (bool, error) { return true, nil })
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("ListFiles() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Errorf("ListFiles() unexpected error: %v", err)
			}
		})
	}
}

// A push between resolving the commit and cloning moves the branch tip past
// it, so the shallow clone doesn't hold the commit until it's fetched.
func TestHandlerCommitBehindTip(t *testing.T) {
	t.Parallel()

	dir := setupGitRepo(t)
	r, err := git.PlainOpen(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	head, err := r.Head()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	pinned := head.Hash().String()
	// GitHub and GitLab allow fetching a reachable commit by SHA.
	cfg, err := r.Config()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cfg.Raw.Section("uploadpack").SetOption("allowReachableSHA1InWant", "true")
	if err := r.SetConfig(cfg); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var h Handler
	h.Init(context.Background(), dir, pinned)
	t.Cleanup(func() {
		if err := h.Cleanup(); err != nil {
			t.Errorf("Cleanup() failed: %v", err)
		}
	})

	w, err := r.Worktree()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for name, body := range map[string]string{"example.txt": "pushed", "new.txt": "new"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, err := w.Add(name); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if _, err := w.Commit("push", &git.CommitOptions{
		Author: &object.Signature{Name: "John Doe", Email: "john@doe.org"},
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	files, err := h.ListFiles(func(string) (bool, error) { return true, nil })
	if err != nil {
		t.Fatalf("ListFiles() unexpected error: %v", err)
	}
	if diff := cmp.Diff([]string{"example.txt"}, files); diff != "" {
		t.Errorf("ListFiles() mismatch (-want +got):\n%s", diff)
	}
	rc, err := h.GetFile("example.txt")
	if err != nil {
		t.Fatalf("GetFile() unexpected error: %v", err)
	}
	defer rc.Close()
	contents, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := string(contents); got != "hello world!" {
		t.Errorf("GetFile(example.txt) = %q, want %q", got, "hello world!")
	}
}

func TestHandlerPathTraversal(t *testing.T) {
	t.Parallel()
	dir := setupGitRepo(t)

	var h Handler
	h.Init(t.Context(), dir, "HEAD")
	t.Cleanup(func() {
		if err := h.Cleanup(); err != nil {
			t.Errorf("Cleanup: %v", err)
		}
	})

	if _, err := h.ListFiles(allFiles); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err := h.GetFile("../example.txt")
	if err == nil || !strings.Contains(err.Error(), errEscapes) {
		t.Fatalf("GetFile(../example.txt): got %v, want error containing %q", err, errEscapes)
	}
}

func TestHandlerSymlinks(t *testing.T) {
	t.Parallel()

	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("host secret"), 0o600); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// A run of "../" longer than any temp path reaches the filesystem root.
	relSecret := strings.Repeat("../", 64) + strings.TrimPrefix(filepath.ToSlash(secret), "/")

	dir := setupGitRepoWithSymlinks(t, map[string]string{
		"in-repo.txt":         "example.txt",
		"escape-absolute.txt": secret,
		"escape-relative.txt": relSecret,
		"dangling.txt":        "missing.txt",
		"dir-link":            "sub",
	})

	var h Handler
	h.Init(t.Context(), dir, "HEAD")
	t.Cleanup(func() {
		if err := h.Cleanup(); err != nil {
			t.Errorf("Cleanup: %v", err)
		}
	})

	files, err := h.ListFiles(allFiles)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"example.txt", "in-repo.txt", "sub/nested.txt"}
	if d := cmp.Diff(want, files, cmpopts.SortSlices(func(a, b string) bool { return a < b })); d != "" {
		t.Errorf("ListFiles: -want,+got: %s", d)
	}

	r, err := h.GetFile("in-repo.txt")
	if err != nil {
		t.Fatalf("GetFile(in-repo.txt): unexpected error: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	contents, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := string(contents); got != "hello world!" {
		t.Errorf("GetFile(in-repo.txt) = %q, want %q", got, "hello world!")
	}

	// Escaping links aren't listed and are removed from the checkout, so
	// reading one by name still fails.
	for _, name := range []string{"escape-absolute.txt", "escape-relative.txt"} {
		_, err := h.GetFile(name)
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("GetFile(%s): got %v, want an error wrapping %v", name, err, os.ErrNotExist)
		}
	}
}

// The local path is handed to tools that follow symlinks on their own, such
// as OSV-Scanner, so it must hold no link that leads outside the checkout.
func TestHandlerLocalPathSymlinks(t *testing.T) {
	t.Parallel()

	outside := filepath.Join(t.TempDir(), "outside.toml")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// A run of "../" longer than any temp path reaches the filesystem root.
	relOutside := strings.Repeat("../", 64) + strings.TrimPrefix(filepath.ToSlash(outside), "/")

	dir := setupGitRepoWithSymlinks(t, map[string]string{
		"in-repo.txt":          "example.txt",
		"escape-absolute.toml": outside,
		"escape-relative.toml": relOutside,
		"dangling.txt":         "missing.txt",
		"dir-link":             "sub",
	})

	var h Handler
	h.Init(t.Context(), dir, "HEAD")
	t.Cleanup(func() {
		if err := h.Cleanup(); err != nil {
			t.Errorf("Cleanup: %v", err)
		}
	})

	localPath, err := h.GetLocalPath()
	if err != nil {
		t.Fatalf("GetLocalPath: unexpected error: %v", err)
	}

	for _, name := range []string{"escape-absolute.toml", "escape-relative.toml", "dangling.txt"} {
		if _, err := os.Lstat(filepath.Join(localPath, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Lstat(%s): got %v, want the link removed from the local path", name, err)
		}
	}
	// Links that resolve inside the checkout stay.
	for _, name := range []string{"in-repo.txt", "dir-link"} {
		if _, err := os.Lstat(filepath.Join(localPath, name)); err != nil {
			t.Errorf("Lstat(%s): unexpected error: %v", name, err)
		}
	}

	files, err := h.ListFiles(allFiles)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"example.txt", "in-repo.txt", "sub/nested.txt"}
	if d := cmp.Diff(want, files, cmpopts.SortSlices(func(a, b string) bool { return a < b })); d != "" {
		t.Errorf("ListFiles: -want,+got: %s", d)
	}
}

func TestRemoveUnresolvedLinkError(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs directory permissions that block unlinking")
	}

	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := os.Symlink("missing.txt", filepath.Join(sub, "dangling.txt")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// A directory without write permission refuses to unlink its entries.
	if err := os.Chmod(sub, 0o500); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	t.Cleanup(func() { os.Chmod(sub, 0o700) }) //nolint:errcheck // best effort, so TempDir can clean up

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	t.Cleanup(func() { root.Close() })

	f := &object.File{Name: "sub/dangling.txt", Mode: filemode.Symlink}
	if err := removeUnresolvedLink(root, f); err == nil {
		t.Errorf("removeUnresolvedLink: got nil error, want the failed removal reported")
	}
}

func setupGitRepo(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	r, err := git.PlainInitWithOptions(dir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	w, err := r.Worktree()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	filename := filepath.Join(dir, "example.txt")

	if err = os.WriteFile(filename, []byte("hello world!"), 0o600); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err = w.Add("example.txt"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_, err = w.Commit("commit message", &git.CommitOptions{
		Author: &object.Signature{
			Name:  "John Doe",
			Email: "john@doe.org",
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	return dir
}

// setupGitRepoWithSymlinks commits example.txt, sub/nested.txt, and the
// given symlinks (name to target).
func setupGitRepoWithSymlinks(t *testing.T, links map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	r, err := git.PlainInitWithOptions(dir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	w, err := r.Worktree()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if err = os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	regular := map[string]string{
		"example.txt":    "hello world!",
		"sub/nested.txt": "nested",
	}
	for name, contents := range regular {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, err = w.Add(name); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	for name, target := range links {
		if err = os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, err = w.Add(name); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	_, err = w.Commit("commit message", &git.CommitOptions{
		Author: &object.Signature{
			Name:  "John Doe",
			Email: "john@doe.org",
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	return dir
}

func allFiles(path string) (bool, error) {
	return true, nil
}
