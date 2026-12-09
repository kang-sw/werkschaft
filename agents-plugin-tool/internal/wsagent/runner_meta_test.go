package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestAgentRecordResidentOverviewFields(t *testing.T) {
	at := time.Date(2026, 12, 5, 1, 2, 3, 0, time.UTC)
	rec := Record{ReplyID: "worker", WSKey: "never-serialize", Root: "/root", Cwd: "/worktree", CreatedAt: at.Format(time.RFC3339), LastActiveAt: at.Add(time.Minute).Format(time.RFC3339),
		InjectedPromptBytes: 4321,
		ActiveMs:            1234, Mail: []string{"one", "two"}, PendingReports: []PendingReport{{ID: "pending"}}, LastTurn: &PendingReport{Result: TurnResult{Status: TurnFailed, Message: "summary", Error: "failure"}}}
	r := &Runner{closed: map[string]Record{"worker": rec}}
	before := wsstate.FileIOCounters()["file_io_total"]
	snap, ok := r.AgentRecord("worker")
	if !ok || snap.Cwd != rec.Cwd || !snap.CreatedAt.Equal(at) || !snap.LastActiveAt.Equal(at.Add(time.Minute)) || snap.InjectedPromptBytes != 4321 || snap.ActiveMs != 1234 || snap.UnreadMail != 2 || snap.PendingReports != 1 || snap.LastTurn == nil || snap.LastTurn.Status != "failed" || snap.LastTurn.Summary != "summary" || snap.LastTurn.Error != "failure" || snap.Status != "failed" {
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

func TestMiniOpenTopLevelLeadsSkipsClosedHistoryAndZeroFileIO(t *testing.T) {
	const closedCount = 520
	r := &Runner{
		opts: Options{
			closedSnapshotRead: func(id string) {
				t.Fatalf("unexpected closed snapshot read for %s", id)
			},
		},
		closed:      make(map[string]Record, closedCount),
		closedIndex: make(map[string]closedSummary, closedCount),
		parked:      map[string]bool{"parked-worker": true},
		convs:       map[string]*conv{},
	}
	for i := range closedCount {
		id := fmt.Sprintf("closed-%04d", i)
		rec := Record{
			ReplyID:  id,
			Lead:     i%2 == 0,
			Backend:  BackendClaude,
			WSKey:    "ws-" + id,
			ClosedAt: "2026-12-01T00:00:00Z",
		}
		if i%5 == 0 {
			rec.ClosedAt = ""
			rec.HandedOffAt = "2026-12-01T00:00:00Z"
		}
		if i%3 == 0 {
			rec.Parent = &ParentRef{Kind: ParentLead, ReplyID: "lead-open-a"}
		}
		r.closed[id] = rec
		r.indexClosedLocked(rec, State{ID: id, Lead: rec.Lead, Parent: rec.Parent, Backend: rec.Backend, ClosedAt: rec.ClosedAt, HandedOffAt: rec.HandedOffAt})
	}
	r.convs["lead-open-b"] = &conv{r: r, rec: Record{ReplyID: "lead-open-b", Lead: true, WSKey: "ws-b", Backend: BackendCodex}}
	r.convs["lead-open-a"] = &conv{r: r, rec: Record{ReplyID: "lead-open-a", Lead: true, WSKey: "ws-a", Backend: BackendClaude}}
	r.convs["lead-closing"] = &conv{r: r, closed: true, rec: Record{ReplyID: "lead-closing", Lead: true, WSKey: "ws-closing", Backend: BackendClaude}}
	r.convs["lead-companion"] = &conv{r: r, rec: Record{ReplyID: "lead-companion", Lead: true, CompanionRole: CompanionRoleMiniAssistant, WSKey: "ws-comp", Backend: BackendClaude}}
	r.convs["worker-open"] = &conv{r: r, rec: Record{ReplyID: "worker-open", Parent: &ParentRef{Kind: ParentLead, ReplyID: "lead-open-a"}, WSKey: "ws-w", Backend: BackendClaude}}

	before := wsstate.FileIOCounters()["file_io_total"]
	got := r.OpenTopLevelLeads()
	slices.SortFunc(got, func(a, b OpenLeadCatalogTarget) int {
		return strings.Compare(a.ID, b.ID)
	})
	want := []OpenLeadCatalogTarget{
		{ID: "lead-open-a", WSKey: "ws-a", Backend: BackendClaude},
		{ID: "lead-open-b", WSKey: "ws-b", Backend: BackendCodex},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("OpenTopLevelLeads = %+v, want %+v", got, want)
	}
	for _, target := range want {
		single, ok := r.OpenTopLevelLead(target.ID)
		if !ok || single != target {
			t.Fatalf("OpenTopLevelLead(%q) = %+v, %v; want %+v, true", target.ID, single, ok, target)
		}
	}
	for _, excluded := range []string{"", "missing", "closed-0000", "closed-0001", "parked-worker", "lead-closing", "lead-companion", "worker-open"} {
		if single, ok := r.OpenTopLevelLead(excluded); ok {
			t.Fatalf("OpenTopLevelLead(%q) = %+v, true; want false", excluded, single)
		}
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("OpenTopLevelLeads performed %d file operations", delta)
	}
}

func TestAgentRecordColdClosedSummaryPreservesInjectedPromptBytes(t *testing.T) {
	rec := Record{
		ReplyID:             "cold-lead",
		Lead:                true,
		Backend:             BackendClaude,
		Root:                "/root",
		WSKey:               "ws-cold",
		CreatedAt:           "2026-12-01T00:00:00Z",
		ClosedAt:            "2026-12-01T01:00:00Z",
		InjectedPromptBytes: 1850,
	}
	st := closedState(rec)
	if st.InjectedPromptBytes != 1850 {
		t.Fatalf("closedState().InjectedPromptBytes = %d, want 1850", st.InjectedPromptBytes)
	}
	r := &Runner{closedIndex: map[string]closedSummary{}}
	r.indexClosedLocked(rec, st)
	// Evict warm record copy: only closedSummary remains in memory.
	delete(r.closed, rec.ReplyID)

	before := wsstate.FileIOCounters()["file_io_total"]
	reconstructed, ok := r.closedRecordLocked(rec.ReplyID)
	if !ok || reconstructed.InjectedPromptBytes != 1850 {
		t.Fatalf("closedRecordLocked().InjectedPromptBytes = %d (ok=%v), want 1850", reconstructed.InjectedPromptBytes, ok)
	}
	snap, ok := r.AgentRecord(rec.ReplyID)
	if !ok || snap.InjectedPromptBytes != 1850 {
		t.Fatalf("cold AgentRecord().InjectedPromptBytes = %d (ok=%v), want 1850", snap.InjectedPromptBytes, ok)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("cold AgentRecord performed %d file operations", delta)
	}
}

func TestRunnerReleasesStartupMetaSnapshotAfterStart(t *testing.T) {
	h := newLeadHarness(t)
	store, _ := openCutoverTestMeta(t, h.dir)
	wantStamp := wsmeta.RetiredPiArchiveStamp{ReplyID: "retiredpi", RecordSHA256: "abc123"}
	if err := store.PutRetiredPiArchive(context.Background(), wantStamp); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	r := NewRunner(h.opts)
	r.SetMeta(store, snap)
	if r.metaSnap != snap {
		t.Fatal("expected SetMeta to retain startup snapshot until Start")
	}
	r.Start(nil)
	if r.metaSnap != nil {
		t.Fatal("Runner retained startup metaSnap after Start")
	}
	if got := r.retiredPiArchiveStamps()["retiredpi"]; got != wantStamp {
		t.Fatalf("retiredPiArchiveStamps()[retiredpi] = %+v, want %+v", got, wantStamp)
	}
	r.Close()

	unstarted := NewRunner(h.opts)
	unstarted.SetMeta(store, snap)
	unstarted.Close()
	if unstarted.metaSnap != nil {
		t.Fatal("Runner retained startup metaSnap after Close")
	}
}
