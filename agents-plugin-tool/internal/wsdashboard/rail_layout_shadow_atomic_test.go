package wsdashboard

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestRailLayoutShadowTransactionFailure(t *testing.T) {
	s := shadowStore(t)
	shadowCatalog(t, s, "p1")
	doc := emptyLayout()
	doc.Workspaces["/w/plain"] = &railLayoutWS{Order: []string{"p1", "p2"}}
	shadowSeed(t, s, doc, "p1")
	before := shadowRead(t, s)
	gen := s.gen
	// An invalid neighbor causes the shadow upsert to fail after the SQL
	// layout patch has run. The transaction must roll both back.
	s.setArchivedProvider(func(context.Context, []string) (map[string]railInput, error) {
		return map[string]railInput{"p1": {}}, nil
	})
	f := layoutTestFacts()
	f.rows["bad/name"] = railFact{WS: "/w/plain", Group: f.rows["p1"].Group, Live: true}
	f.groups[f.rows["p1"].Group] = append(f.groups[f.rows["p1"].Group], "bad/name")
	a, err := s.apply(railLayoutRequest{Op: "move", RID: "p1", After: "bad/name"}, f, true)
	if err == nil || a.Reason != layoutStore {
		t.Fatalf("expected shadow validation failure: %+v, %v", a, err)
	}
	if s.gen != gen || !reflect.DeepEqual(s.doc, doc) || !reflect.DeepEqual(shadowRead(t, s), before) {
		t.Fatal("failed transaction changed memory or shadow")
	}
	snap, err := s.meta.Load(context.Background())
	shadowOK(t, err)
	var w railLayoutWS
	shadowOK(t, json.Unmarshal(snap.RailLayout.Workspaces["/w/plain"], &w))
	if !slices.Equal(w.Order, doc.Workspaces["/w/plain"].Order) {
		t.Fatal("layout patch escaped failed transaction")
	}
}

func TestRailLayoutShadowRestoreWorkspaceOrder(t *testing.T) {
	doc := emptyLayout()
	// A workspace may survive an old prune solely for worktree_order.
	doc.Workspaces["/z-first"] = &railLayoutWS{WorktreeOrder: []string{"/z-first/wt"}}
	doc.WorkspaceOrder = []string{"/hot"}
	scope := func(at int) []byte {
		raw, err := json.Marshal(railShadowScope{WorkspaceOrderIndex: at})
		shadowOK(t, err)
		return raw
	}
	restoreShadowRows(doc, []wsmeta.LayoutShadowRow{
		{Scope: "/a-second", ReplyID: "second", InOrder: true, Ordinal: 0, ScopeJSON: scope(1)},
		{Scope: "/z-first", ReplyID: "first", InOrder: true, Ordinal: 0, ScopeJSON: scope(0)},
	})
	if !slices.Equal(doc.WorkspaceOrder, []string{"/z-first", "/a-second", "/hot"}) {
		t.Fatal(doc.WorkspaceOrder)
	}
	if !slices.Equal(doc.Workspaces["/z-first"].WorktreeOrder, []string{"/z-first/wt"}) {
		t.Fatal("existing scope changed")
	}
}

// A snapshot can contain the same archived ID in several scopes.
func TestRailLayoutShadowSnapshotScopes(t *testing.T) {
	s := shadowStore(t)
	doc := emptyLayout()
	doc.WorkspaceOrder = []string{"/one", "/two"}
	doc.Workspaces["/one"] = &railLayoutWS{Stars: []string{"cold"}}
	doc.Workspaces["/two"] = &railLayoutWS{Children: map[string][]string{"parent": {"before", "cold", "after"}}}
	replaceLayoutForTest(t, s, doc)
	rows := s.shadowRowsFor([]string{"cold"})
	if len(rows) != 2 || !rows[0].Starred || rows[0].InOrder || rows[0].Ordinal != -1 ||
		rows[1].Parent != "parent" || rows[1].PrevID != "before" || rows[1].NextID != "after" || rows[1].Ordinal != 1 {
		t.Fatalf("%+v", rows)
	}
	// Snapshot data must remain independent of later layout mutations.
	doc.Workspaces["/two"].Children["parent"][1] = "changed"
	if rows[1].ReplyID != "cold" {
		t.Fatal("snapshot aliased layout")
	}
}
