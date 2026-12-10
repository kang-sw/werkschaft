package wsagent

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestTierBundleRestoredFromDurableRecord(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	lead := h.lead(BackendClaude, LeadOptions{})
	h.send(lead.ID, "work")
	h.holder(lead.ID)
	child, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionReadOnly, delegatedAuthority: true, Root: h.root, Prompt: "work", Tier: "small", TierBundle: "budget", Parent: &ParentRef{Kind: ParentLead, ReplyID: lead.ID}})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(child.ID)
	h.holders.out(holder, `{"type":"agent_start"}`)
	assertRow := func() {
		t.Helper()
		eventually(t, "durable bundle projected on child", func() bool {
			for _, row := range h.snapshot(lead.ID).Agents {
				if row.ID == "pi:"+child.ID {
					return row.TierBundle == "budget"
				}
			}
			return false
		})
	}
	assertRow()
	// End the child's turn so startup must seed a finished row from the old
	// snapshot and then reconcile its provenance from the durable Record.
	h.holders.out(holder, recoveryWorkerReply("done")...)
	eventually(t, "finished child row", func() bool {
		for _, row := range h.snapshot(lead.ID).Agents {
			if row.ID == "pi:"+child.ID {
				return row.Status == wslive.StatusDone
			}
		}
		return false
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
	for _, row := range agents {
		delete(row, "tier_bundle")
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
		if row.TierBundle != "" {
			t.Fatal("old-writer fixture still has provenance")
		}
	}
	if got := h.record(child.ID).TierBundle; got != "budget" {
		t.Fatalf("durable record lost = %q", got)
	}
	h.start()
	assertRow()
	if got := h.state(child.ID).TierBundle; got != "budget" {
		t.Fatalf("reopened state = %q", got)
	}
}
