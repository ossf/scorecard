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
	"os"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/internal/checksupport"
)

// testDecl declares checks A and B on GitHub and local. B runs on GitHub
// with documented gaps.
func testDecl() checksupport.Declarations {
	return checksupport.Declarations{
		{
			RepoType: clients.RepoTypeGitHub,
			Status:   map[string]checksupport.Status{"A": checksupport.Runs, "B": checksupport.RunsWithGaps},
			Gaps:     map[string]string{"B": "B misses things.\n"},
		},
		{
			RepoType: clients.RepoTypeLocal,
			Status:   map[string]checksupport.Status{"A": checksupport.NotApplicable, "B": checksupport.NotSupported},
		},
	}
}

// readme wraps table lines in the table markers and some prose.
func readme(lines ...string) string {
	return "# Title\n\n" + TableBegin + "\n" + strings.Join(lines, "\n") + "\n" + TableEnd + "\n\nMore.\n"
}

const (
	oldHeader = "Name | Description | Risk Level | Token Required | GitLab Support | Note"
	oldSep    = "---- | ----------- | ---------- | -------------- | -------------- | --- |"
	newHeader = "Name | Description | Risk Level | Token Required | GitHub | local | Note"
	newSep    = "---- | ----------- | ---------- | -------------- | --- | --- | --- |"
	rowA      = "[A](docs/checks.md#a)   | Is `a\\|b` set?  | High  | PAT, GITHUB_TOKEN   | runs | not applicable |"
	rowB      = "[B](docs/checks.md#b)   | Does B?  | Low | PAT | [runs with documented gaps](docs/checks.md#b-gaps-on-github) | " +
		"not supported | needs a maintainer PAT"
	oldRowB = "[B](docs/checks.md#b)   | Does B?  | Low | PAT | Validating | needs a maintainer PAT"
)

func TestUpdateSupportTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr string
	}{
		{
			name: "replaces the GitLab column and keeps the other cells",
			in: readme(
				oldHeader,
				oldSep,
				"[A](docs/checks.md#a)   | Is `a\\|b` set?  | High  | PAT, GITHUB_TOKEN   | Supported |",
				oldRowB,
			),
			want: readme(newHeader, newSep, rowA, rowB),
		},
		{
			name: "row ending after the status column",
			in:   readme(oldHeader, oldSep, "[A](docs/checks.md#a) | A? | High | PAT |   Supported", oldRowB),
			want: readme(newHeader, newSep, "[A](docs/checks.md#a) | A? | High | PAT | runs | not applicable", rowB),
		},
		{
			name: "generated table is unchanged",
			in:   readme(newHeader, newSep, rowA, rowB),
			want: readme(newHeader, newSep, rowA, rowB),
		},
		{
			name: "hand-edited cell is regenerated",
			in:   readme(newHeader, newSep, strings.Replace(rowA, "not applicable", "runs", 1), rowB),
			want: readme(newHeader, newSep, rowA, rowB),
		},
		{
			name: "CRLF line endings",
			in:   strings.ReplaceAll(readme(oldHeader, oldSep, "A | A? | High | PAT | Supported |", oldRowB), "\n", "\r\n"),
			want: strings.ReplaceAll(readme(newHeader, newSep, "A | A? | High | PAT | runs | not applicable |", rowB), "\n", "\r\n"),
		},
		{
			name:    "row for a check with no declaration",
			in:      readme(newHeader, newSep, rowA, rowB, "C | C? | Low | PAT | runs | runs |"),
			wantErr: "README check table: line 8 is a row for C, which has no declaration",
		},
		{
			name:    "declared check with no row",
			in:      readme(newHeader, newSep, rowA),
			wantErr: "README check table: declared check B has no row",
		},
		{
			name:    "repeated row",
			in:      readme(newHeader, newSep, rowA, rowB, rowA),
			wantErr: "README check table: line 8 repeats the row for A",
		},
		{
			name:    "row with too few cells",
			in:      readme(newHeader, newSep, rowA, "B | B? | Low | PAT | runs"),
			wantErr: "README check table: line 7 has 5 cells, want at least 6",
		},
		{
			name:    "no markers",
			in:      strings.Join([]string{newHeader, newSep, rowA, rowB}, "\n"),
			wantErr: "README check table: want one " + TableBegin + " line followed by one " + TableEnd + " line",
		},
		{
			name:    "end marker first",
			in:      TableEnd + "\n" + TableBegin + "\n" + strings.Join([]string{newHeader, newSep, rowA, rowB}, "\n"),
			wantErr: "README check table: want one " + TableBegin + " line followed by one " + TableEnd + " line",
		},
		{
			name:    "repeated end marker",
			in:      TableEnd + "\n" + readme(newHeader, newSep, rowA, rowB),
			wantErr: "README check table: line 9 repeats " + TableEnd,
		},
		{
			name:    "no Note column",
			in:      readme("Name | Description | Risk Level | Token Required | GitHub | local", newSep, rowA, rowB),
			wantErr: "README check table: line 4: header has no Note column",
		},
		{
			name:    "unexpected first columns",
			in:      readme("Check | Description | Risk Level | Token Required | Note", newSep, rowA, rowB),
			wantErr: "README check table: line 4: header columns must start with Name, Description, Risk Level, Token Required",
		},
		{
			name:    "no rows",
			in:      readme(),
			wantErr: "README check table: no header and separator rows between lines 3 and 5",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := UpdateSupportTable([]byte(tt.in), testDecl())
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("UpdateSupportTable error = %v, want %q", err, tt.wantErr)
				}
				if !errors.Is(err, errTable) {
					t.Errorf("error %v does not wrap errTable", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("UpdateSupportTable: %v", err)
			}
			if diff := cmp.Diff(tt.want, string(got)); diff != "" {
				t.Errorf("UpdateSupportTable (-want +got):\n%s", diff)
			}
			if errs := CheckSupportTable(got, testDecl()); len(errs) > 0 {
				t.Errorf("CheckSupportTable on the generated table: %v", errs)
			}
		})
	}
}

func TestCheckSupportTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "generated table",
			in:   readme(newHeader, newSep, rowA, rowB),
		},
		{
			name: "hand-edited cell",
			in:   readme(newHeader, newSep, strings.Replace(rowA, "not applicable", "runs", 1), rowB),
			want: []string{
				`README check table is out of date; run make generate-docs: A on local is "runs", want "not applicable"`,
			},
		},
		{
			name: "gap link removed",
			in: readme(newHeader, newSep, rowA,
				strings.Replace(rowB, "[runs with documented gaps](docs/checks.md#b-gaps-on-github)", "runs with documented gaps", 1)),
			want: []string{
				`README check table is out of date; run make generate-docs: B on GitHub is "runs with documented gaps", ` +
					`want "[runs with documented gaps](docs/checks.md#b-gaps-on-github)"`,
			},
		},
		{
			name: "old GitLab column",
			in:   readme(oldHeader, oldSep, "A | A? | High | PAT | Supported |", oldRowB),
			want: []string{
				`README check table is out of date; run make generate-docs: status columns are ["GitLab Support"], ` +
					`want ["GitHub" "local"]`,
			},
		},
		{
			name: "columns out of order",
			in:   readme(strings.Replace(newHeader, "GitHub | local", "local | GitHub", 1), newSep, rowA, rowB),
			want: []string{
				`README check table is out of date; run make generate-docs: status columns are ["local" "GitHub"], ` +
					`want ["GitHub" "local"]`,
			},
		},
		{
			name: "missing and undeclared rows",
			in:   readme(newHeader, newSep, rowA, "C | C? | Low | PAT | runs | runs |"),
			want: []string{
				"README check table: line 7 is a row for C, which has no declaration",
				"README check table: declared check B has no row",
			},
		},
		{
			name: "separator without trailing pipe",
			in:   readme(newHeader, strings.TrimSuffix(newSep, " |"), rowA, rowB),
		},
		{
			name: "aligned hand-written separator",
			in:   readme(newHeader, strings.Replace(newSep, "| ---------- |", "| :--------: |", 1), rowA, rowB),
		},
		{
			name: "status separator emptied",
			in:   readme(newHeader, "---- | ----------- | ---------- | -------------- | --- |  | --- |", rowA, rowB),
			want: []string{
				`README check table is out of date; run make generate-docs: line 5: the separator above local is "", want "---"`,
			},
		},
		{
			name: "separator cell missing",
			in:   readme(newHeader, "---- | ----------- | ---------- | -------------- | --- | --- |", rowA, rowB),
			want: []string{
				"README check table: line 5, the separator row, has 6 cells, want 7 to match the header",
			},
		},
		{
			name: "hand-written separator not a delimiter",
			in:   readme(newHeader, strings.Replace(newSep, "| ---------- |", "| == == |", 1), rowA, rowB),
			want: []string{
				`README check table: line 5: the separator above Risk Level is "== ==", want dashes with optional colons`,
			},
		},
		{
			name: "no markers",
			in:   newHeader + "\n" + newSep + "\n" + rowA + "\n" + rowB + "\n",
			want: []string{
				"README check table: want one " + TableBegin + " line followed by one " + TableEnd + " line",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, err := range CheckSupportTable([]byte(tt.in), testDecl()) {
				got = append(got, err.Error())
				if !errors.Is(err, ErrTableDrift) && !errors.Is(err, errTable) {
					t.Errorf("error %v wraps neither ErrTableDrift nor errTable", err)
				}
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("CheckSupportTable (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRepositoryReadme checks the repository's README against the
// declarations, and that a hand-edited GitLab cell fails naming the check
// and type.
func TestRepositoryReadme(t *testing.T) {
	t.Parallel()
	in, err := os.ReadFile("../../../README.md")
	if err != nil {
		t.Fatalf("reading README.md: %v", err)
	}
	d := checksupport.Default()
	if errs := CheckSupportTable(in, d); len(errs) > 0 {
		t.Errorf("README.md differs from the declarations: %v", errs)
	}
	out, err := UpdateSupportTable(in, d)
	if err != nil {
		t.Fatalf("UpdateSupportTable: %v", err)
	}
	if diff := cmp.Diff(string(in), string(out)); diff != "" {
		t.Errorf("UpdateSupportTable changed README.md (-want +got):\n%s", diff)
	}

	const license = "| runs | [runs with documented gaps](docs/checks.md#license-gaps-on-gitlab) | [runs with documented gaps](docs/checks.md#license-gaps-on-gitea) | runs | runs |"
	if !strings.Contains(string(in), license) {
		t.Fatalf("README.md has no License status cells %q", license)
	}
	edited := strings.Replace(string(in), license, "| runs | Validating | [runs with documented gaps](docs/checks.md#license-gaps-on-gitea) | runs | runs |", 1)
	want := []string{
		`README check table is out of date; run make generate-docs: License on GitLab is "Validating", ` +
			`want "[runs with documented gaps](docs/checks.md#license-gaps-on-gitlab)"`,
	}
	var got []string
	for _, err := range CheckSupportTable([]byte(edited), d) {
		got = append(got, err.Error())
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("CheckSupportTable on an edited README (-want +got):\n%s", diff)
	}
}

func TestGapAnchor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		check    string
		repoType clients.RepoType
		want     string
	}{
		{check: "License", repoType: clients.RepoTypeGitLab, want: "license-gaps-on-gitlab"},
		{check: "CII-Best-Practices", repoType: clients.RepoTypeGitLab, want: "cii-best-practices-gaps-on-gitlab"},
		{check: "SAST", repoType: clients.RepoTypeAzureDevOps, want: "sast-gaps-on-azure-devops"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()
			if got := GapAnchor(tt.check, tt.repoType); got != tt.want {
				t.Errorf("GapAnchor(%s, %s) = %q, want %q", tt.check, tt.repoType, got, tt.want)
			}
		})
	}
}

func TestSupportSection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		check   string
		want    string
		wantErr bool
	}{
		{
			name:  "no gaps",
			check: "A",
			want:  "**Repository type support**\n- GitHub: runs\n- local: not applicable\n",
		},
		{
			name:  "gap text under its heading",
			check: "B",
			want: "**Repository type support**\n" +
				"- GitHub: [runs with documented gaps](#b-gaps-on-github)\n" +
				"- local: not supported\n" +
				"\n### B gaps on GitHub\n\nB misses things.\n",
		},
		{
			name:    "undeclared check",
			check:   "C",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := SupportSection(testDecl(), tt.check)
			if (err != nil) != tt.wantErr {
				t.Fatalf("SupportSection(%s) error = %v, wantErr %v", tt.check, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("SupportSection(%s) = %q, want %q", tt.check, got, tt.want)
			}
		})
	}
}
