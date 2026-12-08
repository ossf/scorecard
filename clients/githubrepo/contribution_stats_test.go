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

package githubrepo

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ossf/scorecard/v5/clients"
)

type aggregateResponseBody struct {
	io.Reader
	closed *atomic.Int64
}

func (b *aggregateResponseBody) Close() error { b.closed.Add(1); return nil }

type aggregateTransport struct {
	t            *testing.T
	calls        map[string]int
	contributors string
	failPath     string
	mu           sync.Mutex
	closed       atomic.Int64
	total        int
	truncated    bool
	empty        bool
}

func (rt *aggregateTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.calls[req.URL.Path]++
	if req.URL.Host != "api.github.com" {
		rt.t.Errorf("unexpected host %s", req.URL.Host)
	}
	status, body := http.StatusOK, ""
	headers := make(http.Header)
	switch req.URL.Path {
	case "/repos/owner/repo":
		body = `{"name":"repo","owner":{"login":"owner"},"default_branch":"main"}`
	case "/graphql":
		var request struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
			return nil, err
		}
		for _, required := range []string{"defaultBranchRef", "oid", "history{totalCount}"} {
			if !strings.Contains(request.Query, required) {
				rt.t.Errorf("query missing %s: %s", required, request.Query)
			}
		}
		for _, forbidden := range []string{"nodes", "author", "issues", "object("} {
			if strings.Contains(request.Query, forbidden) {
				rt.t.Errorf("unexpected %s in query %s", forbidden, request.Query)
			}
		}
		body = fmt.Sprintf(`{"data":{"repository":{"defaultBranchRef":{"target":{"oid":"revision","history":{"totalCount":%d}}}}}}`, rt.total)
		if rt.empty {
			body = `{"data":{"repository":{"defaultBranchRef":null}}}`
		}
	case "/repos/owner/repo/contents/scorecard.yml":
		if req.URL.Query().Get("ref") != "revision" {
			rt.t.Errorf("annotation revision: %s", req.URL.RawQuery)
		}
		body = `{"type":"file","encoding":"base64","content":"YW5ub3RhdGlvbnM6IFtdCg=="}`
	case "/repos/owner/repo/contributors":
		if req.URL.Query().Get("per_page") != "5" || req.URL.Query().Get("anon") != "1" || req.URL.Query().Get("page") != "" {
			rt.t.Errorf("unexpected contributor query: %s", req.URL.RawQuery)
		}
		body = rt.contributors
		if rt.truncated {
			headers.Set("Link", `<https://api.github.com/repos/owner/repo/contributors?page=2>; rel="next"`)
		}
	default:
		rt.t.Errorf("unexpected request: %s", req.URL)
		status = http.StatusNotFound
	}
	if req.URL.Path == rt.failPath {
		status = http.StatusInternalServerError
		body = `{"message":"failed"}`
	}
	return &http.Response{StatusCode: status, Header: headers, Body: &aggregateResponseBody{Reader: strings.NewReader(body), closed: &rt.closed}, Request: req}, nil
}

func TestContributionStatsRequests(t *testing.T) {
	t.Parallel()
	rt := &aggregateTransport{
		t: t, calls: make(map[string]int), total: 100, truncated: true,
		contributors: `[{"id":42,"login":"Person","contributions":30},{"login":"Fallback","contributions":20},{"email":"a@example.org","name":"Anon","contributions":10},{"login":"d","contributions":5},{"login":"e","contributions":4}]`,
	}
	client := CreateGithubRepoClientWithTransport(t.Context(), rt)
	repo, err := MakeGithubRepo("owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	if err = client.InitRepo(repo, clients.HeadSHA, 30); err != nil {
		t.Fatal(err)
	}
	provider, ok := client.(clients.ContributionStatsClient)
	if !ok {
		t.Fatal("missing capability")
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			data, err := provider.GetContributionStats()
			if err != nil {
				t.Error(err)
				return
			}
			if data.TotalCommits != 100 || data.Revision != "revision" || !data.Truncated || len(data.Contributors) != 5 {
				t.Errorf("data: %+v", data)
				return
			}
			if data.Contributors[0].Identity != "id:42" || data.Contributors[0].Name != "person" || data.Contributors[1].Identity != "fallback" || data.Contributors[2].Identity != "" {
				t.Errorf("identities: %+v", data.Contributors)
			}
		})
	}
	wg.Wait()
	for _, path := range []string{"/graphql", "/repos/owner/repo/contributors"} {
		if rt.calls[path] != 1 {
			t.Errorf("%s fetched %d times", path, rt.calls[path])
		}
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.InitRepo(repo, clients.HeadSHA, 30); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.GetContributionStats(); err != nil {
		t.Fatal(err)
	}
	if rt.calls["/graphql"] != 2 {
		t.Fatal("cache reused across scans")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if rt.closed.Load() != 6 {
		t.Fatalf("closed %d responses, want 6", rt.closed.Load())
	}
}

func TestContributionStatsErrors(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ path, context string }{
		{"/graphql", "default-branch contribution total"},
		{"/repos/owner/repo/contributors", "ranked contribution counts"},
	} {
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()
			rt := &aggregateTransport{t: t, calls: make(map[string]int), total: 100, contributors: "[]", failPath: tt.path}
			client := CreateGithubRepoClientWithTransport(t.Context(), rt)
			repo, err := MakeGithubRepo("owner/repo")
			if err != nil {
				t.Fatal(err)
			}
			if err := client.InitRepo(repo, clients.HeadSHA, 30); err != nil {
				t.Fatal(err)
			}
			provider, ok := client.(clients.ContributionStatsClient)
			if !ok {
				t.Fatal("missing contribution capability")
			}
			for range 2 {
				if _, err := provider.GetContributionStats(); err == nil || !strings.Contains(err.Error(), tt.context) {
					t.Fatalf("error: %v", err)
				}
			}
			if rt.calls[tt.path] != 1 {
				t.Fatal("error not cached")
			}
			if err := client.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestContributionStatsEmptyAndRevision(t *testing.T) {
	t.Parallel()
	rt := &aggregateTransport{t: t, calls: make(map[string]int), empty: true}
	client := CreateGithubRepoClientWithTransport(t.Context(), rt)
	repo, err := MakeGithubRepo("owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.InitRepo(repo, clients.HeadSHA, 30); err != nil {
		t.Fatal(err)
	}
	provider, ok := client.(clients.ContributionStatsClient)
	if !ok {
		t.Fatal("capability missing")
	}
	data, err := provider.GetContributionStats()
	if err != nil || !data.Available || data.TotalCommits != 0 || data.Revision != "" {
		t.Fatalf("data=%+v err=%v", data, err)
	}
	if rt.calls["/repos/owner/repo/contributors"] != 0 {
		t.Fatal("requested contributors without a default branch")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.InitRepo(repo, "explicit-revision", 30); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.GetContributionStats(); !errors.Is(err, clients.ErrUnsupportedFeature) {
		t.Fatalf("error: %v", err)
	}
	if rt.calls["/graphql"] != 1 {
		t.Fatal("queried mismatched history scope")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestContributionRemoteAnnotations(t *testing.T) {
	t.Parallel()
	rt := &aggregateTransport{t: t, calls: make(map[string]int)}
	repoClient := CreateGithubRepoClientWithTransport(t.Context(), rt)
	client, ok := repoClient.(*Client)
	if !ok {
		t.Fatal("expected GitHub client")
	}
	repo, err := MakeGithubRepo("owner/repo")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.InitRepo(repo, clients.HeadSHA, 30); err != nil {
		t.Fatal(err)
	}
	reader, err := client.GetRemoteFileReader("scorecard.yml", "revision")
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if string(content) != "annotations: []\n" {
		t.Fatalf("annotation: %q", content)
	}
	if rt.closed.Load() != 2 {
		t.Fatalf("closed %d HTTP responses", rt.closed.Load())
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
}
