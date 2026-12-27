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

package raw

import (
	"errors"
	"strings"
	"testing"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/clients/azuredevopsrepo"
	"github.com/ossf/scorecard/v5/clients/gitlabrepo"
)

type aggregateClient struct {
	clients.RepoClient
	err  error
	data clients.ContributionStats
}

func (c *aggregateClient) GetContributionStats() (clients.ContributionStats, error) {
	return c.data, c.err
}

func TestContributionAggregateCapability(t *testing.T) {
	t.Parallel()
	for name, client := range map[string]clients.RepoClient{
		"gitlab": &gitlabrepo.Client{}, "azure": &azuredevopsrepo.Client{},
		"unsupported": &aggregateClient{err: clients.ErrUnsupportedFeature},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := ContributorAbsenceFactor(&checker.CheckRequest{RepoClient: client})
			if err != nil || data.Available {
				t.Fatalf("data=%+v error=%v", data, err)
			}
		})
	}
	want := clients.ContributionStats{Available: true, TotalCommits: 123}
	got, err := ContributorAbsenceFactor(&checker.CheckRequest{RepoClient: &aggregateClient{data: want}})
	if err != nil || got.TotalCommits != 123 || !got.Available {
		t.Fatalf("%+v %v", got, err)
	}
	cause := errors.New("API failure")
	_, err = ContributorAbsenceFactor(&checker.CheckRequest{RepoClient: &aggregateClient{err: cause}})
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), "collect contribution aggregates") {
		t.Fatal(err)
	}
}
