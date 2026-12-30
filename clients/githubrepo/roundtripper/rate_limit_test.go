// Copyright 2023 OpenSSF Scorecard Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package roundtripper

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ossf/scorecard/v5/log"
)

func TestRoundTrip(t *testing.T) {
	t.Parallel()
	var requestCount int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Customize the response headers and body based on the test scenario
		//nolint:errcheck
		switch r.URL.Path {
		case "/error":
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte("Internal Server Error"))
		case "/retry":
			requestCount++
			if requestCount == 2 {
				// Second request: Return successful response
				w.Header().Set("X-RateLimit-Remaining", "10")
				w.WriteHeader(http.StatusOK)
				w.Write([]byte("Success"))
			} else {
				// First request: Return Retry-After header
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				w.Write([]byte("Rate Limit Exceeded"))
			}
		case "/success":
			w.Header().Set("X-RateLimit-Remaining", "10")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("Success"))
		}
	}))
	t.Cleanup(func() {
		defer ts.Close()
	})

	// Create the rateLimitTransport with the test server as the inner transport and a default logger
	transport := &rateLimitTransport{
		innerTransport: ts.Client().Transport,
		logger:         log.NewLogger(log.DefaultLevel),
	}

	t.Run("Successful response", func(t *testing.T) {
		t.Parallel()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/success", nil)
		if err != nil {
			t.Fatalf("Failed to create request: %v", err)
		}

		resp, err := transport.RoundTrip(req)
		if err != nil {
			t.Errorf("Unexpected error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("Expected status code %d, got %d", http.StatusOK, resp.StatusCode)
		}
	})

	t.Run("Retry-After header set", func(t *testing.T) {
		t.Parallel()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/retry", nil)
		if err != nil {
			t.Fatalf("Failed to create request: %v", err)
		}

		resp, err := transport.RoundTrip(req)
		if err != nil {
			t.Errorf("Unexpected error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("Expected status code %d, got %d", http.StatusOK, resp.StatusCode)
		}
		if requestCount != 2 {
			t.Errorf("Expected 2 requests, got %d", requestCount)
		}
	})
}

type fakeTokenAccessor struct{}

func (fakeTokenAccessor) Next() (uint64, string) { return 0, "token" }
func (fakeTokenAccessor) Release(uint64)         {}

func TestRoundTrip_retrySendsSameRequest(t *testing.T) {
	t.Parallel()
	const query = `{"query":"{viewer{login}}"}`
	tests := []struct {
		header string
		value  string
	}{
		{header: "Retry-After", value: "1"},
		{header: "X-RateLimit-Remaining", value: "0"},
	}
	for _, tt := range tests {
		t.Run(tt.header, func(t *testing.T) {
			t.Parallel()
			var auth [][]string
			var bodies []string
			ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("reading body: %v", err)
				}
				auth = append(auth, r.Header.Values("Authorization"))
				bodies = append(bodies, string(body))
				if len(bodies) == 1 {
					w.Header().Set(tt.header, tt.value)
					w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Unix(), 10))
				}
			}))
			ts.EnableHTTP2 = true // like GitHub; over HTTP/1 net/http may replace a used body itself
			ts.StartTLS()
			defer ts.Close()

			transport := MakeRateLimitedTransport(
				makeGitHubTransport(ts.Client().Transport, fakeTokenAccessor{}), log.NewLogger(log.DefaultLevel))
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(query))
			if err != nil {
				t.Fatalf("creating request: %v", err)
			}
			resp, err := transport.RoundTrip(req)
			if err != nil {
				t.Fatalf("RoundTrip: %v", err)
			}
			defer resp.Body.Close()

			if len(bodies) != 2 {
				t.Fatalf("got %d requests, want 2", len(bodies))
			}
			for i := range bodies {
				if len(auth[i]) != 1 || auth[i][0] != "Bearer token" {
					t.Errorf("request %d: Authorization = %q, want one token", i+1, auth[i])
				}
				if bodies[i] != query {
					t.Errorf("request %d: body = %q, want %q", i+1, bodies[i], query)
				}
			}
		})
	}
}
