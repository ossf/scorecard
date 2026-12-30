// Copyright 2022 OpenSSF Scorecard Authors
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

// NOTE: In GitLab repositories are called projects, however to ensure compatibility,
// this package will regard to GitLab projects as repositories.
package gitlabrepo

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
)

type Repo struct {
	scheme        string
	host          string
	owner         string
	project       string
	projectID     string
	defaultBranch string
	commitSHA     string
	// pinnedSHA is the commit HEAD resolved to when the client was
	// initialized for HEAD. Files and commits are read at it; commitSHA
	// stays HEAD so HEAD-only operations remain available.
	pinnedSHA string
	metadata  []string
}

// fileRef is the commit files and commits are read at: the pinned commit
// when the client was initialized for HEAD and HEAD resolved, otherwise
// commitSHA.
func (r *Repo) fileRef() string {
	if r.pinnedSHA != "" {
		return r.pinnedSHA
	}
	return r.commitSHA
}

// noCommits reports whether HEAD resolved to no commit when the client was
// initialized for HEAD, as it does in a project with no commits.
func (r *Repo) noCommits() bool {
	return strings.EqualFold(r.commitSHA, clients.HeadSHA) && r.pinnedSHA == ""
}

var errInvalidGitlabRepoURL = errors.New("repo is not a gitlab repo")

// Parses input string into repoURL struct
/*
*  Accepted input string formats are as follows:
	*  "gitlab.<companyDomain:string>.com/<owner:string>/<projectID:string>"
	* "https://gitlab.<companyDomain:string>.com/<owner:string>/<projectID:string>"

The following input format is not supported:
	* https://gitlab.<companyDomain:string>.com/projects/<projectID:int>
*/
func (r *Repo) parse(input string) error {
	var t string
	c := strings.Split(input, "/")
	switch l := len(c); {
	// owner/repo format is not supported for gitlab, it's github-only
	case l == 2:
		return sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("gitlab repo must specify host: %s", input))
	case l >= 3:
		t = input
	}

	u, err := url.Parse(withDefaultScheme(t))
	if err != nil {
		return sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("url.Parse: %v", err))
	}

	// fixup the URL, for situations where GL_HOST contains part of the path
	// https://github.com/ossf/scorecard/issues/3696
	if h := os.Getenv("GL_HOST"); h != "" {
		hostURL, err := url.Parse(withDefaultScheme(h))
		if err != nil {
			return sce.WithMessage(sce.ErrScorecardInternal, fmt.Sprintf("url.Parse GL_HOST: %v", err))
		}

		// only modify behavior of repos which fall under GL_HOST
		if hostURL.Host == u.Host {
			// without the scheme and without trailing slashes
			u.Host = hostURL.Host + strings.TrimRight(hostURL.Path, "/")
			// remove any part of the path which belongs to the host
			u.Path = strings.TrimPrefix(u.Path, hostURL.Path)
		}
	}

	const splitLen = 2
	split := strings.SplitN(strings.Trim(u.Path, "/"), "/", splitLen)
	if len(split) != splitLen {
		return sce.WithMessage(sce.ErrInvalidURL, fmt.Sprintf("%v. Expected full repository url", input))
	}

	r.scheme, r.host, r.owner, r.project = u.Scheme, u.Host, split[0], split[1]
	return nil
}

// configuredHost returns the host named by GL_HOST, and that host with any
// path prefix GL_HOST carries.
func configuredHost() (host, hostWithPath string, ok bool) {
	h := os.Getenv("GL_HOST")
	if h == "" {
		return "", "", false
	}
	u, err := url.Parse(withDefaultScheme(h))
	if err != nil || u.Host == "" {
		return "", "", false
	}
	return u.Host, u.Host + strings.TrimRight(u.Path, "/"), true
}

// IsConfiguredHost reports whether host is the host named by GL_HOST.
func IsConfiguredHost(host string) bool {
	h, _, ok := configuredHost()
	return ok && strings.EqualFold(h, host)
}

// isConfiguredRepoHost reports whether a parsed repository host, which
// includes any GL_HOST path prefix, is the GL_HOST instance.
func isConfiguredRepoHost(repoHost string) bool {
	_, hp, ok := configuredHost()
	return ok && strings.EqualFold(hp, repoHost)
}

// Allow skipping scheme for ease-of-use, default to https.
func withDefaultScheme(uri string) string {
	if strings.Contains(uri, "://") {
		return uri
	}
	return "https://" + uri
}

// URI implements Repo.URI().
func (r *Repo) URI() string {
	return fmt.Sprintf("%s/%s/%s", r.host, r.owner, r.project)
}

func (r *Repo) Host() string {
	return r.host
}

// String implements Repo.String.
func (r *Repo) String() string {
	return fmt.Sprintf("%s-%s_%s", r.host, r.owner, r.project)
}

// IsValid implements Repo.IsValid.
func (r *Repo) IsValid() error {
	if strings.TrimSpace(r.owner) == "" || strings.TrimSpace(r.project) == "" {
		return sce.WithMessage(sce.ErrInvalidURL, "expected full project url: "+r.URI())
	}

	// GitLab is only reached over https.
	if r.scheme != "https" {
		return sce.WithMessage(sce.ErrInvalidURL, "gitlab repo must use https: "+r.URI())
	}

	if strings.Contains(r.host, "gitlab.") || isConfiguredRepoHost(r.host) {
		return nil
	}

	// Other hosts are not probed: a self-hosted instance whose host
	// doesn't contain "gitlab." is named with GL_HOST.
	return fmt.Errorf("%w: %s; set GL_HOST to scan a self-hosted GitLab instance",
		errInvalidGitlabRepoURL, r.host)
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
	return clients.RepoTypeGitLab
}

// Path() implements RepoClient.Path.
func (r *Repo) Path() string {
	return fmt.Sprintf("%s/%s", r.owner, r.project)
}

// MakeGitlabRepo takes input of forms in parse and returns and implementation
// of clients.Repo interface.
func MakeGitlabRepo(input string) (clients.Repo, error) {
	var repo Repo
	if err := repo.parse(input); err != nil {
		return nil, fmt.Errorf("error during parse: %w", err)
	}
	if err := repo.IsValid(); err != nil {
		return nil, fmt.Errorf("error in IsValid: %w", err)
	}

	return &repo, nil
}
