// Copyright 2024 OpenSSF Scorecard Authors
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
	"testing"

	"github.com/google/go-cmp/cmp"
	"go.uber.org/mock/gomock"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	mockrepo "github.com/ossf/scorecard/v5/clients/mockclients"
	"github.com/ossf/scorecard/v5/finding"
	scut "github.com/ossf/scorecard/v5/utests"
)

func TestReSBOMFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		filename string
		want     bool
	}{
		{name: "CycloneDX JSON", filename: "sbom.cdx.json", want: true},
		{name: "CycloneDX XML", filename: "sbom.cdx.xml", want: true},
		{name: "SPDX tag-value", filename: "sbom.spdx", want: true},
		{name: "SPDX JSON", filename: "sbom.spdx.json", want: true},
		{name: "SPDX XML", filename: "sbom.spdx.xml", want: true},
		{name: "SPDX YAML", filename: "sbom.spdx.yaml", want: true},
		{name: "SPDX YML", filename: "sbom.spdx.yml", want: true},
		{name: "SPDX RDF", filename: "sbom.spdx.rdf", want: true},
		{name: "SPDX RDF XML", filename: "sbom.spdx.rdf.xml", want: true},
		{name: "CMake template", filename: "sbom.cdx.json.in", want: false},
		{name: "detached signature", filename: "app.cdx.json.sig", want: false},
		{name: "JSON Lines", filename: "app.cdx.jsonl", want: false},
		// Compressed and spreadsheet SBOMs are intentionally out of scope:
		// neither appears in the SBOM Everywhere table linked from docs/checks.md.
		{name: "gzip-compressed SPDX JSON", filename: "a.spdx.json.gz", want: false},
		{name: "gzip-compressed CycloneDX JSON", filename: "a.cdx.json.gz", want: false},
		{name: "zip-compressed CycloneDX JSON", filename: "a.cdx.json.zip", want: false},
		{name: "SPDX XLS", filename: "a.spdx.xls", want: false},
		{name: "SPDX XLSX", filename: "a.spdx.xlsx", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := reSBOMFile.MatchString(tt.filename); got != tt.want {
				t.Errorf("reSBOMFile.MatchString(%q) = %v, want %v", tt.filename, got, tt.want)
			}
		})
	}
}

func TestSbom(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		releases []clients.Release
		files    []string
		err      error
		expected checker.SBOMData
	}{
		{
			name: "With Sbom in release artifacts",
			releases: []clients.Release{
				{
					Assets: []clients.ReleaseAsset{
						{
							Name: "test-sbom.cdx.json",
							URL:  "https://this.url",
						},
					},
				},
			},
			files: []string{},
			expected: checker.SBOMData{
				SBOMFiles: []checker.SBOM{
					{
						Name: "test-sbom.cdx.json",
						File: checker.File{
							Type: finding.FileTypeURL,
							Path: "https://this.url",
						},
					},
				},
			},
			err: nil,
		},
		{
			name: "Ignores signature artifact before Sbom in release",
			releases: []clients.Release{
				{
					Assets: []clients.ReleaseAsset{
						{
							Name: "test-sbom.cdx.json.sig",
							URL:  "https://this.signature",
						},
						{
							Name: "test-sbom.cdx.json",
							URL:  "https://this.url",
						},
					},
				},
			},
			files: []string{},
			expected: checker.SBOMData{
				SBOMFiles: []checker.SBOM{
					{
						Name: "test-sbom.cdx.json",
						File: checker.File{
							Type: finding.FileTypeURL,
							Path: "https://this.url",
						},
					},
				},
			},
			err: nil,
		},
		{
			name:     "With Sbom in source",
			releases: []clients.Release{},
			files:    []string{"test-sbom.spdx.json"},
			err:      nil,
			expected: checker.SBOMData{
				SBOMFiles: []checker.SBOM{
					{
						Name: "test-sbom.spdx.json",
						File: checker.File{
							Type: finding.FileTypeSource,
							Path: "test-sbom.spdx.json",
						},
					},
				},
			},
		},
		{
			name:     "Without SBOM",
			releases: []clients.Release{},
			files:    []string{},
			expected: checker.SBOMData{},
			err:      nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			mockRepo := mockrepo.NewMockRepoClient(ctrl)

			mockRepo.EXPECT().ListReleases().DoAndReturn(
				func() ([]clients.Release, error) {
					if tt.err != nil {
						return nil, tt.err
					}
					return tt.releases, tt.err
				},
			).MaxTimes(1)

			mockRepo.EXPECT().ListFiles(gomock.Any()).DoAndReturn(func(predicate func(string) (bool, error)) ([]string, error) {
				return tt.files, nil
			}).AnyTimes()

			dl := scut.TestDetailLogger{}
			req := checker.CheckRequest{
				RepoClient: mockRepo,
				Ctx:        t.Context(),
				Dlogger:    &dl,
			}
			res, err := SBOM(&req)
			if tt.err != nil {
				if err == nil {
					t.Fatalf("Expected error %v, got nil", tt.err)
				}
			}

			if !cmp.Equal(res, tt.expected) {
				t.Errorf("Expected %v, got %v for %v", tt.expected, res, tt.name)
			}
		})
	}
}
