package guard

import "sort"

// Fix says what to do about an issue code of ReadExclusions or ReadProtected,
// in the words of the tables in docs/INPUT-FORMATS.md §3 and §4. It returns
// "" for a code this package never emits.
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
	// the file
	"empty_file":       "export the sheet again: the file has no header row",
	"missing_column":   "add the column: url_pattern in exclusions.csv, phrase in protected.csv",
	"duplicate_column": "delete one of the two columns",
	"unknown_column":   "none needed; the column is ignored",

	// one row
	"missing_pattern":    "fill in url_pattern, or delete the row",
	"invalid_pattern":    "write the full canonical URL, e.g. https://www.example.com/impressum/, or a prefix ending in *",
	"invalid_applies_to": "use source, target or both; empty means both",
	"duplicate_pattern":  "none needed; delete the repeated row",
	"missing_phrase":     "fill in the phrase, or delete the row",
	"duplicate_phrase":   "none needed; the repeat is ignored",
}
