// Copyright 2026 OpenSSF Scorecard Authors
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

package scorecard

import (
	"testing"

	"go.uber.org/mock/gomock"

	"github.com/ossf/scorecard/v5/checker"
	mockrepo "github.com/ossf/scorecard/v5/clients/mockclients"
	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/internal/checknames"
	proberegistration "github.com/ossf/scorecard/v5/internal/probes"
	"github.com/ossf/scorecard/v5/probes/archived"
)

const (
	testErrorProbe           = "testErrorProbe"
	testOKProbe              = "testOKProbe"
	testNeedsMaintainedProbe = "testNeedsMaintainedProbe"
)

// needsMaintainedRan records whether testNeedsMaintainedProbe was run.
var needsMaintainedRan bool

func init() {
	proberegistration.MustRegisterIndependent(testErrorProbe,
		func(*checker.CheckRequest) ([]finding.Finding, string, error) {
			return nil, testErrorProbe, errCollect
		})
	proberegistration.MustRegisterIndependent(testOKProbe,
		func(*checker.CheckRequest) ([]finding.Finding, string, error) {
			return []finding.Finding{{Probe: testOKProbe, Outcome: finding.OutcomeTrue}}, testOKProbe, nil
		})
	proberegistration.MustRegister(testNeedsMaintainedProbe,
		func(*checker.RawResults) ([]finding.Finding, string, error) {
			needsMaintainedRan = true
			return []finding.Finding{{Probe: testNeedsMaintainedProbe, Outcome: finding.OutcomeFalse}},
				testNeedsMaintainedProbe, nil
		},
		[]checknames.CheckName{checknames.Maintained})
}

func findingFor(findings []finding.Finding, probe string) (finding.Finding, bool) {
	for _, f := range findings {
		if f.Probe == probe {
			return f, true
		}
	}
	return finding.Finding{}, false
}

func TestRunEnabledProbes_ProbeError(t *testing.T) {
	t.Parallel()
	var ret Result
	req := &checker.CheckRequest{}
	if err := runEnabledProbes(req, []string{testErrorProbe, testOKProbe}, &ret); err != nil {
		t.Fatalf("runEnabledProbes: %v", err)
	}
	if len(ret.Findings) != 2 {
		t.Fatalf("got %d findings, want 2: %v", len(ret.Findings), ret.Findings)
	}
	if f, ok := findingFor(ret.Findings, testErrorProbe); !ok || f.Outcome != finding.OutcomeError {
		t.Errorf("failing probe finding = %+v, want outcome %s", f, finding.OutcomeError)
	}
	if f, ok := findingFor(ret.Findings, testOKProbe); !ok || f.Outcome != finding.OutcomeTrue {
		t.Errorf("other probe finding = %+v, want outcome %s", f, finding.OutcomeTrue)
	}
}

func TestRunEnabledProbes_RawDataError(t *testing.T) {
	t.Parallel()
	needsMaintainedRan = false
	ctrl := gomock.NewController(t)
	mockRepoClient := mockrepo.NewMockRepoClient(ctrl)
	mockRepoClient.EXPECT().IsArchived().Return(false, nil)
	mockRepoClient.EXPECT().ListCommits().Return(nil, errCollect)

	var ret Result
	req := &checker.CheckRequest{RepoClient: mockRepoClient}
	probes := []string{archived.Probe, testNeedsMaintainedProbe, testOKProbe}
	if err := runEnabledProbes(req, probes, &ret); err != nil {
		t.Fatalf("runEnabledProbes: %v", err)
	}
	if needsMaintainedRan {
		t.Error("probe ran although its raw data failed to collect")
	}
	if len(ret.Findings) != len(probes) {
		t.Fatalf("got %d findings, want %d: %v", len(ret.Findings), len(probes), ret.Findings)
	}
	for _, name := range []string{archived.Probe, testNeedsMaintainedProbe} {
		f, ok := findingFor(ret.Findings, name)
		if !ok || f.Outcome != finding.OutcomeError {
			t.Errorf("%s finding = %+v, want outcome %s", name, f, finding.OutcomeError)
		}
	}
	if f, ok := findingFor(ret.Findings, testOKProbe); !ok || f.Outcome != finding.OutcomeTrue {
		t.Errorf("independent probe finding = %+v, want outcome %s", f, finding.OutcomeTrue)
	}
}
