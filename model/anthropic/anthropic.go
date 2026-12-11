// Package anthropic is a Drafter on the Anthropic Messages API, through the
// official Go SDK. It is the hosted fallback for Optimizer priority-2
// drafting when a local model's German does not pass editorial review.
//
// One request yields all N candidates: the model is asked for a JSON array
// of N strings, which it can make varied on purpose, where N separate
// requests would each think from scratch. The request streams, because the
// token limit is high (thinking shares it), and the SDK refuses long
// non-streaming requests.
//
// The caller passes the key. This package reads no environment: the SDK's
// own environment defaults (ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL, profiles)
// are switched off.
package anthropic

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/KLIXPERT-io/interlink/model"
	"github.com/KLIXPERT-io/interlink/model/internal/wire"
)

const (
	// DefaultBaseURL is the Anthropic API's origin.
	DefaultBaseURL = "https://api.anthropic.com"
	// DefaultModel is the drafting model; the model id is a config value.
	DefaultModel = "claude-opus-5-5"
	// DefaultMaxTokens bounds one request. Thinking is always on for Claude
	// Opus 5.5 and its tokens count against this limit, so it is set far
	// above what N short sentences need.
	DefaultMaxTokens = 16000
	// DefaultMaxRetries is how often the SDK retries a request that failed
	// with a connection error, 408, 409, 429 or 5xx (an overloaded API
	// included) before giving up.
	DefaultMaxRetries = 2
)

const backend = "anthropic"

// Client is a connection to the Anthropic API. It is safe for concurrent use.
type Client struct {
	sdk sdk.Client
	key string
	// MaxRetries is passed to the SDK with every request; New sets
	// DefaultMaxRetries. Zero makes one attempt.
	MaxRetries int
}

// New returns a client. An empty baseURL is DefaultBaseURL; a trailing /v1
// is dropped, because the SDK adds it to every path. A nil hc uses the SDK's
// default HTTP client.
func New(apiKey, baseURL string, hc *http.Client) *Client {
	key := strings.TrimSpace(apiKey)
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	base = strings.TrimSuffix(base, "/v1")
	if base == "" {
		base = DefaultBaseURL
	}
	opts := []option.RequestOption{
		option.WithoutEnvironmentDefaults(),
		option.WithBaseURL(base),
		option.WithAPIKey(key),
	}
	if hc != nil {
		opts = append(opts, option.WithHTTPClient(hc))
	}
	return &Client{sdk: sdk.NewClient(opts...), key: key, MaxRetries: DefaultMaxRetries}
}

// Drafter is a Claude model that writes candidates.
type Drafter struct {
	c     *Client
	model string
	// MaxTokens bounds one request, thinking included; New sets
	// DefaultMaxTokens. DraftRequest.MaxTokens bounds one candidate of a
	// local model and does not apply here: the thinking that comes before
	// the candidates needs far more.
	MaxTokens int64
	// Effort is the output effort ("low", "medium", "high", "xhigh", "max");
	// empty leaves the model's default (medium for Claude Opus 5.5).
	Effort string

	mu    sync.Mutex
	usage model.Usage
}

var (
	_ model.Drafter = (*Drafter)(nil)
	_ model.Metered = (*Drafter)(nil)
)

// Drafter returns the model with the given id; empty is DefaultModel.
func (c *Client) Drafter(model string) *Drafter {
	if strings.TrimSpace(model) == "" {
		model = DefaultModel
	}
	return &Drafter{c: c, model: model, MaxTokens: DefaultMaxTokens}
}

// ID is "anthropic:" and the model id.
func (d *Drafter) ID() string { return backend + ":" + d.model }

// Usage is the tokens the calls so far used, cache reads and writes counted
// as input. The API reports no price, so CostUSD stays 0.
func (d *Drafter) Usage() model.Usage {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.usage
}

// Draft asks for req.N candidates (at least one) in one request and returns
// the distinct ones it can read from the answer, at most N.
//
// A refusal is an error of kind request naming the refusal category: what
// was written before the refusal is not trusted. An answer cut off at the
// token limit keeps the candidates completed before the cut; if there are
// none, that is an error of kind bad_response.
func (d *Drafter) Draft(ctx context.Context, req model.DraftRequest) ([]string, error) {
	if d.c.key == "" {
		return nil, d.fail(model.KindAuth, 0, "no Anthropic API key", nil)
	}
	n := max(req.N, 1)
	system := strings.TrimSpace(req.System)
	if system != "" {
		system += "\n\n"
	}
	system += fmt.Sprintf("Answer with a JSON array of %d strings and nothing else: "+
		"one complete candidate per string, each different from the others. No numbering, no comments, no code fence.", n)

	params := sdk.MessageNewParams{
		Model:     d.model,
		MaxTokens: d.maxTokens(),
		System:    []sdk.TextBlockParam{{Text: system}},
		Messages: []sdk.MessageParam{
			sdk.NewUserMessage(sdk.NewTextBlock(req.Prompt)),
		},
	}
	if d.Effort != "" {
		params.OutputConfig = sdk.OutputConfigParam{Effort: sdk.OutputConfigEffort(d.Effort)}
	}

	stream := d.c.sdk.Messages.NewStreaming(ctx, params, option.WithMaxRetries(max(d.c.MaxRetries, 0)))
	defer func() { _ = stream.Close() }()
	var msg sdk.Message
	for stream.Next() {
		if err := msg.Accumulate(stream.Current()); err != nil {
			return nil, d.fail(model.KindBadResponse, 0, "stream out of order: "+err.Error(), err)
		}
	}
	if err := stream.Err(); err != nil {
		return nil, d.translate(ctx, err)
	}

	d.mu.Lock()
	d.usage.InputTokens += int(msg.Usage.InputTokens + msg.Usage.CacheCreationInputTokens + msg.Usage.CacheReadInputTokens)
	d.usage.OutputTokens += int(msg.Usage.OutputTokens)
	d.mu.Unlock()

	if msg.StopReason == sdk.StopReasonRefusal {
		what := "the model declined to draft"
		if c := string(msg.StopDetails.Category); c != "" {
			what += " (category " + c + ")"
		}
		if e := strings.TrimSpace(msg.StopDetails.Explanation); e != "" {
			what += ": " + e
		}
		return nil, d.fail(model.KindRequest, 0, what, nil)
	}

	var text strings.Builder
	for _, b := range msg.Content {
		if b.Type == "text" {
			text.WriteString(b.Text)
		}
	}
	cands, viaJSON := parse(text.String(), n)
	if msg.StopReason == sdk.StopReasonMaxTokens && !viaJSON && len(cands) > 0 {
		cands = cands[:len(cands)-1] // the last list item may be cut off mid-sentence
	}
	if len(cands) == 0 {
		switch {
		case msg.StopReason == sdk.StopReasonMaxTokens:
			return nil, d.fail(model.KindBadResponse, 0, fmt.Sprintf(
				"the answer reached max_tokens (%d) before a single candidate was complete; raise MaxTokens or lower Effort", d.maxTokens()), nil)
		case strings.TrimSpace(text.String()) != "" && strings.TrimSpace(text.String()) != "[]":
			return nil, d.fail(model.KindBadResponse, 0, "the answer is neither a JSON array of strings nor a numbered list: "+
				wire.Cut(strings.TrimSpace(text.String()), 200), nil)
		}
	}
	return cands, nil
}

func (d *Drafter) maxTokens() int64 {
	if d.MaxTokens <= 0 {
		return DefaultMaxTokens
	}
	return d.MaxTokens
}

func (d *Drafter) fail(kind model.ErrKind, status int, msg string, err error) *model.Error {
	return &model.Error{Kind: kind, Backend: backend, Status: status, Message: wire.Redact(msg, d.c.key), Err: err}
}

// translate maps an SDK failure onto the error kinds, the same way the HTTP
// backends do. An error event inside a stream arrives with the stream's 200
// status; there the error type says what happened.
func (d *Drafter) translate(ctx context.Context, err error) error {
	var ae *sdk.Error
	if errors.As(err, &ae) {
		msg := strings.TrimSpace(ae.Message)
		if msg == "" {
			msg = wire.Excerpt([]byte(ae.RawJSON()), ae.StatusCode)
		}
		msg = wire.Cut(msg, 300)
		if ae.StatusCode >= 400 {
			return d.fail(wire.KindForStatus(ae.StatusCode), ae.StatusCode, msg, err)
		}
		return d.fail(kindForType(string(ae.Type())), 0, msg, err)
	}
	if cerr := ctx.Err(); cerr != nil {
		if errors.Is(cerr, context.DeadlineExceeded) {
			return d.fail(model.KindUnavailable, 0, "request timed out", err)
		}
		return d.fail(model.KindUnavailable, 0, "request cancelled", err)
	}
	var ne net.Error
	if errors.As(err, &ne) {
		if ne.Timeout() {
			return d.fail(model.KindUnavailable, 0, "request timed out", err)
		}
		return d.fail(model.KindUnavailable, 0, "cannot reach the API: "+err.Error(), err)
	}
	return d.fail(model.KindBadResponse, 0, "unreadable answer: "+wire.Cut(err.Error(), 300), err)
}

// kindForType maps the API's error type, for errors that carry no HTTP
// status of their own.
func kindForType(t string) model.ErrKind {
	switch t {
	case "authentication_error", "permission_error":
		return model.KindAuth
	case "billing_error":
		return model.KindQuota
	case "not_found_error":
		return model.KindUnsupported
	case "rate_limit_error":
		return model.KindThrottled
	case "invalid_request_error":
		return model.KindRequest
	default: // overloaded_error, api_error, timeout_error and anything new
		return model.KindUnavailable
	}
}
