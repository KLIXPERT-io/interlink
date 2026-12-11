package eval

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/mapping"
)

func TestReadGold(t *testing.T) {
	csv := "\xef\xbb\xbf" + `label,anchor,source_url,target_url,context,derived,note,profile
ok,Sardinien Urlaub,https://www.example.com/a/,https://www.example.com/sardinien-urlaub/,Wir planen einen Sardinien Urlaub im Mai.,,gut,
Wrong Meaning,urlaub auf sardinien,https://www.example.com/b/,https://www.example.com/sardinien-urlaub/,Kein Urlaub auf Sardinien ohne Fähre.,TRUE,,Title: Sardinien
not-helpful,Rom,https://www.example.com/c/,https://www.example.com/rom/,Die Reise nach «Rom» war kurz.,no,,
link ok,Strand,https://www.example.com/d/,https://www.example.com/strand/,Am Strand.,,,

`
	items, issues, err := ReadGold(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("issues: %+v", issues)
	}
	if len(items) != 4 {
		t.Fatalf("%d items, want 4", len(items))
	}
	a, b, c, d := items[0], items[1], items[2], items[3]
	if a.Row != 2 || a.Label != LabelOK || !a.Positive() || a.Note != "gut" || a.Derived {
		t.Errorf("row 2 = %+v", a)
	}
	if a.Context != "Wir planen einen «Sardinien Urlaub» im Mai." {
		t.Errorf("an unmarked context gets the anchor marked: %q", a.Context)
	}
	if b.Label != LabelWrongMeaning || !b.Derived || b.Positive() || b.Profile != "Title: Sardinien" {
		t.Errorf("row 3 = %+v", b)
	}
	if b.Context != "Kein «Urlaub auf Sardinien» ohne Fähre." {
		t.Errorf("the anchor is found regardless of case: %q", b.Context)
	}
	if c.Label != LabelNotHelpful || c.Context != "Die Reise nach «Rom» war kurz." {
		t.Errorf("an already marked context stays as it is: %+v", c)
	}
	if d.Label != LabelOK {
		t.Errorf("link ok reads as ok: %+v", d)
	}
	if cand := a.Candidate(); cand.ID != "gold row 2" || cand.Context != a.Context || cand.Anchor != a.Anchor {
		t.Errorf("Candidate = %+v", cand)
	}
}

func TestReadGoldReportsProblems(t *testing.T) {
	csv := `source_url,anchor,target_url,context,label,extra,label
`
	_, issues, err := ReadGold(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if got := codes(issues); !slices.Equal(got, []string{"duplicate_column", "unknown_column"}) {
		t.Errorf("header issues %v", got)
	}

	csv = `source_url,anchor,target_url,context,label,derived
https://www.example.com/a/,Sardinien,https://www.example.com/s/,Auf Sardinien.,ok,
,,,,ok,
https://www.example.com/a/,Sardinien,https://www.example.com/s/,Auf Sardinien.,,
https://www.example.com/a/,Sardinien,https://www.example.com/s/,Auf Sardinien.,great,
https://www.example.com/a/,Sardinien,https://www.example.com/s/,Auf Sardinien.,ok,maybe
https://www.example.com/a/,Korsika,https://www.example.com/s/,Auf Sardinien.,ok,
https://www.example.com/a/,Sardinien,https://www.example.com/s/,Auf Sardinien.,ok,
https://www.example.com/a/,Sardinien,https://www.example.com/s/,Auf Sardinien.,wrong_target,
`
	items, issues, err := ReadGold(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"missing_anchor", "missing_context", "missing_source_url", "missing_target_url", // row 3
		"missing_label", "invalid_label", "invalid_derived", "anchor_not_in_context",
		"duplicate_item", "conflicting_labels",
	}
	got := codes(issues)
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("missing issue %s in %v", w, got)
		}
	}
	if len(items) != 1 || items[0].Row != 2 {
		t.Errorf("items %+v, want only row 2: rows with errors and repeats are left out", items)
	}
	for _, i := range issues {
		if i.Code == "duplicate_item" && (i.Severity != mapping.Warning || !slices.Equal(i.RelatedRows, []int{2})) {
			t.Errorf("duplicate_item = %+v", i)
		}
	}

	for name, csv := range map[string]string{"empty": "", "no rows": "source_url,anchor,target_url,context,label\n", "no label column": "source_url,anchor,target_url,context\nx,y,z,y\n"} {
		_, issues, err := ReadGold(strings.NewReader(csv))
		if err != nil || !mapping.HasErrors(issues) {
			t.Errorf("%s: %v, %+v; want an error issue", name, err, issues)
		}
	}
	if _, _, err := ReadGold(strings.NewReader("a,\"b\nc")); err == nil {
		t.Error("broken CSV must be an error")
	}
}

func codes(issues []mapping.Issue) []string {
	var out []string
	for _, i := range issues {
		out = append(out, i.Code)
	}
	return out
}

// emitted finds every issue code the package's source can produce, by
// reading the source, so a new code cannot hide behind a missing test case.
var emitted = regexp.MustCompile(`(?:Code: |code: |add\(mapping\.(?:Error|Warning), )"([a-z_]+)"`)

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
	if len(seen) < 12 {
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

// The table under docs/INPUT-FORMATS.md §5 is what the reviewers read, so it
// must list exactly the codes ReadGold reports.
func TestInputFormatsDocumentsEveryGoldCode(t *testing.T) {
	doc, err := os.ReadFile("../docs/INPUT-FORMATS.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(doc), "\n## 5.")
	if !ok {
		t.Fatal("INPUT-FORMATS.md has no section 5")
	}
	rest, _, _ = strings.Cut(rest, "\n## 6.")
	row := regexp.MustCompile("^\\| (?:error|warning) \\| `([a-z_]+)` \\|")
	var documented []string
	for _, line := range strings.Split(rest, "\n") {
		if m := row.FindStringSubmatch(line); m != nil {
			documented = append(documented, m[1])
		}
	}
	slices.Sort(documented)
	if !slices.Equal(documented, Codes()) {
		t.Errorf("INPUT-FORMATS.md §5 documents %v\nReadGold emits            %v", documented, Codes())
	}
}
