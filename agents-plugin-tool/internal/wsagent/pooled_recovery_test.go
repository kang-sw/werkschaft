package wsagent

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func pooledRecoveryNative(t *testing.T, pool *controlledSummaryPool) (*Runner, *wsCompactBackend, string, *conv) {
	t.Helper()
	r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil)
	installPooledSummary(t, r, pool)
	if _, err := r.Send(id, "accepted original recovery input"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "original native prompt accepted", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no original process"
		}
		sends, _ := p.sent()
		return len(sends) == 1, fmt.Sprint(sends)
	})
	c := r.conv(id)
	c.do(func() { c.update(func(rec *Record) { rec.SessionID = "lost-native" }) })
	return r, b, id, c
}

func pooledRecoveryPending(t *testing.T, c *conv) *pendingRotation {
	t.Helper()
	var p *pendingRotation
	c.do(func() { p = c.summaryPending })
	if p == nil {
		t.Fatal("recovery did not install a pending rotation")
	}
	return p
}

func finishPooledRecovery(t *testing.T, c *conv, p *pendingRotation) {
	t.Helper()
	wstestutil.WaitSignal(t, "recovery rotation settled", p.done)
	if err := awaitRotation(p); err != nil {
		t.Fatal(err)
	}
	c.do(func() {}) // Join the completion callback and its kick before inspecting state.
}

func assertPooledRecoveryAudit(t *testing.T, p *wsCompactProc, path string, pooled bool) {
	t.Helper()
	_, events := p.audits()
	if len(events) != 1 {
		t.Fatalf("recovery cut audit events=%d: %+v", len(events), events)
	}
	ev := events[0]
	if ev.Kind != wsaudit.KindCompaction || ev.Subkind != wslive.TriggerManual || ev.Meta["mode"] != wsconfig.CompactionModeWS || ev.Meta["trigger"] != wslive.TriggerManual || ev.Meta["trigger_path"] != path {
		t.Fatalf("recovery audit metadata=%+v", ev)
	}
	if strings.Contains(ev.Out, "pooled unique checkpoint") != pooled || !strings.Contains(ev.Out, "<compaction-checkpoint") {
		t.Fatalf("unexpected checkpoint: %s", ev.Out)
	}
	t.Logf("committed recovery cut: kind=%s mode=%v trigger=%v trigger_path=%v", ev.Kind, ev.Meta["mode"], ev.Meta["trigger"], ev.Meta["trigger_path"])
}

func TestPooledRecoveryNativeActiveHoldsQueueAndBoundary(t *testing.T) {
	for _, fatal := range []bool{false, true} {
		t.Run(fmt.Sprintf("fatal=%v", fatal), func(t *testing.T) {
			pool := newHandoffSummaryPool()
			r, b, id, c := pooledRecoveryNative(t, pool)
			log := pooledSummaryLogs(t, c)
			before := c.record()
			old := b.latest()
			ev := Event{TurnEnd: true, TurnError: "No conversation found for session lost-native"}
			if fatal {
				ev = Event{Fatal: errors.New("No conversation found for session lost-native")}
			}
			old.events <- ev
			req := awaitSummaryRequest(t, pool)
			if req.Attribution.Session != id || !strings.Contains(req.Prompt, "accepted original recovery input") {
				t.Fatalf("summary lost attribution/input: %+v", req)
			}
			pending := pooledRecoveryPending(t, c)
			if _, err := r.Send(id, "separately queued inbox input"); err != nil {
				t.Fatal(err)
			}
			c.do(func() {
				c.kick()
				rec := c.record()
				if c.proc != nil || !c.turn || !c.resumeFallbackRetried || rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageRetired || sessionRecoveryOf(rec) == nil || !rec.PendingCompaction.Resume {
					t.Errorf("summary did not hold retired recovery: turn=%v proc=%v rec=%+v", c.turn, c.proc, rec)
				}
			})
			starts, _, _ := b.snapshot()
			if len(starts) != 1 {
				t.Fatal("inbox kick replaced process while summary was held")
			}
			close(pool.release)
			finishPooledRecovery(t, c, pending)
			fresh := b.latest()
			sends, _ := fresh.sent()
			if fresh == old || len(sends) != 1 || !strings.Contains(sends[0], "accepted original recovery input") || !strings.Contains(sends[0], "pooled unique checkpoint") || strings.Contains(sends[0], "separately queued inbox input") {
				t.Fatalf("recovery delivery=%q", sends)
			}
			c.do(func() {
				after := c.record()
				if after.WSKey != before.WSKey || after.ReplyID != before.ReplyID || after.TurnStartedAt != before.TurnStartedAt || after.LastTurnStartedAt != before.LastTurnStartedAt || after.ActivityStartedAt != before.ActivityStartedAt || sessionRecoveryOf(after) != nil || !c.resumeFallbackRetried {
					t.Errorf("native continuation boundary/latch: before=%+v after=%+v latch=%v", before, after, c.resumeFallbackRetried)
				}
			})
			assertPooledRecoveryAudit(t, fresh, nativeRecoveryTriggerPath, true)
			assertSummaryLog(t, log, id, "pass1", "succeeded")
			assertSummaryLog(t, log, id, "outcome", "pooled")
			t.Log(log.String())
			fresh.events <- Event{TurnEnd: true}
			wstestutil.Wait(t, "queued input after recovered turn", func() (bool, string) {
				sends, _ := fresh.sent()
				return len(sends) == 2 && strings.Contains(sends[1], "separately queued inbox input"), fmt.Sprint(sends)
			})
			c.do(func() {
				if c.resumeFallbackRetried {
					t.Error("successful turn did not reset native retry latch")
				}
			})
		})
	}
}

func TestPooledRecoveryNativeSyncOpeningDeliversOrdinaryInput(t *testing.T) {
	for _, backend := range []string{BackendCodex, BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			r, b, id := newWSCompactTestRunner(t, t.TempDir(), backend, wsconfig.CompactionModeWS, nil)
			// Pi has no built-in model tier. Supply a fixture-owned binding so
			// its summary route is available without a provider or credentials.
			if backend == BackendPiRPC {
				if _, err := wsconfig.SetGlobalAgentsTierForHarness(r.opts.Config, "medium", "", "fixture-model", backend, "medium"); err != nil {
					t.Fatal(err)
				}
			}
			pool := newHandoffSummaryPool()
			installPooledSummary(t, r, pool)
			c := r.conv(id)
			proxy := &missingResumeBackend{wsCompactBackend: b, failure: &missingNativeSessionError{cause: errors.New("native history missing")}}
			c.do(func() {
				reg := r.opts.Backends[backend]
				reg.Backend = proxy
				r.opts.Backends[backend] = reg
				c.update(func(rec *Record) { rec.SessionID = "expired-native" })
				if err := wslive.AppendRing(filepath.Join(c.dir, "ring"), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "retained prior task"}, {Kind: wslive.RingReply, Text: "retained prior result"}}); err != nil {
					t.Error(err)
				}
			})
			if _, err := r.Send(id, "ordinary held input after opening"); err != nil {
				t.Fatal(err)
			}
			awaitSummaryRequest(t, pool)
			pending := pooledRecoveryPending(t, c)
			c.do(func() {
				if pc := c.record().PendingCompaction; pc == nil || pc.Recovery == nil || pc.Resume {
					t.Errorf("sync opening invented an active continuation: %+v", pc)
				}
			})
			close(pool.release)
			finishPooledRecovery(t, c, pending)
			wstestutil.Wait(t, "ordinary held input delivered after sync recovery", func() (bool, string) {
				p := b.latest()
				if p == nil {
					return false, "no fresh process"
				}
				sends, _ := p.sent()
				return len(sends) == 1 && strings.Contains(sends[0], "ordinary held input after opening") && strings.Contains(sends[0], "pooled unique checkpoint"), fmt.Sprint(sends)
			})
			c.do(func() {
				if proxy.attempts != 2 || sessionRecoveryOf(c.record()) != nil {
					t.Errorf("sync recovery starts=%d record=%+v", proxy.attempts, c.record())
				}
			})
			assertPooledRecoveryAudit(t, b.latest(), nativeRecoveryTriggerPath, true)
		})
	}
}

func TestPooledRecoveryNativeFallbackEvidence(t *testing.T) {
	for _, failure := range []struct {
		name string
		err  error
		raw  string
	}{
		{name: "response_timeout", err: ErrResponseStartTimeout},
		{name: "inference_timeout", err: ErrInferenceTimeout},
		{name: "fold_error", err: errors.New("fixture summary failure")},
		{name: "invalid_json", raw: "invalid summary"},
	} {
		t.Run(failure.name, func(t *testing.T) {
			pool := newHandoffSummaryPool()
			pool.raw, pool.err = failure.raw, failure.err
			_, b, id, c := pooledRecoveryNative(t, pool)
			log := pooledSummaryLogs(t, c)
			b.latest().events <- Event{Fatal: &missingNativeSessionError{cause: errors.New("missing native history")}}
			awaitSummaryRequest(t, pool)
			pending := pooledRecoveryPending(t, c)
			close(pool.release)
			finishPooledRecovery(t, c, pending)
			fresh := b.latest()
			sends, _ := fresh.sent()
			if len(sends) != 1 || !strings.Contains(sends[0], "accepted original recovery input") || !strings.Contains(sends[0], "<compaction-checkpoint") {
				t.Fatalf("mechanical recovery did not preserve input: %q", sends)
			}
			assertPooledRecoveryAudit(t, fresh, nativeRecoveryTriggerPath, false)
			assertSummaryLog(t, log, id, "outcome", "mechanical")
			pool.mu.Lock()
			calls := len(pool.requests)
			pool.mu.Unlock()
			if calls == 0 || calls > 6 {
				t.Fatalf("unbounded fallback attempts=%d", calls)
			}
			t.Logf("strict handoff fallback attempts=%d\n%s", calls, log.String())
		})
	}
}
