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

package gitearepo

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ossf/scorecard/v5/clients"
)

func writeJSON(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatalf("w.Write() error = %v", err)
	}
}

// makeTestArchive returns a gzip-compressed tar with one top-level directory.
func makeTestArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name:     "repo-main/" + name,
			Mode:     0o644,
			Size:     int64(len(body)),
			Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatalf("writing tar header for %s: %v", name, err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("closing tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("closing gzip: %v", err)
	}
	return buf.Bytes()
}

func newTestGiteaServer(t *testing.T) *httptest.Server {
	t.Helper()
	archive := makeTestArchive(t, map[string]string{
		"README.md":           "# hello",
		"src/nested/file.txt": "nested",
		"empty.txt":           "",
	})
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/repos/owner/repo":
			writeJSON(t, w, `{"archived":false,"default_branch":"main","created_at":"2024-01-01T00:00:00Z"}`)
		case "/api/v1/repos/owner/repo/branches/main":
			writeJSON(t, w, `{"name":"main","protected":true,"commit":{"id":"abc123"}}`)
		case "/api/v1/repos/owner/repo/git/trees/main":
			writeJSON(t, w, `{"tree":[{"path":"README.md","type":"blob"},{"path":"src","type":"tree"}]}`)
		case "/api/v1/repos/owner/repo/raw/README.md":
			writeJSON(t, w, "# hello")
		case "/api/v1/repos/owner/repo/languages":
			writeJSON(t, w, `{"Go":1000}`)
		case "/api/v1/repos/owner/repo/commits":
			writeJSON(t, w, `[{"sha":"abc123","commit":{"message":"init","committer":{"date":"2024-01-01T00:00:00Z","name":"alice"}},"author":{"login":"alice","id":1}}]`)
		case "/api/v1/repos/owner/repo/issues":
			writeJSON(t, w, `[{"number":1,"state":"open","created_at":"2024-01-02T00:00:00Z","user":{"login":"bob","id":2}}]`)
		case "/api/v1/repos/owner/repo/releases":
			writeJSON(t, w, `[{"tag_name":"v1.0.0","target_commitish":"main","url":"https://codeberg.org/owner/repo/releases/tag/v1.0.0","assets":[{"name":"bin","browser_download_url":"https://example.com/bin"}]}]`)
		case "/api/v1/repos/owner/repo/collaborators":
			writeJSON(t, w, `[{"id":1,"login":"alice"}]`)
		case "/api/v1/repos/owner/repo/actions/runs":
			writeJSON(t, w, `{"workflow_runs":[{"html_url":"https://example.com/run/1","head_sha":"abc123","status":"completed","conclusion":"success"}]}`)
		case "/api/v1/repos/owner/repo/commits/abc123/statuses":
			writeJSON(t, w, `[{"context":"ci","status":"success","target_url":"https://example.com/ci"}]`)
		case "/api/v1/repos/owner/repo/hooks":
			writeJSON(t, w, `[{"id":10,"active":true}]`)
		case "/api/v1/repos/owner/repo/archive/abc123.tar.gz":
			w.Header().Set("Content-Type", "application/gzip")
			if _, err := w.Write(archive); err != nil {
				t.Fatalf("writing archive: %v", err)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestClientBasicOperations(t *testing.T) {
	t.Parallel()

	srv := newTestGiteaServer(t)
	defer srv.Close()

	client, err := CreateGiteaClient(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("CreateGiteaClient() error = %v", err)
	}
	defer client.Close()

	repo, err := MakeGiteaRepo("https://codeberg.org/owner/repo")
	if err != nil {
		t.Fatalf("MakeGiteaRepo() error = %v", err)
	}

	if err := client.InitRepo(repo, clients.HeadSHA, 0); err != nil {
		t.Fatalf("InitRepo() error = %v", err)
	}

	if got := client.URI(); got != "codeberg.org/owner/repo" {
		t.Errorf("URI() = %q, want codeberg.org/owner/repo", got)
	}

	if createdAt, err := client.GetCreatedAt(); err != nil || createdAt.IsZero() {
		t.Errorf("GetCreatedAt() = %v, %v; want non-zero, nil", createdAt, err)
	}

	archived, err := client.IsArchived()
	if err != nil || archived {
		t.Errorf("IsArchived() = %v, %v; want false, nil", archived, err)
	}

	branch, err := client.GetDefaultBranch()
	if err != nil {
		t.Fatalf("GetDefaultBranch() error = %v", err)
	}
	if branch.Protected == nil || !*branch.Protected {
		t.Errorf("expected default branch to be protected")
	}

	files, err := client.ListFiles(func(string) (bool, error) { return true, nil })
	if err != nil {
		t.Fatalf("ListFiles() error = %v", err)
	}
	if len(files) != 3 || files[0] != "README.md" || files[1] != "empty.txt" || files[2] != "src/nested/file.txt" {
		t.Errorf("ListFiles() = %v, want [README.md empty.txt src/nested/file.txt]", files)
	}

	rc, err := client.GetFileReader("README.md")
	if err != nil {
		t.Fatalf("GetFileReader() error = %v", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("io.ReadAll() error = %v", err)
	}
	if string(data) != "# hello" {
		t.Errorf("GetFileReader() = %q, want %q", string(data), "# hello")
	}

	langs, err := client.ListProgrammingLanguages()
	if err != nil {
		t.Fatalf("ListProgrammingLanguages() error = %v", err)
	}
	if len(langs) != 1 || langs[0].Name != "Go" {
		t.Errorf("ListProgrammingLanguages() = %v, want [Go]", langs)
	}
}

func TestClientMetadataAndActions(t *testing.T) {
	t.Parallel()

	srv := newTestGiteaServer(t)
	defer srv.Close()

	client, err := CreateGiteaClient(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("CreateGiteaClient() error = %v", err)
	}
	defer client.Close()

	repo, err := MakeGiteaRepo("https://codeberg.org/owner/repo")
	if err != nil {
		t.Fatalf("MakeGiteaRepo() error = %v", err)
	}
	if err := client.InitRepo(repo, clients.HeadSHA, 0); err != nil {
		t.Fatalf("InitRepo() error = %v", err)
	}

	commits, err := client.ListCommits()
	if err != nil || len(commits) != 1 || commits[0].SHA != "abc123" {
		t.Errorf("ListCommits() = %v, %v", commits, err)
	}

	issues, err := client.ListIssues()
	if err != nil || len(issues) != 1 {
		t.Errorf("ListIssues() = %v, %v", issues, err)
	}

	releases, err := client.ListReleases()
	if err != nil || len(releases) != 1 || releases[0].TagName != "v1.0.0" {
		t.Errorf("ListReleases() = %v, %v", releases, err)
	}

	if immutable, err := client.IsReleaseImmutable("owner", "repo", "v1.0.0"); !errors.Is(err, clients.ErrUnsupportedFeature) {
		t.Errorf("IsReleaseImmutable() = %v, %v; want ErrUnsupportedFeature", immutable, err)
	}

	_, err = client.ListContributors()
	if !errors.Is(err, clients.ErrUnsupportedFeature) {
		t.Errorf("ListContributors() error = %v, want %v", err, clients.ErrUnsupportedFeature)
	}

	runs, err := client.ListSuccessfulWorkflowRuns("")
	if err != nil || len(runs) != 1 {
		t.Errorf("ListSuccessfulWorkflowRuns() = %v, %v", runs, err)
	}

	statuses, err := client.ListStatuses("abc123")
	if err != nil || len(statuses) != 1 || statuses[0].Context != "ci" {
		t.Errorf("ListStatuses() = %v, %v", statuses, err)
	}

	_, err = client.ListWebhooks()
	if !errors.Is(err, clients.ErrUnsupportedFeature) {
		t.Errorf("ListWebhooks() error = %v, want %v", err, clients.ErrUnsupportedFeature)
	}

	path, err := client.LocalPath()
	if err != nil {
		t.Fatalf("LocalPath() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(path, "README.md")); err != nil {
		t.Errorf("LocalPath() snapshot lacks README.md: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("local path after Close: Stat error = %v, want not exist", err)
	}
	if _, err := client.GetOrgRepoClient(context.Background()); !errors.Is(err, clients.ErrUnsupportedFeature) {
		t.Errorf("GetOrgRepoClient() error = %v, want ErrUnsupportedFeature", err)
	}
	if _, err := client.ListLicenses(); !errors.Is(err, clients.ErrUnsupportedFeature) {
		t.Errorf("ListLicenses() error = %v, want ErrUnsupportedFeature", err)
	}
	if _, err := client.ListCheckRunsForRef("main"); !errors.Is(err, clients.ErrUnsupportedFeature) {
		t.Errorf("ListCheckRunsForRef() error = %v, want ErrUnsupportedFeature", err)
	}
	if _, err := client.Search(clients.SearchRequest{}); !errors.Is(err, clients.ErrUnsupportedFeature) {
		t.Errorf("Search() error = %v, want ErrUnsupportedFeature", err)
	}
	if _, err := client.SearchCommits(clients.SearchCommitsOptions{}); !errors.Is(err, clients.ErrUnsupportedFeature) {
		t.Errorf("SearchCommits() error = %v, want ErrUnsupportedFeature", err)
	}
}
