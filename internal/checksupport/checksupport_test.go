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

package checksupport

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/internal/checknames"
)

// testNeeds registers two checks: Signed-Releases needs releases and
// release assets; Dangerous-Workflow needs files and GitHub Actions.
func testNeeds() map[string][]Capability {
	return map[string][]Capability{
		checknames.SignedReleases:    {Releases, ReleaseAssets},
		checknames.DangerousWorkflow: {Files, GitHubActions},
	}
}

// withGap returns t with gap text for check.
func withGap(t Type, check, gap string) Type {
	if t.Gaps == nil {
		t.Gaps = map[string]string{}
	}
	t.Gaps[check] = gap
	return t
}

func TestValidate(t *testing.T) {
	t.Parallel()
	gitlab := func(signed, dangerous Status) Type {
		return Type{
			RepoType:     clients.RepoTypeGitLab,
			Capabilities: []Capability{Files, Releases, GitLabCI},
			Status: map[string]Status{
				checknames.SignedReleases:    signed,
				checknames.DangerousWorkflow: dangerous,
			},
		}
	}
	tests := []struct {
		name  string
		decl  Declarations
		wants []string
	}{
		{
			name: "valid declarations",
			decl: Declarations{gitlab(NotSupported, NotApplicable)},
		},
		{
			name: "enabled check without a capability",
			decl: Declarations{gitlab(Runs, NotApplicable)},
			wants: []string{
				"invalid check support declaration: Signed-Releases has status \"runs\" on GitLab " +
					"but needs release assets, which GitLab does not declare",
			},
		},
		{
			name: "concept missing on the forge",
			decl: Declarations{withGap(gitlab(NotSupported, RunsWithGaps), checknames.DangerousWorkflow, "Gap.")},
			wants: []string{
				"invalid check support declaration: Dangerous-Workflow has status \"runs with documented gaps\" " +
					"on GitLab but needs GitHub Actions workflows, which GitLab does not declare",
			},
		},
		{
			name: "experimental check without a capability",
			decl: Declarations{gitlab(Experimental, NotApplicable)},
			wants: []string{
				"invalid check support declaration: Signed-Releases has status \"experimental\" on GitLab " +
					"but needs release assets, which GitLab does not declare",
			},
		},
		{
			name: "new repository type without a status",
			decl: Declarations{
				gitlab(NotSupported, NotApplicable),
				{RepoType: "Forgejo", Status: map[string]Status{checknames.SignedReleases: NotSupported}},
			},
			wants: []string{
				"invalid check support declaration: Forgejo has no status for check Dangerous-Workflow",
			},
		},
		{
			name: "invalid status",
			decl: Declarations{gitlab(NotSupported, 0)},
			wants: []string{
				"invalid check support declaration: GitLab has an invalid status 0 for check Dangerous-Workflow",
			},
		},
		{
			name: "status for an unregistered check",
			decl: Declarations{func() Type {
				g := gitlab(NotSupported, NotApplicable)
				g.Status["Not-A-Check"] = Runs
				return g
			}()},
			wants: []string{
				"invalid check support declaration: GitLab has a status for unregistered check Not-A-Check",
			},
		},
		{
			name: "runs with documented gaps and gap text",
			decl: Declarations{withGap(gitlab(NotSupported, NotApplicable), checknames.SignedReleases, "Gap.")},
			wants: []string{
				"invalid check support declaration: Signed-Releases has gap text on GitLab but status \"not supported\"",
			},
		},
		{
			name: "runs with documented gaps without gap text",
			decl: Declarations{func() Type {
				g := gitlab(NotSupported, NotApplicable)
				g.Capabilities = append(g.Capabilities, GitHubActions)
				g.Status[checknames.DangerousWorkflow] = RunsWithGaps
				return g
			}()},
			wants: []string{
				"invalid check support declaration: Dangerous-Workflow has status \"runs with documented gaps\" " +
					"on GitLab but no gap text",
			},
		},
		{
			name: "blank gap text",
			decl: Declarations{func() Type {
				g := withGap(gitlab(NotSupported, NotApplicable), checknames.DangerousWorkflow, " \n")
				g.Capabilities = append(g.Capabilities, GitHubActions)
				g.Status[checknames.DangerousWorkflow] = RunsWithGaps
				return g
			}()},
			wants: []string{
				"invalid check support declaration: Dangerous-Workflow has status \"runs with documented gaps\" " +
					"on GitLab but no gap text",
			},
		},
		{
			name: "gap text for an unregistered check",
			decl: Declarations{withGap(gitlab(NotSupported, NotApplicable), "Not-A-Check", "Gap.")},
			wants: []string{
				"invalid check support declaration: GitLab has gap text for unregistered check Not-A-Check",
			},
		},
		{
			name: "type declared twice",
			decl: Declarations{gitlab(NotSupported, NotApplicable), gitlab(NotSupported, NotApplicable)},
			wants: []string{
				"invalid check support declaration: GitLab is declared more than once",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			errs := tt.decl.Validate(testNeeds())
			var got []string
			for _, err := range errs {
				if !errors.Is(err, errDeclaration) {
					t.Errorf("error %v does not wrap errDeclaration", err)
				}
				got = append(got, err.Error())
			}
			if diff := cmp.Diff(tt.wants, got); diff != "" {
				t.Errorf("Validate (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()
	d := Default()
	tests := []struct {
		name     string
		repoType clients.RepoType
		check    string
		want     Status
		wantOK   bool
	}{
		{name: "declared", repoType: clients.RepoTypeGitLab, check: "SBOM", want: Runs, wantOK: true},
		{name: "runs with documented gaps", repoType: clients.RepoTypeGitLab, check: "License", want: RunsWithGaps, wantOK: true},
		{name: "case-insensitive", repoType: clients.RepoTypeGitLab, check: "signed-releases", want: NotSupported, wantOK: true},
		{name: "unknown check", repoType: clients.RepoTypeGitHub, check: "Not-A-Check"},
		{name: "unknown type", repoType: "Forgejo", check: "License"},
		{name: "empty type", repoType: "", check: "License"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := d.Status(tt.repoType, tt.check)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("Status(%q, %q) = %v, %v; want %v, %v", tt.repoType, tt.check, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// TestRunsOn pins each check's runnable types to the repos: lines checks.yaml
// had before the declarations existed.
func TestRunsOn(t *testing.T) {
	t.Parallel()
	const (
		gh    = clients.RepoTypeGitHub
		gl    = clients.RepoTypeGitLab
		gt    = clients.RepoTypeGitea
		ado   = clients.RepoTypeAzureDevOps
		local = clients.RepoTypeLocal
	)
	want := map[string][]clients.RepoType{
		checknames.BinaryArtifacts:      {gh, gl, gt, ado, local},
		checknames.BranchProtection:     {gh, gl, gt, ado},
		checknames.CIIBestPractices:     {gh, gl, gt, ado},
		checknames.CITests:              {gh, gl, ado},
		checknames.CodeReview:           {gh, gl, ado},
		checknames.Contributors:         {gh, ado},
		checknames.DangerousWorkflow:    {gh, local},
		checknames.DependencyUpdateTool: {gh, gl, gt, ado, local},
		checknames.Fuzzing:              {gh, gl, gt, ado, local},
		checknames.License:              {gh, gl, gt, ado, local},
		checknames.Maintained:           {gh, gl, gt},
		checknames.Packaging:            {gh, local},
		checknames.PinnedDependencies:   {gh, gl, gt, ado, local},
		checknames.SAST:                 {gh, ado, local},
		checknames.SBOM:                 {gh, gl, gt},
		checknames.SecurityPolicy:       {gh, gl, gt, ado, local},
		checknames.SignedReleases:       {gh, gt},
		checknames.TokenPermissions:     {gh, local},
		checknames.Vulnerabilities:      {gh, gl, gt, ado, local},
		checknames.Webhooks:             {gh},
	}
	d := Default()
	for _, check := range checknames.AllValidChecks {
		if diff := cmp.Diff(want[check], d.RunsOn(check)); diff != "" {
			t.Errorf("RunsOn(%s) (-want +got):\n%s", check, diff)
		}
	}
	if len(want) != len(checknames.AllValidChecks) {
		t.Errorf("want covers %d checks, checknames has %d", len(want), len(checknames.AllValidChecks))
	}
}

func TestStatusString(t *testing.T) {
	t.Parallel()
	got := []string{}
	for s := Runs; s <= NotSupported+1; s++ {
		got = append(got, s.String())
	}
	want := []string{
		"runs", "runs with documented gaps", "experimental", "not applicable", "not supported",
		"invalid status 6",
	}
	if !slices.Equal(got, want) {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
