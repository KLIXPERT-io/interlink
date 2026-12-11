package plan

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/guard"
	"github.com/KLIXPERT-io/interlink/judge"
	"github.com/KLIXPERT-io/interlink/ledger"
	"github.com/KLIXPERT-io/interlink/signals"
)

const (
	sardinien = "https://www.example.com/sardinien-urlaub/"
	kreta     = "https://www.example.com/kreta-urlaub/"
	rom       = "https://www.example.com/rom/"
	toskana   = "https://www.example.com/toskana/"
)

// cand builds a candidate that passed every guard check and was not judged.
func cand(id, page, target string, pos int) Candidate {
	p := &ledger.Proposal{
		ID: id, Priority: 1,
		Source: ledger.Source{Ref: content.Ref{Collection: "posts", ID: page, Locale: "de"}},
		Target: ledger.Target{URL: target},
		Span:   content.Span{Start: 10, End: 20},
		Checks: []guard.Check{{Rule: guard.InsideLink, Pass: true}},
	}
	return Candidate{P: p, Pos: pos}
}

func judged(c Candidate, band judge.Band, p float64) Candidate {
	c.P.Verdict = &judge.Verdict{Band: band, P: p}
	return c
}

func ids(ps []*ledger.Proposal) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.ID)
	}
	return out
}

func reasons(ds []Dropped) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.P.ID+":"+string(d.Reason))
	}
	slices.Sort(out)
	return out
}

func TestSelectDropsFailedAndRejected(t *testing.T) {
	failed := cand("a", "p1", sardinien, 1)
	failed.P.Checks = []guard.Check{
		{Rule: guard.InsideLink, Pass: true},
		{Rule: guard.AlreadyLinked, Pass: false, Detail: `the page already links to the target with "hier"`},
		{Rule: guard.Protected, Pass: false},
	}
	rejected := judged(cand("b", "p2", sardinien, 1), judge.Reject, 0.08)
	ok := judged(cand("c", "p3", sardinien, 1), judge.Review, 0.6)

	kept, dropped := Select([]Candidate{failed, rejected, ok}, DefaultBudgets())
	if !slices.Equal(ids(kept), []string{"c"}) || kept[0].Rank != 1 {
		t.Fatalf("kept %v", ids(kept))
	}
	if got := reasons(dropped); !slices.Equal(got, []string{"a:already_linked", "b:judge_rejected"}) {
		t.Fatalf("dropped %v", got)
	}
	for _, d := range dropped {
		if d.Detail == "" || d.P.Rank != 0 {
			t.Errorf("%s: detail %q rank %d", d.P.ID, d.Detail, d.P.Rank)
		}
	}
}

func TestSelectBudgets(t *testing.T) {
	tests := []struct {
		name    string
		cands   []Candidate
		budgets Budgets
		kept    []string
		dropped []string
	}{
		{
			name: "first occurrence per page and target, even when a later one ranks higher",
			cands: []Candidate{
				judged(cand("late", "p1", sardinien, 5), judge.Accept, 0.99),
				judged(cand("early", "p1", sardinien, 2), judge.Review, 0.6),
				judged(cand("other-page", "p2", sardinien, 9), judge.Review, 0.6),
			},
			budgets: DefaultBudgets(),
			kept:    []string{"early", "other-page"},
			dropped: []string{"late:later_occurrence"},
		},
		{
			name: "one link per paragraph; the next occurrence takes the place",
			cands: []Candidate{
				judged(cand("kreta-p3", "p1", kreta, 3), judge.Accept, 0.9),
				judged(cand("sard-p3", "p1", sardinien, 3), judge.Review, 0.7),
				judged(cand("sard-p6", "p1", sardinien, 6), judge.Review, 0.7),
			},
			budgets: DefaultBudgets(),
			kept:    []string{"kreta-p3", "sard-p6"},
			dropped: []string{"sard-p3:budget_paragraph"},
		},
		{
			name: "three new links per page",
			cands: []Candidate{
				cand("a", "p1", sardinien, 1), cand("b", "p1", kreta, 2),
				cand("c", "p1", rom, 3), cand("d", "p1", toskana, 4),
			},
			budgets: Budgets{PerPage: 3, PerParagraph: 1, PerTarget: 10},
			kept:    []string{"a", "b", "c"},
			dropped: []string{"d:budget_page"},
		},
		{
			name: "per target per cycle, and every later occurrence fails the same way",
			cands: []Candidate{
				cand("a", "p1", sardinien, 1), cand("b", "p2", sardinien, 1),
				cand("c", "p3", sardinien, 1), cand("c2", "p3", sardinien, 4),
			},
			budgets: Budgets{PerTarget: 2},
			kept:    []string{"a", "b"},
			dropped: []string{"c2:budget_target", "c:budget_target"},
		},
		{
			name: "zero means no limit",
			cands: []Candidate{
				cand("a", "p1", sardinien, 1), cand("b", "p1", kreta, 1),
				cand("c", "p1", rom, 1), cand("d", "p1", toskana, 1),
			},
			budgets: Budgets{},
			kept:    []string{"a", "b", "c", "d"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kept, dropped := Select(tt.cands, tt.budgets)
			if got := ids(kept); !slices.Equal(got, tt.kept) {
				t.Errorf("kept %v, want %v", got, tt.kept)
			}
			want := slices.Clone(tt.dropped)
			slices.Sort(want)
			if got := reasons(dropped); !slices.Equal(got, want) {
				t.Errorf("dropped %v, want %v", got, want)
			}
		})
	}
}

// words builds a page with linkable text of n words and the given number of
// existing links; a heading adds words that do not count.
func words(n, links int) *content.Page {
	p := &content.Page{Paragraphs: []content.Paragraph{
		{Kind: content.KindHeading, Text: strings.Repeat("Titel ", 50)},
		{Kind: content.KindParagraph, Text: strings.Repeat("Sardinien ", n)},
	}}
	for range links {
		p.Links = append(p.Links, content.Link{Target: rom})
	}
	return p
}

func TestSelectDensity(t *testing.T) {
	b := Budgets{Per100Words: 1.0}
	tests := []struct {
		name        string
		page        *content.Page
		kept        int
		firstReason guard.Reason
	}{
		{"250 words, one existing link: one more fits", words(250, 1), 1, guard.Density},
		{"150 words, one existing link: none fits", words(150, 1), 0, guard.Density},
		{"300 words, no links: three fit", words(300, 0), 3, ""},
		{"page unknown: density not checked", nil, 3, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var cs []Candidate
			for i, target := range []string{sardinien, kreta, rom} {
				c := cand(fmt.Sprint("c", i), "p1", target, i)
				c.Page = tt.page
				cs = append(cs, c)
			}
			kept, dropped := Select(cs, b)
			if len(kept) != tt.kept {
				t.Fatalf("kept %v, dropped %v", ids(kept), reasons(dropped))
			}
			for _, d := range dropped {
				if d.Reason != tt.firstReason {
					t.Errorf("%s dropped as %s", d.P.ID, d.Reason)
				}
			}
		})
	}
}

func TestRanking(t *testing.T) {
	one, two := 1, 2
	imp := func(v float64) *signals.Evidence { return &signals.Evidence{Source: "gsc.csv", Impressions: &v} }

	// Every candidate is on its own page with its own target, so no budget
	// interferes: the kept order is the ranking. Each one differs from the
	// one before it in exactly one key, from the most to the least
	// important.
	var cs []Candidate
	add := func(id string, change func(c *Candidate)) {
		c := cand(id, "page-"+id, "https://www.example.com/"+id+"/", 5)
		c.P.Verdict = &judge.Verdict{Band: judge.Review, P: 0.5}
		c.P.Priority = 2
		c.P.Match.Derived = true
		c.TargetPriority = &two
		c.P.Evidence = imp(10)
		change(&c)
		cs = append(cs, c)
	}
	add("01-accept", func(c *Candidate) { c.P.Verdict.Band = judge.Accept })
	add("02-priority1", func(c *Candidate) { c.P.Priority = 1 })
	add("03-exact", func(c *Candidate) { c.P.Match.Derived = false })
	add("04-p.9", func(c *Candidate) { c.P.Verdict.P = 0.9 })
	add("05-p.7", func(c *Candidate) { c.P.Verdict.P = 0.7 })
	add("06-target-prio1", func(c *Candidate) { c.TargetPriority = &one })
	add("07-target-prio2", func(c *Candidate) {})
	add("08-hub", func(c *Candidate) { c.SourceRole = "hub"; c.TargetPriority = nil })
	add("09-spoke-pos1", func(c *Candidate) { c.TargetPriority = nil; c.Pos = 1 })
	add("10-imp100", func(c *Candidate) { c.TargetPriority = nil; c.P.Evidence = imp(100) })
	add("11-imp10", func(c *Candidate) { c.TargetPriority = nil })
	add("12-imp-missing-a", func(c *Candidate) { c.TargetPriority = nil; c.P.Evidence = &signals.Evidence{} })
	add("13-imp-missing-b", func(c *Candidate) { c.TargetPriority = nil; c.P.Evidence = nil })
	add("14-unjudged", func(c *Candidate) { c.P.Verdict = nil; c.P.Priority = 1 })

	want := make([]string, len(cs))
	for i, c := range cs {
		want[i] = c.P.ID
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 5 {
		rng.Shuffle(len(cs), func(i, j int) { cs[i], cs[j] = cs[j], cs[i] })
		kept, dropped := Select(cs, DefaultBudgets())
		if len(dropped) != 0 {
			t.Fatalf("dropped %v", reasons(dropped))
		}
		if got := ids(kept); !slices.Equal(got, want) {
			t.Fatalf("order\n got %v\nwant %v", got, want)
		}
		for i, p := range kept {
			if p.Rank != i+1 {
				t.Fatalf("%s has rank %d, want %d", p.ID, p.Rank, i+1)
			}
		}
	}
}

func TestDefaultBudgets(t *testing.T) {
	if b := DefaultBudgets(); b != (Budgets{PerPage: 3, PerParagraph: 1, PerTarget: 10, Per100Words: 1}) {
		t.Fatalf("DefaultBudgets = %+v", b)
	}
}

func TestSelectIgnoresEmptyCandidates(t *testing.T) {
	kept, dropped := Select([]Candidate{{}, cand("a", "p1", rom, 0)}, DefaultBudgets())
	if len(kept) != 1 || len(dropped) != 0 {
		t.Fatalf("kept %v dropped %v", ids(kept), reasons(dropped))
	}
}
