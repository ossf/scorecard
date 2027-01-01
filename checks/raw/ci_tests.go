// Copyright 2022 OpenSSF Scorecard Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package raw

import (
	"errors"
	"fmt"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
)

func CITests(c clients.RepoClient) (checker.CITestData, error) {
	commits, err := c.ListCommits()
	if err != nil {
		e := sce.WithMessage(
			sce.ErrScorecardInternal,
			fmt.Sprintf("RepoClient.ListCommits: %v", err),
		)
		return checker.CITestData{}, e
	}

	runs := make(map[string][]clients.CheckRun)
	commitStatuses := make(map[string][]clients.Status)
	prNos := make(map[string]int)

	for i := range commits {
		pr := &commits[i].AssociatedMergeRequest

		if pr.MergedAt.IsZero() {
			continue
		}

		prNos[pr.HeadSHA] = pr.Number

		// HeadSHA is the last commit before the merge. if squashing enabled,
		// multiple commit SHAs will map to a single HeadSHA
		if len(runs[pr.HeadSHA]) == 0 {
			crs, err := c.ListCheckRunsForRef(pr.HeadSHA)
			if err != nil {
				return checker.CITestData{}, sce.WithMessage(
					sce.ErrScorecardInternal,
					fmt.Sprintf("Client.Repositories.ListCheckRunsForRef: %v", err),
				)
			}

			runs[pr.HeadSHA] = crs
		}

		statuses, err := c.ListStatuses(pr.HeadSHA)
		if err != nil {
			return checker.CITestData{}, sce.WithMessage(
				sce.ErrScorecardInternal,
				fmt.Sprintf("Client.Repositories.ListStatuses: %v", err),
			)
		}

		commitStatuses[pr.HeadSHA] = append(commitStatuses[pr.HeadSHA], statuses...)
	}

	// If no commits have an associated merged pull request (e.g., repositories
	// that merge PRs via local rebase or cherry-pick and push directly), fall
	// back to checking CI runs and statuses on the commits themselves.
	if len(runs) == 0 {
		return ciTestsFromCommits(c, commits)
	}

	return collateCIInfo(runs, commitStatuses, prNos), nil
}

func ciTestsFromCommits(c clients.RepoClient, commits []clients.Commit) (checker.CITestData, error) {
	runs := make(map[string][]clients.CheckRun)
	commitStatuses := make(map[string][]clients.Status)
	checkRunsSupported := true
	statusesSupported := true
	hasCI := false

	for i := range commits {
		sha := commits[i].SHA
		if sha == "" {
			continue
		}
		if _, seen := runs[sha]; seen {
			continue
		}

		var crs []clients.CheckRun
		if checkRunsSupported {
			var err error
			crs, checkRunsSupported, err = fetchCommitCheckRuns(c, sha)
			if err != nil {
				return checker.CITestData{}, err
			}
		}

		var statuses []clients.Status
		if statusesSupported {
			var err error
			statuses, statusesSupported, err = fetchCommitStatuses(c, sha)
			if err != nil {
				return checker.CITestData{}, err
			}
		}

		if !checkRunsSupported && !statusesSupported {
			return checker.CITestData{CIInfo: []checker.RevisionCIInfo{}}, nil
		}

		runs[sha] = crs
		commitStatuses[sha] = statuses

		if len(crs) > 0 || len(statuses) > 0 {
			hasCI = true
		}
	}

	if !hasCI {
		return checker.CITestData{CIInfo: []checker.RevisionCIInfo{}}, nil
	}

	return collateCIInfo(runs, commitStatuses, nil), nil
}

func fetchCommitCheckRuns(c clients.RepoClient, sha string) ([]clients.CheckRun, bool, error) {
	crs, err := c.ListCheckRunsForRef(sha)
	if err == nil {
		return crs, true, nil
	}
	if errors.Is(err, clients.ErrUnsupportedFeature) {
		return nil, false, nil
	}
	return nil, true, sce.WithMessage(
		sce.ErrScorecardInternal,
		fmt.Sprintf("Client.Repositories.ListCheckRunsForRef: %v", err),
	)
}

func fetchCommitStatuses(c clients.RepoClient, sha string) ([]clients.Status, bool, error) {
	statuses, err := c.ListStatuses(sha)
	if err == nil {
		return statuses, true, nil
	}
	if errors.Is(err, clients.ErrUnsupportedFeature) {
		return nil, false, nil
	}
	return nil, true, sce.WithMessage(
		sce.ErrScorecardInternal,
		fmt.Sprintf("Client.Repositories.ListStatuses: %v", err),
	)
}

func collateCIInfo(
	runs map[string][]clients.CheckRun,
	commitStatuses map[string][]clients.Status,
	prNos map[string]int,
) checker.CITestData {
	infos := make([]checker.RevisionCIInfo, 0, len(runs))
	for headsha, crs := range runs {
		infos = append(infos, checker.RevisionCIInfo{
			HeadSHA:           headsha,
			CheckRuns:         crs,
			Statuses:          commitStatuses[headsha],
			PullRequestNumber: prNos[headsha],
		})
	}
	return checker.CITestData{CIInfo: infos}
}
