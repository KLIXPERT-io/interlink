package mapping

import (
	"cmp"
	"slices"
)

// Severity of an Issue. An error makes the mapping unusable for linking,
// because a link could go to the wrong page; a warning breaks a team rule or
// looks doubtful but cannot cause a wrong link.
type Severity string

// The severities.
const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

// Issue is one finding about the mapping file.
type Issue struct {
	Severity Severity `json:"severity"`
	Code     string   `json:"code"`
	// Row is the spreadsheet row: the header is row 1. Zero when the issue is
	// about the file as a whole.
	Row         int    `json:"row,omitempty"`
	Column      string `json:"column,omitempty"`
	Value       string `json:"value,omitempty"`
	Message     string `json:"message"`
	RelatedRows []int  `json:"related_rows,omitempty"`
}

// HasErrors reports whether any issue is an error.
func HasErrors(issues []Issue) bool {
	return slices.ContainsFunc(issues, func(i Issue) bool { return i.Severity == Error })
}

// Count returns the number of errors and warnings.
func Count(issues []Issue) (errors, warnings int) {
	for _, i := range issues {
		if i.Severity == Error {
			errors++
		} else {
			warnings++
		}
	}
	return errors, warnings
}

// SortIssues orders issues by row, then errors before warnings, then code.
func SortIssues(issues []Issue) {
	slices.SortStableFunc(issues, func(a, b Issue) int {
		return cmp.Or(
			cmp.Compare(a.Row, b.Row),
			cmp.Compare(rank(a.Severity), rank(b.Severity)),
			cmp.Compare(a.Code, b.Code),
		)
	})
}

func rank(s Severity) int {
	if s == Error {
		return 0
	}
	return 1
}
