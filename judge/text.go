package judge

import (
	"strings"
	"unicode/utf8"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/mapping"
	"github.com/KLIXPERT-io/interlink/model"
)

// The marks around the anchor in a context. Guillemets pointing outwards
// are rare in German body text, which quotes „so“ or »so«.
const (
	MarkOpen  = "«"
	MarkClose = "»"
)

// Mark wraps the span sp of text in « ». A span that does not fit the text,
// or that cuts a character in two, leaves the text as it is: a context
// without a mark is less useful to the model, a broken one misleads it.
func Mark(text string, sp content.Span) string {
	if sp.Start < 0 || sp.End > len(text) || sp.Start >= sp.End ||
		!boundary(text, sp.Start) || !boundary(text, sp.End) {
		return text
	}
	return text[:sp.Start] + MarkOpen + text[sp.Start:sp.End] + MarkClose + text[sp.End:]
}

func boundary(s string, i int) bool { return i == len(s) || utf8.RuneStart(s[i]) }

// Context is what a model reads to judge a phrase: paragraph i of the page
// with the anchor sp marked, together with up to before paragraphs before
// it and after paragraphs after it (headings included, plan §7.1).
func Context(page *content.Page, i int, sp content.Span, before, after int) string {
	if page == nil || i < 0 || i >= len(page.Paragraphs) {
		return ""
	}
	lo, hi := max(i-before, 0), min(i+after+1, len(page.Paragraphs))
	parts := make([]string, 0, hi-lo)
	for j := lo; j < hi; j++ {
		text := page.Paragraphs[j].Text
		if j == i {
			text = Mark(text, sp)
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n")
}

// MaxProfile bounds a target profile, in characters. The profile is the
// reranker's document and part of the decider's input; small models judge
// a short, dense description better than a long page, and every character
// costs time on a CPU.
const MaxProfile = 1500

// maxHeadings bounds the share of the profile the headings may take, so the
// opening text always gets room.
const maxHeadings = 600

// Profile describes a target page for the models (plan §6.2 A): its URL,
// title, H1, main keyword and keywords from the mapping, the headings and
// the opening paragraphs. page may be nil when the target is not in the
// index; the profile then holds what the mapping knows. The result is at
// most MaxProfile characters.
func Profile(t mapping.Target, page *content.Page) string {
	var b strings.Builder
	line := func(label, value string) {
		if value = strings.TrimSpace(value); value != "" {
			b.WriteString(label + ": " + value + "\n")
		}
	}
	line("URL", t.URL)
	var title string
	if page != nil {
		title = page.Title
		line("Title", page.Title)
		if !strings.EqualFold(strings.TrimSpace(page.H1), strings.TrimSpace(page.Title)) {
			line("H1", page.H1)
		}
	}
	if !strings.EqualFold(strings.TrimSpace(t.MainKeyword), strings.TrimSpace(title)) {
		line("Main keyword", t.MainKeyword)
	}
	line("Keywords", strings.Join(t.Keywords, ", "))
	if page != nil {
		var heads, text []string
		for _, p := range page.Paragraphs {
			if p.Kind == content.KindHeading {
				heads = append(heads, strings.TrimSpace(p.Text))
			} else if s := strings.TrimSpace(p.Text); s != "" {
				text = append(text, s)
			}
		}
		line("Headings", cut(strings.Join(heads, " · "), maxHeadings))
		if rest := MaxProfile - utf8.RuneCountInString(b.String()) - len("Text: \n"); rest > 0 {
			line("Text", cut(strings.Join(text, " "), rest))
		}
	}
	return cut(strings.TrimRight(b.String(), "\n"), MaxProfile)
}

// cut shortens s to at most n characters, at a word boundary when there is
// one in the last fifth, with "…" marking the cut.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	if n <= 1 {
		return ""
	}
	r := []rune(s)[:n-1]
	out := string(r)
	if i := strings.LastIndexAny(out, " \n"); i > len(out)*4/5 {
		out = out[:i]
	}
	return strings.TrimRight(out, " \n,;:·") + "…"
}

// DefaultQuestions are the decider's questions (plan §7.1, stage 2). They
// are English because the decision models follow English instructions best;
// the text they ask about stays German. {anchor} stands for the candidate's
// anchor text.
var DefaultQuestions = []model.Question{
	{Name: "expect", Text: "Would a reader who clicks «{anchor}» in the text expect a page about the link target?"},
	{Name: "fit", Text: "Does a link on «{anchor}» fit what the sentence says?"},
}

// AnchorPlaceholder in a question's text is replaced by the anchor.
const AnchorPlaceholder = "{anchor}"

// questionsFor fills the anchor into the questions.
func questionsFor(qs []model.Question, anchor string) []model.Question {
	out := make([]model.Question, len(qs))
	for i, q := range qs {
		out[i] = model.Question{Name: q.Name, Text: strings.ReplaceAll(q.Text, AnchorPlaceholder, anchor)}
	}
	return out
}

// DeciderInput is the text the decider's questions are asked about: the
// context with the anchor marked, then the target's profile, each under a
// label that says what it is.
func DeciderInput(c Candidate) string {
	return "Text, with the phrase that would become a link marked " + MarkOpen + "like this" + MarkClose + ":\n" +
		strings.TrimSpace(c.Context) +
		"\n\nLink target, the page the link would lead to:\n" +
		strings.TrimSpace(c.Profile)
}
