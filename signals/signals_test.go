package signals

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/mapping"
)

func readFile(t *testing.T, name string, read func(f *os.File) (*Table, []mapping.Issue, error)) (*Table, []mapping.Issue) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	tab, issues, err := read(f)
	if err != nil {
		t.Fatal(err)
	}
	return tab, issues
}

func codes(issues []mapping.Issue) []string {
	var out []string
	for _, i := range issues {
		out = append(out, string(i.Severity)+":"+i.Code)
	}
	return out
}

// want is an expected value: nil for missing.
func want(v float64) *float64 { return &v }

func checkValue(t *testing.T, what string, got, exp *float64) {
	t.Helper()
	switch {
	case exp == nil && got != nil:
		t.Errorf("%s = %v, want missing (nil)", what, *got)
	case exp != nil && got == nil:
		t.Errorf("%s is missing, want %v", what, *exp)
	case exp != nil && math.Abs(*got-*exp) > 1e-9:
		t.Errorf("%s = %v, want %v", what, *got, *exp)
	}
}

type expected struct {
	url                                string
	clicks, impressions, ctr, position *float64
}

func checkPages(t *testing.T, tab *Table, pages []expected) {
	t.Helper()
	for _, p := range pages {
		e := tab.For(p.url)
		if e == nil {
			t.Errorf("no evidence for %s", p.url)
			continue
		}
		checkValue(t, p.url+" clicks", e.Clicks, p.clicks)
		checkValue(t, p.url+" impressions", e.Impressions, p.impressions)
		checkValue(t, p.url+" ctr", e.CTR, p.ctr)
		checkValue(t, p.url+" position", e.Position, p.position)
	}
}

func TestReadCSV(t *testing.T) {
	tab, issues := readFile(t, "gsc.csv", func(f *os.File) (*Table, []mapping.Issue, error) { return ReadCSV(f, "gsc.csv") })

	if got := codes(issues); !slices.Equal(got, []string{"warning:url_has_query"}) {
		t.Fatalf("issues %v: %+v", got, issues)
	}
	if !strings.HasPrefix(issues[0].Message, "2 rows for 2 URLs") || issues[0].Row != 11 {
		t.Errorf("url_has_query issue: %+v", issues[0])
	}
	if tab.Source != "gsc.csv" || tab.Property != "sc-domain:example.com" || tab.Period != "2026-11-01..2026-11-30" {
		t.Fatalf("table %q %q %q", tab.Source, tab.Property, tab.Period)
	}
	if len(tab.Pages) != 5 {
		t.Fatalf("%d pages: %v", len(tab.Pages), tab.Pages)
	}
	checkPages(t, tab, []expected{
		// Three queries, one of them reported for a #fragment jump link:
		// summed, and the position weighted by impressions.
		{"https://www.example.com/sardinien-urlaub/", want(155), want(5500), want(155.0 / 5500), want((4.5*4000 + 9.5*1000 + 3*500) / 5500)},
		// No clicks reported at all: clicks and CTR stay missing, not 0.
		{"https://www.example.com/kreta-urlaub/", nil, want(1000), nil, want(11)},
		// A page Search Console knows without numbers: evidence with
		// nothing in it, not no evidence.
		{"https://www.example.com/korsika-wandern/", nil, nil, nil, nil},
		// No impressions: the plain mean position. 0 clicks is a value.
		{"https://www.example.com/badeurlaub/", want(4), nil, nil, want(3)},
		// German number formats from a spreadsheet.
		{"https://www.example.com/reisezeit-sardinien/", want(1234), want(10000), want(0.1234), want(5.5)},
	})
}

func TestTableFor(t *testing.T) {
	tab, _ := readFile(t, "gsc.csv", func(f *os.File) (*Table, []mapping.Issue, error) { return ReadCSV(f, "gsc.csv") })

	e := tab.For("https://WWW.Example.com:443/sardinien-urlaub/")
	if e == nil || e.Page != "https://www.example.com/sardinien-urlaub/" || e.Source != "gsc.csv" || e.Period != "2026-11-01..2026-11-30" {
		t.Fatalf("evidence %+v", e)
	}
	*e.Clicks = 0
	if again := tab.For("https://www.example.com/sardinien-urlaub/"); *again.Clicks != 155 {
		t.Fatalf("changing returned evidence changed the table: %v", *again.Clicks)
	}
	for _, url := range []string{"https://www.example.com/mallorca/", "https://www.example.com/sardinien-urlaub", "not a url", ""} {
		if e := tab.For(url); e != nil {
			t.Errorf("For(%q) = %+v, want nil", url, e)
		}
	}
	var none *Table
	if none.For("https://www.example.com/") != nil {
		t.Error("a nil table has no evidence")
	}
}

func TestReadCSVBadRows(t *testing.T) {
	const header = "page,query,clicks,impressions,position,start_date,end_date,property\n"
	const good = "https://www.example.com/sardinien-urlaub/,sardinien urlaub,10,100,3,2026-11-01,2026-11-30,sc-domain:example.com\n"
	tests := []struct {
		name   string
		row    string
		issues []string
		column string
		pages  int
	}{
		{"relative URL", "/sardinien-urlaub/,sardinien urlaub,10,100,3,,,\n", []string{"error:invalid_url"}, "page", 1},
		{"empty URL", ",sardinien urlaub,10,100,3,,,\n", []string{"error:invalid_url"}, "page", 1},
		{"not a URL", "Sardinien Urlaub,sardinien urlaub,10,100,3,,,\n", []string{"error:invalid_url"}, "page", 1},
		{"word for a number", "https://www.example.com/kreta/,kreta,viele,100,3,,,\n", []string{"error:invalid_number"}, "clicks", 1},
		{"fractional clicks", "https://www.example.com/kreta/,kreta,\"1,5\",100,3,,,\n", []string{"error:invalid_number"}, "clicks", 1},
		{"negative impressions", "https://www.example.com/kreta/,kreta,1,-100,3,,,\n", []string{"error:invalid_number"}, "impressions", 1},
		{"mixed separators in a position", "https://www.example.com/kreta/,kreta,1,100,\"1.234,5\",,,\n", []string{"error:invalid_number"}, "position", 1},
		{"German date", "https://www.example.com/kreta/,kreta,1,100,3,01.11.2026,2026-11-30,\n", []string{"error:invalid_date"}, "start_date", 1},
		{"end before start", "https://www.example.com/kreta/,kreta,1,100,3,2026-11-30,2026-11-01,\n", []string{"error:invalid_date"}, "end_date", 1},
		{"two bad cells, two issues", "https://www.example.com/kreta/,kreta,x,y,3,,,\n", []string{"error:invalid_number", "error:invalid_number"}, "clicks", 1},
		{"a second property", "https://www.example.com/kreta/,kreta,1,100,3,2026-11-01,2026-11-30,https://www.example.com/\n", []string{"warning:mixed_properties"}, "property", 2},
		{"a parameter URL", "https://www.example.com/kreta/?seite=2,kreta,1,100,3,,,\n", []string{"warning:url_has_query"}, "page", 1},
		{"a blank row", ",,,,,,,\n", nil, "", 1},
		{"empty cells are missing", "https://www.example.com/kreta/,kreta,,,,,,\n", nil, "", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tab, issues, err := ReadCSV(strings.NewReader(header+good+tt.row), "gsc.csv")
			if err != nil {
				t.Fatal(err)
			}
			if got := codes(issues); !slices.Equal(got, tt.issues) {
				t.Fatalf("issues %v, want %v: %+v", got, tt.issues, issues)
			}
			if len(issues) > 0 && (issues[0].Row != 3 || issues[0].Column != tt.column) {
				t.Errorf("issue at row %d column %q, want row 3 column %q", issues[0].Row, issues[0].Column, tt.column)
			}
			if len(tab.Pages) != tt.pages {
				t.Errorf("%d pages, want %d", len(tab.Pages), tt.pages)
			}
			if e := tab.For("https://www.example.com/sardinien-urlaub/"); e == nil || *e.Clicks != 10 {
				t.Errorf("the good row must still be read: %+v", e)
			}
		})
	}
}

func TestReadCSVFile(t *testing.T) {
	tests := []struct {
		name   string
		csv    string
		issues []string
	}{
		{"empty file", "", []string{"error:missing_column"}},
		{"no page column", "url,query,clicks\nhttps://www.example.com/,a,1\n", []string{"error:missing_column"}},
		{"header only", "page,clicks\n", nil},
		{"page column alone, any case, BOM", "\xef\xbb\xbfPage\nhttps://www.example.com/kreta/\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tab, issues, err := ReadCSV(strings.NewReader(tt.csv), "gsc.csv")
			if err != nil {
				t.Fatal(err)
			}
			if got := codes(issues); !slices.Equal(got, tt.issues) {
				t.Fatalf("issues %v, want %v", got, tt.issues)
			}
			if tab == nil || tab.Pages == nil {
				t.Fatal("a table, possibly empty, must always come back")
			}
		})
	}
	if _, _, err := ReadCSV(strings.NewReader("page,query\n\"unterminated,x\n"), "gsc.csv"); err == nil {
		t.Fatal("broken CSV must be an error")
	}
}

func TestReadCSVPeriodSpansRows(t *testing.T) {
	csv := "page,clicks,impressions,start_date,end_date\n" +
		"https://www.example.com/kreta/,1,10,2026-10-01,2026-10-31\n" +
		"https://www.example.com/kreta/,2,20,2026-11-01,2026-11-30\n" +
		"https://www.example.com/korsika/,3,30,2026-11-01,2026-11-30\n" +
		"https://www.example.com/rhodos/,4,40,,\n"
	tab, issues, err := ReadCSV(strings.NewReader(csv), "gsc.csv")
	if err != nil || len(issues) != 0 {
		t.Fatal(err, issues)
	}
	if tab.Period != "2026-10-01..2026-11-30" {
		t.Errorf("table period %q", tab.Period)
	}
	if p := tab.For("https://www.example.com/korsika/").Period; p != "2026-11-01..2026-11-30" {
		t.Errorf("a page keeps its own, narrower period: %q", p)
	}
	if p := tab.For("https://www.example.com/rhodos/").Period; p != tab.Period {
		t.Errorf("a page without dates takes the table's period: %q", p)
	}
}

func TestParseNumbers(t *testing.T) {
	counts := []struct {
		in   string
		want *float64
		ok   bool
	}{
		{"", nil, true},
		{"0", want(0), true},
		{"1234", want(1234), true},
		{"1.234", want(1234), true},
		{"1,234", want(1234), true},
		{"1'234", want(1234), true},
		{"1.234.567", want(1234567), true},
		{"1 234", want(1234), true},
		{"1 234", want(1234), true},
		{"12.0", want(12), true},
		{"1,5", nil, false},
		{"1.2345", nil, false},
		{"1.234,567", nil, false},
		{"-3", nil, false},
		{"NaN", nil, false},
		{"Inf", nil, false},
		{"zwölf", nil, false},
	}
	for _, c := range counts {
		got, ok := parseCount(c.in)
		if ok != c.ok {
			t.Errorf("parseCount(%q) ok = %v", c.in, ok)
			continue
		}
		checkValue(t, "parseCount("+c.in+")", got, c.want)
	}
	positions := []struct {
		in   string
		want *float64
		ok   bool
	}{
		{"", nil, true},
		{"0", nil, true},
		{"3.5", want(3.5), true},
		{"3,5", want(3.5), true},
		{"12", want(12), true},
		{"1.234,5", nil, false},
		{"-1", nil, false},
		{"erster", nil, false},
	}
	for _, c := range positions {
		got, ok := parsePosition(c.in)
		if ok != c.ok {
			t.Errorf("parsePosition(%q) ok = %v", c.in, ok)
			continue
		}
		checkValue(t, "parsePosition("+c.in+")", got, c.want)
	}
}

func TestReadGSCJSON(t *testing.T) {
	tab, issues := readFile(t, "gsc-cli-page-query.json", func(f *os.File) (*Table, []mapping.Issue, error) { return ReadGSCJSON(f, "gsc-cli") })
	if got := codes(issues); !slices.Equal(got, []string{"warning:url_has_query"}) || issues[0].Row != 4 {
		t.Fatalf("issues %v: %+v", got, issues)
	}
	if tab.Source != "gsc-cli" || tab.Date != "2026-12-01" || tab.Property != "" || tab.Period != "" {
		t.Fatalf("table %q %q %q %q", tab.Source, tab.Date, tab.Property, tab.Period)
	}
	checkPages(t, tab, []expected{
		{"https://www.example.com/sardinien-urlaub/", want(150), want(5000), want(0.03), want((4.5*4000 + 9.5*1000) / 5000)},
		// gsc-cli's API client drops a metric that is 0: absent clicks
		// are 0 clicks, not missing.
		{"https://www.example.com/kreta-urlaub/", want(0), want(800), want(0), want(12)},
	})

	// The caller who ran gsc-cli knows the property and range.
	tab.Property, tab.Period = "sc-domain:example.com", "2026-11-01..2026-11-28"
	if e := tab.For("https://www.example.com/kreta-urlaub/"); e.Period != "2026-11-01..2026-11-28" || e.Date != "2026-12-01" {
		t.Fatalf("evidence %+v", e)
	}

	tab, issues = readFile(t, "gsc-cli-page.json", func(f *os.File) (*Table, []mapping.Issue, error) { return ReadGSCJSON(f, "gsc-cli") })
	if len(issues) != 0 || tab.Date != "" || len(tab.Pages) != 2 {
		t.Fatalf("issues %v, date %q, %d pages", codes(issues), tab.Date, len(tab.Pages))
	}
	checkPages(t, tab, []expected{
		{"https://www.example.com/sardinien-urlaub/", want(150), want(5500), want(150.0 / 5500), want(5.3)},
	})
}

func TestReadGSCJSONShapes(t *testing.T) {
	tests := []struct {
		name   string
		json   string
		issues []string
		pages  int
		err    bool
	}{
		{"data without the envelope", `{"rows": [{"keys": ["https://www.example.com/kreta/"], "clicks": 1, "impressions": 10, "position": 2}]}`, nil, 1, false},
		{"no rows for the range", `{"data": {"rows": [], "scope": "overall"}, "meta": {}}`, nil, 0, false},
		{"query dimension only", `{"data": {"rows": [{"keys": ["sardinien urlaub"], "clicks": 1}]}}`, []string{"error:missing_column"}, 0, false},
		{"query before page", `{"data": {"rows": [{"keys": ["sardinien urlaub", "https://www.example.com/kreta/"], "clicks": 1}]}}`, []string{"error:missing_column"}, 0, false},
		{"one row without keys", `{"data": {"rows": [{"keys": ["https://www.example.com/kreta/"], "clicks": 1}, {"clicks": 2}]}}`, []string{"error:invalid_url"}, 1, false},
		{"a metric as text", `{"data": {"rows": [{"keys": ["https://www.example.com/kreta/"], "clicks": "viele"}]}}`, []string{"error:invalid_number"}, 0, false},
		{"a negative metric", `{"data": {"rows": [{"keys": ["https://www.example.com/kreta/"], "impressions": -1}]}}`, []string{"error:invalid_number"}, 0, false},
		{"null is missing", `{"data": {"rows": [{"keys": ["https://www.example.com/kreta/"], "clicks": null, "impressions": 5}]}}`, nil, 1, false},
		{"gsc-cli error", `{"error": {"code": "auth_denied", "message": "no access to the property"}}`, nil, 0, true},
		{"another command's output", `{"data": {"siteEntry": []}, "meta": {}}`, nil, 0, true},
		{"not JSON", `page,query`, nil, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tab, issues, err := ReadGSCJSON(strings.NewReader(tt.json), "gsc-cli")
			if (err != nil) != tt.err {
				t.Fatalf("err = %v, want error %v", err, tt.err)
			}
			if err != nil {
				return
			}
			if got := codes(issues); !slices.Equal(got, tt.issues) {
				t.Fatalf("issues %v, want %v: %+v", got, tt.issues, issues)
			}
			if len(tab.Pages) != tt.pages {
				t.Fatalf("%d pages, want %d", len(tab.Pages), tt.pages)
			}
		})
	}

	tab, _, err := ReadGSCJSON(strings.NewReader(`{"data": {"rows": [{"keys": ["https://www.example.com/kreta/"], "clicks": null, "impressions": 5}]}}`), "gsc-cli")
	if err != nil {
		t.Fatal(err)
	}
	checkPages(t, tab, []expected{{"https://www.example.com/kreta/", nil, want(5), nil, nil}})
}

// emitted finds every issue code the package's source can produce, by
// reading the source, so a new code cannot hide behind a missing test case.
var emitted = regexp.MustCompile(`(?:add\(mapping\.(?:Error|Warning), |bad\()"([a-z_]+)"`)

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
	if len(seen) < 6 {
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

// The code table in docs/INPUT-FORMATS.md §2 is what the SEO team reads, so
// it must list exactly the codes the readers report.
func TestInputFormatsDocumentsEveryCode(t *testing.T) {
	doc, err := os.ReadFile("../docs/INPUT-FORMATS.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(doc)
	start := strings.Index(text, "\n## 2. Search Console")
	if start < 0 {
		t.Fatal("INPUT-FORMATS.md has no section 2. Search Console")
	}
	section := text[start+1:]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	table := strings.Index(section, "### What the check reports")
	if table < 0 {
		t.Fatal("INPUT-FORMATS.md §2 has no code table")
	}
	row := regexp.MustCompile("^\\| (?:error|warning) \\| (`[a-z_]+`(?:, `[a-z_]+`)*) \\|")
	code := regexp.MustCompile("`([a-z_]+)`")
	var documented []string
	for _, line := range strings.Split(section[table:], "\n") {
		if m := row.FindStringSubmatch(line); m != nil {
			for _, c := range code.FindAllStringSubmatch(m[1], -1) {
				documented = append(documented, c[1])
			}
		}
	}
	slices.Sort(documented)
	if !slices.Equal(documented, Codes()) {
		t.Errorf("INPUT-FORMATS.md §2 documents %v\nthe package emits      %v", documented, Codes())
	}
}
