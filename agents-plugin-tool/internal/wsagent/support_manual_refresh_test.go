package wsagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func manualRefreshFixture(t *testing.T, mode string) (*Support, *codexProbeTestServer) {
	t.Helper()
	clearCodexSessionChoices("")
	t.Cleanup(func() { clearCodexSessionChoices("") })
	now := time.Now()
	s := hostedChoicesSupport(t, &now)
	delete(s.opts.Runner.opts.Backends, BackendAgy)
	home := os.Getenv("CODEX_HOME")
	writeValidCodexAuth(t, home)
	if err := os.WriteFile(filepath.Join(home, "models_cache.json"), []byte(`{"models":[{"slug":"stale-model","visibility":"list"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	srv := startCodexProbeTestServer(t)
	t.Setenv(envCodexProbeFake, "1")
	t.Setenv(envCodexProbeAddr, srv.addr)
	t.Setenv(envCodexProbeMode, mode)
	// hostedChoicesSupport stubs lookPath to a nonexistent /usr/local/bin
	// path. On Windows harnessCommandFor resolves even an absolute command
	// through lookPath (PATHEXT and .cmd shims), and the probe then requires
	// the resolved file to exist, so the fake binary must resolve to itself.
	fake := fakeCodexCommand(t)
	setLookPath(t, func(name string) (string, error) {
		if name == fake {
			return fake, nil
		}
		return "/usr/local/bin/" + filepath.Base(name), nil
	})
	reg := s.opts.Runner.opts.Backends[BackendCodex]
	reg.Backend = CodexBackend{Command: fake, ResolveCodexHome: func() string { return home }}
	s.opts.Runner.opts.Backends[BackendCodex] = reg
	return s, srv
}
func postModelRefresh(s *Support) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/support/choices/refresh", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}
func TestSupportManualRefresh(t *testing.T) {
	for _, mode := range []string{"", "models_error", "empty_models"} {
		t.Run("probe_"+mode, func(t *testing.T) {
			s, srv := manualRefreshFixture(t, mode)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/support/choices", nil))
			if w.Code != 200 || !strings.Contains(w.Body.String(), "stale-model") || srv.startedCount() != 0 {
				t.Fatalf("normal GET: %d %s probes=%d", w.Code, w.Body, srv.startedCount())
			}
			w = postModelRefresh(s)
			if w.Code != 200 {
				t.Fatalf("refresh: %d %s", w.Code, w.Body)
			}
			h := harnessByName(t, s.Choices(context.Background()), BackendCodex)
			want := "gpt-5.3-codex"
			if mode != "" {
				want = "stale-model"
			}
			if len(h.Models) == 0 || h.Models[0].ID != want || h.Error != "" {
				t.Fatalf("refreshed choices: %+v", h)
			}
			if srv.startedCount() != 1 {
				t.Fatalf("probes=%d", srv.startedCount())
			}
		})
	}
}
func TestSupportManualRefreshMethod(t *testing.T) {
	s, _ := manualRefreshFixture(t, "")
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, "/support/choices/refresh", nil))
		if w.Code != 405 {
			t.Fatalf("%s: %d", method, w.Code)
		}
	}
}

func TestSupportManualRefreshRequiresJSON(t *testing.T) {
	s, srv := manualRefreshFixture(t, "")
	req := httptest.NewRequest(http.MethodPost, "/support/choices/refresh", strings.NewReader("{}"))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || srv.startedCount() != 0 {
		t.Fatalf("headerless POST: status=%d probes=%d", w.Code, srv.startedCount())
	}
	w = postModelRefresh(s)
	if w.Code != http.StatusOK || srv.startedCount() != 1 {
		t.Fatalf("JSON POST: status=%d probes=%d", w.Code, srv.startedCount())
	}
}
func TestSupportManualRefreshCoalesces(t *testing.T) {
	s, srv := manualRefreshFixture(t, "hold_models")
	gate := srv.holdNext("gate_models")
	released := false
	defer func() {
		if released {
			return
		}
		// The server's cleanup closes gates still queued; withdraw this one
		// first so a failure before the event arrives closes it only once.
		srv.mu.Lock()
		srv.gates["gate_models"] = slices.DeleteFunc(srv.gates["gate_models"], func(ch chan struct{}) bool { return ch == gate })
		srv.mu.Unlock()
		close(gate)
	}()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postModelRefresh(s) }()
	srv.waitEvent(t, "gate_models")
	// A canceled HTTP waiter still joins the active all-harness operation.
	// Its response establishes registration before releasing the child.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/support/choices/refresh", strings.NewReader("{}")).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	canceled := httptest.NewRecorder()
	s.ServeHTTP(canceled, req)
	if canceled.Code != http.StatusGatewayTimeout {
		t.Fatalf("canceled waiter: %d", canceled.Code)
	}
	close(gate)
	released = true
	w := waitCodexProbeResult(t, done, "manual refresh completion")
	if w.Code != 200 || srv.startedCount() != 1 {
		t.Fatalf("status=%d probes=%d", w.Code, srv.startedCount())
	}
	wstestutil.Wait(t, "refresh idle", func() (bool, string) {
		s.refreshMu.Lock()
		defer s.refreshMu.Unlock()
		return len(s.refresh) == 0, "refresh active"
	})
}
