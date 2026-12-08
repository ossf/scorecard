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

package scorecard

import (
	"errors"
	"io"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/internal/checknames"
	"github.com/ossf/scorecard/v5/probes/hasDistributedHistoricalContributions"
)

// remoteAnnotationReader keeps aggregate-only scans independent of a checkout.
type remoteAnnotationReader interface {
	GetRemoteFileReader(filename, revision string) (io.ReadCloser, error)
}

func contributionAggregateOnly(checks checker.CheckNameToFnMap, probes []string) bool {
	if len(probes) != 0 {
		return len(probes) == 1 && probes[0] == hasDistributedHistoricalContributions.Probe
	}
	_, selected := checks[checknames.ContributorAbsenceFactor]
	return len(checks) == 1 && selected
}

// contributionRevision uses any revision resolved before aggregate collection
// failed. The client caches the error for the collector to report through the
// normal check or probe error path; metadata lookup must not abort the scan.
func contributionRevision(repo clients.RepoClient) string {
	provider, ok := repo.(clients.ContributionStatsClient)
	if !ok {
		return unknownRevision
	}
	stats, err := provider.GetContributionStats()
	if errors.Is(err, clients.ErrUnsupportedFeature) || stats.Revision == "" {
		return unknownRevision
	}
	return stats.Revision
}

func findContributionConfigFile(repo clients.RepoClient, revision string) (io.ReadCloser, string) {
	remote, ok := repo.(remoteAnnotationReader)
	if !ok || revision == unknownRevision {
		return nil, ""
	}
	return findConfigFileWith(func(filename string) (io.ReadCloser, error) {
		return remote.GetRemoteFileReader(filename, revision)
	})
}
