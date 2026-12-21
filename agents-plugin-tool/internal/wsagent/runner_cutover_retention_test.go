package wsagent

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// cutoverProtectConv installs cutover retention protection on a synthetic
// conversation whose runner was started through an ordinary start: the
// serving gate and candidate set are exactly what
// StartForCutoverPublication installs before startWithServing.
func cutoverProtectConv(c *conv, serving chan struct{}, ids ...string) {
	c.r.startupMu.Lock()
	c.r.serving = serving
	c.r.startupMu.Unlock()
	c.r.setCutoverCandidates(ids)
}

func cutoverJournal(text string) *unansweredJournal {
	return &unansweredJournal{
		TurnID:  "turn-retain",
		Sends:   1,
		Entries: []unansweredInput{{ID: "in-1", Seq: 1, Text: text}},
	}
}

// TestCutoverProtectedSettleNativeUnansweredRetainsJournal proves the
// unanswered-journal retention gate at its single choke point: while a
// candidate is protected, neither settleNativeUnanswered form (clear or
// freeze) nor processEnded's call discards the journal; once serving
// closes, ordinary process-loss clearing resumes unchanged.
func TestCutoverProtectedSettleNativeUnansweredRetainsJournal(t *testing.T) {
	t.Parallel()
	c, _ := restoreQueuedMailWorker(t, ProcessExternal, Record{
		ReplyID: "lead", WSKey: "lead-key", Root: t.TempDir(), Backend: "worker", Lead: true,
		TurnOpen: true, TurnMark: 1, Sends: 1, HolderID: "holder",
		UnansweredInputs: cutoverJournal("unconfirmed steer"),
	})
	serving := make(chan struct{})
	cutoverProtectConv(c, serving, c.rec.ReplyID)

	c.settleNativeUnanswered(false)
	c.settleNativeUnanswered(true)
	c.processEnded()
	j := c.rec.UnansweredInputs
	if j == nil || len(j.Entries) != 1 || j.Entries[0].Text != "unconfirmed steer" {
		t.Fatalf("protected candidate journal discarded: %+v", j)
	}

	close(serving)
	c.settleNativeUnanswered(false)
	if c.rec.UnansweredInputs != nil {
		t.Fatalf("ordinary clearing did not resume after serving: %+v", c.rec.UnansweredInputs)
	}
}

// TestCutoverProtectedRecoveryFailedRetainsDurableTurn proves the
// reattach-failure guard is scoped the same way: a protected candidate's
// retained DurableTurn is not failed by recoveryFailed, while an
// unprotected conversation settles TurnFailed exactly as before.
func TestCutoverProtectedRecoveryFailedRetainsDurableTurn(t *testing.T) {
	t.Parallel()
	newConv := func(t *testing.T) *conv {
		t.Helper()
		c, _ := restoreQueuedMailWorker(t, ProcessDurable, Record{
			ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: "worker",
			Parent: &leadParent, TurnOpen: true, TurnMark: 1,
			DurableTurn: &durableTurnInput{ID: "running", Text: "initial"},
		})
		// No process: recoveryFailed takes its processEnded tail
		// synchronously instead of stopping a live transport.
		c.proc = nil
		return c
	}

	t.Run("protected candidate retains", func(t *testing.T) {
		c := newConv(t)
		cutoverProtectConv(c, make(chan struct{}), c.rec.ReplyID)
		c.recoveryFailed("rejoin probe failed")
		if !c.rec.TurnOpen || c.rec.DurableTurn == nil || c.rec.DurableTurn.ID != "running" || c.rec.LastTurn != nil {
			t.Fatalf("recoveryFailed settled retained durable input during cutover: %+v last=%+v", c.rec, c.rec.LastTurn)
		}
	})
	t.Run("ordinary start settles", func(t *testing.T) {
		c := newConv(t)
		c.recoveryFailed("rejoin probe failed")
		if c.rec.TurnOpen || c.rec.LastTurn == nil || c.rec.LastTurn.Result.Status != TurnFailed {
			t.Fatalf("recoveryFailed did not settle as before: %+v last=%+v", c.rec, c.rec.LastTurn)
		}
	})
}

// TestCutoverOrdinaryRetainsUnansweredQueuedMailReports proves the
// ordinary (no DurableTurn) cutover case end to end through the real
// held-worker lifecycle: the holder vanishes, settlement clears only the
// dead binding and interrupts the open turn with its parent mail, while
// the UnansweredInputs journal and the queued follow-up survive verbatim
// in the persisted record and nothing launches before serving.
func TestCutoverOrdinaryRetainsUnansweredQueuedMailReports(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendClaude)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	h.send(id, "follow-up work")

	// Stage a realistic unanswered journal on the running worker's record:
	// the counters match the open turn exactly as stageUnanswered left them.
	before := h.record(id)
	journal := cutoverJournal("unconfirmed steer")
	journal.Sends = before.Sends
	journal.StartedAt = before.TurnStartedAt
	journal.StartSeq = before.TurnStartSeq
	journal.TurnID = "turn-retain"
	c := h.runner.conv(id)
	if c == nil {
		t.Fatal("worker conv missing")
	}
	if !c.do(func() {
		c.update(func(rec *Record) { rec.UnansweredInputs = journal })
	}) {
		t.Fatal("worker loop ended before journal staging")
	}
	wstestutil.Wait(t, "journal persisted before stop", func() (bool, string) {
		j := h.record(id).UnansweredInputs
		return j != nil && len(j.Entries) == 1 && j.Entries[0].Text == "unconfirmed steer", "journal missing"
	})
	wantQueued := cutoverAllInputTexts(t, h.dir, h.record(id))
	if !slices.Contains(wantQueued, "follow-up work") {
		t.Fatalf("setup: follow-up not persisted before stop: queue=%v", wantQueued)
	}

	h.runner.Close()
	h.holders.restart()
	h.holders.vanish(holder)
	launches := h.holders.opCount("launch")

	_, serving := startCutoverRunner(t, h, []string{id})

	rec := h.record(id)
	if rec.HolderID != "" || rec.HostPID != 0 || rec.HolderSeq != 0 {
		t.Fatalf("dead binding retained after settlement: holder=%q pid=%d seq=%d", rec.HolderID, rec.HostPID, rec.HolderSeq)
	}
	if rec.TurnOpen || rec.LastTurn == nil || (rec.LastTurn.Result.Status != TurnInterrupted && rec.LastTurn.Result.Status != TurnFailed) {
		t.Fatalf("ordinary open turn not settled: turnOpen=%v last=%+v", rec.TurnOpen, rec.LastTurn)
	}
	if rec.UnansweredInputs == nil || len(rec.UnansweredInputs.Entries) != 1 ||
		rec.UnansweredInputs.Entries[0].Text != "unconfirmed steer" {
		t.Fatalf("unanswered journal discarded by cutover settlement: %+v", rec.UnansweredInputs)
	}
	if after := cutoverAllInputTexts(t, h.dir, rec); !slices.Contains(after, "follow-up work") {
		t.Fatalf("queued follow-up discarded by settlement: before=%v after=%v", wantQueued, after)
	}
	if gotN := h.holders.opCount("launch"); gotN != launches {
		t.Fatalf("fresh launch before serving: launches %d -> %d", launches, gotN)
	}
	wstestutil.Wait(t, "one interrupted parent mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, "mails=" + fmt.Sprint(len(mails))
	})
	close(serving)
}

// TestCutoverDurableRetainsUnansweredQueuedMailReports is the durable
// counterpart: DurableTurn, its journal, and every queued surface survive
// cutover settlement at return, with only the dead binding cleared.
func TestCutoverDurableRetainsUnansweredQueuedMailReports(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := t.TempDir()
	now := time.Now().UTC().Format(time.RFC3339)
	backend := &cutoverDurableBackend{}
	opts := Options{
		Dir:    dir,
		Keys:   startupTestKeys{},
		Log:    io.Discard,
		Config: testConfig(t),
		WSMCP:  func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil },
		Alive:  func(int) bool { return false },
		Backends: map[string]BackendRegistration{
			BackendWerk: {Backend: backend, ProcessKind: ProcessDurable, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendWerk), LeadProfile: "lead-werk", PermissionLevels: LeadPermissionLevels()},
			BackendCodex: {
				Backend: &startupTestBackend{onStart: func(StartSpec) (Process, error) { return newStartupTestProc(), nil }},
			},
		},
	}
	parentID := "parent0000000001"
	childID := "durable000000002"
	parentDir := wsdashboard.SessionDir(dir, parentID)
	if err := os.MkdirAll(parentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	parentRec := Record{ReplyID: parentID, WSKey: "parent-key", Backend: BackendWerk, Profile: "lead-werk", Root: root, Lead: true, CreatedAt: now}
	if err := writePermissionSelection(parentDir, PermissionWorkdirWrite); err != nil {
		t.Fatal(err)
	}
	journal := cutoverJournal("unconfirmed steer")
	journal.TurnID = "turn-1"
	journal.Sends = 2
	turnStartedAt := time.Now().UnixMilli()
	journal.StartedAt = turnStartedAt
	childRec := Record{
		ReplyID: childID, WSKey: "child-key", Backend: BackendWerk, Profile: AgentWorkerProfile(BackendWerk),
		Root: root, Parent: &ParentRef{Kind: ParentLead, ReplyID: parentID}, CreatedAt: now,
		TurnOpen: true, TurnStartedAt: turnStartedAt, TurnMark: 1, Sends: 2, SteerSeq: 1,
		HolderID: "dead-holder", HostPID: 424246, HolderSeq: 7,
		DurableTurn:      &durableTurnInput{ID: "turn-1", Text: "durable work"},
		DurableSteers:    []durableSteer{{ID: "steer-1", Text: "journaled steer"}},
		Steered:          []steeredReport{{Seq: 1, Text: "unconfirmed steer"}},
		Queued:           []QueuedInput{{Text: "queued next"}},
		Mail:             []string{"mail next"},
		Reports:          []string{"report next"},
		UnansweredInputs: journal,
	}
	childDir := wsdashboard.SessionDir(dir, childID)
	if err := os.MkdirAll(childDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePermissionSelection(childDir, PermissionWorkdirWrite); err != nil {
		t.Fatal(err)
	}
	seed := NewRunner(opts)
	seed.Start(nil)
	if err := seed.persistAgentRecord(parentDir, parentRec); err != nil {
		t.Fatalf("seed parent record: %v", err)
	}
	if err := seed.persistAgentRecord(childDir, childRec); err != nil {
		t.Fatalf("seed durable record: %v", err)
	}
	seed.Close()

	r := NewRunner(opts)
	r.SetEndpoint("http://127.0.0.1:1")
	defer r.Close()
	serving := make(chan struct{})
	if err := r.StartForCutoverPublication(nil, serving, []string{childID}); err != nil {
		t.Fatalf("StartForCutoverPublication: %v", err)
	}
	if got := backend.procCount(); got != 0 {
		t.Fatalf("durable process launched before serving: %d starts", got)
	}
	rec, ok := r.readAgentRecordFromStore(childID, BackendWerk)
	if !ok {
		t.Fatal("durable child record missing after cutover")
	}
	if rec.DurableTurn == nil || rec.DurableTurn.ID != "turn-1" {
		t.Fatalf("durable turn lost: %+v", rec.DurableTurn)
	}
	if rec.UnansweredInputs == nil || len(rec.UnansweredInputs.Entries) != 1 ||
		rec.UnansweredInputs.Entries[0].Text != "unconfirmed steer" {
		t.Fatalf("unanswered journal discarded by durable cutover settlement: %+v", rec.UnansweredInputs)
	}
	if len(rec.Queued) != 1 || rec.Queued[0].Text != "queued next" ||
		!slices.Equal(rec.Mail, []string{"mail next"}) || !slices.Contains(rec.Reports, "report next") {
		t.Fatalf("queued/mail/reports lost: queued=%+v mail=%v reports=%v", rec.Queued, rec.Mail, rec.Reports)
	}
	if rec.HolderID != "" || rec.HostPID != 0 || rec.HolderSeq != 0 {
		t.Fatalf("dead durable binding retained: holder=%q pid=%d seq=%d", rec.HolderID, rec.HostPID, rec.HolderSeq)
	}
}

// TestCutoverOrphanClosedParentRetainsPayloads proves the terminal
// orphan-close startup path: an ordinary child whose parent is closed is
// closed at cutover startup, but its journal and queued surfaces survive
// in the closed record instead of being stamped away.
func TestCutoverOrphanClosedParentRetainsPayloads(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := t.TempDir()
	now := time.Now().UTC().Format(time.RFC3339)
	parentID := "orphanparent01"
	writeCutoverFileRecord(t, dir, Record{
		ReplyID: parentID, WSKey: "orphan-parent-key", Backend: BackendCodex, Profile: "chat", Root: root,
		CreatedAt: now, ClosedAt: now,
	})
	if err := wsdashboard.WriteRegistration(dir, cutoverStoppedRegistration(parentID, root, BackendCodex, true)); err != nil {
		t.Fatal(err)
	}
	childID := "orphanchild0001"
	writeCutoverFileRecord(t, dir, Record{
		ReplyID: childID, WSKey: "orphan-child-key", Backend: BackendCodex, Profile: "chat", Root: root,
		Parent: &ParentRef{Kind: ParentConversation, ReplyID: parentID}, CreatedAt: now,
		HolderID: "dead-holder", HostPID: 424247, TurnOpen: true, TurnMark: 1, Sends: 1,
		Queued:           []QueuedInput{{Text: "orphan next"}},
		Mail:             []string{"orphan mail"},
		Reports:          []string{"orphan report"},
		UnansweredInputs: cutoverJournal("orphan steer"),
	})
	if err := wsdashboard.WriteRegistration(dir, cutoverStoppedRegistration(childID, root, BackendCodex, false)); err != nil {
		t.Fatal(err)
	}

	var startsMu sync.Mutex
	starts := 0
	r := cutoverFileRunner(t, dir, root, func(spec StartSpec) (Process, error) {
		startsMu.Lock()
		starts++
		startsMu.Unlock()
		return newStartupTestProc(), nil
	})
	serving := make(chan struct{})
	if err := r.StartForCutoverPublication(nil, serving, []string{childID}); err != nil {
		t.Fatalf("StartForCutoverPublication: %v", err)
	}
	rec, err := readRecord(wsdashboard.SessionDir(dir, childID))
	if err != nil {
		t.Fatal(err)
	}
	if rec.ClosedAt == "" || rec.TurnOpen {
		t.Fatalf("orphan child not closed at startup: %+v", rec)
	}
	if rec.UnansweredInputs == nil || len(rec.UnansweredInputs.Entries) != 1 ||
		rec.UnansweredInputs.Entries[0].Text != "orphan steer" {
		t.Fatalf("orphan-close discarded unanswered journal: %+v", rec.UnansweredInputs)
	}
	if len(rec.Queued) != 1 || rec.Queued[0].Text != "orphan next" ||
		!slices.Equal(rec.Mail, []string{"orphan mail"}) || !slices.Equal(rec.Reports, []string{"orphan report"}) {
		t.Fatalf("orphan queued/mail/reports lost: queued=%+v mail=%v reports=%v", rec.Queued, rec.Mail, rec.Reports)
	}
	startsMu.Lock()
	if starts != 0 {
		t.Fatalf("orphan child launched during cutover: %d starts", starts)
	}
	startsMu.Unlock()
}

// TestOrdinaryStartClearsUnansweredAfterProcessEnd is the same-minor
// counterpart: through StartForPublication the journal gets the ordinary
// process-loss disposition (cleared when the process ends) because no
// cutover protection was ever installed.
func TestOrdinaryStartClearsUnansweredAfterProcessEnd(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := t.TempDir()
	now := time.Now().UTC().Format(time.RFC3339)
	id := "samelead00000001"
	writeCutoverFileRecord(t, dir, Record{
		ReplyID: id, WSKey: "same-key", Backend: BackendCodex, Profile: "chat", Root: root,
		CreatedAt: now, HostPID: 424248, TurnOpen: true, TurnMark: 1, Sends: 1,
		Queued:           []QueuedInput{{Text: "next work"}},
		UnansweredInputs: cutoverJournal("unconfirmed steer"),
	})

	procs := make(chan *startupTestProc, 4)
	r := cutoverFileRunner(t, dir, root, func(spec StartSpec) (Process, error) {
		p := newStartupTestProc()
		procs <- p
		return p, nil
	})
	serving := make(chan struct{})
	r.StartForPublication(nil, serving)
	close(serving)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var proc *startupTestProc
	select {
	case proc = <-procs:
	case <-ctx.Done():
		t.Fatalf("ordinary start did not launch after serving: %v", ctx.Err())
	}
	if err := proc.Close(); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "journal cleared by ordinary process end", func() (bool, string) {
		rec, err := readRecord(wsdashboard.SessionDir(dir, id))
		if err != nil {
			return false, err.Error()
		}
		return rec.UnansweredInputs == nil && !rec.TurnOpen, "journal retained or turn open"
	})
}

// TestCutoverShardIncompleteScan proves the shard barrier cannot block
// forever behind an indefinitely incomplete shard scan: a shard candidate
// fails retryably with its binding untouched, while a non-shard candidate
// settles through the completed non-shard pass without waiting at all.
func TestCutoverShardIncompleteScan(t *testing.T) {
	t.Run("shard candidate fails retryably", func(t *testing.T) {
		t.Parallel()
		h, _ := workerRecoveryHarness(t, BackendAgy, true)
		id, old := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
		h.runner.Close()
		h.holders.restart()
		rekeyShardWorkers(t, h, 4103, []struct{ convID, oldID, shardID string }{{id, old, "gs-cutover-1"}})
		h.holders.vanish("gs-cutover-1")

		host := newRunnerScanHolders(h.holders)
		close(host.first) // the complete pass never happens
		var completeOnce sync.Once
		closeComplete := func() { completeOnce.Do(func() { close(host.complete) }) }
		t.Cleanup(closeComplete)
		h.opts.Alive = func(int) bool { return false }
		h.opts.heartbeat = time.Hour
		h.opts.Holders = host

		r := NewRunner(h.opts)
		h.runner = r
		r.SetEndpoint("http://127.0.0.1:1")
		t.Cleanup(r.Close)
		serving := make(chan struct{})
		if err := r.StartForCutoverPublication(nil, serving, []string{id}); err == nil {
			t.Fatal("cutover with indefinitely incomplete shard scan did not fail retryably")
		} else if !strings.Contains(err.Error(), "shard holder scan incomplete") {
			t.Fatalf("unexpected error: %v", err)
		}
		rec := h.record(id)
		if rec.HolderID != "gs-cutover-1" || !rec.TurnOpen {
			t.Fatalf("shard candidate settled from incomplete evidence: holder=%q turnOpen=%v", rec.HolderID, rec.TurnOpen)
		}
	})

	t.Run("non-shard candidate proceeds", func(t *testing.T) {
		t.Parallel()
		h, _ := workerRecoveryHarness(t, BackendClaude)
		id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
		h.runner.Close()
		h.holders.restart()
		h.holders.vanish(holder)

		host := newRunnerScanHolders(h.holders)
		close(host.first) // shard inventory stays incomplete forever
		var completeOnce sync.Once
		closeComplete := func() { completeOnce.Do(func() { close(host.complete) }) }
		t.Cleanup(closeComplete)
		h.opts.Alive = func(int) bool { return false }
		h.opts.heartbeat = time.Hour
		h.opts.Holders = host

		r := NewRunner(h.opts)
		h.runner = r
		r.SetEndpoint("http://127.0.0.1:1")
		t.Cleanup(r.Close)
		serving := make(chan struct{})
		if err := r.StartForCutoverPublication(nil, serving, []string{id}); err != nil {
			t.Fatalf("non-shard cutover blocked behind incomplete shard scan: %v", err)
		}
		rec := h.record(id)
		if rec.HolderID != "" || rec.TurnOpen {
			t.Fatalf("non-shard candidate not settled: holder=%q turnOpen=%v", rec.HolderID, rec.TurnOpen)
		}
	})
}
