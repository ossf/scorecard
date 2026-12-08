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

package clients

// ContributionStatsClient is an optional host capability. Counts cover the entire
// default branch history, not a recent commit sample. Implementations cache both
// evidence and errors for the scan so metadata lookup and collection reuse the
// same result. An error may accompany partial evidence, including a revision.
type ContributionStatsClient interface {
	GetContributionStats() (ContributionStats, error)
}

// ContributionCount identifies an account, never an email or display name.
// An empty Identity means commits could not be associated with an account.
type ContributionCount struct {
	// Name is a display label, never an identity key.
	Name          string `json:"name"`
	Identity      string `json:"identity"`
	Contributions int    `json:"commits"`
}

// ContributionStats holds a ranked prefix of at most five contributors.
// Available distinguishes absent capabilities from an empty repository.
// Truncated means other ranked entries exist; their counts cannot exceed the
// last returned count. Revision and TotalCommits describe the same history.
type ContributionStats struct {
	Revision     string              `json:"revision"`
	Contributors []ContributionCount `json:"contributors"`
	TotalCommits int                 `json:"totalCommits"`
	Available    bool                `json:"available"`
	Truncated    bool                `json:"truncated"`
}
