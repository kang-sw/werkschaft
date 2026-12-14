package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func shadowOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func shadowStore(t *testing.T) *railLayoutStore {
	t.Helper()
	dir := t.TempDir()
	meta, snap := openTestMetaStore(t, dir)
	s := openRailLayoutStoreFromMeta(dir, meta, snap)
	s.setArchivedProvider(catalogArchivedProvider(meta))
	return s
}

func shadowCatalog(t *testing.T, s *railLayoutStore, ids ...string) {
	t.Helper()
	var rows []wsmeta.CatalogRow
	for _, id := range ids {
		rows = append(rows, wsmeta.CatalogRow{ReplyID: id, Location: wsmeta.ArchiveArchived, BucketDate: "20261212"})
	}
	shadowOK(t, s.meta.CatalogPutBatch(context.Background(), rows, nil))
}

func shadowRead(t *testing.T, s *railLayoutStore) []wsmeta.LayoutShadowRow {
	t.Helper()
	rows, err := s.meta.ShadowRows(context.Background())
	shadowOK(t, err)
	return rows
}

func shadowSeed(t *testing.T, s *railLayoutStore, doc *railLayoutDoc, ids ...string) {
	t.Helper()
	replaceLayoutForTest(t, s, doc)
	shadowOK(t, s.meta.UpdateRailLayoutWithShadow(context.Background(), wsmeta.RailLayoutPatch{}, s.shadowRowsFor(ids), nil))
}

func shadowApply(t *testing.T, s *railLayoutStore, req railLayoutRequest, f railFacts) {
	t.Helper()
	a, err := s.apply(req, f, true)
	shadowOK(t, err)
	if a.Reason != "" {
		t.Fatalf("apply %+v: %+v", req, a)
	}
}

func TestRailLayoutShadowPruneMembership(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "known", true: "uncertain"}[fail], func(t *testing.T) {
			s := shadowStore(t)
			shadowCatalog(t, s, "cold", "parent")
			doc := emptyLayout()
			doc.WorkspaceOrder = []string{"/cold", "/w/plain"}
			doc.Workspaces["/cold"] = &railLayoutWS{Order: []string{"cold", "unknown"}, Children: map[string][]string{"parent": {"child"}}, Stars: []string{"cold"}}
			replaceLayoutForTest(t, s, doc)
			calls := 0
			provider := catalogArchivedProvider(s.meta)
			s.setArchivedProvider(func(ctx context.Context, ids []string) (map[string]railInput, error) {
				calls++
				if !slices.Contains(ids, "child") || !slices.Contains(ids, "parent") {
					t.Fatalf("incomplete references: %v", ids)
				}
				if fail {
					return nil, errors.New("catalog unavailable")
				}
				return provider(ctx, ids)
			})
			shadowApply(t, s, railLayoutRequest{Op: "star", RID: "p1"}, layoutTestFacts())
			if calls != 1 {
				t.Fatalf("provider calls = %d", calls)
			}
			w := s.doc.Workspaces["/cold"]
			if w == nil || !slices.Contains(w.Order, "cold") || !slices.Contains(s.doc.WorkspaceOrder, "/cold") {
				t.Fatal("archived scope pruned")
			}
			if slices.Contains(w.Order, "unknown") != fail {
				t.Fatalf("unknown membership: %+v", w)
			}
			if (len(w.Children) > 0) != fail {
				t.Fatalf("unknown child membership: %+v", w)
			}
		})
	}
}

func TestRailLayoutShadowWriter(t *testing.T) {
	s := shadowStore(t)
	shadowCatalog(t, s, "p1")
	doc := emptyLayout()
	doc.Workspaces["/w/plain"] = &railLayoutWS{Order: []string{"p1", "p2"}}
	shadowSeed(t, s, doc, "p1")
	f := layoutTestFacts()
	shadowApply(t, s, railLayoutRequest{Op: "star", RID: "p1"}, f)
	if r := shadowRead(t, s); len(r) != 1 || !r[0].Starred || r[0].Revision != 2 {
		t.Fatalf("star: %+v", r)
	}
	shadowApply(t, s, railLayoutRequest{Op: "unstar", RID: "p1"}, f)
	if r := shadowRead(t, s); r[0].Starred || r[0].Revision != 3 {
		t.Fatalf("unstar: %+v", r)
	}
	shadowApply(t, s, railLayoutRequest{Op: "move", RID: "p1", After: "p2"}, f)
	if r := shadowRead(t, s); r[0].PrevID != "p2" || r[0].Ordinal != slices.Index(s.doc.Workspaces["/w/plain"].Order, "p1") {
		t.Fatalf("move: %+v", r)
	}
	// This is the same attach request used by the session-hire path.
	shadowApply(t, s, railLayoutRequest{Op: "attach", RID: "p1", Parent: "p2"}, f)
	r := shadowRead(t, s)
	if r[0].Parent != "p2" || !r[0].InOrder || r[0].Ordinal != 0 {
		t.Fatalf("attach: %+v", r)
	}
	shadowApply(t, s, railLayoutRequest{Op: "star", RID: "z1"}, f)
	if got := shadowRead(t, s); !reflect.DeepEqual(got, r) {
		t.Fatalf("unrelated hot edit touched shadow: %+v", got)
	}

	// Removing the last reference (a star-only archived entry) deletes its
	// recovery authority in the layout transaction.
	doc = emptyLayout()
	doc.Workspaces["/w/plain"] = &railLayoutWS{Stars: []string{"p1"}}
	shadowSeed(t, s, doc, "p1")
	shadowApply(t, s, railLayoutRequest{Op: "unstar", RID: "p1"}, f)
	if r := shadowRead(t, s); len(r) != 0 {
		t.Fatalf("removed reference retained: %+v", r)
	}
	shadowOK(t, s.restoreFromShadow(context.Background()))
	if w := s.doc.Workspaces["/w/plain"]; w != nil && slices.Contains(w.Stars, "p1") {
		t.Fatal("explicit removal resurrected")
	}
}

func TestRailLayoutShadowOldPruneRestore(t *testing.T) {
	s := shadowStore(t)
	shadowCatalog(t, s, "cold", "kid", "star", "gone")
	doc := emptyLayout()
	doc.WorkspaceOrder = []string{"/w", "/gone", "/tail"}
	doc.Workspaces["/w"] = &railLayoutWS{Order: []string{"prev", "cold", "next", "parent"}, Children: map[string][]string{"parent": {"kid"}}, Stars: []string{"cold", "star"}}
	doc.Workspaces["/gone"] = &railLayoutWS{Order: []string{"gone"}, WorktreeOrder: []string{"/gone/wt"}}
	shadowSeed(t, s, doc, "cold", "kid", "star", "gone")
	// Old-binary SQL path knows no shadow and prunes the cold IDs and scope.
	old := doc.clone()
	old.WorkspaceOrder = []string{"/w", "/tail"}
	old.Workspaces["/w"] = &railLayoutWS{Order: []string{"hot-edit", "prev", "next", "parent"}}
	delete(old.Workspaces, "/gone")
	patch, err := diffRailLayoutPatch(doc, old)
	shadowOK(t, err)
	shadowOK(t, s.meta.UpdateRailLayout(context.Background(), patch))
	snap, err := s.meta.Load(context.Background())
	shadowOK(t, err)
	reopened := openRailLayoutStoreFromMeta("", s.meta, snap)
	reopened.setArchivedProvider(catalogArchivedProvider(s.meta))
	shadowOK(t, reopened.restoreFromShadow(context.Background()))
	w := reopened.doc.Workspaces["/w"]
	if !slices.Equal(w.Order, []string{"hot-edit", "prev", "cold", "next", "parent"}) || !slices.Equal(w.Children["parent"], []string{"kid"}) || !slices.Contains(w.Stars, "star") {
		t.Fatalf("restore: %+v", w)
	}
	if !slices.Equal(reopened.doc.WorkspaceOrder, doc.WorkspaceOrder) || !slices.Equal(reopened.doc.Workspaces["/gone"].WorktreeOrder, []string{"/gone/wt"}) {
		t.Fatalf("scope restore: %+v", reopened.doc)
	}
	gen := reopened.gen
	shadowOK(t, reopened.restoreFromShadow(context.Background()))
	if reopened.gen != gen {
		t.Fatal("unchanged restore advanced generation")
	}

	// A now-hot catalog entry loses its stale shadow without changing the layout.
	shadowOK(t, s.meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{{ReplyID: "cold", Location: wsmeta.ArchiveHot}}, nil))
	shadowOK(t, reopened.restoreFromShadow(context.Background()))
	for _, r := range shadowRead(t, s) {
		if r.ReplyID == "cold" {
			t.Fatal("stale hot shadow")
		}
	}
}

func TestRailLayoutShadowPromotion(t *testing.T) {
	s := shadowStore(t)
	shadowCatalog(t, s, "p1")
	doc := emptyLayout()
	doc.Workspaces["/w/plain"] = &railLayoutWS{Order: []string{"p2", "p1"}, Stars: []string{"p1"}}
	shadowSeed(t, s, doc, "p1")
	ctx := context.Background()
	shadowOK(t, s.commitPromotion(ctx, "p1", func(p *wsmeta.RailLayoutPatch) error {
		if p != nil {
			t.Fatal("present entries need no patch")
		}
		return nil
	}))
	old := emptyLayout()
	replaceLayoutForTest(t, s, old)
	gen := s.gen
	sentinel := errors.New("commit refused")
	err := s.commitPromotion(ctx, "p1", func(p *wsmeta.RailLayoutPatch) error {
		if p == nil {
			t.Fatal("pruned entries need patch")
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) || s.gen != gen || len(s.doc.Workspaces) != 0 {
		t.Fatal("failed commit changed memory")
	}
	shadowOK(t, s.meta.PromoteBegin(ctx, wsmeta.ArchiveIntent{ReplyID: "p1", GroupID: "promote", Src: "sessions-archive/20261212/p1", Dst: "sessions/p1"}))
	shadowOK(t, s.commitPromotion(ctx, "p1", func(p *wsmeta.RailLayoutPatch) error {
		_, err := s.meta.PromoteCommit(ctx, "p1", 123, p)
		return err
	}))
	if !slices.Contains(s.doc.Workspaces["/w/plain"].Order, "p1") || len(shadowRead(t, s)) != 0 || s.gen != gen+1 {
		t.Fatal("promotion did not restore and clear")
	}
	snap, err := s.meta.Load(ctx)
	shadowOK(t, err)
	var w railLayoutWS
	shadowOK(t, json.Unmarshal(snap.RailLayout.Workspaces["/w/plain"], &w))
	if !slices.Contains(w.Order, "p1") {
		t.Fatal("promotion patch missing from DB")
	}
}

func TestRailLayoutShadowAnchorFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  wsmeta.LayoutShadowRow
		want []string
	}{
		{"prev", wsmeta.LayoutShadowRow{PrevID: "b", NextID: "a", Ordinal: 0}, []string{"a", "b", "cold"}},
		{"next", wsmeta.LayoutShadowRow{NextID: "b", Ordinal: 0}, []string{"a", "cold", "b"}},
		{"ordinal", wsmeta.LayoutShadowRow{Ordinal: 1}, []string{"a", "cold", "b"}},
		{"clamp", wsmeta.LayoutShadowRow{Ordinal: 99}, []string{"a", "b", "cold"}},
		{"end", wsmeta.LayoutShadowRow{Ordinal: -1}, []string{"a", "b", "cold"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := emptyLayout()
			doc.Workspaces["/w"] = &railLayoutWS{Order: []string{"a", "b"}}
			r := tc.row
			r.Scope = "/w"
			r.ReplyID = "cold"
			r.InOrder = true
			restoreShadowRows(doc, []wsmeta.LayoutShadowRow{r})
			if !slices.Equal(doc.Workspaces["/w"].Order, tc.want) {
				t.Fatal(doc.Workspaces["/w"].Order)
			}
		})
	}
}

func TestRailLayoutShadowDisabled(t *testing.T) {
	ctx := context.Background()
	var nilStore *railLayoutStore
	nilStore.setArchivedProvider(nil)
	shadowOK(t, nilStore.restoreFromShadow(ctx))
	for _, s := range []*railLayoutStore{nilStore, openRailLayoutStore(t.TempDir())} {
		calls := 0
		if s != nil {
			s.setArchivedProvider(func(context.Context, []string) (map[string]railInput, error) {
				t.Fatal("file mode provider called")
				return nil, nil
			})
		}
		shadowOK(t, s.commitPromotion(ctx, "p1", func(p *wsmeta.RailLayoutPatch) error {
			calls++
			if p != nil {
				t.Fatal("disabled patch")
			}
			return nil
		}))
		if calls != 1 || len(s.shadowRowsFor([]string{"p1"})) != 0 {
			t.Fatal("disabled shadow")
		}
	}
}
