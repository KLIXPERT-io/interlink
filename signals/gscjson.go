package signals

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/KLIXPERT-io/interlink/mapping"
)

// gscOutput is what gsc-cli prints for `gsc analytics query … --output json`:
// the envelope {"data": …, "meta": …}, where data holds the Search Analytics
// rows as the Google API client encodes them. ReadGSCJSON also takes the data
// object alone, without the envelope.
type gscOutput struct {
	Data *gscData `json:"data"`
	Meta struct {
		// CachedAt is when gsc-cli fetched a cached response from Google.
		CachedAt string `json:"cached_at"`
	} `json:"meta"`
	// Rows is set when the input is the data object without the envelope.
	Rows *[]map[string]json.RawMessage `json:"rows"`
	// Error is what gsc-cli prints, on stderr, when a call fails.
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type gscData struct {
	Rows *[]map[string]json.RawMessage `json:"rows"`
}

// ReadGSCJSON reads the JSON gsc-cli prints for a Search Analytics query by
// page:
//
//	gsc analytics query sc-domain:example.com --dimensions page,query --all --output json
//	gsc analytics query sc-domain:example.com --dimensions page --all --output json
//
// Each row is {"keys": [page, query…], "clicks", "impressions", "ctr",
// "position"}; page must be the first dimension. The rows are summed per page
// like ReadCSV's.
//
// Two differences from the CSV follow from how gsc-cli writes the rows. The
// Google API client leaves out a metric that is 0, so an absent clicks or
// impressions field is 0, not missing; an explicit null is missing. And the
// output names neither the property nor the date range, so Table.Property
// and Table.Period stay empty for the caller to set (run gsc-cli with an
// explicit --range YYYY-MM-DD:YYYY-MM-DD to know it). Table.Date is the day
// gsc-cli fetched the data, when it came from gsc-cli's cache.
//
// Issues name the row by its position in data.rows, from 1. The error is
// non-nil only when the input is not gsc-cli's JSON at all, or is the error
// gsc-cli printed instead of data.
func ReadGSCJSON(r io.Reader, source string) (*Table, []mapping.Issue, error) {
	var out gscOutput
	if err := json.NewDecoder(r).Decode(&out); err != nil {
		return nil, nil, fmt.Errorf("signals: not gsc-cli JSON: %w", err)
	}
	if out.Error != nil {
		return nil, nil, fmt.Errorf("signals: gsc-cli reported %s: %s", out.Error.Code, out.Error.Message)
	}
	rowsPtr := out.Rows
	if out.Data != nil {
		rowsPtr = out.Data.Rows
	}
	if rowsPtr == nil {
		return nil, nil, fmt.Errorf("signals: not gsc-cli analytics output: no data.rows")
	}
	rows := *rowsPtr

	t := &Table{Source: source, Pages: map[string]Evidence{}}
	if at, err := time.Parse(time.RFC3339, out.Meta.CachedAt); err == nil {
		t.Date = at.UTC().Format(time.DateOnly)
	}
	var issues []mapping.Issue
	add := func(sev mapping.Severity, code string, row int, column, value, msg string) {
		issues = append(issues, mapping.Issue{Severity: sev, Code: code, Row: row, Column: column, Value: value, Message: msg})
	}

	pages := make([]string, len(rows))
	anyPage := false
	for i, raw := range rows {
		var keys []string
		_ = json.Unmarshal(raw["keys"], &keys) // a missing or odd keys field leaves no page
		if len(keys) > 0 {
			pages[i] = keys[0]
			if _, code := pageKey(keys[0]); code != "invalid_url" {
				anyPage = true
			}
		}
	}
	if len(rows) > 0 && !anyPage {
		add(mapping.Error, "missing_column", 0, "keys", "",
			"the rows have no page dimension; run gsc analytics query with --dimensions page or --dimensions page,query, page first")
		return t, issues, nil
	}

	var obsRows []obs
	skipped := skippedURLs{}
	for i, raw := range rows {
		row := i + 1
		page, code := pageKey(pages[i])
		switch code {
		case "invalid_url":
			add(mapping.Error, "invalid_url", row, "keys", pages[i], "the first key must be the page as an absolute http or https URL; the row is skipped")
			continue
		case "url_has_query":
			skipped.add(row, pages[i])
			continue
		}
		o := obs{page: page}
		ok := true
		for _, m := range []struct {
			name   string
			dst    **float64
			absent *float64
		}{
			{"clicks", &o.clicks, ptr(0)},
			{"impressions", &o.impressions, ptr(0)},
			{"position", &o.position, nil},
		} {
			v, good := jsonMetric(raw, m.name, m.absent)
			if !good {
				add(mapping.Error, "invalid_number", row, m.name, string(raw[m.name]), m.name+" must be a number of at least 0; the row is skipped")
				ok = false
			}
			*m.dst = v
		}
		if ok {
			obsRows = append(obsRows, o)
		}
	}
	if n := skipped.rows; n > 0 {
		add(mapping.Warning, "url_has_query", skipped.first, "keys", skipped.example,
			fmt.Sprintf("%d rows for %d URLs with a query string are not used: the engine's pages are canonical URLs without parameters", n, len(skipped.urls)))
	}
	fill(t, obsRows)
	mapping.SortIssues(issues)
	return t, issues, nil
}

// jsonMetric reads one metric of a row. An absent field gives absent (the
// API client drops zero metrics, so for counts that is 0); null is missing.
// A position of 0 is never real (positions start at 1) and reads as missing.
func jsonMetric(row map[string]json.RawMessage, name string, absent *float64) (*float64, bool) {
	raw, ok := row[name]
	if !ok {
		return clone(absent), true
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, true
	}
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil || v < 0 {
		return nil, false
	}
	if name == "position" && v == 0 {
		return nil, true
	}
	return &v, true
}
