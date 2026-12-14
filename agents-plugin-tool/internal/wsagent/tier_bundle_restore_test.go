package wsagent

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTierBundleRestoredFromDurableRecord(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	lead := h.lead(BackendClaude, LeadOptions{})
	h.send(lead.ID, "work")
	h.holder(lead.ID)
	singleChild, err := h.runner.Spawn(SpawnSpec{
		Profile:            AgentWorkerProfile(BackendClaude),
		PermissionLevel:    PermissionReadOnly,
		delegatedAuthority: true,
		Root:               h.root,
		Prompt:             "work single",
		Tier:               "small",
		TierBundle:         "single",
		Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	multiChild, err := h.runner.Spawn(SpawnSpec{
		Profile:            AgentWorkerProfile(BackendClaude),
		PermissionLevel:    PermissionReadOnly,
		delegatedAuthority: true,
		Root:               h.root,
		Prompt:             "work multi",
		Tier:               "small",
		TierBundle:         "budget",
		TierBundleTier:     "medium",
		Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	singleHolder := h.holder(singleChild.ID)
	multiHolder := h.holder(multiChild.ID)
	h.holders.out(singleHolder, `{"type":"agent_start"}`)
	h.holders.out(multiHolder, `{"type":"agent_start"}`)
	assertRows := func() {
		t.Helper()
		wstestutil.Wait(t, "durable bundle provenance projected on children", func() (bool, string) {
			var gotSingle, gotMulti *wslive.Agent
			for _, row := range h.snapshot(lead.ID).Agents {
				switch row.ID {
				case "pi:" + singleChild.ID:
					r := row
					gotSingle = &r
				case "pi:" + multiChild.ID:
					r := row
					gotMulti = &r
				}
			}
			if gotSingle == nil || gotMulti == nil {
				return false, fmt.Sprintf("missing rows single=%v multi=%v", gotSingle != nil, gotMulti != nil)
			}
			if gotSingle.TierBundle != "single" || gotSingle.TierBundleTier != "" {
				return false, fmt.Sprintf("single row = (%q, %q)", gotSingle.TierBundle, gotSingle.TierBundleTier)
			}
			if gotMulti.TierBundle != "budget" || gotMulti.TierBundleTier != "medium" {
				return false, fmt.Sprintf("multi row = (%q, %q)", gotMulti.TierBundle, gotMulti.TierBundleTier)
			}
			return true, "both child rows have expected provenance"
		})
	}
	assertRows()
	if st := h.state(singleChild.ID); st.Tier != "small" || st.TierBundle != "single" || st.TierBundleTier != "" {
		t.Fatalf("live single state = %+v", st)
	}
	if st := h.state(multiChild.ID); st.Tier != "small" || st.TierBundle != "budget" || st.TierBundleTier != "medium" {
		t.Fatalf("live multi state = %+v", st)
	}
	// End both children's turns so startup must seed finished rows from the old
	// snapshot and then reconcile provenance from their durable Records without
	// synthesizing TierBundleTier from Tier.
	h.holders.out(singleHolder, recoveryWorkerReply("done")...)
	h.holders.out(multiHolder, recoveryWorkerReply("done")...)
	wstestutil.Wait(t, "finished child rows", func() (bool, string) {
		var singleDone, multiDone bool
		for _, row := range h.snapshot(lead.ID).Agents {
			switch row.ID {
			case "pi:" + singleChild.ID:
				singleDone = row.Status == wslive.StatusDone
			case "pi:" + multiChild.ID:
				multiDone = row.Status == wslive.StatusDone
			}
		}
		return singleDone && multiDone, fmt.Sprintf("singleDone=%v multiDone=%v", singleDone, multiDone)
	})
	h.runner.Close()
	h.holders.restart()
	path := wslive.SnapshotPath(wsdashboard.SessionDir(h.dir, lead.ID))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot map[string]json.RawMessage
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	var agents []map[string]json.RawMessage
	if err := json.Unmarshal(snapshot["agents"], &agents); err != nil {
		t.Fatal(err)
	}
	if len(agents) != 2 {
		t.Fatalf("snapshot agents = %d, want 2", len(agents))
	}
	for _, row := range agents {
		delete(row, "tier_bundle")
		delete(row, "tier_bundle_tier")
	}
	snapshot["agents"], err = json.Marshal(agents)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	old, err := wslive.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range old.Agents {
		if row.TierBundle != "" || row.TierBundleTier != "" {
			t.Fatalf("old-writer fixture still has provenance: %+v", row)
		}
	}
	if rec := h.record(singleChild.ID); rec.Tier != "small" || rec.TierBundle != "single" || rec.TierBundleTier != "" {
		t.Fatalf("single durable record = %+v", rec)
	}
	if rec := h.record(multiChild.ID); rec.Tier != "small" || rec.TierBundle != "budget" || rec.TierBundleTier != "medium" {
		t.Fatalf("multi durable record = %+v", rec)
	}
	h.start()
	assertRows()
	if st := h.state(singleChild.ID); st.Tier != "small" || st.TierBundle != "single" || st.TierBundleTier != "" {
		t.Fatalf("reopened single state = %+v", st)
	}
	if st := h.state(multiChild.ID); st.Tier != "small" || st.TierBundle != "budget" || st.TierBundleTier != "medium" {
		t.Fatalf("reopened multi state = %+v", st)
	}
}
