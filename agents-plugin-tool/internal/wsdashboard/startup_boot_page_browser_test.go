//go:build browser

package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wssplash"
)

// bootFront is one origin whose daemon restarts under the browser. Every page
// request runs the production daemonHandlerSwitcher; ready swaps in the fixture
// daemon's own handler, as StartDaemon does.
type bootFront struct {
	full http.Handler

	mu       sync.Mutex
	status   *startupStatusState
	switcher *daemonHandlerSwitcher
	// flapping restarts a ready daemon at the next navigation, so a reload that
	// /health 200 allowed lands on the boot page again.
	flapping bool
	// unreachable cuts /health connections, as a listener restart does.
	unreachable bool
}

// restart begins a new startup; the caller holds mu or owns f alone.
func (f *bootFront) restart(stage string) {
	f.status = newStartupStatusState(os.Getpid(), "boot-fixture", false)
	f.status.setStage(stage)
	f.switcher = newDaemonHandlerSwitcher(f.status)
}

func (f *bootFront) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if f.flapping && f.switcher.full.Load() != nil && documentNavigation(r) {
		f.restart(wssplash.StageAgents)
	}
	switcher, cut := f.switcher, f.unreachable && r.URL.Path == "/health"
	f.mu.Unlock()
	if cut {
		panic(http.ErrAbortHandler)
	}
	switcher.ServeHTTP(w, r)
}

// control is the script's side channel, on an origin of its own so that the
// pages under test never reach it.
func (f *bootFront) control(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	arg := r.URL.Query().Get("v")
	switch r.URL.Path {
	case "/restart":
		f.restart(arg)
	case "/stage":
		f.status.setStage(arg)
	case "/ready":
		if !f.switcher.swap(f.full) {
			http.Error(w, "the switcher is not starting", http.StatusConflict)
			return
		}
	case "/abort":
		f.switcher.abort()
	case "/flapping":
		f.flapping = arg == "on"
	case "/unreachable":
		f.unreachable = arg == "on"
	default:
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// runStartupBootBrowser runs one scenario of the boot page script against a
// restartable daemon that starts out ready.
func runStartupBootBrowser(t *testing.T, scenario string) {
	t.Helper()
	runPageBrowser(t, "testdata/startup-boot-page.browser.cjs", func(f *pageFixture) {
		addLivePeer(t, f)
		front := &bootFront{full: f.d.Handler()}
		front.restart(wssplash.StageLock)
		if !front.switcher.swap(front.full) {
			t.Fatal("a new switcher refused the daemon handler")
		}
		pages := httptest.NewServer(front)
		t.Cleanup(pages.Close)
		control := httptest.NewServer(http.HandlerFunc(front.control))
		t.Cleanup(control.Close)
		config, err := json.Marshal(map[string]any{
			"scenario": scenario, "control": control.URL,
			"pollMs": startupBootPollMs, "stallMs": startupBootStallMs,
			"minMs": startupBootReloadMinMs, "resetMs": startupBootReloadResetMs,
			"storeKey": startupBootReloadKey, "total": wssplash.TotalStages,
			// Not a WS_ name: TestMain clears those it does not list.
			"shots": os.Getenv("STARTUP_BOOT_SHOTS"),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("WS_STARTUP_BOOT_FIXTURE", string(config))
		f.base = pages.URL
	})
}

// A session frame reloaded during a daemon restart shows the boot page inside
// the shell, follows the startup through a cutover, a lost connection and an
// abort, and then becomes the session page the shell drives again.
func TestStartupBootPageShellRecoveryBrowser(t *testing.T) {
	runStartupBootBrowser(t, "recovery")
}

// Picking another session while the frame shows the boot page leaves it at once,
// whether or not the daemon is ready by then.
func TestStartupBootPageSessionSwitchBrowser(t *testing.T) {
	runStartupBootBrowser(t, "switch")
}

// Reloads that land back on the boot page wait twice as long each time.
func TestStartupBootPageReloadBackoffBrowser(t *testing.T) {
	runStartupBootBrowser(t, "backoff")
}

// A sandboxed frame with an opaque origin keeps the page it was served.
func TestStartupBootPageOpaqueFrameBrowser(t *testing.T) {
	runStartupBootBrowser(t, "opaque")
}
