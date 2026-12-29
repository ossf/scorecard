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

	"github.com/ossf/scorecard/v5/clients"
	"github.com/ossf/scorecard/v5/internal/checksupport"
)

const (
	// TableBegin and TableEnd mark the README check table.
	TableBegin = "<!-- begin check table: make generate-docs writes the repository type columns -->"
	TableEnd   = "<!-- end check table -->"

	// checksDoc is the check reference, relative to the README.
	checksDoc = "docs/checks.md"
	// fixedColumns is the number of hand-written columns before the
	// status columns: Name, Description, Risk Level, and Token Required.
	fixedColumns = 4
	noteColumn   = "Note"
)

var (
	errTable = errors.New("README check table")
	// ErrTableDrift is wrapped by the errors CheckSupportTable returns
	// when the table differs from the declarations.
	ErrTableDrift = errors.New("README check table is out of date; run make generate-docs")

	reNameCell  = regexp.MustCompile(`^\[([^\]]+)\]\([^)]*\)$`)
	reDelimiter = regexp.MustCompile(`^:?-+:?$`)
	reNotSlug   = regexp.MustCompile(`[^a-z0-9 _-]`)
)

// GapHeading returns the heading of check's gap text for repository type t
// in docs/checks.md.
func GapHeading(check string, t clients.RepoType) string {
	return fmt.Sprintf("%s gaps on %s", check, t)
}

// GapAnchor returns the anchor GitHub gives GapHeading(check, t).
func GapAnchor(check string, t clients.RepoType) string {
	s := reNotSlug.ReplaceAllString(strings.ToLower(GapHeading(check, t)), "")
	return strings.ReplaceAll(s, " ", "-")
}

// statusText returns check's status on t as Markdown, with the link to its
// gap text when the status is runs with documented gaps. link is the path
// of docs/checks.md from the document the text goes in.
func statusText(s checksupport.Status, check string, t clients.RepoType, link string) string {
	if s != checksupport.RunsWithGaps {
		return s.String()
	}
	return fmt.Sprintf("[%s](%s#%s)", s, link, GapAnchor(check, t))
}

// SupportSection returns the Markdown that docs/checks.md has for check's
// status on each repository type: a list in declaration order, then the
// gap text, under GapHeading, for each type where the status is runs with
// documented gaps.
func SupportSection(d checksupport.Declarations, check string) (string, error) {
	var list, gaps strings.Builder
	list.WriteString("**Repository type support**\n")
	for i := range d {
		t := &d[i]
		s, ok := t.Status[check]
		if !ok {
			return "", fmt.Errorf("%w: %s has no status for check %s", errTable, t.RepoType, check)
		}
		fmt.Fprintf(&list, "- %s: %s\n", t.RepoType, statusText(s, check, t.RepoType, ""))
		if s == checksupport.RunsWithGaps {
			fmt.Fprintf(&gaps, "\n### %s\n\n%s\n", GapHeading(check, t.RepoType), strings.TrimSpace(t.Gaps[check]))
		}
	}
	return list.String() + gaps.String(), nil
}

// checkTable is the README check table, split into lines.
type checkTable struct {
	// lines are the README's lines, each with its line ending.
	lines [][]byte
	// header is the header row's cells, untrimmed.
	header []string
	// rows are the check rows, in table order.
	rows []tableRow
	// headerLine and separatorLine index lines.
	headerLine, separatorLine int
	// statusColumns is the number of status columns between Token
	// Required and Note.
	statusColumns int
}

// tableRow is one check's row.
type tableRow struct {
	check string
	// cells are the row's cells, untrimmed, as the pipes split them.
	cells []string
	line  int
}

// splitCells splits a table line at each pipe not escaped by a backslash,
// keeping every byte of each cell. A pipe inside a code span must be
// escaped too.
func splitCells(line string) []string {
	var cells []string
	start := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '|':
			cells = append(cells, line[start:i])
			start = i + 1
		}
	}
	return append(cells, line[start:])
}

// parseTable finds the check table between TableBegin and TableEnd: a
// header row, a separator row, then one row per check. The header's first
// four columns are Name, Description, Risk Level, and Token Required; the
// columns after them up to Note are the status columns.
func parseTable(readme []byte) (*checkTable, error) {
	tbl := &checkTable{lines: bytes.SplitAfter(readme, []byte("\n")), headerLine: -1, separatorLine: -1}
	begin, end := -1, -1
	for i, l := range tbl.lines {
		switch strings.TrimSpace(string(l)) {
		case TableBegin:
			if begin >= 0 {
				return nil, fmt.Errorf("%w: line %d repeats %s", errTable, i+1, TableBegin)
			}
			begin = i
		case TableEnd:
			if end >= 0 {
				return nil, fmt.Errorf("%w: line %d repeats %s", errTable, i+1, TableEnd)
			}
			end = i
		}
	}
	if begin < 0 || end < begin {
		return nil, fmt.Errorf("%w: want one %s line followed by one %s line", errTable, TableBegin, TableEnd)
	}
	seen := map[string]bool{}
	for i := begin + 1; i < end; i++ {
		text := strings.TrimRight(string(tbl.lines[i]), "\r\n")
		if strings.TrimSpace(text) == "" {
			continue
		}
		cells := splitCells(text)
		switch {
		case tbl.headerLine < 0:
			if err := tbl.setHeader(i, cells); err != nil {
				return nil, err
			}
		case tbl.separatorLine < 0:
			tbl.separatorLine = i
		default:
			row, err := tbl.parseRow(i, cells)
			if err != nil {
				return nil, err
			}
			if seen[row.check] {
				return nil, fmt.Errorf("%w: line %d repeats the row for %s", errTable, i+1, row.check)
			}
			seen[row.check] = true
			tbl.rows = append(tbl.rows, row)
		}
	}
	if tbl.separatorLine < 0 {
		return nil, fmt.Errorf("%w: no header and separator rows between lines %d and %d", errTable, begin+1, end+1)
	}
	return tbl, nil
}

func (tbl *checkTable) setHeader(line int, cells []string) error {
	want := []string{"Name", "Description", "Risk Level", "Token Required"}
	for i, w := range want {
		if i >= len(cells) || strings.TrimSpace(cells[i]) != w {
			return fmt.Errorf("%w: line %d: header columns must start with %s", errTable, line+1,
				strings.Join(want, ", "))
		}
	}
	note := slices.IndexFunc(cells, func(c string) bool { return strings.TrimSpace(c) == noteColumn })
	if note < fixedColumns {
		return fmt.Errorf("%w: line %d: header has no %s column", errTable, line+1, noteColumn)
	}
	tbl.headerLine, tbl.header, tbl.statusColumns = line, cells, note-fixedColumns
	return nil
}

func (tbl *checkTable) parseRow(line int, cells []string) (tableRow, error) {
	if want := fixedColumns + tbl.statusColumns; len(cells) < want {
		return tableRow{}, fmt.Errorf("%w: line %d has %d cells, want at least %d", errTable, line+1, len(cells), want)
	}
	name := strings.TrimSpace(cells[0])
	if m := reNameCell.FindStringSubmatch(name); m != nil {
		name = m[1]
	}
	if name == "" {
		return tableRow{}, fmt.Errorf("%w: line %d has no check name", errTable, line+1)
	}
	return tableRow{check: name, cells: cells, line: line}, nil
}

// statusCells returns row's status cells, trimmed.
func (tbl *checkTable) statusCells(cells []string) []string {
	ret := slices.Clone(cells[fixedColumns : fixedColumns+tbl.statusColumns])
	for i := range ret {
		ret[i] = strings.TrimSpace(ret[i])
	}
	return ret
}

// checkRows returns an error for each row whose check has no declaration
// and each declared check without a row.
func (tbl *checkTable) checkRows(d checksupport.Declarations) []error {
	declared := map[string]bool{}
	for i := range d {
		for check := range d[i].Status {
			declared[check] = true
		}
	}
	var errs []error
	rows := map[string]bool{}
	for _, row := range tbl.rows {
		rows[row.check] = true
		if !declared[row.check] {
			errs = append(errs, fmt.Errorf("%w: line %d is a row for %s, which has no declaration",
				errTable, row.line+1, row.check))
		}
	}
	var missing []string
	for check := range declared {
		if !rows[check] {
			missing = append(missing, check)
		}
	}
	slices.Sort(missing)
	for _, check := range missing {
		errs = append(errs, fmt.Errorf("%w: declared check %s has no row", errTable, check))
	}
	return errs
}

// replaceStatus returns line with its status cells replaced by values.
// Every other cell keeps its bytes. A cell is padded with one space on each
// side, except that the last cell of a line ending after it gets no
// trailing space.
func (tbl *checkTable) replaceStatus(line int, cells, values []string) {
	rest := cells[fixedColumns+tbl.statusColumns:]
	out := slices.Clone(cells[:fixedColumns])
	for i, v := range values {
		if i == len(values)-1 && len(rest) == 0 {
			out = append(out, " "+v)
			continue
		}
		out = append(out, " "+v+" ")
	}
	out = append(out, rest...)
	text := strings.TrimRight(string(tbl.lines[line]), "\r\n")
	eol := tbl.lines[line][len(text):]
	tbl.lines[line] = append([]byte(strings.Join(out, "|")), eol...)
}

// statusDelimiter is the separator cell UpdateSupportTable writes above
// each status column.
const statusDelimiter = "---"

// columns returns cells without the empty cell a trailing pipe makes.
func columns(cells []string) []string {
	if n := len(cells); n > 1 && strings.TrimSpace(cells[n-1]) == "" {
		return cells[:n-1]
	}
	return cells
}

// checkSeparator returns an error unless the separator row has one cell
// per header column, each hand-written cell is a Markdown delimiter, and
// each status cell is the one UpdateSupportTable writes. Otherwise the
// table may not render.
func (tbl *checkTable) checkSeparator() []error {
	line := tbl.separatorLine + 1
	cells := columns(splitCells(strings.TrimRight(string(tbl.lines[tbl.separatorLine]), "\r\n")))
	if got, want := len(cells), len(columns(tbl.header)); got != want {
		return []error{fmt.Errorf("%w: line %d, the separator row, has %d cells, want %d to match the header",
			errTable, line, got, want)}
	}
	var errs []error
	for i, c := range cells {
		c = strings.TrimSpace(c)
		if i >= fixedColumns && i < fixedColumns+tbl.statusColumns {
			if c != statusDelimiter {
				errs = append(errs, fmt.Errorf("%w: line %d: the separator above %s is %q, want %q",
					ErrTableDrift, line, strings.TrimSpace(tbl.header[i]), c, statusDelimiter))
			}
			continue
		}
		if !reDelimiter.MatchString(c) {
			errs = append(errs, fmt.Errorf("%w: line %d: the separator above %s is %q, want dashes with optional colons",
				errTable, line, strings.TrimSpace(tbl.header[i]), c))
		}
	}
	return errs
}

// typeNames returns the declared repository types, in order.
func typeNames(d checksupport.Declarations) []string {
	names := make([]string, len(d))
	for i := range d {
		names[i] = string(d[i].RepoType)
	}
	return names
}

// rowValues returns the status cells the declarations give check.
func rowValues(d checksupport.Declarations, check string) []string {
	values := make([]string, len(d))
	for i := range d {
		values[i] = statusText(d[i].Status[check], check, d[i].RepoType, checksDoc)
	}
	return values
}

// UpdateSupportTable returns readme with the check table's status columns
// replaced by one column per declared repository type, in declaration
// order, holding each check's status. The header, separator, and each
// row keep every other cell's bytes. It fails, changing nothing, when a
// row's check has no declaration or a declared check has no row.
func UpdateSupportTable(readme []byte, d checksupport.Declarations) ([]byte, error) {
	tbl, err := parseTable(readme)
	if err != nil {
		return nil, err
	}
	if errs := tbl.checkRows(d); len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	header := tbl.header
	tbl.replaceStatus(tbl.headerLine, header, typeNames(d))
	separator := splitCells(strings.TrimRight(string(tbl.lines[tbl.separatorLine]), "\r\n"))
	if len(separator) < fixedColumns+tbl.statusColumns {
		return nil, fmt.Errorf("%w: line %d has %d cells, want at least %d", errTable,
			tbl.separatorLine+1, len(separator), fixedColumns+tbl.statusColumns)
	}
	dashes := make([]string, len(d))
	for i := range dashes {
		dashes[i] = statusDelimiter
	}
	tbl.replaceStatus(tbl.separatorLine, separator, dashes)
	for _, row := range tbl.rows {
		tbl.replaceStatus(row.line, row.cells, rowValues(d, row.check))
	}
	return slices.Concat(tbl.lines...), nil
}

// CheckSupportTable returns an error for each difference between the
// README check table and the declarations: status columns that aren't the
// declared repository types in order, each check and repository type whose
// cell differs from the declared status, a separator row that doesn't
// match the header or the generated status delimiters, and the row errors
// UpdateSupportTable reports.
func CheckSupportTable(readme []byte, d checksupport.Declarations) []error {
	tbl, err := parseTable(readme)
	if err != nil {
		return []error{err}
	}
	errs := tbl.checkRows(d)
	if got, want := tbl.statusCells(tbl.header), typeNames(d); !slices.Equal(got, want) {
		return append(errs, fmt.Errorf("%w: status columns are %q, want %q", ErrTableDrift, got, want))
	}
	errs = append(errs, tbl.checkSeparator()...)
	for _, row := range tbl.rows {
		got := tbl.statusCells(row.cells)
		want := rowValues(d, row.check)
		for i := range d {
			if _, ok := d[i].Status[row.check]; ok && got[i] != want[i] {
				errs = append(errs, fmt.Errorf("%w: %s on %s is %q, want %q",
					ErrTableDrift, row.check, d[i].RepoType, got[i], want[i]))
			}
		}
	}
	return errs
}
