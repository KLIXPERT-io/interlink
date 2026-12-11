package mapping

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const header = "url,main_keyword,keywords,link_variants,never_anchor,cluster,role,priority,language,status\n"

var fixedNow = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func importString(t *testing.T, csv string, opt Options) (*Snapshot, []Issue) {
	t.Helper()
	if opt.Now.IsZero() {
		opt.Now = fixedNow
	}
	s, issues, err := Import(strings.NewReader(csv), opt)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	return s, issues
}

func codes(issues []Issue) []string {
	var out []string
	for _, i := range issues {
		out = append(out, string(i.Severity)+":"+i.Code)
	}
	return out
}

func find(t *testing.T, issues []Issue, code string) Issue {
	t.Helper()
	for _, i := range issues {
		if i.Code == code {
			return i
		}
	}
	t.Fatalf("no %s issue in %v", code, codes(issues))
	return Issue{}
}

func noIssue(t *testing.T, issues []Issue, code string) {
	t.Helper()
	for _, i := range issues {
		if i.Code == code {
			t.Fatalf("unexpected %s: %s", code, i.Message)
		}
	}
}

func TestTemplateImportsWithoutIssues(t *testing.T) {
	f, err := os.Open("../examples/mapping.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	s, issues, err := Import(f, Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("the template must import cleanly, got %v: %+v", codes(issues), issues)
	}
	if len(s.Targets) != 5 || !strings.HasPrefix(s.ID, "km-") || len(s.ID) != 15 {
		t.Fatalf("targets=%d id=%q", len(s.Targets), s.ID)
	}
	kreta := s.Targets[slices.IndexFunc(s.Targets, func(t Target) bool { return t.ID == "m-004" })]
	if !slices.Equal(kreta.NeverAnchor, []string{"Kreta Wetter"}) || kreta.Priority == nil || *kreta.Priority != 2 {
		t.Fatalf("kreta = %+v", kreta)
	}
	europa := s.Targets[slices.IndexFunc(s.Targets, func(t Target) bool { return t.ID == "m-005" })]
	if europa.Priority != nil || europa.Status != "paused" {
		t.Fatalf("an empty priority must stay unset, not 0: %+v", europa)
	}
}

func TestSheetExportDetails(t *testing.T) {
	csv := "\xef\xbb\xbfURL , Main_Keyword,Suchvolumen,role\n" +
		"https://WWW.Example.com:443/a/,Alpha Reise,1200,hub\n" +
		",,,\n" + // a blank row still counts in the sheet's numbering
		"https://www.example.com/b/,Beta Reise,,boss\n"
	s, issues := importString(t, csv, Options{Language: "de"})

	unknown := find(t, issues, "unknown_column")
	if unknown.Row != 1 || unknown.Severity != Warning {
		t.Fatalf("unknown_column = %+v", unknown)
	}
	role := find(t, issues, "invalid_role")
	if role.Row != 4 || role.Value != "boss" {
		t.Fatalf("invalid_role must point at sheet row 4: %+v", role)
	}
	if got := s.Targets[0].URL; got != "https://www.example.com/a/" {
		t.Fatalf("canonical URL = %q", got)
	}
	if s.Targets[0].Language != "de" || s.Targets[0].Status != "active" {
		t.Fatalf("defaults not applied: %+v", s.Targets[0])
	}
}

func TestListCells(t *testing.T) {
	csv := header + "https://www.example.com/a/,Alpha Reise,\" alpha  reise | Alpha Urlaub\nAlpha Ferien |  | Alpha Urlaub\",alpha-urlaub|Alpha Trip,,c,,,de,\n"
	s, issues := importString(t, csv, Options{})
	tg := s.Targets[0]
	if !slices.Equal(tg.Keywords, []string{"Alpha Urlaub", "Alpha Ferien"}) {
		t.Fatalf("keywords = %q", tg.Keywords)
	}
	if !slices.Equal(tg.LinkVariants, []string{"Alpha Trip"}) {
		t.Fatalf("link_variants = %q (alpha-urlaub has the same Key as a keyword)", tg.LinkVariants)
	}
	if n := strings.Count(strings.Join(codes(issues), " "), "duplicate_keyword"); n != 2 {
		t.Fatalf("want 2 duplicate_keyword warnings, got %v", codes(issues))
	}
	find(t, issues, "redundant_variant")
	if HasErrors(issues) {
		t.Fatalf("no errors expected: %v", codes(issues))
	}
}

func TestCanonicalURL(t *testing.T) {
	ok := map[string]string{
		"https://WWW.Example.COM/Sardinien-Urlaub/": "https://www.example.com/Sardinien-Urlaub/",
		"https://www.example.com":                   "https://www.example.com/",
		"http://www.example.com:80/a":               "http://www.example.com/a",
		"https://www.example.com:8443/a/":           "https://www.example.com:8443/a/",
	}
	for in, want := range ok {
		got, err := CanonicalURL(in)
		if err != nil || got != want {
			t.Errorf("CanonicalURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := map[string]string{
		"/sardinien-urlaub/":                 "invalid_url",
		"www.example.com/a/":                 "invalid_url",
		"ftp://example.com/a":                "invalid_url",
		"https://www.example.com/a/?ref=nav": "url_has_query",
		"https://www.example.com/a/?":        "url_has_query",
		"https://www.example.com/a/#top":     "url_has_fragment",
		"https://user:pw@www.example.com/a/": "invalid_url",
	}
	for in, want := range bad {
		var uerr *URLError
		if _, err := CanonicalURL(in); !errors.As(err, &uerr) || uerr.Code != want {
			t.Errorf("CanonicalURL(%q) error = %v, want %s", in, err, want)
		}
	}
}

func TestConflicts(t *testing.T) {
	tests := []struct {
		name  string
		rows  string
		want  []string
		avoid []string
	}{
		{
			name: "same SEO keyword on two pages, spelled differently",
			rows: "https://www.example.com/a/,Sardinien Urlaub,,,,c,,,de,\n" +
				"https://www.example.com/b/,Sardinienurlaub,,,,c,,,de,\n",
			want:  []string{"error:keyword_conflict"},
			avoid: []string{"keyword_overlap"},
		},
		{
			name: "a link variant equals another page's keyword",
			rows: "https://www.example.com/a/,Sardinien Urlaub,,Kreta Reisen,,c,,,de,\n" +
				"https://www.example.com/b/,Kreta Urlaub,Kreta Reisen,,,c,,,de,\n",
			want: []string{"error:anchor_conflict"},
		},
		{
			name: "same words in another order on two pages",
			rows: "https://www.example.com/a/,Sardinien Urlaub,,,,c,,,de,\n" +
				"https://www.example.com/b/,Urlaub auf Sardinien,,,,c,,,de,\n",
			want: []string{"warning:keyword_overlap"},
		},
		{
			name: "the same phrase in two languages is not a conflict",
			rows: "https://www.example.com/de/a/,Sardinien,,,,c,,,de,\n" +
				"https://www.example.com/en/a/,Sardinien,,,,c,,,en,\n",
			avoid: []string{"keyword_conflict", "keyword_overlap"},
		},
		{
			name: "a page forbids its own anchor",
			rows: "https://www.example.com/a/,Kreta Urlaub,,Kreta,kreta,c,,,de,\n",
			want: []string{"error:never_anchor_conflict"},
		},
		{
			name: "two rows for one page",
			rows: "https://www.example.com/a/,Kreta Urlaub,,,,c,,,de,\n" +
				"https://WWW.example.com/a/,Kreta Reisen,,,,c,,,de,\n",
			want: []string{"error:duplicate_url"},
		},
		{
			name: "more than four SEO keywords",
			rows: "https://www.example.com/a/,K1 Reise,K2 Reise|K3 Reise|K4 Reise|K5 Reise,,,c,,,de,\n",
			want: []string{"warning:too_many_keywords"},
		},
		{
			name: "no language anywhere",
			rows: "https://www.example.com/a/,Kreta Urlaub,,,,c,,,,\n",
			want: []string{"error:missing_language"},
		},
		{
			name: "www and non-www",
			rows: "https://www.example.com/a/,Kreta Urlaub,,,,c,,,de,\n" +
				"https://example.com/b/,Rhodos Urlaub,,,,c,,,de,\n",
			want: []string{"warning:mixed_hosts"},
		},
		{
			name: "some rows without cluster",
			rows: "https://www.example.com/a/,Kreta Urlaub,,,,c,,,de,\n" +
				"https://www.example.com/b/,Rhodos Urlaub,,,,,,,de,\n",
			want: []string{"warning:missing_cluster"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, issues := importString(t, header+tc.rows, Options{})
			got := codes(issues)
			for _, w := range tc.want {
				if !slices.Contains(got, w) {
					t.Errorf("missing %s in %v", w, got)
				}
			}
			for _, a := range tc.avoid {
				noIssue(t, issues, a)
			}
		})
	}
}

func TestConflictPointsAtBothRows(t *testing.T) {
	csv := header +
		"https://www.example.com/a/,Kreta Urlaub,,,,c,,,de,\n" +
		"https://www.example.com/b/,Rhodos Urlaub,,,,c,,,de,\n" +
		"https://www.example.com/c/,Kreta-Urlaub,,,,c,,,de,\n"
	_, issues := importString(t, csv, Options{})
	c := find(t, issues, "keyword_conflict")
	if c.Row != 2 || !slices.Equal(c.RelatedRows, []int{4}) {
		t.Fatalf("conflict rows = %d %v", c.Row, c.RelatedRows)
	}
}

func TestSnapshotIDIgnoresOrderAndNotes(t *testing.T) {
	a := "url,main_keyword,keywords,notes,language\n" +
		"https://www.example.com/a/,Kreta Urlaub,Kreta Reisen|Kreta Ferien,first,de\n" +
		"https://www.example.com/b/,Rhodos Urlaub,,,de\n"
	b := "url,main_keyword,keywords,notes,language\n" +
		"https://www.example.com/b/,Rhodos Urlaub,,changed note,de\n" +
		"https://www.example.com/a/,Kreta Urlaub,Kreta Ferien|Kreta Reisen,,de\n"
	c := strings.Replace(a, "Kreta Ferien", "Kreta Pauschalreise", 1)

	sa, _ := importString(t, a, Options{})
	sb, _ := importString(t, b, Options{Now: fixedNow.Add(time.Hour)})
	sc, _ := importString(t, c, Options{})
	if sa.ID != sb.ID {
		t.Fatalf("row order, phrase order, notes and import time changed the ID: %s vs %s", sa.ID, sb.ID)
	}
	if sa.ID == sc.ID {
		t.Fatal("a changed keyword kept the same ID")
	}
}

func TestEncodeDecode(t *testing.T) {
	s, _ := importString(t, header+"https://www.example.com/a/,Kreta Urlaub,,,,c,hub,2,de,\n", Options{Project: "demo"})
	var buf bytes.Buffer
	if err := Encode(&buf, s); err != nil {
		t.Fatal(err)
	}
	back, err := Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if back.ID != s.ID || back.Project != "demo" || *back.Targets[0].Priority != 2 {
		t.Fatalf("round trip lost data: %+v", back)
	}

	tampered := strings.Replace(buf.String(), "Kreta Urlaub", "Kreta Reisen", 1)
	if _, err := Decode(strings.NewReader(tampered)); err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("a hand-edited snapshot was accepted: %v", err)
	}
}

func TestCompare(t *testing.T) {
	a, _ := importString(t, header+
		"https://www.example.com/a/,Kreta Urlaub,Kreta Reisen,,,c,hub,2,de,\n"+
		"https://www.example.com/b/,Rhodos Urlaub,,,,c,,,de,\n"+
		"https://www.example.com/x/,Malta Urlaub,,,,c,,,de,\n", Options{})
	b, _ := importString(t, header+
		"https://www.example.com/a/,Kreta Urlaub,Kreta Ferien,,,c,hub,,de,paused\n"+
		"https://www.example.com/b/,Rhodos Urlaub,,,,c,,,de,\n"+
		"https://www.example.com/y/,Zypern Urlaub,,,,c,,,de,\n", Options{})
	d := Compare(a, b)
	if !slices.Equal(d.Added, []string{"https://www.example.com/y/"}) || !slices.Equal(d.Removed, []string{"https://www.example.com/x/"}) || d.Unchanged != 1 {
		t.Fatalf("diff = %+v", d)
	}
	if len(d.Changed) != 1 {
		t.Fatalf("changed = %+v", d.Changed)
	}
	var fields []string
	for _, f := range d.Changed[0].Fields {
		fields = append(fields, f.Field)
	}
	if !slices.Equal(fields, []string{"keywords", "priority", "status"}) {
		t.Fatalf("changed fields = %v", fields)
	}
	kw := d.Changed[0].Fields[0]
	if !slices.Equal(kw.Added, []string{"Kreta Ferien"}) || !slices.Equal(kw.Removed, []string{"Kreta Reisen"}) {
		t.Fatalf("keywords change = %+v", kw)
	}
	if Compare(a, a).Empty() != true {
		t.Fatal("a snapshot differs from itself")
	}
}

func TestResolve(t *testing.T) {
	f, _ := os.Open("../examples/mapping.csv")
	defer func() { _ = f.Close() }()
	s, _, err := Import(f, Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		query, wantID, by, strength string
	}{
		{"/reisethemen/sommerurlaub/", "m-003", "path", "exact"},
		{"https://WWW.example.com/kreta-urlaub/", "m-004", "url", "exact"},
		{"sardinien urlaub", "m-001", "main_keyword", "exact"},
		{"Sommerurlaub am Strand", "m-003", "keyword", "exact"},
		{"Kreta", "m-004", "link_variant", "exact"},
		{"Kretaurlaub", "m-004", "main_keyword", "compact"},
		{"Reisen nach Kreta", "m-004", "keyword", "similar"},
	}
	for _, tc := range tests {
		got := Resolve(s, tc.query)
		if len(got) != 1 {
			t.Errorf("Resolve(%q) = %d matches, want 1", tc.query, len(got))
			continue
		}
		if got[0].Target.ID != tc.wantID || got[0].By != tc.by || got[0].Strength != tc.strength {
			t.Errorf("Resolve(%q) = %s by %s (%s), want %s by %s (%s)", tc.query,
				got[0].Target.ID, got[0].By, got[0].Strength, tc.wantID, tc.by, tc.strength)
		}
	}
	if got := Resolve(s, "Malta"); len(got) != 0 {
		t.Errorf("Resolve(Malta) = %v, want none", got)
	}
}

func TestResolveAmbiguous(t *testing.T) {
	s, _ := importString(t, header+
		"https://www.example.com/a/,Sardinien Urlaub,,,,c,,,de,\n"+
		"https://www.example.com/b/,Urlaub auf Sardinien,,,,c,,,de,\n", Options{})
	if got := Resolve(s, "Sardinien Urlaub"); len(got) != 1 {
		t.Fatalf("an exact match must hide similar ones, got %d", len(got))
	}
	if got := Resolve(s, "Urlaub Sardinien"); len(got) != 2 {
		t.Fatalf("two similar matches must both be returned so the caller asks, got %d", len(got))
	}
}
