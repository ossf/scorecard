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

// Package forge holds the registry of repository forges Scorecard can scan
// and resolves a repository argument to one of them.
package forge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/clients/azuredevopsrepo"
	"github.com/ossf/scorecard/v5/clients/gitearepo"
	"github.com/ossf/scorecard/v5/clients/githubrepo"
	"github.com/ossf/scorecard/v5/clients/gitlabrepo"
	"github.com/ossf/scorecard/v5/log"
)

// Match is how strongly a forge claims a host, decided without network access.
type Match int

const (
	// NoMatch means the forge does not claim the host.
	NoMatch Match = iota
	// Heuristic means the host looks like the forge's, such as a host
	// containing "gitlab.".
	Heuristic
	// BuiltIn means the host is one of the forge's own hosts.
	BuiltIn
	// Configured means the host is set in the forge's configuration
	// variable, such as GH_HOST or GL_HOST.
	Configured
)

const experimentalEnv = "SCORECARD_EXPERIMENTAL"

// Tier is a forge's support tier, as defined in docs/forges.md.
type Tier int

const (
	// TierExperimental forges resolve only when SCORECARD_EXPERIMENTAL is
	// set. It is the zero value, so an entry that names no tier is gated.
	TierExperimental Tier = iota
	// TierSupported forges resolve by default.
	TierSupported
	// TierDeprecated forges resolve only when SCORECARD_EXPERIMENTAL is set,
	// and every scan prints a warning.
	TierDeprecated
)

// String returns the tier's name as docs/forges.md writes it.
func (t Tier) String() string {
	switch t {
	case TierExperimental:
		return "experimental"
	case TierSupported:
		return "supported"
	case TierDeprecated:
		return "deprecated"
	}
	return fmt.Sprintf("Tier(%d)", int(t))
}

var (
	errExperimental = errors.New("forge support is not enabled by default")
	errHostConflict = errors.New("host is claimed by more than one forge")
	errNoForge      = errors.New("no forge matches the repository host")
	errUnknownType  = errors.New("no forge is registered for repository type")
)

// ClientOptions configures a forge's default repository client.
type ClientOptions struct {
	// Logger is used by clients that log requests. It may be nil.
	Logger *log.Logger
	// GitMode selects git file mode where the forge supports it.
	GitMode bool
}

// Packaging names the Packaging collector a forge's clients use. The
// collectors live with the checks, which this package can't import.
type Packaging int

const (
	// NoPackaging means the forge has no Packaging collector.
	NoPackaging Packaging = iota
	// GitHubPackaging collects GitHub Actions publishing workflows.
	GitHubPackaging
	// GitLabPackaging collects GitLab CI publishing jobs.
	GitLabPackaging
)

// Entry describes one forge.
type Entry struct {
	// Match reports how strongly the forge claims the URI's host. It must
	// not send a request.
	Match func(uri, host string) Match
	// Parse turns a URI into a repository. It runs only for a URI whose
	// host the forge matched.
	Parse func(uri string) (clients.Repo, error)
	// NewClient creates the default client for a repository of this forge.
	NewClient func(ctx context.Context, repo clients.Repo, opts ClientOptions) (clients.RepoClient, error)
	// OwnsClient reports whether a client is this forge's default client.
	OwnsClient func(c clients.RepoClient) bool
	// Name is the forge's display name.
	Name string
	// Type is the repository type its repositories report.
	Type clients.RepoType
	// Hosts describes, for docs/forges.md, the hosts the forge matches
	// without a request.
	Hosts []string
	// Packaging is the Packaging collector for the forge's default client.
	Packaging Packaging
	// Tier is the forge's support tier.
	Tier Tier
}

// registry lists the forges in resolution order.
var registry = []Entry{
	{
		Name:  "GitHub",
		Type:  clients.RepoTypeGitHub,
		Tier:  TierSupported,
		Hosts: []string{"`github.com`", "`GH_HOST`"},
		Match: matchGitHub,
		Parse: githubrepo.MakeGithubRepo,
		NewClient: func(ctx context.Context, _ clients.Repo, opts ClientOptions) (clients.RepoClient, error) {
			if opts.GitMode {
				return githubrepo.NewRepoClient(ctx, githubrepo.WithFileModeGit())
			}
			if opts.Logger != nil {
				return githubrepo.CreateGithubRepoClient(ctx, opts.Logger), nil
			}
			return githubrepo.NewRepoClient(ctx)
		},
		OwnsClient: func(c clients.RepoClient) bool {
			_, ok := c.(*githubrepo.Client)
			return ok
		},
		Packaging: GitHubPackaging,
	},
	{
		Name:  "Azure DevOps",
		Type:  clients.RepoTypeAzureDevOps,
		Tier:  TierExperimental,
		Hosts: []string{"`dev.azure.com`", "`*.visualstudio.com`"},
		Match: func(_, host string) Match {
			if host != "" && azuredevopsrepo.HasAzureDevOpsHost(host) {
				return BuiltIn
			}
			return NoMatch
		},
		Parse: azuredevopsrepo.MakeAzureDevOpsRepo,
		NewClient: func(ctx context.Context, repo clients.Repo, _ ClientOptions) (clients.RepoClient, error) {
			return azuredevopsrepo.CreateAzureDevOpsClient(ctx, repo)
		},
		OwnsClient: func(c clients.RepoClient) bool {
			_, ok := c.(*azuredevopsrepo.Client)
			return ok
		},
	},
	{
		Name:  "GitLab",
		Type:  clients.RepoTypeGitLab,
		Tier:  TierSupported,
		Hosts: []string{"`gitlab.com`", "`GL_HOST`", "hosts containing `gitlab.`"},
		Match: matchGitLab,
		Parse: gitlabrepo.MakeGitlabRepo,
		NewClient: func(ctx context.Context, repo clients.Repo, _ ClientOptions) (clients.RepoClient, error) {
			return gitlabrepo.CreateGitlabClient(ctx, repo.Host())
		},
		OwnsClient: func(c clients.RepoClient) bool {
			_, ok := c.(*gitlabrepo.Client)
			return ok
		},
		Packaging: GitLabPackaging,
	},
	{
		Name:  "Gitea",
		Type:  clients.RepoTypeGitea,
		Tier:  TierExperimental,
		Hosts: []string{"`codeberg.org`", "`GITEA_HOST`", "`FORGEJO_HOST`"},
		Match: matchGitea,
		Parse: gitearepo.MakeGiteaRepo,
		NewClient: func(ctx context.Context, repo clients.Repo, _ ClientOptions) (clients.RepoClient, error) {
			if r, ok := repo.(*gitearepo.Repo); ok {
				return gitearepo.CreateGiteaClient(ctx, r.Origin())
			}
			return gitearepo.CreateGiteaClient(ctx, repo.Host())
		},
		OwnsClient: func(c clients.RepoClient) bool {
			_, ok := c.(*gitearepo.Client)
			return ok
		},
	},
}

// Entries returns the registered forges in resolution order.
func Entries() []Entry {
	return append([]Entry(nil), registry...)
}

// ForType returns the forge registered for a repository type.
func ForType(t clients.RepoType) (Entry, error) {
	for i := range registry {
		if registry[i].Type == t {
			return registry[i], nil
		}
	}
	return Entry{}, fmt.Errorf("%w: %q", errUnknownType, t)
}

// ForClient returns the forge whose default client c is. A client from
// WithRepoClient or a local directory belongs to no forge.
func ForClient(c clients.RepoClient) (Entry, bool) {
	for i := range registry {
		if registry[i].OwnsClient(c) {
			return registry[i], true
		}
	}
	return Entry{}, false
}

// Resolve turns a repository argument into a repository on one forge.
//
// The URI's host is matched against every forge without a request. The
// strongest match wins: a configured host, then a forge's own host, then a
// heuristic. Two forges matching at the same strength is an error. A matched
// forge's parse error is returned as is. A host no forge matches is an error
// naming GH_HOST and GL_HOST; no forge is asked to identify it.
func Resolve(uri string) (clients.Repo, error) {
	_, experimental := os.LookupEnv(experimentalEnv)
	return resolve(registry, uri, experimental, os.Stderr)
}

// resolve writes the deprecated-forge warning to warn.
func resolve(entries []Entry, uri string, experimental bool, warn io.Writer) (clients.Repo, error) {
	host := hostOf(entries, uri)

	best := NoMatch
	var matched []Entry
	for i := range entries {
		m := entries[i].Match(uri, host)
		switch {
		case m == NoMatch || m < best:
		case m > best:
			best, matched = m, []Entry{entries[i]}
		default:
			matched = append(matched, entries[i])
		}
	}

	switch len(matched) {
	case 0:
		return nil, fmt.Errorf(
			"%w: %q; for a self-hosted instance, set GH_HOST (GitHub Enterprise) or GL_HOST (GitLab)",
			errNoForge, uri)
	case 1:
		e := matched[0]
		if e.Tier != TierSupported && !experimental {
			return nil, fmt.Errorf("%w: %s support is %s; set %s to use it",
				errExperimental, e.Name, e.Tier, experimentalEnv)
		}
		if e.Tier == TierDeprecated {
			fmt.Fprintf(warn,
				"warning: %s support is deprecated and will be removed in a later release; see docs/forges.md\n",
				e.Name)
		}
		repo, err := e.Parse(uri)
		if err != nil {
			return nil, fmt.Errorf("unable to parse %s repository URI: %w", e.Name, err)
		}
		return repo, nil
	default:
		names := make([]string, len(matched))
		for i := range matched {
			names[i] = matched[i].Name
		}
		return nil, fmt.Errorf("%w: %s claimed by %s", errHostConflict, host, strings.Join(names, " and "))
	}
}

// hostOf returns the host of a repository argument, read from its authority
// alone so that a malformed path still reaches the matched forge's parser. An
// owner/repo shorthand is a GitHub repository, on GH_HOST when it is set,
// unless its first part is a host some forge claims.
func hostOf(entries []Entry, uri string) string {
	rest := uri
	if _, after, ok := strings.Cut(uri, "://"); ok {
		rest = after
	} else if trimmed := strings.Trim(uri, "/"); strings.Count(trimmed, "/") == 1 {
		first, _, _ := strings.Cut(trimmed, "/")
		if !claimed(entries, uri, first) {
			if h := os.Getenv("GH_HOST"); h != "" {
				return h
			}
			return "github.com"
		}
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	u, err := url.Parse("https://" + rest)
	if err != nil {
		return ""
	}
	return u.Host
}

// claimed reports whether any forge matches host.
func claimed(entries []Entry, uri, host string) bool {
	for i := range entries {
		if entries[i].Match(uri, host) != NoMatch {
			return true
		}
	}
	return false
}

func matchGitHub(_, host string) Match {
	if host == "" {
		return NoMatch
	}
	if h, ok := os.LookupEnv("GH_HOST"); ok && h != "" && host == h {
		return Configured
	}
	if host == "github.com" {
		return BuiltIn
	}
	return NoMatch
}

func matchGitLab(_, host string) Match {
	switch {
	case host == "":
		return NoMatch
	case gitlabrepo.IsConfiguredHost(host):
		return Configured
	case host == "gitlab.com":
		return BuiltIn
	case strings.Contains(host, "gitlab."):
		return Heuristic
	}
	return NoMatch
}

// matchGitea matches Codeberg directly and a Gitea or Forgejo instance named
// by GITEA_HOST or FORGEJO_HOST. The host must be named explicitly; a token
// environment variable alone never claims a host.
func matchGitea(_, host string) Match {
	if host == "" {
		return NoMatch
	}
	if strings.EqualFold(host, gitearepo.CodebergHost) {
		return BuiltIn
	}
	for _, envKey := range []string{"GITEA_HOST", "FORGEJO_HOST"} {
		configured := normalizeHost(os.Getenv(envKey))
		if configured != "" && strings.EqualFold(host, configured) {
			return Configured
		}
	}
	return NoMatch
}

// normalizeHost strips a scheme and trailing slash from a configured host.
func normalizeHost(host string) string {
	host = strings.TrimSpace(host)
	if _, after, ok := strings.Cut(host, "://"); ok {
		host = after
	}
	return strings.TrimRight(host, "/")
}
