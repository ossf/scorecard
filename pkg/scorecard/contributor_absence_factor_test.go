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

package scorecard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/checks"
	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/clients/githubrepo"
	sce "github.com/ossf/scorecard/v5/errors"
	"github.com/ossf/scorecard/v5/probes/hasDistributedHistoricalContributions"
)

type absenceScanClient struct {
	clients.RepoClient
	annotation                                               *absenceAnnotation
	data                                                     clients.ContributionStats
	historyCalls, pathCalls, aggregateCalls, annotationCalls int
	closed, mixed                                            bool
}

type absenceAnnotation struct {
	io.Reader
	closed bool
}

func (a *absenceAnnotation) Close() error                             { a.closed = true; return nil }
func (c *absenceScanClient) InitRepo(clients.Repo, string, int) error { return nil }
func (c *absenceScanClient) Close() error                             { c.closed = true; return nil }
func (c *absenceScanClient) GetDefaultBranchName() (string, error)    { return "main", nil }
func (c *absenceScanClient) GetContributionStats() (clients.ContributionStats, error) {
	c.aggregateCalls++
	return c.data, nil
}

func (c *absenceScanClient) ListCommits() ([]clients.Commit, error) {
	c.historyCalls++
	return []clients.Commit{{SHA: "abc123"}}, nil
}

func (c *absenceScanClient) LocalPath() (string, error) {
	c.pathCalls++
	return "/fixture", nil
}

func (c *absenceScanClient) GetFileReader(string) (io.ReadCloser, error) {
	c.annotationCalls++
	return c.annotation, nil
}

func TestAbsenceScanIntegration(t *testing.T) {
	for _, mode := range []string{"isolated check", "isolated probe", "mixed", "zero"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("SCORECARD_EXPERIMENTAL", "1")
			client := &absenceScanClient{mixed: mode == "mixed", data: clients.ContributionStats{
				Available: true, TotalCommits: 100, Revision: "aggregate-revision",
				Contributors: []clients.ContributionCount{{Identity: "account", Contributions: 100}},
			}, annotation: &absenceAnnotation{Reader: strings.NewReader("annotations:\n- checks: [Contributor-Absence-Factor]\n  reasons:\n  - reason: test-data\n")}}
			if mode == "zero" {
				client.data.TotalCommits = 0
				client.data.Contributors = nil
			}
			selected := checker.CheckNameToFnMap{checks.CheckContributorAbsenceFactor: {Fn: checks.ContributorAbsenceFactor}}
			if client.mixed {
				selected["existing"] = checker.Check{Fn: func(c *checker.CheckRequest) checker.CheckResult {
					return checker.CreateMaxScoreResult("existing", "unchanged")
				}}
			}
			var probes []string
			if mode == "isolated probe" {
				probes = []string{hasDistributedHistoricalContributions.Probe}
			}
			repo, err := githubrepo.MakeGithubRepo("owner/repo")
			if err != nil {
				t.Fatal(err)
			}
			result, err := runScorecard(t.Context(), repo, clients.HeadSHA, 30, selected, probes, client, nil, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			assertAbsenceScan(t, client, &result, mode)
		})
	}
}

func assertAbsenceScan(t *testing.T, client *absenceScanClient, result *Result, mode string) {
	t.Helper()
	assertAbsenceStartup(t, client, mode)
	if !client.closed {
		t.Fatal("client not closed")
	}
	if result.Repo.CommitSHA != "abc123" || result.RawResults.Metadata.Metadata["repository.sha1"] != "abc123" {
		t.Fatalf("revision metadata: %+v", result)
	}
	if mode == "isolated probe" {
		if len(result.Findings) != 1 {
			t.Fatalf("findings: %+v", result.Findings)
		}
		return
	}
	if !client.annotation.closed {
		t.Fatal("annotation reader not closed")
	}
	for _, check := range result.Checks {
		if check.Name == "existing" {
			if check.Score != 10 {
				t.Fatal(check)
			}
			continue
		}
		want := 0
		if mode == "zero" {
			want = -1
		}
		if check.Score != want || check.Error != nil {
			t.Fatalf("check: %+v", check)
		}
		if len(check.Annotations(result.Config)) != 1 {
			t.Fatalf("annotations: %+v", result.Config)
		}
	}
}

func TestAbsenceRawOutput(t *testing.T) {
	t.Parallel()
	var output jsonScorecardRawResult
	data := checker.RawResults{ContributorAbsenceFactorResults: clients.ContributionStats{
		Available: true, TotalCommits: 101, Revision: "commit", Truncated: true,
		Contributors: []clients.ContributionCount{{Name: "person", Identity: "id:42", Contributions: 20}},
	}}
	if err := output.fillJSONRawResults(&data); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(output.Results)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"contributorAbsenceFactor":`, `"totalCommits":101`, `"commits":20`, `"truncated":true`} {
		if !strings.Contains(string(encoded), expected) {
			t.Fatalf("missing %s in %s", expected, encoded)
		}
	}
	var empty jsonScorecardRawResult
	if err := empty.fillJSONRawResults(&checker.RawResults{}); err != nil {
		t.Fatal(err)
	}
	encoded, err = json.Marshal(empty.Results)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "contributorAbsenceFactor") {
		t.Fatal("changed existing raw output")
	}
}

// failingContributionClient models a cached aggregate failure independently of
// the revision that normal commit collection provides for every scan.
type failingContributionClient struct {
	*absenceScanClient
	err   error
	stats clients.ContributionStats
}

func (c *failingContributionClient) GetContributionStats() (clients.ContributionStats, error) {
	c.aggregateCalls++
	return c.stats, c.err
}

func TestAbsenceScanCollectorErrors(t *testing.T) {
	for _, mode := range []string{"isolated check", "mixed", "isolated probe"} {
		for _, endpoint := range []string{"default-branch contribution total", "ranked contribution counts"} {
			t.Run(mode+"/"+endpoint, func(t *testing.T) {
				t.Setenv("SCORECARD_EXPERIMENTAL", "1")
				client := &failingContributionClient{
					absenceScanClient: &absenceScanClient{
						mixed: mode == "mixed", data: clients.ContributionStats{Revision: "abc123"},
						annotation: &absenceAnnotation{Reader: strings.NewReader("annotations: []\n")},
					},
					err: fmt.Errorf("GitHub %s: %w", endpoint, errors.New("simulated API failure")),
				}
				if endpoint == "ranked contribution counts" {
					// The GraphQL response supplied a revision before the REST call failed.
					client.stats = clients.ContributionStats{Revision: "abc123", Available: true, TotalCommits: 100}
				}
				selected := checker.CheckNameToFnMap{checks.CheckContributorAbsenceFactor: {Fn: checks.ContributorAbsenceFactor}}
				if client.mixed {
					selected["existing"] = checker.Check{Fn: func(*checker.CheckRequest) checker.CheckResult {
						return checker.CreateMaxScoreResult("existing", "unchanged")
					}}
				}
				var probes []string
				if mode == "isolated probe" {
					probes = []string{hasDistributedHistoricalContributions.Probe}
				}
				repo, err := githubrepo.MakeGithubRepo("owner/repo")
				if err != nil {
					t.Fatal(err)
				}
				result, err := runScorecard(t.Context(), repo, clients.HeadSHA, 30, selected, probes, client, nil, nil, nil, nil)
				assertAbsenceCollectorError(t, client, &result, err, mode)
			})
		}
	}
}

func assertAbsenceCollectorError(t *testing.T, client *failingContributionClient, result *Result, scanErr error, mode string) {
	t.Helper()
	assertAbsenceStartup(t, client.absenceScanClient, mode)
	if !client.closed {
		t.Fatal("repository client not closed")
	}
	wantContext := "collect contribution aggregates: " + client.err.Error()
	if mode == "isolated probe" {
		if !errors.Is(scanErr, sce.ErrScorecardInternal) || !strings.Contains(scanErr.Error(), wantContext) {
			t.Fatalf("probe did not use collector-error handling: %v", scanErr)
		}
		if client.annotation.closed {
			t.Fatal("probe run read annotations")
		}
		return
	}
	if scanErr != nil {
		t.Fatalf("aggregate failure aborted check scan: %v", scanErr)
	}
	wantChecks := 1
	if client.mixed {
		wantChecks = 2
	}
	if len(result.Checks) != wantChecks {
		t.Fatalf("checks: %+v", result.Checks)
	}
	for _, check := range result.Checks {
		if check.Name == "existing" {
			if check.Score != 10 || check.Error != nil {
				t.Fatalf("existing check changed: %+v", check)
			}
			continue
		}
		if check.Score != -1 || !errors.Is(check.Error, sce.ErrScorecardInternal) || !strings.Contains(check.Reason, wantContext) {
			t.Fatalf("missing collector runtime-error result: %+v", check)
		}
	}
	if result.Repo.CommitSHA != "abc123" || result.RawResults.Metadata.Metadata["repository.sha1"] != "abc123" {
		t.Fatalf("revision metadata: %+v, %+v", result.Repo, result.RawResults.Metadata)
	}
	if !client.annotation.closed {
		t.Fatal("annotation reader not closed")
	}
	if result.RawResults.ContributorAbsenceFactorResults.Available {
		t.Fatal("stored incomplete aggregate evidence")
	}
}

func assertAbsenceStartup(t *testing.T, client *absenceScanClient, mode string) {
	t.Helper()
	if client.historyCalls != 1 || client.pathCalls != 1 {
		t.Fatalf("startup calls: history=%d, local path=%d", client.historyCalls, client.pathCalls)
	}
	if client.aggregateCalls != 1 {
		t.Fatalf("aggregate calls=%d, want collection only", client.aggregateCalls)
	}
	wantAnnotations := 1
	if mode == "isolated probe" {
		wantAnnotations = 0
	}
	if client.annotationCalls != wantAnnotations {
		t.Fatalf("annotation calls=%d, want %d", client.annotationCalls, wantAnnotations)
	}
}
