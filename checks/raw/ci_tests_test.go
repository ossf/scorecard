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

package raw

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"go.uber.org/mock/gomock"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	mockrepo "github.com/ossf/scorecard/v5/clients/mockclients"
)

func TestCITests(t *testing.T) {
	t.Parallel()

	merged := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	gaRun := []clients.CheckRun{
		{
			Status:     "completed",
			Conclusion: "success",
			App:        clients.CheckRunApp{Slug: "github-actions"},
		},
	}
	ciStatus := []clients.Status{
		{
			State:   "success",
			Context: "ci/test",
		},
	}
	errAPI := errors.New("api failed")

	sortCIInfo := cmpopts.SortSlices(func(a, b checker.RevisionCIInfo) bool {
		return a.HeadSHA < b.HeadSHA
	})

	tests := []struct {
		expect  func(m *mockrepo.MockRepoClient)
		name    string
		want    checker.CITestData
		wantErr bool
	}{
		{
			name: "merged PRs skip unmerged commits",
			expect: func(m *mockrepo.MockRepoClient) {
				m.EXPECT().ListCommits().Return([]clients.Commit{
					{
						SHA: "c1",
						AssociatedMergeRequest: clients.PullRequest{
							Number:   1,
							HeadSHA:  "head-1",
							MergedAt: merged,
						},
					},
					{SHA: "c2"},
				}, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("head-1").Return(gaRun, nil).Times(1)
				m.EXPECT().ListStatuses("head-1").Return(nil, nil).Times(1)
			},
			want: checker.CITestData{
				CIInfo: []checker.RevisionCIInfo{
					{
						HeadSHA:           "head-1",
						CheckRuns:         gaRun,
						PullRequestNumber: 1,
					},
				},
			},
		},
		{
			name: "falls back to commits when no merged PRs exist and commits have check runs",
			expect: func(m *mockrepo.MockRepoClient) {
				m.EXPECT().ListCommits().Return([]clients.Commit{
					{SHA: "c1"},
					{SHA: "c2"},
					{SHA: "c3"},
				}, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c1").Return(gaRun, nil).Times(1)
				m.EXPECT().ListStatuses("c1").Return(nil, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c2").Return(gaRun, nil).Times(1)
				m.EXPECT().ListStatuses("c2").Return(nil, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c3").Return(nil, nil).Times(1)
				m.EXPECT().ListStatuses("c3").Return(nil, nil).Times(1)
			},
			want: checker.CITestData{
				CIInfo: []checker.RevisionCIInfo{
					{HeadSHA: "c1", CheckRuns: gaRun},
					{HeadSHA: "c2", CheckRuns: gaRun},
					{HeadSHA: "c3"},
				},
			},
		},
		{
			name: "falls back to commits when no merged PRs exist and commits have statuses",
			expect: func(m *mockrepo.MockRepoClient) {
				m.EXPECT().ListCommits().Return([]clients.Commit{
					{SHA: "c1"},
				}, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c1").Return(nil, nil).Times(1)
				m.EXPECT().ListStatuses("c1").Return(ciStatus, nil).Times(1)
			},
			want: checker.CITestData{
				CIInfo: []checker.RevisionCIInfo{
					{HeadSHA: "c1", Statuses: ciStatus},
				},
			},
		},
		{
			name: "returns empty when no merged PRs exist and no commits have CI",
			expect: func(m *mockrepo.MockRepoClient) {
				m.EXPECT().ListCommits().Return([]clients.Commit{
					{SHA: "c1"},
					{SHA: "c2"},
				}, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c1").Return(nil, nil).Times(1)
				m.EXPECT().ListStatuses("c1").Return(nil, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c2").Return(nil, nil).Times(1)
				m.EXPECT().ListStatuses("c2").Return(nil, nil).Times(1)
			},
			want: checker.CITestData{
				CIInfo: []checker.RevisionCIInfo{},
			},
		},
		{
			name: "skips empty and duplicate commit SHAs in fallback",
			expect: func(m *mockrepo.MockRepoClient) {
				m.EXPECT().ListCommits().Return([]clients.Commit{
					{SHA: ""},
					{SHA: "c1"},
					{SHA: "c1"},
				}, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c1").Return(gaRun, nil).Times(1)
				m.EXPECT().ListStatuses("c1").Return(nil, nil).Times(1)
			},
			want: checker.CITestData{
				CIInfo: []checker.RevisionCIInfo{
					{HeadSHA: "c1", CheckRuns: gaRun},
				},
			},
		},
		{
			name: "returns empty when fallback check runs and statuses are both unsupported",
			expect: func(m *mockrepo.MockRepoClient) {
				m.EXPECT().ListCommits().Return([]clients.Commit{
					{SHA: "c1"},
					{SHA: "c2"},
				}, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c1").Return(nil, clients.ErrUnsupportedFeature).Times(1)
				m.EXPECT().ListStatuses("c1").Return(nil, clients.ErrUnsupportedFeature).Times(1)
			},
			want: checker.CITestData{
				CIInfo: []checker.RevisionCIInfo{},
			},
		},
		{
			name: "continues with statuses when fallback ListCheckRunsForRef is unsupported",
			expect: func(m *mockrepo.MockRepoClient) {
				m.EXPECT().ListCommits().Return([]clients.Commit{
					{SHA: "c1"},
					{SHA: "c2"},
				}, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c1").Return(nil, clients.ErrUnsupportedFeature).Times(1)
				m.EXPECT().ListStatuses("c1").Return(ciStatus, nil).Times(1)
				m.EXPECT().ListStatuses("c2").Return(nil, nil).Times(1)
			},
			want: checker.CITestData{
				CIInfo: []checker.RevisionCIInfo{
					{HeadSHA: "c1", Statuses: ciStatus},
					{HeadSHA: "c2"},
				},
			},
		},
		{
			name: "returns error when fallback ListCheckRunsForRef fails",
			expect: func(m *mockrepo.MockRepoClient) {
				m.EXPECT().ListCommits().Return([]clients.Commit{{SHA: "c1"}}, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c1").Return(nil, errAPI).Times(1)
			},
			wantErr: true,
		},
		{
			name: "returns error when fallback ListStatuses fails",
			expect: func(m *mockrepo.MockRepoClient) {
				m.EXPECT().ListCommits().Return([]clients.Commit{{SHA: "c1"}}, nil).Times(1)
				m.EXPECT().ListCheckRunsForRef("c1").Return(nil, nil).Times(1)
				m.EXPECT().ListStatuses("c1").Return(nil, errAPI).Times(1)
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			mockClient := mockrepo.NewMockRepoClient(ctrl)
			tt.expect(mockClient)

			got, err := CITests(mockClient)
			if (err != nil) != tt.wantErr {
				t.Fatalf("CITests() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if diff := cmp.Diff(tt.want, got, sortCIInfo); diff != "" {
				t.Errorf("CITests() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
