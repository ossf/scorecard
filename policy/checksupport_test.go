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

package policy

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/checks"
	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
	"github.com/ossf/scorecard/v5/internal/checknames"
	"github.com/ossf/scorecard/v5/internal/checksupport"
)

// legacyRepos is each check's repos: line in docs/checks/internal/checks.yaml
// before the check support declarations replaced it, copied verbatim and
// keyed by check name.
var legacyRepos = map[string]string{
	checknames.Maintained:           "GitHub, GitLab",
	checknames.DependencyUpdateTool: "GitHub, GitLab, Azure DevOps, local",
	checknames.BinaryArtifacts:      "GitHub, GitLab, Azure DevOps, local",
	checknames.BranchProtection:     "GitHub, GitLab, Azure DevOps",
	checknames.CITests:              "GitHub, GitLab, Azure DevOps",
	checknames.CIIBestPractices:     "GitHub, GitLab, Azure DevOps",
	checknames.CodeReview:           "GitHub, GitLab, Azure DevOps",
	checknames.Contributors:         "GitHub, Azure DevOps",
	checknames.Fuzzing:              "GitHub, GitLab, Azure DevOps, local",
	checknames.Packaging:            "GitHub, local",
	checknames.PinnedDependencies:   "GitHub, GitLab, Azure DevOps, local",
	checknames.SAST:                 "GitHub, Azure DevOps, local",
	checknames.SBOM:                 "GitHub, Gitlab",
	checknames.SecurityPolicy:       "GitHub, GitLab, Azure DevOps, local",
	checknames.SignedReleases:       "GitHub",
	checknames.TokenPermissions:     "GitHub, local",
	checknames.Vulnerabilities:      "GitHub, GitLab, Azure DevOps, local",
	checknames.DangerousWorkflow:    "GitHub, local",
	checknames.License:              "GitHub, GitLab, Azure DevOps, local",
	checknames.Webhooks:             "GitHub",
}

// legacyGetEnabledWithSkipped is GetEnabledWithSkipped as it was before the
// check support declarations, reading legacyRepos instead of checks.yaml.
func legacyGetEnabledWithSkipped(
	sp *ScorecardPolicy,
	argsChecks []string,
	requiredRequestTypes []checker.RequestType,
	repoType clients.RepoType,
) (checker.CheckNameToFnMap, []SkippedCheck, error) {
	explicit := len(argsChecks) != 0
	var candidates []string
	switch {
	case explicit:
		candidates = argsChecks
	case sp != nil:
		for checkName := range sp.GetPolicies() {
			candidates = append(candidates, checkName)
		}
	default:
		for checkName := range checks.GetAll() {
			candidates = append(candidates, checkName)
		}
	}

	var lookup map[string][]string
	if repoType != "" {
		lookup = map[string][]string{}
		for name, repos := range legacyRepos {
			types := strings.Split(repos, ",")
			for i := range types {
				types[i] = strings.TrimSpace(types[i])
			}
			lookup[strings.ToLower(name)] = types
		}
	}
	supported := func(checkName string) bool {
		if lookup == nil {
			return true
		}
		types, ok := lookup[strings.ToLower(checkName)]
		if !ok {
			return true
		}
		return slices.ContainsFunc(types, func(t string) bool { return strings.EqualFold(t, string(repoType)) })
	}

	enabledChecks := checker.CheckNameToFnMap{}
	skipped := map[string]SkippedCheck{}
	for _, checkName := range candidates {
		if !isSupportedCheck(checkName, requiredRequestTypes) {
			if !explicit {
				continue
			}
			return enabledChecks, nil, sce.WithMessage(sce.ErrScorecardInternal, "unsupported request type")
		}
		if !supported(checkName) {
			if name, ok := registeredCheckName(checkName); ok {
				skipped[name] = SkippedCheck{Name: name, RepoType: repoType}
			}
			continue
		}
		if !enableCheck(checkName, &enabledChecks) {
			return enabledChecks, nil, sce.WithMessage(sce.ErrScorecardInternal, "invalid check")
		}
	}
	if sp != nil && !checksHavePolicies(sp, enabledChecks) {
		return enabledChecks, nil, sce.WithMessage(sce.ErrScorecardInternal, "checks don't have policies")
	}
	return enabledChecks, sortedSkipped(skipped), nil
}

// selection is how one run picks its checks.
type selection struct {
	policy *ScorecardPolicy
	name   string
	args   []string
}

func selections(t *testing.T) []selection {
	t.Helper()
	okPolicy, err := ParseFromFile("testdata/policy-ok.yaml")
	if err != nil {
		t.Fatalf("ParseFromFile: %v", err)
	}
	all := slices.Sorted(maps.Keys(checks.GetAllWithExperimental()))
	allPolicy := &ScorecardPolicy{Version: 1, Policies: map[string]*CheckPolicy{}}
	for _, name := range all {
		allPolicy.Policies[name] = &CheckPolicy{Score: 10, Mode: CheckPolicy_ENFORCED}
	}
	ret := []selection{
		{name: "default checks"},
		{name: "policy-ok.yaml", policy: okPolicy},
		{name: "policy naming every check", policy: allPolicy},
		{name: "every check by name", args: all},
		{name: "an unregistered check by name", args: []string{"License", "Not-A-Check"}},
	}
	for _, name := range all {
		ret = append(ret,
			selection{name: name, args: []string{name}},
			selection{name: strings.ToLower(name), args: []string{strings.ToLower(name)}})
	}
	return ret
}

// outcome is what GetEnabledWithSkipped returned, in comparable form.
type outcome struct {
	Enabled []string
	Skipped []SkippedCheck
	Err     bool
}

func outcomeOf(enabled checker.CheckNameToFnMap, skipped []SkippedCheck, err error) outcome {
	return outcome{
		Enabled: slices.Sorted(maps.Keys(enabled)),
		Skipped: skipped,
		Err:     err != nil,
	}
}

// compareGating compares GetEnabledWithSkipped with the legacy gating for
// every selection on repoType and reqTypes, and returns how many runs
// reported a skipped check.
func compareGating(t *testing.T, repoType clients.RepoType, reqTypes []checker.RequestType) int {
	t.Helper()
	skippedRuns := 0
	for _, sel := range selections(t) {
		want := outcomeOf(legacyGetEnabledWithSkipped(sel.policy, sel.args, reqTypes, repoType))
		got := outcomeOf(GetEnabledWithSkipped(sel.policy, sel.args, reqTypes, repoType))
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%q, request types %v, %s (-want +got):\n%s", repoType, reqTypes, sel.name, diff)
		}
		if len(got.Skipped) > 0 {
			skippedRuns++
		}
	}
	return skippedRuns
}

// TestRepoTypeGatingUnchanged requires the checks enabled, and the checks
// reported as skipped, for every repository type, request type, way of
// selecting checks, and SCORECARD_EXPERIMENTAL setting, to be the same as
// when gating read the repos: lines in checks.yaml.
func TestRepoTypeGatingUnchanged(t *testing.T) {
	repoTypes := []clients.RepoType{
		clients.RepoTypeGitHub, clients.RepoTypeGitLab, clients.RepoTypeAzureDevOps,
		clients.RepoTypeLocal, "", "Forgejo",
	}
	requestTypes := [][]checker.RequestType{
		nil,
		{checker.FileBased},
		{checker.CommitBased},
		{checker.FileBased, checker.CommitBased},
	}
	for _, experimental := range []bool{false, true} {
		t.Run(fmt.Sprintf("SCORECARD_EXPERIMENTAL set %v", experimental), func(t *testing.T) {
			t.Setenv(experimentalEnv, "1")
			if !experimental {
				if err := os.Unsetenv(experimentalEnv); err != nil {
					t.Fatalf("Unsetenv: %v", err)
				}
			}
			skippedRuns := 0
			for _, repoType := range repoTypes {
				for _, reqTypes := range requestTypes {
					skippedRuns += compareGating(t, repoType, reqTypes)
				}
			}
			if skippedRuns == 0 {
				t.Error("no run skipped a check; the comparison does not exercise gating")
			}
		})
	}
}

// experimentalDeclarations makes License experimental on GitLab and leaves
// every other status as declared.
func experimentalDeclarations() checksupport.Declarations {
	d := checksupport.Default()
	for i := range d {
		if d[i].RepoType == clients.RepoTypeGitLab {
			d[i].Status[checknames.License] = checksupport.Experimental
		}
	}
	return d
}

func TestExperimentalOnRepoType(t *testing.T) {
	t.Parallel()
	okPolicy := &ScorecardPolicy{Version: 1, Policies: map[string]*CheckPolicy{
		checknames.License: {Score: 10, Mode: CheckPolicy_ENFORCED},
	}}
	tests := []struct {
		policy       *ScorecardPolicy
		name         string
		repoType     clients.RepoType
		args         []string
		experimental bool
		wantEnabled  bool
		wantGated    bool
	}{
		{name: "default checks on the experimental forge", repoType: clients.RepoTypeGitLab},
		{
			name:        "default checks on a forge where it runs",
			repoType:    clients.RepoTypeGitHub,
			wantEnabled: true,
		},
		{
			name:         "default checks with SCORECARD_EXPERIMENTAL",
			repoType:     clients.RepoTypeGitLab,
			experimental: true,
			wantEnabled:  true,
		},
		{
			name:        "selected by name",
			repoType:    clients.RepoTypeGitLab,
			args:        []string{"license"},
			wantEnabled: true,
			wantGated:   true,
		},
		{
			name:         "selected by name with SCORECARD_EXPERIMENTAL",
			repoType:     clients.RepoTypeGitLab,
			args:         []string{"License"},
			experimental: true,
			wantEnabled:  true,
		},
		{
			name:        "selected by policy",
			repoType:    clients.RepoTypeGitLab,
			policy:      okPolicy,
			wantEnabled: true,
			wantGated:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			enabled, skipped, err := getEnabledWithSkipped(tt.policy, tt.args, nil, tt.repoType,
				experimentalDeclarations(), tt.experimental)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, s := range skipped {
				if s.Name == checknames.License {
					t.Errorf("License reported as skipped")
				}
			}
			check, ok := enabled[checknames.License]
			if ok != tt.wantEnabled {
				t.Fatalf("License enabled = %v, want %v", ok, tt.wantEnabled)
			}
			if !ok {
				return
			}
			gated := reflect.ValueOf(check.Fn).Pointer() != reflect.ValueOf(checks.License).Pointer()
			if gated != tt.wantGated {
				t.Fatalf("License gated = %v, want %v", gated, tt.wantGated)
			}
			if !gated {
				return
			}
			checkGatedLicense(t, check)
		})
	}
}

// checkGatedLicense requires check to return the runtime error for License
// being experimental on GitLab without SCORECARD_EXPERIMENTAL.
func checkGatedLicense(t *testing.T, check checker.Check) {
	t.Helper()
	dl := checker.NewLogger()
	result := check.Fn(&checker.CheckRequest{Dlogger: dl})
	if !errors.Is(result.Error, sce.ErrUnsupportedCheck) {
		t.Errorf("error = %v, want it to wrap ErrUnsupportedCheck", result.Error)
	}
	const wantText = "SCORECARD_EXPERIMENTAL is not set, not running the License check, " +
		"which is experimental on GitLab"
	if result.Error == nil || result.Error.Error() != "check is not supported for this request: "+wantText {
		t.Errorf("error = %v, want it to say %q", result.Error, wantText)
	}
	if result.Name != checknames.License || result.Score != checker.InconclusiveResultScore {
		t.Errorf("result = %+v, want an inconclusive License result", result)
	}
	if logs := dl.Flush(); len(logs) != 1 || logs[0].Msg.Text != wantText {
		t.Errorf("details = %+v, want one warning %q", logs, wantText)
	}
}

func TestMissingStatusSkips(t *testing.T) {
	t.Parallel()
	d := checksupport.Default()
	for i := range d {
		if d[i].RepoType == clients.RepoTypeGitHub {
			delete(d[i].Status, checknames.License)
		}
	}
	tests := []struct {
		name string
		args []string
	}{
		{name: "default checks"},
		{name: "selected by name", args: []string{"License"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			enabled, skipped, err := getEnabledWithSkipped(nil, tt.args, nil, clients.RepoTypeGitHub, d, false)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if _, ok := enabled[checknames.License]; ok {
				t.Error("License enabled without a status on GitHub")
			}
			want := []SkippedCheck{{Name: checknames.License, RepoType: clients.RepoTypeGitHub}}
			if diff := cmp.Diff(want, skipped); diff != "" {
				t.Errorf("skipped (-want +got):\n%s", diff)
			}
		})
	}
}
