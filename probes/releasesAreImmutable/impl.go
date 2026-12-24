// Copyright 2025 OpenSSF Scorecard Authors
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

package releasesAreImmutable

import (
	"embed"
	"fmt"
	"os"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/internal/checknames"
	"github.com/ossf/scorecard/v5/internal/probes"
	"github.com/ossf/scorecard/v5/probes/internal/utils/uerror"
)

func init() {
	probes.MustRegister(Probe, Run, []checknames.CheckName{checknames.SignedReleases})
}

//go:embed *.yml
var fs embed.FS

const (
	Probe           = "releasesAreImmutable"
	ReleaseNameKey  = "releaseName"
	releaseLookBack = 5

	defaultGitHubHost = "github.com"
)

func Run(raw *checker.RawResults) ([]finding.Finding, string, error) {
	if raw == nil {
		return nil, "", fmt.Errorf("%w: raw", uerror.ErrNil)
	}

	// Immutable releases are a GitHub feature, so avoid reporting every release
	// from other hosts (e.g. GitLab) as not being immutable.
	if !isGitHubHost(raw.Metadata.Metadata["repository.host"]) {
		f, err := finding.NewWith(fs, Probe,
			"immutable releases are only supported for GitHub repositories",
			nil,
			finding.OutcomeNotSupported)
		if err != nil {
			return nil, Probe, fmt.Errorf("create finding: %w", err)
		}
		return []finding.Finding{*f}, Probe, nil
	}

	var findings []finding.Finding

	releases := raw.SignedReleasesResults.Releases

	for releaseIndex, release := range releases {
		if releaseIndex >= releaseLookBack {
			break
		}

		if release.IsImmutable {
			loc := &finding.Location{
				Type: finding.FileTypeURL,
				Path: release.URL,
			}
			f, err := finding.NewWith(fs, Probe,
				fmt.Sprintf("immutable release: %s", release.TagName),
				loc,
				finding.OutcomeTrue)
			if err != nil {
				return nil, Probe, fmt.Errorf("create finding: %w", err)
			}
			f = f.WithValue(ReleaseNameKey, release.TagName)
			findings = append(findings, *f)
			continue
		}

		if len(release.Assets) == 0 {
			continue
		}

		loc := &finding.Location{
			Type: finding.FileTypeURL,
			Path: release.URL,
		}

		// Release is not immutable
		f, err := finding.NewWith(fs, Probe,
			fmt.Sprintf("release artifact %s is not immutable", release.TagName),
			loc,
			finding.OutcomeFalse)
		if err != nil {
			return nil, Probe, fmt.Errorf("create finding: %w", err)
		}
		f = f.WithValue(ReleaseNameKey, release.TagName)
		findings = append(findings, *f)
	}

	if len(findings) == 0 {
		f, err := finding.NewWith(fs, Probe,
			"no GitHub releases found",
			nil,
			finding.OutcomeNotApplicable)
		if err != nil {
			return nil, Probe, fmt.Errorf("create finding: %w", err)
		}
		findings = append(findings, *f)
	}
	return findings, Probe, nil
}

// isGitHubHost returns whether the repository host is GitHub (or the GitHub Enterprise
// host in GH_HOST). An unknown (empty) host is assumed to be GitHub.
func isGitHubHost(host string) bool {
	if host == "" || host == defaultGitHubHost {
		return true
	}
	return host == os.Getenv("GH_HOST")
}
