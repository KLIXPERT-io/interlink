package match

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/mapping"
	"github.com/KLIXPERT-io/interlink/textnorm"
)

const (
	sardinien = "https://www.example.com/sardinien-urlaub/"
	kreta     = "https://www.example.com/kreta-urlaub/"
	rom       = "https://www.example.com/rom/"
	romantik  = "https://www.example.com/romantik-hotels/"
	toskana   = "https://www.example.com/toskana/"
	urlaub    = "https://www.example.com/urlaub/"
	inseln    = "https://www.example.com/griechische-inseln/"
	reisen    = "https://www.example.com/sardinien-reisen/"
)

func de(t testing.TB) *textnorm.Analyzer {
	t.Helper()
	a, err := textnorm.For("de")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func travel(t testing.TB) *Index {
	return New(de(t), []Phrase{
		{Text: "Sardinien Urlaub", Target: sardinien, Source: SourceMainKeyword},
		{Text: "Kreta Urlaub", Target: kreta, Source: SourceMainKeyword},
		{Text: "Rom", Target: rom, Source: SourceMainKeyword},
		{Text: "Romantik Hotels", Target: romantik, Source: SourceMainKeyword},
		{Text: "Urlaub in der Toskana", Target: toskana, Source: SourceMainKeyword},
		{Text: "Urlaub", Target: urlaub, Source: SourceMainKeyword},
		{Text: "griechische Inseln", Target: inseln, Source: SourceMainKeyword},
	}, Options{})
}

// got renders hits compactly: anchor→target(via), "?" for ambiguous ones.
func got(hits []Hit) []string {
	var out []string
	for _, h := range hits {
		name := strings.Join(h.Targets, "+")
		for _, u := range []string{sardinien, kreta, rom, romantik, toskana, urlaub, inseln, reisen} {
			name = strings.ReplaceAll(name, u, strings.TrimSuffix(strings.TrimPrefix(u, "https://www.example.com/"), "/"))
		}
		s := fmt.Sprintf("%s→%s(%s)", h.Anchor, name, h.Via)
		if h.Derived {
			s += "*"
		}
		if h.Ambiguous() {
			s = "?" + s
		}
		out = append(out, s)
	}
	return out
}

func TestFind(t *testing.T) {
	ix := travel(t)
	tests := []struct {
		name, text string
		want       []string
	}{
		{"exact, any case", "Unser SARDINIEN URLAUB begann im Mai.",
			[]string{"SARDINIEN URLAUB→sardinien-urlaub(exact)"}},
		{"hyphen is a separator like a space", "Der Sardinien-Urlaub war schön.",
			[]string{"Sardinien-Urlaub→sardinien-urlaub(exact)"}},
		{"compound meets the spaced phrase", "Der Sardinienurlaub war schön.",
			[]string{"Sardinienurlaub→sardinien-urlaub(compact)"}},
		{"inflected compound", "Die Kosten des Sardinienurlaubs.",
			[]string{"Sardinienurlaubs→sardinien-urlaub(stem)"}},
		{"inflection word by word", "Die Planung des Kreta-Urlaubs dauert.",
			[]string{"Kreta-Urlaubs→kreta-urlaub(stem)"}},
		{"adjective inflection", "Auf den griechischen Inseln ist es warm.",
			[]string{"griechischen Inseln→griechische-inseln(stem)"}},
		{"word order with function words is derived", "Ein Urlaub auf Sardinien lohnt sich.",
			[]string{"Urlaub auf Sardinien→sardinien-urlaub(order)*"}},
		{"word order without function words", "Ein Urlaub Sardinien?",
			[]string{"Urlaub Sardinien→sardinien-urlaub(order)*"}},
		{"phrase written with function words, matched exactly", "Urlaub in der Toskana ist teuer.",
			[]string{"Urlaub in der Toskana→toskana(exact)"}},
		{"phrase written with function words, other order", "Ein Toskana-Urlaub ist teuer.",
			[]string{"Toskana-Urlaub→toskana(order)*"}},
		{"Rom never matches inside Romantik", "Die Romantik dieser Stadt.", nil},
		{"Rom as a word", "Wir fahren nach Rom.", []string{"Rom→rom(exact)"}},
		{"Rom and Romantik Hotels side by side", "In Rom gibt es Romantik-Hotels.",
			[]string{"Rom→rom(exact)", "Romantik-Hotels→romantik-hotels(exact)"}},
		{"longest match wins over a nested phrase", "Mein Kreta Urlaub.",
			[]string{"Kreta Urlaub→kreta-urlaub(exact)"}},
		{"shorter phrase alone still matches", "Endlich Urlaub!", []string{"Urlaub→urlaub(exact)"}},
		{"never across a line break", "Wir lieben Sardinien\nUrlaub machen wir dort.",
			[]string{"Urlaub→urlaub(exact)"}},
		{"never across a sentence end", "Wir lieben Sardinien. Urlaub machen wir dort.",
			[]string{"Urlaub→urlaub(exact)"}},
		{"never across a comma", "Sardinien, Urlaub, Sonne.", []string{"Urlaub→urlaub(exact)"}},
		{"order rule does not cross punctuation", "Urlaub: auf Sardinien.", []string{"Urlaub→urlaub(exact)"}},
		{"too many function words for the order rule", "Urlaub auf der in Sardinien", []string{"Urlaub→urlaub(exact)"}},
		{"a content word in between stops the order rule", "Urlaub auf der Insel Sardinien",
			[]string{"Urlaub→urlaub(exact)"}},
		{"umlaut spellings meet", "Wir verbrachten Tage auf den griechischen Inseln und Kreta.",
			[]string{"griechischen Inseln→griechische-inseln(stem)"}},
		{"two hits in one text", "Nach dem Sardinien Urlaub kommt der Kreta Urlaub.",
			[]string{"Sardinien Urlaub→sardinien-urlaub(exact)", "Kreta Urlaub→kreta-urlaub(exact)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if h := got(ix.Find(tt.text)); !slices.Equal(h, tt.want) {
				t.Errorf("Find(%q)\n got %q\nwant %q", tt.text, h, tt.want)
			}
		})
	}
}

func TestFindOffsetsPointIntoTheText(t *testing.T) {
	text := "Für Ihren nächsten Sardinien-Urlaub: Tipps."
	hits := travel(t).Find(text)
	if len(hits) != 1 {
		t.Fatalf("hits = %v", hits)
	}
	h := hits[0]
	if text[h.Span.Start:h.Span.End] != "Sardinien-Urlaub" || h.Anchor != "Sardinien-Urlaub" {
		t.Fatalf("span %v anchor %q", h.Span, h.Anchor)
	}
	if h.Phrase != "Sardinien Urlaub" || h.Source != SourceMainKeyword {
		t.Fatalf("phrase %q source %q", h.Phrase, h.Source)
	}
}

func TestAmbiguity(t *testing.T) {
	a := de(t)
	t.Run("one phrase for two targets", func(t *testing.T) {
		ix := New(a, []Phrase{
			{Text: "Sardinien Urlaub", Target: sardinien},
			{Text: "Sardinienurlaub", Target: reisen},
		}, Options{})
		want := []string{"?Sardinien-Urlaub→sardinien-reisen+sardinien-urlaub(exact)"}
		if h := got(ix.Find("Ein Sardinien-Urlaub.")); !slices.Equal(h, want) {
			t.Errorf("got %q want %q", h, want)
		}
	})
	t.Run("an exact phrase of one target and a word-order variant of another", func(t *testing.T) {
		ix := New(a, []Phrase{
			{Text: "Sardinien Urlaub", Target: sardinien},
			{Text: "Urlaub auf Sardinien", Target: reisen},
		}, Options{})
		hits := ix.Find("Mein Sardinien Urlaub.")
		if len(hits) != 1 || !hits[0].Ambiguous() || hits[0].Via != ViaExact {
			t.Fatalf("got %q", got(hits))
		}
	})
	t.Run("overlapping tie of equal length", func(t *testing.T) {
		ix := New(a, []Phrase{
			{Text: "Rom Reisen", Target: rom},
			{Text: "Reisen Angebote", Target: reisen},
		}, Options{})
		want := []string{"?Rom Reisen Angebote→rom+sardinien-reisen(exact)"}
		if h := got(ix.Find("Günstige Rom Reisen Angebote hier.")); !slices.Equal(h, want) {
			t.Errorf("got %q want %q", h, want)
		}
	})
	t.Run("an ambiguous region blocks shorter phrases inside it", func(t *testing.T) {
		ix := New(a, []Phrase{
			{Text: "Rom Reisen", Target: rom},
			{Text: "Reisen Angebote", Target: reisen},
			{Text: "Angebote", Target: urlaub},
		}, Options{})
		hits := ix.Find("Rom Reisen Angebote")
		if len(hits) != 1 || !hits[0].Ambiguous() {
			t.Fatalf("got %q", got(hits))
		}
	})
	t.Run("a tie for one target is not ambiguous", func(t *testing.T) {
		ix := New(a, []Phrase{{Text: "Sardinien Urlaub", Target: sardinien}}, Options{})
		want := []string{"Sardinien Urlaub→sardinien-urlaub(exact)"}
		if h := got(ix.Find("Urlaub Sardinien Urlaub")); !slices.Equal(h, want) {
			t.Errorf("got %q want %q", h, want)
		}
	})
	t.Run("longer beats a tie", func(t *testing.T) {
		ix := New(a, []Phrase{
			{Text: "Kreta", Target: kreta},
			{Text: "Kreta Urlaub", Target: sardinien},
		}, Options{})
		want := []string{"Kreta Urlaub→sardinien-urlaub(exact)"}
		if h := got(ix.Find("Kreta Urlaub")); !slices.Equal(h, want) {
			t.Errorf("got %q want %q", h, want)
		}
	})
}

func TestStrongestViaAndSourceWin(t *testing.T) {
	ix := New(de(t), []Phrase{
		{Text: "Urlaub auf Sardinien", Target: sardinien, Source: SourceLinkVariant},
		{Text: "Sardinien Urlaub", Target: sardinien, Source: SourceMainKeyword},
		{Text: "Sardinien-Urlaub", Target: sardinien, Source: SourceKeyword},
	}, Options{})
	hits := ix.Find("Urlaub auf Sardinien")
	if len(hits) != 1 || hits[0].Via != ViaExact || hits[0].Source != SourceLinkVariant || hits[0].Derived {
		t.Fatalf("got %+v", hits)
	}
	hits = ix.Find("Sardinien Urlaub")
	if len(hits) != 1 || hits[0].Source != SourceMainKeyword || hits[0].Phrase != "Sardinien Urlaub" {
		t.Fatalf("got %+v", hits)
	}
}

func TestParaphraseIsDerived(t *testing.T) {
	ix := New(de(t), []Phrase{{Text: "Sommerurlaub am Strand", Target: sardinien, Source: SourceParaphrase, Derived: true}}, Options{})
	hits := ix.Find("Ein Sommerurlaub am Strand.")
	if len(hits) != 1 || !hits[0].Derived || hits[0].Via != ViaExact {
		t.Fatalf("got %+v", hits)
	}
}

func TestOptions(t *testing.T) {
	a := de(t)
	phrases := []Phrase{{Text: "Toskana Urlaub", Target: toskana}}
	text := "Urlaub in der Toskana"
	if h := New(a, phrases, Options{}).Find(text); len(h) != 1 {
		t.Fatalf("default gap: %q", got(h))
	}
	if h := New(a, phrases, Options{MaxGap: 1}).Find(text); len(h) != 0 {
		t.Fatalf("MaxGap 1: %q", got(h))
	}
	if h := New(a, phrases, Options{MaxGap: -1}).Find("Urlaub Toskana"); len(h) != 1 {
		t.Fatalf("MaxGap -1 still swaps neighbours: %q", got(h))
	}
	if h := New(a, phrases, Options{MaxTokens: 3}).Find(text); len(h) != 0 {
		t.Fatalf("MaxTokens 3: %q", got(h))
	}
}

func TestAllKeepsOverlaps(t *testing.T) {
	hits := travel(t).All("Mein Kreta Urlaub.")
	want := []string{"Kreta Urlaub→kreta-urlaub(exact)", "Urlaub→urlaub(exact)"}
	if h := got(hits); !slices.Equal(h, want) {
		t.Fatalf("got %q want %q", h, want)
	}
}

func TestSame(t *testing.T) {
	ix := travel(t)
	same := [][2]string{
		{"Sardinien Urlaub", "sardinien-urlaub"},
		{"Sardinien Urlaub", "Sardinienurlaub"},
		{"Sardinien-Urlaubs", "Sardinienurlaub"},
		{"Sardinienurlaubs", "Sardinien Urlaub"},
		{"Kreta-Urlaubs", "Kreta Urlaub"},
		{"Urlaub auf Sardinien", "Sardinien Urlaub"},
		{"Kreta Wetter", "Wetter auf Kreta"},
	}
	for _, p := range same {
		if !ix.Same(p[0], p[1]) || !ix.Same(p[1], p[0]) {
			t.Errorf("Same(%q, %q) = false", p[0], p[1])
		}
	}
	differ := [][2]string{
		{"Rom", "Romantik"},
		{"Sardinien Urlaub", "Kreta Urlaub"},
		{"Sardinien Urlaub", "Sardinien"},
		{"", "Rom"},
	}
	for _, p := range differ {
		if ix.Same(p[0], p[1]) {
			t.Errorf("Same(%q, %q) = true", p[0], p[1])
		}
	}
}

func TestPhrases(t *testing.T) {
	s := &mapping.Snapshot{Targets: []mapping.Target{
		{URL: sardinien, MainKeyword: "Sardinien Urlaub", Keywords: []string{"Sardinien Reisen"},
			LinkVariants: []string{"Urlaub auf Sardinien"}, NeverAnchor: []string{"Sardinien Wetter"}},
		{URL: kreta, MainKeyword: "Kreta Urlaub", Status: "paused"},
	}}
	want := []Phrase{
		{Text: "Sardinien Urlaub", Target: sardinien, Source: SourceMainKeyword},
		{Text: "Sardinien Reisen", Target: sardinien, Source: SourceKeyword},
		{Text: "Urlaub auf Sardinien", Target: sardinien, Source: SourceLinkVariant},
		{Text: "Kreta Urlaub", Target: kreta, Source: SourceMainKeyword},
	}
	if got := Phrases(s); !slices.Equal(got, want) {
		t.Fatalf("Phrases = %+v", got)
	}
}

// A written-out umlaut (ae, oe, ue) must meet the umlaut under every rule,
// the stem rule included, although the stemmer itself only handles ä, ö, ü.
func TestUmlautSpellingsUnderInflection(t *testing.T) {
	ix := New(de(t), []Phrase{
		{Text: "Städtereise", Target: rom},
		{Text: "Strände Sardiniens", Target: sardinien},
		{Text: "Ferienhaeuser", Target: toskana},
	}, Options{})
	tests := map[string]string{
		"Staedte-Reisen nach Rom":        "Staedte-Reisen→rom(stem)",
		"Städtereisen":                   "Städtereisen→rom(stem)",
		"die Straende Sardiniens":        "Straende Sardiniens→sardinien-urlaub(exact)",
		"am Strand Sardiniens":           "Strand Sardiniens→sardinien-urlaub(stem)",
		"am Straend Sardiniens":          "Straend Sardiniens→sardinien-urlaub(stem)",
		"zwei Ferienhäuser in der Nähe":  "Ferienhäuser→toskana(exact)",
		"ein Ferienhaus in der Toskana":  "Ferienhaus→toskana(stem)",
		"die Ferienhaeusern der Toskana": "Ferienhaeusern→toskana(stem)",
	}
	for text, want := range tests {
		if h := got(ix.Find(text)); !slices.Equal(h, []string{want}) {
			t.Errorf("Find(%q) = %q, want %q", text, h, want)
		}
	}
}

func TestSegments(t *testing.T) {
	tests := map[string][]string{
		"Sardinien Urlaub 2026: Die besten Tipps | Example Reisen": {"Sardinien Urlaub 2026", "Die besten Tipps", "Example Reisen"},
		"Kreta-Urlaub":               {"Kreta-Urlaub"},
		"  Rom  ":                    {"Rom"},
		"Rom, Florenz\nund Venedig.": {"Rom", "Florenz", "und Venedig"},
		"":                           nil,
		" – ":                        nil,
	}
	for in, want := range tests {
		if got := Segments(in); !slices.Equal(got, want) {
			t.Errorf("Segments(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEmptyInputs(t *testing.T) {
	ix := New(de(t), []Phrase{{Text: " – ", Target: rom}}, Options{})
	if ix.Len() != 0 {
		t.Fatalf("a phrase without words was indexed")
	}
	if h := ix.Find("Rom"); h != nil {
		t.Fatalf("got %v", h)
	}
	if h := travel(t).Find(""); h != nil {
		t.Fatalf("got %v", h)
	}
}
