package wsagent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func rotateNativeDiscardFixture(f *nativeDiscardMigrationFixture) (bool, error) {
	c := f.runner.conv(f.id)
	var rotated bool
	var err error
	c.do(func() {
		rotated, err = c.rotateExternalSession(&compactRequest{rotate: true, lead: testLeadSummary()}, wslive.TriggerManual)
	})
	return rotated, err
}

func TestCompactionNativeDiscardCommitted(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendClaude, BackendCodex} {
		t.Run(harness, func(t *testing.T) {
			f := newNativeDiscardMigrationFixture(t, harness)
			if err := f.backend.migrateSlotSession(f.source, f.target, f.session); err != nil {
				t.Fatal(err)
			}
			next := *f
			next.session = "replacement-session"
			if harness == BackendClaude {
				writeTestClaudeTranscript(t, f.source, next.session)
			} else {
				writeTestCodexRollout(t, f.source, next.session)
			}
			if rotated, err := rotateNativeDiscardFixture(f); err != nil || !rotated {
				t.Fatalf("rotation=(%v, %v)", rotated, err)
			}
			f.backend.latest().events <- Event{SessionID: next.session}
			wstestutil.Wait(t, "replacement native ID", func() (bool, string) {
				rec, ok := f.runner.recordOf(f.id)
				return ok && rec.SessionID == next.session, rec.SessionID
			})
			f.runner.Close() // Joins the asynchronous discard, including its reference scan.
			f.assertSourceAndTarget(t, false, false)
			assertDiscardPresent(t, next.nativePath(f.source))
			rec, err := ReadRecord(f.runner.opts.Dir, f.id)
			if err != nil || rec.NativeDiscardedAt != "" || rec.SessionID != next.session {
				t.Fatalf("replacement record=%+v err=%v", rec, err)
			}
		})
	}
}

func TestCompactionNativeDiscardFailedOrReleased(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"start", "audit rollback", "released"} {
		t.Run(mode, func(t *testing.T) {
			f := newNativeDiscardMigrationFixture(t, BackendClaude)
			switch mode {
			case "start":
				f.backend.failFreshStart = true
			case "audit rollback":
				f.backend.mu.Lock()
				f.backend.failAuditErr = errors.New("audit rollback")
				f.backend.mu.Unlock()
			case "released":
				c := f.runner.conv(f.id)
				c.do(func() { c.setStatus(func() { c.releasedCheckout = c.rec.Root }) })
			}
			if rotated, err := rotateNativeDiscardFixture(f); err == nil || rotated {
				t.Fatalf("failed rotation=(%v, %v)", rotated, err)
			}
			f.runner.Close()
			assertDiscardPresent(t, f.nativePath(f.source))
			rec, err := ReadRecord(f.runner.opts.Dir, f.id)
			if err != nil || rec.SessionID != f.session || rec.NativeDiscardedAt != "" {
				t.Fatalf("old record=%+v err=%v", rec, err)
			}
		})
	}
}

func TestCompactionNativeDiscardHarnessSwitchUsesOldBackend(t *testing.T) {
	t.Parallel()
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint("rollback=", fail), func(t *testing.T) {
			target := &nativeDiscardMigrationBackend{harness: BackendCodex}
			f := newNativeDiscardMigrationFixture(t, BackendClaude, func(opts *Options) {
				reg := BuiltinBackendRegistrations()[BackendCodex]
				reg.Backend = target
				opts.Backends[BackendCodex] = reg
			})
			// A same-ID artifact belonging to the destination backend must survive.
			targetHome := filepath.Join(f.runner.managedSlotsRoot(), BackendCodex, "slot-a")
			writeTestCodexRollout(t, targetHome, f.session)
			if fail {
				c := f.runner.conv(f.id)
				c.do(func() {
					c.onPersistRecord = func(rec Record) error {
						if rec.Backend == BackendCodex {
							return errors.New("switch persistence failed")
						}
						return nil
					}
				})
			}
			err := f.runner.SwitchHarness(context.Background(), f.id, HarnessSwitchSpec{Backend: BackendCodex})
			if (err != nil) != fail {
				t.Fatalf("switch err=%v rollback=%v", err, fail)
			}
			f.runner.Close()
			if fail {
				assertDiscardPresent(t, f.nativePath(f.source))
			} else {
				assertDiscardMissing(t, f.nativePath(f.source))
			}
			assertDiscardPresent(t, filepath.Join(targetHome, "sessions", "2026", "11", "30", "rollout-2026-11-30-"+f.session+".jsonl"))
		})
	}
}

func TestCompactionNativeDiscardWarning(t *testing.T) {
	t.Parallel()
	f := newNativeDiscardMigrationFixture(t, BackendClaude)
	f.backend.discardErr = errors.New("discard fixture failure")
	if rotated, err := rotateNativeDiscardFixture(f); err != nil || !rotated {
		t.Fatalf("rotation=(%v, %v)", rotated, err)
	}
	f.runner.Close()
	assertDiscardPresent(t, f.nativePath(f.source))
	if log := f.log.String(); !strings.Contains(log, "native session discard warning") || !strings.Contains(log, "discard fixture failure") {
		t.Fatal(log)
	}
}

func TestCompactionNativeDiscardPooledCompletion(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"success", "late ID", "failed completion", "aborted", "superseded"} {
		t.Run(mode, func(t *testing.T) {
			f := newNativeDiscardMigrationFixture(t, BackendClaude)
			pool := newControlledSummaryPool()
			installPooledSummary(t, f.runner, pool)
			c := f.runner.conv(f.id)
			if mode == "late ID" {
				c.do(func() { c.update(func(rec *Record) { rec.SessionID = "" }) })
			}
			var err error
			c.do(func() {
				c.refreshCompaction()
				_, err = c.rotateExternalSession(&compactRequest{rotate: true}, wslive.TriggerManual)
			})
			pending := rotationPending(err)
			if pending == nil {
				t.Fatalf("expected pooled rotation, got %v", err)
			}
			timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
			defer timer.Stop()
			select {
			case <-pool.called:
			case <-timer.C:
				t.Fatal("summary pool was not entered")
			}
			// The entered pool is deliberately held: the old process is still live.
			assertDiscardPresent(t, f.nativePath(f.source))
			if mode == "late ID" {
				f.backend.latest().events <- Event{SessionID: f.session}
				wstestutil.Wait(t, "old process late native ID", func() (bool, string) {
					rec := c.record()
					return rec.SessionID == f.session, rec.SessionID
				})
			}
			switch mode {
			case "failed completion":
				f.backend.mu.Lock()
				f.backend.failAuditErr = errors.New("pooled audit failure")
				f.backend.mu.Unlock()
			case "aborted":
				c.do(func() { c.cancelSummaryRotation(context.Canceled) })
			case "superseded":
				c.do(func() { c.cancelSummaryRotation(errSummarySuperseded) })
			}
			close(pool.release)
			wstestutil.WaitSignal(t, "pooled rotation completion", pending.done)
			wantDiscard := mode == "success" || mode == "late ID"
			if (pending.err == nil) != wantDiscard {
				t.Fatalf("completion=%v want discard=%v", pending.err, wantDiscard)
			}
			f.runner.Close()
			if wantDiscard {
				assertDiscardMissing(t, f.nativePath(f.source))
			} else {
				assertDiscardPresent(t, f.nativePath(f.source))
			}
		})
	}
}

func TestCompactionNativeDiscardKeepsWerkschaftData(t *testing.T) {
	t.Parallel()
	// Isolate the discard after commit: ordinary compaction may append to the
	// ring and update its agent record, but the discard itself must change neither.
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprint("sqlite=", sqlite), func(t *testing.T) {
			r, _, old, nativePath := lifecycleFixture(t)
			store, snap := openCutoverTestMeta(t, r.opts.Dir)
			if sqlite {
				r.SetMeta(store, snap)
			}
			rec := old
			rec.Lead, rec.SessionID = true, "replacement-session"
			dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
			if err := r.persistAgentRecord(dir, rec); err != nil {
				t.Fatal(err)
			}
			if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(rec, r.opts.Now())); err != nil {
				t.Fatal(err)
			}
			if err := wslive.AppendRing(filepath.Join(dir, "ring"), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "retained history"}}); err != nil {
				t.Fatal(err)
			}
			before := snapshotDiscardSession(t, dir)
			rowsBefore, err := store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			r.discardRotatedNativeSession(old.ReplyID, old.Backend, old.SessionID, old.AccountSlotID)
			r.wg.Wait() // This runner has no loops; joins exactly the scheduled discard.
			assertDiscardMissing(t, nativePath)
			if after := snapshotDiscardSession(t, dir); !reflect.DeepEqual(before, after) {
				t.Fatal("discard changed the session directory, registration, ring, or agent record")
			}
			rowsAfter, err := store.Load(context.Background())
			if err != nil || !reflect.DeepEqual(rowsBefore, rowsAfter) {
				t.Fatalf("discard changed wsmeta rows: %v", err)
			}
		})
	}
}

func snapshotDiscardSession(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			files[path] = "directory"
			return nil
		}
		raw, err := os.ReadFile(path)
		files[path] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestCompactionNativeDiscardShutdownAndCapabilityGuards(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"closing", "unsupported", "no managed root"} {
		t.Run(mode, func(t *testing.T) {
			r, b, rec, path := lifecycleFixture(t)
			switch mode {
			case "closing":
				r.Close()
			case "unsupported":
				rec.Backend = "unsupported"
			case "no managed root":
				r.opts.Dir = ""
			}
			r.discardRotatedNativeSession(rec.ReplyID, rec.Backend, rec.SessionID, rec.AccountSlotID)
			r.wg.Wait()
			if b.count() != 0 {
				t.Fatal("guard scheduled backend deletion")
			}
			assertDiscardPresent(t, path)
		})
	}
}

func TestNativeDiscardMigration2bSharedOtherSlotKeepsEveryCopy(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendClaude, BackendCodex} {
		for _, mode := range []string{"live", "parked", "within grace", "startup", "dead binding"} {
			t.Run(harness+"/"+mode, func(t *testing.T) {
				f := newNativeDiscardMigrationFixture(t, harness)
				f.backend.failResumeStart = true
				rec := Record{ReplyID: "shared-other-slot", Backend: harness, AccountSlotID: "slot-b", SessionID: f.session,
					Lead: true, ClosedAt: f.runner.opts.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}
				f.runner.mu.Lock()
				switch mode {
				case "live":
					f.runner.convs[rec.ReplyID] = &conv{rec: rec}
				case "startup":
					f.runner.nativeDiscardStartup = append(f.runner.nativeDiscardStartup, rec)
				case "dead binding":
					f.runner.rememberDeadOccupancyLocked(deadBindingOccupancy{rec: rec})
				default:
					f.runner.storeClosedLocked(rec, closedState(rec))
					if mode == "parked" {
						if f.runner.parked == nil {
							f.runner.parked = map[string]bool{}
						}
						f.runner.parked[rec.ReplyID] = true
					}
				}
				f.runner.mu.Unlock()
				result, err := f.runner.SwitchConversationAccountSlotNow(f.id, "slot-b")
				if err != nil || result.Mode != "rotated_2b" {
					t.Fatalf("2b switch=(%+v, %v)", result, err)
				}
				f.runner.Close()
				f.assertSourceAndTarget(t, true, true)
			})
		}
	}
}
