package mcp

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type nsBindCall struct{ board, previous, child string }

// nsHost wraps the recovery fixture host so ContinueBoardSidecar and
// ReserveBoardSidecarReplacement can be scripted while spawn, bind CAS,
// admission and retirement stay production code (counted, then delegated).
type nsHost struct {
	*exploreTestHost

	mu sync.Mutex
	// continueMode: "" delegates to the real runner, "rotated" always returns
	// the rotation sentinel, "unavailable" returns ErrBoardSidecarUnavailable.
	continueMode string
	// reserveErr, when set, replaces the real reservation (nil release).
	reserveErr error
	// postAdmitFail fails creation after a successful admission.
	postAdmitFail bool

	continues int
	reserves  int
	releases  int
	spawns    int
	retires   []string
	binds     []nsBindCall
}

type nsCounts struct{ continues, reserves, releases, spawns, retires int }

func (h *nsHost) counts() nsCounts {
	h.mu.Lock()
	defer h.mu.Unlock()
	return nsCounts{h.continues, h.reserves, h.releases, h.spawns, len(h.retires)}
}

func (h *nsHost) setMode(continueMode string, reserveErr error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.continueMode, h.reserveErr = continueMode, reserveErr
}

func (h *nsHost) ContinueBoardSidecar(c wsagent.AgentCaller, child, prompt string, turn *wsagent.OwnedTurn) error {
	h.mu.Lock()
	h.continues++
	mode := h.continueMode
	h.mu.Unlock()
	switch mode {
	case "rotated":
		return wsagent.ErrBoardSidecarMCPNamespaceRotated
	case "unavailable":
		return wsagent.ErrBoardSidecarUnavailable
	}
	return h.Runner.ContinueBoardSidecar(c, child, prompt, turn)
}

func (h *nsHost) ReserveBoardSidecarReplacement(c wsagent.AgentCaller, child, prompt string, turn *wsagent.OwnedTurn) (func(), error) {
	h.mu.Lock()
	h.reserves++
	injected := h.reserveErr
	h.mu.Unlock()
	if injected != nil {
		return nil, injected
	}
	release, err := h.Runner.ReserveBoardSidecarReplacement(c, child, prompt, turn)
	if release == nil {
		return nil, err
	}
	return func() {
		release()
		h.mu.Lock()
		h.releases++
		h.mu.Unlock()
	}, err
}

func (h *nsHost) AgentSpawnPlaybook(c wsagent.AgentCaller, req wsagent.AgentPlaybookSpawnRequest, render wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error) {
	h.mu.Lock()
	h.spawns++
	h.mu.Unlock()
	return h.exploreTestHost.AgentSpawnPlaybook(c, req, func(caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
		pb, err := render(caller, ref, resolve)
		if err != nil {
			return pb, err
		}
		admit := pb.Admit
		pb.Admit = func(child string) error {
			if err := admit(child); err != nil {
				return err
			}
			h.mu.Lock()
			fail := h.postAdmitFail
			h.mu.Unlock()
			if fail {
				return errors.New("fixture creation failed after admission")
			}
			return nil
		}
		return pb, nil
	})
}

func (h *nsHost) BindBoardSidecarPrompt(boardKey, previousKey, childKey string, base wsagent.BoardSidecarPromptBase) error {
	h.mu.Lock()
	h.binds = append(h.binds, nsBindCall{boardKey, previousKey, childKey})
	h.mu.Unlock()
	return h.Runner.BindBoardSidecarPrompt(boardKey, previousKey, childKey, base)
}

func (h *nsHost) RetireBoardSidecar(board, child string) {
	h.mu.Lock()
	h.retires = append(h.retires, child)
	h.mu.Unlock()
	h.Runner.RetireBoardSidecar(board, child)
}

func (h *nsHost) bindFor(child string) (nsBindCall, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, b := range h.binds {
		if b.child == child {
			return b, true
		}
	}
	return nsBindCall{}, false
}

func (h *nsHost) retired() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.retires...)
}

// nsSetup installs the wrapper before the first spawn (never swapped back),
// binds a first executor under base A, and returns it with zeroed counters
// relative to the returned baseline.
func nsSetup(t *testing.T) (*executeRecovery, *nsHost, *executeWorker, nsCounts) {
	t.Helper()
	f := newExecuteRecovery(t)
	host := &nsHost{exploreTestHost: f.host}
	f.server.agents = host
	setExecutePromptBase(f, promptTestBaseA)
	w1 := promptSpawnAndComplete(t, f)
	return f, host, w1, host.counts()
}

func nsWaitCounts(t *testing.T, host *nsHost, what string, ok func(nsCounts) bool) nsCounts {
	t.Helper()
	var got nsCounts
	wstestutil.Wait(t, what, func() (bool, string) {
		got = host.counts()
		return ok(got), what
	})
	return got
}

func nsAssertPredecessorKept(t *testing.T, f *executeRecovery, w1 *executeWorker) {
	t.Helper()
	lead := promptLeadRow(t, f)
	if lead.BoardSidecarKey != w1.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w1.key) {
		t.Fatalf("binding moved: (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
	}
	if f.row(t, w1.id).ClosedAt != "" {
		t.Fatal("predecessor was retired")
	}
}

func TestWhiteboardExecuteMCPNamespaceRotationReplacesExecutor(t *testing.T) {
	f, host, w1, base := nsSetup(t)
	host.setMode("rotated", nil)
	call := f.execute(t, context.Background(), executeArgs())
	w2 := f.worker(t, call)
	if w2.key == w1.key {
		t.Fatal("rotation reused the stale executor")
	}
	completeRecoveryCall(t, w2, call)
	got := nsWaitCounts(t, host, "reservation released", func(c nsCounts) bool {
		return c.releases == base.releases+1 && c.retires == base.retires+1
	})
	if got.continues != base.continues+1 || got.reserves != base.reserves+1 || got.spawns != base.spawns+1 {
		t.Fatalf("counts = %+v, base %+v", got, base)
	}
	bind, ok := host.bindFor(w2.key)
	if !ok || bind.previous != w1.key || bind.board != f.key {
		t.Fatalf("bind = %+v (found %v), want previous %q board %q", bind, ok, w1.key, f.key)
	}
	if r := host.retired(); len(r) != 1 || r[0] != w1.key {
		t.Fatalf("retired = %v, want only %q", r, w1.key)
	}
	promptWaitClosed(t, f, w1)
	lead := promptLeadRow(t, f)
	if lead.BoardSidecarKey != w2.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w2.key) {
		t.Fatalf("replacement binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
	}
	if len(f.backend.snapshot()) != 2 {
		t.Fatal("rotation did not start exactly one fresh process")
	}
}

func TestWhiteboardExecuteMCPNamespaceSingleReplaceBound(t *testing.T) {
	f, host, w1, base := nsSetup(t)
	// The fake would return the sentinel on every Continue; the fresh
	// executor receives its prompt through spawn, so there is no loop.
	host.setMode("rotated", nil)
	call := f.execute(t, context.Background(), executeArgs())
	w2 := f.worker(t, call)
	completeRecoveryCall(t, w2, call)
	promptWaitClosed(t, f, w1)
	got := nsWaitCounts(t, host, "release", func(c nsCounts) bool { return c.releases == base.releases+1 })
	if got.continues != base.continues+1 || got.spawns != base.spawns+1 || got.reserves != base.reserves+1 {
		t.Fatalf("counts = %+v, base %+v", got, base)
	}
	if len(f.host.spawned) != 0 {
		t.Fatal("unexpected extra spawn outcome")
	}
}

func TestWhiteboardExecuteMCPNamespaceSpawnFailureFailsClosed(t *testing.T) {
	f, host, w1, base := nsSetup(t)
	host.setMode("rotated", nil)
	f.host.refuse = errors.New("fixture spawn refused")
	got := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
	if got.Status != "failed" || !strings.Contains(got.Error, "spawn refused") {
		t.Fatalf("spawn refusal = %+v", got)
	}
	promptDrainFailedSpawn(t, f)
	f.host.refuse = nil
	c := nsWaitCounts(t, host, "release", func(c nsCounts) bool { return c.releases == base.releases+1 })
	if c.retires != base.retires || c.spawns != base.spawns+1 || c.continues != base.continues+1 {
		t.Fatalf("counts after failure = %+v, base %+v", c, base)
	}
	nsAssertPredecessorKept(t, f, w1)
	// Fail closed: the next call retries replacement instead of continuing.
	call := f.execute(t, context.Background(), executeArgs())
	w2 := f.worker(t, call)
	if w2.key == w1.key {
		t.Fatal("retry reused the stale executor")
	}
	completeRecoveryCall(t, w2, call)
	promptWaitClosed(t, f, w1)
	c = nsWaitCounts(t, host, "retry release", func(c nsCounts) bool { return c.releases == base.releases+2 })
	if c.reserves != base.reserves+2 || c.spawns != base.spawns+2 || c.retires != base.retires+1 || c.continues != base.continues+2 {
		t.Fatalf("counts after retry = %+v, base %+v", c, base)
	}
}

func TestWhiteboardExecuteMCPNamespaceFailedAdmissionRollback(t *testing.T) {
	f, host, w1, base := nsSetup(t)
	host.setMode("rotated", nil)
	host.mu.Lock()
	host.postAdmitFail = true
	host.mu.Unlock()
	got := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
	if got.Status != "failed" {
		t.Fatalf("post-admission failure = %+v", got)
	}
	promptDrainFailedSpawn(t, f)
	// Same as the digest path: the failed child's binding and digest are
	// cleared and the CAS-winning transfer retired the predecessor once.
	lead := promptLeadRow(t, f)
	if lead.BoardSidecarKey != "" || lead.BoardSidecarPromptDigest != "" {
		t.Fatalf("rollback left binding (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
	}
	promptWaitClosed(t, f, w1)
	c := nsWaitCounts(t, host, "release", func(c nsCounts) bool { return c.releases == base.releases+1 })
	if c.retires != base.retires+1 || c.spawns != base.spawns+1 {
		t.Fatalf("counts = %+v, base %+v", c, base)
	}
	// With no bound executor the next call spawns fresh without Continue.
	host.mu.Lock()
	host.postAdmitFail = false
	host.mu.Unlock()
	call := f.execute(t, context.Background(), executeArgs())
	w2 := f.worker(t, call)
	if w2.key == w1.key {
		t.Fatal("rollback state reused a dead identity")
	}
	completeRecoveryCall(t, w2, call)
	if c := host.counts(); c.continues != base.continues+1 {
		t.Fatalf("continue called with no bound executor: %+v", c)
	}
}

func TestWhiteboardExecuteMCPNamespaceReserveUnavailableStillSpawns(t *testing.T) {
	f, host, w1, base := nsSetup(t)
	host.setMode("rotated", wsagent.ErrBoardSidecarUnavailable)
	call := f.execute(t, context.Background(), executeArgs())
	w2 := f.worker(t, call)
	if w2.key == w1.key {
		t.Fatal("unavailable reservation reused the stale executor")
	}
	completeRecoveryCall(t, w2, call)
	promptWaitClosed(t, f, w1)
	c := host.counts()
	if c.reserves != base.reserves+1 || c.spawns != base.spawns+1 || c.continues != base.continues+1 {
		t.Fatalf("counts = %+v, base %+v", c, base)
	}
}

func TestWhiteboardExecuteMCPNamespaceReserveErrorNoSpawn(t *testing.T) {
	f, host, w1, base := nsSetup(t)
	host.setMode("rotated", errors.New("fixture busy conflict"))
	got := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
	if got.Status != "failed" || !strings.Contains(got.Error, "busy conflict") {
		t.Fatalf("reserve error = %+v", got)
	}
	c := host.counts()
	if c.spawns != base.spawns || c.reserves != base.reserves+1 || c.retires != base.retires || c.continues != base.continues+1 {
		t.Fatalf("counts = %+v, base %+v", c, base)
	}
	if len(f.host.spawned) != 0 || len(f.backend.snapshot()) != 1 {
		t.Fatal("reserve error still spawned a replacement")
	}
	nsAssertPredecessorKept(t, f, w1)
}

func TestWhiteboardExecuteMCPNamespaceRegressionPaths(t *testing.T) {
	t.Run("continue success", func(t *testing.T) {
		f, host, w1, base := nsSetup(t)
		call := f.execute(t, context.Background(), executeArgs())
		w1.next(t)
		completeRecoveryCall(t, w1, call)
		c := host.counts()
		if c.continues != base.continues+1 || c.reserves != base.reserves || c.spawns != base.spawns || c.retires != base.retires {
			t.Fatalf("counts = %+v, base %+v", c, base)
		}
		nsAssertPredecessorKept(t, f, w1)
	})

	t.Run("unavailable spawns without reserve", func(t *testing.T) {
		f, host, w1, base := nsSetup(t)
		host.setMode("unavailable", nil)
		call := f.execute(t, context.Background(), executeArgs())
		w2 := f.worker(t, call)
		if w2.key == w1.key {
			t.Fatal("unavailable reused the executor")
		}
		completeRecoveryCall(t, w2, call)
		promptWaitClosed(t, f, w1)
		c := host.counts()
		if c.continues != base.continues+1 || c.reserves != base.reserves || c.spawns != base.spawns+1 {
			t.Fatalf("counts = %+v, base %+v", c, base)
		}
	})

	t.Run("digest mismatch reserves without continue", func(t *testing.T) {
		f, host, w1, base := nsSetup(t)
		setExecutePromptBase(f, promptTestBaseB)
		call := f.execute(t, context.Background(), executeArgs())
		w2 := f.worker(t, call)
		if w2.key == w1.key {
			t.Fatal("digest mismatch reused the executor")
		}
		completeRecoveryCall(t, w2, call)
		promptWaitClosed(t, f, w1)
		c := nsWaitCounts(t, host, "release", func(c nsCounts) bool { return c.releases == base.releases+1 })
		if c.continues != base.continues || c.reserves != base.reserves+1 || c.spawns != base.spawns+1 {
			t.Fatalf("counts = %+v, base %+v", c, base)
		}
	})
}
