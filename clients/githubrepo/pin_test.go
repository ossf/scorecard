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
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/go-github/v82/github"

	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
)

const testPinnedSHA = "0123456789abcdef0123456789abcdef01234567"

func TestResolveHead(t *testing.T) {
	t.Parallel()
	tests := []struct {
		wantErr error
		name    string
		want    string
		status  int
	}{
		{name: "branch head", status: http.StatusOK, want: testPinnedSHA},
		{name: "empty repository", status: http.StatusConflict},
		{name: "no default branch", status: http.StatusNotFound},
		{name: "server error", status: http.StatusInternalServerError, wantErr: sce.ErrRepoUnreachable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/repos/owner/repo/commits/main" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tt.status)
				if tt.status == http.StatusOK {
					if _, err := w.Write([]byte(testPinnedSHA)); err != nil {
						t.Error(err)
					}
				}
			}))
			t.Cleanup(srv.Close)
			gh := github.NewClient(srv.Client())
			base, err := url.Parse(srv.URL + "/")
			if err != nil {
				t.Fatal(err)
			}
			gh.BaseURL = base
			client := &Client{ctx: context.Background(), repoClient: gh}

			got, err := client.resolveHead("owner", "repo", "main")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("resolveHead() error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("resolveHead() = %q, want %q", got, tt.want)
			}
		})
	}
}

// A pinned client reads files and commits at the pinned commit but stays
// a HEAD client for HEAD-only operations.
func TestPinnedRepoRefs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		wantExpression string
		wantFileRef    string
		repo           Repo
	}{
		{
			name:           "HEAD pinned",
			repo:           Repo{commitSHA: clients.HeadSHA, defaultBranch: "main", pinnedSHA: testPinnedSHA},
			wantExpression: testPinnedSHA,
			wantFileRef:    testPinnedSHA,
		},
		{
			name:           "HEAD of an empty repository",
			repo:           Repo{commitSHA: clients.HeadSHA, defaultBranch: "main"},
			wantExpression: "heads/main",
			wantFileRef:    clients.HeadSHA,
		},
		{
			name:           "specific commit",
			repo:           Repo{commitSHA: testPinnedSHA, defaultBranch: "main"},
			wantExpression: testPinnedSHA,
			wantFileRef:    testPinnedSHA,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.repo.commitExpression(); got != tt.wantExpression {
				t.Errorf("commitExpression() = %q, want %q", got, tt.wantExpression)
			}
			if got := tt.repo.fileRef(); got != tt.wantFileRef {
				t.Errorf("fileRef() = %q, want %q", got, tt.wantFileRef)
			}
		})
	}
}
