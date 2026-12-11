package mapping

import (
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/KLIXPERT-io/interlink/textnorm"
)

// Validate checks the rows against each other. Rules that decide where a link
// goes are errors; team rules and doubtful cases are warnings.
//
// Errors:
//   - duplicate_url, duplicate_id: two rows for one page, or one id twice.
//   - keyword_conflict: one SEO keyword on two pages, compared by CompactKey,
//     so "Sardinien-Urlaub" and "Sardinienurlaub" count as the same.
//   - anchor_conflict: a link variant that equals a keyword or variant of
//     another page; the engine could not tell where it links.
//   - never_anchor_conflict: a row forbids a phrase it also lists as anchor.
//
// Warnings:
//   - keyword_overlap: same words in another order or form on two pages
//     ("Urlaub auf Sardinien" and "Sardinien Urlaub"). Usually one intent that
//     belongs to one page; the matcher skips such phrases as ambiguous.
//   - too_many_keywords: more than MaxSEOKeywords per page.
//   - short_phrase: an anchor under three letters.
//   - missing_cluster, no_clusters: the Optimizer selects source pages by cluster.
//   - mixed_hosts: the targets are on more than one host (www and non-www?).
//
// Phrases are compared only between rows of the same language and market.
func Validate(s *Snapshot) []Issue {
	var issues []Issue
	issues = append(issues, checkUnique(s.Targets)...)
	issues = append(issues, checkRows(s.Targets)...)

	groups := map[string][]int{}
	for i, t := range s.Targets {
		g := t.Language + "/" + t.Market
		groups[g] = append(groups[g], i)
	}
	names := make([]string, 0, len(groups))
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)
	for _, g := range names {
		issues = append(issues, checkPhrases(s.Targets, groups[g])...)
	}
	SortIssues(issues)
	return issues
}

func checkUnique(targets []Target) []Issue {
	var issues []Issue
	byURL := map[string][]int{}
	byID := map[string][]int{}
	hosts := map[string]bool{}
	for _, t := range targets {
		if t.URL != "" {
			byURL[t.URL] = append(byURL[t.URL], t.Row)
		}
		if t.ID != "" {
			byID[t.ID] = append(byID[t.ID], t.Row)
		}
		if u, err := url.Parse(t.URL); err == nil && u.Host != "" {
			hosts[u.Host] = true
		}
	}
	for u, rows := range byURL {
		if len(rows) > 1 {
			issues = append(issues, Issue{Severity: Error, Code: "duplicate_url", Row: rows[0], Column: "url", Value: u,
				Message: fmt.Sprintf("page %s appears in %d rows; merge them into one", u, len(rows)), RelatedRows: rows[1:]})
		}
	}
	for id, rows := range byID {
		if len(rows) > 1 {
			issues = append(issues, Issue{Severity: Error, Code: "duplicate_id", Row: rows[0], Column: "id", Value: id,
				Message: fmt.Sprintf("id %q is used in %d rows", id, len(rows)), RelatedRows: rows[1:]})
		}
	}
	if len(hosts) > 1 {
		hs := make([]string, 0, len(hosts))
		for h := range hosts {
			hs = append(hs, h)
		}
		sort.Strings(hs)
		issues = append(issues, Issue{Severity: Warning, Code: "mixed_hosts", Column: "url", Value: strings.Join(hs, ", "),
			Message: "the targets are on more than one host; check that each URL is the canonical one (www or not, http or https)"})
	}
	return issues
}

func checkRows(targets []Target) []Issue {
	var issues []Issue
	withCluster := 0
	for _, t := range targets {
		if t.Cluster != "" {
			withCluster++
		}
	}
	for _, t := range targets {
		if n := len(t.SEOPhrases()); n > MaxSEOKeywords {
			issues = append(issues, Issue{Severity: Warning, Code: "too_many_keywords", Row: t.Row, Column: "keywords",
				Message: fmt.Sprintf("%d SEO keywords (main keyword included); the team rule is at most %d per page", n, MaxSEOKeywords)})
		}
		if t.Cluster == "" && withCluster > 0 {
			issues = append(issues, Issue{Severity: Warning, Code: "missing_cluster", Row: t.Row, Column: "cluster",
				Message: "cluster is empty; the Optimizer cannot use this page's cluster to choose source pages"})
		}
		for _, p := range t.Anchors() {
			if len(textnorm.CompactKey(p)) < 3 {
				issues = append(issues, Issue{Severity: Warning, Code: "short_phrase", Row: t.Row, Value: p,
					Message: fmt.Sprintf("%q is very short as an anchor and will match in many unrelated places", p)})
			}
		}
	}
	if withCluster == 0 && len(targets) > 0 {
		issues = append(issues, Issue{Severity: Warning, Code: "no_clusters", Column: "cluster",
			Message: "no row has a cluster; the Optimizer cannot choose source pages by cluster"})
	}
	return issues
}

type use struct {
	target  int // index into targets
	phrase  string
	compact string
	seo     bool
}

func checkPhrases(targets []Target, idx []int) []Issue {
	var issues []Issue
	an, err := textnorm.For(targets[idx[0]].Language)
	if err != nil {
		return nil // reported per row as unsupported_language
	}

	compact := map[string][]use{}
	bag := map[string][]use{}
	for _, i := range idx {
		t := targets[i]
		seo := t.SEOPhrases()
		for _, p := range t.Anchors() {
			u := use{target: i, phrase: p, compact: textnorm.CompactKey(p), seo: slices.Contains(seo, p)}
			compact[u.compact] = append(compact[u.compact], u)
			bag[an.BagKey(p)] = append(bag[an.BagKey(p)], u)
		}
		anchors := map[string]bool{}
		for _, p := range t.Anchors() {
			anchors[textnorm.CompactKey(p)] = true
		}
		for _, n := range t.NeverAnchor {
			if anchors[textnorm.CompactKey(n)] {
				issues = append(issues, Issue{Severity: Error, Code: "never_anchor_conflict", Row: t.Row, Column: "never_anchor", Value: n,
					Message: fmt.Sprintf("%q is listed as never_anchor and as an anchor of the same page", n)})
			}
		}
	}

	for _, key := range sortedKeys(compact) {
		uses := compact[key]
		if distinctTargets(uses) < 2 {
			continue
		}
		code, what := "keyword_conflict", "SEO keyword"
		for _, u := range uses {
			if !u.seo {
				code, what = "anchor_conflict", "anchor"
				break
			}
		}
		issues = append(issues, conflict(Error, code, targets, uses,
			fmt.Sprintf("%s %q points to %d pages: %s; it must belong to one page", what, uses[0].phrase, distinctTargets(uses), pages(targets, uses))))
	}
	for _, key := range sortedKeys(bag) {
		uses := bag[key]
		if distinctTargets(uses) < 2 || onlyExactConflicts(uses) {
			continue
		}
		issues = append(issues, conflict(Warning, "keyword_overlap", targets, uses,
			fmt.Sprintf("%s use the same words in another order or form on %d pages: %s; this is usually one search intent for one page, and the engine will not link these phrases until it is resolved",
				quoteAll(uses), distinctTargets(uses), pages(targets, uses))))
	}
	return issues
}

func conflict(sev Severity, code string, targets []Target, uses []use, msg string) Issue {
	rows := rowsOf(targets, uses)
	return Issue{Severity: sev, Code: code, Row: rows[0], Value: uses[0].phrase, Message: msg, RelatedRows: rows[1:]}
}

func rowsOf(targets []Target, uses []use) []int {
	var rows []int
	for _, u := range uses {
		if r := targets[u.target].Row; !slices.Contains(rows, r) {
			rows = append(rows, r)
		}
	}
	slices.Sort(rows)
	return rows
}

func distinctTargets(uses []use) int {
	seen := map[int]bool{}
	for _, u := range uses {
		seen[u.target] = true
	}
	return len(seen)
}

func pages(targets []Target, uses []use) string {
	var ts []Target
	seen := map[int]bool{}
	for _, u := range uses {
		if !seen[u.target] {
			seen[u.target] = true
			ts = append(ts, targets[u.target])
		}
	}
	slices.SortFunc(ts, func(a, b Target) int { return a.Row - b.Row })
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = fmt.Sprintf("row %d (%s)", t.Row, t.URL)
	}
	return strings.Join(out, ", ")
}

func quoteAll(uses []use) string {
	var out []string
	for _, u := range uses {
		q := fmt.Sprintf("%q", u.phrase)
		if !slices.Contains(out, q) {
			out = append(out, q)
		}
	}
	return strings.Join(out, " and ")
}

// onlyExactConflicts reports whether every pair of pages in a word-overlap
// group already shares an exact phrase, which keyword_conflict or
// anchor_conflict reported as an error. A second, different overlap between
// the same two pages is still reported.
func onlyExactConflicts(uses []use) bool {
	for i, a := range uses {
		for _, b := range uses[i+1:] {
			if a.target != b.target && a.compact != b.compact {
				return false
			}
		}
	}
	return true
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
