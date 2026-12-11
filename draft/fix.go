package draft

import "sort"

// Fix says what to do about a violation code, for the review sheet. It
// returns "" for a code Check never reports.
func Fix(code string) string { return fixes[code] }

// Codes lists every violation code Check reports, sorted.
func Codes() []string {
	out := make([]string, 0, len(fixes))
	for c := range fixes {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

var fixes = map[string]string{
	"empty":                "draft again: the candidate adds no words",
	"not_single_insertion": "draft again: the edit may only add text; every character of the paragraph must stay as it is",
	"protected_changed":    "draft again, adding the text outside the protected phrase",
	"anchor_missing":       "draft again with the anchor phrase written exactly as given, inside the new text",
	"anchor_repeated":      "draft again with the anchor phrase exactly once",
	"anchor_protected":     "choose another anchor: protected phrases of the source page never become a link",
	"too_long":             "draft a shorter addition, or raise the word limit for this campaign",
	"near_copy":            "draft again in other words: the engine already wrote a sentence like this elsewhere on the site",
	"wrong_language":       "draft again in the page's language",
	"check_failed":         "run the check again when the embedding model is reachable",
}
