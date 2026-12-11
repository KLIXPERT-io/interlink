package guard

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/mapping"
	"github.com/KLIXPERT-io/interlink/match"
	"github.com/KLIXPERT-io/interlink/textnorm"
)

// ProtectedColumns are the columns of protected.csv (docs/INPUT-FORMATS.md §4).
var ProtectedColumns = []string{"phrase", "url_pattern", "reason"}

// ProtectedPhrase is a phrase that must never become a link or be reworded:
// one row of protected.csv, or one phrase a Protector collected for a page.
type ProtectedPhrase struct {
	Phrase string `json:"phrase"`
	// Pattern says on which pages the phrase is protected; empty means
	// everywhere.
	Pattern Pattern `json:"pattern"`
	// Reason is for people. For phrases a Protector collected from the page
	// itself it says where the phrase comes from ("title of this page").
	Reason string `json:"reason,omitempty"`
	// Row is the spreadsheet row in protected.csv; 0 for collected phrases.
	Row int `json:"row,omitempty"`
}

// ReadProtected reads protected.csv (docs/INPUT-FORMATS.md §4). A row with an
// error is left out, and a phrase that is not protected can be linked, so a
// caller must refuse to run while mapping.HasErrors(issues) is true. The
// error is non-nil only when the input cannot be read as CSV.
func ReadProtected(r io.Reader) ([]ProtectedPhrase, []mapping.Issue, error) {
	t, issues, err := readTable(r, "protected.csv", ProtectedColumns, []string{"phrase"})
	if err != nil || t == nil {
		return nil, issues, err
	}
	var out []ProtectedPhrase
	seen := map[string]int{} // Key + pattern → row
	for _, row := range t.rows {
		add := func(sev mapping.Severity, code, column, value, msg string) {
			issues = append(issues, mapping.Issue{Severity: sev, Code: code, Row: row.n, Column: column, Value: value, Message: msg})
		}
		phrase := strings.Join(strings.Fields(t.cell(row, "phrase")), " ")
		if textnorm.Key(phrase) == "" {
			add(mapping.Error, "missing_phrase", "phrase", phrase, "phrase is empty or has no word in it")
			continue
		}
		raw := t.cell(row, "url_pattern")
		p, err := ParsePattern(raw)
		if err != nil {
			add(mapping.Error, "invalid_pattern", "url_pattern", raw, err.Error())
			continue
		}
		k := textnorm.Key(phrase) + "\x00" + p.URL + "\x00" + strconv.FormatBool(p.Prefix)
		if prev, ok := seen[k]; ok {
			add(mapping.Warning, "duplicate_phrase", "phrase", phrase,
				fmt.Sprintf("row %d already protects %q on the same pages; this row is ignored", prev, phrase))
			continue
		}
		seen[k] = row.n
		out = append(out, ProtectedPhrase{Phrase: phrase, Pattern: p, Reason: t.cell(row, "reason"), Row: row.n})
	}
	mapping.SortIssues(issues)
	return out, issues, nil
}

// Protector knows the protected phrases of one source page and finds them in
// its paragraphs (plan §6.1 step 3, ILA §4 C basic rule). A nil *Protector
// protects nothing.
type Protector struct {
	phrases []ProtectedPhrase
	ix      *match.Index
}

// Protection collects the protected phrases of the source page src:
//
//   - from its mapping entry srcEntry (nil when the page is not a target):
//     the main keyword, the keywords and the protected column;
//   - its title and H1, split at punctuation (match.Segments). A hit never
//     crosses punctuation, so a title such as "Sardinien Urlaub: Tipps" is
//     protected as the phrases "Sardinien Urlaub" and "Tipps", each only
//     where the whole phrase occurs, never word by word;
//   - every project phrase whose url_pattern matches the page's URL, or is
//     empty.
//
// The phrases are found with the matcher's rules, so "Urlaub auf Sardinien"
// in the text is protected on a page whose main keyword is "Sardinien
// Urlaub". A phrase that repeats an earlier one is kept once, with the first
// reason. The analyzer a must not be nil.
func Protection(a *textnorm.Analyzer, src *content.Page, srcEntry *mapping.Target, project []ProtectedPhrase) *Protector {
	p := &Protector{}
	seen := map[string]bool{}
	add := func(pp ProtectedPhrase) {
		k := textnorm.Key(pp.Phrase)
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		p.phrases = append(p.phrases, pp)
	}
	if srcEntry != nil {
		add(ProtectedPhrase{Phrase: srcEntry.MainKeyword, Reason: "main keyword of this page"})
		for _, k := range srcEntry.Keywords {
			add(ProtectedPhrase{Phrase: k, Reason: "keyword of this page"})
		}
		for _, k := range srcEntry.Protected {
			add(ProtectedPhrase{Phrase: k, Reason: "protected column of the mapping"})
		}
	}
	url := ""
	if src != nil {
		url = src.URL
		for _, s := range match.Segments(src.Title) {
			add(ProtectedPhrase{Phrase: s, Reason: "title of this page"})
		}
		for _, s := range match.Segments(src.H1) {
			add(ProtectedPhrase{Phrase: s, Reason: "H1 of this page"})
		}
	}
	for _, pp := range project {
		if pp.Pattern.Match(url) {
			if pp.Reason == "" {
				pp.Reason = "protected.csv"
			}
			add(pp)
		}
	}
	phrases := make([]match.Phrase, len(p.phrases))
	for i, pp := range p.phrases {
		// The target is a label: the phrase's index, to find its reason again.
		phrases[i] = match.Phrase{Text: pp.Phrase, Target: strconv.Itoa(i)}
	}
	p.ix = match.New(a, phrases, match.Options{})
	return p
}

// Phrases lists the protected phrases in the order they were collected: the
// page's protection set, for the review sheet (Optimize C).
func (p *Protector) Phrases() []ProtectedPhrase {
	if p == nil {
		return nil
	}
	return slices.Clone(p.phrases)
}

// Covers reports whether the span sp of text overlaps an occurrence of a
// protected phrase, and which phrase.
func (p *Protector) Covers(text string, sp content.Span) (phrase string, ok bool) {
	pp, ok := p.cover(text, sp)
	return pp.Phrase, ok
}

func (p *Protector) cover(text string, sp content.Span) (ProtectedPhrase, bool) {
	if p == nil || len(p.phrases) == 0 {
		return ProtectedPhrase{}, false
	}
	for _, h := range p.ix.All(text) {
		if !h.Span.Overlaps(sp) {
			continue
		}
		first := len(p.phrases)
		for _, t := range h.Targets {
			if i, err := strconv.Atoi(t); err == nil {
				first = min(first, i)
			}
		}
		if first < len(p.phrases) {
			return p.phrases[first], true
		}
	}
	return ProtectedPhrase{}, false
}
