package wsagent

import (
	"context"
	"fmt"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestCapabilityGrantMultihopCrashRecovery(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		t.Run(fmt.Sprint(sqlite), func(t *testing.T) {
			h, _ := agentHarness(t, nil)
			var store *wsmeta.Store
			if sqlite {
				h.runner.Close()
				var snap *wsmeta.Snapshot
				store, snap = openCutoverTestMeta(t, h.dir)
				h.runner = NewRunner(h.config)
				h.runner.SetMeta(store, snap)
				h.runner.SetEndpoint(h.endpoint)
				h.runner.Start(nil)
				t.Cleanup(h.runner.Close)
			}
			a, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "a", Tier: "medium", Authority: "workdir-write"})
			b, _ := h.agentRunning(h.holderOf(a), AgentSpawnRequest{Prompt: "b", Tier: "medium", Authority: "workdir-write"})
			c, _ := h.agentRunning(h.holderOf(b), AgentSpawnRequest{Prompt: "c", Tier: "small", Authority: "workdir-write"})
			external := t.TempDir()
			lead := h.leadCaller()
			lead.Root = external
			mustCapabilityGrant(t, h, lead, a, AgentGrantRequest{ExtraPaths: []GrantPath{{Path: external, Access: GrantAccessWrite}}})
			mustCapabilityGrant(t, h, h.holderOf(a), b, AgentGrantRequest{ExtraPaths: []GrantPath{{Path: external, Access: GrantAccessWrite}}})
			mustCapabilityGrant(t, h, h.holderOf(b), c, AgentGrantRequest{ExtraPaths: []GrantPath{{Path: external, Access: GrantAccessWrite}}})
			// Commit only the first removal, reproducing exit before the queued
			// cascade reaches either descendant, without scheduler timing.
			ca := h.runner.conv(a)
			ca.do(func() {
				g := h.runner.grantsOf(a, ca.dir)
				g.Active = nil
				if err := h.runner.writePermissionGrants(a, ca.dir, PermissionWorkdirWrite, g); err != nil {
					t.Error(err)
				}
			})
			h.runner.Close()
			for _, id := range []string{a, b, c} {
				permissionSelections.Delete(wsdashboard.SessionDir(h.dir, id))
			}
			if sqlite {
				snap, err := store.Load(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				h.runner = NewRunner(h.config)
				h.runner.SetMeta(store, snap)
				h.runner.SetEndpoint(h.endpoint)
				h.runner.Start(nil)
				t.Cleanup(h.runner.Close)
			} else {
				h.start()
			}
			for _, id := range []string{b, c} {
				dir := wsdashboard.SessionDir(h.dir, id)
				if g := h.runner.grantsOf(id, dir); len(g.Active) != 0 {
					t.Fatalf("%s retained grants: %+v", id, g)
				}
				if g := h.runner.liveCapabilityGrants(id, dir); len(g.WriteRoots) != 0 {
					t.Fatalf("%s exposed stale reach: %+v", id, g)
				}
			}
		})
	}
}

// The same pending native-reset state is consumed by construction, lazy
// rehydration and holder reattach before a process can use recovered roots.
func TestCapabilityGrantRecoveryArmsNativeReset(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "worker", Tier: "small", Authority: "workdir-write"})
	c := h.runner.conv(id)
	c.do(func() {
		slot := h.runner.permissionSlot(id, c.dir)
		slot.mu.Lock()
		slot.grantRecoveryNarrowed = true
		slot.mu.Unlock()
		c.rearmGrantLaunch()
		if !c.dirtyPermission {
			t.Error("recovered narrowing did not arm native permission reset")
		}
		slot.mu.Lock()
		pending := slot.grantRecoveryNarrowed
		slot.mu.Unlock()
		if pending {
			t.Error("recovered reset was not consumed")
		}
	})
}

func TestCapabilityGrantRecoveryMissingGranter(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	lead := ParentRef{Kind: ParentLead, ReplyID: "detached-lead"}
	rec := Record{ReplyID: "target", Parent: &lead}
	lookup := func(string) (Record, bool) { return Record{}, false }
	if reason := h.runner.grantReasonWith(rec, capabilityGrant{By: "missing-worker"}, lookup); reason != GrantReasonGranterClosed {
		t.Fatalf("orphan reason=%q", reason)
	}
	if reason := h.runner.grantReasonWith(rec, capabilityGrant{By: lead.ReplyID}, lookup); reason != "" {
		t.Fatalf("legitimate detached lead refused: %s", reason)
	}
}

func TestCapabilityGrantReattachBeforeGranterPublication(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
	child, _ := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "workdir-write"})
	grant := mustCapabilityGrant(t, h, h.holderOf(parent), child, AgentGrantRequest{ExtraPaths: []GrantPath{{Path: h.root, Access: GrantAccessWrite}}})
	parentRec, _ := h.runner.memoryRecordOf(parent)
	childRec, _ := h.runner.memoryRecordOf(child)
	h.runner.Close()
	r := NewRunner(h.config)
	// Exactly the startup reattach boundary: child exists locally, while
	// neither conversation has been published into the runner's convs map.
	r.nativeDiscardStartup = []Record{childRec, parentRec}
	r.recoverCapabilityGrants(r.nativeDiscardStartup)
	if _, ok := r.memoryRecordOf(parent); ok {
		t.Fatal("fixture published parent prematurely")
	}
	c := &conv{r: r, rec: childRec, dir: wsdashboard.SessionDir(h.dir, child)}
	if err := c.revalidateGrants(); err != nil {
		t.Fatal(err)
	}
	grants := r.grantsOf(child, c.dir)
	if len(grants.Active) != 1 || grants.Active[0].ID != grant.Grant.ID {
		t.Fatalf("reattach dropped valid grant before parent publication: %+v", grants)
	}
}
