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

package checkdef

import (
	"errors"
	"fmt"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/checks/evaluation"
	"github.com/ossf/scorecard/v5/checks/raw"
	"github.com/ossf/scorecard/v5/checks/raw/github"
	"github.com/ossf/scorecard/v5/checks/raw/gitlab"
	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/clients/localdir"
	"github.com/ossf/scorecard/v5/internal/checknames"
	cs "github.com/ossf/scorecard/v5/internal/checksupport"
	"github.com/ossf/scorecard/v5/internal/forge"
	"github.com/ossf/scorecard/v5/probes"
)

// BinaryArtifacts is the Binary-Artifacts check.
//
// Gradle wrapper validation also uses workflow runs and commits when
// the client serves them.
var BinaryArtifacts = define(
	checknames.BinaryArtifacts,
	raw.BinaryArtifacts,
	func(r *checker.RawResults, data checker.BinaryArtifactData) { r.BinaryArtifactResults = data },
	probes.BinaryArtifacts,
	evaluation.BinaryArtifacts,
).supports(checker.CommitBased, checker.FileBased).needs(cs.Files)

// BranchProtection is the Branch-Protection check.
//
// Release branches come from releases when the client serves them.
var BranchProtection = define(
	checknames.BranchProtection,
	raw.BranchProtection,
	func(r *checker.RawResults, data checker.BranchProtectionsData) { r.BranchProtectionResults = data },
	probes.BranchProtection,
	evaluation.BranchProtection,
).needs(cs.BranchProtection, cs.Files)

// CIIBestPractices is the CII-Best-Practices check.
var CIIBestPractices = define(
	checknames.CIIBestPractices,
	raw.CIIBestPractices,
	func(r *checker.RawResults, data checker.CIIBestPracticesData) { r.CIIBestPracticesResults = data },
	probes.CIIBestPractices,
	evaluation.CIIBestPractices,
).needs(cs.RepositoryURL)

// CITests is the CI-Tests check.
var CITests = define(
	checknames.CITests,
	func(c *checker.CheckRequest) (checker.CITestData, error) { return raw.CITests(c.RepoClient) },
	func(r *checker.RawResults, data checker.CITestData) { r.CITestResults = data },
	probes.CITests,
	evaluation.CITests,
).supports(checker.CommitBased).needs(cs.Commits, cs.CheckRuns, cs.Statuses)

// CodeReview is the Code-Review check.
var CodeReview = define(
	checknames.CodeReview,
	func(c *checker.CheckRequest) (checker.CodeReviewData, error) { return raw.CodeReview(c.RepoClient) },
	func(r *checker.RawResults, data checker.CodeReviewData) { r.CodeReviewResults = data },
	probes.CodeReview,
	evaluation.CodeReview,
).supports(checker.CommitBased).needs(cs.Commits)

// Contributors is the Contributors check.
var Contributors = define(
	checknames.Contributors,
	raw.Contributors,
	func(r *checker.RawResults, data checker.ContributorsData) { r.ContributorsResults = data },
	probes.Contributors,
	evaluation.Contributors,
).needs(cs.Contributors)

// DangerousWorkflow is the Dangerous-Workflow check.
var DangerousWorkflow = define(
	checknames.DangerousWorkflow,
	raw.DangerousWorkflow,
	func(r *checker.RawResults, data checker.DangerousWorkflowData) { r.DangerousWorkflowResults = data },
	probes.DangerousWorkflows,
	evaluation.DangerousWorkflow,
).supports(checker.CommitBased, checker.FileBased).needs(cs.Files, cs.GitHubActions)

// DependencyUpdateTool is the Dependency-Update-Tool check.
//
// Dependabot commits come from commit search when the client serves it.
var DependencyUpdateTool = define(
	checknames.DependencyUpdateTool,
	func(c *checker.CheckRequest) (checker.DependencyUpdateToolData, error) {
		return raw.DependencyUpdateTool(c.RepoClient)
	},
	func(r *checker.RawResults, data checker.DependencyUpdateToolData) {
		r.DependencyUpdateToolResults = data
	},
	probes.DependencyToolUpdates,
	evaluation.DependencyUpdateTool,
).supports(checker.FileBased).needs(cs.Files)

// Fuzzing is the Fuzzing check.
//
// The OSS-Fuzz lookup uses its own client, not the repository's.
var Fuzzing = define(
	checknames.Fuzzing,
	raw.Fuzzing,
	func(r *checker.RawResults, data checker.FuzzingData) { r.FuzzingResults = data },
	probes.Fuzzing,
	evaluation.Fuzzing,
).supports(checker.FileBased).needs(cs.Files, cs.Languages)

// License is the License check.
//
// The forge's license detection is used when the client serves it.
var License = define(
	checknames.License,
	raw.License,
	func(r *checker.RawResults, data checker.LicenseData) { r.LicenseResults = data },
	probes.License,
	evaluation.License,
).supports(checker.CommitBased, checker.FileBased).needs(cs.Files)

// Maintained is the Maintained check.
var Maintained = define(
	checknames.Maintained,
	raw.Maintained,
	func(r *checker.RawResults, data checker.MaintainedData) { r.MaintainedResults = data },
	probes.Maintained,
	evaluation.Maintained,
).needs(cs.RepositoryMetadata, cs.Commits, cs.Issues)

// Packaging is the Packaging check. Probe mode collects only from GitHub
// and GitLab clients.
//
// GitHub's collector also uses workflow runs when the client serves
// them. GitLab's collector needs GitLab CI instead of GitHub Actions,
// but Packaging does not run on GitLab.
var Packaging = withProbeMode(
	define(
		checknames.Packaging,
		collectPackaging,
		storePackaging,
		probes.Packaging,
		evaluation.Packaging,
	),
	collectPackagingProbeMode,
	storePackaging,
).supports(checker.FileBased).needs(cs.Files, cs.GitHubActions)

func storePackaging(r *checker.RawResults, data checker.PackagingData) { r.PackagingResults = data }

var errPackagingProbeModeClient = errors.New("unsupported repository client")

// packagingCollector returns the Packaging collector the client's forge
// names, if any.
func packagingCollector(c clients.RepoClient) func(*checker.CheckRequest) (checker.PackagingData, error) {
	e, ok := forge.ForClient(c)
	if !ok {
		return nil
	}
	switch e.Packaging {
	case forge.GitHubPackaging:
		return github.Packaging
	case forge.GitLabPackaging:
		return gitlab.Packaging
	case forge.NoPackaging:
	}
	return nil
}

// collectPackagingProbeMode uses the collector the client's forge names
// and returns an error for any other client.
func collectPackagingProbeMode(c *checker.CheckRequest) (checker.PackagingData, error) {
	collect := packagingCollector(c.RepoClient)
	if collect == nil {
		return checker.PackagingData{}, errPackagingProbeModeClient
	}
	data, err := collect(c)
	if err != nil {
		// CollectRawData adds the context, so keep the collector's error text.
		return data, fmt.Errorf("%w", err)
	}
	return data, nil
}

// collectPackaging uses the collector the client's forge names. A local
// directory may hold either platform's workflows, so it runs both and
// reports the GitHub error first. Other clients get no packaging data.
func collectPackaging(c *checker.CheckRequest) (checker.PackagingData, error) {
	var data checker.PackagingData
	var err error
	if _, ok := c.RepoClient.(*localdir.Client); ok {
		dataGithub, errGithub := github.Packaging(c)
		dataGitlab, errGitlab := gitlab.Packaging(c)
		data.Packages = append(data.Packages, dataGithub.Packages...)
		data.Packages = append(data.Packages, dataGitlab.Packages...)
		if errGithub != nil {
			err = errGithub
		} else {
			err = errGitlab
		}
	} else if collect := packagingCollector(c.RepoClient); collect != nil {
		data, err = collect(c)
	}
	if err != nil {
		// Run adds the context, so keep the collector's error text.
		return data, fmt.Errorf("%w", err)
	}
	return data, nil
}

// PinnedDependencies is the Pinned-Dependencies check.
//
// Immutable releases are checked when the client serves them.
var PinnedDependencies = define(
	checknames.PinnedDependencies,
	raw.PinningDependencies,
	func(r *checker.RawResults, data checker.PinningDependenciesData) { r.PinningDependenciesResults = data },
	probes.PinnedDependencies,
	evaluation.PinningDependencies,
).supports(checker.CommitBased, checker.FileBased).needs(cs.Files)

// SAST is the SAST check.
//
// Commits and their check runs are used when the client serves commits.
var SAST = define(
	checknames.SAST,
	raw.SAST,
	func(r *checker.RawResults, data checker.SASTData) { r.SASTResults = data },
	probes.SAST,
	evaluation.SAST,
).supports(checker.FileBased).needs(cs.Files)

// SBOM is the SBOM check. It runs only when SCORECARD_EXPERIMENTAL is set.
//
// Release assets are used when the client serves releases.
var SBOM = define(
	checknames.SBOM,
	raw.SBOM,
	func(r *checker.RawResults, data checker.SBOMData) { r.SBOMResults = data },
	probes.SBOM,
	evaluation.SBOM,
).experimental("SBOM").needs(cs.Files)

// SecurityPolicy is the Security-Policy check.
//
// The organization repository is used when the client serves it.
var SecurityPolicy = define(
	checknames.SecurityPolicy,
	raw.SecurityPolicy,
	func(r *checker.RawResults, data checker.SecurityPolicyData) { r.SecurityPolicyResults = data },
	probes.SecurityPolicy,
	evaluation.SecurityPolicy,
).supports(checker.CommitBased, checker.FileBased).needs(cs.Files)

// SignedReleases is the Signed-Releases check.
var SignedReleases = define(
	checknames.SignedReleases,
	raw.SignedReleases,
	func(r *checker.RawResults, data checker.SignedReleasesData) { r.SignedReleasesResults = data },
	probes.SignedReleases,
	evaluation.SignedReleases,
).needs(cs.Releases, cs.ReleaseAssets)

// TokenPermissions is the Token-Permissions check.
var TokenPermissions = define(
	checknames.TokenPermissions,
	raw.TokenPermissions,
	func(r *checker.RawResults, data checker.TokenPermissionsData) { r.TokenPermissionsResults = data },
	probes.TokenPermissions,
	evaluation.TokenPermissions,
).supports(checker.CommitBased, checker.FileBased).needs(cs.Files, cs.GitHubActions)

// Vulnerabilities is the Vulnerabilities check.
//
// The latest commit is used when the client serves commits.
var Vulnerabilities = define(
	checknames.Vulnerabilities,
	raw.Vulnerabilities,
	func(r *checker.RawResults, data checker.VulnerabilitiesData) { r.VulnerabilitiesResults = data },
	probes.Vulnerabilities,
	evaluation.Vulnerabilities,
).supports(checker.CommitBased, checker.FileBased).needs(cs.Files)

// Webhooks is the Webhooks check. It runs only when SCORECARD_EXPERIMENTAL
// is set.
var Webhooks = define(
	checknames.Webhooks,
	raw.WebHook,
	func(r *checker.RawResults, data checker.WebhooksData) { r.WebhookResults = data },
	probes.Webhook,
	evaluation.Webhooks,
).experimental("Webhook").needs(cs.Webhooks)

// definitions is every check's definition.
var definitions = []*Definition{
	BinaryArtifacts,
	BranchProtection,
	CIIBestPractices,
	CITests,
	CodeReview,
	Contributors,
	DangerousWorkflow,
	DependencyUpdateTool,
	Fuzzing,
	License,
	Maintained,
	Packaging,
	PinnedDependencies,
	SAST,
	SBOM,
	SecurityPolicy,
	SignedReleases,
	TokenPermissions,
	Vulnerabilities,
	Webhooks,
}

// Needs returns the capabilities each check cannot run without, by check
// name.
func Needs() map[string][]cs.Capability {
	m := make(map[string][]cs.Capability, len(definitions))
	for _, d := range definitions {
		m[d.name] = d.capabilities
	}
	return m
}

// byName looks up a definition by check name for probe mode.
var byName = func() map[string]*Definition {
	m := make(map[string]*Definition, len(definitions))
	for _, d := range definitions {
		m[d.name] = d
	}
	return m
}()
