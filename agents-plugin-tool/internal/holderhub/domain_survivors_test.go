package holderhub

import (
	"github.com/kang-sw/devenv/internal/wsholder"
	"testing"
)

func TestFullStopCountsDomainSurvivorOnce(t *testing.T) {
	legacy := wsholder.New(wsholder.Options{Dir: t.TempDir()})
	h := New(Options{Legacy: legacy})
	defer h.Close()
	called := 0
	h.SetDomainSurvivors(func() []wsholder.StopFailure {
		called++
		_ = h.Snapshot() // Callback cannot run under the hub mutex.
		return []wsholder.StopFailure{{Info: wsholder.Info{ID: "ended"}, LockDomain: "unknown", Error: "domain emptiness is unknown"}}
	})
	result, release := h.StopAllFenced()
	if called != 1 || len(result.Remaining) != 1 || result.Remaining[0].LockDomain != "unknown" {
		t.Fatalf("calls=%d result=%+v", called, result)
	}
	if !h.stopping {
		t.Fatal("full-stop launch fence dropped")
	}
	release()
	if h.stopping {
		t.Fatal("partial stop did not reopen admission")
	}
}
