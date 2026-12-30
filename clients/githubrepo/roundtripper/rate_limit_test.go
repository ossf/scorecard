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
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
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

func TestRoundTripFailsEarlyBeyondDeadline(t *testing.T) {
	t.Parallel()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(ts.Close)

	transport := &rateLimitTransport{
		innerTransport: ts.Client().Transport,
		logger:         log.NewLogger(log.DefaultLevel),
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL, nil)
	if err != nil {
		t.Fatalf("Failed to create request: %v", err)
	}

	start := time.Now()
	resp, err := transport.RoundTrip(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected an error when the rate limit resets after the deadline")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("expected to fail early, took %s", elapsed)
	}
}

type fakeTransport struct {
	resp     *http.Response
	requests int
}

func (f *fakeTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.requests++
	return f.resp, nil
}

type closeTrackingBody struct {
	closed bool
}

func (*closeTrackingBody) Read([]byte) (int, error) { return 0, io.EOF }

func (b *closeTrackingBody) Close() error {
	b.closed = true
	return nil
}

func TestRoundTripRetryAfterFailsEarlyBeyondDeadline(t *testing.T) {
	t.Parallel()
	body := &closeTrackingBody{}
	inner := &fakeTransport{resp: &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": []string{"3600"}},
		Body:       body,
	}}
	transport := &rateLimitTransport{
		innerTransport: inner,
		logger:         log.NewLogger(log.DefaultLevel),
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://example.invalid", nil)
	if err != nil {
		t.Fatalf("Failed to create request: %v", err)
	}

	start := time.Now()
	resp, err := transport.RoundTrip(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected an error when Retry-After exceeds the deadline")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("expected to fail early, took %s", elapsed)
	}
	if !body.closed {
		t.Error("expected the first response body to be closed")
	}
	if inner.requests != 1 {
		t.Errorf("expected exactly 1 request, got %d", inner.requests)
	}
}

func TestWaitForRateLimitCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := waitForRateLimit(ctx, time.Hour); err == nil {
		t.Error("expected an error for a cancelled context")
	}
}
