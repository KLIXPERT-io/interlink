package guard

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// emitted finds every issue code the package's source can produce. It reads
// the source instead of running inputs, so a new code cannot hide behind a
// missing test case.
var emitted = regexp.MustCompile(`(?:Code: |add\(mapping\.(?:Error|Warning), )"([a-z_]+)"`)

func emittedCodes(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range emitted.FindAllStringSubmatch(string(src), -1) {
			out = append(out, m[1])
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestEveryEmittedCodeHasAFix(t *testing.T) {
	seen := emittedCodes(t)
	if len(seen) < 8 {
		t.Fatalf("found only %d codes in the source; the pattern is broken", len(seen))
	}
	if !slices.Equal(seen, Codes()) {
		t.Errorf("the source emits %v\nFix knows        %v", seen, Codes())
	}
	for _, c := range Codes() {
		if Fix(c) == "" {
			t.Errorf("%s has no Fix", c)
		}
	}
}

// The tables under docs/INPUT-FORMATS.md §3 and §4 are what the SEO team
// reads, so together they must list exactly the codes the readers report.
func TestInputFormatsDocumentsEveryCode(t *testing.T) {
	doc, err := os.ReadFile("../docs/INPUT-FORMATS.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(doc), "\n## 3.")
	if !ok {
		t.Fatal("INPUT-FORMATS.md has no section 3")
	}
	rest, _, _ = strings.Cut(rest, "\n## 5.") // §5 is eval's gold.csv
	row := regexp.MustCompile("^\\| (?:error|warning) \\| `([a-z_]+)` \\|")
	var documented []string
	for _, line := range strings.Split(rest, "\n") {
		if m := row.FindStringSubmatch(line); m != nil {
			documented = append(documented, m[1])
		}
	}
	slices.Sort(documented)
	documented = slices.Compact(documented)
	if !slices.Equal(documented, Codes()) {
		t.Errorf("INPUT-FORMATS.md §3–4 document %v\nthe package emits         %v", documented, Codes())
	}
}
