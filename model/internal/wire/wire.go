// Package wire is the JSON-over-HTTP transport the model backends share: one
// place that bounds what is read, turns every failure into a *model.Error of
// the right kind, and keeps the API key out of every message.
package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/KLIXPERT-io/interlink/model"
)

// MaxBody bounds how much of one response is read. A model server answers in
// kilobytes; an embedding batch of 64 long vectors stays far below this. More
// than that is a misbehaving server, not a large answer.
const MaxBody = 16 << 20

// maxExcerpt bounds the server's own words quoted in an error. An HTML error
// page from a proxy carries nothing the status does not; the start of a JSON
// message carries what matters.
const maxExcerpt = 300

// Caller sends JSON requests for one backend.
type Caller struct {
	// Backend names the backend in errors: "openaicompat", "aigateway".
	Backend string
	HTTP    *http.Client
	// Key is the API key. It is sent by Auth and blanked out of every error
	// message, in case a server echoes it back.
	Key string
	// Auth sets the credential on a request. Nil sends none.
	Auth func(*http.Request)
}

// Do sends in (nil for no body) with method to url and decodes the 2xx
// answer into out (nil to discard it). Every failure is a *model.Error.
func (c *Caller) Do(ctx context.Context, method, url string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return c.fail(model.KindRequest, 0, "encode request: "+err.Error(), err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return c.fail(model.KindRequest, 0, "build request: "+err.Error(), err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.Auth != nil {
		c.Auth(req)
	}

	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return c.transport(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil {
		return c.transport(ctx, err)
	}
	if len(raw) > MaxBody {
		return c.fail(model.KindBadResponse, resp.StatusCode, fmt.Sprintf("response larger than %d MiB", MaxBody>>20), nil)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		kind := KindForStatus(resp.StatusCode)
		return c.fail(kind, resp.StatusCode, Excerpt(raw, resp.StatusCode), nil)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return c.fail(model.KindBadResponse, resp.StatusCode, "undecodable response: "+err.Error(), err)
	}
	return nil
}

// Fail builds an error of this backend with the key blanked out.
func (c *Caller) Fail(kind model.ErrKind, msg string) *model.Error {
	return c.fail(kind, 0, msg, nil)
}

func (c *Caller) fail(kind model.ErrKind, status int, msg string, err error) *model.Error {
	return &model.Error{Kind: kind, Backend: c.Backend, Status: status, Message: Redact(msg, c.Key), Err: err}
}

// transport classifies a failure that left no HTTP status: the caller's own
// cancellation, a timeout, or a server that cannot be reached. All three are
// unavailable; Err keeps the cause, so errors.Is(err, context.Canceled)
// still tells a cancellation apart.
func (c *Caller) transport(ctx context.Context, err error) *model.Error {
	if cerr := ctx.Err(); cerr != nil {
		if errors.Is(cerr, context.DeadlineExceeded) {
			return c.fail(model.KindUnavailable, 0, "request timed out", cerr)
		}
		return c.fail(model.KindUnavailable, 0, "request cancelled", cerr)
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return c.fail(model.KindUnavailable, 0, "request timed out", err)
	}
	return c.fail(model.KindUnavailable, 0, "cannot reach the server: "+err.Error(), err)
}

// KindForStatus maps an HTTP status onto the error kinds. 408 is a timeout,
// so it counts with the 5xx as unavailable; any other 4xx not named here is
// a request the server refused.
func KindForStatus(status int) model.ErrKind {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return model.KindAuth
	case status == http.StatusPaymentRequired:
		return model.KindQuota
	case status == http.StatusNotFound:
		return model.KindUnsupported
	case status == http.StatusTooManyRequests:
		return model.KindThrottled
	case status == http.StatusRequestTimeout, status >= 500:
		return model.KindUnavailable
	case status >= 400:
		return model.KindRequest
	default:
		return model.KindBadResponse
	}
}

// Excerpt is the server's error message, short. Servers disagree on where
// they put it: OpenAI and llama.cpp use {"error":{"message"}}, Ollama and TEI
// {"error":"…"}, vLLM and FastAPI {"message"} or {"detail"}. A body that is
// none of these is quoted raw, cut short; an empty one is the status text.
func Excerpt(raw []byte, status int) string {
	msg := messageOf(raw)
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return Cut(msg, maxExcerpt)
}

func messageOf(raw []byte) string {
	var env map[string]any
	if json.Unmarshal(raw, &env) != nil {
		return ""
	}
	switch e := env["error"].(type) {
	case string:
		return strings.TrimSpace(e)
	case map[string]any:
		if m, ok := e["message"].(string); ok && strings.TrimSpace(m) != "" {
			msg := strings.TrimSpace(m)
			if p, ok := e["param"].(string); ok && p != "" {
				msg = p + ": " + msg
			}
			return msg
		}
	}
	for _, k := range []string{"message", "detail"} {
		switch v := env[k].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case nil:
		default:
			if b, err := json.Marshal(v); err == nil {
				return string(b)
			}
		}
	}
	return ""
}

// Cut shortens s to at most n bytes on a rune boundary, marking the cut.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := n
	for i > 0 && !isRuneStart(s[i]) {
		i--
	}
	return s[:i] + "…"
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// Redact blanks the key out of s. Keys shorter than 8 bytes are not
// searched for: they would match ordinary words.
func Redact(s, key string) string {
	key = strings.TrimSpace(key)
	if len(key) < 8 {
		return s
	}
	return strings.ReplaceAll(s, key, "[redacted]")
}
