package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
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

func TestUsageLimitKeepsCurrentAndPendingAccountSlots(t *testing.T) {
	for _, backend := range []string{BackendAgy, BackendClaude, BackendCodex, BackendPiRPC} {
		for _, manualOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/manualOnly=%t", backend, manualOnly), func(t *testing.T) {
				testUsageLimitWithHealthySlots(t, backend, manualOnly)
			})
		}
	}
}

func testUsageLimitWithHealthySlots(t *testing.T, backend string, manualOnly bool) {
	t.Helper()
	root := t.TempDir()
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	for _, id := range []string{"slot-b", "slot-c"} {
		dir := t.TempDir()
		switch backend {
		case BackendAgy:
			writeTestAgyAuth(t, dir, "ya29."+id)
		case BackendClaude:
			writeTestClaudeAuth(t, dir, id)
		case BackendCodex:
			writeTestCodexAuth(t, dir, id)
		case BackendPiRPC:
			writeTestPiAuth(t, dir, "anthropic", id)
		}
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: id, Harness: backend, ConfigDir: dir}); err != nil {
			t.Fatal(err)
		}
	}
	rev, _, err := reg.SetActiveWithRevision(backend, wscred.DefaultAccountSlotID)
	if err != nil {
		t.Fatal(err)
	}
	b := &wsCompactBackend{}
	got := &reports{}
	clock := &stallClock{now: time.Now().Truncate(time.Millisecond)}
	timers := &stallTimers{clock: clock}
	runner, cfg := newMultiHarnessSlotRunner(t, root, reg, t.TempDir(), map[string]Backend{backend: b}, func(opts *Options) {
		opts.Now = clock.Now
		opts.Timer = timers.start
		opts.QuotaContinuationJitter = func(time.Duration) time.Duration { return 0 }
		opts.Report = got.add
	})
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgentQuotaContinuation+"."+backend, "auto", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	var opts LeadOptions
	if backend == BackendPiRPC {
		opts.Model = "anthropic/claude-sonnet-4-6"
	}
	lead, err := runner.CreateLead(backend, root, opts)
	if err != nil {
		t.Fatal(err)
	}
	parent := runner.conv(lead.ID)
	for _, id := range []string{"slot-b", "slot-c"} {
		if err := runner.slotTargetAuthPreflight(parent.record(), id); err != nil {
			t.Fatalf("expected healthy alternate %s: %v", id, err)
		}
	}

	// Queue after launch so only a later restart or compaction may apply the choice.
	reset := clock.Now().Add(quotaResetBuffer).UnixMilli()
	failTurn := func(c *conv, text string, manual bool) {
		t.Helper()
		if _, err := runner.QueueConversationAccountSlot(c.id, "slot-c"); err != nil {
			t.Fatal(err)
		}
		c.do(func() {
			c.handle(Event{TurnStart: true})
			c.handle(Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: text, ResetsAt: reset}, AlertManualOnly: manual})
			c.handle(Event{TurnEnd: true, TurnError: text})
			if c.turn || c.failure == nil || c.failure.Kind != wslive.NoticeUsageLimit {
				t.Errorf("quota turn did not pause: running=%v failure=%+v", c.turn, c.failure)
			}
		})
		assertRevisionFailoverSlot(t, c, wscred.DefaultAccountSlotID, "slot-c", rev)
	}
	if _, err := runner.Send(lead.ID, "lead work"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "lead work sent", func() bool {
		if p := b.latest(); p != nil {
			sends, _ := p.sent()
			return len(sends) == 1
		}
		return false
	})
	original := b.latest()
	failTurn(parent, "lead quota", manualOnly)
	starts, _, _ := b.snapshot()
	sends, _ := original.sent()
	if len(starts) != 1 || len(sends) != 1 {
		t.Fatalf("unexpected immediate retry: starts=%d sends=%d", len(starts), len(sends))
	}
	if manualOnly {
		parent.do(func() {
			if parent.hasQuotaContinuation() {
				t.Error("manual-only pause scheduled a continuation")
			}
		})
		return
	}
	qc := parent.record().QuotaContinuation
	if qc == nil || qc.Status != QuotaContinuationScheduled || qc.Manual || qc.ResumeAt != reset+quotaResetBuffer.Milliseconds() {
		t.Fatalf("lead continuation = %+v", qc)
	}

	worker, err := runner.Spawn(SpawnSpec{
		Profile: AgentWorkerProfile(backend), Root: root, Prompt: "worker task", Label: "slot-worker",
		Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}, spawnerBackend: backend,
		PermissionLevel: PermissionReadOnly, delegatedAuthority: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "worker task sent", func() bool {
		p := b.latest()
		sends, _ := p.sent()
		return p != original && len(sends) == 1
	})
	child := runner.conv(worker.ID)
	failTurn(child, "worker quota", false)
	rec := child.record()
	if rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed || rec.ReportID == "" || rec.LastReportedTurn != rec.ReportID || len(rec.PendingReports) != 0 || rec.QuotaContinuation != nil {
		t.Fatalf("worker settlement: last=%+v reported=%q id=%q pending=%d continuation=%+v", rec.LastTurn, rec.LastReportedTurn, rec.ReportID, len(rec.PendingReports), rec.QuotaContinuation)
	}
	// Revisit delivery after settlement. A parked report must already be acknowledged.
	child.do(child.reportLast)
	header := "ALL ANCESTORS QUOTA-EXHAUSTED: slot-worker (" + AgentAddress(worker.ID) + ")"
	parent.do(func() {
		parent.kick()
		if !parent.reportsParked() || parent.turn || len(parent.rec.Reports) != 1 || !strings.HasPrefix(parent.rec.Reports[0], header) || !strings.Contains(parent.rec.Reports[0], "worker quota") {
			t.Errorf("expected one parked exhaustion report, running=%v reports=%q", parent.turn, parent.rec.Reports)
		}
	})
	timers.advance(time.UnixMilli(qc.ResumeAt).Sub(clock.Now()))
	waitWSCompact(t, "scheduled retry on original lead process", func() bool {
		sends, _ := original.sent()
		return len(sends) >= 2
	})
	sends, _ = original.sent()
	starts, _, _ = b.snapshot()
	if len(starts) != 2 || len(sends) != 2 || strings.Count(sends[1], header) != 1 || !strings.Contains(sends[1], quotaContinuationPrompt(true)) {
		t.Fatalf("same-slot retry: starts=%d lead sends=%q", len(starts), sends)
	}
	assertRevisionFailoverSlot(t, parent, wscred.DefaultAccountSlotID, "slot-c", rev)
	if len(parent.record().Reports) != 0 || len(got.list()) != 0 {
		t.Fatalf("duplicate worker delivery: queued=%q generic=%+v", parent.record().Reports, got.list())
	}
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

// An explicit Pi RPC switch to default must override the active named home.
func TestReviewFinding5_PiRPCDefaultSlotDoesNotFallBackToActiveNamedSlot(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	root := t.TempDir()
	home := t.TempDir()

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

	// 1. Verify a manual switch from active named slot "work" -> "default"
	// populates StartSpec.AccountSlotID="default" and AccountConfigDir="".
	fakePi := &pirpcSlotTestBackend{}
	runner, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendPiRPC: fakePi}, nil)
	st, err := runner.CreateLead(BackendPiRPC, root, LeadOptions{Model: "anthropic/claude-sonnet-4-6"})
	if err != nil {
		t.Fatal(err)
	}
	settleWarmTurn(t, runner, &fakePi.wsCompactBackend, st.ID, "pi-f5-sid")
	starts, _, _ := fakePi.snapshot()
	if starts[0].AccountSlotID != "work" || starts[0].AccountConfigDir != workPi {
		t.Fatalf("initial start = %+v, want work (%q)", starts[0], workPi)
	}

	res, err := runner.SwitchConversationAccountSlotNow(st.ID, wscred.DefaultAccountSlotID)
	if err != nil || res.Mode != "restarted_2a" {
		t.Fatalf("switch to default: result=%+v err=%v", res, err)
	}
	starts, _, _ = fakePi.snapshot()
	if len(starts) != 2 || starts[1].SessionID != "pi-f5-sid" {
		t.Fatalf("expected a single native resume of pi-f5-sid, got %d starts", len(starts))
	}
	defaultSpec := starts[1]
	if defaultSpec.AccountSlotID != wscred.DefaultAccountSlotID || defaultSpec.AccountConfigDir != "" {
		t.Fatalf("manual switch StartSpec = %+v, want AccountSlotID=default AccountConfigDir=\"\"", defaultSpec)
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
	if got := boundPi.resolvedAccountConfigDir(defaultSpec); got != "" {
		t.Fatalf("explicit default resolvedAccountConfigDir = %q, want \"\" (must not fall back to active work slot %q)", got, workPi)
	}

	logPath := filepath.Join(t.TempDir(), "standin-f5.jsonl")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	proc, err := boundPi.Start(context.Background(), StartSpec{
		Root:             root,
		Dir:              t.TempDir(),
		AccountSlotID:    defaultSpec.AccountSlotID,
		AccountConfigDir: defaultSpec.AccountConfigDir,
		PermissionLevel:  PermissionWorkdirWrite,
		MCPSession:       &MCPSession{URL: "http://127.0.0.1:4567/mcp", Token: "tok-f5"},
		Env:              append(os.Environ(), pirpcStandinLogEnv+"="+logPath),
	})
	if err != nil {
		t.Fatalf("boundPi.Start on explicit default spec: %v", err)
	}
	_ = proc.Close()

	recs := readPirpcLog(t, logPath)
	if len(recs) == 0 {
		t.Fatal("stand-in Pi RPC did not record boot log")
	}
	for _, kv := range recs[0].Env {
		if val, ok := strings.CutPrefix(kv, "PI_CODING_AGENT_DIR="); ok && filepath.Clean(val) == filepath.Clean(workPi) {
			t.Fatalf("Pi RPC default switch relaunched active named slot workPi=%q (env=%v)", workPi, kv)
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

func startSlotProcess(t *testing.T, c *conv) error {
	t.Helper()
	var err error
	if !c.do(func() { err = c.startProcess() }) {
		t.Fatal("conversation ended before launch")
	}
	return awaitRotation(err)
}

func TestClaudeSlotColdLaunch(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	for _, tc := range []struct {
		name, active, explicit string
		worker                 bool
	}{
		{"explicit_named_lead", "default", "slot-next", false},
		{"inherited_named_lead", "slot-next", "", false},
		{"inherited_named_worker", "slot-next", "", true},
		{"explicit_named_worker", "default", "slot-next", true},
		{"explicit_default_worker", "slot-next", "default", true},
		{"explicit_default_lead", "slot-next", "default", false},
		{"implicit_default_lead", "default", "", false},
		{"implicit_default_worker", "default", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, named := compactionSlotRegistry(t, BackendClaude)
			if err := reg.SetActive(BackendClaude, tc.active); err != nil {
				t.Fatal(err)
			}
			root, home := t.TempDir(), t.TempDir()
			b := &claudeSlotTestBackend{}
			log := &logBuffer{}
			r, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendClaude: b}, func(opts *Options) { opts.Log = log })
			if tc.worker {
				// A profile worker opens without sending a prompt, so credentials
				// can change between creation and its first launch.
				cfg := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
				if err := cfg.SetStructured(ProfilePrefix+"slot-worker", json.RawMessage(`{"backend":"claude"}`), wsconfig.ScopeGlobal); err != nil {
					t.Fatal(err)
				}
			}
			// Workers have no slot field at creation. Their explicit selection
			// is a direct Switch Now before the first prompt.
			var st State
			if tc.worker && tc.explicit != "" {
				var err error
				st, err = r.Create("slot-worker", root)
				if err != nil {
					t.Fatal(err)
				}
			}
			admit := func() error {
				if tc.worker && tc.explicit != "" {
					res, err := r.SwitchConversationAccountSlotNow(st.ID, tc.explicit)
					if err == nil && res.Mode != "immediate" {
						t.Fatalf("direct worker switch = %q", res.Mode)
					}
					return err
				}
				var err error
				if tc.worker {
					st, err = r.Create("slot-worker", root)
				} else {
					st, err = r.CreateLead(BackendClaude, root, LeadOptions{AccountSlotID: tc.explicit})
				}
				return err
			}
			target := tc.explicit
			if target == "" {
				target = tc.active
			}
			dir := named
			if target == "default" {
				dir = filepath.Join(home, ".claude")
			}
			if target != "default" || tc.explicit != "" {
				writeExpiredClaudeAuth(t, dir)
				requireClaudeSlotError(t, admit(), "claude_slot_unauthenticated")
				if tc.worker && tc.explicit != "" {
					if r.conv(st.ID).record().AccountSlotID != storedAccountSlotID(tc.active) {
						t.Fatal("failed switch changed worker slot")
					}
				} else if st.ID != "" {
					t.Fatal("failed admission created a conversation")
				}
				if b.latest() != nil {
					t.Fatal("failed admission started a process")
				}
				writeTestClaudeAuth(t, dir, "admitted")
			}
			if err := admit(); err != nil {
				t.Fatal(err)
			}
			c := r.conv(st.ID)
			if c.record().AccountSlotID != storedAccountSlotID(target) || b.latest() != nil {
				t.Fatal("creation lost the selected slot or launched prematurely")
			}
			if target != "default" {
				// Creation and first send can be arbitrarily far apart.
				if err := os.Remove(filepath.Join(named, ".credentials.json")); err != nil {
					t.Fatal(err)
				}
				requireClaudeSlotError(t, startSlotProcess(t, c), "claude_slot_unauthenticated")
				if b.latest() != nil || c.record().AccountSlotID != target {
					t.Fatal("lost credentials silently redirected the first launch")
				}
				writeTestClaudeAuth(t, named, "repaired")
			}
			if err := startSlotProcess(t, c); err != nil {
				t.Fatal(err)
			}
			starts, _, _ := b.snapshot()
			wantDir := named
			if target == "default" {
				wantDir = ""
			}
			if len(starts) != 1 || starts[0].AccountSlotID != target || starts[0].AccountConfigDir != wantDir || (starts[0].Lead == nil) != tc.worker {
				t.Fatalf("expected one %s launch on %q, got %d starts", tc.name, target, len(starts))
			}
			checks := b.checks.Load()
			if target == "default" && tc.explicit == "" && checks != 0 {
				t.Fatal("implicit default checked local credentials")
			}
			if target != "default" {
				writeExpiredClaudeAuth(t, named)
			}
			settleWarmTurn(t, r, &b.wsCompactBackend, st.ID, "warm-session")
			if state, err := r.Get(st.ID); err != nil || !state.Process {
				t.Fatalf("read warm state: process=%t, err=%v", state.Process, err)
			}
			if b.checks.Load() != checks {
				t.Fatal("steady-state turn or state query rechecked credentials")
			}
			if target != "default" {
				stopConvProcess(t, r, st.ID)
				requireClaudeSlotError(t, startSlotProcess(t, c), "claude_slot_unauthenticated")
				if tc.explicit != "" {
					if err := reg.RemoveSlot(BackendClaude, target); err != nil {
						t.Fatal(err)
					}
					requireClaudeSlotError(t, startSlotProcess(t, c), "account_slot_not_found")
				}
				if starts, _, _ := b.snapshot(); len(starts) != 1 || c.record().SessionID != "warm-session" {
					t.Fatal("failed wake launched a process or changed native identity")
				}
			}
			if strings.Contains(log.String(), expiredClaudeToken) {
				t.Fatal("credential contents leaked to runner log")
			}
		})
	}
}

func TestPiRPCSlotPreflightFailureStillUses2b(t *testing.T) {
	root, home, target := t.TempDir(), t.TempDir(), t.TempDir()
	writeTestPiAuth(t, filepath.Join(home, ".pi", "agent"), "anthropic", "source")
	writeTestPiAuth(t, target, "openai", "wrong-provider")
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "other", Harness: BackendPiRPC, ConfigDir: target}); err != nil {
		t.Fatal(err)
	}
	b := &pirpcSlotTestBackend{}
	log := &logBuffer{}
	r, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendPiRPC: b}, func(o *Options) { o.Log = log })
	st, err := r.CreateLead(BackendPiRPC, root, LeadOptions{Model: "anthropic/claude-sonnet-4-6"})
	if err != nil {
		t.Fatal(err)
	}
	settleWarmTurn(t, r, &b.wsCompactBackend, st.ID, "pi-session")
	before := r.conv(st.ID).record()
	res, err := r.SwitchConversationAccountSlotNow(st.ID, "other")
	if err != nil || res.Mode != "rotated_2b" || !strings.Contains(log.String(), "pirpc_slot_provider_unauthenticated") {
		t.Fatalf("provider preflight did not fall back to 2b: mode=%q, err=%v", res.Mode, err)
	}
	starts, _, _ := b.snapshot()
	after := r.conv(st.ID).record()
	if len(starts) != 2 || starts[1].SessionID != "" || starts[1].AccountConfigDir != target ||
		after.AccountSlotID != "other" || after.ReplyID != before.ReplyID || after.WSKey != before.WSKey {
		t.Fatal("Pi RPC fallback failed to start a fresh target session with original ws identity")
	}
}

func TestClaudeSlotRejectedPendingTarget(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	for _, target := range []string{"slot-next", "default"} {
		t.Run(target, func(t *testing.T) {
			reg, named := compactionSlotRegistry(t, BackendClaude)
			root, home := t.TempDir(), t.TempDir()
			current, currentDir, rejectedDir := "default", "", named
			if target == "default" {
				current, currentDir, rejectedDir = "slot-next", named, filepath.Join(home, ".claude")
			}
			if err := reg.SetActive(BackendClaude, current); err != nil {
				t.Fatal(err)
			}
			b := &claudeSlotTestBackend{}
			log := &logBuffer{}
			r, _ := newMultiHarnessSlotRunner(t, root, reg, home, map[string]Backend{BackendClaude: b}, func(o *Options) { o.Log = log })
			cfg := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
			if err := cfg.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			NotifyCompactionConfigChanged()
			st, err := r.CreateLead(BackendClaude, root, LeadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			c := r.conv(st.ID)
			writeExpiredClaudeAuth(t, rejectedDir)
			rev, _, err := reg.SetActiveWithRevision(BackendClaude, target)
			if err != nil {
				t.Fatal(err)
			}
			c.do(func() { c.reconcileAdoptedAccountSlot() })
			assertRevisionFailoverSlot(t, c, current, target, rev)
			settleWarmTurn(t, r, &b.wsCompactBackend, st.ID, "original")
			stopConvProcess(t, r, st.ID)
			if err := startSlotProcess(t, c); err != nil {
				t.Fatal(err)
			}
			settleWarmTurn(t, r, &b.wsCompactBackend, st.ID, "resumed")
			assertRevisionFailoverSlot(t, c, current, target, rev)

			resume := false
			if res := r.CompactWithSummary(c.record().WSKey, "", &resume, wscompact.NewLeadDraft()); res.Status != "queued" {
				t.Fatalf("compaction = %+v", res)
			}
			waitWSCompact(t, "compaction restarted on current slot", func() bool {
				starts, _, _ := b.snapshot()
				return len(starts) == 3
			})
			assertRevisionFailoverSlot(t, c, current, target, rev)
			stopConvProcess(t, r, st.ID)
			if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "clear"}}, time.Now()); err != nil {
				t.Fatal(err)
			}
			c.signalInbox()
			waitWSCompact(t, "clear delivered to current slot", func() bool {
				_, commands := b.latest().sent()
				return len(commands) == 1 && commands[0].Name == "clear"
			})
			assertRevisionFailoverSlot(t, c, current, target, rev)
			starts, _, _ := b.snapshot()
			if len(starts) != 4 || starts[1].SessionID != "original" || b.migrations.Load() != 0 {
				t.Fatalf("unexpected migration or restart sequence, starts=%d", len(starts))
			}
			for i, spec := range starts {
				if spec.AccountSlotID != current || spec.AccountConfigDir != currentDir {
					t.Fatalf("launch %d used %q, want %q", i, spec.AccountSlotID, current)
				}
			}
			if msg := log.String(); !strings.Contains(msg, "claude_slot_unauthenticated") || strings.Contains(msg, expiredClaudeToken) {
				t.Fatal("expected a sanitized pending-slot rejection in the log")
			}
		})
	}
}
