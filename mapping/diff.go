package mapping

import (
	"fmt"
	"slices"
)

// Diff is what changed between two snapshots, keyed by target URL. It is how
// a new mapping import limits re-matching to what changed (plan D8).
type Diff struct {
	From      string         `json:"from"`
	To        string         `json:"to"`
	Added     []string       `json:"added"`
	Removed   []string       `json:"removed"`
	Changed   []TargetChange `json:"changed"`
	Unchanged int            `json:"unchanged"`
}

// TargetChange lists the changed fields of one target.
type TargetChange struct {
	URL    string        `json:"url"`
	Fields []FieldChange `json:"fields"`
}

// FieldChange is one changed field. Scalar fields carry Before and After;
// list fields carry the phrases Added and Removed.
type FieldChange struct {
	Field   string   `json:"field"`
	Before  string   `json:"before,omitempty"`
	After   string   `json:"after,omitempty"`
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

// Empty reports whether nothing changed.
func (d Diff) Empty() bool {
	return len(d.Added) == 0 && len(d.Removed) == 0 && len(d.Changed) == 0
}

// Compare returns the changes from snapshot a to snapshot b. Phrase lists are
// compared as sets: reordering phrases in a cell is not a change. Notes are
// not compared.
func Compare(a, b *Snapshot) Diff {
	d := Diff{From: a.ID, To: b.ID, Added: []string{}, Removed: []string{}, Changed: []TargetChange{}}
	old := map[string]Target{}
	for _, t := range a.Targets {
		old[t.URL] = t
	}
	seen := map[string]bool{}
	for _, nt := range b.Targets {
		seen[nt.URL] = true
		ot, ok := old[nt.URL]
		if !ok {
			d.Added = append(d.Added, nt.URL)
			continue
		}
		if fields := compareTarget(ot, nt); len(fields) > 0 {
			d.Changed = append(d.Changed, TargetChange{URL: nt.URL, Fields: fields})
		} else {
			d.Unchanged++
		}
	}
	for _, ot := range a.Targets {
		if !seen[ot.URL] {
			d.Removed = append(d.Removed, ot.URL)
		}
	}
	slices.Sort(d.Added)
	slices.Sort(d.Removed)
	return d
}

func compareTarget(a, b Target) []FieldChange {
	var out []FieldChange
	scalar := func(field, x, y string) {
		if x != y {
			out = append(out, FieldChange{Field: field, Before: x, After: y})
		}
	}
	list := func(field string, x, y []string) {
		added, removed := setDiff(x, y)
		if len(added) > 0 || len(removed) > 0 {
			out = append(out, FieldChange{Field: field, Added: added, Removed: removed})
		}
	}
	scalar("id", a.ID, b.ID)
	scalar("main_keyword", a.MainKeyword, b.MainKeyword)
	list("keywords", a.Keywords, b.Keywords)
	list("link_variants", a.LinkVariants, b.LinkVariants)
	list("never_anchor", a.NeverAnchor, b.NeverAnchor)
	list("protected", a.Protected, b.Protected)
	scalar("cluster", a.Cluster, b.Cluster)
	scalar("role", a.Role, b.Role)
	scalar("priority", prio(a.Priority), prio(b.Priority))
	scalar("language", a.Language, b.Language)
	scalar("market", a.Market, b.Market)
	scalar("status", a.Status, b.Status)
	return out
}

func prio(p *int) string {
	if p == nil {
		return ""
	}
	return fmt.Sprint(*p)
}

func setDiff(a, b []string) (added, removed []string) {
	for _, y := range b {
		if !slices.Contains(a, y) {
			added = append(added, y)
		}
	}
	for _, x := range a {
		if !slices.Contains(b, x) {
			removed = append(removed, x)
		}
	}
	return added, removed
}
