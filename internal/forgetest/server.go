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
	"strconv"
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

// Fault is a way an archive download breaks after a 200 response.
type Fault int

const (
	// NoFault serves the whole archive.
	NoFault Fault = iota
	// NotAnArchive serves a body that is not an archive, as a proxy's
	// error page would be.
	NotAnArchive
	// Truncated serves the first half of the archive as a complete
	// response.
	Truncated
	// Dropped declares the whole archive's length, sends its first half,
	// and closes the connection.
	Dropped
)

// Server is a fake forge. It answers the requests the GitHub, GitLab, and
// Azure DevOps clients send to initialize a repository and download its
// archive, for one repository whose default branch can move.
type Server struct {
	*httptest.Server
	// target serves redirected archive requests from another origin.
	target  *httptest.Server
	commits map[string][]Entry
	head    string
	// order is every pushed commit's SHA, oldest first.
	order         []string
	atOrigin      []string
	atTarget      []string
	archiveStatus int
	archiveFault  Fault
	mu            sync.Mutex
	redirect      bool
}

// NewServer starts a fake forge whose default branch points to a commit
// holding entries. It is closed when the test ends.
func NewServer(tb testing.TB, entries []Entry) *Server {
	tb.Helper()
	s := NewEmptyServer(tb)
	s.Push(entries)
	return s
}

// NewEmptyServer starts a fake forge whose repository has no commits, as
// each forge reports one: GitHub names a default branch but answers commit
// lookups with 409, GitLab and Azure DevOps name no default branch, and
// every archive request gets 404. It is closed when the test ends.
func NewEmptyServer(tb testing.TB) *Server {
	tb.Helper()
	s := &Server{commits: map[string][]Entry{}}
	s.Server = httptest.NewServer(s.handler(false))
	tb.Cleanup(s.Close)
	// httptest servers differ by port, so the target is another origin.
	s.target = httptest.NewServer(s.handler(true))
	tb.Cleanup(s.target.Close)
	return s
}

// Push adds a commit holding entries, moves the default branch to it, and
// returns its SHA.
func (s *Server) Push(entries []Entry) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	sha := fmt.Sprintf("%040x", len(s.commits)+1)
	s.commits[sha] = entries
	s.order = append(s.order, sha)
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

// FailArchives makes archive requests return status instead of the
// archive.
func (s *Server) FailArchives(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.archiveStatus = status
}

// BreakArchives makes archive downloads break with f after a 200 response.
func (s *Server) BreakArchives(f Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.archiveFault = f
}

// empty reports whether the repository has no commits.
func (s *Server) empty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.head == ""
}

// defaultBranch returns the default branch's name, or "" when the
// repository has no commits.
func (s *Server) defaultBranch() string {
	if s.empty() {
		return ""
	}
	return Branch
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

// history returns the commits reachable from ref, newest first, as the
// default branch's history is linear.
func (s *Server) history(ref string) ([]string, bool) {
	_, sha, ok := s.snapshot(ref)
	if !ok {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var shas []string
	for i := len(s.order) - 1; i >= 0; i-- {
		if s.order[i] == sha || len(shas) > 0 {
			shas = append(shas, s.order[i])
		}
	}
	return shas, true
}

// commitDate is the date every fake commit was made.
const commitDate = "2026-01-02T03:04:05Z"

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
		if s.empty() {
			http.Error(w, `{"message": "Git Repository is empty."}`, http.StatusConflict)
			return
		}
		_, sha, ok := s.snapshot(r.PathValue("ref"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, sha)
	})
	// GitHub GraphQL API, with the client's endpoint set to the server.
	// It answers the commit history query at the commit expression.
	mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Variables struct {
				CommitExpression string `json:"commitExpression"`
			} `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// An expression that names no commit resolves to a null object.
		var object any
		if shas, ok := s.history(strings.TrimPrefix(q.Variables.CommitExpression, "heads/")); ok {
			nodes := make([]map[string]any, len(shas))
			for i, sha := range shas {
				nodes[i] = map[string]any{"oid": sha, "committedDate": commitDate, "message": "commit " + sha}
			}
			object = map[string]any{"history": map[string]any{"nodes": nodes}}
		}
		writeJSON(w, map[string]any{"data": map[string]any{"repository": map[string]any{"object": object}}})
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/tarball/{ref...}", func(w http.ResponseWriter, r *http.Request) {
		s.serveArchive(w, r, isTarget, r.PathValue("ref"), func(sha string, entries []Entry) ([]byte, error) {
			return tarGz(Owner+"-"+Repo+"-"+sha[:7], entries)
		})
	})

	// GitLab REST API, with client-go's base URL set to the server.
	mux.HandleFunc("GET /api/v4/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		project := map[string]any{
			"id":                      gitLabProjectID,
			"path_with_namespace":     Owner + "/" + Repo,
			"repository_access_level": "enabled",
			"owner":                   map[string]any{"username": Owner},
		}
		if b := s.defaultBranch(); b != "" {
			project["default_branch"] = b
		}
		writeJSON(w, project)
	})
	mux.HandleFunc("GET /api/v4/projects/{id}/repository/branches/{branch}", func(w http.ResponseWriter, r *http.Request) {
		_, sha, ok := s.snapshot(r.PathValue("branch"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, map[string]any{nameKey: Branch, "commit": map[string]any{"id": sha}})
	})
	mux.HandleFunc("GET /api/v4/projects/{id}/repository/commits", func(w http.ResponseWriter, r *http.Request) {
		shas, ok := s.history(r.URL.Query().Get("ref_name"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		commits := make([]map[string]any, len(shas))
		for i, sha := range shas {
			commits[i] = map[string]any{"id": sha, "committed_date": commitDate, "message": "commit " + sha}
		}
		writeJSON(w, commits)
	})
	// GitLab GraphQL API: the merge requests ListCommits pairs with commits.
	mux.HandleFunc("POST /api/graphql", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"data": map[string]any{
			"project": map[string]any{"mergeRequests": map[string]any{"nodes": []any{}}},
		}})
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

	// Gitea/Forgejo REST API, with the client's base URL set to the server.
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"id":             1,
			"name":           r.PathValue("repo"),
			"default_branch": Branch,
			"archived":       false,
			"created_at":     commitDate,
		})
	})
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/branches/{branch}", func(w http.ResponseWriter, r *http.Request) {
		_, sha, ok := s.snapshot(r.PathValue("branch"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, map[string]any{
			"name":      r.PathValue("branch"),
			"protected": false,
			"commit":    map[string]any{"id": sha},
		})
	})
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/archive/{ref...}", func(w http.ResponseWriter, r *http.Request) {
		ref := strings.TrimSuffix(r.PathValue("ref"), ".tar.gz")
		s.serveArchive(w, r, isTarget, ref, func(sha string, entries []Entry) ([]byte, error) {
			return tarGz(Repo+"-"+sha[:7], entries)
		})
	})
	mux.HandleFunc("GET /api/v1/repos/{owner}/{repo}/commits", func(w http.ResponseWriter, r *http.Request) {
		shas, ok := s.history(r.URL.Query().Get("sha"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		commits := make([]any, 0, len(shas))
		for _, sha := range shas {
			commits = append(commits, map[string]any{
				"sha": sha,
				"commit": map[string]any{
					"message":   "commit " + sha,
					"committer": map[string]any{"date": commitDate, "name": "test"},
				},
				"author": map[string]any{"login": "testuser", "id": 1},
			})
		}
		writeJSON(w, commits)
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
		repo := map[string]any{
			"id":         azureRepoID,
			nameKey:      Repo,
			"isDisabled": false,
			"project":    map[string]any{"id": azureProjectID, nameKey: Project},
		}
		if b := s.defaultBranch(); b != "" {
			repo["defaultBranch"] = "refs/heads/" + b
		}
		writeJSON(w, repo)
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
	// GetCommits and GetPullRequestQuery send no project either.
	commits := org + "/_apis/git/repositories/{repo}/commits"
	mux.HandleFunc("GET "+commits, func(w http.ResponseWriter, r *http.Request) {
		shas, ok := s.history(r.URL.Query().Get("searchCriteria.itemVersion.version"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		value := make([]map[string]any, len(shas))
		for i, sha := range shas {
			value[i] = map[string]any{
				"commitId":  sha,
				"comment":   "commit " + sha,
				"committer": map[string]any{"date": commitDate, "email": "committer@example.com"},
			}
		}
		writeJSON(w, map[string]any{"count": len(value), "value": value})
	})
	pullRequestQuery := org + "/_apis/git/repositories/{repo}/pullrequestquery"
	mux.HandleFunc("POST "+pullRequestQuery, func(w http.ResponseWriter, r *http.Request) {
		// One query, matching no pull request.
		writeJSON(w, map[string]any{"results": []map[string]any{{}}})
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
	status, fault := s.archiveStatus, s.archiveFault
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
	if status != 0 {
		http.Error(w, http.StatusText(status), status)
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
	writeArchive(w, body, fault)
}

// writeArchive writes body, broken as f says.
func writeArchive(w http.ResponseWriter, body []byte, f Fault) {
	switch f {
	case NotAnArchive:
		body = []byte("<html><body>Service temporarily unavailable</body></html>")
	case Truncated:
		body = body[:len(body)/2]
	case Dropped:
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		if _, err := w.Write(body[:len(body)/2]); err != nil {
			return
		}
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		// The server closes the connection without logging.
		panic(http.ErrAbortHandler)
	case NoFault:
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
	azureLocation("c2570c3b-5b3f-41b8-98bf-5407bfde8d58", "git", "commits",
		"{project}/_apis/{area}/repositories/{repositoryId}/{resource}/{commitId}"),
	azureLocation("b3a6eebe-9cf0-49ea-b6cb-1a4c5f5007b0", "git", "pullRequestQuery",
		"{project}/_apis/{area}/repositories/{repositoryId}/pullrequestquery"),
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
