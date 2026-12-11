package eval

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KLIXPERT-io/interlink/judge"
	"github.com/KLIXPERT-io/interlink/model"
)

// The fakes answer from a table keyed by the candidate's context.

type fakeReranker struct{ scores map[string]float64 }

func (fakeReranker) ID() string { return "fake-rerank@1" }
func (f fakeReranker) Rerank(_ context.Context, q string, docs []string) ([]float64, error) {
	out := make([]float64, len(docs))
	for i := range out {
		out[i] = f.scores[q]
	}
	return out, nil
}

type fakeDecider struct {
	p     map[string]float64
	mu    sync.Mutex
	calls int
}

func (*fakeDecider) ID() string { return "fake-decide@1" }
func (f *fakeDecider) Decide(_ context.Context, input string, qs []model.Question) ([]float64, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	out := make([]float64, len(qs))
	for ctx, p := range f.p {
		if strings.Contains(input, "\n"+ctx+"\n") {
			for i := range out {
				out[i] = p
			}
		}
	}
	return out, nil
}

// Usage bills a tenth of a cent per call.
func (f *fakeDecider) Usage() model.Usage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return model.Usage{CostUSD: float64(f.calls) * 0.001}
}

// clock advances 10 ms every time it is read.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(10 * time.Millisecond)
	return c.t
}

func item(row int, ctx string, label Label, derived bool) Item {
	return Item{Row: row, Anchor: "a", Context: ctx, Profile: "profile", Label: label, Derived: derived}
}

func TestRunMeasuresTheCascade(t *testing.T) {
	items := []Item{
		item(2, "hi-ok", LabelOK, false),            // reranker accepts
		item(3, "hi-bad", LabelWrongMeaning, false), // reranker accepts, wrongly
		item(4, "lo-bad", LabelNotHelpful, false),   // reranker rejects
		item(5, "mid-ok", LabelOK, false),           // decider accepts
		item(6, "mid-bad", LabelWrongTarget, false), // decider rejects
		item(7, "mid-?", LabelOK, false),            // review
		item(8, "lo-ok", LabelOK, false),            // reranker rejects a good one
		item(9, "mid-ok-derived", LabelOK, true),    // 0.78 < 0.80: review
	}
	rr := fakeReranker{scores: map[string]float64{
		"hi-ok": 0.95, "hi-bad": 0.9, "lo-bad": 0.05, "mid-ok": 0.5, "mid-bad": 0.5, "mid-?": 0.5, "lo-ok": 0.1, "mid-ok-derived": 0.5,
	}}
	dc := &fakeDecider{p: map[string]float64{
		"hi-ok": 0.9, "hi-bad": 0.1, "lo-bad": 0.1, "mid-ok": 0.9, "mid-bad": 0.1, "mid-?": 0.5, "lo-ok": 0.9, "mid-ok-derived": 0.78,
	}}
	j := &judge.Judge{Reranker: rr, Decider: dc, Concurrency: 1}
	clk := &clock{t: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)}
	results, m, err := Run(context.Background(), j, items, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	if dc.calls != len(items) {
		t.Errorf("decider asked %d times, want every item: calibration needs every answer", dc.calls)
	}
	bands := map[string]judge.Band{}
	for _, r := range results {
		bands[r.Item.Context] = r.Verdict.Band
	}
	want := map[string]judge.Band{
		"hi-ok": judge.Accept, "hi-bad": judge.Accept, "lo-bad": judge.Reject, "mid-ok": judge.Accept,
		"mid-bad": judge.Reject, "mid-?": judge.Review, "lo-ok": judge.Reject, "mid-ok-derived": judge.Review,
	}
	for k, w := range want {
		if bands[k] != w {
			t.Errorf("%s: %s, want %s", k, bands[k], w)
		}
	}

	if m.N != 8 || m.Positives != 5 || m.Accepted != 3 || m.Reviewed != 2 || m.Rejected != 3 || m.Decided != 4 {
		t.Errorf("counts %+v", m)
	}
	check := func(name string, got *float64, want float64) {
		t.Helper()
		if got == nil || math.Abs(*got-want) > 1e-9 {
			t.Errorf("%s = %v, want %v", name, deref(got), want)
		}
	}
	check("precision", m.Precision, 2.0/3)
	check("recall", m.Recall, 4.0/5)
	check("auto recall", m.AutoRecall, 2.0/5)
	check("positive rejection", m.PositiveRejection, 1.0/5)
	if m.ReviewShare != 2.0/8 || m.AcceptShare != 3.0/8 {
		t.Errorf("shares %v %v", m.ReviewShare, m.AcceptShare)
	}

	s := m.Spend
	if s == nil || !s.Timed || s.Rerank.Calls != 8 || s.Decide.Calls != 8 || math.Abs(s.Rerank.Seconds-0.08) > 1e-9 {
		t.Fatalf("spend %+v", s)
	}
	if s.Rerank.Metered || !s.Decide.Metered || math.Abs(s.Decide.CostUSD-0.008) > 1e-12 {
		t.Errorf("spend %+v, want the decider's cost only", s)
	}
	// every candidate reranked (10 ms), half of them decided (10 ms)
	check("seconds per 1000", m.SecondsPer1000, 1000*(0.01+0.5*0.01))
	check("cost per 1000", m.CostPer1000, 1000*0.5*0.001)
}

func deref(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestRunWithoutAClockLeavesTimeOut(t *testing.T) {
	j := &judge.Judge{Reranker: fakeReranker{scores: map[string]float64{"x": 0.9}}}
	_, m, err := Run(context.Background(), j, []Item{item(2, "x", LabelOK, false)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.SecondsPer1000 != nil || m.CostPer1000 != nil || m.Spend.Timed {
		t.Errorf("metrics %+v, want no time and no cost", m)
	}
}

func TestRunRefusesItemsWithoutAProfile(t *testing.T) {
	it := item(7, "x", LabelOK, false)
	it.Profile = ""
	if _, _, err := Run(context.Background(), &judge.Judge{}, []Item{it}, nil); err == nil || !strings.Contains(err.Error(), "row 7") {
		t.Errorf("err = %v", err)
	}
	if _, _, err := Run(context.Background(), nil, nil, nil); err == nil {
		t.Error("a nil judge must be refused")
	}
}

func TestMeasureLeavesUndefinedRatiosNil(t *testing.T) {
	results := []Result{{Item: item(2, "x", LabelNotHelpful, false), Raw: judge.Raw{}}}
	m := Measure(results, judge.DefaultThresholds(), nil)
	if m.Precision != nil || m.Recall != nil || m.AutoRecall != nil || m.Reviewed != 1 {
		t.Errorf("metrics %+v: an unjudged negative has no precision and no recall", m)
	}
	if m := Measure(nil, judge.DefaultThresholds(), &Spend{Timed: true}); m.N != 0 || m.SecondsPer1000 != nil {
		t.Errorf("empty: %+v", m)
	}
}

// synthetic builds a labelled set where the reranker separates good from
// bad links roughly and the decider well, as the plan expects of them.
func synthetic(n int, seed uint64) []Result {
	rng := rand.New(rand.NewPCG(seed, 1))
	clamp := func(x float64) float64 { return math.Max(0, math.Min(1, x)) }
	out := make([]Result, n)
	for i := range out {
		pos := rng.Float64() < 0.6
		s, p := clamp(0.3+0.25*rng.NormFloat64()), clamp(0.2+0.15*rng.NormFloat64())
		if pos {
			s, p = clamp(0.75+0.2*rng.NormFloat64()), clamp(0.85+0.1*rng.NormFloat64())
		}
		label := LabelWrongMeaning
		if pos {
			label = LabelOK
		}
		it := item(i+2, fmt.Sprint(i), label, rng.Float64() < 0.2)
		raw := judge.Raw{
			Rerank: &judge.Score{Stage: judge.StageRerank, Model: "r", Value: s},
			Decide: []judge.Score{{Stage: judge.StageDecide, Model: "d", Question: "q", Value: p}},
		}
		if rng.Float64() < 0.03 {
			raw.Decide[0].Declined, raw.Decide[0].Value = true, 0
		}
		out[i] = Result{Item: it, Raw: raw}
	}
	return out
}

func TestCalibrateMeetsTheBarsAndBeatsTheDefaults(t *testing.T) {
	results := synthetic(300, 7)
	th, m, ok := Calibrate(results, 0)
	if !ok {
		t.Fatal("no thresholds found on separable data")
	}
	if err := th.Validate(); err != nil {
		t.Fatal(err)
	}
	if m.Precision == nil || *m.Precision < DefaultMinPrecision {
		t.Errorf("precision %v below %v", deref(m.Precision), DefaultMinPrecision)
	}
	if *m.PositiveRejection > MaxPositiveRejection {
		t.Errorf("positive rejection %v above %v", *m.PositiveRejection, MaxPositiveRejection)
	}
	if th.DerivedMargin != judge.DefaultThresholds().DerivedMargin {
		t.Errorf("the margin is not calibrated: %+v", th)
	}
	// The metrics are those of the thresholds, recomputed from the answers.
	if again := Measure(results, th, nil); again.Accepted != m.Accepted || again.Rejected != m.Rejected {
		t.Errorf("Calibrate's metrics %+v differ from Measure's %+v", m, again)
	}
	// No feasible point accepts more.
	def := Measure(results, judge.DefaultThresholds(), nil)
	if def.Precision != nil && *def.Precision >= DefaultMinPrecision && *def.PositiveRejection <= MaxPositiveRejection && def.Accepted > m.Accepted {
		t.Errorf("the defaults accept %d at the bars, calibration only %d", def.Accepted, m.Accepted)
	}
	t.Logf("calibrated %+v: accept %d review %d reject %d of %d", th, m.Accepted, m.Reviewed, m.Rejected, m.N)
}

func TestCalibrateKeepsUnusedStagesAtTheirDefaults(t *testing.T) {
	results := synthetic(120, 3)
	for i := range results {
		results[i].Raw.Decide = nil
	}
	th, _, ok := Calibrate(results, 0.9)
	if ok && th.Dec != judge.DefaultThresholds().Dec {
		t.Errorf("without a decider Dec stays at its default, got %+v", th)
	}
}

func TestCalibrateWithoutAFeasiblePointReturnsTheDefaults(t *testing.T) {
	results := synthetic(50, 1)
	for i := range results {
		results[i].Item.Label = LabelNotHelpful
	}
	th, m, ok := Calibrate(results, 0)
	if ok || th != judge.DefaultThresholds() || m.N != 50 {
		t.Errorf("got %+v, %v; want the defaults and false", th, ok)
	}
}

// mixed is synthetic data with every kind of answer: no reranker, no
// decider, a declined score, several questions.
func mixed(n int, seed uint64) []Result {
	rng := rand.New(rand.NewPCG(seed, seed))
	results := synthetic(n, seed)
	for i := range results {
		switch rng.IntN(5) {
		case 0:
			results[i].Raw.Rerank = nil
		case 1:
			results[i].Raw.Decide = nil
		case 2:
			results[i].Raw.Rerank.Declined = true
		case 3:
			results[i].Raw.Decide = append(results[i].Raw.Decide, judge.Score{Stage: judge.StageDecide, Value: rng.Float64()})
		}
	}
	return results
}

// countWith counts bands the slow way, through the judge.
func countWith(results []Result, th judge.Thresholds) choice {
	c := choice{hi: th.Hi, lo: th.Lo, dec: th.Dec}
	for _, r := range results {
		b := th.Verdict(r.Item.Derived, r.Raw).Band
		if b == judge.Unjudged {
			b = judge.Review
		}
		c.add(b, r.Item.Positive())
	}
	return c
}

// The grid search counts bands without building verdicts; it must agree
// with judge.Thresholds.Verdict on every kind of answer.
func TestTheGridAgreesWithTheJudge(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 42))
	results := mixed(400, 9)
	items, _ := prepare(results)
	all := func(choice) bool { return true }
	for range 300 {
		lo := float64(rng.IntN(50)) / 100
		th := judge.Thresholds{
			Hi:            lo + float64(1+rng.IntN(int(math.Round((1-lo)*100))))/100,
			Lo:            lo,
			Dec:           math.Max(lo+0.01, float64(50+rng.IntN(51))/100),
			DerivedMargin: 0.05,
		}
		got, ok := search(items, []float64{th.Hi}, []float64{th.Lo}, []float64{th.Dec}, th.DerivedMargin, all)
		if want := countWith(results, th); !ok || got != want {
			t.Fatalf("thresholds %+v: grid %+v, judge %+v", th, got, want)
		}
	}
}

// On a coarse grid, the sweep finds the same best point as trying every
// point through the judge.
func TestTheSearchFindsTheBestPoint(t *testing.T) {
	results := mixed(150, 11)
	items, positives := prepare(results)
	his, los, decs := grid(30, 100), grid(0, 50), grid(50, 100)
	coarse := func(g []float64) []float64 {
		var out []float64
		for i, v := range g {
			if i%5 == 0 {
				out = append(out, v)
			}
		}
		return out
	}
	his, los, decs = coarse(his), coarse(los), coarse(decs)
	keep := func(c choice) bool {
		return c.acc > 0 && float64(c.accPos) >= 0.9*float64(c.acc) && float64(c.rejPos) <= 0.05*float64(positives)
	}
	var want choice
	found := false
	for _, hi := range his {
		for _, lo := range los {
			for _, dec := range decs {
				if lo >= hi || lo >= dec {
					continue
				}
				c := countWith(results, judge.Thresholds{Hi: hi, Lo: lo, Dec: dec, DerivedMargin: 0.05})
				if keep(c) && (!found || c.better(want)) {
					want, found = c, true
				}
			}
		}
	}
	slices.Reverse(decs)
	got, ok := search(items, his, los, decs, 0.05, keep)
	if ok != found || got != want {
		t.Errorf("search %+v (%v), brute force %+v (%v)", got, ok, want, found)
	}
}

func TestReport(t *testing.T) {
	results := synthetic(200, 5)
	j := &judge.Judge{Reranker: fakeReranker{}, Decider: &fakeDecider{}}
	var r Report
	r.MinPrecision = DefaultMinPrecision
	spend := &Spend{Timed: true, Rerank: StageSpend{Calls: 200, Seconds: 2}, Decide: StageSpend{Calls: 200, Seconds: 40, Metered: true, CostUSD: 0.2}}
	r.Add(Evaluate(j, results, spend, 0))
	r.Add(Row{Backends: Backends(&judge.Judge{}), Thresholds: judge.DefaultThresholds(), Metrics: Measure(results[:0], judge.DefaultThresholds(), nil)})
	var buf bytes.Buffer
	if err := r.WriteTable(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"BACKENDS", "rerank fake-rerank@1 + decide fake-decide@1", "rules only", "–", "yes"} {
		if !strings.Contains(out, want) {
			t.Errorf("table lacks %q:\n%s", want, out)
		}
	}
	if row := r.Rows[0]; !row.Calibrated || row.Metrics.SecondsPer1000 == nil || row.Metrics.CostPer1000 == nil {
		t.Errorf("row %+v, want calibrated with time and cost", row)
	}
	t.Log("\n" + out)
}
