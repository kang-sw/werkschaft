package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestRailLayoutShadowColdFold(t *testing.T) {
	for _, hotStar := range []bool{false, true} {
		t.Run(map[bool]string{false: "coldOnly", true: "mixed"}[hotStar], func(t *testing.T) {
			s := shadowStore(t)
			ctx := context.Background()
			root := filepath.FromSlash("/w/repo")
			linked := filepath.FromSlash("/w/feat")
			view := layoutTestView()
			for i := range view.Workspaces {
				w := &view.Workspaces[i]
				w.Path = filepath.FromSlash(w.Path)
				for j := range w.Worktrees {
					w.Worktrees[j].Path = filepath.FromSlash(w.Worktrees[j].Path)
				}
			}
			facts := railFactsOf(view)
			var rows []wsmeta.CatalogRow
			for id, project := range map[string]string{"cold": filepath.Join(root, "subdir"), "other": filepath.Join(linked, "subdir")} {
				raw, err := json.Marshal(Session{Registration: Registration{Project: project, GitCommonDir: filepath.Join(root, ".git")}})
				shadowOK(t, err)
				rows = append(rows, wsmeta.CatalogRow{ReplyID: id, Location: wsmeta.ArchiveArchived, RowJSON: raw})
			}
			shadowOK(t, s.meta.CatalogPutBatch(ctx, rows, nil))
			doc := emptyLayout()
			stars := []string{"cold", "other"}
			if hotStar {
				stars = append(stars, "a2")
			}
			doc.Workspaces[root] = &railLayoutWS{Order: []string{"a1", "a2", "cold", "other", "a3", "a4"}, Stars: stars}
			shadowSeed(t, s, doc, "cold", "other")
			before := shadowRead(t, s)
			shadowApply(t, s, railLayoutRequest{Op: "move", RID: "a3", After: "a4"}, facts)
			w := s.doc.Workspaces[root]
			if slices.Contains(w.Stars, "cold") || !slices.Contains(w.Stars, "other") {
				t.Fatalf("stars: %v", w.Stars)
			}
			if slices.Index(w.Order, "cold") > slices.Index(w.Order, "a1") {
				t.Fatalf("fold order: %v", w.Order)
			}
			for _, r := range shadowRead(t, s) {
				if r.ReplyID == "cold" && (r.Starred || r.Ordinal != slices.Index(w.Order, "cold") || r.Revision != before[0].Revision+1) {
					t.Fatalf("cold shadow: %+v", r)
				}
				if r.ReplyID == "other" && !r.Starred {
					t.Fatalf("other group changed: %+v", r)
				}
			}
			// Simulate an old writer pruning cold layout fields before reopening.
			old := s.doc.clone()
			old.Workspaces[root].Order = slices.DeleteFunc(slices.Clone(w.Order), func(id string) bool { return id == "cold" })
			patch, err := diffRailLayoutPatch(s.doc, old)
			shadowOK(t, err)
			shadowOK(t, s.meta.UpdateRailLayout(ctx, patch))
			snap, err := s.meta.Load(ctx)
			shadowOK(t, err)
			reopened := openRailLayoutStoreFromMeta("", s.meta, snap)
			reopened.setArchivedProvider(catalogArchivedProvider(s.meta))
			shadowOK(t, reopened.restoreFromShadow(ctx))
			if slices.Contains(reopened.doc.Workspaces[root].Stars, "cold") {
				t.Fatal("reopen re-starred cold member")
			}
			// Promotion independently restores from its row into the pruned document.
			s.doc = old
			shadowOK(t, s.commitPromotion(ctx, "cold", func(p *wsmeta.RailLayoutPatch) error { return nil }))
			if slices.Contains(s.doc.Workspaces[root].Stars, "cold") {
				t.Fatal("promotion re-starred cold member")
			}
		})
	}
}

func TestRailLayoutShadowColdFolderMembership(t *testing.T) {
	s := shadowStore(t)
	ctx := context.Background()
	root := filepath.FromSlash("/w/plain")
	nested := filepath.Join(root, "nested")
	raw, err := json.Marshal(Session{Registration: Registration{Project: filepath.Join(nested, "subdir")}})
	shadowOK(t, err)
	shadowOK(t, s.meta.CatalogPutBatch(ctx, []wsmeta.CatalogRow{{ReplyID: "cold", Location: wsmeta.ArchiveArchived, RowJSON: raw}}, nil))
	view := RailView{Workspaces: []RailWorkspace{
		{Path: root},
		{Path: nested, Sessions: []RailRow{{ReplyID: "p1", Live: true}, {ReplyID: "p2", Live: true}}},
	}}
	doc := emptyLayout()
	doc.Workspaces[nested] = &railLayoutWS{Order: []string{"p1", "cold", "p2"}, Stars: []string{"cold"}}
	shadowSeed(t, s, doc, "cold")
	shadowApply(t, s, railLayoutRequest{Op: "move", RID: "p1", After: "p2"}, railFactsOf(view))
	if slices.Contains(s.doc.Workspaces[nested].Stars, "cold") {
		t.Fatal("deepest folder member remained starred")
	}
	for _, row := range shadowRead(t, s) {
		if row.ReplyID == "cold" && row.Starred {
			t.Fatal("folder shadow remained starred")
		}
	}
}

func TestRailLayoutShadowColdFoldLookupFailure(t *testing.T) {
	s := shadowStore(t)
	doc := emptyLayout()
	doc.Workspaces["/w/plain"] = &railLayoutWS{Order: []string{"p1", "cold", "p2"}, Stars: []string{"cold"}}
	replaceLayoutForTest(t, s, doc)
	calls := 0
	s.setArchivedProvider(func(context.Context, []string) (map[string]railInput, error) {
		calls++
		return nil, errors.New("lookup failed")
	})
	shadowApply(t, s, railLayoutRequest{Op: "move", RID: "p1", After: "p2"}, layoutTestFacts())
	if calls != 1 || !slices.Contains(s.doc.Workspaces["/w/plain"].Stars, "cold") || !slices.Contains(s.doc.Workspaces["/w/plain"].Order, "cold") {
		t.Fatalf("uncertain membership changed: %+v", s.doc)
	}
}

func TestRailLayoutShadowColdFoldFileOnly(t *testing.T) {
	s := openRailLayoutStore(t.TempDir())
	doc := emptyLayout()
	doc.Workspaces["/w/plain"] = &railLayoutWS{Order: []string{"p1", "cold", "p2"}, Stars: []string{"cold", "p2"}}
	replaceLayoutForTest(t, s, doc)
	shadowApply(t, s, railLayoutRequest{Op: "move", RID: "p1", After: "p2"}, layoutTestFacts())
	if slices.Contains(s.doc.Workspaces["/w/plain"].Stars, "cold") || slices.Contains(s.doc.Workspaces["/w/plain"].Order, "cold") {
		t.Fatal("file-only pruning changed")
	}
}
