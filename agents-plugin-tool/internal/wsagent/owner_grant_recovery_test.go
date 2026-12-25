package wsagent

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// owner_grant_recovery_test.go covers how Owner directory grants survive a
// daemon restart over the real permission store, end with their lead's
// close and roll back when the child grant cannot be written.

// injectLeadGrants appends raw grants to lead's persisted grant body under
// its admission, as a damaged or foreign store body would carry them.
func (f *ownerGrantFixture) injectLeadGrants(extra ...capabilityGrant) {
	f.t.Helper()
	dir := wsdashboard.SessionDir(f.h.dir, f.lead)
	slot := f.h.runner.permissionSlot(f.lead, dir)
	slot.admission.Lock()
	defer slot.admission.Unlock()
	grants := f.grants(f.lead)
	grants.Active = append(grants.Active, extra...)
	grants.NextID += len(extra)
	if err := f.h.runner.writePermissionGrants(f.lead, dir, PermissionWorkdirWrite, grants); err != nil {
		f.t.Fatal(err)
	}
}

// faultRestart ends the daemon, runs statement on its database between
// store opens (wsmeta owns the database while open) and starts the next
// daemon on the reopened store.
func (f *ownerGrantFixture) faultRestart(statement string) {
	f.t.Helper()
	f.h.runner.Close()
	f.h.holders.restart()
	if err := f.store.Close(); err != nil {
		f.t.Fatal(err)
	}
	migrationFaultSQL(f.t, f.h.dir, statement)
	f.store, _ = openCutoverTestMeta(f.t, f.h.dir)
	ownerGrantStart(f.h, f.store)
}

// activeIDs lists the ids of g's active grants.
func activeIDs(g capabilityGrants) []string {
	var ids []string
	for _, grant := range g.Active {
		ids = append(ids, grant.ID)
	}
	return ids
}

// TestOwnerGrantSurvivesRestart: across a restart over either store, an
// intact Owner grant and the child grant resting on it keep their reach;
// recovery removes, with a visible diagnostic, an Owner grant whose
// directory vanished (cascading its child grant), a non-sentinel grant on
// the lead and a malformed Owner grant.
func TestOwnerGrantSurvivesRestart(t *testing.T) {
	t.Parallel()
	for _, store := range []string{"legacy", "sqlite"} {
		t.Run(store, func(t *testing.T) {
			t.Parallel()
			f := newOwnerGrantFixture(t, store == "sqlite")
			kept, vanishing := ownerOutsideDir(t), ownerOutsideDir(t)
			f.approve(f.lead, f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(kept)})
			other := f.spawn(f.caller, "workdir-write")
			f.approve(f.lead, f.caller, AgentGrantRequest{Address: AgentAddress(other), ExtraPaths: writeGrant(vanishing)})
			lead := f.grants(f.lead)
			if len(lead.Active) != 2 {
				t.Fatalf("lead grants = %+v", lead)
			}
			keptID, vanishedID := lead.Active[0].ID, lead.Active[1].ID
			at := lead.Active[0].At
			openGen := f.h.record(f.lead).OpenGen
			foreign := capabilityGrant{ID: "g90", By: f.child, At: at, OpenGen: openGen, Paths: writeGrant(kept)}
			malformed := capabilityGrant{ID: "g91", By: ownerGrantBy, At: at, OpenGen: openGen, Paths: writeGrant(kept), Commands: []string{"git"}}
			f.injectLeadGrants(foreign, malformed)
			if err := os.Remove(vanishing); err != nil {
				t.Fatal(err)
			}

			f.restart()
			lead = f.grants(f.lead)
			if !slices.Equal(activeIDs(lead), []string{keptID}) || lead.Active[0].By != ownerGrantBy {
				t.Fatalf("lead grants after restart = %+v", lead)
			}
			log := f.h.log.String()
			for _, id := range []string{vanishedID, foreign.ID, malformed.ID} {
				if !strings.Contains(log, fmt.Sprintf("owner directory grant %s removed (%s)", id, GrantReasonInvalid)) {
					t.Fatalf("no removal diagnostic for %s in log:\n%s", id, log)
				}
			}
			if strings.Contains(log, fmt.Sprintf("owner directory grant %s removed", keptID)) {
				t.Fatalf("the intact grant was reported removed:\n%s", log)
			}
			if g := f.grants(f.child); len(g.Active) != 1 || !slices.Equal(g.Active[0].Paths, writeGrant(kept)) {
				t.Fatalf("child grants after restart = %+v", g)
			}
			if g := f.grants(other); len(g.Active) != 0 {
				t.Fatalf("the child grant on the vanished directory survived: %+v", g)
			}
			live := f.h.runner.liveCapabilityGrants(f.child, wsdashboard.SessionDir(f.h.dir, f.child))
			if !slices.Equal(live.WriteRoots, []string{kept}) {
				t.Fatalf("child reach after restart = %+v", live)
			}
			st := f.h.state(f.lead)
			if len(st.CapabilityGrants) != 1 || st.CapabilityGrants[0].ID != keptID || st.CapabilityGrants[0].By != ownerGrantViewBy {
				t.Fatalf("lead State grants = %+v", st.CapabilityGrants)
			}
			// A second restart finds nothing more to repair.
			before := strings.Count(f.h.log.String(), "removed (")
			f.restart()
			if after := strings.Count(f.h.log.String(), "removed ("); after != before || !slices.Equal(activeIDs(f.grants(f.lead)), []string{keptID}) {
				t.Fatalf("second restart: removals %d -> %d, lead grants %+v", before, after, f.grants(f.lead))
			}
		})
	}
}

// TestOwnerGrantCloseAndReopenPurges: closing the lead removes its Owner
// grants with a diagnostic; neither a reopen nor a restart brings them back.
func TestOwnerGrantCloseAndReopenPurges(t *testing.T) {
	t.Parallel()
	for _, store := range []string{"legacy", "sqlite"} {
		t.Run(store, func(t *testing.T) {
			t.Parallel()
			f := newOwnerGrantFixture(t, store == "sqlite")
			a := ownerOutsideDir(t)
			f.approve(f.lead, f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(a)})
			id := f.grants(f.lead).Active[0].ID
			if _, err := f.h.runner.CloseConversation(f.lead); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the closing lead's owner grants purged", func() bool { return len(f.grants(f.lead).Active) == 0 })
			if log := f.h.log.String(); !strings.Contains(log, fmt.Sprintf("owner directory grant %s removed (%s)", id, GrantReasonGranterClosed)) {
				t.Fatalf("no close diagnostic in log:\n%s", log)
			}
			hist := f.grants(f.lead).History
			if n := len(hist); n == 0 || hist[n-1].ID != id || hist[n-1].Reason != GrantReasonGranterClosed {
				t.Fatalf("lead history = %+v", hist)
			}
			if _, err := f.h.runner.Reopen(f.lead); err != nil {
				t.Fatal(err)
			}
			if g := f.grants(f.lead); len(g.Active) != 0 {
				t.Fatalf("reopen restored owner grants: %+v", g)
			}
			if st := f.h.state(f.lead); len(st.CapabilityGrants) != 0 {
				t.Fatalf("reopened lead State grants = %+v", st.CapabilityGrants)
			}
			f.restart()
			if g := f.grants(f.lead); len(g.Active) != 0 {
				t.Fatalf("restart restored owner grants: %+v", g)
			}
		})
	}
}

// TestOwnerGrantRollsBackOnChildWriteFailure: when the child grant cannot
// be persisted after Allow, exactly the lead grant this call wrote is rolled
// back with a diagnostic and the call fails; once the store heals, a fresh
// approval commits both.
func TestOwnerGrantRollsBackOnChildWriteFailure(t *testing.T) {
	t.Parallel()
	f := newOwnerGrantFixture(t, true)
	for _, event := range []string{"INSERT", "UPDATE"} {
		f.faultRestart(fmt.Sprintf(`CREATE TRIGGER owner_grant_child_fault_%[1]s BEFORE %[1]s ON permissions
        WHEN NEW.reply_id = '%[2]s' AND instr(CAST(NEW.body_json AS TEXT), 'capability_grants') > 0
        BEGIN SELECT RAISE(ABORT, 'fixture child permission fault'); END`, strings.ToLower(event), f.child))
	}
	a := ownerOutsideDir(t)
	req := AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(a)}
	_, result := f.ask(context.Background(), f.caller, req)
	card := ownerGrantCards(t, f.h, f.lead, 1)[0]
	if _, err := f.h.runner.AnswerApproval(f.lead, card.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if out := ownerGrantResult(t, result); out.err == nil {
		t.Fatalf("a failed child grant succeeded: %+v", out.res)
	}
	lead := f.grants(f.lead)
	if len(lead.Active) != 0 {
		t.Fatalf("the lead grant outlived its failed child grant: %+v", lead)
	}
	n := len(lead.History)
	if n < 2 || lead.History[n-1].Reason != GrantReasonRolledBack || lead.History[n-1].ID != lead.History[n-2].ID || lead.History[n-2].Op != "grant" {
		t.Fatalf("lead history = %+v", lead.History)
	}
	rolledBack := lead.History[n-1].ID
	if log := f.h.log.String(); !strings.Contains(log, fmt.Sprintf("owner directory grant %s removed (%s)", rolledBack, GrantReasonRolledBack)) {
		t.Fatalf("no rollback diagnostic in log:\n%s", log)
	}
	if g := f.grants(f.child); len(g.Active) != 0 {
		t.Fatalf("child grants after the failed write = %+v", g)
	}

	for _, event := range []string{"insert", "update"} {
		f.faultRestart("DROP TRIGGER owner_grant_child_fault_" + event)
	}
	if g := f.grants(f.lead); len(g.Active) != 0 {
		t.Fatalf("restart restored the rolled-back grant: %+v", g)
	}
	f.approve(f.lead, f.caller, req)
	lead = f.grants(f.lead)
	if len(lead.Active) != 1 || lead.Active[0].ID == rolledBack {
		t.Fatalf("lead grants after the healed approval = %+v", lead)
	}
	if g := f.grants(f.child); len(g.Active) != 1 || !slices.Equal(g.Active[0].Paths, writeGrant(a)) {
		t.Fatalf("child grants after the healed approval = %+v", g)
	}
}

// TestOwnerGrantStaleOpenGenConfersNothing: an Owner grant bound to another
// open generation of the lead (injected into the persisted body beside an
// approved one) confers no reach while held: not in the lead's live file or
// exec roots and not a delegation root. A restart drops it with the
// granter-closed diagnostic and keeps the approved grant.
func TestOwnerGrantStaleOpenGenConfersNothing(t *testing.T) {
	t.Parallel()
	f := newOwnerGrantFixture(t, false)
	kept, stale := ownerOutsideDir(t), ownerOutsideDir(t)
	f.approve(f.lead, f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(kept)})
	lead := f.grants(f.lead)
	if len(lead.Active) != 1 {
		t.Fatalf("lead grants = %+v", lead)
	}
	keptID := lead.Active[0].ID
	openGen := f.h.record(f.lead).OpenGen
	fault := capabilityGrant{ID: "g92", By: ownerGrantBy, At: lead.Active[0].At, OpenGen: openGen + 1, Paths: writeGrant(stale)}
	f.injectLeadGrants(fault)
	if !slices.Equal(activeIDs(f.grants(f.lead)), []string{keptID, fault.ID}) {
		t.Fatalf("fixture: lead grants = %+v", f.grants(f.lead))
	}

	leadDir := wsdashboard.SessionDir(f.h.dir, f.lead)
	live := f.h.runner.liveCapabilityGrants(f.lead, leadDir)
	if !slices.Equal(live.WriteRoots, []string{kept}) || !slices.Equal(live.ReadRoots, []string{kept}) {
		t.Fatalf("lead reach with a stale grant = %+v", live)
	}
	if !f.h.runner.grantWriteReach(f.caller, PermissionWorkdirWrite, kept) {
		t.Fatal("the approved grant is not a delegation root")
	}
	if f.h.runner.grantWriteReach(f.caller, PermissionWorkdirWrite, stale) {
		t.Fatal("the stale grant is a delegation root")
	}

	f.restart()
	if !slices.Equal(activeIDs(f.grants(f.lead)), []string{keptID}) {
		t.Fatalf("lead grants after restart = %+v", f.grants(f.lead))
	}
	log := f.h.log.String()
	if !strings.Contains(log, fmt.Sprintf("owner directory grant %s removed (%s)", fault.ID, GrantReasonGranterClosed)) {
		t.Fatalf("no removal diagnostic for the stale grant in log:\n%s", log)
	}
	if strings.Contains(log, fmt.Sprintf("owner directory grant %s removed", keptID)) {
		t.Fatalf("the approved grant was reported removed:\n%s", log)
	}
	if live := f.h.runner.liveCapabilityGrants(f.lead, leadDir); !slices.Equal(live.WriteRoots, []string{kept}) {
		t.Fatalf("lead reach after restart = %+v", live)
	}
	if g := f.grants(f.child); len(g.Active) != 1 || !slices.Equal(g.Active[0].Paths, writeGrant(kept)) {
		t.Fatalf("child grants after restart = %+v", g)
	}
}
