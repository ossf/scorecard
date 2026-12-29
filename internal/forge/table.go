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

package forge

import (
	"errors"
	"fmt"
	"strings"
)

// Markers around the generated forge table in docs/forges.md.
const (
	TableBegin = "<!-- begin: forge table, generated from internal/forge by make generate-docs -->"
	TableEnd   = "<!-- end: forge table -->"
)

var errTableMarkers = errors.New("forge table markers not found")

// Table renders the registry as the docs/forges.md table: each forge in
// resolution order, with its tier and the hosts it matches without a
// request.
func Table() string {
	return table(registry)
}

func table(entries []Entry) string {
	var b strings.Builder
	b.WriteString("| Forge | Tier | Hosts matched without a request |\n")
	b.WriteString("| --- | --- | --- |\n")
	for i := range entries {
		b.WriteString(row(&entries[i]) + "\n")
	}
	return b.String()
}

func row(e *Entry) string {
	return fmt.Sprintf("| %s | %s | %s |", e.Name, e.Tier, strings.Join(e.Hosts, ", "))
}

// ReplaceTable returns doc with the text between TableBegin and TableEnd
// replaced by the generated table.
func ReplaceTable(doc string) (string, error) {
	return replaceTable(doc, Table())
}

func replaceTable(doc, tbl string) (string, error) {
	begin, end, err := tableBounds(doc)
	if err != nil {
		return "", err
	}
	return doc[:begin] + "\n\n" + tbl + "\n" + doc[end:], nil
}

// StaleForges names the forges whose row in doc's forge table differs from
// the registry, is missing, or appears more than once, then any forge the
// table lists that the registry lacks. A table that differs only in its header or row order
// names none.
func StaleForges(doc string) ([]string, error) {
	return staleForges(doc, registry)
}

func staleForges(doc string, entries []Entry) ([]string, error) {
	begin, end, err := tableBounds(doc)
	if err != nil {
		return nil, err
	}
	rows := map[string]string{}
	count := map[string]int{}
	var listed []string
	for _, line := range strings.Split(doc[begin:end], "\n") {
		if name, ok := rowForge(line); ok {
			rows[name] = strings.TrimSpace(line)
			count[name]++
			listed = append(listed, name)
		}
	}
	var stale []string
	for i := range entries {
		name := entries[i].Name
		if got, ok := rows[name]; !ok || count[name] > 1 || got != row(&entries[i]) {
			stale = append(stale, name)
		}
		delete(rows, name)
	}
	for _, name := range listed {
		if _, ok := rows[name]; ok {
			stale = append(stale, name)
			delete(rows, name)
		}
	}
	return stale, nil
}

// rowForge returns the forge a table row names, skipping the header and
// separator rows.
func rowForge(line string) (string, bool) {
	cells := strings.Split(strings.TrimSpace(line), "|")
	if len(cells) < 3 || cells[0] != "" {
		return "", false
	}
	name := strings.TrimSpace(cells[1])
	if name == "" || name == "Forge" || strings.Trim(name, "-: ") == "" {
		return "", false
	}
	return name, true
}

// tableBounds returns the offsets just after TableBegin and at TableEnd.
func tableBounds(doc string) (int, int, error) {
	begin := strings.Index(doc, TableBegin)
	end := strings.Index(doc, TableEnd)
	if begin < 0 || end < begin {
		return 0, 0, fmt.Errorf("%w: want %q before %q", errTableMarkers, TableBegin, TableEnd)
	}
	return begin + len(TableBegin), end, nil
}
