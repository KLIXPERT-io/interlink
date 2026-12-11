package content

import "testing"

func TestRef(t *testing.T) {
	r := Ref{Collection: "pages", ID: "47", Locale: "de"}
	if r.String() != "pages/47@de" || r.Doc().String() != "pages/47" || r.IsZero() || !(Ref{}).IsZero() {
		t.Fatalf("ref: %q %q", r.String(), r.Doc().String())
	}
	if DocTarget(r) != "doc:pages/47" {
		t.Fatalf("doc target: %q", DocTarget(r))
	}
}

func TestSpans(t *testing.T) {
	a, b, c := Span{0, 5}, Span{4, 8}, Span{5, 8}
	if !a.Overlaps(b) || a.Overlaps(c) || !(Span{0, 8}).Contains(c) || a.Contains(b) {
		t.Fatal("span relations")
	}
}

func TestParagraphChecks(t *testing.T) {
	p := Paragraph{Text: "Urlaub auf Sardinien im Mai", Kind: KindParagraph,
		Runs:   []Run{{Span: Span{0, 11}, Format: 0}, {Span: Span{11, 20}, Format: 1}, {Span: Span{20, 27}, Format: 0}},
		Linked: []Span{{20, 27}}}
	if p.Words() != 5 {
		t.Fatalf("words: %d", p.Words())
	}
	if !p.Uniform(Span{0, 6}) || p.Uniform(Span{0, 20}) || !(Paragraph{}).Uniform(Span{0, 3}) {
		t.Fatal("uniform")
	}
	if !p.InsideLink(Span{18, 23}) || p.InsideLink(Span{0, 6}) {
		t.Fatal("inside link")
	}
	if KindHeading.Linkable() || !KindListItem.Linkable() {
		t.Fatal("linkable kinds")
	}
}

func TestPage(t *testing.T) {
	p := &Page{Paragraphs: []Paragraph{
		{Text: "Titel", Kind: KindHeading},
		{Text: "eins zwei drei", Kind: KindParagraph},
		{Text: "vier fünf", Kind: KindListItem},
	}, Links: []Link{{Target: "https://www.example.com/a", Anchor: "zwei"}}}
	if p.Words() != 5 {
		t.Fatalf("words skip headings: %d", p.Words())
	}
	if !p.LinksTo("https://www.example.com/a") || p.LinksTo("https://www.example.com/b") {
		t.Fatal("links to")
	}
	if got := p.Window(1, 1, 5); got != "Titel\neins zwei drei\nvier fünf" {
		t.Fatalf("window: %q", got)
	}
	p.Seal()
	h := p.Hash
	p.Links[0].Target = "https://www.example.com/b"
	p.Seal()
	if h == "" || h == p.Hash {
		t.Fatal("the page hash must cover the link targets")
	}
	if ParagraphHash("a") == ParagraphHash("b") || len(ParagraphHash("a")) != 16 {
		t.Fatal("paragraph hash")
	}
}
