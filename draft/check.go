package draft

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/ledger"
	"github.com/KLIXPERT-io/interlink/textnorm"
)

// Constraints are the limits a drafted edit must keep (plan §6.2 E).
type Constraints struct {
	// MaxWords is the most words the insertion may add.
	MaxWords int `json:"max_words"`
	// MaxJaccard is the character 5-gram Jaccard similarity to another
	// engine-written sentence at which the insertion counts as a near-copy.
	MaxJaccard float64 `json:"max_jaccard"`
	// MaxCosine is the embedding cosine similarity at which the insertion
	// counts as a near-copy. Used only when CheckInput.Similar is set.
	MaxCosine float64 `json:"max_cosine"`
	// Language is the page's language code. Empty means the analyzer's.
	Language string `json:"language,omitempty"`
}

// DefaultConstraints are the plan's limits: about 25 words, and a near-copy
// at 0.6 character 5-gram Jaccard or 0.92 embedding cosine, for German.
func DefaultConstraints() Constraints {
	return Constraints{MaxWords: 25, MaxJaccard: 0.6, MaxCosine: 0.92, Language: "de"}
}

// withDefaults fills zero limits from DefaultConstraints, so a caller that
// sets one limit does not switch the others off by accident.
func (c Constraints) withDefaults() Constraints {
	d := DefaultConstraints()
	if c.MaxWords <= 0 {
		c.MaxWords = d.MaxWords
	}
	if c.MaxJaccard <= 0 {
		c.MaxJaccard = d.MaxJaccard
	}
	if c.MaxCosine <= 0 {
		c.MaxCosine = d.MaxCosine
	}
	return c
}

// CheckInput is one drafted candidate with what the checks need to know.
type CheckInput struct {
	// Original is the paragraph as it is now; Proposed is the candidate.
	Original string
	Proposed string
	// Anchor is the phrase that will carry the link. It must appear in the
	// inserted text.
	Anchor string
	// Protected are the source page's protected phrases (plan §6.1 step 3):
	// they must stay as they are and never become a link.
	Protected []string
	// Analyzer is the page language's analyzer. Nil means the one for
	// Constraints.Language, when there is one.
	Analyzer *textnorm.Analyzer
	// Others are sentences the engine has inserted elsewhere on the site.
	// The candidate must not be a near-copy of any of them.
	Others []string
	// Similar returns the embedding cosine similarity of two texts. Nil
	// skips the embedding check; the 5-gram check always runs. It is called
	// once per Other, so it should cache embeddings.
	Similar func(a, b string) (float64, error)
	// Constraints are the limits; zero fields take the defaults.
	Constraints Constraints
}

// Violation is one check a candidate failed.
type Violation struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// Result is what Check found out about one candidate.
type Result struct {
	// Insert is the single insertion that turns Original into Proposed. It
	// is zero when the candidate is not a single insertion.
	Insert ledger.Insert `json:"insert"`
	// Span is the anchor's byte range in Proposed, inside the inserted
	// text. It is zero when the anchor was not found there.
	Span content.Span `json:"span"`
	// Words is the number of words the insertion adds.
	Words      int         `json:"words"`
	Violations []Violation `json:"violations,omitempty"`
}

// OK reports whether the candidate passed every check.
func (r Result) OK() bool { return len(r.Violations) == 0 }

// Has reports whether the candidate failed the check with this code.
func (r Result) Has(code string) bool {
	for _, v := range r.Violations {
		if v.Code == code {
			return true
		}
	}
	return false
}

func (r *Result) add(code, format string, args ...any) {
	r.Violations = append(r.Violations, Violation{Code: code, Detail: fmt.Sprintf(format, args...)})
}

// Check runs the code checks of plan §6.2 E on one drafted candidate. Each
// failed check adds a Violation; a candidate is usable only when there are
// none. When the candidate is empty or not a single insertion, the other
// checks cannot run and Check reports only that.
func Check(in CheckInput) Result {
	c := in.Constraints.withDefaults()
	an := in.Analyzer
	lang := c.Language
	switch {
	case lang == "" && an != nil:
		lang = an.Lang()
	case lang == "":
		lang = "de"
	}
	if an == nil {
		an, _ = textnorm.For(lang) // stays nil for a language without one
	}

	var r Result
	if strings.TrimSpace(in.Proposed) == "" {
		r.add("empty", "the candidate is empty")
		return r
	}
	if in.Proposed == in.Original {
		r.add("empty", "the candidate adds nothing to the paragraph")
		return r
	}
	ins, ok := Diff(in.Original, in.Proposed)
	if !ok {
		r.add("not_single_insertion", "the candidate changes or removes text of the paragraph instead of only adding to it")
		return r
	}
	r.Insert = ins
	r.Words = countWords(ins.Text)
	if r.Words == 0 {
		r.add("empty", "the inserted text %q has no words", ins.Text)
		return r
	}
	insSpan := content.Span{Start: ins.At, End: ins.At + len(ins.Text)}
	origToks := textnorm.Tokenize(in.Original)
	propToks := textnorm.Tokenize(in.Proposed)

	// Protected phrases. A pure insertion keeps every character of the
	// original, so an occurrence can only be changed by text landing inside
	// it or glued onto its first or last word.
	protectedInProposed := make([][]content.Span, len(in.Protected))
	for i, ph := range in.Protected {
		protectedInProposed[i] = occurrences(in.Proposed, propToks, ph, an)
		for _, o := range occurrences(in.Original, origToks, ph, an) {
			moved, intact := shift(o, ins.At, len(ins.Text))
			if !intact || !hasSpan(protectedInProposed[i], moved) {
				r.add("protected_changed", "the insertion at byte %d changes the protected phrase %q (%q)",
					ins.At, ph, in.Original[o.Start:o.End])
				break
			}
		}
	}

	// The anchor: once, inside the inserted text, matched word for word.
	anchorWords := textnorm.Words(in.Anchor)
	var inside, across []content.Span
	for _, o := range keyOccurrences(propToks, anchorWords) {
		switch {
		case insSpan.Contains(o):
			inside = append(inside, o)
		case insSpan.Overlaps(o):
			across = append(across, o)
		}
	}
	switch {
	case len(anchorWords) == 0:
		r.add("anchor_missing", "no anchor phrase was given")
	case len(inside) == 0 && len(across) > 0:
		r.add("anchor_missing", "the anchor %q only occurs across the edge of the inserted text, partly in the original words", in.Anchor)
	case len(inside) == 0:
		r.add("anchor_missing", "the inserted text does not contain the anchor %q", in.Anchor)
	default:
		r.Span = inside[0]
		if len(inside) > 1 {
			r.add("anchor_repeated", "the inserted text contains the anchor %q %d times", in.Anchor, len(inside))
		} else if len(across) > 0 {
			r.add("anchor_repeated", "the anchor %q occurs once in the inserted text and again across its edge", in.Anchor)
		}
	}

	// The anchor must not be, or touch, a protected phrase: a protected
	// phrase never becomes a link.
	for i, ph := range in.Protected {
		if samePhrase(in.Anchor, ph, an) {
			r.add("anchor_protected", "the anchor %q is the protected phrase %q of the source page", in.Anchor, ph)
			break
		}
		if r.Span != (content.Span{}) && overlapsAny(protectedInProposed[i], r.Span) {
			r.add("anchor_protected", "the anchor %q overlaps the protected phrase %q", in.Anchor, ph)
			break
		}
	}

	if r.Words > c.MaxWords {
		r.add("too_long", "the insertion adds %d words; at most %d are allowed", r.Words, c.MaxWords)
	}

	nearCopy(&r, in, c)

	if wrong, detail := wrongLanguage(ins.Text, lang); wrong {
		r.add("wrong_language", "%s", detail)
	}
	return r
}

// nearCopy compares the insertion with the sentences the engine wrote
// elsewhere: first by character 5-grams, then, when the caller passed a
// similarity function, by embedding cosine. It reports the closest one.
func nearCopy(r *Result, in CheckInput, c Constraints) {
	text := r.Insert.Text
	bestJ, bestJOther := 0.0, ""
	for _, o := range in.Others {
		if j := Jaccard5(text, o); j > bestJ {
			bestJ, bestJOther = j, o
		}
	}
	if bestJ >= c.MaxJaccard {
		r.add("near_copy", "%.2f character 5-gram similarity (limit %.2f) to %q", bestJ, c.MaxJaccard, bestJOther)
		return
	}
	if in.Similar == nil {
		return
	}
	bestC, bestCOther := math.Inf(-1), ""
	for _, o := range in.Others {
		cos, err := in.Similar(text, o)
		if err != nil {
			// A check that could not run is not a pass: the candidate is
			// held back rather than published unchecked.
			r.add("check_failed", "the embedding similarity could not be computed: %v", err)
			return
		}
		if cos > bestC {
			bestC, bestCOther = cos, o
		}
	}
	if bestC >= c.MaxCosine {
		r.add("near_copy", "%.2f embedding similarity (limit %.2f) to %q", bestC, c.MaxCosine, bestCOther)
	}
}

// countWords counts the white-space separated pieces of s that hold at least
// one letter or digit, the way a reader counts words: "Sardinien-Urlaub" is
// one word and a lone dash is none.
func countWords(s string) int {
	n := 0
	for _, f := range strings.Fields(s) {
		if strings.IndexFunc(f, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0 {
			n++
		}
	}
	return n
}

// shift returns where an occurrence of the original lies in the proposed
// text after inserting k bytes at offset at. intact is false when the
// insertion lands inside the occurrence.
func shift(o content.Span, at, k int) (moved content.Span, intact bool) {
	switch {
	case o.End <= at:
		return o, true
	case o.Start >= at:
		return content.Span{Start: o.Start + k, End: o.End + k}, true
	}
	return content.Span{}, false
}

func hasSpan(spans []content.Span, s content.Span) bool {
	for _, x := range spans {
		if x == s {
			return true
		}
	}
	return false
}

func overlapsAny(spans []content.Span, s content.Span) bool {
	for _, x := range spans {
		if x.Overlaps(s) {
			return true
		}
	}
	return false
}

// keyOccurrences finds the runs of tokens whose folded words equal words:
// the textnorm.Key match. Case, umlaut spelling and hyphens do not matter;
// inflection and compounds do.
func keyOccurrences(toks []textnorm.Token, words []string) []content.Span {
	if len(words) == 0 {
		return nil
	}
	var out []content.Span
outer:
	for i := 0; i+len(words) <= len(toks); i++ {
		for q, w := range words {
			if toks[i+q].Norm != w {
				continue outer
			}
		}
		out = append(out, content.Span{Start: toks[i].Start, End: toks[i+len(words)-1].End})
	}
	return out
}

// occurrences finds a phrase in text more loosely than keyOccurrences, as
// the guard does for protected phrases: the same words, the compound or
// hyphenated spelling ("Sardinienurlaub" for "Sardinien Urlaub"), and, with
// an analyzer, inflected forms ("Sardinien-Urlaubs"). For protection a match
// too many is the safe side.
func occurrences(text string, toks []textnorm.Token, phrase string, an *textnorm.Analyzer) []content.Span {
	ptoks := textnorm.Tokenize(phrase)
	if len(ptoks) == 0 {
		return nil
	}
	compact := textnorm.CompactKey(phrase)
	var pstems, tstems []string
	if an != nil {
		pstems = make([]string, len(ptoks))
		for i, t := range ptoks {
			pstems[i] = an.Stem(phrase[t.Start:t.End])
		}
		tstems = make([]string, len(toks))
		for i, t := range toks {
			tstems[i] = an.Stem(text[t.Start:t.End])
		}
	}
	var out []content.Span
	for i := range toks {
		if end, ok := compactAt(toks, i, compact); ok {
			out = append(out, content.Span{Start: toks[i].Start, End: end})
			continue
		}
		if an != nil && i+len(pstems) <= len(toks) && equalAt(tstems, i, pstems) {
			out = append(out, content.Span{Start: toks[i].Start, End: toks[i+len(pstems)-1].End})
		}
	}
	return out
}

// compactAt reports whether the tokens from i on spell compact when joined
// without separators, and where the last of them ends.
func compactAt(toks []textnorm.Token, i int, compact string) (int, bool) {
	joined := ""
	for j := i; j < len(toks); j++ {
		joined += toks[j].Norm
		if !strings.HasPrefix(compact, joined) {
			return 0, false
		}
		if joined == compact {
			return toks[j].End, true
		}
	}
	return 0, false
}

func equalAt(s []string, i int, want []string) bool {
	for q, w := range want {
		if s[i+q] != w {
			return false
		}
	}
	return true
}

// samePhrase reports whether two phrases are the same for the matcher: same
// words, same compound spelling, or, with an analyzer, the same content
// words in any order and form.
func samePhrase(a, b string, an *textnorm.Analyzer) bool {
	if textnorm.CompactKey(a) == "" {
		return false
	}
	if textnorm.CompactKey(a) == textnorm.CompactKey(b) {
		return true
	}
	return an != nil && an.BagKey(a) == an.BagKey(b)
}
