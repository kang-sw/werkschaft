package wsdashboard

import (
	"net/http"
	"sync"
	"testing"
)

// TestWorkflowModeAcceptanceHTTPSetResetWakesChanged drives the real
// /api/config/set and /api/config/reset routes: each successful
// workflow.mode mutation fires the backend Changed wake exactly once
// with the workflow.mode key (the hook cmd wires to the runner's
// RefreshWorkflowModes), a rejected write fires nothing, and the
// snapshot reflects each settled state.
func TestWorkflowModeAcceptanceHTTPSetResetWakesChanged(t *testing.T) {
	backend, _ := workflowModeTestBackend(t)
	var mu sync.Mutex
	var keys []string
	backend.Changed = func(key string) {
		mu.Lock()
		defer mu.Unlock()
		keys = append(keys, key)
	}
	f := startPageFixture(t, func(o *DaemonOptions) { o.Config = backend })
	worktree := settingsID("worktree", f.project)

	wakes := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), keys...)
	}

	workflowModeExpectStatus(t, "set global vanilla", workflowModeMutate(t, f.d, "set",
		`{"scope":"global","key":"workflow.mode","value":"vanilla"}`), http.StatusOK, "")
	if got := wakes(); len(got) != 1 || got[0] != "workflow.mode" {
		t.Fatalf("wakes after set = %v, want [workflow.mode]", got)
	}

	workflowModeExpectStatus(t, "reset global", workflowModeMutate(t, f.d, "reset",
		`{"scope":"global","key":"workflow.mode"}`), http.StatusOK, "")
	if got := wakes(); len(got) != 2 || got[1] != "workflow.mode" {
		t.Fatalf("wakes after reset = %v, want two workflow.mode wakes", got)
	}

	// A rejected value mutates nothing and wakes nothing.
	workflowModeExpectStatus(t, "invalid set", workflowModeMutate(t, f.d, "set",
		`{"scope":"global","key":"workflow.mode","value":"bogus"}`), http.StatusBadRequest, "invalid_request")
	if got := wakes(); len(got) != 2 {
		t.Fatalf("invalid write woke %v, want still two wakes", got)
	}

	// The settled snapshot shows the reset state: builtin wsflow config
	// over the fixture's plain-folder fallback (effective vanilla).
	global, mode := workflowModeSnapshotViaHTTP(t, f.d,
		"?scope=builtin&worktree="+worktree)
	workflowModeExpect(t, "post-reset snapshot", global, mode,
		wfGlobalBuiltin, wfPlainFallback)
}
