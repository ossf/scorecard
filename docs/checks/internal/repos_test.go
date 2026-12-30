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

package internal

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ossf/scorecard/v5/internal/checksupport"
)

func TestReposValue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		check string
		want  string
	}{
		{check: "SBOM", want: "GitHub, GitLab, Gitea"},
		{check: "SAST", want: "GitHub, Azure DevOps, local"},
		{check: "License", want: "GitHub, GitLab, Gitea, Azure DevOps, local"},
		{check: "Webhooks", want: "GitHub"},
		{check: "Not-A-Check", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.check, func(t *testing.T) {
			t.Parallel()
			if got := ReposValue(checksupport.Default(), tt.check); got != tt.want {
				t.Errorf("ReposValue(%s) = %q, want %q", tt.check, got, tt.want)
			}
		})
	}
}

func TestUpdateRepos(t *testing.T) {
	t.Parallel()
	value := func(check string) string {
		return map[string]string{"A": "GitHub", "B": "GitHub, local", "C": ""}[check]
	}
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{
			name: "rewrites only repos lines",
			in: "# header\nchecks:\n  A:\n    risk: High\n    repos: GitLab\n    description: |\n" +
				"      repos: in a description\n  B:\n    repos: Gitlab   \n    tags: x\n",
			want: "# header\nchecks:\n  A:\n    risk: High\n    repos: GitHub\n    description: |\n" +
				"      repos: in a description\n  B:\n    repos: GitHub, local\n    tags: x\n",
		},
		{
			name: "keeps CRLF line endings and a missing final newline",
			in:   "checks:\r\n  A:\r\n    repos: GitLab\r\n  B:\r\n    repos: x",
			want: "checks:\r\n  A:\r\n    repos: GitHub\r\n  B:\r\n    repos: GitHub, local",
		},
		{
			name: "check that runs nowhere",
			in:   "checks:\n  C:\n    repos: GitHub\n",
			want: "checks:\n  C:\n    repos:\n",
		},
		{
			name:    "check without a repos line",
			in:      "checks:\n  A:\n    risk: High\n  B:\n    repos: GitHub\n",
			wantErr: true,
		},
		{
			name:    "check with two repos lines",
			in:      "checks:\n  A:\n    repos: GitHub\n    repos: GitHub\n",
			wantErr: true,
		},
		{
			name:    "repos line outside a check",
			in:      "checks:\n    repos: GitHub\n",
			wantErr: true,
		},
		{
			name:    "no checks",
			in:      "checks: {}\n",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := UpdateRepos([]byte(tt.in), value)
			if tt.wantErr {
				if !errors.Is(err, errReposLine) {
					t.Errorf("UpdateRepos error = %v, want errReposLine", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("UpdateRepos: %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("UpdateRepos (-want +got):\n%s", diff)
			}
		})
	}
}

// TestChecksYAMLReposCurrent requires the embedded checks.yaml to hold the
// repos: lines the declarations generate.
func TestChecksYAMLReposCurrent(t *testing.T) {
	t.Parallel()
	d := checksupport.Default()
	got, err := UpdateRepos(checksYAML, func(check string) string { return ReposValue(d, check) })
	if err != nil {
		t.Fatalf("UpdateRepos: %v", err)
	}
	if diff := cmp.Diff(string(checksYAML), string(got)); diff != "" {
		t.Errorf("checks.yaml repos: lines are out of date; run make generate-docs (-have +want):\n%s", diff)
	}
}
