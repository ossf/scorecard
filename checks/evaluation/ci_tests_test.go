// Copyright 2022 OpenSSF Scorecard Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package evaluation

import (
	"testing"

	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/probes/testsRunInCI"
	scut "github.com/ossf/scorecard/v5/utests"
)

// Tip: If you add new findings to this test, else
// add a unit test to the probes with the same findings.
func TestCITests(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		findings []finding.Finding
		result   scut.TestReturn
	}{
		{
			name: "Has CI tests. 1 tested out of 1 merged",
			findings: []finding.Finding{
				{
					Outcome:  finding.OutcomeTrue,
					Probe:    "testsRunInCI",
					Message:  "CI test found: pr: 1, context: e2e",
					Location: &finding.Location{Type: 4},
				},
			},
			result: scut.TestReturn{
				Score:         10,
				NumberOfDebug: 1,
			},
		},
		{
			name: "Has CI tests. 3 tested out of 4 merged",
			findings: []finding.Finding{
				{
					Outcome:  finding.OutcomeTrue,
					Probe:    "testsRunInCI",
					Message:  "CI test found: pr: 1, context: e2e",
					Location: &finding.Location{Type: 4},
				},
				{
					Outcome:  finding.OutcomeTrue,
					Probe:    "testsRunInCI",
					Message:  "CI test found: pr: 1, context: e2e",
					Location: &finding.Location{Type: 4},
				},
				{
					Outcome:  finding.OutcomeTrue,
					Probe:    "testsRunInCI",
					Message:  "CI test found: pr: 1, context: e2e",
					Location: &finding.Location{Type: 4},
				},
				{
					Outcome:  finding.OutcomeFalse,
					Probe:    "testsRunInCI",
					Message:  "CI test found: pr: 1, context: e2e",
					Location: &finding.Location{Type: 4},
				},
			},
			result: scut.TestReturn{
				Score:         7,
				NumberOfDebug: 4,
			},
		},
		{
			name: "Tests debugging",
			findings: []finding.Finding{
				{
					Outcome:  finding.OutcomeFalse,
					Probe:    "testsRunInCI",
					Message:  "merged PR 1 without CI test at HEAD: 1",
					Location: &finding.Location{Type: 4},
				},
				{
					Outcome:  finding.OutcomeFalse,
					Probe:    "testsRunInCI",
					Message:  "merged PR 1 without CI test at HEAD: 1",
					Location: &finding.Location{Type: 4},
				},
				{
					Outcome:  finding.OutcomeFalse,
					Probe:    "testsRunInCI",
					Message:  "merged PR 1 without CI test at HEAD: 1",
					Location: &finding.Location{Type: 4},
				},
			},
			result: scut.TestReturn{
				NumberOfDebug: 3,
				Score:         0,
			},
		},
		{
			name: "Has CI tests on commits without merged PRs. 2 tested out of 3",
			findings: []finding.Finding{
				{
					Outcome:  finding.OutcomeTrue,
					Probe:    "testsRunInCI",
					Message:  "CI test found: commit: abc123, context: github-actions",
					Location: &finding.Location{Type: 4},
					Values:   map[string]string{testsRunInCI.RevisionTypeKey: testsRunInCI.RevisionTypeCommit},
				},
				{
					Outcome:  finding.OutcomeTrue,
					Probe:    "testsRunInCI",
					Message:  "CI test found: commit: def456, context: github-actions",
					Location: &finding.Location{Type: 4},
					Values:   map[string]string{testsRunInCI.RevisionTypeKey: testsRunInCI.RevisionTypeCommit},
				},
				{
					Outcome: finding.OutcomeFalse,
					Probe:   "testsRunInCI",
					Message: "commit ghi789 without CI test",
					Values:  map[string]string{testsRunInCI.RevisionTypeKey: testsRunInCI.RevisionTypeCommit},
				},
			},
			result: scut.TestReturn{
				Score:         6,
				NumberOfDebug: 3,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dl := scut.TestDetailLogger{}
			got := CITests(tt.name, tt.findings, &dl)
			scut.ValidateTestReturn(t, tt.name, &tt.result, &got, &dl)
		})
	}
}

func TestCITestsCommitFallbackReason(t *testing.T) {
	t.Parallel()
	dl := scut.TestDetailLogger{}
	findings := []finding.Finding{
		{
			Outcome: finding.OutcomeTrue,
			Probe:   testsRunInCI.Probe,
			Message: "CI test found: commit: c1, context: github-actions",
			Values:  map[string]string{testsRunInCI.RevisionTypeKey: testsRunInCI.RevisionTypeCommit},
		},
		{
			Outcome: finding.OutcomeFalse,
			Probe:   testsRunInCI.Probe,
			Message: "commit c2 without CI test",
			Values:  map[string]string{testsRunInCI.RevisionTypeKey: testsRunInCI.RevisionTypeCommit},
		},
	}
	got := CITests(CheckCITests, findings, &dl)
	wantReason := "1 out of 2 commits checked by a CI test -- score normalized to 5"
	if got.Reason != wantReason {
		t.Errorf("CITests() reason = %q, want %q", got.Reason, wantReason)
	}
	if got.Score != 5 {
		t.Errorf("CITests() score = %d, want 5", got.Score)
	}
}
