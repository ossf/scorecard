// Copyright 2026 OpenSSF Scorecard Authors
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

package forgetest

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ossf/scorecard/v5/clients"
)

// readme is a file every case's repository holds, with readmeBody.
const (
	readme     = "README.md"
	readmeBody = "readme"
	// gitlabCI is the file GitLab's CI lint API merges.
	gitlabCI = ".gitlab-ci.yml"
	// pinnedBody and pushedBody fill the commits before and after a push.
	pinnedBody = "pinned"
	pushedBody = "pushed"
)

// RemoteForges names every forge in the internal/forge registry. Each one
// runs Run from its client package; a test in internal/forge fails when the
// registry and this list differ.
var RemoteForges = []string{"GitHub", "Azure DevOps", "GitLab"}

// Harness adapts one forge's client to the contract suite.
type Harness struct {
	// NewClient returns a client built as the forge's registry entry builds
	// it, with its base URLs pointed at srv and a credential configured,
	// and the repository srv hosts. It may call t.Setenv when Parallel is
	// false.
	NewClient func(t *testing.T, srv *Server) (clients.RepoClient, clients.Repo)
	// Forge is the forge's registry name.
	Forge string
	// LocalSnapshot runs the local path cases, for a client whose LocalPath
	// returns its extraction directory. GitLab's does not yet.
	LocalSnapshot bool
	// Parallel runs the cases in parallel.
	Parallel bool
}

var errNotRegular = errors.New("not a regular file")

type contractCase struct {
	run           func(t *testing.T, h Harness)
	name          string
	localSnapshot bool
}

var contractCases = []contractCase{
	{name: "local path holds the listed files and Close removes it", run: testLocalSnapshot, localSnapshot: true},
	{name: "files come from the commit resolved at InitRepo", run: testPinnedCommit},
	{name: "path traversal entry aborts extraction", run: testPathTraversal},
	{name: "link entries are not written as links", run: testLinkEntries},
	{name: "nothing is written through a symlinked directory", run: testWriteThroughSymlink},
	{name: "credential is dropped on a cross-origin archive redirect", run: testCrossOriginRedirect},
}

// Run runs the client contract suite against h's client.
func Run(t *testing.T, h Harness) {
	t.Helper()
	if !slices.Contains(RemoteForges, h.Forge) {
		t.Fatalf("forge %q is not in RemoteForges", h.Forge)
	}
	for _, c := range contractCases {
		if c.localSnapshot && !h.LocalSnapshot {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			if h.Parallel {
				t.Parallel()
			}
			c.run(t, h)
		})
	}
}

// start serves entries from a new fake server and returns a client
// initialized at HEAD of its repository, closed when the test ends.
func start(t *testing.T, h Harness, entries []Entry) (*Server, clients.RepoClient) {
	t.Helper()
	srv := NewServer(t, entries)
	c := initClient(t, h, srv)
	return srv, c
}

func initClient(t *testing.T, h Harness, srv *Server) clients.RepoClient {
	t.Helper()
	c, repo := h.NewClient(t, srv)
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := c.InitRepo(repo, clients.HeadSHA, 0); err != nil {
		t.Fatalf("InitRepo: %v", err)
	}
	return c
}

func listAll(c clients.RepoClient) ([]string, error) {
	files, err := c.ListFiles(func(string) (bool, error) { return true, nil })
	if err != nil {
		return nil, fmt.Errorf("ListFiles: %w", err)
	}
	return files, nil
}

func readFile(t *testing.T, c clients.RepoClient, name string) string {
	t.Helper()
	r, err := c.GetFileReader(name)
	if err != nil {
		t.Fatalf("GetFileReader(%q): %v", name, err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("reading %q: %v", name, err)
	}
	return string(b)
}

// uniqueName returns a file name no other test uses.
func uniqueName(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "forgetest-" + hex.EncodeToString(b)
}

// regularFiles returns the slash-separated paths, relative to root, of the
// files under root. A symbolic link or other non-regular file is an error.
func regularFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%w: %s is %v", errNotRegular, p, d.Type())
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return fmt.Errorf("relative path of %s: %w", p, err)
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking %s: %w", root, err)
	}
	return files, nil
}

func testLocalSnapshot(t *testing.T, h Harness) {
	t.Helper()
	_, c := start(t, h, []Entry{
		{Name: readme, Body: readmeBody},
		{Name: "dir/nested/file.txt", Body: "nested"},
		{Name: "empty.txt"},
	})

	listed, err := listAll(c)
	if err != nil {
		t.Fatal(err)
	}
	path, err := c.LocalPath()
	if err != nil {
		t.Fatalf("LocalPath: %v", err)
	}
	if !filepath.IsAbs(path) {
		t.Fatalf("LocalPath() = %q, want an absolute path", path)
	}

	onDisk, err := regularFiles(path)
	if err != nil {
		t.Fatalf("walking the local path: %v", err)
	}
	slices.Sort(listed)
	slices.Sort(onDisk)
	if !slices.Equal(listed, onDisk) {
		t.Errorf("local path holds %q, want the listed files %q", onDisk, listed)
	}
	if got := readFile(t, c, "dir/nested/file.txt"); got != "nested" {
		t.Errorf("dir/nested/file.txt = %q, want %q", got, "nested")
	}

	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("local path after Close: Stat error = %v, want not exist", err)
	}
}

func testPinnedCommit(t *testing.T, h Harness) {
	t.Helper()
	srv, c := start(t, h, []Entry{{Name: readme, Body: pinnedBody}, {Name: gitlabCI, Body: pinnedBody}})
	// A push lands between InitRepo, which resolved HEAD, and the download.
	srv.Push([]Entry{{Name: readme, Body: pushedBody}, {Name: gitlabCI, Body: pushedBody}, {Name: "new.txt", Body: "new"}})

	listed, err := listAll(c)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(listed, "new.txt") {
		t.Errorf("ListFiles() = %q, holds new.txt from the commit pushed after InitRepo", listed)
	}
	if got := readFile(t, c, readme); got != pinnedBody {
		t.Errorf("README.md = %q, want %q from the commit resolved at InitRepo", got, pinnedBody)
	}
	// Files a client derives from forge APIs, such as GitLab's merged CI
	// configuration, are read at the same commit.
	for _, name := range listed {
		if got := readFile(t, c, name); got == pushedBody {
			t.Errorf("%s = %q, from the commit pushed after InitRepo", name, got)
		}
	}
}

func testPathTraversal(t *testing.T, h Harness) {
	t.Helper()
	// Archives are extracted into a new directory under os.TempDir, so
	// "../name" lands in os.TempDir.
	escaped := uniqueName(t)
	_, c := start(t, h, []Entry{
		{Name: readme, Body: readmeBody},
		{Name: "../" + escaped, Body: "escaped"},
	})

	if files, err := listAll(c); err == nil {
		t.Errorf("ListFiles() = %q, nil error; want an error for the path traversal entry", files)
	}
	outside := filepath.Join(os.TempDir(), escaped)
	if _, err := os.Lstat(outside); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: Lstat error = %v, want not exist", outside, err)
		if err := os.Remove(outside); err != nil {
			t.Error(err)
		}
	}
}

func testLinkEntries(t *testing.T, h Harness) {
	t.Helper()
	outsideDir := t.TempDir()
	secret := filepath.Join(outsideDir, "secret.txt")
	const secretBody = "outside the repository"
	if err := os.WriteFile(secret, []byte(secretBody), 0o600); err != nil {
		t.Fatal(err)
	}
	_, c := start(t, h, []Entry{
		{Name: readme, Body: readmeBody},
		{Name: "symlink", Type: Symlink, Linkname: secret},
		{Name: "hardlink-outside", Type: Hardlink, Linkname: secret},
		{Name: "hardlink-inside", Type: Hardlink, Linkname: readme},
	})

	listed, err := listAll(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range listed {
		if got := readFile(t, c, name); got == secretBody {
			t.Errorf("%s reads the link target outside the repository", name)
		}
	}
	for _, name := range []string{"symlink", "hardlink-outside", "hardlink-inside"} {
		checkNotLinkTo(t, c, name, secret)
	}
	if h.LocalSnapshot {
		checkNoLinksInLocalPath(t, c)
	}
}

// checkNotLinkTo fails if the client's file name, when it has one, is a
// symbolic link or the same file as target.
func checkNotLinkTo(t *testing.T, c clients.RepoClient, name, target string) {
	t.Helper()
	r, err := c.GetFileReader(name)
	if err != nil {
		return
	}
	defer r.Close()
	f, ok := r.(*os.File)
	if !ok {
		return
	}
	if fi, err := os.Lstat(f.Name()); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		t.Errorf("%s is written as a symbolic link", name)
	}
	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if tfi, err := os.Stat(target); err == nil && os.SameFile(fi, tfi) {
		t.Errorf("%s is written as a link to %s", name, target)
	}
}

// checkNoLinksInLocalPath fails if the local path holds a symbolic link or a
// second name for README.md.
func checkNoLinksInLocalPath(t *testing.T, c clients.RepoClient) {
	t.Helper()
	path, err := c.LocalPath()
	if err != nil {
		t.Fatalf("LocalPath: %v", err)
	}
	files, err := regularFiles(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(filepath.Join(path, readme))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		fi, err := os.Stat(filepath.Join(path, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if name != readme && os.SameFile(fi, want) {
			t.Errorf("%s in the local path is a hard link to %s", name, readme)
		}
	}
}

func testWriteThroughSymlink(t *testing.T, h Harness) {
	t.Helper()
	outsideDir := t.TempDir()
	_, c := start(t, h, []Entry{
		{Name: readme, Body: readmeBody},
		{Name: "linkdir", Type: Symlink, Linkname: outsideDir},
		{Name: "linkdir/through.txt", Body: "written through the link"},
	})

	// Extraction may fail or succeed; either way nothing lands outside.
	if _, err := listAll(c); err != nil {
		t.Log(err)
	}
	entries, err := os.ReadDir(outsideDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("link target directory holds %d entries after extraction, want none", len(entries))
	}
}

func testCrossOriginRedirect(t *testing.T, h Harness) {
	t.Helper()
	srv := NewServer(t, []Entry{{Name: readme, Body: readmeBody}})
	srv.RedirectArchives()
	c := initClient(t, h, srv)

	if got := readFile(t, c, readme); got != readmeBody {
		t.Fatalf("README.md = %q, want %q from the redirected archive", got, readmeBody)
	}
	origin, target := srv.ArchiveCredentials()
	if len(origin) != 1 || origin[0] == "" {
		t.Fatalf("archive requests at the origin carried %q, want one request with a credential", origin)
	}
	if len(target) != 1 || target[0] != "" {
		t.Errorf("archive requests at the redirect target carried %q, want one request without a credential", target)
	}
}
