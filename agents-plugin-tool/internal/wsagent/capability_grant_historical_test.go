package wsagent

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const historicalGrantStamp = "2026-12-01T12:00:00Z"

func seedHistoricalGrant(t *testing.T, h *leadHarness, target, by, id string) {
	t.Helper()
	dir := wsdashboard.SessionDir(h.dir, target)
	grants := capabilityGrants{
		NextID:    2,
		BaseLevel: PermissionReadOnly,
		Active: []capabilityGrant{{
			ID: id, By: by, At: historicalGrantStamp,
			Commands: []string{"make"}, Note: "historical removal probe",
		}},
	}
	if err := writePermissionSelectionBody(dir, PermissionReadOnly, false, false, &grants, strategyKeep); err != nil {
		t.Fatal(err)
	}
}

func assertHistoricalGrantRemoved(t *testing.T, h *leadHarness, fixture settledHistoryFixture, grantID, reason string) {
	t.Helper()
	dir := wsdashboard.SessionDir(h.dir, fixture.id)
	wstestutil.Wait(t, "historical grant removal persisted", func() (bool, string) {
		grants := h.runner.grantsOf(fixture.id, dir)
		if len(grants.Active) != 0 {
			return false, fmt.Sprintf("active=%+v", grants.Active)
		}
		for _, event := range grants.History {
			if event.ID == grantID && event.Reason == reason {
				return true, ""
			}
		}
		return false, fmt.Sprintf("history=%+v", grants.History)
	})
	raw, err := readPermissionFile(filepath.Join(dir, wsdashboard.SessionPermissionFileName))
	if err != nil {
		t.Fatal(err)
	}
	grants, err := parseCapabilityGrants(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(grants.Active) != 0 || len(grants.History) == 0 {
		t.Fatalf("reloaded historical grant state = %+v", grants)
	}
	last := grants.History[len(grants.History)-1]
	if last.ID != grantID || last.Reason != reason || last.Op != "revoke" {
		t.Fatalf("reloaded historical grant event = %+v", last)
	}
	if live := h.runner.liveCapabilityGrants(fixture.id, dir); len(live.ReadRoots) != 0 || len(live.WriteRoots) != 0 || len(live.Programs) != 0 {
		t.Fatalf("historical live grant reach = %+v", live)
	}
	assertSettledHistoryUnchanged(t, h, []settledHistoryFixture{fixture})
	if h.runner.isParked(fixture.id) || h.runner.resident(fixture.id) != nil {
		t.Fatal("historical target became parked or resident")
	}
	state, err := h.runner.Get(fixture.id)
	if err != nil || state.Status != StatusIdle || state.Process {
		t.Fatalf("historical target state = %+v, err=%v", state, err)
	}
}

func assertNoHistoricalHolderOps(t *testing.T, h *leadHarness, id string) {
	t.Helper()
	for _, op := range h.holders.opList() {
		if strings.Contains(op, id) {
			t.Fatalf("historical target holder changed: %v", h.holders.opList())
		}
	}
}

func TestCapabilityGrantHistorical(t *testing.T) {
	t.Run("explicit_revoke_passive_wake", func(t *testing.T) {
		h := newLeadHarness(t)
		h.opts.heartbeat = time.Hour
		h.opts.Now = coreHistoryClock()
		h.globalProfile("fixture", `{"backend":"claude"}`)
		target := writeSettledHistoryFixture(t, h, 1, "histgrantrevoke", BackendClaude,
			"gc-102030405060708090a0b0c0d0e0f701-2", false, &leadParent,
			historicalGrantStamp, historicalGrantStamp, "2026-12-01T12:01:00Z", nil)
		seedHistoricalGrant(t, h, target.id, leadParent.ReplyID, "g1")

		h.startAt("http://127.0.0.1:1")
		wstestutil.WaitSignal(t, "historical startup rejoin", h.runner.rejoined)
		beforeOps := h.holders.opList()
		caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
		if result, err := h.runner.AgentRevoke(caller, AgentRevokeRequest{Address: AgentAddress(target.id), GrantID: "g1"}); err != nil || len(result.Revoked) != 1 || result.Revoked[0] != "g1" {
			t.Fatalf("historical explicit revoke = %+v, err=%v", result, err)
		}
		assertHistoricalGrantRemoved(t, h, target, "g1", GrantReasonExplicit)
		if got := h.holders.opList(); !slices.Equal(got, beforeOps) {
			t.Fatalf("historical revoke changed holder operations: before=%v after=%v", beforeOps, got)
		}

		slot := h.runner.permissionSlotIfPresent(target.id, wsdashboard.SessionDir(h.dir, target.id))
		if slot == nil {
			t.Fatal("historical revoke did not retain permission slot")
		}
		slot.mu.Lock()
		staged := len(slot.grantRemovalNotices)
		slot.mu.Unlock()
		if staged == 0 {
			t.Fatal("historical revoke did not stage a passive removal notice")
		}

		if _, err := h.runner.Send(target.id, "genuine historical wake"); err != nil {
			t.Fatal(err)
		}
		var freshHolder string
		wstestutil.Wait(t, "historical wake holder", func() (bool, string) {
			rec, err := h.readRecord(target.id)
			if err != nil {
				return false, err.Error()
			}
			freshHolder = rec.HolderID
			return freshHolder != "" && freshHolder != target.holder && rec.HostPID != 0, fmt.Sprintf("record=%+v", rec)
		})
		h.quiesce(target.id)
		wstestutil.Wait(t, "historical removal delivered passively", func() (bool, string) {
			inputs := strings.Join(h.userInputs(freshHolder), "\n")
			return strings.Count(inputs, "g1") == 1 && strings.Contains(inputs, "<ws-grant>") && strings.Contains(inputs, "removed"), inputs
		})
		if slices.Contains(h.holders.opList(), "stop "+target.holder) || slices.Contains(h.holders.opList(), "spawn "+target.holder) {
			t.Fatalf("historical wake touched stale holder: %v", h.holders.opList())
		}
	})

	t.Run("granter_close_cascade_and_expiry_cleanup", func(t *testing.T) {
		h := newLeadHarness(t)
		h.opts.heartbeat = time.Hour
		clk := &testClock{now: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}
		h.opts.Now = clk.Now
		h.globalProfile("fixture", `{"backend":"claude"}`)
		parent := writeSettledHistoryFixture(t, h, 1, "histgrantparent", BackendClaude,
			"gc-102030405060708090a0b0c0d0e0f701-2", false, &leadParent,
			historicalGrantStamp, historicalGrantStamp, "2026-12-01T12:01:00Z", nil)
		granter := writeSettledHistoryFixture(t, h, 2, "histgrantgranter", BackendClaude,
			"gc-102030405060708090a0b0c0d0e0f702-2", false, &ParentRef{Kind: ParentConversation, ReplyID: parent.id},
			historicalGrantStamp, historicalGrantStamp, "2026-12-01T12:01:00Z", nil)
		target := writeSettledHistoryFixture(t, h, 3, "histgrantcascade", BackendClaude,
			"gc-102030405060708090a0b0c0d0e0f703-2", false, &ParentRef{Kind: ParentConversation, ReplyID: granter.id},
			historicalGrantStamp, historicalGrantStamp, "2026-12-01T12:01:00Z", nil)
		if err := writeGenericPermissionSelection(wsdashboard.SessionDir(h.dir, parent.id), PermissionWorkdirWrite); err != nil {
			t.Fatal(err)
		}
		if err := writeGenericPermissionSelection(wsdashboard.SessionDir(h.dir, granter.id), PermissionWorkdirWrite); err != nil {
			t.Fatal(err)
		}
		seedHistoricalGrant(t, h, target.id, granter.id, "g1")

		h.startAt("http://127.0.0.1:1")
		wstestutil.WaitSignal(t, "historical cascade startup rejoin", h.runner.rejoined)
		if _, err := h.runner.Send(granter.id, "wake historical granter"); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "historical granter holder", func() (bool, string) {
			rec, err := h.readRecord(granter.id)
			if err != nil {
				return false, err.Error()
			}
			lastError := ""
			if c := h.runner.resident(granter.id); c != nil {
				lastError = c.lastError()
			}
			return rec.HolderID != "" && rec.HostPID != 0,
				fmt.Sprintf("record=%+v lastError=%q ops=%v log=%s", rec, lastError, h.holders.opList(), h.log.String())
		})
		h.quiesce(granter.id)
		if _, err := h.runner.act(granter.id, func(c *conv) error { return c.close() }); err != nil {
			t.Fatal(err)
		}
		assertHistoricalGrantRemoved(t, h, target, "g1", GrantReasonGranterClosed)
		assertNoHistoricalHolderOps(t, h, target.holder)

		slot := h.runner.permissionSlotIfPresent(target.id, wsdashboard.SessionDir(h.dir, target.id))
		if slot == nil {
			t.Fatal("cascade did not retain target permission slot")
		}
		// The asynchronous cascade publishes history before staging the notice.
		wstestutil.Wait(t, "historical cascade notice staged", func() (bool, string) {
			slot.mu.Lock()
			defer slot.mu.Unlock()
			return len(slot.grantRemovalNotices) != 0, "notice not staged"
		})

		clk.advance(18 * 24 * time.Hour)
		h.runner.sweepParkedExpiry()
		assertCoreExpiryClosedPreserved(t, h, target, clk.Now())
		slot = h.runner.permissionSlotIfPresent(target.id, wsdashboard.SessionDir(h.dir, target.id))
		if slot == nil {
			t.Fatal("historical expiry removed the permission slot")
		}
		slot.mu.Lock()
		defer slot.mu.Unlock()
		if slot.grantRemovalNotices != nil {
			t.Fatalf("successful historical retirement retained removal notices: %+v", slot.grantRemovalNotices)
		}
	})
}
