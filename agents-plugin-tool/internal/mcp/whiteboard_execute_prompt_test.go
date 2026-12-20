package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	promptTestBaseA = wsagent.BoardSidecarPromptBase("executor-v1\x00grammar-v1")
	promptTestBaseB = wsagent.BoardSidecarPromptBase("executor-v2\x00grammar-v1")
)

// promptReplacementHost wraps the real recovery Runner so replacement
// failures can be injected at render, bind and post-admission boundaries
// while spawn, CAS, retirement and cleanup stay production code.
type promptReplacementHost struct {
	*exploreTestHost
	// Set before the dispatch goroutine launches and cleared after its
	// result is awaited, so plain fields are race-free here.
	mode          string
	failBind      bool
	successor     string
	successorBase wsagent.BoardSidecarPromptBase
	renderEntered chan struct{}
	renderRelease chan struct{}

	mu             sync.Mutex
	admitted       string
	admittedDigest string
}

func (h *promptReplacementHost) admittedKey() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.admitted
}

func (h *promptReplacementHost) admittedDigestValue() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.admittedDigest
}

// clearFaults disarms every injected fault. Call only at a synchronous
// boundary (the failed dispatch has been awaited and its spawn drained),
// so the plain fault fields are never raced by a live dispatch. The host
// pointer installed on the server is never swapped back: async worker-row
// readers dereference it concurrently with any later write.
func (h *promptReplacementHost) clearFaults() {
	h.mode = ""
	h.failBind = false
	h.successor = ""
	h.successorBase = ""
}

func (h *promptReplacementHost) AgentSpawnPlaybook(c wsagent.AgentCaller, req wsagent.AgentPlaybookSpawnRequest, render wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error) {
	return h.exploreTestHost.AgentSpawnPlaybook(c, req, func(caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
		switch h.mode {
		case "render":
			return wsagent.AgentPlaybook{}, errors.New("fixture render failed")
		case "cancel-render":
			select {
			case h.renderEntered <- struct{}{}:
			default:
			}
			<-h.renderRelease
		}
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
			h.admitted = child
			if rec, ok := h.Runner.RecordByReplyID(wsmailbox.ReplyID(caller.PolicyKey)); ok {
				h.admittedDigest = rec.BoardSidecarPromptDigest
			}
			h.mu.Unlock()
			switch h.mode {
			case "postadmit":
				return errors.New("fixture creation failed after admission")
			case "successor":
				if err := h.Runner.BindBoardSidecarPrompt(caller.PolicyKey, child, h.successor, h.successorBase); err != nil {
					return err
				}
				return errors.New("fixture creation failed after admission")
			}
			return nil
		}
		return pb, nil
	})
}

func (h *promptReplacementHost) BindBoardSidecarPrompt(boardKey, previousKey, childKey string, base wsagent.BoardSidecarPromptBase) error {
	if h.failBind && childKey != "" {
		return errors.New("fixture binding CAS failed")
	}
	return h.Runner.BindBoardSidecarPrompt(boardKey, previousKey, childKey, base)
}

func setExecutePromptBase(f *executeRecovery, base wsagent.BoardSidecarPromptBase) {
	f.server.boardSidecarPromptBase = base
}

func promptLeadRow(t *testing.T, f *executeRecovery) wsagent.Record {
	t.Helper()
	return f.row(t, wsmailbox.ReplyID(f.key))
}

func promptWaitClosed(t *testing.T, f *executeRecovery, w *executeWorker) {
	t.Helper()
	wstestutil.Wait(t, "predecessor retired", func() (bool, string) {
		rec := f.row(t, w.id)
		return rec.ClosedAt != "", "predecessor still open"
	})
}

func sameSidecarRoute(a, b wsagent.Record) bool {
	return a.Backend == b.Backend && a.Profile == b.Profile && a.Tier == b.Tier &&
		a.TierBundle == b.TierBundle && a.TierBundleTier == b.TierBundleTier &&
		a.RootLeadHarness == b.RootLeadHarness && a.SpawnerBackend == b.SpawnerBackend &&
		a.Model == b.Model && a.Provider == b.Provider && a.Effort == b.Effort
}

func promptSpawnAndComplete(t *testing.T, f *executeRecovery) *executeWorker {
	t.Helper()
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	completeRecoveryCall(t, w, call)
	return w
}

func promptDrainFailedSpawn(t *testing.T, f *executeRecovery) exploreTestSpawn {
	t.Helper()
	spawn := receiveMCPResearch(t, "failed replacement spawn", f.host.spawned)
	if spawn.err == nil {
		t.Fatalf("failed spawn reported success: %+v", spawn.res)
	}
	return spawn
}

func TestWhiteboardExecutePromptMismatchRespawnsIdle(t *testing.T) {
	f := newExecuteRecovery(t)
	setExecutePromptBase(f, promptTestBaseA)
	w1 := promptSpawnAndComplete(t, f)
	lead := promptLeadRow(t, f)
	route := f.row(t, w1.id)
	if lead.BoardSidecarKey != w1.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w1.key) {
		t.Fatalf("first binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
	}
	// Matching digest reuses the same child and process.
	call := f.execute(t, context.Background(), executeArgs())
	w1.next(t)
	completeRecoveryCall(t, w1, call)
	if len(f.backend.snapshot()) != 1 || len(f.host.spawned) != 0 {
		t.Fatal("matching digest respawned the executor")
	}
	// Changed base resources replace the idle predecessor: fresh child,
	// same route (no in-place rotation), CAS-persisted new fingerprint.
	setExecutePromptBase(f, promptTestBaseB)
	call = f.execute(t, context.Background(), executeArgs())
	w2 := f.worker(t, call)
	if w2.key == w1.key {
		t.Fatal("digest mismatch reused the stale executor")
	}
	next := f.row(t, w2.id)
	if next.Backend != route.Backend || next.Tier != route.Tier || next.Model != route.Model || next.Provider != route.Provider {
		t.Fatalf("mismatch rotated route instead of respawning: %+v vs %+v", next, route)
	}
	lead = promptLeadRow(t, f)
	if lead.BoardSidecarKey != w2.key || lead.BoardSidecarPromptDigest != promptTestBaseB.BoundTo(w2.key) {
		t.Fatalf("replacement binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
	}
	promptWaitClosed(t, f, w1)
	completeRecoveryCall(t, w2, call)
	if len(f.backend.snapshot()) != 2 {
		t.Fatal("mismatch did not start exactly one fresh process")
	}
	// The replacement now matches and is reused.
	call = f.execute(t, context.Background(), executeArgs())
	w2.next(t)
	completeRecoveryCall(t, w2, call)
	if len(f.backend.snapshot()) != 2 || len(f.host.spawned) != 0 {
		t.Fatal("replacement digest did not stick for reuse")
	}
}

func TestWhiteboardExecutePromptLegacyEmptyAndOldWriterTransfer(t *testing.T) {
	t.Run("legacy empty digest refreshes once", func(t *testing.T) {
		f := newExecuteRecovery(t)
		setExecutePromptBase(f, "")
		w1 := promptSpawnAndComplete(t, f)
		if lead := promptLeadRow(t, f); lead.BoardSidecarKey != w1.key || lead.BoardSidecarPromptDigest != "" {
			t.Fatalf("unavailable-era binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
		}
		setExecutePromptBase(f, promptTestBaseA)
		call := f.execute(t, context.Background(), executeArgs())
		w2 := f.worker(t, call)
		if w2.key == w1.key {
			t.Fatal("legacy empty digest was reused instead of refreshed")
		}
		promptWaitClosed(t, f, w1)
		if lead := promptLeadRow(t, f); lead.BoardSidecarKey != w2.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w2.key) {
			t.Fatalf("legacy refresh binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
		}
		completeRecoveryCall(t, w2, call)
		call = f.execute(t, context.Background(), executeArgs())
		w2.next(t)
		completeRecoveryCall(t, w2, call)
		if len(f.backend.snapshot()) != 2 {
			t.Fatal("legacy refresh repeated on the next dispatch")
		}
	})

	t.Run("old writer key transfer retaining stale digest refreshes", func(t *testing.T) {
		f := newExecuteRecovery(t)
		setExecutePromptBase(f, promptTestBaseA)
		w1 := promptSpawnAndComplete(t, f)
		firstKey := w1.key
		staleDigest := promptLeadRow(t, f).BoardSidecarPromptDigest
		if staleDigest != promptTestBaseA.BoundTo(firstKey) {
			t.Fatalf("pre-transfer digest = %q", staleDigest)
		}
		// Close the first executor ordinarily; the next dispatch's
		// unavailable-child recovery spawns a real second executor.
		if _, err := f.host.CloseConversation(w1.id); err != nil {
			t.Fatal(err)
		}
		promptWaitClosed(t, f, w1)
		call := f.execute(t, context.Background(), executeArgs())
		w2 := f.worker(t, call)
		completeRecoveryCall(t, w2, call)
		if lead := promptLeadRow(t, f); lead.BoardSidecarKey != w2.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w2.key) {
			t.Fatalf("second binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
		}
		// Prove the second child reusable before the transfer: a
		// matching dispatch continues it in place (same route, no spawn).
		route2 := f.row(t, w2.id)
		call = f.execute(t, context.Background(), executeArgs())
		w2.next(t)
		completeRecoveryCall(t, w2, call)
		if len(f.backend.snapshot()) != 2 || len(f.host.spawned) != 0 {
			t.Fatal("second executor was not reusable before transfer")
		}
		// Simulate an older writer: from its (firstKey, staleDigest)
		// snapshot it rewrites the lead row changing only the child
		// key to the second executor; the digest survives verbatim.
		leadID := wsmailbox.ReplyID(f.key)
		rewriteLeadKey := func(key string) {
			row, found, err := f.db.Record(context.Background(), leadID)
			if err != nil || !found {
				t.Fatalf("lead row: found=%v err=%v", found, err)
			}
			var lead wsagent.Record
			if err := json.Unmarshal(row.JSON, &lead); err != nil {
				t.Fatal(err)
			}
			lead.BoardSidecarKey = key
			lead.BoardSidecarPromptDigest = staleDigest
			raw, err := json.Marshal(lead)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.db.PutRecord(context.Background(), leadID, row.SessionGen, raw); err != nil {
				t.Fatal(err)
			}
		}
		rewriteLeadKey(firstKey)
		rewriteLeadKey(w2.key)
		if lead := promptLeadRow(t, f); lead.BoardSidecarKey != w2.key || lead.BoardSidecarPromptDigest != staleDigest {
			t.Fatalf("transferred binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
		}
		f.restart(t)
		setExecutePromptBase(f, promptTestBaseA)
		// After restart the binding must still name the healthy second
		// child: valid credential, live record, unchanged route. Only
		// the stale fingerprint can force the refresh below, so
		// ordinary missing-child recovery cannot mask a broken refresh.
		restarted := f.bound(t, w2)
		if restarted.ClosedAt != "" || !sameSidecarRoute(restarted, route2) {
			t.Fatalf("restarted second executor not reusable: %+v", restarted)
		}
		if err := f.server.recoverBoardExecutorKey(f.key, w2.key, restarted); err != nil {
			t.Fatalf("restarted second executor credential/binding invalid: %v", err)
		}
		if len(f.backend.snapshot()) != 2 || len(f.host.spawned) != 0 {
			t.Fatal("restart spawned or lost the second executor")
		}
		call = f.execute(t, context.Background(), executeArgs())
		w3 := f.worker(t, call)
		if w3.key == w2.key || w3.key == w1.key {
			t.Fatal("stale transferred fingerprint authorized a stale child")
		}
		if next := f.row(t, w3.id); !sameSidecarRoute(next, route2) {
			t.Fatalf("refresh rotated route instead of respawning: %+v vs %+v", next, route2)
		}
		if lead := promptLeadRow(t, f); lead.BoardSidecarKey != w3.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w3.key) {
			t.Fatalf("old-writer refresh binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
		}
		promptWaitClosed(t, f, w2)
		completeRecoveryCall(t, w3, call)
		call = f.execute(t, context.Background(), executeArgs())
		w3.next(t)
		completeRecoveryCall(t, w3, call)
		if len(f.backend.snapshot()) != 3 || len(f.host.spawned) != 0 {
			t.Fatal("old-writer refresh repeated on the next dispatch")
		}
	})
}

func TestWhiteboardExecutePromptBusyMismatchNoInterrupt(t *testing.T) {
	f := newExecuteRecovery(t)
	setExecutePromptBase(f, promptTestBaseA)
	w1 := promptSpawnAndComplete(t, f)
	// Occupy w1 with a matching dispatch, then change the base resources.
	call := f.execute(t, context.Background(), executeArgs())
	w1.next(t)
	setExecutePromptBase(f, promptTestBaseB)
	busy := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
	if busy.Status != "failed" || !strings.Contains(busy.Error, "busy") {
		t.Fatalf("busy mismatch = %+v", busy)
	}
	if lead := promptLeadRow(t, f); lead.BoardSidecarKey != w1.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w1.key) {
		t.Fatalf("busy mismatch changed binding: (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
	}
	if len(f.backend.snapshot()) != 1 || len(f.host.spawned) != 0 || f.row(t, w1.id).ClosedAt != "" {
		t.Fatal("busy mismatch interrupted or replaced the in-flight executor")
	}
	completeRecoveryCall(t, w1, call)
	// Idle again, the same mismatch now replaces it.
	call = f.execute(t, context.Background(), executeArgs())
	w2 := f.worker(t, call)
	if w2.key == w1.key {
		t.Fatal("idle mismatch after busy period did not respawn")
	}
	promptWaitClosed(t, f, w1)
	completeRecoveryCall(t, w2, call)
}

func TestWhiteboardExecutePromptUnavailableFailOpen(t *testing.T) {
	f := newExecuteRecovery(t)
	setExecutePromptBase(f, "")
	w := promptSpawnAndComplete(t, f)
	if lead := promptLeadRow(t, f); lead.BoardSidecarPromptDigest != "" {
		t.Fatalf("unavailable snapshot stored digest %q", lead.BoardSidecarPromptDigest)
	}
	// Fail-open reuse.
	call := f.execute(t, context.Background(), executeArgs())
	w.next(t)
	completeRecoveryCall(t, w, call)
	if len(f.backend.snapshot()) != 1 {
		t.Fatal("unavailable digest respawned the executor")
	}
	// Existing busy handling still applies.
	call = f.execute(t, context.Background(), executeArgs())
	w.next(t)
	busy := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
	if busy.Status != "failed" || !strings.Contains(busy.Error, "busy") {
		t.Fatalf("busy under unavailable digest = %+v", busy)
	}
	completeRecoveryCall(t, w, call)
	// Existing quota handling still applies: exhausted route errors in
	// place and leaves the binding untouched.
	rec := f.row(t, w.id)
	reset := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	f.quota.setAdmission(rec.Backend, rec.AccountSlotID, rec.Model, wslive.QuotaAdmission{Exhausted: true, Percent: 100, PercentKnown: true, ResetsAt: reset})
	quota := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
	if quota.Status != "failed" || !strings.Contains(quota.Error, "usage limit") {
		t.Fatalf("quota under unavailable digest = %+v", quota)
	}
	if lead := promptLeadRow(t, f); lead.BoardSidecarKey != w.key || len(f.host.spawned) != 0 || len(f.backend.snapshot()) != 1 {
		t.Fatal("quota error under unavailable digest replaced the executor")
	}
	f.quota.deleteAdmission(rec.Backend, rec.AccountSlotID, rec.Model)
	// Existing closed-child handling still applies.
	if _, err := f.host.CloseConversation(w.id); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "executor closed", func() (bool, string) {
		return f.row(t, w.id).ClosedAt != "", "still open"
	})
	call = f.execute(t, context.Background(), executeArgs())
	w2 := f.worker(t, call)
	if w2.key == w.key {
		t.Fatal("closed executor reused under unavailable digest")
	}
	completeRecoveryCall(t, w2, call)
	// A later available snapshot is rechecked on the next dispatch: the
	// empty digest bound under unavailability refreshes exactly once.
	setExecutePromptBase(f, promptTestBaseA)
	call = f.execute(t, context.Background(), executeArgs())
	w3 := f.worker(t, call)
	if w3.key == w2.key {
		t.Fatal("later available digest did not recheck the unavailable-era binding")
	}
	promptWaitClosed(t, f, w2)
	if lead := promptLeadRow(t, f); lead.BoardSidecarKey != w3.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w3.key) {
		t.Fatalf("recheck binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
	}
	completeRecoveryCall(t, w3, call)
	call = f.execute(t, context.Background(), executeArgs())
	w3.next(t)
	completeRecoveryCall(t, w3, call)
	if len(f.backend.snapshot()) != 3 {
		t.Fatal("available-digest recheck repeated unexpectedly")
	}
}

func TestWhiteboardExecutePromptFailedReplacement(t *testing.T) {
	setup := func(t *testing.T, f *executeRecovery) (*promptReplacementHost, *executeWorker) {
		t.Helper()
		host := &promptReplacementHost{exploreTestHost: f.host, renderEntered: make(chan struct{}, 1), renderRelease: make(chan struct{})}
		// Install once, before the first spawn, and never swap back:
		// async worker-row readers dereference server.agents.
		f.server.agents = host
		setExecutePromptBase(f, promptTestBaseA)
		w1 := promptSpawnAndComplete(t, f)
		setExecutePromptBase(f, promptTestBaseB)
		return host, w1
	}
	assertPredecessorKept := func(t *testing.T, f *executeRecovery, w1 *executeWorker) {
		t.Helper()
		lead := promptLeadRow(t, f)
		if lead.BoardSidecarKey != w1.key || lead.BoardSidecarPromptDigest != promptTestBaseA.BoundTo(w1.key) {
			t.Fatalf("failure transferred binding: (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
		}
		if f.row(t, w1.id).ClosedAt != "" || len(f.backend.snapshot()) != 1 {
			t.Fatal("failure retired or replaced the untransferred predecessor")
		}
	}
	assertPredecessorReusable := func(t *testing.T, f *executeRecovery, host *promptReplacementHost, w1 *executeWorker) {
		t.Helper()
		host.clearFaults()
		setExecutePromptBase(f, promptTestBaseA)
		call := f.execute(t, context.Background(), executeArgs())
		w1.next(t)
		completeRecoveryCall(t, w1, call)
		if len(f.backend.snapshot()) != 1 {
			t.Fatal("predecessor was not reusable after released replacement failure")
		}
	}

	t.Run("render failure", func(t *testing.T) {
		f := newExecuteRecovery(t)
		host, w1 := setup(t, f)
		host.mode = "render"
		got := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
		if got.Status != "failed" || !strings.Contains(got.Error, "render failed") {
			t.Fatalf("render failure = %+v", got)
		}
		promptDrainFailedSpawn(t, f)
		assertPredecessorKept(t, f, w1)
		assertPredecessorReusable(t, f, host, w1)
		// The guard was released: a later mismatch respawns normally.
		setExecutePromptBase(f, promptTestBaseB)
		call := f.execute(t, context.Background(), executeArgs())
		w2 := f.worker(t, call)
		if w2.key == w1.key {
			t.Fatal("replacement guard stayed held after render failure")
		}
		completeRecoveryCall(t, w2, call)
	})

	t.Run("spawn refusal", func(t *testing.T) {
		f := newExecuteRecovery(t)
		host, w1 := setup(t, f)
		f.host.refuse = errors.New("fixture spawn refused")
		got := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
		if got.Status != "failed" || !strings.Contains(got.Error, "spawn refused") {
			t.Fatalf("spawn refusal = %+v", got)
		}
		if spawn := promptDrainFailedSpawn(t, f); spawn.err != f.host.refuse {
			t.Fatalf("spawn error = %v", spawn.err)
		}
		f.host.refuse = nil
		assertPredecessorKept(t, f, w1)
		assertPredecessorReusable(t, f, host, w1)
	})

	t.Run("cancel during render", func(t *testing.T) {
		f := newExecuteRecovery(t)
		host, w1 := setup(t, f)
		host.mode = "cancel-render"
		ctx, cancel := context.WithCancel(context.Background())
		call := f.execute(t, ctx, executeArgs())
		wstestutil.WaitSignal(t, "render entered", host.renderEntered)
		cancel()
		close(host.renderRelease)
		got := executeResult(t, call.await(t), true)
		if got.Status != "failed" {
			t.Fatalf("cancelled replacement = %+v", got)
		}
		promptDrainFailedSpawn(t, f)
		wstestutil.Wait(t, "cancelled dispatch settled", func() (bool, string) {
			f.boards.mu.Lock()
			defer f.boards.mu.Unlock()
			return len(f.boards.executions) == 0, "execution still reserved"
		})
		assertPredecessorKept(t, f, w1)
		assertPredecessorReusable(t, f, host, w1)
	})

	t.Run("bind CAS failure", func(t *testing.T) {
		f := newExecuteRecovery(t)
		host, w1 := setup(t, f)
		host.failBind = true
		got := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
		if got.Status != "failed" || !strings.Contains(got.Error, "binding CAS failed") {
			t.Fatalf("bind failure = %+v", got)
		}
		promptDrainFailedSpawn(t, f)
		assertPredecessorKept(t, f, w1)
		assertPredecessorReusable(t, f, host, w1)
	})

	t.Run("post-admission rollback clears key and digest", func(t *testing.T) {
		f := newExecuteRecovery(t)
		host, w1 := setup(t, f)
		host.mode = "postadmit"
		got := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
		if got.Status != "failed" {
			t.Fatalf("post-admission failure = %+v", got)
		}
		promptDrainFailedSpawn(t, f)
		admitted := host.admittedKey()
		if marked := host.admittedDigestValue(); marked == "" || marked != promptTestBaseB.BoundTo(admitted) {
			t.Fatalf("admission stamped digest %q, want marked %q", marked, promptTestBaseB.BoundTo(admitted))
		}
		if admitted == "" || admitted == w1.key {
			t.Fatalf("admitted = %q", admitted)
		}
		lead := promptLeadRow(t, f)
		if lead.BoardSidecarKey != "" || lead.BoardSidecarPromptDigest != "" {
			t.Fatalf("rollback left binding (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
		}
		// The losing child was cleaned up, never bound or launched, and
		// the CAS winner (our own transfer) retired the predecessor.
		if rec, ok := f.host.RecordByReplyID(wsmailbox.ReplyID(admitted)); ok && rec.ClosedAt == "" && !rec.RetiredNonRecoverable {
			t.Fatalf("losing child left live: %+v", rec)
		}
		if len(f.backend.snapshot()) != 1 {
			t.Fatal("losing child launched a process")
		}
		promptWaitClosed(t, f, w1)
		host.clearFaults()
		call := f.execute(t, context.Background(), executeArgs())
		w2 := f.worker(t, call)
		if w2.key == admitted || w2.key == w1.key {
			t.Fatal("rollback state reused a dead identity")
		}
		if lead := promptLeadRow(t, f); lead.BoardSidecarKey != w2.key || lead.BoardSidecarPromptDigest != promptTestBaseB.BoundTo(w2.key) {
			t.Fatalf("post-rollback binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
		}
		completeRecoveryCall(t, w2, call)
	})

	t.Run("concurrent winner binding is never retired", func(t *testing.T) {
		f := newExecuteRecovery(t)
		host, w1 := setup(t, f)
		candidate, _, err := NewAgentKeyStore().MintBoardSidecarChild(canonicalRootForTest(t, f.root), f.key)
		if err != nil {
			t.Fatal(err)
		}
		host.mode = "successor"
		host.successor = candidate
		host.successorBase = promptTestBaseB
		got := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
		if got.Status != "failed" {
			t.Fatalf("successor failure = %+v", got)
		}
		promptDrainFailedSpawn(t, f)
		lead := promptLeadRow(t, f)
		if lead.BoardSidecarKey != candidate || lead.BoardSidecarPromptDigest != promptTestBaseB.BoundTo(candidate) {
			t.Fatalf("winner binding disturbed: (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
		}
		if rec, ok := f.host.RecordByReplyID(wsmailbox.ReplyID(candidate)); ok && rec.ClosedAt != "" {
			t.Fatal("concurrent winner was retired by the loser")
		}
		promptWaitClosed(t, f, w1)
		// The winner has no published record, so the next dispatch takes
		// the ordinary unavailable-child path to a fresh bound executor.
		loser := host.admittedKey() // capture before the next spawn overwrites it
		host.clearFaults()
		call := f.execute(t, context.Background(), executeArgs())
		w2 := f.worker(t, call)
		if w2.key == candidate || w2.key == w1.key || w2.key == loser {
			t.Fatalf("dispatch after winner binding reused a stale identity: got=%q candidate=%q loser=%q predecessor=%q", w2.key, candidate, loser, w1.key)
		}
		if lead := promptLeadRow(t, f); lead.BoardSidecarKey != w2.key || lead.BoardSidecarPromptDigest != promptTestBaseB.BoundTo(w2.key) {
			t.Fatalf("post-winner binding = (%q,%q)", lead.BoardSidecarKey, lead.BoardSidecarPromptDigest)
		}
		completeRecoveryCall(t, w2, call)
	})
}
