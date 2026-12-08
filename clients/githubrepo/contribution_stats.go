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
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/google/go-github/v82/github"
	"github.com/shurcooL/githubv4"

	"github.com/ossf/scorecard/v5/clients"
)

const contributionLimit = 5

type contributionStatsHandler struct {
	err  error
	data clients.ContributionStats
	once sync.Once
}

// GetContributionStats collects and caches default-branch aggregates for this scan.
func (client *Client) GetContributionStats() (clients.ContributionStats, error) {
	client.contributionStats.once.Do(func() {
		client.contributionStats.data, client.contributionStats.err = client.collectContributionStats()
	})
	return client.contributionStats.data, client.contributionStats.err
}

func (client *Client) collectContributionStats() (clients.ContributionStats, error) {
	var result clients.ContributionStats
	if !strings.EqualFold(client.repourl.commitSHA, clients.HeadSHA) {
		return result, fmt.Errorf("%w: contribution aggregates require default-branch HEAD", clients.ErrUnsupportedFeature)
	}
	var query struct {
		Repository struct {
			DefaultBranchRef *struct {
				Target struct {
					Commit struct {
						OID     githubv4.GitObjectID
						History struct{ TotalCount int }
					} `graphql:"... on Commit"`
				}
			}
		} `graphql:"repository(owner: $aggregateOwner, name: $aggregateName)"`
	}
	vars := map[string]interface{}{
		"aggregateOwner": githubv4.String(client.repourl.owner),
		"aggregateName":  githubv4.String(client.repourl.repo),
	}
	if err := client.graphClient.client.Query(client.ctx, &query, vars); err != nil {
		return result, fmt.Errorf("GitHub default-branch contribution total: %w", err)
	}
	result.Available = true
	if query.Repository.DefaultBranchRef == nil {
		return result, nil
	}
	commit := query.Repository.DefaultBranchRef.Target.Commit
	result.Revision = string(commit.OID)
	result.TotalCommits = commit.History.TotalCount
	contributors, response, err := client.repoClient.Repositories.ListContributors(
		client.ctx, client.repourl.owner, client.repourl.repo,
		&github.ListContributorsOptions{Anon: "1", ListOptions: github.ListOptions{PerPage: contributionLimit}},
	)
	if err != nil {
		return result, fmt.Errorf("GitHub ranked contribution counts: %w", err)
	}
	result.Truncated = response != nil && response.NextPage != 0
	for _, contributor := range contributors {
		identity := strings.ToLower(contributor.GetLogin())
		// Account IDs survive renames. Login is the fallback when the ID is absent.
		// Anonymous email and name fields cannot establish GitHub account identity.
		if contributor.GetID() != 0 {
			identity = fmt.Sprintf("id:%d", contributor.GetID())
		}
		result.Contributors = append(result.Contributors, clients.ContributionCount{
			Name: strings.ToLower(contributor.GetLogin()), Identity: identity, Contributions: contributor.GetContributions(),
		})
	}
	return result, nil
}

// GetRemoteFileReader reads an annotation at the aggregate revision without a checkout.
func (client *Client) GetRemoteFileReader(filename, revision string) (io.ReadCloser, error) {
	file, _, _, err := client.repoClient.Repositories.GetContents(client.ctx,
		client.repourl.owner, client.repourl.repo, filename, &github.RepositoryContentGetOptions{Ref: revision})
	if err != nil {
		return nil, fmt.Errorf("GitHub annotation %s: %w", filename, err)
	}
	if file == nil {
		return nil, fmt.Errorf("%w: annotation is not a file", clients.ErrUnsupportedFeature)
	}
	content, err := file.GetContent()
	if err != nil {
		return nil, fmt.Errorf("decode GitHub annotation %s: %w", filename, err)
	}
	return io.NopCloser(strings.NewReader(content)), nil
}
