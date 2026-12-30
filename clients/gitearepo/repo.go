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

package gitearepo

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/ossf/scorecard/v5/clients"
)

const (
	// CodebergHost is the default host for Codeberg (Forgejo-based).
	CodebergHost   = "codeberg.org"
	giteaHostEnv   = "GITEA_HOST"
	forgejoHostEnv = "FORGEJO_HOST"
)

var (
	errInvalidRepoURI = errors.New("invalid Gitea/Forgejo repository URI")
	errEmptyHost      = errors.New("empty repository host")
)

// Repo represents a Gitea, Forgejo, or Codeberg repository.
type Repo struct {
	scheme   string
	host     string
	owner    string
	repo     string
	metadata []string
}

// MakeGiteaRepo parses a repository URI into a Gitea/Forgejo Repo.
func MakeGiteaRepo(uri string) (clients.Repo, error) {
	if uri == "" {
		return nil, fmt.Errorf("%w: empty URI", errInvalidRepoURI)
	}

	raw := uri
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidRepoURI, err)
	}
	if parsed.Host == "" {
		return nil, errEmptyHost
	}

	path := strings.Trim(parsed.Path, "/")
	path = strings.TrimSuffix(path, ".git")
	parts := strings.Split(path, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return nil, fmt.Errorf("%w: expected owner/repo in %q", errInvalidRepoURI, uri)
	}

	scheme := parsed.Scheme
	if scheme == "" {
		scheme = "https"
	}

	return &Repo{
		scheme: scheme,
		host:   parsed.Host,
		owner:  parts[0],
		repo:   parts[1],
	}, nil
}

// HasGiteaHost reports whether uri targets Codeberg or a configured Gitea/Forgejo host.
func HasGiteaHost(uri string) bool {
	if uri == "" {
		return false
	}
	raw := uri
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return false
	}

	host := strings.ToLower(parsed.Host)
	if host == CodebergHost {
		return true
	}

	for _, envKey := range []string{giteaHostEnv, forgejoHostEnv} {
		if configured := strings.TrimSpace(os.Getenv(envKey)); configured != "" {
			if strings.EqualFold(host, configured) {
				return true
			}
		}
	}
	return false
}

// Path returns owner/repo.
func (r *Repo) Path() string {
	return r.owner + "/" + r.repo
}

// URI returns the full repository URI.
func (r *Repo) URI() string {
	return fmt.Sprintf("%s/%s/%s", r.host, r.owner, r.repo)
}

// Host returns the repository host.
func (r *Repo) Host() string {
	return r.host
}

// Origin returns the scheme and host of the repository.
func (r *Repo) Origin() string {
	scheme := r.scheme
	if scheme == "" {
		scheme = "https"
	}
	return scheme + "://" + r.host
}

// String returns the repository URI.
func (r *Repo) String() string {
	return r.URI()
}

// IsValid validates that the repository has a non-empty host, owner, and name.
func (r *Repo) IsValid() error {
	if r.host == "" || r.owner == "" || r.repo == "" {
		return fmt.Errorf("%w: %s", errInvalidRepoURI, r.URI())
	}
	return nil
}

// Metadata returns repository metadata.
func (r *Repo) Metadata() []string {
	return r.metadata
}

// AppendMetadata appends metadata entries to the repository.
func (r *Repo) AppendMetadata(metadata ...string) {
	r.metadata = append(r.metadata, metadata...)
}

// Type returns RepoTypeGitea.
func (r *Repo) Type() clients.RepoType {
	return clients.RepoTypeGitea
}
