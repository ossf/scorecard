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
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/shurcooL/githubv4"

	sce "github.com/ossf/scorecard/v5/errors"
	"github.com/ossf/scorecard/v5/log"
)

func Test_init_clearsErr(t *testing.T) {
	t.Parallel()
	handler := &checkrunsHandler{errSetup: sce.ErrScorecardInternal}
	handler.init(t.Context(), nil, 0)
	if handler.errSetup != nil {
		t.Errorf("expected nil error, got %v", handler.errSetup)
	}
}

type checkrunsSequenceRoundTripper struct {
	responses    []func(int, map[string]any) (*http.Response, error)
	commitDepths []float64
	mu           sync.Mutex
	calls        int
}

func (rt *checkrunsSequenceRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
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
	idx := rt.calls
	rt.calls++
	if v, ok := payload.Variables["commitsToAnalyze"].(float64); ok {
		rt.commitDepths = append(rt.commitDepths, v)
	}
	if idx >= len(rt.responses) {
		idx = len(rt.responses) - 1
	}
	fn := rt.responses[idx]
	rt.mu.Unlock()

	return fn(idx, payload.Variables)
}

func badGatewayHTMLResponse() *http.Response {
	const html = "<html>\r\n<head><title>502 Bad Gateway</title></head>\r\n" +
		"<body>\r\n<center><h1>502 Bad Gateway</h1></center>\r\n" +
		"<hr><center>nginx</center>\r\n</body>\r\n</html>\r\n"
	return &http.Response{
		StatusCode: http.StatusBadGateway,
		Status:     "502 Bad Gateway",
		Body:       io.NopCloser(strings.NewReader(html)),
		Header:     make(http.Header),
	}
}

func checkrunsSuccessResponse() *http.Response {
	const body = `{
		"data": {
			"repository": {
				"object": {
					"history": {
						"nodes": [{
							"associatedPullRequests": {
								"nodes": [{
									"headRefOid": "abc123",
									"commits": {
										"nodes": [{
											"commit": {
												"checkSuites": {
													"nodes": [{
														"app": {"slug": "github-actions"},
														"conclusion": "SUCCESS",
														"status": "COMPLETED"
													}]
												}
											}
										}]
									}
								}]
							}
						}]
					}
				}
			}
		}
	}`
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}
}

func newCheckrunsTestHandler(ctx context.Context, rt http.RoundTripper, depth int) *checkrunsHandler {
	handler := &checkrunsHandler{
		graphClient: githubv4.NewClient(&http.Client{Transport: rt}),
		logger:      log.NewLogger(log.DefaultLevel),
	}
	handler.init(ctx, &Repo{owner: "ossf", repo: "scorecard"}, depth)
	return handler
}

func Test_setup_502RetriesAndSucceeds(t *testing.T) {
	t.Parallel()
	rt := &checkrunsSequenceRoundTripper{
		responses: []func(int, map[string]any) (*http.Response, error){
			func(int, map[string]any) (*http.Response, error) { return badGatewayHTMLResponse(), nil },
			func(int, map[string]any) (*http.Response, error) { return checkrunsSuccessResponse(), nil },
		},
	}
	handler := newCheckrunsTestHandler(t.Context(), rt, 30)

	got, err := handler.listCheckRunsForRef("abc123")
	if err != nil {
		t.Fatalf("expected retry to recover from 502 Bad Gateway, got error: %v", err)
	}
	if rt.calls != 2 {
		t.Fatalf("expected 2 requests, got %d", rt.calls)
	}
	if len(rt.commitDepths) != 2 || rt.commitDepths[0] != 30 || rt.commitDepths[1] != 15 {
		t.Fatalf("expected commitsToAnalyze [30 15], got %v", rt.commitDepths)
	}
	if len(got) != 1 || got[0].App.Slug != "github-actions" || got[0].Conclusion != "success" {
		t.Fatalf("unexpected check runs: %+v", got)
	}
}

func Test_setup_502ExhaustsRetryLimit(t *testing.T) {
	t.Parallel()
	rt := &checkrunsSequenceRoundTripper{
		responses: []func(int, map[string]any) (*http.Response, error){
			func(int, map[string]any) (*http.Response, error) { return badGatewayHTMLResponse(), nil },
		},
	}
	handler := newCheckrunsTestHandler(t.Context(), rt, 30)

	err := handler.setup()
	if err == nil {
		t.Fatal("expected error after exhausting 502 retries")
	}
	wantCalls := retryLimit + 1
	if rt.calls != wantCalls {
		t.Fatalf("expected %d attempts, got %d", wantCalls, rt.calls)
	}
	wantDepths := []float64{30, 15, 7, 3}
	if len(rt.commitDepths) != len(wantDepths) {
		t.Fatalf("expected commitsToAnalyze %v, got %v", wantDepths, rt.commitDepths)
	}
	for i, w := range wantDepths {
		if rt.commitDepths[i] != w {
			t.Fatalf("attempt %d: expected commitsToAnalyze %.0f, got %.0f", i, w, rt.commitDepths[i])
		}
	}
}

func Test_setup_502DepthOneDoesNotZero(t *testing.T) {
	t.Parallel()
	rt := &checkrunsSequenceRoundTripper{
		responses: []func(int, map[string]any) (*http.Response, error){
			func(int, map[string]any) (*http.Response, error) { return badGatewayHTMLResponse(), nil },
			func(int, map[string]any) (*http.Response, error) { return checkrunsSuccessResponse(), nil },
		},
	}
	handler := newCheckrunsTestHandler(t.Context(), rt, 1)

	if err := handler.setup(); err != nil {
		t.Fatalf("expected retry to succeed for commitDepth=1, got: %v", err)
	}
	if len(rt.commitDepths) != 2 || rt.commitDepths[0] != 1 || rt.commitDepths[1] != 1 {
		t.Fatalf("expected commitsToAnalyze [1 1], got %v", rt.commitDepths)
	}
}

func Test_setup_502RespectsCanceledContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	rt := &checkrunsSequenceRoundTripper{
		responses: []func(int, map[string]any) (*http.Response, error){
			func(int, map[string]any) (*http.Response, error) {
				cancel()
				return badGatewayHTMLResponse(), nil
			},
		},
	}
	handler := newCheckrunsTestHandler(ctx, rt, 30)

	if err := handler.setup(); err == nil {
		t.Fatal("expected error when context is canceled")
	}
	if rt.calls != 1 {
		t.Fatalf("expected no retries after context cancellation, got %d calls", rt.calls)
	}
}

func Test_setup_502ThenIntegrationErrorIgnored(t *testing.T) {
	t.Parallel()
	rt := &checkrunsSequenceRoundTripper{
		responses: []func(int, map[string]any) (*http.Response, error){
			func(int, map[string]any) (*http.Response, error) { return badGatewayHTMLResponse(), nil },
			func(int, map[string]any) (*http.Response, error) {
				body := `{"errors":[{"message":"Resource not accessible by integration"}]}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Body:       io.NopCloser(strings.NewReader(body)),
					Header:     http.Header{"Content-Type": []string{"application/json"}},
				}, nil
			},
		},
	}
	handler := newCheckrunsTestHandler(t.Context(), rt, 10)

	if err := handler.setup(); err != nil {
		t.Fatalf("expected integration error after retry to remain ignored, got: %v", err)
	}
	if rt.calls != 2 {
		t.Fatalf("expected 2 calls, got %d", rt.calls)
	}
}

func Test_setup_non502ErrorDoesNotRetry(t *testing.T) {
	t.Parallel()
	rt := &checkrunsSequenceRoundTripper{
		responses: []func(int, map[string]any) (*http.Response, error){
			func(int, map[string]any) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusInternalServerError,
					Status:     "500 Internal Server Error",
					Body:       io.NopCloser(strings.NewReader("boom")),
					Header:     make(http.Header),
				}, nil
			},
		},
	}
	handler := newCheckrunsTestHandler(t.Context(), rt, 30)

	if err := handler.setup(); err == nil {
		t.Fatal("expected error for HTTP 500")
	}
	if rt.calls != 1 {
		t.Fatalf("expected 1 attempt for non-502 error, got %d", rt.calls)
	}
}

func Test_setup_502DepthZeroStaysZero(t *testing.T) {
	t.Parallel()
	rt := &checkrunsSequenceRoundTripper{
		responses: []func(int, map[string]any) (*http.Response, error){
			func(int, map[string]any) (*http.Response, error) { return badGatewayHTMLResponse(), nil },
			func(int, map[string]any) (*http.Response, error) { return checkrunsSuccessResponse(), nil },
		},
	}
	handler := newCheckrunsTestHandler(t.Context(), rt, 0)

	if err := handler.setup(); err != nil {
		t.Fatalf("expected retry to succeed for commitDepth=0, got: %v", err)
	}
	if len(rt.commitDepths) != 2 || rt.commitDepths[0] != 0 || rt.commitDepths[1] != 0 {
		t.Fatalf("expected commitsToAnalyze [0 0], got %v", rt.commitDepths)
	}
}

func Test_setup_502CapsDepthAt99(t *testing.T) {
	t.Parallel()
	rt := &checkrunsSequenceRoundTripper{
		responses: []func(int, map[string]any) (*http.Response, error){
			func(int, map[string]any) (*http.Response, error) { return badGatewayHTMLResponse(), nil },
			func(int, map[string]any) (*http.Response, error) { return checkrunsSuccessResponse(), nil },
		},
	}
	handler := newCheckrunsTestHandler(t.Context(), rt, 150)

	if err := handler.setup(); err != nil {
		t.Fatalf("expected retry to succeed for commitDepth=150, got: %v", err)
	}
	if len(rt.commitDepths) != 2 || rt.commitDepths[0] != 99 || rt.commitDepths[1] != 49 {
		t.Fatalf("expected commitsToAnalyze [99 49], got %v", rt.commitDepths)
	}
}
