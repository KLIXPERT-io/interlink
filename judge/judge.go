package judge

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/KLIXPERT-io/interlink/model"
)

// Candidate is one phrase the matcher found and the guard passed, ready to
// be judged against its target.
type Candidate struct {
	// ID names the candidate in errors; the proposal id, or any key the
	// caller can trace back.
	ID     string `json:"id"`
	Anchor string `json:"anchor"`
	// Context is the paragraph with its neighbours and the anchor marked «»,
	// as Context builds it.
	Context string `json:"context"`
	// Profile describes the target page, as Profile builds it.
	Profile string `json:"profile"`
	// Derived is true when the phrase matched only through the word-order
	// rule; it must clear higher bars (Thresholds.DerivedMargin).
	Derived bool `json:"derived,omitempty"`
}

// DefaultConcurrency is how many candidates are judged at once when
// Judge.Concurrency is not set: enough to keep a local model server busy,
// few enough not to queue up behind its slots.
const DefaultConcurrency = 4

// Judge runs the cascade. Every field may be left zero: a Judge without
// models marks every candidate unjudged, zero thresholds are
// DefaultThresholds, no questions are DefaultQuestions, no cache asks the
// models every time. A Judge is safe for concurrent use if its models and
// cache are.
type Judge struct {
	Reranker model.Reranker
	Decider  model.Decider
	T        Thresholds
	Cache    Cache
	// Questions are asked of the decider; "{anchor}" in their text stands
	// for the candidate's anchor.
	Questions []model.Question
	// Concurrency bounds how many candidates are judged at once.
	Concurrency int
}

// Thresholds returns the thresholds the judge applies: T, or
// DefaultThresholds when T is zero.
func (j *Judge) Thresholds() Thresholds {
	if j.T.IsZero() {
		return DefaultThresholds()
	}
	return j.T
}

func (j *Judge) questions() []model.Question {
	if len(j.Questions) == 0 {
		return DefaultQuestions
	}
	return j.Questions
}

// Judge returns one verdict per candidate, in input order.
//
// The first backend error stops the run: the candidates still in flight are
// cancelled, and the error comes back wrapped with the failing candidate's
// ID, with no verdicts. Nothing is lost by stopping: every answer received
// before the error is in the cache, so a rerun once the server is back asks
// only for the rest. A model that declines to answer is not an error; its
// candidate goes to review.
func (j *Judge) Judge(ctx context.Context, cands []Candidate) ([]Verdict, error) {
	t := j.Thresholds()
	if err := t.Validate(); err != nil {
		return nil, err
	}
	out := make([]Verdict, len(cands))
	if j.Reranker == nil && j.Decider == nil {
		for i := range out {
			out[i] = Verdict{Band: Unjudged}
		}
		return out, nil
	}
	if err := check(cands); err != nil {
		return nil, err
	}
	err := j.each(ctx, cands, func(ctx context.Context, c Candidate) (Raw, error) {
		var raw Raw
		if j.Reranker != nil {
			s, err := j.rerank(ctx, c)
			if err != nil {
				return raw, err
			}
			raw.Rerank = &s
		}
		if j.Decider != nil && t.NeedsDecider(c.Derived, raw.Rerank) {
			d, err := j.decide(ctx, c)
			if err != nil {
				return raw, err
			}
			raw.Decide = d
		}
		return raw, nil
	}, func(i int, raw Raw) { out[i] = t.Verdict(cands[i].Derived, raw) })
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Score asks every model the judge has about every candidate, ignoring the
// cascade, and returns the answers without bands. Calibration needs this:
// to try another Hi, it must know what the decider says about candidates the
// current Hi lets the reranker settle alone. Thresholds.Verdict turns the
// answers into verdicts. Errors stop the run as in Judge.
func (j *Judge) Score(ctx context.Context, cands []Candidate) ([]Raw, error) {
	out := make([]Raw, len(cands))
	if j.Reranker == nil && j.Decider == nil {
		return out, nil
	}
	if err := check(cands); err != nil {
		return nil, err
	}
	err := j.each(ctx, cands, func(ctx context.Context, c Candidate) (Raw, error) {
		var raw Raw
		if j.Reranker != nil {
			s, err := j.rerank(ctx, c)
			if err != nil {
				return raw, err
			}
			raw.Rerank = &s
		}
		if j.Decider != nil {
			d, err := j.decide(ctx, c)
			if err != nil {
				return raw, err
			}
			raw.Decide = d
		}
		return raw, nil
	}, func(i int, raw Raw) { out[i] = raw })
	if err != nil {
		return nil, err
	}
	return out, nil
}

// check refuses candidates a model cannot judge. An empty context or
// profile is a bug in the caller, not a reason to send the link to review.
func check(cands []Candidate) error {
	for _, c := range cands {
		if strings.TrimSpace(c.Context) == "" {
			return fmt.Errorf("judge: candidate %s has no context", c.ID)
		}
		if strings.TrimSpace(c.Profile) == "" {
			return fmt.Errorf("judge: candidate %s has no target profile", c.ID)
		}
	}
	return nil
}

// each runs fn for every candidate on at most Concurrency goroutines and
// hands each result to put, which runs on the worker and must only write
// slot i. The first error cancels the rest and is returned with the
// candidate's ID.
func (j *Judge) each(ctx context.Context, cands []Candidate, fn func(context.Context, Candidate) (Raw, error), put func(int, Raw)) error {
	workers := j.Concurrency
	if workers <= 0 {
		workers = DefaultConcurrency
	}
	workers = min(workers, len(cands))

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan int)
	go func() {
		defer close(jobs)
		for i := range cands {
			select {
			case jobs <- i:
			case <-ctx.Done():
				return
			}
		}
	}()

	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
		done  atomic.Int64
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				raw, err := fn(ctx, cands[i])
				if err != nil {
					once.Do(func() {
						first = fmt.Errorf("judge: candidate %s: %w", cands[i].ID, err)
						cancel()
					})
					return
				}
				put(i, raw)
				done.Add(1)
			}
		}()
	}
	wg.Wait()
	if first != nil {
		return first
	}
	if int(done.Load()) < len(cands) {
		// The feeder stops early only when the caller's ctx is done.
		return fmt.Errorf("judge: stopped after %d of %d candidates: %w", done.Load(), len(cands), context.Cause(ctx))
	}
	return nil
}

// rerankInput is the reranker's query and document as one cache input.
func rerankInput(c Candidate) string { return c.Context + "\n\x00\n" + c.Profile }

func (j *Judge) rerank(ctx context.Context, c Candidate) (Score, error) {
	id := j.Reranker.ID()
	sc := Score{Stage: StageRerank, Model: id}
	key := CacheKey(id, StageRerank, "", rerankInput(c))
	if j.Cache != nil {
		if v, ok := j.Cache.Get(key); ok {
			sc.Value, sc.Cached = v, true
			return sc, nil
		}
	}
	vals, err := j.Reranker.Rerank(ctx, c.Context, []string{c.Profile})
	if err != nil {
		return sc, err
	}
	if len(vals) != 1 {
		return sc, fmt.Errorf("reranker %s returned %d scores for 1 document", id, len(vals))
	}
	v := vals[0]
	switch {
	case math.IsNaN(v):
		sc.Declined = true
		return sc, nil
	case v < 0 || v > 1:
		return sc, fmt.Errorf("reranker %s returned %v, outside [0, 1]", id, v)
	}
	sc.Value = v
	if j.Cache != nil {
		j.Cache.Put(key, v)
	}
	return sc, nil
}

// decide asks the questions whose answers are not cached, in one call.
// Each answer is cached on its own, so a new question added later does not
// ask the old ones again.
func (j *Judge) decide(ctx context.Context, c Candidate) ([]Score, error) {
	id := j.Decider.ID()
	qs := questionsFor(j.questions(), c.Anchor)
	input := DeciderInput(c)
	out := make([]Score, len(qs))
	var (
		ask  []model.Question
		at   []int
		keys []string
	)
	for i, q := range qs {
		out[i] = Score{Stage: StageDecide, Model: id, Question: q.Name}
		key := CacheKey(id, StageDecide, q.Text, input)
		if j.Cache != nil {
			if v, ok := j.Cache.Get(key); ok {
				out[i].Value, out[i].Cached = v, true
				continue
			}
		}
		ask, at, keys = append(ask, q), append(at, i), append(keys, key)
	}
	if len(ask) == 0 {
		return out, nil
	}
	vals, err := j.Decider.Decide(ctx, input, ask)
	if err != nil {
		return nil, err
	}
	if len(vals) != len(ask) {
		return nil, fmt.Errorf("decider %s returned %d answers for %d questions", id, len(vals), len(ask))
	}
	for k, v := range vals {
		i := at[k]
		switch {
		case math.IsNaN(v):
			out[i].Declined = true
		case v < 0 || v > 1:
			return nil, fmt.Errorf("decider %s answered %v to %q, outside [0, 1]", id, v, qs[i].Name)
		default:
			out[i].Value = v
			if j.Cache != nil {
				j.Cache.Put(keys[k], v)
			}
		}
	}
	return out, nil
}
