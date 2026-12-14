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
	"fmt"
	"io"
	"math"
	"net/http"
	"time"
)

var errTooManyRequests = errors.New("failed after exponential backoff")

// httpClientCIIBestPractices implements the CIIBestPracticesClient interface.
// A HTTP client with exponential backoff is used to communicate with the CII Best Practices servers.
type httpClientCIIBestPractices struct {
	baseURL string
}

type expBackoffTransport struct {
	numRetries uint8
	// do and sleep are test hooks. Production leaves both nil: requests go
	// through http.DefaultClient and waits observe the request context.
	do    func(*http.Request) (*http.Response, error)
	sleep func(time.Duration)
}

func (transport *expBackoffTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	do := transport.do
	if do == nil {
		do = http.DefaultClient.Do
	}
	retries := int(transport.numRetries)
	for i := 0; i < retries; i++ {
		resp, err := do(req)
		if err != nil || resp.StatusCode != http.StatusTooManyRequests {
			//nolint:wrapcheck
			return resp, err
		}
		// The retry replaces this response, so close it before waiting: leaving
		// it open holds the connection and its body.
		_ = resp.Body.Close()

		// No attempt follows the last 429, so there is nothing to wait for.
		if i == retries-1 {
			break
		}

		// Wait for the backoff, but stop as soon as the request ends: sleeping
		// through a cancelled request delays the caller by the whole backoff.
		delay := time.Duration(math.Pow(2, float64(i))) * time.Second
		if transport.sleep != nil {
			transport.sleep(delay)
			if err := req.Context().Err(); err != nil {
				return nil, err //nolint:wrapcheck
			}
			continue
		}
		timer := time.NewTimer(delay)
		select {
		case <-req.Context().Done():
			timer.Stop()
			return nil, req.Context().Err() //nolint:wrapcheck
		case <-timer.C:
		}
	}
	return nil, errTooManyRequests
}

// GetBadgeLevel implements CIIBestPracticesClient.GetBadgeLevel.
func (client *httpClientCIIBestPractices) GetBadgeLevel(ctx context.Context, uri string) (BadgeLevel, error) {
	repoURI := fmt.Sprintf("https://%s", uri)
	url := fmt.Sprintf("%s/projects.json?url=%s", client.baseURL, repoURI)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Unknown, fmt.Errorf("error during http.NewRequestWithContext: %w", err)
	}

	httpClient := http.Client{
		Transport: &expBackoffTransport{
			numRetries: 3,
		},
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return Unknown, fmt.Errorf("error during http.Do: %w", err)
	}
	defer resp.Body.Close()

	jsonData, err := io.ReadAll(resp.Body)
	if err != nil {
		return Unknown, fmt.Errorf("error during io.ReadAll: %w", err)
	}

	parsedResponse, err := ParseBadgeResponseFromJSON(jsonData)
	if err != nil {
		return Unknown, fmt.Errorf("error during json parsing: %w", err)
	}
	if len(parsedResponse) < 1 {
		return NotFound, nil
	}
	return parsedResponse[0].getBadgeLevel()
}
