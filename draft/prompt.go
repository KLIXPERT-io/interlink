package draft

import (
	"fmt"
	"strings"

	"github.com/KLIXPERT-io/interlink/model"
	"github.com/KLIXPERT-io/interlink/textnorm"
)

// Target is what the drafter is told about the page a link points to: the
// target profile of plan §6.2 A, in words.
type Target struct {
	Title       string `json:"title"`
	MainKeyword string `json:"main_keyword"`
	// Topics are what the page covers: its headings and the gist of its
	// first paragraphs.
	Topics []string `json:"topics,omitempty"`
}

// PromptInput is the material for one priority-2 draft.
type PromptInput struct {
	// Language is the page's language code; "de" when empty.
	Language string
	// Paragraph is the text to extend, exactly as it is stored.
	Paragraph string
	// Before and After are the neighbouring paragraphs, given as context
	// only.
	Before, After string
	Target        Target
	// Anchor is the phrase the new text must contain exactly once.
	Anchor string
	// Protected are the source page's protected phrases. The model is told
	// to leave them alone; Check verifies it.
	Protected []string
	// Avoid are sentences the engine already inserted elsewhere on the
	// site, so the model does not write the same sentence again. Pass a
	// handful of the most similar ones, not all of them.
	Avoid []string
	// MaxWords is the most words to add; 25 when zero.
	MaxWords int
	// N is how many candidates to ask for; 3 when zero.
	N int
}

// Prompt builds the request for a priority-2 draft (plan §6.2 E): the
// smallest edit that puts the anchor into the paragraph, as N complete
// paragraphs in a JSON array, which ParseCandidates reads. The instructions
// are in English, the requested text in the page's language.
//
// The prompt asks for the whole paragraph rather than only the new words, so
// the model sees where its text goes; Diff recovers the insertion and Check
// refuses any candidate that changed something else.
func Prompt(in PromptInput) model.DraftRequest {
	n := in.N
	if n <= 0 {
		n = 3
	}
	maxWords := in.MaxWords
	if maxWords <= 0 {
		maxWords = DefaultConstraints().MaxWords
	}
	lang := languageName(in.Language)
	ex := examplesFor(in.Language)

	var b strings.Builder
	fmt.Fprintf(&b, "Add a short piece of text to the paragraph below so that it contains the anchor phrase %q exactly once. "+
		"The anchor will link to the target page described below, so the new text must lead naturally to that page.\n\n", in.Anchor)
	b.WriteString("Rules:\n")
	rules := []string{
		"Either extend one sentence or add one new sentence. Change nothing else: every character of the paragraph stays as it is and where it is, including punctuation, spaces and line breaks.",
		fmt.Sprintf("Use the anchor phrase exactly once, spelled exactly as given: %q. Do not inflect it, split it or put other words inside it.", in.Anchor),
		fmt.Sprintf("Add at most %d words.", maxWords),
		fmt.Sprintf("Write in %s, in the tone of the paragraph. The new text must fit what the paragraph says.%s", lang, ex.address),
		fmt.Sprintf("No marketing superlatives (such as %s) and no stock phrases (such as %s).", ex.superlatives, ex.stock),
		"Do not add facts that the paragraph, its context or the target page do not support: no prices, dates, numbers or names of your own.",
		"Do not repeat a sentence of the paragraph or its context.",
	}
	if len(in.Protected) > 0 {
		rules = append(rules, "Do not insert text inside these phrases or change them: "+quoteAll(in.Protected)+".")
	}
	if len(in.Avoid) > 0 {
		rules = append(rules, "These sentences already appear elsewhere on the site. Do not write anything that resembles them:\n"+bulleted(in.Avoid, "   "))
	}
	for i, r := range rules {
		fmt.Fprintf(&b, "%d. %s\n", i+1, r)
	}

	b.WriteString("\n")
	writeTarget(&b, in.Target)
	if strings.TrimSpace(in.Before) != "" {
		fmt.Fprintf(&b, "\nContext before the paragraph (do not change it):\n<context>\n%s\n</context>\n", in.Before)
	}
	fmt.Fprintf(&b, "\nParagraph to edit:\n<paragraph>\n%s\n</paragraph>\n", in.Paragraph)
	if strings.TrimSpace(in.After) != "" {
		fmt.Fprintf(&b, "\nContext after the paragraph (do not change it):\n<context>\n%s\n</context>\n", in.After)
	}
	fmt.Fprintf(&b, "\nAnswer with a JSON array of %d strings and nothing else. Each string is the complete paragraph with your addition. "+
		"Make the %d variants differ in where and how they add the text. Escape quotation marks inside the strings as JSON requires.\n", n, n)

	return model.DraftRequest{
		System: fmt.Sprintf("You are a careful copy editor for a website in %s. You add one short piece of text to a paragraph so that it can carry an internal link. "+
			"You never rewrite, shorten or reorder the existing text. You answer only with JSON.", lang),
		Prompt: b.String(),
		N:      n,
		// Room for the whole JSON array: most backends return all
		// candidates in one answer. German runs at about three to four
		// characters per token.
		MaxTokens: n*(len(in.Paragraph)/3+maxWords*3+20) + 50,
	}
}

// ParseCandidates reads drafted paragraphs out of model answers. Each text
// may hold a JSON array of strings (also inside a code fence or with prose
// around it, or as objects with a "text" or "paragraph" field), or plain
// text with numbered or bulleted variants, or a single paragraph. Exact
// repeats are dropped. A backend may return all candidates in one text or
// one per text; both read the same.
func ParseCandidates(texts []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range texts {
		for _, c := range answerItems(t, false) {
			if c == "" || seen[c] {
				continue
			}
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// ParaphraseInput is the material for asking a model for anchor paraphrases.
type ParaphraseInput struct {
	// Language is the site's language code; "de" when empty.
	Language string
	Target   Target
	// Phrases are the target's mapping phrases: main keyword, keywords and
	// link variants. The model is told not to repeat them.
	Phrases []string
	// N is the most paraphrases to ask for; 10 when zero.
	N int
}

// ParaphrasePrompt builds the request for anchor paraphrases (plan §6.2 D):
// short phrases a page of the site would naturally contain when it mentions
// the target's topic, such as "Sommerurlaub am Strand" for a summer-holiday
// hub. ParseParaphrases reads the answer.
//
// A paraphrase is only something to look for. The matcher must still find it
// word for word in a paragraph before it can become an anchor, so the model
// never decides where a link goes.
func ParaphrasePrompt(in ParaphraseInput) model.DraftRequest {
	n := in.N
	if n <= 0 {
		n = 10
	}
	lang := languageName(in.Language)
	ex := examplesFor(in.Language)

	var b strings.Builder
	fmt.Fprintf(&b, "List up to %d short phrases, 1 to 6 words each, that pages of a website in %s would naturally contain in running text "+
		"when they mention the topic of the target page below, and that would make a good link text for a link to it.\n\n", n, lang)
	fmt.Fprintf(&b, "Example: for a page about summer holidays at the beach, %s.\n\n", ex.paraphrases)
	b.WriteString("Rules:\n")
	rules := []string{
		fmt.Sprintf("Write the phrases in %s, as they would appear in a sentence; an inflected form is fine.", lang),
		"Each phrase must point clearly to this page, not to a broader or a neighbouring topic.",
		fmt.Sprintf("No generic single words (such as %s), no brand names, no questions, no calls to action.", ex.generic),
	}
	if len(in.Phrases) > 0 {
		rules = append(rules, "Do not repeat these phrases, which are already known, nor mere spelling variants of them (hyphen, compound, word order): "+quoteAll(in.Phrases)+".")
	}
	for _, r := range rules {
		fmt.Fprintf(&b, "- %s\n", r)
	}
	b.WriteString("\n")
	writeTarget(&b, in.Target)
	b.WriteString("\nAnswer with a JSON array of strings and nothing else.\n")

	return model.DraftRequest{
		System: fmt.Sprintf("You know how websites in %s phrase their topics in running text. You suggest phrases and never invent facts. You answer only with JSON.", lang),
		Prompt: b.String(),
		// One answer holds the whole list.
		N:         1,
		MaxTokens: n*16 + 50,
	}
}

// maxParaphraseWords is the longest paraphrase kept. A longer one is a
// sentence, not a link text.
const maxParaphraseWords = 6

// ParseParaphrases reads anchor paraphrases out of model answers: a JSON
// array of strings, or one phrase per line. It drops phrases of more than six
// words, repeats, and phrases that are only another spelling of one of the
// mapping phrases (same CompactKey: case, umlauts, hyphens and compounds do
// not count), because the matcher finds those already.
func ParseParaphrases(texts []string, phrases []string) []string {
	seen := map[string]bool{}
	for _, p := range phrases {
		seen[textnorm.CompactKey(p)] = true
	}
	var out []string
	for _, t := range texts {
		for _, item := range answerItems(t, true) {
			p := cleanPhrase(item)
			words := len(textnorm.Tokenize(p))
			if words == 0 || words > maxParaphraseWords {
				continue
			}
			k := textnorm.CompactKey(p)
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, p)
		}
	}
	return out
}

// cleanPhrase strips what models put around a phrase: quotes, a trailing
// full stop, and an explanation after a dash, colon or parenthesis.
func cleanPhrase(s string) string {
	s = strings.TrimSpace(s)
	for _, sep := range []string{": ", " – ", " — ", " - ", " ("} {
		if i := strings.Index(s, sep); i > 0 {
			s = s[:i]
		}
	}
	s = strings.Trim(s, " \t\"'„“”‚‘’«»‹›.,;:!")
	return strings.Join(strings.Fields(s), " ")
}

type examples struct {
	superlatives, stock, generic, paraphrases, address string
}

// examplesFor gives the prompts' examples in the page's language, because a
// model recognises "traumhaft" as a superlative to avoid more readily than an
// English word it would have to translate first.
func examplesFor(lang string) examples {
	if l := strings.ToLower(lang); l == "" || l == "de" {
		return examples{
			superlatives: `"einzigartig", "unvergesslich", "traumhaft", "der beste"`,
			stock:        `"Hier erfahren Sie mehr", "Klicken Sie hier", "Mehr dazu in unserem Ratgeber"`,
			generic:      `"Urlaub", "Reise"`,
			paraphrases:  `"Sommerurlaub am Strand" or "Badeurlaub im Sommer"`,
			address:      " Keep the paragraph's form of address (du or Sie).",
		}
	}
	return examples{
		superlatives: `"unique", "unforgettable", "breathtaking", "the best"`,
		stock:        `"click here", "learn more here", "read our guide"`,
		generic:      `"holiday", "travel"`,
		paraphrases:  `"summer holiday by the sea" or "beach holiday in summer"`,
	}
}

func writeTarget(b *strings.Builder, t Target) {
	b.WriteString("Target page:\n")
	if t.Title != "" {
		fmt.Fprintf(b, "- Title: %s\n", t.Title)
	}
	if t.MainKeyword != "" {
		fmt.Fprintf(b, "- Main keyword: %s\n", t.MainKeyword)
	}
	if len(t.Topics) > 0 {
		fmt.Fprintf(b, "- Covers: %s\n", strings.Join(t.Topics, "; "))
	}
}

func quoteAll(phrases []string) string {
	q := make([]string, len(phrases))
	for i, p := range phrases {
		q[i] = fmt.Sprintf("%q", p)
	}
	return strings.Join(q, ", ")
}

func bulleted(lines []string, indent string) string {
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(indent + "- " + l)
	}
	return b.String()
}
