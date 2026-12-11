package guard

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/KLIXPERT-io/interlink/mapping"
)

// What an exclusion applies to: the page is never edited (source), never
// linked to (target), or neither (both).
const (
	AppliesSource = "source"
	AppliesTarget = "target"
	AppliesBoth   = "both"
)

// ExclusionColumns are the columns of exclusions.csv (docs/INPUT-FORMATS.md §3).
var ExclusionColumns = []string{"url_pattern", "applies_to", "reason"}

// Exclusion is one row of exclusions.csv.
type Exclusion struct {
	Pattern Pattern `json:"pattern"`
	// AppliesTo is source, target or both.
	AppliesTo string `json:"applies_to"`
	// Reason is for people; it is passed on in the check's detail.
	Reason string `json:"reason,omitempty"`
	Row    int    `json:"row,omitempty"`
}

func (x Exclusion) covers(as string) bool { return x.AppliesTo == AppliesBoth || x.AppliesTo == as }

// why names the row in a check's detail: the pattern, and the reason when the
// file gives one.
func (x Exclusion) why() string {
	if x.Reason != "" {
		return fmt.Sprintf("%s (%s)", x.Pattern, x.Reason)
	}
	return x.Pattern.String()
}

// Exclusions are the pages the engine must not touch. A nil *Exclusions
// excludes nothing.
type Exclusions struct {
	Entries []Exclusion `json:"entries"`
}

// Source reports whether the page at the canonical URL u must not be edited,
// and why: the url_pattern that matched and its reason.
func (e *Exclusions) Source(u string) (bool, string) { return e.match(u, AppliesSource) }

// Target reports whether no link may point to the canonical URL u, and why.
func (e *Exclusions) Target(u string) (bool, string) { return e.match(u, AppliesTarget) }

func (e *Exclusions) match(u, as string) (bool, string) {
	if e == nil {
		return false, ""
	}
	for _, x := range e.Entries {
		if x.covers(as) && !x.Pattern.Empty() && x.Pattern.Match(u) {
			return true, x.why()
		}
	}
	return false, ""
}

// ReadExclusions reads exclusions.csv (docs/INPUT-FORMATS.md §3). Every
// problem is an issue with the spreadsheet row; a row with an error is left
// out. Leaving a row out would let the engine touch a page the team wanted
// excluded, so a caller must refuse to run while mapping.HasErrors(issues)
// is true. The error is non-nil only when the input cannot be read as CSV.
func ReadExclusions(r io.Reader) (*Exclusions, []mapping.Issue, error) {
	t, issues, err := readTable(r, "exclusions.csv", ExclusionColumns, []string{"url_pattern"})
	if err != nil || t == nil {
		return &Exclusions{}, issues, err
	}
	out := &Exclusions{}
	for _, row := range t.rows {
		add := func(sev mapping.Severity, code, column, value, msg string) {
			issues = append(issues, mapping.Issue{Severity: sev, Code: code, Row: row.n, Column: column, Value: value, Message: msg})
		}
		raw := t.cell(row, "url_pattern")
		if raw == "" {
			add(mapping.Error, "missing_pattern", "url_pattern", "", "url_pattern is empty")
			continue
		}
		p, err := ParsePattern(raw)
		if err != nil {
			add(mapping.Error, "invalid_pattern", "url_pattern", raw, err.Error())
			continue
		}
		applies := strings.ToLower(t.cell(row, "applies_to"))
		if applies == "" {
			applies = AppliesBoth
		}
		if !slices.Contains([]string{AppliesSource, AppliesTarget, AppliesBoth}, applies) {
			add(mapping.Error, "invalid_applies_to", "applies_to", t.cell(row, "applies_to"), "applies_to must be source, target or both")
			continue
		}
		if prev := out.same(p, applies); prev != nil {
			add(mapping.Warning, "duplicate_pattern", "url_pattern", raw,
				fmt.Sprintf("row %d already excludes %s as %s", prev.Row, prev.Pattern, prev.AppliesTo))
		}
		out.Entries = append(out.Entries, Exclusion{Pattern: p, AppliesTo: applies, Reason: t.cell(row, "reason"), Row: row.n})
	}
	mapping.SortIssues(issues)
	return out, issues, nil
}

// same returns an earlier row with the same pattern whose applies_to
// overlaps, so the later row adds nothing.
func (e *Exclusions) same(p Pattern, applies string) *Exclusion {
	for i, x := range e.Entries {
		if x.Pattern.URL == p.URL && x.Pattern.Prefix == p.Prefix &&
			(x.AppliesTo == AppliesBoth || applies == AppliesBoth || x.AppliesTo == applies) {
			return &e.Entries[i]
		}
	}
	return nil
}
