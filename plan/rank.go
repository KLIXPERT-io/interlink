package plan

import (
	"cmp"

	"github.com/KLIXPERT-io/interlink/judge"
)

// compare orders two candidates by the ranking keys in the package doc
// (ILA §4 F); a negative result means a ranks first.
func compare(a, b *Candidate) int {
	return cmp.Or(
		cmp.Compare(bandRank(a.P.Band()), bandRank(b.P.Band())),
		cmp.Compare(a.P.Priority, b.P.Priority),
		cmp.Compare(boolRank(a.P.Match.Derived), boolRank(b.P.Match.Derived)),
		descMissingLast(probability(a), probability(b)),
		ascMissingLast(a.TargetPriority, b.TargetPriority),
		cmp.Compare(boolRank(a.SourceRole != "hub"), boolRank(b.SourceRole != "hub")),
		cmp.Compare(a.Pos, b.Pos),
		descMissingLast(impressions(a), impressions(b)),
		cmp.Compare(a.P.ID, b.P.ID),
	)
}

func bandRank(b judge.Band) int {
	switch b {
	case judge.Accept:
		return 0
	case judge.Review:
		return 1
	case judge.Unjudged:
		return 2
	}
	return 3
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func probability(c *Candidate) *float64 {
	if c.P.Verdict == nil {
		return nil
	}
	return &c.P.Verdict.P
}

func impressions(c *Candidate) *float64 {
	if c.P.Evidence == nil {
		return nil
	}
	return c.P.Evidence.Impressions
}

// A missing number sorts after every present one, in both directions: it is
// never treated as 0 (KM §4), so "no data" never outranks "few".

func ascMissingLast[T cmp.Ordered](a, b *T) int {
	if a == nil || b == nil {
		return missing(a == nil, b == nil)
	}
	return cmp.Compare(*a, *b)
}

func descMissingLast[T cmp.Ordered](a, b *T) int {
	if a == nil || b == nil {
		return missing(a == nil, b == nil)
	}
	return cmp.Compare(*b, *a)
}

func missing(a, b bool) int { return cmp.Compare(boolRank(a), boolRank(b)) }
