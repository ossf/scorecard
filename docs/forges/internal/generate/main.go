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

// Command generate writes the forge table in docs/forges.md from the forge
// registry. With -check, it writes nothing and fails if the table is out of
// date.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/ossf/scorecard/v5/internal/forge"
)

var errStale = errors.New("the forge table differs from the forge registry; run make generate-docs")

func main() {
	check := flag.Bool("check", false, "fail if the table is out of date instead of writing it")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: generate [-check] docs/forges.md")
		os.Exit(2)
	}
	if err := run(flag.Arg(0), *check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path string, check bool) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	updated, err := forge.ReplaceTable(string(b))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if updated == string(b) {
		return nil
	}
	if check {
		names, err := forge.StaleForges(string(b))
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if len(names) > 0 {
			return fmt.Errorf("%s: %w: rows differ for %s", path, errStale, strings.Join(names, ", "))
		}
		return fmt.Errorf("%s: %w", path, errStale)
	}
	if err := os.WriteFile(path, []byte(updated), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
