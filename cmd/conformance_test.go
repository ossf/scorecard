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

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.uber.org/mock/gomock"

	"github.com/ossf/scorecard/v5/clients"
	mockrepo "github.com/ossf/scorecard/v5/clients/mockclients"
	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/internal/conformance"
	"github.com/ossf/scorecard/v5/internal/conformance/catalog"
	"github.com/ossf/scorecard/v5/options"
	"github.com/ossf/scorecard/v5/pkg/scorecard"
)

func scanResult(defaultBranch string, findings ...finding.Finding) *scorecard.Result {
	r := &scorecard.Result{
		Repo:      scorecard.RepoInfo{Name: "github.com/owner/repo", CommitSHA: "0123456789abcdef"},
		Scorecard: scorecard.ScorecardInfo{Version: "v5.7.0", CommitSHA: "fedcba9876543210"},
		Date:      time.Date(2026, time.November, 8, 12, 0, 0, 0, time.UTC),
		Findings:  findings,
	}
	r.RawResults.Metadata.Metadata = map[string]string{"repository.defaultBranch": defaultBranch}
	return r
}

func onBranch(probe, branch string, outcome finding.Outcome) finding.Finding {
	return finding.Finding{Probe: probe, Outcome: outcome, Values: map[string]string{"branchName": branch}}
}

func TestConformanceReport(t *testing.T) {
	t.Parallel()
	release, err := catalog.Lookup("osps-baseline")
	if err != nil {
		t.Fatal(err)
	}
	result := scanResult("main",
		onBranch("requiresPRsToChangeCode", "main", finding.OutcomeTrue),
		onBranch("branchProtectionAppliesToAdmins", "main", finding.OutcomeFalse),
		onBranch("blocksDeleteOnBranches", "main", finding.OutcomeTrue),
		onBranch("blocksDeleteOnBranches", "release/v1", finding.OutcomeFalse),
	)
	report := conformanceReport(result, release, "maturity-1")

	// The scan has no findings for the other requirements, so each is
	// UNKNOWN.
	want := map[string]conformance.Result{
		"OSPS-AC-03.01": conformance.NeedsReview,
		"OSPS-AC-03.02": conformance.Pass,
		"OSPS-BR-01.01": conformance.Unknown,
		"OSPS-BR-01.03": conformance.Unknown,
		"OSPS-LE-02.01": conformance.Unknown,
		"OSPS-LE-02.02": conformance.Unknown,
		"OSPS-LE-03.01": conformance.Unknown,
		"OSPS-LE-03.02": conformance.Unknown,
		"OSPS-QA-05.01": conformance.Unknown,
		"OSPS-QA-05.02": conformance.Unknown,
		"OSPS-VM-02.01": conformance.Unknown,
	}
	if len(report.Results) != len(want) {
		t.Fatalf("got %d results, want %d: %v", len(report.Results), len(want), report.Results)
	}
	for _, r := range report.Results {
		if r.Result != want[r.Requirement] {
			t.Errorf("%s = %s, want %s", r.Requirement, r.Result, want[r.Requirement])
		}
	}
	if got := len(report.NotEvaluated); got != 14 {
		t.Errorf("got %d requirements not evaluated, want 14", got)
	}
	if report.Repo != "github.com/owner/repo" || report.Commit != "0123456789abcdef" ||
		report.ScorecardVersion != "v5.7.0" || report.Profile != "maturity-1" {
		t.Errorf("report identity = %+v", report)
	}
}

// TestConformanceReportUnknownDefaultBranch covers a platform that can't
// report the default branch: findings for a branch named "unknown" must not
// be read as the default branch's.
func TestConformanceReportUnknownDefaultBranch(t *testing.T) {
	t.Parallel()
	release, err := catalog.Lookup("osps-baseline")
	if err != nil {
		t.Fatal(err)
	}
	result := scanResult("unknown",
		onBranch("requiresPRsToChangeCode", "unknown", finding.OutcomeTrue),
		onBranch("branchProtectionAppliesToAdmins", "unknown", finding.OutcomeTrue),
		onBranch("blocksDeleteOnBranches", "unknown", finding.OutcomeTrue),
	)
	report := conformanceReport(result, release, "maturity-1")
	for _, r := range report.Results {
		if r.Result != conformance.Unknown {
			t.Errorf("%s = %s (%s), want UNKNOWN", r.Requirement, r.Result, r.Explanation)
		}
		// Only the branch-protection requirements read branch findings.
		if strings.HasPrefix(r.Requirement, "OSPS-AC-03.") &&
			r.Explanation != "The default branch is unknown." {
			t.Errorf("%s explanation = %q, want the default branch is unknown",
				r.Requirement, r.Explanation)
		}
	}
}

// TestConformanceReportEmptyRepository covers a scan that returns before
// recording a default branch, as Scorecard does for an empty repository.
func TestConformanceReportEmptyRepository(t *testing.T) {
	t.Parallel()
	release, err := catalog.Lookup("osps-baseline")
	if err != nil {
		t.Fatal(err)
	}
	result := &scorecard.Result{Repo: scorecard.RepoInfo{Name: "github.com/owner/empty"}}
	report := conformanceReport(result, release, "maturity-1")
	for _, r := range report.Results {
		if r.Result != conformance.Unknown {
			t.Errorf("%s = %s, want UNKNOWN", r.Requirement, r.Result)
		}
	}
}

// TestRunConformanceScanFails covers a scan that fails before producing
// findings: the results are still written, each evaluated requirement is
// UNKNOWN and gives the failure, and the command still fails.
func TestRunConformanceScanFails(t *testing.T) {
	t.Parallel()
	release, err := catalog.Lookup("osps-baseline")
	if err != nil {
		t.Fatal(err)
	}
	// The failed run lists the same requirements as a scan that found
	// nothing.
	empty := conformanceReport(&scorecard.Result{}, release, "maturity-1")

	const pinned = "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name       string
		commit     string
		wantCommit string
	}{
		{name: "HEAD is recorded as no commit", commit: clients.HeadSHA, wantCommit: ""},
		{name: "pinned commit is recorded", commit: pinned, wantCommit: pinned},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			errDenied := errors.New("Resource not accessible by integration")
			client := mockrepo.NewMockRepoClient(gomock.NewController(t))
			client.EXPECT().InitRepo(gomock.Any(), tt.commit, 0).Return(errDenied)
			o := &options.Options{
				Catalog:     "osps-baseline",
				Profile:     "maturity-1",
				Format:      options.FormatJSON,
				Commit:      tt.commit,
				ResultsFile: filepath.Join(t.TempDir(), "conformance.json"),
			}

			err := runConformance(context.Background(), o, "github.com/owner/repo", scorecard.WithRepoClient(client))
			if !errors.Is(err, errDenied) {
				t.Fatalf("runConformance() = %v, want %v", err, errDenied)
			}

			got := readConformanceJSON(t, o.ResultsFile)
			if got.Repo.Name != "github.com/owner/repo" || got.Repo.Commit != tt.wantCommit {
				t.Errorf("repo = %+v, want github.com/owner/repo at commit %q", got.Repo, tt.wantCommit)
			}
			if len(got.Results) != len(empty.Results) {
				t.Fatalf("got %d results, want %d", len(got.Results), len(empty.Results))
			}
			for i, r := range got.Results {
				want := empty.Results[i].Requirement
				if r.Requirement != want || r.Result != conformance.Unknown ||
					!strings.Contains(r.Explanation, errDenied.Error()) {
					t.Errorf("result %d = %s %s (%s), want %s UNKNOWN with the failure",
						i, r.Requirement, r.Result, r.Explanation, want)
				}
			}
			if !slices.Equal(got.NotEvaluated, empty.NotEvaluated) {
				t.Errorf("notEvaluated = %v, want %v", got.NotEvaluated, empty.NotEvaluated)
			}
		})
	}
}

// TestRunConformanceScanSucceeds covers a scan that completes: the command
// succeeds and writes the results of the scan, not the failure results.
func TestRunConformanceScanSucceeds(t *testing.T) {
	t.Parallel()
	release, err := catalog.Lookup("osps-baseline")
	if err != nil {
		t.Fatal(err)
	}
	// A repository without commits ends the scan early, without findings.
	empty := conformanceReport(&scorecard.Result{}, release, "maturity-1")

	client := mockrepo.NewMockRepoClient(gomock.NewController(t))
	client.EXPECT().InitRepo(gomock.Any(), clients.HeadSHA, 0).Return(nil)
	client.EXPECT().ListCommits().Return([]clients.Commit{}, nil)
	client.EXPECT().Close().Return(nil)
	o := &options.Options{
		Catalog:     "osps-baseline",
		Profile:     "maturity-1",
		Format:      options.FormatJSON,
		Commit:      clients.HeadSHA,
		ResultsFile: filepath.Join(t.TempDir(), "conformance.json"),
	}

	err = runConformance(context.Background(), o, "github.com/owner/repo", scorecard.WithRepoClient(client))
	if err != nil {
		t.Fatalf("runConformance() = %v, want nil", err)
	}

	got := readConformanceJSON(t, o.ResultsFile)
	if len(got.Results) != len(empty.Results) {
		t.Fatalf("got %d results, want %d", len(got.Results), len(empty.Results))
	}
	for i, r := range got.Results {
		want := empty.Results[i]
		if r.Requirement != want.Requirement || r.Result != want.Result || r.Explanation != want.Explanation {
			t.Errorf("result %d = %s %s (%s), want %s %s (%s)",
				i, r.Requirement, r.Result, r.Explanation, want.Requirement, want.Result, want.Explanation)
		}
	}
}

// TestRunConformanceScanAndWriteFail covers a scan that fails when the
// results can't be written either: the command reports both errors.
func TestRunConformanceScanAndWriteFail(t *testing.T) {
	t.Parallel()
	errDenied := errors.New("Resource not accessible by integration")
	client := mockrepo.NewMockRepoClient(gomock.NewController(t))
	client.EXPECT().InitRepo(gomock.Any(), clients.HeadSHA, 0).Return(errDenied)
	o := &options.Options{
		Catalog:     "osps-baseline",
		Profile:     "maturity-1",
		Format:      options.FormatJSON,
		Commit:      clients.HeadSHA,
		ResultsFile: filepath.Join(t.TempDir(), "missing", "conformance.json"),
	}

	err := runConformance(context.Background(), o, "github.com/owner/repo", scorecard.WithRepoClient(client))
	if !errors.Is(err, errDenied) {
		t.Errorf("runConformance() = %v, want it to include %v", err, errDenied)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("runConformance() = %v, want it to include the failure to create the output file", err)
	}
}

// conformanceJSON is the part of the conformance JSON output that the
// tests read.
type conformanceJSON struct {
	Repo struct {
		Name   string `json:"name"`
		Commit string `json:"commit"`
	} `json:"repo"`
	Results      []conformance.RequirementResult `json:"results"`
	NotEvaluated []string                        `json:"notEvaluated"`
}

func readConformanceJSON(t *testing.T, path string) conformanceJSON {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("results were not written: %v", err)
	}
	var out conformanceJSON
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	return out
}

// TestFailedRunReportGemara checks that a failed run still writes a Gemara
// Evaluation Log, whose aggregate result is Unknown.
func TestFailedRunReportGemara(t *testing.T) {
	t.Parallel()
	release, err := catalog.Lookup("osps-baseline")
	if err != nil {
		t.Fatal(err)
	}
	report := failedRunReport("github.com/owner/repo", clients.HeadSHA, release, "maturity-1",
		errors.New("Resource not accessible by integration"))
	var b bytes.Buffer
	if err := writeConformance(&b, options.FormatGemara, report); err != nil {
		t.Fatalf("writeConformance() = %v", err)
	}
	var out struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(b.Bytes(), &out); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if out.Result != "Unknown" {
		t.Errorf("result = %q, want Unknown", out.Result)
	}
}

func TestWriteConformanceJSON(t *testing.T) {
	t.Parallel()
	release, err := catalog.Lookup("osps-baseline")
	if err != nil {
		t.Fatal(err)
	}
	report := conformanceReport(scanResult("main"), release, "maturity-1")
	var b bytes.Buffer
	if err := writeConformance(&b, options.FormatJSON, report); err != nil {
		t.Fatalf("writeConformance() = %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b.Bytes(), &out); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	for _, key := range []string{"experimental", "date", "repo", "scorecard", "catalog", "profile", "results", "notEvaluated"} {
		if _, ok := out[key]; !ok {
			t.Errorf("output lacks %q", key)
		}
	}
	for _, key := range []string{"checks", "score", "aggregate_score"} {
		if _, ok := out[key]; ok {
			t.Errorf("output has check score key %q", key)
		}
	}
	if out["experimental"] != true {
		t.Errorf("experimental = %v, want true", out["experimental"])
	}
}

func TestWriteConformanceGemara(t *testing.T) {
	t.Parallel()
	release, err := catalog.Lookup("osps-baseline@v2026.08.28")
	if err != nil {
		t.Fatal(err)
	}
	report := conformanceReport(scanResult("main"), release, "maturity-1")
	var b bytes.Buffer
	if err := writeConformance(&b, options.FormatGemara, report); err != nil {
		t.Fatalf("writeConformance() = %v", err)
	}
	var out struct {
		Metadata struct {
			MappingReferences []struct {
				Version string `json:"version"`
			} `json:"mapping-references"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(b.Bytes(), &out); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	refs := out.Metadata.MappingReferences
	if len(refs) != 1 || refs[0].Version != "v2026.08.28" {
		t.Errorf("mapping-references = %+v, want one entry with version v2026.08.28", refs)
	}
}

func TestWriteConformanceRejectsOtherFormats(t *testing.T) {
	t.Parallel()
	release, err := catalog.Lookup("osps-baseline")
	if err != nil {
		t.Fatal(err)
	}
	report := conformanceReport(scanResult("main"), release, "maturity-1")
	var b bytes.Buffer
	if err := writeConformance(&b, options.FormatDefault, report); !errors.Is(err, errCatalogFormat) {
		t.Errorf("writeConformance(default) = %v, want %v", err, errCatalogFormat)
	}
}
