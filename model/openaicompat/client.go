// Package openaicompat talks to a model server that speaks the
// OpenAI-compatible HTTP API: llama.cpp's llama-server (the reference setup),
// Ollama, vLLM and Hugging Face TEI. One Client serves all four model
// questions, each from the endpoint the server offers for it:
//
//   - Embedder: POST {base}/embeddings
//   - Reranker: POST {base}/rerank (llama.cpp, vLLM, Jina and Cohere style)
//     or POST {root}/rerank (TEI style)
//   - Decider: POST {base}/chat/completions, reading the probability of "yes"
//     from the token log-probabilities of a one-token answer
//   - Drafter: POST {base}/chat/completions, one request per candidate
//
// The base URL is the one the server documents for its OpenAI API, usually
// ending in /v1 (http://localhost:8080/v1 for llama-server,
// http://localhost:11434/v1 for Ollama). The root is the base without that
// /v1; TEI serves its own rerank endpoint there.
//
// Servers support different parts of the API. A server that lacks an
// endpoint answers 404, which comes back as model.KindUnsupported, so
// `models check` can say which question a server cannot answer.
package openaicompat

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/KLIXPERT-io/interlink/model"
	"github.com/KLIXPERT-io/interlink/model/internal/wire"
)

// DefaultBaseURL is llama-server's address on its default port.
const DefaultBaseURL = "http://localhost:8080/v1"

// DefaultTimeout bounds one request when the caller passes no *http.Client.
// It is generous because a local LLM on a CPU can take a while for a draft.
const DefaultTimeout = 2 * time.Minute

const backend = "openaicompat"

// Client is a connection to one model server. It is safe for concurrent use.
type Client struct {
	base string
	root string
	call *wire.Caller
}

// New returns a client for the server at baseURL. Surrounding space and
// trailing slashes are ignored; an empty baseURL is DefaultBaseURL. apiKey
// may be empty: local servers usually run without one. A nil hc gets a
// client with DefaultTimeout.
func New(baseURL, apiKey string, hc *http.Client) *Client {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	if hc == nil {
		hc = &http.Client{Timeout: DefaultTimeout}
	}
	key := strings.TrimSpace(apiKey)
	c := &Client{
		base: base,
		root: strings.TrimSuffix(base, "/v1"),
		call: &wire.Caller{Backend: backend, HTTP: hc, Key: key},
	}
	if key != "" {
		c.call.Auth = func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) }
	}
	return c
}

// BaseURL is the normalised base URL the client sends requests under.
func (c *Client) BaseURL() string { return c.base }

// Models lists the model ids the server reports at GET {base}/models. It is
// what `models check` uses to see whether the server is up and the
// configured models are loaded.
func (c *Client) Models(ctx context.Context) ([]string, error) {
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.call.Do(ctx, http.MethodGet, c.base+"/models", nil, &resp); err != nil {
		return nil, hint404(err)
	}
	out := make([]string, 0, len(resp.Data))
	for _, m := range resp.Data {
		if m.ID != "" {
			out = append(out, m.ID)
		}
	}
	return out, nil
}

// hint404 adds the most common cause of a 404 from an OpenAI-compatible
// server: a base URL without the /v1 the server expects.
func hint404(err error) error {
	var e *model.Error
	if errors.As(err, &e) && e.Kind == model.KindUnsupported && e.Status == http.StatusNotFound {
		e.Message += " (is the endpoint offered, and does the base URL end in /v1 where the server expects it?)"
	}
	return err
}

// resolve turns an endpoint path into a URL: a full URL stays as it is, a
// path that starts with "/" is taken from the server's root, and any other
// path is appended to the base URL.
func (c *Client) resolve(path string) string {
	base, err := url.Parse(c.base + "/")
	if err != nil {
		return c.base + "/" + strings.TrimLeft(path, "/")
	}
	ref, err := url.Parse(path)
	if err != nil {
		return c.base + "/" + strings.TrimLeft(path, "/")
	}
	return base.ResolveReference(ref).String()
}

// usage is the token count an OpenAI-compatible server reports.
type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}
