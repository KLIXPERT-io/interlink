package openaicompat

import (
	"context"
	"fmt"
	"net/http"

	"github.com/KLIXPERT-io/interlink/model"
)

// DefaultEmbedBatch is how many texts go into one embeddings request when
// Embedder.BatchSize is not set. Servers cap a request's batch (llama-server
// by its context, TEI by max_client_batch_size); 64 short paragraphs fit
// every server's default.
const DefaultEmbedBatch = 64

// Embedder turns texts into vectors through POST {base}/embeddings.
type Embedder struct {
	c     *Client
	model string
	// BatchSize is how many texts one request carries; 0 or less means
	// DefaultEmbedBatch. Larger inputs are sent in several requests and put
	// back together in input order.
	BatchSize int
}

var _ model.Embedder = (*Embedder)(nil)

// Embedder returns the embedding model with the given name.
func (c *Client) Embedder(model string) *Embedder {
	return &Embedder{c: c, model: model}
}

// ID is "openaicompat:" and the model name.
func (e *Embedder) ID() string { return backend + ":" + e.model }

type embedRequest struct {
	Model string   `json:"model,omitempty"`
	Input []string `json:"input"`
}

type embedResponse struct {
	Data []struct {
		Index     *int      `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

// Embed returns one vector per text, in input order. The server may answer
// in any order; each vector is put back by its index. A missing, repeated or
// out-of-range index, or vectors of different lengths, are a bad response:
// a vector in the wrong slot would silently match the wrong paragraph.
func (e *Embedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	size := e.BatchSize
	if size <= 0 {
		size = DefaultEmbedBatch
	}
	out := make([][]float32, 0, len(texts))
	dim := -1
	for start := 0; start < len(texts); start += size {
		batch := texts[start:min(start+size, len(texts))]
		var resp embedResponse
		if err := e.c.call.Do(ctx, http.MethodPost, e.c.base+"/embeddings", embedRequest{Model: e.model, Input: batch}, &resp); err != nil {
			return nil, hint404(err)
		}
		vecs, err := e.order(resp, len(batch))
		if err != nil {
			return nil, err
		}
		for _, v := range vecs {
			if dim >= 0 && len(v) != dim {
				return nil, e.c.call.Fail(model.KindBadResponse, fmt.Sprintf("embeddings of different lengths (%d and %d)", dim, len(v)))
			}
			dim = len(v)
		}
		out = append(out, vecs...)
	}
	return out, nil
}

func (e *Embedder) order(resp embedResponse, n int) ([][]float32, error) {
	bad := func(format string, args ...any) error {
		return e.c.call.Fail(model.KindBadResponse, fmt.Sprintf(format, args...))
	}
	if len(resp.Data) != n {
		return nil, bad("%d embeddings for %d texts", len(resp.Data), n)
	}
	out := make([][]float32, n)
	indexed := 0
	for _, d := range resp.Data {
		if d.Index != nil {
			indexed++
		}
	}
	if indexed != 0 && indexed != n {
		return nil, bad("only %d of %d embeddings carry an index", indexed, n)
	}
	for pos, d := range resp.Data {
		i := pos
		if d.Index != nil {
			i = *d.Index
		}
		if i < 0 || i >= n {
			return nil, bad("embedding index %d out of range for %d texts", i, n)
		}
		if out[i] != nil {
			return nil, bad("embedding index %d appears twice", i)
		}
		if len(d.Embedding) == 0 {
			return nil, bad("empty embedding at index %d", i)
		}
		out[i] = d.Embedding
	}
	return out, nil
}
