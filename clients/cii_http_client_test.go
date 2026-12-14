// Copyright 2021 OpenSSF Scorecard Authors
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

package clients

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type trackingBody struct {
	closed int
}

func (b *trackingBody) Read([]byte) (int, error) { return 0, io.EOF }
func (b *trackingBody) Close() error {
	b.closed++
	return nil
}

func tooManyRequestsResponse(body io.ReadCloser) *http.Response {
	return &http.Response{StatusCode: http.StatusTooManyRequests, Body: body}
}

// A 429 backoff must watch the request context instead of sleeping through it.
func TestExpBackoffTransportStopsOnContextCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.test", nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}

	transport := &expBackoffTransport{
		numRetries: 3,
		do: func(*http.Request) (*http.Response, error) {
			return tooManyRequestsResponse(&trackingBody{}), nil
		},
	}
	start := time.Now()
	resp, err := transport.RoundTrip(req)
	elapsed := time.Since(start)
	if resp != nil {
		_ = resp.Body.Close()
	}

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RoundTrip error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("backoff slept for %s, past the 100ms request deadline", elapsed)
	}
}

// A response that is not a 429 is returned as-is, without waiting.
func TestExpBackoffTransportReturnsNonRetryableResponse(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}

	transport := &expBackoffTransport{numRetries: 3}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

func TestExpBackoffTransportClosesRetriedBodies(t *testing.T) {
	t.Parallel()

	var bodies []*trackingBody
	transport := &expBackoffTransport{
		numRetries: 3,
		do: func(*http.Request) (*http.Response, error) {
			body := &trackingBody{}
			bodies = append(bodies, body)
			return tooManyRequestsResponse(body), nil
		},
		sleep: func(time.Duration) {},
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.test", nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := transport.RoundTrip(req); !errors.Is(err, errTooManyRequests) {
		t.Fatalf("error = %v, want errTooManyRequests", err)
	}
	if len(bodies) != 3 {
		t.Fatalf("attempts = %d, want 3", len(bodies))
	}
	for i, body := range bodies {
		if body.closed != 1 {
			t.Errorf("attempt %d body closed %d times, want 1", i, body.closed)
		}
	}
}

func TestExpBackoffTransportDoesNotWaitAfterLastAttempt(t *testing.T) {
	t.Parallel()

	var slept []time.Duration
	transport := &expBackoffTransport{
		numRetries: 3,
		do: func(*http.Request) (*http.Response, error) {
			return tooManyRequestsResponse(&trackingBody{}), nil
		},
		sleep: func(d time.Duration) { slept = append(slept, d) },
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.test", nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := transport.RoundTrip(req); !errors.Is(err, errTooManyRequests) {
		t.Fatalf("error = %v, want errTooManyRequests", err)
	}
	want := []time.Duration{time.Second, 2 * time.Second}
	if len(slept) != len(want) {
		t.Fatalf("slept %v, want %v", slept, want)
	}
	for i := range want {
		if slept[i] != want[i] {
			t.Fatalf("slept %v, want %v", slept, want)
		}
	}
}
