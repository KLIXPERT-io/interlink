package signals

import (
	"errors"
	"strings"

	"github.com/KLIXPERT-io/interlink/mapping"
)

// Table is Search Console data per page, read from one export.
type Table struct {
	// Source names where the numbers came from: a file name or "gsc-cli".
	Source string `json:"source"`
	// Property is the Search Console property the data comes from,
	// "https://www.example.com/" or "sc-domain:example.com", when the input
	// names it. gsc-cli's JSON does not: the caller who ran it sets it.
	Property string `json:"property,omitempty"`
	// Period is the date range the data covers, "2026-11-01..2026-11-30",
	// when known. gsc-cli's JSON does not carry it either: the caller who
	// chose the --range sets it.
	Period string `json:"period,omitempty"`
	// Date is when the data was exported, when known.
	Date string `json:"date,omitempty"`
	// Pages holds the numbers per page, keyed by canonical URL
	// (mapping.CanonicalURL).
	Pages map[string]Evidence `json:"pages"`
}

// For returns the evidence for a page, or nil when the table has no data for
// it. The URL is canonicalised first, so "https://WWW.example.com/a/" finds
// "https://www.example.com/a/". The evidence names the table's source, date
// and period (the page's own period when its rows cover a narrower one), and
// is a copy: changing it does not change the table.
func (t *Table) For(url string) *Evidence {
	if t == nil {
		return nil
	}
	key, code := pageKey(url)
	if code != "" {
		key = url
	}
	e, ok := t.Pages[key]
	if !ok {
		return nil
	}
	e.Source, e.Date = t.Source, t.Date
	if e.Period == "" {
		e.Period = t.Period
	}
	e.Clicks, e.Impressions, e.CTR, e.Position = clone(e.Clicks), clone(e.Impressions), clone(e.CTR), clone(e.Position)
	return &e
}

func clone(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// pageKey is the canonical URL a page's numbers are filed under, or the
// issue code that says why a URL cannot be one. Search Console reports a
// jump link as the page URL with a #fragment; it counts for the page. A URL
// with a query string is a different URL from the canonical page (often a
// filtered or paginated view) and is not used.
func pageKey(raw string) (key, code string) {
	raw = strings.TrimSpace(raw)
	if i := strings.IndexByte(raw, '#'); i >= 0 {
		raw = raw[:i]
	}
	key, err := mapping.CanonicalURL(raw)
	if err != nil {
		var uerr *mapping.URLError
		if errors.As(err, &uerr) && uerr.Code == "url_has_query" {
			return "", "url_has_query"
		}
		return "", "invalid_url"
	}
	return key, ""
}

// obs is one row of input: one page, usually for one query.
type obs struct {
	page                          string
	clicks, impressions, position *float64
	// start and end are YYYY-MM-DD, empty when unknown.
	start, end string
}

// pageSum adds up the rows of one page.
type pageSum struct {
	clicks, impressions       float64
	hasClicks, hasImpressions bool
	// Position weighted by impressions, over the rows that have both.
	weighted, weight float64
	// Plain position sum, for pages whose rows lack impressions.
	plain   float64
	plainN  int
	minDate string
	maxDate string
}

func (s *pageSum) add(o obs) {
	if o.clicks != nil {
		s.clicks += *o.clicks
		s.hasClicks = true
	}
	if o.impressions != nil {
		s.impressions += *o.impressions
		s.hasImpressions = true
	}
	if o.position != nil {
		s.plain += *o.position
		s.plainN++
		if o.impressions != nil && *o.impressions > 0 {
			s.weighted += *o.position * *o.impressions
			s.weight += *o.impressions
		}
	}
	s.minDate, s.maxDate = widen(s.minDate, s.maxDate, o.start, o.end)
}

// evidence turns the sums into the page's evidence. A value no row had stays
// nil. The position is the impressions-weighted mean when any row has both a
// position and impressions, which is how Search Console averages it; else
// the plain mean.
func (s *pageSum) evidence(page string) Evidence {
	e := Evidence{Page: page, Period: period(s.minDate, s.maxDate)}
	if s.hasClicks {
		e.Clicks = ptr(s.clicks)
	}
	if s.hasImpressions {
		e.Impressions = ptr(s.impressions)
	}
	if s.hasClicks && s.hasImpressions && s.impressions > 0 {
		e.CTR = ptr(s.clicks / s.impressions)
	}
	switch {
	case s.weight > 0:
		e.Position = ptr(s.weighted / s.weight)
	case s.plainN > 0:
		e.Position = ptr(s.plain / float64(s.plainN))
	}
	return e
}

func ptr(v float64) *float64 { return &v }

// widen extends the date range lo..hi by start..end. Dates are YYYY-MM-DD,
// so they compare as strings; an empty one is unknown.
func widen(lo, hi, start, end string) (string, string) {
	if start != "" && (lo == "" || start < lo) {
		lo = start
	}
	if end != "" && (hi == "" || end > hi) {
		hi = end
	}
	return lo, hi
}

// period writes a date range as Evidence.Period does, or "" when either end
// is unknown.
func period(lo, hi string) string {
	if lo == "" || hi == "" {
		return ""
	}
	return lo + ".." + hi
}

// fill sums the rows per page into t.Pages and sets t.Period from them.
func fill(t *Table, rows []obs) {
	sums := map[string]*pageSum{}
	var lo, hi string
	for _, o := range rows {
		s := sums[o.page]
		if s == nil {
			s = &pageSum{}
			sums[o.page] = s
		}
		s.add(o)
		lo, hi = widen(lo, hi, o.start, o.end)
	}
	t.Pages = make(map[string]Evidence, len(sums))
	for page, s := range sums {
		t.Pages[page] = s.evidence(page)
	}
	if p := period(lo, hi); p != "" {
		t.Period = p
	}
}
