// Copyright 2020 OpenSSF Scorecard Authors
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
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.uber.org/mock/gomock"

	"github.com/ossf/scorecard/v5/checker"
	"github.com/ossf/scorecard/v5/clients"
	mockrepo "github.com/ossf/scorecard/v5/clients/mockclients"
	"github.com/ossf/scorecard/v5/internal/fuzzers"
)

// Test_checkOSSFuzz is a test function for checkOSSFuzz.
func Test_checkOSSFuzz(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name        string
		want        bool
		response    clients.SearchResponse
		wantErr     bool
		wantFuzzErr bool
	}{
		{
			name:     "Test_checkOSSFuzz failure",
			want:     false,
			response: clients.SearchResponse{},
			wantErr:  false,
		},
		{
			name: "Test_checkOSSFuzz success",
			want: true,
			response: clients.SearchResponse{
				Hits: 1,
			},
			wantErr: false,
		},
		{
			name:    "error",
			want:    false,
			wantErr: true,
		},
		{
			name:        "Test_checkOSSFuzz fuzz error",
			want:        false,
			wantFuzzErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)

			mockFuzz := mockrepo.NewMockRepoClient(ctrl)
			mockFuzz.EXPECT().URI().Return("github.com/ossf/scorecard").AnyTimes()
			mockFuzz.EXPECT().Search(gomock.Any()).
				DoAndReturn(func(q clients.SearchRequest) (clients.SearchResponse, error) {
					if tt.wantErr {
						return clients.SearchResponse{}, errors.New("error")
					}
					return tt.response, nil
				}).AnyTimes()

			req := checker.CheckRequest{
				RepoClient:  mockFuzz,
				OssFuzzRepo: mockFuzz,
			}
			if tt.wantFuzzErr {
				req.OssFuzzRepo = nil
			}

			got, err := checkOSSFuzz(&req)

			if (err != nil) != tt.wantErr {
				t.Errorf("checkOSSFuzz() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("checkOSSFuzz() = %v, want %v for %v", got, tt.want, tt.name)
			}
		})
	}
}

// Test_checkCFLite is a test function for checkCFLite.
func Test_checkCFLite(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name        string
		want        bool
		wantErr     bool
		fileName    []string
		fileContent string
	}{
		{
			name:        "Test_checkCFLite success",
			want:        false,
			wantErr:     false,
			fileName:    []string{"docker-compose.yml"},
			fileContent: `# .clusterfuzzlite/Dockerfile`,
		},
		{
			name:     "Test_checkCFLite failure",
			want:     false,
			wantErr:  true,
			fileName: []string{"docker-compose.yml"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			mockFuzz := mockrepo.NewMockRepoClient(ctrl)
			mockFuzz.EXPECT().ListFiles(gomock.Any()).Return(tt.fileName, nil).AnyTimes()
			mockFuzz.EXPECT().GetFileReader(gomock.Any()).DoAndReturn(func(f string) (io.ReadCloser, error) {
				if tt.wantErr {
					return nil, errors.New("error")
				}
				return io.NopCloser(strings.NewReader(tt.fileContent)), nil
			}).AnyTimes()
			req := checker.CheckRequest{
				RepoClient: mockFuzz,
			}
			got, err := checkCFLite(&req)
			if (err != nil) != tt.wantErr {
				t.Errorf("checkCFLite() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("checkCFLite() = %v, want %v for test %v", got, tt.want, tt.name)
			}
		})
	}
}

func Test_fuzzFileAndFuncMatchPattern(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name              string
		expectedFileMatch bool
		expectedFuncMatch bool
		lang              clients.LanguageName
		fileName          string
		fileContent       string
		wantErr           bool
	}{
		{
			name:              "Test_fuzzFuncRegex file success & func success",
			expectedFileMatch: true,
			expectedFuncMatch: true,
			lang:              clients.LanguageName("go"),
			fileName:          "FOOoo_fOOff_BaRRR_test.go",
			fileContent:       `func FuzzSomething (fOo_bAR_1234 *testing.F)`,
			wantErr:           false,
		},
		{
			name:              "Test_fuzzFuncRegex file success & func failure",
			expectedFileMatch: true,
			expectedFuncMatch: false,
			lang:              clients.LanguageName("go"),
			fileName:          "a_unit_test.go",
			fileContent:       `func TestSomethingUnitTest (t *testing.T)`,
			wantErr:           true,
		},
		{
			name:              "Test_fuzzFuncRegex file failure & func failure",
			expectedFileMatch: false,
			expectedFuncMatch: false,
			lang:              clients.LanguageName("go"),
			fileName:          "not_a_fuzz_test_file.go",
			fileContent:       `func main (t *testing.T)`,
			wantErr:           true,
		},
		{
			name:              "Test_fuzzFuncRegex not a support language",
			expectedFileMatch: false,
			expectedFuncMatch: false,
			lang:              clients.LanguageName("not_a_supported_one"),
			fileName:          "a_fuzz_test.php",
			fileContent:       `function function-not-supported (foo)`,
			wantErr:           true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			langSpecs, ok := languageFuzzSpecs[tt.lang]
			if !ok && !tt.wantErr {
				t.Errorf("retrieve supported language error")
			}
			var fileMatched, found bool
			for i := range langSpecs {
				spec := &langSpecs[i]
				r := regexp.MustCompile(spec.funcPattern)
				for _, fileMatchPattern := range spec.filePatterns {
					fileMatch, err := path.Match(fileMatchPattern, tt.fileName)
					if err != nil && !tt.wantErr {
						t.Errorf("path.Match error = %v for %v", err, tt.name)
					}
					fileMatched = fileMatched || fileMatch
					found = found || r.MatchString(tt.fileContent)
				}
			}
			if (fileMatched != tt.expectedFileMatch) && !tt.wantErr {
				t.Errorf("fileMatch = %v, want %v for %v", fileMatched, tt.expectedFileMatch, tt.name)
			}
			if (found != tt.expectedFuncMatch) && !tt.wantErr {
				t.Errorf("found = %v, want %v for %v", found, tt.expectedFuncMatch, tt.name)
			}
		})
	}
}

func Test_checkFuzzFunc(t *testing.T) {
	t.Parallel()
	//nolint:govet
	tests := []struct {
		name        string
		want        bool
		wantErr     bool
		langs       []clients.Language
		fileName    []string
		fileContent string
		wantTools   []string
	}{
		{
			name:    "Test_checkFuzzFunc failure",
			want:    false,
			wantErr: false,
			fileName: []string{
				"foo_test.go",
				"main.go",
			},
			langs: []clients.Language{
				{
					Name:     clients.Go,
					NumLines: 100,
				},
			},
			fileContent: "func TestFoo (t *testing.T)",
		},
		{
			name:     "Erlang QuickCheck",
			want:     true,
			fileName: []string{"erlang-eqc.hs"},
			langs: []clients.Language{
				{
					Name:     clients.Erlang,
					NumLines: 50,
				},
			},
			fileContent: "-include_lib(\"eqc/include/eqc.hrl\").",
		},
		{
			name:     "Erlang Proper",
			want:     true,
			fileName: []string{"erlang-proper.hs"},
			langs: []clients.Language{
				{
					Name:     clients.Erlang,
					NumLines: 50,
				},
			},
			fileContent: "-include_lib(\"proper/include/proper.hrl\").",
		},
		{
			name:     "Erlang with no property-based testing",
			want:     false,
			fileName: []string{"erlang-ct.erl"},
			langs: []clients.Language{
				{
					Name:     clients.Erlang,
					NumLines: 50,
				},
			},
			fileContent: "-include_lib(\"common_test/include/ct.hrl\").",
		},
		{
			name:     "Haskell QuickCheck",
			want:     true,
			fileName: []string{"ModuleSpec.hs"},
			langs: []clients.Language{
				{
					Name:     clients.Haskell,
					NumLines: 50,
				},
			},
			fileContent: "import Test.QuickCheck",
		},
		{
			name:     "Haskell Hedgehog",
			want:     true,
			fileName: []string{"TestSpec.hs"},
			langs: []clients.Language{
				{
					Name:     clients.Haskell,
					NumLines: 50,
				},
			},
			fileContent: "import Test.Hedgehog",
		},
		{
			name:     "Haskell Validity",
			want:     true,
			fileName: []string{"validity_test.hs"},
			langs: []clients.Language{
				{
					Name:     clients.Haskell,
					NumLines: 50,
				},
			},
			fileContent: "import Test.Validity",
		},
		{
			name:     "Haskell SmallCheck",
			want:     true,
			fileName: []string{"SmallSpec.hs"},
			langs: []clients.Language{
				{
					Name:     clients.Haskell,
					NumLines: 50,
				},
			},
			fileContent: "import Test.SmallCheck",
		},
		{
			name:     "Haskell QuickCheck with qualified import",
			want:     true,
			fileName: []string{"QualifiedSpec.hs"},
			langs: []clients.Language{
				{
					Name:     clients.Haskell,
					NumLines: 50,
				},
			},
			fileContent: "import qualified Test.QuickCheck",
		},
		{
			name:     "Haskell QuickCheck through Hspec",
			want:     true,
			fileName: []string{"ArrowSpec.hs"},
			langs: []clients.Language{
				{
					Name:     clients.Haskell,
					NumLines: 50,
				},
			},
			fileContent: "import Test.Hspec.QuickCheck",
		},
		{
			name:     "Haskell QuickCheck through Tasty",
			want:     true,
			fileName: []string{"test.hs"},
			langs: []clients.Language{
				{
					Name:     clients.Haskell,
					NumLines: 50,
				},
			},
			fileContent: "import Test.Tasty.QuickCheck",
		},
		{
			name:     "Haskell with no property-based testing",
			want:     false,
			fileName: []string{"PropertySpec.hs"},
			wantErr:  true,
			langs: []clients.Language{
				{
					Name:     clients.Haskell,
					NumLines: 50,
				},
			},
			fileContent: "import Test.Hspec",
		},
		{
			name:     "Elixir QuickCheck through PropCheck",
			want:     true,
			fileName: []string{"Test.exs"},
			langs: []clients.Language{
				{
					Name:     clients.Elixir,
					NumLines: 50,
				},
			},
			fileContent: "use PropCheck, default_opts: &PropCheck.TestHelpers.config/0",
		},
		{
			name:     "Elixir QuickCheck through StreamData",
			want:     true,
			fileName: []string{"Test.exs"},
			langs: []clients.Language{
				{
					Name:     clients.Elixir,
					NumLines: 50,
				},
			},
			fileContent: "use ExUnitProperties",
		},
		{
			name:     "Elixir with no property-based testing",
			want:     false,
			fileName: []string{"NoPropTest.exs"},
			langs: []clients.Language{
				{
					Name:     clients.Elixir,
					NumLines: 50,
				},
			},
			fileContent: "use ExUnit.Case, async: true",
		},
		{
			name:     "Gleam with no property-based testing",
			want:     false,
			fileName: []string{"test.gleam"},
			langs: []clients.Language{
				{
					Name:     clients.Gleam,
					NumLines: 50,
				},
			},
			fileContent: "import gleeunit",
		},
		{
			name:     "Gleam QCheck",
			want:     true,
			fileName: []string{"gleam-qcheck.gleam"},
			langs: []clients.Language{
				{
					Name:     clients.Gleam,
					NumLines: 50,
				},
			},
			fileContent: "import qcheck",
		},
		{
			name:     "JavaScript fast-check via require",
			want:     true,
			fileName: []string{"main.spec.js"},
			langs: []clients.Language{
				{
					Name:     clients.JavaScript,
					NumLines: 50,
				},
			},
			fileContent: "const fc = require('fast-check');",
		},
		{
			name:     "JavaScript fast-check via import",
			want:     true,
			fileName: []string{"main.spec.js"},
			langs: []clients.Language{
				{
					Name:     clients.JavaScript,
					NumLines: 50,
				},
			},
			fileContent: "import fc from \"fast-check\";",
		},
		{
			name:     "JavaScript fast-check scoped via require",
			want:     true,
			fileName: []string{"main.spec.js"},
			langs: []clients.Language{
				{
					Name:     clients.JavaScript,
					NumLines: 50,
				},
			},
			fileContent: "const { fc, testProp } = require('@fast-check/ava');",
		},
		{
			name:     "JavaScript fast-check scoped via import",
			want:     true,
			fileName: []string{"main.spec.js"},
			langs: []clients.Language{
				{
					Name:     clients.JavaScript,
					NumLines: 50,
				},
			},
			fileContent: "import { fc, test } from \"@fast-check/jest\";",
		},
		{
			name:     "JavaScript with no property-based testing",
			want:     false,
			fileName: []string{"main.spec.js"},
			wantErr:  true,
			langs: []clients.Language{
				{
					Name:     clients.JavaScript,
					NumLines: 50,
				},
			},
			fileContent: "const fc = require('fast-other');",
		},
		{
			name:     "JavaScript JSX fast-check via require",
			want:     true,
			fileName: []string{"main.spec.jsx"},
			langs: []clients.Language{
				{
					Name:     clients.JavaScript,
					NumLines: 50,
				},
			},
			fileContent: "const fc = require('fast-check');",
		},
		{
			name:     "JavaScript JSX fast-check via import",
			want:     true,
			fileName: []string{"main.spec.jsx"},
			langs: []clients.Language{
				{
					Name:     clients.JavaScript,
					NumLines: 50,
				},
			},
			fileContent: "import fc from \"fast-check\";",
		},
		{
			name:     "JavaScript JSX fast-check scoped via require",
			want:     true,
			fileName: []string{"main.spec.jsx"},
			langs: []clients.Language{
				{
					Name:     clients.JavaScript,
					NumLines: 50,
				},
			},
			fileContent: "const { fc, testProp } = require('@fast-check/ava');",
		},
		{
			name:     "JavaScript JSX fast-check scoped via import",
			want:     true,
			fileName: []string{"main.spec.jsx"},
			langs: []clients.Language{
				{
					Name:     clients.JavaScript,
					NumLines: 50,
				},
			},
			fileContent: "import { fc, test } from \"@fast-check/jest\";",
		},
		{
			name:     "JavaScript JSX with no property-based testing",
			want:     false,
			fileName: []string{"main.spec.jsx"},
			wantErr:  true,
			langs: []clients.Language{
				{
					Name:     clients.JavaScript,
					NumLines: 50,
				},
			},
			fileContent: "const fc = require('fast-other');",
		},
		{
			name:     "TypeScript fast-check via require",
			want:     true,
			fileName: []string{"main.spec.ts"},
			langs: []clients.Language{
				{
					Name:     clients.TypeScript,
					NumLines: 50,
				},
			},
			fileContent: "const fc = require('fast-check');",
		},
		{
			name:     "TypeScript fast-check via import",
			want:     true,
			fileName: []string{"main.spec.ts"},
			langs: []clients.Language{
				{
					Name:     clients.TypeScript,
					NumLines: 50,
				},
			},
			fileContent: "import fc from \"fast-check\";",
		},
		{
			name:     "TypeScript fast-check scoped via require",
			want:     true,
			fileName: []string{"main.spec.ts"},
			langs: []clients.Language{
				{
					Name:     clients.TypeScript,
					NumLines: 50,
				},
			},
			fileContent: "const { fc, testProp } = require('@fast-check/ava');",
		},
		{
			name:     "TypeScript fast-check scoped via import",
			want:     true,
			fileName: []string{"main.spec.ts"},
			langs: []clients.Language{
				{
					Name:     clients.TypeScript,
					NumLines: 50,
				},
			},
			fileContent: "import { fc, test } from \"@fast-check/vitest\";",
		},
		{
			name:     "TypeScript with no property-based testing",
			want:     false,
			fileName: []string{"main.spec.ts"},
			wantErr:  true,
			langs: []clients.Language{
				{
					Name:     clients.TypeScript,
					NumLines: 50,
				},
			},
			fileContent: "const fc = require('fast-other');",
		},
		{
			name:     "TypeScript TSX fast-check via require",
			want:     true,
			fileName: []string{"main.spec.tsx"},
			langs: []clients.Language{
				{
					Name:     clients.TypeScript,
					NumLines: 50,
				},
			},
			fileContent: "const fc = require('fast-check');",
		},
		{
			name:     "TypeScript TSX fast-check via import",
			want:     true,
			fileName: []string{"main.spec.tsx"},
			langs: []clients.Language{
				{
					Name:     clients.TypeScript,
					NumLines: 50,
				},
			},
			fileContent: "import fc from \"fast-check\";",
		},
		{
			name:     "TypeScript TSX fast-check scoped via require",
			want:     true,
			fileName: []string{"main.spec.tsx"},
			langs: []clients.Language{
				{
					Name:     clients.TypeScript,
					NumLines: 50,
				},
			},
			fileContent: "const { fc, testProp } = require('@fast-check/ava');",
		},
		{
			name:     "TypeScript TSX fast-check scoped via import",
			want:     true,
			fileName: []string{"main.spec.tsx"},
			langs: []clients.Language{
				{
					Name:     clients.TypeScript,
					NumLines: 50,
				},
			},
			fileContent: "import { fc, test } from \"@fast-check/vitest\";",
		},
		{
			name:     "TypeScript TSX with no property-based testing",
			want:     false,
			fileName: []string{"main.spec.tsx"},
			wantErr:  true,
			langs: []clients.Language{
				{
					Name:     clients.TypeScript,
					NumLines: 50,
				},
			},
			fileContent: "const fc = require('fast-other');",
		},
		{
			name:     "C# with no property-based testing",
			want:     false,
			fileName: []string{"test.cs"},
			langs: []clients.Language{
				{
					Name:     clients.CSharp,
					NumLines: 50,
				},
			},
			fileContent: "using Xunit;",
		},
		{
			name:     "C# with FsCheck",
			want:     true,
			fileName: []string{"csharp-fscheck.cs"},
			langs: []clients.Language{
				{
					Name:     clients.CSharp,
					NumLines: 50,
				},
			},
			fileContent: "using FsCheck;",
		},
		{
			name:     "C# with FsCheck.Nunit",
			want:     true,
			fileName: []string{"csharp-fscheck-nunit.cs"},
			langs: []clients.Language{
				{
					Name:     clients.CSharp,
					NumLines: 50,
				},
			},
			fileContent: "using FsCheck.NUnit;",
		},
		{
			name:     "C# with FsCheck.Xunit",
			want:     true,
			fileName: []string{"csharp-fscheck-xunit.cs"},
			langs: []clients.Language{
				{
					Name:     clients.CSharp,
					NumLines: 50,
				},
			},
			fileContent: "using FsCheck.Xunit;",
		},
		{
			name:     "C# with Expecto.FsCheck",
			want:     true,
			fileName: []string{"csharp-expecto-fscheck.cs"},
			langs: []clients.Language{
				{
					Name:     clients.CSharp,
					NumLines: 50,
				},
			},
			fileContent: "using Expecto.ExpectoFsCheck;",
		},
		{
			name:     "F# with no property-based testing",
			want:     false,
			fileName: []string{"test.fs"},
			langs: []clients.Language{
				{
					Name:     clients.FSharp,
					NumLines: 50,
				},
			},
			fileContent: "open Xunit",
		},
		{
			name:     "F# with FsCheck",
			want:     true,
			fileName: []string{"fsharp-fscheck.fs"},
			langs: []clients.Language{
				{
					Name:     clients.FSharp,
					NumLines: 50,
				},
			},
			fileContent: "open FsCheck",
		},
		{
			name:     "F# with FsCheck.Nunit",
			want:     true,
			fileName: []string{"fsharp-fscheck-nunit.fs"},
			langs: []clients.Language{
				{
					Name:     clients.FSharp,
					NumLines: 50,
				},
			},
			fileContent: "open FsCheck.NUnit",
		},
		{
			name:     "F# with FsCheck.Xunit",
			want:     true,
			fileName: []string{"fsharp-fscheck-xunit.fs"},
			langs: []clients.Language{
				{
					Name:     clients.FSharp,
					NumLines: 50,
				},
			},
			fileContent: "open FsCheck.Xunit",
		},
		{
			name:     "F# with Expecto.FsCheck",
			want:     true,
			fileName: []string{"fsharp-expecto-fscheck.fs"},
			langs: []clients.Language{
				{
					Name:     clients.FSharp,
					NumLines: 50,
				},
			},
			fileContent: "open Expecto.ExpectoFsCheck",
		},
		{
			name:     "Rust with cargo-fuzz",
			want:     true,
			fileName: []string{"fuzz_target.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use libfuzzer_sys::fuzz_target;",
			wantTools:   []string{fuzzers.RustCargoFuzz},
		},
		{
			name:     "Rust with proptest prelude import",
			want:     true,
			fileName: []string{"proptest_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use proptest::prelude::*;",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with leading colon proptest import",
			want:     true,
			fileName: []string{"proptest_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use ::proptest::prelude::*;",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with aliased proptest import",
			want:     true,
			fileName: []string{"proptest_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use proptest as pt;",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with bare proptest import",
			want:     true,
			fileName: []string{"proptest_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use proptest;",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with extern crate proptest",
			want:     true,
			fileName: []string{"proptest_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "extern crate proptest;",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with proptest macro invocation",
			want:     true,
			fileName: []string{"proptest_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "proptest::proptest! {",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with quickcheck import",
			want:     true,
			fileName: []string{"quickcheck_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use quickcheck::{QuickCheck, TestResult};",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with quickcheck_macros import",
			want:     true,
			fileName: []string{"quickcheck_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use quickcheck_macros::quickcheck;",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with quickcheck_macros attribute",
			want:     true,
			fileName: []string{"quickcheck_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "#[quickcheck_macros::quickcheck]",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with quickcheck macro invocation",
			want:     true,
			fileName: []string{"quickcheck_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "quickcheck::quickcheck! {",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with bolero import",
			want:     true,
			fileName: []string{"bolero_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use bolero::check;",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with bolero check macro",
			want:     true,
			fileName: []string{"bolero_test.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "bolero::check!().for_each(|x| {});",
			wantTools:   []string{fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with both cargo-fuzz and proptest",
			want:     true,
			fileName: []string{"fuzz_and_prop.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use libfuzzer_sys::fuzz_target;\nuse proptest::prelude::*;",
			wantTools:   []string{fuzzers.RustCargoFuzz, fuzzers.PropertyBasedRust},
		},
		{
			name:     "Rust with unrelated serde import",
			want:     false,
			wantErr:  false,
			fileName: []string{"lib.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use serde::Serialize;",
			wantTools:   []string{},
		},
		{
			name:     "Rust with proptest_helpers non-matching prefix",
			want:     false,
			wantErr:  false,
			fileName: []string{"lib.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use proptest_helpers::foo;",
			wantTools:   []string{},
		},
		{
			name:     "Rust with quickcheck_extra non-matching prefix",
			want:     false,
			wantErr:  false,
			fileName: []string{"lib.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use quickcheck_extra::foo;",
			wantTools:   []string{},
		},
		{
			name:     "Rust with bolero_utils non-matching prefix",
			want:     false,
			wantErr:  false,
			fileName: []string{"lib.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use bolero_utils::foo;",
			wantTools:   []string{},
		},
		{
			name:     "Rust with nested module named proptest",
			want:     false,
			wantErr:  false,
			fileName: []string{"lib.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "use my_crate::proptest;",
			wantTools:   []string{},
		},
		{
			name:     "Rust with function named proptest",
			want:     false,
			wantErr:  false,
			fileName: []string{"lib.rs"},
			langs: []clients.Language{
				{
					Name:     clients.Rust,
					NumLines: 50,
				},
			},
			fileContent: "fn proptest() {}",
			wantTools:   []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			defer ctrl.Finish()
			mockClient := mockrepo.NewMockRepoClient(ctrl)
			mockClient.EXPECT().ListFiles(gomock.Any()).Return(tt.fileName, nil).AnyTimes()
			mockClient.EXPECT().GetFileReader(gomock.Any()).DoAndReturn(func(f string) (io.ReadCloser, error) {
				if tt.wantErr {
					return nil, errors.New("error")
				}
				return io.NopCloser(strings.NewReader(tt.fileContent)), nil
			}).AnyTimes()
			req := checker.CheckRequest{
				RepoClient: mockClient,
			}
			for _, l := range tt.langs {
				tools, err := checkFuzzFunc(&req, l.Name)
				if (err != nil) != tt.wantErr {
					t.Errorf("checkFuzzFunc() error = %v, wantErr %v for %v", err, tt.wantErr, tt.name)
					continue
				}
				if tt.wantErr {
					continue
				}
				if (len(tools) > 0) != tt.want {
					t.Errorf("checkFuzzFunc() = %v, want %v for %v", len(tools) > 0, tt.want, tt.name)
				}
				if tt.wantTools != nil {
					assertToolNames(t, tools, tt.wantTools, tt.name)
				}
			}
		})
	}
}

func assertToolNames(t *testing.T, tools []checker.Tool, wantTools []string, testName string) {
	t.Helper()
	gotNames := make([]string, len(tools))
	for i := range tools {
		gotNames[i] = tools[i].Name
	}
	if !slices.Equal(gotNames, wantTools) {
		t.Errorf("checkFuzzFunc() tools = %v, want %v for %v", gotNames, wantTools, testName)
	}
}

func Test_getProminentLanguages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		languages []clients.Language
		expected  []clients.LanguageName
	}{
		{
			name: "case1",
			languages: []clients.Language{
				{
					Name:     clients.Go,
					NumLines: 1000,
				},
				{
					Name:     clients.Python,
					NumLines: 40,
				},
				{
					Name:     clients.JavaScript,
					NumLines: 800,
				},
			},
			expected: []clients.LanguageName{
				clients.Go, clients.JavaScript,
			},
		},
		{
			// This test case simulates the situation when the GitHub language API returns
			// duplicated languages, but we can still drop them and get the correct result.
			name: "case2: drop duplicates",
			languages: []clients.Language{
				{
					Name:     clients.Go,
					NumLines: 1000,
				},
				{
					Name:     clients.Python,
					NumLines: 40,
				},
				{
					Name:     clients.JavaScript,
					NumLines: 800,
				},
				{
					Name:     clients.Go,
					NumLines: 1000,
				},
				{
					Name:     clients.Python,
					NumLines: 40,
				},
				{
					Name:     clients.JavaScript,
					NumLines: 800,
				},
				{
					Name:     clients.Go,
					NumLines: 1000,
				},
				{
					Name:     clients.Python,
					NumLines: 40,
				},
				{
					Name:     clients.JavaScript,
					NumLines: 800,
				},
			},
			expected: []clients.LanguageName{
				clients.Go, clients.JavaScript,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := getProminentLanguages(tt.languages)
			if !unorderedEqual(got, tt.expected) {
				t.Errorf(
					"got (%s) != expected (%s)",
					got, tt.expected,
				)
			}
		})
	}
}

func unorderedEqual(l1, l2 []clients.LanguageName) bool {
	if len(l1) != len(l2) {
		return false
	}
	l1Map, l2Map := map[clients.LanguageName]bool{}, map[clients.LanguageName]bool{}
	for _, l := range l1 {
		l1Map[l] = true
	}
	for _, l := range l2 {
		l2Map[l] = true
		if !l1Map[l] {
			return false
		}
	}
	for k := range l1Map {
		if !l2Map[k] {
			return false
		}
	}
	return true
}
