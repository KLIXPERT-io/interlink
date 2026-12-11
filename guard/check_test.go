package guard

import (
	"slices"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/mapping"
	"github.com/KLIXPERT-io/interlink/match"
	"github.com/KLIXPERT-io/interlink/textnorm"
)

const (
	sardinienURL = "https://www.example.com/sardinien-urlaub/"
	tippsURL     = "https://www.example.com/reiseblog/sardinien/sardinien-tipps/"
	romURL       = "https://www.example.com/rom/"
)

func de(t *testing.T) *textnorm.Analyzer {
	t.Helper()
	a, err := textnorm.For("de")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// hitIn finds the anchor in the text and returns the hit for the target.
func hitIn(text, anchor string, targets ...string) match.Hit {
	i := strings.Index(text, anchor)
	if i < 0 {
		panic("anchor not in text: " + anchor)
	}
	return match.Hit{Span: content.Span{Start: i, End: i + len(anchor)}, Anchor: anchor, Targets: targets}
}

// ilaExample2 is ILA example 2: a blog post about Sardinia mentions "Urlaub
// auf Sardinien", which may link to the Sardinien Urlaub hub.
func ilaExample2(t *testing.T) Input {
	text := "Wer einen Urlaub auf Sardinien plant, findet hier zehn Tipps für die Insel."
	src := &content.Page{
		Ref:    content.Ref{Collection: "posts", ID: "17", Locale: "de"},
		URL:    tippsURL,
		Title:  "Sardinien Tipps: zehn Ideen für die Insel",
		Status: content.StatusPublished,
		Paragraphs: []content.Paragraph{
			{Kind: content.KindHeading, Text: "Sardinien Tipps", Pos: 0},
			{Kind: content.KindParagraph, Text: text, Pos: 1},
		},
	}
	target := mapping.Target{URL: sardinienURL, MainKeyword: "Sardinien Urlaub", Language: "de", Status: "active"}
	return Input{
		Analyzer:  de(t),
		Source:    src,
		Para:      1,
		Hit:       hitIn(text, "Urlaub auf Sardinien", sardinienURL),
		Target:    target,
		Protector: Protection(de(t), src, nil, nil),
	}
}

func failed(checks []Check) []Reason {
	var out []Reason
	for _, c := range checks {
		if !c.Pass {
			out = append(out, c.Rule)
		}
	}
	return out
}

func TestEvaluatePassesTheILAExample(t *testing.T) {
	checks := Evaluate(ilaExample2(t))
	if !Passed(checks) {
		t.Fatalf("failed: %+v", checks)
	}
	if len(checks) != len(Rules) {
		t.Fatalf("%d checks for %d rules", len(checks), len(Rules))
	}
	for i, c := range checks {
		if c.Rule != Rules[i] {
			t.Fatalf("check %d is %s, want %s", i, c.Rule, Rules[i])
		}
	}
	if _, ok := FirstFailure(checks); ok {
		t.Fatal("FirstFailure found a failure")
	}
}

func TestEvaluateRules(t *testing.T) {
	tests := []struct {
		name   string
		change func(in *Input)
		want   []Reason
		detail string
	}{
		{"inside a link", func(in *Input) {
			p := &in.Source.Paragraphs[1]
			p.Linked = []content.Span{in.Hit.Span}
			in.Source.Links = []content.Link{{Para: 1, Span: in.Hit.Span, Anchor: in.Hit.Anchor, Target: romURL}}
		}, []Reason{InsideLink}, `inside the link "Urlaub auf Sardinien" to ` + romURL},
		{"heading", func(in *Input) {
			in.Para = 0
			in.Hit = hitIn("Sardinien Tipps", "Sardinien", sardinienURL)
		}, []Reason{NotEditorial, Protected}, "heading"},
		{"no such paragraph", func(in *Input) { in.Para = 9 },
			[]Reason{InsideLink, NotEditorial, Protected, MixedFormat}, "no paragraph 9"},
		{"self link by URL", func(in *Input) { in.Source.URL = sardinienURL }, []Reason{SelfLink}, "source page is the target"},
		{"self link by document", func(in *Input) {
			in.TargetPage = &content.Page{Ref: content.Ref{Collection: "posts", ID: "17", Locale: "en"}}
		}, []Reason{SelfLink}, "document"},
		{"self link through the document map", func(in *Input) {
			in.Source.URL = ""
			in.Docs = map[string]string{"posts/17": sardinienURL}
		}, []Reason{SelfLink}, "URL is the target"},
		{"already linked by URL", func(in *Input) {
			in.Source.Links = []content.Link{{Para: 3, Anchor: "hier", Target: sardinienURL}}
		}, []Reason{AlreadyLinked}, `"hier"`},
		{"already linked by document key", func(in *Input) {
			in.TargetPage = &content.Page{Ref: content.Ref{Collection: "pages", ID: "4", Locale: "de"}, URL: sardinienURL}
			in.Source.Links = []content.Link{{Para: -1, Anchor: "Sardinien", Target: content.DocTarget(content.Ref{Collection: "pages", ID: "4"})}}
		}, []Reason{AlreadyLinked}, ""},
		{"already linked, document known only from the map", func(in *Input) {
			in.Docs = map[string]string{"pages/4": sardinienURL}
			in.Source.Links = []content.Link{{Anchor: "Insel", Type: content.LinkInternal, Doc: &content.Ref{Collection: "pages", ID: "4"}, Target: "https://www.example.com/alt/"}}
		}, []Reason{AlreadyLinked}, ""},
		{"a link to another page is fine", func(in *Input) {
			in.Source.Links = []content.Link{{Anchor: "Rom", Target: romURL}}
		}, nil, ""},
		{"protected main keyword of the source, in another order", func(in *Input) {
			in.Protector = Protection(in.Analyzer, in.Source, &mapping.Target{URL: tippsURL, MainKeyword: "Sardinien Urlaub"}, nil)
		}, []Reason{Protected}, "main keyword of this page"},
		{"never_anchor, same phrase in another spelling", func(in *Input) {
			in.Target.NeverAnchor = []string{"Sardinien-Urlaub"}
		}, []Reason{NeverAnchor}, `forbids "Sardinien-Urlaub"`},
		{"never_anchor around the anchor", func(in *Input) {
			in.Target.NeverAnchor = []string{"Urlaub auf Sardinien plant"}
		}, []Reason{NeverAnchor}, "part of"},
		{"never_anchor without an analyzer falls back to the target language", func(in *Input) {
			in.Analyzer = nil
			in.Target.NeverAnchor = []string{"Sardinien Urlaub"}
		}, []Reason{NeverAnchor}, ""},
		{"never_anchor of another phrase is fine", func(in *Input) {
			in.Target.NeverAnchor = []string{"Sardinien Wetter"}
		}, nil, ""},
		{"ambiguous", func(in *Input) {
			in.Hit.Targets = []string{romURL, sardinienURL}
		}, []Reason{Ambiguous}, "2 targets"},
		{"paused target", func(in *Input) { in.Target.Status = "paused" }, []Reason{TargetPaused}, "paused"},
		{"empty status counts as active", func(in *Input) { in.Target.Status = "" }, nil, ""},
		{"target not ok", func(in *Input) {
			in.State = TargetState{Checked: true, Detail: "301 to /sardinien/"}
		}, []Reason{TargetNotOK}, "301"},
		{"unchecked target passes", func(in *Input) { in.State = TargetState{} }, nil, ""},
		{"excluded source", func(in *Input) {
			p, _ := ParsePattern("https://www.example.com/reiseblog/*")
			in.Exclusions = &Exclusions{Entries: []Exclusion{{Pattern: p, AppliesTo: AppliesSource, Reason: "Archiv"}}}
		}, []Reason{ExcludedSource}, "Archiv"},
		{"excluded target", func(in *Input) {
			p, _ := ParsePattern(sardinienURL)
			in.Exclusions = &Exclusions{Entries: []Exclusion{{Pattern: p, AppliesTo: AppliesBoth}}}
		}, []Reason{ExcludedTarget}, sardinienURL},
		{"pending draft", func(in *Input) { in.Source.NewerDraft = true }, []Reason{PendingDraft}, "draft"},
		{"rejected before", func(in *Input) { in.Rejected = true }, []Reason{RejectedBefore}, "rejected"},
		{"mixed formatting", func(in *Input) {
			in.Source.Paragraphs[1].Runs = []content.Run{
				{Span: content.Span{Start: 0, End: 20}, Node: "0"},
				{Span: content.Span{Start: 20, End: 80}, Format: 1, Node: "1"},
			}
		}, []Reason{MixedFormat}, "formatting"},
		{"uniform formatting", func(in *Input) {
			in.Source.Paragraphs[1].Runs = []content.Run{{Span: content.Span{Start: 0, End: 80}, Format: 2, Node: "0"}}
		}, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := ilaExample2(t)
			tt.change(&in)
			checks := Evaluate(in)
			if got := failed(checks); !slices.Equal(got, tt.want) {
				t.Fatalf("failed %v, want %v\n%+v", got, tt.want, checks)
			}
			if len(tt.want) == 0 {
				return
			}
			first, ok := FirstFailure(checks)
			if !ok || first.Rule != tt.want[0] {
				t.Fatalf("FirstFailure = %+v", first)
			}
			if !strings.Contains(first.Detail, tt.detail) {
				t.Errorf("detail %q does not mention %q", first.Detail, tt.detail)
			}
		})
	}
}

func TestEvaluateWithoutSource(t *testing.T) {
	checks := Evaluate(Input{Hit: match.Hit{Targets: []string{sardinienURL}}, Target: mapping.Target{URL: sardinienURL}})
	if Passed(checks) {
		t.Fatal("a candidate without a source page passed")
	}
}

func TestProtection(t *testing.T) {
	a := de(t)
	src := &content.Page{
		URL:   "https://www.example.com/angebote/rom-reisen/",
		Title: "Rom Reisen 2027: Romantik am Tiber | Example Reisen",
		H1:    "Rom Reisen mit Bestpreisgarantie",
	}
	entry := &mapping.Target{URL: src.URL, MainKeyword: "Rom Reisen", Keywords: []string{"Städtereise Rom"}, Protected: []string{"Ferien wie früher"}}
	all, _ := ParsePattern("https://www.example.com/angebote/*")
	other, _ := ParsePattern("https://www.example.com/blog/*")
	project := []ProtectedPhrase{
		{Phrase: "Bestpreisgarantie", Reason: "Marke"},
		{Phrase: "Frühbucherrabatt", Pattern: all},
		{Phrase: "Kreta Urlaub", Pattern: other},
	}
	p := Protection(a, src, entry, project)

	var got []string
	for _, pp := range p.Phrases() {
		got = append(got, pp.Phrase+" ("+pp.Reason+")")
	}
	want := []string{
		"Rom Reisen (main keyword of this page)",
		"Städtereise Rom (keyword of this page)",
		"Ferien wie früher (protected column of the mapping)",
		"Rom Reisen 2027 (title of this page)",
		"Romantik am Tiber (title of this page)",
		"Example Reisen (title of this page)",
		"Rom Reisen mit Bestpreisgarantie (H1 of this page)",
		"Bestpreisgarantie (Marke)",
		"Frühbucherrabatt (protected.csv)",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("phrases\n got %q\nwant %q", got, want)
	}

	tests := []struct {
		text, anchor string
		want         string
	}{
		{"Unsere Reisen nach Rom sind beliebt.", "Rom", "Rom Reisen"},
		{"Ein Abend voller Romantik am Tiber.", "Tiber", "Romantik am Tiber"},
		{"Die Romantik ist überall.", "Romantik", ""}, // a title word alone is not protected
		{"Mit unserem Frühbucherrabatt sparen.", "Frühbucherrabatt", "Frühbucherrabatt"},
		{"Ein Kreta Urlaub ist schön.", "Kreta Urlaub", ""}, // pattern for other pages
		{"Ferien wie früher auf Kreta.", "Kreta", ""},
		{"Ferien wie früher auf Kreta.", "früher", "Ferien wie früher"},
		{"Unsere Städtereisen nach Rom.", "Städtereisen", "Städtereise Rom"},
	}
	for _, tt := range tests {
		h := hitIn(tt.text, tt.anchor)
		phrase, ok := p.Covers(tt.text, h.Span)
		if ok != (tt.want != "") || phrase != tt.want {
			t.Errorf("Covers(%q, %q) = %q, %v; want %q", tt.text, tt.anchor, phrase, ok, tt.want)
		}
	}

	var none *Protector
	if _, ok := none.Covers("Rom Reisen", content.Span{Start: 0, End: 3}); ok || none.Phrases() != nil {
		t.Error("nil protector protects something")
	}
	if p := Protection(a, &content.Page{}, nil, []ProtectedPhrase{{Phrase: "Rom", Pattern: all}}); len(p.Phrases()) != 0 {
		t.Error("a pattern matched a page without URL")
	}
}
