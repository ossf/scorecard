// Copyright 2025 OpenSSF Scorecard Authors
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

package org

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestParseOrgName(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{"http://github.com/owner", "owner"},
		{"https://github.com/owner", "owner"},
		{"github.com/owner", "owner"},
		{"owner", "owner"},
		{"", ""},
	}
	for _, c := range cases {
		if got := parseOrgName(c.in); got != c.want {
			t.Fatalf("parseOrgName(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}

// Test ListOrgRepos handles pagination and filters archived repos.
func TestListOrgRepos_PaginationAndArchived(t *testing.T) {
	t.Parallel()
	// Single page: one archived repo and two active repos; expect active ones returned.
	body := `[
        {"html_url": "https://github.com/owner/repo1", "archived": true},
        {"html_url": "https://github.com/owner/repo2", "archived": false},
        {"html_url": "https://github.com/owner/repo3", "archived": false}
    ]`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("failed to write response: %v", err)
		}
	}))
	defer srv.Close()

	// Override TransportFactory to redirect requests to our test server.
	rt := roundTripperToServer(srv.URL)

	repos, err := ListOrgRepos(context.Background(), "owner", rt)
	if err != nil {
		t.Fatalf("ListOrgRepos returned error: %v", err)
	}
	// Expect repo2 and repo3 (repo1 archived)
	if len(repos) != 2 {
		t.Fatalf("expected 2 repos, got %d: %v", len(repos), repos)
	}
	if !strings.Contains(repos[0], "repo2") || !strings.Contains(repos[1], "repo3") {
		t.Fatalf("unexpected repos: %v", repos)
	}
}

// ListOrgRepos sends its requests to the same host as the repository client:
// GH_HOST when set, otherwise github.com.
func TestListOrgRepos_Host(t *testing.T) {
	tests := []struct {
		name     string
		ghHost   string
		wantHost string
		wantPath string
	}{
		{name: "GH_HOST unset", wantHost: "api.github.com", wantPath: "/orgs/acme/repos"},
		{name: "GH_HOST is github.com", ghHost: "github.com", wantHost: "api.github.com", wantPath: "/orgs/acme/repos"},
		{name: "GH_HOST is an enterprise host", ghHost: "ghe.example.com", wantHost: "ghe.example.com", wantPath: "/api/v3/orgs/acme/repos"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GH_HOST", tt.ghHost)
			if tt.ghHost == "" {
				os.Unsetenv("GH_HOST")
			}

			var gotHost, gotPath string
			rt := httpTransportFunc(func(req *http.Request) (*http.Response, error) {
				gotHost, gotPath = req.URL.Host, req.URL.Path
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`[]`)),
					Request:    req,
				}, nil
			})

			if _, err := ListOrgRepos(t.Context(), "acme", rt); err != nil {
				t.Fatalf("ListOrgRepos returned error: %v", err)
			}
			if gotHost != tt.wantHost || gotPath != tt.wantPath {
				t.Errorf("request sent to %s%s, want %s%s", gotHost, gotPath, tt.wantHost, tt.wantPath)
			}
		})
	}
}

func TestListOrgRepos_InvalidGHHost(t *testing.T) {
	t.Setenv("GH_HOST", "ghe example.com")

	rt := httpTransportFunc(func(req *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request to %s", req.URL)
		return nil, http.ErrNotSupported
	})

	_, err := ListOrgRepos(t.Context(), "acme", rt)
	if err == nil || !strings.Contains(err.Error(), "GH_HOST") {
		t.Fatalf("ListOrgRepos: got %v, want an error naming GH_HOST", err)
	}
}

// roundTripperToServer returns an http.RoundTripper that rewrites requests
// to the given serverURL, keeping the path and query intact.
func roundTripperToServer(serverURL string) http.RoundTripper {
	return http.RoundTripper(httpTransportFunc(func(req *http.Request) (*http.Response, error) {
		// rewrite target
		req.URL.Scheme = "http"
		req.URL.Host = strings.TrimPrefix(serverURL, "http://")
		return http.DefaultTransport.RoundTrip(req)
	}))
}

// httpTransportFunc converts a function into an http.RoundTripper.
type httpTransportFunc func(*http.Request) (*http.Response, error)

func (f httpTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
