package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"
)

func TestWerkEffortRuntimeLearningAndPrestartNormalization(t *testing.T) {
	t.Parallel()
	type request struct {
		Model     string
		Reasoning struct{ Effort string }
	}
	requests := make(chan request, 16)
	b, provider := localWindowBackend(t, "vllm", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prefix/v1/responses" {
			io.WriteString(w, `{"data":[{"id":"m","max_model_len":8192}]}`)
			return
		}
		var req request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		requests <- req
		if req.Model == "m" && req.Reasoning.Effort == "medium" {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"unsupported reasoning_effort medium (expects xhigh/high/low/off)"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `event: response.completed
data: {"type":"response.completed","response":{"id":"r","output":[{"type":"message","id":"msg","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}}
`)
	})
	start := func() *werkLoop {
		t.Helper()
		dir := t.TempDir()
		process, err := b.startLoop(context.Background(), StartSpec{Dir: dir, Root: dir, SessionID: "effort", Provider: string(provider.ID), Model: "m", Effort: "medium", PermissionLevel: PermissionReadOnly, Ephemeral: true})
		if err != nil {
			t.Fatal(err)
		}
		loop := process.(*werkLoop)
		t.Cleanup(func() { loop.Close() })
		return loop
	}
	turn := func(loop *werkLoop, want ...string) {
		t.Helper()
		if err := loop.Send("answer"); err != nil {
			t.Fatal(err)
		}
		nextWerkLoopEvent(t, loop, func(e Event) bool { return e.TurnEnd })
		var got []string
		for len(requests) > 0 {
			got = append(got, (<-requests).Reasoning.Effort)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("efforts=%v want %v", got, want)
		}
	}
	first := start()
	turn(first, "medium", "low")
	turn(first, "low")
	// A live refusal must not change the preference used by another model.
	if err := first.SetModel("supports-medium"); err != nil {
		t.Fatal(err)
	}
	turn(first, "medium")
	if err := first.SetModel("m"); err != nil {
		t.Fatal(err)
	}
	turn(first, "low")
	second := start()
	turn(second, "low")
	// Startup normalization must also preserve the original preference.
	if err := second.SetModel("supports-medium"); err != nil {
		t.Fatal(err)
	}
	turn(second, "medium")
	if err := second.SetModel("m"); err != nil {
		t.Fatal(err)
	}
	turn(second, "low")
	b.learnEfforts(string(provider.ID), "other", []string{"high"})
	if err := second.SetModel("other"); err != nil {
		t.Fatal(err)
	}
	turn(second, "high")
	if err := second.SetEffort("off"); err != nil {
		t.Fatal(err)
	}
	turn(second, "")
}

func TestWerkModelsOptionalEffortMetadata(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		fields string
		known  bool
		want   []string
	}{
		{`"reasoning_efforts":["off","low","high"]`, true, []string{"off", "low", "high"}},
		{`"supported_reasoning_efforts":["high","low"]`, true, []string{"low", "high"}},
		{`"reasoning":{"efforts":["low"]}`, true, []string{"low"}},
		{`"capabilities":{"reasoning_efforts":["high"]}`, true, []string{"high"}},
		{`"reasoning_efforts":[]`, true, nil},
		{`"reasoning_efforts":"opaque"`, false, nil},
		{`"reasoning_efforts":null`, false, nil},
		{`"reasoning_efforts":[123]`, false, nil},
		{`"meta":"opaque"`, false, nil},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			calls := 0
			b, p := localWindowBackend(t, "vllm", func(w http.ResponseWriter, r *http.Request) {
				calls++
				fmt.Fprintf(w, `{"data":[{"id":"m",%s}]}`, tc.fields)
			})
			models, err := b.listLocalModels(context.Background(), p)
			if err != nil || len(models) != 1 {
				t.Fatalf("models=%v err=%v", models, err)
			}
			key, _ := b.effortKey(string(p.ID), "m")
			got, known := b.efforts.lookup(key)
			if known != tc.known || !slices.Equal(got, tc.want) || calls != 1 {
				t.Fatalf("efforts=%v known=%v calls=%d", got, known, calls)
			}
		})
	}
}

// The endpoint registry can change while the model listing waits on HTTP.
// The response must retain the source endpoint's identity at publication.
type changingEffortProviders struct {
	mu       sync.Mutex
	provider wscred.Provider
}

func (s *changingEffortProviders) LocalProviders() []wscred.Provider {
	s.mu.Lock()
	defer s.mu.Unlock()
	return []wscred.Provider{s.provider}
}
func (s *changingEffortProviders) Credential(context.Context, wscred.Request) (wscred.Credential, error) {
	return wscred.Credential{}, wscred.ErrNotConfigured
}
func TestWerkEffortMetadataPinsEndpointDuringRegistryChange(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	b, a := localWindowBackend(t, "vllm", func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		io.WriteString(w, `{"data":[{"id":"m","reasoning_efforts":[]}]}`)
	})
	t.Cleanup(unblock)
	source := &changingEffortProviders{provider: a}
	b.credentials = source
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := b.listLocalModels(context.Background(), a)
		if err != nil {
			t.Error(err)
		}
	}()
	wstestutil.WaitSignal(t, "model-list request entered", entered)
	source.mu.Lock()
	source.provider.BaseURL = "http://replacement.invalid/v1"
	replacement := source.provider
	source.mu.Unlock()
	unblock()
	wstestutil.WaitSignal(t, "model-list response published", done)
	if _, known := b.efforts.lookup(providerEffortKey(a, "m")); !known {
		t.Fatal("missing original endpoint capability")
	}
	if _, known := b.efforts.lookup(providerEffortKey(replacement, "m")); known {
		t.Fatal("stale response polluted replacement endpoint")
	}
}
