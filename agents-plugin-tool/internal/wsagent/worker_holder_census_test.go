package wsagent

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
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
