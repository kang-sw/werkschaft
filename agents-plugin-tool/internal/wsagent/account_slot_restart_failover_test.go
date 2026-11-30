package wsagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

type pirpcSlotTestBackend struct {
	wsCompactBackend
	failResumeStart bool
}

func (b *pirpcSlotTestBackend) slotAuthPreflight(configDir string) error {
	return pirpcSlotAuthPreflightForProvider(configDir, "")
}

func (b *pirpcSlotTestBackend) slotTargetAuthPreflight(rec Record, targetSlotID, configDir string) error {
	return PiRPCBackend{}.slotTargetAuthPreflight(rec, targetSlotID, configDir)
}

func (b *pirpcSlotTestBackend) migrateSlotSession(_, _, _ string) error {
	return nil
}

func (b *pirpcSlotTestBackend) isSlot2aTurnRejection(err error) bool {
	return isPiRPC2aTurnRejection(err)
}

func (b *pirpcSlotTestBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	b.mu.Lock()
	failResume := b.failResumeStart
	b.mu.Unlock()
	if failResume && spec.SessionID != "" {
		b.mu.Lock()
		b.starts = append(b.starts, spec)
		b.mu.Unlock()
		return nil, errors.New("pi-rpc resume rejected")
	}
	return b.wsCompactBackend.Start(ctx, spec)
}

func writeTestCodexAuth(t *testing.T, dir, tok string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"access_token":%q,"refresh_token":"ref"}}`, tok)
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTestCodexRollout(t *testing.T, dir, sid string) {
	t.Helper()
	p := filepath.Join(dir, "sessions", "2026", "11", "30", "rollout-2026-11-30-"+sid+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"type":"session_meta","id":"`+sid+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTestClaudeAuth(t *testing.T, dir, tok string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"refreshToken":"ref"}}`, tok)
	if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTestClaudeTranscript(t *testing.T, dir, sid string) {
	t.Helper()
	p := filepath.Join(dir, "projects", "-repo", sid+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"type":"user","text":"hello"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTestPiAuth(t *testing.T, dir, provider, key string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{%q:{"type":"api_key","key":%q}}`, provider, key)
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTestAgyAuth(t *testing.T, slotHome, tok string) {
	t.Helper()
	cliDir := wscred.AgyCLIDir(slotHome)
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"token":{"access_token":%q,"refresh_token":"ref"},"id_token_email":"user@example.com"}`, tok)
	if err := os.WriteFile(filepath.Join(cliDir, "antigravity-oauth-token"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newMultiHarnessSlotRunner(
	t *testing.T,
	root string,
	regSlots *wscred.AccountSlotRegistry,
	explicitHome string,
	backends map[string]Backend,
	extra func(*Options),
) (*Runner, wsconfig.Options) {
	t.Helper()
	cfgOpts := wsconfig.Options{RepoRoot: root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	NotifyCompactionConfigChanged()

	builtins := BuiltinBackendRegistrations()
	regs := map[string]BackendRegistration{}
	for name, b := range backends {
		reg := builtins[name]
		reg.Backend = b
		regs[name] = reg
	}
	opts := Options{
		Dir:          t.TempDir(),
		Config:       cfgOpts,
		Keys:         &fakeKeys{},
		LeadKeys:     &fakeLeadKeys{},
		Holders:      newFakeHolders(),
		WSMCP:        func(string) (MCPCommand, error) { return MCPCommand{Command: "ws-mcp"}, nil },
		Log:          io.Discard,
		AccountSlots: regSlots,
		ExplicitHome: explicitHome,
		Backends:     regs,
		RestoreBundle: func(_, _, wsKey string, cause RestoreCause, _ []AgentChild) (string, error) {
			return fmt.Sprintf("<ws-restore cause=%q>\nkey=%s\n</ws-restore>\n", cause, wsKey), nil
		},
	}
	if extra != nil {
		extra(&opts)
	}
	runner := NewRunner(opts)
	runner.Start(nil)
	t.Cleanup(runner.Close)
	return runner, cfgOpts
}

func settleWarmTurn(t *testing.T, runner *Runner, b *wsCompactBackend, id, sid string) {
	t.Helper()
	if _, err := runner.Send(id, "warm up"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "warm turn sent", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p := b.latest()
	if sid != "" {
		p.events <- Event{SessionID: sid}
	}
	p.events <- Event{TurnStart: true}
	p.events <- Event{TurnEnd: true}
	waitWSCompact(t, "warm turn settled", func() bool {
		c := runner.conv(id)
		if c == nil {
			return false
		}
		var ok bool
		c.do(func() { ok = !c.turn && (sid == "" || c.rec.SessionID == sid) })
		return ok
	})
}

func stopConvProcess(t *testing.T, runner *Runner, id string) {
	t.Helper()
	c := runner.conv(id)
	c.do(func() {
		c.stopProcess("")
	})
	waitWSCompact(t, "process stopped", func() bool {
		var nilProc bool
		c.do(func() { nilProc = c.proc == nil })
		return nilProc
	})
}

func TestProcessRestartAutoAppliesPendingAccountSlot(t *testing.T) {
	t.Run("codex_2a_on_proc_nil_wake", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		defaultCodex := filepath.Join(home, ".codex")
		writeTestCodexAuth(t, defaultCodex, "tok-def")
		writeTestCodexRollout(t, defaultCodex, "cx-sid-1")
		slotBDir := filepath.Join(t.TempDir(), "codex-slot-b")
		writeTestCodexAuth(t, slotBDir, "tok-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendCodex, Label: "B", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		b := &slotTestBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendCodex: b}, nil)
		st, err := runner.CreateLead(BackendCodex, root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, &b.wsCompactBackend, st.ID, "cx-sid-1")
		stopConvProcess(t, runner, st.ID)

		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-b"); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.Send(st.ID, "wake on new slot"); err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "codex woke on slot-b via 2a", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 2
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "cx-sid-1" {
			t.Fatalf("second start = %+v, want slotBDir with preserved SessionID", starts[1])
		}
		waitSlotRecord(t, runner, st.ID, "slot-b", "codex wake 2a")
		if _, err := os.Stat(filepath.Join(slotBDir, "sessions", "2026", "11", "30", "rollout-2026-11-30-cx-sid-1.jsonl")); err != nil {
			t.Fatalf("expected migrated codex rollout: %v", err)
		}
	})

	t.Run("codex_2a_resume_failure_falls_back_to_2b_on_wake", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		defaultCodex := filepath.Join(home, ".codex")
		writeTestCodexAuth(t, defaultCodex, "tok-def")
		writeTestCodexRollout(t, defaultCodex, "cx-sid-2")
		slotBDir := filepath.Join(t.TempDir(), "codex-slot-b")
		writeTestCodexAuth(t, slotBDir, "tok-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendCodex, Label: "B", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		b := &slotTestBackend{failResumeStart: true}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendCodex: b}, nil)
		st, err := runner.CreateLead(BackendCodex, root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, &b.wsCompactBackend, st.ID, "cx-sid-2")
		stopConvProcess(t, runner, st.ID)

		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-b"); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.Send(st.ID, "wake fallback"); err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "codex 2a failed and rotated 2b", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 3
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "cx-sid-2" {
			t.Fatalf("2a attempt = %+v", starts[1])
		}
		if starts[2].AccountConfigDir != slotBDir || starts[2].SessionID != "" {
			t.Fatalf("2b fallback start = %+v, want fresh session on slotBDir", starts[2])
		}
		waitSlotRecord(t, runner, st.ID, "slot-b", "codex wake 2b fallback")
	})

	t.Run("claude_2a_on_proc_nil_wake", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		defaultClaude := filepath.Join(home, ".claude")
		writeTestClaudeAuth(t, defaultClaude, "tok-def")
		writeTestClaudeTranscript(t, defaultClaude, "cl-sid-1")
		slotBDir := filepath.Join(t.TempDir(), "claude-slot-b")
		writeTestClaudeAuth(t, slotBDir, "tok-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendClaude, Label: "B", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		b := &claudeSlotTestBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendClaude: b}, nil)
		st, err := runner.CreateLead(BackendClaude, root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, &b.wsCompactBackend, st.ID, "cl-sid-1")
		stopConvProcess(t, runner, st.ID)

		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-b"); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.Send(st.ID, "wake claude"); err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "claude woke via 2a", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 2
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "cl-sid-1" {
			t.Fatalf("claude 2a start = %+v", starts[1])
		}
		waitSlotRecord(t, runner, st.ID, "slot-b", "claude wake 2a")
		if _, err := os.Stat(filepath.Join(slotBDir, "projects", "-repo", "cl-sid-1.jsonl")); err != nil {
			t.Fatalf("expected migrated claude transcript: %v", err)
		}
	})

	t.Run("pirpc_2a_on_proc_nil_wake_and_post_resume_2b_fallback", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		defaultPi := filepath.Join(home, ".pi", "agent")
		writeTestPiAuth(t, defaultPi, "anthropic", "sk-def")
		slotBDir := filepath.Join(t.TempDir(), "pi-slot-b")
		writeTestPiAuth(t, slotBDir, "anthropic", "sk-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendPiRPC, Label: "B", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		b := &pirpcSlotTestBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendPiRPC: b}, nil)
		st, err := runner.CreateLead(BackendPiRPC, root, LeadOptions{Model: "anthropic/claude-sonnet-4-6"})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, &b.wsCompactBackend, st.ID, "pi-sid-1")
		stopConvProcess(t, runner, st.ID)

		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-b"); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.Send(st.ID, "wake pi-rpc"); err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "pi-rpc woke via 2a", func() bool {
			p := b.latest()
			starts, _, _ := b.snapshot()
			if len(starts) != 2 || p == nil {
				return false
			}
			sends, _ := p.sent()
			return len(sends) == 1
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "pi-sid-1" {
			t.Fatalf("pi-rpc 2a start = %+v, want slotBDir with preserved pi-sid-1", starts[1])
		}
		waitSlotRecord(t, runner, st.ID, "slot-b", "pi-rpc wake 2a")

		// Reject the first post-resume turn with 401 invalid api key -> automatic 2a -> 2b fallback.
		p2 := b.latest()
		p2.events <- Event{TurnStart: true}
		p2.events <- Event{TurnEnd: true, TurnError: "HTTP 401 invalid api key"}
		waitWSCompact(t, "pi-rpc 2a->2b fallback", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 3
		})
		starts, _, _ = b.snapshot()
		if starts[2].AccountConfigDir != slotBDir || starts[2].SessionID != "" {
			t.Fatalf("pi-rpc 2b fallback = %+v, want fresh session on slotBDir", starts[2])
		}
	})

	t.Run("agy_2b_on_proc_nil_wake_preserves_ws_identity_and_delivers_restore", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		slotBDir := filepath.Join(t.TempDir(), "agy-slot-b")
		writeTestAgyAuth(t, slotBDir, "ya29.tok-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "Work", ConfigDir: slotBDir, Managed: true}); err != nil {
			t.Fatal(err)
		}
		b := &wsCompactBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, nil)
		st, err := runner.CreateLead(BackendAgy, root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		orig := runner.conv(st.ID).record()
		settleWarmTurn(t, runner, b, st.ID, "agy-sid-1")
		stopConvProcess(t, runner, st.ID)

		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-b"); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.Send(st.ID, "wake agy on slot-b"); err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "agy woke on slot-b via 2b", func() bool {
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				return false
			}
			sends, _ := b.latest().sent()
			return len(sends) == 1
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "" {
			t.Fatalf("agy 2b wake start = %+v, want slotBDir with fresh SessionID", starts[1])
		}
		sends, _ := b.latest().sent()
		if !strings.Contains(sends[0], "<ws-restore") || !strings.Contains(sends[0], "wake agy on slot-b") {
			t.Fatalf("expected <ws-restore> + user message in waking turn, got %q", sends[0])
		}
		after := runner.conv(st.ID).record()
		if after.ReplyID != orig.ReplyID || after.WSKey != orig.WSKey || after.AccountSlotID != "slot-b" || after.PendingAccountSlotID != "" {
			t.Fatalf("identity mismatch after agy 2b wake: before=%+v after=%+v", orig, after)
		}
	})

	t.Run("direct_commit_when_session_id_empty", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		slotBDir := filepath.Join(t.TempDir(), "agy-slot-b")
		writeTestAgyAuth(t, slotBDir, "ya29.tok-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "Work", ConfigDir: slotBDir, Managed: true}); err != nil {
			t.Fatal(err)
		}
		b := &wsCompactBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, nil)
		st, err := runner.CreateLead(BackendAgy, root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-b"); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.Send(st.ID, "first turn ever"); err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "first turn started on slot-b", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 1
		})
		starts, _, _ := b.snapshot()
		if starts[0].AccountConfigDir != slotBDir {
			t.Fatalf("first start config dir = %q, want %q", starts[0].AccountConfigDir, slotBDir)
		}
		waitSlotRecord(t, runner, st.ID, "slot-b", "direct commit with empty SessionID")
	})

	t.Run("clear_bypass_preserves_cold_restart_without_2a_copy", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		defaultCodex := filepath.Join(home, ".codex")
		writeTestCodexAuth(t, defaultCodex, "tok-def")
		writeTestCodexRollout(t, defaultCodex, "cx-clear-sid")
		slotBDir := filepath.Join(t.TempDir(), "codex-slot-b")
		writeTestCodexAuth(t, slotBDir, "tok-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendCodex, Label: "B", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		b := &slotTestBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendCodex: b}, nil)
		st, err := runner.CreateLead(BackendCodex, root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, &b.wsCompactBackend, st.ID, "cx-clear-sid")
		stopConvProcess(t, runner, st.ID)

		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-b"); err != nil {
			t.Fatal(err)
		}
		c := runner.conv(st.ID)
		if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "clear"}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		c.signalInbox()

		waitWSCompact(t, "/clear cold restart on slot-b", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 2
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "" {
			t.Fatalf("/clear start = %+v, want fresh session on slotBDir without 2a resume", starts[1])
		}
		if _, err := os.Stat(filepath.Join(slotBDir, "sessions")); !os.IsNotExist(err) {
			t.Fatalf("/clear should bypass 2a rollout copy, but sessions dir exists: %v", err)
		}
		waitSlotRecord(t, runner, st.ID, "slot-b", "/clear cold restart")
	})

	t.Run("unauthenticated_target_refused_on_restart_compact_and_clear", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		defaultAgyUnauth := filepath.Join(t.TempDir(), "agy-unauth")
		if err := os.MkdirAll(defaultAgyUnauth, 0o700); err != nil {
			t.Fatal(err)
		}

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "unauth", Harness: BackendAgy, Label: "Unauth", ConfigDir: defaultAgyUnauth, Managed: true}); err != nil {
			t.Fatal(err)
		}
		b := &wsCompactBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, nil)
		st, err := runner.CreateLead(BackendAgy, root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, b, st.ID, "agy-sid-keep")
		stopConvProcess(t, runner, st.ID)

		// Queue unauthenticated slot -> wake MUST stay on default slot!
		if _, err := runner.QueueConversationAccountSlot(st.ID, "unauth"); err != nil {
			t.Fatal(err)
		}
		if _, err := runner.Send(st.ID, "wake must stay on default"); err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "woke staying on default", func() bool {
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				return false
			}
			sends, _ := b.latest().sent()
			return len(sends) == 1
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != "" || starts[1].SessionID != "agy-sid-keep" {
			t.Fatalf("switched into unauthenticated slot on wake: %+v", starts[1])
		}
		rec := runner.conv(st.ID).record()
		if wscred.NormalizeAccountSlotID(rec.AccountSlotID) != wscred.DefaultAccountSlotID {
			t.Fatalf("AccountSlotID = %q, want default", rec.AccountSlotID)
		}
		p2 := b.latest()
		p2.events <- Event{TurnStart: true}
		p2.events <- Event{TurnEnd: true}
		waitWSCompact(t, "second turn idle", func() bool {
			var idle bool
			runner.conv(st.ID).do(func() { idle = !runner.conv(st.ID).turn })
			return idle
		})

		// Now trigger ws compaction: MUST also refuse switching to unauthenticated slot!
		wsKey := runner.conv(st.ID).record().WSKey
		if res := runner.CompactWithSummary(wsKey, "", nil, emptyWorkerSummary()); res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v", res)
		}
		waitWSCompact(t, "compaction stayed on default", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 3
		})
		starts, _, _ = b.snapshot()
		if starts[2].AccountConfigDir != "" {
			t.Fatalf("compaction switched into unauthenticated slot: %+v", starts[2])
		}
		if got := wscred.NormalizeAccountSlotID(runner.conv(st.ID).record().AccountSlotID); got != wscred.DefaultAccountSlotID {
			t.Fatalf("AccountSlotID after compaction = %q, want default", got)
		}

		// Also verify c.proc == nil + /clear with an unauthenticated pending slot
		// does not skip startProcess or switch into the unauthenticated slot.
		stopConvProcess(t, runner, st.ID)
		c := runner.conv(st.ID)
		if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "clear"}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		c.signalInbox()
		waitWSCompact(t, "/clear with unauth pending slot started on default", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 4
		})
		starts, _, _ = b.snapshot()
		if starts[3].AccountConfigDir != "" {
			t.Fatalf("/clear switched into unauthenticated slot: %+v", starts[3])
		}
		if got := wscred.NormalizeAccountSlotID(c.record().AccountSlotID); got != wscred.DefaultAccountSlotID {
			t.Fatalf("AccountSlotID after /clear with unauth pending = %q, want default", got)
		}
	})
}

func TestCompactionTimingCommitsPendingAccountSlotAllHarnesses(t *testing.T) {
	t.Run("agy_stage1_usage_limit_fallback_commits_pending_slot", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		slotBDir := filepath.Join(t.TempDir(), "agy-slot-b")
		writeTestAgyAuth(t, slotBDir, "ya29.tok-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "Work", ConfigDir: slotBDir, Managed: true}); err != nil {
			t.Fatal(err)
		}
		b := &wsCompactBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, nil)
		st, err := runner.CreateLead(BackendAgy, root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, b, st.ID, "agy-s1")

		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-b"); err != nil {
			t.Fatal(err)
		}
		c := runner.conv(st.ID)
		if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		c.signalInbox()

		// Stage 1 prompt arrives on old process; simulate Stage 1 hitting 429/usage limit.
		p1 := b.latest()
		waitWSCompact(t, "stage 1 prompt sent", func() bool {
			sends, _ := p1.sent()
			return len(sends) == 2
		})
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 quota exceeded"}}
		p1.events <- Event{TurnEnd: true, TurnError: "429 quota exceeded"}

		// Post-compaction/failover process MUST switch cleanly onto slot-b!
		waitWSCompact(t, "agy switched to slot-b", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) >= 2 && starts[len(starts)-1].AccountConfigDir == slotBDir
		})
		waitSlotRecord(t, runner, st.ID, "slot-b", "agy stage1 fallback slot commit")
	})

	t.Run("agy_proc_nil_slash_compact_commits_pending_slot", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		slotBDir := filepath.Join(t.TempDir(), "agy-slot-b")
		writeTestAgyAuth(t, slotBDir, "ya29.tok-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "Work", ConfigDir: slotBDir, Managed: true}); err != nil {
			t.Fatal(err)
		}
		b := &wsCompactBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, nil)
		st, err := runner.CreateLead(BackendAgy, root, LeadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, b, st.ID, "agy-s2")
		stopConvProcess(t, runner, st.ID)

		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-b"); err != nil {
			t.Fatal(err)
		}
		c := runner.conv(st.ID)
		if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		c.signalInbox()

		waitWSCompact(t, "agy proc==nil /compact rotated to slot-b", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 2
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "" {
			t.Fatalf("agy /compact start = %+v", starts[1])
		}
		waitSlotRecord(t, runner, st.ID, "slot-b", "agy proc==nil /compact")
	})

	t.Run("pirpc_autocompact_boundary_commits_pending_slot", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		defaultPi := filepath.Join(home, ".pi", "agent")
		writeTestPiAuth(t, defaultPi, "anthropic", "sk-def")
		slotBDir := filepath.Join(t.TempDir(), "pi-slot-b")
		writeTestPiAuth(t, slotBDir, "anthropic", "sk-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendPiRPC, Label: "B", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		b := &pirpcSlotTestBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendPiRPC: b}, nil)
		st, err := runner.CreateLead(BackendPiRPC, root, LeadOptions{Model: "anthropic/claude-sonnet-4-6"})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, &b.wsCompactBackend, st.ID, "pi-auto-1")

		if _, err := runner.Send(st.ID, "long turn"); err != nil {
			t.Fatal(err)
		}
		p1 := b.latest()
		waitWSCompact(t, "second turn sent", func() bool {
			sends, _ := p1.sent()
			return len(sends) == 2
		})
		p1.events <- Event{TurnStart: true}
		waitWSCompact(t, "turn open", func() bool {
			var active bool
			runner.conv(st.ID).do(func() { active = runner.conv(st.ID).turn })
			return active
		})
		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-b"); err != nil {
			t.Fatal(err)
		}
		p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart, Trigger: wslive.TriggerAuto}}
		p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: wslive.TriggerAuto}}
		p1.events <- Event{TurnEnd: true}

		waitWSCompact(t, "pi-rpc autocompact boundary committed slot-b", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 2
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "" {
			t.Fatalf("pi-rpc boundary start = %+v", starts[1])
		}
		waitSlotRecord(t, runner, st.ID, "slot-b", "pi-rpc autocompact boundary")
	})
}

func TestUsageLimitAutoFailoverAndPingPongGuard(t *testing.T) {
	t.Run("agy_lead_429_fails_over_2b_skips_unauth_and_exhausted_and_continues", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

		unauthDir := filepath.Join(t.TempDir(), "agy-unauth")
		if err := os.MkdirAll(unauthDir, 0o700); err != nil {
			t.Fatal(err)
		}
		exhaustedDir := filepath.Join(t.TempDir(), "agy-exhausted")
		writeTestAgyAuth(t, exhaustedDir, "ya29.tok-exhausted")
		healthyDir := filepath.Join(t.TempDir(), "agy-healthy")
		writeTestAgyAuth(t, healthyDir, "ya29.tok-healthy")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		for _, slot := range []wscred.AccountSlot{
			{ID: "slot-unauth", Harness: BackendAgy, Label: "Unauth", ConfigDir: unauthDir, Managed: true},
			{ID: "slot-exhausted", Harness: BackendAgy, Label: "Busy", ConfigDir: exhaustedDir, Managed: true},
			{ID: "slot-healthy", Harness: BackendAgy, Label: "Healthy", ConfigDir: healthyDir, Managed: true},
		} {
			if _, err := reg.AddSlot(slot); err != nil {
				t.Fatal(err)
			}
		}

		var logBuf bytes.Buffer
		var logMu sync.Mutex
		logW := &lockedWriter{mu: &logMu, buf: &logBuf}
		b := &wsCompactBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, func(opts *Options) {
			opts.Now = func() time.Time { return now }
			opts.Log = logW
			opts.QuotaResetAtForSlot = func(backend, slotID, model string) int64 {
				if backend == BackendAgy && slotID == "slot-exhausted" {
					return now.Add(2 * time.Hour).UnixMilli()
				}
				return 0
			}
		})
		st, err := runner.CreateLead(BackendAgy, root, LeadOptions{Model: "gemini-2.5-pro"})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, b, st.ID, "agy-failover-1")

		// Start a second turn that hits 429 (NoticeUsageLimit).
		if _, err := runner.Send(st.ID, "do work"); err != nil {
			t.Fatal(err)
		}
		p1 := b.latest()
		waitWSCompact(t, "work turn sent", func() bool {
			sends, _ := p1.sent()
			return len(sends) == 2
		})
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{Alert: &wslive.Notice{
			Kind:     wslive.NoticeUsageLimit,
			Text:     "HTTP 429 rate limit exceeded",
			ResetsAt: now.Add(3 * time.Hour).UnixMilli(),
		}}
		p1.events <- Event{TurnEnd: true, TurnError: "HTTP 429 rate limit exceeded"}

		// Must automatically fail over via Path 2b onto slot-healthy and send continuation!
		waitWSCompact(t, "agy auto-failover to slot-healthy", func() bool {
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				return false
			}
			sends, _ := b.latest().sent()
			return len(sends) == 1
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != healthyDir || starts[1].SessionID != "" {
			t.Fatalf("failover start = %+v, want healthyDir fresh session", starts[1])
		}
		waitSlotRecord(t, runner, st.ID, "slot-healthy", "agy 429 failover")

		c := runner.conv(st.ID)
		var hasQC bool
		var fail *wslive.Notice
		c.do(func() {
			hasQC = c.hasQuotaContinuation()
			fail = c.failure
		})
		if hasQC {
			t.Fatal("failover to healthy slot must NOT arm a long QuotaContinuation wait timer")
		}
		if fail != nil {
			t.Fatalf("stale usage-limit failure not cleared after failover: %+v", fail)
		}
		sends, _ := b.latest().sent()
		if !strings.Contains(sends[0], "<ws-restore") || !strings.Contains(sends[0], "slot-healthy") {
			t.Fatalf("continuation prompt missing restore/failover context: %q", sends[0])
		}
		logMu.Lock()
		logText := logBuf.String()
		logMu.Unlock()
		if !strings.Contains(logText, "failed over to healthy slot slot-healthy") {
			t.Fatalf("expected failover audit log, got: %q", logText)
		}
	})

	t.Run("agy_lead_429_ping_pong_guard_falls_back_to_quota_continuation", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

		slotBDir := filepath.Join(t.TempDir(), "agy-slot-b")
		writeTestAgyAuth(t, slotBDir, "ya29.tok-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "B", ConfigDir: slotBDir, Managed: true}); err != nil {
			t.Fatal(err)
		}

		b := &wsCompactBackend{}
		runner, cfgOpts := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, func(opts *Options) {
			opts.Now = func() time.Time { return now }
			opts.QuotaContinuationJitter = func(time.Duration) time.Duration { return 0 }
		})
		rCfg := wsconfig.NewResolver(cfgOpts, nil, nil, nil)
		if err := rCfg.Set(wsconfig.ItemAgentQuotaContinuation+"."+BackendAgy, "auto", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}

		st, err := runner.CreateLead(BackendAgy, root, LeadOptions{Model: "gemini-2.5-pro"})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, b, st.ID, "agy-pp-1")

		// 1st 429 on default -> fails over to slot-b.
		if _, err := runner.Send(st.ID, "step 1"); err != nil {
			t.Fatal(err)
		}
		p1 := b.latest()
		waitWSCompact(t, "step 1 sent", func() bool {
			sends, _ := p1.sent()
			return len(sends) == 2
		})
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{Alert: &wslive.Notice{
			Kind:     wslive.NoticeUsageLimit,
			Text:     "429 on default",
			ResetsAt: now.Add(2 * time.Hour).UnixMilli(),
		}}
		p1.events <- Event{TurnEnd: true, TurnError: "429 on default"}

		waitWSCompact(t, "failed over to slot-b", func() bool {
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				return false
			}
			sends, _ := b.latest().sent()
			return len(sends) == 1
		})
		waitSlotRecord(t, runner, st.ID, "slot-b", "first failover to slot-b")

		// 2nd 429 on slot-b -> ping-pong guard MUST prevent bouncing back to default
		// and instead fall back to normal QuotaContinuation!
		p2 := b.latest()
		resetB := now.Add(4 * time.Hour).UnixMilli()
		p2.events <- Event{Alert: &wslive.Notice{
			Kind:     wslive.NoticeUsageLimit,
			Text:     "429 on slot-b",
			ResetsAt: resetB,
		}}
		p2.events <- Event{TurnEnd: true, TurnError: "429 on slot-b"}

		c := runner.conv(st.ID)
		waitWSCompact(t, "quota continuation armed after all slots exhausted", func() bool {
			var scheduled bool
			c.do(func() {
				scheduled = !c.turn && c.rec.QuotaContinuation != nil && c.rec.QuotaContinuation.Status == QuotaContinuationScheduled
			})
			return scheduled
		})
		starts, _, _ := b.snapshot()
		if len(starts) != 2 {
			t.Fatalf("ping-pong occurred: starts=%d, want 2", len(starts))
		}
		if got := wscred.NormalizeAccountSlotID(c.record().AccountSlotID); got != "slot-b" {
			t.Fatalf("slot changed during ping-pong guard: got %q, want slot-b", got)
		}
	})

	t.Run("pirpc_lead_429_fails_over_2a_and_continues", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

		defaultPi := filepath.Join(home, ".pi", "agent")
		writeTestPiAuth(t, defaultPi, "anthropic", "sk-def")
		slotBDir := filepath.Join(t.TempDir(), "pi-slot-b")
		writeTestPiAuth(t, slotBDir, "anthropic", "sk-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendPiRPC, Label: "B", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		b := &pirpcSlotTestBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendPiRPC: b}, func(opts *Options) {
			opts.Now = func() time.Time { return now }
		})
		st, err := runner.CreateLead(BackendPiRPC, root, LeadOptions{Model: "anthropic/claude-sonnet-4-6"})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, &b.wsCompactBackend, st.ID, "pi-429-sid")

		if _, err := runner.Send(st.ID, "work"); err != nil {
			t.Fatal(err)
		}
		p1 := b.latest()
		waitWSCompact(t, "work sent", func() bool {
			sends, _ := p1.sent()
			return len(sends) == 2
		})
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 rate limited"}}
		p1.events <- Event{TurnEnd: true, TurnError: "429 rate limited"}

		waitWSCompact(t, "pi-rpc failed over via 2a", func() bool {
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				return false
			}
			sends, _ := b.latest().sent()
			return len(sends) == 1
		})
		starts, _, _ := b.snapshot()
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "pi-429-sid" {
			t.Fatalf("pi-rpc 429 failover start = %+v, want 2a with preserved SessionID", starts[1])
		}
		waitSlotRecord(t, runner, st.ID, "slot-b", "pi-rpc 429 failover")
	})

	t.Run("worker_429_fails_over_and_quota_hop_checks_parent_slot", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

		slotBDir := filepath.Join(t.TempDir(), "agy-slot-b")
		writeTestAgyAuth(t, slotBDir, "ya29.tok-b")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "B", ConfigDir: slotBDir, Managed: true}); err != nil {
			t.Fatal(err)
		}

		var reportMu sync.Mutex
		var reports []TurnReport
		b := &wsCompactBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, func(opts *Options) {
			opts.Now = func() time.Time { return now }
			opts.Report = func(rep TurnReport) {
				reportMu.Lock()
				reports = append(reports, rep)
				reportMu.Unlock()
			}
			// Mark default slot exhausted in QuotaResetAtForSlot while slot-b is healthy!
			opts.QuotaResetAtForSlot = func(backend, slotID, model string) int64 {
				if backend == BackendAgy && slotID == wscred.DefaultAccountSlotID {
					return now.Add(2 * time.Hour).UnixMilli()
				}
				return 0
			}
		})

		// Spawn a parent lead on healthy slot-b.
		if err := reg.SetActive(BackendAgy, "slot-b"); err != nil {
			t.Fatal(err)
		}
		lead, err := runner.CreateLead(BackendAgy, root, LeadOptions{Model: "gemini-2.5-pro"})
		if err != nil {
			t.Fatal(err)
		}
		// Reset active to default so the worker starts on default.
		if err := reg.SetActive(BackendAgy, wscred.DefaultAccountSlotID); err != nil {
			t.Fatal(err)
		}
		worker, err := runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendAgy),
			Root:               root,
			Model:              "gemini-2.5-pro",
			Prompt:             "worker job",
			Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
			spawnerBackend:     BackendAgy,
			PermissionLevel:    PermissionReadOnly,
			delegatedAuthority: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "worker started", func() bool {
			p := b.latest()
			if p == nil {
				return false
			}
			sends, _ := p.sent()
			return len(sends) == 1
		})
		p1 := b.latest()
		p1.events <- Event{SessionID: "w-sid-1"}
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 on worker default"}}
		p1.events <- Event{TurnEnd: true, TurnError: "429 on worker default"}

		// Worker automatically fails over to healthy slot-b without sending a premature TurnFailed report!
		waitWSCompact(t, "worker failed over to slot-b", func() bool {
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				return false
			}
			sends, _ := b.latest().sent()
			return len(sends) == 1
		})
		reportMu.Lock()
		premature := len(reports)
		reportMu.Unlock()
		if premature != 0 {
			t.Fatalf("expected 0 premature reports after worker failover, got %d", premature)
		}
		waitSlotRecord(t, runner, worker.ID, "slot-b", "worker failover")

		// Now verify quota_hop distinguishes healthy parent slot-b from exhausted default slot:
		// If worker ALSO hits 429 on slot-b (all slots exhausted), exhaustionRoute MUST deliver
		// to lead (which is on healthy slot-b) with route.all == false!
		p2 := b.latest()
		p2.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 on worker slot-b"}}
		p2.events <- Event{TurnEnd: true, TurnError: "429 on worker slot-b"}

		waitWSCompact(t, "worker exhaustion report delivered after all slots exhausted", func() bool {
			reportMu.Lock()
			defer reportMu.Unlock()
			return len(reports) == 1
		})
		reportMu.Lock()
		rep := reports[0]
		reportMu.Unlock()
		if !strings.HasPrefix(rep.Text, "QUOTA EXHAUSTED:") || strings.HasPrefix(rep.Text, "ALL ANCESTORS") {
			t.Fatalf("expected healthy parent on slot-b to receive QUOTA EXHAUSTED (not ALL ANCESTORS), got:\n%s", rep.Text)
		}
	})
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}
