package draft

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/ledger"
)

var sardinien = Target{
	Title:       "Sardinien Urlaub: Strände, Regionen und Reisezeit",
	MainKeyword: "Sardinien Urlaub",
	Topics:      []string{"Strände an der Ostküste", "beste Reisezeit", "Anreise mit der Fähre"},
}

func TestPrompt(t *testing.T) {
	req := Prompt(PromptInput{
		Language:  "de",
		Paragraph: para,
		Before:    "Die Insel liegt mitten im Mittelmeer.",
		After:     "Im Herbst wird es ruhiger.",
		Target:    sardinien,
		Anchor:    "Sardinien Urlaub",
		Protected: []string{"klares Wasser"},
		Avoid:     []string{"Ein Korsika Urlaub lohnt sich im Juni."},
	})
	if req.N != 3 || req.MaxTokens <= 0 {
		t.Fatalf("N=%d MaxTokens=%d", req.N, req.MaxTokens)
	}
	for _, want := range []string{
		`"Sardinien Urlaub" exactly once`,
		"extend one sentence or add one new sentence",
		"Change nothing else",
		"at most 25 words",
		"Write in German",
		"du or Sie",
		"superlatives",
		"traumhaft",
		"Hier erfahren Sie mehr",
		`"klares Wasser"`,
		"Ein Korsika Urlaub lohnt sich im Juni.",
		"- Title: Sardinien Urlaub: Strände, Regionen und Reisezeit",
		"- Main keyword: Sardinien Urlaub",
		"- Covers: Strände an der Ostküste; beste Reisezeit; Anreise mit der Fähre",
		"<paragraph>\n" + para + "\n</paragraph>",
		"Die Insel liegt mitten im Mittelmeer.",
		"Im Herbst wird es ruhiger.",
		"JSON array of 3 strings",
		"complete paragraph",
	} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, req.Prompt)
		}
	}
	if !strings.Contains(req.System, "German") {
		t.Errorf("system prompt must name the language: %s", req.System)
	}

	en := Prompt(PromptInput{Language: "en", Paragraph: "Sardinia has long beaches.", Anchor: "Sardinia holidays", MaxWords: 15, N: 2})
	for _, want := range []string{"Write in English", "at most 15 words", "JSON array of 2 strings", "unforgettable"} {
		if !strings.Contains(en.Prompt, want) {
			t.Errorf("English prompt lacks %q:\n%s", want, en.Prompt)
		}
	}
	if strings.Contains(en.Prompt, "du or Sie") || strings.Contains(en.Prompt, "<context>") || en.N != 2 {
		t.Errorf("English prompt without context:\n%s", en.Prompt)
	}
}

func TestParaphrasePrompt(t *testing.T) {
	req := ParaphrasePrompt(ParaphraseInput{
		Target:  Target{Title: "Sommerurlaub am Meer", MainKeyword: "Sommerurlaub", Topics: []string{"Badeurlaub", "Strandhotels"}},
		Phrases: []string{"Sommerurlaub", "Urlaub im Sommer"},
	})
	if req.N != 1 || req.MaxTokens <= 0 {
		t.Fatalf("N=%d MaxTokens=%d", req.N, req.MaxTokens)
	}
	for _, want := range []string{"up to 10 short phrases", "1 to 6 words", "in German", "Sommerurlaub am Strand", `"Urlaub im Sommer"`, "JSON array of strings", "- Main keyword: Sommerurlaub"} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, req.Prompt)
		}
	}
}

func TestParseCandidates(t *testing.T) {
	a := para + " Ein Sardinien Urlaub lohnt sich im Juni."
	b := para + " Für den Sardinien Urlaub eignet sich die Ostküste."
	withBreak := "Sardinien bietet lange Strände.\nEin Sardinien Urlaub lohnt sich."
	tests := []struct {
		name  string
		texts []string
		want  []string
	}{
		{"JSON array", []string{`["` + a + `", "` + b + `"]`}, []string{a, b}},
		{"fenced JSON", []string{"```json\n[\n  \"" + a + "\",\n  \"" + b + "\"\n]\n```"}, []string{a, b}},
		{"fence without info string", []string{"```\n[\"" + a + "\"]\n```"}, []string{a}},
		{"prose around the array", []string{"Hier sind drei Varianten:\n[\"" + a + "\", \"" + b + "\"]\nIch hoffe, das hilft."}, []string{a, b}},
		{"objects with a text field", []string{`[{"text": "` + a + `"}, {"paragraph": "` + b + `"}]`}, []string{a, b}},
		{"object holding the array", []string{`{"candidates": ["` + a + `", "` + b + `"]}`}, []string{a, b}},
		{"raw line break inside a JSON string", []string{"[\"" + withBreak + "\"]"}, []string{withBreak}},
		{"escaped quotes survive", []string{`["Das \"Smaragdmeer\" lockt."]`}, []string{`Das "Smaragdmeer" lockt.`}},
		{"numbered plain text", []string{"1. " + a + "\n2. " + b}, []string{a, b}},
		{"bulleted plain text with blank lines", []string{"- " + a + "\n\n- " + b + "\n"}, []string{a, b}},
		{"labelled variants", []string{"Variante 1: " + a + "\nVariante 2: " + b}, []string{a, b}},
		{"one plain paragraph per text", []string{a, "  " + b + "\n"}, []string{a, b}},
		{"a quoted plain paragraph", []string{`"` + a + `"`}, []string{a}},
		{"plain paragraph with a line break stays whole", []string{withBreak}, []string{withBreak}},
		{"repeats across texts are dropped", []string{`["` + a + `"]`, `["` + a + `", "` + b + `"]`}, []string{a, b}},
		{"empty answers", []string{"", "```\n```", "[]"}, nil},
		{"brackets in a plain paragraph", []string{"Die Preise [2026] gelten für den Sardinien Urlaub."}, []string{"Die Preise [2026] gelten für den Sardinien Urlaub."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseCandidates(tt.texts); !slices.Equal(got, tt.want) {
				t.Fatalf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestParseParaphrases(t *testing.T) {
	mapping := []string{"Sommerurlaub", "Urlaub im Sommer"}
	tests := []struct {
		name  string
		texts []string
		want  []string
	}{
		{
			name:  "JSON array",
			texts: []string{`["Sommerurlaub am Strand", "Badeurlaub im Sommer"]`},
			want:  []string{"Sommerurlaub am Strand", "Badeurlaub im Sommer"},
		},
		{
			name:  "repeats by key are dropped: case, hyphen, compound",
			texts: []string{`["Sommerurlaub am Strand", "sommerurlaub am strand", "Sommer-Urlaub am Strand", "Badeurlaub im Sommer"]`},
			want:  []string{"Sommerurlaub am Strand", "Badeurlaub im Sommer"},
		},
		{
			name:  "mapping phrases and their spellings are dropped",
			texts: []string{`["Sommer-Urlaub", "Urlaub im Sommer", "URLAUB IM SOMMER", "Ferien am Meer"]`},
			want:  []string{"Ferien am Meer"},
		},
		{
			name:  "more than six words is a sentence, not an anchor",
			texts: []string{`["Ferien am Meer", "ein langer Sommerurlaub mit der ganzen Familie am Strand"]`},
			want:  []string{"Ferien am Meer"},
		},
		{
			name:  "numbered lines with quotes and explanations",
			texts: []string{"1. „Sommerurlaub am Strand“ – passt zu Strandartikeln\n2. \"Badeurlaub im Sommer\" (häufig)\n3. Ferien am Meer."},
			want:  []string{"Sommerurlaub am Strand", "Badeurlaub im Sommer", "Ferien am Meer"},
		},
		{
			name:  "fenced JSON across answers",
			texts: []string{"```json\n[\"Ferien am Meer\"]\n```", `["Ferien am Meer", "Strandurlaub im Juli"]`},
			want:  []string{"Ferien am Meer", "Strandurlaub im Juli"},
		},
		{
			name:  "a comma list on one line",
			texts: []string{"Ferien am Meer, Strandurlaub im Juli; Badeurlaub im Sommer"},
			want:  []string{"Ferien am Meer", "Strandurlaub im Juli", "Badeurlaub im Sommer"},
		},
		{
			name:  "empty items",
			texts: []string{`["", "  ", "–"]`},
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseParaphrases(tt.texts, mapping); !slices.Equal(got, tt.want) {
				t.Fatalf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestPick(t *testing.T) {
	ok := func(words int, text string) Result { return Result{Words: words, Insert: ledger.Insert{Text: text}} }
	bad := Result{Words: 3, Violations: []Violation{{Code: "too_long"}}}
	nan := math.NaN()
	tests := []struct {
		name    string
		results []Result
		scores  []float64
		best    int
		ok      bool
	}{
		{"highest score wins", []Result{ok(5, "aaaaa"), ok(8, "bbbbbbbb"), ok(6, "cccccc")}, []float64{0.6, 0.9, 0.7}, 1, true},
		{"a failed candidate is never picked", []Result{ok(5, "aaaaa"), bad}, []float64{0.2, 0.99}, 0, true},
		{"ties go to fewer words", []Result{ok(9, "aaaaaaaaa"), ok(4, "bbbb"), ok(6, "cccccc")}, []float64{0.8, 0.8, 0.8}, 1, true},
		{"equal words: fewer bytes", []Result{ok(4, "aaaaaaaa"), ok(4, "bbbbbb")}, []float64{0.8, 0.8}, 1, true},
		{"full tie: the earlier one", []Result{ok(4, "aaaa"), ok(4, "bbbb")}, []float64{0.8, 0.8}, 0, true},
		{"NaN ranks below a real score", []Result{ok(3, "aaa"), ok(9, "bbbbbbbbb")}, []float64{nan, 0.1}, 1, true},
		{"missing scores rank below real ones", []Result{ok(3, "aaa"), ok(9, "bbbbbbbbb"), ok(2, "cc")}, []float64{0.1}, 0, true},
		{"no scores at all: shortest", []Result{ok(9, "aaaaaaaaa"), ok(2, "bb")}, nil, 1, true},
		{"nothing passes", []Result{bad, bad}, []float64{0.9, 0.9}, -1, false},
		{"no candidates", nil, nil, -1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			best, ok := Pick(tt.results, tt.scores)
			if best != tt.best || ok != tt.ok {
				t.Fatalf("Pick = %d, %v; want %d, %v", best, ok, tt.best, tt.ok)
			}
		})
	}
}

// The whole priority-2 path on one paragraph: parse the model's answer,
// check every candidate, pick the best that passes.
func TestParseCheckPick(t *testing.T) {
	answer := "```json\n[\n" +
		`  "` + para + ` Ein Sardinien Urlaub mit Kindern gelingt an der flachen Ostküste.",` + "\n" +
		`  "` + strings.Replace(para, "früh", "rechtzeitig", 1) + ` Ein Sardinien Urlaub will geplant sein.",` + "\n" +
		`  "` + para + ` Sardinia is the place for your next Sardinien Urlaub with kids."` + "\n" +
		"]\n```"
	cands := ParseCandidates([]string{answer})
	if len(cands) != 3 {
		t.Fatalf("parsed %d candidates: %q", len(cands), cands)
	}
	results := make([]Result, len(cands))
	for i, c := range cands {
		results[i] = Check(CheckInput{Original: para, Proposed: c, Anchor: "Sardinien Urlaub", Analyzer: de(t)})
	}
	best, ok := Pick(results, []float64{0.7, 0.95, 0.9})
	if !ok || best != 0 {
		t.Fatalf("Pick = %d, %v; results %+v", best, ok, results)
	}
	if !results[1].Has("not_single_insertion") || !results[2].Has("wrong_language") {
		t.Fatalf("results %+v", results)
	}
}

// emitted finds every violation code Check can report, by reading the
// source, so a new code cannot hide behind a missing test case.
var emitted = regexp.MustCompile(`\.add\("([a-z_]+)"`)

func TestEveryEmittedCodeHasAFix(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range emitted.FindAllStringSubmatch(string(src), -1) {
			seen[m[1]] = true
		}
	}
	if len(seen) < 10 {
		t.Fatalf("found only %d codes in the source; the pattern is broken", len(seen))
	}
	for c := range seen {
		if Fix(c) == "" {
			t.Errorf("%s is emitted but has no Fix", c)
		}
	}
	for _, c := range Codes() {
		if !seen[c] {
			t.Errorf("%s has a Fix but is never emitted", c)
		}
	}
}
