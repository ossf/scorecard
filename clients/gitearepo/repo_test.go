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

package gitearepo

import (
	"testing"

	"github.com/ossf/scorecard/v5/clients"
)

func TestMakeGiteaRepo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		uri     string
		wantURI string
		wantErr bool
	}{
		{
			name:    "codeberg https",
			uri:     "https://codeberg.org/forgejo/forgejo",
			wantURI: "codeberg.org/forgejo/forgejo",
		},
		{
			name:    "codeberg without scheme",
			uri:     "codeberg.org/forgejo/forgejo.git",
			wantURI: "codeberg.org/forgejo/forgejo",
		},
		{
			name:    "missing repo",
			uri:     "https://codeberg.org/forgejo",
			wantErr: true,
		},
		{
			name:    "empty",
			uri:     "",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo, err := MakeGiteaRepo(tt.uri)
			if (err != nil) != tt.wantErr {
				t.Fatalf("MakeGiteaRepo(%q) error = %v, wantErr %v", tt.uri, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if got := repo.URI(); got != tt.wantURI {
				t.Errorf("URI() = %q, want %q", got, tt.wantURI)
			}
			if got := repo.Type(); got != clients.RepoTypeGitea {
				t.Errorf("Type() = %q, want %q", got, clients.RepoTypeGitea)
			}
			if err := repo.IsValid(); err != nil {
				t.Errorf("IsValid() unexpected error: %v", err)
			}
		})
	}
}

func TestHasGiteaHost(t *testing.T) {
	t.Setenv("GITEA_HOST", "git.example.com")
	t.Setenv("FORGEJO_HOST", "forge.example.org")

	cases := []struct {
		uri  string
		want bool
	}{
		{"https://codeberg.org/owner/repo", true},
		{"codeberg.org/owner/repo", true},
		{"https://git.example.com/owner/repo", true},
		{"https://forge.example.org/owner/repo", true},
		{"https://github.com/owner/repo", false},
		{"", false},
	}

	for _, tc := range cases {
		if got := HasGiteaHost(tc.uri); got != tc.want {
			t.Errorf("HasGiteaHost(%q) = %v, want %v", tc.uri, got, tc.want)
		}
	}
}
