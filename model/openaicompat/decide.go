package openaicompat

import (
	"context"
	"math"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/KLIXPERT-io/interlink/model"
)

// decideSystem frames every yes/no question. The answer is one token, and
// the probability is read from that token's log-probabilities, so the
// prompt's only job is to make "yes" and "no" the likely first tokens.
const decideSystem = "You check internal links on a website. You are given a text and one question about it. " +
	"Answer the question with exactly one word, yes or no, in lower case, and nothing else."

// decidePrompt versions decideSystem and the question layout in ID: a new
// wording gives new answers, so it must not reuse cached ones.
const decidePrompt = "yesno-v1"

// Decider answers yes/no questions with a chat model, one request per
// question, reading P(yes) from the log-probabilities of the first answer
// token.
type Decider struct {
	meter
	c     *Client
	model string
	// Extra fields are added to every request body and override the fields
	// this package sets. Use it for a server's own switches, for example
	// {"chat_template_kwargs": {"enable_thinking": false}} for a Qwen3 model
	// on llama.cpp or vLLM: a model that starts its answer with <think> has
	// no yes or no in its first token, and every answer would be NaN.
	Extra map[string]any

	missing atomic.Bool
}

var (
	_ model.Decider = (*Decider)(nil)
	_ model.Metered = (*Decider)(nil)
)

// Decider returns the chat model with the given name as a yes/no decider.
func (c *Client) Decider(model string) *Decider {
	return &Decider{c: c, model: model}
}

// ID is "openaicompat:", the model name and the prompt version.
func (d *Decider) ID() string { return backend + ":" + d.model + "#" + decidePrompt }

// LogprobsMissing reports whether any answer so far came without
// log-probabilities, so its probability was read from the answer text as 1
// (yes) or 0 (no). Such answers carry no confidence: the thresholds between
// 0 and 1 stop meaning anything, and the caller should warn and look for a
// server version or flag that returns logprobs.
func (d *Decider) LogprobsMissing() bool { return d.missing.Load() }

// Decide asks each question in its own request, in order. The probability
// of yes is the yes mass over the yes and no mass among the top tokens; a
// question whose top tokens hold neither comes back as NaN.
func (d *Decider) Decide(ctx context.Context, input string, questions []model.Question) ([]float64, error) {
	out := make([]float64, 0, len(questions))
	for _, q := range questions {
		user := input + "\n\nQuestion: " + q.Text + "\nAnswer yes or no."
		body := map[string]any{
			"model": d.model,
			"messages": []chatMessage{
				{Role: "system", Content: decideSystem},
				{Role: "user", Content: user},
			},
			"temperature":  0,
			"max_tokens":   1,
			"logprobs":     true,
			"top_logprobs": 10,
		}
		resp, err := d.c.chat(ctx, body, d.Extra)
		if err != nil {
			return nil, err
		}
		d.add(resp.Usage)
		out = append(out, d.read(resp))
	}
	return out, nil
}

func (d *Decider) read(resp *chatResponse) float64 {
	choice := resp.Choices[0]
	if lp := choice.Logprobs; lp != nil && len(lp.Content) > 0 {
		first := lp.Content[0]
		tops := first.TopLogprobs
		if len(tops) == 0 {
			tops = []topLogprob{first.topLogprob}
		}
		return yesShare(tops)
	}
	d.missing.Store(true)
	switch answer(stripThinking(choice.Message.Content)) {
	case "yes":
		return 1
	case "no":
		return 0
	}
	return math.NaN()
}

// yesShare is P(yes) given yes or no: the probability mass of the tokens
// that read as yes, over the mass of those that read as yes or no. Several
// tokens can read as yes ("yes", " yes", "Yes", "ja"); their masses add up.
func yesShare(tops []topLogprob) float64 {
	var yes, no float64
	for _, t := range tops {
		switch answer(t.Token) {
		case "yes":
			yes += math.Exp(t.Logprob)
		case "no":
			no += math.Exp(t.Logprob)
		}
	}
	if yes+no == 0 {
		return math.NaN()
	}
	return yes / (yes + no)
}

// answer folds a token or an answer text to "yes", "no" or "". It drops the
// word-start markers tokenizers print (SentencePiece "▁", byte-level BPE
// "Ġ"), surrounding space and punctuation, and case. German "ja" and "nein"
// count, because a model reading German text sometimes answers in German.
func answer(s string) string {
	s = strings.TrimFunc(s, func(r rune) bool {
		return r == '▁' || r == 'Ġ' || unicode.IsSpace(r) || unicode.IsPunct(r)
	})
	switch strings.ToLower(s) {
	case "yes", "ja":
		return "yes"
	case "no", "nein":
		return "no"
	}
	return ""
}
