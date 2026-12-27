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

package e2e

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/checks"
	"github.com/ossf/scorecard/v5/clients/gitlabrepo"
	"github.com/ossf/scorecard/v5/pkg/scorecard"
)

var _ = Describe("E2E TEST: checks skipped for the repository type", func() {
	It("Should report unsupported default checks as inconclusive - GitLab", func() {
		repo, err := gitlabrepo.MakeGitlabRepo("gitlab.com/ossf-test/scorecard")
		Expect(err).Should(BeNil())
		results, err := scorecard.Run(context.Background(), repo)
		Expect(err).Should(BeNil())

		const reason = "check is not supported on GitLab repositories"
		var skipped []string
		for _, c := range results.Checks {
			if c.Reason != reason {
				continue
			}
			Expect(c.Score).Should(Equal(checker.InconclusiveResultScore), c.Name)
			skipped = append(skipped, c.Name)
		}
		Expect(skipped).Should(ConsistOf(
			checks.CheckContributors,
			checks.CheckDangerousWorkflow,
			checks.CheckPackaging,
			checks.CheckSAST,
			checks.CheckSignedReleases,
			checks.CheckTokenPermissions,
		))
	})
})
