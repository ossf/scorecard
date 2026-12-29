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
	"testing"

	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/internal/forgetest"
)

// TestClientContract is not parallel: the harness sets GL_HOST and
// GITLAB_AUTH_TOKEN, and the suite captures the standard logger in one
// case.
func TestClientContract(t *testing.T) {
	forgetest.Run(t, forgetest.Harness{
		Forge: "GitLab",
		OptOuts: map[forgetest.Gap]string{
			// LocalPath returns "" today; #5489 fixes it.
			forgetest.GapLocalSnapshot:    "#5056, fixed by #5489",
			forgetest.GapDownloadFailures: "#5574",
		},
		NewClient: func(t *testing.T, srv *forgetest.Server) (clients.RepoClient, clients.Repo) {
			t.Helper()
			// The token is sent only to GL_HOST, and parsing accepts a host
			// without "gitlab." only when it is GL_HOST.
			t.Setenv("GL_HOST", srv.Host())
			t.Setenv("GITLAB_AUTH_TOKEN", "token")
			repo, err := MakeGitlabRepo("https://" + srv.Host() + "/" + forgetest.Owner + "/" + forgetest.Repo)
			if err != nil {
				t.Fatal(err)
			}
			// CreateGitlabClient passes https:// and the repository host.
			c, err := newClient(t.Context(), tokenForHost(repo.Host()), srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			c.tarball.baseURL = srv.URL
			return c, repo
		},
	})
}
