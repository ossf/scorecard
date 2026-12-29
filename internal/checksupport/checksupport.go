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

// Package checksupport declares, for each repository type, the capabilities
// its client provides and the status of every check on it.
//
// The status decides whether a check runs on a type. The capabilities only
// validate the status: a check that may run on a type must not need a
// capability the type does not declare.
package checksupport

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ossf/scorecard/v5/clients"
)

// Capability is something a check needs from a repository type: data its
// client returns, or a platform concept the check assumes.
type Capability string

// Data capabilities group RepoClient methods.
const (
	// Files is the repository's file tree: ListFiles, GetFileReader, and
	// LocalPath.
	Files Capability = "files"
	// Commits is ListCommits, with each commit's merge request.
	Commits Capability = "commits"
	// CommitSearch is SearchCommits.
	CommitSearch Capability = "commit search"
	// Issues is ListIssues.
	Issues Capability = "issues"
	// Releases is ListReleases.
	Releases Capability = "releases"
	// ReleaseAssets is the assets attached to each release ListReleases
	// returns.
	ReleaseAssets Capability = "release assets"
	// ImmutableReleases is IsReleaseImmutable.
	ImmutableReleases Capability = "immutable releases"
	// Contributors is ListContributors.
	Contributors Capability = "contributors"
	// BranchProtection is GetDefaultBranch and GetBranch with each branch's
	// protection rules.
	BranchProtection Capability = "branch protection"
	// CheckRuns is ListCheckRunsForRef.
	CheckRuns Capability = "check runs"
	// Statuses is ListStatuses.
	Statuses Capability = "statuses"
	// WorkflowRuns is ListSuccessfulWorkflowRuns.
	WorkflowRuns Capability = "workflow runs"
	// Webhooks is ListWebhooks.
	Webhooks Capability = "webhooks"
	// CodeSearch is Search.
	CodeSearch Capability = "code search"
	// Languages is ListProgrammingLanguages.
	Languages Capability = "languages"
	// Licenses is ListLicenses.
	Licenses Capability = "licenses"
	// OrgRepository is GetOrgRepoClient.
	OrgRepository Capability = "organization repository"
	// RepositoryMetadata is IsArchived and GetCreatedAt.
	RepositoryMetadata Capability = "repository metadata"
)

// Concept capabilities name platform features a check assumes.
const (
	// RepositoryURL means the repository has a forge URL that outside
	// services, such as the OpenSSF Best Practices badge, key on.
	RepositoryURL Capability = "repository URL"
	// GitHubActions means GitHub Actions workflows under .github/workflows
	// apply to the repository.
	GitHubActions Capability = "GitHub Actions workflows"
	// GitLabCI means GitLab CI pipelines in .gitlab-ci.yml apply to the
	// repository.
	GitLabCI Capability = "GitLab CI pipelines"
)

// Status is the status of a check on a repository type.
type Status int

const (
	// Runs means the check runs on the type.
	Runs Status = iota + 1
	// RunsWithGaps means the check runs on the type, with gaps the check's
	// documentation describes.
	RunsWithGaps
	// Experimental means the check runs on the type only when
	// SCORECARD_EXPERIMENTAL is set.
	Experimental
	// NotApplicable means the platform lacks what the check examines.
	NotApplicable
	// NotSupported means Scorecard does not run the check on the type yet.
	NotSupported
)

// String returns the status as it reads in messages.
func (s Status) String() string {
	switch s {
	case Runs:
		return "runs"
	case RunsWithGaps:
		return "runs with documented gaps"
	case Experimental:
		return "experimental"
	case NotApplicable:
		return "not applicable"
	case NotSupported:
		return "not supported"
	}
	return fmt.Sprintf("invalid status %d", int(s))
}

// Runs reports whether a check with this status runs by default.
func (s Status) Runs() bool {
	return s == Runs || s == RunsWithGaps
}

// mayRun reports whether a check with this status can run at all, so its
// capability needs must be met.
func (s Status) mayRun() bool {
	return s.Runs() || s == Experimental
}

// Type declares one repository type.
type Type struct {
	// Status is each check's status on the type, by check name.
	Status map[string]Status
	// Gaps is the hand-written Markdown gap text, by check name, for each
	// check whose status is runs with documented gaps, and for no other.
	Gaps map[string]string
	// RepoType is the repository type.
	RepoType clients.RepoType
	// Capabilities are what the type's client provides.
	Capabilities []Capability
}

// Declarations are the declared repository types, in documentation order.
type Declarations []Type

var errDeclaration = errors.New("invalid check support declaration")

// Default returns a copy of the declarations Scorecard uses.
func Default() Declarations {
	d := make(Declarations, len(declarations))
	for i := range declarations {
		d[i] = Type{
			RepoType:     declarations[i].RepoType,
			Capabilities: slices.Clone(declarations[i].Capabilities),
			Status:       maps.Clone(declarations[i].Status),
			Gaps:         maps.Clone(declarations[i].Gaps),
		}
	}
	return d
}

// Status returns the status of the named check on repository type t. The
// check name matches case-insensitively. It returns false when t is not
// declared or has no status for the check.
func (d Declarations) Status(t clients.RepoType, check string) (Status, bool) {
	for i := range d {
		if d[i].RepoType != t {
			continue
		}
		for name, s := range d[i].Status {
			if strings.EqualFold(name, check) {
				return s, true
			}
		}
		return 0, false
	}
	return 0, false
}

// RunsOn returns, in declaration order, the repository types where the
// named check's status is runs or runs with documented gaps.
func (d Declarations) RunsOn(check string) []clients.RepoType {
	var ret []clients.RepoType
	for i := range d {
		if s, ok := d.Status(d[i].RepoType, check); ok && s.Runs() {
			ret = append(ret, d[i].RepoType)
		}
	}
	return ret
}

// Validate checks the declarations against the registered checks and the
// capabilities each needs, keyed by check name. It returns one error per
// problem: a type with no status, or an invalid one, for a registered
// check; a status or gap text for an unregistered check; a status of runs
// with documented gaps without gap text, or gap text with any other
// status; and a check that may run on a type needing a capability the type
// does not declare.
func (d Declarations) Validate(needs map[string][]Capability) []error {
	checks := make([]string, 0, len(needs))
	for name := range needs {
		checks = append(checks, name)
	}
	slices.Sort(checks)

	var errs []error
	seen := map[clients.RepoType]bool{}
	for i := range d {
		t := &d[i]
		if seen[t.RepoType] {
			errs = append(errs, fmt.Errorf("%w: %s is declared more than once", errDeclaration, t.RepoType))
			continue
		}
		seen[t.RepoType] = true

		for _, check := range checks {
			s, ok := t.Status[check]
			switch {
			case !ok:
				errs = append(errs, fmt.Errorf("%w: %s has no status for check %s",
					errDeclaration, t.RepoType, check))
				continue
			case s < Runs || s > NotSupported:
				errs = append(errs, fmt.Errorf("%w: %s has an %s for check %s",
					errDeclaration, t.RepoType, s, check))
				continue
			}
			gap, hasGap := t.Gaps[check]
			switch {
			case s == RunsWithGaps && strings.TrimSpace(gap) == "":
				errs = append(errs, fmt.Errorf("%w: %s has status %q on %s but no gap text",
					errDeclaration, check, s, t.RepoType))
			case s != RunsWithGaps && hasGap:
				errs = append(errs, fmt.Errorf("%w: %s has gap text on %s but status %q",
					errDeclaration, check, t.RepoType, s))
			}
			if !s.mayRun() {
				continue
			}
			for _, c := range needs[check] {
				if !slices.Contains(t.Capabilities, c) {
					errs = append(errs, fmt.Errorf("%w: %s has status %q on %s but needs %s, which %s does not declare",
						errDeclaration, check, s, t.RepoType, c, t.RepoType))
				}
			}
		}

		errs = append(errs, unregistered(t.RepoType, "a status", slices.Collect(maps.Keys(t.Status)), needs)...)
		errs = append(errs, unregistered(t.RepoType, "gap text", slices.Collect(maps.Keys(t.Gaps)), needs)...)
	}
	return errs
}

// unregistered returns one error, in name order, for each of names that
// needs does not register. what says what type t has for the check.
func unregistered(t clients.RepoType, what string, names []string, needs map[string][]Capability) []error {
	slices.Sort(names)
	var errs []error
	for _, name := range names {
		if _, ok := needs[name]; !ok {
			errs = append(errs, fmt.Errorf("%w: %s has %s for unregistered check %s",
				errDeclaration, t, what, name))
		}
	}
	return errs
}
