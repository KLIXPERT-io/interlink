package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/KLIXPERT-io/interlink/model"
)

// server records the requests it gets and answers each with handle.
type server struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	bodies []map[string]any
	auth   []string
}

func newServer(t *testing.T, handle func(w http.ResponseWriter, path string, body map[string]any)) *server {
	t.Helper()
	s := &server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("request body is not JSON: %s", raw)
			}
		}
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		s.bodies = append(s.bodies, body)
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.mu.Unlock()
		handle(w, r.URL.Path, body)
	}))
	t.Cleanup(s.Close)
	return s
}

func write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func TestNewNormalisesTheBaseURL(t *testing.T) {
	tests := []struct{ in, base, root string }{
		{"http://localhost:8080/v1", "http://localhost:8080/v1", "http://localhost:8080"},
		{"http://localhost:8080/v1/", "http://localhost:8080/v1", "http://localhost:8080"},
		{" http://localhost:8080/v1// ", "http://localhost:8080/v1", "http://localhost:8080"},
		{"http://tei:3000", "http://tei:3000", "http://tei:3000"},
		{"", DefaultBaseURL, "http://localhost:8080"},
	}
	for _, tc := range tests {
		c := New(tc.in, "", nil)
		if c.base != tc.base || c.root != tc.root {
			t.Errorf("New(%q): base %q root %q, want %q %q", tc.in, c.base, c.root, tc.base, tc.root)
		}
	}
}

func TestTheKeyIsSentOnlyWhenThereIsOne(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		write(w, map[string]any{"data": []map[string]any{{"id": "m"}}})
	})
	if _, err := New(s.URL+"/v1", "", nil).Models(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := New(s.URL+"/v1", "local-key", nil).Models(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.auth[0] != "" || s.auth[1] != "Bearer local-key" {
		t.Errorf("Authorization headers = %q, want none, then the bearer key", s.auth)
	}
}

func TestModelsListsTheServersModels(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		write(w, map[string]any{"object": "list", "data": []map[string]any{{"id": "qwen3-8b"}, {"id": "bge-m3"}}})
	})
	got, err := New(s.URL+"/v1/", "", nil).Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"qwen3-8b", "bge-m3"}) || s.paths[0] != "/v1/models" {
		t.Errorf("Models = %v from %s", got, s.paths[0])
	}
}

func TestEmbedPutsVectorsBackInInputOrderAndBatches(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ string, body map[string]any) {
		input := body["input"].([]any)
		var data []map[string]any
		for i := len(input) - 1; i >= 0; i-- { // answer in reverse order
			n := float64(len(input[i].(string)))
			data = append(data, map[string]any{"index": i, "embedding": []float64{n, -n}})
		}
		write(w, map[string]any{"data": data})
	})
	e := New(s.URL+"/v1", "", nil).Embedder("bge-m3")
	e.BatchSize = 2
	texts := []string{"a", "bb", "ccc", "dddd", "eeeee"}
	got, err := e.Embed(context.Background(), texts)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range got {
		if want := float32(len(texts[i])); v[0] != want {
			t.Errorf("vector %d = %v, want it to start with %v", i, v, want)
		}
	}
	if len(s.bodies) != 3 {
		t.Errorf("%d requests, want 3 batches of at most 2", len(s.bodies))
	}
	if s.paths[0] != "/v1/embeddings" || s.bodies[0]["model"] != "bge-m3" {
		t.Errorf("request %s %v", s.paths[0], s.bodies[0])
	}
	if e.ID() != "openaicompat:bge-m3" {
		t.Errorf("ID = %q", e.ID())
	}
}

func TestEmbedRefusesAnswersItCannotPlace(t *testing.T) {
	tests := []struct {
		name string
		data []map[string]any
	}{
		{"one missing", []map[string]any{{"index": 0, "embedding": []float64{1}}}},
		{"index twice", []map[string]any{{"index": 0, "embedding": []float64{1}}, {"index": 0, "embedding": []float64{2}}}},
		{"out of range", []map[string]any{{"index": 0, "embedding": []float64{1}}, {"index": 5, "embedding": []float64{2}}}},
		{"different lengths", []map[string]any{{"index": 0, "embedding": []float64{1}}, {"index": 1, "embedding": []float64{1, 2}}}},
		{"empty vector", []map[string]any{{"index": 0, "embedding": []float64{}}, {"index": 1, "embedding": []float64{1}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) { write(w, map[string]any{"data": tc.data}) })
			_, err := New(s.URL+"/v1", "", nil).Embedder("m").Embed(context.Background(), []string{"a", "b"})
			if model.KindOf(err) != model.KindBadResponse {
				t.Errorf("err = %v, want bad_response", err)
			}
		})
	}
}

func TestRerankJinaStyle(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ string, body map[string]any) {
		// sorted by score, as servers do
		write(w, map[string]any{"results": []map[string]any{
			{"index": 1, "relevance_score": 0.9},
			{"index": 0, "relevance_score": 0.2},
		}})
	})
	r := New(s.URL+"/v1", "", nil).Reranker("bge-reranker-v2-m3", RerankOptions{})
	got, err := r.Rerank(context.Background(), "query", []string{"doc a", "doc b"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []float64{0.2, 0.9}) {
		t.Errorf("scores = %v, want [0.2 0.9] in document order", got)
	}
	b := s.bodies[0]
	if s.paths[0] != "/v1/rerank" || b["model"] != "bge-reranker-v2-m3" || b["query"] != "query" || b["top_n"] != 2.0 || len(b["documents"].([]any)) != 2 {
		t.Errorf("request %s %v", s.paths[0], b)
	}
	if r.ID() != "openaicompat:bge-reranker-v2-m3" {
		t.Errorf("ID = %q", r.ID())
	}
}

func TestRerankTEIStyle(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		write(w, []map[string]any{{"index": 0, "score": 0.7}, {"index": 1, "score": 0.1}})
	})
	got, err := New(s.URL+"/v1", "", nil).Reranker("bge-reranker-v2-m3", RerankOptions{API: RerankTEI}).
		Rerank(context.Background(), "q", []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []float64{0.7, 0.1}) {
		t.Errorf("scores = %v", got)
	}
	b := s.bodies[0]
	if s.paths[0] != "/rerank" || b["raw_scores"] != false || b["query"] != "q" || len(b["texts"].([]any)) != 2 {
		t.Errorf("request %s %v, want TEI's shape at the server root", s.paths[0], b)
	}
}

func TestRerankPathOverride(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		write(w, map[string]any{"results": []map[string]any{{"index": 0, "relevance_score": 0.5}}})
	})
	c := New(s.URL+"/llama/v1", "", nil)
	for _, tc := range []struct{ path, want string }{
		{"reranking", "/llama/v1/reranking"},
		{"/v2/rerank", "/v2/rerank"},
		{s.URL + "/elsewhere", "/elsewhere"},
	} {
		if _, err := c.Reranker("m", RerankOptions{Path: tc.path}).Rerank(context.Background(), "q", []string{"d"}); err != nil {
			t.Fatal(err)
		}
		if got := s.paths[len(s.paths)-1]; got != tc.want {
			t.Errorf("Path %q went to %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestRerankTurnsLogitsIntoProbabilities(t *testing.T) {
	scores := []float64{-2, 3}
	s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		write(w, map[string]any{"results": []map[string]any{
			{"index": 0, "relevance_score": scores[0]}, {"index": 1, "relevance_score": scores[1]},
		}})
	})
	c := New(s.URL+"/v1", "", nil)
	got, err := c.Reranker("m", RerankOptions{}).Rerank(context.Background(), "q", []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	for i, x := range scores {
		if want := 1 / (1 + math.Exp(-x)); math.Abs(got[i]-want) > 1e-12 {
			t.Errorf("score %d = %v, want sigmoid(%v) = %v", i, got[i], x, want)
		}
	}

	scores = []float64{0.2, 0.4} // logits that look like probabilities
	got, _ = c.Reranker("m", RerankOptions{}).Rerank(context.Background(), "q", []string{"a", "b"})
	if got[0] != 0.2 {
		t.Errorf("auto: %v, want the numbers as they are", got)
	}
	logits := c.Reranker("m", RerankOptions{Scores: ScoresLogits})
	got, _ = logits.Rerank(context.Background(), "q", []string{"a", "b"})
	if math.Abs(got[0]-1/(1+math.Exp(-0.2))) > 1e-12 {
		t.Errorf("logits: %v, want the sigmoid applied", got)
	}
	if logits.ID() != "openaicompat:m#logits" {
		t.Errorf("a fixed reading changes the numbers, so it must change the ID: %q", logits.ID())
	}

	scores = []float64{0.5, 1.5}
	_, err = c.Reranker("m", RerankOptions{Scores: ScoresProbabilities}).Rerank(context.Background(), "q", []string{"a", "b"})
	if model.KindOf(err) != model.KindBadResponse {
		t.Errorf("probabilities outside [0, 1]: err = %v, want bad_response", err)
	}
}

func TestRerankRefusesAMissingIndex(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		write(w, map[string]any{"results": []map[string]any{{"index": 0, "relevance_score": 0.3}}})
	})
	_, err := New(s.URL+"/v1", "", nil).Reranker("m", RerankOptions{}).Rerank(context.Background(), "q", []string{"a", "b"})
	if model.KindOf(err) != model.KindBadResponse || !strings.Contains(err.Error(), "document 1") {
		t.Errorf("err = %v, want bad_response naming the missing document", err)
	}
}

// chatAnswer builds a chat completion whose first token has these top
// log-probabilities.
func chatAnswer(content string, tops map[string]float64) map[string]any {
	choice := map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": content}, "finish_reason": "length"}
	if tops != nil {
		var list []map[string]any
		for tok, lp := range tops {
			list = append(list, map[string]any{"token": tok, "logprob": lp})
		}
		choice["logprobs"] = map[string]any{"content": []map[string]any{{"token": content, "logprob": tops[content], "top_logprobs": list}}}
	}
	return map[string]any{"choices": []any{choice}, "usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 1}}
}

func TestDecideReadsTheYesMassFromLogprobs(t *testing.T) {
	ln := math.Log
	// yes-like tokens 0.5+0.1+0.05, no-like 0.2+0.05, other 0.1
	tops := map[string]float64{"Yes": ln(0.5), " yes": ln(0.1), "ja": ln(0.05), "No": ln(0.2), " no": ln(0.05), "Maybe": ln(0.1)}
	s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) { write(w, chatAnswer("Yes", tops)) })
	d := New(s.URL+"/v1", "", nil).Decider("qwen3-8b")
	qs := []model.Question{{Name: "a", Text: "Is it?"}, {Name: "b", Text: "Is it really?"}}
	got, err := d.Decide(context.Background(), "the input", qs)
	if err != nil {
		t.Fatal(err)
	}
	want := 0.65 / 0.9
	if len(got) != 2 || math.Abs(got[0]-want) > 1e-9 || math.Abs(got[1]-want) > 1e-9 {
		t.Errorf("P(yes) = %v, want %v for each question", got, want)
	}
	if len(s.bodies) != 2 {
		t.Fatalf("%d requests, want one per question", len(s.bodies))
	}
	b := s.bodies[0]
	if s.paths[0] != "/v1/chat/completions" || b["temperature"] != 0.0 || b["max_tokens"] != 1.0 || b["logprobs"] != true || b["top_logprobs"] != 10.0 {
		t.Errorf("request %s %v", s.paths[0], b)
	}
	msgs := b["messages"].([]any)
	user := msgs[1].(map[string]any)["content"].(string)
	if !strings.Contains(user, "the input") || !strings.Contains(user, "Is it?") {
		t.Errorf("user message %q must carry the input and the question", user)
	}
	if !strings.Contains(d.ID(), "qwen3-8b") || d.LogprobsMissing() {
		t.Errorf("ID = %q, LogprobsMissing = %v", d.ID(), d.LogprobsMissing())
	}
	if u := d.Usage(); u.InputTokens != 200 || u.OutputTokens != 2 {
		t.Errorf("Usage = %+v, want the two responses' tokens", u)
	}
}

func TestDecideWithoutYesOrNoAmongTheTopTokensIsNaN(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		write(w, chatAnswer("<think>", map[string]float64{"<think>": -0.01, "Hmm": -5}))
	})
	got, err := New(s.URL+"/v1", "", nil).Decider("m").Decide(context.Background(), "x", []model.Question{{Name: "a", Text: "?"}})
	if err != nil || !math.IsNaN(got[0]) {
		t.Errorf("got %v, %v; want NaN", got, err)
	}
}

func TestDecideFallsBackToTheAnswerTextWithoutLogprobs(t *testing.T) {
	answers := map[string]string{"q1": "Yes.", "q2": " no", "q3": "vielleicht"}
	s := newServer(t, func(w http.ResponseWriter, _ string, body map[string]any) {
		user := body["messages"].([]any)[1].(map[string]any)["content"].(string)
		for q, a := range answers {
			if strings.Contains(user, q) {
				write(w, chatAnswer(a, nil))
				return
			}
		}
	})
	d := New(s.URL+"/v1", "", nil).Decider("m")
	got, err := d.Decide(context.Background(), "x", []model.Question{{Name: "1", Text: "q1"}, {Name: "2", Text: "q2"}, {Name: "3", Text: "q3"}})
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != 1 || got[1] != 0 || !math.IsNaN(got[2]) {
		t.Errorf("got %v, want [1 0 NaN]", got)
	}
	if !d.LogprobsMissing() {
		t.Error("LogprobsMissing must report the fallback so the caller can warn")
	}
}

func TestDecideSendsExtraFields(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		write(w, chatAnswer("yes", map[string]float64{"yes": 0}))
	})
	d := New(s.URL+"/v1", "", nil).Decider("qwen3")
	d.Extra = map[string]any{"chat_template_kwargs": map[string]any{"enable_thinking": false}}
	if _, err := d.Decide(context.Background(), "x", []model.Question{{Text: "?"}}); err != nil {
		t.Fatal(err)
	}
	kw, _ := s.bodies[0]["chat_template_kwargs"].(map[string]any)
	if kw["enable_thinking"] != false {
		t.Errorf("request %v, want the extra field", s.bodies[0])
	}
}

func TestDraftMakesOneRequestPerCandidateAndKeepsTheDistinctOnes(t *testing.T) {
	answers := []struct{ content, finish string }{
		{"  Ein Satz über «Sardinien Urlaub».  ", "stop"},
		{"Ein Satz über «Sardinien Urlaub».", "stop"}, // repeat
		{"", "stop"},
		{"<think>hmm</think>\nZweiter Satz.", "stop"},
		{"Abgeschnittener Sat", "length"},
	}
	var mu sync.Mutex
	n := 0
	s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
		mu.Lock()
		a := answers[n]
		n++
		mu.Unlock()
		write(w, map[string]any{"choices": []any{map[string]any{
			"message": map[string]any{"content": a.content}, "finish_reason": a.finish,
		}}, "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5}})
	})
	d := New(s.URL+"/v1", "", nil).Drafter("gemma-3-12b")
	got, err := d.Draft(context.Background(), model.DraftRequest{System: "Schreib.", Prompt: "Bitte.", N: 5})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Ein Satz über «Sardinien Urlaub».", "Zweiter Satz."}
	if !slices.Equal(got, want) {
		t.Errorf("Draft = %q, want %q", got, want)
	}
	b := s.bodies[0]
	if len(s.bodies) != 5 || b["temperature"] != DefaultTemperature || b["max_tokens"] != float64(DefaultDraftTokens) {
		t.Errorf("%d requests, first %v", len(s.bodies), b)
	}
	if msgs := b["messages"].([]any); len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" {
		t.Errorf("messages = %v, want system then user", msgs)
	}
	if u := d.Usage(); u.OutputTokens != 25 {
		t.Errorf("Usage = %+v", u)
	}

	n = 0
	if _, err := d.Draft(context.Background(), model.DraftRequest{Prompt: "p", N: 1, MaxTokens: 77}); err != nil {
		t.Fatal(err)
	}
	if last := s.bodies[len(s.bodies)-1]; last["max_tokens"] != 77.0 || len(last["messages"].([]any)) != 1 {
		t.Errorf("request %v, want max_tokens from the request and no empty system message", last)
	}
}

func TestStatusesMapOntoErrorKinds(t *testing.T) {
	const key = "sk-local-abcdefgh"
	tests := []struct {
		status int
		body   string
		want   model.ErrKind
	}{
		{401, `{"error":{"message":"bad key ` + key + `"}}`, model.KindAuth},
		{402, `{"error":"no credit"}`, model.KindQuota},
		{404, `{"error":"model not found"}`, model.KindUnsupported},
		{429, `{"error":{"message":"slow down"}}`, model.KindThrottled},
		{400, `{"error":{"message":"context too long"}}`, model.KindRequest},
		{500, `{"error":{"message":"loading model"}}`, model.KindUnavailable},
		{503, ``, model.KindUnavailable},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			s := newServer(t, func(w http.ResponseWriter, _ string, _ map[string]any) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			_, err := New(s.URL+"/v1", key, nil).Decider("m").Decide(context.Background(), "x", []model.Question{{Text: "?"}})
			var e *model.Error
			if !errors.As(err, &e) || e.Kind != tc.want || e.Status != tc.status || e.Backend != "openaicompat" {
				t.Fatalf("err = %#v, want kind %s with status %d", err, tc.want, tc.status)
			}
			if strings.Contains(err.Error(), key) {
				t.Errorf("the key leaked: %v", err)
			}
			if tc.status == 429 && !strings.Contains(err.Error(), "slow down") {
				t.Errorf("err = %v, want the server's message", err)
			}
		})
	}
}

func TestAnUnreachableServerIsUnavailable(t *testing.T) {
	s := newServer(t, func(http.ResponseWriter, string, map[string]any) {})
	url := s.URL
	s.Close()
	_, err := New(url+"/v1", "", nil).Embedder("m").Embed(context.Background(), []string{"a"})
	if model.KindOf(err) != model.KindUnavailable {
		t.Errorf("err = %v, want unavailable", err)
	}
}
