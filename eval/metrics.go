package eval

import (
	"github.com/KLIXPERT-io/interlink/judge"
)

// Metrics describe how the judge did on a test set under one set of
// thresholds. Ratios whose denominator is zero are nil, not 0: "nothing was
// accepted" is not "precision 0".
//
// Unjudged candidates (no model ran) count as reviewed: a person sees them.
type Metrics struct {
	// N is the number of items; Positives of them are labelled ok.
	N         int `json:"n"`
	Positives int `json:"positives"`

	Accepted int `json:"accepted"`
	Reviewed int `json:"reviewed"`
	Rejected int `json:"rejected"`
	// AcceptedPositives and RejectedPositives count the items labelled ok
	// in the accept and the reject band.
	AcceptedPositives int `json:"accepted_positives"`
	RejectedPositives int `json:"rejected_positives"`
	// Decided is how many items the cascade sends to the decider.
	Decided int `json:"decided"`

	// Precision is the share of accepted items labelled ok: the number
	// that decides whether basics may publish on its own (plan §7.5 asks
	// for at least 0.97). Nil when nothing was accepted.
	Precision *float64 `json:"precision,omitempty"`
	// Recall is the share of positives not rejected: accepted, or reviewed
	// so a person can still set them. Nil without positives.
	Recall *float64 `json:"recall,omitempty"`
	// AutoRecall is the share of positives accepted without a person.
	AutoRecall *float64 `json:"auto_recall,omitempty"`
	// PositiveRejection is the share of positives rejected: good links
	// lost for good.
	PositiveRejection *float64 `json:"positive_rejection,omitempty"`
	// AcceptShare and ReviewShare are the shares of all items in the
	// accept and the review band; ReviewShare is the editors' workload.
	AcceptShare float64 `json:"accept_share"`
	ReviewShare float64 `json:"review_share"`

	// SecondsPer1000 is the model time 1,000 candidates take through the
	// cascade: the reranker's average call for each, the decider's for the
	// share the cascade sends on. Nil when the run was not timed, or a
	// stage made no call to time (everything came from the cache).
	SecondsPer1000 *float64 `json:"seconds_per_1000,omitempty"`
	// CostPer1000 is the same estimate in US dollars, when at least one
	// stage's backend is Metered; a backend that is not counts as free.
	CostPer1000 *float64 `json:"cost_per_1000,omitempty"`
	// Spend is what the run measured; nil for metrics computed without one.
	Spend *Spend `json:"spend,omitempty"`
}

// Measure computes the metrics of results under thresholds t, from the raw
// answers, not from the verdicts stored in the results. spend may be nil;
// the time and cost estimates are then left out.
func Measure(results []Result, t judge.Thresholds, spend *Spend) Metrics {
	m := Metrics{N: len(results), Spend: spend}
	rerankOn, decideOn := stages(results)
	for _, r := range results {
		pos := r.Item.Positive()
		if pos {
			m.Positives++
		}
		if decideOn && t.NeedsDecider(r.Item.Derived, r.Raw.Rerank) {
			m.Decided++
		}
		switch t.Verdict(r.Item.Derived, r.Raw).Band {
		case judge.Accept:
			m.Accepted++
			if pos {
				m.AcceptedPositives++
			}
		case judge.Reject:
			m.Rejected++
			if pos {
				m.RejectedPositives++
			}
		default:
			m.Reviewed++
		}
	}
	if m.Accepted > 0 {
		m.Precision = ratio(m.AcceptedPositives, m.Accepted)
	}
	if m.Positives > 0 {
		m.Recall = ratio(m.Positives-m.RejectedPositives, m.Positives)
		m.AutoRecall = ratio(m.AcceptedPositives, m.Positives)
		m.PositiveRejection = ratio(m.RejectedPositives, m.Positives)
	}
	if m.N > 0 {
		m.AcceptShare = float64(m.Accepted) / float64(m.N)
		m.ReviewShare = float64(m.Reviewed) / float64(m.N)
	}
	if spend != nil && m.N > 0 {
		decided := float64(m.Decided) / float64(m.N)
		m.SecondsPer1000 = per1000(rerankOn, decideOn, decided, spend.Rerank, spend.Decide, spend.Timed,
			func(s StageSpend) (float64, bool) { return s.Seconds, true })
		metered := rerankOn && spend.Rerank.Metered || decideOn && spend.Decide.Metered
		m.CostPer1000 = per1000(rerankOn, decideOn, decided, spend.Rerank, spend.Decide, metered,
			func(s StageSpend) (float64, bool) { return s.CostUSD, s.Metered })
	}
	return m
}

// per1000 estimates the amount 1,000 candidates take through the cascade:
// every candidate is reranked, the decided share is asked. A stage whose
// amount is unknown (no call made) leaves the estimate unknown; a stage
// whose backend does not report the amount counts as 0.
func per1000(rerankOn, decideOn bool, decided float64, r, d StageSpend, ok bool, amount func(StageSpend) (float64, bool)) *float64 {
	if !ok || !rerankOn && !decideOn {
		return nil
	}
	total := 0.0
	for _, st := range []struct {
		on    bool
		s     StageSpend
		share float64
	}{{rerankOn, r, 1}, {decideOn, d, decided}} {
		if !st.on {
			continue
		}
		v, reported := amount(st.s)
		if !reported {
			continue
		}
		if st.s.Calls == 0 {
			return nil
		}
		total += st.share * v / float64(st.s.Calls)
	}
	total *= 1000
	return &total
}

// stages reports which stages answered at all in the results.
func stages(results []Result) (rerank, decide bool) {
	for _, r := range results {
		rerank = rerank || r.Raw.Rerank != nil
		decide = decide || len(r.Raw.Decide) > 0
	}
	return rerank, decide
}

func ratio(a, b int) *float64 {
	v := float64(a) / float64(b)
	return &v
}
