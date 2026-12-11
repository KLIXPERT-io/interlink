package guard

import (
	"slices"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/mapping"
)

func codes(issues []mapping.Issue) []string {
	var out []string
	for _, i := range issues {
		out = append(out, i.Code)
	}
	return out
}

func TestParsePattern(t *testing.T) {
	tests := []struct {
		raw    string
		url    string
		prefix bool
		err    bool
	}{
		{"https://www.example.com/impressum/", "https://www.example.com/impressum/", false, false},
		{"https://WWW.Example.com:443/angebote/archiv/*", "https://www.example.com/angebote/archiv/", true, false},
		{"https://www.example.com*", "https://www.example.com/", true, false},
		{"  ", "", false, false},
		{"/impressum/", "", false, true},
		{"https://www.example.com/*/archiv/", "", false, true},
		{"https://www.example.com/suche/?q=*", "", false, true},
		{"https://www.example.com/seite/#oben", "", false, true},
	}
	for _, tt := range tests {
		p, err := ParsePattern(tt.raw)
		if (err != nil) != tt.err {
			t.Errorf("ParsePattern(%q) error = %v", tt.raw, err)
			continue
		}
		if p.URL != tt.url || p.Prefix != tt.prefix {
			t.Errorf("ParsePattern(%q) = %+v", tt.raw, p)
		}
	}
}

func TestPatternMatch(t *testing.T) {
	exact, _ := ParsePattern("https://www.example.com/impressum/")
	prefix, _ := ParsePattern("https://www.example.com/angebote/archiv/*")
	tests := []struct {
		p    Pattern
		url  string
		want bool
	}{
		{exact, "https://www.example.com/impressum/", true},
		{exact, "https://www.example.com/impressum/team/", false},
		{exact, "https://www.example.com/impressum", false},
		{prefix, "https://www.example.com/angebote/archiv/", true},
		{prefix, "https://www.example.com/angebote/archiv/kreta-2024/", true},
		{prefix, "https://www.example.com/angebote/kreta/", false},
		{prefix, "", false},
		{Pattern{}, "https://www.example.com/rom/", true},
		{Pattern{}, "", true},
	}
	for _, tt := range tests {
		if got := tt.p.Match(tt.url); got != tt.want {
			t.Errorf("%q.Match(%q) = %v", tt.p, tt.url, got)
		}
	}
}

func TestReadExclusions(t *testing.T) {
	csv := "\xef\xbb\xbfURL_Pattern,applies_to,reason,comment\n" +
		"https://www.example.com/impressum/,,Rechtstext,\n" +
		"https://www.example.com/angebote/archiv/*,target,abgelaufen,\n" +
		"https://www.example.com/team/,source,,\n" +
		",both,leer,\n" +
		"/datenschutz/,both,,\n" +
		"https://www.example.com/agb/,everywhere,,\n" +
		"https://www.example.com/impressum/,source,doppelt,\n" +
		",,,\n"
	ex, issues, err := ReadExclusions(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"unknown_column", "missing_pattern", "invalid_pattern", "invalid_applies_to", "duplicate_pattern"}
	if got := codes(issues); !slices.Equal(got, want) {
		t.Fatalf("issues = %v, want %v", got, want)
	}
	if issues[1].Row != 5 || issues[4].Row != 8 {
		t.Errorf("rows = %d, %d", issues[1].Row, issues[4].Row)
	}
	if !mapping.HasErrors(issues) {
		t.Error("errors not reported as errors")
	}
	if len(ex.Entries) != 4 {
		t.Fatalf("entries = %+v", ex.Entries)
	}

	tests := []struct {
		url            string
		source, target bool
	}{
		{"https://www.example.com/impressum/", true, true},
		{"https://www.example.com/angebote/archiv/kreta-2024/", false, true},
		{"https://www.example.com/team/", true, false},
		{"https://www.example.com/sardinien-urlaub/", false, false},
		{"", false, false},
	}
	for _, tt := range tests {
		s, why := ex.Source(tt.url)
		tg, _ := ex.Target(tt.url)
		if s != tt.source || tg != tt.target {
			t.Errorf("%s: source %v target %v", tt.url, s, tg)
		}
		if s && why == "" {
			t.Errorf("%s: no reason", tt.url)
		}
	}
	if _, why := ex.Source("https://www.example.com/impressum/"); why != "https://www.example.com/impressum/ (Rechtstext)" {
		t.Errorf("why = %q", why)
	}
	var none *Exclusions
	if ok, _ := none.Target("https://www.example.com/impressum/"); ok {
		t.Error("nil exclusions exclude something")
	}
}

func TestReadExclusionsHeaderProblems(t *testing.T) {
	tests := map[string][]string{
		"":                                    {"empty_file"},
		"applies_to,reason\nboth,x\n":         {"missing_column"},
		"url_pattern,URL_PATTERN\nhttps://x/": {"duplicate_column"},
		"url_pattern\n":                       nil,
	}
	for in, want := range tests {
		ex, issues, err := ReadExclusions(strings.NewReader(in))
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got := codes(issues); !slices.Equal(got, want) {
			t.Errorf("%q: issues = %v, want %v", in, got, want)
		}
		if ex == nil || len(ex.Entries) != 0 {
			t.Errorf("%q: entries = %+v", in, ex)
		}
	}
	if _, _, err := ReadExclusions(strings.NewReader("url_pattern\n\"unclosed")); err == nil {
		t.Error("broken CSV gave no error")
	}
}

func TestReadProtected(t *testing.T) {
	csv := "phrase,url_pattern,reason\n" +
		"Bestpreisgarantie,,Marke\n" +
		"Ferien wie früher,https://www.example.com/angebote/*,Slogan\n" +
		"bestpreisgarantie,,doppelt\n" +
		"Bestpreisgarantie,https://www.example.com/angebote/*,nur dort\n" +
		" – ,,leer\n" +
		"Rom-Pass,https://www.example.com/rom/?x=1,\n"
	list, issues, err := ReadProtected(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"duplicate_phrase", "missing_phrase", "invalid_pattern"}
	if got := codes(issues); !slices.Equal(got, want) {
		t.Fatalf("issues = %v, want %v", got, want)
	}
	if len(list) != 3 || list[1].Phrase != "Ferien wie früher" || !list[1].Pattern.Prefix || list[1].Row != 3 {
		t.Fatalf("list = %+v", list)
	}
	if _, issues, _ := ReadProtected(strings.NewReader("reason\nx\n")); !slices.Equal(codes(issues), []string{"missing_column"}) {
		t.Errorf("issues = %v", codes(issues))
	}
}
