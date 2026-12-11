// Package textnorm normalises text for phrase matching.
//
// Three keys decide when two phrases count as "the same", from strict to loose:
//
//   - Key: the folded words joined by one space. "Sardinien-Urlaub" and
//     "sardinien  urlaub" have the same Key.
//   - CompactKey: the folded words with no separator, so the hyphenated, spaced
//     and compound spellings meet: "Sardinien-Urlaub", "Sardinien Urlaub" and
//     "Sardinienurlaub" share one CompactKey.
//   - BagKey: the stems of the content words, sorted, with function words
//     dropped. It ignores word order and inflection: "Urlaub auf Sardinien" and
//     "Sardinien Urlaub" share one BagKey, and so do "Reise" and "Reisen".
//
// Folding lowercases, applies Unicode NFC, writes the German special letters
// out (ä→ae, ö→oe, ü→ue, ß→ss) and strips any other diacritic (é→e). Words are
// runs of letters, digits and combining marks; everything else separates them,
// so matching is always by whole words: "Rom" never matches inside "Romantik".
//
// Everything here is pure: no I/O, no clock, no environment.
package textnorm

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	snowball "github.com/blevesearch/snowballstem"
	"github.com/blevesearch/snowballstem/english"
	"github.com/blevesearch/snowballstem/german"
	"golang.org/x/text/unicode/norm"
)

// Token is one word of a text. Norm is its folded form; Start and End are its
// byte offsets in the original string, so text[Start:End] is the word as
// written.
type Token struct {
	Norm  string
	Start int
	End   int
}

// Tokenize splits s into words. A word is a run of letters, digits and
// combining marks; every other rune ends it.
func Tokenize(s string) []Token {
	var out []Token
	start := -1
	for i, r := range s {
		if isWordRune(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out = append(out, Token{Norm: Fold(s[start:i]), Start: start, End: i})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, Token{Norm: Fold(s[start:]), Start: start, End: len(s)})
	}
	return out
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

// Fold lowercases s and removes the differences that should not keep two
// spellings of a word apart: ä→ae, ö→oe, ü→ue, ß→ss, and any other diacritic
// dropped.
func Fold(s string) string {
	s = norm.NFC.String(strings.ToLower(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case 'ä':
			b.WriteString("ae")
		case 'ö':
			b.WriteString("oe")
		case 'ü':
			b.WriteString("ue")
		case 'ß', 'ẞ':
			b.WriteString("ss")
		default:
			if r < utf8.RuneSelf {
				b.WriteRune(r)
				continue
			}
			for _, d := range norm.NFD.String(string(r)) {
				if !unicode.Is(unicode.Mn, d) {
					b.WriteRune(d)
				}
			}
		}
	}
	return b.String()
}

// Words returns the folded words of s.
func Words(s string) []string {
	toks := Tokenize(s)
	out := make([]string, len(toks))
	for i, t := range toks {
		out[i] = t.Norm
	}
	return out
}

// Key is the folded words of s joined by one space.
func Key(s string) string { return strings.Join(Words(s), " ") }

// CompactKey is the folded words of s with no separator between them.
func CompactKey(s string) string { return strings.Join(Words(s), "") }

// Analyzer holds what differs between languages: the stemmer and the list of
// function words that may sit between the words of a phrase.
type Analyzer struct {
	lang  string
	stop  map[string]bool
	stemm func(*snowball.Env) bool
}

var analyzers = map[string]*Analyzer{
	"de": {lang: "de", stemm: german.Stem, stop: set(
		"auf", "in", "im", "ins", "am", "an", "nach", "zu", "zum", "zur", "bei", "mit",
		"von", "vom", "fuer", "ueber", "aus", "der", "die", "das", "dem", "den", "des",
		"ein", "eine", "einen", "einem", "einer", "eines", "und",
	)},
	"en": {lang: "en", stemm: english.Stem, stop: set(
		"a", "an", "the", "in", "on", "at", "to", "for", "of", "and", "with", "from", "by",
	)},
}

func set(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// Supported lists the language codes For accepts.
func Supported() []string {
	out := make([]string, 0, len(analyzers))
	for k := range analyzers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// For returns the analyzer for a language code ("de", "en").
func For(lang string) (*Analyzer, error) {
	if a, ok := analyzers[strings.ToLower(lang)]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("textnorm: unsupported language %q (supported: %s)", lang, strings.Join(Supported(), ", "))
}

// Lang is the analyzer's language code.
func (a *Analyzer) Lang() string { return a.lang }

// IsStopword reports whether a folded word is a function word of the language.
func (a *Analyzer) IsStopword(folded string) bool { return a.stop[folded] }

// Stem returns the stem of one word, folded. The stemmer runs on the
// lowercased word with its umlauts intact, which is what the Snowball German
// algorithm expects, and the result is folded afterwards.
func (a *Analyzer) Stem(word string) string {
	env := snowball.NewEnv(norm.NFC.String(strings.ToLower(word)))
	a.stemm(env)
	return Fold(env.Current())
}

// BagKey is the sorted stems of the content words of s, joined by one space.
// Function words are dropped unless the phrase consists of nothing else.
func (a *Analyzer) BagKey(s string) string {
	toks := Tokenize(s)
	stems := make([]string, 0, len(toks))
	for _, t := range toks {
		if a.stop[t.Norm] {
			continue
		}
		stems = append(stems, a.Stem(s[t.Start:t.End]))
	}
	if len(stems) == 0 {
		for _, t := range toks {
			stems = append(stems, a.Stem(s[t.Start:t.End]))
		}
	}
	slices.Sort(stems)
	return strings.Join(stems, " ")
}
