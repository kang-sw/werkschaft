package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// nativeDiscardMigrationBackend wraps the compact fake process while exposing
// both slot-continuity implementations. Keeping the backend switch here makes
// these tests exercise the same migration and discard path for Claude and Codex.
type nativeDiscardMigrationBackend struct {
	wsCompactBackend
	harness         string
	failResumeStart bool
	failFreshStart  bool
	rejectTurn      bool
	discardErr      error
}

func (b *nativeDiscardMigrationBackend) slotAuthPreflight(configDir string) error {
	switch b.harness {
	case BackendClaude:
		return claudeSlotAuthPreflight(configDir)
	case BackendCodex:
		return codexSlotAuthPreflight(configDir)
	default:
		return errors.New("unsupported migration fixture harness")
	}
}

func (b *nativeDiscardMigrationBackend) migrateSlotSession(src, dst, sessionID string) error {
	switch b.harness {
	case BackendClaude:
		return copyClaudeTranscript(src, dst, sessionID)
	case BackendCodex:
		return copyCodexRollout(src, dst, sessionID)
	default:
		return errors.New("unsupported migration fixture harness")
	}
}

func (b *nativeDiscardMigrationBackend) isSlot2aTurnRejection(err error) bool {
	if b.harness == BackendClaude {
		return isClaude2aTurnRejection(err)
	}
	return isCodex2aTurnRejection(err)
}

func (b *nativeDiscardMigrationBackend) DiscardNativeSession(ctx context.Context, spec DiscardSpec) error {
	if b.discardErr != nil {
		return b.discardErr
	}
	if b.harness == BackendClaude {
		return (ClaudeBackend{}).DiscardNativeSession(ctx, spec)
	}
	return (CodexBackend{}).DiscardNativeSession(ctx, spec)
}

func (b *nativeDiscardMigrationBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	b.mu.Lock()
	failResume, failFresh, rejectTurn := b.failResumeStart, b.failFreshStart, b.rejectTurn
	b.mu.Unlock()
	if (failResume && spec.SessionID != "") || (failFresh && spec.SessionID == "") {
		b.mu.Lock()
		b.starts = append(b.starts, spec)
		b.mu.Unlock()
		return nil, errors.New("simulated migration start failure")
	}
	p, err := b.wsCompactBackend.Start(ctx, spec)
	if err != nil || !rejectTurn || spec.SessionID == "" {
		return p, err
	}
	rejectErr := error(errors.New("account mismatch"))
	if b.harness == BackendCodex {
		rejectErr = &CodexRPCError{Code: 401, HasCode: true, Info: "account_mismatch", Message: "session belongs to another account"}
	}
	return &nativeDiscardRejectProc{
		wsCompactProc: p.(*wsCompactProc),
		err:           rejectErr,
	}, nil
}

type nativeDiscardRejectProc struct {
	*wsCompactProc
	err error
}

func (p *nativeDiscardRejectProc) Send(string) error { return p.err }

type nativeDiscardMigrationFixture struct {
	runner  *Runner
	backend *nativeDiscardMigrationBackend
	id      string
	session string
	source  string
	target  string
	harness string
	log     *logBuffer
}

func newNativeDiscardMigrationFixture(t *testing.T, harness string, extra ...func(*Options)) *nativeDiscardMigrationFixture {
	t.Helper()
	workspace := t.TempDir()
	runnerRoot := t.TempDir()
	source := filepath.Join(runnerRoot, "slots", harness, "slot-a")
	target := filepath.Join(runnerRoot, "slots", harness, "slot-b")
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	sessionID := "native-migration-session"
	switch harness {
	case BackendClaude:
		writeTestClaudeAuth(t, source, "source-token")
		writeTestClaudeAuth(t, target, "target-token")
		writeTestClaudeTranscript(t, source, sessionID)
	case BackendCodex:
		writeTestCodexAuth(t, source, "source-token")
		writeTestCodexAuth(t, target, "target-token")
		writeTestCodexRollout(t, source, sessionID)
	default:
		t.Fatalf("unsupported fixture harness %q", harness)
	}

	reg := wscred.NewAccountSlotRegistry(filepath.Join(runnerRoot, "account-slots.json"))
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: harness, Label: "A", ConfigDir: source}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: harness, Label: "B", ConfigDir: target}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetActive(harness, "slot-a"); err != nil {
		t.Fatal(err)
	}
	b := &nativeDiscardMigrationBackend{harness: harness}
	log := &logBuffer{}
	runner, _ := newMultiHarnessSlotRunner(t, workspace, reg, t.TempDir(), map[string]Backend{harness: b}, func(opts *Options) {
		opts.Dir = runnerRoot
		opts.Log = log
		for _, configure := range extra {
			configure(opts)
		}
	})
	st, err := runner.CreateLead(harness, workspace, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	settleWarmTurn(t, runner, &b.wsCompactBackend, st.ID, sessionID)
	return &nativeDiscardMigrationFixture{
		runner: runner, backend: b, id: st.ID, session: sessionID,
		source: source, target: target, harness: harness,
		log: log,
	}
}

func (f *nativeDiscardMigrationFixture) nativePath(home string) string {
	if f.harness == BackendClaude {
		return filepath.Join(home, "projects", "-repo", f.session+".jsonl")
	}
	return filepath.Join(home, "sessions", "2026", "11", "30", "rollout-2026-11-30-"+f.session+".jsonl")
}

func (f *nativeDiscardMigrationFixture) assertSourceAndTarget(t *testing.T, source, target bool) {
	t.Helper()
	asserted := func(path string, present bool) {
		_, err := os.Lstat(path)
		if present && err != nil {
			t.Errorf("expected %q to remain: %v", path, err)
		}
		if !present && !os.IsNotExist(err) {
			t.Errorf("expected %q to be removed, err=%v", path, err)
		}
	}
	asserted(f.nativePath(f.source), source)
	asserted(f.nativePath(f.target), target)
}

func TestNativeDiscardMigrationCommitted2aDeletesSourceKeepsTarget(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendClaude, BackendCodex} {
		t.Run(harness, func(t *testing.T) {
			f := newNativeDiscardMigrationFixture(t, harness)
			result, err := f.runner.SwitchConversationAccountSlotNow(f.id, "slot-b")
			if err != nil || result.Mode != "restarted_2a" {
				t.Fatalf("2a switch = (%+v, %v), want restarted_2a", result, err)
			}
			f.assertSourceAndTarget(t, false, true)
			if harness == BackendCodex {
				assertDiscardPresent(t, filepath.Join(f.source, "auth.json"))
			} else {
				assertDiscardPresent(t, filepath.Join(f.source, ".credentials.json"))
			}
		})
	}
}

func TestNativeDiscardMigrationFailedResumeAndPersistRetainCopies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(*nativeDiscardMigrationFixture)
	}{
		{name: "resume", setup: func(f *nativeDiscardMigrationFixture) {
			f.backend.failResumeStart = true
			f.backend.failFreshStart = true
		}},
		{name: "persist", setup: func(f *nativeDiscardMigrationFixture) {
			f.backend.failFreshStart = true
			f.runner.conv(f.id).do(func() {
				f.runner.conv(f.id).onPersistRecord = func(Record) error { return errors.New("persist failed") }
			})
		}},
	}
	for _, tc := range tests {
		for _, harness := range []string{BackendClaude, BackendCodex} {
			t.Run(fmt.Sprintf("%s/%s", tc.name, harness), func(t *testing.T) {
				f := newNativeDiscardMigrationFixture(t, harness)
				tc.setup(f)
				if _, err := f.runner.SwitchConversationAccountSlotNow(f.id, "slot-b"); err == nil {
					t.Fatal("failed migration unexpectedly succeeded")
				}
				f.assertSourceAndTarget(t, true, true)
			})
		}
	}
}

func TestNativeDiscardMigrationFailed2aResumeRetainsSource(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendClaude, BackendCodex} {
		t.Run(harness, func(t *testing.T) {
			f := newNativeDiscardMigrationFixture(t, harness)
			f.backend.failResumeStart = true
			c := f.runner.conv(f.id)
			var ok bool
			var err error
			c.do(func() { ok, err = c.trySlot2aSwitch(c.record(), "slot-b", slotCursor{}) })
			if ok || err == nil {
				t.Fatalf("failed 2a resume = (%v, %v)", ok, err)
			}
			f.assertSourceAndTarget(t, true, true)
		})
	}
}

func TestNativeDiscardMigration2bDeletesCopiesOnlyAfterSuccessfulRotation(t *testing.T) {
	t.Parallel()
	for _, fail := range []bool{false, true} {
		for _, harness := range []string{BackendClaude, BackendCodex} {
			name := "success"
			if fail {
				name = "failure"
			}
			t.Run(fmt.Sprintf("%s/%s", name, harness), func(t *testing.T) {
				f := newNativeDiscardMigrationFixture(t, harness)
				f.backend.failResumeStart = true
				f.backend.failFreshStart = fail
				_, err := f.runner.SwitchConversationAccountSlotNow(f.id, "slot-b")
				f.runner.Close() // Join the rotation's asynchronous discard before inspecting copies.
				if fail {
					if err == nil {
						t.Fatal("failed 2b rotation unexpectedly succeeded")
					}
					f.assertSourceAndTarget(t, true, true)
					return
				}
				if err != nil {
					t.Fatalf("2b fallback: %v", err)
				}
				f.assertSourceAndTarget(t, false, false)
			})
		}
	}
}

func TestNativeDiscardMigrationPendingStart2bCleansCopies(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendClaude, BackendCodex} {
		t.Run(harness, func(t *testing.T) {
			f := newNativeDiscardMigrationFixture(t, harness)
			f.backend.failResumeStart = true
			stopConvProcess(t, f.runner, f.id)
			if _, err := f.runner.QueueConversationAccountSlot(f.id, "slot-b"); err != nil {
				t.Fatal(err)
			}
			if _, err := f.runner.Send(f.id, "wake pending slot"); err != nil {
				t.Fatal(err)
			}
			waitWSCompact(t, "pending-start 2b", func() bool {
				var committed bool
				c := f.runner.conv(f.id)
				c.do(func() { committed = c.rec.SessionID != f.session && c.rec.AccountSlotID == "slot-b" })
				return committed
			})
			starts, _, _ := f.backend.snapshot()
			if starts[2].SessionID != "" || starts[2].AccountConfigDir != f.target {
				t.Fatalf("pending-start fallback = %+v", starts[2])
			}
			f.runner.Close()
			f.assertSourceAndTarget(t, false, false)
		})
	}
}

func TestNativeDiscardMigrationFallbackSlot2aTo2bCallbackCleansTargetCopy(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendClaude, BackendCodex} {
		t.Run(harness, func(t *testing.T) {
			f := newNativeDiscardMigrationFixture(t, harness)
			f.backend.rejectTurn = true
			if result, err := f.runner.SwitchConversationAccountSlotNow(f.id, "slot-b"); err != nil || result.Mode != "restarted_2a" {
				t.Fatalf("2a setup = (%+v, %v)", result, err)
			}
			f.assertSourceAndTarget(t, false, true)
			if _, err := f.runner.Send(f.id, "trigger rejected resumed turn"); err != nil {
				t.Fatal(err)
			}
			waitWSCompact(t, "fallbackSlot2aTo2b callback", func() bool {
				var committed bool
				c := f.runner.conv(f.id)
				c.do(func() { committed = c.rec.SessionID != f.session })
				return committed
			})
			f.runner.Close()
			f.assertSourceAndTarget(t, false, false)
		})
	}
}

func TestNativeDiscardMigrationSharedSourcePreserved(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendClaude, BackendCodex} {
		for _, mode := range []string{"open", "parked", "closed lead", "failed-stop child", "draining child"} {
			t.Run(harness+"/"+mode, func(t *testing.T) {
				f := newNativeDiscardMigrationFixture(t, harness)
				if mode == "open" {
					sibling, err := f.runner.CreateLead(harness, t.TempDir(), LeadOptions{})
					if err != nil {
						t.Fatal(err)
					}
					c := f.runner.conv(sibling.ID)
					c.do(func() { c.update(func(rec *Record) { rec.SessionID, rec.AccountSlotID = f.session, "slot-a" }) })
				} else {
					rec := Record{ReplyID: "protected", Backend: harness, AccountSlotID: "slot-a", SessionID: f.session,
						Lead: mode == "closed lead", ClosedAt: f.runner.opts.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}
					if mode == "parked" {
						rec.ClosedAt = ""
					}
					if mode == "failed-stop child" {
						rec.HolderID = "holder-alive"
					}
					f.runner.mu.Lock()
					f.runner.storeClosedLocked(rec, closedState(rec))
					if mode == "parked" {
						if f.runner.parked == nil {
							f.runner.parked = map[string]bool{}
						}
						f.runner.parked[rec.ReplyID] = true
					}
					if mode == "draining child" {
						f.runner.rememberDeadOccupancyLocked(deadBindingOccupancy{rec: rec})
					}
					f.runner.mu.Unlock()
				}
				result, err := f.runner.SwitchConversationAccountSlotNow(f.id, "slot-b")
				if err != nil || result.Mode != "restarted_2a" {
					t.Fatalf("shared switch=(%+v, %v)", result, err)
				}
				f.assertSourceAndTarget(t, true, true)
			})
		}
	}
}

func TestNativeDiscardMigrationUnmanagedSourcePreserved(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendClaude, BackendCodex} {
		t.Run(harness, func(t *testing.T) {
			f := newNativeDiscardMigrationFixture(t, harness)
			external := t.TempDir()
			if harness == BackendClaude {
				writeTestClaudeAuth(t, external, "external-token")
				writeTestClaudeTranscript(t, external, f.session)
			} else {
				writeTestCodexAuth(t, external, "external-token")
				writeTestCodexRollout(t, external, f.session)
			}
			if _, err := f.runner.opts.AccountSlots.AddSlot(wscred.AccountSlot{ID: "external", Harness: harness, Label: "External", ConfigDir: external}); err != nil {
				t.Fatal(err)
			}
			c := f.runner.conv(f.id)
			c.do(func() { c.update(func(rec *Record) { rec.AccountSlotID = "external" }) })
			if _, err := f.runner.SwitchConversationAccountSlotNow(f.id, "slot-b"); err != nil {
				t.Fatal(err)
			}
			assertDiscardPresent(t, f.nativePath(external))
			assertDiscardPresent(t, f.nativePath(f.target))
		})
	}
}

func TestNativeDiscardMigrationDiscardWarningDoesNotFailSwitch(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{BackendClaude, BackendCodex} {
		t.Run(harness, func(t *testing.T) {
			f := newNativeDiscardMigrationFixture(t, harness)
			f.backend.discardErr = errors.New("simulated discard warning")
			result, err := f.runner.SwitchConversationAccountSlotNow(f.id, "slot-b")
			if err != nil || result.Mode != "restarted_2a" {
				t.Fatalf("warning switch = (%+v, %v)", result, err)
			}
			f.assertSourceAndTarget(t, true, true)
			if log := f.log.String(); !strings.Contains(log, "cleanup warning") || !strings.Contains(log, "simulated discard warning") {
				t.Fatalf("missing discard warning: %s", log)
			}
		})
	}
}
