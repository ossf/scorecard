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
		fmt.Fprintf(&b, "| %s | %s | %s |\n", entries[i].Name, entries[i].Tier, strings.Join(entries[i].Hosts, ", "))
	}
	return b.String()
}

// ReplaceTable returns doc with the text between TableBegin and TableEnd
// replaced by the generated table.
func ReplaceTable(doc string) (string, error) {
	return replaceTable(doc, Table())
}

func replaceTable(doc, tbl string) (string, error) {
	begin := strings.Index(doc, TableBegin)
	end := strings.Index(doc, TableEnd)
	if begin < 0 || end < begin {
		return "", fmt.Errorf("%w: want %q before %q", errTableMarkers, TableBegin, TableEnd)
	}
	head := doc[:begin+len(TableBegin)]
	return head + "\n\n" + tbl + "\n" + doc[end:], nil
}
