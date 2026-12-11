package mapping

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
var emitted = regexp.MustCompile(`(?:Code: |(?:add|conflict)\((?:Error|Warning), |code, what :?= |URLError\{)"([a-z_]+)"`)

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
	if len(seen) < 20 {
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

// The code table in docs/INPUT-FORMATS.md is what the SEO team reads, so it
// must list exactly the codes the importer reports.
func TestInputFormatsDocumentsEveryCode(t *testing.T) {
	doc, err := os.ReadFile("../docs/INPUT-FORMATS.md")
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile("^\\| (`[a-z_]+`(?:, `[a-z_]+`)*) \\| (?:error|warning) \\|")
	code := regexp.MustCompile("`([a-z_]+)`")
	var documented []string
	for _, line := range strings.Split(string(doc), "\n") {
		if m := row.FindStringSubmatch(line); m != nil {
			for _, c := range code.FindAllStringSubmatch(m[1], -1) {
				documented = append(documented, c[1])
			}
		}
	}
	slices.Sort(documented)
	if !slices.Equal(documented, Codes()) {
		t.Errorf("INPUT-FORMATS.md documents %v\nthe package emits   %v", documented, Codes())
	}
}
