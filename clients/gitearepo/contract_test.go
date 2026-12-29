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
	"testing"

	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/internal/forgetest"
)

//nolint:paralleltest // the suite captures log output in one case
func TestClientContract(t *testing.T) {
	forgetest.Run(t, forgetest.Harness{
		Forge:    "Gitea",
		Parallel: false,
		NewClient: func(t *testing.T, srv *forgetest.Server) (clients.RepoClient, clients.Repo) {
			t.Helper()
			repo, err := MakeGiteaRepo(srv.URL + "/" + forgetest.Owner + "/" + forgetest.Repo)
			if err != nil {
				t.Fatal(err)
			}
			// The host is configured so the client picks the Gitea token,
			// which also exercises the registry's host matching.
			t.Setenv("GITEA_HOST", srv.Host())
			t.Setenv("GITEA_AUTH_TOKEN", "token")
			c, err := CreateGiteaClient(t.Context(), srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			return c, repo
		},
	})
}
