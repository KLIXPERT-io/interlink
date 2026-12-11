package openaicompat

import (
	"context"
	"fmt"
	"math"
	"net/http"

	"github.com/KLIXPERT-io/interlink/model"
)

// The request shapes a rerank endpoint can speak.
const (
	// RerankJina is POST {base}/rerank with {model, query, documents, top_n},
	// answered with results[{index, relevance_score}]. llama.cpp, vLLM, Jina
	// and Cohere speak it.
	RerankJina = "jina"
	// RerankTEI is POST {root}/rerank with {query, texts, raw_scores},
	// answered with [{index, score}]. Hugging Face TEI speaks it.
	RerankTEI = "tei"
)

// How to read the numbers a rerank endpoint returns.
const (
	// ScoresAuto takes the numbers as probabilities unless one of them lies
	// outside [0, 1]; then all of them are logits and go through a sigmoid.
	// It decides per request, so a server that returns logits can slip
	// through when every logit of one request happens to lie in [0, 1]. Set
	// ScoresLogits for such a server once its behaviour is known.
	ScoresAuto = "auto"
	// ScoresLogits always applies the sigmoid (llama.cpp with
	// bge-reranker-v2-m3 returns raw logits).
	ScoresLogits = "logits"
	// ScoresProbabilities never applies it; a number outside [0, 1] is a bad
	// response.
	ScoresProbabilities = "probabilities"
)

// DefaultRerankBatch is how many documents one rerank request carries when
// RerankOptions.BatchSize is not set; TEI's default client batch limit.
const DefaultRerankBatch = 32

// RerankOptions say how to talk to a server's rerank endpoint.
type RerankOptions struct {
	// API is RerankJina (the default when empty) or RerankTEI.
	API string
	// Path replaces the endpoint. A full URL is used as it is, a path that
	// starts with "/" is taken from the server root, any other path is
	// appended to the base URL: "rerank", "/v2/rerank".
	Path string
	// Scores is ScoresAuto (the default when empty), ScoresLogits or
	// ScoresProbabilities.
	Scores string
	// BatchSize is how many documents one request carries; 0 or less means
	// DefaultRerankBatch.
	BatchSize int
}

// Reranker scores documents against a query through a rerank endpoint.
type Reranker struct {
	c     *Client
	model string
	opt   RerankOptions
	url   string
}

var _ model.Reranker = (*Reranker)(nil)

// Reranker returns the reranking model with the given name. The name is
// part of ID, and so of every cache key, even where the server ignores it
// (TEI serves one model), so it should name the model and its version.
func (c *Client) Reranker(model string, opt RerankOptions) *Reranker {
	if opt.API == "" {
		opt.API = RerankJina
	}
	if opt.Scores == "" {
		opt.Scores = ScoresAuto
	}
	r := &Reranker{c: c, model: model, opt: opt}
	switch {
	case opt.Path != "":
		r.url = c.resolve(opt.Path)
	case opt.API == RerankTEI:
		r.url = c.root + "/rerank"
	default:
		r.url = c.base + "/rerank"
	}
	return r
}

// ID is "openaicompat:" and the model name, or the endpoint when no name was
// given. A fixed Scores setting is appended, because it changes the numbers.
func (r *Reranker) ID() string {
	name := r.model
	if name == "" {
		name = r.url
	}
	id := backend + ":" + name
	if r.opt.Scores != ScoresAuto {
		id += "#" + r.opt.Scores
	}
	return id
}

type jinaRequest struct {
	Model     string   `json:"model,omitempty"`
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
	TopN      int      `json:"top_n"`
}

type jinaResponse struct {
	Results []rerankResult `json:"results"`
}

type teiRequest struct {
	Query     string   `json:"query"`
	Texts     []string `json:"texts"`
	RawScores bool     `json:"raw_scores"`
	// Truncate lets TEI cut an input longer than the model's window instead
	// of refusing the whole request.
	Truncate bool `json:"truncate"`
}

type rerankResult struct {
	Index          *int     `json:"index"`
	RelevanceScore *float64 `json:"relevance_score"`
	Score          *float64 `json:"score"`
}

// Rerank returns one score in [0, 1] per document, in input order.
func (r *Reranker) Rerank(ctx context.Context, query string, docs []string) ([]float64, error) {
	if r.opt.API != RerankJina && r.opt.API != RerankTEI {
		return nil, r.c.call.Fail(model.KindRequest, fmt.Sprintf("unknown rerank API %q; use %q or %q", r.opt.API, RerankJina, RerankTEI))
	}
	if r.opt.Scores != ScoresAuto && r.opt.Scores != ScoresLogits && r.opt.Scores != ScoresProbabilities {
		return nil, r.c.call.Fail(model.KindRequest, fmt.Sprintf("unknown rerank score reading %q", r.opt.Scores))
	}
	size := r.opt.BatchSize
	if size <= 0 {
		size = DefaultRerankBatch
	}
	out := make([]float64, 0, len(docs))
	for start := 0; start < len(docs); start += size {
		batch := docs[start:min(start+size, len(docs))]
		var results []rerankResult
		if r.opt.API == RerankTEI {
			if err := r.c.call.Do(ctx, http.MethodPost, r.url, teiRequest{Query: query, Texts: batch, Truncate: true}, &results); err != nil {
				return nil, hint404(err)
			}
		} else {
			var resp jinaResponse
			req := jinaRequest{Model: r.model, Query: query, Documents: batch, TopN: len(batch)}
			if err := r.c.call.Do(ctx, http.MethodPost, r.url, req, &resp); err != nil {
				return nil, hint404(err)
			}
			results = resp.Results
		}
		scores, err := r.order(results, len(batch))
		if err != nil {
			return nil, err
		}
		out = append(out, scores...)
	}
	return r.normalise(out)
}

// order puts the scores back in document order. Servers sort results by
// score, so the index is the only link to the document; without it a score
// would be credited to the wrong target.
func (r *Reranker) order(results []rerankResult, n int) ([]float64, error) {
	bad := func(format string, args ...any) error {
		return r.c.call.Fail(model.KindBadResponse, fmt.Sprintf(format, args...))
	}
	out := make([]float64, n)
	seen := make([]bool, n)
	for _, res := range results {
		if res.Index == nil {
			return nil, bad("rerank result without an index")
		}
		i := *res.Index
		if i < 0 || i >= n {
			return nil, bad("rerank index %d out of range for %d documents", i, n)
		}
		if seen[i] {
			return nil, bad("rerank index %d appears twice", i)
		}
		v := res.RelevanceScore
		if v == nil {
			v = res.Score
		}
		if v == nil {
			return nil, bad("rerank result %d has no score", i)
		}
		out[i], seen[i] = *v, true
	}
	for i, ok := range seen {
		if !ok {
			return nil, bad("no rerank score for document %d of %d", i, n)
		}
	}
	return out, nil
}

func (r *Reranker) normalise(scores []float64) ([]float64, error) {
	outside := false
	for _, s := range scores {
		if s < 0 || s > 1 {
			outside = true
			break
		}
	}
	switch {
	case r.opt.Scores == ScoresLogits, r.opt.Scores == ScoresAuto && outside:
		for i, s := range scores {
			scores[i] = sigmoid(s)
		}
	case outside:
		return nil, r.c.call.Fail(model.KindBadResponse, "rerank score outside [0, 1], but the scores are set to be probabilities")
	}
	return scores, nil
}

func sigmoid(x float64) float64 { return 1 / (1 + math.Exp(-x)) }
