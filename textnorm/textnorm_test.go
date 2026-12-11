package textnorm

import (
	"testing"
)

func TestFold(t *testing.T) {
	tests := map[string]string{
		"Sardinien Urlaub":   "sardinien urlaub",
		"Mallorca-Rundreise": "mallorca-rundreise",
		"Ägäis":              "aegaeis",
		"Straße":             "strasse",
		"STRASSE":            "strasse",
		"Café Olé":           "cafe ole",
		"Übersee":            "uebersee",
		"ähnlich":           "aehnlich", // decomposed ä, as some editors store it
		"ẞ":                  "ss",
	}
	for in, want := range tests {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTokenizeKeepsOffsetsIntoTheOriginal(t *testing.T) {
	s := "Urlaub auf Sardinien – im Mai, zur „besten“ Reisezeit."
	toks := Tokenize(s)
	var words []string
	for _, tk := range toks {
		words = append(words, s[tk.Start:tk.End])
	}
	want := []string{"Urlaub", "auf", "Sardinien", "im", "Mai", "zur", "besten", "Reisezeit"}
	if len(words) != len(want) {
		t.Fatalf("words = %q, want %q", words, want)
	}
	for i := range want {
		if words[i] != want[i] {
			t.Fatalf("words = %q, want %q", words, want)
		}
	}
	if toks[0].Norm != "urlaub" {
		t.Fatalf("Norm = %q", toks[0].Norm)
	}
}

func TestKeys(t *testing.T) {
	de, err := For("de")
	if err != nil {
		t.Fatal(err)
	}
	same := []struct {
		name string
		key  func(string) string
		a, b string
	}{
		{"Key ignores case and punctuation", Key, "Sardinien-Urlaub", "sardinien urlaub"},
		{"CompactKey joins hyphen, space and compound", CompactKey, "Sardinien-Urlaub", "Sardinienurlaub"},
		{"CompactKey with space", CompactKey, "Sardinien Urlaub", "Sardinienurlaub"},
		{"BagKey ignores word order and function words", de.BagKey, "Urlaub auf Sardinien", "Sardinien Urlaub"},
		{"BagKey ignores inflection", de.BagKey, "Reise", "Reisen"},
		{"BagKey: genitive", de.BagKey, "des Urlaubs", "Urlaub"},
		{"BagKey: umlaut plural", de.BagKey, "Häuser", "Haus"},
	}
	for _, tc := range same {
		if ka, kb := tc.key(tc.a), tc.key(tc.b); ka != kb {
			t.Errorf("%s: %q → %q, %q → %q", tc.name, tc.a, ka, tc.b, kb)
		}
	}
	different := []struct {
		name string
		key  func(string) string
		a, b string
	}{
		{"whole words only", Key, "Rom", "Romantik"},
		{"different places", de.BagKey, "Sardinien Urlaub", "Sizilien Urlaub"},
		{"Key keeps word order", Key, "Urlaub Sardinien", "Sardinien Urlaub"},
	}
	for _, tc := range different {
		if ka, kb := tc.key(tc.a), tc.key(tc.b); ka == kb {
			t.Errorf("%s: %q and %q both → %q", tc.name, tc.a, tc.b, ka)
		}
	}
}

func TestBagKeyOfOnlyFunctionWordsIsNotEmpty(t *testing.T) {
	de, _ := For("de")
	if got := de.BagKey("auf dem"); got == "" {
		t.Fatal("BagKey of a phrase of function words is empty; it would collide with every other such phrase")
	}
}

func TestForRejectsUnknownLanguages(t *testing.T) {
	if _, err := For("xx"); err == nil {
		t.Fatal("For(xx) succeeded")
	}
	if a, err := For("DE"); err != nil || a.Lang() != "de" {
		t.Fatalf("For(DE) = %v, %v", a, err)
	}
}
