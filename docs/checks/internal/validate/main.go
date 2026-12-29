// Copyright 2020 OpenSSF Scorecard Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/ossf/scorecard/v5/checks"
	docs "github.com/ossf/scorecard/v5/docs/checks"
	"github.com/ossf/scorecard/v5/docs/checks/internal"
	"github.com/ossf/scorecard/v5/internal/checkdef"
	"github.com/ossf/scorecard/v5/internal/checksupport"
)

var allowedRisks = map[string]bool{"Critical": true, "High": true, "Medium": true, "Low": true}

func main() {
	readme := flag.String("readme", "README.md", "the README whose check table to validate")
	flag.Parse()
	m, err := docs.Read()
	if err != nil {
		panic(fmt.Sprintf("docs.Read: %v", err))
	}

	allChecks := checks.GetAllWithExperimental()
	for check := range allChecks {
		c, e := m.GetCheck(check)
		if e != nil {
			panic(fmt.Sprintf("GetCheck: %v: %s", e, check))
		}

		if check != c.GetName() {
			panic(fmt.Sprintf("invalid checkName: %s != %s", check, c.GetName()))
		}
		if c.GetDescription() == "" {
			panic(fmt.Sprintf("description for checkName: %s is empty", check))
		}
		if strings.TrimSpace(strings.Join(c.GetRemediation(), "")) == "" {
			panic(fmt.Sprintf("remediation for checkName: %s is empty", check))
		}
		if c.GetShort() == "" {
			panic(fmt.Sprintf("short for checkName: %s is empty", check))
		}
		if len(c.GetTags()) == 0 {
			panic(fmt.Sprintf("tags for checkName: %s is empty", check))
		}
		r := c.GetRisk()
		if _, exists := allowedRisks[r]; !exists {
			panic(fmt.Sprintf("risk for checkName: %s is invalid: '%s'", check, r))
		}
	}
	for _, check := range m.GetChecks() {
		if _, exists := allChecks[check.GetName()]; !exists {
			panic(fmt.Sprintf("check present in checks.yaml is not part of `checks.GetAll()`: %s", check.GetName()))
		}
	}

	allNeeds := checkdef.Needs()
	needs := make(map[string][]checksupport.Capability, len(allChecks))
	for check := range allChecks {
		needs[check] = allNeeds[check]
	}
	readmeText, err := os.ReadFile(*readme)
	if err != nil {
		panic(fmt.Sprintf("reading the README: %v", err))
	}
	errs := validateSupport(m, checksupport.Default(), needs)
	for _, err := range internal.CheckSupportTable(readmeText, checksupport.Default()) {
		errs = append(errs, fmt.Errorf("%s: %w", *readme, err))
	}
	if len(errs) > 0 {
		for _, err := range errs {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}

var errReposDrift = errors.New("checks.yaml repos: line is out of date; run make generate-docs")

// validateSupport returns the check support declaration errors, then one
// error per documented check and repository type where the repos: line
// differs from the declarations.
func validateSupport(m docs.Doc, d checksupport.Declarations, needs map[string][]checksupport.Capability) []error {
	errs := d.Validate(needs)
	checkDocs := m.GetChecks()
	slices.SortFunc(checkDocs, func(a, b docs.CheckDoc) int { return strings.Compare(a.GetName(), b.GetName()) })
	for _, c := range checkDocs {
		documented := slices.DeleteFunc(c.GetSupportedRepoTypes(), func(t string) bool { return t == "" })
		var declared []string
		for _, t := range d.RunsOn(c.GetName()) {
			declared = append(declared, string(t))
		}
		before := len(errs)
		for _, t := range declared {
			if !slices.Contains(documented, t) {
				errs = append(errs, fmt.Errorf("%w: %s runs on %s, which repos: does not list",
					errReposDrift, c.GetName(), t))
			}
		}
		for _, t := range documented {
			if !slices.Contains(declared, t) {
				errs = append(errs, fmt.Errorf("%w: %s does not run on %s, which repos: lists",
					errReposDrift, c.GetName(), t))
			}
		}
		if len(errs) == before && !slices.Equal(documented, declared) {
			errs = append(errs, fmt.Errorf("%w: %s repos: is %q, want %q",
				errReposDrift, c.GetName(), strings.Join(documented, ", "), strings.Join(declared, ", ")))
		}
	}
	return errs
}
