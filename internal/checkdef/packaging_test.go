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

package checkdef

import (
	"errors"
	"reflect"
	"testing"

	"go.uber.org/mock/gomock"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/checks/raw/github"
	"github.com/ossf/scorecard/v5/checks/raw/gitlab"
	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/clients/azuredevopsrepo"
	"github.com/ossf/scorecard/v5/clients/githubrepo"
	"github.com/ossf/scorecard/v5/clients/gitlabrepo"
	mockrepo "github.com/ossf/scorecard/v5/clients/mockclients"
)

func funcPointer(f func(*checker.CheckRequest) (checker.PackagingData, error)) uintptr {
	if f == nil {
		return 0
	}
	return reflect.ValueOf(f).Pointer()
}

// The collector comes from the client's forge entry, and matches what
// the client-type switch chose before.
func TestPackagingCollector(t *testing.T) {
	t.Parallel()
	tests := []struct {
		client clients.RepoClient
		want   func(*checker.CheckRequest) (checker.PackagingData, error)
		name   string
	}{
		{name: "GitHub", client: &githubrepo.Client{}, want: github.Packaging},
		{name: "GitLab", client: &gitlabrepo.Client{}, want: gitlab.Packaging},
		{name: "Azure DevOps", client: &azuredevopsrepo.Client{}},
		{name: "other client", client: mockrepo.NewMockRepoClient(gomock.NewController(t))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, want := funcPointer(packagingCollector(tt.client)), funcPointer(tt.want); got != want {
				t.Errorf("packagingCollector() = %#x, want %#x", got, want)
			}
		})
	}
}

// A client whose forge names no collector gets no data and no error by
// default, and an error in probe mode, as before.
func TestCollectPackagingWithoutCollector(t *testing.T) {
	t.Parallel()
	req := &checker.CheckRequest{RepoClient: &azuredevopsrepo.Client{}}

	data, err := collectPackaging(req)
	if err != nil || len(data.Packages) != 0 {
		t.Errorf("collectPackaging() = %+v, %v; want no data and no error", data, err)
	}
	if _, err := collectPackagingProbeMode(req); !errors.Is(err, errPackagingProbeModeClient) {
		t.Errorf("collectPackagingProbeMode() error = %v, want %v", err, errPackagingProbeModeClient)
	}
}
