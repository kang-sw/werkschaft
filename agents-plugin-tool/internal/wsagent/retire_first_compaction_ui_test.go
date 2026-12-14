package wsagent

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// stepClock is wall time moved to a distinct millisecond on every call, so a
// second CompactStart always restarts the live compaction clock visibly.
type stepClock struct {
	mu   sync.Mutex
	last int64
}

func (s *stepClock) now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := time.Now()
	if ms := t.UnixMilli(); ms <= s.last {
		t = time.UnixMilli(s.last + 1)
	}
	s.last = t.UnixMilli()
	return t
}

// compactNotifyRecorder is a Runner notify hook recording the in-memory
// SessionMeta.Compacting each notification for one conversation carries.
type compactNotifyRecorder struct {
	mu   sync.Mutex
	r    *Runner
	id   string
	seen []bool
}

func (n *compactNotifyRecorder) notify(replyID, _ string) {
	n.mu.Lock()
	r, id := n.r, n.id
	n.mu.Unlock()
	if r == nil || replyID != id {
		return
	}
	meta, _ := r.SessionMeta(id)
	n.mu.Lock()
	n.seen = append(n.seen, meta.Compacting)
	n.mu.Unlock()
}

func (n *compactNotifyRecorder) watch(r *Runner, id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.r, n.id, n.seen = r, id, nil
}

func (n *compactNotifyRecorder) snapshot() []bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]bool(nil), n.seen...)
}

// leadLive reads the conversation's own live activity; it runs on the loop.
func leadLive(c *conv) wslive.Lead {
	return c.live.st.Snapshot(c.r.opts.Now().UnixMilli()).Lead
}

func sessionCompacting(t *testing.T, r *Runner, id string) bool {
	t.Helper()
	meta, ok := r.SessionMeta(id)
	if !ok {
		t.Fatalf("no session meta for %s", id)
	}
	return meta.Compacting
}

func awaitNotCompacting(t *testing.T, r *Runner, id string) {
	t.Helper()
	wstestutil.Wait(t, "compaction indicator cleared", func() (bool, string) {
		meta, ok := r.SessionMeta(id)
		return ok && !meta.Compacting, ""
	})
}

func assertRingCompacts(t *testing.T, c *conv, wantEnd, wantFailed int) {
	t.Helper()
	succeeded, failed := countRingCompactEntries(t, c.dir)
	if succeeded != wantEnd || failed != wantFailed {
		t.Fatalf("ring compactions: end=%d failed=%d, want end=%d failed=%d", succeeded, failed, wantEnd, wantFailed)
	}
}

// The retire-first rotation publishes CompactStart before its holder retires,
// stays compacting (live phase, State and SessionMeta) across the whole
// summarizer window with held input queued, never starts a second time, and
// ends with one CompactEnd; the runner's notify hook sees both transitions.
func TestRetireFirstCompactStartPrecedesRetirement(t *testing.T) {
	clock := &stepClock{}
	notes := &compactNotifyRecorder{}
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunnerWith(t, pool, func(o *Options) { o.Now = clock.now }, notes.notify)
	release := releaseSummaryOnce(pool)
	t.Cleanup(release)
	old := b.latest()
	if sessionCompacting(t, r, id) {
		t.Fatal("idle session reads as compacting")
	}
	var atRetire wslive.Lead
	var compactingAtRetire bool
	old.setOnClose(func() {
		// Close runs on the conversation loop inside the retirement.
		atRetire, compactingAtRetire = leadLive(c), c.compacting
	})
	notes.watch(r, id)
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatalf("%+v", res)
	}
	awaitSummaryRequest(t, pool)
	if !compactingAtRetire || atRetire.Phase != wslive.PhaseCompacting || atRetire.PhaseStartedAt == 0 {
		t.Fatalf("holder retired before CompactStart: compacting=%v live=%+v", compactingAtRetire, atRetire)
	}
	assertRetiredSummaryWindow(t, r, b, id, c, old)
	if !sessionCompacting(t, r, id) {
		t.Fatal("SessionMeta lost Compacting during the retired summary")
	}
	c.doT(t, func(failf func(string, ...any)) {
		if live := leadLive(c); live.Phase != wslive.PhaseCompacting || live.PhaseStartedAt != atRetire.PhaseStartedAt {
			failf("live compaction phase during the summary: %+v, started at retire %d", live, atRetire.PhaseStartedAt)
		}
	})
	assertRingCompacts(t, c, 0, 0)

	// The replacement launches inside finishExternalSessionRotation, after
	// its CompactStart dedup: a second start would restart the clock.
	var atReplacement wslive.Lead
	b.setOnStart(func() { atReplacement = leadLive(c) })
	release()
	wstestutil.Wait(t, "replacement after the retired summary", func() (bool, string) {
		starts, _, _ := b.snapshot()
		return len(starts) == 2, ""
	})
	b.setOnStart(nil)
	c.do(func() {})
	if atReplacement.Phase != wslive.PhaseCompacting || atReplacement.PhaseStartedAt != atRetire.PhaseStartedAt {
		t.Fatalf("rotation started twice: replacement saw %+v, early start at %d", atReplacement, atRetire.PhaseStartedAt)
	}
	assertRingCompacts(t, c, 1, 0)
	replacement := b.latest()
	wstestutil.Wait(t, "replacement continuation", func() (bool, string) { s, _ := replacement.sent(); return len(s) > 0, "" })
	replacement.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "held input delivered after rotation", func() (bool, string) {
		return strings.Contains(joinedSends(replacement), "held during summary"), joinedSends(replacement)
	})
	awaitNotCompacting(t, r, id)
	seen := notes.snapshot()
	first := -1
	for i, compacting := range seen {
		if compacting {
			first = i
			break
		}
	}
	cleared := false
	for _, compacting := range seen[first+1:] {
		cleared = cleared || !compacting
	}
	if first < 0 || !cleared {
		t.Fatalf("notify did not carry both compaction transitions: %v", seen)
	}
}

// publishCompaction wakes the runner's notify hook (dashboard SSE) exactly on
// a cmpActive flip, not on every completion report.
func TestPublishCompactionNotifiesOnFlipOnly(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	r, _, id := newWSCompactTestRunnerWith(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil, nil, func(replyID, _ string) {
		mu.Lock()
		calls[replyID]++
		mu.Unlock()
	})
	c, err := r.open(id)
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return calls[id]
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.compactCommand || c.compacting || c.compactPending != nil {
			failf("fixture is not idle")
			return
		}
		base := count()
		c.compactCommand = true
		c.publishCompaction(false)
		if got := count() - base; got != 1 {
			failf("activation notifications = %d, want 1", got)
		}
		c.publishCompaction(false)
		c.publishCompaction(true)
		if got := count() - base; got != 1 {
			failf("notifications without a flip = %d, want none", got-1)
		}
		c.compactCommand = false
		c.publishCompaction(false)
		if got := count() - base; got != 2 {
			failf("deactivation notifications = %d, want 1", got-1)
		}
	})
}

// A non-pooled rotation never had an early start: it emits its own
// CompactStart even while a native auto-compaction already runs, so the
// dedup is keyed on the rotation, not on c.compacting.
func TestRetireFirstSynchronousRotationEmitsOwnCompactStart(t *testing.T) {
	clock := &stepClock{}
	r, b, id := newWSCompactTestRunnerWith(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil, func(o *Options) { o.Now = clock.now }, nil)
	if _, err := r.Send(id, "task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "initial send", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, ""
		}
		s, _ := p.sent()
		return len(s) == 1, ""
	})
	b.latest().events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "idle", func() (bool, string) { s, e := r.Get(id); return e == nil && s.Status == StatusIdle, "" })
	c, err := r.open(id)
	if err != nil {
		t.Fatal(err)
	}
	var native, atReplacement wslive.Lead
	b.setOnStart(func() { atReplacement = leadLive(c) })
	t.Cleanup(func() { b.setOnStart(nil) })
	c.doT(t, func(failf func(string, ...any)) {
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
		c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart, Trigger: wslive.TriggerAuto})
		native = leadLive(c)
		c.compactCommand = true
		rotated, err := c.rotateExternalSession(&compactRequest{rotate: true}, wslive.TriggerManual)
		if err != nil || !rotated {
			failf("synchronous rotation: rotated=%v err=%v", rotated, err)
		}
	})
	if native.Phase != wslive.PhaseCompacting || atReplacement.Phase != wslive.PhaseCompacting || atReplacement.PhaseStartedAt <= native.PhaseStartedAt {
		t.Fatalf("synchronous rotation reused the native start: native=%+v replacement=%+v", native, atReplacement)
	}
	assertRingCompacts(t, c, 1, 0)
}

// Every way out of a retire-first summary other than completion emits one
// CompactFailed and clears the compaction indicator; an interrupt still lands
// on the deterministic fallback and completes with CompactEnd.
func TestRetireFirstEarlyStartAbortPaths(t *testing.T) {
	t.Run("retire_error", func(t *testing.T) {
		pool := newControlledSummaryPool()
		r, _, id, c := pooledTestRunner(t, pool)
		t.Cleanup(releaseSummaryOnce(pool))
		holders := r.opts.Holders.(*fakeHolders)
		hid := c.record().HolderID
		if hid == "" {
			t.Fatal("fixture has no holder")
		}
		var proc *wsCompactProc
		c.do(func() { proc, _ = c.proc.(*wsCompactProc) })
		if proc == nil {
			t.Fatal("fixture has no live process")
		}
		proc.setStopErr(errors.New("simulated holder stop failure"))
		holders.mu.Lock()
		holders.holders[hid] = &fakeHolder{id: hid, known: true}
		holders.order = append(holders.order, hid)
		holders.stopErr = errors.New("simulated holder stop failure")
		holders.mu.Unlock()
		if res := r.Compact(c.record().WSKey, "", nil); res.Status != "error" || !strings.Contains(res.Reason, "simulated holder stop failure") {
			t.Fatalf("%+v", res)
		}
		wstestutil.Wait(t, "retire failure recorded", func() (bool, string) {
			_, failed := countRingCompactEntries(t, c.dir)
			return failed > 0, fmt.Sprintf("failed=%d", failed)
		})
		c.do(func() {})
		awaitNotCompacting(t, r, id)
		assertRingCompacts(t, c, 0, 1)
		c.doT(t, func(failf func(string, ...any)) {
			if c.compacting || c.compactCommand || c.cmpActive || c.summaryPending != nil {
				failf("retire failure left compaction state: compacting=%v command=%v active=%v", c.compacting, c.compactCommand, c.cmpActive)
			}
		})
		select {
		case req := <-pool.called:
			t.Fatalf("summarizer ran after the retire failure: %+v", req.Attribution)
		default:
		}
	})

	t.Run("close", func(t *testing.T) {
		pool := newControlledSummaryPool()
		r, _, id, c := pooledTestRunner(t, pool)
		t.Cleanup(releaseSummaryOnce(pool))
		if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
			t.Fatalf("%+v", res)
		}
		awaitSummaryRequest(t, pool)
		if !sessionCompacting(t, r, id) {
			t.Fatal("not compacting during the summary")
		}
		if _, err := r.CloseConversation(id); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "summarizer canceled", pool.canceled)
		c.mu.Lock()
		active := c.cmpActive
		c.mu.Unlock()
		if active || sessionCompacting(t, r, id) {
			t.Fatal("closed session still reads as compacting")
		}
		assertRingCompacts(t, c, 0, 1)
	})

	t.Run("released_before_start", func(t *testing.T) {
		pool := newControlledSummaryPool()
		r, _, id, c := pooledTestRunner(t, pool)
		release := releaseSummaryOnce(pool)
		t.Cleanup(release)
		if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
			t.Fatalf("%+v", res)
		}
		awaitSummaryRequest(t, pool)
		var p *pendingRotation
		c.do(func() {
			p = c.summaryPending
			// The checkout's release refuses the rotation's input
			// (admitInput) before finishExternalSessionRotation starts it.
			c.mu.Lock()
			c.releasedCheckout = "released-checkout"
			c.mu.Unlock()
		})
		if p == nil {
			t.Fatal("no pending rotation")
		}
		release()
		wstestutil.WaitSignal(t, "rotation settled", p.done)
		if _, ok := releasedInput(awaitRotation(p)); !ok {
			t.Fatalf("rotation did not fail on the released input: %v", p.err)
		}
		c.do(func() {})
		awaitNotCompacting(t, r, id)
		assertRingCompacts(t, c, 0, 1)
	})

	t.Run("interrupt", func(t *testing.T) {
		pool := newControlledSummaryPool()
		r, b, id, c := pooledTestRunner(t, pool)
		t.Cleanup(releaseSummaryOnce(pool))
		if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
			t.Fatalf("%+v", res)
		}
		awaitSummaryRequest(t, pool)
		var p *pendingRotation
		c.do(func() { p = c.summaryPending })
		if _, _, err := r.Interrupt(id); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "rotation settled", p.done)
		if err := awaitRotation(p); err != nil {
			t.Fatalf("interrupt failed the rotation: %v", err)
		}
		wstestutil.Wait(t, "deterministic respawn", func() (bool, string) {
			starts, _, _ := b.snapshot()
			return len(starts) == 2, ""
		})
		c.do(func() {})
		awaitNotCompacting(t, r, id)
		assertRingCompacts(t, c, 1, 0)
	})
}

// A daemon quit mid-summary reports the compaction failed in memory but keeps
// the persisted retired handoff, for a lead and a worker alike, so the
// restarted runner still completes the rotation.
func TestRetireFirstQuitMidSummaryKeepsRetiredHandoff(t *testing.T) {
	for _, kind := range []string{"lead", "worker"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			t.Cleanup(releaseSummaryOnce(pool))
			var (
				r *Runner
				b *wsCompactBackend
				c *conv
			)
			if kind == "lead" {
				r, b, _, c = pooledTestRunner(t, pool)
				if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
					t.Fatalf("%+v", res)
				}
			} else {
				r, b, c = rotationWorker(t, BackendClaude, wsconfig.CompactionModeWS)
				installPooledSummary(t, r, pool)
				if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
					t.Fatalf("%+v", res)
				}
				b.latest().events <- Event{TurnEnd: true}
			}
			id := c.record().ReplyID
			awaitSummaryRequest(t, pool)
			if !sessionCompacting(t, r, id) {
				t.Fatal("not compacting during the summary")
			}
			opts := r.opts
			r.Close()
			c.mu.Lock()
			active := c.cmpActive
			c.mu.Unlock()
			if active {
				t.Fatal("quit left the compaction indicator active")
			}
			assertRingCompacts(t, c, 0, 1)
			rec, err := ReadRecord(opts.Dir, id)
			if err != nil {
				t.Fatal(err)
			}
			pc := rec.PendingCompaction
			if pc == nil || pc.Stage != compactStageRetired || rec.HolderID != "" {
				t.Fatalf("quit lost the retired handoff: pending=%+v holder=%q", pc, rec.HolderID)
			}
			if kind == "worker" && !pc.Resume {
				t.Fatalf("quit dropped the worker's continuation: %+v", pc)
			}
			startsBefore, _, _ := b.snapshot()

			next := NewRunner(opts)
			pool2 := newControlledSummaryPool()
			installPooledSummary(t, next, pool2)
			release2 := releaseSummaryOnce(pool2)
			t.Cleanup(release2)
			next.Start(nil)
			t.Cleanup(next.Close)
			nc, err := next.open(id)
			if err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "startup holder scan", func() (bool, string) { return next.scanDone(), "" })
			nc.do(func() { nc.kick() })
			awaitSummaryRequest(t, pool2)
			if !sessionCompacting(t, next, id) {
				t.Fatal("restarted rotation not compacting during its summary")
			}
			release2()
			wstestutil.Wait(t, "restart rotation handoff", func() (bool, string) {
				starts, _, _ := b.snapshot()
				if len(starts) != len(startsBefore)+1 {
					return false, ""
				}
				_, audits := b.latest().audits()
				return len(audits) == 1 && strings.Contains(audits[0].Out, "pooled unique checkpoint"), ""
			})
			if kind == "worker" {
				wstestutil.Wait(t, "worker continuation after restart", func() (bool, string) {
					return strings.Contains(joinedSends(b.latest()), "Continue the work that was pending."), joinedSends(b.latest())
				})
			}
			nc.doT(t, func(failf func(string, ...any)) {
				if pc := nc.rec.PendingCompaction; pc != nil && pc.Stage == compactStageRetired {
					failf("retired handoff survived the restart rotation: %+v", pc)
				}
			})
			assertRingCompacts(t, nc, 1, 1)
		})
	}
}
