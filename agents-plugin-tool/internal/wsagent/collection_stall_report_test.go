package wsagent

import (
	"slices"
	"strings"
	"testing"
	"time"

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

	eventually(t, "timeout release notice steered to conversation parent", func() bool {
		steered, _ := pp.steered()
		return len(steered) == 1 &&
			strings.Contains(steered[0], out.Collection.ID) &&
			strings.Contains(steered[0], memberID)
	})
	if state := h.runner.CollectionRestoreState(parent); state != "" {
		t.Fatalf("expired collection retained: %s", state)
	}
	if leads := got.lead(); len(leads) != 0 {
		t.Fatalf("unexpected lead report for conversation parent: %+v", leads)
	}

	child.reply("late snapshot review result")
	eventually(t, "late report reaches conversation parent after timeout", func() bool {
		steered, _ := pp.steered()
		return len(steered) == 2 && strings.Contains(steered[1], "late snapshot review result")
	})
}

func TestCollectionTimeoutWakesLeadParentViaReportAndAlertRoutesAndDeliversLateReport(t *testing.T) {
	t.Run("report fallback route", func(t *testing.T) {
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
		eventually(t, "lead timeout notice delivered via report route", func() bool {
			leads := got.lead()
			return len(leads) == 1 &&
				strings.Contains(leads[0].Text, out.Collection.ID) &&
				strings.Contains(leads[0].Text, memberID)
		})

		child.reply("late lead snapshot result")
		eventually(t, "late child report reaches lead after timeout", func() bool {
			leads := got.lead()
			return len(leads) == 2 && leads[1].Result.Message == "late lead snapshot result"
		})
	})

	t.Run("supervisor alert mail route", func(t *testing.T) {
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
		var gotAlert alert
		alertTimer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
		defer alertTimer.Stop()
		select {
		case gotAlert = <-alerts:
		case <-alertTimer.C:
			t.Fatal("timeout release did not emit supervisor alert")
		}
		if gotAlert.parent != leadParent || !strings.Contains(gotAlert.text, out.Collection.ID) || !strings.Contains(gotAlert.text, memberID) {
			t.Fatalf("alert = %+v, want collection %s and member %s", gotAlert, out.Collection.ID, memberID)
		}
		if leads := got.lead(); len(leads) != 0 {
			t.Fatalf("supervisor alert duplicated to report callback: %+v", leads)
		}

		child.reply("late hosted lead result")
		eventually(t, "late child report reaches lead after timeout", func() bool {
			leads := got.lead()
			return len(leads) == 1 && leads[0].Result.Message == "late hosted lead result"
		})
	})
}

func TestCollectionManualReleaseEmitsNoTimeoutNoticeAndMixedTimeoutPreservesReports(t *testing.T) {
	t.Run("manual conversation release emits no notice", func(t *testing.T) {
		h, _ := agentHarness(t, nil)
		parent, pp := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
		out, err := h.runner.AgentSpawnBatch(h.holderOf(parent), AgentBatchRequest{
			Collect: true, TimeoutSec: 7200, Agents: []AgentBatchItem{collectionItem("manual child")},
		}, nil)
		if err != nil || out.Collection == nil {
			t.Fatalf("batch: %+v %v", out, err)
		}
		child := h.backend.waitProc(t, 1)
		child.nextSent(t)
		if err := h.runner.AgentCollectionRelease(h.holderOf(parent), out.Collection.ID); err != nil {
			t.Fatalf("manual release: %v", err)
		}
		if state := h.runner.CollectionRestoreState(parent); state != "" {
			t.Fatalf("released collection retained: %s", state)
		}
		child.reply("manual child result")
		eventually(t, "only child report delivered after manual release", func() bool {
			steered, _ := pp.steered()
			return len(steered) == 1 && strings.Contains(steered[0], "manual child result")
		})
	})

	t.Run("manual lead release emits no notice", func(t *testing.T) {
		h, got := agentHarness(t, nil)
		out, err := h.runner.AgentSpawnBatch(h.leadCaller(), AgentBatchRequest{
			Collect: true, TimeoutSec: 7200, Agents: []AgentBatchItem{collectionItem("manual lead child")},
		}, nil)
		if err != nil || out.Collection == nil {
			t.Fatalf("batch: %+v %v", out, err)
		}
		child := h.backend.waitProc(t, 0)
		child.nextSent(t)
		if err := h.runner.AgentCollectionRelease(h.leadCaller(), out.Collection.ID); err != nil {
			t.Fatalf("manual release: %v", err)
		}
		child.reply("manual lead result")
		eventually(t, "only child report delivered after manual lead release", func() bool {
			leads := got.lead()
			return len(leads) == 1 && leads[0].Result.Message == "manual lead result"
		})
	})

	t.Run("mixed batch delivers held report plus notice for outstanding member only", func(t *testing.T) {
		h, _ := agentHarness(t, nil)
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
		eventually(t, "alpha held in collection", func() bool {
			return strings.Contains(h.runner.CollectionRestoreState(parent), "1 held entries")
		})

		h.runner.collectionMu.Lock()
		group := h.runner.collections[out.Collection.ID]
		group.timer.Stop()
		h.runner.collectionMu.Unlock()
		group.expire()

		eventually(t, "alpha report and beta timeout notice steered together", func() bool {
			steered, _ := pp.steered()
			return len(steered) == 1 &&
				strings.Contains(steered[0], "alpha completed") &&
				strings.Contains(steered[0], out.Collection.ID) &&
				strings.Contains(steered[0], betaID) &&
				strings.Contains(steered[0], "Outstanding unreported members:") &&
				!strings.Contains(steered[0][strings.Index(steered[0], "Outstanding unreported members:"):], alphaID)
		})

		beta.reply("beta completed late")
		eventually(t, "late beta report reaches parent", func() bool {
			steered, _ := pp.steered()
			return len(steered) == 2 && slices.ContainsFunc(steered[1:], func(s string) bool {
				return strings.Contains(s, "beta completed late")
			})
		})
	})
}
