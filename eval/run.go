package eval

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/KLIXPERT-io/interlink/judge"
	"github.com/KLIXPERT-io/interlink/model"
)

// Result is one item with every model answer and the verdict under the
// judge's thresholds.
type Result struct {
	Item Item `json:"item"`
	// Raw holds the answers of every model the judge has, including those
	// the cascade would not have asked for: calibration needs them.
	Raw     judge.Raw     `json:"raw"`
	Verdict judge.Verdict `json:"verdict"`
}

// Spend is what the model calls of a run took. Answers served from the
// judge's cache cost nothing and are not counted, so a run against a warm
// cache measures little; measure with an empty cache.
type Spend struct {
	Rerank StageSpend `json:"rerank"`
	Decide StageSpend `json:"decide"`
	// Timed is false when Run had no clock; then no durations were taken.
	Timed bool `json:"timed"`
	// Seconds is the run's wall time.
	Seconds float64 `json:"seconds,omitempty"`
}

// StageSpend is what one stage's model calls took.
type StageSpend struct {
	// Calls is the number of model calls, one per candidate not answered
	// from the cache.
	Calls int `json:"calls"`
	// Seconds is the calls' summed latency: what one worker would spend.
	// With Judge.Concurrency workers against a server that runs requests in
	// parallel, the wall time is lower.
	Seconds float64 `json:"seconds"`
	// Metered is true when the stage's backend reports usage
	// (model.Metered); CostUSD is then what it billed for these calls.
	Metered bool    `json:"metered"`
	CostUSD float64 `json:"cost_usd"`
}

// Run judges every item with every model of j and returns the results with
// their metrics under j's thresholds. now is the clock that times the model
// calls; nil leaves time out of the metrics. Items must have a profile.
//
// The cost of a stage is the change in its backend's Usage over the run, so
// two runs must not share a backend object at the same time, and a reranker
// and decider that are one object are counted twice.
func Run(ctx context.Context, j *judge.Judge, items []Item, now func() time.Time) ([]Result, Metrics, error) {
	if j == nil {
		return nil, Metrics{}, errors.New("eval: no judge")
	}
	t := j.Thresholds()
	if err := t.Validate(); err != nil {
		return nil, Metrics{}, err
	}
	cands := make([]judge.Candidate, len(items))
	for i, it := range items {
		if strings.TrimSpace(it.Profile) == "" {
			return nil, Metrics{}, fmt.Errorf("eval: row %d has no target profile; fill it from the index (judge.Profile) before Run", it.Row)
		}
		cands[i] = it.Candidate()
	}

	spend := Spend{Timed: now != nil}
	timed := *j
	var rc, dc *stopwatch
	if j.Reranker != nil {
		rc = &stopwatch{now: now}
		timed.Reranker = timedReranker{Reranker: j.Reranker, sw: rc}
		spend.Rerank.Metered = metered(j.Reranker)
	}
	if j.Decider != nil {
		dc = &stopwatch{now: now}
		timed.Decider = timedDecider{Decider: j.Decider, sw: dc}
		spend.Decide.Metered = metered(j.Decider)
	}
	rBefore, dBefore := costOf(j.Reranker), costOf(j.Decider)
	var start time.Time
	if now != nil {
		start = now()
	}

	raws, err := timed.Score(ctx, cands)
	if err != nil {
		return nil, Metrics{}, err
	}

	if now != nil {
		spend.Seconds = now().Sub(start).Seconds()
	}
	if rc != nil {
		spend.Rerank.Calls, spend.Rerank.Seconds = rc.read()
		spend.Rerank.CostUSD = costOf(j.Reranker) - rBefore
	}
	if dc != nil {
		spend.Decide.Calls, spend.Decide.Seconds = dc.read()
		spend.Decide.CostUSD = costOf(j.Decider) - dBefore
	}

	results := make([]Result, len(items))
	for i, it := range items {
		results[i] = Result{Item: it, Raw: raws[i], Verdict: t.Verdict(it.Derived, raws[i])}
	}
	return results, Measure(results, t, &spend), nil
}

func metered(m any) bool {
	_, ok := m.(model.Metered)
	return ok
}

func costOf(m any) float64 {
	if mm, ok := m.(model.Metered); ok {
		return mm.Usage().CostUSD
	}
	return 0
}

// stopwatch counts a stage's model calls and adds up their latency.
type stopwatch struct {
	now   func() time.Time
	mu    sync.Mutex
	calls int
	took  time.Duration
}

func (s *stopwatch) time(call func()) {
	var start time.Time
	if s.now != nil {
		start = s.now()
	}
	call()
	var took time.Duration
	if s.now != nil {
		took = s.now().Sub(start)
	}
	s.mu.Lock()
	s.calls++
	s.took += took
	s.mu.Unlock()
}

func (s *stopwatch) read() (int, float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, s.took.Seconds()
}

// timedReranker and timedDecider keep the wrapped model's ID, so the judge's
// cache keys do not change under measurement.
type timedReranker struct {
	model.Reranker
	sw *stopwatch
}

func (r timedReranker) Rerank(ctx context.Context, query string, docs []string) (out []float64, err error) {
	r.sw.time(func() { out, err = r.Reranker.Rerank(ctx, query, docs) })
	return out, err
}

type timedDecider struct {
	model.Decider
	sw *stopwatch
}

func (d timedDecider) Decide(ctx context.Context, input string, qs []model.Question) (out []float64, err error) {
	d.sw.time(func() { out, err = d.Decider.Decide(ctx, input, qs) })
	return out, err
}
