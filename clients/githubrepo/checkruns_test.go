// Copyright 2023 OpenSSF Scorecard Authors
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
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/shurcooL/githubv4"

	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
)

func Test_init_clearsErr(t *testing.T) {
	t.Parallel()
	handler := &checkrunsHandler{errSetup: sce.ErrScorecardInternal}
	handler.init(t.Context(), nil, 0)
	if handler.errSetup != nil {
		t.Errorf("expected nil error, got %v", handler.errSetup)
	}
}

func Test_parseCheckRuns_commitsAndPRs(t *testing.T) {
	t.Parallel()

	var data checkRunsGraphqlData
	node := struct {
		Oid         githubv4.GitObjectID
		CheckSuites struct {
			Nodes []checkSuiteNode
		} `graphql:"checkSuites(first: $checksToAnalyze)"`
		AssociatedPullRequests struct {
			Nodes []struct {
				HeadRefOid githubv4.String
				Commits    struct {
					Nodes []struct {
						Commit struct {
							CheckSuites struct {
								Nodes []checkSuiteNode
							} `graphql:"checkSuites(first: $checksToAnalyze)"`
						}
					}
				} `graphql:"commits(last:1)"`
			}
		} `graphql:"associatedPullRequests(first: $pullRequestsToAnalyze)"`
	}{
		Oid: "commit-sha-1",
	}
	node.CheckSuites.Nodes = []checkSuiteNode{
		{
			App:        struct{ Slug githubv4.String }{Slug: "github-actions"},
			Conclusion: githubv4.CheckConclusionStateSuccess,
			Status:     githubv4.CheckStatusStateCompleted,
		},
	}

	emptyNode := node
	emptyNode.Oid = "commit-sha-2"
	emptyNode.CheckSuites.Nodes = nil

	// Merge commit with an associated PR whose HeadRefOid also appears later in
	// History.Nodes: the PR entry must not be overwritten by the commit entry.
	mergeNode := emptyNode
	mergeNode.Oid = "merge-sha"
	mergeNode.AssociatedPullRequests.Nodes = []struct {
		HeadRefOid githubv4.String
		Commits    struct {
			Nodes []struct {
				Commit struct {
					CheckSuites struct {
						Nodes []checkSuiteNode
					} `graphql:"checkSuites(first: $checksToAnalyze)"`
				}
			}
		} `graphql:"commits(last:1)"`
	}{
		{
			HeadRefOid: "pr-head-sha",
			Commits: struct {
				Nodes []struct {
					Commit struct {
						CheckSuites struct {
							Nodes []checkSuiteNode
						} `graphql:"checkSuites(first: $checksToAnalyze)"`
					}
				}
			}{
				Nodes: []struct {
					Commit struct {
						CheckSuites struct {
							Nodes []checkSuiteNode
						} `graphql:"checkSuites(first: $checksToAnalyze)"`
					}
				}{
					{
						Commit: struct {
							CheckSuites struct {
								Nodes []checkSuiteNode
							} `graphql:"checkSuites(first: $checksToAnalyze)"`
						}{
							CheckSuites: struct {
								Nodes []checkSuiteNode
							}{
								Nodes: []checkSuiteNode{
									{
										App:        struct{ Slug githubv4.String }{Slug: "e2e"},
										Conclusion: githubv4.CheckConclusionStateSuccess,
										Status:     githubv4.CheckStatusStateCompleted,
									},
								},
							},
						},
					},
				},
			},
		},
	}

	parentNode := emptyNode
	parentNode.Oid = "pr-head-sha"

	data.Repository.Object.Commit.History.Nodes = append(
		data.Repository.Object.Commit.History.Nodes,
		node,
		emptyNode,
		mergeNode,
		parentNode,
	)

	got := parseCheckRuns(&data)
	want := checkRunsByRef{
		"commit-sha-1": {
			{
				Status:     "completed",
				Conclusion: "success",
				App:        clients.CheckRunApp{Slug: "github-actions"},
			},
		},
		"commit-sha-2": nil,
		"merge-sha":    nil,
		"pr-head-sha": {
			{
				Status:     "completed",
				Conclusion: "success",
				App:        clients.CheckRunApp{Slug: "e2e"},
			},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("parseCheckRuns() mismatch (-want +got):\n%s", diff)
	}
}
