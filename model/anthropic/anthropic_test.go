package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/model"
)

const testKey = "sk-ant-test-0123456789"

// sse writes a Messages API event stream: a thinking block, then the text in
// the given chunks, then the stop.
func sse(text []string, stopReason, stopDetails string, outputTokens int) string {
	var b strings.Builder
	event := func(name string, data any) {
		raw, _ := json.Marshal(data)
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", name, raw)
	}
	event("message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": []any{},
		"stop_reason": nil, "usage": map[string]any{"input_tokens": 50, "output_tokens": 1, "cache_read_input_tokens": 7},
	}})
	event("content_block_start", map[string]any{"type": "content_block_start", "index": 0,
		"content_block": map[string]any{"type": "thinking", "thinking": "", "signature": ""}})
	event("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0,
		"delta": map[string]any{"type": "thinking_delta", "thinking": "Drei Varianten …"}})
	event("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0,
		"delta": map[string]any{"type": "signature_delta", "signature": "sig"}})
	event("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
	event("ping", map[string]any{"type": "ping"})
	event("content_block_start", map[string]any{"type": "content_block_start", "index": 1,
		"content_block": map[string]any{"type": "text", "text": ""}})
	for _, chunk := range text {
		event("content_block_delta", map[string]any{"type": "content_block_delta", "index": 1,
			"delta": map[string]any{"type": "text_delta", "text": chunk}})
	}
	event("content_block_stop", map[string]any{"type": "content_block_stop", "index": 1})
	delta := map[string]any{"stop_reason": stopReason, "stop_sequence": nil}
	if stopDetails != "" {
		delta["stop_details"] = json.RawMessage(stopDetails)
	}
	event("message_delta", map[string]any{"type": "message_delta", "delta": delta, "usage": map[string]any{"output_tokens": outputTokens}})
	event("message_stop", map[string]any{"type": "message_stop"})
	return b.String()
}

type recorded struct {
	path, auth string
	body       map[string]any
}

func streamServer(t *testing.T, stream string, got *recorded) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if got != nil {
			got.path = r.URL.Path
			got.auth = r.Header.Get("Authorization") + " " + r.Header.Get("X-Api-Key")
			_ = json.Unmarshal(raw, &got.body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stream)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func drafter(url string) *Drafter {
	c := New(testKey, url, nil)
	c.MaxRetries = 0
	return c.Drafter("")
}

func TestDraftStreamsAndParsesTheCandidates(t *testing.T) {
	// The environment must not leak in: the SDK would read these by default.
	t.Setenv("ANTHROPIC_API_KEY", "env-key-must-not-be-used")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")

	text := []string{"```json\n[\"Ein Urlaub auf Sardinien", " lohnt sich.\", \"Zweiter Satz.\",", " \"Ein Urlaub auf Sardinien lohnt sich.\"]\n```"}
	var got recorded
	srv := streamServer(t, sse(text, "end_turn", "", 320), &got)
	d := drafter(srv.URL + "/v1/")

	cands, err := d.Draft(context.Background(), model.DraftRequest{System: "Du schreibst Sätze.", Prompt: "Schreib drei.", N: 3, MaxTokens: 400})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Ein Urlaub auf Sardinien lohnt sich.", "Zweiter Satz."}
	if !slices.Equal(cands, want) {
		t.Errorf("candidates = %q, want %q", cands, want)
	}
	if got.path != "/v1/messages" || !strings.Contains(got.auth, testKey) {
		t.Errorf("request to %q with %q, want /v1/messages with the passed key", got.path, got.auth)
	}
	b := got.body
	if b["model"] != DefaultModel || b["max_tokens"] != float64(DefaultMaxTokens) || b["stream"] != true {
		t.Errorf("body = %v", b)
	}
	if _, ok := b["thinking"]; ok {
		t.Errorf("thinking must be left unset on Claude Opus 5.5: %v", b["thinking"])
	}
	if _, ok := b["temperature"]; ok {
		t.Error("no temperature is sent")
	}
	system := fmt.Sprint(b["system"])
	if !strings.Contains(system, "Du schreibst Sätze.") || !strings.Contains(system, "JSON array of 3 strings") {
		t.Errorf("system = %s", system)
	}
	if u := d.Usage(); u.InputTokens != 57 || u.OutputTokens != 320 {
		t.Errorf("Usage = %+v, want input with cache reads and the final output count", u)
	}
	if d.ID() != "anthropic:claude-opus-5-5" {
		t.Errorf("ID = %q", d.ID())
	}
}

func TestDraftEffortIsSentWhenSet(t *testing.T) {
	var got recorded
	srv := streamServer(t, sse([]string{`["a"]`}, "end_turn", "", 5), &got)
	d := drafter(srv.URL)
	d.Effort = "low"
	if _, err := d.Draft(context.Background(), model.DraftRequest{Prompt: "p", N: 1}); err != nil {
		t.Fatal(err)
	}
	if oc, _ := got.body["output_config"].(map[string]any); oc["effort"] != "low" {
		t.Errorf("output_config = %v", got.body["output_config"])
	}
}

func TestDraftRefusalIsARequestErrorWithTheCategory(t *testing.T) {
	srv := streamServer(t, sse([]string{`["Ein`}, "refusal",
		`{"type":"refusal","category":"cyber","explanation":"not allowed"}`, 3), nil)
	_, err := drafter(srv.URL).Draft(context.Background(), model.DraftRequest{Prompt: "p", N: 3})
	var e *model.Error
	if !errors.As(err, &e) || e.Kind != model.KindRequest || !strings.Contains(e.Message, "cyber") {
		t.Fatalf("err = %v, want a request error naming the category", err)
	}
}

func TestDraftCutOffAtMaxTokensKeepsTheCompleteCandidates(t *testing.T) {
	srv := streamServer(t, sse([]string{`["Erster Satz.", "Zweiter Satz.", "Dritter S`}, "max_tokens", "", 16000), nil)
	cands, err := drafter(srv.URL).Draft(context.Background(), model.DraftRequest{Prompt: "p", N: 3})
	if err != nil || !slices.Equal(cands, []string{"Erster Satz.", "Zweiter Satz."}) {
		t.Errorf("got %q, %v; want the two complete candidates", cands, err)
	}

	srv = streamServer(t, sse([]string{"1. Erster Satz.\n2. Zweiter S"}, "max_tokens", "", 16000), nil)
	cands, err = drafter(srv.URL).Draft(context.Background(), model.DraftRequest{Prompt: "p", N: 3})
	if err != nil || !slices.Equal(cands, []string{"Erster Satz."}) {
		t.Errorf("list: got %q, %v; want the last item dropped", cands, err)
	}

	srv = streamServer(t, sse(nil, "max_tokens", "", 16000), nil)
	_, err = drafter(srv.URL).Draft(context.Background(), model.DraftRequest{Prompt: "p", N: 3})
	if model.KindOf(err) != model.KindBadResponse || !strings.Contains(err.Error(), "max_tokens") {
		t.Errorf("err = %v, want bad_response about max_tokens", err)
	}
}

func TestDraftUnreadableAnswerIsABadResponse(t *testing.T) {
	srv := streamServer(t, sse([]string{"Hier sind Ideen:\n\nIdee eins ist gut.\nIdee zwei auch."}, "end_turn", "", 10), nil)
	_, err := drafter(srv.URL).Draft(context.Background(), model.DraftRequest{Prompt: "p", N: 2})
	if model.KindOf(err) != model.KindBadResponse {
		t.Errorf("err = %v, want bad_response", err)
	}
}

func TestDraftRefusesWithoutAKeyBeforeAnyRequest(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "env-key-must-not-be-used")
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()
	_, err := New("", srv.URL, nil).Drafter("").Draft(context.Background(), model.DraftRequest{Prompt: "p"})
	if model.KindOf(err) != model.KindAuth || called {
		t.Errorf("err = %v, called = %v; want auth before any request", err, called)
	}
}

func TestSDKErrorsMapOntoErrorKinds(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		ctype  string
		want   model.ErrKind
	}{
		{"401", 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, "application/json", model.KindAuth},
		{"402", 402, `{"type":"error","error":{"type":"billing_error","message":"credit balance too low"}}`, "application/json", model.KindQuota},
		{"404", 404, `{"type":"error","error":{"type":"not_found_error","message":"model: claude-nope"}}`, "application/json", model.KindUnsupported},
		{"429", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, "application/json", model.KindThrottled},
		{"400", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: too large"}}`, "application/json", model.KindRequest},
		{"529", 529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, "application/json", model.KindUnavailable},
		{"error event mid-stream", 200, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n", "text/event-stream", model.KindUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.ctype)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			_, err := drafter(srv.URL).Draft(context.Background(), model.DraftRequest{Prompt: "p"})
			var e *model.Error
			if !errors.As(err, &e) || e.Kind != tc.want || e.Backend != "anthropic" {
				t.Fatalf("err = %v, want %s", err, tc.want)
			}
			if tc.status >= 400 && e.Status != tc.status {
				t.Errorf("status = %d, want %d", e.Status, tc.status)
			}
			if tc.status < 400 && e.Status != 0 {
				t.Errorf("an error inside a 200 stream must not claim HTTP %d", e.Status)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Errorf("the key leaked: %v", err)
			}
		})
	}
}

func TestAnUnreachableAPIIsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	_, err := drafter(url).Draft(context.Background(), model.DraftRequest{Prompt: "p"})
	if model.KindOf(err) != model.KindUnavailable {
		t.Errorf("err = %v, want unavailable", err)
	}
}
