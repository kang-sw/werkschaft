package wsagent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWerkLocalWindowTransport(t *testing.T) {
	t.Parallel()
	var forwarded, requests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded.Add(1)
	}))
	t.Cleanup(target.Close)
	b, provider := localWindowBackend(t, "ollama", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer fixture-secret" || r.Header.Get("Accept") != "application/json" {
			t.Error("probe missing token or JSON accept")
		}
		http.Redirect(w, r, target.URL, http.StatusFound)
	})
	b.credentials = localWindowCredentials{providers: []wscred.Provider{provider}, token: "fixture-secret"}
	b.httpClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { t.Error("caller redirect policy used"); return nil }}
	entry := waitLocalWindow(t, b, provider, "m")
	if entry.window != 0 || requests.Load() != 4 || forwarded.Load() != 0 {
		t.Fatalf("entry=%+v, requests=%d, forwarded=%d", entry, requests.Load(), forwarded.Load())
	}
	// An endpoint identity refusal must be negative-cached without HTTP.
	b.localWindows = newLocalWindowCache()
	b.credentials = localWindowCredentials{providers: []wscred.Provider{provider}, err: wscred.ErrNotPermitted}
	entry = waitLocalWindow(t, b, provider, "m")
	if entry.state != localWindowNegative || requests.Load() != 4 {
		t.Fatalf("denied entry=%+v, requests=%d", entry, requests.Load())
	}
}

func TestWerkLocalWindowProbeCancellation(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	canceled := make(chan struct{})
	var requests atomic.Int32
	b, provider := localWindowBackend(t, "vllm", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		close(entered)
		<-r.Context().Done()
		close(canceled)
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan localWindowEntry, 1)
	finished := make(chan struct{})
	go func() { done <- b.probeLocalWindow(ctx, provider, "m"); close(finished) }()
	wstestutil.WaitSignal(t, "probe request entered", entered)
	cancel()
	wstestutil.WaitSignal(t, "HTTP request canceled", canceled)
	wstestutil.WaitSignal(t, "probe round canceled", finished)
	entry := <-done
	if entry.state != localWindowNegative || requests.Load() != 1 {
		t.Fatalf("entry=%+v, requests=%d", entry, requests.Load())
	}
}

type localWindowLargeReader struct{ remaining int64 }

func (r *localWindowLargeReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.remaining {
		n = r.remaining
	}
	for i := range p[:int(n)] {
		p[i] = ' '
	}
	r.remaining -= n
	return int(n), nil
}

type localWindowRoundTripper func(*http.Request) (*http.Response, error)

func (f localWindowRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWerkLocalWindowBodyBound(t *testing.T) {
	t.Parallel()
	reader := &localWindowLargeReader{remaining: int64(maxModelList) * 2}
	b := WerkBackend{httpClient: &http.Client{Transport: localWindowRoundTripper(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(reader), Header: make(http.Header)}, nil
	})}}
	var out any
	if b.localProbeJSON(context.Background(), "", http.MethodGet, "http://fixture/props", "", &out) {
		t.Fatal("oversized body accepted")
	}
	if got := int64(maxModelList)*2 - reader.remaining; got != maxModelList+1 {
		t.Fatalf("read %d bytes, want bounded read", got)
	}
}

func TestWerkLocalWindowProviderIsolation(t *testing.T) {
	t.Parallel()
	b, p := localWindowBackend(t, "vllm", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/new/") {
			io.WriteString(w, `{"data":[{"id":"m","context_length":8192}]}`)
		} else {
			io.WriteString(w, `{"data":[{"id":"m","context_length":4096}]}`)
		}
	})
	router := map[string]int64{"m": 99999}
	b.modelWindows.Store(&router)
	openai := map[string]int64{"m": 88888}
	b.openAIWindows.Store(&openai)
	if got := waitLocalWindow(t, b, p, "m").window; got != 4096 {
		t.Fatalf("local=%d", got)
	}
	old := p
	p.BaseURL = strings.TrimSuffix(p.BaseURL, "/prefix/v1") + "/new/v1"
	b.credentials = localWindowCredentials{providers: []wscred.Provider{p}, err: wscred.ErrNotConfigured}
	if got := b.providerContextWindow(string(p.ID), "m"); got != 0 {
		t.Fatalf("new URL reused old window: %d", got)
	}
	if got := waitLocalWindow(t, b, p, "m").window; got != 8192 {
		t.Fatalf("new URL=%d", got)
	}
	p.ID = "local/second"
	b.credentials = localWindowCredentials{providers: []wscred.Provider{p}, err: wscred.ErrNotConfigured}
	if got := b.providerContextWindow(string(p.ID), "m"); got != 0 {
		t.Fatalf("new ID reused window: %d", got)
	}
	waitLocalWindow(t, b, p, "m")
	if got := b.providerContextWindow(string(old.ID), "m"); got != 0 {
		t.Fatalf("removed endpoint=%d", got)
	}
	if b.providerContextWindow("openrouter", "m") != 99999 || b.providerContextWindow("openai", "m") != 88888 {
		t.Fatal("hosted lookup changed")
	}
	if (WerkBackend{}).providerContextWindow("local/fixture", "m") != 0 {
		t.Fatal("zero backend returned a window")
	}
}

func TestWerkLocalWindowCloseDrains(t *testing.T) {
	t.Parallel()
	for _, runnerClose := range []bool{false, true} {
		name := "cache"
		if runnerClose {
			name = "runner"
		}
		t.Run(name, func(t *testing.T) {
			entered, ended, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var requests atomic.Int32
			b, provider := localWindowBackend(t, "vllm", func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				close(entered)
				select {
				case <-r.Context().Done():
				case <-release:
				}
				close(ended)
			})
			// Register the handler release before any assertion can fail.
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			// HTTP cancellation may return before the server observes it. Acknowledge
			// that observation in the transport so the round has a positive end barrier.
			b.httpClient = &http.Client{Transport: localWindowRoundTripper(func(r *http.Request) (*http.Response, error) {
				resp, err := http.DefaultTransport.RoundTrip(r)
				select {
				case <-ended:
				case <-release:
				}
				return resp, err
			})}
			shutdown := b.localWindows.close
			if runnerClose {
				runner := NewRunner(Options{Backends: map[string]BackendRegistration{
					BackendWerk: {Backend: b},
				}})
				shutdown = runner.Close
			}
			t.Cleanup(func() { unblock(); shutdown() })
			key := localKey(provider, "m")
			b.localWindows.publish(key, localWindowEntry{window: 4096})
			if got := b.localContextWindow(string(provider.ID), "m"); got != 4096 {
				t.Fatalf("cached window = %d", got)
			}
			wstestutil.WaitSignal(t, "probe HTTP entered", entered)
			done := b.localWindows.completion(key)
			closed := make(chan struct{})
			go func() { shutdown(); close(closed) }()
			wstestutil.WaitSignal(t, "shutdown joined probe", closed)
			select {
			case <-done:
			default:
				t.Fatal("shutdown returned before round completion")
			}
			select {
			case <-ended:
			default:
				t.Fatal("shutdown returned before HTTP handler ended")
			}
			count := requests.Load()
			// Make the entry stale synchronously after the joined shutdown.
			b.localWindows.publish(key, localWindowEntry{window: 8192, rank: 100})
			if got := b.localContextWindow(string(provider.ID), "m"); got != 8192 {
				t.Fatalf("closed cached window = %d", got)
			}
			if _, start := b.localWindows.lookup(localKey(provider, "unseen"), time.Now()); start {
				t.Fatal("closed cache admitted an unseen key")
			}
			if b.localWindows.completion(key) != done || requests.Load() != count {
				t.Fatal("closed cache started another probe")
			}
			shutdown() // The permanent fence also permits repeated closes.
		})
	}
	var absent *localWindowCache
	absent.close()
}
