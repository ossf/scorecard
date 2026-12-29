// Copyright 2022 OpenSSF Scorecard Authors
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

package checker

import (
	"context"
	"fmt"

	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/clients/localdir"
	"github.com/ossf/scorecard/v5/clients/ossfuzz"
	"github.com/ossf/scorecard/v5/internal/forge"
	"github.com/ossf/scorecard/v5/internal/packageclient"
	"github.com/ossf/scorecard/v5/log"
)

// GetClients returns a list of clients for running scorecard checks.
// TODO(repo): Pass a `http.RoundTripper` here.
func GetClients(ctx context.Context, repoURI, localURI string, logger *log.Logger) (
	clients.Repo, // repo
	clients.RepoClient, // repoClient
	clients.RepoClient, // ossFuzzClient
	clients.CIIBestPracticesClient, // ciiClient
	clients.VulnerabilitiesClient, // vulnClient
	packageclient.ProjectPackageClient, // projectClient
	error,
) {
	var repo clients.Repo
	var makeRepoError error

	if localURI != "" {
		localRepo, errLocal := localdir.MakeLocalDirRepo(localURI)
		var retErr error
		if errLocal != nil {
			retErr = fmt.Errorf("getting local directory client: %w", errLocal)
		}
		return localRepo, /*repo*/
			localdir.CreateLocalDirClient(ctx, logger), /*repoClient*/
			nil, /*ossFuzzClient*/
			nil, /*ciiClient*/
			clients.DefaultVulnerabilitiesClient(), /*vulnClient*/
			nil,
			retErr
	}

	repo, makeRepoError = forge.Resolve(repoURI)
	if makeRepoError != nil {
		return repo,
			nil,
			nil,
			nil,
			nil,
			packageclient.CreateDepsDevClient(),
			fmt.Errorf("error making repo: %w", makeRepoError)
	}
	entry, err := forge.ForType(repo.Type())
	if err != nil {
		return repo, nil, nil, nil, nil, packageclient.CreateDepsDevClient(), fmt.Errorf("getting forge: %w", err)
	}
	repoClient, err := entry.NewClient(ctx, repo, forge.ClientOptions{Logger: logger})
	if err != nil {
		return repo, nil, nil, nil, nil, packageclient.CreateDepsDevClient(), fmt.Errorf("creating repo client: %w", err)
	}

	return repo, /*repo*/
		repoClient, /*repoClient*/
		ossfuzz.CreateOSSFuzzClient(ossfuzz.StatusURL), /*ossFuzzClient*/
		clients.DefaultCIIBestPracticesClient(), /*ciiClient*/
		clients.DefaultVulnerabilitiesClient(), /*vulnClient*/
		packageclient.CreateDepsDevClient(),
		nil
}
