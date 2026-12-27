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

package githubrepo

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/shurcooL/githubv4"
)

type badGatewayRoundTripper struct {
	requestCounter *int
}

func (b badGatewayRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	*b.requestCounter += 1
	return &http.Response{
		StatusCode: http.StatusBadGateway,
		Status:     "502 Bad Gateway",
	}, nil
}

type graphqlSequenceRoundTripper struct {
	onCall       func(call int) *http.Response
	commitDepths []float64
	mu           sync.Mutex
	calls        int
}

func (rt *graphqlSequenceRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	var payload struct {
		Variables map[string]any `json:"variables"`
	}
	if req.Body != nil {
		bodyBytes, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if err := req.Body.Close(); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(bodyBytes, &payload); err != nil {
			return nil, err
		}
	}
	rt.mu.Lock()
	call := rt.calls
	rt.calls++
	if v, ok := payload.Variables["commitsToAnalyze"].(float64); ok {
		rt.commitDepths = append(rt.commitDepths, v)
	}
	fn := rt.onCall
	rt.mu.Unlock()
	return fn(call), nil
}

func Test_getCommits_retry(t *testing.T) {
	t.Parallel()
	var nRequests int
	rt := badGatewayRoundTripper{requestCounter: &nRequests}
	handler := graphqlHandler{
		client: githubv4.NewClient(&http.Client{
			Transport: rt,
		}),
	}
	handler.init(t.Context(), &Repo{}, 1)
	_, err := handler.getCommits()
	if err == nil {
		t.Error("expected error")
	}
	want := retryLimit + 1 // 1 represents the initial request
	if *rt.requestCounter != want {
		t.Errorf("wanted %d retries, got %d", want, *rt.requestCounter)
	}
}

func Test_getCommits_retryDepthOneDoesNotZero(t *testing.T) {
	t.Parallel()
	// Bound execution so the pre-fix infinite loop (commitsRequested=0) fails fast.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	rt := &graphqlSequenceRoundTripper{}
	rt.onCall = func(call int) *http.Response {
		if call == 0 {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Status:     "502 Bad Gateway",
				Body:       io.NopCloser(strings.NewReader("502 Bad Gateway")),
				Header:     make(http.Header),
			}
		}
		if call >= 3 {
			// Fail fast if a regression reintroduces the commitsRequested=0 loop.
			cancel()
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Status:     "500 Internal Server Error",
				Body:       io.NopCloser(strings.NewReader("aborted test loop")),
				Header:     make(http.Header),
			}
		}
		const body = `{"data":{"repository":{"object":{"history":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"application/json"}},
		}
	}

	handler := graphqlHandler{
		client: githubv4.NewClient(&http.Client{Transport: rt}),
	}
	handler.init(ctx, &Repo{}, 1)

	_, err := handler.getCommits()
	if err != nil {
		t.Fatalf("expected retry to recover for commitDepth=1 without looping, got: %v", err)
	}
	if rt.calls != 2 {
		t.Fatalf("expected 2 requests, got %d (depths: %v)", rt.calls, rt.commitDepths)
	}
	if len(rt.commitDepths) != 2 || rt.commitDepths[0] != 1 || rt.commitDepths[1] != 1 {
		t.Fatalf("expected commitsToAnalyze [1 1], got %v", rt.commitDepths)
	}
}

func Test_getCommits_retryRespectsCanceledContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	rt := &graphqlSequenceRoundTripper{
		onCall: func(call int) *http.Response {
			cancel()
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Status:     "502 Bad Gateway",
				Body:       io.NopCloser(strings.NewReader("502 Bad Gateway")),
				Header:     make(http.Header),
			}
		},
	}
	handler := graphqlHandler{
		client: githubv4.NewClient(&http.Client{Transport: rt}),
	}
	handler.init(ctx, &Repo{}, 10)

	if _, err := handler.getCommits(); err == nil {
		t.Fatal("expected error when context is canceled")
	}
	if rt.calls != 1 {
		t.Fatalf("expected no retries after context cancellation, got %d calls", rt.calls)
	}
}
