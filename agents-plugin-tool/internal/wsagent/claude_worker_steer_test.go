package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Exercise the worker mapper and runner together: CLI versions may echo a
// plain user message or omit it, but neither variant acknowledges stdin steers.
func TestClaudeWorkerSteerSources(t *testing.T) {
	for _, echo := range []bool{false, true} {
		t.Run(fmt.Sprintf("echo=%v", echo), func(t *testing.T) {
			h, got := newHeldWorkerHarness(t)
			child, holder := spawnRecoveryWorker(t, h)
			c := h.runner.conv(child.ID)
			h.mail.deliver(h.record(child.ID).WSKey, "parent mail")
			wstestutil.Wait(t, "mail stdin", func() (bool, string) { in := h.userInputs(holder); return len(in) == 2, fmt.Sprint(in) })
			for i, entry := range []wsinbox.Entry{
				{Parts: []string{"Capability grant"}, SystemNotice: true},
				{Parts: []string{sampleExecNotice("worker_exec", "echo ok", "ok")}, EventID: "exec:worker_exec:exit"},
				{Parts: []string{"user steer"}},
			} {
				sendSteerEntry(t, h.dir, child.ID, entry, time.Now())
				h.runner.InboxChanged(child.ID)
				wstestutil.Wait(t, "inbox stdin", func() (bool, string) { in := h.userInputs(holder); return len(in) == i+3, fmt.Sprint(in) })
			}
			if rec := h.record(child.ID); rec.InitialPrompt != "work" || !strings.Contains(rec.LatestInstruction, "user steer") || strings.Contains(rec.LatestInstruction, "Capability grant") || strings.Contains(rec.LatestInstruction, "worker_exec") {
				t.Fatalf("worker instruction polluted by notices: %q / %q", rec.InitialPrompt, rec.LatestInstruction)
			}
			inputs := h.userInputs(holder)
			for i, want := range []string{"parent mail", "Capability grant", "worker_exec", "user steer"} {
				if !strings.Contains(inputs[i+1], want) {
					t.Fatalf("FIFO inputs=%q", inputs)
				}
			}
			h.holders.out(holder, `{"type":"assistant","message":{"id":"steer-msg","role":"assistant","content":[{"type":"tool_use","id":"steer-tool","name":"Read","input":{"file_path":"test.txt"}}]}}`)
			if echo {
				raw, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "user steer"}})
				h.holders.out(holder, string(raw))
			}
			// A tool result must continue to pass through the worker mapper in either
			// echo variant; it is not a plain-user acceptance acknowledgement.
			h.holders.out(holder, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"steer-tool","content":"ok"}]}}`)
			h.quiesce(child.ID)
			if rec := h.record(child.ID); len(rec.Steered) != 0 || len(rec.Mail) != 0 || len(rec.Queued) != 0 {
				t.Fatalf("unconfirmed success journal=%+v", rec)
			}
			users := strings.Join(ringTexts(h.ring(child.ID), wslive.RingUser), "\n")
			if strings.Count(users, "user steer") != 1 {
				t.Fatalf("echo duplicated user steer: %q", users)
			}
			for _, text := range []string{"parent mail", "Capability grant", "worker_exec", "user steer"} {
				count := 0
				for _, event := range h.ring(child.ID) {
					raw, _ := json.Marshal(event)
					if strings.Contains(string(raw), text) {
						count++
					}
				}
				if count != 1 {
					t.Fatalf("live event count for %q = %d", text, count)
				}
			}

			c.doT(t, func(failf func(string, ...any)) {
				if !c.turn || c.compactInternalTurn {
					failf("steer lost running reportable turn")
				}
			})
			if h.state(child.ID).Holding {
				t.Fatal("running stdin steer entered Holding")
			}
			h.holders.out(holder, recoveryWorkerReply("handled")...)
			h.idle(child.ID)
			h.quiesce(child.ID)
			toolEvidence := false
			for _, rec := range h.ring(child.ID) {
				if rec.Kind == wslive.RingTools {
					toolEvidence = true
				}
			}
			if !toolEvidence {
				t.Fatal("worker tool result missing from settled ring")
			}
			if len(h.userInputs(holder)) != 5 || len(got.list()) != 1 {
				t.Fatalf("extra turn/completion inputs=%q mail=%+v", h.userInputs(holder), got.list())
			}
		})
	}
}

func TestClaudeWorkerSteerGenuineAdvisoryGate(t *testing.T) {
	h, _ := newHeldWorkerHarness(t)
	child, holder := spawnRecoveryWorker(t, h)
	c := h.runner.conv(child.ID)
	before := h.record(child.ID).LatestInstruction
	c.do(func() { c.compactInternalTurn = true })
	sendSteerEntry(t, h.dir, child.ID, wsinbox.Entry{Parts: []string{"grant notice"}, SystemNotice: true}, time.Now())
	// Process the notification synchronously before making the negative assertion.
	c.do(func() { c.inboxChanged() })
	if len(h.userInputs(holder)) != 1 {
		t.Fatal("notice entered internal advisory")
	}
	c.doT(t, func(failf func(string, ...any)) {
		if !c.compactInternalTurn {
			failf("notice promoted advisory")
		}
	})
	if h.record(child.ID).LatestInstruction != before {
		t.Fatal("notice changed worker instruction")
	}
	sendSteerEntry(t, h.dir, child.ID, wsinbox.Entry{Parts: []string{"genuine instruction"}}, time.Now())
	c.do(func() { c.inboxChanged() })
	wstestutil.Wait(t, "mixed stdin steer", func() (bool, string) { in := h.userInputs(holder); return len(in) == 2, fmt.Sprint(in) })
	in := h.userInputs(holder)[1]
	if !strings.Contains(in, "grant notice") || !strings.Contains(in, "genuine instruction") {
		t.Fatalf("mixed drain=%q", in)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.compactInternalTurn {
			failf("genuine steer failed to promote advisory")
		}
	})
	latest := h.record(child.ID).LatestInstruction
	if !strings.Contains(latest, "genuine instruction") || strings.Contains(latest, "grant notice") {
		t.Fatalf("mixed worker instruction=%q", latest)
	}
}

// The hard-cap abort fence admits neither mail nor inbox into the retiring
// turn; clearing it lets the same held inputs reach the next admissible turn.
func TestClaudeWorkerSteerAbortFence(t *testing.T) {
	h, _ := newHeldWorkerHarness(t)
	child, holder := spawnRecoveryWorker(t, h)
	c := h.runner.conv(child.ID)
	c.do(func() { c.turnAlarmCheckOnly = true })
	sendSteerEntry(t, h.dir, child.ID, wsinbox.Entry{Parts: []string{"fenced user"}}, time.Now())
	c.doT(t, func(failf func(string, ...any)) {
		c.inboxChanged()
		if c.steerMail(ClaimedMail{Text: "fenced mail"}) {
			failf("mail crossed abort fence")
		}
		if !c.turnAlarmCheckOnly {
			failf("steer cleared abort fence")
		}
	})
	if len(h.userInputs(holder)) != 1 {
		t.Fatal("stdin crossed abort fence")
	}
	if h.state(child.ID).Holding {
		t.Fatal("running fenced turn entered Holding")
	}
	c.do(func() { c.turnAlarmCheckOnly = false; c.inboxChanged() })
	wstestutil.Wait(t, "held user input after fence", func() (bool, string) { in := h.userInputs(holder); return len(in) == 2, fmt.Sprint(in) })
}
