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

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type pirpcSlotTestBackend struct {
	wsCompactBackend
	failResumeStart bool
	failSendOnStart int
	sendErr         error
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
	proc, err := b.wsCompactBackend.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	failSend := b.failSendOnStart == len(b.starts)
	sendErr := b.sendErr
	b.mu.Unlock()
	if failSend && sendErr != nil {
		return &failSendProc{wsCompactProc: proc.(*wsCompactProc), sendErr: sendErr}, nil
	}
	return proc, nil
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
		Holders:      newFakeHolders(t),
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
		if res := runner.CompactWithSummary(wsKey, "", nil, wscompact.NewLeadDraft()); res.Status != "queued" {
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
	t.Run("agy_dashboard_compact_commits_pending_slot", func(t *testing.T) {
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

		// The dashboard /compact rotates directly (no self-summary turn on the
		// old process) and MUST switch cleanly onto slot-b in exactly one
		// restart. It does not resume, so the restore rides the next input on
		// the new process.
		p1 := b.latest()
		wstestutil.Wait(t, "agy switched to slot-b", func() (bool, string) {
			starts, _, _ := b.snapshot()
			sends, _ := b.latest().sent()
			return len(starts) == 2, fmt.Sprintf("starts=%d latest sends=%d", len(starts), len(sends))
		})
		if _, err := runner.Send(st.ID, "after compact"); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "restore on slot-b", func() (bool, string) {
			starts, _, _ := b.snapshot()
			sends, _ := b.latest().sent()
			return len(sends) == 1, fmt.Sprintf("starts=%d latest sends=%q", len(starts), sends)
		})
		starts, _, _ := b.snapshot()
		if len(starts) != 2 {
			t.Fatalf("expected exactly 2 starts, got %d", len(starts))
		}
		if starts[1].AccountConfigDir != slotBDir || starts[1].SessionID != "" {
			t.Fatalf("agy compaction start = %+v, want slotBDir fresh session", starts[1])
		}
		if sends, _ := p1.sent(); len(sends) != 1 {
			t.Fatalf("old process received a self-summary prompt: %q", sends)
		}
		sends, _ := b.latest().sent()
		if len(sends) != 1 || !strings.Contains(sends[0], "<ws-restore") || !strings.Contains(sends[0], "after compact") {
			t.Fatalf("expected restore continuation prompt on slot-b, got %q", sends)
		}
		waitSlotRecord(t, runner, st.ID, "slot-b", "agy compaction slot commit")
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
		if len(starts) != 2 {
			t.Fatalf("expected exactly 2 starts, got %d", len(starts))
		}
		if starts[1].AccountConfigDir != slotBDir || starts[1].AccountSlotID != "slot-b" || starts[1].SessionID != "pi-429-sid" {
			t.Fatalf("pi-rpc 429 failover start = %+v, want 2a on slot-b with preserved SessionID", starts[1])
		}
		p2 := b.latest()
		p2Sends, _ := p2.sent()
		if len(p2Sends) != 1 || !strings.Contains(p2Sends[0], "slot-b") {
			t.Fatalf("expected continuation prompt mentioning slot-b, got %q", p2Sends)
		}
		// Finding 1 check: old 429 TurnEnd must NOT have consumed newly armed slot2aVerifyPending.
		c := runner.conv(st.ID)
		var verifyArmed bool
		c.do(func() { verifyArmed = c.slot2aVerifyPending })
		if !verifyArmed {
			t.Fatal("slot2aVerifyPending was prematurely cleared by old 429 TurnEnd")
		}
		// Clean completion of the Path 2a turn clears slot2aVerifyPending without triggering 2b fallback.
		p2.events <- Event{TurnEnd: true}
		waitWSCompact(t, "pi-rpc 2a turn settled cleanly", func() bool {
			var idle bool
			c.do(func() { idle = !c.turn && !c.slot2aVerifyPending })
			return idle
		})
		starts, _, _ = b.snapshot()
		if len(starts) != 2 {
			t.Fatalf("clean 2a continuation unexpectedly triggered extra start: got %d, want 2", len(starts))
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

		got := &reports{}
		b := &wsCompactBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, func(opts *Options) {
			opts.Now = func() time.Time { return now }
			opts.ChildMail = got.add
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
		wstestutil.Wait(t, "worker started", func() (bool, string) {
			p := b.latest()
			if p == nil {
				return false, "no process yet"
			}
			sends, _ := p.sent()
			return len(sends) == 1, fmt.Sprintf("sends=%d", len(sends))
		})
		p1 := b.latest()
		p1.events <- Event{SessionID: "w-sid-1"}
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 on worker default"}}
		p1.events <- Event{TurnEnd: true, TurnError: "429 on worker default"}

		// Worker automatically fails over to healthy slot-b without sending a premature TurnFailed child mail!
		wstestutil.Wait(t, "worker failed over to slot-b", func() (bool, string) {
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				return false, fmt.Sprintf("starts=%d", len(starts))
			}
			sends, _ := b.latest().sent()
			return len(sends) == 1, fmt.Sprintf("sends=%d", len(sends))
		})
		wstestutil.Wait(t, "worker failover slot-b committed", func() (bool, string) {
			rec := runner.conv(worker.ID).record()
			return wscred.NormalizeAccountSlotID(rec.AccountSlotID) == "slot-b" && rec.PendingAccountSlotID == "", fmt.Sprintf("rec=%+v", rec)
		})
		if mails := got.list(); len(mails) != 0 {
			t.Fatalf("expected 0 premature child mails after worker failover, got %+v", mails)
		}

		// Now verify quota_hop distinguishes healthy parent slot-b from exhausted default slot:
		// If worker ALSO hits 429 on slot-b (all slots exhausted), exhaustionRoute MUST deliver
		// to lead (which is on healthy slot-b) with route.all == false!
		p2 := b.latest()
		p2.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 on worker slot-b"}}
		p2.events <- Event{TurnEnd: true, TurnError: "429 on worker slot-b"}

		wstestutil.Wait(t, "worker exhaustion mail delivered after all slots exhausted", func() (bool, string) {
			mails := got.forRecipient(lead.ID)
			return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
		})
		if mails := got.list(); len(mails) != 1 {
			t.Fatalf("unexpected total child mails = %+v", mails)
		}
		m := got.forRecipient(lead.ID)[0]
		if m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker.ID || !strings.HasPrefix(m.env.Content, "QUOTA EXHAUSTED:") || strings.HasPrefix(m.env.Content, "ALL ANCESTORS") {
			t.Fatalf("expected healthy parent on slot-b to receive QUOTA EXHAUSTED (not ALL ANCESTORS), got: %+v", m)
		}
		waitCtx, waitCancel := wstestutil.WaitContext(t)
		defer waitCancel()
		if res, err := runner.Wait(waitCtx, worker.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnFailed || !strings.Contains(res.Error, "429 on worker slot-b") {
			t.Fatalf("worker Wait after exhaustion = %+v, err=%v", res, err)
		}
		if rec := runner.conv(worker.ID).record(); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
			t.Fatalf("unexpected durable worker record after exhaustion: %+v", rec)
		}
		if st, err := runner.Get(worker.ID); err != nil || st.Holding {
			t.Fatalf("unexpected worker state after exhaustion: %+v err=%v", st, err)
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

type failSendBackend struct {
	wsCompactBackend
	failSendOnStart int
	sendErr         error
}

type failSendProc struct {
	*wsCompactProc
	sendErr error
}

func (p *failSendProc) Send(text string) error {
	if p.sendErr != nil {
		return p.sendErr
	}
	return p.wsCompactProc.Send(text)
}

func (b *failSendBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	proc, err := b.wsCompactBackend.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	idx := len(b.starts)
	failIdx := b.failSendOnStart
	sendErr := b.sendErr
	b.mu.Unlock()
	if failIdx > 0 && idx == failIdx && sendErr != nil {
		return &failSendProc{wsCompactProc: proc.(*wsCompactProc), sendErr: sendErr}, nil
	}
	return proc, nil
}

// A rejected Path 2a turn stays logically open through Path 2b and exactly one
// restored continuation. An unrelated authenticated-but-exhausted pending slot
// must neither override the healthy failover target nor be consumed.
func TestReviewFinding1_429Failover2aAsyncRejectionTriggers2bFallback(t *testing.T) {
	for _, tc := range []struct {
		name                                       string
		worker, queued, syncReject, localExhausted bool
		failure                                    string
	}{
		{name: "lead_async"},
		{name: "worker_async", worker: true},
		{name: "lead_async_queued", queued: true},
		{name: "worker_async_queued", worker: true, queued: true, localExhausted: true},
		{name: "lead_sync", syncReject: true},
		{name: "worker_sync", worker: true, syncReject: true},
		{name: "lead_async_rotation_failure", failure: "rotation"},
		{name: "worker_async_rotation_failure", worker: true, failure: "rotation"},
		{name: "lead_async_send_failure", failure: "send"},
		{name: "worker_async_send_failure", worker: true, failure: "send"},
		{name: "worker_async_p3_failure", worker: true, failure: "p3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, home := t.TempDir(), t.TempDir()
			now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
			writeTestPiAuth(t, filepath.Join(home, ".pi", "agent"), "anthropic", "sk-def")
			slotBDir, slotCDir := t.TempDir(), t.TempDir()
			writeTestPiAuth(t, slotBDir, "anthropic", "sk-b")
			writeTestPiAuth(t, slotCDir, "anthropic", "sk-c")
			reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
			t.Cleanup(reg.Close)
			for _, slot := range []wscred.AccountSlot{
				{ID: "slot-b", Harness: BackendPiRPC, Label: "B", ConfigDir: slotBDir},
				{ID: "slot-c", Harness: BackendPiRPC, Label: "C", ConfigDir: slotCDir},
			} {
				if _, err := reg.AddSlot(slot); err != nil {
					t.Fatal(err)
				}
			}
			b := &pirpcSlotTestBackend{}
			if tc.syncReject {
				b.failSendOnStart, b.sendErr = 2, errors.New("401 unauthorized: invalid session")
			}
			if tc.failure == "rotation" {
				b.failStartAt = 3
			}
			if tc.failure == "send" {
				b.failSendOnStart, b.sendErr = 3, errors.New("p3 continuation transport broken")
			}
			oldRev, _, err := reg.SetActiveWithRevision(BackendPiRPC, wscred.DefaultAccountSlotID)
			if err != nil {
				t.Fatal(err)
			}
			got := &reports{}
			runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendPiRPC: b}, func(opts *Options) {
				opts.Now = func() time.Time { return now }
				opts.ChildMail = got.add
				opts.QuotaResetAtForSlot = func(backend, slotID, model string) int64 {
					if slotID == "slot-c" && !tc.localExhausted {
						return now.Add(time.Hour).UnixMilli()
					}
					return 0
				}
			})
			lead, err := runner.CreateLead(BackendPiRPC, root, LeadOptions{Model: "anthropic/claude-sonnet-4-6"})
			if err != nil {
				t.Fatal(err)
			}
			id, initialSends := lead.ID, 2
			const task = "important interrupted task"
			if tc.worker {
				worker, err := runner.Spawn(SpawnSpec{
					Profile: AgentWorkerProfile(BackendPiRPC), Root: root,
					Model: "anthropic/claude-sonnet-4-6", Prompt: task,
					Parent:         &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
					spawnerBackend: BackendPiRPC, PermissionLevel: PermissionReadOnly, delegatedAuthority: true,
				})
				if err != nil {
					t.Fatal(err)
				}
				id, initialSends = worker.ID, 1
			} else {
				settleWarmTurn(t, runner, &b.wsCompactBackend, id, "pi-lead-task")
				if _, err := runner.Send(id, task); err != nil {
					t.Fatal(err)
				}
			}
			wstestutil.Wait(t, "initial task delivered", func() (bool, string) {
				p := b.latest()
				if p == nil {
					return false, "no process yet"
				}
				sends, _ := p.sent()
				return len(sends) == initialSends, fmt.Sprintf("sends=%d want=%d", len(sends), initialSends)
			})
			p1 := b.latest()
			p1.events <- Event{SessionID: "pi-interrupted-task"}
			p1.events <- Event{TurnStart: true}
			c := runner.conv(id)
			queuedCount := func() int {
				c.mu.Lock()
				defer c.mu.Unlock()
				held, err := wsinbox.Held(c.inbox)
				if err != nil {
					return -1
				}
				return len(held) + len(c.rec.Queued)
			}
			wstestutil.Wait(t, "task running", func() (bool, string) {
				var running bool
				c.do(func() { running = c.turn && c.rec.SessionID == "pi-interrupted-task" })
				return running, fmt.Sprintf("running=%v", running)
			})
			// Commit B without fan-out, then pin C at that revision. Automatic
			// failover must consume B while retaining the newer explicit choice.
			rev, _, err := reg.SetActiveWithRevision(BackendPiRPC, "slot-b")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := runner.QueueConversationAccountSlot(id, "slot-c"); err != nil {
				t.Fatal(err)
			}
			if tc.localExhausted {
				c.do(func() {
					c.slotExhaustedUntil = map[string]int64{slotExhaustedKey(BackendPiRPC, "slot-c"): now.Add(time.Hour).UnixMilli()}
				})
			}
			p1.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 rate limited"}}
			p1.events <- Event{TurnEnd: true, TurnError: "429 rate limited"}

			if !tc.syncReject {
				wstestutil.Wait(t, "Path 2a continuation delivered", func() (bool, string) {
					starts, _, _ := b.snapshot()
					if len(starts) != 2 {
						return false, fmt.Sprintf("starts=%d", len(starts))
					}
					sends, _ := b.latest().sent()
					return len(sends) == 1, fmt.Sprintf("sends=%d", len(sends))
				})
				var armed bool
				c.do(func() { armed = c.slot2aVerifyPending })
				if !armed {
					t.Fatal("old 429 TurnEnd consumed the new Path 2a verification")
				}
				assertRevisionFailoverSlot(t, c, "slot-b", "slot-c", rev)
				p2 := b.latest()
				if tc.queued {
					if _, err := runner.Send(id, "queued follow-up input"); err != nil {
						t.Fatal(err)
					}
					wstestutil.Wait(t, "follow-up queued", func() (bool, string) {
						n := queuedCount()
						return n == 1, fmt.Sprintf("queued=%d", n)
					})
				}
				p2.events <- Event{TurnEnd: true, TurnError: "401 unauthorized: invalid session"}
			}

			waitCtx, waitCancel := wstestutil.WaitContext(t)
			defer waitCancel()
			if tc.failure == "rotation" || tc.failure == "send" {
				wstestutil.Wait(t, "recovery failure settled", func() (bool, string) {
					var settled bool
					var errText string
					c.do(func() {
						errText = c.lastErr
						settled = !c.turn && strings.Contains(c.lastErr, map[string]string{"rotation": "simulated start failure", "send": "p3 continuation transport broken"}[tc.failure])
					})
					return settled, fmt.Sprintf("settled=%v lastErr=%q", settled, errText)
				})
				if tc.worker {
					wstestutil.Wait(t, "recovery failure child mail delivered", func() (bool, string) {
						mails := got.forRecipient(lead.ID)
						return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
					})
					if mails := got.list(); len(mails) != 1 {
						t.Fatalf("unexpected total child mails = %+v", mails)
					}
					m := got.forRecipient(lead.ID)[0]
					if m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || !strings.HasPrefix(m.env.Content, "turn "+TurnFailed+": ") {
						t.Fatalf("recovery failure child mail = %+v", m)
					}
					if res, err := runner.Wait(waitCtx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnFailed {
						t.Fatalf("recovery failure Wait = %+v, err=%v", res, err)
					}
					if rec := c.record(); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
						t.Fatalf("recovery failure record = %+v", rec)
					}
					if st, err := runner.Get(id); err != nil || st.Holding {
						t.Fatalf("recovery failure state = %+v err=%v", st, err)
					}
				}
				if tc.failure == "send" && c.record().PendingCompaction == nil {
					t.Fatal("failed continuation lost its restore checkpoint")
				}
				return
			}
			wstestutil.Wait(t, "Path 2b continuation delivered", func() (bool, string) {
				starts, _, _ := b.snapshot()
				if len(starts) != 3 {
					return false, fmt.Sprintf("starts=%d", len(starts))
				}
				sends, _ := b.latest().sent()
				return len(sends) == 1, fmt.Sprintf("sends=%d", len(sends))
			})
			starts, _, procs := b.snapshot()
			if starts[2].AccountSlotID != "slot-b" || starts[2].AccountConfigDir != slotBDir || starts[2].SessionID != "" {
				t.Fatalf("Path 2b start = %+v, want fresh session on healthy B", starts[2])
			}
			p2Sends, _ := procs[1].sent()
			wantP2 := 1
			if tc.syncReject {
				wantP2 = 0
			}
			if len(p2Sends) != wantP2 {
				t.Fatalf("rejected p2 received queued input: %q", p2Sends)
			}
			p3 := procs[2]
			sends, _ := p3.sent()
			if len(sends) != 1 || !strings.Contains(sends[0], "<ws-restore") || !strings.Contains(sends[0], "<compaction-checkpoint") || !strings.Contains(sends[0], task) {
				t.Fatalf("want exactly one restored task on p3, got %q", sends)
			}
			var running, noteConsumed bool
			c.do(func() {
				running = c.turn && (!tc.worker || c.rec.TurnOpen)
				noteConsumed = c.compactNote == "" && c.rec.PendingCompaction == nil
			})
			if !running || !noteConsumed {
				t.Fatalf("continuation state: running=%v noteConsumed=%v", running, noteConsumed)
			}
			if rec := c.record(); rec.AccountSlotID != "slot-b" || rec.PendingAccountSlotID != "slot-c" {
				t.Fatalf("slot selection = %+v", rec)
			}
			assertRevisionFailoverSlot(t, c, "slot-b", "slot-c", rev)
			if q, s, err := runner.QueueHarnessAccountSlotAt(BackendPiRPC, wscred.DefaultAccountSlotID, oldRev); err != nil || q != 0 || s != 0 {
				t.Fatalf("stale fan-out = (%d, %d, %v)", q, s, err)
			}
			assertRevisionFailoverSlot(t, c, "slot-b", "slot-c", rev)
			if mails := got.list(); len(mails) != 0 {
				t.Fatalf("premature parent child mails before p3 completion: %+v", mails)
			}
			if tc.queued && queuedCount() != 1 {
				t.Fatal("recovery consumed queued follow-up")
			}
			end := Event{TurnEnd: true}
			wantErr := ""
			if tc.failure == "p3" {
				end.TurnError = "p3 task failed"
				wantErr = "p3 task failed"
			}
			p3.events <- end
			if tc.worker {
				wstestutil.Wait(t, "p3 completion child mail delivered", func() (bool, string) {
					mails := got.forRecipient(lead.ID)
					return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
				})
				want := TurnDone
				if tc.failure == "p3" {
					want = TurnFailed
				}
				m := got.forRecipient(lead.ID)[0]
				if m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || m.env.Content != childMailBody(TurnResult{Status: want, Error: wantErr}) {
					t.Fatalf("p3 child mail = %+v, want %s", m, want)
				}
				if !tc.queued {
					if res, err := runner.Wait(waitCtx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != want || res.Error != wantErr {
						t.Fatalf("p3 Wait = %+v, err=%v (want status=%q err=%q)", res, err, want, wantErr)
					}
					if rec := c.record(); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != want {
						t.Fatalf("p3 record = %+v, want %s", rec, want)
					}
					if st, err := runner.Get(id); err != nil || st.Holding {
						t.Fatalf("p3 state = %+v err=%v", st, err)
					}
				}
			}
			if tc.queued {
				wstestutil.Wait(t, "queued follow-up delivered after recovery completion", func() (bool, string) {
					sends, _ := p3.sent()
					return len(sends) == 2, fmt.Sprintf("sends=%d", len(sends))
				})
				sends, _ := p3.sent()
				if !strings.Contains(sends[1], "queued follow-up input") {
					t.Fatalf("lost follow-up: %q", sends)
				}
				p3.events <- Event{TurnEnd: true}
			}
			wstestutil.Wait(t, "recovered task settled", func() (bool, string) {
				var idle bool
				c.do(func() { idle = !c.turn })
				return idle, fmt.Sprintf("idle=%v", idle)
			})
			if tc.worker && tc.queued {
				wstestutil.Wait(t, "queued follow-up child mail delivered", func() (bool, string) {
					mails := got.forRecipient(lead.ID)
					return len(mails) == 2, fmt.Sprintf("mails=%+v", mails)
				})
				if res, err := runner.Wait(waitCtx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone {
					t.Fatalf("queued follow-up Wait = %+v, err=%v", res, err)
				}
				if rec := c.record(); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
					t.Fatalf("queued follow-up record = %+v", rec)
				}
				if st, err := runner.Get(id); err != nil || st.Holding {
					t.Fatalf("queued follow-up state = %+v err=%v", st, err)
				}
			}
		})
	}
}

// Finding 2 regression: continuation Send failure must never silently drop work
// (leads keep failure/lastErr/QuotaContinuation; workers report TurnFailed),
// and direct fresh failover (SessionID == "") must preserve the interrupted
// task via <ws-restore> + <compaction-checkpoint>.
func TestReviewFinding2_FailoverContinuationSendErrorAndFreshTaskPreservation(t *testing.T) {
	t.Run("lead_continuation_send_failure_preserves_failure_and_schedules_recovery", func(t *testing.T) {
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
		b := &failSendBackend{
			failSendOnStart: 2,
			sendErr:         errors.New("transport pipe broken"),
		}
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
		settleWarmTurn(t, runner, &b.wsCompactBackend, st.ID, "agy-f2-lead")

		if _, err := runner.Send(st.ID, "important work"); err != nil {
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
			Text:     "429 rate limited",
			ResetsAt: now.Add(2 * time.Hour).UnixMilli(),
		}}
		p1.events <- Event{TurnEnd: true, TurnError: "429 rate limited"}

		c := runner.conv(st.ID)
		waitWSCompact(t, "failover continuation failure surfaced and recovery armed", func() bool {
			var ok bool
			c.do(func() {
				ok = !c.turn &&
					strings.Contains(c.lastErr, "transport pipe broken") &&
					c.failure != nil &&
					c.failure.Kind == wslive.NoticeUsageLimit &&
					c.rec.QuotaContinuation != nil &&
					c.rec.QuotaContinuation.Status == QuotaContinuationScheduled &&
					c.rec.PendingCompaction != nil
			})
			return ok
		})
	})

	t.Run("worker_continuation_send_failure_reports_turn_failed_to_parent", func(t *testing.T) {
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

		got := &reports{}
		b := &failSendBackend{
			failSendOnStart: 2,
			sendErr:         errors.New("worker failover pipe closed"),
		}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, func(opts *Options) {
			opts.Now = func() time.Time { return now }
			opts.ChildMail = got.add
		})
		lead, err := runner.CreateLead(BackendAgy, root, LeadOptions{Model: "gemini-2.5-pro"})
		if err != nil {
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
		wstestutil.Wait(t, "worker started", func() (bool, string) {
			p := b.latest()
			if p == nil {
				return false, "no process yet"
			}
			sends, _ := p.sent()
			return len(sends) == 1, fmt.Sprintf("sends=%d", len(sends))
		})
		p1 := b.latest()
		p1.events <- Event{SessionID: "w-f2-sid"}
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 worker"}}
		p1.events <- Event{TurnEnd: true, TurnError: "429 worker"}

		wstestutil.Wait(t, "worker failure child mail delivered to parent", func() (bool, string) {
			mails := got.forRecipient(lead.ID)
			return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
		})
		if mails := got.list(); len(mails) != 1 {
			t.Fatalf("unexpected total child mails = %+v", mails)
		}
		m := got.forRecipient(lead.ID)[0]
		if m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker.ID || !strings.HasPrefix(m.env.Content, "QUOTA EXHAUSTED:") {
			t.Fatalf("unexpected worker child mail after continuation send failure: %+v", m)
		}
		waitCtx, waitCancel := wstestutil.WaitContext(t)
		defer waitCancel()
		if res, err := runner.Wait(waitCtx, worker.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnFailed {
			t.Fatalf("worker Wait after continuation send failure = %+v, err=%v", res, err)
		}
		if rec := runner.conv(worker.ID).record(); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
			t.Fatalf("unexpected durable worker record after continuation send failure: %+v", rec)
		}
		if st, err := runner.Get(worker.ID); err != nil || st.Holding {
			t.Fatalf("unexpected worker state after continuation send failure: %+v err=%v", st, err)
		}
	})

	t.Run("fresh_session_empty_session_id_failover_preserves_interrupted_task", func(t *testing.T) {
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
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, func(opts *Options) {
			opts.Now = func() time.Time { return now }
		})
		lead, err := runner.CreateLead(BackendAgy, root, LeadOptions{Model: "gemini-2.5-pro"})
		if err != nil {
			t.Fatal(err)
		}
		worker, err := runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendAgy),
			Root:               root,
			Model:              "gemini-2.5-pro",
			Prompt:             "build fresh widget alpha",
			Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
			spawnerBackend:     BackendAgy,
			PermissionLevel:    PermissionReadOnly,
			delegatedAuthority: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		waitWSCompact(t, "fresh worker started", func() bool {
			p := b.latest()
			if p == nil {
				return false
			}
			sends, _ := p.sent()
			return len(sends) == 1
		})
		// Hit 429 on first turn BEFORE any Event.SessionID is ever emitted (SessionID == "").
		p1 := b.latest()
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 before session id"}}
		p1.events <- Event{TurnEnd: true, TurnError: "429 before session id"}

		waitWSCompact(t, "fresh worker failed over to slot-b with task context", func() bool {
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				return false
			}
			sends, _ := b.latest().sent()
			return len(sends) == 1
		})
		sends, _ := b.latest().sent()
		if !strings.Contains(sends[0], "<ws-restore") || !strings.Contains(sends[0], "build fresh widget alpha") {
			t.Fatalf("fresh SessionID==\"\" failover lost interrupted task context: %q", sends[0])
		}
		waitSlotRecord(t, runner, worker.ID, "slot-b", "fresh SessionID failover")
	})
}

// Finding 3 regression: slotExhaustedUntil must be scoped by (harness, slotID)
// and cleared on SwitchHarness so exhausting agy/default never suppresses
// healthy codex/default after switching harnesses.
func TestReviewFinding3_SlotExhaustedUntilScopedByHarnessAndClearedOnSwitch(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

	defaultCodex := filepath.Join(home, ".codex")
	writeTestCodexAuth(t, defaultCodex, "tok-codex-def")
	codexWorkDir := filepath.Join(t.TempDir(), "codex-work")
	writeTestCodexAuth(t, codexWorkDir, "tok-codex-work")

	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "work", Harness: BackendCodex, Label: "Codex Work", ConfigDir: codexWorkDir}); err != nil {
		t.Fatal(err)
	}

	agyB := &wsCompactBackend{}
	codexB := &slotTestBackend{}
	runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{
		BackendAgy:   agyB,
		BackendCodex: codexB,
	}, func(opts *Options) {
		opts.Now = func() time.Time { return now }
	})

	st, err := runner.CreateLead(BackendAgy, root, LeadOptions{Model: "gemini-2.5-pro"})
	if err != nil {
		t.Fatal(err)
	}
	settleWarmTurn(t, runner, agyB, st.ID, "agy-f3-sid")

	// Exhaust agy/default (no alternate agy slot exists, so it marks agy/default exhausted).
	if _, err := runner.Send(st.ID, "hit agy limit"); err != nil {
		t.Fatal(err)
	}
	pAgy := agyB.latest()
	waitWSCompact(t, "agy prompt sent", func() bool {
		sends, _ := pAgy.sent()
		return len(sends) == 2
	})
	pAgy.events <- Event{TurnStart: true}
	pAgy.events <- Event{Alert: &wslive.Notice{
		Kind:     wslive.NoticeUsageLimit,
		Text:     "429 agy default",
		ResetsAt: now.Add(2 * time.Hour).UnixMilli(),
	}}
	pAgy.events <- Event{TurnEnd: true, TurnError: "429 agy default"}
	c := runner.conv(st.ID)
	waitWSCompact(t, "agy default marked exhausted", func() bool {
		var marked bool
		c.do(func() {
			marked = !c.turn && c.slotExhaustedUntil[slotExhaustedKey(BackendAgy, wscred.DefaultAccountSlotID)] > now.UnixMilli()
		})
		return marked
	})

	// Switch harness from agy to codex, then switch to codex/work.
	if err := runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex}); err != nil {
		t.Fatalf("SwitchHarness to codex: %v", err)
	}
	// Verify SwitchHarness cleared prior harness slotExhaustedUntil state.
	var exhaustedLen int
	c.do(func() { exhaustedLen = len(c.slotExhaustedUntil) })
	if exhaustedLen != 0 {
		t.Fatalf("SwitchHarness left stale slotExhaustedUntil entries: %d", exhaustedLen)
	}

	// Switch onto codex/work and establish a warm session.
	if _, err := runner.SwitchConversationAccountSlotNow(st.ID, "work"); err != nil {
		t.Fatalf("SwitchConversationAccountSlotNow(work): %v", err)
	}
	settleWarmTurn(t, runner, &codexB.wsCompactBackend, st.ID, "codex-f3-sid")
	writeTestCodexRollout(t, codexWorkDir, "codex-f3-sid")

	// Also inject a stale agy/default exhaustion entry directly to prove composite
	// key isolation protects codex/default even if another harness entry exists.
	c.do(func() {
		if c.slotExhaustedUntil == nil {
			c.slotExhaustedUntil = map[string]int64{}
		}
		c.slotExhaustedUntil[slotExhaustedKey(BackendAgy, wscred.DefaultAccountSlotID)] = now.Add(3 * time.Hour).UnixMilli()
	})

	// Hit 429 on codex/work -> MUST fail over to healthy codex/default!
	if _, err := runner.Send(st.ID, "codex work turn"); err != nil {
		t.Fatal(err)
	}
	pCodex := codexB.latest()
	waitWSCompact(t, "codex work turn sent", func() bool {
		sends, _ := pCodex.sent()
		return len(sends) == 2
	})
	pCodex.events <- Event{TurnStart: true}
	pCodex.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 codex work"}}
	pCodex.events <- Event{TurnEnd: true, TurnError: "429 codex work"}

	waitSlotRecord(t, runner, st.ID, wscred.DefaultAccountSlotID, "codex/work failed over to healthy codex/default")
	starts, _, _ := codexB.snapshot()
	last := starts[len(starts)-1]
	if last.AccountSlotID != wscred.DefaultAccountSlotID || last.AccountConfigDir != "" {
		t.Fatalf("expected failover onto codex/default, got start=%+v", last)
	}
}

// Finding 4 regression: explicit user QueueConversationAccountSlot(C) arriving
// after Alert stages A -> B must be preferred at commit time (when C is healthy
// & authenticated) or preserved as PendingAccountSlotID (when failover must use
// healthy B instead of unauthenticated C).
func TestReviewFinding4_QueuedSlotAfterFailoverStagingPreferredOrPreserved(t *testing.T) {
	t.Run("healthy_queued_slot_C_overrides_staged_slot_B", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

		slotBDir := filepath.Join(t.TempDir(), "agy-slot-b")
		writeTestAgyAuth(t, slotBDir, "ya29.tok-b")
		slotCDir := filepath.Join(t.TempDir(), "agy-slot-c")
		writeTestAgyAuth(t, slotCDir, "ya29.tok-c")

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "B", ConfigDir: slotBDir, Managed: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-c", Harness: BackendAgy, Label: "C", ConfigDir: slotCDir, Managed: true}); err != nil {
			t.Fatal(err)
		}
		b := &wsCompactBackend{}
		runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendAgy: b}, func(opts *Options) {
			opts.Now = func() time.Time { return now }
		})
		st, err := runner.CreateLead(BackendAgy, root, LeadOptions{Model: "gemini-2.5-pro"})
		if err != nil {
			t.Fatal(err)
		}
		settleWarmTurn(t, runner, b, st.ID, "agy-f4a")

		if _, err := runner.Send(st.ID, "work"); err != nil {
			t.Fatal(err)
		}
		p1 := b.latest()
		waitWSCompact(t, "work sent", func() bool {
			sends, _ := p1.sent()
			return len(sends) == 2
		})
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 on default"}}

		c := runner.conv(st.ID)
		waitWSCompact(t, "failover staged to slot-b", func() bool {
			var staged string
			c.do(func() { staged = c.quotaFailoverSlot })
			return staged == "slot-b"
		})
		// User queues slot-c before TurnEnd arrives.
		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-c"); err != nil {
			t.Fatal(err)
		}
		p1.events <- Event{TurnEnd: true, TurnError: "429 on default"}

		waitWSCompact(t, "failover applied user-queued slot-c", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 2 && starts[1].AccountConfigDir == slotCDir
		})
		waitSlotRecord(t, runner, st.ID, "slot-c", "user-queued slot-c applied")
	})

	t.Run("unauth_queued_slot_C_is_preserved_when_failover_applies_healthy_B", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

		defaultPi := filepath.Join(home, ".pi", "agent")
		writeTestPiAuth(t, defaultPi, "anthropic", "sk-def")
		slotBDir := filepath.Join(t.TempDir(), "pi-slot-b")
		writeTestPiAuth(t, slotBDir, "anthropic", "sk-b")
		slotUnauthDir := filepath.Join(t.TempDir(), "pi-slot-unauth")
		if err := os.MkdirAll(slotUnauthDir, 0o700); err != nil {
			t.Fatal(err)
		}

		reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendPiRPC, Label: "B", ConfigDir: slotBDir}); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-unauth", Harness: BackendPiRPC, Label: "Unauth", ConfigDir: slotUnauthDir}); err != nil {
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
		settleWarmTurn(t, runner, &b.wsCompactBackend, st.ID, "pi-f4b")

		if _, err := runner.Send(st.ID, "work"); err != nil {
			t.Fatal(err)
		}
		p1 := b.latest()
		waitWSCompact(t, "work sent", func() bool {
			sends, _ := p1.sent()
			return len(sends) == 2
		})
		p1.events <- Event{TurnStart: true}
		p1.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 on default"}}

		c := runner.conv(st.ID)
		waitWSCompact(t, "failover staged to slot-b", func() bool {
			var staged string
			c.do(func() { staged = c.quotaFailoverSlot })
			return staged == "slot-b"
		})
		// User queues unauthenticated slot-unauth before TurnEnd arrives.
		if _, err := runner.QueueConversationAccountSlot(st.ID, "slot-unauth"); err != nil {
			t.Fatal(err)
		}
		p1.events <- Event{TurnEnd: true, TurnError: "429 on default"}

		waitWSCompact(t, "failover applied healthy slot-b via 2a", func() bool {
			starts, _, _ := b.snapshot()
			return len(starts) == 2 && starts[1].AccountConfigDir == slotBDir
		})
		// The start spec precedes the record commit; waitSlotRecord requires
		// no pending slot, but this case must preserve the queued slot.
		eventually(t, "healthy slot-b record committed", func() bool {
			return wscred.NormalizeAccountSlotID(c.record().AccountSlotID) == "slot-b"
		})
		rec := c.record()
		if wscred.NormalizeAccountSlotID(rec.AccountSlotID) != "slot-b" {
			t.Fatalf("AccountSlotID = %q, want slot-b", rec.AccountSlotID)
		}
		if rec.PendingAccountSlotID != "slot-unauth" {
			t.Fatalf("PendingAccountSlotID = %q, want preserved slot-unauth", rec.PendingAccountSlotID)
		}
	})
}

// Finding 5 regression: when the Pi RPC harness active slot is named slot "work"
// and a conversation fails over to "default", real PiRPCBackend (wired via
// NewRunner's slotHomeBinder) must NOT fall back to b.ResolveHome() ("work")!
func TestReviewFinding5_PiRPCDefaultSlotDoesNotFallBackToActiveNamedSlot(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	root := t.TempDir()
	home := t.TempDir()
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

	defaultPi := filepath.Join(home, ".pi", "agent")
	writeTestPiAuth(t, defaultPi, "anthropic", "sk-def")
	workPi := filepath.Join(t.TempDir(), "pi-work")
	writeTestPiAuth(t, workPi, "anthropic", "sk-work")

	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "work", Harness: BackendPiRPC, Label: "Work", ConfigDir: workPi}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetActive(BackendPiRPC, "work"); err != nil {
		t.Fatal(err)
	}

	// 1. Verify Runner failover from active named slot "work" -> "default"
	// populates StartSpec.AccountSlotID="default" and AccountConfigDir="".
	fakePi := &pirpcSlotTestBackend{}
	runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendPiRPC: fakePi}, func(opts *Options) {
		opts.Now = func() time.Time { return now }
	})
	st, err := runner.CreateLead(BackendPiRPC, root, LeadOptions{Model: "anthropic/claude-sonnet-4-6"})
	if err != nil {
		t.Fatal(err)
	}
	settleWarmTurn(t, runner, &fakePi.wsCompactBackend, st.ID, "pi-f5-sid")
	starts, _, _ := fakePi.snapshot()
	if starts[0].AccountSlotID != "work" || starts[0].AccountConfigDir != workPi {
		t.Fatalf("initial start = %+v, want work (%q)", starts[0], workPi)
	}

	if _, err := runner.Send(st.ID, "trigger 429 on work"); err != nil {
		t.Fatal(err)
	}
	p1 := fakePi.latest()
	waitWSCompact(t, "work turn sent", func() bool {
		sends, _ := p1.sent()
		return len(sends) == 2
	})
	p1.events <- Event{TurnStart: true}
	p1.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "429 on pi work"}}
	p1.events <- Event{TurnEnd: true, TurnError: "429 on pi work"}

	waitWSCompact(t, "pi-rpc failed over from work to default", func() bool {
		starts, _, _ := fakePi.snapshot()
		return len(starts) == 2
	})
	starts, _, _ = fakePi.snapshot()
	failoverSpec := starts[1]
	if failoverSpec.AccountSlotID != wscred.DefaultAccountSlotID || failoverSpec.AccountConfigDir != "" {
		t.Fatalf("failover StartSpec = %+v, want AccountSlotID=default AccountConfigDir=\"\"", failoverSpec)
	}

	// 2. Wire a REAL PiRPCBackend through NewRunner (slotHomeBinder binds
	// ResolveHome to active slot "work") and verify both resolvedAccountConfigDir
	// and a real stand-in subprocess Start never launch on workPi!
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mgr := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()})
	realRegs := BuiltinBackendRegistrations()
	realReg := realRegs[BackendPiRPC]
	realReg.Backend = PiRPCBackend{Runtime: mgr, Command: exe}
	realRunner := NewRunner(Options{
		Dir:          t.TempDir(),
		Config:       wsconfig.Options{RepoRoot: root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()},
		AccountSlots: reg,
		ExplicitHome: home,
		Backends:     map[string]BackendRegistration{BackendPiRPC: realReg},
	})
	boundPi := realRunner.opts.Backends[BackendPiRPC].Backend.(PiRPCBackend)
	if boundPi.ResolveHome == nil {
		t.Fatal("NewRunner did not bind slotHomeBinder ResolveHome on PiRPCBackend")
	}
	if got := boundPi.resolvedAccountConfigDir(StartSpec{}); got != filepath.Clean(workPi) {
		t.Fatalf("ephemeral/unset-slot resolvedAccountConfigDir = %q, want active workPi %q", got, filepath.Clean(workPi))
	}
	if got := boundPi.resolvedAccountConfigDir(failoverSpec); got != "" {
		t.Fatalf("explicit default failover resolvedAccountConfigDir = %q, want \"\" (must not fall back to active work slot %q)", got, workPi)
	}

	logPath := filepath.Join(t.TempDir(), "standin-f5.jsonl")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	proc, err := boundPi.Start(context.Background(), StartSpec{
		Root:             root,
		Dir:              t.TempDir(),
		AccountSlotID:    failoverSpec.AccountSlotID,
		AccountConfigDir: failoverSpec.AccountConfigDir,
		PermissionLevel:  PermissionWorkdirWrite,
		MCPSession:       &MCPSession{URL: "http://127.0.0.1:4567/mcp", Token: "tok-f5"},
		Env:              append(os.Environ(), pirpcStandinLogEnv+"="+logPath),
	})
	if err != nil {
		t.Fatalf("boundPi.Start on failover default spec: %v", err)
	}
	_ = proc.Close()

	recs := readPirpcLog(t, logPath)
	if len(recs) == 0 {
		t.Fatal("stand-in Pi RPC did not record boot log")
	}
	for _, kv := range recs[0].Env {
		if val, ok := strings.CutPrefix(kv, "PI_CODING_AGENT_DIR="); ok && filepath.Clean(val) == filepath.Clean(workPi) {
			t.Fatalf("Pi RPC default failover relaunched active exhausted named slot workPi=%q (env=%v)", workPi, kv)
		}
	}
}

// Finding 6 regression: Pi RPC slot auth preflight must reject metadata-only
// auth.json entries (email/projectId without actual key/access/refresh).
func TestReviewFinding6_PiRPCAuthPreflightRejectsMetadataOnlyEntries(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		body     string
		provider string
		wantErr  bool
	}{
		{
			name:     "metadata_only_oauth_rejected",
			body:     `{"google":{"type":"oauth","email":"user@example.com","projectId":"proj-1"}}`,
			provider: "google",
			wantErr:  true,
		},
		{
			name:     "blank_key_with_metadata_rejected",
			body:     `{"anthropic":{"type":"api_key","email":"dev@example.com","key":"   "}}`,
			provider: "anthropic",
			wantErr:  true,
		},
		{
			name:     "untyped_metadata_only_rejected",
			body:     `{"openai":{"email":"dev@example.com","projectId":"p-1"}}`,
			provider: "openai",
			wantErr:  true,
		},
		{
			name:     "valid_oauth_access_accepted",
			body:     `{"google":{"type":"oauth","email":"user@example.com","access":"ya29.valid"}}`,
			provider: "google",
			wantErr:  false,
		},
		{
			name:     "valid_api_key_accepted",
			body:     `{"anthropic":{"type":"api_key","key":"sk-ant-valid"}}`,
			provider: "anthropic",
			wantErr:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			err := (PiRPCBackend{}).slotTargetAuthPreflight(Record{Backend: BackendPiRPC, Provider: tc.provider}, "slot-b", dir)
			if (err != nil) != tc.wantErr {
				t.Fatalf("slotTargetAuthPreflight() err = %v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}
