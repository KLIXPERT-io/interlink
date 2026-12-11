package draft

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/textnorm"
)

const para = "Sardinien bietet im Sommer lange Strände und klares Wasser. Viele Familien buchen deshalb früh."

func de(t *testing.T) *textnorm.Analyzer {
	t.Helper()
	a, err := textnorm.For("de")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func violationCodes(r Result) []string {
	var out []string
	for _, v := range r.Violations {
		out = append(out, v.Code)
	}
	return out
}

// insertAfter puts text into para right after the first occurrence of mark.
func insertAfter(mark, text string) string {
	i := strings.Index(para, mark) + len(mark)
	return para[:i] + text + para[i:]
}

func TestCheck(t *testing.T) {
	// 26 words, one over the limit.
	long := " Wer seinen Sardinien Urlaub mit Kindern plant, sollte die flachen Buchten an der Ostküste kennen, denn dort bleibt das Wasser bis weit hinaus flach und ruhig."

	tests := []struct {
		name      string
		proposed  string
		anchor    string
		protected []string
		others    []string
		limits    Constraints
		want      []string // violation codes, in order
		anchorAt  string   // the text the anchor span must cover, when found
	}{
		{
			name:     "sentence added at the end",
			proposed: para + " Wer seinen Sardinien Urlaub mit Kindern plant, findet an der Ostküste flache Buchten.",
			anchorAt: "Sardinien Urlaub",
		},
		{
			name:     "sentence extended in the middle",
			proposed: insertAfter("klares Wasser", ", gerade für einen Sardinien Urlaub mit Kindern"),
			anchorAt: "Sardinien Urlaub",
		},
		{
			name:     "hyphenated anchor matches by key",
			proposed: para + " Für den Sardinien-Urlaub mit Kindern eignet sich die Ostküste.",
			anchorAt: "Sardinien-Urlaub",
		},
		{
			name:     "the anchor in the original text does not count",
			proposed: para + " Wer seinen Sardinien Urlaub plant, bucht am besten im Frühjahr.",
			anchor:   "Sardinien",
			anchorAt: "Sardinien",
		},
		{
			name:     "empty candidate",
			proposed: "  ",
			want:     []string{"empty"},
		},
		{
			name:     "unchanged paragraph",
			proposed: para,
			want:     []string{"empty"},
		},
		{
			name:     "only punctuation added",
			proposed: insertAfter("klares Wasser", " –"),
			want:     []string{"empty"},
		},
		{
			name:     "a word of the paragraph changed",
			proposed: strings.Replace(para, "früh", "rechtzeitig", 1) + " Ein Sardinien Urlaub will geplant sein.",
			want:     []string{"not_single_insertion"},
		},
		{
			name:      "insertion splits a protected phrase",
			proposed:  insertAfter("lange", " und für einen Sardinien Urlaub ideale"),
			protected: []string{"lange Strände"},
			want:      []string{"protected_changed"},
			anchorAt:  "Sardinien Urlaub",
		},
		{
			name:      "insertion glued onto a protected phrase",
			proposed:  insertAfter("klares Wasser", "sport für den Sardinien Urlaub"),
			protected: []string{"klares Wasser"},
			want:      []string{"protected_changed"},
		},
		{
			name:      "insertion next to a protected phrase leaves it intact",
			proposed:  insertAfter("klares Wasser", ", ideal für einen Sardinien Urlaub mit Kindern"),
			protected: []string{"klares Wasser", "lange Strände"},
			anchorAt:  "Sardinien Urlaub",
		},
		{
			name:      "inflected protected phrase is found and protected",
			proposed:  insertAfter("im Sommer lange", " und für den Sardinien Urlaub geeignete"),
			protected: []string{"langer Strand"},
			want:      []string{"protected_changed"},
		},
		{
			name:     "anchor missing",
			proposed: para + " Im Juni ist es an den Stränden noch ruhig.",
			want:     []string{"anchor_missing"},
		},
		{
			name:     "inflected anchor is not the anchor",
			proposed: para + " Für die Planung des Sardinien Urlaubs bleibt so genug Zeit.",
			want:     []string{"anchor_missing"},
		},
		{
			name:     "anchor twice",
			proposed: para + " Ein Sardinien Urlaub im Juni ist ein anderer Sardinien Urlaub als im August.",
			want:     []string{"anchor_repeated"},
			anchorAt: "Sardinien Urlaub",
		},
		{
			name:      "anchor is a protected phrase of the source",
			proposed:  para + " Ein Sardinien Urlaub mit Kindern gelingt an der Ostküste.",
			protected: []string{"Sardinienurlaub"},
			want:      []string{"anchor_protected"},
			anchorAt:  "Sardinien Urlaub",
		},
		{
			name:      "anchor is a protected phrase in another word order",
			proposed:  para + " Ein Sardinien Urlaub mit Kindern gelingt an der Ostküste.",
			protected: []string{"Urlaub auf Sardinien"},
			want:      []string{"anchor_protected"},
			anchorAt:  "Sardinien Urlaub",
		},
		{
			name:      "anchor overlaps a protected phrase",
			proposed:  para + " Ein Sardinien Urlaub mit Kindern gelingt an der Ostküste.",
			protected: []string{"Urlaub mit Kindern"},
			want:      []string{"anchor_protected"},
			anchorAt:  "Sardinien Urlaub",
		},
		{
			name:     "26 inserted words",
			proposed: para + long,
			want:     []string{"too_long"},
			anchorAt: "Sardinien Urlaub",
		},
		{
			name:     "26 inserted words under a raised limit",
			proposed: para + long,
			limits:   Constraints{MaxWords: 30},
			anchorAt: "Sardinien Urlaub",
		},
		{
			name:     "near-copy of a sentence the engine wrote elsewhere",
			proposed: para + " Wer seinen Sardinien Urlaub mit Kindern plant, findet an der Ostküste flache Buchten.",
			others: []string{
				"Im Herbst ist Kreta ruhiger.",
				"Wer seinen Sardinien-Urlaub mit Kindern plant, findet an der Westküste flache Buchten!",
			},
			want:     []string{"near_copy"},
			anchorAt: "Sardinien Urlaub",
		},
		{
			name:     "a different sentence about the same topic is no near-copy",
			proposed: para + " Wer seinen Sardinien Urlaub mit Kindern plant, findet an der Ostküste flache Buchten.",
			others:   []string{"Für einen Sardinien Urlaub im Herbst sprechen die leeren Strände und das warme Meer."},
			anchorAt: "Sardinien Urlaub",
		},
		{
			name:     "English sentence on a German page",
			proposed: para + " Sardinia is the perfect place for your next Sardinien Urlaub with the kids.",
			want:     []string{"wrong_language"},
			anchorAt: "Sardinien Urlaub",
		},
		{
			name:     "German sentence with an English loanword",
			proposed: para + " Für den Sardinien Urlaub mit Kindern gibt es an der Ostküste Beach Clubs.",
			anchorAt: "Sardinien Urlaub",
		},
		{
			name:     "anchor only across the edge of the insertion",
			proposed: strings.Replace(para, "Sommer lange", "Sommer Sardinien Urlaub lange", 1),
			anchor:   "Sardinien Urlaub lange",
			want:     []string{"anchor_missing"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			anchor := tt.anchor
			if anchor == "" {
				anchor = "Sardinien Urlaub"
			}
			r := Check(CheckInput{
				Original: para, Proposed: tt.proposed, Anchor: anchor,
				Protected: tt.protected, Analyzer: de(t), Others: tt.others, Constraints: tt.limits,
			})
			if got := violationCodes(r); !slices.Equal(got, tt.want) {
				t.Fatalf("violations %v, want %v: %+v", got, tt.want, r.Violations)
			}
			if r.OK() != (len(tt.want) == 0) {
				t.Fatalf("OK() = %v with violations %v", r.OK(), violationCodes(r))
			}
			if tt.anchorAt != "" {
				if got := tt.proposed[r.Span.Start:r.Span.End]; got != tt.anchorAt {
					t.Fatalf("anchor span covers %q, want %q", got, tt.anchorAt)
				}
				if r.Span.Start < r.Insert.At || r.Span.End > r.Insert.At+len(r.Insert.Text) {
					t.Fatalf("anchor span %+v lies outside the insertion %+v", r.Span, r.Insert)
				}
			}
			if r.Insert.Text != "" && para[:r.Insert.At]+r.Insert.Text+para[r.Insert.At:] != tt.proposed {
				t.Fatalf("insert %+v does not reproduce the candidate", r.Insert)
			}
		})
	}
}

func TestCheckCountsWords(t *testing.T) {
	r := Check(CheckInput{Original: para, Proposed: para + " Ein Sardinien-Urlaub – mit Kindern – lohnt sich.", Anchor: "Sardinien Urlaub"})
	if r.Words != 6 {
		t.Fatalf("Words = %d, want 6 (a hyphenated compound is one word, a dash none)", r.Words)
	}
}

func TestCheckAnchorStraddlingTheInsertion(t *testing.T) {
	original := "Die Ostküste ist ideal. Urlaub mit Kindern ist hier entspannt."
	proposed := "Die Ostküste ist ideal. Sardinien Urlaub mit Kindern ist hier entspannt."
	r := Check(CheckInput{Original: original, Proposed: proposed, Anchor: "Sardinien Urlaub"})
	if !slices.Equal(violationCodes(r), []string{"anchor_missing"}) || !strings.Contains(r.Violations[0].Detail, "across the edge") {
		t.Fatalf("got %+v", r.Violations)
	}

	// Once inside and once across the edge is ambiguous too.
	original = "Urlaub mit Kindern ist hier entspannt."
	proposed = "Ein Sardinien Urlaub gelingt hier. Sardinien Urlaub mit Kindern ist hier entspannt."
	r = Check(CheckInput{Original: original, Proposed: proposed, Anchor: "Sardinien Urlaub"})
	if !slices.Equal(violationCodes(r), []string{"anchor_repeated"}) {
		t.Fatalf("got %+v (insert %+v)", r.Violations, r.Insert)
	}
}

func TestCheckEmbeddingSimilarity(t *testing.T) {
	proposed := para + " Wer seinen Sardinien Urlaub mit Kindern plant, findet an der Ostküste flache Buchten."
	others := []string{"Familien mit kleinen Kindern fühlen sich an den flachen Buchten im Osten wohl."}
	tests := []struct {
		name    string
		similar func(a, b string) (float64, error)
		want    []string
	}{
		{"no function skips the check", nil, nil},
		{"low cosine passes", func(a, b string) (float64, error) { return 0.71, nil }, nil},
		{"high cosine is a near-copy", func(a, b string) (float64, error) { return 0.95, nil }, []string{"near_copy"}},
		{"a failed embedding holds the candidate back", func(a, b string) (float64, error) { return 0, errors.New("connection refused") }, []string{"check_failed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Check(CheckInput{Original: para, Proposed: proposed, Anchor: "Sardinien Urlaub", Others: others, Similar: tt.similar})
			if got := violationCodes(r); !slices.Equal(got, tt.want) {
				t.Fatalf("violations %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCheckWithoutAnalyzerUsesTheLanguage(t *testing.T) {
	proposed := para + " Ein Sardinien Urlaub mit Kindern gelingt an der Ostküste."
	r := Check(CheckInput{Original: para, Proposed: proposed, Anchor: "Sardinien Urlaub", Protected: []string{"Urlaub auf Sardinien"}})
	if !r.Has("anchor_protected") {
		t.Fatalf("without an analyzer, Check must load the German one: %+v", r.Violations)
	}
}

func TestDefaultConstraints(t *testing.T) {
	c := DefaultConstraints()
	if c.MaxWords != 25 || c.MaxJaccard != 0.6 || c.MaxCosine != 0.92 || c.Language != "de" {
		t.Fatalf("%+v", c)
	}
	if got := (Constraints{MaxWords: 10}).withDefaults(); got.MaxWords != 10 || got.MaxJaccard != 0.6 || got.MaxCosine != 0.92 {
		t.Fatalf("setting one limit must keep the others: %+v", got)
	}
}

func TestJaccard5(t *testing.T) {
	tests := []struct {
		a, b     string
		min, max float64
	}{
		{"Ein Sardinien Urlaub lohnt sich.", "Ein Sardinien Urlaub lohnt sich.", 1, 1},
		{"Ein Sardinien-Urlaub lohnt sich!", "ein sardinien urlaub lohnt sich", 1, 1},
		// One swapped place name in a short sentence changes many grams and
		// stays under the default 0.6; the embedding check is what catches
		// such template series.
		{"Ein Sardinien Urlaub lohnt sich im Juni.", "Ein Korsika Urlaub lohnt sich im Juni.", 0.4, 0.6},
		{"Wer seinen Sardinien Urlaub mit Kindern plant, findet an der Ostküste flache Buchten.",
			"Wer seinen Sardinien Urlaub mit Kindern plant, findet an der Westküste flache Buchten.", 0.8, 0.95},
		{"Ein Sardinien Urlaub lohnt sich.", "Kreta im Herbst ist ruhig.", 0, 0.1},
		{"", "Ein Sardinien Urlaub", 0, 0},
		{"Rom", "Rom", 1, 1},
		{"Rom", "Romantik", 0, 0},
	}
	for _, tt := range tests {
		got := Jaccard5(tt.a, tt.b)
		if got < tt.min || got > tt.max {
			t.Errorf("Jaccard5(%q, %q) = %.3f, want %.2f..%.2f", tt.a, tt.b, got, tt.min, tt.max)
		}
		if back := Jaccard5(tt.b, tt.a); back != got {
			t.Errorf("Jaccard5 is not symmetric for %q, %q", tt.a, tt.b)
		}
	}
}

func TestWrongLanguage(t *testing.T) {
	tests := []struct {
		text, lang string
		wrong      bool
	}{
		{"Wer seinen Sardinien Urlaub plant, sollte die Ostküste kennen.", "de", false},
		{"Sardinia is the perfect place for your next beach holiday.", "de", true},
		{"Für den Sardinien Urlaub", "de", false},
		{"for the Sardinien Urlaub", "de", true},
		{"for the Urlaub", "de", false}, // under four words: too short to judge
		{"Sardinien Urlaub Olbia Cagliari Alghero", "de", false},
		{"Sardinia is the perfect place for your next beach holiday.", "en", false},
		{"Wer seinen Sardinien Urlaub plant, sollte die Ostküste kennen.", "en", true},
		{"Sardinia is the perfect place for your next beach holiday.", "it", false}, // only de and en are judged
	}
	for _, tt := range tests {
		if got, detail := wrongLanguage(tt.text, tt.lang); got != tt.wrong {
			t.Errorf("wrongLanguage(%q, %s) = %v (%s), want %v", tt.text, tt.lang, got, detail, tt.wrong)
		}
	}
}
