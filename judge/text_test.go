package judge

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/mapping"
)

func TestMark(t *testing.T) {
	text := "Ein Urlaub auf Sardinien ist schön."
	tests := []struct {
		sp   content.Span
		want string
	}{
		{content.Span{Start: 4, End: 24}, "Ein «Urlaub auf Sardinien» ist schön."},
		{content.Span{Start: 0, End: 3}, "«Ein» Urlaub auf Sardinien ist schön."},
		{content.Span{Start: 25, End: len(text)}, "Ein Urlaub auf Sardinien «ist schön.»"},
		{content.Span{Start: 5, End: 5}, text},
		{content.Span{Start: -1, End: 3}, text},
		{content.Span{Start: 30, End: 99}, text},
	}
	for _, tc := range tests {
		if got := Mark(text, tc.sp); got != tc.want {
			t.Errorf("Mark(%v) = %q, want %q", tc.sp, got, tc.want)
		}
	}
	if got := Mark("Grüße", content.Span{Start: 3, End: 5}); got != "Grüße" {
		t.Errorf("a span that cuts ü in two must leave the text alone, got %q", got)
	}
}

func page() *content.Page {
	return &content.Page{
		Title: "Sardinien Urlaub: die besten Tipps",
		H1:    "Sardinien Urlaub",
		Paragraphs: []content.Paragraph{
			{Kind: content.KindHeading, Text: "Anreise"},
			{Kind: content.KindParagraph, Text: "Die Fähre ab Genua braucht zwölf Stunden."},
			{Kind: content.KindParagraph, Text: "Ein Urlaub auf Sardinien lohnt sich im Mai."},
			{Kind: content.KindHeading, Text: "Strände"},
			{Kind: content.KindParagraph, Text: "Cala Goloritzé ist nur zu Fuß erreichbar."},
		},
	}
}

func TestContextMarksTheAnchorInItsParagraphOnly(t *testing.T) {
	p := page()
	got := Context(p, 2, content.Span{Start: 4, End: 24}, 1, 1)
	want := "Die Fähre ab Genua braucht zwölf Stunden.\nEin «Urlaub auf Sardinien» lohnt sich im Mai.\nStrände"
	if got != want {
		t.Errorf("Context =\n%q\nwant\n%q", got, want)
	}
	if got := Context(p, 0, content.Span{Start: 0, End: 7}, 3, 0); got != "«Anreise»" {
		t.Errorf("at the start: %q", got)
	}
	if Context(p, 9, content.Span{}, 1, 1) != "" || Context(nil, 0, content.Span{}, 1, 1) != "" {
		t.Error("an index outside the page gives no context")
	}
}

func TestProfile(t *testing.T) {
	tgt := mapping.Target{URL: "https://www.example.com/sardinien-urlaub/", MainKeyword: "Sardinien Urlaub", Keywords: []string{"Urlaub auf Sardinien", "Sardinien Reisen"}}
	got := Profile(tgt, page())
	for _, want := range []string{
		"URL: https://www.example.com/sardinien-urlaub/",
		"Title: Sardinien Urlaub: die besten Tipps",
		"H1: Sardinien Urlaub",
		"Main keyword: Sardinien Urlaub",
		"Keywords: Urlaub auf Sardinien, Sardinien Reisen",
		"Headings: Anreise · Strände",
		"Text: Die Fähre ab Genua",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("profile lacks %q:\n%s", want, got)
		}
	}

	only := Profile(tgt, nil)
	if !strings.Contains(only, "Main keyword: Sardinien Urlaub") || strings.Contains(only, "Title") {
		t.Errorf("without a page the profile holds what the mapping knows:\n%s", only)
	}

	long := page()
	for range 200 {
		long.Paragraphs = append(long.Paragraphs,
			content.Paragraph{Kind: content.KindHeading, Text: "Noch eine Überschrift"},
			content.Paragraph{Kind: content.KindParagraph, Text: "Ein langer Absatz über Buchten, Berge und Pecorino sardo."})
	}
	got = Profile(tgt, long)
	if n := utf8.RuneCountInString(got); n > MaxProfile {
		t.Errorf("profile is %d characters, want at most %d", n, MaxProfile)
	}
	if !strings.Contains(got, "Text: Die Fähre") || !strings.HasSuffix(got, "…") {
		t.Errorf("a long page keeps room for the text and marks the cut:\n%s", got)
	}
}
