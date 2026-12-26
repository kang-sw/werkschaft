package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	unconfirmedReason = "the saved history cannot be reconciled"
	unconfirmedSecret = "PRIVATE-BODY"
)

// newUnconfirmedWorker restores an open Codex worker turn with these steers.
// The test owns the conversation loop.
func newUnconfirmedWorker(t *testing.T, steered ...steeredReport) (*conv, *queuedMailProc, *childMailRecorder, *logBuffer) {
	t.Helper()
	rec := Record{
		ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: BackendCodex,
		Parent: &leadParent, TurnOpen: true, HolderID: "holder", Steered: steered, SteerSeq: len(steered),
	}
	c, p := restoreQueuedMailWorker(t, ProcessExternal, rec)
	mail, log := &childMailRecorder{}, &logBuffer{}
	c.r.opts.ChildMail, c.r.opts.Log = mail.add, log
	return c, p, mail, log
}

// addTestPeer registers a resident conversation without a loop for this test.
func addTestPeer(t *testing.T, r *Runner, id string, closed bool) *conv {
	t.Helper()
	peer := &conv{r: r, id: id, rec: Record{ReplyID: id}, closed: closed, mailC: make(chan struct{}, 1)}
	r.mu.Lock()
	r.convs[id] = peer
	r.mu.Unlock()
	t.Cleanup(func() {
		r.mu.Lock()
		delete(r.convs, id)
		r.mu.Unlock()
	})
	return peer
}

// unconfirmedMail splits the mail into system notices by recipient and the
// parent's turn reports.
func unconfirmedMail(t *testing.T, mail *childMailRecorder) (notices map[string][]string, reports []string) {
	t.Helper()
	notices = map[string][]string{}
	for _, m := range mail.list() {
		if m.env.Label == wsmailbox.SystemLabel {
			if m.env.ReplyTo != "" || m.env.From != "" {
				t.Fatalf("system notice claims a sender: %+v", m.env)
			}
			notices[m.recipient] = append(notices[m.recipient], m.env.Content)
			continue
		}
		if m.recipient != leadParent.ReplyID {
			t.Fatalf("turn report went to %s", m.recipient)
		}
		reports = append(reports, m.env.Content)
	}
	return notices, reports
}

func TestCodexWorkerUnconfirmedSenders(t *testing.T) {
	c, p, mail, log := newUnconfirmedWorker(t,
		steeredReport{Seq: 11, Text: unconfirmedSecret + " a", Mail: unconfirmedSecret + " a", Senders: []string{"alice"}},
		steeredReport{Seq: 12, Text: unconfirmedSecret + " b", Senders: []string{"bob", "alice"}},
		steeredReport{Seq: 13, Text: unconfirmedSecret + " old record"},
		steeredReport{Seq: 14, Text: unconfirmedSecret + " c", Senders: []string{"closed", "unknown", "worker", "peer@repo"}},
		steeredReport{Seq: 15, Text: unconfirmedSecret + " d", Senders: []string{"parked"}},
		steeredReport{Seq: 16, Text: unconfirmedSecret + " e", Senders: []string{leadParent.ReplyID}},
	)
	alice := addTestPeer(t, c.r, "alice", false)
	addTestPeer(t, c.r, "bob", false)
	addTestPeer(t, c.r, "closed", true)
	addTestPeer(t, c.r, leadParent.ReplyID, false)
	c.r.mu.Lock()
	c.r.parked = map[string]bool{"parked": true}
	c.r.mu.Unlock()
	t.Cleanup(func() {
		c.r.mu.Lock()
		c.r.parked = nil
		c.r.mu.Unlock()
	})

	c.failCodexWorkerRecovery(unconfirmedReason)

	notices, reports := unconfirmedMail(t, mail)
	want := map[string][]int{"alice": {11, 12}, "bob": {12}, "parked": {15}}
	if got := slices.Sorted(maps.Keys(notices)); !slices.Equal(got, slices.Sorted(maps.Keys(want))) {
		t.Fatalf("notice recipients = %v, want %v", got, want)
	}
	for id, seqs := range want {
		if len(notices[id]) != 1 || !strings.Contains(notices[id][0], AgentAddress("worker")) {
			t.Fatalf("%s notices = %q, want one naming the worker", id, notices[id])
		}
		for seq := 11; seq <= 16; seq++ {
			if named := strings.Contains(notices[id][0], fmt.Sprint(seq)); named != slices.Contains(seqs, seq) {
				t.Errorf("%s notice names %d = %v: %q", id, seq, named, notices[id][0])
			}
		}
	}
	if len(alice.mailC) != 1 || !alice.mailDebounce.flush.Load() {
		t.Error("resident sender was not woken for its notice")
	}
	if len(reports) != 1 || !strings.HasPrefix(reports[0], "turn "+TurnFailed) {
		t.Fatalf("parent reports = %q, want one failure", reports)
	}
	for seq := 11; seq <= 16; seq++ {
		if !strings.Contains(reports[0], fmt.Sprint(seq)) {
			t.Errorf("parent failure omits sequence %d: %q", seq, reports[0])
		}
	}
	if n := strings.Count(log.String(), replayRecoveryLogPrefix); n != 1 {
		t.Fatalf("recovery failure lines = %d, want 1: %s", n, log)
	}
	rec := queuedMailSnapshot(t, c)
	raw := string(mustJSON(t, rec))
	for where, text := range map[string]string{
		"log": log.String(), "status": c.lastError(), "record": raw,
		"mail": fmt.Sprint(notices, reports),
	} {
		if strings.Contains(text, unconfirmedSecret) {
			t.Errorf("%s holds message text: %s", where, text)
		}
		if strings.Contains(strings.ToLower(text), "lost") {
			t.Errorf("%s calls an unconfirmed delivery lost: %s", where, text)
		}
	}
	if rec.TurnOpen || len(rec.Steered)+len(rec.Reports)+len(rec.Mail)+len(rec.Queued) != 0 || len(p.attempts) != 0 || p.prompt != "" {
		t.Fatalf("input still pending or resent: record=%s attempts=%+v prompt=%q", raw, p.attempts, p.prompt)
	}

	// Nothing is left to fail twice.
	c.failCodexWorkerRecovery(unconfirmedReason)
	if notices, reports := unconfirmedMail(t, mail); len(notices) != len(want) || len(reports) != 1 {
		t.Fatalf("second failure posted again: notices=%q reports=%q", notices, reports)
	}
}

// A failure with a settlement already pending adds nothing to that report, so
// a parent that sent a steer needs its own notice.
func TestCodexWorkerUnconfirmedParentDuringSettlement(t *testing.T) {
	c, _, mail, _ := newUnconfirmedWorker(t, steeredReport{Seq: 1, Text: "x", Senders: []string{leadParent.ReplyID}})
	addTestPeer(t, c.r, leadParent.ReplyID, false)
	c.pendingSettlement = &settlementRetry{status: TurnFailed}
	c.failCodexWorkerRecovery(unconfirmedReason)
	if notices, _ := unconfirmedMail(t, mail); len(notices[leadParent.ReplyID]) != 1 {
		t.Fatalf("parent notices = %q, want one", notices)
	}
}

// Only an open Codex worker turn takes the new path; every other recovery
// failure returns its steers to the queue as before.
func TestCodexWorkerUnconfirmedOtherWorkersRequeue(t *testing.T) {
	for name, edit := range map[string]func(*Record){
		"other harness": func(r *Record) { r.Backend = BackendClaude },
		"closed turn":   func(r *Record) { r.TurnOpen = false },
	} {
		t.Run(name, func(t *testing.T) {
			c, _, mail, _ := newUnconfirmedWorker(t, steeredReport{Seq: 1, Text: "keep me", Senders: []string{"alice"}})
			addTestPeer(t, c.r, "alice", false)
			edit(&c.rec)
			c.failCodexWorkerRecovery(unconfirmedReason)
			if notices, _ := unconfirmedMail(t, mail); len(notices) != 0 || !slices.Equal(c.rec.Reports, []string{"keep me"}) {
				t.Fatalf("notices=%q reports=%q, want only the requeued steer", notices, c.rec.Reports)
			}
		})
	}
}

// The unanswered journal must not hand a failed steer to a continuation, even
// when Codex already answered its RPC.
func TestCodexWorkerUnconfirmedJournal(t *testing.T) {
	entries := []unansweredInput{{ID: "a", Seq: 1, Accepted: 1}, {ID: "b", Seq: 2, Accepted: 2}, {ID: "c", Seq: 3}, {ID: "d"}}
	rec := Record{UnansweredInputs: &unansweredJournal{TurnID: "turn", Entries: entries}}
	before := rec.UnansweredInputs
	rec.dropUnanswered([]int{2, 3})
	var ids []string
	for _, in := range rec.UnansweredInputs.Entries {
		ids = append(ids, in.ID)
	}
	if !slices.Equal(ids, []string{"a", "d"}) || len(before.Entries) != 4 || before.Entries[1].ID != "b" {
		t.Fatalf("kept %v, published snapshot %+v", ids, before.Entries)
	}
	rec.dropUnanswered([]int{1})
	rec.UnansweredInputs.Entries = rec.UnansweredInputs.Entries[:0]
	rec.dropUnanswered([]int{1})
	if rec.UnansweredInputs != nil {
		t.Fatalf("empty journal kept: %+v", rec.UnansweredInputs)
	}
	rec.dropUnanswered([]int{1})
}

// A claim that cannot be moved stays owned by the conversation, so the orphan
// check does not send it, and a later retry retires it.
func TestCodexWorkerUnconfirmedClaimRetry(t *testing.T) {
	c, _, _, _ := newUnconfirmedWorker(t)
	sendSteerEntry(t, c.r.opts.Dir, c.id, wsinbox.Entry{Parts: []string{"claimed"}}, c.r.opts.Now())
	c.refreshHeld()
	recs, _, _ := c.claimSteerInputs(nil)
	names := steerClaimNames(recs)
	if len(names) != 1 {
		t.Fatalf("claims = %v, want one", names)
	}
	c.steered = []steeredReport{{Seq: 1, Text: "claimed", InboxClaims: names}}
	// A file where the drained directory belongs fails the move everywhere.
	drained := wsinbox.DrainedDir(c.inbox)
	if err := os.RemoveAll(drained); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(drained, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c.failCodexWorkerRecovery(unconfirmedReason)
	if orphans, err := wsinbox.PendingClaims(c.inbox, c.committedClaims()); err != nil || len(orphans) != 0 {
		t.Fatalf("orphans = %+v, err = %v", orphans, err)
	}
	if !slices.Equal(c.pendingSteerClaims, names) {
		t.Fatalf("pending claims = %v, want %v", c.pendingSteerClaims, names)
	}
	if err := os.Remove(drained); err != nil {
		t.Fatal(err)
	}
	c.retrySteerClaims()
	if left, err := wsinbox.ClaimNames(c.inbox); err != nil || len(left) != 0 || len(c.pendingSteerClaims) != 0 {
		t.Fatalf("after retry: files=%v pending=%v err=%v", left, c.pendingSteerClaims, err)
	}
	if _, err := os.Stat(filepath.Join(drained, names[0])); err != nil {
		t.Fatal(err)
	}
}

// A failed acknowledgement followed by a crash before retry permits one
// redelivery from the surviving claim, then retires it for later restarts.
func TestCodexWorkerUnconfirmedClaimCrashReopen(t *testing.T) {
	c, p, _, log := newUnconfirmedWorker(t)
	const text = "claim crash reopen input"
	sendSteerEntry(t, c.r.opts.Dir, c.id, wsinbox.Entry{Parts: []string{text}}, c.r.opts.Now())
	c.refreshHeld()
	c.steerWorker()
	stored := queuedMailSnapshot(t, c)
	if len(p.attempts) != 1 || len(stored.Steered) != 1 || len(stored.Steered[0].InboxClaims) != 1 {
		t.Fatalf("before failure: attempts=%+v steered=%+v", p.attempts, stored.Steered)
	}
	names := slices.Clone(stored.Steered[0].InboxClaims)
	claim := filepath.Join(wsinbox.ClaimDir(c.inbox), names[0])
	body, err := os.ReadFile(claim)
	if err != nil {
		t.Fatal(err)
	}
	drained := wsinbox.DrainedDir(c.inbox)
	if err := os.RemoveAll(drained); err != nil {
		t.Fatal(err)
	}
	// A file at the destination makes the claim move fail on every OS.
	if err := os.WriteFile(drained, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c.failCodexWorkerRecovery(unconfirmedReason)
	if !slices.Equal(c.pendingSteerClaims, names) || !strings.Contains(log.String(), "retire unconfirmed steer claims:") {
		t.Fatalf("acknowledgement did not fail: pending=%v log=%s", c.pendingSteerClaims, log)
	}
	stored = queuedMailSnapshot(t, c)
	if stored.TurnOpen || len(stored.Steered)+len(stored.Queued)+len(stored.Reports)+len(stored.Mail) != 0 || stored.UnansweredInputs != nil {
		t.Fatalf("failed input still recorded: %+v", stored)
	}
	if left, err := wsinbox.ClaimNames(c.inbox); err != nil || !slices.Equal(left, names) {
		t.Fatalf("failed move lost the claim: files=%v err=%v", left, err)
	}

	dir, id, inbox := c.r.opts.Dir, c.id, c.inbox
	// This fixture owns the loop; Close has no registered conversation to
	// flush or retry. Drop all conversation state before repairing the fault.
	c.r.Close()
	c, p = nil, nil
	if err := os.Remove(drained); err != nil {
		t.Fatal(err)
	}
	reopen := func() (*conv, *queuedMailProc) {
		t.Helper()
		r := NewRunner(Options{
			Dir: dir, Backends: map[string]BackendRegistration{BackendCodex: {ProcessKind: ProcessExternal}},
		})
		t.Cleanup(r.Close)
		// Do not Start a competing loop or rewrite a supplied snapshot.
		// Read the real persisted record through a fresh runner instead.
		rec, ok := r.readAgentRecordFromStore(id, BackendCodex)
		if !ok {
			t.Fatal("missing persisted worker after crash")
		}
		p := &queuedMailProc{quotaProc: newQuotaProc()}
		t.Cleanup(func() { _ = p.Close() })
		sessionDir := wsdashboard.SessionDir(dir, id)
		return &conv{
			r: r, rec: rec, id: id, dir: sessionDir, inbox: inbox, proc: p,
			sends: rec.Sends, drained: rec.Drained, voided: rec.Voided, turnMark: rec.TurnMark,
			inboxC: make(chan struct{}, 1), settleC: make(chan struct{}),
			steered: slices.Clone(rec.Steered), steerSeq: rec.SteerSeq,
			live: newLiveWriter(sessionDir, rec.WSKey, rec.Backend, r.opts.Now, r.opts.Log),
		}, p
	}
	c, p = reopen()
	if len(c.pendingSteerClaims) != 0 {
		t.Fatal("reopen retained the daemon's retry state")
	}
	if pending, err := wsinbox.PendingClaims(c.inbox, c.committedClaims()); err != nil || len(pending) != 1 || pending[0].Name != names[0] || !strings.Contains(pending[0].Entry.Text(), text) {
		t.Fatalf("surviving claim unavailable for redelivery: pending=%+v err=%v", pending, err)
	}
	c.kickInput()
	if strings.Count(p.prompt, text) != 1 || len(p.attempts) != 0 {
		t.Fatalf("want exactly one redelivery: prompt=%q steers=%+v", p.prompt, p.attempts)
	}
	if left, err := wsinbox.ClaimNames(c.inbox); err != nil || len(left) != 0 || len(c.pendingSteerClaims) != 0 {
		t.Fatalf("claim stuck after redelivery: files=%v pending=%v err=%v", left, c.pendingSteerClaims, err)
	}
	if moved, err := os.ReadFile(filepath.Join(drained, names[0])); err != nil || string(moved) != string(body) {
		t.Fatalf("drained input changed or disappeared: err=%v", err)
	}
	stored = queuedMailSnapshot(t, c)
	if !stored.TurnOpen || len(stored.Steered)+len(stored.Queued)+len(stored.Reports)+len(stored.Mail) != 0 {
		t.Fatalf("redelivery not checkpointed: %+v", stored)
	}
	c.r.Close()
	c, p = nil, nil
	c, p = reopen()
	c.kickInput()
	if p.prompt != "" || len(p.attempts) != 0 {
		t.Fatalf("input repeated after another restart: prompt=%q steers=%+v", p.prompt, p.attempts)
	}
	if pending, err := wsinbox.PendingClaims(c.inbox, c.committedClaims()); err != nil || len(pending) != 0 {
		t.Fatalf("orphan input after another restart: pending=%+v err=%v", pending, err)
	}
}

// Attribution comes from the delivery alone, follows each entry, and leaves
// with a steer the transport refused.
func TestCodexWorkerUnconfirmedSenderCapture(t *testing.T) {
	c, p, mail, _ := newUnconfirmedWorker(t)
	c.rec.Mail = []string{"mail from id:mallory (now):\none", "two", "three"}
	for _, sender := range []string{"id:alice", "peer@repo", "bob"} {
		c.holdSender(sender)
	}
	if err := c.update(func(*Record) {}); err != nil {
		t.Fatal(err)
	}
	p.onSteer = func(n int) error {
		if n == 3 {
			return errors.New("refused")
		}
		return nil
	}
	c.steerQueuedMail()
	rec := queuedMailSnapshot(t, c)
	if len(rec.Steered) != 2 || !slices.Equal(rec.Steered[0].Senders, []string{"alice"}) || rec.Steered[1].Senders != nil ||
		!slices.Equal(rec.Mail, []string{"three"}) {
		t.Fatalf("steered=%+v mail=%q", rec.Steered, rec.Mail)
	}

	c.mu.Lock()
	c.deliverySenders = map[uint64]pendingDelivery{1: {"n1", "id:alice"}, 2: {"n2", "bob"}, 3: {"n3", "carol"}, 4: {"n4", "alice"}}
	c.mu.Unlock()
	if got := c.claimSenders([]string{"n2", "n1", "missing", "n4"}); !slices.Equal(got, []string{"bob", "alice"}) {
		t.Fatalf("claim senders = %v", got)
	}
	if got := len(mail.list()); got != 0 {
		t.Fatalf("a refused write posted %d messages", got)
	}
}

// An immediate write failure proves the message was not taken: it is queued
// once, and nobody is told that its delivery is unconfirmed.
func TestCodexWorkerUnconfirmedImmediateRefusal(t *testing.T) {
	c, p, mail, _ := newUnconfirmedWorker(t)
	p.onSteer = func(int) error { return errors.New("write refused") }
	sendSteerEntry(t, c.r.opts.Dir, c.id, wsinbox.Entry{Parts: []string{"inbox text"}}, c.r.opts.Now())
	c.refreshHeld()
	c.steerWorker()
	queued := slices.Clone(c.rec.Reports)
	if len(p.attempts) != 1 || len(c.steered) != 0 || len(queued) != 1 || !strings.Contains(queued[0], "inbox text") {
		t.Fatalf("attempts=%d steered=%+v reports=%q", len(p.attempts), c.steered, c.rec.Reports)
	}
	c.failCodexWorkerRecovery(unconfirmedReason)
	if notices, reports := unconfirmedMail(t, mail); len(notices) != 0 || len(reports) != 1 || strings.Contains(reports[0], "unconfirmed") {
		t.Fatalf("notices=%q reports=%q", notices, reports)
	}
	if !slices.Equal(c.rec.Reports, queued) {
		t.Fatalf("requeued input = %q, want it once", c.rec.Reports)
	}
}

// olderSteeredReport is a steer entry as writers before the senders field
// declared it. They keep no unknown member of a nested entry.
type olderSteeredReport struct {
	Text        string        `json:"text"`
	Seq         int           `json:"seq"`
	Mail        string        `json:"mail,omitempty"`
	Clean       string        `json:"clean,omitempty"`
	InboxClaims []string      `json:"inbox_claims,omitempty"`
	Queued      []QueuedInput `json:"queued,omitempty"`
}

func TestCodexWorkerUnconfirmedMixedVersions(t *testing.T) {
	entries := []steeredReport{
		{Seq: 1, Text: "one", InboxClaims: []string{"claim"}, Senders: []string{"alice"}},
		{Seq: 2, Text: "two", Mail: "two"},
	}
	if raw := string(mustJSON(t, entries[1])); strings.Contains(raw, "senders") {
		t.Fatalf("empty member was written: %s", raw)
	}
	var old []olderSteeredReport
	if err := json.Unmarshal(mustJSON(t, entries), &old); err != nil {
		t.Fatalf("older reader refused the new member: %v", err)
	}
	if len(old) != 2 || old[0].Text != "one" || !slices.Equal(old[0].InboxClaims, []string{"claim"}) || old[1].Mail != "two" {
		t.Fatalf("older reader changed the entries: %+v", old)
	}

	// The older rewrite drops the member. That steer then relies on the parent's
	// failure, while one this version adds still reaches its own sender.
	var restored []steeredReport
	if err := json.Unmarshal(mustJSON(t, old), &restored); err != nil {
		t.Fatal(err)
	}
	if restored[0].Senders != nil {
		t.Fatalf("senders survived an older rewrite: %+v", restored)
	}
	restored = append(restored, steeredReport{Seq: 3, Text: "three", Senders: []string{"bob"}})
	c, _, mail, _ := newUnconfirmedWorker(t, restored...)
	addTestPeer(t, c.r, "alice", false)
	addTestPeer(t, c.r, "bob", false)
	c.failCodexWorkerRecovery(unconfirmedReason)
	notices, reports := unconfirmedMail(t, mail)
	if len(notices) != 1 || len(notices["bob"]) != 1 || len(reports) != 1 || !strings.Contains(reports[0], "1, 2, 3") {
		t.Fatalf("notices=%q reports=%q", notices, reports)
	}
}

func TestCodexWorkerUnconfirmedMigrationClone(t *testing.T) {
	in := []steeredReport{{Seq: 1, Senders: []string{"alice"}}}
	out := cloneMigrationSteered(in)
	in[0].Senders[0] = "bob"
	if !slices.Equal(out[0].Senders, []string{"alice"}) {
		t.Fatalf("clone shares its senders: %v", out[0].Senders)
	}
}

// Through a real reload: the restored steer fails with its turn, its Wait ends,
// its sender is told, and neither the live process nor a later daemon sends it.
func TestCodexWorkerUnconfirmedAcrossReload(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendCodex, true)
	peer, _ := spawnHeldRecoveryWorker(t, h, BackendCodex, "read-only")
	id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
	assertStoredCodexTurn(t, h, id, holder, "t2")
	// Of the direct deliveries, only a system notice steers a running turn.
	if _, err := h.runner.Deliver(id, Delivery{Text: unconfirmedSecret, From: AgentAddress(peer), SystemNotice: true}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "the stored steer", func() (bool, string) {
		steered := h.record(id).Steered
		return len(steered) == 1 && len(h.holders.acpInputs(holder, "turn/steer")) == 1, fmt.Sprintf("steered=%+v", steered)
	})
	if s := h.record(id).Steered[0]; !slices.Equal(s.Senders, []string{peer}) || len(s.InboxClaims) != 1 {
		t.Fatalf("stored steer = %+v, want its claim and sender %s", s, peer)
	}
	h.quiesce(id)
	stopReplayDaemon(h)
	rejoinReplayDaemon(t, h)
	waitRejoinedReplayFinished(t, h, id, "open turn replay finished")

	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		if len(c.steered) != 1 || !c.rec.TurnOpen {
			failf("before failure: steered=%+v open=%v", c.steered, c.rec.TurnOpen)
			return
		}
		c.failCodexWorkerRecovery(unconfirmedReason)
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t)))
	if err != nil || res.Status != TurnFailed {
		t.Fatalf("Wait = %+v, %v, want the failed turn", res, err)
	}
	check := func(when string) {
		t.Helper()
		h.quiesce(id)
		notices, reports := unconfirmedMail(t, &got.childMailRecorder)
		if len(notices) != 1 || len(notices[peer]) != 1 || len(reports) != 1 {
			t.Fatalf("%s: notices=%q reports=%q", when, notices, reports)
		}
		rec := h.record(id)
		if rec.TurnOpen || len(rec.Steered)+len(rec.Reports)+len(rec.Queued) != 0 {
			t.Fatalf("%s: record still holds input: %+v", when, rec)
		}
		if left, err := wsinbox.ClaimNames(wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))); err != nil || len(left) != 0 {
			t.Fatalf("%s: claims=%v err=%v", when, left, err)
		}
		if rec.HolderID != "" {
			t.Fatalf("%s: a process started or stayed: %s", when, rec.HolderID)
		}
		// The original holder is gone with its inputs, so any copy is a resend.
		h.holders.mu.Lock()
		for name, held := range h.holders.holders {
			if strings.Contains(strings.Join(held.inputs, "\n"), unconfirmedSecret) {
				t.Errorf("%s: holder %s was sent the steer again", when, name)
			}
		}
		h.holders.mu.Unlock()
		if strings.Contains(h.log.String(), unconfirmedSecret) {
			t.Fatalf("%s: log holds message text", when)
		}
	}
	check("after failure")
	stopReplayDaemon(h)
	rejoinReplayDaemon(t, h)
	check("after another reload")
}
