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

package githubrepo

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
)

type Repo struct {
	host, owner, repo, defaultBranch, commitSHA string
	// pinnedSHA is the commit HEAD resolved to when the client was
	// initialized for HEAD. Files and commits are read at it; commitSHA
	// stays HEAD so HEAD-only operations remain available.
	pinnedSHA string
	metadata  []string
}

// Parses input string into repoURL struct.
// Accepts "owner/repo" or "github.com/owner/repo", with an optional trailing ".git".
func (r *Repo) parse(input string) error {
	var t string

	const two = 2
	const three = 3

	c := strings.Split(input, "/")

	switch l := len(c); {
	// This will takes care for repo/owner format.
	// By default it will use github.com
	case l == two:
		githubHost, isGhHost := os.LookupEnv("GH_HOST")
		if !isGhHost {
			githubHost = "github.com"
		}
		t = githubHost + "/" + c[0] + "/" + c[1]
	case l >= three:
		t = input
	}

	// Allow skipping scheme for ease-of-use, default to https.
	if !strings.Contains(t, "://") {
		t = "https://" + t
	}

	u, e := url.Parse(t)
	if e != nil {
		return sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("url.Parse: %v", e))
	}

	const splitLen = 2
	split := strings.SplitN(strings.Trim(u.Path, "/"), "/", splitLen)
	if len(split) != splitLen {
		return sce.WithMessage(sce.ErrInvalidURL, fmt.Sprintf("%v. Expected full repository url", input))
	}

	// Clone URLs copied from GitHub end in ".git", which isn't part of the repository name.
	r.host, r.owner, r.repo = u.Host, split[0], strings.TrimSuffix(split[1], ".git")
	return nil
}

// URI implements Repo.URI().
func (r *Repo) URI() string {
	return fmt.Sprintf("%s/%s/%s", r.host, r.owner, r.repo)
}

func (r *Repo) Host() string {
	return r.host
}

// String implements Repo.String.
func (r *Repo) String() string {
	return fmt.Sprintf("%s-%s-%s", r.host, r.owner, r.repo)
}

// IsValid implements Repo.IsValid.
func (r *Repo) IsValid() error {
	githubHost := os.Getenv("GH_HOST")
	switch r.host {
	case "github.com":
	case githubHost:
	default:
		return sce.WithMessage(sce.ErrUnsupportedHost, r.host)
	}

	if strings.TrimSpace(r.owner) == "" || strings.TrimSpace(r.repo) == "" {
		return sce.WithMessage(sce.ErrInvalidURL,
			fmt.Sprintf("%v. Expected the full repository url", r.URI()))
	}
	return nil
}

func (r *Repo) AppendMetadata(metadata ...string) {
	r.metadata = append(r.metadata, metadata...)
}

// Metadata implements Repo.Metadata.
func (r *Repo) Metadata() []string {
	return r.metadata
}

// Type implements Repo.Type.
func (r *Repo) Type() clients.RepoType {
	return clients.RepoTypeGitHub
}

func (r *Repo) commitExpression() string {
	if r.pinnedSHA != "" {
		return r.pinnedSHA
	}
	if strings.EqualFold(r.commitSHA, clients.HeadSHA) {
		// TODO(#575): Confirm that this works as expected.
		return fmt.Sprintf("heads/%s", r.defaultBranch)
	}
	return r.commitSHA
}

// noCommits reports whether HEAD resolved to no commit when the client was
// initialized for HEAD, as it does in a repository with no commits.
func (r *Repo) noCommits() bool {
	return strings.EqualFold(r.commitSHA, clients.HeadSHA) && r.pinnedSHA == ""
}

// fileRef is the commit files are read at: the pinned commit when the
// client was initialized for HEAD and HEAD resolved, otherwise commitSHA.
func (r *Repo) fileRef() string {
	if r.pinnedSHA != "" {
		return r.pinnedSHA
	}
	return r.commitSHA
}

// MakeGithubRepo takes input of form "owner/repo" or "github.com/owner/repo"
// and returns an implementation of clients.Repo interface.
func MakeGithubRepo(input string) (clients.Repo, error) {
	var repo Repo
	if err := repo.parse(input); err != nil {
		return nil, fmt.Errorf("error during parse: %w", err)
	}
	if err := repo.IsValid(); err != nil {
		return nil, fmt.Errorf("error in IsValid: %w", err)
	}
	return &repo, nil
}

// Path() implements RepoClient.Path.
func (r *Repo) Path() string {
	return fmt.Sprintf("%s/%s", r.owner, r.repo)
}
