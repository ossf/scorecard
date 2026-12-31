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

package gitlabrepo

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go"

	"github.com/ossf/scorecard/v5/clients"
)

type commitsHandler struct {
	glClient    *gitlab.Client
	once        *sync.Once
	errSetup    error
	repourl     *Repo
	commitsRaw  []*gitlab.Commit
	commitDepth int
}

func (handler *commitsHandler) init(repourl *Repo, commitDepth int) {
	handler.repourl = repourl
	handler.errSetup = nil
	handler.once = new(sync.Once)
	handler.commitDepth = commitDepth
}

func (handler *commitsHandler) setup() error {
	handler.once.Do(func() {
		var commits []*gitlab.Commit
		opt := gitlab.ListOptions{
			Page:    1,
			PerPage: int64(handler.commitDepth),
		}

		ref := handler.repourl.fileRef()
		for {
			c, resp, err := handler.glClient.Commits.ListCommits(handler.repourl.projectID,
				&gitlab.ListCommitsOptions{
					RefName:     &ref,
					ListOptions: opt,
				})
			if err != nil {
				handler.errSetup = fmt.Errorf("request for commits failed with %w", err)
				return
			}

			commits = append(commits, c...)

			if len(commits) >= handler.commitDepth {
				commits = commits[:handler.commitDepth]
				break
			}

			// Exit the loop when we've seen all pages.
			if resp.NextPage == 0 {
				break
			}

			// Update the page number to get the next page.
			opt.Page = resp.NextPage
		}

		handler.commitsRaw = commits
		if handler.repourl.commitSHA != clients.HeadSHA {
			//nolint:lll
			// TODO(#3193): Fix the way graphql retrieves merge details to more closely
			// line up with commits from listRawCommits
			fmt.Fprintln(os.Stderr, "Scorecard may be missing merge requests when running on non-HEAD of a GitLab repo. Code-Review scores may be lower.")
		}
	})

	return handler.errSetup
}

func (handler *commitsHandler) listRawCommits() ([]*gitlab.Commit, error) {
	if err := handler.setup(); err != nil {
		return nil, fmt.Errorf("error during commitsHandler.setup: %w", err)
	}

	return handler.commitsRaw, nil
}

// zip combines Commit information from the GitLab REST API with MergeRequests
// information from the GitLab GraphQL API. The REST API doesn't provide any way to
// get from Commits -> MRs that they were part of or vice-versa (MRs -> commits they
// contain), except through a separate API call. Instead of calling the REST API
// len(commits) times to get the associated MR, we make 3 calls (2 REST, 1 GraphQL).
func (handler *commitsHandler) zip(commitsRaw []*gitlab.Commit, data graphqlData) []clients.Commit {
	commitToMRIID := make(map[string]string)      // which mr does a commit belong to?
	mergeCommitToMRIID := make(map[string]string) // which mr does a merge commit close?
	for i := range data.Project.MergeRequests.Nodes {
		mr := data.Project.MergeRequests.Nodes[i]
		for _, commit := range mr.Commits.Nodes {
			commitToMRIID[commit.SHA] = mr.IID
		}
		commitToMRIID[mr.MergeCommitSHA] = mr.IID
		if mr.MergeCommitSHA != "" {
			mergeCommitToMRIID[mr.MergeCommitSHA] = mr.IID
		}
	}

	// With squash on merge, the default branch gets the MR's merge commit and a
	// separate squash commit. GraphQL doesn't expose the squash commit SHA, and
	// it usually isn't in the MR's commit list, so link it through the merge
	// commit's non-first parents instead.
	for _, cRaw := range commitsRaw {
		mrIID, ok := mergeCommitToMRIID[cRaw.ID]
		if !ok || len(cRaw.ParentIDs) < 2 {
			continue
		}
		for _, parent := range cRaw.ParentIDs[1:] {
			if _, linked := commitToMRIID[parent]; !linked {
				commitToMRIID[parent] = mrIID
			}
		}
	}

	iidToMr := make(map[string]clients.PullRequest)
	for i := range data.Project.MergeRequests.Nodes {
		mr := data.Project.MergeRequests.Nodes[i]
		// Two GitLab APIs for reviews (reviews vs. approvals)
		// Use a map to consolidate results from both APIs by the user ID who performed review
		reviews := make(map[string]clients.Review)
		for _, reviewer := range mr.Reviewers.Nodes {
			reviews[reviewer.Username] = clients.Review{
				Author: &clients.User{Login: reviewer.Username},
				State:  "COMMENTED",
			}
		}

		if fmt.Sprintf("%v", mr.IID) != mr.IID {
			continue
		}

		// Check approvers
		for _, approver := range mr.Approvers.Nodes {
			reviews[approver.Username] = clients.Review{
				Author: &clients.User{Login: approver.Username},
				State:  "APPROVED",
			}
			break
		}

		// Check reviewers (sometimes unofficial approvals end up here)
		for _, reviewer := range mr.Reviewers.Nodes {
			if reviewer.MergeRequestInteraction.ReviewState != "REVIEWED" {
				continue
			}
			reviews[reviewer.Username] = clients.Review{
				Author: &clients.User{Login: reviewer.Username},
				State:  "APPROVED",
			}
			break
		}

		vals := []clients.Review{}
		for _, v := range reviews {
			vals = append(vals, v)
		}

		var mrno int
		mrno, err := strconv.Atoi(mr.IID)
		if err != nil {
			mrno = mr.ID.ID
		}

		iidToMr[mr.IID] = clients.PullRequest{
			Number:   mrno,
			MergedAt: mr.MergedAt,
			HeadSHA:  mr.MergeCommitSHA,
			Author:   clients.User{Login: mr.Author.Username, ID: int64(mr.Author.ID.ID)},
			Reviews:  vals,
			MergedBy: clients.User{Login: mr.MergedBy.Username, ID: int64(mr.MergedBy.ID.ID)},
		}
	}

	// Associate Merge Requests with Commits based on the GitLab Merge Request IID
	commits := []clients.Commit{}
	for _, cRaw := range commitsRaw {
		// Get IID of Merge Request that this commit was merged as part of
		mrIID := commitToMRIID[cRaw.ID]
		associatedMr := iidToMr[mrIID]

		commits = append(commits,
			clients.Commit{
				CommittedDate:          *cRaw.CommittedDate,
				Message:                cRaw.Message,
				SHA:                    cRaw.ID,
				AssociatedMergeRequest: associatedMr,
			})
	}

	return commits
}

// Expected email form: <firstname>.<lastname>@<namespace>.com.
func parseEmailToName(email string) string {
	if strings.Contains(email, ".") {
		s := strings.Split(email, ".")
		firstName := s[0]
		lastName := strings.Split(s[1], "@")[0]
		return firstName + " " + lastName
	}
	return email
}
