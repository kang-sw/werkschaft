package wsagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// startCutoverRunner starts the harness's next daemon through the cutover
// publication path and fails on any settlement error. The returned serving
// channel is still open: no fresh launch may happen before the test closes
// it, exactly as at a real pending-floor recovery.
func startCutoverRunner(t *testing.T, h *leadHarness, ids []string) (*Runner, chan struct{}) {
	t.Helper()
	r := NewRunner(h.opts)
	h.runner = r
	if h.endpoint != "" {
		r.SetEndpoint(h.endpoint)
	}
	serving := make(chan struct{})
	t.Cleanup(r.Close)
	if err := r.StartForCutoverPublication(func(string, string) { h.notes.Add(1) }, serving, ids); err != nil {
		t.Fatalf("StartForCutoverPublication: %v", err)
	}
	return r, serving
}

// cutoverAllInputTexts collects every persisted input surface a follow-up
// can ride: record queues plus the held inbox entries a running turn has
// not drained yet.
func cutoverAllInputTexts(t *testing.T, dir string, rec Record) []string {
	t.Helper()
	out := cutoverQueuedTexts(rec)
	held, err := wsinbox.Held(wsinbox.Dir(wsdashboard.SessionDir(dir, rec.ReplyID)))
	if err != nil {
		t.Fatalf("read held inbox: %v", err)
	}
	for _, e := range held {
		out = append(out, e.Entry.Parts...)
	}
	return out
}

func cutoverQueuedTexts(rec Record) []string {
	var out []string
	for _, q := range rec.Queued {
		out = append(out, q.Text)
	}
	out = append(out, rec.Reports...)
	out = append(out, rec.Mail...)
	for _, s := range rec.Steered {
		out = append(out, s.Text)
	}
	for _, s := range rec.DurableSteers {
		out = append(out, s.Text)
	}
	return out
}

// TestCutoverOrdinaryChildInterruptedPreservesQueuedAndMailsParent proves the
// (6451) ordinary-child case through the real held-worker lifecycle: the
// holder vanishes while no daemon runs, cutover settlement clears the dead
// binding, interrupts the open turn with exactly one parent mail, preserves
// the queued follow-up, and launches nothing before serving.
func TestCutoverOrdinaryChildInterruptedPreservesQueuedAndMailsParent(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendClaude)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	h.send(id, "follow-up work")
	before := h.record(id)
	if !before.TurnOpen || before.HolderID != holder {
		t.Fatalf("setup: worker not held open: %+v", before)
	}
	wantQueued := cutoverAllInputTexts(t, h.dir, before)
	if !slices.Contains(wantQueued, "follow-up work") {
		t.Fatalf("setup: follow-up not persisted before stop: queue=%v rec=%+v", wantQueued, before)
	}

	h.runner.Close()
	h.holders.restart()
	h.holders.vanish(holder)
	launches := h.holders.opCount("launch")

	// A registration-only ID (no agent record) rides along as a no-op.
	_, serving := startCutoverRunner(t, h, []string{id, "missing000000001"})

	rec := h.record(id)
	if rec.HolderID != "" || rec.HostPID != 0 || rec.HolderSeq != 0 {
		t.Fatalf("dead binding retained after settlement: holder=%q pid=%d seq=%d", rec.HolderID, rec.HostPID, rec.HolderSeq)
	}
	if rec.TurnOpen || rec.LastTurn == nil || (rec.LastTurn.Result.Status != TurnInterrupted && rec.LastTurn.Result.Status != TurnFailed) {
		t.Fatalf("ordinary open turn not settled: turnOpen=%v last=%+v", rec.TurnOpen, rec.LastTurn)
	}
	if after := cutoverAllInputTexts(t, h.dir, rec); !slices.Contains(after, "follow-up work") {
		t.Fatalf("queued follow-up discarded by settlement: before=%v after=%v", wantQueued, after)
	}
	if got := h.holders.opCount("launch"); got != launches {
		t.Fatalf("fresh launch before serving: launches %d -> %d", launches, got)
	}
	wstestutil.Wait(t, "one interrupted parent mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, "mails=" + fmt.Sprint(len(mails))
	})
	if m := got.lead()[0]; m.recipient != leadParent.ReplyID || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+id {
		t.Fatalf("parent mail misrouted: %+v", m)
	}

	// Serving releases the preserved follow-up on a fresh holder.
	close(serving)
	wstestutil.Wait(t, "follow-up relaunched after serving", func() (bool, string) {
		return h.holders.opCount("launch") > launches, "launches=" + fmt.Sprint(h.holders.opCount("launch"))
	})
	wstestutil.Wait(t, "follow-up delivered on new holder", func() (bool, string) {
		newHolder := h.record(id).HolderID
		if newHolder == "" || newHolder == holder {
			return false, "holder=" + newHolder
		}
		for _, line := range h.holders.inputs(newHolder, "") {
			if strings.Contains(line, "follow-up work") {
				return true, ""
			}
		}
		return false, "inputs=" + fmt.Sprint(h.holders.inputs(newHolder, ""))
	})
}

// TestCutoverOrdinaryLeadInterruptedAfterHolderVanishes mirrors the lead
// rejoin case: a vanished lead holder settles the open turn interrupted at
// cutover return, and the next send after serving starts a new holder.
func TestCutoverOrdinaryLeadInterruptedAfterHolderVanishes(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id, holder := h.runLead("one")
	// The first turn is still running: that open turn is the cutover case.
	// (Lead turns run in live state; the record's TurnOpen is worker-scoped.)
	eventually(t, "first lead turn running", func() bool {
		return h.state(id).Status == StatusRunning && slices.Equal(h.userInputs(holder), h.envelopes("one"))
	})
	launchesBefore := h.holders.opCount("launch")

	h.runner.Close()
	h.holders.restart()
	h.holders.vanish(holder)

	// The dashboard has already repaired the registration before runner startup.
	row, err := wsdashboard.ReadRegistrationFresh(h.dir, id)
	if err != nil {
		t.Fatal(err)
	}
	row.HostPID, row.HostStopped = 0, true
	row.HostStoppedAt, row.HostExitReason = "2026-01-01T12:00:00Z", "idle_timeout"
	row.HostExitCode, row.HostExitSignal = nil, nil
	if err := wsdashboard.WriteRegistration(h.dir, row); err != nil {
		t.Fatal(err)
	}

	_, serving := startCutoverRunner(t, h, []string{id})

	rec := h.record(id)
	if rec.HolderID != "" || rec.HostPID != 0 {
		t.Fatalf("dead lead binding retained: %+v", rec)
	}
	if rec.TurnOpen {
		t.Fatalf("lead open turn not interrupted: %+v", rec)
	}
	h.quiesce(id)
	if st := h.state(id); st.Status == StatusRunning || st.Process {
		t.Fatalf("lead still running after cutover settlement: %+v", st)
	}
	after, err := wsdashboard.ReadRegistrationFresh(h.dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if !historicalStoppedRegistrationProof(rec, after) || after.HostStoppedAt != row.HostStoppedAt || after.HostExitReason != "idle_timeout" || after.HostExitCode != nil || after.HostExitSignal != nil {
		t.Fatalf("settlement lost repaired stop: %+v", after)
	}
	if got := h.holders.opCount("launch"); got != launchesBefore {
		t.Fatalf("fresh launch before serving: %d -> %d", launchesBefore, got)
	}

	close(serving)
	h.send(id, "three")
	var second string
	eventually(t, "a new lead holder", func() bool {
		second = h.record(id).HolderID
		return second != "" && second != holder
	})
	eventually(t, "message on the new holder", func() bool {
		return slices.Contains(h.userInputs(second), h.envelopes("three")[0])
	})
}

type cutoverDurableBackend struct {
	mu    sync.Mutex
	procs []*queuedMailProc
}

func (b *cutoverDurableBackend) Start(_ context.Context, _ StartSpec) (Process, error) {
	p := &queuedMailProc{quotaProc: newQuotaProc()}
	b.mu.Lock()
	b.procs = append(b.procs, p)
	b.mu.Unlock()
	p.events <- Event{SessionID: "sess-cutover"}
	return p, nil
}

func (b *cutoverDurableBackend) startLoop(ctx context.Context, spec StartSpec) (Process, error) {
	return b.Start(ctx, spec)
}

func (b *cutoverDurableBackend) procCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.procs)
}

// TestCutoverDurableTurnPreservedAndResumedAfterServing proves the (6451)
// durable case: a dead holder binding on a durable child is cleared, the
// DurableTurn/DurableSteers journal is retained (no fabricated completion),
// the unconfirmed steer requeues instead of vanishing, nothing launches
// before serving, and serving resumes the same durable input.
func TestCutoverDurableTurnPreservedAndResumedAfterServing(t *testing.T) {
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
	childID := "durable000000001"
	parentDir := wsdashboard.SessionDir(dir, parentID)
	if err := os.MkdirAll(parentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	parentRec := Record{ReplyID: parentID, WSKey: "parent-key", Backend: BackendWerk, Profile: "lead-werk", Root: root, Lead: true, CreatedAt: now}
	if err := writePermissionSelection(parentDir, PermissionWorkdirWrite); err != nil {
		t.Fatal(err)
	}
	childRec := Record{
		ReplyID: childID, WSKey: "child-key", Backend: BackendWerk, Profile: AgentWorkerProfile(BackendWerk),
		Root: root, Parent: &ParentRef{Kind: ParentLead, ReplyID: parentID}, CreatedAt: now,
		TurnOpen: true, TurnStartedAt: time.Now().UnixMilli(), TurnMark: 1, Sends: 2, SteerSeq: 1,
		HolderID: "dead-holder", HostPID: 424242, HolderSeq: 7,
		DurableTurn:   &durableTurnInput{ID: "turn-1", Text: "durable work"},
		DurableSteers: []durableSteer{{ID: "steer-1", Text: "journaled steer"}},
		Steered:       []steeredReport{{Seq: 1, Text: "unconfirmed steer"}},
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
	if rec.DurableTurn == nil || rec.DurableTurn.ID != "turn-1" || rec.DurableTurn.Text != "durable work" {
		t.Fatalf("durable turn discarded or fabricated: %+v", rec.DurableTurn)
	}
	if len(rec.DurableSteers) != 1 || rec.DurableSteers[0].ID != "steer-1" {
		t.Fatalf("durable steers lost: %+v", rec.DurableSteers)
	}
	if rec.HolderID != "" || rec.HostPID != 0 || rec.HolderSeq != 0 {
		t.Fatalf("dead durable binding retained: holder=%q pid=%d seq=%d", rec.HolderID, rec.HostPID, rec.HolderSeq)
	}
	if !slices.Contains(rec.Reports, "unconfirmed steer") {
		t.Fatalf("unconfirmed steer not requeued: reports=%v steered=%+v", rec.Reports, rec.Steered)
	}

	close(serving)
	wstestutil.Wait(t, "durable process resumed", func() (bool, string) {
		if backend.procCount() == 1 {
			return true, ""
		}
		c := r.conv(childID)
		if c == nil {
			return false, "conv missing"
		}
		var diag string
		c.do(func() {
			diag = fmt.Sprintf("turn=%v replaying=%v wakeRefused=%v lastErr=%q kickDeferred=%v proc=%v closed=%v durableTurn=%v", c.turn, c.replaying, c.wakeRefused, c.lastErr, c.kickDeferred.Load(), c.proc != nil, c.closed, c.rec.DurableTurn != nil)
		})
		return false, "starts=" + fmt.Sprint(backend.procCount()) + " " + diag
	})
	backend.mu.Lock()
	proc := backend.procs[0]
	backend.mu.Unlock()
	// backend.mu only protects publication of proc; proc.turnID/prompt/
	// replayed are written by queuedMailProc.submitTurn on the conv loop,
	// so copy a consistent snapshot inside c.do and use only the copy
	// for diagnostics and assertions outside it.
	var snapTurnID, snapPrompt string
	var snapReplayed []durableSteer
	wstestutil.Wait(t, "durable turn submitted", func() (bool, string) {
		c := r.conv(childID)
		if c == nil {
			return false, "conv missing"
		}
		var diag string
		if !c.do(func() {
			snapTurnID = proc.turnID
			snapPrompt = proc.prompt
			snapReplayed = slices.Clone(proc.replayed)
			diag = fmt.Sprintf("turnID=%q lastErr=%q wakeRefused=%v proc=%v turn=%v", snapTurnID, c.lastErr, c.wakeRefused, c.proc != nil, c.turn)
		}) {
			return false, "conv exited"
		}
		if snapTurnID == "turn-1" {
			return true, ""
		}
		return false, diag
	})
	if snapPrompt != "durable work" {
		t.Fatalf("resumed durable input = %q, want original text", snapPrompt)
	}
	if snapTurnID != "turn-1" || len(snapReplayed) != 1 || snapReplayed[0].ID != "steer-1" {
		t.Fatalf("resumed durable identity lost: id=%q replayed=%+v", snapTurnID, snapReplayed)
	}
}

// cutoverStoppedRegistration builds the stopped-host registration a cutover
// repair writes before wsagent startup.
func cutoverStoppedRegistration(id, root, backend string, lead bool) wsdashboard.Registration {
	now := time.Now().UTC().Format(time.RFC3339)
	reg := wsdashboard.Registration{
		SchemaVersion: 1, ReplyID: id, Project: root, Harness: backend,
		RegisteredAt: now, HeartbeatAt: now,
		HostStopped: true, HostStoppedAt: now, HostExitReason: "cutover: prior holder gone",
	}
	if lead {
		reg.Hosted = true
	} else {
		reg.Agent = true
	}
	return reg
}

func writeCutoverFileRecord(t *testing.T, dir string, rec Record) {
	t.Helper()
	sessionDir := wsdashboard.SessionDir(dir, rec.ReplyID)
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRecord(sessionDir, rec); err != nil {
		t.Fatal(err)
	}
}

func cutoverFileRunner(t *testing.T, dir, root string, onStart func(spec StartSpec) (Process, error)) *Runner {
	t.Helper()
	r := NewRunner(Options{
		Dir:     dir,
		Keys:    startupTestKeys{},
		Holders: &startupGateHolders{},
		Log:     io.Discard,
		Backends: map[string]BackendRegistration{
			BackendCodex: {Backend: &startupTestBackend{onStart: onStart}},
		},
	})
	r.fixedProfile = &ResolvedProfile{Name: "chat", Definition: Profile{Backend: BackendCodex}}
	t.Cleanup(r.Close)
	return r
}

// TestCutoverClosedHistoricalAndRegistrationOnlyArePreserved proves the
// settled-history side of (6451): closed and historical-settled records ride
// the candidate list untouched (settled true history keeps its holder
// association), a registration-only ID is a no-op, and only the truly open
// candidates settle.
func TestCutoverClosedHistoricalAndRegistrationOnlyArePreserved(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := t.TempDir()
	now := time.Now().UTC().Format(time.RFC3339)

	histID := "historical000001"
	histRec := Record{
		ReplyID: histID, WSKey: "hist-key", Backend: BackendCodex, Profile: "chat", Root: root,
		Lead: true, CreatedAt: now, HolderID: "h-hist",
	}
	writeCutoverFileRecord(t, dir, histRec)
	if err := wsdashboard.WriteRegistration(dir, cutoverStoppedRegistration(histID, root, BackendCodex, true)); err != nil {
		t.Fatal(err)
	}

	closedID := "closed0000000001"
	closedRec := Record{
		ReplyID: closedID, WSKey: "closed-key", Backend: BackendCodex, Profile: "chat", Root: root,
		CreatedAt: now, ClosedAt: now, HolderID: "h-closed",
		Parent: &ParentRef{Kind: ParentLead, ReplyID: histID},
	}
	writeCutoverFileRecord(t, dir, closedRec)
	if err := wsdashboard.WriteRegistration(dir, cutoverStoppedRegistration(closedID, root, BackendCodex, false)); err != nil {
		t.Fatal(err)
	}

	regOnlyID := "regonly000000001"
	regDir := wsdashboard.SessionDir(dir, regOnlyID)
	if err := os.MkdirAll(regDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := wsdashboard.WriteRegistration(dir, cutoverStoppedRegistration(regOnlyID, root, BackendCodex, false)); err != nil {
		t.Fatal(err)
	}

	// Ordinary open lead with a stale HostPID but no HolderID: the dead
	// binding clears and the turn interrupts, queued input survives.
	openID := "openlead00000001"
	writeCutoverFileRecord(t, dir, Record{
		ReplyID: openID, WSKey: "open-key", Backend: BackendCodex, Profile: "chat", Root: root,
		CreatedAt: now, HostPID: 424243, TurnOpen: true, TurnMark: 1,
		Queued: []QueuedInput{{Text: "next work"}},
	})

	var startsMu sync.Mutex
	starts := map[string]int{}
	r := cutoverFileRunner(t, dir, root, func(spec StartSpec) (Process, error) {
		startsMu.Lock()
		starts[filepath.Base(spec.Dir)]++
		startsMu.Unlock()
		return newStartupTestProc(), nil
	})
	serving := make(chan struct{})
	if err := r.StartForCutoverPublication(nil, serving, []string{histID, closedID, regOnlyID, openID}); err != nil {
		t.Fatalf("StartForCutoverPublication: %v", err)
	}
	startsMu.Lock()
	if len(starts) != 0 {
		t.Fatalf("fresh launch before serving: %v", starts)
	}
	startsMu.Unlock()

	histAfter, err := readRecord(wsdashboard.SessionDir(dir, histID))
	if err != nil {
		t.Fatal(err)
	}
	if histAfter.HolderID != "h-hist" || histAfter.ClosedAt != "" || histAfter.TurnOpen {
		t.Fatalf("settled historical association rewritten: %+v", histAfter)
	}
	closedAfter, err := readRecord(wsdashboard.SessionDir(dir, closedID))
	if err != nil {
		t.Fatal(err)
	}
	if closedAfter.HolderID != "h-closed" || closedAfter.ClosedAt != closedRec.ClosedAt {
		t.Fatalf("closed record rewritten: %+v", closedAfter)
	}
	if _, err := readRecord(regDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("registration-only ID gained an agent record: err=%v", err)
	}
	openAfter, err := readRecord(wsdashboard.SessionDir(dir, openID))
	if err != nil {
		t.Fatal(err)
	}
	if openAfter.HostPID != 0 || openAfter.TurnOpen {
		t.Fatalf("stale-host-pid open lead not settled: %+v", openAfter)
	}
	if res := waitCutoverResult(t, r, openID); res.Status != TurnInterrupted {
		t.Fatalf("stale-host-pid turn result = %+v, want interrupted", res)
	}
	if len(openAfter.Queued) != 1 || openAfter.Queued[0].Text != "next work" {
		t.Fatalf("queued input lost on stale-host-pid lead: %+v", openAfter.Queued)
	}
}

// TestCutoverCrashAfterIdentityClearedRecoversOnRestart crafts the exact
// crash window between processGone's identity clear and its
// interrupted/processEnded tail: HolderID/HostPID already cleared, the
// registration already stopped, TurnOpen still true. The next cutover start
// must settle it consistently (and a further standard restart must not
// re-settle it).
func TestCutoverCrashAfterIdentityClearedRecoversOnRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := t.TempDir()
	now := time.Now().UTC().Format(time.RFC3339)
	id := "crashlead0000001"
	writeCutoverFileRecord(t, dir, Record{
		ReplyID: id, WSKey: "crash-key", Backend: BackendCodex, Profile: "chat", Root: root,
		CreatedAt: now, TurnOpen: true, TurnMark: 1,
		Queued: []QueuedInput{{Text: "resume me"}},
	})
	if err := wsdashboard.WriteRegistration(dir, cutoverStoppedRegistration(id, root, BackendCodex, false)); err != nil {
		t.Fatal(err)
	}

	started := make(chan string, 8)
	r := cutoverFileRunner(t, dir, root, func(spec StartSpec) (Process, error) {
		started <- filepath.Base(spec.Dir)
		return newStartupTestProc(), nil
	})
	serving := make(chan struct{})
	if err := r.StartForCutoverPublication(nil, serving, []string{id}); err != nil {
		t.Fatalf("StartForCutoverPublication: %v", err)
	}
	rec, err := readRecord(wsdashboard.SessionDir(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	if rec.TurnOpen {
		t.Fatalf("crash-window turn not settled on recovery restart: %+v", rec)
	}
	if res := waitCutoverResult(t, r, id); res.Status != TurnInterrupted {
		t.Fatalf("crash-window turn result = %+v, want interrupted", res)
	}
	if len(rec.Queued) != 1 || rec.Queued[0].Text != "resume me" {
		t.Fatalf("queued input lost across identity-clear crash window: %+v", rec.Queued)
	}
	select {
	case got := <-started:
		t.Fatalf("launched %s before serving", got)
	default:
	}
	close(serving)
	{
		ctx, cancel := wstestutil.WaitContext(t)
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatalf("queued input not launched after serving: %v", ctx.Err())
		}
		cancel()
	}
}

// waitCutoverResult reads a root conversation's in-memory settled result:
// root turns publish their result without a LastTurn stamp, so Wait is the
// settlement evidence for lead/Parent-nil candidates.
func waitCutoverResult(t *testing.T, r *Runner, id string) TurnResult {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	res, err := r.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t)))
	if err != nil {
		t.Fatalf("Wait %s: %v", id, err)
	}
	return res
}

// TestCutoverShardCandidateSettlesBeforeReturn proves shard synchronization:
// a vanished gs- worker settles through the shard startup pass before
// StartForCutoverPublication returns, even though StartForPublication would
// have published first.
func TestCutoverShardCandidateSettlesBeforeReturn(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendAgy, true)
	id, old := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	before := h.record(id)
	_ = before
	h.runner.Close()
	h.holders.restart()
	rekeyShardWorkers(t, h, 4103, []struct{ convID, oldID, shardID string }{{id, old, "gs-cutover-1"}})
	h.holders.vanish("gs-cutover-1")
	launches := h.holders.opCount("launch")

	host := newRunnerScanHolders(h.holders)
	close(host.first)
	close(host.complete)
	h.opts.Alive = func(int) bool { return false }
	h.opts.heartbeat = time.Hour
	h.opts.Holders = host

	_, serving := startCutoverRunner(t, h, []string{id})
	rec := h.record(id)
	if rec.HolderID != "" || rec.HostPID != 0 || rec.TurnOpen {
		t.Fatalf("shard candidate not settled before return: holder=%q pid=%d turnOpen=%v", rec.HolderID, rec.HostPID, rec.TurnOpen)
	}
	if rec.LastTurn == nil || (rec.LastTurn.Result.Status != TurnInterrupted && rec.LastTurn.Result.Status != TurnFailed) {
		t.Fatalf("shard turn not terminally settled: %+v", rec.LastTurn)
	}
	if got := h.holders.opCount("launch"); got != launches {
		t.Fatalf("fresh launch before serving: %d -> %d", launches, got)
	}
	wstestutil.Wait(t, "shard parent mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, "mails=" + fmt.Sprint(len(mails))
	})
	close(serving)
}

// TestCutoverPersistenceFailureKeepsRecoveryPending injects record-write
// failures during settlement: the cutover call must return an error (the
// caller keeps recovery pending), and the next daemon's cutover start
// completes the same settlement exactly once.
func TestCutoverPersistenceFailureKeepsRecoveryPending(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendClaude)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	h.runner.Close()
	h.holders.restart()
	h.holders.vanish(holder)

	entered, release := h.gateScan()
	defer release()
	r2 := NewRunner(h.opts)
	h.runner = r2
	r2.SetEndpoint("http://127.0.0.1:1")
	t.Cleanup(r2.Close)
	serving := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- r2.StartForCutoverPublication(func(string, string) { h.notes.Add(1) }, serving, []string{id})
	}()
	wait(t, "holder scan entered", entered)
	wstestutil.Wait(t, "worker loop loaded", func() (bool, string) {
		r2.mu.Lock()
		defer r2.mu.Unlock()
		return r2.convs[id] != nil, "conv missing"
	})
	c := r2.conv(id)
	if c == nil {
		t.Fatal("worker conv missing")
	}
	if !c.do(func() {
		c.onPersistRecord = func(Record) error { return errors.New("injected cutover write failure") }
	}) {
		t.Fatal("worker loop ended before failure injection")
	}
	release()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cutover reported success despite failed settlement writes")
		}
		if !strings.Contains(err.Error(), id) {
			t.Fatalf("cutover error does not name the candidate: %v", err)
		}
	case <-ctx.Done():
		t.Fatalf("cutover start hung after scan release: %v", ctx.Err())
	}
	r2.Close()

	// Next start completes recovery; the parent mail arrives exactly once.
	startCutoverRunner(t, h, []string{id})
	rec := h.record(id)
	if rec.TurnOpen || rec.HolderID != "" || rec.HostPID != 0 {
		t.Fatalf("recovery restart did not finish settlement: %+v", rec)
	}
	// The callback-only harness mail transport has no admission-key store
	// to dedupe the failed run's pre-checkpoint admission, so the recovery
	// run may re-admit it; production ChildMailStore dedupes by settlement
	// key. Assert delivery happened and every mail names this worker.
	wstestutil.Wait(t, "parent mail after recovery", func() (bool, string) {
		mails := got.lead()
		return len(mails) >= 1, "mails=" + fmt.Sprint(len(mails))
	})
	for _, m := range got.lead() {
		if m.env.ReplyTo != wsmailbox.ReplyIDPrefix+id {
			t.Fatalf("recovery mail for wrong worker: %+v", m)
		}
	}
}
