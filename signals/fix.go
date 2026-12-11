package signals

import "sort"

// Fix says what to do about an issue code, in the words of the code table in
// docs/INPUT-FORMATS.md §2. It returns "" for a code this package never
// emits.
func Fix(code string) string { return fixes[code] }

// Codes lists every issue code this package emits, sorted.
func Codes() []string {
	out := make([]string, 0, len(fixes))
	for c := range fixes {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

var fixes = map[string]string{
	"missing_column":   "export with a page column; for gsc-cli use --dimensions page,query",
	"invalid_url":      "write the full URL, e.g. https://www.example.com/page/",
	"invalid_number":   "fix the cell, or leave it empty when the value is not available",
	"invalid_date":     "fix the date: YYYY-MM-DD, with start_date not after end_date",
	"url_has_query":    "none needed; the engine only links canonical pages",
	"mixed_properties": "export one property per file: two properties count the same clicks twice",
}
