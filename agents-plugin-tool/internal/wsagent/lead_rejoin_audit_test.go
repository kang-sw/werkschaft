package wsagent

import (
	"context"
	"io"
	"os/exec"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type leadRejoinAuditSink struct {
	*boundarySink
	pins       atomic.Int32
	recoveries atomic.Int32
	baselines  atomic.Int32
}

func (s *leadRejoinAuditSink) PinCapture(string)   { s.pins.Add(1) }
func (s *leadRejoinAuditSink) UnpinCapture(string) { s.pins.Add(-1) }
func (s *leadRejoinAuditSink) Recover(session, source string) wsaudit.Recovery {
	s.recoveries.Add(1)
	return s.boundarySink.Recover(session, source)
}
func (s *leadRejoinAuditSink) RecoverCompactionBaseline(context.Context, string, string) (uint64, uint64, error) {
	s.baselines.Add(1)
	return 0, 0, nil
}

// Exercise the optional recovery interface even though this adapter's recorded
// system lines need no compaction counter.
type leadRejoinAuditAdapter struct{ auditAdapter }

func (leadRejoinAuditAdapter) resetCompactionBaseline() {}

type leadRejoinAuditHost struct{ auditNopHost }

func (leadRejoinAuditHost) AuditAttach(string) (wsholder.Event, bool) {
	return wsholder.Event{Event: wsholder.EventAuditAttached, Conn: 7, Next: 1}, true
}

func leadRejoinAuditProcess(t *testing.T, sink wsaudit.Sink) *streamProcess {
	t.Helper()
	m := newClaudeMapper(leadSpec())
	p := newStreamProcess(m, claudeProtocol{})
	h := &holderChild{
		id: "held-lead", session: holderSession{Kind: holderKindLead},
		host: leadRejoinAuditHost{}, table: &holderTable{}, attachReady: make(chan struct{}),
	}
	if sink != nil {
		p.prepareAudit(StartSpec{audit: &auditTap{
			Session: wsaudit.Session{ID: "s1", Class: wsaudit.SessionHostedLead}, Sink: sink,
		}}, m)
		p.auditAdapter = leadRejoinAuditAdapter{p.auditAdapter}
	}
	if err := h.start(p, exec.Command("fixture-held-lead")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p.Detach()
		if p.audit != nil {
			wstestutil.WaitSignal(t, "held lead capture stopped", p.audit.done)
		}
	})
	return p
}

// This is the legacy Client.read ordering: its synchronous attach callback,
// tee/fence and control callbacks all return before that same reader can consume
// the Replay reply. Neither classification nor ring delivery has happened yet.
func leadRejoinPreReplyAudit(t *testing.T, p *streamProcess) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, ev := range []wsholder.Event{
			{Event: wsholder.EventAuditAttached, Conn: 7, Next: 1},
			{Event: wsholder.EventAudit, Conn: 7, Index: 1, Data: []byte(`{"type":"system","subtype":"status","status":"pre-reply"}`)},
			{Event: wsholder.EventAuditFence, Conn: 7, Next: 1, Through: 1, Sent: 1},
			{Event: wsholder.EventAuditAttached, Conn: 7, Next: 1},
			{Event: "detached", Seq: 99, Reason: "replaced"},
			{Event: "unknown-control", Seq: 99},
			{Event: wsholder.EventAuditDetached, Conn: 7},
		} {
			p.holder.table.HolderEvent(p.holder.id, ev)
		}
	}()
	wstestutil.WaitSignal(t, "legacy reader reached Replay reply before classification", done)
	if !p.holder.attachPending() {
		t.Fatal("pre-reply callbacks cleared ownership admission")
	}
	p.holder.mu.Lock()
	last, replaying := p.holder.last, p.holder.replaying
	p.holder.mu.Unlock()
	if last != 0 || !replaying || len(p.events) != 0 {
		t.Fatalf("non-ring callbacks advanced replay: last=%d replaying=%v events=%d", last, replaying, len(p.events))
	}
}

func TestLeadRejoinLegacyAuditBeforeReplayReply(t *testing.T) {
	t.Run("admitted", func(t *testing.T) {
		sink := &leadRejoinAuditSink{boundarySink: newBoundarySink()}
		p := leadRejoinAuditProcess(t, sink)
		leadRejoinPreReplyAudit(t, p)
		// Startup queued the manager's attach snapshot around table installation;
		// the completed reader then handed off all five audit items. Admission
		// keeps all seven queued, including the duplicate attach markers.
		if len(p.audit.in) != 7 || sink.recoveries.Load() != 0 || sink.baselines.Load() != 0 || len(sink.events()) != 0 {
			t.Fatal("audit consumed or recovered before ownership classification")
		}
		p.allowHolderReplay()
		p.allowHolderReplay() // classification release and AuditAttach are idempotent
		p.holder.replayUntil(1, 1)
		p.holder.event(wsholder.Event{Event: "output", Stream: "stdout", Seq: 1,
			Data: []byte(`{"type":"system","subtype":"status","status":"replayed"}`)})
		p.closeAudit()
		wstestutil.WaitSignal(t, "admitted replay audit drained on immediate close", p.audit.done)
		evs := sink.events()
		if len(evs) != 2 {
			t.Fatalf("audit events = %+v, want the tee then the kept replay line without duplicate-attach loss", evs)
		}
		for i, ev := range evs {
			if ev.Kind != wsaudit.KindSystem || ev.Subkind != "status" || ev.Seq != uint64(i+1) {
				t.Errorf("audit event %d = %+v", i, ev)
			}
		}
		if sink.baselines.Load() != 1 || sink.recoveries.Load() == 0 || sink.pins.Load() != 0 {
			t.Fatalf("admitted recovery/pin lifecycle: baseline=%d recover=%d pins=%d", sink.baselines.Load(), sink.recoveries.Load(), sink.pins.Load())
		}
	})
	t.Run("manager-snapshot-before-tee", func(t *testing.T) {
		sink := &leadRejoinAuditSink{boundarySink: newBoundarySink()}
		p := leadRejoinAuditProcess(t, sink)
		// Client.read emitted attach before table registration. Only the
		// manager's startup snapshots can establish the tee's connection.
		done := make(chan struct{})
		go func() {
			defer close(done)
			p.holder.event(wsholder.Event{Event: wsholder.EventAudit, Conn: 7, Index: 1,
				Data: []byte(`{"type":"system","subtype":"status","status":"early-tee"}`)})
			p.holder.event(wsholder.Event{Event: wsholder.EventAuditFence, Conn: 7, Sent: 1, Final: true})
		}()
		wstestutil.WaitSignal(t, "pre-reply tee completed without another attach callback", done)
		p.allowHolderReplay()
		p.closeAudit()
		wstestutil.WaitSignal(t, "manager snapshot and early tee drained", p.audit.done)
		if evs := sink.events(); len(evs) != 1 || evs[0].Subkind != "status" {
			t.Fatalf("startup snapshot did not preserve early tee: %+v", evs)
		}
	})
	t.Run("foreign-detach", func(t *testing.T) {
		sink := &leadRejoinAuditSink{boundarySink: newBoundarySink()}
		p := leadRejoinAuditProcess(t, sink)
		leadRejoinPreReplyAudit(t, p)
		// Exhaust both ordinary and reserved room to cover coalesced control
		// and refused-line accounting on the untrusted discard path too.
		for i := 0; i < auditQueueItems+auditControlItems; i++ {
			p.holder.event(wsholder.Event{Event: wsholder.EventAuditAttached, Conn: uint64(i + 8)})
		}
		p.holder.event(wsholder.Event{Event: wsholder.EventAudit, Conn: 7, Data: []byte("untrusted")})
		p.audit.overMu.Lock()
		overflowed := !p.audit.over.empty()
		p.audit.overMu.Unlock()
		if !overflowed || p.audit.refused.Load() == 0 {
			t.Fatal("fixture did not exercise overflow and refused accounting")
		}
		p.holder.table.rejectLead(p.holder.id)
		p.Detach()
		wstestutil.WaitSignal(t, "foreign capture discarded and unpinned", p.audit.done)
		if len(sink.events()) != 0 || sink.recoveries.Load() != 0 || sink.baselines.Load() != 0 || sink.pins.Load() != 0 {
			t.Fatal("foreign audit touched sink or retained its capture pin")
		}
		if len(p.audit.in) != 0 || !p.audit.over.empty() || !p.holder.attachPending() || p.HolderKilled() {
			t.Fatal("foreign detach retained untrusted items, admitted replay, or killed the holder")
		}
	})
	t.Run("capture-disabled", func(t *testing.T) {
		leadRejoinPreReplyAudit(t, leadRejoinAuditProcess(t, nil))
	})
}

func TestLeadRejoinAuditReadyAndStopClosedDrain(t *testing.T) {
	// Start the consumer only after both signals close, so select fairness cannot
	// hide a stop branch that incorrectly discards already admitted audit work.
	sink := &memSink{}
	ready := make(chan struct{})
	c := &auditCapture{
		session: wsaudit.Session{ID: "s1", Class: wsaudit.SessionHostedLead},
		harness: "claude", source: "held-lead", sink: sink, adapter: newClaudeAudit("s1"), log: io.Discard,
		in: make(chan *auditItem, 1), overWake: make(chan struct{}, 1),
		stop: make(chan struct{}), done: make(chan struct{}),
		pending: map[uint64][]wsholder.Event{}, nextSeq: 1,
	}
	c.line([]byte(`{"type":"system","subtype":"status","status":"accepted"}`), 1, true)
	close(ready)
	c.close()
	go c.run(true, ready)
	wstestutil.WaitSignal(t, "already admitted audit drained despite stop", c.done)
	if evs := sink.events(); len(evs) != 1 || evs[0].Subkind != "status" {
		t.Fatalf("admitted audit discarded: %+v", evs)
	}
}
