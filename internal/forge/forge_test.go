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

package forge

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/clients/azuredevopsrepo"
	"github.com/ossf/scorecard/v5/clients/gitearepo"
	"github.com/ossf/scorecard/v5/clients/githubrepo"
	"github.com/ossf/scorecard/v5/clients/gitlabrepo"
	"github.com/ossf/scorecard/v5/clients/localdir"
	"github.com/ossf/scorecard/v5/internal/forgetest"
)

var errFakeParse = errors.New("fake parse failure")

type fakeForge struct {
	parseErr   error
	name       string
	match      Match
	parsed     int
	exp        bool
	deprecated bool
}

func (f *fakeForge) entry() Entry {
	tier := TierSupported
	switch {
	case f.deprecated:
		tier = TierDeprecated
	case f.exp:
		tier = TierExperimental
	}
	return Entry{
		Name:  f.name,
		Tier:  tier,
		Match: func(string, string) Match { return f.match },
		Parse: func(string) (clients.Repo, error) {
			f.parsed++
			if f.parseErr != nil {
				return nil, f.parseErr
			}
			return &localdir.Repo{}, nil
		},
	}
}

func entries(fs ...*fakeForge) []Entry {
	ret := make([]Entry, len(fs))
	for i, f := range fs {
		ret[i] = f.entry()
	}
	return ret
}

// Matched host is parsed by that forge only.
func TestResolveMatchedHostParsedByThatForgeOnly(t *testing.T) {
	t.Parallel()
	a := &fakeForge{name: "A", match: BuiltIn}
	b := &fakeForge{name: "B"}
	if _, err := resolve(entries(a, b), "host/owner/repo", false, io.Discard); err != nil {
		t.Fatalf("resolve() error = %v", err)
	}
	if a.parsed != 1 || b.parsed != 0 {
		t.Errorf("parse calls A=%d B=%d, want 1 and 0", a.parsed, b.parsed)
	}
}

// Configured beats built-in beats heuristic.
func TestResolveStrongestMatchWins(t *testing.T) {
	t.Parallel()
	h := &fakeForge{name: "H", match: Heuristic}
	b := &fakeForge{name: "B", match: BuiltIn}
	c := &fakeForge{name: "C", match: Configured}
	if _, err := resolve(entries(h, b, c), "host/owner/repo", false, io.Discard); err != nil {
		t.Fatalf("resolve() error = %v", err)
	}
	if c.parsed != 1 || b.parsed != 0 || h.parsed != 0 {
		t.Errorf("parse calls H=%d B=%d C=%d, want only C", h.parsed, b.parsed, c.parsed)
	}
}

// Two matches at the same strength fail without parsing.
func TestResolveSameStrengthConflict(t *testing.T) {
	t.Parallel()
	a := &fakeForge{name: "A", match: Configured}
	b := &fakeForge{name: "B", match: Configured}
	_, err := resolve(entries(a, b), "host/owner/repo", false, io.Discard)
	if !errors.Is(err, errHostConflict) {
		t.Fatalf("resolve() error = %v, want %v", err, errHostConflict)
	}
	if !strings.Contains(err.Error(), "A and B") {
		t.Errorf("error %q does not name both forges", err)
	}
	if a.parsed+b.parsed != 0 {
		t.Errorf("parse called %d times, want 0", a.parsed+b.parsed)
	}
}

// Matched forge's parse error is final.
func TestResolveMatchedParseErrorIsFinal(t *testing.T) {
	t.Parallel()
	a := &fakeForge{name: "A", match: BuiltIn, parseErr: errFakeParse}
	b := &fakeForge{name: "B"}
	_, err := resolve(entries(a, b), "host/owner/repo", false, io.Discard)
	if !errors.Is(err, errFakeParse) {
		t.Fatalf("resolve() error = %v, want %v", err, errFakeParse)
	}
	if b.parsed != 0 {
		t.Errorf("forge B parsed %d times after A matched, want 0", b.parsed)
	}
}

// Experimental match without the variable fails.
func TestResolveExperimentalMatchWithoutVariable(t *testing.T) {
	t.Parallel()
	a := &fakeForge{name: "A", match: BuiltIn, exp: true}
	_, err := resolve(entries(a), "host/owner/repo", false, io.Discard)
	if !errors.Is(err, errExperimental) || !strings.Contains(err.Error(), experimentalEnv) {
		t.Fatalf("resolve() error = %v, want experimental error naming %s", err, experimentalEnv)
	}
	if a.parsed != 0 {
		t.Errorf("parse called %d times, want 0", a.parsed)
	}
}

// Unmatched host fails without asking any forge to parse it.
func TestResolveUnmatchedHostFails(t *testing.T) {
	t.Parallel()
	a := &fakeForge{name: "A"}
	b := &fakeForge{name: "B"}
	_, err := resolve(entries(a, b), "host/owner/repo", false, io.Discard)
	if !errors.Is(err, errNoForge) {
		t.Fatalf("resolve() error = %v, want %v", err, errNoForge)
	}
	for _, v := range []string{"GH_HOST", "GL_HOST"} {
		if !strings.Contains(err.Error(), v) {
			t.Errorf("error %q does not name %s", err, v)
		}
	}
	if a.parsed+b.parsed != 0 {
		t.Errorf("parse called %d times, want 0", a.parsed+b.parsed)
	}
}

// unsetExperimental removes SCORECARD_EXPERIMENTAL for the test.
func unsetExperimental(t *testing.T) {
	t.Helper()
	t.Setenv(experimentalEnv, "")
	if err := os.Unsetenv(experimentalEnv); err != nil {
		t.Fatal(err)
	}
}

func TestResolveRegistry(t *testing.T) {
	tests := []struct {
		env      map[string]string
		wantErr  error
		name     string
		uri      string
		wantType clients.RepoType
		errText  string
		exp      bool
	}{
		{
			name:     "github.com",
			uri:      "github.com/ossf/scorecard",
			wantType: clients.RepoTypeGitHub,
		},
		{
			name:     "owner/repo shorthand",
			uri:      "ossf/scorecard",
			wantType: clients.RepoTypeGitHub,
		},
		{
			name:     "GitHub Enterprise host is not probed as GitLab",
			env:      map[string]string{"GH_HOST": "ghe.invalid"},
			uri:      "ghe.invalid/owner/repo",
			wantType: clients.RepoTypeGitHub,
		},
		{
			name:     "gitlab.com",
			uri:      "gitlab.com/gitlab-org/gitlab",
			wantType: clients.RepoTypeGitLab,
		},
		{
			// A probe of a .invalid host would fail, so success means no probe.
			name:     "configured GitLab host is not probed",
			env:      map[string]string{"GL_HOST": "https://git.invalid"},
			uri:      "git.invalid/group/project",
			wantType: clients.RepoTypeGitLab,
		},
		{
			name:     "Azure DevOps org whose name contains gitlab",
			exp:      true,
			uri:      "https://teamgitlab.visualstudio.com/project/_git/repo",
			wantType: clients.RepoTypeAzureDevOps,
		},
		{
			name:    "Azure DevOps without the experimental variable",
			uri:     "dev.azure.com/org/project/_git/repo",
			wantErr: errExperimental,
			errText: "Azure DevOps",
		},
		{
			name:    "malformed URI on a known host",
			uri:     "https://gitlab.com/onlyowner",
			errText: "unable to parse GitLab repository URI",
		},
		{
			name:    "malformed URI on a known host without a scheme",
			uri:     "gitlab.com/onlyowner",
			errText: "unable to parse GitLab repository URI",
		},
		{
			name:    "malformed URI on a host matching a forge pattern",
			uri:     "gitlab.example.invalid/onlyowner",
			errText: "unable to parse GitLab repository URI",
		},
		{
			name:    "malformed path on a known host",
			uri:     "https://gitlab.com/group/project%ZZ",
			errText: "unable to parse GitLab repository URI",
		},
		{
			name:    "malformed path on an Azure DevOps host",
			exp:     true,
			uri:     "https://dev.azure.com/org/project/_git/repo%ZZ",
			errText: "unable to parse Azure DevOps repository URI",
		},
		{
			// A request to a .invalid host would fail differently.
			name:    "unknown host fails without a request",
			uri:     "code.example.invalid/group/project",
			wantErr: errNoForge,
			errText: "GL_HOST",
		},
		{
			name:    "host configured for two forges",
			env:     map[string]string{"GH_HOST": "git.invalid", "GL_HOST": "https://git.invalid"},
			uri:     "https://git.invalid/owner/repo",
			wantErr: errHostConflict,
			errText: "GitHub and GitLab",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GH_HOST", "")
			t.Setenv("GL_HOST", "")
			unsetExperimental(t)
			if err := os.Unsetenv("GH_HOST"); err != nil {
				t.Fatal(err)
			}
			if tt.exp {
				t.Setenv(experimentalEnv, "1")
			}
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			checkResolve(t, tt.uri, tt.wantType, tt.wantErr, tt.errText)
		})
	}
}

func checkResolve(t *testing.T, uri string, wantType clients.RepoType, wantErr error, errText string) {
	t.Helper()
	repo, err := Resolve(uri)
	if wantErr == nil && errText == "" {
		if err != nil {
			t.Fatalf("Resolve(%q) error = %v", uri, err)
		}
		if repo.Type() != wantType {
			t.Errorf("Resolve(%q) type = %q, want %q", uri, repo.Type(), wantType)
		}
		return
	}
	if err == nil {
		t.Fatalf("Resolve(%q) = %v, want error", uri, repo.URI())
	}
	if wantErr != nil && !errors.Is(err, wantErr) {
		t.Errorf("Resolve(%q) error = %v, want %v", uri, err, wantErr)
	}
	if !strings.Contains(err.Error(), errText) {
		t.Errorf("Resolve(%q) error = %q, want it to contain %q", uri, err, errText)
	}
}

func TestForType(t *testing.T) {
	t.Parallel()
	for _, typ := range []clients.RepoType{
		clients.RepoTypeGitHub, clients.RepoTypeGitLab, clients.RepoTypeAzureDevOps, clients.RepoTypeGitea,
	} {
		e, err := ForType(typ)
		if err != nil || e.Type != typ || e.NewClient == nil {
			t.Errorf("ForType(%q) = %+v, %v", typ, e, err)
		}
	}
}

//nolint:paralleltest // reads and sets environment variables
func TestResolveGitea(t *testing.T) {
	// Resolve reads the environment once per call, so this test is not parallel.
	t.Setenv("SCORECARD_EXPERIMENTAL", "1")
	t.Setenv("GITEA_HOST", "")
	t.Setenv("FORGEJO_HOST", "")
	t.Setenv("CODEBERG_AUTH_TOKEN", "")

	t.Run("codeberg is experimental", func(t *testing.T) {
		repo, err := Resolve("https://codeberg.org/owner/repo")
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		if _, ok := repo.(*gitearepo.Repo); !ok {
			t.Errorf("Resolve() = %T, want *gitearepo.Repo", repo)
		}
	})

	t.Run("codeberg needs the experimental variable", func(t *testing.T) {
		t.Setenv("SCORECARD_EXPERIMENTAL", "1")
		os.Unsetenv("SCORECARD_EXPERIMENTAL")
		_, err := Resolve("https://codeberg.org/owner/repo")
		if !errors.Is(err, errExperimental) {
			t.Errorf("Resolve() error = %v, want %v", err, errExperimental)
		}
	})

	t.Run("configured host", func(t *testing.T) {
		t.Setenv("SCORECARD_EXPERIMENTAL", "1")
		t.Setenv("GITEA_HOST", "https://gitea.example.com/")
		repo, err := Resolve("https://gitea.example.com/owner/repo")
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		if _, ok := repo.(*gitearepo.Repo); !ok {
			t.Errorf("Resolve() = %T, want *gitearepo.Repo", repo)
		}
	})

	t.Run("a token does not claim a host", func(t *testing.T) {
		t.Setenv("SCORECARD_EXPERIMENTAL", "1")
		t.Setenv("GITEA_HOST", "")
		t.Setenv("CODEBERG_AUTH_TOKEN", "token")
		_, err := Resolve("https://gitea.example.com/owner/repo")
		if !errors.Is(err, errNoForge) {
			t.Errorf("Resolve() error = %v, want %v", err, errNoForge)
		}
	})
}

func TestForClient(t *testing.T) {
	t.Parallel()
	tests := []struct {
		client    clients.RepoClient
		name      string
		wantForge string
		packaging Packaging
	}{
		{name: "GitHub", client: &githubrepo.Client{}, wantForge: "GitHub", packaging: GitHubPackaging},
		{name: "GitLab", client: &gitlabrepo.Client{}, wantForge: "GitLab", packaging: GitLabPackaging},
		{name: "Azure DevOps", client: &azuredevopsrepo.Client{}, wantForge: "Azure DevOps", packaging: NoPackaging},
		{name: "Gitea", client: &gitearepo.Client{}, wantForge: "Gitea", packaging: NoPackaging},
		{name: "local directory", client: &localdir.Client{}},
		{name: "nil", client: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, ok := ForClient(tt.client)
			if ok != (tt.wantForge != "") {
				t.Fatalf("ForClient() ok = %v, want %v", ok, tt.wantForge != "")
			}
			if e.Name != tt.wantForge {
				t.Errorf("ForClient().Name = %q, want %q", e.Name, tt.wantForge)
			}
			if e.Packaging != tt.packaging {
				t.Errorf("ForClient().Packaging = %v, want %v", e.Packaging, tt.packaging)
			}
		})
	}
}

// Every forge must claim its own default client type, or ForClient can't
// find it.
func TestEntriesOwnClients(t *testing.T) {
	t.Parallel()
	for _, e := range Entries() {
		if e.OwnsClient == nil {
			t.Errorf("%s has no OwnsClient", e.Name)
		}
	}
}

// Every forge's client runs the contract suite in internal/forgetest. Its
// RemoteForges list names the forges whose client packages call
// forgetest.Run, so a forge added here must be added there with a harness.
func TestEntriesRunContractSuite(t *testing.T) {
	t.Parallel()
	var names []string
	for _, e := range Entries() {
		names = append(names, e.Name)
	}
	slices.Sort(names)
	want := slices.Sorted(slices.Values(forgetest.RemoteForges))
	if !slices.Equal(names, want) {
		t.Errorf("registry forges %q, forgetest.RemoteForges %q; add a contract suite harness for each forge", names, want)
	}
}

func TestResolveTiers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		forge        *fakeForge
		wantErr      error
		name         string
		wantWarning  string
		experimental bool
	}{
		{name: "supported", forge: &fakeForge{name: "A", match: BuiltIn}},
		{
			name:    "experimental without the variable",
			forge:   &fakeForge{name: "A", match: BuiltIn, exp: true},
			wantErr: errExperimental,
		},
		{
			name:         "experimental with the variable",
			forge:        &fakeForge{name: "A", match: BuiltIn, exp: true},
			experimental: true,
		},
		{
			name:    "deprecated without the variable",
			forge:   &fakeForge{name: "A", match: BuiltIn, deprecated: true},
			wantErr: errExperimental,
		},
		{
			name:         "deprecated with the variable",
			forge:        &fakeForge{name: "A", match: BuiltIn, deprecated: true},
			experimental: true,
			wantWarning:  "A support is deprecated and will be removed in a later release",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var warn strings.Builder
			_, err := resolve(entries(tt.forge), "host/owner/repo", tt.experimental, &warn)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("resolve() error = %v, want %v", err, tt.wantErr)
			}
			if err != nil && (!strings.Contains(err.Error(), "A support is") ||
				!strings.Contains(err.Error(), experimentalEnv)) {
				t.Errorf("resolve() error = %q, want it to name the forge, its tier, and %s", err, experimentalEnv)
			}
			if tt.wantWarning == "" && warn.Len() != 0 {
				t.Errorf("warning = %q, want none", warn.String())
			}
			if tt.wantWarning != "" && !strings.Contains(warn.String(), tt.wantWarning) {
				t.Errorf("warning = %q, want it to contain %q", warn.String(), tt.wantWarning)
			}
		})
	}
}

func TestRegistryTiers(t *testing.T) {
	t.Parallel()
	want := map[clients.RepoType]Tier{
		clients.RepoTypeGitHub:      TierSupported,
		clients.RepoTypeGitLab:      TierSupported,
		clients.RepoTypeAzureDevOps: TierExperimental,
		clients.RepoTypeGitea:       TierExperimental,
	}
	for _, e := range Entries() {
		if got, ok := want[e.Type]; !ok || e.Tier != got {
			t.Errorf("%s tier = %s, want %s", e.Name, e.Tier, got)
		}
		if len(e.Hosts) == 0 {
			t.Errorf("%s lists no hosts for docs/forges.md", e.Name)
		}
	}
	if (Entry{}).Tier != TierExperimental {
		t.Error("an entry that names no tier must be experimental")
	}
}

func TestStaleForges(t *testing.T) {
	t.Parallel()
	reg := entries(&fakeForge{name: "A"}, &fakeForge{name: "B", exp: true})
	doc := func(rows ...string) string {
		return "intro\n\n" + TableBegin + "\n\n" +
			"| Forge | Tier | Hosts matched without a request |\n| --- | --- | --- |\n" +
			strings.Join(rows, "\n") + "\n\n" + TableEnd + "\n"
	}
	rowA, rowB := row(&reg[0]), row(&reg[1])
	tests := []struct {
		wantErr error
		name    string
		doc     string
		want    []string
	}{
		{name: "current", doc: doc(rowA, rowB)},
		{name: "reordered", doc: doc(rowB, rowA)},
		{name: "tier changed", doc: doc(rowA, "| B | supported |  |"), want: []string{"B"}},
		{name: "row missing", doc: doc(rowB), want: []string{"A"}},
		{name: "stale row then current duplicate", doc: doc(rowA, "| B | supported |  |", rowB), want: []string{"B"}},
		{name: "current row duplicated", doc: doc(rowA, rowB, rowA), want: []string{"A"}},
		{name: "unknown forge", doc: doc(rowA, rowB, "| C | supported |  |"), want: []string{"C"}},
		{name: "no markers", doc: "intro\n", wantErr: errTableMarkers},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := staleForges(tt.doc, reg)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("staleForges() error = %v, want %v", err, tt.wantErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("staleForges() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReplaceTable(t *testing.T) {
	t.Parallel()
	tbl := table(entries(&fakeForge{name: "A"}))
	good := "intro\n\n" + TableBegin + "\n\n" + tbl + "\n" + TableEnd + "\n\nrest\n"
	tests := []struct {
		wantErr error
		name    string
		doc     string
		want    string
	}{
		{name: "current", doc: good, want: good},
		{
			name: "stale",
			doc:  "intro\n\n" + TableBegin + "\n\n| old |\n\n" + TableEnd + "\n\nrest\n",
			want: good,
		},
		{name: "no markers", doc: "intro\n", wantErr: errTableMarkers},
		{name: "markers reversed", doc: TableEnd + "\n" + TableBegin + "\n", wantErr: errTableMarkers},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := replaceTable(tt.doc, tbl)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("replaceTable() error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("replaceTable() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTableLists(t *testing.T) {
	t.Parallel()
	got := Table()
	for _, want := range []string{
		"| GitHub | supported | `github.com`, `GH_HOST` |",
		"| Azure DevOps | experimental | `dev.azure.com`, `*.visualstudio.com` |",
		"| GitLab | supported | `gitlab.com`, `GL_HOST`, hosts containing `gitlab.` |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Table() = %q, want a row %q", got, want)
		}
	}
}
