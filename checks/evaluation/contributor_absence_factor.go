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

package evaluation

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ossf/scorecard/v5/checker"
	sce "github.com/ossf/scorecard/v5/errors"
	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/probes/hasDistributedHistoricalContributions"
)

// ContributorAbsenceFactor scores only exact factors or bounds in one score band.
func ContributorAbsenceFactor(name string, findings []finding.Finding, dl checker.DetailLogger) checker.CheckResult {
	invalid := func() checker.CheckResult {
		return checker.CreateRuntimeErrorResult(name, sce.WithMessage(sce.ErrScorecardInternal, "invalid probe results"))
	}
	if len(findings) != 1 || !finding.UniqueProbesEqual(findings, []string{hasDistributedHistoricalContributions.Probe}) {
		return invalid()
	}
	f := &findings[0]
	if strings.TrimSpace(f.Message) == "" {
		return invalid()
	}
	lower, errLower := strconv.Atoi(f.Values[hasDistributedHistoricalContributions.LowerKey])
	upper, errUpper := strconv.Atoi(f.Values[hasDistributedHistoricalContributions.UpperKey])
	if errLower != nil || errUpper != nil || lower < 0 || upper < lower || (lower == 0 && upper != 0) {
		return invalid()
	}
	expected := finding.OutcomeNotAvailable
	if lower >= 2 {
		expected = finding.OutcomeTrue
	} else if lower == 1 && upper == 1 {
		expected = finding.OutcomeFalse
	}
	if f.Outcome != expected {
		return invalid()
	}

	contributors, commits, total, err := absenceDisplayCounts(f)
	if err != nil {
		return invalid()
	}
	if lower > 0 && (total == 0 || contributors == 0) {
		return invalid()
	}
	score := checker.InconclusiveResultScore
	if lower > 0 && absenceScore(lower) == absenceScore(upper) {
		score = absenceScore(lower)
	}
	level := checker.DetailWarn
	if score == checker.MaxResultScore {
		level = checker.DetailInfo
	}
	checker.LogFinding(dl, f, level)
	reason := f.Message
	if total > 0 {
		percentage := strconv.FormatFloat(float64(commits)/float64(total)*100, 'f', 2, 64)
		percentage = strings.TrimRight(strings.TrimRight(percentage, "0"), ".")
		reason = fmt.Sprintf("%d contributors are responsible for %s%% of commits", contributors, percentage)
		if contributors == 1 {
			reason = fmt.Sprintf("1 contributor is responsible for %s%% of commits", percentage)
		}
	}
	if score == checker.InconclusiveResultScore {
		diagnostic := f.Values[hasDistributedHistoricalContributions.DiagnosticKey]
		if lower > 0 {
			diagnostic = fmt.Sprintf("Insufficient evidence: historical contributor absence factor is between %d and %d, "+
				"crossing score thresholds.", lower, upper)
		}
		if diagnostic != "" {
			dl.Warn(&checker.LogMessage{Text: diagnostic})
		}
		return checker.CreateInconclusiveResult(name, reason)
	}
	return checker.CreateResultWithScore(name, reason, score)
}

// absenceDisplayCounts validates the evidence used to describe the displayed contributors.
func absenceDisplayCounts(f *finding.Finding) (int, int, int, error) {
	contributors, errContributors := strconv.Atoi(f.Values[hasDistributedHistoricalContributions.DisplayedContributorsKey])
	commits, errCommits := strconv.Atoi(f.Values[hasDistributedHistoricalContributions.DisplayedCommitsKey])
	total, errTotal := strconv.Atoi(f.Values[hasDistributedHistoricalContributions.TotalCommitsKey])
	if errContributors != nil || errCommits != nil || errTotal != nil || contributors < 0 || contributors > 5 ||
		commits < 0 || total < commits || (contributors == 0 && commits != 0) {
		return 0, 0, 0, sce.WithMessage(sce.ErrScorecardInternal, "invalid displayed contribution counts")
	}
	return contributors, commits, total, nil
}

func absenceScore(factor int) int {
	switch factor {
	case 1:
		return 0
	case 2:
		return 1
	case 3:
		return 4
	case 4:
		return 8
	default:
		return 10
	}
}
