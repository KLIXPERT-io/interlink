package draft

import (
	"fmt"
	"strings"

	"github.com/KLIXPERT-io/interlink/textnorm"
)

// functionWords are short words that are frequent in running text of one
// language and rare as words of the other, in folded form (ä→ae, ß→ss).
// Words both languages use ("in", "an", "was", "also", "will") are left out
// on purpose.
var functionWords = map[string]map[string]bool{
	"de": wordSet("der die das den dem des ein eine einen einem einer eines und ist sind " +
		"nicht mit fuer auf sich auch es zu zum zur im ins am vom von bei beim nach ueber " +
		"oder wie wir sie ihr ihre ihren ihrem unser unsere euch noch nur schon sehr wenn " +
		"dass kann koennen wird werden hier dort dieser diese dieses viele mehr gibt aus " +
		"oft ganz jeder jede jedes dabei damit denn doch"),
	"en": wordSet("the and is are of to for with on this that it you your be as at by from " +
		"or our we can have has its their which where when more there these those very " +
		"just than into about been were would should could they them"),
}

func wordSet(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

// minLanguageWords is the shortest insertion the language check judges.
// Below it, a few names or loanwords would decide the outcome.
const minLanguageWords = 4

// wrongLanguage is a cheap check that the inserted text is written in the
// page's language, for German and English pages. It counts the text's
// function words of each language, and for German also the words with ä, ö,
// ü or ß, and flags the text when the other language has at least two such
// words and more than the page's language.
//
// Its limits, on purpose: it only tells German from English; any other page
// language passes unchecked. Insertions of fewer than four words pass
// unchecked. It catches a sentence written wholly in the wrong language, the
// usual failure of a drafting model, but not a German sentence with a wrong
// English phrase in it, nor bad grammar or style; a German style check
// (text-cli's text lint) is the tool for those.
func wrongLanguage(text, lang string) (bool, string) {
	lang = strings.ToLower(lang)
	other := map[string]string{"de": "en", "en": "de"}[lang]
	if other == "" {
		return false, ""
	}
	toks := textnorm.Tokenize(text)
	if len(toks) < minLanguageWords {
		return false, ""
	}
	score := map[string]int{}
	for _, t := range toks {
		for l, words := range functionWords {
			if words[t.Norm] {
				score[l]++
			}
		}
		if strings.ContainsAny(text[t.Start:t.End], "äöüßÄÖÜẞ") {
			score["de"]++
		}
	}
	if score[other] >= 2 && score[other] > score[lang] {
		return true, fmt.Sprintf("the inserted text reads as %s, not %s (%d against %d typical words)",
			languageName(other), languageName(lang), score[other], score[lang])
	}
	return false, ""
}

// languageName is the English name of a language code, for prompts and
// messages.
func languageName(code string) string {
	switch strings.ToLower(code) {
	case "", "de":
		return "German"
	case "en":
		return "English"
	}
	return code
}
