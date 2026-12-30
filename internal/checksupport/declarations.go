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
	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/internal/checknames"
)

// gitLabNotValidated is the gap text for checks that run on GitLab but
// whose results there were never validated.
const gitLabNotValidated = "This check runs on GitLab, but its results on GitLab " +
	"have not been validated yet. See " +
	"[#3067](https://github.com/ossf/scorecard/issues/3067)."

const giteaNotValidated = "This check runs on Gitea/Forgejo, but its results on Gitea/Forgejo " +
	"have not been validated yet."

// declarations lists the repository types in the order checks.yaml names
// them. A check that doesn't run on a type is not applicable when the
// platform lacks what the check examines, and not supported otherwise.
var declarations = Declarations{
	{
		RepoType: clients.RepoTypeGitHub,
		Capabilities: []Capability{
			Files, Commits, CommitSearch, Issues, Releases, ReleaseAssets,
			ImmutableReleases, Contributors, BranchProtection, CheckRuns,
			Statuses, WorkflowRuns, Webhooks, CodeSearch, Languages, Licenses,
			OrgRepository, RepositoryMetadata,
			RepositoryURL, GitHubActions,
		},
		Status: map[string]Status{
			checknames.BinaryArtifacts:      Runs,
			checknames.BranchProtection:     Runs,
			checknames.CIIBestPractices:     Runs,
			checknames.CITests:              Runs,
			checknames.CodeReview:           Runs,
			checknames.Contributors:         Runs,
			checknames.DangerousWorkflow:    Runs,
			checknames.DependencyUpdateTool: Runs,
			checknames.Fuzzing:              Runs,
			checknames.License:              Runs,
			checknames.Maintained:           Runs,
			checknames.Packaging:            Runs,
			checknames.PinnedDependencies:   Runs,
			checknames.SAST:                 Runs,
			checknames.SBOM:                 Runs,
			checknames.SecurityPolicy:       Runs,
			checknames.SignedReleases:       Runs,
			checknames.TokenPermissions:     Runs,
			checknames.Vulnerabilities:      Runs,
			checknames.Webhooks:             Runs,
		},
	},
	{
		RepoType: clients.RepoTypeGitLab,
		// The GitLab client returns ErrUnsupportedFeature for
		// IsReleaseImmutable and GetOrgRepoClient.
		Capabilities: []Capability{
			Files, Commits, CommitSearch, Issues, Releases, ReleaseAssets,
			Contributors, BranchProtection, CheckRuns, Statuses, WorkflowRuns,
			Webhooks, CodeSearch, Languages, Licenses, RepositoryMetadata,
			RepositoryURL, GitLabCI,
		},
		Status: map[string]Status{
			checknames.BinaryArtifacts:      Runs,
			checknames.BranchProtection:     Runs,
			checknames.CIIBestPractices:     RunsWithGaps,
			checknames.CITests:              Runs,
			checknames.CodeReview:           Runs,
			checknames.Contributors:         NotSupported,
			checknames.DangerousWorkflow:    NotApplicable,
			checknames.DependencyUpdateTool: Runs,
			checknames.Fuzzing:              RunsWithGaps,
			checknames.License:              RunsWithGaps,
			checknames.Maintained:           RunsWithGaps,
			checknames.Packaging:            NotSupported,
			checknames.PinnedDependencies:   RunsWithGaps,
			checknames.SAST:                 NotSupported,
			checknames.SBOM:                 Runs,
			checknames.SecurityPolicy:       RunsWithGaps,
			checknames.SignedReleases:       NotSupported,
			checknames.TokenPermissions:     NotApplicable,
			checknames.Vulnerabilities:      RunsWithGaps,
			checknames.Webhooks:             NotSupported,
		},
		Gaps: map[string]string{
			checknames.CIIBestPractices:   gitLabNotValidated,
			checknames.Fuzzing:            gitLabNotValidated,
			checknames.License:            gitLabNotValidated,
			checknames.Maintained:         gitLabNotValidated,
			checknames.PinnedDependencies: gitLabNotValidated,
			checknames.SecurityPolicy:     gitLabNotValidated,
			checknames.Vulnerabilities:    gitLabNotValidated,
		},
	},
	{
		RepoType: clients.RepoTypeGitea,
		// The Gitea/Forgejo client returns ErrUnsupportedFeature for
		// GetOrgRepoClient, ListLicenses, IsReleaseImmutable,
		// ListContributors, ListCheckRunsForRef, ListWebhooks, and
		// filename-filtered ListSuccessfulWorkflowRuns.
		Capabilities: []Capability{
			Files, Commits, Issues, Releases, ReleaseAssets,
			BranchProtection, Statuses, WorkflowRuns, Languages,
			RepositoryMetadata, RepositoryURL,
		},
		Status: map[string]Status{
			checknames.BinaryArtifacts:      RunsWithGaps,
			checknames.BranchProtection:     RunsWithGaps,
			checknames.CIIBestPractices:     RunsWithGaps,
			checknames.CITests:              NotSupported,
			checknames.CodeReview:           NotSupported,
			checknames.Contributors:         NotSupported,
			checknames.DangerousWorkflow:    NotApplicable,
			checknames.DependencyUpdateTool: RunsWithGaps,
			checknames.Fuzzing:              RunsWithGaps,
			checknames.License:              RunsWithGaps,
			checknames.Maintained:           RunsWithGaps,
			checknames.Packaging:            NotSupported,
			checknames.PinnedDependencies:   RunsWithGaps,
			checknames.SAST:                 NotSupported,
			checknames.SBOM:                 RunsWithGaps,
			checknames.SecurityPolicy:       RunsWithGaps,
			checknames.SignedReleases:       RunsWithGaps,
			checknames.TokenPermissions:     NotApplicable,
			checknames.Vulnerabilities:      RunsWithGaps,
			checknames.Webhooks:             NotSupported,
		},
		Gaps: map[string]string{
			checknames.BinaryArtifacts:      giteaNotValidated,
			checknames.BranchProtection:     giteaNotValidated,
			checknames.CIIBestPractices:     giteaNotValidated,
			checknames.DependencyUpdateTool: giteaNotValidated,
			checknames.Fuzzing:              giteaNotValidated,
			checknames.License:              giteaNotValidated,
			checknames.Maintained:           giteaNotValidated,
			checknames.PinnedDependencies:   giteaNotValidated,
			checknames.SBOM:                 giteaNotValidated,
			checknames.SecurityPolicy:       giteaNotValidated,
			checknames.SignedReleases:       giteaNotValidated,
			checknames.Vulnerabilities:      giteaNotValidated,
		},
	},
	{
		RepoType: clients.RepoTypeAzureDevOps,
		// The Azure DevOps client returns ErrUnsupportedFeature for
		// GetOrgRepoClient, ListLicenses, and IsReleaseImmutable. Its
		// releases are tags, which have no assets.
		Capabilities: []Capability{
			Files, Commits, CommitSearch, Issues, Releases, Contributors,
			BranchProtection, CheckRuns, Statuses, WorkflowRuns, Webhooks,
			CodeSearch, Languages, RepositoryMetadata,
			RepositoryURL,
		},
		Status: map[string]Status{
			checknames.BinaryArtifacts:      Runs,
			checknames.BranchProtection:     Runs,
			checknames.CIIBestPractices:     Runs,
			checknames.CITests:              Runs,
			checknames.CodeReview:           Runs,
			checknames.Contributors:         Runs,
			checknames.DangerousWorkflow:    NotApplicable,
			checknames.DependencyUpdateTool: Runs,
			checknames.Fuzzing:              Runs,
			checknames.License:              Runs,
			checknames.Maintained:           NotSupported,
			checknames.Packaging:            NotSupported,
			checknames.PinnedDependencies:   Runs,
			checknames.SAST:                 Runs,
			checknames.SBOM:                 NotSupported,
			checknames.SecurityPolicy:       Runs,
			checknames.SignedReleases:       NotSupported,
			checknames.TokenPermissions:     NotApplicable,
			checknames.Vulnerabilities:      Runs,
			checknames.Webhooks:             NotSupported,
		},
	},
	{
		RepoType: clients.RepoTypeLocal,
		// The local directory client serves files only. Its
		// ListProgrammingLanguages reports every language rather than
		// detecting them. A directory may hold either platform's workflow
		// files, which the client reads as files.
		Capabilities: []Capability{
			Files, Languages,
			GitHubActions, GitLabCI,
		},
		Status: map[string]Status{
			checknames.BinaryArtifacts:      Runs,
			checknames.BranchProtection:     NotApplicable,
			checknames.CIIBestPractices:     NotApplicable,
			checknames.CITests:              NotApplicable,
			checknames.CodeReview:           NotApplicable,
			checknames.Contributors:         NotApplicable,
			checknames.DangerousWorkflow:    Runs,
			checknames.DependencyUpdateTool: Runs,
			checknames.Fuzzing:              Runs,
			checknames.License:              Runs,
			checknames.Maintained:           NotApplicable,
			checknames.Packaging:            Runs,
			checknames.PinnedDependencies:   Runs,
			checknames.SAST:                 Runs,
			checknames.SBOM:                 NotSupported,
			checknames.SecurityPolicy:       Runs,
			checknames.SignedReleases:       NotApplicable,
			checknames.TokenPermissions:     Runs,
			checknames.Vulnerabilities:      Runs,
			checknames.Webhooks:             NotApplicable,
		},
	},
}
