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

package e2e

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/checks"
	"github.com/ossf/scorecard/v5/checks/raw"
	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/clients/githubrepo"
	"github.com/ossf/scorecard/v5/clients/gitlabrepo"
	"github.com/ossf/scorecard/v5/clients/ossfuzz"
	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/internal/fuzzers"
	"github.com/ossf/scorecard/v5/probes/fuzzed"
	scut "github.com/ossf/scorecard/v5/utests"
)

var _ = Describe("E2E TEST:"+checks.CheckFuzzing, func() {
	Context("E2E TEST:Validating use of fuzzing tools", func() {
		It("Should return use of OSS-Fuzz", func() {
			dl := scut.TestDetailLogger{}
			repo, err := githubrepo.MakeGithubRepo("ossf/scorecard-webapp")
			Expect(err).Should(BeNil())
			repoClient := githubrepo.CreateGithubRepoClient(context.Background(), logger)
			err = repoClient.InitRepo(repo, clients.HeadSHA, 0)
			Expect(err).Should(BeNil())
			ossFuzzRepoClient, err := ossfuzz.CreateOSSFuzzClientEager(ossfuzz.StatusURL)
			Expect(err).Should(BeNil())

			req := checker.CheckRequest{
				Ctx:         context.Background(),
				RepoClient:  repoClient,
				OssFuzzRepo: ossFuzzRepoClient,
				Repo:        repo,
				Dlogger:     &dl,
			}
			expected := scut.TestReturn{
				Error:         nil,
				Score:         checker.MaxResultScore,
				NumberOfWarn:  0,
				NumberOfInfo:  1, // 1 for OSSFuzz; native fuzz funcs moved to ossf/scorecard-infra
				NumberOfDebug: 0,
			}
			result := checks.Fuzzing(&req)
			scut.ValidateTestReturn(GinkgoTB(), "use fuzzing", &expected, &result, &dl)
			Expect(repoClient.Close()).Should(BeNil())
			Expect(ossFuzzRepoClient.Close()).Should(BeNil())
		})
		It("Should return use of OSS-Fuzz - GitLab", func() {
			dl := scut.TestDetailLogger{}
			repo, err := gitlabrepo.MakeGitlabRepo("gitlab.com/libtiff/libtiff")
			Expect(err).Should(BeNil())

			repoClient, err := gitlabrepo.CreateGitlabClient(context.Background(), repo.Host())
			Expect(err).Should(BeNil())
			err = repoClient.InitRepo(repo, clients.HeadSHA, 0)

			Expect(err).Should(BeNil())
			ossFuzzRepoClient, err := ossfuzz.CreateOSSFuzzClientEager(ossfuzz.StatusURL)
			Expect(err).Should(BeNil())

			req := checker.CheckRequest{
				Ctx:         context.Background(),
				RepoClient:  repoClient,
				OssFuzzRepo: ossFuzzRepoClient,
				Repo:        repo,
				Dlogger:     &dl,
			}
			result := checks.Fuzzing(&req)
			Expect(result.Error).Should(BeNil())
			Expect(result.Score).Should(Equal(checker.MaxResultScore))
			// libtiff vendors its fuzzing harnesses in the repository, so the
			// total number of info messages grows and shrinks with upstream
			// changes that Scorecard does not control. What this spec must
			// guarantee is that the OSS-Fuzz integration is detected for a
			// GitLab-hosted repo, so assert on that finding instead of an
			// exact info count.
			Expect(scut.ValidateLogMessage(func(msg checker.LogMessage, t checker.DetailType) bool {
				return t == checker.DetailInfo &&
					msg.Finding != nil &&
					msg.Finding.Outcome == finding.OutcomeTrue &&
					msg.Finding.Values[fuzzed.ToolKey] == fuzzers.OSSFuzz
			}, &dl)).Should(BeTrue())
			Expect(repoClient.Close()).Should(BeNil())
			Expect(ossFuzzRepoClient.Close()).Should(BeNil())
		})
		It("Should return use of ClusterFuzzLite", func() {
			dl := scut.TestDetailLogger{}
			repo, err := githubrepo.MakeGithubRepo("ossf-tests/scorecard-check-fuzzing-cflite")
			Expect(err).Should(BeNil())
			repoClient := githubrepo.CreateGithubRepoClient(context.Background(), logger)
			err = repoClient.InitRepo(repo, clients.HeadSHA, 0)
			Expect(err).Should(BeNil())
			ossFuzzRepoClient, err := ossfuzz.CreateOSSFuzzClientEager(ossfuzz.StatusURL)
			Expect(err).Should(BeNil())

			req := checker.CheckRequest{
				Ctx:         context.Background(),
				RepoClient:  repoClient,
				OssFuzzRepo: ossFuzzRepoClient,
				Repo:        repo,
				Dlogger:     &dl,
			}
			expected := scut.TestReturn{
				Error:         nil,
				Score:         checker.MaxResultScore,
				NumberOfWarn:  0,
				NumberOfInfo:  1,
				NumberOfDebug: 0,
			}
			result := checks.Fuzzing(&req)
			scut.ValidateTestReturn(GinkgoTB(), "use fuzzing", &expected, &result, &dl)
			Expect(repoClient.Close()).Should(BeNil())
			Expect(ossFuzzRepoClient.Close()).Should(BeNil())
		})
		It("Should return use of GoBuiltInFuzzers", func() {
			dl := scut.TestDetailLogger{}
			repo, err := githubrepo.MakeGithubRepo("ossf-tests/scorecard-check-fuzzing-golang")
			Expect(err).Should(BeNil())
			repoClient := githubrepo.CreateGithubRepoClient(context.Background(), logger)
			err = repoClient.InitRepo(repo, clients.HeadSHA, 0)
			Expect(err).Should(BeNil())
			ossFuzzRepoClient, err := ossfuzz.CreateOSSFuzzClientEager(ossfuzz.StatusURL)
			Expect(err).Should(BeNil())

			req := checker.CheckRequest{
				Ctx:         context.Background(),
				RepoClient:  repoClient,
				OssFuzzRepo: ossFuzzRepoClient,
				Repo:        repo,
				Dlogger:     &dl,
			}
			expected := scut.TestReturn{
				Error:         nil,
				Score:         checker.MaxResultScore,
				NumberOfWarn:  0,
				NumberOfInfo:  2,
				NumberOfDebug: 0,
			}
			result := checks.Fuzzing(&req)
			scut.ValidateTestReturn(GinkgoTB(), "use fuzzing", &expected, &result, &dl)
			Expect(repoClient.Close()).Should(BeNil())
			Expect(ossFuzzRepoClient.Close()).Should(BeNil())
		})
		It("Should return an expected number of GoBuiltInFuzzers", func() {
			dl := scut.TestDetailLogger{}
			repo, err := githubrepo.MakeGithubRepo("ossf-tests/scorecard-check-fuzzing-golang")
			Expect(err).Should(BeNil())
			repoClient := githubrepo.CreateGithubRepoClient(context.Background(), logger)
			err = repoClient.InitRepo(repo, clients.HeadSHA, 0)
			Expect(err).Should(BeNil())
			ossFuzzRepoClient, err := ossfuzz.CreateOSSFuzzClientEager(ossfuzz.StatusURL)
			Expect(err).Should(BeNil())

			req := checker.CheckRequest{
				Ctx:         context.Background(),
				RepoClient:  repoClient,
				OssFuzzRepo: ossFuzzRepoClient,
				Repo:        repo,
				Dlogger:     &dl,
			}
			rawData, err := raw.Fuzzing(&req)
			Expect(err).Should(BeNil())
			Expect(len(rawData.Fuzzers) == 1).Should(BeTrue())
		})
		It("Should return no fuzzing", func() {
			dl := scut.TestDetailLogger{}
			repo, err := githubrepo.MakeGithubRepo("ossf-tests/scorecard-check-packaging-e2e")
			Expect(err).Should(BeNil())
			repoClient := githubrepo.CreateGithubRepoClient(context.Background(), logger)
			err = repoClient.InitRepo(repo, clients.HeadSHA, 0)
			Expect(err).Should(BeNil())
			ossFuzzRepoClient, err := ossfuzz.CreateOSSFuzzClientEager(ossfuzz.StatusURL)
			Expect(err).Should(BeNil())

			req := checker.CheckRequest{
				Ctx:         context.Background(),
				RepoClient:  repoClient,
				OssFuzzRepo: ossFuzzRepoClient,
				Repo:        repo,
				Dlogger:     &dl,
			}
			expected := scut.TestReturn{
				Error:         nil,
				Score:         checker.MinResultScore,
				NumberOfWarn:  1,
				NumberOfInfo:  0,
				NumberOfDebug: 0,
			}
			result := checks.Fuzzing(&req)
			scut.ValidateTestReturn(GinkgoTB(), "no fuzzing", &expected, &result, &dl)
			Expect(repoClient.Close()).Should(BeNil())
			Expect(ossFuzzRepoClient.Close()).Should(BeNil())
		})
	})
})
