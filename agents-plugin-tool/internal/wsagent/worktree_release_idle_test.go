package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWorktreeReleaseOwnedIdleChildren(t *testing.T) {
	for _, mode := range []string{"idle", "waiting", "running", "foreign_idle", "foreign_waiting", "mixed_running", "mixed_foreign", "parked"} {
		t.Run(mode, func(t *testing.T) {
			h, _ := agentHarness(t, func(o *Options) { o.ParkIdleChildren = mode == "parked" })
			parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
			key := h.record(parent).WSKey
			caller := h.holderOf(parent)
			if mode == "foreign_idle" || mode == "foreign_waiting" {
				caller = h.leadCaller()
			}
			child, proc := h.agentRunning(caller, AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "workdir-write"})
			// Put only the child in the checkout; the sublead remains active elsewhere.
			c := h.runner.conv(parent)
			outside := canonicalWorktreePath(t.TempDir())
			c.mu.Lock()
			c.canonRoot, c.canonCwd = outside, outside
			c.mu.Unlock()
			if mode != "running" {
				proc.reply("done")
				waitReleaseChildPublished(t, h, child)
				if mode == "waiting" || mode == "foreign_waiting" || mode == "parked" {
					h.asleep(child)
				}
			}
			if mode == "mixed_running" || mode == "mixed_foreign" {
				laterCaller := h.holderOf(parent)
				if mode == "mixed_foreign" {
					laterCaller = h.leadCaller()
				}
				_, _ = h.agentRunning(laterCaller, AgentSpawnRequest{Prompt: "later active occupant", Tier: "small", Authority: "workdir-write"})
			}
			if mode == "parked" {
				wstestutil.Wait(t, "child parked", func() (bool, string) {
					return h.runner.isParked(child) && !h.runner.residentConv(child), "loop still resident"
				})
			}
			err := h.runner.CloseIdleWorktreeChildren(context.Background(), h.root, key)
			wantClose := mode == "idle" || mode == "waiting" || mode == "parked"
			if (err == nil) != wantClose {
				t.Fatalf("close err=%v want success=%v", err, wantClose)
			}
			if wantClose && !proc.isClosed() {
				t.Fatal("idle child process leaked")
			}
			if closed := h.record(child).ClosedAt != ""; closed != wantClose {
				t.Fatalf("closed=%v want=%v", closed, wantClose)
			}
		})
	}
}

func waitReleaseChildPublished(t *testing.T, h *harness, child string) {
	t.Helper()
	c := h.runner.conv(child)
	wstestutil.Wait(t, "child checkpoint persisted and published", func() (bool, string) {
		rec := h.record(child)
		c.mu.Lock()
		defer c.mu.Unlock()
		return rec.LastTurn != nil && !rec.TurnOpen && c.sends > 0 && c.settled.mark == c.sends,
			"terminal record or send coverage missing"
	})
}

// Only the child occupies the checkout. Its token-bearing parent runs elsewhere.
func releaseRunningFixture(t *testing.T, configure func(*Options)) (*harness, string, string, *fakeProc, *fakeProc) {
	t.Helper()
	h, _ := agentHarness(t, configure)
	parent, ap := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	child, p := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "workdir-write"})
	outside := canonicalWorktreePath(t.TempDir())
	c := h.runner.conv(parent)
	c.mu.Lock()
	c.canonRoot, c.canonCwd = outside, outside
	c.mu.Unlock()
	// startMailWatch signals once at startup. Let the loop take that signal
	// before blocking its checkpoint or staging mail without a wake.
	worker := h.runner.conv(child)
	wstestutil.Wait(t, "child startup mail signal consumed", func() (bool, string) {
		return len(worker.mailC) == 0, "initial mailbox check pending"
	})
	return h, parent, child, ap, p
}

func releaseIdleFixture(t *testing.T, configure func(*Options)) (*harness, string, string, *fakeProc) {
	t.Helper()
	h, parent, child, _, p := releaseRunningFixture(t, configure)
	p.reply("done")
	waitReleaseChildPublished(t, h, child)
	return h, parent, child, p
}

func TestWorktreeReleaseBackgroundTaskSentinels(t *testing.T) {
	for _, tc := range []struct {
		name      string
		bgTasks   int
		wantError string
	}{
		{name: "codex and pi-rpc unknown count is quiet", bgTasks: -1},
		{name: "known background task is active", bgTasks: 1, wantError: "bg_tasks=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, parent, child, proc := releaseIdleFixture(t, nil)
			c := h.runner.conv(child)
			c.mu.Lock()
			c.bgTasks = tc.bgTasks
			c.mu.Unlock()

			err := h.runner.CloseIdleWorktreeChildren(context.Background(), h.root, h.record(parent).WSKey)
			if tc.wantError == "" {
				if err != nil {
					t.Fatalf("close with unknown background count: %v", err)
				}
				if !proc.isClosed() || h.record(child).ClosedAt == "" {
					t.Fatal("Codex-sentinel child was not closed")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "worktree.release: occupant "+child+" is active") {
				t.Fatalf("close error = %v, want active occupant refusal", err)
			}
			if !strings.Contains(err.Error(), "("+tc.wantError+")") {
				t.Fatalf("close error = %v, want diagnostic %q", err, tc.wantError)
			}
			if proc.isClosed() || h.record(child).ClosedAt != "" {
				t.Fatal("active child was closed")
			}
		})
	}
}

func releaseIdleRequest(t *testing.T, h *harness, token string) *http.Request {
	t.Helper()
	if token == "" {
		t.Fatal("missing fixture token")
	}
	body, _ := json.Marshal(map[string]any{"worktree": h.root, "close_owned_idle": true})
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:12345"+RoutePrefix+"/"+tokenRoute+"/worktree.children", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestWorktreeReleaseServeTokenIdleClose(t *testing.T) {
	for _, mode := range []string{"idle", "waiting", "running", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			h, _, child, p := releaseIdleFixture(t, nil)
			if mode == "waiting" {
				h.asleep(child)
			}
			if mode == "running" {
				if _, err := h.runner.Send(child, "wake"); err != nil {
					t.Fatal(err)
				}
				p.nextSent(t)
			}
			if mode == "foreign" {
				// A different live token holder is not this child's ancestor.
				_, _ = h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "other", Tier: "medium", Authority: "workdir-write"})
			}
			token := h.backend.start(0).WSMCP.Env[EnvPiToken]
			if mode == "foreign" {
				token = h.backend.start(h.backend.startCount() - 1).WSMCP.Env[EnvPiToken]
			}
			req := releaseIdleRequest(t, h, token)
			response := httptest.NewRecorder()
			h.runner.Handler().ServeHTTP(response, req)
			var answer struct {
				ClosedIdle bool `json:"closed_idle"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &answer); response.Code == http.StatusOK && err != nil {
				t.Fatal(err)
			}
			success := mode == "idle" || mode == "waiting"
			if success {
				if response.Code != http.StatusOK || !answer.ClosedIdle || h.record(child).ClosedAt == "" || !p.isClosed() {
					t.Fatalf("close response=%d %s", response.Code, response.Body.String())
				}
			} else if answer.ClosedIdle || h.record(child).ClosedAt != "" || !strings.Contains(response.Body.String(), "refuses") {
				t.Fatalf("refusal=%d %s", response.Code, response.Body.String())
			}
		})
	}
}

func queueReleaseMail(t *testing.T, h *harness, child string) {
	t.Helper()
	c := h.runner.conv(child)
	rec := c.record()
	// Return skips the resident watcher. Claim on the loop without starting a turn.
	if err := h.config.Mail.Return(rec.Root, rec.WSKey, []string{"queued mail"}); err != nil {
		t.Fatal(err)
	}
	if !c.do(c.claimMailNoKick) {
		t.Fatal("child exited before claiming mail")
	}
	requireReleaseMailQueued(t, c)
}

func requireReleaseMailQueued(t *testing.T, c *conv) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.turn || c.settling != nil || c.sends != 1 || c.settled.mark != c.sends ||
		c.mailWaitingLocked() || len(c.rec.Mail) != 1 || c.rec.Mail[0] != "queued mail" {
		t.Fatalf("want only queued mail: closed=%v turn=%v settling=%p sends=%d settled=%d waiting=%v mail=%q",
			c.closed, c.turn, c.settling, c.sends, c.settled.mark, c.mailWaitingLocked(), c.rec.Mail)
	}
}

func TestWorktreeReleaseQueuedMail(t *testing.T) {
	h, parent, child, p := releaseIdleFixture(t, nil)
	queueReleaseMail(t, h, child)
	err := h.runner.CloseIdleWorktreeChildren(context.Background(), h.root, h.record(parent).WSKey)
	if err == nil || !strings.Contains(err.Error(), "is active (record_mail=1)") || p.isClosed() {
		t.Fatalf("expected active refusal for queued mail: %v", err)
	}
	requireReleaseMailQueued(t, h.runner.conv(child))
}

func TestWorktreeReleaseQuietCloseRaces(t *testing.T) {
	for _, mode := range []string{"wake", "queued_mail", "self_close"} {
		t.Run(mode, func(t *testing.T) {
			entered, hold, resume := releaseBarrier(t)
			defer resume()
			h, parent, child, _, p := releaseRunningFixture(t, func(o *Options) {
				o.beforeWorktreeIdleClose = func(string) { hold() }
			})
			writing, publish := blockReleaseCheckpoint(t, h.runner.conv(child))
			defer publish()
			p.reply("done")
			wstestutil.WaitSignal(t, "checkpoint blocked", writing)
			wait := startChildRelease(t, h, parent)
			publish()
			wstestutil.WaitSignal(t, "closure passed initial validation", entered)
			if mode == "wake" {
				if _, err := h.runner.Send(child, "wake at close boundary"); err != nil {
					t.Fatal(err)
				}
				p.nextSent(t)
			} else if mode == "queued_mail" {
				queueReleaseMail(t, h, child)
			} else if _, err := h.runner.CloseConversation(child); err != nil {
				t.Fatal(err)
			}
			resume()
			err := wait.result(t)
			if mode != "self_close" {
				if err == nil || !errors.Is(err, errExpiryAborted) || !strings.Contains(err.Error(), "became active") || h.record(child).ClosedAt != "" || p.isClosed() {
					t.Fatalf("expected active refusal at close: %v", err)
				}
				wantReason := "turn_active"
				if mode == "queued_mail" {
					wantReason = "record_mail=1"
				}
				if !strings.Contains(err.Error(), wantReason) {
					t.Fatalf("close error = %v, want quiet reason %q", err, wantReason)
				}
				if mode == "queued_mail" {
					requireReleaseMailQueued(t, h.runner.conv(child))
				}
			} else if err != nil || h.record(child).ClosedAt == "" {
				t.Fatalf("self-close failed release: %v", err)
			}
		})
	}
}
