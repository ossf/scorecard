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
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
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
var RemoteForges = []string{"GitHub", "Azure DevOps", "Gitea", "GitLab"}

// Gap names a group of contract cases a client may opt out of while the
// fix for them is in flight elsewhere.
type Gap string

const (
	// GapLocalSnapshot is the cases that read the client's LocalPath.
	GapLocalSnapshot Gap = "local snapshot"
	// GapDownloadFailures is the cases where the archive download fails.
	GapDownloadFailures Gap = "download failure"
)

// Harness adapts one forge's client to the contract suite.
//
// Run's caller must not call t.Parallel: one case captures the standard
// logger, so no other test may run while it does.
type Harness struct {
	// NewClient returns a client built as the forge's registry entry builds
	// it, with its base URLs pointed at srv and a credential configured,
	// and the repository srv hosts. It may call t.Setenv when Parallel is
	// false.
	NewClient func(t *testing.T, srv *Server) (clients.RepoClient, clients.Repo)
	// OptOuts lists the gaps the client fails today, each with the issue
	// tracking its fix, such as "#5558". Run skips their cases, naming the
	// issue; the PR that fixes a gap removes its entry.
	OptOuts map[Gap]string
	// Forge is the forge's registry name.
	Forge string
	// Parallel runs the cases in parallel, except one that captures the
	// standard logger.
	Parallel bool
}

// runs reports whether h runs the cases of gap g.
func (h Harness) runs(g Gap) bool {
	_, ok := h.OptOuts[g]
	return !ok
}

var (
	errNotRegular = errors.New("not a regular file")
	issueRef      = regexp.MustCompile(`#[0-9]+`)
)

type contractCase struct {
	run  func(t *testing.T, h Harness)
	name string
	gap  Gap
	// capturesLog marks a case that swaps the standard logger's output,
	// so it never runs in parallel.
	capturesLog bool
}

var contractCases = []contractCase{
	{name: "local path holds the listed files and Close removes it", run: testLocalSnapshot, gap: GapLocalSnapshot},
	{name: "files come from the commit resolved at InitRepo", run: testPinnedCommit},
	{name: "first listed commit is the one resolved at InitRepo", run: testFirstListedCommit},
	{name: "path traversal entry aborts extraction", run: testPathTraversal},
	{name: "link entries are not written as links", run: testLinkEntries},
	{name: "nothing is written through a symlinked directory", run: testWriteThroughSymlink},
	{name: "credential is dropped on a cross-origin archive redirect", run: testCrossOriginRedirect},
	{
		name: "archive not found on a repository with commits is an error", run: testArchiveNotFound,
		gap: GapDownloadFailures,
	},
	{
		name: "repository with no commits lists no files, quietly", run: testNoCommits,
		gap: GapDownloadFailures, capturesLog: true,
	},
	{name: "other archive status is an error", run: testArchiveStatus, gap: GapDownloadFailures},
	{name: "corrupted or truncated archive is an error", run: testBrokenArchive, gap: GapDownloadFailures},
}

// Run runs the client contract suite against h's client.
func Run(t *testing.T, h Harness) {
	t.Helper()
	if !slices.Contains(RemoteForges, h.Forge) {
		t.Fatalf("forge %q is not in RemoteForges", h.Forge)
	}
	for g, issue := range h.OptOuts {
		if g != GapLocalSnapshot && g != GapDownloadFailures {
			t.Fatalf("opt-out of unknown gap %q", g)
		}
		if !issueRef.MatchString(issue) {
			t.Fatalf("opt-out of %s names %q, want the issue tracking its fix, such as #5558", g, issue)
		}
	}
	for _, c := range contractCases {
		t.Run(c.name, func(t *testing.T) {
			if c.gap != "" && !h.runs(c.gap) {
				t.Skipf("%s opts out of the %s cases, tracked in %s", h.Forge, c.gap, h.OptOuts[c.gap])
			}
			if h.Parallel && !c.capturesLog {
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

func testFirstListedCommit(t *testing.T, h Harness) {
	t.Helper()
	srv, c := start(t, h, []Entry{{Name: readme, Body: pinnedBody}})
	pinned := srv.Head()
	// A push lands between InitRepo, which resolved HEAD, and the listing.
	srv.Push([]Entry{{Name: readme, Body: pushedBody}})

	commits, err := c.ListCommits()
	if err != nil {
		t.Fatalf("ListCommits: %v", err)
	}
	if len(commits) == 0 {
		t.Fatal("ListCommits() listed no commits")
	}
	if got := commits[0].SHA; got != pinned {
		t.Errorf("first listed commit = %s, want %s resolved at InitRepo", got, pinned)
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
	if h.runs(GapLocalSnapshot) {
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

// checkSetupFails fails unless every file and local path accessor of c
// returns the download failure. A file reader that fails only because the
// file is missing has not reported it.
func checkSetupFails(t *testing.T, h Harness, c clients.RepoClient) {
	t.Helper()
	if files, err := listAll(c); err == nil {
		t.Errorf("ListFiles() = %q, nil error; want the download failure", files)
	}
	r, err := c.GetFileReader(readme)
	switch {
	case err == nil:
		r.Close()
		t.Errorf("GetFileReader(%s): nil error, want the download failure", readme)
	case errors.Is(err, fs.ErrNotExist):
		t.Errorf("GetFileReader(%s): %v; want the download failure, not a missing file", readme, err)
	}
	if h.runs(GapLocalSnapshot) {
		if path, err := c.LocalPath(); err == nil {
			t.Errorf("LocalPath() = %q, nil error; want the download failure", path)
		}
	}
}

func testArchiveNotFound(t *testing.T, h Harness) {
	t.Helper()
	for _, status := range []int{http.StatusNotFound, http.StatusBadRequest} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			srv := NewServer(t, []Entry{{Name: readme, Body: readmeBody}})
			c := initClient(t, h, srv)
			srv.FailArchives(status)
			checkSetupFails(t, h, c)
		})
	}
}

func testNoCommits(t *testing.T, h Harness) {
	t.Helper()
	var logged bytes.Buffer
	out, flags, prefix := log.Writer(), log.Flags(), log.Prefix()
	log.SetOutput(&logged)
	log.SetFlags(0)
	log.SetPrefix("")
	t.Cleanup(func() {
		log.SetOutput(out)
		log.SetFlags(flags)
		log.SetPrefix(prefix)
	})

	c := initClient(t, h, NewEmptyServer(t))
	files, err := listAll(c)
	if err != nil {
		t.Errorf("ListFiles: %v, want no error for a repository with no commits", err)
	}
	if len(files) != 0 {
		t.Errorf("ListFiles() = %q, want no files", files)
	}
	if logged.Len() != 0 {
		t.Errorf("logged %q, want nothing for a repository with no commits", logged.String())
	}
}

func testArchiveStatus(t *testing.T, h Harness) {
	t.Helper()
	for _, status := range []int{
		http.StatusForbidden, http.StatusTooManyRequests,
		http.StatusInternalServerError, http.StatusServiceUnavailable,
	} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			srv := NewServer(t, []Entry{{Name: readme, Body: readmeBody}})
			c := initClient(t, h, srv)
			srv.FailArchives(status)
			checkSetupFails(t, h, c)
		})
	}
}

func testBrokenArchive(t *testing.T, h Harness) {
	t.Helper()
	for name, f := range map[string]Fault{
		"not an archive": NotAnArchive,
		"truncated":      Truncated,
		"dropped":        Dropped,
	} {
		t.Run(name, func(t *testing.T) {
			srv := NewServer(t, []Entry{
				{Name: readme, Body: strings.Repeat(readmeBody, 512)},
				{Name: "dir/file.txt", Body: strings.Repeat("file", 512)},
			})
			c := initClient(t, h, srv)
			srv.BreakArchives(f)
			checkSetupFails(t, h, c)
		})
	}
}
