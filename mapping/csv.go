package mapping

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/KLIXPERT-io/interlink/textnorm"
)

// Columns are the CSV header names the importer reads, in template order.
var Columns = []string{
	"id", "url", "main_keyword", "keywords", "link_variants", "never_anchor",
	"protected", "cluster", "role", "priority", "language", "market", "status", "notes",
}

var requiredColumns = []string{"url", "main_keyword"}

// ListSeparator separates several phrases in one cell. A line break inside
// the cell works too.
const ListSeparator = "|"

// Options fill in what the file leaves open.
type Options struct {
	// Language and Market apply to rows whose own cell is empty.
	Language string
	Market   string
	Project  string
	// Source names the file in the snapshot, for people reading reports.
	Source string
	// Now is the import time; zero means time.Now().
	Now time.Time
}

// Import reads a mapping CSV and checks it. It returns the sealed snapshot
// and every issue found. The snapshot is usable only when HasErrors(issues)
// is false. The error is non-nil only when the file cannot be read as CSV.
func Import(r io.Reader, opt Options) (*Snapshot, []Issue, error) {
	s, issues, err := ReadCSV(r, opt)
	if err != nil {
		return nil, nil, err
	}
	issues = append(issues, Validate(s)...)
	SortIssues(issues)
	return s, issues, nil
}

// ReadCSV parses a mapping CSV into a sealed snapshot. It reports problems
// with single cells (an unparseable URL, an unknown role); Validate reports
// problems between rows.
func ReadCSV(r io.Reader, opt Options) (*Snapshot, []Issue, error) {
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
			return nil, nil, fmt.Errorf("mapping: not valid CSV at line %d: %w", pe.Line, pe.Err)
		}
		return nil, nil, fmt.Errorf("mapping: read CSV: %w", err)
	}

	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}
	s := &Snapshot{Project: opt.Project, Source: opt.Source, ImportedAt: now.UTC().Truncate(time.Second)}
	var issues []Issue

	if len(records) == 0 {
		issues = append(issues, Issue{Severity: Error, Code: "empty_file", Message: "the file has no header row"})
		s.Seal()
		return s, issues, nil
	}

	col := map[string]int{}
	for i, h := range records[0] {
		name := strings.ToLower(strings.TrimSpace(h))
		switch {
		case name == "":
			continue
		case !slices.Contains(Columns, name):
			issues = append(issues, Issue{Severity: Warning, Code: "unknown_column", Row: 1, Column: h,
				Message: fmt.Sprintf("column %q is not read; known columns: %s", h, strings.Join(Columns, ", "))})
		case hasKey(col, name):
			issues = append(issues, Issue{Severity: Error, Code: "duplicate_column", Row: 1, Column: name,
				Message: fmt.Sprintf("column %q appears twice", name)})
		default:
			col[name] = i
		}
	}
	for _, req := range requiredColumns {
		if !hasKey(col, req) {
			issues = append(issues, Issue{Severity: Error, Code: "missing_column", Row: 1, Column: req,
				Message: fmt.Sprintf("required column %q is missing", req)})
		}
	}
	if HasErrors(issues) {
		s.Seal()
		return s, issues, nil
	}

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
		t, rowIssues := parseRow(row, cell, opt)
		issues = append(issues, rowIssues...)
		s.Targets = append(s.Targets, t)
	}
	if len(s.Targets) == 0 {
		issues = append(issues, Issue{Severity: Error, Code: "no_targets", Message: "the file has a header but no rows"})
	}
	s.Seal()
	return s, issues, nil
}

func parseRow(row int, cell func(string) string, opt Options) (Target, []Issue) {
	var issues []Issue
	add := func(sev Severity, code, column, value, msg string) {
		issues = append(issues, Issue{Severity: sev, Code: code, Row: row, Column: column, Value: value, Message: msg})
	}

	t := Target{Row: row, ID: cell("id"), Notes: cell("notes"), Cluster: cell("cluster")}

	rawURL := cell("url")
	switch canon, err := CanonicalURL(rawURL); {
	case rawURL == "":
		add(Error, "missing_url", "url", "", "url is empty")
	case err != nil:
		var uerr *URLError
		if !errors.As(err, &uerr) {
			uerr = &URLError{Code: "invalid_url", Message: err.Error()}
		}
		add(Error, uerr.Code, "url", rawURL, uerr.Message)
		t.URL = rawURL
	default:
		t.URL = canon
	}

	t.MainKeyword = phrase(cell("main_keyword"))
	if t.MainKeyword == "" {
		add(Error, "missing_main_keyword", "main_keyword", "", "main_keyword is empty")
	}

	var dropped []string
	t.Keywords, dropped = list(cell("keywords"), []string{t.MainKeyword})
	for _, d := range dropped {
		add(Warning, "duplicate_keyword", "keywords", d, fmt.Sprintf("%q repeats the main keyword or another keyword of this row and is ignored", d))
	}
	t.LinkVariants, dropped = list(cell("link_variants"), t.SEOPhrases())
	for _, d := range dropped {
		add(Warning, "redundant_variant", "link_variants", d, fmt.Sprintf("%q is already a keyword of this row and is ignored", d))
	}
	t.NeverAnchor, _ = list(cell("never_anchor"), nil)
	t.Protected, _ = list(cell("protected"), nil)

	if v := strings.ToLower(cell("role")); v != "" {
		if slices.Contains(Roles, v) {
			t.Role = v
		} else {
			add(Error, "invalid_role", "role", cell("role"), "role must be one of: "+strings.Join(Roles, ", "))
		}
	}

	if v := cell("priority"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 5 {
			add(Error, "invalid_priority", "priority", v, "priority must be a whole number from 1 (highest) to 5, or empty")
		} else {
			t.Priority = &p
		}
	}

	t.Language = strings.ToLower(cell("language"))
	if t.Language == "" {
		t.Language = strings.ToLower(strings.TrimSpace(opt.Language))
	}
	if t.Language == "" {
		add(Error, "missing_language", "language", "", "language is empty and no default was given (--language de)")
	} else if _, err := textnorm.For(t.Language); err != nil {
		add(Error, "unsupported_language", "language", t.Language, "language must be one of: "+strings.Join(textnorm.Supported(), ", "))
	}

	t.Market = strings.ToUpper(cell("market"))
	if t.Market == "" {
		t.Market = strings.ToUpper(strings.TrimSpace(opt.Market))
	}

	t.Status = strings.ToLower(cell("status"))
	if t.Status == "" {
		t.Status = "active"
	} else if !slices.Contains(Statuses, t.Status) {
		add(Error, "invalid_status", "status", cell("status"), "status must be one of: "+strings.Join(Statuses, ", "))
	}
	return t, issues
}

// list splits a cell into phrases on "|" and line breaks, trims them, and
// drops empty ones and ones whose Key repeats an earlier phrase or one of
// exclude. It returns the kept phrases and the dropped repeats.
func list(cellValue string, exclude []string) (kept, dropped []string) {
	seen := map[string]bool{}
	for _, e := range exclude {
		seen[textnorm.Key(e)] = true
	}
	parts := strings.FieldsFunc(cellValue, func(r rune) bool { return r == '|' || r == '\n' || r == '\r' })
	for _, p := range parts {
		p = phrase(p)
		if p == "" {
			continue
		}
		k := textnorm.Key(p)
		if seen[k] {
			dropped = append(dropped, p)
			continue
		}
		seen[k] = true
		kept = append(kept, p)
	}
	return kept, dropped
}

// phrase trims a phrase and collapses runs of white space to one space.
func phrase(s string) string { return strings.Join(strings.Fields(s), " ") }

func blank(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func hasKey(m map[string]int, k string) bool {
	_, ok := m[k]
	return ok
}

// URLError says why CanonicalURL refused a URL. Code is the issue code the
// importer reports for it (invalid_url, url_has_query, url_has_fragment).
type URLError struct{ Code, Message string }

func (e *URLError) Error() string { return e.Code + ": " + e.Message }

// CanonicalURL checks a target URL and returns its canonical spelling: an
// absolute http(s) URL with a lowercase host, no default port, and "/" for an
// empty path. The path keeps its case and its trailing slash, because both
// matter to a web server. Query strings and fragments are refused: a target
// page is a canonical page, not a filtered view of one. A refusal is a
// *URLError.
func CanonicalURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", &URLError{"invalid_url", "url must be an absolute http or https URL, e.g. https://www.example.com/page/"}
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", &URLError{"url_has_query", "url has a query string; a target must be a canonical page without parameters"}
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return "", &URLError{"url_has_fragment", "url has a #fragment; use the page URL"}
	}
	if u.User != nil {
		return "", &URLError{"invalid_url", "url must not contain user credentials"}
	}
	u.Scheme = strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	u.Host = host
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}
