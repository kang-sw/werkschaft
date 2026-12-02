package wsagent

import (
	"encoding/json"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// An ordinary (same-harness) held worker that a restarted daemon cannot find
// in an incomplete holder census keeps its holder: the census cannot prove the
// process is gone, so clearing the record would interrupt its turn and launch
// a second process beside it. Only a complete census settles the absence.
func TestWorkerRejoinWaitsForCompleteHolderAbsence(t *testing.T) {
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
	t.Run("census_scope_rules", func(t *testing.T) {
		aliveAll := func(int) bool { return true }
		deadAll := func(int) bool { return false }

		// Unrelated stale upgraded Core generation fails: Core worker in genA does not wait.
		unrelatedCore := wsholder.Listing{
			Incomplete: true,
			Holders: []wsholder.Info{
				{ID: "genB", PID: 5001, Attached: false},
			},
		}
		if incompleteCensusCoversHolder("gc-genA-1", 4001, unrelatedCore, aliveAll) {
			t.Fatal("Core worker in genA waited for unrelated failed Core generation genB")
		}

		// Own Core generation has an attached sibling: own generation is complete, so gc-genA-1 is gone.
		healthyOwnGen := wsholder.Listing{
			Incomplete: true,
			Holders: []wsholder.Info{
				{ID: "gc-genA-2", PID: 5000, Attached: true, Child: &wsholder.ChildStatus{PID: 4002}},
				{ID: "genB", PID: 5001, Attached: false},
			},
		}
		if incompleteCensusCoversHolder("gc-genA-1", 4001, healthyOwnGen, aliveAll) {
			t.Fatal("Core worker waited even though its own Core generation had an attached sibling")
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
		// live worker PID still waits (bounded by deadline).
		if incompleteCensusCoversHolder("h1", 4001, unrelatedCore, deadAll) {
			t.Fatal("dead legacy worker waited on an unrelated failed Core record")
		}
		if !incompleteCensusCoversHolder("h1", 4001, unrelatedCore, aliveAll) {
			t.Fatal("live legacy worker prematurely assumed dead during incomplete census")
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

		// Past deadline: settles absence cleanly instead of waiting indefinitely.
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
			extra:      wsholder.Info{ID: "genB", PID: 7777, Attached: false},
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
	extra wsholder.Info
}

func (f failedCoreGenHolders) List() wsholder.Listing {
	out := f.HolderHost.List()
	out.Incomplete = true
	out.Holders = append(out.Holders, f.extra)
	return out
}

// TestWorkerHolderRolledBackWhenStartBackendFails verifies that when
// recordHolder persists HolderID/HostPID/HandedOffAt/MCP credentials before
// the backend's open() handshake and startBackend subsequently fails, the
// runner rolls back every persisted holder/MCP field and revokes the token.
func TestWorkerHolderRolledBackWhenStartBackendFails(t *testing.T) {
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

	eventually(t, "failed worker start to settle", func() bool {
		list := got.list()
		return len(list) == 1 && list[0].Result.Status == TurnFailed
	})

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
