package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Phase 1 verification item 7 (ticket 261219): admission failure semantics
// for the once-per-compaction-window idle nudge. These tests drive the
// actual expiry path (idleCompactionNudgeTimedOut -> sendStandalonePrompt ->
// sendIdleCompactionNudgePrompt / admitDurableTurnIdleNudge) and assert on
// the persisted Record (meta snapshot / durable store), not only on RAM:
// every negative assertion runs after f.fire(), which consumes the injected
// timer and quiesces the loop, i.e. after the causal barrier.

var errAdmissionFixture = errors.New("fixture durable write refused")

// admissionSendProc wraps the rig's real process, counting Send calls and
// delegating to send. It is installed only around a failing expiry (no
// beginTurn follows a failed send) and restored afterwards: the stub hides
// the holder-process interface, so a daemon restart under the stub would
// close the child instead of detaching it under its holder.
type admissionSendProc struct {
	Process
	send     func(string) error
	attempts atomic.Int32
}

func (p *admissionSendProc) Send(text string) error {
	p.attempts.Add(1)
	return p.send(text)
}

func admissionSwapSend(t *testing.T, f *idleNudgeRig, send func(string) error) (*admissionSendProc, func()) {
	t.Helper()
	stub := &admissionSendProc{send: send}
	f.c.do(func() {
		stub.Process = f.c.proc
		f.c.proc = stub
	})
	restore := func() {
		f.c.do(func() {
			if f.c.proc == Process(stub) {
				f.c.proc = stub.Process
			}
		})
	}
	return stub, restore
}

func admissionRealTypedErr(t *testing.T) error {
	t.Helper()
	// Real typed proof: an unopened Codex process refuses before any write.
	err := (&codexProcess{m: newCodexMapper("")}).Send("probe")
	if err == nil {
		t.Fatal("unopened codexProcess.Send succeeded")
	}
	return err
}

func admissionSetHook(f *idleNudgeRig, hook func(Record) error) {
	f.c.do(func() { f.c.r.opts.beforeDurableWrite = hook })
}

// admissionFireNoWait fires the armed idle timer without waiting for the
// loop step to finish (the crash-gate case releases Send itself).
func admissionFireNoWait(t *testing.T, f *idleNudgeRig) <-chan time.Time {
	t.Helper()
	ch := f.timer()
	if ch == nil {
		t.Fatal("idle nudge timer was not armed")
	}
	f.timers.mu.Lock()
	index := -1
	for i, candidate := range f.timers.chans {
		if (<-chan time.Time)(candidate) == ch {
			index = i
		}
	}
	f.timers.mu.Unlock()
	if index < 0 {
		t.Fatal("timer not found in fixture")
	}
	f.timers.fire(t, index)
	return ch
}

func admissionAssertNotFired(t *testing.T, f *idleNudgeRig, what string) {
	t.Helper()
	rec := f.h.record(f.id)
	if rec.CompactionEpoch != 0 || rec.IdleNudgeFiredEpoch != 0 {
		t.Errorf("%s: persisted epoch=%d fired=%d, want 0/0", what, rec.CompactionEpoch, rec.IdleNudgeFiredEpoch)
	}
	f.c.do(func() {
		if f.c.idleNudgeWindowFired() || f.c.idleNudge.latched {
			t.Error(what + ": RAM window fired/latched after refused admission")
		}
	})
	if n := windowSuggestions(f.h.userInputs(f.holder)); n != 0 {
		t.Errorf("%s: %d suggestion inputs dispatched, want 0", what, n)
	}
}

func admissionAssertFiredPersisted(t *testing.T, f *idleNudgeRig, what string) {
	t.Helper()
	waitWindowRecord(t, f.h, f.id, what, func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1
	})
}

// admissionRearmAndFire proves a refused admission consumed nothing: real
// work re-arms the timer and the window's single nudge then fires once.
func admissionRearmAndFire(t *testing.T, f *idleNudgeRig) {
	t.Helper()
	f.h.send(f.id, "real work after refused admission")
	eventually(t, "post-refusal turn running", func() bool { return f.h.state(f.id).Status == StatusRunning })
	f.end(120_000)
	f.assertArmed(true)
	f.fire()
	if inputs := f.h.userInputs(f.holder); windowSuggestions(inputs) != 1 {
		t.Fatalf("window nudge not available after refused admission: %q", inputs)
	}
	admissionAssertFiredPersisted(t, f, "fired marker persisted after successful retry")
}

// admissionAssertSuppressedAfterRestart proves a consumed window stays
// consumed across a real daemon restart: restored suppression, no timer
// arm after real work, and a direct expiry dispatches nothing.
func admissionAssertSuppressedAfterRestart(t *testing.T, f *idleNudgeRig) {
	t.Helper()
	f2 := windowRestartRig(t, f)
	f2.c.do(func() {
		if !f2.c.idleNudgeWindowFired() || !f2.c.idleNudge.latched {
			t.Error("restored conversation lost consumed-window suppression")
		}
	})
	f2.h.send(f2.id, "post-restart real work")
	eventually(t, "post-restart turn running", func() bool { return f2.h.state(f2.id).Status == StatusRunning })
	f2.end(120_000)
	f2.assertArmed(false)
	f2.c.do(func() { f2.c.idleCompactionNudgeTimedOut() })
	if inputs := f2.h.userInputs(f2.holder); windowSuggestions(inputs) != 0 {
		t.Fatalf("restart revived a consumed idle nudge: %q", inputs)
	}
	admissionAssertFiredPersisted(t, f2, "fired marker unchanged after restart")
}

func TestIdleCompactionNudgeAdmissionTypedProof(t *testing.T) {
	t.Parallel()
	typed := admissionRealTypedErr(t)
	cases := []struct {
		name   string
		err    error
		wantIs bool
	}{
		{"real unopened codex proof", typed, true},
		{"identical generic text", errors.New(typed.Error()), false},
		{"sendNotAccepted(generic)", sendNotAccepted(errors.New(typed.Error())), true},
		{"sendNotAccepted(typed)", sendNotAccepted(typed), true},
		{"double wrapped generic", sendNotAccepted(sendNotAccepted(errors.New(typed.Error()))), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := errors.Is(tc.err, errSendNotAccepted); got != tc.wantIs {
				t.Fatalf("errors.Is(%q, errSendNotAccepted) = %v, want %v", tc.err, got, tc.wantIs)
			}
			if tc.err.Error() != typed.Error() {
				t.Fatalf("error text changed: %q, want %q", tc.err.Error(), typed.Error())
			}
		})
	}
	generic := errors.New(typed.Error())
	wrapped := sendNotAccepted(generic)
	if wrapped == generic || !errors.Is(wrapped, generic) {
		t.Fatal("sendNotAccepted must wrap, preserving the original cause")
	}
	if sendNotAccepted(nil) != nil {
		t.Fatal("sendNotAccepted(nil) must stay nil")
	}
}

func TestIdleCompactionNudgeAdmissionNonDurableExpiry(t *testing.T) {
	typedText := admissionRealTypedErr(t).Error()

	cases := []struct {
		name string
		run  func(t *testing.T, f *idleNudgeRig)
	}{
		{
			name: "failed pre-admission write sends and consumes nothing",
			run: func(t *testing.T, f *idleNudgeRig) {
				fail := &atomic.Bool{}
				fail.Store(true)
				admissionSetHook(f, func(rec Record) error {
					if fail.Load() && rec.IdleNudgeFiredEpoch >= rec.CompactionEpoch+1 {
						return errAdmissionFixture
					}
					return nil
				})
				stub, restore := admissionSwapSend(t, f, func(text string) error {
					t.Error("Send reached after failed reservation write")
					return nil
				})
				f.end(100_000)
				f.assertArmed(true)
				f.fire()
				if stub.attempts.Load() != 0 {
					t.Errorf("Send attempts = %d, want 0", stub.attempts.Load())
				}
				restore()
				admissionAssertNotFired(t, f, "failed reservation write")
				fail.Store(false)
				clearWindowWrites(f)
				admissionRearmAndFire(t, f)
			},
		},
		{
			name: "release refusal before commit sends and consumes nothing",
			run: func(t *testing.T, f *idleNudgeRig) {
				stub, restore := admissionSwapSend(t, f, func(text string) error {
					t.Error("Send reached after release refusal")
					return nil
				})
				// Arm first: the release lands after arming, between the
				// eligibility snapshot and dispatch.
				f.end(100_000)
				f.assertArmed(true)
				// Admission layer: admitInput refuses inside
				// sendStandalonePrompt, so the reservation callback
				// never runs.
				f.c.do(func() {
					f.c.setStatus(func() { f.c.releasedCheckout = "/admission-released" })
				})
				var runErr error
				f.c.do(func() {
					runErr = f.c.sendStandalonePrompt(false, func() error {
						return f.c.sendIdleCompactionNudgePrompt(f.c.idleCompactionNudgePrompt())
					})
				})
				if _, ok := releasedInput(runErr); !ok {
					t.Fatalf("admission error = %v, want inputReleasedError", runErr)
				}
				// Expiry layer: the same release landing before expiry
				// also sends nothing (idleNudgeEligibleLead gate).
				f.fire()
				if stub.attempts.Load() != 0 {
					t.Errorf("Send attempts = %d, want 0", stub.attempts.Load())
				}
				restore()
				admissionAssertNotFired(t, f, "release refusal")
				// Clearing the fence is fixture-only (a real release is
				// permanent); it proves the window was not consumed.
				f.c.do(func() {
					f.c.setStatus(func() { f.c.releasedCheckout = "" })
				})
				admissionRearmAndFire(t, f)
			},
		},
		{
			name: "real typed proof rolls back and window stays reusable",
			run: func(t *testing.T, f *idleNudgeRig) {
				stub, restore := admissionSwapSend(t, f, func(text string) error {
					// The rig proc stands in for any non-durable
					// backend; the error is the real typed proof a
					// backend returns for a pre-write rejection.
					return (&codexProcess{m: newCodexMapper("")}).Send(text)
				})
				f.end(100_000)
				f.assertArmed(true)
				f.fire()
				if stub.attempts.Load() != 1 {
					t.Errorf("Send attempts = %d, want 1", stub.attempts.Load())
				}
				restore()
				admissionAssertNotFired(t, f, "typed-proof rollback")
				admissionRearmAndFire(t, f)
			},
		},
		{
			name: "identical generic error stays ambiguous and consumed across restart",
			run: func(t *testing.T, f *idleNudgeRig) {
				stub, restore := admissionSwapSend(t, f, func(string) error {
					// Byte-identical text to the typed proof, but
					// untyped: production must not roll back.
					return errors.New(typedText)
				})
				f.end(100_000)
				f.assertArmed(true)
				f.fire()
				if stub.attempts.Load() != 1 {
					t.Errorf("Send attempts = %d, want 1", stub.attempts.Load())
				}
				admissionAssertFiredPersisted(t, f, "ambiguous send consumed the window")
				if n := windowSuggestions(f.h.userInputs(f.holder)); n != 0 {
					t.Fatalf("ambiguous send dispatched through stub: %d suggestions", n)
				}
				restore()
				admissionAssertSuppressedAfterRestart(t, f)
			},
		},
		{
			name: "rollback failure stays consumed across restart",
			run: func(t *testing.T, f *idleNudgeRig) {
				failRollback := &atomic.Bool{}
				failRollback.Store(true)
				sawReservation := &atomic.Bool{}
				admissionSetHook(f, func(rec Record) error {
					if rec.IdleNudgeFiredEpoch >= rec.CompactionEpoch+1 {
						sawReservation.Store(true)
						return nil
					}
					// The rollback write restores fired=0 after the
					// reservation landed; refuse only that write.
					if failRollback.Load() && sawReservation.Load() {
						return errAdmissionFixture
					}
					return nil
				})
				stub, restore := admissionSwapSend(t, f, func(text string) error {
					return (&codexProcess{m: newCodexMapper("")}).Send(text)
				})
				f.end(100_000)
				f.assertArmed(true)
				f.fire()
				if stub.attempts.Load() != 1 {
					t.Errorf("Send attempts = %d, want 1", stub.attempts.Load())
				}
				admissionAssertFiredPersisted(t, f, "failed rollback kept persisted suppression")
				f.c.do(func() {
					if !f.c.idleNudgeWindowFired() {
						t.Error("RAM lost fired marker after failed rollback")
					}
				})
				clearWindowWrites(f)
				restore()
				admissionAssertSuppressedAfterRestart(t, f)
			},
		},
		{
			name: "crash after reservation before dispatch stays consumed across restart",
			run: func(t *testing.T, f *idleNudgeRig) {
				entered := make(chan struct{})
				release := make(chan struct{})
				var enterOnce, releaseOnce sync.Once
				releaseSend := func() { releaseOnce.Do(func() { close(release) }) }
				defer releaseSend()
				stub, restore := admissionSwapSend(t, f, func(string) error {
					enterOnce.Do(func() { close(entered) })
					<-release
					// The dispatch never lands; the outcome is
					// ambiguous to the loop, like a crash could be.
					return errors.New(typedText)
				})
				f.end(100_000)
				f.assertArmed(true)
				ch := admissionFireNoWait(t, f)
				// Causal barrier: Send is in flight, yet the fired
				// marker is already the persisted record. A crash
				// here leaves exactly this record behind.
				wstestutil.WaitSignal(t, "nudge Send entered", entered)
				admissionAssertFiredPersisted(t, f, "reservation persisted before Send returned")
				releaseSend()
				eventually(t, "idle nudge timer consumed", func() bool { return f.timer() != ch })
				f.h.quiesce(f.id)
				if stub.attempts.Load() != 1 {
					t.Errorf("Send attempts = %d, want 1", stub.attempts.Load())
				}
				if n := windowSuggestions(f.h.userInputs(f.holder)); n != 0 {
					t.Fatalf("crashed dispatch delivered %d suggestions", n)
				}
				restore()
				admissionAssertSuppressedAfterRestart(t, f)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.run(t, newIdleNudgeRig(t))
		})
	}
}

// admissionDurableConv builds the direct-conv durable fixture (the pattern
// of TestDurableTurnRetryDoesNotDoubleDeliverAdvisory): a Codex-durable
// runner whose conversation is driven synchronously, with no loop.
func admissionDurableConv(t *testing.T, proc Process) (*Runner, *conv, string) {
	t.Helper()
	dir := t.TempDir()
	sessionDir := wsdashboard.SessionDir(dir, "admissionlead")
	inbox := wsinbox.Dir(sessionDir)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var rev atomic.Uint64
	rev.Store(1)
	r := NewRunner(Options{
		Dir: dir,
		Backends: map[string]BackendRegistration{
			BackendCodex: {ProcessKind: ProcessDurable},
		},
		WhiteboardRevision: func(_, _ string) uint64 { return rev.Load() },
		Now:                time.Now,
		Log:                io.Discard,
	})
	r.SetEndpoint("http://127.0.0.1:1")
	r.Start(nil)
	t.Cleanup(r.Close)
	c := admissionDurableConvWith(t, r, sessionDir, inbox, proc, Record{
		ReplyID: "admissionlead",
		Lead:    true,
		Backend: BackendCodex,
		Root:    t.TempDir(),
		WSKey:   "k-admission",
	})
	return r, c, sessionDir
}

func admissionDurableConvWith(t *testing.T, r *Runner, sessionDir string, inbox string, proc Process, rec Record) *conv {
	t.Helper()
	c := &conv{
		r:      r,
		dir:    sessionDir,
		inbox:  inbox,
		id:     rec.ReplyID,
		rec:    rec,
		proc:   proc,
		live:   newLiveWriter(sessionDir, rec.WSKey, rec.Backend, time.Now, io.Discard),
		inboxC: make(chan struct{}, 1),
	}
	c.snapshotBoardRevision()
	return c
}

// admissionDurableRow reads the persisted private durable record (SQLite),
// never the submitting conv's RAM copy.
func admissionDurableRow(t *testing.T, r *Runner, id string) (Record, bool) {
	t.Helper()
	row, found, err := r.durableRecords.DurableAgentRecord(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		return Record{}, false
	}
	var rec Record
	if err := json.Unmarshal(row.JSON, &rec); err != nil {
		t.Fatal(err)
	}
	return rec, true
}

func TestIdleCompactionNudgeAdmissionDurable(t *testing.T) {
	const prompt = "admission probe idle nudge"
	const startedAt = 1_700_000_000_000

	t.Run("failed write commits nothing", func(t *testing.T) {
		t.Parallel()
		fp := &failingDurableProc{quotaProc: newQuotaProc()}
		r, c, _ := admissionDurableConv(t, fp)
		fail := &atomic.Bool{}
		fail.Store(true)
		r.opts.beforeDurableWrite = func(rec Record) error {
			if fail.Load() && rec.IdleNudgeFiredEpoch >= rec.CompactionEpoch+1 {
				return errAdmissionFixture
			}
			return nil
		}
		committed, err := c.admitDurableTurnIdleNudge(prompt, nil, 0, startedAt)
		if committed || !errors.Is(err, errAdmissionFixture) {
			t.Fatalf("admit = (%v, %v), want (false, fixture error)", committed, err)
		}
		if len(fp.sends) != 0 {
			t.Fatal("submit reached after failed admission write")
		}
		if rec, found := admissionDurableRow(t, r, c.id); found {
			t.Fatalf("persisted row after failed write: epoch=%d fired=%d turn=%+v", rec.CompactionEpoch, rec.IdleNudgeFiredEpoch, rec.DurableTurn)
		}
		if c.rec.IdleNudgeFiredEpoch != 0 || c.rec.DurableTurn != nil {
			t.Fatal("RAM consumed by failed admission write")
		}
		fail.Store(false)
		r.opts.beforeDurableWrite = nil
		committed, err = c.admitDurableTurnIdleNudge(prompt, nil, 0, startedAt)
		if !committed || err != nil {
			t.Fatalf("retry admit = (%v, %v)", committed, err)
		}
		sent := fp.nextSend(t)
		rec, found := admissionDurableRow(t, r, c.id)
		if !found || rec.IdleNudgeFiredEpoch != 1 || rec.DurableTurn == nil || rec.DurableTurn.ID != sent.TurnID || rec.DurableTurn.Text != prompt {
			t.Fatalf("persisted admission after retry = found=%v fired=%d turn=%+v, sent=%+v", found, rec.IdleNudgeFiredEpoch, rec.DurableTurn, sent)
		}
	})

	t.Run("release refusal commits nothing", func(t *testing.T) {
		t.Parallel()
		fp := &failingDurableProc{quotaProc: newQuotaProc()}
		r, c, _ := admissionDurableConv(t, fp)
		c.releasedCheckout = "/admission-released"
		var committed bool
		err := c.sendStandalonePrompt(false, func() error {
			var admitErr error
			committed, admitErr = c.admitDurableTurnIdleNudge(prompt, nil, 0, startedAt)
			return admitErr
		})
		if _, ok := releasedInput(err); !ok {
			t.Fatalf("admission error = %v, want inputReleasedError", err)
		}
		if committed || len(fp.sends) != 0 {
			t.Fatalf("release-refused admission committed=%v sends=%d", committed, len(fp.sends))
		}
		if rec, found := admissionDurableRow(t, r, c.id); found {
			t.Fatalf("persisted row after release refusal: fired=%d turn=%+v", rec.IdleNudgeFiredEpoch, rec.DurableTurn)
		}
		if c.rec.IdleNudgeFiredEpoch != 0 || c.rec.DurableTurn != nil {
			t.Fatal("RAM consumed by release-refused admission")
		}
	})

	t.Run("submit failure stays atomic and retry keeps identity after recovery", func(t *testing.T) {
		t.Parallel()
		fp := &failingDurableProc{quotaProc: newQuotaProc()}
		fp.failFirst.Store(true)
		r, c, sessionDir := admissionDurableConv(t, fp)
		committed, err := c.admitDurableTurnIdleNudge(prompt, nil, 0, startedAt)
		if !committed || err == nil {
			t.Fatalf("admit = (%v, %v), want committed with submit failure", committed, err)
		}
		if len(fp.sends) != 0 {
			t.Fatal("failed submit delivered input")
		}
		// One persisted row carries both the fired marker and the
		// admitted DurableTurn: the atomic admission.
		persisted, found := admissionDurableRow(t, r, c.id)
		if !found || persisted.IdleNudgeFiredEpoch != 1 || persisted.CompactionEpoch != 0 ||
			persisted.DurableTurn == nil || persisted.DurableTurn.Text != prompt || persisted.DurableTurn.Operator {
			t.Fatalf("persisted admission = found=%v %+v", found, persisted.DurableTurn)
		}
		admittedID := persisted.DurableTurn.ID

		// In-place retry resubmits the same identity.
		c.resumeDurableTurn()
		if sent := fp.nextSend(t); sent.TurnID != admittedID || sent.Text != prompt {
			t.Fatalf("retry sent id/text = %q/%q, want admitted %q", sent.TurnID, sent.Text, admittedID)
		}

		// Recovery from the persisted bytes alone (a fresh conv over
		// the decoded row) restores suppression and redispatches the
		// same identity; no fresh nudge is admitted.
		fp2 := &failingDurableProc{quotaProc: newQuotaProc()}
		c2 := admissionDurableConvWith(t, r, sessionDir, wsinbox.Dir(sessionDir), fp2, persisted)
		c2.restoreIdleNudgeEpochs()
		if !c2.idleNudgeWindowFired() || !c2.idleNudge.latched {
			t.Fatal("recovered conv lost fired-window suppression")
		}
		c2.resumeDurableTurn()
		if sent := fp2.nextSend(t); sent.TurnID != admittedID || sent.Text != prompt {
			t.Fatalf("recovered dispatch id/text = %q/%q, want admitted %q", sent.TurnID, sent.Text, admittedID)
		}
	})
}
