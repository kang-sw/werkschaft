package wsdashboard

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

var t2Dir = flag.String("t2.dir", "", "cross-version fixture directory")
var t2Mode = flag.String("t2.mode", "sqlite", "old layout mode")
var t2Age = flag.String("t2.age", "within", "old prune clock")
var t2Phase = flag.String("t2.phase", "", "seed or verify")

type t2Runtime struct {
	archiveRuntimeFake
	gone map[string]bool // detached and not adopted: the runner forgot them
}

func (r *t2Runtime) ArchiveFacts(ids []string) map[string]ArchiveRuntimeFacts {
	r.mu.Lock()
	defer r.mu.Unlock()
	facts := map[string]ArchiveRuntimeFacts{}
	for _, id := range ids {
		if r.gone[id] {
			continue
		}
		switch id {
		case "cold":
			facts[id] = ArchiveRuntimeFacts{Known: true, Lead: true, Parked: true}
		case "active":
			facts[id] = ArchiveRuntimeFacts{Known: true, Lead: true}
		case "opchild":
			// (3789)=a: a closed subagent of the open, hot "active" lead.
			facts[id] = ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "active"}
		}
	}
	return facts
}

func (r *t2Runtime) ArchiveDetach(id string) error {
	r.mu.Lock()
	if r.gone == nil {
		r.gone = map[string]bool{}
	}
	r.gone[id] = true
	r.mu.Unlock()
	return r.archiveRuntimeFake.ArchiveDetach(id)
}

func (r *t2Runtime) AdoptArchived(id string) error {
	r.mu.Lock()
	delete(r.gone, id)
	r.mu.Unlock()
	return r.archiveRuntimeFake.AdoptArchived(id)
}

// TestArchiveT2RoundTrip is intentionally split across processes. The middle
// process compiles the harness in testdata/t2 against the actual stable tag.
func TestArchiveT2RoundTrip(t *testing.T) {
	dir := *t2Dir
	if dir == "" {
		t.Skip("run testdata/t2/roundtrip.sh with extracted v0.55.6 source")
	}
	ctx := context.Background()
	meta, snap := openTestMetaStore(t, dir)
	layout := openRailLayoutStoreFromMeta(dir, meta, snap)
	layout.setArchivedProvider(catalogArchivedProvider(meta))
	idx := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Log: io.Discard, SessionIndex: meta})
	t.Cleanup(idx.Close)
	a := newSessionArchive(&Daemon{dir: dir, meta: meta, index: idx, layout: layout, log: io.Discard, archiveRuntime: &t2Runtime{}})
	seed := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	now := seed
	if *t2Age == "beyond" {
		now = seed.Add(RegistryRetention + 24*time.Hour)
	}
	a.now = func() time.Time { return now }
	cold := []string{"cold", "unstar", "deleted", "onlycold", "opchild"}
	hot := []string{"active", "asleep", "stopped", "hidden", "retired", "cli", "child"}
	if *t2Phase == "seed" {
		doc := emptyLayout()
		doc.WorkspaceOrder = []string{"/w", "/only"}
		doc.Workspaces["/w"] = &railLayoutWS{Order: []string{"active", "opchild", "cold", "asleep", "unstar", "deleted"}, Stars: []string{"cold", "unstar", "deleted", "opchild"}}
		doc.Workspaces["/only"] = &railLayoutWS{Order: []string{"onlycold"}, Stars: []string{"onlycold"}}
		replaceLayoutForTest(t, layout, doc)
		var rows []wsmeta.CatalogRow
		var g, op archiveGroup
		g.ID = "roundtrip"
		// The open-parent child detaches alone: its closure is itself plus the
		// single link to its hot, open parent.
		op.ID, op.closure, op.parentLink = "opchild", []string{"opchild"}, "active"
		for _, id := range append(slices.Clone(cold), hot...) {
			reg := Registration{ReplyID: id, Project: dir, Harness: "claude", RegisteredAt: seed.Add(-48 * time.Hour).Format(time.RFC3339)}
			class := ""
			switch id {
			case "cli":
				reg.EndedAt = seed.Add(-time.Hour).Format(time.RFC3339)
				class = "ended_cli"
			case "retired":
				reg.Hosted = true
				reg.Agent = true
				reg.EndedAt = seed.Add(-time.Hour).Format(time.RFC3339)
				class = "retired_lead"
			case "child", "opchild":
				reg.Hosted = true
				reg.Agent = true
				reg.EndedAt = seed.Add(-time.Hour).Format(time.RFC3339)
				class = "closed_subagent"
			case "cold":
				reg.Hosted = true
				reg.Agent = true
				reg.HostStopped = true
			case "active", "asleep", "stopped", "hidden":
				reg.Hosted = true
				reg.Agent = true
				reg.HostStopped = id != "active"
			default:
				reg.EndedAt = seed.Add(-time.Hour).Format(time.RFC3339)
			}
			shadowOK(t, WriteRegistration(dir, reg))
			shadowOK(t, os.WriteFile(filepath.Join(SessionDir(dir, id), "bytes"), []byte(id+" retained"), 0600))
			raw, _ := json.Marshal(Session{Registration: reg, Hidden: id == "hidden"})
			row := wsmeta.CatalogRow{ReplyID: id, Location: wsmeta.ArchiveHot, BucketDate: "20261210", ArchiveActivity: seed.Add(-48 * time.Hour).UnixMilli(), DateSource: "registered", ExpiryClass: class, ExpiryBasisAt: reg.LastSeen().UnixMilli(), RowJSON: raw}
			rows = append(rows, row)
			if id == "opchild" {
				op.Members = append(op.Members, archiveMember{ID: id, Bucket: row.BucketDate, Row: row, Stamp: reg.LastSeen()})
			} else if slices.Contains(cold, id) {
				g.Members = append(g.Members, archiveMember{ID: id, Bucket: row.BucketDate, Row: row, Stamp: reg.LastSeen()})
			}
		}
		shadowOK(t, meta.CatalogPutBatch(ctx, rows, nil))
		idx.Refresh()
		idx.Settle()
		for _, id := range cold {
			if _, ok := idx.PeekSession(id); !ok {
				t.Fatalf("seed missing index %s", id)
			}
		}
		shadowOK(t, a.archiveGroup(ctx, g))
		shadowOK(t, a.archiveGroup(ctx, op))
		facts := railFactsOf(RailView{Workspaces: []RailWorkspace{{Path: "/w", Sessions: []RailRow{{ReplyID: "active"}, {ReplyID: "opchild"}, {ReplyID: "asleep"}, {ReplyID: "cold"}, {ReplyID: "unstar"}, {ReplyID: "deleted"}}}, {Path: "/only", Sessions: []RailRow{{ReplyID: "onlycold"}}}}})
		shadowApply(t, layout, railLayoutRequest{Op: "unstar", RID: "unstar"}, facts)
		shadowOK(t, os.RemoveAll(ArchivedSessionDir(dir, "20261210", "deleted")))
		shadowOK(t, meta.CatalogDelete(ctx, []string{"deleted"}))
		delete(facts.rows, "deleted")
		shadowApply(t, layout, railLayoutRequest{Op: "unstar", RID: "active"}, facts)
		// File fallback has a separate authority boundary: old file writes do not
		// override the already-cut-over SQLite store on new reopen.
		replaceLayoutForTest(t, openRailLayoutStore(dir), layout.doc.clone())
		shadowOK(t, os.MkdirAll(filepath.Join(dir, "boards"), 0700))
		shadowOK(t, os.WriteFile(filepath.Join(dir, "boards", "sentinel"), []byte("board retained"), 0600))
		return
	}
	if *t2Phase != "verify" {
		t.Fatal("-t2.phase must be seed or verify")
	}
	entries, err := os.ReadDir(filepath.Join(dir, sessionsDirName))
	shadowOK(t, err)
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	shadowOK(t, restoreArchiveLayout(ctx, layout, meta))
	shadowOK(t, a.reconcile(ctx, names))
	snap, err = meta.Load(ctx)
	shadowOK(t, err)
	rows, err := meta.CatalogGet(ctx, append(slices.Clone(cold), hot...))
	shadowOK(t, err)
	for _, id := range []string{"cold", "unstar", "onlycold", "opchild"} {
		assertArchiveBytes(t, ArchivedSessionDir(dir, "20261210", id), id)
		if rows[id].Location != wsmeta.ArchiveArchived {
			t.Fatalf("cold catalog %s: %+v", id, rows[id])
		}
	}
	if _, ok := rows["deleted"]; ok {
		t.Fatal("deleted catalog resurrected")
	}
	w := layout.doc.Workspaces["/w"]
	if w == nil || !slices.Contains(w.Stars, "cold") || slices.Contains(w.Stars, "unstar") || slices.Contains(w.Stars, "deleted") || slices.Contains(w.Order, "deleted") {
		t.Fatalf("restored layout: %+v", w)
	}
	if !slices.Contains(w.Order, "cold") || slices.Index(w.Order, "cold") > slices.Index(w.Order, "asleep") {
		t.Fatalf("cold anchor lost: %v", w.Order)
	}
	if i := slices.Index(w.Order, "opchild"); i < 0 || i > slices.Index(w.Order, "cold") || !slices.Contains(w.Stars, "opchild") {
		t.Fatalf("open-parent child placement lost: %+v", w)
	}
	only := layout.doc.Workspaces["/only"]
	if only == nil || !slices.Contains(only.Stars, "onlycold") || !slices.Contains(layout.doc.WorkspaceOrder, "/only") {
		t.Fatal("cold-only scope lost")
	}
	if *t2Mode == "sqlite" && !slices.Contains(w.Stars, "active") {
		t.Fatal("old hot star lost")
	}
	for _, id := range hot {
		expired := slices.Contains([]string{"retired", "cli", "child"}, id) && *t2Age == "beyond"
		if expired {
			if archiveExists(SessionDir(dir, id)) {
				t.Fatalf("old prune retained %s", id)
			}
			if _, ok := rows[id]; ok {
				t.Fatalf("expired row %s retained or marked missing", id)
			}
			if _, ok := snap.SessionIndex[id]; ok {
				t.Fatalf("expired derived row %s retained", id)
			}
		} else {
			assertArchiveBytes(t, SessionDir(dir, id), id)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "boards", "sentinel"))
	shadowOK(t, err)
	if string(raw) != "board retained" {
		t.Fatal("board lost")
	}
	if *t2Mode == "file" {
		file := openRailLayoutStore(dir)
		if !slices.Contains(file.doc.Workspaces["/w"].Stars, "active") {
			t.Fatal("old file edit lost")
		}
		if slices.Contains(w.Stars, "active") {
			t.Fatal("post-cutover file edit imported")
		}
	}
	t.Logf("v0.55.6 roundtrip mode=%s age=%s: archive bytes, cold scope/order/stars, explicit unstar/delete, open-parent child placement, hot edits, expiry and board verified", *t2Mode, *t2Age)
}
