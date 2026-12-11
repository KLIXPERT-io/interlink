package aigateway

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KLIXPERT-io/interlink/model"
)

func TestNewNormalisesTheBaseURL(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", DefaultBaseURL},
		{"https://proxy.example/", "https://proxy.example"},
		{"https://ai-gateway.vercel.sh/v1", "https://ai-gateway.vercel.sh"},
		{"https://ai-gateway.vercel.sh/v1/", "https://ai-gateway.vercel.sh"},
	}
	for _, tc := range tests {
		if got := New("k", tc.in, nil).BaseURL(); got != tc.want {
			t.Errorf("New(%q).BaseURL() = %q, want %q", tc.in, got, tc.want)
		}
	}
	if id := New("k", "", nil).Decider("").ID(); id != "aigateway:"+DefaultModel {
		t.Errorf("default decider ID = %q", id)
	}
}

func TestDecideAsksAllQuestionsInOneRequest(t *testing.T) {
	var (
		calls   int
		path    string
		auth    string
		request decideRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&request)
		// answers out of order, one refused
		_, _ = w.Write([]byte(`{"model":"typesafe-ai/jev","answers":[
			{"type":"refusal","name":"fit"},
			{"type":"predicate","name":"q3","probability":0.25},
			{"type":"predicate","name":"expect","probability":0.91}],
			"usage":{"input_tokens":120,"output_tokens":0,"total_tokens":120},
			"provider_metadata":{"gateway":{"cost":"0.00000504","generationId":"gen_1"}}}`))
	}))
	defer srv.Close()

	d := New("vck_test", srv.URL+"/v1/", nil).Decider("typesafe-ai/jev")
	qs := []model.Question{
		{Name: "expect", Text: "Would a reader expect it?"},
		{Name: "fit", Text: "Does it fit?"},
		{Text: "Unnamed?"},
	}
	got, err := d.Decide(context.Background(), "Text: «Sardinien Urlaub»", qs)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || path != "/v1/decisions" || auth != "Bearer vck_test" {
		t.Errorf("%d calls to %s with %q, want one bearer call to /v1/decisions", calls, path, auth)
	}
	if request.Model != "typesafe-ai/jev" || request.Input != "Text: «Sardinien Urlaub»" || len(request.Questions) != 3 {
		t.Fatalf("request = %+v", request)
	}
	for i, q := range request.Questions {
		if q.Type != questionPredicate || q.Instructions != qs[i].Text {
			t.Errorf("question %d = %+v", i, q)
		}
	}
	if request.Questions[2].Name != "q3" {
		t.Errorf("an unnamed question gets a name, got %q", request.Questions[2].Name)
	}
	if got[0] != 0.91 || !math.IsNaN(got[1]) || got[2] != 0.25 {
		t.Errorf("answers = %v, want [0.91 NaN 0.25] in question order", got)
	}

	if _, err := d.Decide(context.Background(), "again", qs); err != nil {
		t.Fatal(err)
	}
	u := d.Usage()
	if u.InputTokens != 240 || math.Abs(u.CostUSD-0.00001008) > 1e-12 {
		t.Errorf("Usage = %+v, want two calls' tokens and cost", u)
	}
}

func TestDecideRefusesWithoutAKeyBeforeAnyRequest(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()
	_, err := New("  ", srv.URL, nil).Decider("").Decide(context.Background(), "x", []model.Question{{Text: "?"}})
	if model.KindOf(err) != model.KindAuth {
		t.Fatalf("err = %v, want auth", err)
	}
	if called {
		t.Error("a request was sent without a key")
	}
}

func TestDecideStatusesAndBadAnswers(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   model.ErrKind
	}{
		{"401", 401, `{"error":{"message":"invalid key"}}`, model.KindAuth},
		{"402", 402, `{"error":{"message":"no balance"}}`, model.KindQuota},
		{"404", 404, `{"error":{"message":"model not found"}}`, model.KindUnsupported},
		{"429", 429, `{"error":{"message":"slow down"}}`, model.KindThrottled},
		{"500", 500, ``, model.KindUnavailable},
		{"too few answers", 200, `{"answers":[]}`, model.KindBadResponse},
		{"no probability", 200, `{"answers":[{"type":"predicate","name":"a"}]}`, model.KindBadResponse},
		{"probability out of range", 200, `{"answers":[{"type":"predicate","name":"a","probability":1.2}]}`, model.KindBadResponse},
		{"unknown name", 200, `{"answers":[{"type":"predicate","name":"zzz","probability":0.5}]}`, model.KindBadResponse},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, err := New("vck_test", srv.URL, nil).Decider("").Decide(context.Background(), "x", []model.Question{{Name: "a", Text: "?"}})
			var e *model.Error
			if !errors.As(err, &e) || e.Kind != tc.want || e.Backend != "aigateway" {
				t.Fatalf("err = %v, want %s", err, tc.want)
			}
			if tc.status == 404 && !strings.Contains(err.Error(), "model id") {
				t.Errorf("a 404 should point at the model id: %v", err)
			}
		})
	}
}

func TestAnswersWithoutNamesAreTakenInOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"answers":[{"type":"predicate","probability":0.1},{"type":"predicate","probability":0.8}]}`))
	}))
	defer srv.Close()
	got, err := New("vck_test", srv.URL, nil).Decider("").Decide(context.Background(), "x",
		[]model.Question{{Name: "a", Text: "?"}, {Name: "b", Text: "?"}})
	if err != nil || got[0] != 0.1 || got[1] != 0.8 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestCostIgnoresWhatIsNotANumber(t *testing.T) {
	for _, tc := range []struct {
		cost string
		want float64
	}{{"0.0012", 0.0012}, {"", 0}, {"n/a", 0}, {"-1", 0}, {"NaN", 0}} {
		var r decideResponse
		r.ProviderMetadata.Gateway.Cost = tc.cost
		if got := r.cost(); got != tc.want {
			t.Errorf("cost(%q) = %v, want %v", tc.cost, got, tc.want)
		}
	}
}
