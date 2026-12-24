package wsagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestPhase3ClaudeSlotEnvIsolationAndLeadPlugins(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	workDir := t.TempDir()
	defaultClaudeDir := filepath.Join(home, ".claude")
	slotClaudeDir := filepath.Join(t.TempDir(), "slots", "claude", "work")
	if err := os.MkdirAll(defaultClaudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(slotClaudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Put a plugin entry in default ~/.claude and a distinct one in the isolated slot dir.
	if err := os.WriteFile(filepath.Join(defaultClaudeDir, "settings.json"), []byte(`{"enabledPlugins":{"ws@default":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slotClaudeDir, "settings.json"), []byte(`{"enabledPlugins":{"ws@slot":true,"other@slot":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	baseEnv := []string{
		"HOME=" + home,
		"USERPROFILE=" + home,
		"CLAUDE_SESSION_ID=parent-leak",
		"CLAUDE_CONFIG_DIR=" + defaultClaudeDir,
		"PATH=/usr/bin:/bin",
	}

	// Lead env with AccountConfigDir binds CLAUDE_CONFIG_DIR to the isolated slot
	// while still stripping parent CLAUDE* vars.
	leadSpec := StartSpec{
		Dir:              workDir,
		Env:              baseEnv,
		AccountConfigDir: slotClaudeDir,
		Lead:             &LeadSpec{},
	}
	envMap := map[string]string{}
	for _, kv := range claudeLeadEnv(leadSpec) {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	if envMap["CLAUDE_CONFIG_DIR"] != filepath.Clean(slotClaudeDir) {
		t.Fatalf("claudeLeadEnv CLAUDE_CONFIG_DIR = %q, want %q", envMap["CLAUDE_CONFIG_DIR"], filepath.Clean(slotClaudeDir))
	}
	if _, leaked := envMap["CLAUDE_SESSION_ID"]; leaked {
		t.Fatal("claudeLeadEnv leaked parent CLAUDE_SESSION_ID")
	}

	// claudeLeadEnabledPlugins reads the isolated slot's settings.json, not ~/.claude.
	enabled, err := claudeLeadEnabledPlugins(leadSpec)
	if err != nil {
		t.Fatalf("claudeLeadEnabledPlugins: %v", err)
	}
	if !enabled["ws@slot"] || !enabled["other@slot"] || enabled["ws@default"] {
		t.Fatalf("claudeLeadEnabledPlugins(slot) = %v, want slot plugins only", enabled)
	}

	// Empty AccountConfigDir keeps inherited/default behavior untouched.
	workerEnv := claudeApplyAccountConfigDir(claudeWorkerEnv(baseEnv), "")
	workerMap := map[string]string{}
	for _, kv := range workerEnv {
		if k, v, ok := strings.Cut(kv, "="); ok {
			workerMap[k] = v
		}
	}
	if workerMap["CLAUDE_CONFIG_DIR"] != defaultClaudeDir {
		t.Fatalf("default worker CLAUDE_CONFIG_DIR = %q, want %q", workerMap["CLAUDE_CONFIG_DIR"], defaultClaudeDir)
	}
	slotWorkerEnv := claudeApplyAccountConfigDir(claudeWorkerEnv(baseEnv), slotClaudeDir)
	slotWorkerMap := map[string]string{}
	for _, kv := range slotWorkerEnv {
		if k, v, ok := strings.Cut(kv, "="); ok {
			slotWorkerMap[k] = v
		}
	}
	if slotWorkerMap["CLAUDE_CONFIG_DIR"] != filepath.Clean(slotClaudeDir) {
		t.Fatalf("slot worker CLAUDE_CONFIG_DIR = %q, want %q", slotWorkerMap["CLAUDE_CONFIG_DIR"], filepath.Clean(slotClaudeDir))
	}
}

func TestPhase3ClaudeSlotPreflightTranscriptMigrationAnd2aRejection(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	// Missing credentials fails preflight without leaking paths/tokens.
	if err := claudeSlotAuthPreflight(dstDir); err == nil || err.Error() != "claude_slot_unauthenticated" {
		t.Fatalf("missing creds preflight = %v, want claude_slot_unauthenticated", err)
	}
	// Corrupt credentials fails preflight.
	if err := os.WriteFile(filepath.Join(dstDir, ".credentials.json"), []byte(`{bad`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := claudeSlotAuthPreflight(dstDir); err == nil || err.Error() != "claude_slot_auth_corrupt" {
		t.Fatalf("corrupt creds preflight = %v, want claude_slot_auth_corrupt", err)
	}
	// Empty tokens fails preflight.
	if err := os.WriteFile(filepath.Join(dstDir, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":""}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := claudeSlotAuthPreflight(dstDir); err == nil || err.Error() != "claude_slot_unauthenticated" {
		t.Fatalf("empty tokens preflight = %v, want claude_slot_unauthenticated", err)
	}
	// Valid credentials passes preflight.
	if err := os.WriteFile(filepath.Join(dstDir, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"secret-b-tok"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := claudeSlotAuthPreflight(dstDir); err != nil {
		t.Fatalf("valid creds preflight = %v", err)
	}

	// Seed source with auth files, settings, and one project transcript.
	if err := os.WriteFile(filepath.Join(srcDir, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"secret-a-tok"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"a@example.test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "settings.json"), []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	srcTranscript := filepath.Join(srcDir, "projects", "-work-repo", "sess-claude-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(srcTranscript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcTranscript, []byte("{\"type\":\"user\",\"text\":\"hello\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := copyClaudeTranscript(srcDir, dstDir, "sess-claude-1"); err != nil {
		t.Fatalf("copyClaudeTranscript: %v", err)
	}
	dstTranscript := filepath.Join(dstDir, "projects", "-work-repo", "sess-claude-1.jsonl")
	gotTranscript, err := os.ReadFile(dstTranscript)
	if err != nil || !strings.Contains(string(gotTranscript), "hello") {
		t.Fatalf("migrated transcript = %q, err=%v", string(gotTranscript), err)
	}
	// Verify auth/settings files were NEVER copied or overwritten.
	dstCreds, err := os.ReadFile(filepath.Join(dstDir, ".credentials.json"))
	if err != nil || !strings.Contains(string(dstCreds), "secret-b-tok") || strings.Contains(string(dstCreds), "secret-a-tok") {
		t.Fatalf("dst .credentials.json overwritten: %q %v", string(dstCreds), err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf(".claude.json must not be copied, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir, "settings.json")); !os.IsNotExist(err) {
		t.Fatalf("settings.json must not be copied, stat err=%v", err)
	}

	// 2a turn rejection classifier.
	for _, reject := range []string{
		"HTTP 401 unauthorized",
		"403 forbidden: account mismatch",
		"authentication_error: invalid token",
		"Please run /login",
		"No conversation found for session",
	} {
		if !isClaude2aTurnRejection(errors.New(reject)) {
			t.Fatalf("expected 2a rejection for %q", reject)
		}
	}
	for _, keep := range []string{
		"rate limit exceeded, retry in 10s",
		"context deadline exceeded",
		"connection reset by peer",
	} {
		if isClaude2aTurnRejection(errors.New(keep)) {
			t.Fatalf("unexpected 2a rejection for transient error %q", keep)
		}
	}
}

type claudeSlotTestBackend struct {
	wsCompactBackend
	checks          atomic.Int32
	migrations      atomic.Int32
	failResumeStart bool
	onStart         func(spec StartSpec) (Process, error)
}

func (*claudeSlotTestBackend) strictSlotAdmission() bool {
	return ClaudeBackend{}.strictSlotAdmission()
}

func (b *claudeSlotTestBackend) slotTargetAuthPreflight(rec Record, target, dir string) error {
	b.checks.Add(1)
	return ClaudeBackend{}.slotTargetAuthPreflight(rec, target, dir)
}

func (b *claudeSlotTestBackend) slotAuthPreflight(configDir string) error {
	return claudeSlotAuthPreflight(configDir)
}

func (b *claudeSlotTestBackend) migrateSlotSession(srcConfigDir, dstConfigDir, sessionID string) error {
	b.migrations.Add(1)
	return copyClaudeTranscript(srcConfigDir, dstConfigDir, sessionID)
}

func (b *claudeSlotTestBackend) isSlot2aTurnRejection(err error) bool {
	return isClaude2aTurnRejection(err)
}

func (b *claudeSlotTestBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	b.mu.Lock()
	failResume := b.failResumeStart
	onStart := b.onStart
	b.mu.Unlock()
	if onStart != nil {
		return onStart(spec)
	}
	if failResume && spec.SessionID != "" {
		b.mu.Lock()
		b.starts = append(b.starts, spec)
		b.mu.Unlock()
		return nil, errors.New("claude --resume rejected")
	}
	return b.wsCompactBackend.Start(ctx, spec)
}

func newClaudeSlotTestRunner(t *testing.T, root, leadMode string, regSlots *wscred.AccountSlotRegistry, explicitHome string, b *claudeSlotTestBackend) (*Runner, string) {
	t.Helper()
	cfgOpts := wsconfig.Options{RepoRoot: root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	if leadMode != "" {
		r := wsconfig.NewResolver(cfgOpts, nil, nil, nil)
		if err := r.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, leadMode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		if err := r.Set("compaction.lead_advisory."+BackendClaude, "60%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		if err := r.Set("compaction.lead_hard."+BackendClaude, "80%", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	NotifyCompactionConfigChanged()

	claudeReg := BuiltinBackendRegistrations()[BackendClaude]
	claudeReg.Backend = b
	restoreFn := func(_, _, wsKey string, cause RestoreCause, _ []AgentChild) (string, error) {
		return fmt.Sprintf("## Hosted Session Restore\nkey=%s cause=%s\n", wsKey, cause), nil
	}
	runner := NewRunner(Options{
		Dir:           t.TempDir(),
		Config:        cfgOpts,
		Keys:          &fakeKeys{},
		LeadKeys:      &fakeLeadKeys{},
		Holders:       newFakeHolders(t),
		WSMCP:         func(string) (MCPCommand, error) { return MCPCommand{Command: "ws-mcp"}, nil },
		Log:           io.Discard,
		RestoreBundle: restoreFn,
		AccountSlots:  regSlots,
		ExplicitHome:  explicitHome,
		Backends: map[string]BackendRegistration{
			BackendClaude: claudeReg,
		},
	})
	runner.Start(nil)
	t.Cleanup(runner.Close)

	st, err := runner.CreateLead(BackendClaude, root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return runner, st.ID
}

func TestPhase3Claude2aSuccess2bFallbackAndQueuedColdRestart(t *testing.T) {
	seedSession := func(t *testing.T) (*Runner, *claudeSlotTestBackend, string, string, string) {
		t.Helper()
		root := t.TempDir()
		home := t.TempDir()
		defaultClaude := filepath.Join(home, ".claude")
		slotBDir := filepath.Join(t.TempDir(), "claude-slot-b")
		writeTestClaudeTranscript(t, defaultClaude, "claude-sid-1")
		writeTestClaudeAuth(t, defaultClaude, "tok-default")
		writeTestClaudeAuth(t, slotBDir, "tok-b")
		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendClaude, Label: "Slot B", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		b := &claudeSlotTestBackend{}
		runner, id := newClaudeSlotTestRunner(t, root, wsconfig.CompactionModeNative, reg, home, b)
		settleWarmTurn(t, runner, &b.wsCompactBackend, id, "claude-sid-1")
		return runner, b, id, defaultClaude, slotBDir
	}

	t.Run("2a_success_migrates_transcript_and_resumes_on_slot_b", func(t *testing.T) {
		runner, b, id, _, slotBDir := seedSession(t)
		orig := runner.conv(id).record()
		res, err := runner.SwitchConversationAccountSlotNow(id, "slot-b")
		if err != nil {
			t.Fatalf("SwitchConversationAccountSlotNow: %v", err)
		}
		if got := b.checks.Load(); got != 1 {
			t.Fatalf("2a checked credentials %d times, want once", got)
		}
		if res.Mode != "restarted_2a" {
			t.Fatalf("mode = %q, want restarted_2a", res.Mode)
		}
		starts, _, _ := b.snapshot()
		if len(starts) != 2 || starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "claude-sid-1" {
			t.Fatalf("2a start spec = %+v", starts)
		}
		if _, err := os.Stat(filepath.Join(slotBDir, "projects", "-repo", "claude-sid-1.jsonl")); err != nil {
			t.Fatalf("expected migrated transcript in slot B: %v", err)
		}
		after := runner.conv(id).record()
		if after.ReplyID != orig.ReplyID || after.WSKey != orig.WSKey || after.AccountSlotID != "slot-b" {
			t.Fatalf("identity changed across 2a switch: before=%+v after=%+v", orig, after)
		}
	})

	for _, failure := range []string{"migration", "resume"} {
		t.Run("authenticated_2b_after_"+failure+"_failure", func(t *testing.T) {
			runner, b, id, src, dst := seedSession(t)
			orig := runner.conv(id).record()
			wantStarts := 2
			if failure == "migration" {
				if err := os.Remove(filepath.Join(src, "projects", "-repo", orig.SessionID+".jsonl")); err != nil {
					t.Fatal(err)
				}
			} else {
				b.mu.Lock()
				b.failResumeStart = true
				b.mu.Unlock()
				wantStarts++
			}
			res, err := runner.SwitchConversationAccountSlotNow(id, "slot-b")
			if err != nil || res.Mode != "rotated_2b" {
				t.Fatalf("switch mode = %q, err = %v", res.Mode, err)
			}
			starts, _, _ := b.snapshot()
			if len(starts) != wantStarts || starts[wantStarts-1].AccountConfigDir != dst || starts[wantStarts-1].SessionID != "" {
				t.Fatalf("expected fresh slot-b session after %s failure, starts=%d", failure, len(starts))
			}
			if failure == "resume" && (starts[1].SessionID != orig.SessionID || starts[1].AccountConfigDir != dst) {
				t.Fatal("missing attempt to resume the migrated session")
			}
			if b.checks.Load() != 1 || b.migrations.Load() != 1 {
				t.Fatalf("checks = %d, migrations = %d, want one each", b.checks.Load(), b.migrations.Load())
			}
			after := runner.conv(id).record()
			if after.ReplyID != orig.ReplyID || after.WSKey != orig.WSKey || after.AccountSlotID != "slot-b" || after.PendingAccountSlotID != "" {
				t.Fatal("2b rotation lost conversation identity or failed to commit the target")
			}
		})
	}

	for _, rejection := range []string{"HTTP 401 authentication_error: account mismatch", "OAuth session expired"} {
		t.Run("2b_fallback_on_post_resume_turn_rejection_"+rejection, func(t *testing.T) {
			runner, b, id, _, slotBDir := seedSession(t)
			orig := runner.conv(id).record()
			res, err := runner.SwitchConversationAccountSlotNow(id, "slot-b")
			if err != nil || res.Mode != "restarted_2a" {
				t.Fatalf("initial 2a switch = %+v, err=%v", res, err)
			}
			if _, err := runner.Send(id, "turn after cross-account resume"); err != nil {
				t.Fatal(err)
			}
			waitWSCompact(t, "post-resume turn delivered", func() bool {
				p := b.latest()
				if p == nil {
					return false
				}
				sends, _ := p.sent()
				return len(sends) == 1
			})
			p2 := b.latest()
			p2.events <- Event{TurnStart: true}
			wantWake := time.Now().Add(-3 * time.Minute).UnixMilli()
			runner.conv(id).do(func() {
				_ = runner.conv(id).update(func(rec *Record) {
					rec.TurnOpen = true
					rec.TurnStartedAt = wantWake
					rec.LastTurnStartedAt = wantWake
				})
			})
			p2.events <- Event{TurnEnd: true, TurnError: rejection}

			waitWSCompact(t, "automatic 2a->2b fallback continuation", func() bool {
				starts, _, procs := b.snapshot()
				if len(starts) != 3 {
					return false
				}
				sends, _ := procs[2].sent()
				return len(sends) == 1
			})
			starts, _, _ := b.snapshot()
			if starts[2].AccountConfigDir != slotBDir || starts[2].SessionID != "" {
				t.Fatalf("fallback 2b start = %+v, want slot B fresh session", starts[2])
			}
			after := runner.conv(id).record()
			if after.ReplyID != orig.ReplyID || after.WSKey != orig.WSKey || after.AccountSlotID != "slot-b" {
				t.Fatalf("identity changed across post-resume 2b fallback: before=%+v after=%+v", orig, after)
			}
			if after.TurnStartedAt != wantWake || after.LastTurnStartedAt != wantWake {
				t.Fatalf("2b fallback overwrote wakeup boundary: got TurnStartedAt=%d LastTurnStartedAt=%d, want %d", after.TurnStartedAt, after.LastTurnStartedAt, wantWake)
			}
		})
	}

	t.Run("queued_pending_slot_defers_midturn_autocompact_and_cold_restarts_on_turn_end_and_clear", func(t *testing.T) {
		runner, b, id, _, slotBDir := seedSession(t)
		if _, err := runner.Send(id, "long turn"); err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "second turn sent", func() bool {
			sends, _ := b.latest().sent()
			return len(sends) == 2
		})
		p1 := b.latest()
		p1.events <- Event{TurnStart: true}
		waitWSCompact(t, "in-turn state", func() bool {
			c := runner.conv(id)
			var active bool
			c.do(func() { active = c.turn })
			return active
		})

		// Queue slot-b while turn is in flight, then emit Claude's internal mid-turn
		// native auto-compaction (CompactStart -> CompactEnd) BEFORE TurnEnd.
		if _, err := runner.QueueConversationAccountSlot(id, "slot-b"); err != nil {
			t.Fatal(err)
		}
		p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart, Trigger: wslive.TriggerAuto}}
		p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: wslive.TriggerAuto}}
		c := runner.conv(id)
		waitWSCompact(t, "native compaction deferred the pending switch", func() bool {
			var deferred bool
			c.do(func() { deferred = c.turn && c.accountSlotBoundaryPending && c.proc == p1 })
			return deferred
		})
		if starts, _, _ := b.snapshot(); len(starts) != 1 {
			t.Fatalf("mid-turn native auto-compaction tore down process early: starts=%d", len(starts))
		}

		// Finish the turn; deferred cold-restart must fire at endTurn -> compactIdle()!
		p1.events <- Event{TurnEnd: true}
		waitWSCompact(t, "deferred cold-restart after turn end", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 2
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "" {
			t.Fatalf("deferred cold-restart spec = %+v, want slot B fresh session", starts[1])
		}
		waitWSCompact(t, "record after deferred cold-restart", func() bool {
			rec := c.record()
			return rec.AccountSlotID == "slot-b" && rec.PendingAccountSlotID == ""
		})

		// Now queue back to default and verify /clear in kickInput forces cold-restart.
		if _, err := runner.QueueConversationAccountSlot(id, wscred.DefaultAccountSlotID); err != nil {
			t.Fatal(err)
		}
		if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "clear"}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		c.signalInbox()
		waitWSCompact(t, "claude /clear cold-restart to default", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 3
		})
		waitWSCompact(t, "record after /clear", func() bool {
			rec := c.record()
			return rec.AccountSlotID == "" && rec.PendingAccountSlotID == ""
		})
	})
}

func TestPhase3ClaudeSwitchVetoPreservesSession(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	for _, current := range []string{"default", "slot-next"} {
		for _, live := range []bool{false, true} {
			t.Run(fmt.Sprintf("from_%s/live=%t", current, live), func(t *testing.T) {
				reg, named := compactionSlotRegistry(t, BackendClaude)
				root, home := t.TempDir(), t.TempDir()
				src, dst, target := filepath.Join(home, ".claude"), named, "slot-next"
				if current == "slot-next" {
					src, dst, target = named, src, "default"
				}
				writeTestClaudeAuth(t, src, "source-token")
				writeTestClaudeTranscript(t, src, "source-session")
				writeExpiredClaudeAuth(t, dst)
				queued := t.TempDir()
				writeTestClaudeAuth(t, queued, "pending-token")
				if _, err := reg.AddSlot(wscred.AccountSlot{Harness: BackendClaude, ID: "queued", ConfigDir: queued}); err != nil {
					t.Fatal(err)
				}
				rev, _, err := reg.SetActiveWithRevision(BackendClaude, current)
				if err != nil {
					t.Fatal(err)
				}
				b := &claudeSlotTestBackend{}
				r, id := newClaudeSlotTestRunner(t, root, wsconfig.CompactionModeNative, reg, home, b)
				if live {
					settleWarmTurn(t, r, &b.wsCompactBackend, id, "source-session")
				}
				if _, err := r.QueueConversationAccountSlot(id, "queued"); err != nil {
					t.Fatal(err)
				}
				c := r.conv(id)
				assertRevisionFailoverSlot(t, c, current, "queued", rev)
				before := c.record()
				proc := b.latest()
				checks := b.checks.Load()
				_, order, _ := b.snapshot()
				var cursor slotCursor
				c.do(func() { cursor = c.harnessSlotCursor })
				// Give Switch Now a newer cursor that must remain unconsumed on refusal.
				if err := reg.SetActive(BackendClaude, target); err != nil {
					t.Fatal(err)
				}
				_, err = r.SwitchConversationAccountSlotNow(id, target)
				requireClaudeSlotError(t, err, "claude_slot_unauthenticated")
				assertRevisionFailoverSlot(t, c, current, "queued", rev)
				c.doT(t, func(failf func(string, ...any)) {
					if c.harnessSlotCursor != cursor || c.compactCommand || c.summaryPending != nil || c.cmpActive {
						failf("refused switch advanced cursor or entered rotation")
					}
				})
				after := c.record()
				if after.ReplyID != before.ReplyID || after.WSKey != before.WSKey || after.SessionID != before.SessionID ||
					after.SessionFile != before.SessionFile || after.HolderID != before.HolderID || after.PendingCompaction != nil {
					t.Fatal("refused switch changed session identity or staged compaction")
				}
				if _, got, _ := b.snapshot(); !slices.Equal(got, order) || b.latest() != proc || (proc != nil && retiredHolderClosed(proc)) {
					t.Fatalf("refused switch changed process lifecycle: %v -> %v", order, got)
				}
				if b.checks.Load() != checks+1 || b.migrations.Load() != 0 {
					t.Fatal("expected a single admission check before any migration")
				}
				if _, err := os.Stat(filepath.Join(dst, "projects", "-repo", "source-session.jsonl")); !os.IsNotExist(err) {
					t.Fatalf("unexpected target transcript: %v", err)
				}
			})
		}
	}
}
