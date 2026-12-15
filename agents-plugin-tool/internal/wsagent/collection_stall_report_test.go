package wsagent

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

func TestCollectionTimeoutWakesConversationParentWithoutReportAndDeliversLateReport(t *testing.T) {
	h, got := agentHarness(t, nil)
	parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	out, err := h.runner.AgentSpawnBatch(h.holderOf(parent), AgentBatchRequest{
		Collect: true, TimeoutSec: 7200, Agents: []AgentBatchItem{collectionItem("snapshot review")},
	}, nil)
	if err != nil || out.Collection == nil || out.Collection.TimeoutSec != 7200 || len(out.Collection.Members) != 1 {
		t.Fatalf("batch: %+v %v", out, err)
	}
	memberID := out.Collection.Members[0]
	child := h.backend.waitProc(t, 1)
	child.nextSent(t) // Child has entered its review and has emitted no report.

	h.runner.collectionMu.Lock()
	group := h.runner.collections[out.Collection.ID]
	group.timer.Stop()
	h.runner.collectionMu.Unlock()

	// Fire the production timeout callback at the controlled fixture boundary.
	// No elapsed-time assertion: the separate timing test owns timer arithmetic.
	group.expire()

	wstestutil.Wait(t, "timeout release notice steered to conversation parent", func() (bool, string) {
		steered, _ := pp.steered()
		return len(steered) == 1 &&
			strings.Contains(steered[0], out.Collection.ID) &&
			strings.Contains(steered[0], memberID), fmt.Sprintf("steered=%v", steered)
	})
	if state := h.runner.CollectionRestoreState(parent); state != "" {
		t.Fatalf("expired collection retained: %s", state)
	}
	if leads := got.lead(); len(leads) != 0 {
		t.Fatalf("unexpected lead mail for conversation parent: %+v", leads)
	}
	if mails := got.forRecipient(parent); len(mails) != 1 || mails[0].env.Label != wsmailbox.SystemLabel || mails[0].env.From != "" || mails[0].env.ReplyTo != "" || mails[0].hold != nil ||
		!strings.Contains(mails[0].env.Content, out.Collection.ID) || !strings.Contains(mails[0].env.Content, memberID) {
		t.Fatalf("parent timeout notice mail = %+v", mails)
	}

	child.reply("late snapshot review result")
	wstestutil.Wait(t, "late child mail reaches conversation parent after timeout", func() (bool, string) {
		steered, _ := pp.steered()
		return len(steered) == 2 && strings.Contains(steered[1], "late snapshot review result"), fmt.Sprintf("steered=%v", steered)
	})
	if mails := got.forRecipient(parent); len(mails) != 2 || mails[1].env.From != "" || mails[1].env.ReplyTo != wsmailbox.ReplyIDPrefix+memberID || mails[1].env.Content != "late snapshot review result" || mails[1].hold != nil {
		t.Fatalf("late child mail = %+v", mails)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, memberID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "late snapshot review result" {
		t.Fatalf("late member Wait = %+v, err=%v", res, err)
	}
	if rec := h.record(memberID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("late member record = %+v", rec)
	}
	if st := h.state(memberID); st.Holding {
		t.Fatalf("late member holding = %+v", st)
	}
}

func TestCollectionTimeoutWakesLeadParentViaReportAndAlertRoutesAndDeliversLateReport(t *testing.T) {
	t.Run("child mail notice route", func(t *testing.T) {
		h, got := agentHarness(t, nil)
		out, err := h.runner.AgentSpawnBatch(h.leadCaller(), AgentBatchRequest{
			Collect: true, TimeoutSec: 7200, Agents: []AgentBatchItem{collectionItem("lead snapshot review")},
		}, nil)
		if err != nil || out.Collection == nil || len(out.Collection.Members) != 1 {
			t.Fatalf("batch: %+v %v", out, err)
		}
		memberID := out.Collection.Members[0]
		child := h.backend.waitProc(t, 0)
		child.nextSent(t)

		h.runner.collectionMu.Lock()
		group := h.runner.collections[out.Collection.ID]
		group.timer.Stop()
		h.runner.collectionMu.Unlock()

		sub := wswake.Mailbox.Subscribe()
		t.Cleanup(sub.Close)
		group.expire()

		wstestutil.WaitSignal(t, "lead mailbox wake on timeout release", sub.Hard())
		if state := h.runner.CollectionRestoreState(leadParent.ReplyID); state != "" {
			t.Fatalf("expired collection retained: %s", state)
		}
		wstestutil.Wait(t, "lead timeout notice delivered via child mail", func() (bool, string) {
			leads := got.lead()
			return len(leads) == 1 &&
				leads[0].env.Label == wsmailbox.SystemLabel &&
				leads[0].env.From == "" &&
				leads[0].env.ReplyTo == "" &&
				leads[0].hold == nil &&
				strings.Contains(leads[0].env.Content, out.Collection.ID) &&
				strings.Contains(leads[0].env.Content, memberID), fmt.Sprintf("leads=%+v", leads)
		})

		child.reply("late lead snapshot result")
		wstestutil.Wait(t, "late child mail reaches lead after timeout", func() (bool, string) {
			leads := got.lead()
			return len(leads) == 2 &&
				leads[1].recipient == leadParent.ReplyID &&
				leads[1].env.From == "" &&
				leads[1].env.ReplyTo == wsmailbox.ReplyIDPrefix+memberID &&
				leads[1].env.Content == "late lead snapshot result" &&
				leads[1].hold == nil, fmt.Sprintf("leads=%+v", leads)
		})
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if res, err := h.runner.Wait(ctx, memberID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "late lead snapshot result" {
			t.Fatalf("late lead member Wait = %+v, err=%v", res, err)
		}
		if rec := h.record(memberID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
			t.Fatalf("late lead member record = %+v", rec)
		}
		if st := h.state(memberID); st.Holding {
			t.Fatalf("late lead member holding = %+v", st)
		}
	})

	t.Run("unified child mail ignores supervisor alert hook", func(t *testing.T) {
		type alert struct {
			parent ParentRef
			text   string
		}
		alerts := make(chan alert, 4)
		h, got := agentHarness(t, func(o *Options) {
			o.SupervisorAlert = func(parent ParentRef, text string) {
				alerts <- alert{parent: parent, text: text}
				wswake.Mailbox.Wake()
			}
		})
		out, err := h.runner.AgentSpawnBatch(h.leadCaller(), AgentBatchRequest{
			Collect: true, TimeoutSec: 7200, Agents: []AgentBatchItem{collectionItem("hosted lead review")},
		}, nil)
		if err != nil || out.Collection == nil || len(out.Collection.Members) != 1 {
			t.Fatalf("batch: %+v %v", out, err)
		}
		memberID := out.Collection.Members[0]
		child := h.backend.waitProc(t, 0)
		child.nextSent(t)

		h.runner.collectionMu.Lock()
		group := h.runner.collections[out.Collection.ID]
		group.timer.Stop()
		h.runner.collectionMu.Unlock()

		sub := wswake.Mailbox.Subscribe()
		t.Cleanup(sub.Close)
		group.expire()

		wstestutil.WaitSignal(t, "hosted lead mailbox wake on timeout release", sub.Hard())
		if state := h.runner.CollectionRestoreState(leadParent.ReplyID); state != "" {
			t.Fatalf("expired collection retained: %s", state)
		}
		wstestutil.Wait(t, "hosted lead timeout notice delivered via child mail", func() (bool, string) {
			leads := got.lead()
			return len(leads) == 1 &&
				leads[0].env.Label == wsmailbox.SystemLabel &&
				leads[0].env.From == "" &&
				leads[0].env.ReplyTo == "" &&
				leads[0].hold == nil &&
				strings.Contains(leads[0].env.Content, out.Collection.ID) &&
				strings.Contains(leads[0].env.Content, memberID), fmt.Sprintf("leads=%+v", leads)
		})
		select {
		case gotAlert := <-alerts:
			t.Fatalf("collection timeout unexpectedly called SupervisorAlert: %+v", gotAlert)
		default:
		}

		child.reply("late hosted lead result")
		wstestutil.Wait(t, "late child mail reaches lead after timeout", func() (bool, string) {
			leads := got.lead()
			return len(leads) == 2 &&
				leads[1].recipient == leadParent.ReplyID &&
				leads[1].env.From == "" &&
				leads[1].env.ReplyTo == wsmailbox.ReplyIDPrefix+memberID &&
				leads[1].env.Content == "late hosted lead result" &&
				leads[1].hold == nil, fmt.Sprintf("leads=%+v", leads)
		})
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if res, err := h.runner.Wait(ctx, memberID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "late hosted lead result" {
			t.Fatalf("late hosted member Wait = %+v, err=%v", res, err)
		}
		if rec := h.record(memberID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
			t.Fatalf("late hosted member record = %+v", rec)
		}
		if st := h.state(memberID); st.Holding {
			t.Fatalf("late hosted member holding = %+v", st)
		}
	})
}

func TestCollectionManualReleaseEmitsNoTimeoutNoticeAndMixedTimeoutPreservesReports(t *testing.T) {
	t.Run("manual conversation release emits no notice", func(t *testing.T) {
		h, got := agentHarness(t, nil)
		parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
		out, err := h.runner.AgentSpawnBatch(h.holderOf(parent), AgentBatchRequest{
			Collect: true, TimeoutSec: 7200, Agents: []AgentBatchItem{collectionItem("manual child")},
		}, nil)
		if err != nil || out.Collection == nil {
			t.Fatalf("batch: %+v %v", out, err)
		}
		memberID := out.Collection.Members[0]
		child := h.backend.waitProc(t, 1)
		child.nextSent(t)
		if err := h.runner.AgentCollectionRelease(h.holderOf(parent), out.Collection.ID); err != nil {
			t.Fatalf("manual release: %v", err)
		}
		if state := h.runner.CollectionRestoreState(parent); state != "" {
			t.Fatalf("released collection retained: %s", state)
		}
		h.runner.conv(parent).do(func() {})
		if steered, _ := pp.steered(); len(steered) != 0 || len(got.forRecipient(parent)) != 0 {
			t.Fatalf("manual release emitted unexpected notice: steered=%v mails=%+v", steered, got.forRecipient(parent))
		}
		child.reply("manual child result")
		wstestutil.Wait(t, "only child mail delivered after manual release", func() (bool, string) {
			steered, _ := pp.steered()
			return len(steered) == 1 && strings.Contains(steered[0], "manual child result"), fmt.Sprintf("steered=%v", steered)
		})
		if mails := got.forRecipient(parent); len(mails) != 1 || mails[0].env.From != "" || mails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+memberID || mails[0].env.Label != "" || mails[0].env.Content != "manual child result" || mails[0].hold != nil {
			t.Fatalf("child mail after manual release = %+v", mails)
		}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if res, err := h.runner.Wait(ctx, memberID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "manual child result" {
			t.Fatalf("manual child Wait = %+v, err=%v", res, err)
		}
		if rec := h.record(memberID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
			t.Fatalf("manual child record = %+v", rec)
		}
		if st := h.state(memberID); st.Holding {
			t.Fatalf("manual child holding = %+v", st)
		}
	})

	t.Run("manual lead release emits no notice", func(t *testing.T) {
		h, got := agentHarness(t, nil)
		out, err := h.runner.AgentSpawnBatch(h.leadCaller(), AgentBatchRequest{
			Collect: true, TimeoutSec: 7200, Agents: []AgentBatchItem{collectionItem("manual lead child")},
		}, nil)
		if err != nil || out.Collection == nil {
			t.Fatalf("batch: %+v %v", out, err)
		}
		memberID := out.Collection.Members[0]
		child := h.backend.waitProc(t, 0)
		child.nextSent(t)
		if err := h.runner.AgentCollectionRelease(h.leadCaller(), out.Collection.ID); err != nil {
			t.Fatalf("manual release: %v", err)
		}
		if state := h.runner.CollectionRestoreState(leadParent.ReplyID); state != "" {
			t.Fatalf("released collection retained: %s", state)
		}
		if leads := got.lead(); len(leads) != 0 {
			t.Fatalf("manual lead release emitted unexpected notice: %+v", leads)
		}
		child.reply("manual lead result")
		wstestutil.Wait(t, "only child mail delivered after manual lead release", func() (bool, string) {
			leads := got.lead()
			return len(leads) == 1 && leads[0].env.Content == "manual lead result", fmt.Sprintf("leads=%+v", leads)
		})
		if leads := got.lead(); len(leads) != 1 || leads[0].recipient != leadParent.ReplyID || leads[0].env.From != "" || leads[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+memberID || leads[0].env.Label != "" || leads[0].hold != nil {
			t.Fatalf("lead mail after manual release = %+v", leads)
		}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if res, err := h.runner.Wait(ctx, memberID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "manual lead result" {
			t.Fatalf("manual lead member Wait = %+v, err=%v", res, err)
		}
		if rec := h.record(memberID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
			t.Fatalf("manual lead member record = %+v", rec)
		}
		if st := h.state(memberID); st.Holding {
			t.Fatalf("manual lead member holding = %+v", st)
		}
	})

	t.Run("mixed batch delivers held report plus notice for outstanding member only", func(t *testing.T) {
		h, got := agentHarness(t, nil)
		parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
		out, err := h.runner.AgentSpawnBatch(h.holderOf(parent), AgentBatchRequest{
			Collect: true, TimeoutSec: 7200, Agents: []AgentBatchItem{collectionItem("alpha"), collectionItem("beta")},
		}, nil)
		if err != nil || out.Collection == nil || len(out.Collection.Members) != 2 {
			t.Fatalf("batch: %+v %v", out, err)
		}
		var alpha, beta *fakeProc
		alphaID, betaID := out.Collection.Members[0], out.Collection.Members[1]
		for i := 1; i <= 2; i++ {
			p := h.backend.waitProc(t, i)
			if strings.Contains(p.nextSent(t), "alpha") {
				alpha = p
			} else {
				beta = p
			}
		}
		if alpha == nil || beta == nil {
			t.Fatal("missing batch child process")
		}
		alpha.reply("alpha completed")
		wstestutil.Wait(t, "alpha held in collection", func() (bool, string) {
			state := h.runner.CollectionRestoreState(parent)
			return strings.Contains(state, "1 held entries") && len(got.forRecipient(parent)) == 1, state
		})
		if mails := got.forRecipient(parent); len(mails) != 1 || mails[0].env.From != "" || mails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+alphaID || mails[0].env.Content != "alpha completed" || mails[0].hold == nil || !mails[0].hold.Held() {
			t.Fatalf("held alpha mail = %+v", mails)
		}
		h.runner.conv(parent).do(func() {})
		if steered, _ := pp.steered(); len(steered) != 0 {
			t.Fatalf("alpha reached the parent before timeout: %v", steered)
		}

		h.runner.collectionMu.Lock()
		group := h.runner.collections[out.Collection.ID]
		group.timer.Stop()
		h.runner.collectionMu.Unlock()
		group.expire()

		wstestutil.Wait(t, "alpha child mail and beta timeout notice steered to parent", func() (bool, string) {
			steered, _ := pp.steered()
			if len(steered) != 2 {
				return false, fmt.Sprintf("steered=%v", steered)
			}
			hasAlpha := slices.ContainsFunc(steered, func(s string) bool {
				return strings.Contains(s, "alpha completed")
			})
			var notice string
			for _, s := range steered {
				if strings.Contains(s, out.Collection.ID) {
					notice = s
					break
				}
			}
			return hasAlpha && notice != "" &&
				strings.Contains(notice, betaID) &&
				strings.Contains(notice, "Outstanding unreported members:") &&
				!strings.Contains(notice[strings.Index(notice, "Outstanding unreported members:"):], alphaID), fmt.Sprintf("steered=%v", steered)
		})
		if mails := got.forRecipient(parent); len(mails) != 2 || mails[0].hold == nil || mails[0].hold.Held() ||
			mails[1].env.Label != wsmailbox.SystemLabel || mails[1].env.From != "" || mails[1].env.ReplyTo != "" || mails[1].hold != nil ||
			!strings.Contains(mails[1].env.Content, out.Collection.ID) || !strings.Contains(mails[1].env.Content, betaID) ||
			strings.Contains(mails[1].env.Content[strings.Index(mails[1].env.Content, "Outstanding unreported members:"):], alphaID) {
			t.Fatalf("parent mails on mixed timeout = %+v", mails)
		}

		beta.reply("beta completed late")
		wstestutil.Wait(t, "late beta child mail reaches parent", func() (bool, string) {
			steered, _ := pp.steered()
			return len(steered) == 3 && slices.ContainsFunc(steered[2:], func(s string) bool {
				return strings.Contains(s, "beta completed late")
			}), fmt.Sprintf("steered=%v", steered)
		})
		if mails := got.forRecipient(parent); len(mails) != 3 || mails[2].env.From != "" || mails[2].env.ReplyTo != wsmailbox.ReplyIDPrefix+betaID || mails[2].env.Content != "beta completed late" || mails[2].hold != nil {
			t.Fatalf("late beta child mail = %+v", mails)
		}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		for _, tc := range []struct {
			id   string
			want string
		}{
			{alphaID, "alpha completed"},
			{betaID, "beta completed late"},
		} {
			if res, err := h.runner.Wait(ctx, tc.id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != tc.want {
				t.Fatalf("member %s Wait = %+v, err=%v", tc.id, res, err)
			}
			if rec := h.record(tc.id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
				t.Fatalf("member %s record = %+v", tc.id, rec)
			}
			if st := h.state(tc.id); st.Holding {
				t.Fatalf("member %s holding = %+v", tc.id, st)
			}
		}
	})
}
