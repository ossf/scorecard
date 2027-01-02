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

package azuredevopsrepo

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/microsoft/azure-devops-go-api/azuredevops/v7"
	"github.com/microsoft/azure-devops-go-api/azuredevops/v7/git"

	sce "github.com/ossf/scorecard/v5/errors"
)

const testPinnedSHA = "0123456789abcdef0123456789abcdef01234567"

var errTestTransport = errors.New("connection reset")

func TestResolveHead(t *testing.T) {
	t.Parallel()
	notFound, serverError := http.StatusNotFound, http.StatusInternalServerError
	sha := testPinnedSHA
	tests := []struct {
		stats   *git.GitBranchStats
		err     error
		wantErr error
		name    string
		want    string
	}{
		{name: "branch head", stats: &git.GitBranchStats{Commit: &git.GitCommitRef{CommitId: &sha}}, want: testPinnedSHA},
		{name: "missing branch", err: azuredevops.WrappedError{StatusCode: &notFound}},
		{name: "missing branch, pointer error", err: &azuredevops.WrappedError{StatusCode: &notFound}},
		{name: "server error", err: azuredevops.WrappedError{StatusCode: &serverError}, wantErr: sce.ErrRepoUnreachable},
		{name: "transport error", err: errTestTransport, wantErr: sce.ErrRepoUnreachable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var gotArgs git.GetBranchArgs
			getBranch := func(_ context.Context, args git.GetBranchArgs) (*git.GitBranchStats, error) {
				gotArgs = args
				return tt.stats, tt.err
			}
			got, err := resolveHead(context.Background(), getBranch, "repo-id", "main")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("resolveHead() error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("resolveHead() = %q, want %q", got, tt.want)
			}
			if *gotArgs.RepositoryId != "repo-id" || *gotArgs.Name != "main" {
				t.Errorf("GetBranch args = %q, %q; want repo-id, main", *gotArgs.RepositoryId, *gotArgs.Name)
			}
		})
	}
}

func TestVersion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		wantType    git.GitVersionType
		wantVersion string
		repo        Repo
	}{
		{
			name:        "HEAD pinned",
			repo:        Repo{commitSHA: headCommit, defaultBranch: "main", pinnedSHA: testPinnedSHA},
			wantType:    git.GitVersionTypeValues.Commit,
			wantVersion: testPinnedSHA,
		},
		{
			name:        "HEAD unpinned",
			repo:        Repo{commitSHA: headCommit, defaultBranch: "main"},
			wantType:    git.GitVersionTypeValues.Branch,
			wantVersion: "main",
		},
		{
			name:        "specific commit",
			repo:        Repo{commitSHA: testPinnedSHA, defaultBranch: "main"},
			wantType:    git.GitVersionTypeValues.Commit,
			wantVersion: testPinnedSHA,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v := tt.repo.version()
			if *v.VersionType != tt.wantType || *v.Version != tt.wantVersion {
				t.Errorf("version() = %s %s, want %s %s", *v.VersionType, *v.Version, tt.wantType, tt.wantVersion)
			}
		})
	}
}

func TestResolveHeadNoDefaultBranch(t *testing.T) {
	t.Parallel()
	getBranch := func(context.Context, git.GetBranchArgs) (*git.GitBranchStats, error) {
		t.Error("GetBranch called for a repository with no default branch")
		return nil, nil
	}
	got, err := resolveHead(context.Background(), getBranch, "repo-id", "")
	if err != nil || got != "" {
		t.Errorf(`resolveHead() = %q, %v; want "", nil`, got, err)
	}
}
