package wire

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/model"
)

func TestKindForStatus(t *testing.T) {
	tests := []struct {
		status int
		want   model.ErrKind
	}{
		{401, model.KindAuth},
		{403, model.KindAuth},
		{402, model.KindQuota},
		{404, model.KindUnsupported},
		{429, model.KindThrottled},
		{408, model.KindUnavailable},
		{400, model.KindRequest},
		{422, model.KindRequest},
		{500, model.KindUnavailable},
		{503, model.KindUnavailable},
		{529, model.KindUnavailable},
		{302, model.KindBadResponse},
	}
	for _, tc := range tests {
		if got := KindForStatus(tc.status); got != tc.want {
			t.Errorf("KindForStatus(%d) = %s, want %s", tc.status, got, tc.want)
		}
	}
}

func TestExcerptFindsTheMessageWhereverTheServerPutIt(t *testing.T) {
	tests := []struct {
		name, body string
		status     int
		want       string
	}{
		{"openai and llama.cpp", `{"error":{"message":"model not loaded","type":"invalid_request_error"}}`, 400, "model not loaded"},
		{"with the parameter", `{"error":{"message":"must not be empty","param":"input"}}`, 400, "input: must not be empty"},
		{"ollama and tei", `{"error":"no such model","error_type":"Validation"}`, 404, "no such model"},
		{"vllm", `{"object":"error","message":"context too long"}`, 400, "context too long"},
		{"fastapi detail", `{"detail":[{"loc":["body"],"msg":"field required"}]}`, 422, `[{"loc":["body"],"msg":"field required"}]`},
		{"plain text", "upstream connect error", 502, "upstream connect error"},
		{"empty body", "", 503, "Service Unavailable"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Excerpt([]byte(tc.body), tc.status); got != tc.want {
				t.Errorf("Excerpt = %q, want %q", got, tc.want)
			}
		})
	}
	long := Excerpt([]byte("<html>"+strings.Repeat("ä", 1000)+"</html>"), 502)
	if len(long) > maxExcerpt+len("…") || !strings.HasSuffix(long, "…") {
		t.Errorf("a long body is cut to %d bytes with a mark, got %d bytes", maxExcerpt, len(long))
	}
	if !strings.HasPrefix(long, "<html>") || strings.ContainsRune(long, '�') {
		t.Error("the cut must keep whole characters")
	}
}

func TestRedactBlanksTheKey(t *testing.T) {
	if got := Redact("invalid key sk-secret-123456", "sk-secret-123456"); strings.Contains(got, "sk-secret") {
		t.Errorf("Redact kept the key: %q", got)
	}
	if got := Redact("no key here", "short"); got != "no key here" {
		t.Errorf("a short key must not be searched for, got %q", got)
	}
}

func TestDoTranslatesFailures(t *testing.T) {
	const key = "sk-test-0123456789"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/echo-key":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key ` + key + `"}}`))
		case "/garbage":
			_, _ = w.Write([]byte(`{"data":`))
		case "/huge":
			_, _ = w.Write([]byte(`"`))
			_, _ = w.Write([]byte(strings.Repeat("x", MaxBody)))
			_, _ = w.Write([]byte(`"`))
		case "/ok":
			_, _ = w.Write([]byte(`{"v":1}`))
		}
	}))
	defer srv.Close()
	c := &Caller{Backend: "test", HTTP: srv.Client(), Key: key, Auth: func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) }}
	ctx := context.Background()

	err := c.Do(ctx, http.MethodPost, srv.URL+"/echo-key", map[string]int{"a": 1}, nil)
	var e *model.Error
	if !errors.As(err, &e) || e.Kind != model.KindAuth || e.Status != 401 {
		t.Fatalf("err = %v, want auth with status 401", err)
	}
	if strings.Contains(err.Error(), key) {
		t.Errorf("the key leaked into the error: %v", err)
	}

	if err := c.Do(ctx, http.MethodGet, srv.URL+"/garbage", nil, &struct{}{}); model.KindOf(err) != model.KindBadResponse {
		t.Errorf("undecodable body: err = %v, want bad_response", err)
	}
	if err := c.Do(ctx, http.MethodGet, srv.URL+"/huge", nil, new(string)); model.KindOf(err) != model.KindBadResponse {
		t.Errorf("oversized body: err = %v, want bad_response", err)
	}
	var out struct{ V int }
	if err := c.Do(ctx, http.MethodGet, srv.URL+"/ok", nil, &out); err != nil || out.V != 1 {
		t.Errorf("ok: err = %v, out = %+v", err, out)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	err = c.Do(cancelled, http.MethodGet, srv.URL+"/ok", nil, nil)
	if model.KindOf(err) != model.KindUnavailable || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v, want unavailable wrapping context.Canceled", err)
	}

	srv.Close()
	if err := c.Do(ctx, http.MethodGet, srv.URL+"/ok", nil, nil); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("closed server: err = %v, want unavailable", err)
	}
}
