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
	"strconv"
	"strings"
	"testing"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/probes/hasDistributedHistoricalContributions"
)

func absenceFinding(lower, upper int, outcome finding.Outcome) finding.Finding {
	contributors, commits, total := min(lower, 5), 60, 100
	if lower == 0 {
		contributors, commits = 2, 30
	}
	if lower > 5 {
		commits, total = 400, 1000
	}
	return finding.Finding{
		Probe: hasDistributedHistoricalContributions.Probe, Outcome: outcome, Message: "historical evidence",
		Values: map[string]string{
			hasDistributedHistoricalContributions.LowerKey: strconv.Itoa(lower), hasDistributedHistoricalContributions.UpperKey: strconv.Itoa(upper),
			hasDistributedHistoricalContributions.DisplayedContributorsKey: strconv.Itoa(contributors),
			hasDistributedHistoricalContributions.DisplayedCommitsKey:      strconv.Itoa(commits),
			hasDistributedHistoricalContributions.TotalCommitsKey:          strconv.Itoa(total),
		},
	}
}

func TestAbsenceEvaluation(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		outcome             finding.Outcome
		lower, upper, score int
	}{
		{finding.OutcomeFalse, 1, 1, 0},
		{finding.OutcomeTrue, 2, 2, 1},
		{finding.OutcomeTrue, 3, 3, 4},
		{finding.OutcomeTrue, 4, 4, 8},
		{finding.OutcomeTrue, 5, 5, 10},
		{finding.OutcomeTrue, 7, 100, 10},
		{finding.OutcomeTrue, 2, 3, -1},
		{finding.OutcomeTrue, 4, 5, -1},
		{finding.OutcomeNotAvailable, 1, 2, -1},
		{finding.OutcomeNotAvailable, 0, 0, -1},
	} {
		dl := checker.NewLogger()
		result := ContributorAbsenceFactor("Contributor-Absence-Factor", []finding.Finding{absenceFinding(tt.lower, tt.upper, tt.outcome)}, dl)
		if result.Score != tt.score || result.Error != nil {
			t.Fatalf("[%d,%d]: %+v", tt.lower, tt.upper, result)
		}
		logs := dl.Flush()
		wantLevel := checker.DetailWarn
		if tt.score == 10 {
			wantLevel = checker.DetailInfo
		}
		if len(logs) == 0 || logs[0].Type != wantLevel {
			t.Fatalf("details=%+v, want level %v", logs, wantLevel)
		}
	}
}

func TestMalformedAbsenceFindings(t *testing.T) {
	t.Parallel()
	valid := absenceFinding(2, 2, finding.OutcomeTrue)
	emptyMessage := absenceFinding(2, 2, finding.OutcomeTrue)
	emptyMessage.Message = ""
	badNumber := absenceFinding(2, 2, finding.OutcomeTrue)
	badNumber.Values[hasDistributedHistoricalContributions.LowerKey] = "not a number"
	for _, findings := range [][]finding.Finding{
		nil,
		{emptyMessage},
		{valid, valid},
		{{Probe: "other"}},
		{badNumber},
		{absenceFinding(-1, 2, finding.OutcomeTrue)},
		{absenceFinding(3, 2, finding.OutcomeTrue)},
		{absenceFinding(0, 2, finding.OutcomeNotAvailable)},
		{absenceFinding(2, 2, finding.OutcomeFalse)},
		{absenceFinding(1, 1, finding.OutcomeNotAvailable)},
		{absenceFinding(2, 3, finding.OutcomeNotAvailable)},
	} {
		result := ContributorAbsenceFactor("Contributor-Absence-Factor", findings, checker.NewLogger())
		if result.Error == nil {
			t.Fatalf("accepted %+v", findings)
		}
	}
}

func TestAbsenceDisplayValidation(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ key, value string }{
		{hasDistributedHistoricalContributions.DisplayedContributorsKey, ""},
		{hasDistributedHistoricalContributions.DisplayedContributorsKey, "six"},
		{hasDistributedHistoricalContributions.DisplayedContributorsKey, "-1"},
		{hasDistributedHistoricalContributions.DisplayedContributorsKey, "6"},
		{hasDistributedHistoricalContributions.DisplayedContributorsKey, "0"},
		{hasDistributedHistoricalContributions.DisplayedCommitsKey, "-1"},
		{hasDistributedHistoricalContributions.DisplayedCommitsKey, "101"},
		{hasDistributedHistoricalContributions.TotalCommitsKey, ""},
		{hasDistributedHistoricalContributions.TotalCommitsKey, "-1"},
	} {
		f := absenceFinding(2, 2, finding.OutcomeTrue)
		f.Values[tt.key] = tt.value
		result := ContributorAbsenceFactor("Contributor-Absence-Factor", []finding.Finding{f}, checker.NewLogger())
		if result.Error == nil {
			t.Fatalf("accepted %s=%q", tt.key, tt.value)
		}
	}
}

func TestAbsenceOutput(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, reason, detail                              string
		level                                             checker.DetailType
		lower, upper, contributors, commits, total, score int
	}{
		{"single contributor", "1 contributor is responsible for 60% of commits", "alice(60) make up 60 of 100 commits.", checker.DetailWarn, 1, 1, 1, 60, 100, 0},
		{"fractional percentage", "2 contributors are responsible for 79.21% of commits", "alice(50), bob(30) make up 80 of 101 commits.", checker.DetailWarn, 2, 2, 2, 80, 101, 1},
		{"five below half", "5 contributors are responsible for 40% of commits", "a(80), b(80), c(80), d(80), e(80) make up 400 of 1000 commits.", checker.DetailInfo, 7, 105, 5, 400, 1000, 10},
		{"inconclusive bounds", "2 contributors are responsible for 50% of commits", "unidentified person (assumed)(30), alice(20) make up 50 of 100 commits.", checker.DetailWarn, 2, 3, 2, 50, 100, -1},
		{"empty repository", "No historical commits are available.", "No historical commits are available.", checker.DetailWarn, 0, 0, 0, 0, 0, -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			outcome := finding.OutcomeTrue
			if tt.lower == 0 {
				outcome = finding.OutcomeNotAvailable
			} else if tt.lower == 1 && tt.upper == 1 {
				outcome = finding.OutcomeFalse
			}
			f := absenceFinding(tt.lower, tt.upper, outcome)
			f.Message = tt.detail
			f.Values[hasDistributedHistoricalContributions.DisplayedContributorsKey] = strconv.Itoa(tt.contributors)
			f.Values[hasDistributedHistoricalContributions.DisplayedCommitsKey] = strconv.Itoa(tt.commits)
			f.Values[hasDistributedHistoricalContributions.TotalCommitsKey] = strconv.Itoa(tt.total)
			dl := checker.NewLogger()
			result := ContributorAbsenceFactor("Contributor-Absence-Factor", []finding.Finding{f}, dl)
			if result.Score != tt.score || result.Reason != tt.reason || result.Error != nil {
				t.Fatalf("result=%+v", result)
			}
			logs := dl.Flush()
			if len(logs) == 0 || logs[0].Type != tt.level || logs[0].Msg.Finding.Message != tt.detail {
				t.Fatalf("logs=%+v", logs)
			}
			if tt.lower != tt.upper && tt.score == -1 && (len(logs) != 2 || !strings.Contains(logs[1].Msg.Text, "crossing score thresholds")) {
				t.Fatalf("missing diagnostic: %+v", logs)
			}
		})
	}
}
