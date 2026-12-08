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

package hasDistributedHistoricalContributions

import (
	"embed"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	sce "github.com/ossf/scorecard/v5/errors"
	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/internal/checknames"
	"github.com/ossf/scorecard/v5/internal/probes"
	"github.com/ossf/scorecard/v5/probes/internal/utils/uerror"
)

//go:embed *.yml
var fs embed.FS

const (
	Probe                    = "hasDistributedHistoricalContributions"
	LowerKey                 = "lowerBound"
	UpperKey                 = "upperBound"
	DisplayedContributorsKey = "displayedContributors"
	DisplayedCommitsKey      = "displayedCommits"
	TotalCommitsKey          = "totalCommits"
	DiagnosticKey            = "diagnostic"
	displayLimit             = 5
	unidentifiedPerson       = "unidentified person (assumed)"
)

func init() {
	probes.MustRegister(Probe, Run, []checknames.CheckName{checknames.ContributorAbsenceFactor})
}

// Run determines whether at least two people are needed to account for half of
// historical commits. Bounds preserve uncertainty from incomplete attribution.
func Run(raw *checker.RawResults) ([]finding.Finding, string, error) {
	if raw == nil {
		return nil, Probe, fmt.Errorf("%w: raw", uerror.ErrNil)
	}
	data := raw.ContributorAbsenceFactorResults
	if err := validate(data); err != nil {
		return nil, Probe, err
	}
	lower, upper, summary := calculate(data)
	outcome := finding.OutcomeNotAvailable
	if lower > 0 {
		if lower >= 2 {
			outcome = finding.OutcomeTrue
		} else if upper == 1 {
			outcome = finding.OutcomeFalse
		}
	}
	f, err := finding.NewWith(fs, Probe, summary.message, nil, outcome)
	if err != nil {
		return nil, Probe, fmt.Errorf("create finding: %w", err)
	}
	f = f.WithValues(map[string]string{
		LowerKey: strconv.Itoa(lower), UpperKey: strconv.Itoa(upper),
		DisplayedContributorsKey: strconv.Itoa(summary.contributors),
		DisplayedCommitsKey:      strconv.Itoa(summary.commits), TotalCommitsKey: strconv.Itoa(summary.total),
		DiagnosticKey: summary.diagnostic,
	})
	return []finding.Finding{*f}, Probe, nil
}

func validate(data clients.ContributionStats) error {
	invalid := func(message string) error { return sce.WithMessage(sce.ErrScorecardInternal, message) }
	if data.TotalCommits < 0 || len(data.Contributors) > displayLimit {
		return invalid("invalid contribution total or contributor limit")
	}
	if !data.Available && (data.TotalCommits != 0 || len(data.Contributors) != 0 || data.Truncated) {
		return invalid("unavailable contribution aggregates contain evidence")
	}
	sum, previous := 0, data.TotalCommits
	seen := make(map[string]bool)
	for _, contributor := range data.Contributors {
		count := contributor.Contributions
		if count < 0 || count > previous || count > data.TotalCommits-sum {
			return invalid("negative, unranked, or excessive contribution counts")
		}
		identity := strings.ToLower(contributor.Identity)
		if identity != "" && seen[identity] {
			return invalid("duplicate contributor account")
		}
		seen[identity] = true
		sum += count
		previous = count
	}
	if data.Truncated && (len(data.Contributors) != displayLimit || previous == 0 || sum == data.TotalCommits) {
		return invalid("contradictory truncated contribution aggregates")
	}
	return nil
}

type contributionGroup struct {
	name   string
	count  int
	people int
}

// factor uses multiplicities so a large tail never requires per-commit storage.
func factor(groups []contributionGroup, threshold int) int {
	slices.SortFunc(groups, func(a, b contributionGroup) int {
		if a.count != b.count {
			return b.count - a.count
		}
		return strings.Compare(a.name, b.name)
	})
	people, sum := 0, 0
	for _, group := range groups {
		if group.count == 0 {
			continue
		}
		needed := (threshold-sum-1)/group.count + 1
		if needed <= group.people {
			return people + needed
		}
		sum += group.count * group.people
		people += group.people
	}
	return 0
}

type displaySummary struct {
	message      string
	diagnostic   string
	contributors int
	commits      int
	total        int
}

func calculate(data clients.ContributionStats) (int, int, displaySummary) {
	if !data.Available {
		return 0, 0, displaySummary{message: "Host contribution aggregates are unavailable."}
	}
	if data.TotalCommits == 0 {
		return 0, 0, displaySummary{message: "No historical commits are available."}
	}
	threshold := data.TotalCommits/2 + data.TotalCommits%2
	var known []contributionGroup
	sum, unidentified := 0, 0
	for _, c := range data.Contributors {
		sum += c.Contributions
		if c.Identity == "" {
			unidentified += c.Contributions
		} else {
			name := c.Name
			if name == "" {
				name = c.Identity
			}
			known = append(known, contributionGroup{name: name, count: c.Contributions, people: 1})
		}
	}
	if !data.Truncated && sum < threshold {
		if unidentified > 0 {
			known = append(known, contributionGroup{name: unidentifiedPerson, count: unidentified, people: 1})
		}
		summary := details(known, data.TotalCommits)
		summary.diagnostic = "Insufficient evidence: complete counts cover less than half of history."
		return 0, 0, summary
	}
	remainder := data.TotalCommits - sum
	if !data.Truncated {
		unidentified += remainder
	}
	lowerGroups := slices.Clone(known)
	upperGroups := slices.Clone(known)
	if unidentified > 0 {
		lowerGroups = append(lowerGroups, contributionGroup{name: unidentifiedPerson, count: unidentified, people: 1})
		upperGroups = append(upperGroups, contributionGroup{count: 1, people: unidentified})
	}
	if data.Truncated {
		capCount := data.Contributors[len(data.Contributors)-1].Contributions
		lowerGroups = append(lowerGroups, contributionGroup{count: capCount, people: remainder / capCount},
			contributionGroup{count: remainder % capCount, people: 1})
		upperGroups = append(upperGroups, contributionGroup{count: 1, people: remainder})
	}
	lower := factor(lowerGroups, threshold)
	upper := factor(upperGroups, threshold)
	displayed := slices.Clone(known)
	if unidentified > 0 {
		displayed = append(displayed, contributionGroup{name: unidentifiedPerson, count: unidentified, people: 1})
	}
	return lower, upper, details(displayed, data.TotalCommits)
}

func details(groups []contributionGroup, total int) displaySummary {
	threshold := total/2 + total%2
	slices.SortFunc(groups, func(a, b contributionGroup) int {
		if a.count != b.count {
			return b.count - a.count
		}
		return strings.Compare(a.name, b.name)
	})
	var entries []string
	sum := 0
	for _, group := range groups {
		if len(entries) == displayLimit || sum >= threshold {
			break
		}
		entries = append(entries, fmt.Sprintf("%s(%d)", group.name, group.count))
		sum += group.count
	}
	names := strings.Join(entries, ", ")
	if len(entries) == 0 {
		names = "No contributors"
	}
	return displaySummary{
		message:      fmt.Sprintf("%s make up %d of %d commits.", names, sum, total),
		contributors: len(entries), commits: sum, total: total,
	}
}
