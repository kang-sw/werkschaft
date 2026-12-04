package werk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

func TestSelectFallbackEffort(t *testing.T) {
	for _, tc := range []struct {
		requested string
		supported []string
		want      string
		changed   bool
	}{
		{"medium", []string{"xhigh", "high", "low", "off"}, "low", true},
		{"medium", []string{"high", "low"}, "low", true},
		{"high", []string{"low", "xhigh"}, "xhigh", true},
		{"minimal", []string{"off", "high"}, "high", true},
		{"high", nil, "", true},
		{"off", []string{"low"}, "", true},
		{"none", []string{"none", "high"}, "", true},
		{"off", []string{"off"}, "off", false},
		{"none", []string{"off", "high"}, "off", true},
		{"off", []string{"none"}, "", true},
		{"medium", []string{"none"}, "", true},
		{"medium", []string{"off"}, "", true},
		{"medium", []string{"medium", "low"}, "medium", false},
		{"", nil, "", false},
		{"unknown", []string{"high"}, "", true},
		{"medium", []string{"unknown", "HIGH", "low", "low"}, "low", true},
	} {
		t.Run(fmt.Sprintf("%s/%v", tc.requested, tc.supported), func(t *testing.T) {
			got, changed := SelectFallbackEffort(tc.requested, tc.supported)
			if got != tc.want || changed != tc.changed {
				t.Fatalf("got %q,%v want %q,%v", got, changed, tc.want, tc.changed)
			}
		})
	}
}

func TestRespondEffortUnsupported(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		supported  []string
	}{
		{"exact", `{"error":{"message":"unsupported reasoning_effort medium (expects xhigh/high/low/off)"}}`, []string{"xhigh", "high", "low", "off"}},
		{"openai", `{"error":{"message":"Unsupported value: 'reasoning.effort' does not support 'medium' with this model. Supported values are: 'low', 'high'.","param":"reasoning.effort"}}`, []string{"low", "high"}},
		{"openrouter", `{"error":{"message":"Invalid reasoning.effort: medium. Supported values: low, high"}}`, []string{"low", "high"}},
		{"vllm", `{"error":{"message":"reasoning_effort must be one of ['low', 'high', 'none']"}}`, []string{"low", "high", "none"}},
		{"ollama", `{"error":"reasoning_effort medium expects low/high"}`, []string{"low", "high"}},
		{"complete", `{"error":{"message":"This model does not support reasoning"}}`, nil},
		{"parameter", `{"error":{"message":"Unsupported parameter: reasoning"}}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := serve(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(400); fmt.Fprint(w, tc.body) })
			_, err := c.Respond(context.Background(), Request{Model: "m", Effort: "medium"}, StreamHandler{})
			var e *EffortUnsupportedError
			var h *HTTPError
			if !errors.As(err, &e) || !errors.As(err, &h) || h.Status != 400 {
				t.Fatalf("error = %#v", err)
			}
			if e.Requested != "medium" {
				t.Fatalf("requested=%q", e.Requested)
			}
			wantUnsupported := tc.name == "complete" || tc.name == "parameter"
			if e.Unsupported != wantUnsupported || !reflect.DeepEqual(e.Supported, tc.supported) {
				t.Fatalf("effort error = %#v", e)
			}
			if _, ok := Retryable(err); ok {
				t.Fatal("effort 400 became generically retryable")
			}
		})
	}
}

func TestEffortDetectionRejectsUnrelatedErrors(t *testing.T) {
	for _, tc := range []struct {
		status  int
		message string
	}{
		{400, "invalid model"}, {400, "reasoning.effort high exceeds context window"},
		{401, "unsupported reasoning_effort medium (expects low/high)"},
		{500, "unsupported reasoning_effort medium (expects low/high)"},
	} {
		h := &HTTPError{Status: tc.status, Message: tc.message}
		if got := detectEffortUnsupported(h, tc.message); got != h {
			t.Fatalf("classified unrelated error %v", got)
		}
	}
}

func TestEmptyEffortOmitsReasoningAndInclude(t *testing.T) {
	for _, provider := range []wscred.ProviderID{"", wscred.ProviderOpenAI, wscred.ProviderOpenRouter} {
		raw, err := (Request{Model: "m", OmitReasoning: true}).bodyFor(provider, "")
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"reasoning", "include"} {
			if _, ok := body[key]; ok {
				t.Fatalf("%s: unexpected %s", provider, key)
			}
		}
	}
}

func effortRefusal(supported ...string) error {
	return &EffortUnsupportedError{Requested: "medium", Supported: supported, Unsupported: len(supported) == 0, Err: &HTTPError{Status: 400}}
}

func TestAgentEffortRetryStickyAndIndependentBudget(t *testing.T) {
	endpoint := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		failWith(&HTTPError{Status: 500}), failWith(effortRefusal("low", "high")),
		failWith(&HTTPError{Status: 500}), reply(msgItem("done")), reply(msgItem("next")),
	}}
	var learned []string
	sleeps := 0
	a, err := New(Config{Authority: AuthorityReadOnly, Ephemeral: true, Model: "m", Effort: "medium", Endpoint: endpoint, MaxRetries: 2,
		Sleep: func(context.Context, time.Duration) error { sleeps++; return nil },
		OnEffortUnsupported: func(model, requested string, supported []string) {
			learned = append(learned, model+":"+requested)
			supported[0] = "mutated"
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for i := 0; i < 2; i++ {
		if _, err := a.request(context.Background(), i, nil); err != nil {
			t.Fatal(err)
		}
	}
	reqs := endpoint.requests()
	var efforts []string
	for _, r := range reqs {
		efforts = append(efforts, r.Effort)
	}
	if !reflect.DeepEqual(efforts, []string{"medium", "medium", "low", "low", "low"}) || sleeps != 2 || !reflect.DeepEqual(learned, []string{"m:medium"}) {
		t.Fatalf("efforts=%v sleeps=%d learned=%v", efforts, sleeps, learned)
	}
}

func TestAgentEffortRetryOnlyOnceButLearnsSecondRejection(t *testing.T) {
	second := effortRefusal()
	endpoint := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		failWith(effortRefusal("low")), failWith(second), reply(msgItem("later")),
	}}
	var learned []string
	a, err := New(Config{Authority: AuthorityReadOnly, Ephemeral: true, Model: "m", Effort: "medium", Endpoint: endpoint,
		OnEffortUnsupported: func(model, requested string, supported []string) { learned = append(learned, requested) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err = a.request(context.Background(), 1, nil); err != second {
		t.Fatalf("error=%v", err)
	}
	if len(endpoint.requests()) != 2 || a.effort != "" || !reflect.DeepEqual(learned, []string{"medium", "low"}) {
		t.Fatalf("learned=%v effort=%s requests=%d", learned, a.effort, len(endpoint.requests()))
	}
	if _, err = a.request(context.Background(), 2, nil); err != nil {
		t.Fatal(err)
	}
	if endpoint.requests()[2].Effort != "" || !endpoint.requests()[2].OmitReasoning {
		t.Fatal("omission not sticky")
	}
}

func TestAgentEffortOmissionRetryAndUnchangedFallback(t *testing.T) {
	for _, supported := range [][]string{nil, {"medium"}} {
		endpoint := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
			failWith(effortRefusal(supported...)), reply(msgItem("done")),
		}}
		a, err := New(Config{Authority: AuthorityReadOnly, Ephemeral: true, Model: "m", Effort: "medium", Endpoint: endpoint})
		if err != nil {
			t.Fatal(err)
		}
		_, err = a.request(context.Background(), 1, nil)
		a.Close()
		if supported == nil {
			if err != nil || len(endpoint.requests()) != 2 || endpoint.requests()[1].Effort != "" {
				t.Fatalf("omission: err=%v requests=%v", err, endpoint.requests())
			}
		} else if err == nil || len(endpoint.requests()) != 1 {
			t.Fatalf("unchanged fallback retried: err=%v", err)
		}
	}
}

func TestAgentEffortRetryRestoresSearchReservation(t *testing.T) {
	endpoint := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		failWith(effortRefusal("low")), reply(msgItem("done")),
	}}
	a, err := New(Config{Authority: AuthorityReadOnly, Ephemeral: true, Model: "m", Effort: "medium", Endpoint: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	budget := &turnSearchBudget{enabled: true, remaining: 3}
	if _, err = a.request(context.Background(), 1, budget); err != nil {
		t.Fatal(err)
	}
	reqs := endpoint.requests()
	for _, r := range reqs {
		if r.WebSearch == nil || r.WebSearch.MaxUses != 3 {
			t.Fatalf("lost search reservation: %#v", r.WebSearch)
		}
	}
}

func TestDefaultOpenAIRequestsEncryptedReasoningReplay(t *testing.T) {
	raw, err := (Request{Model: "m"}).bodyFor(wscred.ProviderOpenAI, "")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err = json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	var include []string
	if err = json.Unmarshal(body["include"], &include); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(include, []string{"reasoning.encrypted_content"}) {
		t.Fatalf("include=%v", include)
	}
	if _, ok := body["reasoning"]; ok {
		t.Fatal("default effort should be inherited")
	}
}

func TestAgentInheritedReasoningRejectionOmitsOnRetry(t *testing.T) {
	endpoint := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		failWith(effortRefusal()), reply(msgItem("done")), reply(msgItem("next")),
	}}
	a, err := New(Config{Authority: AuthorityReadOnly, Ephemeral: true, Model: "m", Endpoint: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for i := 0; i < 2; i++ {
		if _, err = a.request(context.Background(), i, nil); err != nil {
			t.Fatal(err)
		}
	}
	reqs := endpoint.requests()
	if reqs[0].OmitReasoning || !reqs[1].OmitReasoning || !reqs[2].OmitReasoning {
		t.Fatalf("omission flags=%v,%v,%v", reqs[0].OmitReasoning, reqs[1].OmitReasoning, reqs[2].OmitReasoning)
	}
}

func TestAgentNormalizedOmissionStickyAndReset(t *testing.T) {
	endpoint := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		reply(msgItem("first")), reply(msgItem("second")), reply(msgItem("reset")),
	}}
	normalizeCalls := 0
	a, err := New(Config{Authority: AuthorityReadOnly, Ephemeral: true, Model: "m", Endpoint: endpoint,
		NormalizeEffort: func(model, effort string) (string, bool) { normalizeCalls++; return "", normalizeCalls == 1 },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for i := 0; i < 2; i++ {
		if _, err = a.request(context.Background(), i, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err = a.Reset(); err != nil {
		t.Fatal(err)
	}
	if _, err = a.request(context.Background(), 3, nil); err != nil {
		t.Fatal(err)
	}
	reqs := endpoint.requests()
	if !reqs[0].OmitReasoning || !reqs[1].OmitReasoning || reqs[2].OmitReasoning {
		t.Fatalf("reset omission=%v", reqs[2].OmitReasoning)
	}
}
