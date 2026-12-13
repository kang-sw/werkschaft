package wsagent

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func nativeModeTestConfig(t *testing.T, key, backend string) wsconfig.Options {
	t.Helper()
	cfg := testConfig(t)
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(key+"."+backend, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func nativeAutoWorker(t *testing.T, backend, mode string) (*Runner, *wsCompactBackend, *conv, *reports) {
	t.Helper()
	root := t.TempDir()
	cfg := wsconfig.Options{RepoRoot: root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionWorkerMode+"."+backend, mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.SetStructured(ProfilePrefix+"native-auto-worker", json.RawMessage(fmt.Sprintf(`{"backend":%q}`, backend)), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	b, got := &wsCompactBackend{}, &reports{}
	reg := BuiltinBackendRegistrations()[backend]
	reg.Backend = b
	r := NewRunner(Options{
		Dir: t.TempDir(), Config: cfg, Keys: &fakeKeys{}, LeadKeys: &fakeLeadKeys{},
		Holders: newFakeHolders(t), Log: os.Stderr, Report: got.add,
		RestoreBundle: func(string, string, string, RestoreCause, []AgentChild) (string, error) {
			return `<ws-restore cause="compaction">dynamic session recovery</ws-restore>` + "\n", nil
		},
		Backends: map[string]BackendRegistration{backend: reg},
	})
	r.Start(nil)
	t.Cleanup(r.Close)
	parent, err := r.CreateLead(backend, root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := r.Spawn(SpawnSpec{
		Profile: "native-auto-worker", Root: root, Prompt: "original worker task", SystemPrompt: rotationStaticPrompt,
		Parent: &ParentRef{Kind: ParentLead, ReplyID: parent.ID}, PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	c := r.conv(worker.ID)
	wstestutil.Wait(t, "initial worker input", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "process not started"
		}
		sends, _ := p.sent()
		return len(sends) == 1, fmt.Sprintf("inputs=%d", len(sends))
	})
	c.do(func() {
		// The fake backend has no wire mapper; supply its normal init report
		// so tool-boundary interruption uses the harness's resolved capabilities.
		c.handle(Event{Harness: &HarnessReport{}})
		c.handle(Event{SessionID: "original-native-session"})
	})
	return r, b, c, got
}

func nativeAutoCompact(c *conv) {
	c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}})
	c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: wslive.TriggerAuto}})
}

func nativeAutoBoundary(c *conv) {
	clock := &compactBoundaryClock{}
	ev := Event{ToolBoundary: true, Live: &wslive.Event{Kind: wslive.KindStatus}}
	events := []Event{ev}
	clock.observe(events, false)
	c.handle(events[0])
}

func nativeAutoNoOldRestore(t *testing.T, c *conv, old *wsCompactProc) {
	t.Helper()
	sends, commands := old.sent()
	if len(sends) != 1 || len(commands) != 0 || strings.Contains(strings.Join(sends, "\n"), "<ws-restore") {
		t.Fatalf("old native thread received recovery: inputs=%q commands=%+v", sends, commands)
	}
	c.do(func() {
		if c.compactNote != "" || c.compactTurnRotations != 0 || c.cmpCount != 1 {
			t.Errorf("native reconciliation stacked restore or counted a rotation: note=%q rotations=%d compactions=%d", c.compactNote, c.compactTurnRotations, c.cmpCount)
		}
	})
}

func nativeAutoReport(t *testing.T, got *reports, message, status string) {
	t.Helper()
	wstestutil.Wait(t, "worker report", func() (bool, string) {
		list := got.list()
		return len(list) == 1, fmt.Sprintf("reports=%+v", list)
	})
	if report := got.list()[0]; report.Result.Message != message || report.Result.Status != status {
		t.Fatalf("report=%+v", report)
	}
}

func TestWSNativeAutoCompactionMidTurnDefersToSingleRotation(t *testing.T) {
	_, b, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	old := b.latest()
	c.do(func() {
		c.reply = "unfinished work"
		nativeAutoCompact(c)
		if !c.compactHoldsReport() || c.compactPending == nil || !c.compactPending.selfQueued || !c.compactPending.resume {
			t.Error("native auto-compaction did not stage a held tool-boundary rotation")
		}
		if pc := c.rec.PendingCompaction; pc == nil || pc.Stage != compactStageQueued || !pc.Resume {
			t.Errorf("missing crash-recovery handoff: %+v", pc)
		}
	})
	nativeAutoNoOldRestore(t, c, old)
	c.do(func() {
		nativeAutoBoundary(c)
		if c.compactCut.issued == nil {
			t.Error("tool boundary did not claim the native recovery request")
		}
		if len(got.list()) != 0 {
			t.Error("parent report settled before cut")
		}
		c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
	})
	first := assertRotationLaunch(t, b, c, old, true)
	if strings.Count(first, "<ws-restore") != 1 || !strings.Contains(first, "Continue the work that was pending.") {
		t.Fatalf("rotation did not deliver one dynamic restore with continuation: %s", first)
	}
	c.do(func() {
		if !c.turn || !c.rec.TurnOpen || len(got.list()) != 0 || c.cmpCount != 2 || c.compactTurnRotations != 1 {
			t.Errorf("recovery settled early or counted twice: turn=%v record=%+v reports=%+v compactions=%d rotations=%d", c.turn, c.rec, got.list(), c.cmpCount, c.compactTurnRotations)
		}
		c.reply = "continued work finished"
		c.handle(Event{TurnEnd: true})
	})
	nativeAutoReport(t, got, "continued work finished", TurnDone)
	if starts, _, _ := b.snapshot(); len(starts) != 2 {
		t.Fatalf("rotated more than once: starts=%d", len(starts))
	}
}

func TestWSNativeAutoCompactionNaturalTurnEndRotatesWithoutResume(t *testing.T) {
	for _, tc := range []struct{ name, turnErr, status string }{
		{"natural", "", TurnDone}, {"failed", "model failed", TurnFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, b, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeWS)
			old := b.latest()
			c.do(func() { nativeAutoCompact(c) })
			nativeAutoNoOldRestore(t, c, old)
			c.do(func() {
				c.reply = "work settled before boundary"
				c.handle(Event{TurnEnd: true, TurnError: tc.turnErr})
			})
			nativeAutoReport(t, got, "work settled before boundary", tc.status)
			assertRotationLaunch(t, b, c, old, false)
			c.do(func() {
				if c.turn || c.compactCutResume || c.compactResume || c.compactPending != nil || c.rec.PendingCompaction != nil && c.rec.PendingCompaction.Resume {
					t.Errorf("natural settlement retained continuation: record=%+v", c.rec)
				}
			})
		})
	}
}

func TestWSNativeAutoCompactionCoalescesWithPendingCompaction(t *testing.T) {
	r, b, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	old := b.latest()
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	c.do(func() {
		req := c.compactPending
		req.crossing = true // Native compaction used to discard this queued crossing.
		req.lead = testLeadSummary("kept-path")
		nativeAutoCompact(c)
		if c.compactPending != req || !req.nativeReconcile || req.lead.Paths[0] != "kept-path" || !req.crossing {
			t.Error("native compaction dropped or replaced the accepted request")
		}
	})
	nativeAutoNoOldRestore(t, c, old)
	c.do(func() {
		nativeAutoBoundary(c)
		c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
	})
	assertRotationLaunch(t, b, c, old, true)
	c.do(func() {
		c.reply = "one rotation finished"
		c.handle(Event{TurnEnd: true})
	})
	nativeAutoReport(t, got, "one rotation finished", TurnDone)
	if starts, _, _ := b.snapshot(); len(starts) != 2 {
		t.Fatalf("coalesced request rotated %d times", len(starts)-1)
	}
}

func TestWSNativeAutoCompactionCoalescedExplicitResumeSurvivesNaturalTurnEnd(t *testing.T) {
	r, b, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	old := b.latest()
	resume := true
	if res := r.Compact(c.record().WSKey, "", &resume); res.Status != "queued" {
		t.Fatal(res)
	}
	c.do(func() {
		req := c.compactPending
		nativeAutoCompact(c)
		if c.compactPending != req || !req.resume || req.reconcileOwnsResume || !c.compactHoldsReport() {
			t.Errorf("reconcile took ownership of caller continuation: req=%+v", req)
		}
	})
	nativeAutoNoOldRestore(t, c, old)
	c.do(func() {
		c.reply = "pre-rotation result"
		// No tool boundary was cut: caller intent must survive natural end.
		c.handle(Event{TurnEnd: true})
	})
	first := assertRotationLaunch(t, b, c, old, true)
	if !strings.Contains(first, "Continue the work that was pending.") {
		t.Fatalf("explicit continuation lost at natural end: %s", first)
	}
	c.do(func() {
		if !c.turn || !c.rec.TurnOpen || len(got.list()) != 0 {
			t.Errorf("parent report escaped before explicit continuation: turn=%v record=%+v reports=%+v", c.turn, c.rec, got.list())
		}
		c.reply = "explicit continuation settled"
		c.handle(Event{TurnEnd: true})
	})
	nativeAutoReport(t, got, "explicit continuation settled", TurnDone)
	if starts, _, _ := b.snapshot(); len(starts) != 2 {
		t.Fatalf("explicit resume rotated more than once: starts=%d", len(starts))
	}
}

type nativeAutoSteerProc struct {
	*wsCompactProc
	steers []string // Only accessed on the conversation loop.
}

func (p *nativeAutoSteerProc) Steer(text string) error {
	p.steers = append(p.steers, text)
	return nil
}

func TestWSNativeAutoCompactionWithoutCutSendsLeanNote(t *testing.T) {
	_, b, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	old := b.latest()
	c.do(func() {
		p := &nativeAutoSteerProc{wsCompactProc: old}
		c.proc = p
		c.mu.Lock()
		caps := c.caps.clone()
		caps.Items[ItemInterrupt] = Capability{Grade: GradeUnsupported}
		caps.Items[ItemSteer] = Capability{Grade: GradeNative}
		c.caps = &caps
		c.mu.Unlock()
		nativeAutoCompact(c)
		nativeAutoCompact(c) // Repeated native compactions coalesce to one lean note.
		nativeAutoBoundary(c)
		if len(p.steers) != 1 || !strings.Contains(p.steers[0], c.rec.WSKey) || strings.Contains(p.steers[0], "<ws-restore") || strings.Contains(p.steers[0], rotationStaticPrompt) {
			t.Errorf("expected one lean session-key note: %q", p.steers)
		}
		if !c.turn || c.compactCut.issued != nil || c.compactNote != "" {
			t.Error("uncuttable harness rotated mid-turn or queued a full restore")
		}
		c.reply = "uncuttable work finished"
		c.handle(Event{TurnEnd: true})
	})
	nativeAutoReport(t, got, "uncuttable work finished", TurnDone)
	assertRotationLaunch(t, b, c, old, false)
}

func TestNativeModeAutoCompactionStillRestoresInPlace(t *testing.T) {
	r, b, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeNative)
	old := b.latest()
	c.do(func() {
		nativeAutoCompact(c)
		if c.compactPending != nil || !strings.Contains(c.compactNote, rotationStaticPrompt) {
			t.Error("native-mode auto-compaction lost in-place restore/static prompt")
		}
		c.reply = "native work finished"
		c.handle(Event{TurnEnd: true})
	})
	nativeAutoReport(t, got, "native work finished", TurnDone)
	if _, err := r.Send(c.record().ReplyID, "next task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "native in-place recovery input", func() (bool, string) {
		sends, _ := old.sent()
		return len(sends) == 2, fmt.Sprintf("inputs=%q", sends)
	})
	sends, _ := old.sent()
	if !strings.Contains(sends[1], "<ws-restore") || !strings.Contains(sends[1], rotationStaticPrompt) {
		t.Fatalf("native recovery lost restore or static prompt: %q", sends[1])
	}
	if starts, _, _ := b.snapshot(); len(starts) != 1 {
		t.Fatal("explicit native mode rotated")
	}
}

func TestWSUsageDropCompactionSchedulesRotation(t *testing.T) {
	_, b, c, got := nativeAutoWorker(t, BackendAgy, wsconfig.CompactionModeWS)
	old := b.latest()
	c.do(func() {
		tokens := int64(100000)
		ev := wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 1048576}}
		c.checkUsageDropCompaction(ev)
		tokens = 30000
		c.checkUsageDropCompaction(ev)
		if c.compactPending == nil || !c.compactPending.nativeReconcile || !c.compactHoldsReport() {
			t.Error("usage-drop inference did not queue managed recovery")
		}
	})
	nativeAutoNoOldRestore(t, c, old)
	c.do(func() {
		c.reply = "usage-drop work finished"
		c.handle(Event{TurnEnd: true})
	})
	nativeAutoReport(t, got, "usage-drop work finished", TurnDone)
	assertRotationLaunch(t, b, c, old, false)
}

func TestWSNativeAutoCompactionIdleRotatesBeforeNextInput(t *testing.T) {
	r, b, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	old := b.latest()
	c.do(func() {
		c.reply = "first task finished"
		c.handle(Event{TurnEnd: true})
	})
	nativeAutoReport(t, got, "first task finished", TurnDone)
	c.do(func() { nativeAutoCompact(c) })
	// The native CompactEnd is the newest cut, with no post-cut dialog delta.
	// Recovery must still rotate, and stay idle until real input arrives.
	assertRotationLaunch(t, b, c, old, false)
	if _, err := r.Send(c.record().ReplyID, "next real task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "next input reaches replacement session", func() (bool, string) {
		sends, _ := b.latest().sent()
		return len(sends) == 1, fmt.Sprintf("inputs=%q", sends)
	})
	first := assertRotationLaunch(t, b, c, old, true)
	if !strings.Contains(first, "next real task") || strings.Contains(first, "Continue the work that was pending.") {
		t.Fatalf("idle reconciliation lost input or invented continuation: %s", first)
	}
}

func TestWSNativeAutoCompactionLeadStage1Reconciles(t *testing.T) {
	for _, tc := range []struct{ resume, natural bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		t.Run(fmt.Sprintf("resume=%v/natural=%v", tc.resume, tc.natural), func(t *testing.T) {
			resume := tc.resume
			r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendCodex, wsconfig.CompactionModeWS,
				func(string, string, string, RestoreCause, []AgentChild) (string, error) {
					return `<ws-restore cause="compaction">lead recovery</ws-restore>`, nil
				})
			if _, err := r.Send(id, "lead work"); err != nil {
				t.Fatal(err)
			}
			c := r.conv(id)
			wstestutil.Wait(t, "lead turn", func() (bool, string) {
				var turn bool
				c.do(func() { turn = c.turn })
				return turn, fmt.Sprintf("turn=%v", turn)
			})
			old := b.latest()
			c.do(func() {
				c.handle(Event{Harness: &HarnessReport{}})
				c.compactStage1Active, c.compactStage1Resume = true, resume
				c.compactStage1Internal = false
				req := &compactRequest{stage1: true, crossing: true, triggerPath: "kept-trigger"}
				c.compactPending = req
				nativeAutoCompact(c)
				if c.compactPending != req || req.resume != resume || !req.selfQueued || !req.stage1 || req.triggerPath != "kept-trigger" || c.compactStage1Active || c.compactNote != "" {
					t.Errorf("Stage 1 intent was not preserved: req=%+v active=%v note=%q", req, c.compactStage1Active, c.compactNote)
				}
				if tc.natural {
					c.handle(Event{TurnEnd: true})
				} else {
					nativeAutoBoundary(c)
					c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
				}
			})
			wstestutil.Wait(t, "lead rotation", func() (bool, string) {
				starts, _, _ := b.snapshot()
				return len(starts) == 2, fmt.Sprintf("starts=%d", len(starts))
			})
			oldInputs, commands := old.sent()
			if len(oldInputs) != 1 || len(commands) != 0 {
				t.Fatalf("Stage 1 repeated instructions in retained thread: %q %+v", oldInputs, commands)
			}
			c.do(func() {
				if c.turn != resume {
					t.Errorf("Stage 1 rotation turn=%v want resume=%v", c.turn, resume)
				}
			})
		})
	}
}

func TestWSNativeAutoCompactionEmptyTurnContinues(t *testing.T) {
	_, b, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	old := b.latest()
	c.do(func() {
		nativeAutoCompact(c)
		c.handle(Event{TurnEnd: true})
	})
	assertRotationLaunch(t, b, c, old, true)
	c.do(func() {
		if !c.turn || !c.rec.TurnOpen || len(got.list()) != 0 {
			t.Error("empty native recovery published an unfinished report")
		}
		c.reply = "recovered answer"
		c.handle(Event{TurnEnd: true})
	})
	nativeAutoReport(t, got, "recovered answer", TurnDone)
}

func TestWSNativeAutoCompactionCutCancellationContinues(t *testing.T) {
	_, b, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	old := b.latest()
	c.do(func() {
		nativeAutoCompact(c)
		nativeAutoBoundary(c)
		c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted, TurnError: "context canceled"})
	})
	assertRotationLaunch(t, b, c, old, true)
	c.do(func() {
		if !c.turn || len(got.list()) != 0 {
			t.Error("cut cancellation escaped as failure")
		}
		c.reply = "continued answer"
		c.handle(Event{TurnEnd: true})
	})
	nativeAutoReport(t, got, "continued answer", TurnDone)
}

func TestCompactCommandAcknowledgementWakesAfterLifecycleEnd(t *testing.T) {
	for _, combined := range []bool{false, true} {
		t.Run(fmt.Sprintf("combined=%v", combined), func(t *testing.T) {
			_, b, c, _ := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeNative)
			old := b.latest()
			c.do(func() {
				c.reply = "initial answer"
				c.handle(Event{TurnEnd: true})
				c.compactCommand = true
				c.compactResume = true
				c.compactNote = "restore pending task"
				// KindCompact has already ended while command acknowledgement lags.
				c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}})
				if c.turn {
					t.Error("started before acknowledgement")
				}
				ev := Event{compactCommandDone: true}
				if combined {
					ev.Live = &wslive.Event{Kind: wslive.KindStatus}
				}
				c.handle(ev)
				if !c.turn {
					t.Errorf("acknowledgement lost wakeup: %s", c.lastErr)
				}
			})
			inputs, _ := old.sent()
			if len(inputs) != 2 {
				t.Fatalf("inputs=%q", inputs)
			}
		})
	}
}

func TestCompactRotatedWorkerWithoutSessionStartsContinuation(t *testing.T) {
	_, b, c, _ := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	c.do(func() {
		c.reply = "initial answer"
		c.handle(Event{TurnEnd: true})
		c.stopProcess("")
		c.update(func(rec *Record) {
			rec.SessionID = ""
			rec.PendingCompaction = pendingCompactionFromState("rotated restore", true, false, "")
		})
		c.compactNote, c.compactResume = "rotated restore", true
		c.kick()
		if !c.turn {
			t.Errorf("rotated worker lost continuation: %s", c.lastErr)
		}
	})
	starts, _, _ := b.snapshot()
	inputs, _ := b.latest().sent()
	if len(starts) != 2 || len(inputs) != 1 || !strings.Contains(inputs[0], "rotated restore") || !strings.Contains(inputs[0], "Continue the work that was pending.") {
		t.Fatalf("rotated worker continuation: starts=%d inputs=%q", len(starts), inputs)
	}
}
