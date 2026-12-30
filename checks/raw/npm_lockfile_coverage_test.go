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
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNpmCoverageMissingPackages(t *testing.T) {
	t.Parallel()

	for _, version := range []string{"2", "3"} {
		t.Run("v"+version, func(t *testing.T) {
			t.Parallel()

			for _, suffix := range []string{"", `,"packages":null`} {
				content := []byte(`{"lockfileVersion":` + version + suffix + `}`)
				_, err := verifyNpmLockFile(content)
				if !errors.Is(err, errNpmLockfileMissingPackages) {
					t.Errorf("verifyNpmLockFile(%s): got %v, want %v",
						content, err, errNpmLockfileMissingPackages)
				}
			}
		})
	}
}

func TestNpmCoverageIntegrityMissingSeparator(t *testing.T) {
	t.Parallel()

	if validNpmIntegrity("sha256") {
		t.Error("integrity token without a separator must be rejected")
	}

	valid := "sha256-" + strings.Repeat("A", 43) + "="
	if !validNpmIntegrity("invalidtoken " + valid) {
		t.Error("an invalid token must not hide a valid integrity token")
	}
}

func TestNpmCoverageManifestComparisonErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		wantErr  error
		name     string
		manifest string
		lockfile string
		wantText string
	}{
		{
			name:     "malformed lockfile",
			manifest: `{}`,
			lockfile: `{"lockfileVersion":`,
			wantText: "parse npm lockfile:",
		},
		{
			name:     "malformed manifest",
			manifest: `{"dependencies":`,
			lockfile: `{"lockfileVersion":3,"packages":{}}`,
			wantText: "parse npm manifest:",
		},
		{
			name:     "v2 missing packages",
			manifest: `{}`,
			lockfile: `{"lockfileVersion":2}`,
			wantErr:  errNpmLockfileMissingPackages,
		},
		{
			name:     "v3 missing packages",
			manifest: `{}`,
			lockfile: `{"lockfileVersion":3}`,
			wantErr:  errNpmLockfileMissingPackages,
		},
		{
			name:     "unsupported version",
			manifest: `{}`,
			lockfile: `{"lockfileVersion":99}`,
			wantErr:  errNpmLockfileUnsupportedVersion,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := missingNpmLockDependencies(
				[]byte(tt.manifest), []byte(tt.lockfile),
			)
			if err == nil {
				t.Fatal("expected an error")
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Errorf("got %v, want wrapped %v", err, tt.wantErr)
			}
			if tt.wantText != "" && !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("error %q must contain %q", err, tt.wantText)
			}
		})
	}
}

func TestNpmCoverageProjectMalformedLockfile(t *testing.T) {
	t.Parallel()

	_, err := missingNpmProjectDependencies(
		[]byte(`{"lockfileVersion":`), ".", nil,
	)
	if err == nil || !strings.Contains(err.Error(), "parse npm lockfile:") {
		t.Fatalf("expected a lockfile parsing error, got %v", err)
	}
}

func TestNpmCoverageWorkspaceForms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		manifest  string
		errorText string
	}{
		{
			name:     "array",
			manifest: `{"workspaces":["packages/*"]}`,
		},
		{
			name:     "object",
			manifest: `{"workspaces":{"packages":["packages/*"]}}`,
		},
		{
			name:     "normalized pattern",
			manifest: `{"workspaces":["./packages/*/"]}`,
		},
		{
			name:      "invalid workspace type",
			manifest:  `{"workspaces":17}`,
			errorText: "parse npm workspaces:",
		},
		{
			name:      "invalid object packages",
			manifest:  `{"workspaces":{"packages":17}}`,
			errorText: "parse npm workspaces:",
		},
		{
			name:      "negated pattern",
			manifest:  `{"workspaces":["!packages/private"]}`,
			errorText: "negated workspace pattern",
		},
		{
			name:      "invalid glob",
			manifest:  `{"workspaces":["["]}`,
			errorText: "parse workspace pattern",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			projectDir := t.TempDir()
			manifests := map[string][]byte{
				projectDir: []byte(tt.manifest),
				filepath.Join(projectDir, "packages", "a"): []byte(`{}`),
			}

			got, err := npmDeclaredWorkspacePaths(projectDir, manifests)
			if tt.errorText != "" {
				if err == nil || !strings.Contains(err.Error(), tt.errorText) {
					t.Fatalf("expected error containing %q, got %v",
						tt.errorText, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"packages/a"}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("workspaces = %v, want %v", got, want)
			}
		})
	}
}

func TestNpmCoverageWorkspaceExclusions(t *testing.T) {
	t.Parallel()

	projectDir := filepath.Join(t.TempDir(), "project")
	manifests := map[string][]byte{
		projectDir: []byte(`{"workspaces":["**"]}`),
		filepath.Join(projectDir, "packages", "a"):                           []byte(`{}`),
		filepath.Join(projectDir, "node_modules", "installed"):               []byte(`{}`),
		filepath.Join(projectDir, "packages", "a", "node_modules", "nested"): []byte(`{}`),
		filepath.Join(projectDir, "..", "outside"):                           []byte(`{}`),
	}

	got, err := npmDeclaredWorkspacePaths(projectDir, manifests)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"packages/a"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("workspaces = %v, want %v", got, want)
	}
}
