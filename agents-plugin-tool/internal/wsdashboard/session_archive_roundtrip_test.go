package wsdashboard

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

var t2Dir = flag.String("t2.dir", "", "cross-version fixture directory")
var t2Mode = flag.String("t2.mode", "sqlite", "old layout mode")
var t2Age = flag.String("t2.age", "within", "old prune clock")
var t2Phase = flag.String("t2.phase", "", "seed or verify")

type t2Runtime struct {
	archiveRuntimeFake
	gone                    map[string]bool // detached and not adopted: the runner forgot them
	createdAt, lastActiveAt time.Time
	endedAt                 time.Time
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
			facts[id] = ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "active", CreatedAt: r.createdAt, LastActiveAt: r.lastActiveAt, EndedAt: r.endedAt}
		}
	}
	return facts
}

func (r *t2Runtime) ExpireArchived(id string) error {
	r.mu.Lock()
	if r.gone == nil {
		r.gone = map[string]bool{}
	}
	r.gone[id] = true
	r.mu.Unlock()
	return nil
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
	rt := &t2Runtime{}
	d := &Daemon{dir: dir, meta: meta, index: idx, layout: layout, log: io.Discard, archiveRuntime: rt, registryRetention: RegistryRetention}
	a := newSessionArchive(d)
	d.archive = a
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
	rt.createdAt = seed.Add(-48 * time.Hour)
	rt.lastActiveAt = seed.Add(-48 * time.Hour)
	rt.endedAt = seed.Add(-time.Hour)
	d.support = sessionGCSupport{}
	d.harnesses = HarnessTraitSet{"claude": {}, "codex": {}}
	d.childGC.absent = func(_ context.Context, ids []string) map[string]bool {
		out := make(map[string]bool, len(ids))
		for _, id := range ids {
			out[id] = true
		}
		return out
	}
	a.reconciled.Store(true)
	shadowOK(t, meta.PutArchiveMigration(ctx, wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}))
	a.initArchiveState(ctx)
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
			if id == "cli" {
				if _, ok := rows[id]; ok {
					t.Fatalf("expired ended_cli row %s survived reconcile", id)
				}
			}
		} else {
			assertArchiveBytes(t, SessionDir(dir, id), id)
		}
	}
	if *t2Age == "beyond" {
		for id, class := range map[string]string{"retired": "retired_lead", "child": "closed_subagent"} {
			row, ok := rows[id]
			if !ok || row.Location != wsmeta.ArchiveHot || row.ExpiryClass != class {
				t.Fatalf("preserved hot row %s before background proof: %+v (present=%v)", id, row, ok)
			}
		}
	}
	wantExpiry := 0
	if *t2Age == "beyond" {
		wantExpiry = 2
	}
	expired, err := a.expiryPass(ctx)
	shadowOK(t, err)
	if expired != wantExpiry {
		t.Fatalf("roundtrip background expiry=%d, want %d", expired, wantExpiry)
	}
	if *t2Age == "beyond" {
		rows, err = meta.CatalogGet(ctx, []string{"retired", "cli", "child"})
		shadowOK(t, err)
		snap, err = meta.Load(ctx)
		shadowOK(t, err)
		for _, id := range []string{"retired", "cli", "child"} {
			if archiveExists(SessionDir(dir, id)) {
				t.Fatalf("expired hot directory %s retained", id)
			}
			if _, ok := rows[id]; ok {
				t.Fatalf("expired row %s retained after proof", id)
			}
			if _, ok := snap.SessionIndex[id]; ok {
				t.Fatalf("expired derived row %s retained", id)
			}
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
	verifyRoundTripHistoryLayoutAndExpiry(t, ctx, d, a, layout, []string{"cold", "unstar", "onlycold", "opchild"})
	t.Logf("v0.55.6 roundtrip mode=%s age=%s: archive bytes, cold scope/order/stars, explicit unstar/delete, open-parent child placement, hot edits, history pagination, expiry and board verified", *t2Mode, *t2Age)
}

func verifyRoundTripHistoryLayoutAndExpiry(t *testing.T, ctx context.Context, d *Daemon, a *sessionArchive, layout *railLayoutStore, wantColdIDs []string) {
	t.Helper()
	coldBefore := a.coldReaderCalls.Load()
	var got []string
	cursor := ""
	for page := 0; ; page++ {
		if page > 20 {
			t.Fatal("roundtrip /rail/history pagination stalled")
		}
		u := "http://localhost" + railHistoryPath + "?limit=2"
		if cursor != "" {
			u += "&cursor=" + cursor
		}
		req := httptest.NewRequest(http.MethodGet, u, nil)
		rec := httptest.NewRecorder()
		d.handleRailHistory(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("roundtrip /rail/history page %d status=%d body=%s", page, rec.Code, rec.Body.String())
		}
		var p railHistoryPage
		shadowOK(t, json.Unmarshal(rec.Body.Bytes(), &p))
		if p.State != railHistoryStateOK {
			t.Fatalf("roundtrip /rail/history state=%q", p.State)
		}
		for _, r := range p.Rows {
			got = append(got, r.ID)
		}
		if p.Exhausted {
			break
		}
		cursor = p.Next
	}
	if a.coldReaderCalls.Load() != coldBefore {
		t.Fatalf("roundtrip /rail/history triggered coldReaderCalls=%d", a.coldReaderCalls.Load()-coldBefore)
	}
	for _, id := range wantColdIDs {
		if !slices.Contains(got, id) {
			t.Fatalf("roundtrip /rail/history missing %q in %v", id, got)
		}
	}
	// Layout edit after reopen succeeds and retains cold layout order/stars.
	editFacts := railFactsOf(RailView{Workspaces: []RailWorkspace{{Path: "/w", Sessions: []RailRow{{ReplyID: "active"}, {ReplyID: "asleep"}}}}})
	shadowApply(t, layout, railLayoutRequest{Op: "unstar", RID: "asleep"}, editFacts)
	if w := layout.doc.Workspaces["/w"]; w == nil || !slices.Contains(w.Stars, "cold") {
		t.Fatalf("roundtrip post-reopen layout edit lost cold star: %+v", w)
	}
	del, err := a.expiryPass(ctx)
	shadowOK(t, err)
	if del != 0 {
		t.Fatalf("roundtrip unexpected expiry deletions=%d", del)
	}
}

// TestArchivePhase2RoundTripWithHistoryAndExpiry runs a self-contained new->old->new
// round-trip across within-retention and beyond-retention clocks, verifying
// Load More /rail/history pagination, layout edits, and bounded expiry.
func TestArchivePhase2RoundTripWithHistoryAndExpiry(t *testing.T) {
	for _, age := range []string{"within", "beyond"} {
		t.Run(age, func(t *testing.T) {
			dir := t.TempDir()
			seedTime := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
			now := seedTime
			if age == "beyond" {
				now = seedTime.Add(RegistryRetention + 24*time.Hour)
			}

			// 1. Seed new-format store (cold archived, hot, open-parent child, archived ended_cli, layout+shadow).
			meta, snap := openTestMetaStore(t, dir)
			layout := openRailLayoutStoreFromMeta(dir, meta, snap)
			layout.setArchivedProvider(catalogArchivedProvider(meta))
			idx := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Log: io.Discard, SessionIndex: meta})
			rt := &t2Runtime{}
			d := &Daemon{dir: dir, meta: meta, index: idx, layout: layout, log: io.Discard, archiveRuntime: rt, registryRetention: RegistryRetention, harnesses: HarnessTraitSet{"claude": {}, "codex": {}}}
			a := newSessionArchive(d)
			d.archive = a
			a.now = func() time.Time { return seedTime }

			doc := emptyLayout()
			doc.WorkspaceOrder = []string{"/w", "/only"}
			doc.Workspaces["/w"] = &railLayoutWS{Order: []string{"active", "opchild", "cold", "asleep", "unstar"}, Stars: []string{"cold", "unstar", "opchild"}}
			doc.Workspaces["/only"] = &railLayoutWS{Order: []string{"onlycold"}, Stars: []string{"onlycold"}}
			replaceLayoutForTest(t, layout, doc)

			cold := []string{"cold", "unstar", "onlycold", "opchild", "oldcli"}
			hot := []string{"active", "asleep", "stopped", "hidden", "retired", "cli", "child"}
			ctx := context.Background()
			oldStr := seedTime.Add(-48 * time.Hour).Format(time.RFC3339)
			closedStr := seedTime.Add(-time.Hour).Format(time.RFC3339)
			putRecord := func(id string, rec map[string]any) {
				t.Helper()
				raw, err := json.Marshal(rec)
				shadowOK(t, err)
				shadowOK(t, meta.PutRecord(ctx, id, dir, raw))
			}
			var rows []wsmeta.CatalogRow
			var g, op archiveGroup
			g.ID = "roundtrip"
			op.ID, op.closure, op.parentLink = "opchild", []string{"opchild"}, "active"
			for _, id := range append(slices.Clone(cold), hot...) {
				reg := Registration{ReplyID: id, Project: dir, Harness: "claude", RegisteredAt: oldStr}
				class := ""
				switch id {
				case "cli", "oldcli":
					reg.EndedAt = seedTime.Add(-time.Hour).Format(time.RFC3339)
					class = "ended_cli"
				case "retired":
					reg.Hosted, reg.Agent = true, true
					reg.EndedAt = seedTime.Add(-time.Hour).Format(time.RFC3339)
					class = "retired_lead"
				case "child", "opchild":
					reg.Hosted, reg.Agent = true, true
					reg.EndedAt = closedStr
					reg.ParentReplyID = "active"
					class = "closed_subagent"
				case "cold":
					reg.Hosted, reg.Agent, reg.HostStopped = true, true, true
				case "active", "asleep", "stopped", "hidden":
					reg.Hosted, reg.Agent = true, true
					reg.HostStopped = id != "active"
				default:
					reg.EndedAt = seedTime.Add(-time.Hour).Format(time.RFC3339)
				}
				shadowOK(t, WriteRegistration(dir, reg))
				switch id {
				case "active":
					putRecord(id, map[string]any{"reply_id": id, "lead": true, "backend": "claude", "created_at": oldStr, "last_active_at": oldStr})
				case "child", "opchild":
					putRecord(id, map[string]any{
						"reply_id": id, "backend": "claude", "created_at": oldStr, "last_active_at": oldStr, "closed_at": closedStr,
						"parent": map[string]any{"kind": "lead", "reply_id": "active"},
					})
				}
				shadowOK(t, os.WriteFile(filepath.Join(SessionDir(dir, id), "bytes"), []byte(id+" retained"), 0o600))
				raw, _ := json.Marshal(Session{Registration: reg, Hidden: id == "hidden"})
				row := wsmeta.CatalogRow{
					ReplyID: id, Location: wsmeta.ArchiveHot, BucketDate: "20261210",
					ArchiveActivity: seedTime.Add(-48 * time.Hour).UnixMilli(), DateSource: "registered",
					ExpiryClass: class, ExpiryBasisAt: reg.LastSeen().UnixMilli(), RowJSON: raw,
				}
				rows = append(rows, row)
				if id == "opchild" {
					op.Members = append(op.Members, archiveMember{ID: id, Bucket: row.BucketDate, Row: row, Stamp: reg.LastSeen()})
				} else if slices.Contains(cold, id) {
					g.Members = append(g.Members, archiveMember{ID: id, Bucket: row.BucketDate, Row: row, Stamp: reg.LastSeen()})
				}
			}
			shadowOK(t, meta.CatalogPutBatch(ctx, rows, &wsmeta.ArchiveMigration{Phase: "done", Classified: true, Complete: true}))
			idx.Refresh()
			idx.Settle()
			shadowOK(t, a.archiveGroup(ctx, g))
			shadowOK(t, a.archiveGroup(ctx, op))
			facts := railFactsOf(RailView{Workspaces: []RailWorkspace{
				{Path: "/w", Sessions: []RailRow{{ReplyID: "active"}, {ReplyID: "opchild"}, {ReplyID: "asleep"}, {ReplyID: "cold"}, {ReplyID: "unstar"}}},
				{Path: "/only", Sessions: []RailRow{{ReplyID: "onlycold"}}},
			}})
			shadowApply(t, layout, railLayoutRequest{Op: "unstar", RID: "unstar"}, facts)
			shadowApply(t, layout, railLayoutRequest{Op: "unstar", RID: "active"}, facts)
			shadowOK(t, os.MkdirAll(filepath.Join(dir, "boards"), 0o700))
			shadowOK(t, os.WriteFile(filepath.Join(dir, "boards", "sentinel"), []byte("board retained"), 0o600))
			idx.Close()
			shadowOK(t, meta.Close())

			// 2. Simulate old-binary run: pruneRegistrationsWith (misses archived oldcli),
			// old persistIndex drops cold session_index entries, old layout prunes cold rows & edits hot star.
			oldMeta, oldSnap := openTestMetaStore(t, dir)
			oldIdx := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Log: io.Discard, SessionIndex: oldMeta})
			oldLookup := func(id string) (agentRecordEnd, bool) {
				switch id {
				case "active", "asleep", "stopped", "hidden":
					return agentRecordEnd{Lead: true}, true
				case "retired":
					return agentRecordEnd{Lead: true, ClosedAt: "2026-12-11T23:00:00Z"}, true
				case "child":
					return agentRecordEnd{ClosedAt: "2026-12-11T23:00:00Z", Parent: &struct {
						Kind    string `json:"kind"`
						ReplyID string `json:"reply_id"`
					}{Kind: "agent", ReplyID: "active"}}, true
				}
				return agentRecordEnd{}, false
			}
			oldPruned := pruneRegistrationsWith(dir, now, RegistryRetention, oldLookup, nil, nil)
			wantOldPruned := 0
			if age == "beyond" {
				wantOldPruned = 3
			}
			if oldPruned != wantOldPruned {
				t.Fatalf("old prune=%d, want %d", oldPruned, wantOldPruned)
			}
			for _, id := range []string{"cold", "onlycold", "unstar", "oldcli"} {
				oldIdx.persistIndex(id, true, wsstate.DirStamp{}, 0)
			}
			oldLayout := openRailLayoutStoreFromMeta(dir, oldMeta, oldSnap)
			oldFacts := railFactsOf(RailView{Workspaces: []RailWorkspace{{Path: "/w", Sessions: []RailRow{{ReplyID: "active"}, {ReplyID: "asleep"}, {ReplyID: "stopped"}, {ReplyID: "hidden"}}}}})
			if ans, err := oldLayout.apply(railLayoutRequest{Op: "star", RID: "active"}, oldFacts, true); err != nil || ans.Reason != "" {
				t.Fatalf("old layout star: %+v %v", ans, err)
			}
			oldIdx.Close()
			shadowOK(t, oldMeta.Close())

			// 3. Reopen new binary: restore cold layout, reconcile, Load More /rail/history, layout edit, and expiry.
			newMeta, newSnap := openTestMetaStore(t, dir)
			newLayout := openRailLayoutStoreFromMeta(dir, newMeta, newSnap)
			newLayout.setArchivedProvider(catalogArchivedProvider(newMeta))
			newIdx := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), Log: io.Discard, SessionIndex: newMeta})
			t.Cleanup(newIdx.Close)
			newRT := &t2Runtime{
				createdAt:    seedTime.Add(-48 * time.Hour),
				lastActiveAt: seedTime.Add(-48 * time.Hour),
				endedAt:      seedTime.Add(-time.Hour),
			}
			newD := &Daemon{
				dir: dir, meta: newMeta, index: newIdx, layout: newLayout, log: io.Discard,
				archiveRuntime: newRT, support: sessionGCSupport{}, registryRetention: RegistryRetention,
				harnesses: HarnessTraitSet{"claude": {}, "codex": {}},
			}
			newD.childGC.absent = func(_ context.Context, ids []string) map[string]bool {
				out := make(map[string]bool, len(ids))
				for _, id := range ids {
					out[id] = true
				}
				return out
			}
			newD.childGC.probe = func(id string) func() bool {
				return wsinbox.ProbeHeldEmpty(wsinbox.Dir(SessionDir(dir, id)))
			}
			newA := newSessionArchive(newD)
			newD.archive = newA
			newA.now = func() time.Time { return now }

			entries, err := os.ReadDir(filepath.Join(dir, sessionsDirName))
			shadowOK(t, err)
			var names []string
			for _, e := range entries {
				if e.IsDir() {
					names = append(names, e.Name())
				}
			}
			shadowOK(t, restoreArchiveLayout(ctx, newLayout, newMeta))
			shadowOK(t, newA.reconcile(ctx, names))
			newA.initArchiveState(ctx)

			// Verify restored layout & cold archive bytes immediately after reopen
			// (before retention expiry removes beyond-retention closed_subagent opchild).
			for _, keep := range []string{"cold", "unstar", "onlycold", "opchild"} {
				assertArchiveBytes(t, ArchivedSessionDir(dir, "20261210", keep), keep)
			}
			if w := newLayout.doc.Workspaces["/w"]; w == nil || !slices.Contains(w.Stars, "active") || !slices.Contains(w.Stars, "cold") || !slices.Contains(w.Stars, "opchild") || slices.Contains(w.Stars, "unstar") {
				t.Fatalf("reopen layout mismatch: %+v", w)
			}

			if age == "beyond" {
				before, err := newMeta.CatalogGet(ctx, []string{"retired", "cli", "child", "oldcli", "opchild"})
				shadowOK(t, err)
				if row, ok := before["retired"]; !ok || row.Location != wsmeta.ArchiveHot || row.ExpiryClass != "retired_lead" {
					t.Fatalf("beyond reconcile hot retired row = %+v (present=%v), want retained retired_lead", row, ok)
				}
				if row, ok := before["child"]; !ok || row.Location != wsmeta.ArchiveHot || row.ExpiryClass != "closed_subagent" {
					t.Fatalf("beyond reconcile hot child row = %+v (present=%v), want retained closed_subagent", row, ok)
				}
				if _, ok := before["cli"]; ok {
					t.Fatal("beyond reconcile retained old-pruned ended_cli cli row")
				}
				if archiveExists(SessionDir(dir, "retired")) || archiveExists(SessionDir(dir, "child")) {
					t.Fatal("old prune retained hot retired/child directory")
				}
			}
			// Run one expiry pass: beyond-retention expires archived ended_cli (oldcli),
			// archived closed_subagent (opchild), and the verified absent-hot retired
			// lead while the retained child record protects its row.
			expDel, err := newA.expiryPass(ctx)
			shadowOK(t, err)
			wantExp := 0
			if age == "beyond" {
				wantExp = 3
			}
			if expDel != wantExp {
				t.Fatalf("reopen expiryPass=%d, want %d", expDel, wantExp)
			}
			if age == "beyond" {
				after, err := newMeta.CatalogGet(ctx, []string{"retired", "cli", "child", "oldcli", "opchild"})
				shadowOK(t, err)
				for _, gone := range []string{"retired", "cli", "oldcli", "opchild"} {
					if _, ok := after[gone]; ok {
						t.Fatalf("beyond expiry retained row %s: %+v", gone, after[gone])
					}
					if archiveExists(SessionDir(dir, gone)) || archiveExists(ArchivedSessionDir(dir, "20261210", gone)) {
						t.Fatalf("beyond expiry retained directory %s", gone)
					}
					if _, found, err := newMeta.Record(ctx, gone); err != nil || found {
						t.Fatalf("beyond expiry retained record %s: found=%v err=%v", gone, found, err)
					}
				}
				if row, ok := after["child"]; !ok || row.ExpiryClass != "closed_subagent" {
					t.Fatalf("beyond expiry lost record-protected child row: %+v (present=%v)", row, ok)
				}
			}

			// Verify /rail/history Load More pagination returns retained cold rows.
			wantHistory := []string{"cold", "unstar", "onlycold"}
			if age == "within" {
				wantHistory = append(wantHistory, "opchild", "oldcli")
			}
			verifyRoundTripHistoryLayoutAndExpiry(t, ctx, newD, newA, newLayout, wantHistory)

			if age == "beyond" {
				for _, gone := range []string{"oldcli", "opchild"} {
					if archiveExists(ArchivedSessionDir(dir, "20261210", gone)) {
						t.Fatalf("expired archived %s still on disk", gone)
					}
				}
			}
			for _, keep := range []string{"cold", "unstar", "onlycold"} {
				assertArchiveBytes(t, ArchivedSessionDir(dir, "20261210", keep), keep)
			}
			for _, keepHot := range []string{"active", "asleep", "stopped", "hidden"} {
				assertArchiveBytes(t, SessionDir(dir, keepHot), keepHot)
			}
			if w := newLayout.doc.Workspaces["/w"]; w == nil || !slices.Contains(w.Stars, "active") || !slices.Contains(w.Stars, "cold") || slices.Contains(w.Stars, "unstar") {
				t.Fatalf("reopen layout mismatch: %+v", w)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "boards", "sentinel"))
			shadowOK(t, err)
			if string(raw) != "board retained" {
				t.Fatal("board lost")
			}
		})
	}
}
