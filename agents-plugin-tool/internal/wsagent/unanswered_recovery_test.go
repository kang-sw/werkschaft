package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// The queue lives in the holder. Detaching drops the transport but leaves
// the queue and the history of clear attempts available to the next attach.
type unansweredHolder struct {
	queue            []string
	clears, commands int
	failClear        bool
}

type unansweredTransport struct {
	*queuedMailProc
	holder   *unansweredHolder
	detached bool
}

func (*unansweredTransport) HolderInfo() (string, int, bool) { return "holder", 1, true }
func (*unansweredTransport) HolderKilled() bool              { return false }
func (*unansweredTransport) StopError() error                { return nil }
func (*unansweredTransport) ReplayUntil(uint64, uint64)      {}
func (p *unansweredTransport) Detach() bool                  { p.detached = true; return true }
func (p *unansweredTransport) Steer(text string) error {
	p.holder.queue = append(p.holder.queue, text)
	return p.queuedMailProc.Steer(text)
}
func (p *unansweredTransport) ClearSteered() error {
	p.holder.clears++
	if p.holder.failClear {
		return errors.New("clear rejected")
	}
	p.holder.queue = nil
	return nil
}
func (p *unansweredTransport) RunCommand(cmd wsinbox.Command) error {
	if cmd.Name != "compact" {
		return fmt.Errorf("unexpected command %s", cmd.Name)
	}
	p.holder.commands++
	return nil
}

// Keep the fake on the command path even for registrations defaulting to
// rotation. The pooled rotation test below exercises the other path.
func (*unansweredTransport) compactWithSummary(*wscompact.LeadDraft) error {
	return errors.New("unexpected explicit summary")
}

func unansweredNative(t *testing.T, role string) (*conv, *unansweredTransport) {
	t.Helper()
	c, base := unansweredConv(t, role, BackendPiRPC)
	// Native leads have no parent settlement boundary (beginTurn).
	if c.rec.Lead {
		c.rec.TurnOpen = false
		c.rec.TurnStartedAt, c.rec.TurnStartSeq = 0, 0
	}
	p := &unansweredTransport{queuedMailProc: base, holder: &unansweredHolder{}}
	c.proc = p
	if c.rec.Lead {
		if err := c.update(func(rec *Record) { rec.HostPID = 1 }); err != nil {
			t.Fatal(err)
		}
	}
	c.r.opts.Config = wsconfig.Options{RepoRoot: c.rec.Root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	c.r.opts.LeadKeys = &fakeLeadKeys{}
	c.r.opts.Keys = &fakeKeys{}
	c.r.opts.Holders = newFakeHolders(t)
	return c, p
}

// Like restoreQueuedMailWorker the test owns the loop, including the
// replay boundary. Read the original store and inbox again, never the
// previous actor's record (which can have a dirty receipt after a crash).
func unansweredReopen(t *testing.T, prev *conv, stage string) (*conv, *queuedMailProc) {
	t.Helper()
	prev.stopIdle()
	prev.stopCompactWatchdog()
	prev.disarmModelWait()
	rec := queuedMailSnapshot(t, prev)
	r := prev.r
	c := &conv{r: r, rec: rec, id: rec.ReplyID, dir: prev.dir, inbox: prev.inbox,
		inboxC: make(chan struct{}, 1), settleC: make(chan struct{}),
		live: newLiveWriter(prev.dir, rec.WSKey, rec.Backend, r.opts.Now, r.opts.Log)}
	c.migrationHold.Store(true)
	t.Cleanup(c.stopIdle)
	t.Cleanup(c.stopCompactWatchdog)
	t.Cleanup(c.disarmModelWait)
	p := &queuedMailProc{quotaProc: newQuotaProc()}
	t.Cleanup(func() { _ = p.Close() })
	wake := &inboxWakeProbe{}
	c.live.setSlot(wake)
	if c.recoverUnanswered() {
		t.Fatalf("unexpected reconciliation at %s: %+v", stage, c.rec.UnansweredInputs)
	}
	if stage != "" {
		if !c.rec.matchesUnanswered() || rec.PendingCompaction.Stage != stage {
			t.Fatalf("expected %s, got %+v / %+v", stage, rec.PendingCompaction, rec.UnansweredInputs)
		}
		c.compactCutResume = true
		c.restorePendingCompaction(rec.PendingCompaction)
	}
	c.refreshHeld()
	c.restoreSendCoverage()
	c.reserveUnansweredClaims(rec.UnansweredInputs)
	c.retrySteerClaims()
	if r.durableProcess(rec.Backend) {
		c.proc = p
	} else {
		old := prev.proc.(*unansweredTransport)
		if !old.detached {
			old.Detach()
		}
		reg := BackendRegistration{ProcessKind: ProcessExternal, NativeCompaction: fixtureCompaction()}
		reg.Backend = acpTestBackend(func(_ context.Context, s StartSpec) (Process, error) {
			if s.Holder == nil || s.Holder.id != "holder" {
				return nil, errors.New("not a holder reattachment")
			}
			return &unansweredTransport{queuedMailProc: p, holder: old.holder}, nil
		})
		r.opts.Backends[rec.Backend] = reg
		c.reattach()
		if c.proc == nil || !c.replaying {
			t.Fatalf("no reattach at %s: %s / %s", stage, c.lastError(), c.rejoinErr)
		}
		if rec.Lead {
			meta, err := json.Marshal(holderSession{Kind: holderKindLead, Backend: rec.Backend, ReplyID: rec.ReplyID, Cwd: rec.workDir()})
			if err != nil {
				t.Fatal(err)
			}
			if !c.classifyLeadRejoin(rec.HolderID, wsholder.Info{ID: rec.HolderID, Session: meta, Child: &wsholder.ChildStatus{PID: rec.HostPID}}) || c.leadRejoin.ownership != leadHolderMatched {
				t.Fatal("fixture lead holder did not pass ownership classification")
			}
		}
		if stage == compactStageRunning {
			c.replayCompactionSeq(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}, rec.PendingCompaction.AfterSeq+1)
		}
		c.replayDone(false)
	}
	if wake.wakes != 0 || len(c.pendingSteerClaims) != 0 || len(c.rec.DurableInboxClaims) != 0 {
		t.Fatalf("re-acknowledged claims: wakes=%d native=%q durable=%q", wake.wakes, c.pendingSteerClaims, c.rec.DurableInboxClaims)
	}
	t.Cleanup(c.live.closeSlot)
	return c, p
}

func TestUnansweredQueueRetirement(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		role := "lead"
		if mixed {
			role = "worker"
		}
		t.Run(role, func(t *testing.T) {
			c, p := unansweredNative(t, role)
			h := p.holder
			if !c.steerMail(ClaimedMail{Text: "captured"}) {
				t.Fatal("mail not steered")
			}
			if mixed {
				c.handle(Event{SteerAnswer: &SteerAnswer{}})
				if !c.steerMail(ClaimedMail{Text: "unconfirmed"}) {
					t.Fatal("suffix not steered")
				}
			}
			accepted := unansweredEntries(t, queuedMailSnapshot(t, c), 1, len(h.queue)-1)[0]
			unansweredInterrupt(t, c)
			c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
			frozen := unansweredFrozen(t, c, []unansweredInput{accepted})
			if mixed && len(frozen.Steered) != 1 {
				t.Fatalf("lost unconfirmed suffix: %+v", frozen.Steered)
			}
			late := unansweredSend(t, c, "later user")
			if err := c.update(func(rec *Record) {
				rec.Queued = []QueuedInput{{Text: "later queued", User: true}}
				rec.Mail = []string{"later mail"}
			}); err != nil {
				t.Fatal(err)
			}
			c.letGo()
			if !p.detached || h.clears != 0 {
				t.Fatalf("detach=%v clears=%d", p.detached, h.clears)
			}
			c, _ = unansweredReopen(t, c, compactStageQueued)
			var reports []string
			if mixed {
				reports = []string{"unconfirmed"}
			}
			check := func(c *conv, retired bool) {
				t.Helper()
				rec := queuedMailSnapshot(t, c)
				if !rec.matchesUnanswered() || rec.UnansweredInputs.RequestID != frozen.UnansweredInputs.RequestID || rec.UnansweredInputs.QueueRetired != retired ||
					!reflect.DeepEqual(rec.UnansweredInputs.Entries, frozen.UnansweredInputs.Entries) || len(rec.Steered) != 0 || !slices.Equal(rec.Reports, reports) ||
					!slices.Equal(rec.Mail, []string{"later mail"}) || len(rec.Queued) != 1 || rec.Queued[0].Text != "later queued" {
					t.Fatalf("retired=%v journal=%+v pending=%+v steered=%+v reports=%q mail=%q queue=%+v", retired, rec.UnansweredInputs, rec.PendingCompaction, rec.Steered, rec.Reports, rec.Mail, rec.Queued)
				}
				if held, err := wsinbox.Held(c.inbox); err != nil || len(held) != 1 || held[0].Name != late.Name {
					t.Fatalf("later inbox=%+v, %v", held, err)
				}
			}
			h.failClear = true
			if !c.compactIdle() || h.clears != 1 || len(h.queue) != 1+len(reports) || h.commands != 0 || !strings.Contains(c.lastError(), "clear rejected") {
				t.Fatalf("failed clear: %+v, %q", h, c.lastError())
			}
			check(c, false)
			c.letGo()
			c, _ = unansweredReopen(t, c, compactStageQueued)
			h.failClear = false
			if !c.retireCutQueue() || h.clears != 2 || len(h.queue) != 0 {
				t.Fatalf("reattach clear: %+v", h)
			}
			check(c, true)
			// Crash after persisting the retirement receipt, before dispatch.
			h.queue = []string{"independent backend input"}
			c.letGo()
			c, prompt := unansweredReopen(t, c, compactStageQueued)
			if !c.compactIdle() || h.commands != 1 || h.clears != 2 || prompt.prompt != "" {
				t.Fatalf("dispatch after retirement: %+v prompt=%q err=%q", h, prompt.prompt, c.lastError())
			}
			check(c, true)
			c, _ = unansweredReopen(t, c, compactStageRunning)
			check(c, true)
			c, prompt = unansweredReopen(t, c, compactStageCompleted)
			check(c, true)
			if !c.compactIdle() || !c.turn || strings.Count(prompt.prompt, "captured") != 1 || strings.Contains(prompt.prompt, "unconfirmed") || strings.Contains(prompt.prompt, "later user") ||
				h.clears != 2 || h.commands != 1 || !slices.Equal(h.queue, []string{"independent backend input"}) {
				t.Fatalf("holder=%+v prompt=%q", h, prompt.prompt)
			}
			done := queuedMailSnapshot(t, c)
			if done.UnansweredInputs != nil || done.PendingCompaction != nil || len(done.Queued) != 1 || !slices.Equal(done.Reports, reports) {
				t.Fatalf("after admission journal=%+v pending=%+v queued=%+v reports=%q", done.UnansweredInputs, done.PendingCompaction, done.Queued, done.Reports)
			}
		})
	}
}

func TestUnansweredOldWriterProgress(t *testing.T) {
	for _, tc := range []struct {
		name    string
		advance func(*preSidecarRecord)
	}{
		{"unchanged", nil},
		{"new turn", func(o *preSidecarRecord) { o.TurnStartedAt++ }},
		{"new generation", func(o *preSidecarRecord) { o.OpenGen++ }},
		{"admitted send", func(o *preSidecarRecord) { o.TurnMark = o.Sends }},
		{"drained", func(o *preSidecarRecord) { o.Drained = o.Sends }},
		{"settled", func(o *preSidecarRecord) {
			o.LastTurn = &lastTurn{Mark: o.Sends - 1, Result: turnStatus{Status: TurnDone}}
		}},
		{"cancelled", func(o *preSidecarRecord) { o.PendingCompaction.Resume = false }},
		{"completed", func(o *preSidecarRecord) { o.PendingCompaction = nil }},
		{"superseded", func(o *preSidecarRecord) { o.PendingCompaction.Note = "replacement note" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := unansweredNative(t, "lead")
			unansweredSend(t, c, "old question")
			c.steer()
			if !c.steerMail(ClaimedMail{Text: "old mail"}) {
				t.Fatal("mail not steered")
			}
			unansweredInterrupt(t, c)
			c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
			c.compactNote = "captured note"
			c.persistWorkerPendingCompaction(compactStageCompleted, 0)
			saved := queuedMailSnapshot(t, c)
			entries := unansweredEntries(t, saved, 2, 0)
			read := func() []byte {
				t.Helper()
				raw, err := readRecordFile(c.dir)
				if err != nil {
					t.Fatal(err)
				}
				return raw
			}
			var old preSidecarRecord
			if err := json.Unmarshal(read(), &old); err != nil {
				t.Fatal(err)
			}
			// Both writers see independent arrivals and a changed holder. Only
			// actual task progress invalidates the opaque carryover.
			old.HolderID = ""
			old.Sends++
			old.Queued = []QueuedInput{{Text: "later queued", User: true, After: old.Sends}}
			old.Mail = []string{"later mail", "later mail"}
			old.unknown["future_owner"] = json.RawMessage(`{"id":9007199254740993}`)
			old.unknown[unansweredBodyPrefix+"orphan"] = json.RawMessage(`{"text":"orphan"}`)
			if tc.advance != nil {
				tc.advance(&old)
			}
			if err := writeFileAtomic(recordPath(c.dir), unansweredRecordJSON(t, old), 0600); err != nil {
				t.Fatal(err)
			}
			before := unansweredRecordMembers(t, read())
			for _, in := range entries {
				if before[unansweredBodyPrefix+in.ID] == nil {
					t.Fatalf("old writer lost body %s", in.ID)
				}
			}
			loaded := queuedMailSnapshot(t, c)
			if !reflect.DeepEqual(loaded.UnansweredInputs, saved.UnansweredInputs) {
				t.Fatal("old writer modified journal")
			}
			fresh := c.r.startConvWithMigrationHold(loaded, nil, false, nil)
			after := unansweredRecordMembers(t, read())
			got := queuedMailSnapshot(t, fresh)
			if !slices.Equal(got.Mail, old.Mail) || !reflect.DeepEqual(got.Queued, old.Queued) || len(got.Reports)+len(got.Steered) != 0 {
				t.Fatalf("independent queues changed: mail=%q queued=%+v reports=%q steers=%+v", got.Mail, got.Queued, got.Reports, got.Steered)
			}
			if strings.Join(strings.Fields(string(after["future_owner"])), "") != `{"id":9007199254740993}` {
				t.Fatalf("lost unrelated field: %s", after["future_owner"])
			}
			if tc.advance == nil {
				if !got.matchesUnanswered() || got.UnansweredInputs.RequestID != saved.UnansweredInputs.RequestID || !reflect.DeepEqual(got.UnansweredInputs.Entries, entries) {
					t.Fatalf("unchanged cut lost: %+v", got.UnansweredInputs)
				}
				return
			}
			for key := range after {
				if key == "unanswered_inputs" || strings.HasPrefix(key, unansweredBodyPrefix) {
					t.Fatalf("stale %s remains on disk", key)
				}
			}
			if got.matchesUnanswered() || got.PendingCompaction != nil && got.PendingCompaction.Resume && got.PendingCompaction.Note == "captured note" {
				t.Fatalf("stale continuation: %+v", got.PendingCompaction)
			}
		})
	}
}

type unansweredPoolProc struct{ *wsCompactProc }

func (p unansweredPoolProc) Steer(text string) error { return p.Send(text) }

func TestUnansweredRetiredSummaryRestart(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunner(t, pool)
	t.Cleanup(releaseSummaryOnce(pool))
	if _, err := r.Send(id, "second task"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "active second task", func() bool { s, _ := b.latest().sent(); return len(s) == 2 })
	user := unansweredSend(t, c, "unanswered at retirement")
	var clock compactBoundaryClock
	emit := cutMappedTools(BackendClaude)
	clock.observe(emit(true, "compact"), false)
	boundary := cutMappedBoundary(t, &clock, emit(false, "compact"))
	c.doT(t, func(failf func(string, ...any)) {
		c.proc = unansweredPoolProc{b.latest()}
		c.caps = &Capabilities{Items: map[CapabilityItem]Capability{ItemInterrupt: {Grade: GradeNative}, ItemSteer: {Grade: GradeNative}}}
		c.steer()
		if !c.steerMail(ClaimedMail{Text: "mail at retirement"}) {
			failf("steer failed")
			return
		}
		c.compactPending = &compactRequest{selfQueued: true, resume: true, triggerPath: "manual"}
		c.handle(boundary)
		if c.compactCut.issued == nil {
			failf("no cut issued")
			return
		}
		c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
	})
	awaitSummaryRequest(t, pool)
	retired := queuedMailSnapshot(t, c)
	entries := unansweredEntries(t, retired, 2, 0)
	if retired.HolderID != "" || !retired.matchesUnanswered() || retired.UnansweredInputs.Stage != compactStageRetired || !retired.UnansweredInputs.QueueRetired {
		t.Fatalf("retired=%+v holder=%q", retired.UnansweredInputs, retired.HolderID)
	}
	opts := r.opts
	r.Close()
	next := NewRunner(opts)
	retry := newRestartSummaryPool()
	installPooledSummary(t, next, retry)
	release := releaseSummaryOnce(retry)
	next.Start(nil)
	t.Cleanup(next.Close)
	t.Cleanup(release)
	fresh, err := next.open(id)
	if err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "restart scan", next.scanDone)
	fresh.do(func() { fresh.kick() })
	awaitSummaryRequest(t, retry)
	if got := queuedMailSnapshot(t, fresh); !reflect.DeepEqual(got.UnansweredInputs, retired.UnansweredInputs) {
		t.Fatalf("summary retry changed ownership: %+v", got.UnansweredInputs)
	}
	release()
	waitWSCompact(t, "pooled continuation", func() bool {
		_, _, ps := b.snapshot()
		if len(ps) != 2 {
			return false
		}
		s, _ := ps[1].sent()
		return len(s) > 0
	})
	fresh.do(func() {})
	_, audits := b.latest().audits()
	sends, _ := b.latest().sent()
	if len(audits) != 1 || !strings.Contains(audits[0].Out, "pooled unique checkpoint") || strings.Contains(audits[0].Out, "unanswered at retirement") || strings.Contains(audits[0].Out, "mail at retirement") {
		t.Fatalf("expected summary without fallback dialog: %+v", audits)
	}
	want := user.Entry.Text() + "\n\n<held-mail>\nmail at retirement\n</held-mail>"
	if len(sends) != 1 || !strings.Contains(sends[0], strings.TrimSpace(audits[0].Out)) || strings.Count(sends[0], want) != 1 ||
		strings.Count(sends[0], "unanswered at retirement") != 1 || strings.Count(sends[0], "mail at retirement") != 1 ||
		!slices.Equal(entries[0].InboxIDs, []string{user.ID()}) {
		t.Fatalf("pooled delivery=%q", sends)
	}
	if done := queuedMailSnapshot(t, fresh); done.PendingCompaction != nil || done.UnansweredInputs != nil {
		t.Fatalf("continuation still pending: %+v", done.UnansweredInputs)
	}
}
