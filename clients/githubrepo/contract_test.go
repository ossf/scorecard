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

package githubrepo

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/shurcooL/githubv4"

	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/internal/forgetest"
)

//nolint:paralleltest // the suite captures log output in one case
func TestClientContract(t *testing.T) {
	forgetest.Run(t, forgetest.Harness{
		Forge: "GitHub",
		Parallel: true,
		NewClient: func(t *testing.T, srv *forgetest.Server) (clients.RepoClient, clients.Repo) {
			t.Helper()
			// The token transport stands in for the default round tripper,
			// which sets a credential on every request.
			rc, err := NewRepoClient(t.Context(), WithRoundTripper(tokenTransport{}))
			if err != nil {
				t.Fatal(err)
			}
			c, ok := rc.(*Client)
			if !ok {
				t.Fatalf("NewRepoClient returned %T", rc)
			}
			base, err := url.Parse(srv.URL + "/")
			if err != nil {
				t.Fatal(err)
			}
			c.repoClient.BaseURL = base
			c.graphClient.client = githubv4.NewEnterpriseClient(srv.URL+"/graphql",
				&http.Client{Transport: tokenTransport{}})
			repo, err := MakeGithubRepo(forgetest.Owner + "/" + forgetest.Repo)
			if err != nil {
				t.Fatal(err)
			}
			return c, repo
		},
	})
}
