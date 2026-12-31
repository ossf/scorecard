// Copyright 2023 OpenSSF Scorecard Authors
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

package contributorsFromOrgOrCompany

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/finding"
	"github.com/ossf/scorecard/v5/probes/internal/utils/test"
	"github.com/ossf/scorecard/v5/probes/internal/utils/uerror"
)

type User struct {
	Login            string
	Companies        []string
	Organizations    []User
	NumContributions int
	ID               int64
	IsBot            bool
}

func Test_Run(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name     string
		raw      *checker.RawResults
		outcomes []finding.Outcome
		texts    []string
		err      error
	}{
		{
			name: "Nil raw results returns error",
			raw:  nil,
			err:  uerror.ErrNil,
		}, {
			name: "No users returns OutcomeFalse",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeFalse,
			},
			texts: []string{
				"Project does not have contributors.",
			},
		}, {
			name: "Single user with both companies and organizations only counts once",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Companies: []string{"comp1", "comp2"},
							Organizations: []clients.User{
								{
									Login:            "Login",
									Companies:        []string{"comp3", "comp4"}, // These should not be included
									NumContributions: 10,
								},
							},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
			},
			texts: []string{
				"comp1 contributor org/company found",
			},
		}, {
			name: "User with only organizations is included",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Organizations: []clients.User{
								{
									Login:            "Login",
									NumContributions: 10,
								},
							},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
			},
			texts: []string{
				"Login contributor org/company found",
			},
		}, {
			name: "User with only companies is included",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Companies:        []string{"comp1"},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
			},
			texts: []string{
				"comp1 contributor org/company found",
			},
		}, {
			name: "User at contribution threshold boundary of 4 is excluded",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Companies:        []string{"comp1"},
							NumContributions: 4,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeFalse,
			},
			texts: []string{
				"No companies/organizations have contributed to the project.",
			},
		}, {
			name: "User at contribution threshold boundary of 5 is included",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Companies:        []string{"comp1"},
							NumContributions: 5,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
			},
			texts: []string{
				"comp1 contributor org/company found",
			},
		}, {
			name: "Test multiple users",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Companies: []string{"comp1", "comp2"},
							Organizations: []clients.User{
								{
									Login:            "Login1",
									NumContributions: 10,
								},
							},
							NumContributions: 10,
						},
						{
							Companies: []string{"comp3", "comp4"},
							Organizations: []clients.User{
								{
									Login:            "Login2",
									NumContributions: 10,
								},
							},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
				finding.OutcomeTrue,
			},
			texts: []string{
				"comp1 contributor org/company found",
				"comp3 contributor org/company found",
			},
		}, {
			name: "Test multiple users where one user has insufficient contributions.",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Companies: []string{"comp1", "comp2"},
							Organizations: []clients.User{
								{
									Login:            "Login1",
									NumContributions: 10,
								},
							},
							NumContributions: 10,
						},
						{
							Companies: []string{"comp3", "comp4"},
							Organizations: []clients.User{
								{
									Login:            "Login2",
									NumContributions: 10,
								},
							},
							NumContributions: 2,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
			},
			texts: []string{
				"comp1 contributor org/company found",
			},
		}, {
			name: "Multiple users in the same organization only count once",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Organizations:    []clients.User{{Login: "org1"}},
							NumContributions: 10,
						},
						{
							Organizations:    []clients.User{{Login: "org1"}},
							NumContributions: 10,
						},
						{
							Companies:        []string{"org1"},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
			},
			texts: []string{
				"org1 contributor org/company found",
			},
		}, {
			name: "Case-insensitive matching between organizations and companies",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Organizations:    []clients.User{{Login: "Google"}},
							NumContributions: 10,
						},
						{
							Companies:        []string{"google"},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
			},
			texts: []string{
				"Google contributor org/company found",
			},
		}, {
			name: "Duplicate user logins are merged into a single contributor",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Login:            "alice",
							Organizations:    []clients.User{{Login: "org1"}},
							NumContributions: 10,
						},
						{
							Login:            "Alice",
							Organizations:    []clients.User{{Login: "org2"}},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
			},
			texts: []string{
				"org1 contributor org/company found",
			},
		}, {
			name: "Hall constraint caps matching below min(users, entities)",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Organizations:    []clients.User{{Login: "org1"}},
							NumContributions: 10,
						},
						{
							Organizations:    []clients.User{{Login: "org1"}},
							NumContributions: 10,
						},
						{
							Organizations: []clients.User{
								{Login: "org1"},
								{Login: "org2"},
								{Login: "org3"},
							},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
				finding.OutcomeTrue,
			},
			texts: []string{
				"org1 contributor org/company found",
				"org2 contributor org/company found",
			},
		}, {
			name: "Multi-step augmenting path finds maximum matching",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Organizations: []clients.User{
								{Login: "org1"},
								{Login: "org2"},
							},
							NumContributions: 10,
						},
						{
							Organizations: []clients.User{
								{Login: "org2"},
								{Login: "org3"},
							},
							NumContributions: 10,
						},
						{
							Organizations: []clients.User{
								{Login: "org3"},
								{Login: "org4"},
							},
							NumContributions: 10,
						},
						{
							Organizations: []clients.User{
								{Login: "org1"},
							},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
				finding.OutcomeTrue,
				finding.OutcomeTrue,
				finding.OutcomeTrue,
			},
			texts: []string{
				"org1 contributor org/company found",
				"org2 contributor org/company found",
				"org3 contributor org/company found",
				"org4 contributor org/company found",
			},
		}, {
			name: "Non-qualifying contributor does not affect qualifying display name",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Organizations:    []clients.User{{Login: "Google"}},
							NumContributions: 1,
						},
						{
							Companies:        []string{"google"},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeTrue,
			},
			texts: []string{
				"google contributor org/company found",
			},
		}, {
			name: "Empty organization and company names are ignored",
			raw: &checker.RawResults{
				ContributorsResults: checker.ContributorsData{
					Users: []clients.User{
						{
							Companies:        []string{""},
							Organizations:    []clients.User{{Login: ""}},
							NumContributions: 10,
						},
					},
				},
			},
			outcomes: []finding.Outcome{
				finding.OutcomeFalse,
			},
			texts: []string{
				"No companies/organizations have contributed to the project.",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			findings, s, err := Run(tt.raw)
			if !cmp.Equal(tt.err, err, cmpopts.EquateErrors()) {
				t.Errorf("mismatch (-want +got):\n%s", cmp.Diff(tt.err, err, cmpopts.EquateErrors()))
			}
			if tt.err != nil {
				return
			}

			if diff := cmp.Diff(Probe, s); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
			test.AssertOutcomes(t, findings, tt.outcomes)

			if tt.texts != nil {
				gotTexts := make([]string, len(findings))
				for i := range findings {
					gotTexts[i] = findings[i].Message
				}
				if diff := cmp.Diff(tt.texts, gotTexts); diff != "" {
					t.Errorf("finding texts mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}
