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

package gitlabrepo

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go"

	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
)

const testPinnedSHA = "0123456789abcdef0123456789abcdef01234567"

func TestResolveHead(t *testing.T) {
	t.Parallel()
	tests := []struct {
		wantErr error
		name    string
		branch  string
		want    string
		status  int
	}{
		{name: "branch head", branch: "main", status: http.StatusOK, want: testPinnedSHA},
		{name: "missing branch", branch: "main", status: http.StatusNotFound},
		{name: "no default branch", branch: ""},
		{name: "server error", branch: "main", status: http.StatusInternalServerError, wantErr: sce.ErrRepoUnreachable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v4/projects/123/repository/branches/main" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				if tt.status == http.StatusOK {
					fmt.Fprintf(w, `{"name":"main","commit":{"id":%q}}`, testPinnedSHA)
				}
			}))
			t.Cleanup(srv.Close)
			gl, err := gitlab.NewClient("", gitlab.WithBaseURL(srv.URL), gitlab.WithoutRetries())
			if err != nil {
				t.Fatal(err)
			}
			client := &Client{glClient: gl}

			got, err := client.resolveHead("123", tt.branch)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("resolveHead() error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("resolveHead() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFileRef(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		want string
		repo Repo
	}{
		{name: "HEAD pinned", repo: Repo{commitSHA: clients.HeadSHA, pinnedSHA: testPinnedSHA}, want: testPinnedSHA},
		{name: "HEAD unpinned", repo: Repo{commitSHA: clients.HeadSHA}, want: clients.HeadSHA},
		{name: "specific commit", repo: Repo{commitSHA: testPinnedSHA}, want: testPinnedSHA},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.repo.fileRef(); got != tt.want {
				t.Errorf("fileRef() = %q, want %q", got, tt.want)
			}
		})
	}
}
