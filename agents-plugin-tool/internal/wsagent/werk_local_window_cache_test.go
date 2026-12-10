package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type localWindowCredentials struct {
	providers []wscred.Provider
	token     string
	err       error
}

func (s localWindowCredentials) LocalProviders() []wscred.Provider { return slices.Clone(s.providers) }

func (s localWindowCredentials) Credential(_ context.Context, req wscred.Request) (wscred.Credential, error) {
	for _, provider := range s.providers {
		if req.Provider == provider.ID && req.BaseURL == provider.BaseURL {
			return wscred.Credential{Secret: wscred.NewSecret(s.token)}, s.err
		}
	}
	return wscred.Credential{}, wscred.ErrNotPermitted
}

func localWindowBackend(t *testing.T, kind string, handler http.HandlerFunc) (WerkBackend, wscred.Provider) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider := wscred.Provider{ID: "local/fixture", BaseURL: server.URL + "/prefix/v1", Dialect: kind}
	_, reg := (WerkBackend{credentials: localWindowCredentials{providers: []wscred.Provider{provider}, err: wscred.ErrNotConfigured}}).registration()
	return reg.Backend.(WerkBackend), provider
}

func waitLocalWindow(t *testing.T, b WerkBackend, provider wscred.Provider, model string) localWindowEntry {
	t.Helper()
	b.providerContextWindow(string(provider.ID), model)
	if done := b.localWindows.completion(localKey(provider, model)); done != nil {
		wstestutil.WaitSignal(t, "local window probe published", done)
	}
	b.localWindows.mu.Lock()
	defer b.localWindows.mu.Unlock()
	return b.localWindows.entries[localKey(provider, model)]
}

func TestWerkLocalWindowModels(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, fields string
		want         int64
	}{
		{"vllm", `"max_model_len":8192`, 8192},
		{"generic", `"context_length":4096`, 4096},
		{"precedence", `"max_model_len":8192,"context_length":4096,"context_window":2048,"max_context_length":1024,"loaded_context_length":512`, 8192},
		{"skip nonpositive", `"max_model_len":0,"context_length":-1,"context_window":2048,"max_context_length":1024`, 2048},
		{"max context", `"max_context_length":1024,"loaded_context_length":512`, 1024},
		{"loaded", `"loaded_context_length":512`, 512},
		{"nonpositive", `"max_model_len":-1,"context_length":0`, 0},
		{"missing", `"name":"m"`, 0},
		{"malformed optional fields", `"max_model_len":"unknown","context_length":1.5,"context_window":true,"max_context_length":null,"loaded_context_length":512,"meta":"opaque"`, 512},
		{"overflow", `"max_model_len":9223372036854775808,"context_length":4096`, 4096},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			b, provider := localWindowBackend(t, "vllm", func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path == "/prefix/v1/models" {
					fmt.Fprintf(w, `{"data":[{"id":"m",%s}]}`, tc.fields)
				} else {
					http.NotFound(w, r)
				}
			})
			models, err := b.listLocalModels(context.Background(), provider)
			if err != nil || len(models) != 1 || models[0].ID != "m" {
				t.Fatalf("models=%+v, error=%v", models, err)
			}
			if got := b.providerContextWindow(string(provider.ID), "m"); got != tc.want {
				t.Fatalf("picker window=%d, want %d", got, tc.want)
			}
			entry := waitLocalWindow(t, b, provider, "m")
			if entry.window != tc.want {
				t.Fatalf("probe window=%d, want %d", entry.window, tc.want)
			}
			if tc.want > 0 && requests.Load() != 1 {
				t.Fatalf("warm picker started a probe: %d requests", requests.Load())
			}
		})
	}
}

func TestWerkLocalWindowProbeChain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, kind string
		answers    map[string]string
		want       int64
		state      localWindowState
		paths      []string
	}{
		{"ollama runtime", "ollama", map[string]string{
			"/prefix/api/ps": `{"models":[{"name":"other","context_length":99999},{"model":"m","context_length":4096}]}`,
		}, 4096, localWindowAuthoritative, []string{"/prefix/api/ps"}},
		{"ollama num ctx", "ollama", map[string]string{
			"/prefix/api/ps":   `{"models":[{"name":"other","context_length":99999}]}`,
			"/prefix/api/show": `{"parameters":"temperature 0.5\nnum_ctx -1\nnum_ctx 2048","model_info":{"general.architecture":"llama","llama.context_length":131072}}`,
		}, 2048, localWindowAuthoritative, []string{"/prefix/api/ps", "/prefix/api/show"}},
		{"ollama training", "ollama", map[string]string{
			"/prefix/api/show": `{"model_info":{"general.architecture":"llama","llama.context_length":131072}}`,
		}, 131072, localWindowProvisional, []string{"/prefix/api/ps", "/prefix/api/show", "/prefix/v1/models", "/prefix/props"}},
		{"runtime after training", "ollama", map[string]string{
			"/prefix/api/show":  `{"model_info":{"general.architecture":"llama","llama.context_length":131072}}`,
			"/prefix/v1/models": `{"data":[{"id":"m","context_length":8192}]}`,
		}, 8192, localWindowAuthoritative, []string{"/prefix/api/ps", "/prefix/api/show", "/prefix/v1/models"}},
		{"props singleton", "vllm", map[string]string{
			"/prefix/v1/models": `{"data":[{"id":"m"}]}`,
			"/prefix/props":     `{"default_generation_settings":{"n_ctx":2048}}`,
		}, 2048, localWindowAuthoritative, []string{"/prefix/v1/models", "/prefix/props"}},
		{"props alias", "vllm", map[string]string{
			"/prefix/v1/models": `{"data":[{"id":"m"},{"id":"other"}]}`,
			"/prefix/props":     `{"model_alias":"m","default_generation_settings":{"n_ctx":2048}}`,
		}, 2048, localWindowAuthoritative, []string{"/prefix/v1/models", "/prefix/props"}},
		{"props filename", "vllm", map[string]string{
			"/prefix/props": `{"model_path":"/models/m","default_generation_settings":{"n_ctx":2048}}`,
		}, 2048, localWindowAuthoritative, []string{"/prefix/v1/models", "/prefix/props"}},
		{"props ambiguous", "vllm", map[string]string{
			"/prefix/v1/models": `{"data":[{"id":"m"},{"id":"other"}]}`,
			"/prefix/props":     `{"model_alias":"other","default_generation_settings":{"n_ctx":2048}}`,
		}, 0, localWindowNegative, []string{"/prefix/v1/models", "/prefix/props", "/prefix/api/ps", "/prefix/api/show"}},
		{"training then props", "vllm", map[string]string{
			"/prefix/v1/models": `{"data":[{"id":"m","meta":{"n_ctx_train":32768}}]}`,
			"/prefix/props":     `{"default_generation_settings":{"n_ctx":1024}}`,
		}, 1024, localWindowAuthoritative, []string{"/prefix/v1/models", "/prefix/props"}},
		{"llama training", "vllm", map[string]string{
			"/prefix/v1/models": `{"data":[{"id":"m","meta":{"n_ctx_train":32768}}]}`,
		}, 32768, localWindowProvisional, []string{"/prefix/v1/models", "/prefix/props", "/prefix/api/ps", "/prefix/api/show"}},
		{"vllm native fallback", "vllm", map[string]string{
			"/prefix/api/ps": `{"models":[{"name":"m","context_length":1024}]}`,
		}, 1024, localWindowAuthoritative, []string{"/prefix/v1/models", "/prefix/props", "/prefix/api/ps"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			b, provider := localWindowBackend(t, tc.kind, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				paths = append(paths, r.URL.Path)
				mu.Unlock()
				if strings.HasSuffix(r.URL.Path, "/api/show") {
					var body struct{ Model string }
					if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "m" || r.Header.Get("Content-Type") != "application/json" {
						t.Error("invalid model-bound show request")
					}
				} else if r.Method != http.MethodGet {
					t.Errorf("unexpected method %s", r.Method)
				}
				if answer, ok := tc.answers[r.URL.Path]; ok {
					io.WriteString(w, answer)
				} else {
					http.NotFound(w, r)
				}
			})
			entry := waitLocalWindow(t, b, provider, "m")
			if entry.window != tc.want || entry.state != tc.state {
				t.Fatalf("entry=%+v, want %d state %d", entry, tc.want, tc.state)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(paths, tc.paths) {
				t.Fatalf("paths=%v, want %v", paths, tc.paths)
			}
		})
	}
}

func TestWerkLocalWindowSingleFlightAndNegativeTTL(t *testing.T) {
	t.Parallel()
	for _, malformed := range []bool{false, true} {
		t.Run(fmt.Sprint(malformed), func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var requests atomic.Int32
			b, provider := localWindowBackend(t, "vllm", func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 {
					close(entered)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				if malformed {
					io.WriteString(w, "not JSON")
				} else {
					http.NotFound(w, r)
				}
			})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			if got := b.providerContextWindow(string(provider.ID), "m"); got != 0 {
				t.Fatalf("cold=%d", got)
			}
			wstestutil.WaitSignal(t, "probe entered", entered)
			var lookups sync.WaitGroup
			for i := 0; i < 100; i++ {
				lookups.Add(1)
				go func() {
					defer lookups.Done()
					if got := b.providerContextWindow(string(provider.ID), "m"); got != 0 {
						t.Errorf("inflight=%d", got)
					}
				}()
			}
			lookups.Wait()
			if requests.Load() != 1 {
				t.Fatalf("inflight requests=%d", requests.Load())
			}
			unblock()
			entry := waitLocalWindow(t, b, provider, "m")
			if entry.state != localWindowNegative || requests.Load() != 4 {
				t.Fatalf("entry=%+v, requests=%d", entry, requests.Load())
			}
			for i := 0; i < 100; i++ {
				if b.providerContextWindow(string(provider.ID), "m") != 0 {
					t.Fatal("negative became positive")
				}
			}
			if requests.Load() != 4 {
				t.Fatalf("negative TTL requests=%d", requests.Load())
			}
		})
	}
}

func TestWerkLocalWindowProvisionalReprobe(t *testing.T) {
	t.Parallel()
	var loaded atomic.Bool
	b, provider := localWindowBackend(t, "ollama", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/prefix/api/ps":
			if loaded.Load() {
				io.WriteString(w, `{"models":[{"name":"m","context_length":4096}]}`)
			} else {
				io.WriteString(w, `{"models":[]}`)
			}
		case "/prefix/api/show":
			io.WriteString(w, `{"model_info":{"general.architecture":"llama","llama.context_length":131072}}`)
		default:
			http.NotFound(w, r)
		}
	})
	first := waitLocalWindow(t, b, provider, "m")
	if first.state != localWindowProvisional || first.window != 131072 {
		t.Fatalf("first=%+v", first)
	}
	key := localKey(provider, "m")
	b.localWindows.mu.Lock()
	first.resolved = time.Now().Add(-werkLocalProvisionalTTL)
	b.localWindows.entries[key] = first
	b.localWindows.mu.Unlock()
	loaded.Store(true)
	if got := b.providerContextWindow(string(provider.ID), "m"); got != 131072 {
		t.Fatalf("stale value=%d", got)
	}
	entry := waitLocalWindow(t, b, provider, "m")
	if entry.state != localWindowAuthoritative || entry.window != 4096 {
		t.Fatalf("reprobe=%+v", entry)
	}
}

func TestWerkLocalWindowPickerSourceRank(t *testing.T) {
	t.Parallel()
	for _, overlap := range []bool{false, true} {
		t.Run(fmt.Sprint(overlap), func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			b, provider := localWindowBackend(t, "ollama", func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/prefix/api/ps":
					close(entered)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
					io.WriteString(w, `{"models":[{"name":"m","context_length":2048}]}`)
				case "/prefix/v1/models":
					io.WriteString(w, `{"data":[{"id":"m","context_length":32768}]}`)
				case "/catalog":
					io.WriteString(w, `{"data":[]}`)
				default:
					http.NotFound(w, r)
				}
			})
			t.Cleanup(unblock)
			b.modelsURL = strings.TrimSuffix(provider.BaseURL, "/prefix/v1") + "/catalog"
			b.providerContextWindow(string(provider.ID), "m")
			wstestutil.WaitSignal(t, "runtime probe entered", entered)
			done := b.localWindows.completion(localKey(provider, "m"))
			if !overlap {
				unblock()
				wstestutil.WaitSignal(t, "runtime probe published first", done)
			}
			if _, _, err := b.Choices(context.Background()); err != nil {
				t.Fatal(err)
			}
			unblock()
			wstestutil.WaitSignal(t, "runtime probe published", done)
			if got := b.providerContextWindow(string(provider.ID), "m"); got != 2048 {
				t.Fatalf("picker/probe publication order changed runtime window: %d", got)
			}
		})
	}
}

func TestWerkLocalWindowCacheRankingAndExpiry(t *testing.T) {
	t.Parallel()
	now := time.Now()
	key := localWindowKey{provider: "local/fixture", baseURL: "http://fixture/v1", model: "m"}
	for _, state := range []localWindowState{localWindowAuthoritative, localWindowProvisional, localWindowNegative} {
		t.Run(fmt.Sprint(state), func(t *testing.T) {
			c := newLocalWindowCache()
			entry := localWindowEntry{window: 8192, state: state, rank: 4, resolved: now}
			if state == localWindowNegative {
				entry.window = 0
			}
			c.publish(key, entry)
			ttl := werkLocalProbeTTL
			if state == localWindowProvisional {
				ttl = werkLocalProvisionalTTL
			}
			if got, start := c.lookup(key, now.Add(ttl-time.Nanosecond)); got != entry.window || start {
				t.Fatalf("fresh=%d,%v", got, start)
			}
			if got, start := c.lookup(key, now.Add(ttl)); got != entry.window || !start {
				t.Fatalf("stale=%d,%v", got, start)
			}
			c.publish(key, localWindowEntry{window: 1024, state: localWindowAuthoritative, rank: 1, resolved: now.Add(ttl)})
			c.finish(key)
			if got, start := c.lookup(key, now.Add(ttl)); got != 1024 || start {
				t.Fatalf("expired rank=%d,%v", got, start)
			}
		})
	}
	c := newLocalWindowCache()
	c.publish(key, localWindowEntry{window: 4096, state: localWindowAuthoritative, rank: 4, resolved: now})
	c.publish(key, localWindowEntry{window: 32768, state: localWindowProvisional, resolved: now.Add(time.Second)})
	c.publish(key, localWindowEntry{state: localWindowNegative, rank: -1, resolved: now.Add(time.Second)})
	if got, start := c.lookup(key, now.Add(time.Second)); got != 4096 || start {
		t.Fatalf("fresh rank=%d,%v", got, start)
	}
}
