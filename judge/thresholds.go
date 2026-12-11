package judge

import (
	"fmt"
	"math"
)

// Thresholds turn model answers into bands. They are set per project by
// calibration (package eval) and stored with the model ids they were
// measured with: a threshold means nothing for another model.
type Thresholds struct {
	// Hi: a reranker score at least this high accepts (t_hi).
	Hi float64 `json:"hi"`
	// Lo: a reranker score or decider probability at most this low
	// rejects (t_lo).
	Lo float64 `json:"lo"`
	// Dec: a decider probability at least this high accepts (t_dec).
	Dec float64 `json:"dec"`
	// DerivedMargin raises Hi and Dec for derived candidates, which match a
	// keyword only through the word-order rule and so are more often wrong.
	DerivedMargin float64 `json:"derived_margin"`
}

// DefaultThresholds are the starting point before a project is calibrated.
// They are deliberately cautious: most candidates go to review until
// measurements say the models can be trusted further.
func DefaultThresholds() Thresholds {
	return Thresholds{Hi: 0.85, Lo: 0.15, Dec: 0.75, DerivedMargin: 0.05}
}

// IsZero reports whether no threshold is set.
func (t Thresholds) IsZero() bool { return t == Thresholds{} }

// Validate checks that the thresholds describe three bands:
// 0 ≤ Lo < Hi ≤ 1, Lo < Dec ≤ 1 and 0 ≤ DerivedMargin < 1.
func (t Thresholds) Validate() error {
	for _, v := range []float64{t.Hi, t.Lo, t.Dec, t.DerivedMargin} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("judge: thresholds must be numbers, got %+v", t)
		}
	}
	switch {
	case t.Lo < 0 || t.Hi > 1 || t.Lo >= t.Hi:
		return fmt.Errorf("judge: thresholds need 0 ≤ lo < hi ≤ 1, got lo %v, hi %v", t.Lo, t.Hi)
	case t.Dec > 1 || t.Lo >= t.Dec:
		return fmt.Errorf("judge: thresholds need lo < dec ≤ 1, got lo %v, dec %v", t.Lo, t.Dec)
	case t.DerivedMargin < 0 || t.DerivedMargin >= 1:
		return fmt.Errorf("judge: derived margin must lie in [0, 1), got %v", t.DerivedMargin)
	}
	return nil
}

// bars returns the accept bars for a candidate: Hi and Dec, raised by the
// margin when the candidate is derived. A raised bar above 1 cannot be
// cleared, which is the intent: such a candidate is never accepted on that
// stage alone.
func (t Thresholds) bars(derived bool) (hi, dec float64) {
	if derived {
		return t.Hi + t.DerivedMargin, t.Dec + t.DerivedMargin
	}
	return t.Hi, t.Dec
}

// NeedsDecider reports whether the cascade asks the decider about a
// candidate with this reranker score: when there is no score, when the
// reranker declined, and when the score lies strictly between the bars.
func (t Thresholds) NeedsDecider(derived bool, rerank *Score) bool {
	if rerank == nil || rerank.Declined {
		return true
	}
	hi, _ := t.bars(derived)
	return rerank.Value < hi && rerank.Value > t.Lo
}

// Verdict applies the cascade to the answers in raw. Answers the cascade
// would not have asked for are ignored: a decisive reranker score settles
// the band even when raw also holds decider answers, as it does in eval.
//
// The decider's probability is the lowest of its answers, because a link
// must pass every question. If any question was declined, the candidate goes
// to review whatever the other answers say.
func (t Thresholds) Verdict(derived bool, raw Raw) Verdict {
	hi, dec := t.bars(derived)
	var v Verdict
	s, haveS := 0.0, false
	if r := raw.Rerank; r != nil {
		v.Scores = append(v.Scores, *r)
		if !r.Declined {
			s, haveS = r.Value, true
			switch {
			case s >= hi:
				v.Band, v.P = Accept, s
				return v
			case s <= t.Lo:
				v.Band, v.P = Reject, s
				return v
			}
		}
	}
	if len(raw.Decide) == 0 {
		v.Band, v.P = Review, s
		if raw.Rerank == nil {
			v.Band = Unjudged
		}
		return v
	}

	v.Scores = append(v.Scores, raw.Decide...)
	p, declined := math.Inf(1), false
	for _, d := range raw.Decide {
		if d.Declined {
			declined = true
			continue
		}
		p = math.Min(p, d.Value)
	}
	switch {
	case math.IsInf(p, 1): // every question declined
		v.Band, v.P = Review, s
	case declined:
		v.Band, v.P = Review, p
	case p >= dec:
		v.Band, v.P = Accept, p
	case p <= t.Lo:
		v.Band, v.P = Reject, p
	default:
		v.Band, v.P = Review, p
	}
	if math.IsInf(p, 1) && !haveS {
		v.P = 0
	}
	return v
}
