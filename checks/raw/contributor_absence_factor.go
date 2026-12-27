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
	"fmt"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
)

// ContributorAbsenceFactor collects host aggregates without contributor profiles.
func ContributorAbsenceFactor(c *checker.CheckRequest) (clients.ContributionStats, error) {
	client, ok := c.RepoClient.(clients.ContributionStatsClient)
	if !ok {
		return clients.ContributionStats{}, nil
	}
	data, err := client.GetContributionStats()
	if errors.Is(err, clients.ErrUnsupportedFeature) {
		return clients.ContributionStats{}, nil
	}
	if err != nil {
		return data, fmt.Errorf("collect contribution aggregates: %w", err)
	}
	return data, nil
}
