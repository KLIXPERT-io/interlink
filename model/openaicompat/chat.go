package openaicompat

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"github.com/KLIXPERT-io/interlink/model"
)

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type topLogprob struct {
	Token   string  `json:"token"`
	Logprob float64 `json:"logprob"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
		Logprobs     *struct {
			Content []struct {
				topLogprob
				TopLogprobs []topLogprob `json:"top_logprobs"`
			} `json:"content"`
		} `json:"logprobs"`
	} `json:"choices"`
	Usage *usage `json:"usage"`
}

// chat sends one chat completion. Extra fields override the ones set here,
// so a caller can reach a server's own knobs.
func (c *Client) chat(ctx context.Context, body map[string]any, extra map[string]any) (*chatResponse, error) {
	for k, v := range extra {
		body[k] = v
	}
	var resp chatResponse
	if err := c.call.Do(ctx, http.MethodPost, c.base+"/chat/completions", body, &resp); err != nil {
		return nil, hint404(err)
	}
	if len(resp.Choices) == 0 {
		return nil, c.call.Fail(model.KindBadResponse, "chat completion without choices")
	}
	return &resp, nil
}

// meter adds up the tokens a backend's responses report. Local servers cost
// nothing, so CostUSD stays 0; the token counts still say how much work a
// run was.
type meter struct {
	mu sync.Mutex
	u  model.Usage
}

func (m *meter) add(u *usage) {
	if u == nil {
		return
	}
	m.mu.Lock()
	m.u.InputTokens += u.PromptTokens
	m.u.OutputTokens += u.CompletionTokens
	m.mu.Unlock()
}

// Usage is the token count so far.
func (m *meter) Usage() model.Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.u
}

// stripThinking drops a leading <think>…</think> block, which reasoning
// models such as Qwen3 write before the answer when the server does not
// separate it out.
func stripThinking(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "<think>") {
		return s
	}
	end := strings.Index(t, "</think>")
	if end < 0 {
		return ""
	}
	return t[end+len("</think>"):]
}
