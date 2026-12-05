package wsagent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestAgentRecordResidentOverviewFields(t *testing.T) {
	at := time.Date(2026, 12, 5, 1, 2, 3, 0, time.UTC)
	rec := Record{ReplyID: "worker", WSKey: "never-serialize", Root: "/root", Cwd: "/worktree", CreatedAt: at.Format(time.RFC3339), LastActiveAt: at.Add(time.Minute).Format(time.RFC3339),
		ActiveMs: 1234, Mail: []string{"one", "two"}, PendingReports: []PendingReport{{ID: "pending"}}, LastTurn: &PendingReport{Result: TurnResult{Status: TurnFailed, Message: "summary", Error: "failure"}}}
	r := &Runner{closed: map[string]Record{"worker": rec}}
	before := wsstate.FileIOCounters()["file_io_total"]
	snap, ok := r.AgentRecord("worker")
	if !ok || snap.Cwd != rec.Cwd || !snap.CreatedAt.Equal(at) || !snap.LastActiveAt.Equal(at.Add(time.Minute)) || snap.ActiveMs != 1234 || snap.UnreadMail != 2 || snap.PendingReports != 1 || snap.LastTurn == nil || snap.LastTurn.Status != "failed" || snap.LastTurn.Summary != "summary" || snap.LastTurn.Error != "failure" || snap.Status != "failed" {
		t.Fatalf("snapshot=%+v", snap)
	}
	if _, ok := r.AgentRecord("missing"); ok {
		t.Fatal("missing record found")
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("file operations=%d", delta)
	}
	raw, err := json.Marshal(snap)
	if err != nil || strings.Contains(string(raw), "never-serialize") {
		t.Fatalf("JSON=%s err=%v", raw, err)
	}
	snap.LastTurn.Summary = "caller mutation"
	if rec.LastTurn.Result.Message != "summary" {
		t.Fatal("report alias")
	}
	c := &conv{r: r, rec: rec, turn: true}
	r.convs = map[string]*conv{"worker": c}
	snap, ok = r.AgentRecord("worker")
	if !ok || snap.Status != StatusRunning || snap.Alive {
		t.Fatalf("running=%+v", snap)
	}
	c.turn = false
	c.closed = true
	c.rec.ClosedAt = at.Format(time.RFC3339)
	snap, _ = r.AgentRecord("worker")
	if snap.Status != StatusClosed || snap.ClosedAt == "" || snap.Alive || snap.Holding {
		t.Fatalf("closed=%+v", snap)
	}
	c.rec.ClosedAt = ""
	c.rec.HandedOffAt = at.Format(time.RFC3339)
	snap, _ = r.AgentRecord("worker")
	if snap.Status != StatusHandedOff || snap.HandedOffAt == "" {
		t.Fatalf("handoff=%+v", snap)
	}
}

func TestAgentRecordHeldWorkerDowngradeFencePreservesLifecycle(t *testing.T) {
	fence := "2026-12-05T01:00:00Z"
	ended := "2026-12-05T01:05:00Z"
	r := &Runner{
		closed: map[string]Record{
			"held-running": {ReplyID: "held-running", HolderID: "holder", HandedOffAt: fence},
			"held-done":    {ReplyID: "held-done", HolderID: "holder", HandedOffAt: fence, LastTurn: &PendingReport{Result: TurnResult{Status: "done"}}},
			"held-closed":  {ReplyID: "held-closed", HolderID: "holder", HandedOffAt: fence, ClosedAt: ended},
			"lead-handed":  {ReplyID: "lead-handed", Lead: true, HandedOffAt: fence},
		},
		convs: map[string]*conv{
			"held-running": {
				rec:  Record{ReplyID: "held-running", HolderID: "holder", HandedOffAt: fence},
				proc: &fakeProc{events: make(chan Event)},
				turn: true,
			},
		},
	}

	if snap, ok := r.AgentRecord("held-running"); !ok || snap.Status != StatusRunning || !snap.Alive {
		t.Fatalf("held running snapshot=%+v (ok=%v)", snap, ok)
	}
	r.convs["held-running"].turn = false
	r.convs["held-running"].holding = true
	if snap, ok := r.AgentRecord("held-running"); !ok || snap.Status != StatusIdle || !snap.Alive || !snap.Holding || snap.HolderID != "holder" || snap.HandedOffAt != fence {
		t.Fatalf("held idle snapshot=%+v (ok=%v)", snap, ok)
	}
	if snap, ok := r.AgentRecord("held-done"); !ok || snap.Status != "done" || snap.Alive {
		t.Fatalf("held done snapshot=%+v (ok=%v)", snap, ok)
	}
	if snap, ok := r.AgentRecord("held-closed"); !ok || snap.Status != StatusClosed || snap.Alive {
		t.Fatalf("held closed snapshot=%+v (ok=%v)", snap, ok)
	}
	if snap, ok := r.AgentRecord("lead-handed"); !ok || snap.Status != StatusHandedOff || snap.Alive {
		t.Fatalf("lead handoff snapshot=%+v (ok=%v)", snap, ok)
	}
}

func TestAgentPrivateIDsUsesCurrentRAMRecords(t *testing.T) {
	rec := Record{ReplyID: "live", SessionID: "sess-alpha"}
	r := &Runner{closed: map[string]Record{"warm": {ReplyID: "warm", SessionID: "sess-warm"}}}
	c := &conv{r: r, rec: rec}
	r.convs = map[string]*conv{"live": c}
	// A post-start session may already have aged out of the warm record cache.
	r.indexClosedLocked(Record{ReplyID: "cold", SessionID: "sess-cold"}, State{ID: "cold"})
	host, ok := any(r).(interface{ AgentPrivateIDs() []string })
	if !ok {
		t.Fatal("runner lacks in-process private identity snapshot")
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	ids := host.AgentPrivateIDs()
	for _, want := range []string{"live", "sess-alpha", "warm", "sess-warm", "cold", "sess-cold"} {
		if !slices.Contains(ids, want) {
			t.Errorf("missing %q in %v", want, ids)
		}
	}
	c.mu.Lock()
	c.rec.SessionID = "sess-replacement"
	c.mu.Unlock()
	updated := host.AgentPrivateIDs()
	if slices.Contains(updated, "sess-alpha") || !slices.Contains(updated, "sess-replacement") || !slices.Contains(ids, "sess-alpha") {
		t.Errorf("identity snapshot stale or aliased: before=%v after=%v", ids, updated)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("private identity snapshot performed %d file operations", delta)
	}
}
