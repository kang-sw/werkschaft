//go:build browser

package wsagent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Real embedded-SDK Google coverage for pi-rpc effort fallback, mirroring
// the loopback fixture in scripts/pi-sdk-poc/verify-models.mjs: a Google
// model served from models.json at a local HTTP endpoint rejects any sent
// thinking effort with a 400 thinking_config error and succeeds once the
// effort is off. These tests drive the REAL Go Pi backend (embedded host
// process, mapper, checkpoint restore) against that fixture — no stand-in
// process — and use the actual runner helpers (piEffortRetryTarget, the
// cache learn the runner invokes after a gated restore, setLiveEffort) to
// complete the fallback. Negative markers (401, effort-text 5xx, generic
// 400, network loss) must yield no piEffortFailure, learn nothing, and
// send exactly one request. Runner-actor interception of the same
// evidence is covered by the controlled fixtures in
// pirpc_effort_runner_test.go.

const (
	piEffortGoogleModel  = "fixture-google"
	piEffortGoogleKey    = "google-fixture-key"
	piEffortGoogleEffort = "GOOGLE_EFFORT400"
)

type piEffortGoogleFixture struct {
	t        *testing.T
	base     string
	agentDir string
	cache    *piEffortCache
	proc     *pirpcProcess
	events   chan Event
	pumpDone chan struct{}

	mu     sync.Mutex
	bodies []string // Google request bodies, in arrival order
}

func piEffortGoogleEffortSent(body []byte) bool {
	var root map[string]any
	if json.Unmarshal(body, &root) != nil {
		return false
	}
	var tc map[string]any
	if gen, ok := root["generationConfig"].(map[string]any); ok {
		tc, _ = gen["thinkingConfig"].(map[string]any)
	}
	if tc == nil {
		tc, _ = root["thinkingConfig"].(map[string]any)
	}
	if tc == nil {
		return false
	}
	if budget, ok := tc["thinkingBudget"].(float64); ok && budget != 0 {
		return true
	}
	if level, ok := tc["thinkingLevel"].(string); ok && level != "" && level != "OFF" {
		return true
	}
	return false
}

func (f *piEffortGoogleFixture) handle(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.URL.Path, ":streamGenerateContent") && !strings.Contains(r.URL.Path, ":generateContent") {
		http.Error(w, `{"error":{"message":"unexpected fixture path"}}`, http.StatusNotFound)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Errorf("fixture read body: %v", err)
		return
	}
	if got := r.Header.Get("x-goog-api-key"); got != piEffortGoogleKey {
		f.t.Errorf("fixture google key header = %q, want the auth.json fixture key", got)
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key","status":"UNAUTHENTICATED"}}`))
		return
	}
	f.mu.Lock()
	f.bodies = append(f.bodies, string(body))
	f.mu.Unlock()
	text := string(body)
	reject := func(status int, message, statusText string) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"error":{"message":%q,"status":%q}}`, message, statusText)
	}
	switch {
	case strings.Contains(text, "GOOGLE_NETWORK"):
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
				return
			}
		}
		f.t.Error("fixture could not hijack network-error connection")
	case strings.Contains(text, "GOOGLE_AUTH401"):
		reject(http.StatusUnauthorized, "invalid api key GOOGLE_BODY_SECRET", "UNAUTHENTICATED")
	case strings.Contains(text, "GOOGLE_5XX"):
		// Effort-rejection wording at a 5xx status: status authority, not
		// classifier text, must gate fallback learning.
		reject(http.StatusServiceUnavailable, "thinking_config.thinkingLevel is unsupported GOOGLE_BODY_SECRET", "UNAVAILABLE")
	case strings.Contains(text, "GOOGLE_GENERIC400"):
		reject(http.StatusBadRequest, "GOOGLE_GENERIC400 widget failure", "INVALID_ARGUMENT")
	case strings.Contains(text, piEffortGoogleEffort) && piEffortGoogleEffortSent(body):
		reject(http.StatusBadRequest, "thinking_config.thinkingLevel is unsupported GOOGLE_BODY_SECRET", "INVALID_ARGUMENT")
	default:
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + `{"responseId":"google-fixture","candidates":[{"content":{"role":"model","parts":[{"text":"google-ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":2,"totalTokenCount":12}}` + "\n\n"))
	}
}

func (f *piEffortGoogleFixture) markerBodies(marker string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, b := range f.bodies {
		if strings.Contains(b, marker) {
			out = append(out, b)
		}
	}
	return out
}

func piEffortGoogleFilteredEnv() []string {
	drop := map[string]bool{
		"OPENROUTER_API_KEY": true, "GOOGLE_API_KEY": true, "GEMINI_API_KEY": true,
		"ANTHROPIC_API_KEY": true, "OPENAI_API_KEY": true, "PI_CODING_AGENT_DIR": true,
		"HTTP_PROXY": true, "HTTPS_PROXY": true, "ALL_PROXY": true,
		"http_proxy": true, "https_proxy": true, "all_proxy": true,
	}
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if drop[name] {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "NO_PROXY=127.0.0.1,localhost")
}

func newPiEffortGoogleFixture(t *testing.T) *piEffortGoogleFixture {
	t.Helper()
	f := &piEffortGoogleFixture{t: t, events: make(chan Event, 8192), pumpDone: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(srv.Close)
	f.base = srv.URL

	f.agentDir = t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(f.agentDir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("models.json", fmt.Sprintf(
		`{"providers":{"google":{"baseUrl":%q,"api":"google-generative-ai","models":[{"id":%q,"reasoning":true,"input":["text"],"contextWindow":1000000,"maxTokens":8192}]}}}`,
		f.base, piEffortGoogleModel))
	write("auth.json", fmt.Sprintf(`{"google":{"type":"api_key","key":%q}}`, piEffortGoogleKey))
	write("settings.json", `{"steeringMode":"all","cacheWarming":"off","retry":{"enabled":false,"provider":{"maxRetries":0}},"compaction":{"enabled":true,"keepRecentTokens":24,"reserveTokens":16384}}`)

	cache, _ := newPiEffortTestCache(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC))
	f.cache = cache
	opts := wspiruntime.SystemOptions()
	opts.CacheRoot = t.TempDir()
	backend := PiRPCBackend{Runtime: wspiruntime.NewManager(opts), efforts: cache}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	work := t.TempDir()
	procAny, err := backend.Start(ctx, StartSpec{
		Ephemeral: true, Root: work, Dir: work, Cwd: work,
		AccountConfigDir: f.agentDir,
		Provider:         "google", Model: piEffortGoogleModel, Effort: "minimal",
		Env: piEffortGoogleFilteredEnv(),
	})
	if err != nil {
		t.Fatalf("start real pi backend: %v", err)
	}
	proc, ok := procAny.(*pirpcProcess)
	if !ok {
		t.Fatalf("real backend process type = %T", procAny)
	}
	f.proc = proc
	go func() {
		defer close(f.pumpDone)
		for ev := range proc.Events() {
			f.events <- ev
		}
	}()
	t.Cleanup(func() {
		_ = proc.Close()
		wstestutil.WaitSignal(t, "google fixture event pump drain", f.pumpDone)
	})
	return f
}

// sendTurn sends one prompt through the real process and collects events
// until its TurnEnd, returning the terminal event and accumulated reply
// text.
func (f *piEffortGoogleFixture) sendTurn(prompt string) (Event, string) {
	f.t.Helper()
	if err := f.proc.Send(prompt); err != nil {
		f.t.Fatalf("send %q: %v", prompt, err)
	}
	ctx, cancel := wstestutil.WaitContext(f.t)
	defer cancel()
	var text strings.Builder
	for {
		select {
		case ev, ok := <-f.events:
			if !ok {
				f.t.Fatalf("event stream closed before TurnEnd for %q (text so far %q)", prompt, text.String())
			}
			if ev.Live != nil {
				text.WriteString(ev.Live.Text)
			}
			if ev.TurnEnd {
				return ev, text.String()
			}
		case <-ctx.Done():
			f.t.Fatalf("timeout waiting TurnEnd for %q (text so far %q)", prompt, text.String())
		}
	}
}

func (f *piEffortGoogleFixture) expectedKey() wsmeta.PiEffortKey {
	return wsmeta.PiEffortKey{Provider: "google", Endpoint: f.base, Model: piEffortGoogleModel}
}

func TestPiRPCEffortGoogleRealProcess400FallbackToOff(t *testing.T) {
	f := newPiEffortGoogleFixture(t)
	prompt := piEffortGoogleEffort + " please continue"

	end, _ := f.sendTurn(prompt)
	if end.TurnError == "" {
		t.Fatalf("first turn unexpectedly succeeded: %+v", end)
	}
	if !strings.Contains(end.TurnError, "thinking_config") {
		t.Fatalf("first turn error = %q, want the Google thinking_config rejection", end.TurnError)
	}
	failure := end.piEffortFailure
	if failure == nil {
		t.Fatalf("authoritative Google 400 produced no piEffortFailure (turn error %q)", end.TurnError)
	}
	if failure.key != f.expectedKey() {
		t.Fatalf("failure key = %+v, want resolved %+v", failure.key, f.expectedKey())
	}
	if failure.level != "minimal" {
		t.Fatalf("failure level = %q, want minimal (the sent live level)", failure.level)
	}
	if failure.supported != nil {
		t.Fatalf("failure supported = %v, want nil (no parseable list in the Google message)", failure.supported)
	}
	if got := f.markerBodies(piEffortGoogleEffort); len(got) != 1 || !piEffortGoogleEffortSent([]byte(got[0])) {
		t.Fatalf("first fixture requests = %d bodies, want exactly one effort-bearing request", len(got))
	}

	_, live, available := f.proc.effortSnapshot()
	if live != "minimal" {
		t.Fatalf("live level before fallback = %q, want minimal", live)
	}
	target, ok := piEffortRetryTarget(failure, available, 0, false)
	if !ok || target != "off" {
		t.Fatalf("retry target = %q ok=%v, want one step down minimal->off", target, ok)
	}

	snap := f.proc.promptSnapshot()
	if !snap.valid || snap.text != prompt {
		t.Fatalf("prompt capture = %+v, want valid receipt for the sent prompt", snap)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := f.proc.restoreDegeneration(ctx, snap.checkpoint); err != nil {
		t.Fatalf("real checkpoint restore: %v", err)
	}
	// The exact learn the runner performs after its restore gate.
	f.cache.learn(failure.key, failure.level, failure.supported)
	row, learned := f.cache.lookup(f.expectedKey())
	if !learned || !slices.Equal(row.Unsupported, []string{"minimal", "low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("learned row = %+v ok=%v, want minimal..max unsupported at the resolved key", row, learned)
	}
	if err := f.proc.setLiveEffort(ctx, target); err != nil {
		t.Fatalf("setLiveEffort(off): %v", err)
	}
	if _, live, _ := f.proc.effortSnapshot(); live != "off" {
		t.Fatalf("live level after setLiveEffort = %q, want off", live)
	}
	if intent := f.proc.requestedEffortIntent(); intent != "minimal" {
		t.Fatalf("saved requested intent = %q, want minimal preserved across fallback", intent)
	}

	retryEnd, text := f.sendTurn(prompt)
	if retryEnd.TurnError != "" || retryEnd.piEffortFailure != nil {
		t.Fatalf("retry turn failed: error=%q failure=%+v", retryEnd.TurnError, retryEnd.piEffortFailure)
	}
	if !strings.Contains(text, "google-ok") {
		t.Fatalf("retry reply text = %q, want google-ok", text)
	}
	bodies := f.markerBodies(piEffortGoogleEffort)
	if len(bodies) != 2 {
		t.Fatalf("fixture requests for prompt = %d, want 2 (initial + one resend)", len(bodies))
	}
	if piEffortGoogleEffortSent([]byte(bodies[1])) {
		t.Fatalf("resend still carried a thinking effort: %s", bodies[1])
	}
	if n := strings.Count(bodies[1], piEffortGoogleEffort); n != 1 {
		t.Fatalf("resend request carries the prompt %d times, want 1 (checkpoint restored cleanly)", n)
	}
	if strings.Contains(bodies[1], "GOOGLE_BODY_SECRET") {
		t.Fatal("provider error body leaked into the resend request")
	}
	if intent := f.proc.requestedEffortIntent(); intent != "minimal" {
		t.Fatalf("saved requested intent after resend = %q, want minimal", intent)
	}
}

func TestPiRPCEffortGoogleRealProcessNegativesDoNotLearn(t *testing.T) {
	f := newPiEffortGoogleFixture(t)
	for _, marker := range []string{"GOOGLE_AUTH401", "GOOGLE_5XX", "GOOGLE_GENERIC400", "GOOGLE_NETWORK"} {
		t.Run(marker, func(t *testing.T) {
			end, _ := f.sendTurn(marker + " please continue")
			if end.piEffortFailure != nil {
				t.Fatalf("%s produced effort-fallback evidence %+v (turn error %q)", marker, end.piEffortFailure, end.TurnError)
			}
			if end.TurnError == "" {
				t.Fatalf("%s turn unexpectedly succeeded", marker)
			}
			if got := f.markerBodies(marker); len(got) != 1 {
				t.Fatalf("%s fixture requests = %d, want exactly 1 (no retry)", marker, len(got))
			}
			if row, ok := f.cache.lookup(f.expectedKey()); ok {
				t.Fatalf("%s learned constraints %+v, want cache untouched", marker, row)
			}
		})
	}
}
