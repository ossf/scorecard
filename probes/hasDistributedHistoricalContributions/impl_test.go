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
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/finding"
)

func aggregate(total int, truncated bool, counts ...int) clients.ContributionStats {
	data := clients.ContributionStats{Available: true, TotalCommits: total, Truncated: truncated}
	for i, count := range counts {
		data.Contributors = append(data.Contributors, clients.ContributionCount{Identity: fmt.Sprintf("person%d", i), Contributions: count})
	}
	return data
}

func TestCalculation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		data         clients.ContributionStats
		lower, upper int
	}{
		{"one", aggregate(100, false, 60, 40), 1, 1},
		{"two", aggregate(100, false, 30, 30, 20, 20), 2, 2},
		{"three", aggregate(100, false, 24, 24, 24, 24, 4), 3, 3},
		{"four", aggregate(1000, true, 160, 150, 140, 130, 120), 4, 4},
		{"five", aggregate(1000, true, 100, 100, 100, 100, 100), 5, 5},
		{"above five", aggregate(1000, true, 80, 80, 80, 80, 80), 7, 105},
		{"exact half", aggregate(100, false, 50, 50), 1, 1},
		{"odd total", aggregate(101, false, 50, 30, 21), 2, 2},
		{"zero", aggregate(0, false), 0, 0},
		{"unavailable", clients.ContributionStats{}, 0, 0},
		{"empty positive", aggregate(100, false), 0, 0},
		{"complete below half", aggregate(100, false, 20, 10), 0, 0},
		{"unattributed gap same exact factor", aggregate(100, false, 30, 25), 2, 2},
		{"gap can dominate", aggregate(100, false, 15, 15, 10, 10), 1, 4},
		{"truncated crossing", aggregate(1000, true, 110, 100, 90, 80, 70), 6, 55},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := validate(tt.data); err != nil {
				t.Fatal(err)
			}
			lo, hi, _ := calculate(tt.data)
			if lo != tt.lower || hi != tt.upper {
				t.Fatalf("bounds = [%d,%d], want [%d,%d]", lo, hi, tt.lower, tt.upper)
			}
		})
	}
}

func TestUnidentifiedAndDetails(t *testing.T) {
	t.Parallel()
	data := aggregate(100, false, 30, 20, 20, 20, 10)
	data.Contributors[0].Identity = ""
	data.Contributors[1].Identity = "zebra"
	data.Contributors[2].Identity = "alpha"
	lo, hi, summary := calculate(data)
	if lo != 2 || hi != 3 {
		t.Fatalf("bounds [%d,%d]", lo, hi)
	}
	if summary.message != "unidentified person (assumed)(30), alpha(20) make up 50 of 100 commits." {
		t.Fatal(summary.message)
	}
	data = aggregate(1000, true, 80, 80, 80, 80, 80)
	data.Contributors[4].Identity = ""
	_, _, summary = calculate(data)
	if strings.Count(summary.message, "(80)") != 5 || !strings.Contains(summary.message, "make up 400 of 1000 commits.") {
		t.Fatal(summary.message)
	}
}

func TestInvalidAggregates(t *testing.T) {
	t.Parallel()
	duplicate := aggregate(100, false, 50, 50)
	duplicate.Contributors[1].Identity = duplicate.Contributors[0].Identity
	unavailable := aggregate(100, false, 50)
	unavailable.Available = false
	for name, data := range map[string]clients.ContributionStats{
		"negative total":       aggregate(-1, false),
		"negative count":       aggregate(100, false, -1),
		"excess sum":           aggregate(100, false, 70, 40),
		"unranked":             aggregate(100, false, 20, 30),
		"too many":             aggregate(100, false, 10, 10, 10, 10, 10, 10),
		"duplicate":            duplicate,
		"unavailable evidence": unavailable,
		"truncated empty":      aggregate(100, true),
		"truncated complete":   aggregate(100, true, 20, 20, 20, 20, 20),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, err := Run(&checker.RawResults{ContributorAbsenceFactorResults: data})
			if err == nil {
				t.Fatal("accepted invalid aggregate")
			}
		})
	}
}

func TestProbeOutcomes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		outcome finding.Outcome
		data    clients.ContributionStats
	}{
		{finding.OutcomeFalse, aggregate(100, false, 50, 50)},
		{finding.OutcomeTrue, aggregate(100, false, 30, 30, 20, 20)},
		{finding.OutcomeNotAvailable, aggregate(0, false)},
		{finding.OutcomeNotAvailable, aggregate(100, false, 15, 15, 10, 10)},
	} {
		findings, _, err := Run(&checker.RawResults{ContributorAbsenceFactorResults: tt.data})
		if err != nil {
			t.Fatal(err)
		}
		if len(findings) != 1 || findings[0].Outcome != tt.outcome {
			t.Fatalf("findings: %+v", findings)
		}
	}
	if _, _, err := Run(nil); err == nil {
		t.Fatal("nil accepted")
	}
}

func TestDisplayedContributors(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name                  string
		message               string
		data                  clients.ContributionStats
		contributors, commits int
	}{
		{"stop at half", "person0(50) make up 50 of 100 commits.", aggregate(100, false, 50, 30, 20), 1, 50},
		{"stop after crossing half", "person0(50), person1(30) make up 80 of 101 commits.", aggregate(101, false, 50, 30, 21), 2, 80},
		{"top five below half", "person0(80), person1(80), person2(80), person3(80), person4(80) make up 400 of 1000 commits.", aggregate(1000, true, 80, 80, 80, 80, 80), 5, 400},
		{"complete below half", "person0(20), person1(10) make up 30 of 100 commits.", aggregate(100, false, 20, 10), 2, 30},
		{"empty", "No contributors make up 0 of 100 commits.", aggregate(100, false), 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			findings, _, err := Run(&checker.RawResults{ContributorAbsenceFactorResults: tt.data})
			if err != nil {
				t.Fatal(err)
			}
			f := findings[0]
			if f.Message != tt.message {
				t.Fatalf("message=%q, want %q", f.Message, tt.message)
			}
			for key, want := range map[string]int{DisplayedContributorsKey: tt.contributors, DisplayedCommitsKey: tt.commits, TotalCommitsKey: tt.data.TotalCommits} {
				if f.Values[key] != strconv.Itoa(want) {
					t.Fatalf("%s=%q, want %d", key, f.Values[key], want)
				}
			}
		})
	}
}
