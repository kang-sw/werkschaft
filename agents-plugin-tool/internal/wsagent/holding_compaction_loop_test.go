package wsagent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Leave c answering k's first report, with both processes still resident.
// workerSteerFixture.handle and end deliver events synchronously on each loop.
func compactionMailPair(t *testing.T) (c, k *workerSteerFixture) {
	t.Helper()
	h, got := agentHarness(t, func(o *Options) {
		reg := o.Backends[BackendClaude]
		reg.NativeCompaction = fixtureCompaction()
		o.Backends[BackendClaude] = reg
		cfg := wsconfig.NewResolver(o.Config, nil, nil, nil)
		if err := cfg.Set(wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	})
	child, cp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent work", Tier: "medium", Authority: "workdir-write"})
	kid, kp := h.agentRunning(h.holderOf(child), AgentSpawnRequest{Prompt: "child work", Tier: "small", Authority: "workdir-write"})
	c = &workerSteerFixture{h, h.settledLoop(child), cp, got, leadParent.ReplyID}
	k = &workerSteerFixture{h, h.settledLoop(kid), kp, got, child}

	requireCompactionInterim(t, c)
	kp.reply("first report")
	if prompt := cp.nextSent(t); !strings.Contains(prompt, "(child) first report") {
		t.Fatalf("child did not take grandchild mail: %q", prompt)
	}
	// Mail admission can start c's next turn before k publishes its checkpoint.
	h.settledLoop(kid)
	requireChildStamp(t, h.record(kid), 1, TurnDone)
	if rec := h.settledLoop(child).record(); !rec.TurnOpen || len(rec.Mail)+len(rec.Reports) != 0 {
		t.Fatalf("child follow-up open=%v mail=%v reports=%v", rec.TurnOpen, rec.Mail, rec.Reports)
	}
	return c, k
}

func requireCompactionInterim(t *testing.T, c *workerSteerFixture) {
	t.Helper()
	c.end("interim")
	requireInterimCheckpoint(t, c.record(c.c.id))
	requireHoldingState(t, "waiting for grandchild", c.c, true, false)
	requireNoLeadMail(t, c.harness, c.got, c.c.id, "interim settlement")
}

func checkCompactionMail(t *testing.T, c, k *workerSteerFixture, reportable bool, release func()) {
	t.Helper()
	if open := k.record(k.c.id).TurnOpen; open != reportable {
		t.Fatalf("grandchild TurnOpen=%v, want %v", open, reportable)
	}
	if reportable {
		requireCompactionInterim(t, c)
		release()
		if prompt := c.p.nextSent(t); !strings.Contains(prompt, "(child) follow-up report") {
			t.Fatalf("expected grandchild follow-up in %q", prompt)
		}
		c.settledLoop(c.c.id)
		k.checkIdle("first report", "follow-up report")
	}

	c.end("final answer")
	requireChildStamp(t, c.record(c.c.id), 1, TurnDone)
	requireHoldingState(t, "terminal child", c.c, false, false)
	if mail := c.got.lead(); len(mail) != 1 || mail[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+c.c.id || mail[0].env.Content != "final answer" {
		t.Fatalf("expected one terminal mail from %s before cleanup, got %+v", c.c.id, mail)
	}
	if !reportable {
		release()
		k.checkIdle("first report")
	}
	rec := k.record(k.c.id)
	requireChildStamp(t, rec, rec.Sends, TurnDone)
	if st := k.c.state(); st.Status != StatusIdle || st.Compacting {
		t.Fatalf("grandchild after cleanup: status=%s compacting=%v", st.Status, st.Compacting)
	}
	if reportable {
		k.done(2, rec.Sends, "follow-up report")
	} else {
		k.done(1, 1, "first report")
	}
	c.checkIdle("final answer")
}

func TestParentMailDuringCompaction(t *testing.T) {
	for _, tc := range []struct {
		name    string
		promote bool
	}{
		{"Advisory", false},
		{"AdvisoryPromotedBySteer", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, k := compactionMailPair(t)
			startAdvisoryTurn(t, k.c, 0, "advisory")
			if sent := k.p.nextSent(t); sent != "advisory" || k.record(k.c.id).TurnOpen || k.c.state().Status != StatusRunning {
				t.Fatalf("expected a standalone advisory, got %q", sent)
			}
			if tc.promote {
				sendSteerEntry(t, k.dir, k.c.id, wsinbox.Entry{Parts: []string{"additional work"}}, k.config.Now())
				k.runner.InboxChanged(k.c.id)
				var steered []string
				wstestutil.Wait(t, "advisory accepted genuine steer", func() (bool, string) {
					steered, _ = k.p.steered()
					return len(steered) == 1 && strings.Contains(steered[0], "additional work"), fmt.Sprintf("steered=%q", steered)
				})
				k.handle(Event{UserTaken: steered[0]})
			}
			checkCompactionMail(t, c, k, tc.promote, func() { k.end("follow-up report") })
		})
	}

	for _, tc := range []struct {
		name    string
		command bool
	}{
		{"ClaudeStandalone", false},
		{"ClaudeCommandWithoutResume", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, k := compactionMailPair(t)
			if tc.command {
				resume := false
				if result := k.runner.Compact(k.keyOf(k.c.id), "", &resume); result.Status != "queued" {
					t.Fatal(result)
				}
				if sent := k.p.nextSent(t); sent != "/compact" {
					t.Fatalf("compact command = %q", sent)
				}
			}
			m := newClaudeMapper(StartSpec{})
			start := m.mapLine([]byte(`{"type":"system","subtype":"status","status":"compacting"}`), nopReplies{})
			if len(start) != 2 || !start[0].TurnStart || start[1].Live == nil || start[1].Live.Phase != wslive.CompactStart {
				t.Fatalf("Claude compact start = %+v", start)
			}
			k.handle(start...)
			if st := k.c.state(); st.Status != StatusRunning || !st.Compacting {
				t.Fatalf("Claude status=%s compacting=%v", st.Status, st.Compacting)
			}
			checkCompactionMail(t, c, k, !tc.command, func() {
				k.handle(m.mapLine([]byte(`{"type":"system","subtype":"compact_boundary"}`), nopReplies{})...)
				k.end("follow-up report")
			})
		})
	}

	for _, tc := range []struct {
		name string
		task bool
	}{
		{"CodexStandalone", false},
		{"CodexOpenTask", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, k := compactionMailPair(t)
			if tc.task {
				k.send("additional work")
				if sent := k.p.nextSent(t); !strings.Contains(sent, "additional work") {
					t.Fatalf("grandchild task = %q", sent)
				}
				if !k.settledLoop(k.c.id).record().TurnOpen {
					t.Fatal("grandchild task did not open a turn before compaction")
				}
			}
			// Map the item itself, without introducing a separate turn/started.
			m := newCodexMapper("session")
			item := codexItem{Type: "contextCompaction", ID: "compact"}
			start := m.item("turn", item, false, 0)
			if len(start) != 1 || start[0].Live == nil || start[0].Live.Phase != wslive.CompactStart {
				t.Fatalf("Codex compact start = %+v", start)
			}
			k.handle(start...)
			if st := k.c.state(); !st.Compacting || (st.Status == StatusRunning) != tc.task {
				t.Fatalf("Codex status=%s compacting=%v task=%v", st.Status, st.Compacting, tc.task)
			}
			checkCompactionMail(t, c, k, tc.task, func() {
				k.handle(m.item("turn", item, true, 0)...)
				if tc.task {
					k.end("follow-up report")
				}
			})
		})
	}
}
