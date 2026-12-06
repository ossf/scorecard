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
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ossf/scorecard/v5/clients"
)

func TestClientBasicOperations(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/repos/owner/repo":
			_, _ = w.Write([]byte(`{"archived":false,"default_branch":"main","created_at":"2024-01-01T00:00:00Z"}`))
		case "/api/v1/repos/owner/repo/branches/main":
			_, _ = w.Write([]byte(`{"name":"main","protected":true}`))
		case "/api/v1/repos/owner/repo/git/trees/main":
			_, _ = w.Write([]byte(`{"tree":[{"path":"README.md","type":"blob"},{"path":"src","type":"tree"}]}`))
		case "/api/v1/repos/owner/repo/raw/README.md":
			_, _ = w.Write([]byte("# hello"))
		case "/api/v1/repos/owner/repo/languages":
			_, _ = w.Write([]byte(`{"Go":1000}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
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
	if len(files) != 1 || files[0] != "README.md" {
		t.Errorf("ListFiles() = %v, want [README.md]", files)
	}

	rc, err := client.GetFileReader("README.md")
	if err != nil {
		t.Fatalf("GetFileReader() error = %v", err)
	}
	defer rc.Close()
	data, _ := io.ReadAll(rc)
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
