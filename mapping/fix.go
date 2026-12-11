package mapping

import "sort"

// Fix says what to do about an issue code, in the words of the code table in
// docs/INPUT-FORMATS.md. It returns "" for a code this package never emits.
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
	"no_targets":       "export the tab that holds the mapping: this one has a header but no rows",
	"missing_column":   "add the column; url and main_keyword are required",
	"duplicate_column": "delete one of the two columns",
	"unknown_column":   "none needed; the column is ignored",

	// one row
	"missing_url":          "write the full page URL",
	"invalid_url":          "write the full URL, e.g. https://www.example.com/page/",
	"url_has_query":        "use the canonical page URL, without ?…",
	"url_has_fragment":     "use the canonical page URL, without #…",
	"missing_main_keyword": "fill in main_keyword",
	"missing_language":     "fill in the language column, or pass --language",
	"unsupported_language": "use de or en",
	"invalid_role":         "use hub, spoke, offer, blog or other",
	"invalid_priority":     "use a whole number from 1 to 5, or leave the cell empty",
	"invalid_status":       "use active or paused",
	"too_many_keywords":    "keep the best 4 SEO keywords; further anchors belong in link_variants",
	"short_phrase":         "use a phrase of at least 3 letters",
	"duplicate_keyword":    "none needed; the repeat is ignored",
	"redundant_variant":    "none needed; the repeat is ignored",

	// between rows
	"duplicate_url":         "merge the rows: one row per page",
	"duplicate_id":          "make the ids unique",
	"keyword_conflict":      "give the keyword to one page",
	"anchor_conflict":       "remove the phrase from one of the pages",
	"never_anchor_conflict": "remove the phrase from link_variants or from never_anchor",
	"keyword_overlap":       "give the search intent to one page, or confirm both; until then these phrases are not linked",
	"missing_cluster":       "fill in the cluster",
	"no_clusters":           "fill in the cluster column",
	"mixed_hosts":           "use the canonical host everywhere",
}
