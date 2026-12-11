package guard

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/KLIXPERT-io/interlink/mapping"
)

// table is a CSV file read the way mapping.ReadCSV reads the mapping: column
// names are not case-sensitive and may come in any order, unknown columns are
// reported and ignored, and rows are numbered as in the spreadsheet (the
// header is row 1).
type table struct {
	col  map[string]int
	rows []tableRow
}

type tableRow struct {
	n   int // spreadsheet row
	rec []string
}

// cell returns the trimmed value of a column, "" when the row is short or
// the column is missing.
func (t *table) cell(r tableRow, name string) string {
	j, ok := t.col[name]
	if !ok || j >= len(r.rec) {
		return ""
	}
	return strings.TrimSpace(r.rec[j])
}

// readTable reads a CSV with a header row. file names the file in error
// messages. It returns nil for the table when the header is unusable: the
// file is empty, or a column is missing or repeated. The error is non-nil
// only when the input is not CSV at all.
func readTable(r io.Reader, file string, columns, required []string) (*table, []mapping.Issue, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, nil, err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) // Google Sheets and Excel may write a BOM

	cr := csv.NewReader(bytes.NewReader(data))
	cr.FieldsPerRecord = -1
	records, err := cr.ReadAll()
	if err != nil {
		var pe *csv.ParseError
		if errors.As(err, &pe) {
			return nil, nil, fmt.Errorf("guard: %s is not valid CSV at line %d: %w", file, pe.Line, pe.Err)
		}
		return nil, nil, fmt.Errorf("guard: read %s: %w", file, err)
	}

	var issues []mapping.Issue
	if len(records) == 0 {
		issues = append(issues, mapping.Issue{Severity: mapping.Error, Code: "empty_file", Message: file + " has no header row"})
		return nil, issues, nil
	}
	t := &table{col: map[string]int{}}
	for i, h := range records[0] {
		name := strings.ToLower(strings.TrimSpace(h))
		_, seen := t.col[name]
		switch {
		case name == "":
			continue
		case !slices.Contains(columns, name):
			issues = append(issues, mapping.Issue{Severity: mapping.Warning, Code: "unknown_column", Row: 1, Column: h,
				Message: fmt.Sprintf("column %q is not read; known columns: %s", h, strings.Join(columns, ", "))})
		case seen:
			issues = append(issues, mapping.Issue{Severity: mapping.Error, Code: "duplicate_column", Row: 1, Column: name,
				Message: fmt.Sprintf("column %q appears twice", name)})
		default:
			t.col[name] = i
		}
	}
	for _, req := range required {
		if _, ok := t.col[req]; !ok {
			issues = append(issues, mapping.Issue{Severity: mapping.Error, Code: "missing_column", Row: 1, Column: req,
				Message: fmt.Sprintf("required column %q is missing", req)})
		}
	}
	if mapping.HasErrors(issues) {
		return nil, issues, nil
	}
	for i, rec := range records[1:] {
		if !blank(rec) {
			t.rows = append(t.rows, tableRow{n: i + 2, rec: rec})
		}
	}
	return t, issues, nil
}

func blank(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}
