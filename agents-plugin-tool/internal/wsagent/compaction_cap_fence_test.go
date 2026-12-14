package wsagent

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fenceRemoteMail records the remote-chat settlements a fenced drop makes.
type fenceRemoteMail struct {
	mu        sync.Mutex
	submitted []string
}

func (f *fenceRemoteMail) SubmittedMail(_ string, texts []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.submitted = append(f.submitted, texts...)
	return nil
}

func (f *fenceRemoteMail) EndTurn(string) error { return nil }

func (f *fenceRemoteMail) texts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.submitted)
}

// fenceFixture is a running ws-mode worker whose runner logs to log, settles
// remote mail through remote, and reads a clock the test can step past the
// abort instant (skew), so post-abort sends are stamped after it.
type fenceFixture struct {
	r      *Runner
	b      *wsCompactBackend
	c      *conv
	log    *logBuffer
	remote *fenceRemoteMail
	skew   *atomic.Int64
	id     string
	parent string
}

func newFenceFixture(t *testing.T) *fenceFixture {
	t.Helper()
	f := &fenceFixture{log: &logBuffer{}, remote: &fenceRemoteMail{}, skew: &atomic.Int64{}}
	f.r, f.b, f.c = rotationWorkerWith(t, BackendCodex, wsconfig.CompactionModeWS, func(o *Options) {
		o.Log = f.log
		o.RemoteMail = f.remote
		o.Now = func() time.Time { return time.Now().Add(time.Duration(f.skew.Load())) }
	})
	rec := f.c.record()
	f.id, f.parent = rec.ReplyID, rec.Parent.ReplyID
	return f
}

// capAbort ends the running turn with the rotation-cap abort, as
// executeHardOverflowEscalation leaves a worker at the cap, and steps the
// clock past the abort instant. The turn end's kick runs on this call.
func (f *fenceFixture) capAbort(t *testing.T) {
	t.Helper()
	f.c.doT(t, func(failf func(string, ...any)) {
		if !f.c.turn {
			failf("no running turn to abort")
			return
		}
		f.c.compactTurnRotations = compactTurnRotationCap
		f.c.compactHardHandled, f.c.compactHardAbort = true, true
		f.c.handle(Event{TurnEnd: true})
		if f.c.compactCapAborted == nil {
			failf("cap abort recorded no fence")
		}
	})
	f.skew.Add(int64(time.Second))
}

func (f *fenceFixture) sends() []string {
	sends, _ := f.b.latest().sent()
	return sends
}

// fenceDropKinds lists the kinds of the compaction_cap_fence_dropped audit
// envelopes the worker's process recorded.
func fenceDropKinds(p *wsCompactProc) []string {
	_, events := p.audits()
	var kinds []string
	for _, ev := range events {
		if ev.Subkind == "compaction_cap_fence_dropped" {
			kinds = append(kinds, fmt.Sprint(ev.Meta["kind"]))
		}
	}
	slices.Sort(kinds)
	return kinds
}

// After a worker's cap abort, pre-abort input and system notices (a grant
// notice, an exec notice, a parent message and claimed remote mail) are
// drained and dropped without a process start or turn: the rotation budget
// stays spent, the parent is not pinned awake, the remote mail is settled,
// and each drop is logged and audited. A post-abort grant notice is a
// system notice and is dropped too.
func TestCapAbortFenceDropsStaleAndSystemInput(t *testing.T) {
	f := newFenceFixture(t)
	const remote = "(remote) pre-abort chat"
	f.r.capabilityGrantNotice(f.id, f.parent, capabilityGrant{ID: "g1"}, "added", "daemon-only")
	if _, err := f.r.AdmitCompletion(f.id, f.c.record().OpenGen, wsinbox.ExecEventPrefix+"job-1", "exec job done"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Send(f.id, "pre-abort parent text"); err != nil {
		t.Fatal(err)
	}
	f.c.doT(t, func(failf func(string, ...any)) {
		f.c.update(func(rec *Record) { rec.Mail = append(rec.Mail, remote) })
		f.c.mu.Lock()
		held := f.c.held
		f.c.mu.Unlock()
		if held != 3 || !f.c.turn {
			failf("pre-abort held=%d turn=%v, want 3 held during the turn", held, f.c.turn)
		}
	})
	f.capAbort(t)
	// A grant notice after the abort is still a system notice.
	f.r.capabilityGrantNotice(f.id, f.parent, capabilityGrant{ID: "g2"}, "added", "daemon-only")
	wstestutil.Wait(t, "post-abort grant notice dropped", func() (bool, string) {
		kinds := fenceDropKinds(f.b.latest())
		return len(kinds) == 5, fmt.Sprintf("kinds=%v", kinds)
	})
	f.c.doT(t, func(failf func(string, ...any)) {
		starts, _, _ := f.b.snapshot()
		if len(starts) != 1 || len(f.sends()) != 1 || f.c.turn {
			failf("fenced input started work: starts=%d sends=%q turn=%v", len(starts), f.sends(), f.c.turn)
		}
		if f.c.compactTurnRotations != compactTurnRotationCap || f.c.compactCapAborted == nil {
			failf("rotations=%d fence=%v", f.c.compactTurnRotations, f.c.compactCapAborted != nil)
		}
		f.c.mu.Lock()
		awake, held, heldExec := f.c.keepsAwakeLocked(), f.c.held, f.c.heldExec
		f.c.mu.Unlock()
		if awake || held != 0 || heldExec != 0 || len(f.c.rec.Mail) != 0 || len(f.c.rec.Queued) != 0 {
			failf("awake=%v held=%d heldExec=%d mail=%q queued=%d", awake, held, heldExec, f.c.rec.Mail, len(f.c.rec.Queued))
		}
		if rec := f.c.record(); rec.Drained != f.c.sendCount() || len(rec.Mail) != 0 {
			failf("persisted drained=%d sends=%d mail=%q", rec.Drained, f.c.sendCount(), rec.Mail)
		}
	})
	if got, want := fenceDropKinds(f.b.latest()), []string{"exec_notice", "inbox", "mail", "system_notice", "system_notice"}; !slices.Equal(got, want) {
		t.Fatalf("audited drops = %v, want %v", got, want)
	}
	if got := f.remote.texts(); !slices.Equal(got, []string{remote}) {
		t.Fatalf("remote mail settled = %q", got)
	}
	logs := f.log.String()
	for _, want := range []string{"compaction cap fence: rotation cap reached", "compaction cap fence dropped system_notice", "from " + AgentAddress(f.parent), "compaction cap fence dropped exec_notice", "compaction cap fence dropped mail"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log lacks %q:\n%s", want, logs)
		}
	}
	if pending, err := wsinbox.Held(f.c.inbox); err != nil || len(pending) != 0 {
		t.Fatalf("inbox still holds %+v, %v", pending, err)
	}
}

// A pre-abort child report is a deliverable: the fence neither drops it nor
// starts a turn for it, and it rides the next genuine recovery turn, which
// lifts the fence.
func TestCapAbortFenceRetainsChildReportForRecovery(t *testing.T) {
	f := newFenceFixture(t)
	const report = "child report: retained findings"
	f.c.do(func() { f.c.update(func(rec *Record) { rec.Reports = append(rec.Reports, report) }) })
	f.capAbort(t)
	f.c.doT(t, func(failf func(string, ...any)) {
		if f.c.turn || len(f.sends()) != 1 || !slices.Equal(f.c.rec.Reports, []string{report}) {
			failf("turn=%v sends=%q reports=%q", f.c.turn, f.sends(), f.c.rec.Reports)
		}
		f.c.mu.Lock()
		awake := f.c.keepsAwakeLocked()
		f.c.mu.Unlock()
		if awake {
			failf("a retained report pinned the parent awake")
		}
	})
	if kinds := fenceDropKinds(f.b.latest()); len(kinds) != 0 {
		t.Fatalf("report dropped: %v", kinds)
	}
	const recovery = "parent recovery: report what you have"
	if _, err := f.r.Send(f.id, recovery); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "recovery turn carries the report", func() (bool, string) {
		sends := f.sends()
		return countContaining(sends, recovery) == 1 && countContaining(sends, report) == 1, fmt.Sprintf("sends=%q", sends)
	})
	f.c.doT(t, func(failf func(string, ...any)) {
		if !f.c.turn || f.c.compactCapAborted != nil || len(f.c.rec.Reports) != 0 {
			failf("turn=%v fence=%v reports=%q", f.c.turn, f.c.compactCapAborted != nil, f.c.rec.Reports)
		}
	})
	if !strings.Contains(f.log.String(), "compaction cap fence lifted by genuine inbox") {
		t.Fatalf("log lacks the lift:\n%s", f.log.String())
	}
}

// A genuine post-abort parent message lifts the fence. The grant notice
// held through the aborted turn was already dropped at the abort; the
// recovery drops nothing more, and since the session is above hard the
// recovery input lands on a freshly compacted session (preTurnHardCompaction).
func TestCapAbortFenceGenuineParentInputRecoversWithCompaction(t *testing.T) {
	f := newFenceFixture(t)
	old := f.b.latest()
	f.r.capabilityGrantNotice(f.id, f.parent, capabilityGrant{ID: "g1"}, "added", "daemon-only")
	f.c.do(func() { latchAboveHard(f.c) })
	f.capAbort(t)
	f.c.doT(t, func(failf func(string, ...any)) {
		if starts, _, _ := f.b.snapshot(); len(starts) != 1 || f.c.turn {
			failf("stale notice started work: starts=%d turn=%v", len(starts), f.c.turn)
		}
	})
	if kinds := fenceDropKinds(old); !slices.Equal(kinds, []string{"system_notice"}) {
		t.Fatalf("abort drops = %v, want the held grant notice", kinds)
	}
	const recovery = "parent recovery after the cap"
	if _, err := f.r.Deliver(f.id, Delivery{From: f.parent, Text: recovery}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "recovery delivered on the compacted session", func() (bool, string) {
		starts, _, _ := f.b.snapshot()
		sends := f.sends()
		return len(starts) == 2 && countContaining(sends, recovery) == 1, fmt.Sprintf("starts=%d sends=%q", len(starts), sends)
	})
	if sends, _ := old.sent(); countContaining(sends, recovery) != 0 {
		t.Fatalf("recovery reached the overflowed session: %q", sends)
	}
	f.c.doT(t, func(failf func(string, ...any)) {
		if f.c.compactCapAborted != nil || !f.c.turn {
			failf("fence=%v turn=%v", f.c.compactCapAborted != nil, f.c.turn)
		}
	})
	if kinds := fenceDropKinds(old); !slices.Equal(kinds, []string{"system_notice"}) {
		t.Fatalf("genuine recovery dropped input: %v", kinds)
	}
}

// An explicit parent ws/compact lifts the fence with the rotation budget.
func TestCapAbortFenceLiftedByParentCompact(t *testing.T) {
	f := newFenceFixture(t)
	f.capAbort(t)
	parent := f.r.conv(f.parent)
	if parent == nil {
		t.Fatal("no parent conversation")
	}
	res := f.r.Compact(parent.record().WSKey, AgentAddress(f.id), nil)
	f.c.doT(t, func(failf func(string, ...any)) {
		if f.c.compactCapAborted != nil {
			failf("parent ws/compact kept the fence (result %+v)", res)
		}
	})
}
