package wsagent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// An ordinary (same-harness) held worker that a restarted daemon cannot find
// in an incomplete holder census keeps its holder: the census cannot prove the
// process is gone, so clearing the record would interrupt its turn and launch
// a second process beside it. Only a complete census settles the absence.
func TestWorkerRejoinWaitsForCompleteHolderAbsence(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendCodex, BackendClaude} {
		t.Run(backend, func(t *testing.T) {
			h, got := workerRecoveryHarness(t, backend)
			id, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			h.runner.Close()
			if h.holders.opCount("stop") != 0 {
				t.Fatalf("runner shutdown stopped a worker: %v", h.holders.opList())
			}
			h.holders.restart()
			launches := h.holders.opCount("launch")
			h.holders.vanish(holder)
			h.holders.set(func() { h.holders.incomplete = true })
			h.opts.heartbeat = time.Hour
			h.startAt("http://127.0.0.1:1")
			wait(t, "incomplete holder scan", h.runner.rejoined)

			c := h.runner.conv(id)
			if c == nil || !c.do(c.heartbeat) {
				t.Fatal("worker did not survive the incomplete scan")
			}
			if rec := h.record(id); rec.ClosedAt != "" || rec.HolderID != holder || !rec.TurnOpen {
				t.Fatalf("incomplete scan changed the holder record: %+v", rec)
			}
			if n := h.holders.opCount("launch"); n != launches {
				t.Fatalf("incomplete scan launched a duplicate process: %v", h.holders.opList())
			}
			if len(got.list()) != 0 {
				t.Fatalf("incomplete scan settled a turn: %+v", got.list())
			}

			h.holders.set(func() { h.holders.incomplete = false })
			if !c.do(c.heartbeat) {
				t.Fatal("worker loop ended")
			}
			if rec := h.record(id); rec.HolderID == holder {
				t.Fatalf("complete holder scan kept the absent holder: %+v", rec)
			}
			if h.holders.opCount("stop") != 0 {
				t.Fatalf("an absent holder was stopped: %v", h.holders.opList())
			}
		})
	}
}

// A held worker's record names its holder before the backend's protocol
// opens, as a lead's does: a daemon that stops during open() must find the
// holder to rejoin or retire it rather than leaving the process orphaned.
func TestWorkerHolderRecordedBeforeOpen(t *testing.T) {
	t.Parallel()
	h, _ := workerRecoveryHarness(t, BackendCodex)
	var first, recorded atomic.Bool
	h.holders.set(func() {
		h.holders.onInput = func(holder string, _ []byte, _ bool) {
			if first.Swap(true) {
				return
			}
			dirs, _ := filepath.Glob(wsdashboard.SessionDir(h.dir, "*"))
			for _, dir := range dirs {
				rec, err := h.readRecord(filepath.Base(dir))
				if err == nil && rec.HolderID == holder && rec.HostPID != 0 {
					recorded.Store(true)
				}
			}
		}
	})
	id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
	if !first.Load() || !recorded.Load() {
		t.Fatalf("first input to holder %s preceded the record naming it (worker %s)", holder, id)
	}
}

// TestWorkerRejoinIncompleteCensusScopedAndBounded verifies that an incomplete
// holder listing only defers worker absence settlement when the incomplete
// census covers the worker's own holder group, ignores provably dead records
// and unrelated stale Core generations, and bounds waits with a deadline.
func TestWorkerRejoinIncompleteCensusScopedAndBounded(t *testing.T) {
	t.Parallel()
	t.Run("census_scope_rules", func(t *testing.T) {
		aliveAll := func(int) bool { return true }
		deadAll := func(int) bool { return false }

		// Unrelated stale upgraded Core generation fails:
		// - If worker hostPID is dead, Core worker in genA settles immediately.
		// - If worker hostPID is alive and genA has no attached sibling, do not
		//   assume failedCoreGens is exhaustive (a global discovery error could
		//   have omitted genA too).
		unrelatedCore := wsholder.Listing{
			Incomplete: true,
			Holders: []wsholder.Info{
				{ID: "genB", PID: 5001, Attached: false},
			},
		}
		if incompleteCensusCoversHolder("gc-genA-1", 4001, unrelatedCore, deadAll) {
			t.Fatal("dead Core worker in genA waited for unrelated failed Core generation genB")
		}
		if !incompleteCensusCoversHolder("gc-genA-1", 4001, unrelatedCore, aliveAll) {
			t.Fatal("live Core worker in unenumerated genA assumed unrelated placeholders were exhaustive")
		}

		// Mid-pagination failure: sibling gc-genA-2 IS attached, AND own generation
		// genA ALSO has a failed placeholder. Attached sibling MUST NOT override
		// own-generation failure!
		midPaginationFail := wsholder.Listing{
			Incomplete: true,
			Holders: []wsholder.Info{
				{ID: "gc-genA-2", PID: 5000, Attached: true, Child: &wsholder.ChildStatus{PID: 4002}},
				{ID: "genA", PID: 5000, Attached: false},
			},
		}
		if !incompleteCensusCoversHolder("gc-genA-1", 4001, midPaginationFail, aliveAll) {
			t.Fatal("attached sibling overrode own-generation mid-pagination failure")
		}

		// Global discovery error (no failed placeholders at all): must treat as incomplete.
		globalDiscoveryErr := wsholder.Listing{Incomplete: true}
		if !incompleteCensusCoversHolder("gc-genA-1", 4001, globalDiscoveryErr, aliveAll) {
			t.Fatal("global discovery error did not protect Core worker")
		}

		// Mid-rescan / mixed-placeholder case: attached same-gen sibling gc-genA-2
		// plus only an unrelated failed placeholder genB while Incomplete == true.
		// Because holderhub clears g.err before starting a paginated rescan (and a
		// global discovery error can coexist with unrelated placeholders), an
		// attached sibling MUST NOT override Incomplete while HostPID is alive or
		// liveness is unknown; a provably dead HostPID still retires promptly.
		midRescanOrMixed := wsholder.Listing{
			Incomplete: true,
			Holders: []wsholder.Info{
				{ID: "gc-genA-2", PID: 5000, Attached: true, Child: &wsholder.ChildStatus{PID: 4002}},
				{ID: "genB", PID: 5001, Attached: false},
			},
		}
		if !incompleteCensusCoversHolder("gc-genA-1", 4001, midRescanOrMixed, aliveAll) {
			t.Fatal("attached sibling overrode Incomplete for live worker during mid-rescan/mixed-placeholder census")
		}
		if !incompleteCensusCoversHolder("gc-genA-1", 4001, midRescanOrMixed, nil) {
			t.Fatal("attached sibling overrode Incomplete when worker liveness is unknown")
		}
		if !incompleteCensusCoversHolder("gc-genA-1", 0, midRescanOrMixed, deadAll) {
			t.Fatal("attached sibling overrode Incomplete when worker HostPID is unknown")
		}
		if incompleteCensusCoversHolder("gc-genA-1", 4001, midRescanOrMixed, deadAll) {
			t.Fatal("dead Core worker waited on unrelated failed Core generation genB")
		}

		// Own Core generation failed and PID is alive: must wait (do not assume dead).
		ownGenAlive := wsholder.Listing{
			Incomplete: true,
			Holders: []wsholder.Info{
				{ID: "genA", PID: 5000, Attached: false},
			},
		}
		if !incompleteCensusCoversHolder("gc-genA-1", 4001, ownGenAlive, aliveAll) {
			t.Fatal("Core worker did not wait when its own live Core generation failed to attach")
		}

		// Own Core generation failed and both Core PID and worker PID are dead: provably dead.
		if incompleteCensusCoversHolder("gc-genA-1", 4001, ownGenAlive, deadAll) {
			t.Fatal("Core worker waited for a provably dead Core generation and worker PID")
		}

		// Legacy holder with stale Core failure: dead worker PID settles immediately,
		// live worker PID still waits without prematurely assuming dead.
		if incompleteCensusCoversHolder("h1", 4001, unrelatedCore, deadAll) {
			t.Fatal("dead legacy worker waited on an unrelated failed Core record")
		}
		if !incompleteCensusCoversHolder("h1", 4001, unrelatedCore, aliveAll) {
			t.Fatal("live legacy worker prematurely assumed dead during incomplete census")
		}
	})

	t.Run("mid_pagination_failure_and_global_discovery_error_preserve_live_worker", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			listing []wsholder.Info
		}{
			{
				name: "mid_pagination_own_gen_failure_with_attached_sibling",
				listing: []wsholder.Info{
					{ID: "gc-genA-2", PID: 5000, Attached: true, Child: &wsholder.ChildStatus{PID: 4002}},
					{ID: "genA", PID: 5000, Attached: false},
				},
			},
			{
				name: "mid_rescan_attached_sibling_with_unrelated_failure_live_worker",
				listing: []wsholder.Info{
					{ID: "gc-genA-2", PID: 5000, Attached: true, Child: &wsholder.ChildStatus{PID: 4002}},
					{ID: "genB", PID: 5001, Attached: false},
				},
			},
			{
				name:    "global_discovery_error_with_no_placeholders",
				listing: nil,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h, _ := workerRecoveryHarness(t, BackendCodex)
				id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
				h.runner.Close()
				h.holders.restart()
				h.holders.vanish(holder)
				rec := h.record(id)
				rec.HolderID = "gc-genA-1"
				rec.MCPHolder = "gc-genA-1"
				if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
					t.Fatal(err)
				}
				h.opts.Alive = func(pid int) bool { return pid == rec.HostPID || pid == 5000 }
				h.opts.Holders = failedCoreGenHolders{
					HolderHost: h.holders,
					extras:     tc.listing,
				}
				h.opts.heartbeat = time.Hour
				h.startAt("http://127.0.0.1:1")
				wait(t, "incomplete holder scan", h.runner.rejoined)

				if got := h.record(id); got.HolderID != "gc-genA-1" || !got.TurnOpen {
					t.Fatalf("%s wrongly called processGone: %+v", tc.name, got)
				}
			})
		}
	})

	t.Run("live_worker_survives_30s_incomplete_deadline_without_duplicate_and_reattaches", func(t *testing.T) {
		h, got := workerRecoveryHarness(t, BackendCodex, true)
		id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
		origRec := h.record(id)
		h.runner.Close()
		h.holders.restart()
		launches := h.holders.opCount("launch")
		// Hide the holder under an incomplete census while keeping its process alive.
		var hide atomic.Bool
		hide.Store(true)
		h.opts.Holders = &hideHolderListing{HolderHost: h.holders, hideID: holder, hide: &hide}
		var clockMu sync.Mutex
		now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
		h.opts.Now = func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		h.opts.Alive = func(pid int) bool { return pid == origRec.HostPID }
		h.opts.heartbeat = time.Hour
		h.startAt("http://127.0.0.1:1")
		wait(t, "incomplete holder scan", h.runner.rejoined)

		// Enqueue follow-up input that MUST NOT trigger a duplicate launch while
		// the real worker is still alive under an incomplete census.
		if _, err := h.runner.Send(id, "queued follow-up"); err != nil {
			t.Fatal(err)
		}
		c := h.runner.conv(id)
		if c == nil || !c.do(c.heartbeat) {
			t.Fatal("worker did not survive initial incomplete scan")
		}
		// Advance well past the 30s incomplete-census deadline and tick again.
		clockMu.Lock()
		now = now.Add(workerRejoinIncompleteWait + 10*time.Second)
		clockMu.Unlock()
		if !c.do(c.heartbeat) || !c.do(c.heartbeat) {
			t.Fatal("worker loop ended past incomplete-census deadline")
		}
		afterTimeout := h.record(id)
		if afterTimeout.HolderID != holder || afterTimeout.HostPID != origRec.HostPID || !afterTimeout.TurnOpen {
			t.Fatalf("30s deadline erased live worker holder/turn metadata: %+v", afterTimeout)
		}
		if n := h.holders.opCount("launch"); n != launches {
			t.Fatalf("30s deadline launched duplicate worker process: %v", h.holders.opList())
		}
		if len(got.list()) != 0 {
			t.Fatalf("30s deadline prematurely settled live worker turn: %+v", got.list())
		}
		// Confirm the worker was genuinely still awaiting reattach (not already restored).
		var stillReplaying bool
		c.do(func() { stillReplaying = c.replaying && !c.workerRejoined })
		if !stillReplaying {
			t.Fatal("worker was not waiting in incomplete-census reattach state")
		}

		// Once the holder census recovers, the live worker reattaches cleanly
		// and restores its MCP token.
		hide.Store(false)
		if !c.do(c.heartbeat) {
			t.Fatal("worker loop ended during recovery")
		}
		if _, _, ok := h.runner.ResolveMCPToken(origRec.MCPToken); !ok {
			t.Fatal("live worker failed to reattach and restore MCP token after census recovery")
		}
	})

	t.Run("bounded_deadline_settles_persistent_incomplete_census", func(t *testing.T) {
		h, _ := workerRecoveryHarness(t, BackendCodex)
		id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
		h.runner.Close()
		h.holders.restart()
		launches := h.holders.opCount("launch")
		h.holders.vanish(holder)
		h.holders.set(func() { h.holders.incomplete = true })

		var clockMu sync.Mutex
		now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
		h.opts.Now = func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		h.opts.heartbeat = time.Hour
		h.startAt("http://127.0.0.1:1")
		wait(t, "incomplete holder scan", h.runner.rejoined)

		c := h.runner.conv(id)
		if c == nil || !c.do(c.heartbeat) {
			t.Fatal("worker did not survive initial incomplete scan")
		}
		// Before deadline: must keep waiting without launching a duplicate process.
		clockMu.Lock()
		now = now.Add(workerRejoinIncompleteWait - time.Second)
		clockMu.Unlock()
		if !c.do(c.heartbeat) {
			t.Fatal("worker loop ended before deadline")
		}
		if rec := h.record(id); rec.HolderID != holder || !rec.TurnOpen {
			t.Fatalf("worker settled prematurely before incomplete-census deadline: %+v", rec)
		}
		if n := h.holders.opCount("launch"); n != launches {
			t.Fatalf("incomplete wait launched duplicate process: %v", h.holders.opList())
		}

		// Past deadline with provably dead PID: settles absence cleanly instead of waiting indefinitely.
		clockMu.Lock()
		now = now.Add(2 * time.Second)
		clockMu.Unlock()
		if !c.do(c.heartbeat) {
			t.Fatal("worker loop ended at deadline")
		}
		if rec := h.record(id); rec.HolderID == holder {
			t.Fatalf("worker remained stuck on absent holder past deadline: %+v", rec)
		}
		if h.holders.opCount("stop") != 0 {
			t.Fatalf("absent holder was stopped: %v", h.holders.opList())
		}
	})

	t.Run("mid_rescan_attached_sibling_with_unrelated_failure_retires_dead_worker", func(t *testing.T) {
		h, _ := workerRecoveryHarness(t, BackendCodex)
		id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
		h.runner.Close()
		h.holders.restart()
		h.holders.vanish(holder)
		rec := h.record(id)
		rec.HolderID = "gc-genA-1"
		rec.MCPHolder = "gc-genA-1"
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}
		h.opts.Alive = func(int) bool { return false }
		h.opts.Holders = failedCoreGenHolders{
			HolderHost: h.holders,
			extras: []wsholder.Info{
				{ID: "gc-genA-2", PID: 5000, Attached: true, Child: &wsholder.ChildStatus{PID: 4002}},
				{ID: "genB", PID: 5001, Attached: false},
			},
		}
		h.opts.heartbeat = time.Hour
		h.startAt("http://127.0.0.1:1")
		wait(t, "incomplete holder scan", h.runner.rejoined)

		if got := h.record(id); got.HolderID == "gc-genA-1" {
			t.Fatalf("dead Core worker in genA stalled on unrelated failed genB: %+v", got)
		}
	})

	t.Run("unrelated_stale_core_record_does_not_stall_core_worker", func(t *testing.T) {
		h, _ := workerRecoveryHarness(t, BackendCodex)
		id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
		h.runner.Close()
		h.holders.restart()
		h.holders.vanish(holder)
		// Rewrite the persisted record to a Core-style holder ID from generation genA
		// while the holder listing is only incomplete due to a stale failed genB record.
		rec := h.record(id)
		rec.HolderID = "gc-genA-1"
		rec.MCPHolder = "gc-genA-1"
		if err := writeRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
			t.Fatal(err)
		}
		h.opts.Holders = failedCoreGenHolders{
			HolderHost: h.holders,
			extras:     []wsholder.Info{{ID: "genB", PID: 7777, Attached: false}},
		}
		h.opts.heartbeat = time.Hour
		h.startAt("http://127.0.0.1:1")
		wait(t, "incomplete holder scan", h.runner.rejoined)

		if got := h.record(id); got.HolderID == "gc-genA-1" {
			t.Fatalf("Core worker in genA stalled on unrelated failed Core record genB: %+v", got)
		}
	})
}

type failedCoreGenHolders struct {
	HolderHost
	extras []wsholder.Info
}

func (f failedCoreGenHolders) List() wsholder.Listing {
	out := f.HolderHost.List()
	out.Incomplete = true
	out.Holders = append(out.Holders, f.extras...)
	return out
}

type hideHolderListing struct {
	HolderHost
	hideID string
	hide   *atomic.Bool
}

func (h *hideHolderListing) List() wsholder.Listing {
	out := h.HolderHost.List()
	if !h.hide.Load() {
		return out
	}
	out.Incomplete = true
	filtered := make([]wsholder.Info, 0, len(out.Holders))
	for _, info := range out.Holders {
		if info.ID == h.hideID {
			continue
		}
		filtered = append(filtered, info)
	}
	out.Holders = filtered
	return out
}

// TestWorkerHolderRolledBackWhenStartBackendFails verifies that when
// recordHolder persists HolderID/HostPID/HandedOffAt/MCP credentials before
// the backend's open() handshake and startBackend subsequently fails, the
// runner rolls back every persisted holder/MCP field and revokes the token.
func TestWorkerHolderRolledBackWhenStartBackendFails(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendCodex)

	var (
		mu         sync.Mutex
		earlyRec   Record
		earlyFound bool
		failOnce   atomic.Bool
	)
	h.holders.set(func() {
		prevACP := h.holders.acp
		h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
			if method == "initialize" && !failOnce.Swap(true) {
				dirs, _ := filepath.Glob(wsdashboard.SessionDir(h.dir, "*"))
				for _, dir := range dirs {
					rec, err := h.readRecord(filepath.Base(dir))
					if err == nil && rec.HolderID == holder && rec.HostPID != 0 {
						mu.Lock()
						earlyRec = rec
						earlyFound = true
						mu.Unlock()
						break
					}
				}
				return "", "simulated open handshake failure", true
			}
			if prevACP != nil {
				return prevACP(holder, method, params)
			}
			return "", "", false
		}
	})

	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: BackendCodex + ".small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	id := agentID(res.Address)

	wstestutil.Wait(t, "failed worker start child mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	if all := got.list(); len(all) != 1 {
		t.Fatalf("failed worker start sent %d mails: %+v", len(all), all)
	}
	if mail := got.lead()[0]; mail.recipient != leadParent.ReplyID || mail.env.From != "" || mail.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || !strings.Contains(mail.env.Content, "turn "+TurnFailed) || !strings.Contains(mail.env.Content, "simulated open handshake failure") || mail.hold != nil {
		t.Fatalf("failed worker child mail = %+v", mail)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnFailed || !strings.Contains(res.Error, "simulated open handshake failure") {
		t.Fatalf("failed worker Wait = %+v, err=%v", res, err)
	}

	mu.Lock()
	sawEarly := earlyFound
	snapshot := earlyRec
	mu.Unlock()
	if !sawEarly {
		t.Fatal("expected recordHolder to persist HolderID/HostPID before startBackend failed")
	}
	if snapshot.HolderID == "" || snapshot.HostPID == 0 || snapshot.HandedOffAt == "" ||
		snapshot.MCPToken == "" || snapshot.MCPHolder != snapshot.HolderID ||
		snapshot.MCPURL == "" || len(snapshot.MCPEnv) == 0 {
		t.Fatalf("early persisted worker record missing holder/MCP fields: %+v", snapshot)
	}

	after := h.record(id)
	if after.TurnOpen || after.LastTurn == nil || after.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("failed startBackend did not settle durable turn status: %+v", after)
	}
	if st := h.state(id); st.Holding {
		t.Fatalf("failed startBackend left worker holding: %+v", st)
	}
	if after.HolderID != "" || after.HostPID != 0 || after.HolderSeq != 0 ||
		after.HandedOffAt != "" || after.ExecCutoverHolder != "" ||
		after.MCPToken != "" || after.MCPHolder != "" || after.MCPURL != "" || len(after.MCPEnv) != 0 {
		t.Fatalf("failed startBackend did not roll back holder/MCP record fields: %+v", after)
	}
	if _, _, ok := h.runner.ResolveMCPToken(snapshot.MCPToken); ok {
		t.Fatal("failed startBackend left early MCP token active")
	}
	if h.holders.opCount("stop") == 0 {
		t.Fatalf("failed startBackend did not stop the spawned holder: %v", h.holders.opList())
	}
}
