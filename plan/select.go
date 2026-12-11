// Package plan chooses which candidate links become proposals: it applies the
// link budgets, ranks what is left, and, for the Optimizer, picks the pages to
// search for anchors (plan §6.1 step 5, §6.2 B and F).
//
// # Selection
//
// Select drops every candidate that failed a guard rule or that the judge
// rejected, each with its reason. It then works through the rest in rank
// order and keeps a candidate only while every budget still has room. All
// budgets apply together (decision 7):
//
//   - per paragraph: at most Budgets.PerParagraph new links in one paragraph;
//   - per page: at most Budgets.PerPage new links on one page per cycle;
//   - per target: at most Budgets.PerTarget new links to one target per cycle;
//   - density: the page's existing links plus the selected ones stay within
//     Budgets.Per100Words links per 100 words of its linkable text.
//
// On each page, a target gets only its first eligible occurrence: the
// earliest paragraph, then the earliest position in it (ILA example 2: never
// a second link). Eligible means the occurrence passed the guard, was not
// rejected by the judge and fits the budgets, so when the earliest occurrence
// sits in a paragraph that already got its link, the next one takes its
// place. Every later occurrence is dropped as later_occurrence.
//
// # Ranking (ILA §4 F)
//
// Candidates are ranked by these keys, each one only breaking ties of the
// keys before it:
//
//  1. the judge's band: accept, then review, then unjudged;
//  2. the proposal's priority: 1 (an anchor already in the text) before 2
//     (an added sentence);
//  3. matches of the mapping's own phrases before derived ones (word order,
//     paraphrase);
//  4. the judge's probability, highest first;
//  5. the mapping priority of the target, 1 first, unset last;
//  6. source pages that are hubs first;
//  7. the paragraph's position on its page, earliest first;
//  8. Search Console impressions of the source page, most first, missing
//     last. Search Console data only breaks ties: it never blocks or allows
//     a link (plan §6.2 F);
//  9. the proposal id, so the order never depends on the input order.
//
// Everything here is pure: no I/O, no clock, no environment.
package plan

import (
	"cmp"
	"container/heap"
	"fmt"
	"slices"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/guard"
	"github.com/KLIXPERT-io/interlink/judge"
	"github.com/KLIXPERT-io/interlink/ledger"
)

// Budgets limit how many new links one cycle may set. Zero means no limit for
// that field.
type Budgets struct {
	// PerPage is the most new links on one source page per cycle.
	PerPage int `json:"per_page"`
	// PerParagraph is the most new links in one paragraph per cycle.
	PerParagraph int `json:"per_paragraph"`
	// PerTarget is the most new links to one target per cycle.
	PerTarget int `json:"per_target"`
	// Per100Words caps a page's links, existing and new, per 100 words of
	// its linkable text.
	Per100Words float64 `json:"per_100_words"`
}

// DefaultBudgets are the plan's defaults (§6.1 step 3): 3 new links per page
// and 1 per paragraph, 10 per target per cycle, and at most 1 link per 100
// words.
func DefaultBudgets() Budgets {
	return Budgets{PerPage: 3, PerParagraph: 1, PerTarget: 10, Per100Words: 1.0}
}

// Candidate is a proposal whose guard checks, verdict and evidence are
// filled in, with what ranking and budgets need to know about it.
type Candidate struct {
	P *ledger.Proposal
	// Pos is the paragraph's position on its page (content.Paragraph.Pos).
	Pos int
	// Page is the source page, for the density budget. When nil, density is
	// not checked for this candidate.
	Page *content.Page
	// TargetPriority is the mapping priority of the target, nil when unset.
	TargetPriority *int
	// SourceRole and TargetRole are the mapping roles of the source and the
	// target page, empty when the page is not in the mapping. Ranking uses
	// SourceRole; TargetRole is carried for the report.
	SourceRole, TargetRole string
}

// Dropped is a candidate that did not become a proposal, and why.
type Dropped struct {
	P      *ledger.Proposal `json:"proposal"`
	Reason guard.Reason     `json:"reason"`
	Detail string           `json:"detail,omitempty"`
}

// Select decides which candidates become proposals. It returns the kept ones
// in rank order, with Proposal.Rank set from 1, and the dropped ones with
// their reason, also in rank order; a dropped proposal's Rank is reset to 0.
// Candidates without a proposal are ignored.
func Select(cands []Candidate, b Budgets) (kept []*ledger.Proposal, dropped []Dropped) {
	var out []decision
	groups := map[[2]string]*group{}
	var order []*group
	for i := range cands {
		c := &cands[i]
		if c.P == nil {
			continue
		}
		c.P.Rank = 0
		if f, failed := guard.FirstFailure(c.P.Checks); failed {
			out = append(out, decision{c: c, reason: f.Rule, detail: f.Detail})
			continue
		}
		if c.P.Band() == judge.Reject {
			out = append(out, decision{c: c, reason: guard.JudgeRejected,
				detail: fmt.Sprintf("the judge found the meaning in context does not fit (p %.2f)", c.P.Verdict.P)})
			continue
		}
		k := [2]string{pageKey(c), c.P.Target.URL}
		g := groups[k]
		if g == nil {
			g = &group{}
			groups[k] = g
			order = append(order, g)
		}
		g.items = append(g.items, c)
	}

	h := &heads{}
	for _, g := range order {
		slices.SortFunc(g.items, func(a, b *Candidate) int {
			return cmp.Or(cmp.Compare(a.Pos, b.Pos), cmp.Compare(a.P.Span.Start, b.P.Span.Start), cmp.Compare(a.P.ID, b.P.ID))
		})
		heap.Push(h, g)
	}
	used := newUsage()
	for h.Len() > 0 {
		g := heap.Pop(h).(*group)
		c := g.items[g.next]
		reason, detail := used.check(c, b)
		switch reason {
		case "":
			used.add(c)
			out = append(out, decision{c: c, kept: true})
			for _, later := range g.items[g.next+1:] {
				out = append(out, decision{c: later, reason: guard.LaterOccurrence,
					detail: fmt.Sprintf("paragraph %d already links %s on this page", c.Pos, c.P.Target.URL)})
			}
		case guard.BudgetParagraph:
			// Only this paragraph is full: the next occurrence may fit.
			out = append(out, decision{c: c, reason: reason, detail: detail})
			if g.next++; g.next < len(g.items) {
				heap.Push(h, g)
			}
		default:
			// The page or the target is full: every later occurrence is too.
			for _, rest := range g.items[g.next:] {
				out = append(out, decision{c: rest, reason: reason, detail: detail})
			}
		}
	}

	slices.SortFunc(out, func(a, b decision) int { return compare(a.c, b.c) })
	for _, d := range out {
		if d.kept {
			kept = append(kept, d.c.P)
			d.c.P.Rank = len(kept)
		} else {
			dropped = append(dropped, Dropped{P: d.c.P, Reason: d.reason, Detail: d.detail})
		}
	}
	return kept, dropped
}

type decision struct {
	c      *Candidate
	kept   bool
	reason guard.Reason
	detail string
}

func pageKey(c *Candidate) string {
	if !c.P.Source.Ref.IsZero() {
		return c.P.Source.Ref.String()
	}
	return c.P.Source.URL
}

// group is the eligible occurrences of one target on one page, earliest
// first; next is the first one not decided yet.
type group struct {
	items []*Candidate
	next  int
}

// heads orders groups by the rank of their next occurrence, best first.
type heads []*group

func (h heads) Len() int           { return len(h) }
func (h heads) Less(i, j int) bool { return compare(h[i].items[h[i].next], h[j].items[h[j].next]) < 0 }
func (h heads) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *heads) Push(x any)        { *h = append(*h, x.(*group)) }
func (h *heads) Pop() any {
	old := *h
	g := old[len(old)-1]
	*h = old[:len(old)-1]
	return g
}

// usage counts the links selected so far.
type usage struct {
	page, target map[string]int
	para         map[paraKey]int
}

type paraKey struct {
	page string
	pos  int
}

func newUsage() *usage {
	return &usage{page: map[string]int{}, target: map[string]int{}, para: map[paraKey]int{}}
}

// check returns the first budget the candidate would break, in the order
// paragraph, page, target, density, or "" when it fits.
func (u *usage) check(c *Candidate, b Budgets) (guard.Reason, string) {
	page := pageKey(c)
	switch {
	case b.PerParagraph > 0 && u.para[paraKey{page, c.Pos}] >= b.PerParagraph:
		return guard.BudgetParagraph, fmt.Sprintf("paragraph %d already gets %d new link(s) this cycle", c.Pos, b.PerParagraph)
	case b.PerPage > 0 && u.page[page] >= b.PerPage:
		return guard.BudgetPage, fmt.Sprintf("the page already gets %d new links this cycle", b.PerPage)
	case b.PerTarget > 0 && u.target[c.P.Target.URL] >= b.PerTarget:
		return guard.BudgetTarget, fmt.Sprintf("the target already gets %d new links this cycle", b.PerTarget)
	}
	if b.Per100Words > 0 && c.Page != nil {
		words := c.Page.Words()
		links := len(c.Page.Links) + u.page[page] + 1
		if float64(links)*100 > b.Per100Words*float64(words) {
			return guard.Density, fmt.Sprintf("%d links in %d words would exceed %g per 100 words", links, words, b.Per100Words)
		}
	}
	return "", ""
}

func (u *usage) add(c *Candidate) {
	page := pageKey(c)
	u.page[page]++
	u.para[paraKey{page, c.Pos}]++
	u.target[c.P.Target.URL]++
}
