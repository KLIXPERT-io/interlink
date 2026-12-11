package openaicompat

import (
	"context"
	"strings"

	"github.com/KLIXPERT-io/interlink/model"
)

// DefaultDraftTokens bounds one candidate when the request does not. A
// priority-2 sentence is about 25 words; 400 tokens leave room for a model
// that writes a short preamble despite the instruction.
const DefaultDraftTokens = 400

// DefaultTemperature is the sampling temperature for drafts: enough variety
// that N requests give N different candidates, little enough that they stay
// on task.
const DefaultTemperature = 0.7

// Drafter writes candidates with a chat model, one request per candidate,
// because many OpenAI-compatible servers ignore the n parameter.
type Drafter struct {
	meter
	c     *Client
	model string
	// Temperature is the sampling temperature; New sets DefaultTemperature.
	Temperature float64
	// Extra fields are added to every request body and override the fields
	// this package sets, as for Decider.
	Extra map[string]any
}

var (
	_ model.Drafter = (*Drafter)(nil)
	_ model.Metered = (*Drafter)(nil)
)

// Drafter returns the chat model with the given name as a drafter.
func (c *Client) Drafter(model string) *Drafter {
	return &Drafter{c: c, model: model, Temperature: DefaultTemperature}
}

// ID is "openaicompat:" and the model name.
func (d *Drafter) ID() string { return backend + ":" + d.model }

// Draft makes req.N requests (at least one) and returns the distinct
// non-empty answers, trimmed, in the order they came. An answer cut off by
// the token limit is dropped: half a sentence is never a usable insertion.
// A leading <think> block is removed. Fewer than N candidates is not an
// error; a failed request is, and nothing is returned with it.
func (d *Drafter) Draft(ctx context.Context, req model.DraftRequest) ([]string, error) {
	n := max(req.N, 1)
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultDraftTokens
	}
	var msgs []chatMessage
	if strings.TrimSpace(req.System) != "" {
		msgs = append(msgs, chatMessage{Role: "system", Content: req.System})
	}
	msgs = append(msgs, chatMessage{Role: "user", Content: req.Prompt})

	var out []string
	seen := map[string]bool{}
	for range n {
		body := map[string]any{
			"model":       d.model,
			"messages":    msgs,
			"temperature": d.Temperature,
			"max_tokens":  maxTokens,
		}
		resp, err := d.c.chat(ctx, body, d.Extra)
		if err != nil {
			return nil, err
		}
		d.add(resp.Usage)
		choice := resp.Choices[0]
		if choice.FinishReason == "length" {
			continue
		}
		text := strings.TrimSpace(stripThinking(choice.Message.Content))
		if text == "" || seen[text] {
			continue
		}
		seen[text] = true
		out = append(out, text)
	}
	return out, nil
}
