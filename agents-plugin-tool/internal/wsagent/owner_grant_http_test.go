package wsagent

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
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
