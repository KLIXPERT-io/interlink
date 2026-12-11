// Package model defines the four questions the engine asks models, as
// provider-neutral interfaces. The backends live in the subpackages:
// openaicompat (llama.cpp, Ollama, vLLM, TEI), aigateway (Jev through the
// Vercel AI Gateway Decisions API) and anthropic (hosted drafting).
//
// Models never choose a phrase or a URL. The reranker and the decider only
// score a phrase the matcher already found, and every draft is checked by
// code (package draft) and reviewed by a person.
//
// The backends are the only part of interlink that does network I/O. Each
// takes its *http.Client from the caller, so proxies, timeouts and test
// transports stay the caller's choice.
package model

import (
	"context"
	"errors"
	"fmt"
)

// Embedder turns texts into vectors, one per text, in input order.
type Embedder interface {
	ID() string
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// Reranker scores how well each document answers the query. Scores are in
// [0, 1], one per document, in input order.
type Reranker interface {
	ID() string
	Rerank(ctx context.Context, query string, docs []string) ([]float64, error)
}

// Question is one yes/no question asked about an input.
type Question struct {
	// Name identifies the question in results and cache keys.
	Name string `json:"name"`
	// Text is the question itself, answerable with yes or no.
	Text string `json:"text"`
}

// Decider answers yes/no questions about an input with the probability that
// the answer is yes, one per question, in question order. A question the
// model declined to answer comes back as NaN, not as an error, so one refusal
// sends its candidate to review instead of failing the whole cycle.
type Decider interface {
	ID() string
	Decide(ctx context.Context, input string, questions []Question) ([]float64, error)
}

// DraftRequest asks for short pieces of text.
type DraftRequest struct {
	// System is the instruction that frames every candidate.
	System string `json:"system"`
	// Prompt is the task with its material.
	Prompt string `json:"prompt"`
	// N is how many candidates to return.
	N int `json:"n"`
	// MaxTokens bounds one candidate.
	MaxTokens int `json:"max_tokens,omitempty"`
}

// Drafter writes text: Optimizer priority-2 sentences and anchor paraphrases.
// It returns up to N candidates; fewer is not an error.
type Drafter interface {
	ID() string
	Draft(ctx context.Context, req DraftRequest) ([]string, error)
}

// Usage is what a backend reports a call cost, when it reports it.
type Usage struct {
	InputTokens  int     `json:"input_tokens,omitempty"`
	OutputTokens int     `json:"output_tokens,omitempty"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
}

// Metered is implemented by backends that count what they used.
type Metered interface {
	Usage() Usage
}

// ErrKind classifies a backend error, so the caller can map it to its own
// error codes without parsing messages.
type ErrKind string

// The kinds of backend error.
const (
	// KindAuth: the key is missing, wrong or not allowed to use the model.
	KindAuth ErrKind = "auth"
	// KindUnavailable: the server could not be reached, timed out or
	// answered 5xx. Worth retrying later.
	KindUnavailable ErrKind = "unavailable"
	// KindThrottled: the server asked to slow down (429).
	KindThrottled ErrKind = "throttled"
	// KindUnsupported: the server does not offer this endpoint or model.
	KindUnsupported ErrKind = "unsupported"
	// KindBadResponse: the server answered with something unusable.
	KindBadResponse ErrKind = "bad_response"
	// KindRequest: the server refused the request as invalid (4xx).
	KindRequest ErrKind = "request"
	// KindQuota: the account has no credit left (402).
	KindQuota ErrKind = "quota"
)

// Error is a backend failure.
type Error struct {
	Kind    ErrKind
	Backend string
	// Status is the HTTP status, 0 when there was no response.
	Status  int
	Message string
	Err     error
}

func (e *Error) Error() string {
	msg := e.Backend + ": " + e.Message
	if e.Status != 0 {
		msg = fmt.Sprintf("%s (HTTP %d)", msg, e.Status)
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// KindOf returns the kind of a backend error, or "" for any other error.
func KindOf(err error) ErrKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}
