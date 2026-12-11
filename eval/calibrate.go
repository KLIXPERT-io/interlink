package eval

import (
	"math"
	"slices"

	"github.com/KLIXPERT-io/interlink/judge"
)

// DefaultMinPrecision is the precision the accept band must reach before
// basics may publish on its own (plan §7.5).
const DefaultMinPrecision = 0.97

// MaxPositiveRejection is the largest share of good links calibration lets
// the reject band swallow. Rejected links are never seen by a person, so
// this bounds what automation silently loses.
const MaxPositiveRejection = 0.02

// Calibrate searches the thresholds that accept the most items while the
// accept band's precision stays at least minPrecision (DefaultMinPrecision
// when 0 or less) and at most MaxPositiveRejection of the positives are
// rejected. Hi runs over 0.30–1.00, Lo over 0.00–0.50 and Dec over
// 0.50–1.00, in steps of 0.01; Hi stays at its default when no reranker
// answered, Dec when no decider did. DerivedMargin keeps its default. Among
// equally good thresholds it prefers fewer reviews, then higher precision,
// then the more cautious setting (higher Hi and Dec, lower Lo).
//
// The bands are recomputed from the answers stored in the results, so no
// model is called. The metrics are those of the chosen thresholds, without
// time and cost: Measure with the run's Spend adds them. The bool is false
// when no thresholds meet the bars; the defaults and their metrics come
// back then.
func Calibrate(results []Result, minPrecision float64) (judge.Thresholds, Metrics, bool) {
	if minPrecision <= 0 {
		minPrecision = DefaultMinPrecision
	}
	def := judge.DefaultThresholds()
	margin := def.DerivedMargin
	rerankOn, decideOn := stages(results)
	items, positives := prepare(results)

	his, decs := []float64{def.Hi}, []float64{def.Dec}
	if rerankOn {
		his = grid(30, 100)
	}
	if decideOn {
		decs = grid(50, 100)
	}
	los := grid(0, 50)
	slices.Reverse(decs) // the sweep lowers Dec step by step

	best, found := search(items, his, los, decs, margin, func(c choice) bool {
		return c.acc > 0 &&
			float64(c.accPos) >= minPrecision*float64(c.acc)-1e-9 &&
			float64(c.rejPos) <= MaxPositiveRejection*float64(positives)+1e-9
	})
	if !found {
		return def, Measure(results, def, nil), false
	}
	t := judge.Thresholds{Hi: best.hi, Lo: best.lo, Dec: best.dec, DerivedMargin: margin}
	return t, Measure(results, t, nil), true
}

// search returns the best choice on the grid that keep accepts. decs must
// run from high to low.
//
// It mirrors judge.Thresholds.Verdict without building verdicts, which a
// grid of some hundred thousand points would otherwise do for every item;
// a test keeps the two in step. For each Hi and Lo, one pass settles what
// the reranker settles and what no model can; the rest waits for the
// decider. Sorted by probability, those items enter the accept band one by
// one as Dec comes down, so each Dec costs only the items it adds.
func search(items []prepared, his, los, decs []float64, margin float64, keep func(choice) bool) (choice, bool) {
	byP := make([]int, 0, len(items))
	for i, it := range items {
		if it.hasDecide && !it.declined {
			byP = append(byP, i)
		}
	}
	slices.SortStableFunc(byP, func(a, b int) int { return -cmpFloat(items[a].p, items[b].p) })

	var best choice
	found := false
	mid := make([]bool, len(items))
	var plain, derived []prepared
	for _, hi := range his {
		for _, lo := range los {
			if lo >= hi {
				continue
			}
			base := choice{hi: hi, lo: lo}
			for i, it := range items {
				mid[i] = false
				h := hi
				if it.derived {
					h += margin
				}
				switch {
				case it.hasS && it.s >= h:
					base.add(judge.Accept, it.positive)
				case it.hasS && it.s <= lo:
					base.add(judge.Reject, it.positive)
				case !it.hasDecide || it.declined:
					base.add(judge.Review, it.positive)
				case it.p <= lo:
					base.add(judge.Reject, it.positive) // lo < Dec, so never accepted
				default:
					mid[i] = true
				}
			}
			plain, derived = plain[:0], derived[:0]
			for _, i := range byP {
				if !mid[i] {
					continue
				}
				if items[i].derived {
					derived = append(derived, items[i])
				} else {
					plain = append(plain, items[i])
				}
			}
			np, nd, acc, accPos := 0, 0, 0, 0
			for _, dec := range decs {
				if lo >= dec {
					continue
				}
				for ; np < len(plain) && plain[np].p >= dec; np++ {
					acc++
					if plain[np].positive {
						accPos++
					}
				}
				for ; nd < len(derived) && derived[nd].p >= dec+margin; nd++ {
					acc++
					if derived[nd].positive {
						accPos++
					}
				}
				c := base
				c.dec = dec
				c.acc += acc
				c.accPos += accPos
				c.rev += len(plain) + len(derived) - np - nd
				if keep(c) && (!found || c.better(best)) {
					best, found = c, true
				}
			}
		}
	}
	return best, found
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// grid returns from/100 … to/100. Each value is computed, not accumulated,
// so 0.85 is the float 0.85.
func grid(from, to int) []float64 {
	out := make([]float64, 0, to-from+1)
	for i := from; i <= to; i++ {
		out = append(out, float64(i)/100)
	}
	return out
}

// prepared is one result reduced to what a band depends on.
type prepared struct {
	positive, derived bool
	hasS              bool // the reranker gave a usable score
	s                 float64
	hasDecide         bool // the decider ran
	declined          bool // at least one question was declined
	p                 float64
}

func prepare(results []Result) ([]prepared, int) {
	out := make([]prepared, len(results))
	positives := 0
	for i, r := range results {
		it := prepared{positive: r.Item.Positive(), derived: r.Item.Derived}
		if it.positive {
			positives++
		}
		if rr := r.Raw.Rerank; rr != nil && !rr.Declined {
			it.hasS, it.s = true, rr.Value
		}
		if len(r.Raw.Decide) > 0 {
			it.hasDecide, it.p = true, math.Inf(1)
			for _, d := range r.Raw.Decide {
				if d.Declined {
					it.declined = true
				} else {
					it.p = math.Min(it.p, d.Value)
				}
			}
		}
		out[i] = it
	}
	return out, positives
}

// choice is one point of the grid and its counts.
type choice struct {
	hi, lo, dec              float64
	acc, accPos, rev, rejPos int
}

func (c *choice) add(b judge.Band, positive bool) {
	switch b {
	case judge.Accept:
		c.acc++
		if positive {
			c.accPos++
		}
	case judge.Reject:
		if positive {
			c.rejPos++
		}
	default:
		c.rev++
	}
}

func (c choice) better(o choice) bool {
	if c.acc != o.acc {
		return c.acc > o.acc
	}
	if c.rev != o.rev {
		return c.rev < o.rev
	}
	// precision c.accPos/c.acc against o.accPos/o.acc, without division
	if l, r := c.accPos*o.acc, o.accPos*c.acc; l != r {
		return l > r
	}
	if c.hi != o.hi {
		return c.hi > o.hi
	}
	if c.dec != o.dec {
		return c.dec > o.dec
	}
	return c.lo < o.lo
}
