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
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ossf/scorecard/v5/internal/checksupport"
)

var (
	errReposLine = errors.New("checks.yaml repos: lines")

	reCheckHeader = regexp.MustCompile(`^  ([^\s#][^:]*):\s*$`)
	reReposLine   = regexp.MustCompile(`^    repos:`)
)

// ReposValue returns the repos: value for check: the repository types where
// the check's declared status is runs or runs with documented gaps, in
// declaration order.
func ReposValue(d checksupport.Declarations, check string) string {
	types := d.RunsOn(check)
	names := make([]string, len(types))
	for i, t := range types {
		names[i] = string(t)
	}
	return strings.Join(names, ", ")
}

// UpdateRepos returns checksYAML with each check's repos: line set to
// value(check). Every other byte is kept. Each check must have exactly one
// repos: line.
func UpdateRepos(checksYAML []byte, value func(check string) string) ([]byte, error) {
	lines := bytes.SplitAfter(checksYAML, []byte("\n"))
	var checks []string
	count := map[string]int{}
	check := ""
	for i, line := range lines {
		text := strings.TrimRight(string(line), "\r\n")
		if m := reCheckHeader.FindStringSubmatch(text); m != nil {
			check = m[1]
			checks = append(checks, check)
			continue
		}
		if !reReposLine.MatchString(text) {
			continue
		}
		if check == "" {
			return nil, fmt.Errorf("%w: line %d is outside a check", errReposLine, i+1)
		}
		count[check]++
		eol := line[len(text):]
		lines[i] = append([]byte(strings.TrimRight("    repos: "+value(check), " ")), eol...)
	}
	for _, c := range checks {
		if n := count[c]; n != 1 {
			return nil, fmt.Errorf("%w: check %s has %d, want 1", errReposLine, c, n)
		}
	}
	if len(checks) == 0 {
		return nil, fmt.Errorf("%w: no checks found", errReposLine)
	}
	return slices.Concat(lines...), nil
}
