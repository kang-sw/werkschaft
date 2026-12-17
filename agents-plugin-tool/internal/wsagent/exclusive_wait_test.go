package wsagent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

const (
	waitEvent = "exec:exec_queued:exclusive-wait-nudge:"
	waitBody  = "[ws exec] exec_queued is still queued after 95m. Non-exclusive active: 2, non-exclusive queued: 1, exclusive ahead: 0. Use ws/exec.stop and resubmit without exclusive: true."
)

func requireWaitAdmission(t *testing.T, r *Runner, owner ExecOwner, event, body string, want CompletionOutcome) {
	t.Helper()
	if got, err := r.AdmitCompletion(owner.ID, owner.Gen, event, body); err != nil || got != want {
		t.Fatalf("AdmitCompletion(%q, gen %d) = %v, %v, want %v", event, owner.Gen, got, err, want)
	}
}

func TestExclusiveWaitHeldAdmission(t *testing.T) {
	h := newHarness(t, map[string]string{"chat": chatProfile})
	id := h.create("chat").ID
	// The process has no live steer support, so we can inspect the entire held batch.
	if _, err := h.runner.Send(id, "working"); err != nil {
		t.Fatal(err)
	}
	p := h.backend.waitProc(t, 0)
	_ = p.nextSent(t)
	c := h.settledLoop(id)
	owner, err := h.runner.ExecOwner(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{
		strings.TrimSuffix(waitEvent, ":"), waitEvent, waitEvent + "0", waitEvent + "-1", waitEvent + "+3",
		waitEvent + "03", waitEvent + "3.0", waitEvent + "3:exit", waitEvent + " 3", waitEvent + "3 ",
		waitEvent + "999999999999999999999", "exec::exclusive-wait-nudge:3",
		"exec:a:b:exclusive-wait-nudge:3", "exec:a b:exclusive-wait-nudge:3", "system:" + waitEvent + "3",
	} {
		if out, err := h.runner.AdmitCompletion(id, owner.Gen, event, waitBody); err == nil {
			t.Errorf("malformed event %q admitted as %v", event, out)
		}
	}
	if _, err := h.runner.Send(id, waitBody); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, step := range []string{"1", "3", "4", "12"} {
		requireWaitAdmission(t, h.runner, owner, waitEvent+step, waitBody, CompletionAccepted)
		requireWaitAdmission(t, h.runner, owner, waitEvent+step, "updated counts", CompletionDuplicate)
		keys = append(keys, "system:"+waitEvent+step)
	}
	h.settledLoop(id)
	held, err := wsinbox.Held(c.inbox)
	if err != nil || len(held) != len(keys)+1 {
		t.Fatalf("held batch = %+v, %v", held, err)
	}
	for i, key := range keys {
		e := held[i].Entry
		if e.EventID != key || !e.SystemNotice || !e.Steer || e.User || !slices.Equal(e.Parts, []string{waitBody}) {
			t.Fatalf("held reminder %d = %+v", i, e)
		}
	}
	if spoof := held[len(keys)].Entry; spoof.SystemNotice || spoof.EventID != "" || !spoof.User || spoof.Steer {
		t.Fatalf("user copy gained notice privileges: %+v", spoof)
	}
	c.mu.Lock()
	n := c.heldExec
	c.mu.Unlock()
	if n != 0 || countExecNotices(held) != 0 {
		t.Fatalf("reminders counted as completions: cached %d, scanned %d", n, countExecNotices(held))
	}
	if got := h.record(id).AcceptedEvents; !slices.Equal(got, keys) {
		t.Fatalf("accepted history = %q, want %q", got, keys)
	}
}

func TestExclusiveWaitCrashBeforeHistory(t *testing.T) {
	for _, state := range []string{"held", "drained"} {
		t.Run(state, func(t *testing.T) {
			h := newHarness(t, map[string]string{"chat": chatProfile})
			id := h.create("chat").ID
			owner, err := h.runner.ExecOwner(id)
			if err != nil {
				t.Fatal(err)
			}
			h.runner.Close()
			// Publish only the inbox write. No runner is alive to persist AcceptedEvents.
			inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))
			const key = "system:" + waitEvent + "3"
			entry := wsinbox.Entry{Parts: []string{waitBody}, EventID: key, Steer: true, SystemNotice: true}
			if _, _, err := wsinbox.Send(inbox, entry, time.Unix(100, 0)); err != nil {
				t.Fatal(err)
			}
			if state == "drained" {
				if got, err := wsinbox.DrainSteer(inbox); err != nil || len(got) != 1 {
					t.Fatalf("drain = %+v, %v", got, err)
				}
			}
			h.start()
			if got := h.record(id).AcceptedEvents; len(got) != 0 {
				t.Fatalf("unexpected accepted history before retry: %q", got)
			}
			requireWaitAdmission(t, h.runner, owner, waitEvent+"3", "retry", CompletionDuplicate)
			if got, err := wsinbox.EventIDs(inbox); err != nil || !slices.Equal(got, []string{key}) {
				t.Fatalf("retained IDs = %q, %v", got, err)
			}
			requireWaitAdmission(t, h.runner, owner, waitEvent+"4", "exec_queued still queued at 120m", CompletionAccepted)
			p := h.backend.waitProc(t, 0)
			sent := p.nextSent(t)
			wantPrevious := 0
			if state == "held" {
				wantPrevious = 1
			}
			if strings.Count(sent, waitBody) != wantPrevious || strings.Count(sent, "120m") != 1 || strings.Contains(sent, "<ws:exec") {
				t.Fatalf("after recovery: %q", sent)
			}
			h.settledLoop(id)
			if got := h.record(id).AcceptedEvents; !slices.Equal(got, []string{"system:" + waitEvent + "4"}) {
				t.Fatalf("accepted history after recovery: %q", got)
			}
		})
	}
}

func TestExclusiveWaitGenerationFence(t *testing.T) {
	h := newLeadHarness(t).start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	owner, err := h.runner.ExecOwner(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatal(err)
	}
	requireWaitAdmission(t, h.runner, owner, waitEvent+"3", waitBody, CompletionSuppressed)
	if _, err := h.runner.Reopen(id); err != nil {
		t.Fatal(err)
	}
	requireWaitAdmission(t, h.runner, owner, waitEvent+"3", waitBody, CompletionSuppressed)
	fresh, err := h.runner.ExecOwner(id)
	if err != nil || fresh.Gen == owner.Gen {
		t.Fatalf("reopened owner = %+v, %v", fresh, err)
	}
	requireWaitAdmission(t, h.runner, fresh, waitEvent+"3", waitBody, CompletionAccepted)
}

func TestExclusiveWaitWorkerSteer(t *testing.T) {
	for _, path := range []string{"live", "requeued"} {
		t.Run(path, func(t *testing.T) {
			f := newWorkerSteerFixture(t)
			id := f.c.id
			before := f.record(id)
			owner, err := f.runner.ExecOwner(id)
			if err != nil {
				t.Fatal(err)
			}
			requireWaitAdmission(t, f.runner, owner, waitEvent+"3", waitBody, CompletionAccepted)
			f.settledLoop(id)
			steers, _ := f.p.steered()
			if len(steers) != 1 || !strings.Contains(steers[0], waitBody) || strings.Contains(steers[0], "<ws:exec") {
				t.Fatalf("steers = %q", steers)
			}
			if path == "live" {
				f.accept(steers[0])
			} else {
				f.end("first")
				f.handle(Event{SteerAnswer: &SteerAnswer{Text: steers[0], Refusal: "busy"}})
				if got := f.p.nextSent(t); strings.Count(got, waitBody) != 1 || strings.Contains(got, "<ws:exec") {
					t.Fatalf("requeued prompt = %q", got)
				}
			}
			f.settledLoop(id)
			if rec := f.record(id); rec.LatestInstruction != before.LatestInstruction || rec.InitialPrompt != before.InitialPrompt {
				t.Fatalf("notice became a worker instruction: %q / %q", rec.InitialPrompt, rec.LatestInstruction)
			}
			f.end("done")
			var notices int
			for _, ev := range readConvRing(t, f.dir, id) {
				if ev.Cause == "background_exit" {
					t.Fatalf("false completion: %+v", ev)
				}
				if ev.Kind == wslive.RingUser {
					notices += strings.Count(ev.Text, waitBody)
				}
			}
			// The ring records the steer write before its receipt. A late
			// refusal records the fallback prompt too, under the same admission.
			want := 1
			if path == "requeued" {
				want++
			}
			if notices != want || !slices.Equal(f.record(id).AcceptedEvents, []string{"system:" + waitEvent + "3"}) {
				t.Fatalf("notice attempts = %d, want %d for one accepted event", notices, want)
			}
		})
	}
}

func TestExclusiveWaitAcceptedHistoryAfterTrim(t *testing.T) {
	h := newHarness(t, map[string]string{"chat": chatProfile})
	id := h.create("chat").ID
	owner, err := h.runner.ExecOwner(id)
	if err != nil {
		t.Fatal(err)
	}
	requireWaitAdmission(t, h.runner, owner, waitEvent+"3", waitBody, CompletionAccepted)
	p := h.backend.waitProc(t, 0)
	_ = p.nextSent(t)
	p.reply("seen")
	eventually(t, "notice turn settled", func() bool { return h.state(id).Status == StatusIdle })
	inbox := h.settledLoop(id).inbox
	h.runner.Close()
	// Simulate retention trimming the drained entry. The record alone must
	// now suppress step 3 without suppressing the next boundary.
	drained, err := wsinbox.Drained(inbox)
	if err != nil || len(drained) != 1 {
		t.Fatalf("drained = %+v, %v", drained, err)
	}
	if err := os.Remove(filepath.Join(wsinbox.DrainedDir(inbox), drained[0].Name)); err != nil {
		t.Fatal(err)
	}
	h.start()
	if ids, err := wsinbox.EventIDs(inbox); err != nil || len(ids) != 0 {
		t.Fatalf("unexpected retained inbox IDs: %q, %v", ids, err)
	}
	requireWaitAdmission(t, h.runner, owner, waitEvent+"3", waitBody, CompletionDuplicate)
	requireWaitAdmission(t, h.runner, owner, waitEvent+"4", "still queued at 120m", CompletionAccepted)
}
