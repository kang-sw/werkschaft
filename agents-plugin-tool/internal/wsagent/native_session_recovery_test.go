package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

type missingResumeBackend struct {
	*wsCompactBackend
	failure  error
	attempts int
}

func (b *missingResumeBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	b.attempts++
	if spec.SessionID != "" || spec.SessionFile != "" {
		return nil, b.failure
	}
	return b.wsCompactBackend.Start(ctx, spec)
}

func TestMissingNativeSessionSyncFallback(t *testing.T) {
	for _, backend := range []string{BackendCodex, BackendAgy, BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			restore := func(_, _, key string, cause RestoreCause, _ []AgentChild) (string, error) {
				return fmt.Sprintf("<ws-restore>key=%s cause=%s agenda=todos children mail whiteboard</ws-restore>", key, cause), nil
			}
			r, b, id := newWSCompactTestRunner(t, t.TempDir(), backend, wsconfig.CompactionModeWS, restore)
			failure := error(&missingNativeSessionError{cause: errors.New("native history missing")})
			if backend == BackendAgy {
				failure = &acpDeadSessionError{message: "Session not found"}
			}
			proxy := &missingResumeBackend{wsCompactBackend: b, failure: failure}
			c := r.conv(id)
			c.do(func() {
				reg := r.opts.Backends[backend]
				reg.Backend = proxy
				r.opts.Backends[backend] = reg
				before := c.record()
				if err := c.update(func(rec *Record) { rec.SessionID = "expired-native"; rec.SessionFile = "expired.jsonl" }); err != nil {
					t.Error(err)
					return
				}
				if err := wslive.AppendRing(filepath.Join(c.dir, "ring"), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "original assignment"}, {Kind: wslive.RingReply, Text: "retained result evidence"}}); err != nil {
					t.Error(err)
					return
				}
				if err := c.startProcess(); err != nil {
					t.Error(err)
					return
				}
				if proxy.attempts != 2 {
					t.Errorf("starts = %d", proxy.attempts)
					return
				}
				after := c.record()
				if after.SessionID != "" || after.SessionFile != "" || before.WSKey != after.WSKey || before.ReplyID != after.ReplyID {
					t.Errorf("identity changed: before %+v after %+v", before, after)
				}
				note := c.renderPendingNote(c.compactNote)
				for _, want := range []string{"retained result evidence", "original assignment", "agenda=todos children mail whiteboard", before.WSKey, "<compaction-checkpoint"} {
					if !strings.Contains(note, want) {
						t.Errorf("missing %q in %s", want, note)
					}
				}
				if err := c.sendNativePrompt(note); err != nil {
					t.Error(err)
					return
				}
				sent, _ := b.latest().sent()
				if len(sent) != 1 || sent[0] != note {
					t.Error("checkpoint not delivered")
				}
				// No successful boundary: the same failure cannot restart forever.
				if handled, _ := c.recoverMissingNativeSession(failure); handled {
					t.Error("fallback retried twice")
				}
				c.confirmNativeSession()
				if c.resumeFallbackRetried {
					t.Error("confirmation did not reset retry latch")
				}
			})
		})
	}
}

func TestMissingNativeSessionAsyncClaudeReplaysInput(t *testing.T) {
	for _, fatal := range []bool{false, true} {
		t.Run(fmt.Sprint(fatal), func(t *testing.T) {
			h, id, old := wsWorkerHarness(t)
			c := h.runner.conv(id)
			c.do(func() {
				c.update(func(rec *Record) { rec.SessionID = "expired-claude" })
				if len(c.resumeInputs) != 1 {
					t.Errorf("startup input = %v", c.resumeInputs)
				}
				ev := Event{TurnEnd: true, TurnError: "No conversation found for session expired-claude"}
				if fatal {
					ev = Event{Fatal: errors.New("claude exited: No conversation found for session expired-claude")}
				}
				c.handle(ev)
				if !c.turn {
					t.Error("startup rejection settled the unfinished turn")
				}
			})
			eventually(t, "fallback transcript and accepted input delivered", func() bool {
				fresh := h.holder(id)
				if fresh == old {
					return false
				}
				inputs := h.userInputs(fresh)
				return len(inputs) == 1 && strings.Contains(inputs[0], "initial") && strings.Contains(inputs[0], "<compaction-checkpoint")
			})
			if h.record(id).WSKey == "" {
				t.Error("hosted key lost")
			}
		})
	}
}

func TestMissingNativeSessionStillRefusesReleasedCheckout(t *testing.T) {
	r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil)
	c := r.conv(id)
	c.do(func() {
		c.mu.Lock()
		c.releasedCheckout = c.rec.Root
		c.mu.Unlock()
		handled, err := c.recoverMissingNativeSession(&missingNativeSessionError{cause: errors.New("missing")})
		if !handled || err != nil {
			t.Errorf("fallback: %v %v", handled, err)
		}
		if err := c.startProcess(); err == nil {
			t.Error("launched in released checkout")
		}
		starts, _, _ := b.snapshot()
		if len(starts) != 0 {
			t.Errorf("launched %d processes", len(starts))
		}
	})
}

func TestMissingNativeSessionClassifiers(t *testing.T) {
	raw, err := os.ReadFile("testdata/codex-0.160.0-resume.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "no rollout found for thread id") {
		t.Fatal("fixture signature changed")
	}
	for _, tt := range []struct {
		err  error
		want bool
	}{
		{&CodexRPCError{Code: -32600, HasCode: true, Message: "no rollout found for thread id expired"}, true},
		{&CodexRPCError{Code: -32600, HasCode: true, Message: "thread not found"}, true},
		{&CodexRPCError{Code: -32600, HasCode: true, Message: "required MCP servers failed"}, false},
		{&CodexRPCError{Code: 401, HasCode: true, Message: "unauthorized"}, false},
		{errors.New("thread not found"), false},
	} {
		if got := missingCodexSession(tt.err); got != tt.want {
			t.Errorf("%v = %v", tt.err, got)
		}
	}
	for _, text := range []string{"No conversation found for session", "Session not found", "Failed to load session file"} {
		if !missingNativeSessionMessage(text) {
			t.Errorf("unrecognized %s", text)
		}
	}
	for _, text := range []string{"rate limit", "please run /login", "connection reset"} {
		if missingNativeSessionMessage(text) {
			t.Errorf("false match %s", text)
		}
	}
	dir := t.TempDir()
	for _, data := range []string{"", "bad json", `{"type":"wrong"}`} {
		path := filepath.Join(dir, "session.jsonl")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		var missing *missingNativeSessionError
		if !errors.As(checkPiResumeFile(path), &missing) {
			t.Errorf("unreadable file not classified: %q", data)
		}
	}
	path := filepath.Join(dir, "valid.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"session","id":"saved"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkPiResumeFile(path); err != nil {
		t.Fatal(err)
	}
	var missing *missingNativeSessionError
	if !errors.As(checkPiResumeFile(filepath.Join(dir, "missing")), &missing) {
		t.Fatal("missing file not classified")
	}
	cause := errors.New("cause")
	if !errors.Is(&missingNativeSessionError{cause: cause}, cause) {
		t.Fatal("error unwrap lost")
	}
}

func TestMissingNativeSessionAsyncFailureSettlesTurn(t *testing.T) {
	for _, released := range []bool{false, true} {
		t.Run(fmt.Sprint(released), func(t *testing.T) {
			r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil)
			c := r.conv(id)
			c.do(func() {
				if err := c.startProcess(); err != nil {
					t.Error(err)
					return
				}
				c.beginTurn(true)
				c.update(func(rec *Record) { rec.SessionID = "expired-claude" })
				if released {
					c.mu.Lock()
					c.releasedCheckout = c.rec.Root
					c.mu.Unlock()
				} else {
					b.mu.Lock()
					b.failStartAt = 2
					b.mu.Unlock()
				}
				c.handle(Event{Fatal: errors.New("No conversation found for session expired-claude")})
				if c.turn || c.proc != nil {
					t.Error("failed fallback left a running turn or process")
				}
				if released && !c.wakeRefused {
					t.Error("released checkout did not retain admission refusal")
				}
				starts, _, _ := b.snapshot()
				if len(starts) != 1 {
					t.Errorf("successful starts = %d, want original process only", len(starts))
				}
			})
		})
	}
}
