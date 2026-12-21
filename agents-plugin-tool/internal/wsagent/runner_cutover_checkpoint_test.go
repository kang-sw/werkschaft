package wsagent

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func countStrings(list []string, want string) int {
	n := 0
	for _, s := range list {
		if s == want {
			n++
		}
	}
	return n
}

// TestCutoverInterruptedIdentitylessRestartRetainsJournalWithoutDuplication
// proves the crash-after-settlement case end to end: the first cutover
// life settles the ordinary open turn through interrupted()'s checkpoint
// and requeueSteered, and each of those writes retains the journal in the
// same write that settles/requeues. A second, identityless life (the dead
// binding already cleared, as after a crash immediately after settlement)
// re-runs cutover recovery over the persisted record: the journal is
// still there verbatim and the requeued steer is not requeued twice.
func TestCutoverInterruptedIdentitylessRestartRetainsJournalWithoutDuplication(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := t.TempDir()
	now := time.Now().UTC().Format(time.RFC3339)
	parentID := "chkparent000001"
	childID := "chkchild00000001"
	writeCutoverFileRecord(t, dir, Record{
		ReplyID: parentID, WSKey: "chk-parent-key", Backend: BackendCodex, Profile: "chat", Root: root,
		Lead: true, CreatedAt: now,
	})
	if err := writePermissionSelection(wsdashboard.SessionDir(dir, parentID), PermissionWorkdirWrite); err != nil {
		t.Fatal(err)
	}
	turnStartedAt := time.Now().UnixMilli()
	journal := cutoverJournal("unconfirmed steer")
	journal.Sends = 1
	journal.StartedAt = turnStartedAt
	journal.StartSeq = 1
	writeCutoverFileRecord(t, dir, Record{
		ReplyID: childID, WSKey: "chk-child-key", Backend: BackendCodex, Profile: AgentWorkerProfile(BackendCodex), Root: root,
		Parent: &ParentRef{Kind: ParentLead, ReplyID: parentID}, CreatedAt: now,
		// Identityless crash shape: a stale HostPID remains but the
		// holder identity is already gone (as a crash immediately after
		// processGone's binding clear leaves it).
		HostPID:  424250,
		TurnOpen: true, TurnStartedAt: turnStartedAt, TurnStartSeq: 1, TurnMark: 1, Sends: 1, SteerSeq: 1,
		Steered:          []steeredReport{{Seq: 1, Text: "unconfirmed steer"}},
		Queued:           []QueuedInput{{Text: "queued next"}},
		UnansweredInputs: journal,
	})
	if err := writePermissionSelection(wsdashboard.SessionDir(dir, childID), PermissionWorkdirWrite); err != nil {
		t.Fatal(err)
	}

	assertSettled := func(t *testing.T, life string) {
		t.Helper()
		rec, err := readRecord(wsdashboard.SessionDir(dir, childID))
		if err != nil {
			t.Fatalf("%s: read child record: %v", life, err)
		}
		if rec.HolderID != "" || rec.HostPID != 0 || rec.HolderSeq != 0 {
			t.Fatalf("%s: dead binding retained: holder=%q pid=%d seq=%d", life, rec.HolderID, rec.HostPID, rec.HolderSeq)
		}
		if rec.TurnOpen || rec.LastTurn == nil {
			t.Fatalf("%s: ordinary open turn not settled: turnOpen=%v last=%+v", life, rec.TurnOpen, rec.LastTurn)
		}
		if rec.UnansweredInputs == nil || len(rec.UnansweredInputs.Entries) != 1 ||
			rec.UnansweredInputs.Entries[0].Text != "unconfirmed steer" {
			t.Fatalf("%s: unanswered journal lost: %+v", life, rec.UnansweredInputs)
		}
		if len(rec.Queued) != 1 || rec.Queued[0].Text != "queued next" {
			t.Fatalf("%s: queued input duplicated or lost: %+v", life, rec.Queued)
		}
		if got := countStrings(rec.Reports, "unconfirmed steer"); got != 1 {
			t.Fatalf("%s: requeued steer count = %d, reports=%v", life, got, rec.Reports)
		}
		if len(rec.Steered) != 0 {
			t.Fatalf("%s: persisted steered list not cleared: %+v", life, rec.Steered)
		}
	}

	var startsMu sync.Mutex
	starts := 0
	onStart := func(spec StartSpec) (Process, error) {
		startsMu.Lock()
		starts++
		startsMu.Unlock()
		return newStartupTestProc(), nil
	}

	// Life 1: identityless ordinary interrupted settlement. Life 2 is
	// the same shape again over life 1's settled record, exactly the
	// crash-after-settlement restart.
	r1 := cutoverFileRunner(t, dir, root, onStart)
	serving1 := make(chan struct{})
	if err := r1.StartForCutoverPublication(nil, serving1, []string{childID}); err != nil {
		t.Fatalf("life 1 StartForCutoverPublication: %v", err)
	}
	assertSettled(t, "life 1")
	r1.Close()

	// Life 2: restart over the settled record (HolderID already cleared
	// by life 1). Serving is never closed in either life, so no
	// ordinary post-serving clearing can mask a persistence loss.
	r2 := cutoverFileRunner(t, dir, root, onStart)
	serving2 := make(chan struct{})
	if err := r2.StartForCutoverPublication(nil, serving2, []string{childID}); err != nil {
		t.Fatalf("life 2 StartForCutoverPublication: %v", err)
	}
	assertSettled(t, "life 2")
	startsMu.Lock()
	if starts != 0 {
		t.Fatalf("process launched before serving across both lives: %d starts", starts)
	}
	startsMu.Unlock()
}

// TestCutoverIdentitylessRecoverUnansweredTransfersFreshOnce proves the
// HolderID-empty recovery source: under cutover protection the fresh
// mail entry transfers to Mail exactly once and the Seq-carrying journal
// entries survive verbatim instead of the whole journal being nil-ed;
// without protection the ordinary nil disposition is unchanged.
func TestCutoverIdentitylessRecoverUnansweredTransfersFreshOnce(t *testing.T) {
	t.Parallel()
	newConv := func(t *testing.T) *conv {
		t.Helper()
		return recordConv(t, Record{
			ReplyID: "lead", WSKey: "lead-key", Root: t.TempDir(), Backend: "worker", Lead: true,
			TurnOpen: true, TurnMark: 1, Sends: 1, TurnStartedAt: 1000, TurnStartSeq: 7,
			Mail: []string{"existing mail"},
			UnansweredInputs: &unansweredJournal{
				TurnID: "turn-fresh", Sends: 1, StartedAt: 1000, StartSeq: 7,
				Entries: []unansweredInput{
					{ID: "fresh-1", FreshMail: true, Mail: "fresh mail"},
					{ID: "in-1", Seq: 1, Text: "seq steer"},
				},
			},
		})
	}

	t.Run("protected identityless keeps seq entries and transfers fresh once", func(t *testing.T) {
		t.Parallel()
		c := newConv(t)
		cutoverProtectConv(c, make(chan struct{}), c.rec.ReplyID)
		if !c.recoverUnanswered() {
			t.Fatal("protected recovery reported no work")
		}
		// A second recovery over the persisted shape (fresh already
		// transferred and pruned) must not prepend again.
		if !c.recoverUnanswered() {
			t.Fatal("second protected recovery reported no work")
		}
		if got := countStrings(c.rec.Mail, "fresh mail"); got != 1 {
			t.Fatalf("fresh mail count = %d, mail=%v", got, c.rec.Mail)
		}
		if !slices.Equal(c.rec.Mail, []string{"fresh mail", "existing mail"}) {
			t.Fatalf("mail after recovery = %v", c.rec.Mail)
		}
		j := c.rec.UnansweredInputs
		if j == nil || len(j.Entries) != 1 || j.Entries[0].Seq != 1 || j.Entries[0].Text != "seq steer" {
			t.Fatalf("protected identityless journal not retained verbatim: %+v", j)
		}
	})

	t.Run("ordinary identityless clears journal as before", func(t *testing.T) {
		t.Parallel()
		c := newConv(t)
		if !c.recoverUnanswered() {
			t.Fatal("ordinary recovery reported no work")
		}
		if c.rec.UnansweredInputs != nil {
			t.Fatalf("ordinary identityless journal retained: %+v", c.rec.UnansweredInputs)
		}
		if !slices.Equal(c.rec.Mail, []string{"fresh mail", "existing mail"}) {
			t.Fatalf("ordinary mail after recovery = %v", c.rec.Mail)
		}
	})
}

func recordConv(t *testing.T, rec Record) *conv {
	t.Helper()
	c, _ := restoreQueuedMailWorker(t, ProcessExternal, rec)
	return c
}

// TestCutoverDurableSettlementCheckpointRetainsJournal proves the durable
// settlement source directly at the persistence boundary: the single
// checkpoint that retires DurableTurn and requeues DurableSteers into
// Reports retains the journal in the same persisted write, and an
// identityless recovery afterwards neither loses it nor requeues twice.
func TestCutoverDurableSettlementCheckpointRetainsJournal(t *testing.T) {
	t.Parallel()
	c, _ := restoreQueuedMailWorker(t, ProcessDurable, Record{
		ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: "worker",
		Parent: &leadParent, TurnOpen: true, TurnMark: 1, Sends: 2, SteerSeq: 1,
		TurnStartedAt: 1000, TurnStartSeq: 1,
		DurableTurn:      &durableTurnInput{ID: "turn-1", Text: "durable work"},
		DurableSteers:    []durableSteer{{ID: "steer-1", Text: "journaled steer"}},
		Queued:           []QueuedInput{{Text: "queued next"}},
		Reports:          []string{"report next"},
		UnansweredInputs: &unansweredJournal{TurnID: "turn-1", Sends: 2, StartedAt: 1000, StartSeq: 1, Entries: []unansweredInput{{ID: "in-1", Seq: 1, Text: "unconfirmed steer"}}},
	})
	cutoverProtectConv(c, make(chan struct{}), c.rec.ReplyID)
	if err := c.commitDurableTurn(TurnResult{Status: TurnInterrupted, Message: "interrupted"}, nil); err != nil {
		t.Fatalf("commitDurableTurn: %v", err)
	}
	rec := queuedMailSnapshot(t, c)
	if rec.DurableTurn != nil {
		t.Fatalf("durable turn not retired by settlement: %+v", rec.DurableTurn)
	}
	if rec.UnansweredInputs == nil || len(rec.UnansweredInputs.Entries) != 1 ||
		rec.UnansweredInputs.Entries[0].Text != "unconfirmed steer" {
		t.Fatalf("durable settlement checkpoint discarded journal: %+v", rec.UnansweredInputs)
	}
	if got := countStrings(rec.Reports, "journaled steer"); got != 1 {
		t.Fatalf("requeued durable steer count = %d, reports=%v", got, rec.Reports)
	}
	if len(rec.DurableSteers) != 0 {
		t.Fatalf("durable steers not cleared by settlement: %+v", rec.DurableSteers)
	}
	if len(rec.Queued) != 1 || rec.Queued[0].Text != "queued next" {
		t.Fatalf("queued input lost: %+v", rec.Queued)
	}

	// Identityless restart over the settled shape: recovery retains the
	// journal and transfers nothing again.
	c.rec.HolderID = ""
	c.recoverUnanswered()
	c.recoverUnanswered()
	if c.rec.UnansweredInputs == nil || len(c.rec.UnansweredInputs.Entries) != 1 {
		t.Fatalf("identityless recovery discarded settled journal: %+v", c.rec.UnansweredInputs)
	}
	if got := countStrings(c.rec.Reports, "journaled steer"); got != 1 {
		t.Fatalf("identityless recovery duplicated durable steer: count=%d reports=%v", got, c.rec.Reports)
	}
}
