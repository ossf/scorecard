// Copyright 2021 OpenSSF Scorecard Authors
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
	"os"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/finding"
)

func TestIsSupportedShellScriptFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		filename string
		expected bool
	}{
		{
			name:     "awk script with .sh extension",
			filename: "testdata/shell_file_awk_shebang.sh",
			expected: false,
		},
		{
			name:     "bash script with #!/bin/bash",
			filename: "testdata/shell_file_bash_shebang1.sh",
			expected: true,
		},
		{
			name:     "bash script with #!/usr/bin/bash",
			filename: "testdata/shell_file_bash_shebang2.sh",
			expected: true,
		},
		{
			name:     "bash script with #!/bin/env bash",
			filename: "testdata/shell_file_bash_shebang3.sh",
			expected: true,
		},
		{
			name:     "mksh script",
			filename: "testdata/shell_file_mksh_shebang.sh",
			expected: true,
		},
		{
			name:     "script with .sh extension but no shebang",
			filename: "testdata/shell_file_no_shebang.sh",
			expected: true,
		},
		{
			name:     "shell script with #!/bin/sh",
			filename: "testdata/shell_file_sh_shebang.sh",
			expected: true,
		},
		{
			name:     "zsn script with #!/bin/zsh",
			filename: "testdata/shell_file_zsh_shebang.sh",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.filename, func(t *testing.T) {
			t.Parallel()
			var content []byte
			var err error
			content, err = os.ReadFile(tt.filename)
			if err != nil {
				t.Errorf("cannot read file: %v", err)
			}
			result := isSupportedShellScriptFile(tt.filename, content)
			if result != tt.expected {
				t.Errorf("%v: Got (%v) expected (%v)", tt.name, result, tt.expected)
			}
		})
	}
}

func TestValidateShellFile(t *testing.T) {
	t.Parallel()
	filename := "testdata/script-invalid.sh"
	var content []byte
	var err error

	content, err = os.ReadFile(filename)
	if err != nil {
		t.Errorf("cannot read file: %v", err)
	}

	var r checker.PinningDependenciesData
	err = validateShellFile(filename, 0, 0, content, map[string]bool{}, &r)
	if err != nil {
		t.Errorf("error validating shell file: %v", err)
	}

	if r.ProcessingErrors == nil {
		t.Errorf("failed to register shell parsing error")
	}
}

func Test_isDotNetUnpinnedDownload(t *testing.T) {
	t.Parallel()
	type args struct {
		cmd []string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "nuget install",
			args: args{
				cmd: []string{"nuget", "install", "Newtonsoft.Json"},
			},
			want: true,
		},
		{
			name: "nuget.exe install",
			args: args{
				cmd: []string{"nuget.exe", "install", "Newtonsoft.Json"},
			},
			want: true,
		},
		{
			name: "nuget restore",
			args: args{
				cmd: []string{"nuget", "restore"},
			},
			want: true,
		},
		{
			name: "nuget.exe restore",
			args: args{
				cmd: []string{"nuget.exe", "restore"},
			},
			want: true,
		},
		{
			name: "msbuild restore",
			args: args{
				cmd: []string{"msbuild", "/t:restore"},
			},
			want: true,
		},
		{
			name: "msbuild.exe restore",
			args: args{
				cmd: []string{"msbuild.exe", "/t:restore"},
			},
			want: true,
		},
		{
			name: "nuget restore locked",
			args: args{
				cmd: []string{"nuget", "restore", "-LockedMode"},
			},
			want: false,
		},
		{
			name: "nuget.exe restore locked",
			args: args{
				cmd: []string{"nuget.exe", "restore", "-LockedMode"},
			},
			want: false,
		},
		{
			name: "msbuild restore locked",
			args: args{
				cmd: []string{"msbuild", "/t:restore", "/p:RestoreLockedMode=true"},
			},
			want: false,
		},
		{
			name: "msbuild.exe restore locked",
			args: args{
				cmd: []string{"msbuild.exe", "/t:restore", "/p:RestoreLockedMode=true"},
			},
			want: false,
		},
		{
			name: "dotnet restore",
			args: args{
				cmd: []string{"dotnet", "restore"},
			},
			want: true,
		},
		{
			name: "dotnet.exe restore",
			args: args{
				cmd: []string{"dotnet.exe", "restore"},
			},
			want: true,
		},
		{
			name: "dotnet restore locked",
			args: args{
				cmd: []string{"dotnet", "restore", "--locked-mode"},
			},
			want: false,
		},
		{
			name: "dotnet.exe restore locked",
			args: args{
				cmd: []string{"dotnet.exe", "restore", "--locked-mode"},
			},
			want: false,
		},
		{
			name: "nuget install with -Version",
			args: args{
				cmd: []string{"nuget", "install", "Newtonsoft.Json", "-Version", "2"},
			},
			want: false,
		},
		{
			name: "nuget.exe install with -Version",
			args: args{
				cmd: []string{"nuget.exe", "install", "Newtonsoft.Json", "-Version", "2"},
			},
			want: false,
		},
		{
			name: "nuget install with packages.config",
			args: args{
				cmd: []string{"nuget", "install", "config\\packages.config"},
			},
			want: false,
		},
		{
			name: "nuget.exe install with packages.config",
			args: args{
				cmd: []string{"nuget.exe", "install", "config\\packages.config"},
			},
			want: false,
		},
		{
			name: "dotnet add",
			args: args{
				cmd: []string{"dotnet", "add", "package", "Newtonsoft.Json"},
			},
			want: true,
		},
		{
			name: "dotnet.exe add",
			args: args{
				cmd: []string{"dotnet.exe", "add", "package", "Newtonsoft.Json"},
			},
			want: true,
		},
		{
			name: "dotnet add to project",
			args: args{
				cmd: []string{"dotnet", "add", "project1", "package", "Newtonsoft.Json"},
			},
			want: true,
		},
		{
			name: "dotnet.exe add to project",
			args: args{
				cmd: []string{"dotnet.exe", "add", "project1", "package", "Newtonsoft.Json"},
			},
			want: true,
		},
		{
			name: "dotnet add reference to project",
			args: args{
				cmd: []string{"dotnet", "add", "project1", "reference", "OtherProject"},
			},
			want: false,
		},
		{
			name: "dotnet.exe add reference to project",
			args: args{
				cmd: []string{"dotnet.exe", "add", "project1", "reference", "OtherProject"},
			},
			want: false,
		},
		{
			name: "dotnet build",
			args: args{
				cmd: []string{"dotnet", "build"},
			},
			want: false,
		},
		{
			name: "dotnet add with -v",
			args: args{
				cmd: []string{"dotnet", "add", "package", "Newtonsoft.Json", "-v", "2.0"},
			},
			want: false,
		},
		{
			name: "dotnet.exe add with -v",
			args: args{
				cmd: []string{"dotnet.exe", "add", "package", "Newtonsoft.Json", "-v", "2.0"},
			},
			want: false,
		},
		{
			name: "dotnet add to project with -v",
			args: args{
				cmd: []string{"dotnet", "add", "project1", "package", "Newtonsoft.Json", "-v", "2.0"},
			},
			want: false,
		},
		{
			name: "dotnet.exe add to project with -v",
			args: args{
				cmd: []string{"dotnet.exe", "add", "project1", "package", "Newtonsoft.Json", "-v", "2.0"},
			},
			want: false,
		},
		{
			name: "dotnet add reference to project with -v",
			args: args{
				cmd: []string{"dotnet", "add", "project1", "reference", "Newtonsoft.Json", "-v", "2.0"},
			},
			want: false,
		},
		{
			name: "dotnet.exe add reference to project with -v",
			args: args{
				cmd: []string{"dotnet.exe", "add", "project1", "reference", "Newtonsoft.Json", "-v", "2.0"},
			},
			want: false,
		},
		{
			name: "dotnet add with --version",
			args: args{
				cmd: []string{"dotnet", "add", "package", "Newtonsoft.Json", "--version", "2.0"},
			},
			want: false,
		},
		{
			name: "dotnet.exe add with --version",
			args: args{
				cmd: []string{"dotnet.exe", "add", "package", "Newtonsoft.Json", "--version", "2.0"},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := isNugetUnpinned(tt.args.cmd); got != tt.want {
				t.Errorf("isNugetUnpinnedDownload() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_isGoUnpinnedDownload(t *testing.T) {
	t.Parallel()
	type args struct {
		cmd []string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "go get",
			args: args{
				cmd: []string{"go", "get", "github.com/ossf/scorecard"},
			},
			want: true,
		},
		{
			name: "go get with -d -v",
			args: args{
				cmd: []string{"go", "get", "-d", "-v"},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := isGoUnpinnedDownload(tt.args.cmd); got != tt.want {
				t.Errorf("isGoUnpinnedDownload() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_isNpmDownload(t *testing.T) {
	t.Parallel()
	type args struct {
		cmd []string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "npm install",
			args: args{
				cmd: []string{"npm", "install"},
			},
			want: true,
		},
		{
			name: "npm ci",
			args: args{
				cmd: []string{"npm", "ci"},
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := isNpmDownload(tt.args.cmd); got != tt.want {
				t.Errorf("isNpmDownload() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_isNpmUnpinnedDownload(t *testing.T) {
	t.Parallel()
	type args struct {
		cmd []string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "npm install",
			args: args{
				cmd: []string{"npm", "install"},
			},
			want: true,
		},
		{
			name: "npm ci",
			args: args{
				cmd: []string{"npm", "ci"},
			},
			want: false,
		},
		{
			name: "npm install with github: prefix and valid hash",
			args: args{
				cmd: []string{"npm", "install", "github:nodeca/js-yaml#2cef47bebf60da141b78b085f3dea3b5733dcc12"},
			},
			want: false,
		},
		{
			name: "npm install with git: prefix and valid hash",
			args: args{
				cmd: []string{"npm", "install", "git:nodeca/js-yaml#2cef47bebf60da141b78b085f3dea3b5733dcc12"},
			},
			want: true,
		},
		{
			name: "npm install with git:// prefix and valid hash",
			args: args{
				cmd: []string{"npm", "install", "git://nodeca/js-yaml#2cef47bebf60da141b78b085f3dea3b5733dcc12"},
			},
			want: false,
		},
		{
			name: "npm install with http: prefix and valid hash",
			args: args{
				cmd: []string{"npm", "install", "http://nodeca/js-yaml#2cef47bebf60da141b78b085f3dea3b5733dcc12"},
			},
			want: true,
		},
		{
			name: "npm install with https: prefix and valid hash",
			args: args{
				cmd: []string{"npm", "install", "https://nodeca/js-yaml#2cef47bebf60da141b78b085f3dea3b5733dcc12"},
			},
			want: true,
		},
		{
			name: "npm install invalid github url (has too many hash characters)",
			args: args{
				cmd: []string{"npm", "install", "githu#b:n#odeca/js-yaml#2cef47bebf60da141b78b085f3dea3b5733dcc12"},
			},
			want: true,
		},
		{
			name: "npm install with wrong prefix (githu instead of github)",
			args: args{
				cmd: []string{"npm", "install", "githu:nodeca/js-yaml#2cef47bebf60da141b78b085f3dea3b5733dcc12"},
			},
			want: true,
		},
		{
			name: "npm install with wrong hash length",
			args: args{
				cmd: []string{"npm", "install", "githu:nodeca/js-yaml#2cef47bebf60d"},
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := isNpmUnpinnedDownload(tt.args.cmd); got != tt.want {
				t.Errorf("isNpmUnpinnedDownload() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_hasUnpinnedURLs(t *testing.T) {
	t.Parallel()
	type args struct {
		cmd []string
	}
	tests := []struct {
		name     string
		args     args
		expected bool
	}{
		{
			name: "Unpinned URL",
			args: args{
				cmd: []string{
					"curl",
					"-sSL",
					"https://dot.net/v1/dotnet-install.sh",
				},
			},
			expected: true,
		},
		{
			name: "GitHub content URL but no path",
			args: args{
				cmd: []string{
					"wget",
					"-0",
					"-",
					"https://raw.githubusercontent.com",
				},
			},
			expected: true,
		},
		{
			name: "GitHub content URL but no ref",
			args: args{
				cmd: []string{
					"wget",
					"-0",
					"-",
					"https://raw.githubusercontent.com/dotnet/install-scripts",
				},
			},
			expected: true,
		},
		{
			name: "Unpinned GitHub content URL",
			args: args{
				cmd: []string{
					"curl",
					"-sSL",
					"https://raw.githubusercontent.com/dotnet/install-scripts/main/src/dotnet-install.sh",
				},
			},
			expected: true,
		},
		{
			name: "Pinned GitHub content URL but invalid SHA",
			args: args{
				cmd: []string{
					"wget",
					"-0",
					"-",
					"https://raw.githubusercontent.com/dotnet/install-scripts/zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz/src/dotnet-install.sh",
				},
			},
			expected: true,
		},
		{
			name: "Pinned GitHub content URL but no file path",
			args: args{
				cmd: []string{
					"wget",
					"-0",
					"-",
					"https://raw.githubusercontent.com/dotnet/install-scripts/5b142a1e445a6f060d6430b661408989e9580b85",
				},
			},
			expected: true,
		},
		{
			name: "Pinned GitHub content URL",
			args: args{
				cmd: []string{
					"wget",
					"-0",
					"-",
					"https://raw.githubusercontent.com/dotnet/install-scripts/5b142a1e445a6f060d6430b661408989e9580b85/src/dotnet-install.sh",
				},
			},
			expected: false,
		},
		{
			name: "Pinned GitHub content URL but HTTP",
			args: args{
				cmd: []string{
					"wget",
					"-0",
					"-",
					"http://raw.githubusercontent.com/dotnet/install-scripts/5b142a1e445a6f060d6430b661408989e9580b85/src/dotnet-install.sh",
				},
			},
			expected: true,
		},
		{
			name: "Pinned GitHub URL but not raw content",
			args: args{
				cmd: []string{
					"wget",
					"-0",
					"-",
					"https://github.com/dotnet/install-scripts/blob/5b142a1e445a6f060d6430b661408989e9580b85/src/dotnet-install.sh",
				},
			},
			expected: true,
		},
		{
			name: "Single-quoted unpinned URL",
			args: args{
				cmd: []string{
					"curl",
					"--proto",
					"'=https'",
					"--tlsv1.2",
					"-sSf",
					"'https://raw.githubusercontent.com/rust-lang/rustup/main/rustup-init.sh'",
				},
			},
			expected: true,
		},
		{
			name: "Single-quoted pinned URL",
			args: args{
				cmd: []string{
					"curl",
					"--proto",
					"'=https'",
					"--tlsv1.2",
					"-sSf",
					"'https://raw.githubusercontent.com/rust-lang/rustup/f7935a8ad24a445629ceedb2cb706a4469e1e5b3/rustup-init.sh'",
				},
			},
			expected: false,
		},
		{
			name: "Double-quoted unpinned URL",
			args: args{
				cmd: []string{
					"curl",
					"--proto",
					"\"=https\"",
					"--tlsv1.2",
					"-sSf",
					"\"https://raw.githubusercontent.com/rust-lang/rustup/main/rustup-init.sh\"",
				},
			},
			expected: true,
		},
		{
			name: "Double-quoted pinned URL",
			args: args{
				cmd: []string{
					"curl",
					"--proto",
					"\"=https\"",
					"--tlsv1.2",
					"-sSf",
					"\"https://raw.githubusercontent.com/rust-lang/rustup/f7935a8ad24a445629ceedb2cb706a4469e1e5b3/rustup-init.sh\"",
				},
			},
			expected: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if actual := hasUnpinnedURLs(tt.args.cmd); actual != tt.expected {
				t.Errorf("hasUnpinnedURLs() = %v, expected %v for %v", actual, tt.expected, tt.name)
			}
		})
	}
}

func TestCollectUnpinnedPackageManagerDownload(t *testing.T) {
	t.Parallel()

	nugetRemediation := &finding.Remediation{
		Text: "pin your dependencies by either enabling central package management " +
			"(https://learn.microsoft.com/nuget/consume-packages/Central-Package-Management) " +
			"or using a lockfile (https://learn.microsoft.com/nuget/consume-packages/" +
			"package-references-in-project-files#locking-dependencies)",
	}

	tests := []struct {
		remediation *finding.Remediation
		name        string
		cmd         string
		depType     checker.DependencyUseType
		pinned      bool
		noDep       bool
	}{
		{
			name:    "go install pinned",
			cmd:     "go install example.com/tool@v1.2.3",
			depType: checker.DependencyUseTypeGoCommand,
			pinned:  true,
		},
		{
			name:    "go install unpinned",
			cmd:     "go install example.com/tool@latest",
			depType: checker.DependencyUseTypeGoCommand,
		},
		{
			name:    "pip install pinned",
			cmd:     "pip install --require-hashes -r requirements.txt",
			depType: checker.DependencyUseTypePipCommand,
			pinned:  true,
		},
		{
			name:    "pip install unpinned",
			cmd:     "pip install requests",
			depType: checker.DependencyUseTypePipCommand,
		},
		{
			name:    "npm ci pinned",
			cmd:     "npm ci",
			depType: checker.DependencyUseTypeNpmCommand,
			pinned:  true,
		},
		{
			name:    "npm install unpinned",
			cmd:     "npm install express",
			depType: checker.DependencyUseTypeNpmCommand,
		},
		{
			name:    "choco install pinned",
			cmd:     "choco install git --requirechecksums",
			depType: checker.DependencyUseTypeChocoCommand,
			pinned:  true,
		},
		{
			name:    "choco install unpinned",
			cmd:     "choco install git",
			depType: checker.DependencyUseTypeChocoCommand,
		},
		{
			name:    "dotnet add package pinned",
			cmd:     "dotnet add package Foo --version 1.0.0",
			depType: checker.DependencyUseTypeNugetCommand,
			pinned:  true,
		},
		{
			name:        "dotnet add package unpinned",
			cmd:         "dotnet add package Foo",
			depType:     checker.DependencyUseTypeNugetCommand,
			remediation: nugetRemediation,
		},
		{
			name:  "not a package manager",
			cmd:   "echo hello",
			noDep: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var r checker.PinningDependenciesData
			err := validateShellFile("script.sh", 0, 0, []byte(tt.cmd), map[string]bool{}, &r)
			if err != nil {
				t.Fatalf("validateShellFile: %v", err)
			}

			var want []checker.Dependency
			if !tt.noDep {
				pinned := tt.pinned
				want = []checker.Dependency{{
					Location: &checker.File{
						Path:      "script.sh",
						Type:      finding.FileTypeSource,
						Offset:    1,
						EndOffset: 1,
						Snippet:   tt.cmd,
					},
					Pinned:      &pinned,
					Type:        tt.depType,
					Remediation: tt.remediation,
				}}
			}
			if diff := cmp.Diff(want, r.Dependencies); diff != "" {
				t.Errorf("dependencies mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGetWgetOutputFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		wantFile string
		cmd      []string
		wantOK   bool
	}{
		{
			name:     "short -O with separate argument",
			cmd:      []string{"wget", "-O", "install.sh", "https://example.com/dl"},
			wantFile: "install.sh",
			wantOK:   true,
		},
		{
			name:     "short -O with attached filename",
			cmd:      []string{"wget", "-Oinstall.sh", "https://example.com/dl"},
			wantFile: "install.sh",
			wantOK:   true,
		},
		{
			name:     "long --output-document with separate argument",
			cmd:      []string{"wget", "--output-document", "install.sh", "https://example.com/dl"},
			wantFile: "install.sh",
			wantOK:   true,
		},
		{
			name:     "long --output-document= with equals",
			cmd:      []string{"wget", "--output-document=install.sh", "https://example.com/dl"},
			wantFile: "install.sh",
			wantOK:   true,
		},
		{
			name:     "lowercase -o log file falls back to URL basename",
			cmd:      []string{"wget", "-o", "/tmp/wget.log", "https://example.com/install.sh"},
			wantFile: "install.sh",
			wantOK:   true,
		},
		{
			name:     "no output flag uses URL basename",
			cmd:      []string{"wget", "https://example.com/install.sh"},
			wantFile: "install.sh",
			wantOK:   true,
		},
		{
			name:     "combined short flags with separate argument",
			cmd:      []string{"wget", "-qO", "install.sh", "https://example.com/dl"},
			wantFile: "install.sh",
			wantOK:   true,
		},
		{
			name:     "combined short flags with attached filename",
			cmd:      []string{"wget", "-qOinstall.sh", "https://example.com/dl"},
			wantFile: "install.sh",
			wantOK:   true,
		},
		{
			name:     "combined log option is not output document",
			cmd:      []string{"wget", "-qoO.log", "https://example.com/install.sh"},
			wantFile: "install.sh",
			wantOK:   true,
		},
		{
			name: "attached stdout",
			cmd:  []string{"wget", "-O-", "https://example.com/install.sh"},
		},
		{
			name: "separate stdout",
			cmd:  []string{"wget", "-O", "-", "https://example.com/install.sh"},
		},
		{
			name: "combined stdout",
			cmd:  []string{"wget", "-qO-", "https://example.com/install.sh"},
		},
		{
			name: "long stdout",
			cmd:  []string{"wget", "--output-document=-", "https://example.com/install.sh"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok, err := getWgetOutputFile(tt.cmd)
			if err != nil {
				t.Fatalf("getWgetOutputFile() unexpected error: %v", err)
			}
			if ok != tt.wantOK || got != tt.wantFile {
				t.Errorf("getWgetOutputFile() = (%q, %v), want (%q, %v)", got, ok, tt.wantFile, tt.wantOK)
			}
		})
	}
}

func TestWgetDownloadThenExecute(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		script string
	}{
		{
			name:   "short -O with space",
			script: "wget -O install.sh https://example.com/dl\nbash install.sh\n",
		},
		{
			name:   "short -O attached",
			script: "wget -Oinstall.sh https://example.com/dl\nbash install.sh\n",
		},
		{
			name:   "long --output-document with space",
			script: "wget --output-document install.sh https://example.com/dl\nbash install.sh\n",
		},
		{
			name:   "long --output-document= with equals",
			script: "wget --output-document=install.sh https://example.com/dl\nbash install.sh\n",
		},
		{
			name:   "combined short flags",
			script: "wget -qO install.sh https://example.com/dl\nbash install.sh\n",
		},
		{
			name:   "lowercase -o log file does not mask downloaded script",
			script: "wget -o /tmp/wget.log https://example.com/install.sh\nbash install.sh\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var r checker.PinningDependenciesData
			if err := validateShellFile("script.sh", 0, 0, []byte(tt.script), map[string]bool{}, &r); err != nil {
				t.Fatalf("validateShellFile() error = %v", err)
			}
			if len(r.Dependencies) != 1 {
				t.Fatalf("got %d dependencies, want 1: %+v", len(r.Dependencies), r.Dependencies)
			}
			if r.Dependencies[0].Type != checker.DependencyUseTypeDownloadThenRun {
				t.Errorf("got type %v, want %v", r.Dependencies[0].Type, checker.DependencyUseTypeDownloadThenRun)
			}
		})
	}
}

func TestWgetStdoutReportedOnce(t *testing.T) {
	t.Parallel()

	for _, output := range []string{"-O-", "-O -", "-qO-", "-qO -", "--output-document=-", "--output-document -"} {
		t.Run(output, func(t *testing.T) {
			t.Parallel()
			script := "wget " + output + " https://example.com/install.sh | bash -\n"
			var r checker.PinningDependenciesData
			if err := validateShellFile("script.sh", 0, 0, []byte(script), map[string]bool{}, &r); err != nil {
				t.Fatalf("validateShellFile() error = %v", err)
			}
			if len(r.Dependencies) != 1 {
				t.Fatalf("got %d dependencies, want 1: %+v", len(r.Dependencies), r.Dependencies)
			}
		})
	}
}
