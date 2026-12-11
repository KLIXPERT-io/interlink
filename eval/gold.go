// Package eval measures the judge against a labelled test set, so models
// and thresholds are picked by numbers, not taste (plan §7.5).
//
// The test set is gold.csv: candidates the SEO team labelled, one per row.
// Run judges all of them with every model the judge has, keeping the raw
// answers; Measure turns answers and thresholds into the metrics the plan
// asks for (precision in the accept band, recall, the size of the review
// band, time and cost per 1,000 candidates); Calibrate searches the
// thresholds that accept the most while keeping precision above the bar.
// Calibration reuses the stored answers and calls no model.
//
// Everything here is pure except Run, which calls the models through the
// judge; the clock is passed in.
package eval

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/judge"
	"github.com/KLIXPERT-io/interlink/mapping"
)

// Label is a reviewer's verdict on a candidate link.
type Label string

// The labels (plan §7.5). Only LabelOK is a link that should be set.
const (
	LabelOK           Label = "ok"
	LabelWrongMeaning Label = "wrong_meaning"
	LabelWrongTarget  Label = "wrong_target"
	LabelNotHelpful   Label = "not_helpful"
)

// Labels lists the labels in the order the review sheet offers them.
var Labels = []Label{LabelOK, LabelWrongMeaning, LabelWrongTarget, LabelNotHelpful}

// GoldColumns are the CSV header names ReadGold reads.
var GoldColumns = []string{"source_url", "anchor", "target_url", "context", "profile", "derived", "label", "note"}

var requiredGold = []string{"source_url", "anchor", "target_url", "context", "label"}

// Item is one labelled candidate.
type Item struct {
	// Row is the spreadsheet row: the header is row 1.
	Row       int    `json:"row"`
	SourceURL string `json:"source_url"`
	Anchor    string `json:"anchor"`
	TargetURL string `json:"target_url"`
	// Context is the text around the anchor, with the anchor marked «». A
	// context the file left unmarked has its first occurrence of the
	// anchor marked.
	Context string `json:"context"`
	// Profile describes the target. It may be empty in the file; the caller
	// fills it from the index (judge.Profile) before Run.
	Profile string `json:"profile,omitempty"`
	Derived bool   `json:"derived,omitempty"`
	Label   Label  `json:"label"`
	Note    string `json:"note,omitempty"`
}

// Positive reports whether the link should be set.
func (it Item) Positive() bool { return it.Label == LabelOK }

// Candidate is the item as the judge sees it.
func (it Item) Candidate() judge.Candidate {
	return judge.Candidate{
		ID:      fmt.Sprintf("gold row %d", it.Row),
		Anchor:  it.Anchor,
		Context: it.Context,
		Profile: it.Profile,
		Derived: it.Derived,
	}
}

// ReadGold reads a gold.csv. It returns the usable items and every issue
// found; a row with an error is left out of the items, a row with only
// warnings is kept. The error is non-nil only when the file cannot be read
// as CSV. Issue codes are listed by Codes and explained by Fix.
func ReadGold(r io.Reader) ([]Item, []mapping.Issue, error) {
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
			return nil, nil, fmt.Errorf("eval: not valid CSV at line %d: %w", pe.Line, pe.Err)
		}
		return nil, nil, fmt.Errorf("eval: read CSV: %w", err)
	}

	var issues []mapping.Issue
	if len(records) == 0 {
		issues = append(issues, mapping.Issue{Severity: mapping.Error, Code: "empty_file", Message: "the file has no header row"})
		return nil, issues, nil
	}

	col := map[string]int{}
	for i, h := range records[0] {
		name := strings.ToLower(strings.TrimSpace(h))
		_, dup := col[name]
		switch {
		case name == "":
			continue
		case !slices.Contains(GoldColumns, name):
			issues = append(issues, mapping.Issue{Severity: mapping.Warning, Code: "unknown_column", Row: 1, Column: h,
				Message: fmt.Sprintf("column %q is not read; known columns: %s", h, strings.Join(GoldColumns, ", "))})
		case dup:
			issues = append(issues, mapping.Issue{Severity: mapping.Error, Code: "duplicate_column", Row: 1, Column: name,
				Message: fmt.Sprintf("column %q appears twice", name)})
		default:
			col[name] = i
		}
	}
	for _, req := range requiredGold {
		if _, ok := col[req]; !ok {
			issues = append(issues, mapping.Issue{Severity: mapping.Error, Code: "missing_column", Row: 1, Column: req,
				Message: fmt.Sprintf("required column %q is missing", req)})
		}
	}
	if mapping.HasErrors(issues) {
		mapping.SortIssues(issues)
		return nil, issues, nil
	}

	var items []Item
	seen := map[string]Item{}
	rows := 0
	for i, rec := range records[1:] {
		row := i + 2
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
		rows++
		it, rowIssues := parseRow(row, cell)
		issues = append(issues, rowIssues...)
		if mapping.HasErrors(rowIssues) {
			continue
		}
		key := it.SourceURL + "\x00" + it.Anchor + "\x00" + it.TargetURL + "\x00" + it.Context
		if prev, ok := seen[key]; ok {
			if prev.Label == it.Label {
				issues = append(issues, mapping.Issue{Severity: mapping.Warning, Code: "duplicate_item", Row: row, RelatedRows: []int{prev.Row},
					Message: fmt.Sprintf("the same candidate as row %d; the repeat is ignored", prev.Row)})
			} else {
				issues = append(issues, mapping.Issue{Severity: mapping.Error, Code: "conflicting_labels", Row: row, Column: "label", Value: string(it.Label), RelatedRows: []int{prev.Row},
					Message: fmt.Sprintf("the same candidate as row %d, labelled %s there and %s here; this row is ignored", prev.Row, prev.Label, it.Label)})
			}
			continue
		}
		seen[key] = it
		items = append(items, it)
	}
	if rows == 0 {
		issues = append(issues, mapping.Issue{Severity: mapping.Error, Code: "no_items", Message: "the file has a header but no rows"})
	}
	mapping.SortIssues(issues)
	return items, issues, nil
}

func parseRow(row int, cell func(string) string) (Item, []mapping.Issue) {
	var issues []mapping.Issue
	add := func(sev mapping.Severity, code, column, value, msg string) {
		issues = append(issues, mapping.Issue{Severity: sev, Code: code, Row: row, Column: column, Value: value, Message: msg})
	}
	it := Item{
		Row:       row,
		SourceURL: cell("source_url"),
		Anchor:    cell("anchor"),
		TargetURL: cell("target_url"),
		Context:   cell("context"),
		Profile:   cell("profile"),
		Note:      cell("note"),
	}
	for _, req := range []struct{ column, value, code string }{
		{column: "source_url", value: it.SourceURL, code: "missing_source_url"},
		{column: "anchor", value: it.Anchor, code: "missing_anchor"},
		{column: "target_url", value: it.TargetURL, code: "missing_target_url"},
		{column: "context", value: it.Context, code: "missing_context"},
	} {
		if req.value == "" {
			add(mapping.Error, req.code, req.column, "", req.column+" is empty")
		}
	}

	if raw := cell("label"); raw == "" {
		add(mapping.Error, "missing_label", "label", "", "label is empty")
	} else if l, ok := parseLabel(raw); ok {
		it.Label = l
	} else {
		add(mapping.Error, "invalid_label", "label", raw,
			fmt.Sprintf("label %q is not one of ok, wrong_meaning, wrong_target, not_helpful", raw))
	}

	if raw := cell("derived"); raw != "" {
		switch strings.ToLower(raw) {
		case "true", "yes", "1", "derived", "ja":
			it.Derived = true
		case "false", "no", "0", "nein":
		default:
			add(mapping.Error, "invalid_derived", "derived", raw, fmt.Sprintf("derived %q is not true or false", raw))
		}
	}

	if it.Anchor != "" && it.Context != "" && !marked(it.Context) {
		if sp, ok := find(it.Context, it.Anchor); ok {
			it.Context = judge.Mark(it.Context, sp)
		} else {
			add(mapping.Error, "anchor_not_in_context", "context", it.Anchor,
				fmt.Sprintf("the anchor %q does not occur in the context", it.Anchor))
		}
	}
	return it, issues
}

// parseLabel reads a label the way people type it: any case, with spaces
// or hyphens for the underscore, "link ok" for ok.
func parseLabel(s string) (Label, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer(" ", "_", "-", "_").Replace(s)
	if s == "link_ok" {
		s = "ok"
	}
	l := Label(s)
	return l, slices.Contains(Labels, l)
}

func marked(s string) bool {
	open := strings.Index(s, judge.MarkOpen)
	return open >= 0 && strings.Contains(s[open:], judge.MarkClose)
}

// find locates the first occurrence of anchor in text, ignoring case, by
// comparing rune for rune so the offsets stay those of text.
func find(text, anchor string) (content.Span, bool) {
	if i := strings.Index(text, anchor); i >= 0 {
		return content.Span{Start: i, End: i + len(anchor)}, true
	}
	n := utf8.RuneCountInString(anchor)
	for i := range text {
		j, k := i, 0
		for k < n && j < len(text) {
			_, size := utf8.DecodeRuneInString(text[j:])
			j += size
			k++
		}
		if k == n && strings.EqualFold(text[i:j], anchor) {
			return content.Span{Start: i, End: j}, true
		}
	}
	return content.Span{}, false
}

func blank(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}
