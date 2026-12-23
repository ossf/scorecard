// Copyright 2020 OpenSSF Scorecard Authors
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

package raw

import (
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/github/actions-lockfile/go/pkg/lockfile"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"go.uber.org/mock/gomock"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	mockrepo "github.com/ossf/scorecard/v5/clients/mockclients"
	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/internal/dotnet/properties"
	"github.com/ossf/scorecard/v5/remediation"
	scut "github.com/ossf/scorecard/v5/utests"
)

func TestGithubWorkflowPinning(t *testing.T) {
	t.Parallel()

	//nolint:govet
	tests := []struct {
		warns    int
		err      error
		name     string
		filename string
	}{
		{
			name:     "empty file",
			filename: "./testdata/.github/workflows/github-workflow-empty.yaml",
		},
		{
			name:     "comments only",
			filename: "./testdata/.github/workflows/github-workflow-comments.yaml",
		},
		{
			name:     "Pinned workflow",
			filename: "./testdata/.github/workflows/workflow-pinned.yaml",
		},
		{
			name:     "Local action workflow",
			filename: "./testdata/.github/workflows/workflow-local-action.yaml",
		},
		{
			name:     "Non-pinned workflow",
			filename: "./testdata/.github/workflows/workflow-not-pinned.yaml",
			warns:    2,
		},
		{
			name:     "Non-yaml file",
			filename: "../testdata/script.sh",
		},
		{
			name:     "Matrix as expression",
			filename: "./testdata/.github/workflows/github-workflow-matrix-expression.yaml",
		},
		{
			name:     "Can't detect OS, but still detects unpinned Actions",
			filename: "./testdata/.github/workflows/github-workflow-unknown-os.yaml",
			warns:    2, // 1 in job with unknown OS, 1 in job with known OS
		},
		{
			name:     "YAML anchor usage doesn't panic",
			filename: "./testdata/.github/workflows/workflow-anchor.yaml",
			warns:    2, // anchor definition and its alias are both unpinned
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error

			content, err = os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			p := strings.Replace(tt.filename, "./testdata/", "", 1)
			p = strings.Replace(p, "../testdata/", "", 1)

			var r checker.PinningDependenciesData

			_, err = validateGitHubActionWorkflow(p, content, &r,
				(*checker.CheckRequest)(nil), (*immutableReleaseCache)(nil), (*lockfile.File)(nil))
			if !errCmp(err, tt.err) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}

			if err != nil {
				return
			}

			unpinned := countUnpinned(r.Dependencies)

			if tt.warns != unpinned {
				t.Errorf("expected %v. Got %v", tt.warns, unpinned)
			}
		})
	}
}

func TestGithubWorkflowPinningPattern(t *testing.T) {
	t.Parallel()
	tests := []struct {
		desc     string
		uses     string
		ispinned bool
	}{
		{
			desc:     "checking out mutable tag",
			uses:     "actions/checkout@v3",
			ispinned: false,
		},
		{
			desc:     "checking out mutable tag",
			uses:     "actions/checkout@v3.2.0",
			ispinned: false,
		},
		{
			desc:     "checking out mutable tag",
			uses:     "actions/checkout@main",
			ispinned: false,
		},
		{
			desc:     "checking out mutable tag",
			uses:     "actions/aws@v2.0.1",
			ispinned: false,
		},
		{
			desc:     "checking out mutable tag",
			uses:     "actions/aws/ec2@main",
			ispinned: false,
		},
		{
			desc:     "checking out specific commit from github with truncated SHA-1",
			uses:     "actions/checkout@a81bbbf",
			ispinned: false,
		},
		{
			desc:     "checking out specific commit from github with SHA-1",
			uses:     "actions/checkout@a81bbbf8298c0fa03ea29cdc473d45769f953675",
			ispinned: true,
		},
		{
			desc:     "local workflow",
			uses:     "./.github/uses.yml",
			ispinned: true,
		},
		{
			desc:     "self repository action",
			uses:     "$/.github/actions/example",
			ispinned: true,
		},
		{
			desc:     "non-github docker image pinned by digest",
			uses:     "docker://gcr.io/distroless/static-debian11@sha256:9e6f8952f12974d088f648ed6252ea1887cdd8641719c8acd36bf6d2537e71c0",
			ispinned: true,
		},
		{
			desc:     "non-github docker image pinned to mutable tag",
			uses:     "docker://gcr.io/distroless/static-debian11:sha256-3876708467ad6f38f263774aa107d331e8de6558a2874aa223b96fc0d9dfc820.sig",
			ispinned: false,
		},
		{
			desc:     "non-github docker image pinned to mutable version",
			uses:     "docker://rhysd/actionlint:latest",
			ispinned: false,
		},
		{
			desc:     "non-github docker image pinned by digest",
			uses:     "docker://rhysd/actionlint:latest@sha256:5f957b2a08d223e48133e1a914ed046bea12e578fe2f6ae4de47fdbe691a2468",
			ispinned: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			t.Parallel()
			p := isActionDependencyPinned(nil, nil, tt.uses, "", nil)
			if p != tt.ispinned {
				t.Fatalf("dependency %s ispinned?: %v expected?: %v", tt.uses, p, tt.ispinned)
			}
		})
	}
}

func TestIsActionDependencyPinnedByImmutableRelease(t *testing.T) {
	t.Parallel()
	tests := []struct {
		immutableErr    error
		desc            string
		uses            string
		immutable       bool
		expectQueryCall bool
		ispinned        bool
	}{
		{
			desc:            "tag backed by an immutable release is pinned",
			uses:            "actions/checkout@v4.2.0",
			immutable:       true,
			expectQueryCall: true,
			ispinned:        true,
		},
		{
			desc:            "tag not backed by an immutable release is not pinned",
			uses:            "actions/checkout@v4.2.0",
			immutable:       false,
			expectQueryCall: true,
			ispinned:        false,
		},
		{
			desc:            "error checking release immutability is treated as not pinned",
			uses:            "actions/checkout@v4.2.0",
			immutableErr:    errInvalidArgLength,
			expectQueryCall: true,
			ispinned:        false,
		},
		{
			desc:            "already SHA-pinned dependency doesn't call the API",
			uses:            "actions/checkout@a81bbbf8298c0fa03ea29cdc473d45769f953675",
			expectQueryCall: false,
			ispinned:        true,
		},
		{
			desc:            "local action doesn't call the API",
			uses:            "./.github/uses.yml",
			expectQueryCall: false,
			ispinned:        true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockRepoClient := mockrepo.NewMockRepoClient(ctrl)
			if tt.expectQueryCall {
				mockRepoClient.EXPECT().
					IsReleaseImmutable("actions", "checkout", "v4.2.0").
					Return(tt.immutable, tt.immutableErr)
			}

			c := &checker.CheckRequest{RepoClient: mockRepoClient}
			p := isActionDependencyPinned(c, &immutableReleaseCache{results: map[immutableReleaseCacheKey]bool{}}, tt.uses, "", nil)
			if p != tt.ispinned {
				t.Fatalf("dependency %s ispinned?: %v expected?: %v", tt.uses, p, tt.ispinned)
			}
		})
	}
}

func TestIsActionPinnedByImmutableReleaseCachesResults(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	mockRepoClient := mockrepo.NewMockRepoClient(ctrl)
	// Only one call is expected even though the lookup is performed twice
	// below, since the second lookup should be served from cache.
	mockRepoClient.EXPECT().
		IsReleaseImmutable("actions", "checkout", "v4.2.0").
		Return(true, nil).
		Times(1)

	c := &checker.CheckRequest{RepoClient: mockRepoClient}
	cache := &immutableReleaseCache{results: map[immutableReleaseCacheKey]bool{}}

	for i := 0; i < 2; i++ {
		pinned := isActionPinnedByImmutableRelease(c, cache, "actions/checkout@v4.2.0")
		if !pinned {
			t.Fatalf("call %d: expected pinned=true", i)
		}
	}
}

func TestIsActionPinnedByImmutableReleaseEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("unparseable uses values never call the API", func(t *testing.T) {
		t.Parallel()
		c := &checker.CheckRequest{RepoClient: mockrepo.NewMockRepoClient(gomock.NewController(t))}
		for _, uses := range []string{
			"docker://alpine@v3", "actions/checkout", "actions/checkout@", "@v1", "checkout@v1", "/repo@v1",
		} {
			if isActionPinnedByImmutableRelease(c, nil, uses) {
				t.Errorf("%q: expected not pinned", uses)
			}
		}
	})

	t.Run("nil request or client is not pinned", func(t *testing.T) {
		t.Parallel()
		if isActionPinnedByImmutableRelease(nil, nil, "actions/checkout@v4") {
			t.Error("nil request: expected not pinned")
		}
		if isActionPinnedByImmutableRelease(&checker.CheckRequest{}, nil, "actions/checkout@v4") {
			t.Error("nil client: expected not pinned")
		}
	})

	t.Run("sub-path action looks up the repo", func(t *testing.T) {
		t.Parallel()
		m := mockrepo.NewMockRepoClient(gomock.NewController(t))
		m.EXPECT().IsReleaseImmutable("actions", "cache", "v4").Return(true, nil)
		if !isActionPinnedByImmutableRelease(&checker.CheckRequest{RepoClient: m}, nil, "actions/cache/save@v4") {
			t.Error("expected pinned")
		}
	})
}

func TestIsActionPinnedByImmutableReleaseCaching(t *testing.T) {
	t.Parallel()

	t.Run("nil cache still works and does not cache", func(t *testing.T) {
		t.Parallel()
		m := mockrepo.NewMockRepoClient(gomock.NewController(t))
		m.EXPECT().IsReleaseImmutable("actions", "cache", "v4").Return(true, nil).Times(2)
		c := &checker.CheckRequest{RepoClient: m}
		for i := 0; i < 2; i++ {
			if !isActionPinnedByImmutableRelease(c, nil, "actions/cache@v4") {
				t.Fatal("expected pinned")
			}
		}
	})

	t.Run("negative results are cached", func(t *testing.T) {
		t.Parallel()
		m := mockrepo.NewMockRepoClient(gomock.NewController(t))
		m.EXPECT().IsReleaseImmutable("actions", "cache", "v4").Return(false, nil).Times(1)
		c := &checker.CheckRequest{RepoClient: m}
		cache := &immutableReleaseCache{results: map[immutableReleaseCacheKey]bool{}}
		for i := 0; i < 2; i++ {
			if isActionPinnedByImmutableRelease(c, cache, "actions/cache@v4") {
				t.Fatal("expected not pinned")
			}
		}
	})

	t.Run("errors are not cached", func(t *testing.T) {
		t.Parallel()
		m := mockrepo.NewMockRepoClient(gomock.NewController(t))
		m.EXPECT().IsReleaseImmutable("actions", "cache", "v4").Return(false, errInvalidArgLength).Times(2)
		c := &checker.CheckRequest{RepoClient: m, Dlogger: &scut.TestDetailLogger{}}
		cache := &immutableReleaseCache{results: map[immutableReleaseCacheKey]bool{}}
		for i := 0; i < 2; i++ {
			if isActionPinnedByImmutableRelease(c, cache, "actions/cache@v4") {
				t.Fatal("expected not pinned")
			}
		}
	})

	t.Run("unsupported feature is silent, other errors are logged", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			err  error
			logs int
		}{
			{err: clients.ErrUnsupportedFeature, logs: 0},
			{err: errInvalidArgLength, logs: 1},
		} {
			m := mockrepo.NewMockRepoClient(gomock.NewController(t))
			m.EXPECT().IsReleaseImmutable("actions", "cache", "v4").Return(false, tt.err)
			dl := &scut.TestDetailLogger{}
			c := &checker.CheckRequest{RepoClient: m, Dlogger: dl}
			if isActionPinnedByImmutableRelease(c, nil, "actions/cache@v4") {
				t.Fatal("expected not pinned")
			}
			if n := len(dl.Flush()); n != tt.logs {
				t.Errorf("%v: got %d log messages, want %d", tt.err, n, tt.logs)
			}
		}
	})

	t.Run("error without a logger does not panic", func(t *testing.T) {
		t.Parallel()
		m := mockrepo.NewMockRepoClient(gomock.NewController(t))
		m.EXPECT().IsReleaseImmutable("actions", "cache", "v4").Return(false, errInvalidArgLength)
		if isActionPinnedByImmutableRelease(&checker.CheckRequest{RepoClient: m}, nil, "actions/cache@v4") {
			t.Fatal("expected not pinned")
		}
	})
}

func TestValidateGitHubActionWorkflowArgTypes(t *testing.T) {
	t.Parallel()

	var r checker.PinningDependenciesData
	cache := &immutableReleaseCache{results: map[immutableReleaseCacheKey]bool{}}
	const wf = ".github/workflows/ci.yaml"
	tests := []struct {
		name string
		args []interface{}
	}{
		{name: "wrong argument count", args: []interface{}{&r}},
		{name: "wrong request type", args: []interface{}{&r, "nope", cache, nil}},
		{name: "wrong cache type", args: []interface{}{&r, &checker.CheckRequest{}, "nope", nil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := validateGitHubActionWorkflow(wf, []byte("on: push\n"), tt.args...); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

// TestActionPinnedByLockfile verifies that a `uses:` reference pinned to a
// mutable tag is nonetheless treated as pinned when it is recorded for the
// current workflow in a github/gh-actions-lock lockfile
// (`.github/workflows/actions.lock`), and that references not covered by the
// lockfile are unaffected.
func TestActionPinnedByLockfile(t *testing.T) {
	t.Parallel()

	lockContent, err := os.ReadFile("./testdata/.github/workflows/actions.lock")
	if err != nil {
		t.Fatalf("cannot read lockfile fixture: %v", err)
	}
	lf, err := lockfile.Parse(lockContent)
	if err != nil {
		t.Fatalf("cannot parse lockfile fixture: %v", err)
	}

	tests := []struct {
		lf       *lockfile.File
		desc     string
		pathfn   string
		uses     string
		ispinned bool
	}{
		{
			desc:     "tag covered by the lockfile for this workflow",
			pathfn:   ".github/workflows/workflow-pinned-by-lockfile.yaml",
			uses:     "actions/checkout@v4.1.1",
			lf:       &lf,
			ispinned: true,
		},
		{
			desc:     "tag not recorded in the lockfile",
			pathfn:   ".github/workflows/workflow-pinned-by-lockfile.yaml",
			uses:     "actions/checkout@v3",
			lf:       &lf,
			ispinned: false,
		},
		{
			desc:     "tag recorded in the lockfile, but for a different workflow",
			pathfn:   ".github/workflows/some-other-workflow.yaml",
			uses:     "actions/checkout@v4.1.1",
			lf:       &lf,
			ispinned: false,
		},
		{
			desc:     "sub-path uses value normalizes to the repo-scoped pin key",
			pathfn:   ".github/workflows/workflow-pinned-by-lockfile.yaml",
			uses:     "actions/checkout/some/subaction@v4.1.1",
			lf:       &lf,
			ispinned: true,
		},
		{
			desc:     "no lockfile present",
			pathfn:   ".github/workflows/workflow-pinned-by-lockfile.yaml",
			uses:     "actions/checkout@v4.1.1",
			lf:       nil,
			ispinned: false,
		},
		{
			desc:     "uses value without a ref",
			pathfn:   ".github/workflows/workflow-pinned-by-lockfile.yaml",
			uses:     "actions/checkout",
			lf:       &lf,
			ispinned: false,
		},
		{
			desc:     "uses value with an empty ref",
			pathfn:   ".github/workflows/workflow-pinned-by-lockfile.yaml",
			uses:     "actions/checkout@",
			lf:       &lf,
			ispinned: false,
		},
		{
			desc:     "uses value without a repo",
			pathfn:   ".github/workflows/workflow-pinned-by-lockfile.yaml",
			uses:     "checkout@v4.1.1",
			lf:       &lf,
			ispinned: false,
		},
		{
			desc:     "reusable workflow call is not pinned by lockfile",
			pathfn:   ".github/workflows/workflow-pinned-by-lockfile.yaml",
			uses:     "actions/checkout/.github/workflows/reusable.yml@v4.1.1",
			lf:       &lf,
			ispinned: false,
		},
		{
			desc:     "uses value with empty owner",
			pathfn:   ".github/workflows/workflow-pinned-by-lockfile.yaml",
			uses:     "/checkout@v4.1.1",
			lf:       &lf,
			ispinned: false,
		},
		{
			desc:     "uses value with expression",
			pathfn:   ".github/workflows/workflow-pinned-by-lockfile.yaml",
			uses:     "actions/checkout@${{ inputs.ref }}",
			lf:       &lf,
			ispinned: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			t.Parallel()
			p := isActionDependencyPinned(nil, nil, tt.uses, tt.pathfn, tt.lf)
			if p != tt.ispinned {
				t.Fatalf("dependency %s in %s ispinned?: %v expected?: %v", tt.uses, tt.pathfn, p, tt.ispinned)
			}
		})
	}
}

// TestActionPinnedByLockfileSchemaVersions verifies that lockfiles are honored across schema versions.
// Schema v0.0.3 adds a per-dependency "hostname": empty means the home host (the GHE.com tenant on
// a data-residency instance), "github.com" marks a public github.com-bound pin. Pins are authoritative
// whatever the host, so no lookup (and thus no credential use) against any host is needed to treat
// them as pinned.
func TestActionPinnedByLockfileSchemaVersions(t *testing.T) {
	t.Parallel()

	const wf = ".github/workflows/ci.yaml"
	const v3 = `version: v0.0.3
workflows:
  .github/workflows/ci.yaml:
    - actions/checkout@v4.1.1
    - tenant-org/internal-action@v1
dependencies:
  actions/checkout@v4.1.1:
    hostname: github.com
    ref: v4.1.1
    commit: sha1-b4ffde65f46336ab88eb53be808477a3936bae11
    owner_id: 44036562
    repo_id: 197814629
  tenant-org/internal-action@v1:
    ref: v1
    commit: sha1-0123456789abcdef0123456789abcdef01234567
    owner_id: 1001
    repo_id: 2002
`
	const v2 = `version: v0.0.2
workflows:
  .github/workflows/ci.yaml:
    - actions/checkout@v4.1.1
dependencies:
  actions/checkout@v4.1.1:
    ref: v4.1.1
    commit: sha1-b4ffde65f46336ab88eb53be808477a3936bae11
    owner_id: 44036562
    repo_id: 197814629
`
	const v1 = `version: v0.0.1
workflows:
  .github/workflows/ci.yaml:
    - actions/checkout@v4.1.1:sha1-b4ffde65f46336ab88eb53be808477a3936bae11
    - actions/setup-go@main:sha1-0123456789abcdef0123456789abcdef01234567
dependencies:
  actions/checkout@v4.1.1:sha1-b4ffde65f46336ab88eb53be808477a3936bae11:
    tag: v4.1.1
    commit: sha1-b4ffde65f46336ab88eb53be808477a3936bae11
    owner_id: 44036562
    repo_id: 197814629
  actions/setup-go@main:sha1-0123456789abcdef0123456789abcdef01234567:
    branch: main
    commit: sha1-0123456789abcdef0123456789abcdef01234567
    owner_id: 44036562
    repo_id: 197814630
`
	const future = `version: v9.9.9
workflows:
  .github/workflows/ci.yaml:
    - actions/checkout@v4.1.1
dependencies:
  actions/checkout@v4.1.1:
    ref: v4.1.1
    commit: sha1-b4ffde65f46336ab88eb53be808477a3936bae11
    owner_id: 44036562
    repo_id: 197814629
`

	tests := []struct {
		name     string
		content  string
		uses     string
		ispinned bool
		warns    bool
	}{
		{name: "v0.0.3 github.com-bound pin", content: v3, uses: "actions/checkout@v4.1.1", ispinned: true},
		{name: "v0.0.3 home-host (tenant) pin", content: v3, uses: "tenant-org/internal-action@v1", ispinned: true},
		{name: "v0.0.3 unrecorded ref", content: v3, uses: "tenant-org/internal-action@v2", ispinned: false},
		{name: "v0.0.2 still supported", content: v2, uses: "actions/checkout@v4.1.1", ispinned: true},
		{name: "v0.0.1 tag pin migrated", content: v1, uses: "actions/checkout@v4.1.1", ispinned: true},
		{name: "v0.0.1 branch pin migrated", content: v1, uses: "actions/setup-go@main", ispinned: true},
		{name: "v0.0.1 unrecorded ref", content: v1, uses: "actions/checkout@v4.1.2", ispinned: false},
		{name: "newer unsupported version is ignored with a warning", content: future, uses: "actions/checkout@v4.1.1", ispinned: false, warns: true},
		{name: "malformed lockfile is ignored with a warning", content: "version: [", uses: "actions/checkout@v4.1.1", ispinned: false, warns: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			captured, warning := parseActionsLockfile([]byte(tt.content))
			if (warning != "") != tt.warns {
				t.Fatalf("warning = %q, expected a warning: %v", warning, tt.warns)
			}
			if got := isActionDependencyPinned(nil, nil, tt.uses, wf, captured); got != tt.ispinned {
				t.Fatalf("%s: ispinned = %v, expected %v", tt.uses, got, tt.ispinned)
			}
		})
	}
}

func TestLoadActionsLockfile(t *testing.T) {
	t.Parallel()

	newClient := func(t *testing.T, content string, listErr error) *mockrepo.MockRepoClient {
		t.Helper()
		m := mockrepo.NewMockRepoClient(gomock.NewController(t))
		m.EXPECT().ListFiles(gomock.Any()).DoAndReturn(
			func(predicate func(string) (bool, error)) ([]string, error) {
				if listErr != nil {
					return nil, listErr
				}
				ok, err := predicate(".github/workflows/actions.lock")
				if err != nil || !ok {
					return nil, err
				}
				return []string{".github/workflows/actions.lock"}, nil
			}).AnyTimes()
		m.EXPECT().GetFileReader(gomock.Any()).DoAndReturn(func(string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(content)), nil
		}).AnyTimes()
		return m
	}

	t.Run("listing error is returned", func(t *testing.T) {
		t.Parallel()
		req := &checker.CheckRequest{RepoClient: newClient(t, "", errors.New("boom"))}
		if lf, err := loadActionsLockfile(req); err == nil || lf != nil {
			t.Fatalf("expected an error and no lockfile, got %v, %v", lf, err)
		}
	})

	t.Run("warning is logged for a newer version", func(t *testing.T) {
		t.Parallel()
		dl := &scut.TestDetailLogger{}
		req := &checker.CheckRequest{
			RepoClient: newClient(t, "version: v9.9.9\nworkflows: {}\ndependencies: {}\n", nil),
			Dlogger:    dl,
		}
		lf, err := loadActionsLockfile(req)
		if err != nil || lf != nil {
			t.Fatalf("expected unsupported future lockfile to be ignored, got %v, %v", lf, err)
		}
		if n := len(dl.Flush()); n != 1 {
			t.Fatalf("expected 1 logged warning, got %d", n)
		}
	})

	t.Run("no lockfile in the repo", func(t *testing.T) {
		t.Parallel()
		m := mockrepo.NewMockRepoClient(gomock.NewController(t))
		m.EXPECT().ListFiles(gomock.Any()).Return(nil, nil).AnyTimes()
		lf, err := loadActionsLockfile(&checker.CheckRequest{RepoClient: m})
		if err != nil || lf != nil {
			t.Fatalf("expected no lockfile and no error, got %v, %v", lf, err)
		}
	})
}

// TestCollectGitHubActionsWorkflowPinningWithLockfile verifies that the full
// collection pipeline picks up `.github/workflows/actions.lock` from the repo
// and marks a workflow's lockfile-covered tag reference as pinned.
func TestCollectGitHubActionsWorkflowPinningWithLockfile(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	mockRepoClient := mockrepo.NewMockRepoClient(ctrl)
	mockRepoClient.EXPECT().ListFiles(gomock.Any()).DoAndReturn(
		func(predicate func(string) (bool, error)) ([]string, error) {
			all := []string{
				".github/workflows/workflow-pinned-by-lockfile.yaml",
				".github/workflows/actions.lock",
			}
			var out []string
			for _, f := range all {
				ok, err := predicate(f)
				if err != nil {
					return nil, err
				}
				if ok {
					out = append(out, f)
				}
			}
			return out, nil
		}).AnyTimes()
	mockRepoClient.EXPECT().GetDefaultBranchName().Return("main", nil).AnyTimes()
	mockRepoClient.EXPECT().URI().Return("github.com/ossf/scorecard").AnyTimes()
	mockRepoClient.EXPECT().GetFileReader(gomock.Any()).DoAndReturn(func(file string) (io.ReadCloser, error) {
		return os.Open(filepath.Join("testdata", file))
	}).AnyTimes()

	req := checker.CheckRequest{
		RepoClient: mockRepoClient,
	}
	var r checker.PinningDependenciesData
	if err := collectGitHubActionsWorkflowPinning(&req, &r); err != nil {
		t.Fatalf("collectGitHubActionsWorkflowPinning: %v", err)
	}

	var found bool
	for i := range r.Dependencies {
		dep := &r.Dependencies[i]
		if dep.Name == nil || *dep.Name != "actions/checkout" {
			continue
		}
		found = true
		if dep.Pinned == nil || !*dep.Pinned {
			t.Errorf("expected actions/checkout@v4.1.1 to be pinned via lockfile, got Pinned=%v", dep.Pinned)
		}
	}
	if !found {
		t.Fatalf("expected to find an actions/checkout dependency, got %v", r.Dependencies)
	}
}

func TestWorkflowCallNotPinnedByLockfile(t *testing.T) {
	t.Parallel()

	lockContent, err := os.ReadFile("./testdata/.github/workflows/actions.lock")
	if err != nil {
		t.Fatalf("cannot read lockfile fixture: %v", err)
	}
	lf, err := lockfile.Parse(lockContent)
	if err != nil {
		t.Fatalf("cannot parse lockfile fixture: %v", err)
	}

	workflow := []byte(`name: lockfile-and-reusable
on: push
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4.1.1
  reuse:
    uses: actions/checkout/.github/workflows/reusable.yml@v4.1.1
`)

	var r checker.PinningDependenciesData
	_, err = validateGitHubActionWorkflow(
		".github/workflows/workflow-pinned-by-lockfile.yaml",
		workflow,
		&r,
		(*checker.CheckRequest)(nil),
		(*immutableReleaseCache)(nil),
		&lf,
	)
	if err != nil {
		t.Fatalf("validateGitHubActionWorkflow: %v", err)
	}

	want := map[string]bool{
		"actions/checkout": true,
		"actions/checkout/.github/workflows/reusable.yml": false,
	}
	got := make(map[string]bool, len(r.Dependencies))
	for i := range r.Dependencies {
		dep := &r.Dependencies[i]
		if dep.Name == nil || dep.Pinned == nil {
			t.Fatalf("unexpected nil Name or Pinned on dependency: %+v", dep)
		}
		got[*dep.Name] = *dep.Pinned
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("pinning mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadActionsLockfileMalformed(t *testing.T) {
	t.Parallel()

	m := mockrepo.NewMockRepoClient(gomock.NewController(t))
	m.EXPECT().ListFiles(gomock.Any()).Return([]string{lockfile.Path}, nil).AnyTimes()
	m.EXPECT().GetFileReader(lockfile.Path).DoAndReturn(func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("not: [a valid lockfile")), nil
	}).AnyTimes()

	lf, err := loadActionsLockfile(&checker.CheckRequest{RepoClient: m})
	if err != nil || lf != nil {
		t.Fatalf("expected malformed lockfile to be ignored, got lf=%v err=%v", lf, err)
	}
}

func TestLockfilePinTakesPrecedenceOverImmutableLookup(t *testing.T) {
	t.Parallel()

	lockContent, err := os.ReadFile("./testdata/.github/workflows/actions.lock")
	if err != nil {
		t.Fatalf("cannot read lockfile fixture: %v", err)
	}
	lf, err := lockfile.Parse(lockContent)
	if err != nil {
		t.Fatalf("cannot parse lockfile fixture: %v", err)
	}

	// No IsReleaseImmutable expectation: any API call fails the test.
	m := mockrepo.NewMockRepoClient(gomock.NewController(t))
	c := &checker.CheckRequest{RepoClient: m}
	cache := &immutableReleaseCache{results: map[immutableReleaseCacheKey]bool{}}
	if !isActionDependencyPinned(c, cache, "actions/checkout@v4.1.1",
		".github/workflows/workflow-pinned-by-lockfile.yaml", &lf) {
		t.Fatal("expected lockfile-covered reference to be pinned")
	}
}

func TestCollectGitHubActionsWorkflowPinningLockfileListError(t *testing.T) {
	t.Parallel()

	m := mockrepo.NewMockRepoClient(gomock.NewController(t))
	m.EXPECT().ListFiles(gomock.Any()).Return(nil, errInvalidArgLength).AnyTimes()

	var r checker.PinningDependenciesData
	if err := collectGitHubActionsWorkflowPinning(&checker.CheckRequest{RepoClient: m}, &r); err == nil {
		t.Fatal("expected error from listing files to propagate")
	}
}

func TestIsSameRepositoryReference(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		uses string
		want bool
	}{
		{
			name: "workspace-relative action",
			uses: "./.github/actions/example",
			want: true,
		},
		{
			name: "self repository action",
			uses: "$/.github/actions/example",
			want: true,
		},
		{
			name: "external action",
			uses: "example/action@main",
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := isSameRepositoryReference(tt.uses); got != tt.want {
				t.Errorf("isSameRepositoryReference(%q) = %v, want %v", tt.uses, got, tt.want)
			}
		})
	}
}

func TestGithubWorkflowSelfRepositoryReferences(t *testing.T) {
	t.Parallel()

	content := []byte(`
on: push
jobs:
  action:
    runs-on: ubuntu-latest
    steps:
      - uses: $/.github/actions/example
  workflow:
    uses: $/.github/workflows/example.yml
`)
	var result checker.PinningDependenciesData

	_, err := validateGitHubActionWorkflow(".github/workflows/example.yml", content, &result,
		(*checker.CheckRequest)(nil), (*immutableReleaseCache)(nil), (*lockfile.File)(nil))
	if err != nil {
		t.Fatalf("validateGitHubActionWorkflow: %v", err)
	}
	if len(result.Dependencies) != 0 {
		t.Errorf("expected no dependencies, got %v", result.Dependencies)
	}
}

func TestNonGithubWorkflowPinning(t *testing.T) {
	t.Parallel()

	//nolint:govet
	tests := []struct {
		warns    int
		err      error
		name     string
		filename string
	}{
		{
			name:     "Pinned non-github workflow",
			filename: "./testdata/.github/workflows/workflow-non-github-pinned.yaml",
		},
		{
			name:     "Pinned github workflow",
			filename: "./testdata/.github/workflows/workflow-mix-github-and-non-github-not-pinned.yaml",
			warns:    2,
		},
		{
			name:     "Pinned github workflow",
			filename: "./testdata/.github/workflows/workflow-mix-github-and-non-github-pinned.yaml",
		},
		{
			name:     "Mix of pinned and non-pinned GitHub actions",
			filename: "./testdata/.github/workflows/workflow-mix-pinned-and-non-pinned-github.yaml",
			warns:    1,
		},
		{
			name:     "Mix of pinned and non-pinned non-GitHub actions",
			filename: "./testdata/.github/workflows/workflow-mix-pinned-and-non-pinned-non-github.yaml",
			warns:    1,
		},
		{
			name:     "Can't detect OS, but still detects unpinned Actions",
			filename: "./testdata/.github/workflows/github-workflow-unknown-os.yaml",
			warns:    2, // 1 in job with unknown OS, 1 in job with known OS
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error
			if tt.filename == "" {
				content = make([]byte, 0)
			} else {
				content, err = os.ReadFile(tt.filename)
				if err != nil {
					t.Errorf("cannot read file: %v", err)
				}
			}

			p := strings.Replace(tt.filename, "./testdata/", "", 1)
			var r checker.PinningDependenciesData

			_, err = validateGitHubActionWorkflow(p, content, &r,
				(*checker.CheckRequest)(nil), (*immutableReleaseCache)(nil), (*lockfile.File)(nil))
			if !errCmp(err, tt.err) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}

			if err != nil {
				return
			}

			unpinned := countUnpinned(r.Dependencies)

			if tt.warns != unpinned {
				t.Errorf("expected %v. Got %v", tt.warns, unpinned)
			}
		})
	}
}

func TestGithubWorkflowPkgManagerPinning(t *testing.T) {
	t.Parallel()

	//nolint:govet
	tests := []struct {
		unpinned         int
		processingErrors int
		err              error
		name             string
		filename         string
	}{
		{
			name:     "npm packages without verification",
			filename: "./testdata/.github/workflows/github-workflow-pkg-managers.yaml",
			unpinned: 52,
		},
		{
			name:             "Can't identify OS but doesn't crash",
			filename:         "./testdata/.github/workflows/github-workflow-unknown-os.yaml",
			processingErrors: 1, // job with unknown OS is skipped
			unpinned:         1, // only 1 in job with known OS, since other job is skipped
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error

			content, err = os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			p := strings.Replace(tt.filename, "./testdata/", "", 1)
			var r checker.PinningDependenciesData

			_, err = validateGitHubWorkflowIsFreeOfInsecureDownloads(p, content, &r)
			if !errCmp(err, tt.err) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}

			if err != nil {
				return
			}

			unpinned := countUnpinned(r.Dependencies)

			if tt.unpinned != unpinned {
				t.Errorf("expected %v unpinned. Got %v", tt.unpinned, unpinned)
			}

			if tt.processingErrors != len(r.ProcessingErrors) {
				t.Errorf("expected %v processing errors. Got %v", tt.processingErrors, len(r.ProcessingErrors))
			}
		})
	}
}

func TestDockerfilePinning(t *testing.T) {
	t.Parallel()

	//nolint:govet
	tests := []struct {
		warns    int
		err      error
		name     string
		filename string
	}{
		{
			name:     "invalid dockerfile",
			filename: "Dockerfile-invalid",
		},
		{
			name:     "invalid dockerfile sh",
			filename: "../../testdata/script-sh",
		},
		{
			name:     "empty file",
			filename: "Dockerfile-empty",
		},
		{
			name:     "comments only",
			filename: "Dockerfile-comments",
		},
		{
			name:     "Pinned dockerfile",
			filename: "Dockerfile-pinned",
		},
		{
			name:     "Pinned dockerfile as",
			filename: "Dockerfile-pinned-as",
		},
		{
			name:     "From scratch is considered pinned",
			filename: "Dockerfile-from-scratch",
		},
		{
			name:     "Non-pinned dockerfile as",
			filename: "Dockerfile-not-pinned-as",
			warns:    2,
		},
		{
			name:     "Non-pinned dockerfile but in vendor, ie: 0 warns",
			filename: "vendor/Dockerfile-not-pinned-as",
			warns:    0,
		},
		{
			name:     "Non-pinned dockerfile",
			filename: "Dockerfile-not-pinned",
			warns:    1,
		},
		{
			name:     "Non-pinned dockerfile with as - simple",
			filename: "Dockerfile-not-pinned-as-simple",
			warns:    1,
		},
		{
			name:     "Parser error doesn't affect docker image pinning",
			filename: "Dockerfile-not-pinned-with-parser-error",
			warns:    1,
		},
		{
			name:     "parser understands docker args",
			filename: "Dockerfile-pinned-arg",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error
			if tt.filename == "" {
				content = make([]byte, 0)
			} else {
				content, err = os.ReadFile(filepath.Join("testdata", tt.filename))
				if err != nil {
					t.Errorf("cannot read file: %v", err)
				}
			}

			var r checker.PinningDependenciesData
			_, err = validateDockerfilesPinning(path.Join("testdata", tt.filename), content, &r)
			if !errCmp(err, tt.err) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}

			if err != nil {
				return
			}

			unpinned := countUnpinned(r.Dependencies)

			if tt.warns != unpinned {
				t.Errorf("expected %v. Got %v", tt.warns, unpinned)
			}
		})
	}
}

func TestMixedPinning(t *testing.T) {
	t.Parallel()

	workflowDependency := checker.Dependency{
		Name:     stringAsPointer("github/codeql-action/analyze"),
		PinnedAt: nil,
		Location: &checker.File{
			Path:      ".github/workflows/workflow-not-pinned.yaml",
			Snippet:   "github/codeql-action/analyze@v1",
			Offset:    79,
			EndOffset: 79,
			FileSize:  0,
			Type:      1,
		},
		Pinned:      boolAsPointer(false),
		Type:        "GitHubAction",
		Remediation: nil,
	}
	dockerDependency := checker.Dependency{
		Name:     stringAsPointer("python"),
		PinnedAt: stringAsPointer("3.7"),
		Location: &checker.File{
			Path:      "./testdata/Dockerfile-not-pinned",
			Snippet:   "FROM python:3.7",
			Offset:    17,
			EndOffset: 17,
			Type:      0,
		},
		Pinned: boolAsPointer(false),
		Type:   "containerImage",
	}
	dependencies := []checker.Dependency{
		workflowDependency,
		dockerDependency,
	}

	//nolint:errcheck
	remediationMetadata, _ := remediation.New(nil)
	remediationMetadata.Branch = "mybranch"
	remediationMetadata.Repo = "myrepo"

	applyWorkflowPinningRemediations(remediationMetadata, dependencies)
	if dependencies[0].Remediation == nil {
		t.Errorf("No remediation added to workflow dependency")
		return
	}
	if !strings.Contains(dependencies[0].Remediation.Text, "update your workflow") {
		t.Errorf("Unexpected workflow remediation text")
	}
	if dependencies[1].Remediation != nil {
		t.Errorf("Unexpected docker remediation")
		return
	}
	applyDockerfilePinningRemediations(dependencies)
	if dependencies[0].Remediation == nil {
		t.Errorf("Remediation disappeared from workflow dependency")
	}
	if !strings.Contains(dependencies[0].Remediation.Text, "update your workflow") {
		t.Errorf("Unexpected workflow remediation text")
	}
	if dependencies[1].Remediation == nil {
		t.Errorf("No remediation added to docker dependency")
		return
	}
	if !strings.Contains(dependencies[1].Remediation.Text, "Docker") {
		t.Errorf("Unexpected Docker remediation text")
	}
}

func TestFileIsInVendorDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		filename string
		expected bool
	}{
		{
			name:     "not in vendor or third_party",
			filename: "a/b/c/d/Dockerfile",
			expected: false,
		},
		{
			name:     "is third_party deep in tree",
			filename: "a/b/third_party/Dockerfile",
			expected: true,
		},
		{
			name:     "in vendor",
			filename: "vendor/a/b/Dockerfile",
			expected: true,
		},
		{
			name:     "in third_party",
			filename: "third_party/b/c/Dockerfile",
			expected: true,
		},
		{
			name:     "in deep vendor",
			filename: "a/b/c/vendor/Dockerfile",
			expected: true,
		},
		{
			name:     "misspelled vendor dir",
			filename: "a/vendor_/Dockerfile",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := fileIsInVendorDir(tt.filename)
			if got != tt.expected {
				t.Errorf("expected %v. Got %v", tt.expected, got)
			}
		})
	}
}

func TestDockerfilePinningFromLineNumber(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		filename string
		expected []struct {
			snippet   string
			startLine uint
			endLine   uint
		}
	}{
		{
			name:     "Non-pinned dockerfile as",
			filename: "./testdata/Dockerfile-not-pinned-as",
			expected: []struct {
				snippet   string
				startLine uint
				endLine   uint
			}{
				{
					snippet:   "FROM python:3.7 as build",
					startLine: 17,
					endLine:   17,
				},
				{
					snippet:   "FROM build",
					startLine: 23,
					endLine:   23,
				},
			},
		},
		{
			name:     "Non-pinned dockerfile",
			filename: "./testdata/Dockerfile-not-pinned",
			expected: []struct {
				snippet   string
				startLine uint
				endLine   uint
			}{
				{
					snippet:   "FROM python:3.7",
					startLine: 17,
					endLine:   17,
				},
			},
		},
		{
			name:     "Parser error doesn't affect docker image pinning",
			filename: "./testdata/Dockerfile-not-pinned-with-parser-error",
			expected: []struct {
				snippet   string
				startLine uint
				endLine   uint
			}{
				{
					snippet:   "FROM abrarov/msvc-2017:2.11.0",
					startLine: 1,
					endLine:   1,
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content, err := os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			var r checker.PinningDependenciesData
			_, err = validateDockerfilesPinning(tt.filename, content, &r)
			if err != nil {
				t.Errorf("error during validateDockerfilesPinning: %v", err)
			}

			for _, expectedDep := range tt.expected {
				isExpectedDep := func(dep checker.Dependency) bool {
					return dep.Location.Offset == expectedDep.startLine &&
						dep.Location.EndOffset == expectedDep.endLine &&
						dep.Location.Path == tt.filename &&
						dep.Location.Snippet == expectedDep.snippet &&
						dep.Type == checker.DependencyUseTypeDockerfileContainerImage
				}

				if !scut.ValidatePinningDependencies(isExpectedDep, &r) {
					t.Errorf("test failed: dependency not present: %+v", tt.expected)
				}
			}
		})
	}
}

func TestDockerfileInvalidFiles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		filename string
		expected bool
	}{
		{
			name:     "dockerfile go",
			filename: "./testdata/Dockerfile.go",
			expected: false,
		},
		{
			name:     "dockerfile c",
			filename: "./testdata/Dockerfile.c",
			expected: false,
		},
		{
			name:     "dockerfile cpp",
			filename: "./testdata/Dockerfile.cpp",
			expected: false,
		},
		{
			name:     "dockerfile rust",
			filename: "./testdata/Dockerfile.rs",
			expected: false,
		},
		{
			name:     "dockerfile js",
			filename: "./testdata/Dockerfile.js",
			expected: false,
		},
		{
			name:     "dockerfile sh",
			filename: "./testdata/Dockerfile.sh",
			expected: false,
		},
		{
			name:     "dockerfile py",
			filename: "./testdata/Dockerfile.py",
			expected: false,
		},
		{
			name:     "dockerfile pyc",
			filename: "./testdata/Dockerfile.pyc",
			expected: false,
		},
		{
			name:     "dockerfile java",
			filename: "./testdata/Dockerfile.java",
			expected: false,
		},
		{
			name:     "dockerfile ",
			filename: "./testdata/Dockerfile.any",
			expected: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var c []byte
			r := isDockerfile(tt.filename, c)
			if r != tt.expected {
				t.Errorf("test failed: %s. Expected %v. Got %v", tt.filename, r, tt.expected)
			}
		})
	}
}

func TestDockerfileInsecureDownloadsBrokenCommands(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name     string
		filename string
		err      error
	}{
		{
			name:     "dockerfile downloads",
			filename: "./testdata/Dockerfile-empty-run-array",
			err:      errInternalInvalidDockerFile,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content, err := os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			var r checker.PinningDependenciesData
			_, err = validateDockerfileInsecureDownloads(tt.filename, content, &r)
			if !strings.Contains(err.Error(), tt.err.Error()) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}
		})
	}
}

func TestDockerfileInsecureDownloadsLineNumber(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name             string
		filename         string
		processingErrors int
		expected         []struct {
			snippet   string
			startLine uint
			endLine   uint
			t         checker.DependencyUseType
		}
	}{
		{
			name:     "dockerfile downloads",
			filename: "./testdata/Dockerfile-download-lines",
			expected: []struct {
				snippet   string
				startLine uint
				endLine   uint
				t         checker.DependencyUseType
			}{
				{
					snippet:   "curl bla | bash",
					startLine: 35,
					endLine:   36,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "pip install -r requirements.txt",
					startLine: 41,
					endLine:   42,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e hg+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567#egg=package",
					startLine: 46,
					endLine:   46,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e svn+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567#egg=package",
					startLine: 47,
					endLine:   47,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e bzr+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567#egg=package",
					startLine: 48,
					endLine:   48,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git",
					startLine: 49,
					endLine:   49,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git#egg=package",
					startLine: 50,
					endLine:   50,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@v1.0",
					startLine: 51,
					endLine:   51,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@v1.0#egg=package",
					startLine: 52,
					endLine:   52,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install -e git+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567#egg=package",
					startLine: 60,
					endLine:   60,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e . git+https://github.com/username/repo.git",
					startLine: 61,
					endLine:   61,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "python -m pip install --no-deps -e git+https://github.com/username/repo.git",
					startLine: 64,
					endLine:   64,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   `bash <(curl --silent --show-error "https://raw.githubusercontent.com/rhysd/actionlint/main/scripts/download-actionlint.bash")`,
					startLine: 68,
					endLine:   68,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "curl -sSL https://dot.net/v1/dotnet-install.sh | bash /dev/stdin",
					startLine: 69,
					endLine:   69,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "curl -sSL https://raw.githubusercontent.com/dotnet/install-scripts/main/src/dotnet-install.sh | bash /dev/stdin",
					startLine: 70,
					endLine:   70,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
			},
		},
		{
			name:     "dockerfile downloads multi-run",
			filename: "./testdata/Dockerfile-download-multi-runs",
			expected: []struct {
				snippet   string
				startLine uint
				endLine   uint
				t         checker.DependencyUseType
			}{
				{
					snippet:   "/tmp/file3",
					startLine: 28,
					endLine:   28,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "/tmp/file1",
					startLine: 30,
					endLine:   30,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "bash /tmp/file3",
					startLine: 32,
					endLine:   34,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "bash /tmp/file1",
					startLine: 37,
					endLine:   38,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
			},
		},
		{
			name:             "Parser error may lead to incomplete data",
			filename:         "./testdata/Dockerfile-not-pinned-with-parser-error",
			processingErrors: 1,
			expected: []struct {
				snippet   string
				startLine uint
				endLine   uint
				t         checker.DependencyUseType
			}{
				{
					snippet:   "choco install --no-progress -r -y cmake",
					startLine: 4,
					endLine:   4,
					t:         checker.DependencyUseTypeChocoCommand,
				},
				{
					snippet:   "choco install --no-progress -r -y gzip wget ninja",
					startLine: 9,
					endLine:   9,
					t:         checker.DependencyUseTypeChocoCommand,
				},
				// `curl bla | bash` isn't detected due to parser error
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content, err := os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			var r checker.PinningDependenciesData
			_, err = validateDockerfileInsecureDownloads(tt.filename, content, &r)
			if err != nil {
				t.Errorf("error during validateDockerfileInsecureDownloads: %v", err)
			}

			for _, expectedDep := range tt.expected {
				isExpectedDep := func(dep checker.Dependency) bool {
					return dep.Location.Offset == expectedDep.startLine &&
						dep.Location.EndOffset == expectedDep.endLine &&
						dep.Location.Path == tt.filename &&
						dep.Location.Snippet == expectedDep.snippet &&
						dep.Type == expectedDep.t
				}

				if !scut.ValidatePinningDependencies(isExpectedDep, &r) {
					t.Errorf("test failed: dependency not present: %+v", tt.expected)
				}
			}

			if tt.processingErrors != len(r.ProcessingErrors) {
				t.Errorf("expected %v processing errors. Got %v", tt.processingErrors, len(r.ProcessingErrors))
			}
		})
	}
}

func TestDockerfileWithHeredocsInsecureDownloadsLineNumber(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name             string
		filename         string
		processingErrors int
		expected         []struct {
			snippet   string
			startLine uint
			endLine   uint
			pinned    bool
			t         checker.DependencyUseType
		}
	}{
		{
			name:             "dockerfile heredoc downloads",
			filename:         "./testdata/Dockerfile-download-heredoc",
			processingErrors: 1,
			expected: []struct {
				snippet   string
				startLine uint
				endLine   uint
				pinned    bool
				t         checker.DependencyUseType
			}{
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@v1.0#egg=package",
					startLine: 20,
					endLine:   20,
					pinned:    false,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567",
					startLine: 24,
					endLine:   24,
					pinned:    true,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "curl bla | bash",
					startLine: 28,
					endLine:   28,
					pinned:    false,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567",
					startLine: 32,
					endLine:   32,
					pinned:    true,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@v1.0#egg=package",
					startLine: 36,
					endLine:   36,
					pinned:    false,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "curl bla | bash",
					startLine: 38,
					endLine:   38,
					pinned:    false,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567",
					startLine: 42,
					endLine:   43,
					pinned:    true,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@v1.0#egg=package",
					startLine: 43,
					endLine:   44,
					pinned:    false,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "curl bla | bash",
					startLine: 45,
					endLine:   45,
					pinned:    false,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567",
					startLine: 50,
					endLine:   52,
					pinned:    true,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "curl bla | bash",
					startLine: 51,
					endLine:   53,
					pinned:    false,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content, err := os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			var r checker.PinningDependenciesData
			_, err = validateDockerfileInsecureDownloads(tt.filename, content, &r)
			if err != nil {
				t.Errorf("error during validateDockerfileInsecureDownloads: %v", err)
			}

			for _, expectedDep := range tt.expected {
				isExpectedDep := func(dep checker.Dependency) bool {
					return dep.Location.Offset == expectedDep.startLine &&
						dep.Location.EndOffset == expectedDep.endLine &&
						dep.Location.Path == tt.filename &&
						dep.Location.Snippet == expectedDep.snippet &&
						*dep.Pinned == expectedDep.pinned &&
						dep.Type == expectedDep.t
				}

				if !scut.ValidatePinningDependencies(isExpectedDep, &r) {
					t.Errorf("test failed: dependency not present: %+v", tt.expected)
				}
			}

			if tt.processingErrors != len(r.ProcessingErrors) {
				t.Errorf("expected %v processing errors. Got %v", tt.processingErrors, len(r.ProcessingErrors))
			}
		})
	}
}

func TestShellscriptInsecureDownloadsLineNumber(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name     string
		filename string
		expected []struct {
			snippet   string
			startLine uint
			endLine   uint
			t         checker.DependencyUseType
		}
	}{
		{
			name:     "shell downloads",
			filename: "./testdata/shell-download-lines.sh",
			expected: []struct {
				snippet   string
				startLine uint
				endLine   uint
				t         checker.DependencyUseType
			}{
				{
					snippet:   "bash /tmp/file",
					startLine: 6,
					endLine:   6,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "curl bla | bash",
					startLine: 11,
					endLine:   11,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "bash <(wget -qO- http://website.com/my-script.sh)",
					startLine: 18,
					endLine:   18,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "bash <(wget -qO- http://website.com/my-script.sh)",
					startLine: 20,
					endLine:   20,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "pip install -r requirements.txt",
					startLine: 26,
					endLine:   26,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "curl bla | bash",
					startLine: 28,
					endLine:   28,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "choco install 'some-package'",
					startLine: 30,
					endLine:   30,
					t:         checker.DependencyUseTypeChocoCommand,
				},
				{
					snippet:   "choco install 'some-other-package'",
					startLine: 31,
					endLine:   31,
					t:         checker.DependencyUseTypeChocoCommand,
				},
				{
					snippet:   "pip install --no-deps -e hg+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567#egg=package",
					startLine: 38,
					endLine:   38,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e svn+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567#egg=package",
					startLine: 39,
					endLine:   39,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e bzr+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567#egg=package",
					startLine: 40,
					endLine:   40,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git",
					startLine: 41,
					endLine:   41,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git#egg=package",
					startLine: 42,
					endLine:   42,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@v1.0",
					startLine: 43,
					endLine:   43,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e git+https://github.com/username/repo.git@v1.0#egg=package",
					startLine: 44,
					endLine:   44,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install -e git+https://github.com/username/repo.git@0123456789abcdef0123456789abcdef01234567#egg=package",
					startLine: 52,
					endLine:   52,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "pip install --no-deps -e . git+https://github.com/username/repo.git",
					startLine: 53,
					endLine:   53,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "python -m pip install --no-deps -e git+https://github.com/username/repo.git",
					startLine: 56,
					endLine:   56,
					t:         checker.DependencyUseTypePipCommand,
				},
				{
					snippet:   "nuget install some-package",
					startLine: 59,
					endLine:   59,
					t:         checker.DependencyUseTypeNugetCommand,
				},
				{
					snippet:   "dotnet add package some-package",
					startLine: 63,
					endLine:   63,
					t:         checker.DependencyUseTypeNugetCommand,
				},
				{
					snippet:   "dotnet add SomeProject package some-package",
					startLine: 64,
					endLine:   64,
					t:         checker.DependencyUseTypeNugetCommand,
				},
				{
					snippet:   `bash <(curl --silent --show-error "https://raw.githubusercontent.com/rhysd/actionlint/main/scripts/download-actionlint.bash")`,
					startLine: 69,
					endLine:   69,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "curl -sSL https://dot.net/v1/dotnet-install.sh | bash /dev/stdin",
					startLine: 70,
					endLine:   70,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
				{
					snippet:   "curl -sSL https://raw.githubusercontent.com/dotnet/install-scripts/main/src/dotnet-install.sh | bash /dev/stdin",
					startLine: 71,
					endLine:   71,
					t:         checker.DependencyUseTypeDownloadThenRun,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content, err := os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			var r checker.PinningDependenciesData
			_, err = validateShellScriptIsFreeOfInsecureDownloads(tt.filename, content, &r)
			if err != nil {
				t.Errorf("error during validateShellScriptIsFreeOfInsecureDownloads: %v", err)
			}

			for _, expectedDep := range tt.expected {
				isExpectedDep := func(dep checker.Dependency) bool {
					return dep.Location.Offset == expectedDep.startLine &&
						dep.Location.EndOffset == expectedDep.endLine &&
						dep.Location.Path == tt.filename &&
						dep.Type == expectedDep.t &&
						dep.Location.Snippet == expectedDep.snippet
				}

				if !scut.ValidatePinningDependencies(isExpectedDep, &r) {
					t.Errorf("test failed: dependency not present: %+v", tt.expected)
				}
			}
		})
	}
}

func TestDockerfilePinningWithoutHash(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		warns    int
		err      error
		name     string
		filename string
	}{
		{
			name:     "Pinned dockerfile as no hash",
			filename: "./testdata/Dockerfile-pinned-as-without-hash",
			warns:    4,
		},
		{
			name:     "Dockerfile with args",
			filename: "./testdata/Dockerfile-args",
			warns:    2,
		},
		{
			name:     "Dockerfile with base",
			filename: "./testdata/Dockerfile-base",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error

			content, err = os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			var r checker.PinningDependenciesData
			_, err = validateDockerfilesPinning(tt.filename, content, &r)
			if !errCmp(err, tt.err) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}

			if err != nil {
				return
			}

			unpinned := countUnpinned(r.Dependencies)

			if tt.warns != unpinned {
				t.Errorf("expected %v. Got %v", tt.warns, unpinned)
			}
		})
	}
}

func TestDockerfileScriptDownload(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		unpinned         int
		processingErrors int
		err              error
		name             string
		filename         string
	}{
		{
			name:     "curl | sh",
			filename: "./testdata/Dockerfile-curl-sh",
			unpinned: 5,
		},
		{
			name:     "empty file",
			filename: "./testdata/Dockerfile-empty",
		},
		{
			name:     "invalid file sh",
			filename: "../testdata/script.sh",
		},
		{
			name:     "comments only",
			filename: "./testdata/Dockerfile-comments",
		},
		{
			name:     "wget | /bin/sh",
			filename: "./testdata/Dockerfile-wget-bin-sh",
			unpinned: 4,
		},
		{
			name:     "wget no exec",
			filename: "./testdata/Dockerfile-script-ok",
		},
		{
			name:     "curl file sh",
			filename: "./testdata/Dockerfile-curl-file-sh",
			unpinned: 12,
		},
		{
			name:     "proc substitution",
			filename: "./testdata/Dockerfile-proc-subs",
			unpinned: 6,
		},
		{
			name:     "wget file",
			filename: "./testdata/Dockerfile-wget-file",
			unpinned: 10,
		},
		{
			name:     "gsutil file",
			filename: "./testdata/Dockerfile-gsutil-file",
			unpinned: 17,
		},
		{
			name:     "aws file",
			filename: "./testdata/Dockerfile-aws-file",
			unpinned: 15,
		},
		{
			name:     "pkg managers",
			filename: "./testdata/Dockerfile-pkg-managers",
			unpinned: 63,
		},
		{
			name:     "download with some python",
			filename: "./testdata/Dockerfile-some-python",
			unpinned: 1,
		},
		{
			name:             "Parser error doesn't affect docker image pinning",
			filename:         "./testdata/Dockerfile-not-pinned-with-parser-error",
			processingErrors: 1,
			unpinned:         2, // `curl bla | bash` missed due to parser error
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error
			if tt.filename == "" {
				content = make([]byte, 0)
			} else {
				content, err = os.ReadFile(tt.filename)
				if err != nil {
					t.Errorf("cannot read file: %v", err)
				}
			}

			var r checker.PinningDependenciesData
			_, err = validateDockerfileInsecureDownloads(tt.filename, content, &r)
			if !errCmp(err, tt.err) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}

			if err != nil {
				return
			}

			unpinned := countUnpinned(r.Dependencies)

			if tt.unpinned != unpinned {
				t.Errorf("expected %v unpinned. Got %v", tt.unpinned, unpinned)
			}

			if tt.processingErrors != len(r.ProcessingErrors) {
				t.Errorf("expected %v processing errors. Got %v", tt.processingErrors, len(r.ProcessingErrors))
			}
		})
	}
}

func TestDockerfileScriptDownloadInfo(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name             string
		filename         string
		unpinned         int
		processingErrors int
		err              error
	}{
		{
			name:     "curl | sh",
			filename: "./testdata/Dockerfile-no-curl-sh",
		},
		{
			name:             "Parser error doesn't affect docker image pinning",
			filename:         "./testdata/Dockerfile-no-curl-sh-with-parser-error",
			processingErrors: 1, // everything is pinned, but parser error still throws warning
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error

			content, err = os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}
			var r checker.PinningDependenciesData
			_, err = validateDockerfileInsecureDownloads(tt.filename, content, &r)
			if !errCmp(err, tt.err) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}

			if err != nil {
				return
			}

			unpinned := countUnpinned(r.Dependencies)

			if tt.unpinned != unpinned {
				t.Errorf("expected %v unpinned. Got %v", tt.unpinned, unpinned)
			}

			if tt.processingErrors != len(r.ProcessingErrors) {
				t.Errorf("expected %v processing errors. Got %v", tt.processingErrors, len(r.ProcessingErrors))
			}
		})
	}
}

func TestShellScriptDownload(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name             string
		filename         string
		unpinned         int
		processingErrors int
		err              error
	}{
		{
			name:     "sh script",
			filename: "../testdata/script-sh",
			unpinned: 7,
		},
		{
			name:     "empty file",
			filename: "./testdata/script-empty.sh",
		},
		{
			name:     "comments",
			filename: "./testdata/script-comments.sh",
		},
		{
			name:     "bash script",
			filename: "./testdata/script-bash",
			unpinned: 11,
		},
		{
			name:     "sh script 2",
			filename: "../testdata/script.sh",
			unpinned: 7,
		},
		{
			name:     "pkg managers",
			filename: "./testdata/script-pkg-managers",
			unpinned: 56,
		},
		{
			name:             "invalid shell script",
			filename:         "./testdata/script-invalid.sh",
			processingErrors: 1, // `curl bla | bash` not detected due to invalid script
		},
		{
			name:     "pinned download regression issue #4771",
			filename: "./testdata/script-wget-pinned",
			unpinned: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error
			if tt.filename == "" {
				content = make([]byte, 0)
			} else {
				content, err = os.ReadFile(tt.filename)
				if err != nil {
					t.Errorf("cannot read file: %v", err)
				}
			}

			var r checker.PinningDependenciesData
			_, err = validateShellScriptIsFreeOfInsecureDownloads(tt.filename, content, &r)

			if !errCmp(err, tt.err) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}

			if err != nil {
				return
			}

			unpinned := countUnpinned(r.Dependencies)

			if tt.unpinned != unpinned {
				t.Errorf("expected %v unpinned. Got %v", tt.unpinned, len(r.Dependencies))
			}

			if tt.processingErrors != len(r.ProcessingErrors) {
				t.Errorf("expected %v processing errors. Got %v", tt.processingErrors, len(r.ProcessingErrors))
			}
		})
	}
}

func TestShellScriptDownloadPinned(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name     string
		filename string
		warns    int
		err      error
	}{
		{
			name:     "sh script",
			filename: "./testdata/script-comments.sh",
		},
		{
			name:     "script free of download",
			filename: "./testdata/script-free-from-download.sh",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error

			content, err = os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			var r checker.PinningDependenciesData
			_, err = validateShellScriptIsFreeOfInsecureDownloads(tt.filename, content, &r)

			if !errCmp(err, tt.err) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}

			if err != nil {
				return
			}

			unpinned := countUnpinned(r.Dependencies)

			if tt.warns != unpinned {
				t.Errorf("expected %v. Got %v", tt.warns, unpinned)
			}
		})
	}
}

func TestGitHubWorkflowRunDownload(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name             string
		filename         string
		unpinned         int
		processingErrors int
		err              error
	}{
		{
			name:     "workflow curl default",
			filename: "./testdata/.github/workflows/github-workflow-curl-default.yaml",
			unpinned: 1,
		},
		{
			name:     "workflow curl no default",
			filename: "./testdata/.github/workflows/github-workflow-curl-no-default.yaml",
			unpinned: 1,
		},
		{
			name:     "wget across steps",
			filename: "./testdata/.github/workflows/github-workflow-wget-across-steps.yaml",
			unpinned: 2,
		},
		{
			name:             "Can't identify OS but doesn't crash",
			filename:         "./testdata/.github/workflows/github-workflow-unknown-os.yaml",
			processingErrors: 1, // job with unknown OS has a skipped step
			unpinned:         1, // only found in 1 in job with known OS
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error
			if tt.filename == "" {
				content = make([]byte, 0)
			} else {
				content, err = os.ReadFile(tt.filename)
				if err != nil {
					t.Errorf("cannot read file: %v", err)
				}
			}
			p := strings.Replace(tt.filename, "./testdata/", "", 1)

			var r checker.PinningDependenciesData

			_, err = validateGitHubWorkflowIsFreeOfInsecureDownloads(p, content, &r)
			if !errCmp(err, tt.err) {
				t.Error(cmp.Diff(err, tt.err, cmpopts.EquateErrors()))
			}

			if err != nil {
				return
			}

			unpinned := countUnpinned(r.Dependencies)

			if tt.unpinned != unpinned {
				t.Errorf("expected %v unpinned. Got %v", tt.unpinned, unpinned)
			}

			if tt.processingErrors != len(r.ProcessingErrors) {
				t.Errorf("expected %v processing errors. Got %v", tt.processingErrors, len(r.ProcessingErrors))
			}
		})
	}
}

func TestGitHubWorkflowUsesLineNumber(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		filename string
		expected []struct {
			dependency string
			startLine  uint
			endLine    uint
		}
	}{
		{
			name:     "unpinned dependency in uses",
			filename: "../testdata/.github/workflows/github-workflow-permissions-run-codeql-write.yaml",
			expected: []struct {
				dependency string
				startLine  uint
				endLine    uint
			}{
				{
					dependency: "github/codeql-action/analyze@v1",
					startLine:  25,
					endLine:    25,
				},
			},
		},
		{
			name:     "multiple unpinned dependency in uses",
			filename: "./testdata/.github/workflows/github-workflow-multiple-unpinned-uses.yaml",
			expected: []struct {
				dependency string
				startLine  uint
				endLine    uint
			}{
				{
					dependency: "github/codeql-action/analyze@v1",
					startLine:  22,
					endLine:    22,
				},
				{
					dependency: "docker/build-push-action@1.2.3",
					startLine:  24,
					endLine:    24,
				},
			},
		},
		{
			name:     "job uses with no steps",
			filename: "./testdata/.github/workflows/github-workflow-job-uses.yaml",
			expected: []struct {
				dependency string
				startLine  uint
				endLine    uint
			}{
				{
					dependency: "slsa-framework/slsa-github-generator/.github/workflows/generator_generic_slsa3.yml@v1.2.0",
					startLine:  30,
					endLine:    30,
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content, err := os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			p := strings.Replace(tt.filename, "../testdata/", "", 1)
			p = strings.Replace(p, "./testdata/", "", 1)
			var r checker.PinningDependenciesData

			_, err = validateGitHubActionWorkflow(p, content, &r,
				(*checker.CheckRequest)(nil), (*immutableReleaseCache)(nil), (*lockfile.File)(nil))
			if err != nil {
				t.Errorf("validateGitHubActionWorkflow: %v", err)
			}
			for _, expectedDep := range tt.expected {
				isExpectedDep := func(dep checker.Dependency) bool {
					return dep.Location.Offset == expectedDep.startLine &&
						dep.Location.EndOffset == expectedDep.endLine &&
						dep.Location.Path == p &&
						dep.Location.Snippet == expectedDep.dependency &&
						dep.Type == checker.DependencyUseTypeGHAction
				}

				if !scut.ValidatePinningDependencies(isExpectedDep, &r) {
					t.Errorf("test failed: dependency not present: %+v", tt.expected)
				}
			}
		})
	}
}

func TestGitHubWorkInsecureDownloadsLineNumber(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		filename string
		expected []struct {
			snippet   string
			startLine uint
			endLine   uint
		}
	}{
		{
			name:     "downloads",
			filename: "./testdata/.github/workflows/github-workflow-download-lines.yaml",
			expected: []struct {
				snippet   string
				startLine uint
				endLine   uint
			}{
				{
					snippet:   "bash /tmp/file",
					startLine: 27,
					endLine:   27,
				},
				{
					snippet:   "/tmp/file2",
					startLine: 29,
					endLine:   29,
				},
				{
					snippet:   "curl bla | bash",
					startLine: 32,
					endLine:   32,
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content, err := os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}

			p := strings.Replace(tt.filename, "./testdata/", "", 1)
			var r checker.PinningDependenciesData

			_, err = validateGitHubWorkflowIsFreeOfInsecureDownloads(p, content, &r)
			if err != nil {
				t.Errorf("error during validateGitHubWorkflowIsFreeOfInsecureDownloads: %v", err)
			}

			for _, expectedDep := range tt.expected {
				isExpectedDep := func(dep checker.Dependency) bool {
					return dep.Location.Offset == expectedDep.startLine &&
						dep.Location.EndOffset == expectedDep.endLine &&
						dep.Location.Path == p &&
						dep.Location.Snippet == expectedDep.snippet &&
						dep.Type == checker.DependencyUseTypeDownloadThenRun
				}

				if !scut.ValidatePinningDependencies(isExpectedDep, &r) {
					t.Errorf("test failed: dependency not present: %+v", tt.expected)
				}
			}
		})
	}
}

func countUnpinned(r []checker.Dependency) int {
	var unpinned int

	for _, dependency := range r {
		if *dependency.Pinned == false {
			unpinned += 1
		}
	}

	return unpinned
}

func stringAsPointer(s string) *string {
	return &s
}

func boolAsPointer(b bool) *bool {
	return &b
}

// TestCollectDockerfilePinning tests the collectDockerfilePinning function.
func TestCollectDockerfilePinning(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                string
		filename            string
		outcomeDependencies []checker.Dependency
		expectError         bool
	}{
		{
			name:        "Workflow with error",
			filename:    "./testdata/.github/workflows/github-workflow-download-lines.yaml",
			expectError: true,
		},
		{
			name:        "Pinned dockerfile",
			filename:    "./testdata/Dockerfile-pinned",
			expectError: false,
			outcomeDependencies: []checker.Dependency{
				{
					Name:     stringAsPointer("python"),
					PinnedAt: stringAsPointer("3.7@sha256:45b23dee08af5e43a7fea6c4cf9c25ccf269ee113168c19722f87876677c5cb2"),
					Location: &checker.File{
						Path:      "./testdata/Dockerfile-pinned",
						Snippet:   "FROM python:3.7@sha256:45b23dee08af5e43a7fea6c4cf9c25ccf269ee113168c19722f87876677c5cb2",
						Offset:    16,
						EndOffset: 16,
						Type:      1,
					},
					Pinned: boolAsPointer(true),
					Type:   "containerImage",
				},
			},
		},
		{
			name:        "Non-pinned dockerfile",
			filename:    "./testdata/Dockerfile-not-pinned",
			expectError: false,
			outcomeDependencies: []checker.Dependency{
				{
					Name:     stringAsPointer("python"),
					PinnedAt: stringAsPointer("3.7"),
					Location: &checker.File{
						Path:      "./testdata/Dockerfile-not-pinned",
						Snippet:   "FROM python:3.7",
						Offset:    17,
						EndOffset: 17,
						FileSize:  0,
						Type:      1,
					},
					Pinned: boolAsPointer(false),
					Type:   "containerImage",
					Remediation: &finding.Remediation{
						Text: "pin your Docker image by updating python:3.7 to python:3.7" +
							"@sha256:eedf63967cdb57d8214db38ce21f105003ed4e4d0358f02bedc057341bcf92a0",
						Markdown: "pin your Docker image by updating python:3.7 to python:3.7" +
							"@sha256:eedf63967cdb57d8214db38ce21f105003ed4e4d0358f02bedc057341bcf92a0",
					},
				},
			},
		},
		{
			name:        "Non-pinned dockerfile as simple",
			filename:    "./testdata/Dockerfile-not-pinned-as-simple",
			expectError: false,
			outcomeDependencies: []checker.Dependency{
				{
					Name:     stringAsPointer("python"),
					PinnedAt: stringAsPointer("3.7"),
					Location: &checker.File{
						Path:      "./testdata/Dockerfile-not-pinned-as-simple",
						Snippet:   "FROM python:3.7 as build",
						Offset:    16,
						EndOffset: 16,
						FileSize:  0,
						Type:      1,
					},
					Pinned: boolAsPointer(false),
					Type:   "containerImage",
					Remediation: &finding.Remediation{
						Text: "pin your Docker image by updating python:3.7 to python:3.7" +
							"@sha256:eedf63967cdb57d8214db38ce21f105003ed4e4d0358f02bedc057341bcf92a0",
						Markdown: "pin your Docker image by updating python:3.7 to python:3.7" +
							"@sha256:eedf63967cdb57d8214db38ce21f105003ed4e4d0358f02bedc057341bcf92a0",
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockRepoClient := mockrepo.NewMockRepoClient(ctrl)
			mockRepoClient.EXPECT().ListFiles(gomock.Any()).Return([]string{tt.filename}, nil).AnyTimes()
			mockRepoClient.EXPECT().GetDefaultBranchName().Return("main", nil).AnyTimes()
			mockRepoClient.EXPECT().URI().Return("github.com/ossf/scorecard").AnyTimes()
			mockRepoClient.EXPECT().GetFileReader(gomock.Any()).DoAndReturn(func(file string) (io.ReadCloser, error) {
				return os.Open(file)
			})

			req := checker.CheckRequest{
				RepoClient: mockRepoClient,
			}
			var r checker.PinningDependenciesData
			err := collectDockerfilePinning(&req, &r)
			if err != nil {
				if !tt.expectError {
					t.Error(err.Error())
				}
			}
			for i := range tt.outcomeDependencies {
				outcomeDependency := &tt.outcomeDependencies[i]
				depend := &r.Dependencies[i]
				if diff := cmp.Diff(outcomeDependency, depend); diff != "" {
					t.Errorf("mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

// TestCollectGitHubActionsWorkflowPinning tests the collectGitHubActionsWorkflowPinning function.
func TestCollectGitHubActionsWorkflowPinning(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                string
		filename            string
		outcomeDependencies []checker.Dependency
		expectError         bool
	}{
		{
			name:        "Pinned dockerfile",
			filename:    "Dockerfile-empty",
			expectError: true,
		},
		{
			name:        "Pinned workflow",
			filename:    ".github/workflows/workflow-pinned.yaml",
			expectError: false,
			outcomeDependencies: []checker.Dependency{
				{
					Name:     stringAsPointer("actions/checkout"),
					PinnedAt: stringAsPointer("daadedc81d5f9d3c06d2c92f49202a3cc2b919ba"),
					Location: &checker.File{
						Path:      ".github/workflows/workflow-pinned.yaml",
						Snippet:   "actions/checkout@daadedc81d5f9d3c06d2c92f49202a3cc2b919ba",
						Offset:    31,
						EndOffset: 31,
						Type:      1,
					},
					Pinned:      boolAsPointer(true),
					Type:        "GitHubAction",
					Remediation: nil,
				},
			},
		},
		{
			name:        "Non-pinned workflow",
			filename:    ".github/workflows/workflow-not-pinned.yaml",
			expectError: false,
			outcomeDependencies: []checker.Dependency{
				{
					Name:     stringAsPointer("actions/checkout"),
					PinnedAt: stringAsPointer("daadedc81d5f9d3c06d2c92f49202a3cc2b919ba"),
					Location: &checker.File{
						Path:      ".github/workflows/workflow-not-pinned.yaml",
						Snippet:   "actions/checkout@daadedc81d5f9d3c06d2c92f49202a3cc2b919ba",
						Offset:    31,
						EndOffset: 31,
						FileSize:  0,
						Type:      1,
					},
					Pinned:      boolAsPointer(true),
					Type:        "GitHubAction",
					Remediation: nil,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockRepoClient := mockrepo.NewMockRepoClient(ctrl)
			mockRepoClient.EXPECT().ListFiles(gomock.Any()).Return([]string{tt.filename}, nil).AnyTimes()
			mockRepoClient.EXPECT().GetDefaultBranchName().Return("main", nil).AnyTimes()
			mockRepoClient.EXPECT().URI().Return("github.com/ossf/scorecard").AnyTimes()
			mockRepoClient.EXPECT().GetFileReader(gomock.Any()).DoAndReturn(func(file string) (io.ReadCloser, error) {
				return os.Open(filepath.Join("testdata", file))
			}).AnyTimes()
			// workflow-not-pinned.yaml references github/codeql-action/analyze@v1,
			// an unpinned tag, which triggers an immutable-release lookup.
			if tt.filename == ".github/workflows/workflow-not-pinned.yaml" {
				mockRepoClient.EXPECT().
					IsReleaseImmutable("github", "codeql-action", "v1").
					Return(false, nil)
			}

			req := checker.CheckRequest{
				RepoClient: mockRepoClient,
			}
			var r checker.PinningDependenciesData
			err := collectGitHubActionsWorkflowPinning(&req, &r)
			if err != nil {
				if !tt.expectError {
					t.Error(err.Error())
				}
			}
			t.Log(r.Dependencies)
			for i := range tt.outcomeDependencies {
				outcomeDependency := &tt.outcomeDependencies[i]
				depend := &r.Dependencies[i]
				if diff := cmp.Diff(outcomeDependency, depend); diff != "" {
					t.Errorf("mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

func TestCsProjAnalysis(t *testing.T) {
	t.Parallel()

	//nolint:govet
	tests := []struct {
		unlocked        int
		expectErrorLogs bool
		name            string
		filename        string
	}{
		{
			name:            "empty file",
			filename:        "./testdata/dotnet-empty.csproj",
			expectErrorLogs: true,
		},
		{
			name:     "locked mode enabled",
			filename: "./testdata/dotnet-locked-mode-enabled.csproj",
			unlocked: 0,
		},
		{
			name:     "locked mode disabled",
			filename: "./testdata/dotnet-locked-mode-disabled.csproj",
			unlocked: 1,
		},
		{
			name:     "locked mode disabled implicitly",
			filename: "./testdata/dotnet-locked-mode-disabled-implicitly.csproj",
			unlocked: 1,
		},
		{
			name:            "invalid file",
			filename:        "./testdata/dotnet-invalid.csproj",
			expectErrorLogs: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error

			content, err = os.ReadFile(tt.filename)
			if err != nil {
				t.Fatalf("cannot read file: %v", err)
			}

			p := strings.Replace(tt.filename, "./testdata/", "", 1)
			p = strings.Replace(p, "../testdata/", "", 1)

			var r []dotnetCsprojLockedData
			dl := scut.TestDetailLogger{}

			_, err = analyseCsprojLockedMode(p, content, &r, &dl)
			if err != nil {
				t.Fatalf("unexpected error %v", err)
				return
			}
			if tt.expectErrorLogs {
				messages := dl.Flush()
				if len(messages) != 0 && messages[0].Type != checker.DetailWarn {
					t.Errorf("expected logged warning, got none")
				}
			}

			unlocked := 0
			for _, d := range r {
				if !d.LockedModeSet {
					unlocked++
				}
			}

			if tt.unlocked != unlocked {
				t.Errorf("expected %v. Got %v", tt.unlocked, unlocked)
			}
		})
	}
}

func TestCollectInsecureNugetCsproj(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                string
		filenames           []string
		stagedDependencies  []checker.Dependency
		outcomeDependencies []checker.Dependency
		expectError         bool
	}{
		{
			name:        "pinned by command and 'locked mode' disabled implicitly",
			filenames:   []string{"./dotnet-locked-mode-disabled-implicitly.csproj"},
			expectError: false,
			stagedDependencies: []checker.Dependency{
				{
					Type:        checker.DependencyUseTypeNugetCommand,
					Pinned:      boolAsPointer(true),
					Remediation: nil,
				},
			},
			outcomeDependencies: []checker.Dependency{
				{
					Type:        checker.DependencyUseTypeNugetCommand,
					Pinned:      boolAsPointer(true),
					Remediation: nil,
				},
			},
		},
		{
			name:        "unpinned by command and 'locked mode' disabled implicitly",
			filenames:   []string{"./dotnet-locked-mode-disabled-implicitly.csproj"},
			expectError: false,
			stagedDependencies: []checker.Dependency{
				{
					Type:   checker.DependencyUseTypeNugetCommand,
					Pinned: boolAsPointer(false),
					Remediation: &finding.Remediation{
						Text: "pin your dependencies by either using a lockfile (https://learn.microsoft.com/en-us/nuget/consume-packages/package-references-in-project-files#locking-dependencies) or by enabling central package management (https://learn.microsoft.com/en-us/nuget/consume-packages/Central-Package-Management)",
					},
				},
			},
			outcomeDependencies: []checker.Dependency{
				{
					Type:   checker.DependencyUseTypeNugetCommand,
					Pinned: boolAsPointer(false),
					Remediation: &finding.Remediation{
						Text: "pin your dependencies by either using a lockfile (https://learn.microsoft.com/en-us/nuget/consume-packages/package-references-in-project-files#locking-dependencies) or by enabling central package management (https://learn.microsoft.com/en-us/nuget/consume-packages/Central-Package-Management)",
					},
				},
			},
		},
		{
			name:        "unpinned by command and 'locked mode' enabled",
			filenames:   []string{"./dotnet-locked-mode-enabled.csproj"},
			expectError: false,
			stagedDependencies: []checker.Dependency{
				{
					Type:   checker.DependencyUseTypeNugetCommand,
					Pinned: boolAsPointer(false),
					Remediation: &finding.Remediation{
						Text: "pin your dependencies by either using a lockfile (https://learn.microsoft.com/en-us/nuget/consume-packages/package-references-in-project-files#locking-dependencies) or by enabling central package management (https://learn.microsoft.com/en-us/nuget/consume-packages/Central-Package-Management)",
					},
				},
			},
			outcomeDependencies: []checker.Dependency{
				{
					Type:        checker.DependencyUseTypeNugetCommand,
					Pinned:      boolAsPointer(true),
					Remediation: nil,
				},
			},
		},
		{
			name:        "unpinned by command and 'locked mode' enabled and disabled in different csproj files",
			filenames:   []string{"./dotnet-locked-mode-enabled.csproj", "./dotnet-locked-mode-disabled.csproj"},
			expectError: false,
			stagedDependencies: []checker.Dependency{
				{
					Type:        checker.DependencyUseTypeNugetCommand,
					Pinned:      boolAsPointer(false),
					Remediation: &finding.Remediation{Text: "remediate"},
				},
			},
			outcomeDependencies: []checker.Dependency{
				{
					Type:        checker.DependencyUseTypeNugetCommand,
					Pinned:      boolAsPointer(false),
					Remediation: &finding.Remediation{Text: "remediate: some of your csproj files set the RestoreLockedMode property to true, while other do not set it: ./dotnet-locked-mode-disabled.csproj"},
				},
			},
		},
		{
			name:        "unpinned by command and error in csproj files",
			filenames:   []string{"./dotnet-invalid.csproj"},
			expectError: true,
			stagedDependencies: []checker.Dependency{
				{
					Type:        checker.DependencyUseTypeNugetCommand,
					Pinned:      boolAsPointer(false),
					Remediation: &finding.Remediation{Text: "remediate"},
				},
			},
			outcomeDependencies: []checker.Dependency{
				{
					Type:        checker.DependencyUseTypeNugetCommand,
					Pinned:      boolAsPointer(false),
					Remediation: &finding.Remediation{Text: "remediate"},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mockRepoClient := mockrepo.NewMockRepoClient(ctrl)
			mockRepoClient.EXPECT().ListFiles(gomock.Any()).Return(tt.filenames, nil).AnyTimes()
			mockRepoClient.EXPECT().GetDefaultBranchName().Return("main", nil).AnyTimes()
			mockRepoClient.EXPECT().URI().Return("github.com/ossf/scorecard").AnyTimes()
			mockRepoClient.EXPECT().GetFileReader(gomock.Any()).AnyTimes().DoAndReturn(func(file string) (io.ReadCloser, error) {
				return os.Open(filepath.Join("testdata", file))
			})
			testPinningData := checker.PinningDependenciesData{
				Dependencies: tt.stagedDependencies,
			}

			dl := scut.TestDetailLogger{}

			req := checker.CheckRequest{
				RepoClient: mockRepoClient,
				Dlogger:    &dl,
			}

			err := postProcessNugetDependencies(&req, &testPinningData)
			if err != nil {
				if !tt.expectError {
					t.Error(err.Error())
				}
			}
			t.Log(tt.stagedDependencies)
			if diff := cmp.Diff(tt.outcomeDependencies, tt.stagedDependencies); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCollectPostProcessNugetCPMDependencies(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                            string
		inputNugetDependencies          []*checker.Dependency
		data                            *nugetPostProcessData
		expectedOutputNugetDependencies []checker.Dependency
	}{
		{
			name: "All dependencies are fixed",
			inputNugetDependencies: []*checker.Dependency{
				{
					Name:   newString("dep1"),
					Type:   checker.DependencyUseTypeNugetCommand,
					Pinned: boolAsPointer(false),
					Remediation: &finding.Remediation{
						Text: "remediate",
					},
				},
			},
			data: &nugetPostProcessData{
				CpmConfig: properties.CentralPackageManagementConfig{
					PackageVersions: []properties.NugetPackage{
						{
							Name:    "dep1",
							Version: "1.0.0",
							IsFixed: true,
						},
						{
							Name:    "dep2",
							Version: "1.0.0",
							IsFixed: true,
						},
					},
				},
			},
			expectedOutputNugetDependencies: []checker.Dependency{
				{
					Name:   newString("dep1"),
					Type:   checker.DependencyUseTypeNugetCommand,
					Pinned: boolAsPointer(true),
				},
			},
		},
		{
			name: "Some dependencies are fixed",
			inputNugetDependencies: []*checker.Dependency{
				{
					Name:   newString("dep1"),
					Type:   checker.DependencyUseTypeNugetCommand,
					Pinned: boolAsPointer(false),
					Remediation: &finding.Remediation{
						Text: "remediate",
					},
				},
			},
			data: &nugetPostProcessData{
				CpmConfig: properties.CentralPackageManagementConfig{
					PackageVersions: []properties.NugetPackage{
						{
							Name:    "dep1",
							Version: "1.0.0",
							IsFixed: true,
						},
						{
							Name:    "dep2",
							Version: "1.0.0",
							IsFixed: false,
						},
					},
				},
			},
			expectedOutputNugetDependencies: []checker.Dependency{
				{
					Name:   newString("dep1"),
					Type:   checker.DependencyUseTypeNugetCommand,
					Pinned: boolAsPointer(false),
				},
			},
		},
		{
			name: "No dependencies are fixed",
			inputNugetDependencies: []*checker.Dependency{
				{
					Name:   newString("dep1"),
					Type:   checker.DependencyUseTypeNugetCommand,
					Pinned: boolAsPointer(false),
					Remediation: &finding.Remediation{
						Text: "remediate",
					},
				},
			},
			data: &nugetPostProcessData{
				CpmConfig: properties.CentralPackageManagementConfig{
					PackageVersions: []properties.NugetPackage{
						{
							Name:    "dep1",
							Version: "1.0.0",
							IsFixed: false,
						},
						{
							Name:    "dep2",
							Version: "1.0.0",
							IsFixed: false,
						},
					},
				},
			},
			expectedOutputNugetDependencies: []checker.Dependency{
				{
					Name:   newString("dep1"),
					Type:   checker.DependencyUseTypeNugetCommand,
					Pinned: boolAsPointer(false),
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			collectPostProcessNugetCPMDependencies(tt.inputNugetDependencies, tt.data)
			for i, dep := range tt.inputNugetDependencies {
				if *dep.Pinned != *tt.expectedOutputNugetDependencies[i].Pinned {
					t.Errorf("Expected dependency %v, got %v", tt.expectedOutputNugetDependencies[i], dep)
				}
			}
		})
	}
}

func TestPinningDependenciesData_GetDependenciesByType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		data     checker.PinningDependenciesData
		useType  checker.DependencyUseType
		expected []checker.Dependency
	}{
		{
			name: "No staged dependencies",
			data: checker.PinningDependenciesData{
				Dependencies: []checker.Dependency{},
			},
			useType:  checker.DependencyUseTypeGHAction,
			expected: []checker.Dependency{},
		},
		{
			name: "Single matching dependency",
			data: checker.PinningDependenciesData{
				Dependencies: []checker.Dependency{
					{
						Name: newString("dep1"),
						Type: checker.DependencyUseTypeGHAction,
					},
				},
			},
			useType: checker.DependencyUseTypeGHAction,
			expected: []checker.Dependency{
				{
					Name: newString("dep1"),
					Type: checker.DependencyUseTypeGHAction,
				},
			},
		},
		{
			name: "Multiple dependencies with one match",
			data: checker.PinningDependenciesData{
				Dependencies: []checker.Dependency{
					{
						Name: newString("dep1"),
						Type: checker.DependencyUseTypeGHAction,
					},
					{
						Name: newString("dep2"),
						Type: checker.DependencyUseTypeDockerfileContainerImage,
					},
				},
			},
			useType: checker.DependencyUseTypeGHAction,
			expected: []checker.Dependency{
				{
					Name: newString("dep1"),
					Type: checker.DependencyUseTypeGHAction,
				},
			},
		},
		{
			name: "Multiple dependencies with multiple matches",
			data: checker.PinningDependenciesData{
				Dependencies: []checker.Dependency{
					{
						Name: newString("dep1"),
						Type: checker.DependencyUseTypeGHAction,
					},
					{
						Name: newString("dep2"),
						Type: checker.DependencyUseTypeGHAction,
					},
				},
			},
			useType: checker.DependencyUseTypeGHAction,
			expected: []checker.Dependency{
				{
					Name: newString("dep1"),
					Type: checker.DependencyUseTypeGHAction,
				},
				{
					Name: newString("dep2"),
					Type: checker.DependencyUseTypeGHAction,
				},
			},
		},
		{
			name: "No matching dependencies",
			data: checker.PinningDependenciesData{
				Dependencies: []checker.Dependency{
					{
						Name: newString("dep1"),
						Type: checker.DependencyUseTypeDockerfileContainerImage,
					},
				},
			},
			useType:  checker.DependencyUseTypeGHAction,
			expected: []checker.Dependency{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			result := getDependenciesByType(&tt.data, tt.useType)
			if len(result) != len(tt.expected) {
				t.Errorf("Expected %d dependencies, got %d", len(tt.expected), len(result))
			}
			for i, dep := range result {
				if *dep.Name != *tt.expected[i].Name || dep.Type != tt.expected[i].Type {
					t.Errorf("Expected dependency %v, got %v", tt.expected[i], dep)
				}
			}
		})
	}
}

func TestAnalyseCentralPackageManagementPinned(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                 string
		filename             string
		pinnedDependencies   int
		unpinnedDependencies int
		expectedError        bool
		IsCPMEnabled         bool
	}{
		{
			name:                 "Pinned dependencies",
			filename:             "./testdata/Directory.Pinned.packages.props",
			IsCPMEnabled:         true,
			pinnedDependencies:   1,
			unpinnedDependencies: 0,
			expectedError:        false,
		},
		{
			name:                 "Pinned multiple dependencies",
			filename:             "./testdata/Directory.PinnedMultipleGroups.packages.props",
			IsCPMEnabled:         true,
			pinnedDependencies:   2,
			unpinnedDependencies: 0,
			expectedError:        false,
		},
		{
			name:                 "Unpinned CPM false",
			filename:             "./testdata/Directory.CPMFalse.packages.props",
			IsCPMEnabled:         false,
			pinnedDependencies:   0,
			unpinnedDependencies: 0,
			expectedError:        false,
		},
		{
			name:                 "Unpinned CPM undeclared",
			filename:             "./testdata/Directory.Undeclared.packages.props",
			IsCPMEnabled:         false,
			pinnedDependencies:   0,
			unpinnedDependencies: 0,
			expectedError:        false,
		},
		{
			name:                 "Unpinned version undeclared",
			filename:             "./testdata/Directory.UndeclaredVersions.packages.props",
			IsCPMEnabled:         true,
			pinnedDependencies:   0,
			unpinnedDependencies: 1,
			expectedError:        false,
		},
		{
			name:                 "Unpinned version range",
			filename:             "./testdata/Directory.UnpinnedVersions.packages.props",
			IsCPMEnabled:         true,
			pinnedDependencies:   0,
			unpinnedDependencies: 1,
			expectedError:        false,
		},
		{
			name:                 "Unpinned version range in second group",
			filename:             "./testdata/Directory.UnpinnedMultipleGroups.packages.props",
			IsCPMEnabled:         true,
			pinnedDependencies:   1,
			unpinnedDependencies: 1,
			expectedError:        false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error
			content, err = os.ReadFile(tt.filename)
			if err != nil {
				t.Fatalf("cannot read file: %v", err)
			}
			var nugetPostProcessData nugetPostProcessData
			dl := scut.TestDetailLogger{}
			_, err = processDirectoryPropsFile(tt.filename, content, &nugetPostProcessData, dl)
			if tt.expectedError {
				if err == nil {
					t.Errorf("expected error is nil")
					return
				}
			}
			if tt.IsCPMEnabled != nugetPostProcessData.CpmConfig.IsCPMEnabled {
				t.Errorf("expected %t cpm enabled. Got %t", tt.IsCPMEnabled, nugetPostProcessData.CpmConfig.IsCPMEnabled)
			}
			pinned, unpinned := 0, 0
			for _, version := range nugetPostProcessData.CpmConfig.PackageVersions {
				if version.IsFixed {
					pinned++
				} else {
					unpinned++
				}
			}
			if pinned != tt.pinnedDependencies {
				t.Errorf("expected %v pinned dependencies. Got %v", tt.pinnedDependencies, pinned)
			}
			if unpinned != tt.unpinnedDependencies {
				t.Errorf("expected %v unpinned dependencies. Got %v", tt.unpinnedDependencies, unpinned)
			}
		})
	}
}

func newString(s string) *string {
	return &s
}
