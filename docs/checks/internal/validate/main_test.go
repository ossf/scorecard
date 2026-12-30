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

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	docs "github.com/ossf/scorecard/v5/docs/checks"
	"github.com/ossf/scorecard/v5/internal/checkdef"
	"github.com/ossf/scorecard/v5/internal/checksupport"
)

// fakeDoc documents checks with the given repos: values.
type fakeDoc map[string]string

func (f fakeDoc) GetCheck(name string) (docs.CheckDoc, error) {
	return fakeCheck{name: name, repos: f[name]}, nil
}

func (f fakeDoc) GetChecks() []docs.CheckDoc {
	var ret []docs.CheckDoc
	for name, repos := range f {
		ret = append(ret, fakeCheck{name: name, repos: repos})
	}
	return ret
}

func (f fakeDoc) CheckExists(name string) bool {
	_, ok := f[name]
	return ok
}

type fakeCheck struct {
	docs.CheckDoc
	name  string
	repos string
}

func (c fakeCheck) GetName() string { return c.name }

func (c fakeCheck) GetSupportedRepoTypes() []string {
	l := strings.Split(c.repos, ",")
	for i := range l {
		l[i] = strings.TrimSpace(l[i])
	}
	return l
}

func TestValidateSupport(t *testing.T) {
	t.Parallel()
	current, err := docs.Read()
	if err != nil {
		t.Fatalf("docs.Read: %v", err)
	}
	badADO := checksupport.Default()
	for i := range badADO {
		if badADO[i].RepoType == "Azure DevOps" {
			badADO[i].Status["Signed-Releases"] = checksupport.Runs
		}
	}
	tests := []struct {
		doc  docs.Doc
		name string
		decl checksupport.Declarations
		want []string
	}{
		{
			name: "checks.yaml and the declarations",
			doc:  current,
			decl: checksupport.Default(),
		},
		{
			name: "repos lists a type where the check does not run",
			doc:  fakeDoc{"SBOM": "GitHub, Gitlab, Gitea", "Webhooks": "GitHub", "SAST": "GitHub, Azure DevOps, local"},
			decl: checksupport.Default(),
			want: []string{
				"checks.yaml repos: line is out of date; run make generate-docs: SBOM runs on GitLab, " +
					"which repos: does not list",
				"checks.yaml repos: line is out of date; run make generate-docs: SBOM does not run on Gitlab, " +
					"which repos: lists",
			},
		},
		{
			name: "repos out of order",
			doc:  fakeDoc{"SAST": "local, GitHub, Azure DevOps"},
			decl: checksupport.Default(),
			want: []string{
				`checks.yaml repos: line is out of date; run make generate-docs: SAST repos: is ` +
					`"local, GitHub, Azure DevOps", want "GitHub, Azure DevOps, local"`,
			},
		},
		{
			name: "check runs on a type without a capability it needs",
			doc:  fakeDoc{"Signed-Releases": "GitHub, Gitea, Azure DevOps"},
			decl: badADO,
			want: []string{
				"invalid check support declaration: Signed-Releases has status \"runs\" on Azure DevOps but needs " +
					"release assets, which Azure DevOps does not declare",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, err := range validateSupport(tt.doc, tt.decl, checkdef.Needs()) {
				got = append(got, err.Error())
				if strings.HasPrefix(err.Error(), "checks.yaml") && !errors.Is(err, errReposDrift) {
					t.Errorf("error %v does not wrap errReposDrift", err)
				}
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("validateSupport (-want +got):\n%s", diff)
			}
		})
	}
}
