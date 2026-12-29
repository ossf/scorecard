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

// Package forgetest is a fake forge server and the contract suite every
// remote repository client runs against it.
package forgetest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// The one repository the fake server hosts, as each forge names it.
const (
	// Owner is the GitHub and GitLab namespace.
	Owner = "owner"
	// Repo is the repository name on every forge.
	Repo = "repo"
	// Organization is the Azure DevOps organization.
	Organization = "org"
	// Project is the Azure DevOps project.
	Project = "project"
	// Branch is the default branch.
	Branch = "main"

	gitLabProjectID = 42
	azureRepoID     = "6f1d2c3b-4a5e-4f60-8a71-92b3c4d5e6f7"
	azureProjectID  = "0a1b2c3d-4e5f-4061-8273-94a5b6c7d8e9"
)

// nameKey is the JSON key of an object's name in every forge's API.
const nameKey = "name"

// credentialHeaders are the request headers the clients send credentials in.
var credentialHeaders = []string{"Authorization", "Private-Token", "Job-Token"}

// Server is a fake forge. It answers the requests the GitHub, GitLab, and
// Azure DevOps clients send to initialize a repository and download its
// archive, for one repository whose default branch can move.
type Server struct {
	*httptest.Server
	// target serves redirected archive requests from another origin.
	target   *httptest.Server
	commits  map[string][]Entry
	head     string
	atOrigin []string
	atTarget []string
	mu       sync.Mutex
	redirect bool
}

// NewServer starts a fake forge whose default branch points to a commit
// holding entries. It is closed when the test ends.
func NewServer(tb testing.TB, entries []Entry) *Server {
	tb.Helper()
	s := &Server{commits: map[string][]Entry{}}
	s.Server = httptest.NewServer(s.handler(false))
	tb.Cleanup(s.Close)
	// httptest servers differ by port, so the target is another origin.
	s.target = httptest.NewServer(s.handler(true))
	tb.Cleanup(s.target.Close)
	s.Push(entries)
	return s
}

// Push adds a commit holding entries, moves the default branch to it, and
// returns its SHA.
func (s *Server) Push(entries []Entry) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	sha := fmt.Sprintf("%040x", len(s.commits)+1)
	s.commits[sha] = entries
	s.head = sha
	return sha
}

// Head returns the commit the default branch points to.
func (s *Server) Head() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.head
}

// Host returns the server's host and port.
func (s *Server) Host() string {
	return strings.TrimPrefix(s.URL, "http://")
}

// RedirectArchives makes archive requests redirect to another origin that
// serves the same archive.
func (s *Server) RedirectArchives() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.redirect = true
}

// ArchiveCredentials returns, for each archive request the server and the
// redirect target received, the credential headers it carried, joined into
// one string. An empty string is a request without a credential.
func (s *Server) ArchiveCredentials() (origin, target []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.atOrigin...), append([]string(nil), s.atTarget...)
}

// snapshot returns the entries at ref: a commit SHA, or the default branch
// by name, as HEAD, or as an empty ref.
func (s *Server) snapshot(ref string) ([]Entry, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch ref {
	case "", "HEAD", Branch:
		ref = s.head
	}
	entries, ok := s.commits[ref]
	return entries, ref, ok
}

func (s *Server) handler(isTarget bool) http.Handler {
	mux := http.NewServeMux()

	// GitHub REST API, with go-github's BaseURL set to the server.
	mux.HandleFunc("GET /repos/{owner}/{repo}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			nameKey:          Repo,
			"owner":          map[string]any{"login": Owner},
			"default_branch": Branch,
			"archive_url":    s.URL + "/repos/" + Owner + "/" + Repo + "/{archive_format}{/ref}",
			"clone_url":      s.URL + "/" + Owner + "/" + Repo + ".git",
		})
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/commits/{ref}", func(w http.ResponseWriter, r *http.Request) {
		_, sha, ok := s.snapshot(r.PathValue("ref"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, sha)
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/tarball/{ref...}", func(w http.ResponseWriter, r *http.Request) {
		s.serveArchive(w, r, isTarget, r.PathValue("ref"), func(sha string, entries []Entry) ([]byte, error) {
			return tarGz(Owner+"-"+Repo+"-"+sha[:7], entries)
		})
	})

	// GitLab REST API, with client-go's base URL set to the server.
	mux.HandleFunc("GET /api/v4/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"id":                      gitLabProjectID,
			"path_with_namespace":     Owner + "/" + Repo,
			"default_branch":          Branch,
			"repository_access_level": "enabled",
			"owner":                   map[string]any{"username": Owner},
		})
	})
	mux.HandleFunc("GET /api/v4/projects/{id}/repository/branches/{branch}", func(w http.ResponseWriter, r *http.Request) {
		_, sha, ok := s.snapshot(r.PathValue("branch"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, map[string]any{nameKey: Branch, "commit": map[string]any{"id": sha}})
	})
	mux.HandleFunc("GET /api/v4/projects/{id}/repository/archive.tar.gz", func(w http.ResponseWriter, r *http.Request) {
		s.serveArchive(w, r, isTarget, r.URL.Query().Get("sha"), func(sha string, entries []Entry) ([]byte, error) {
			return tarGz(Repo+"-"+sha+"-"+sha, entries)
		})
	})
	mux.HandleFunc("GET /api/v4/projects/{id}/ci/lint", func(w http.ResponseWriter, r *http.Request) {
		// As on GitLab, the configuration is read at content_ref, else at
		// the default branch's head.
		entries, _, ok := s.snapshot(r.URL.Query().Get("content_ref"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		var merged string
		for _, e := range entries {
			if e.Name == gitlabCI {
				merged = e.Body
			}
		}
		writeJSON(w, map[string]any{"valid": true, "merged_yaml": merged, "errors": []string{}, "warnings": []string{}})
	})

	// Azure DevOps REST API, with the SDK connection set to the server's
	// organization URL. The SDK discovers routes from the OPTIONS listing.
	org := "/" + Organization
	mux.HandleFunc("OPTIONS "+org+"/_apis", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"count": len(azureLocations), "value": azureLocations})
	})
	mux.HandleFunc("GET "+org+"/_apis/ResourceAreas", func(w http.ResponseWriter, r *http.Request) {
		// An empty list is what an on-premises server returns; the SDK then
		// sends every area's requests to the organization URL.
		writeJSON(w, map[string]any{"count": 0, "value": []any{}})
	})
	repository := org + "/{project}/_apis/git/repositories/{repo}"
	mux.HandleFunc("GET "+repository, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"id":            azureRepoID,
			nameKey:         Repo,
			"defaultBranch": "refs/heads/" + Branch,
			"isDisabled":    false,
			"project":       map[string]any{"id": azureProjectID, nameKey: Project},
		})
	})
	// GetBranch sends no project, so its route has none.
	branchStats := org + "/_apis/git/repositories/{repo}/stats/branches"
	mux.HandleFunc("GET "+branchStats, func(w http.ResponseWriter, r *http.Request) {
		_, sha, ok := s.snapshot(r.URL.Query().Get(nameKey))
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, map[string]any{nameKey: Branch, "commit": map[string]any{"commitId": sha}})
	})
	mux.HandleFunc("GET "+repository+"/items", func(w http.ResponseWriter, r *http.Request) {
		ref := r.URL.Query().Get("versionDescriptor.version")
		s.serveArchive(w, r, isTarget, ref, func(_ string, entries []Entry) ([]byte, error) {
			return zipArchive(entries)
		})
	})

	return mux
}

// serveArchive serves the archive of ref, after recording the request's
// credentials. On the origin, when redirects are on, it redirects to the
// same path and query on the target instead.
func (s *Server) serveArchive(w http.ResponseWriter, r *http.Request, isTarget bool, ref string,
	build func(sha string, entries []Entry) ([]byte, error),
) {
	var creds []string
	for _, h := range credentialHeaders {
		if v := r.Header.Get(h); v != "" {
			creds = append(creds, h+": "+v)
		}
	}
	s.mu.Lock()
	redirect := s.redirect && !isTarget
	if isTarget {
		s.atTarget = append(s.atTarget, strings.Join(creds, ", "))
	} else {
		s.atOrigin = append(s.atOrigin, strings.Join(creds, ", "))
	}
	s.mu.Unlock()

	if redirect {
		u := url.URL{Path: r.URL.Path, RawQuery: r.URL.RawQuery}
		http.Redirect(w, r, s.target.URL+u.String(), http.StatusFound)
		return
	}
	entries, sha, ok := s.snapshot(ref)
	if !ok {
		http.NotFound(w, r)
		return
	}
	body, err := build(sha, entries)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if _, err := w.Write(body); err != nil {
		return
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// azureLocations are the API resource locations of the Azure DevOps
// requests the client sends while initializing a repository.
var azureLocations = []map[string]any{
	azureLocation("e81700f7-3be2-46de-8624-2eb35882fcaa", "Location", "ResourceAreas", "_apis/{resource}/{areaId}"),
	azureLocation("225f7195-f9c7-4d14-ab28-a83f7ff77e1f", "git", "repositories",
		"{project}/_apis/{area}/repositories/{repositoryId}"),
	azureLocation("d5b216de-d8d5-4d32-ae76-51df755b16d3", "git", "stats",
		"{project}/_apis/{area}/repositories/{repositoryId}/stats/branches"),
}

func azureLocation(id, area, resource, route string) map[string]any {
	return map[string]any{
		"id":              id,
		"area":            area,
		"resourceName":    resource,
		"routeTemplate":   route,
		"minVersion":      "1.0",
		"maxVersion":      "7.1",
		"releasedVersion": "7.0",
		"resourceVersion": 1,
	}
}
