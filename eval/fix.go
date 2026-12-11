package eval

import "sort"

// Fix says what to do about an issue code ReadGold reports. It returns ""
// for a code this package never emits.
func Fix(code string) string { return fixes[code] }

// Codes lists every issue code ReadGold emits, sorted.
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
	"no_items":         "export the tab that holds the labelled candidates: this one has a header but no rows",
	"missing_column":   "add the column; source_url, anchor, target_url, context and label are required",
	"duplicate_column": "delete one of the two columns",
	"unknown_column":   "none needed; the column is ignored",

	// one row
	"missing_source_url":    "fill in the URL of the page the link would be on",
	"missing_anchor":        "fill in the anchor text",
	"missing_target_url":    "fill in the URL of the page the link would lead to",
	"missing_context":       "fill in the paragraph around the anchor",
	"missing_label":         "label the row: ok, wrong_meaning, wrong_target or not_helpful",
	"invalid_label":         "use ok, wrong_meaning, wrong_target or not_helpful",
	"invalid_derived":       "use true or false, or leave the cell empty",
	"anchor_not_in_context": "copy the anchor exactly as it appears in the context, or mark it «like this»",

	// between rows
	"duplicate_item":     "none needed; the repeat is ignored",
	"conflicting_labels": "agree on one label and delete the other row",
}
