package judge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KLIXPERT-io/interlink/model"
)

// fakeReranker scores a candidate by looking up its context.
type fakeReranker struct {
	id     string
	scores map[string]float64
	err    error
	delay  time.Duration

	mu                    sync.Mutex
	calls                 int
	inflight, maxInflight int
}

func (f *fakeReranker) ID() string { return f.id }

func (f *fakeReranker) Rerank(ctx context.Context, query string, docs []string) ([]float64, error) {
	f.mu.Lock()
	f.calls++
	f.inflight++
	f.maxInflight = max(f.maxInflight, f.inflight)
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.inflight--; f.mu.Unlock() }()
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	out := make([]float64, len(docs))
	for i := range docs {
		out[i] = f.scores[query]
	}
	return out, nil
}

func (f *fakeReranker) Calls() int { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }

// fakeDecider answers by the context part of the input and the question
// name.
type fakeDecider struct {
	id      string
	answers map[string]map[string]float64 // context → question name → p
	err     error

	mu    sync.Mutex
	calls int
	asked [][]model.Question
	input []string
}

func (f *fakeDecider) ID() string { return f.id }

func (f *fakeDecider) Decide(_ context.Context, input string, qs []model.Question) ([]float64, error) {
	f.mu.Lock()
	f.calls++
	f.asked = append(f.asked, qs)
	f.input = append(f.input, input)
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	out := make([]float64, len(qs))
	for ctxText, byQ := range f.answers {
		if strings.Contains(input, ctxText) {
			for i, q := range qs {
				out[i] = byQ[q.Name]
			}
		}
	}
	return out, nil
}

func (f *fakeDecider) Calls() int { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }

func cand(id string, derived bool) Candidate {
	return Candidate{ID: id, Anchor: "Sardinien Urlaub", Context: id, Profile: "Title: Sardinien Urlaub", Derived: derived}
}

func both(p float64) map[string]float64 { return map[string]float64{"expect": p, "fit": p} }

func TestDefaultThresholds(t *testing.T) {
	d := DefaultThresholds()
	if d.Hi != 0.85 || d.Lo != 0.15 || d.Dec != 0.75 || d.DerivedMargin != 0.05 {
		t.Errorf("DefaultThresholds = %+v", d)
	}
	if err := d.Validate(); err != nil {
		t.Error(err)
	}
}

func TestThresholdsValidate(t *testing.T) {
	bad := []Thresholds{
		{Hi: 0.5, Lo: 0.5, Dec: 0.8},
		{Hi: 1.1, Lo: 0.1, Dec: 0.8},
		{Hi: 0.8, Lo: -0.1, Dec: 0.8},
		{Hi: 0.8, Lo: 0.3, Dec: 0.2},
		{Hi: 0.8, Lo: 0.1, Dec: 1.2},
		{Hi: 0.8, Lo: 0.1, Dec: 0.8, DerivedMargin: -0.1},
		{Hi: math.NaN(), Lo: 0.1, Dec: 0.8},
	}
	for _, th := range bad {
		if th.Validate() == nil {
			t.Errorf("%+v passed validation", th)
		}
	}
}

func TestJudgeCascade(t *testing.T) {
	nan := math.NaN()
	rr := &fakeReranker{id: "rr@1", scores: map[string]float64{
		"high": 0.9, "low": 0.1, "mid-yes": 0.5, "mid-no": 0.5, "mid-unsure": 0.5, "mid-split": 0.5, "mid-nan": 0.5, "edge-hi": 0.85, "edge-lo": 0.15,
	}}
	dc := &fakeDecider{id: "dc@1", answers: map[string]map[string]float64{
		"high": both(0.99), "low": both(0.99),
		"mid-yes": both(0.8), "mid-no": both(0.1), "mid-unsure": both(0.5),
		"mid-split": {"expect": 0.95, "fit": 0.2}, "mid-nan": {"expect": 0.99, "fit": nan},
		"edge-hi": both(0.5), "edge-lo": both(0.5),
	}}
	type want struct {
		band Band
		p    float64
	}
	tests := []struct {
		name     string
		reranker model.Reranker
		decider  model.Decider
		cases    map[string]want
	}{
		{"no models", nil, nil, map[string]want{"high": {Unjudged, 0}, "low": {Unjudged, 0}}},
		{"reranker only", rr, nil, map[string]want{
			"high": {Accept, 0.9}, "low": {Reject, 0.1}, "mid-yes": {Review, 0.5},
			"edge-hi": {Accept, 0.85}, "edge-lo": {Reject, 0.15},
		}},
		{"decider only", nil, dc, map[string]want{
			"high": {Accept, 0.99}, "mid-yes": {Accept, 0.8}, "mid-no": {Reject, 0.1}, "mid-unsure": {Review, 0.5},
			"mid-split": {Review, 0.2}, "mid-nan": {Review, 0.99},
		}},
		{"both", rr, dc, map[string]want{
			"high": {Accept, 0.9}, "low": {Reject, 0.1},
			"mid-yes": {Accept, 0.8}, "mid-no": {Reject, 0.1}, "mid-unsure": {Review, 0.5},
			"mid-split": {Review, 0.2}, "mid-nan": {Review, 0.99},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			j := &Judge{Concurrency: 3}
			if tc.reranker != nil {
				j.Reranker = tc.reranker
			}
			if tc.decider != nil {
				j.Decider = tc.decider
			}
			var cands []Candidate
			for id := range tc.cases {
				cands = append(cands, cand(id, false))
			}
			vs, err := j.Judge(context.Background(), cands)
			if err != nil {
				t.Fatal(err)
			}
			for i, c := range cands {
				w := tc.cases[c.ID]
				if vs[i].Band != w.band || math.Abs(vs[i].P-w.p) > 1e-12 {
					t.Errorf("%s: %s p=%v, want %s p=%v (scores %+v)", c.ID, vs[i].Band, vs[i].P, w.band, w.p, vs[i].Scores)
				}
				if _, err := json.Marshal(vs[i]); err != nil {
					t.Errorf("%s: verdict does not encode: %v", c.ID, err)
				}
			}
		})
	}
}

func TestTheDeciderRunsOnlyBetweenTheThresholds(t *testing.T) {
	rr := &fakeReranker{id: "rr", scores: map[string]float64{"high": 0.95, "low": 0.05, "mid": 0.5}}
	dc := &fakeDecider{id: "dc", answers: map[string]map[string]float64{"mid": both(0.9)}}
	vs, err := (&Judge{Reranker: rr, Decider: dc}).Judge(context.Background(), []Candidate{cand("high", false), cand("low", false), cand("mid", false)})
	if err != nil {
		t.Fatal(err)
	}
	if dc.Calls() != 1 || !strings.Contains(dc.input[0], "mid") {
		t.Errorf("decider called %d times (%q), want once for the middle candidate", dc.Calls(), dc.input)
	}
	mid := vs[2]
	if len(mid.Scores) != 3 || mid.Scores[0].Stage != StageRerank || mid.Scores[0].Model != "rr" ||
		mid.Scores[1].Stage != StageDecide || mid.Scores[1].Question != "expect" || mid.Scores[2].Question != "fit" || mid.Scores[1].Model != "dc" {
		t.Errorf("scores = %+v, want the rerank score then one per question, with model ids", mid.Scores)
	}
	if len(vs[0].Scores) != 1 {
		t.Errorf("a decisive rerank score records only itself, got %+v", vs[0].Scores)
	}
}

func TestDerivedCandidatesNeedTheMargin(t *testing.T) {
	rr := &fakeReranker{id: "rr", scores: map[string]float64{"a": 0.87}}
	dc := &fakeDecider{id: "dc", answers: map[string]map[string]float64{"a": both(0.77)}}
	j := &Judge{Reranker: rr, Decider: dc}
	vs, err := j.Judge(context.Background(), []Candidate{cand("a", false)})
	if err != nil || vs[0].Band != Accept || dc.Calls() != 0 {
		t.Fatalf("exact: %+v, %v, %d decider calls; want accepted by the reranker alone", vs, err, dc.Calls())
	}
	vs, err = j.Judge(context.Background(), []Candidate{cand("a", true)})
	if err != nil || vs[0].Band != Review || dc.Calls() != 1 {
		t.Errorf("derived: %+v, %v; 0.87 < 0.90 goes to the decider, and 0.77 < 0.80 to review", vs, err)
	}
	dc.answers["a"] = both(0.81)
	vs, _ = j.Judge(context.Background(), []Candidate{cand("a", true)})
	if vs[0].Band != Accept {
		t.Errorf("derived with p 0.81: %+v, want accept", vs[0])
	}
}

func TestADeclinedRerankGoesToTheDecider(t *testing.T) {
	rr := &fakeReranker{id: "rr", scores: map[string]float64{"a": math.NaN()}}
	vs, err := (&Judge{Reranker: rr}).Judge(context.Background(), []Candidate{cand("a", false)})
	if err != nil || vs[0].Band != Review || vs[0].P != 0 || !vs[0].Scores[0].Declined {
		t.Errorf("reranker alone: %+v, %v; want review with P 0 and the score marked declined", vs, err)
	}
	dc := &fakeDecider{id: "dc", answers: map[string]map[string]float64{"a": both(0.9)}}
	vs, _ = (&Judge{Reranker: rr, Decider: dc}).Judge(context.Background(), []Candidate{cand("a", false)})
	if vs[0].Band != Accept {
		t.Errorf("with a decider: %+v, want the decider to settle it", vs[0])
	}
}

func TestEveryQuestionDeclinedFallsBackToTheRerankScore(t *testing.T) {
	nan := math.NaN()
	rr := &fakeReranker{id: "rr", scores: map[string]float64{"a": 0.6}}
	dc := &fakeDecider{id: "dc", answers: map[string]map[string]float64{"a": both(nan)}}
	vs, err := (&Judge{Reranker: rr, Decider: dc}).Judge(context.Background(), []Candidate{cand("a", false)})
	if err != nil || vs[0].Band != Review || vs[0].P != 0.6 {
		t.Errorf("%+v, %v; want review with P from the reranker", vs, err)
	}
	vs, _ = (&Judge{Decider: dc}).Judge(context.Background(), []Candidate{cand("a", false)})
	if vs[0].Band != Review || vs[0].P != 0 {
		t.Errorf("decider only: %+v, want review with P 0", vs[0])
	}
	b, err := json.Marshal(vs[0])
	if err != nil || !bytes.Contains(b, []byte(`"declined":true`)) {
		t.Errorf("JSON %s, %v; want an encodable verdict that says declined", b, err)
	}
}

func TestQuestionsCarryTheAnchorAndTheInputBothParts(t *testing.T) {
	dc := &fakeDecider{id: "dc", answers: map[string]map[string]float64{"Ich plane einen «Sardinien Urlaub».": both(0.9)}}
	c := Candidate{ID: "1", Anchor: "Sardinien Urlaub", Context: "Ich plane einen «Sardinien Urlaub».", Profile: "Title: Sardinien Urlaub – Tipps"}
	if _, err := (&Judge{Decider: dc}).Judge(context.Background(), []Candidate{c}); err != nil {
		t.Fatal(err)
	}
	qs := dc.asked[0]
	if len(qs) != 2 || !strings.Contains(qs[0].Text, "«Sardinien Urlaub»") || strings.Contains(qs[0].Text, AnchorPlaceholder) {
		t.Errorf("questions = %+v, want the anchor filled in", qs)
	}
	in := dc.input[0]
	if !strings.Contains(in, c.Context) || !strings.Contains(in, c.Profile) || strings.Index(in, c.Context) > strings.Index(in, c.Profile) {
		t.Errorf("input %q must hold the context, then the profile", in)
	}
}

func TestTheCacheSavesCalls(t *testing.T) {
	rr := &fakeReranker{id: "rr@1", scores: map[string]float64{"a": 0.5, "b": 0.9}}
	dc := &fakeDecider{id: "dc@1", answers: map[string]map[string]float64{"a": both(0.8)}}
	cache := NewMemCache()
	j := &Judge{Reranker: rr, Decider: dc, Cache: cache}
	cands := []Candidate{cand("a", false), cand("b", false)}
	first, err := j.Judge(context.Background(), cands)
	if err != nil {
		t.Fatal(err)
	}
	second, err := j.Judge(context.Background(), cands)
	if err != nil {
		t.Fatal(err)
	}
	if rr.Calls() != 2 || dc.Calls() != 1 {
		t.Errorf("calls rerank %d decide %d, want 2 and 1: the second run must come from the cache", rr.Calls(), dc.Calls())
	}
	for i := range cands {
		if first[i].Band != second[i].Band || first[i].P != second[i].P {
			t.Errorf("%s: %+v then %+v", cands[i].ID, first[i], second[i])
		}
		for _, s := range second[i].Scores {
			if !s.Cached {
				t.Errorf("%s: score %+v not marked cached", cands[i].ID, s)
			}
		}
	}

	// A new model version asks again.
	rr2 := &fakeReranker{id: "rr@2", scores: rr.scores}
	if _, err := (&Judge{Reranker: rr2, Cache: cache}).Judge(context.Background(), cands); err != nil {
		t.Fatal(err)
	}
	if rr2.Calls() != 2 {
		t.Errorf("an upgraded model was served %d of 2 answers from the old one's cache", 2-rr2.Calls())
	}

	// A question added later asks only the new question.
	j.Questions = append(append([]model.Question{}, DefaultQuestions...), model.Question{Name: "new", Text: "Is «{anchor}» helpful?"})
	if _, err := j.Judge(context.Background(), cands[:1]); err != nil {
		t.Fatal(err)
	}
	if last := dc.asked[len(dc.asked)-1]; len(last) != 1 || last[0].Name != "new" {
		t.Errorf("asked %+v, want only the new question", last)
	}
}

func TestDeclinedAnswersAreNotCached(t *testing.T) {
	dc := &fakeDecider{id: "dc", answers: map[string]map[string]float64{"a": {"expect": math.NaN(), "fit": 0.9}}}
	cache := NewMemCache()
	j := &Judge{Decider: dc, Cache: cache}
	for range 2 {
		if _, err := j.Judge(context.Background(), []Candidate{cand("a", false)}); err != nil {
			t.Fatal(err)
		}
	}
	if cache.Len() != 1 || len(dc.asked[1]) != 1 || dc.asked[1][0].Name != "expect" {
		t.Errorf("cache %d entries, second ask %+v; want the declined question asked again", cache.Len(), dc.asked[1])
	}
}

func TestABackendErrorStopsTheRunAndNamesTheCandidate(t *testing.T) {
	boom := &model.Error{Kind: model.KindUnavailable, Backend: "fake", Message: "down"}
	rr := &fakeReranker{id: "rr", err: boom}
	_, err := (&Judge{Reranker: rr, Concurrency: 1}).Judge(context.Background(), []Candidate{cand("p-17", false), cand("p-18", false)})
	if err == nil || !strings.Contains(err.Error(), "p-17") || model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("err = %v, want the backend error wrapped with the candidate id", err)
	}
	if rr.Calls() != 1 {
		t.Errorf("%d calls after the first failed, want the run stopped", rr.Calls()-1)
	}

	dc := &fakeDecider{id: "dc", err: errors.New("broken")}
	if _, err := (&Judge{Decider: dc}).Judge(context.Background(), []Candidate{cand("x", false)}); err == nil || !strings.Contains(err.Error(), "candidate x") {
		t.Errorf("decider error: %v", err)
	}
}

func TestOutOfRangeAnswersAreErrors(t *testing.T) {
	rr := &fakeReranker{id: "rr", scores: map[string]float64{"a": 3.2}}
	if _, err := (&Judge{Reranker: rr}).Judge(context.Background(), []Candidate{cand("a", false)}); err == nil {
		t.Error("a reranker score of 3.2 must be an error")
	}
	dc := &fakeDecider{id: "dc", answers: map[string]map[string]float64{"a": both(-0.5)}}
	if _, err := (&Judge{Decider: dc}).Judge(context.Background(), []Candidate{cand("a", false)}); err == nil {
		t.Error("a probability of -0.5 must be an error")
	}
}

func TestConcurrencyIsBounded(t *testing.T) {
	rr := &fakeReranker{id: "rr", scores: map[string]float64{}, delay: 5 * time.Millisecond}
	var cands []Candidate
	for i := range 20 {
		cands = append(cands, cand(string(rune('a'+i)), false))
	}
	if _, err := (&Judge{Reranker: rr, Concurrency: 3}).Judge(context.Background(), cands); err != nil {
		t.Fatal(err)
	}
	if rr.maxInflight > 3 || rr.maxInflight < 2 {
		t.Errorf("max in flight %d, want at most 3 (and some parallelism)", rr.maxInflight)
	}
	rr.maxInflight = 0
	if _, err := (&Judge{Reranker: rr}).Judge(context.Background(), cands); err != nil {
		t.Fatal(err)
	}
	if rr.maxInflight > DefaultConcurrency {
		t.Errorf("default: max in flight %d, want at most %d", rr.maxInflight, DefaultConcurrency)
	}
}

func TestACancelledRunIsAnError(t *testing.T) {
	rr := &fakeReranker{id: "rr", scores: map[string]float64{}, delay: 50 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	cands := []Candidate{cand("a", false), cand("b", false), cand("c", false), cand("d", false), cand("e", false), cand("f", false)}
	if _, err := (&Judge{Reranker: rr, Concurrency: 2}).Judge(ctx, cands); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
}

func TestCandidatesWithoutContextOrProfileAreRefused(t *testing.T) {
	rr := &fakeReranker{id: "rr"}
	for _, c := range []Candidate{{ID: "a", Context: " ", Profile: "p"}, {ID: "b", Context: "c"}} {
		if _, err := (&Judge{Reranker: rr}).Judge(context.Background(), []Candidate{c}); err == nil || !strings.Contains(err.Error(), c.ID) {
			t.Errorf("%+v: err = %v", c, err)
		}
	}
	if rr.Calls() != 0 {
		t.Error("no model may be asked about a broken candidate")
	}
}

func TestInvalidThresholdsAreRefused(t *testing.T) {
	_, err := (&Judge{T: Thresholds{Hi: 0.2, Lo: 0.5, Dec: 0.9}}).Judge(context.Background(), nil)
	if err == nil {
		t.Error("inverted thresholds must be refused")
	}
}

func TestScoreAsksEveryModelAboutEveryCandidate(t *testing.T) {
	rr := &fakeReranker{id: "rr", scores: map[string]float64{"high": 0.99, "low": 0.01}}
	dc := &fakeDecider{id: "dc", answers: map[string]map[string]float64{"high": both(0.9), "low": both(0.2)}}
	raws, err := (&Judge{Reranker: rr, Decider: dc}).Score(context.Background(), []Candidate{cand("high", false), cand("low", false)})
	if err != nil {
		t.Fatal(err)
	}
	if dc.Calls() != 2 || raws[0].Rerank == nil || len(raws[1].Decide) != 2 || raws[1].Decide[0].Value != 0.2 {
		t.Errorf("raws %+v, %d decider calls; want every answer", raws, dc.Calls())
	}
	if v := DefaultThresholds().Verdict(false, raws[0]); v.Band != Accept || len(v.Scores) != 1 {
		t.Errorf("Verdict over full answers = %+v, want the cascade's accept from the reranker alone", v)
	}
}

func TestMemCache(t *testing.T) {
	var c MemCache // the zero value works
	k1 := CacheKey("rr@1", StageRerank, "", "input")
	k2 := CacheKey("rr@2", StageRerank, "", "input")
	if k1 == k2 || len(k1) != 64 {
		t.Fatalf("keys %q and %q must differ by model id", k1, k2)
	}
	if CacheKey("a", "b", "c", "d") == CacheKey("a", "b", "cd", "") {
		t.Error("CacheKey must not let parts run into each other")
	}
	c.Put(k1, 0.42)
	c.Put(k2, math.NaN())
	c.Put("inf", math.Inf(1))
	if v, ok := c.Get(k1); !ok || v != 0.42 {
		t.Errorf("Get = %v, %v", v, ok)
	}
	if _, ok := c.Get(k2); ok || c.Len() != 1 {
		t.Error("NaN and infinities are not answers and are not stored")
	}

	var buf bytes.Buffer
	if err := c.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	back, err := DecodeMemCache(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := back.Get(k1); !ok || v != 0.42 || back.Len() != 1 {
		t.Errorf("round trip: %v %v, %d entries", v, ok, back.Len())
	}
	if _, err := DecodeMemCache(strings.NewReader(`{"format":99,"entries":{}}`)); err == nil {
		t.Error("an unknown format must be refused")
	}

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			k := CacheKey("m", "s", "q", string(rune('a'+i)))
			c.Put(k, float64(i)/100)
			c.Get(k)
			_ = c.Encode(&bytes.Buffer{})
		}()
	}
	wg.Wait()
}
