package signals

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/KLIXPERT-io/interlink/mapping"
)

// CSVColumns are the gsc.csv columns ReadCSV reads (docs/INPUT-FORMATS.md
// §2). Only page is required. Other columns, such as the ctr gsc-cli writes,
// are ignored: the CTR is computed from the summed clicks and impressions.
var CSVColumns = []string{"page", "query", "clicks", "impressions", "position", "start_date", "end_date", "property"}

// ReadCSV reads a gsc.csv export: one row per page and query, with clicks,
// impressions, position, the period and the property. gsc-cli's CSV output
// (`gsc analytics query … --dimensions page,query --output csv`) reads too.
//
// An empty cell is missing, never 0. A row with an unusable URL, number or
// date is skipped with an error issue naming its spreadsheet row (the header
// is row 1), and the rest of the file is read. The error is non-nil only when
// the input cannot be read as CSV.
func ReadCSV(r io.Reader, source string) (*Table, []mapping.Issue, error) {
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
			return nil, nil, fmt.Errorf("signals: not valid CSV at line %d: %w", pe.Line, pe.Err)
		}
		return nil, nil, fmt.Errorf("signals: read CSV: %w", err)
	}

	t := &Table{Source: source, Pages: map[string]Evidence{}}
	var issues []mapping.Issue
	add := func(sev mapping.Severity, code string, row int, column, value, msg string) {
		issues = append(issues, mapping.Issue{Severity: sev, Code: code, Row: row, Column: column, Value: value, Message: msg})
	}

	if len(records) == 0 {
		add(mapping.Error, "missing_column", 0, "page", "", "the file is empty: it has no header row with a page column")
		return t, issues, nil
	}
	col := map[string]int{}
	for i, h := range records[0] {
		name := strings.ToLower(strings.TrimSpace(h))
		if _, dup := col[name]; name != "" && !dup {
			col[name] = i
		}
	}
	if _, ok := col["page"]; !ok {
		add(mapping.Error, "missing_column", 1, "page", "", "the page column is missing; the file is not read")
		return t, issues, nil
	}

	var rows []obs
	var properties []string
	skipped := skippedURLs{}
	for i, rec := range records[1:] {
		row := i + 2 // spreadsheet numbering: the header is row 1
		cell := func(name string) string {
			j, ok := col[name]
			if !ok || j >= len(rec) {
				return ""
			}
			return strings.TrimSpace(rec[j])
		}
		if blank(rec) {
			continue
		}

		page, code := pageKey(cell("page"))
		switch code {
		case "invalid_url":
			add(mapping.Error, "invalid_url", row, "page", cell("page"), "page must be an absolute http or https URL; the row is skipped")
			continue
		case "url_has_query":
			skipped.add(row, cell("page"))
			continue
		}

		o := obs{page: page}
		ok := true
		bad := func(code, column, msg string) {
			add(mapping.Error, code, row, column, cell(column), msg+"; the row is skipped")
			ok = false
		}
		var good bool
		if o.clicks, good = parseCount(cell("clicks")); !good {
			bad("invalid_number", "clicks", "clicks must be a whole number, or empty when not available")
		}
		if o.impressions, good = parseCount(cell("impressions")); !good {
			bad("invalid_number", "impressions", "impressions must be a whole number, or empty when not available")
		}
		if o.position, good = parsePosition(cell("position")); !good {
			bad("invalid_number", "position", "position must be a number of at least 1, or empty when not available")
		}
		if o.start, good = parseDate(cell("start_date")); !good {
			bad("invalid_date", "start_date", "start_date must be a date written YYYY-MM-DD")
		}
		if o.end, good = parseDate(cell("end_date")); !good {
			bad("invalid_date", "end_date", "end_date must be a date written YYYY-MM-DD")
		}
		if ok && o.start != "" && o.end != "" && o.start > o.end {
			bad("invalid_date", "end_date", "end_date is before start_date")
		}
		if !ok {
			continue
		}

		if p := cell("property"); p != "" && !contains(properties, p) {
			properties = append(properties, p)
			if len(properties) > 1 {
				add(mapping.Warning, "mixed_properties", row, "property", p,
					fmt.Sprintf("the file holds data of more than one property (%s); their numbers are added up per page", strings.Join(properties, ", ")))
			}
		}
		rows = append(rows, o)
	}
	if len(properties) > 0 {
		t.Property = properties[0]
	}
	if n := skipped.rows; n > 0 {
		add(mapping.Warning, "url_has_query", skipped.first, "page", skipped.example,
			fmt.Sprintf("%d rows for %d URLs with a query string are not used: the engine's pages are canonical URLs without parameters", n, len(skipped.urls)))
	}
	fill(t, rows)
	mapping.SortIssues(issues)
	return t, issues, nil
}

// skippedURLs counts the rows whose URL has a query string. They are normal
// in Search Console data, so they make one warning per file, not one per row.
type skippedURLs struct {
	rows, first int
	example     string
	urls        map[string]bool
}

func (s *skippedURLs) add(row int, url string) {
	if s.rows == 0 {
		s.first, s.example, s.urls = row, url, map[string]bool{}
	}
	s.rows++
	s.urls[url] = true
}

// grouped matches a whole number written with one kind of thousands
// separator: "1.234" (German), "1,234" (English), "1'234" (Swiss).
var grouped = regexp.MustCompile(`^(?:\d{1,3}(?:\.\d{3})+|\d{1,3}(?:,\d{3})+|\d{1,3}(?:'\d{3})+)$`)

// parseCount reads clicks or impressions: a whole number of at least 0. An
// empty cell is missing: nil, and no error. A spreadsheet in a German locale
// writes thousands as "1.234"; since these counts are whole numbers, a dot or
// comma followed by groups of three digits can only be a thousands separator.
func parseCount(s string) (*float64, bool) {
	s = stripSpaces(s)
	if s == "" {
		return nil, true
	}
	if grouped.MatchString(s) {
		s = strings.NewReplacer(".", "", ",", "", "'", "").Replace(s)
	}
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v != math.Trunc(v) {
		return nil, false
	}
	return &v, true
}

// parsePosition reads an average position: a decimal number, with a point
// or a comma ("3.5", "3,5"). Search Console positions start at 1, so 0 can
// only mean "not reported" and reads as missing.
func parsePosition(s string) (*float64, bool) {
	s = stripSpaces(s)
	if s == "" {
		return nil, true
	}
	if strings.Contains(s, ".") && strings.Contains(s, ",") {
		return nil, false
	}
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return nil, false
	}
	if v == 0 {
		return nil, true
	}
	return &v, true
}

// parseDate reads a YYYY-MM-DD date. An empty cell is unknown: "", and no
// error.
func parseDate(s string) (string, bool) {
	if s == "" {
		return "", true
	}
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return "", false
	}
	return d.Format(time.DateOnly), true
}

// stripSpaces removes the spaces a spreadsheet may put into a number,
// including the no-break and narrow no-break spaces some locales group
// thousands with.
func stripSpaces(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', ' ', ' ':
			return -1
		}
		return r
	}, s)
}

func blank(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
