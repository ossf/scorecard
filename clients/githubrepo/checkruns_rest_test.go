// Copyright 2023 OpenSSF Scorecard Authors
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
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/google/go-github/v82/github"
)

func TestListCheckRunsForRefRESTPagination(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	var failSecondPage atomic.Bool
	failSecondPage.Store(true)
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/owner/repo/commits/head/check-runs", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		var body string
		switch r.URL.Query().Get("page") {
		case "", "1":
			w.Header().Set("Link", fmt.Sprintf("<http://%s%s?page=2>; rel=\"next\"", r.Host, r.URL.Path))
			body = `{"check_runs":[{"app":{"slug":"other"}}]}`
		case "2":
			if failSecondPage.Swap(false) {
				http.Error(w, "page unavailable", http.StatusServiceUnavailable)
				return
			}
			body = `{"check_runs":[{"app":{"slug":"github-advanced-security"},"status":"completed","conclusion":"success"}]}`
		default:
			http.NotFound(w, r)
			return
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Errorf("write check-run fixture: %v", err)
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := github.NewClient(server.Client())
	base, err := url.Parse(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	client.BaseURL = base
	handler := checkrunsHandler{client: client}
	handler.init(t.Context(), &Repo{owner: "owner", repo: "repo"}, 0)
	// Exercise the REST path after a GraphQL cache miss.
	handler.setupOnce.Do(func() {})

	if runs, err := handler.listCheckRunsForRef("head"); err == nil || len(runs) != 0 {
		t.Fatalf("failed second page: got %d runs, error %v", len(runs), err)
	}
	runs, err := handler.listCheckRunsForRef("head")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || runs[0].App.Slug != "other" || runs[1].App.Slug != "github-advanced-security" ||
		runs[1].Status != "completed" || runs[1].Conclusion != "success" {
		t.Fatalf("retry returned incomplete checks: %+v", runs)
	}
	if _, err := handler.listCheckRunsForRef("head"); err != nil {
		t.Fatal(err)
	}
	if n := requests.Load(); n != 4 {
		t.Errorf("got %d requests; want two pages per attempt and none on a cache hit", n)
	}
}
