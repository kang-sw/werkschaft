package wsagent

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// owner_grant_http_test.go covers the trusted dashboard revoke of an Owner
// directory grant (POST /agents/<id>/grants/revoke) and its State
// projection, through the runner's real HTTP handler and default gate.

// foreignOriginBrowser is a page of another site open on this machine.
var foreignOriginBrowser = viewer{remote: "127.0.0.1:50003", host: "127.0.0.1:8123", origin: "http://elsewhere.example"}

// TestOwnerGrantRevokeTakesTheTrustedRouteAndCascades: the lead's State
// shows its Owner grant; only a trusted local page revokes it (others are
// refused with nothing changed), a worker or unknown target or grant id is
// refused, agent.revoke still refuses the lead, and the revoke cascades to
// every descendant grant resting on it.
func TestOwnerGrantRevokeTakesTheTrustedRouteAndCascades(t *testing.T) {
	t.Parallel()
	f := newOwnerGrantFixture(t, false)
	a := ownerOutsideDir(t)
	f.approve(f.lead, f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(a)})
	grandchild := f.spawn(f.holderOf(f.child), "workdir-write")
	if _, err := f.h.runner.AgentGrant(context.Background(), f.holderOf(f.child), AgentGrantRequest{Address: AgentAddress(grandchild), ExtraPaths: writeGrant(a)}); err != nil {
		t.Fatal(err)
	}
	id := f.grants(f.lead).Active[0].ID
	path := "/agents/" + f.lead + "/grants/revoke"
	body := map[string]any{"grant_id": id}

	r := f.h.route(lanBrowser, http.MethodGet, "/agents/"+f.lead, nil)
	st := decodeState(t, r)
	if r.status != http.StatusOK || len(st.CapabilityGrants) != 1 || st.CapabilityGrants[0].ID != id || st.CapabilityGrants[0].By != ownerGrantViewBy ||
		len(st.CapabilityGrants[0].Paths) != 1 || st.CapabilityGrants[0].Paths[0].Path != a {
		t.Fatalf("lead State = %d %+v", r.status, st.CapabilityGrants)
	}

	kept := func(after string) {
		t.Helper()
		if g := f.grants(f.lead); len(g.Active) != 1 || g.Active[0].ID != id {
			t.Fatalf("%s: lead grants = %+v", after, g)
		}
		for _, holder := range []string{f.child, grandchild} {
			if g := f.grants(holder); len(g.Active) != 1 {
				t.Fatalf("%s: %s grants = %+v", after, holder, g)
			}
		}
	}
	for _, c := range []struct {
		name   string
		as     viewer
		status int
	}{
		{"another device", lanBrowser, http.StatusNotFound},
		{"a rebound name", reboundBrowser, http.StatusNotFound},
		{"a client without an Origin", localClient, http.StatusForbidden},
		{"another site's page", foreignOriginBrowser, http.StatusForbidden},
	} {
		if r := f.h.route(c.as, http.MethodPost, path, body); r.status != c.status {
			t.Fatalf("revoke from %s = %d %s, want %d", c.name, r.status, r.body, c.status)
		}
		kept("revoke from " + c.name)
	}

	for _, c := range []struct {
		name, path string
		body       any
		status     int
	}{
		{"no grant id", path, map[string]any{}, http.StatusBadRequest},
		{"an unknown grant id", path, map[string]any{"grant_id": "g99"}, http.StatusNotFound},
		{"a worker target", "/agents/" + f.child + "/grants/revoke", map[string]any{"grant_id": "g1"}, http.StatusForbidden},
		{"an unknown target", "/agents/nosuchagent/grants/revoke", body, http.StatusNotFound},
	} {
		if r := f.h.route(localBrowser, http.MethodPost, c.path, c.body); r.status != c.status {
			t.Fatalf("revoke with %s = %d %s, want %d", c.name, r.status, r.body, c.status)
		}
		kept("revoke with " + c.name)
	}
	_, err := f.h.runner.AgentRevoke(f.caller, AgentRevokeRequest{Address: AgentAddress(f.lead), GrantID: id})
	if err == nil {
		t.Fatal("agent.revoke removed a lead grant")
	}
	kept("agent.revoke of the lead")

	r = f.h.route(localBrowser, http.MethodPost, path, body)
	if st := decodeState(t, r); r.status != http.StatusOK || len(st.CapabilityGrants) != 0 {
		t.Fatalf("trusted revoke = %d %s", r.status, r.body)
	}
	lead := f.grants(f.lead)
	if n := len(lead.History); len(lead.Active) != 0 || n == 0 || lead.History[n-1].ID != id || lead.History[n-1].Reason != GrantReasonExplicit {
		t.Fatalf("lead grants after revoke = %+v", lead)
	}
	if log := f.h.log.String(); !strings.Contains(log, fmt.Sprintf("owner directory grant %s removed (%s)", id, GrantReasonExplicit)) {
		t.Fatalf("no revoke diagnostic in log:\n%s", log)
	}
	eventually(t, "the revoke cascaded to the child and grandchild", func() bool {
		return len(f.grants(f.child).Active) == 0 && len(f.grants(grandchild).Active) == 0
	})
	for _, holder := range []string{f.child, grandchild} {
		if live := f.h.runner.liveCapabilityGrants(holder, wsdashboard.SessionDir(f.h.dir, holder)); len(live.WriteRoots) != 0 {
			t.Fatalf("%s reach after revoke = %+v", holder, live)
		}
	}
	if r := f.h.route(localBrowser, http.MethodPost, path, body); r.status != http.StatusNotFound {
		t.Fatalf("second revoke = %d %s, want 404", r.status, r.body)
	}
}

// TestOwnerGrantRevokeHistoricalLeadStaysPassive: an open settled historical
// top-level lead (leads never park, so this is the only passive lead) takes
// the revoke through runGrantRemoval's passive branch, which already holds
// the lead's admission. The revoke finishes, persists with a diagnostic and
// never wakes the lead: no holder operation, no loop, unchanged record and
// registration bytes, and Get reports the idle lead without the grant.
func TestOwnerGrantRevokeHistoricalLeadStaysPassive(t *testing.T) {
	t.Parallel()
	h := ownerGrantHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.Now = coreHistoryClock()
	h.globalProfile("fixture", `{"backend":"claude","lead":true}`)
	lead := writeSettledHistoryFixture(t, h, 1, "histownerlead", BackendClaude,
		"gc-1a2b3c4d5e6f708192a3b4c5d6e7f801-1", true, nil,
		historicalGrantStamp, historicalGrantStamp, "2026-12-01T12:01:00Z", nil)
	a := ownerOutsideDir(t)
	dir := wsdashboard.SessionDir(h.dir, lead.id)
	seeded := capabilityGrants{NextID: 2, BaseLevel: PermissionWorkdirWrite, Active: []capabilityGrant{{
		ID: "g1", By: ownerGrantBy, At: historicalGrantStamp, OpenGen: lead.record.OpenGen,
		Paths: writeGrant(a), Note: "historical owner revoke probe",
	}}}
	if err := writePermissionSelectionBody(dir, PermissionWorkdirWrite, false, false, &seeded, strategyKeep); err != nil {
		t.Fatal(err)
	}

	h.startAt("http://127.0.0.1:1")
	wstestutil.WaitSignal(t, "historical startup rejoin", h.runner.rejoined)
	if snap := h.runner.grantRemovalSnapshot(lead.id); !snap.historical || snap.c != nil || snap.gone || snap.wait != nil {
		t.Fatalf("fixture: the lead is not a passive historical target: %+v", snap)
	}
	if st, err := h.runner.Get(lead.id); err != nil || len(st.CapabilityGrants) != 1 || st.CapabilityGrants[0].By != ownerGrantViewBy {
		t.Fatalf("fixture: historical lead State before revoke = %+v, err=%v", st.CapabilityGrants, err)
	}
	beforeOps := h.holders.opList()

	// A revoke that re-took the admission runGrantRemoval holds would never
	// return; bound the wait so that fails here rather than at the timeout.
	var st State
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		st, err = h.runner.RevokeOwnerGrant(lead.id, "g1")
	}()
	wstestutil.WaitSignal(t, "the historical lead revoke returned", done)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.CapabilityGrants) != 0 || st.Status != StatusIdle || st.Process {
		t.Fatalf("revoke State = %+v", st)
	}

	grants := h.runner.grantsOf(lead.id, dir)
	if n := len(grants.History); len(grants.Active) != 0 || n == 0 || grants.History[n-1].ID != "g1" ||
		grants.History[n-1].Op != "revoke" || grants.History[n-1].Reason != GrantReasonExplicit {
		t.Fatalf("lead grants after revoke = %+v", grants)
	}
	raw, err := readPermissionFile(filepath.Join(dir, wsdashboard.SessionPermissionFileName))
	if err != nil {
		t.Fatal(err)
	}
	if stored, err := parseCapabilityGrants(raw); err != nil || len(stored.Active) != 0 || len(stored.History) == 0 {
		t.Fatalf("persisted lead grants = %+v, err=%v", stored, err)
	}
	if level, explicit, err := h.runner.residentPermissionSelection(lead.id, dir); err != nil || !explicit || level != PermissionWorkdirWrite {
		t.Fatalf("lead selection after revoke = %q explicit=%v err=%v", level, explicit, err)
	}
	if log := h.log.String(); !strings.Contains(log, fmt.Sprintf("owner directory grant g1 removed (%s)", GrantReasonExplicit)) {
		t.Fatalf("no revoke diagnostic in log:\n%s", log)
	}
	if live := h.runner.liveCapabilityGrants(lead.id, dir); len(live.ReadRoots) != 0 || len(live.WriteRoots) != 0 {
		t.Fatalf("lead reach after revoke = %+v", live)
	}

	// Nothing woke: no holder operation, no loop or park, the durable
	// record and registration unchanged, and Get stays a passive read.
	if got := h.holders.opList(); !slices.Equal(got, beforeOps) {
		t.Fatalf("revoke changed holder operations: before=%v after=%v", beforeOps, got)
	}
	assertSettledHistoryUnchanged(t, h, []settledHistoryFixture{lead})
	if h.runner.isParked(lead.id) || h.runner.resident(lead.id) != nil {
		t.Fatal("the historical lead became parked or resident")
	}
	if st, err := h.runner.Get(lead.id); err != nil || len(st.CapabilityGrants) != 0 || st.Status != StatusIdle || st.Process {
		t.Fatalf("Get after revoke = %+v, err=%v", st, err)
	}
	if h.runner.resident(lead.id) != nil || !slices.Equal(h.holders.opList(), beforeOps) {
		t.Fatalf("Get after revoke woke the lead: %v", h.holders.opList())
	}
	if _, err := h.runner.RevokeOwnerGrant(lead.id, "g1"); requestStatus(err) != http.StatusNotFound {
		t.Fatalf("second revoke = %v, want 404", err)
	}
}
