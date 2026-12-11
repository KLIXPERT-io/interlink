package draft

import (
	"unicode"
	"unicode/utf8"

	"github.com/KLIXPERT-io/interlink/ledger"
)

// Diff finds the single insertion that turns original into proposed:
// proposed == original[:At] + Text + original[At:]. It reports false when
// proposed is not original with one piece of text added, which includes an
// unchanged or shorter text.
//
// The same insertion can often be placed at several offsets: adding " und am
// Meer" after "am Meer" gives the same result as adding " am Meer und" after
// the word before. Every such offset yields the same proposed text, so the
// choice only matters to people reading the insertion and to the anchor
// check. Diff prefers, in this order, an offset that does not glue the new
// text onto a word, a text that starts with a space, an offset right after
// the end of a sentence, and then the latest offset, because drafted text
// usually extends what comes before it.
func Diff(original, proposed string) (ledger.Insert, bool) {
	n, m := len(original), len(proposed)
	k := m - n
	if k <= 0 {
		return ledger.Insert{}, false
	}
	// The insertion point can be no later than the common prefix and no
	// earlier than where the common suffix begins.
	p := 0
	for p < n && original[p] == proposed[p] {
		p++
	}
	s := 0
	for s < n && original[n-1-s] == proposed[m-1-s] {
		s++
	}
	best, bestScore := -1, -1
	for at := n - s; at <= p; at++ {
		if at < n && !utf8.RuneStart(original[at]) {
			continue // never split a UTF-8 sequence
		}
		if sc := placement(original, proposed[at:at+k], at); sc >= bestScore {
			best, bestScore = at, sc
		}
	}
	if best < 0 {
		return ledger.Insert{}, false
	}
	return ledger.Insert{At: best, Text: proposed[best : best+k]}, true
}

// placement scores how natural it reads to insert text at offset at of
// original. Higher is better.
func placement(original, text string, at int) int {
	before, _ := utf8.DecodeLastRuneInString(original[:at])
	after, _ := utf8.DecodeRuneInString(original[at:])
	first, _ := utf8.DecodeRuneInString(text)
	last, _ := utf8.DecodeLastRuneInString(text)
	score := 0
	glued := isWordRune(before) && isWordRune(first) || isWordRune(last) && isWordRune(after)
	if !glued {
		score += 4
	}
	if unicode.IsSpace(first) {
		score += 2
		if at == len(original) || isSentenceEnd(before) {
			score++
		}
	}
	return score
}

// isWordRune matches textnorm's notion of a word character, so "inside a
// word" means the same here as in matching.
func isWordRune(r rune) bool {
	return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r))
}

func isSentenceEnd(r rune) bool {
	switch r {
	case '.', '!', '?', ':', '…':
		return true
	}
	return false
}
