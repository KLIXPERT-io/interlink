// Package aigateway is a Decider on the Vercel AI Gateway Decisions API
// (POST /v1/decisions), which serves decision models such as Jev
// (typesafe-ai/jev). A decision model returns a calibrated probability per
// yes/no question and writes no text, so it cannot invent an anchor: the
// property the judge needs.
//
// The wire types follow text-cli's internal/aigateway client. Unlike that
// client, this package reads no environment and no config file: the caller
// passes the key.
package aigateway

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KLIXPERT-io/interlink/model"
	"github.com/KLIXPERT-io/interlink/model/internal/wire"
)

const (
	// DefaultBaseURL is the gateway's origin, without the /v1 the endpoint
	// path carries.
	DefaultBaseURL = "https://ai-gateway.vercel.sh"
	// DefaultModel is Jev, the decision model the plan compares against the
	// local deciders.
	DefaultModel = "typesafe-ai/jev"
	// DefaultTimeout bounds one call when the caller passes no *http.Client.
	// A decision model answers in well under a second; the margin is for the
	// gateway's routing and a cold region.
	DefaultTimeout = 30 * time.Second
)

const backend = "aigateway"

// Client is a gateway connection. It is safe for concurrent use.
type Client struct {
	base string
	call *wire.Caller
}

// New returns a client. An empty baseURL is DefaultBaseURL. A trailing /v1
// is dropped: the dashboard shows the OpenAI-compatible base URL with it,
// people paste that, and /v1/v1/decisions would be a 404 nobody could
// explain. A nil hc gets a client with DefaultTimeout.
func New(apiKey, baseURL string, hc *http.Client) *Client {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	base = strings.TrimSuffix(base, "/v1")
	if base == "" {
		base = DefaultBaseURL
	}
	if hc == nil {
		hc = &http.Client{Timeout: DefaultTimeout}
	}
	key := strings.TrimSpace(apiKey)
	return &Client{
		base: base,
		call: &wire.Caller{
			Backend: backend,
			HTTP:    hc,
			Key:     key,
			Auth:    func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) },
		},
	}
}

// BaseURL is the normalised origin the client sends requests to.
func (c *Client) BaseURL() string { return c.base }

// Decider is a decision model behind the gateway.
type Decider struct {
	c     *Client
	model string

	mu    sync.Mutex
	usage model.Usage
}

var (
	_ model.Decider = (*Decider)(nil)
	_ model.Metered = (*Decider)(nil)
)

// Decider returns the decision model with the given id; empty is
// DefaultModel.
func (c *Client) Decider(model string) *Decider {
	if strings.TrimSpace(model) == "" {
		model = DefaultModel
	}
	return &Decider{c: c, model: model}
}

// ID is "aigateway:" and the model id.
func (d *Decider) ID() string { return backend + ":" + d.model }

// Usage is what the calls so far were billed: tokens and US dollars.
func (d *Decider) Usage() model.Usage {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.usage
}

// questionPredicate is the yes/no question type: the answer is the
// probability that the answer is yes.
const questionPredicate = "predicate"

// answerRefusal is the answer type of a question the model declined.
const answerRefusal = "refusal"

type question struct {
	Type         string `json:"type"`
	Name         string `json:"name,omitempty"`
	Instructions string `json:"instructions"`
}

type decideRequest struct {
	Model     string     `json:"model"`
	Input     string     `json:"input"`
	Questions []question `json:"questions"`
}

type answer struct {
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Probability *float64 `json:"probability,omitempty"`
}

type decideResponse struct {
	Model   string   `json:"model"`
	Answers []answer `json:"answers"`
	Usage   struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	ProviderMetadata struct {
		Gateway struct {
			// Cost is a decimal string in US dollars: a float on the wire
			// would round a sub-cent amount.
			Cost string `json:"cost"`
		} `json:"gateway"`
	} `json:"provider_metadata"`
}

// cost is what the call cost in US dollars, or 0 when the gateway did not
// say or said something that is not a cost.
func (r *decideResponse) cost() float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(r.ProviderMetadata.Gateway.Cost), 64)
	if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// Decide asks every question in one request. A question the model declined
// (a refusal answer) is NaN. Answers are matched to questions by name, so
// the gateway's order does not matter; questions without a unique name get
// one ("q1", "q2" …) for the request.
func (d *Decider) Decide(ctx context.Context, input string, questions []model.Question) ([]float64, error) {
	if d.c.call.Key == "" {
		return nil, d.c.call.Fail(model.KindAuth, "no Vercel AI Gateway API key")
	}
	if len(questions) == 0 {
		return []float64{}, nil
	}
	names := make([]string, len(questions))
	used := map[string]bool{}
	for i, q := range questions {
		if q.Name == "" || used[q.Name] {
			continue
		}
		names[i], used[q.Name] = q.Name, true
	}
	for i := range names {
		if names[i] != "" {
			continue
		}
		for n := i + 1; ; n++ {
			if name := fmt.Sprintf("q%d", n); !used[name] {
				names[i], used[name] = name, true
				break
			}
		}
	}

	req := decideRequest{Model: d.model, Input: input, Questions: make([]question, len(questions))}
	for i, q := range questions {
		req.Questions[i] = question{Type: questionPredicate, Name: names[i], Instructions: q.Text}
	}
	var resp decideResponse
	if err := d.c.call.Do(ctx, http.MethodPost, d.c.base+"/v1/decisions", req, &resp); err != nil {
		var e *model.Error
		if errors.As(err, &e) && e.Status == http.StatusNotFound {
			e.Message += " (check the model id; decision models are listed at " + DefaultBaseURL + "/v1/models)"
		}
		return nil, err
	}
	d.mu.Lock()
	d.usage.InputTokens += resp.Usage.InputTokens
	d.usage.OutputTokens += resp.Usage.OutputTokens
	d.usage.CostUSD += resp.cost()
	d.mu.Unlock()

	return d.read(resp.Answers, names)
}

func (d *Decider) read(answers []answer, names []string) ([]float64, error) {
	bad := func(format string, args ...any) error {
		return d.c.call.Fail(model.KindBadResponse, fmt.Sprintf(format, args...))
	}
	if len(answers) != len(names) {
		return nil, bad("%d answers for %d questions", len(answers), len(names))
	}
	byName := make(map[string]answer, len(answers))
	for _, a := range answers {
		if _, dup := byName[a.Name]; dup || a.Name == "" {
			byName = nil // fall back to the order of the answers
			break
		}
		byName[a.Name] = a
	}
	out := make([]float64, len(names))
	for i, name := range names {
		a := answers[i]
		if byName != nil {
			var ok bool
			if a, ok = byName[name]; !ok {
				return nil, bad("no answer for question %q", name)
			}
		}
		switch {
		case a.Type == answerRefusal:
			out[i] = math.NaN()
		case a.Probability == nil:
			return nil, bad("answer to %q of type %q has no probability", name, a.Type)
		case *a.Probability < 0 || *a.Probability > 1:
			return nil, bad("probability %v for %q is outside [0, 1]", *a.Probability, name)
		default:
			out[i] = *a.Probability
		}
	}
	return out, nil
}
