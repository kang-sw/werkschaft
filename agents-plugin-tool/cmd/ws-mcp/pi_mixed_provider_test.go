//go:build browser && timing

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// Each real client owns one HTTP stream through replacement. A retry cannot
// satisfy the barrier or produce a successful second exchange.
type mixedProvider struct {
	*httptest.Server
	backend      string
	requests     atomic.Int32
	release      chan struct{}
	disconnected chan struct{}
	unblock      func()
}

func mixedPrompt(backend string, n int) string {
	return fmt.Sprintf("mixed-reload-%s-prompt-%d", backend, n)
}

func mixedAnswer(backend string, n int) string {
	return fmt.Sprintf("mixed-reload-%s-answer-%d", backend, n)
}

func newMixedProvider(t *testing.T, backend string) *mixedProvider {
	t.Helper()
	p := &mixedProvider{backend: backend, release: make(chan struct{}), disconnected: make(chan struct{})}
	p.unblock = sync.OnceFunc(func() { close(p.release) })
	p.Server = httptest.NewServer(p)
	t.Cleanup(func() {
		p.unblock()
		p.CloseClientConnections()
		p.Close()
	})
	return p
}

func (p *mixedProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
	if err != nil {
		http.Error(w, "invalid provider request", http.StatusBadRequest)
		return
	}
	switch p.backend {
	case wsagent.BackendCodex:
		if r.URL.Path != "/v1/responses" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
	case wsagent.BackendPiRPC:
		if r.URL.Path != "/messages" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
	case wsagent.BackendAgy:
		// The authorized fixture also handles bootstrap and auxiliary
		// requests. Only the stream for the test prompt is a barrier.
		if r.URL.Path != "/v1internal:streamGenerateContent" || !bytes.Contains(body, []byte(mixedPrompt(p.backend, 1))) && !bytes.Contains(body, []byte(mixedPrompt(p.backend, 2))) {
			mixedAgyResponse(w, r, body)
			return
		}
	}
	n := int(p.requests.Add(1))
	if n > 2 || !bytes.Contains(body, []byte(mixedPrompt(p.backend, n))) {
		http.Error(w, "unexpected provider turn", http.StatusConflict)
		return
	}
	if n == 1 {
		select {
		case <-p.release:
		case <-r.Context().Done():
			close(p.disconnected)
			return
		}
	}
	answer := mixedAnswer(p.backend, n)
	w.Header().Set("Content-Type", "text/event-stream")
	switch p.backend {
	case wsagent.BackendCodex:
		// Codex maps output_item.done to an assistant reply and
		// response.completed to the turn boundary.
		id := fmt.Sprintf("resp_%d", n)
		item := map[string]any{"type": "message", "id": fmt.Sprintf("msg_%d", n), "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": answer, "annotations": []any{}}}}
		for _, event := range []map[string]any{
			{"type": "response.created", "response": map[string]any{"id": id, "status": "in_progress", "output": []any{}}},
			{"type": "response.output_item.done", "output_index": 0, "item": item},
			{"type": "response.completed", "response": map[string]any{"id": id, "status": "completed", "output": []any{item}}},
		} {
			data, _ := json.Marshal(event)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], data)
		}
	case wsagent.BackendPiRPC:
		fmt.Fprintf(w, `data: {"type":"start"}

data: {"type":"text_start","contentIndex":0}

data: {"type":"text_delta","contentIndex":0,"delta":%q}

data: {"type":"text_end","contentIndex":0,"content":%q}

data: {"type":"done","reason":"stop","usage":{"input":1,"output":1,"totalTokens":2,"cacheRead":0,"cacheWrite":0,"cost":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0}}}

`, answer, answer)
	case wsagent.BackendAgy:
		mixedAgyResponse(w, r, body)
	}
}

// The optional Cloud Code emulator is loopback-only. Send neither the
// client's Authorization header nor cookies. Never follow redirects.
func mixedAgyResponse(w http.ResponseWriter, r *http.Request, body []byte) {
	target := url.URL{Scheme: "http", Host: mixedLive.agyAddr, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		http.Error(w, "invalid emulator request", 400)
		return
	}
	for _, key := range []string{"Content-Type", "Content-Encoding", "Accept"} {
		req.Header.Set(key, r.Header.Get(key))
	}
	transport := http.Transport{DisableKeepAlives: true}
	res, err := transport.RoundTrip(req)
	if err != nil {
		http.Error(w, "emulator unavailable", 502)
		return
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		http.Error(w, "emulator redirect refused", 502)
		return
	}
	w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

func mixedWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func (p *mixedProvider) configure(t *testing.T, home string) {
	t.Helper()
	switch p.backend {
	case wsagent.BackendCodex:
		mixedWrite(t, filepath.Join(home, ".codex", "config.toml"), fmt.Sprintf(`model_provider = "mixed"
model = "gpt-5.4"
cli_auth_credentials_store = "file"
check_for_update_on_startup = false
[model_providers.mixed]
name = "Mixed local fixture"
base_url = "%s/v1"
wire_api = "responses"
requires_openai_auth = false
supports_websockets = false
request_max_retries = 0
stream_max_retries = 0
[analytics]
enabled = false
[features]
apps = false
plugins = false
`, p.URL))
	case wsagent.BackendPiRPC:
		dir := filepath.Join(home, ".pi", "agent")
		mixedWrite(t, filepath.Join(dir, "models.json"), fmt.Sprintf(`{"providers":{"mixed":{"baseUrl":%q,"api":"pi-messages","models":[{"id":"test"}]}}}`, p.URL))
		mixedWrite(t, filepath.Join(dir, "auth.json"), `{"mixed":{"type":"api_key","key":"fixture-only"}}`)
		mixedWrite(t, filepath.Join(dir, "settings.json"), `{"retry":{"enabled":false,"provider":{"maxRetries":0}},"cacheWarming":"off"}`)
	}
}
