package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func archiveOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func archiveCount(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	archiveOK(t, s.read(context.Background(), func(q querier) error {
		return q.QueryRowContext(context.Background(), "SELECT count(*) FROM "+table).Scan(&n)
	}))
	return n
}
func archiveRow(id string) CatalogRow {
	return CatalogRow{ReplyID: id, Location: ArchiveArchived, BucketDate: "20261212", ArchiveActivity: 123, DateSource: "activity", RowJSON: []byte("{}")}
}
func archiveIntent(id, group string) ArchiveIntent {
	return ArchiveIntent{ReplyID: id, GroupID: group, Src: "sessions/" + id, Dst: "sessions-archive/20261212/" + id, BucketDate: "20261212", CreatedAt: 12}
}

func TestArchiveSchemaSurvivesReimportAndReopen(t *testing.T) {
	s, dir := importedStore(t)
	ctx := context.Background()
	archiveOK(t, s.CatalogPutBatch(ctx, []CatalogRow{archiveRow("cold")}, &ArchiveMigration{Phase: "move", Cursor: "cold", Classified: true}))
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("cold", "g")}, []LayoutShadowRow{{Scope: "/w", ReplyID: "cold", Starred: true}}))
	tables := []string{"session_archive_catalog", "session_archive_intents", "session_layout_shadow", "session_archive_migration"}
	for _, table := range keyedTables {
		for _, want := range tables {
			if table == want {
				t.Fatalf("%s in clear-list", table)
			}
		}
	}
	// Exercise the exact reimport clear-list, including foreign-key order.
	archiveOK(t, s.write(ctx, durable, func(tx *sql.Tx) error {
		for _, table := range keyedTables {
			if _, err := tx.Exec("DELETE FROM " + table); err != nil {
				return err
			}
		}
		return nil
	}))
	for _, table := range tables {
		if archiveCount(t, s, table) != 1 {
			t.Fatal(table)
		}
	}
	if SchemaVersion != 1 {
		t.Fatal(SchemaVersion)
	}
	archiveOK(t, s.Close())
	s = openTest(t, dir, testOpts())
	for _, table := range tables {
		if archiveCount(t, s, table) != 1 {
			t.Fatal(table)
		}
	}
	var indexes int
	archiveOK(t, s.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='index' AND name IN ('session_archive_catalog_page','session_archive_catalog_location','session_archive_catalog_expiry','session_archive_catalog_seq','session_layout_shadow_id')").Scan(&indexes)
	}))
	if indexes != 5 {
		t.Fatal(indexes)
	}
}

func TestArchiveIntentConflictAndMissingCommitAreAtomic(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("a", "g")}, nil))
	err := s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("b", "g"), archiveIntent("a", "other")}, []LayoutShadowRow{{Scope: "w", ReplyID: "b"}})
	if !errors.Is(err, ErrIntentPending) {
		t.Fatal(err)
	}
	pending, err := s.IntentsPending(ctx)
	archiveOK(t, err)
	if len(pending) != 1 || pending[0].ReplyID != "a" || archiveCount(t, s, "session_layout_shadow") != 0 {
		t.Fatal(pending)
	}
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("b", "g")}, nil))
	archiveOK(t, s.ClearIntent(ctx, "b", false))
	seq, err := s.ArchiveCommit(ctx, "g", []CatalogRow{archiveRow("a"), archiveRow("b")})
	if !errors.Is(err, ErrNoIntent) || seq != 0 || archiveCount(t, s, "session_archive_catalog") != 0 {
		t.Fatalf("%d %v", seq, err)
	}
	_, found, err := s.IntentFor(ctx, "a")
	archiveOK(t, err)
	if !found {
		t.Fatal("lost valid intent")
	}
	if err = s.PromoteBegin(ctx, archiveIntent("a", "p")); !errors.Is(err, ErrIntentPending) {
		t.Fatal(err)
	}
	if _, err = s.PromoteCommit(ctx, "a", 12, nil); !errors.Is(err, ErrNoIntent) {
		t.Fatal(err)
	}
}

func TestArchiveCommitSequenceAndAbort(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	for _, id := range []string{"a", "b", "c"} {
		archiveOK(t, s.PutSessionIndex(ctx, SessionIndexEntry{ReplyID: id, RegistrationJSON: []byte("{}"), CountUnheldAcks: 3}))
	}
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("a", "g"), archiveIntent("b", "g")}, nil))
	seq, err := s.ArchiveCommit(ctx, "g", []CatalogRow{archiveRow("a"), archiveRow("b")})
	archiveOK(t, err)
	if seq != 1 {
		t.Fatal(seq)
	}
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("c", "h")}, nil))
	seq2, err := s.ArchiveCommit(ctx, "h", []CatalogRow{archiveRow("c")})
	archiveOK(t, err)
	if seq2 <= seq {
		t.Fatal(seq2)
	}
	got, err := s.CatalogGet(ctx, []string{"a", "b", "c"})
	archiveOK(t, err)
	for _, id := range []string{"a", "b"} {
		r := got[id]
		if r.ArchiveSeq != seq || r.Location != ArchiveArchived || r.BucketDate != "20261212" || r.ArchiveActivity != 123 || r.GroupID != "g" {
			t.Fatal(r)
		}
	}
	for _, table := range []string{"session_index", "session_index_acks", "session_archive_intents"} {
		if archiveCount(t, s, table) != 0 {
			t.Fatal(table)
		}
	}
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("d", "abort")}, []LayoutShadowRow{{Scope: "w", ReplyID: "d"}, {Scope: "other", ReplyID: "d"}, {Scope: "w", ReplyID: "keep"}}))
	archiveOK(t, s.ArchiveAbort(ctx, "abort"))
	shadows, err := s.ShadowRows(ctx)
	archiveOK(t, err)
	if len(shadows) != 1 || shadows[0].ReplyID != "keep" || archiveCount(t, s, "session_archive_intents") != 0 {
		t.Fatal(shadows)
	}
}
func TestArchivePromoteWithAndWithoutLayout(t *testing.T) {
	for _, withPatch := range []bool{false, true} {
		t.Run(fmt.Sprint(withPatch), func(t *testing.T) {
			s, _ := importedStore(t)
			ctx := context.Background()
			archiveOK(t, s.CatalogPutBatch(ctx, []CatalogRow{archiveRow("cold")}, nil))
			archiveOK(t, s.UpdateRailLayoutWithShadow(ctx, RailLayoutPatch{}, []LayoutShadowRow{{Scope: "w", ReplyID: "cold"}, {Scope: "x", ReplyID: "cold"}}, nil))
			archiveOK(t, s.PromoteBegin(ctx, archiveIntent("cold", "p")))
			var patch *RailLayoutPatch
			if withPatch {
				patch = &RailLayoutPatch{OrderChanged: true, WorkspaceOrder: []string{"new"}, PutWorkspaces: map[string]json.RawMessage{"new": json.RawMessage(`{"order":["cold"]}`)}}
			}
			seq, err := s.PromoteCommit(ctx, "cold", 987, patch)
			archiveOK(t, err)
			got, err := s.CatalogGet(ctx, []string{"cold"})
			archiveOK(t, err)
			if got["cold"].Location != ArchiveHot || got["cold"].PromotedAt != 987 || got["cold"].ArchiveSeq != seq || seq <= 0 {
				t.Fatal(got)
			}
			if archiveCount(t, s, "session_layout_shadow") != 0 || archiveCount(t, s, "session_archive_intents") != 0 {
				t.Fatal("recovery rows remain")
			}
			if withPatch {
				var raw string
				archiveOK(t, s.read(ctx, func(q querier) error {
					return q.QueryRowContext(ctx, "SELECT body_json FROM rail_layout_workspaces WHERE workspace='new'").Scan(&raw)
				}))
				if raw != string(patch.PutWorkspaces["new"]) {
					t.Fatal(raw)
				}
			}
		})
	}
}

func TestArchivePromoteStampsFreshSeqForSinceMode(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	maxSeq, err := s.MaxArchiveSeq(ctx)
	archiveOK(t, err)
	if maxSeq != 0 {
		t.Fatalf("empty MaxArchiveSeq = %d, want 0", maxSeq)
	}
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("a", "g1"), archiveIntent("b", "g1")}, nil))
	seq1, err := s.ArchiveCommit(ctx, "g1", []CatalogRow{archiveRow("a"), archiveRow("b")})
	archiveOK(t, err)
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("c", "g2")}, nil))
	seq2, err := s.ArchiveCommit(ctx, "g2", []CatalogRow{archiveRow("c")})
	archiveOK(t, err)
	if seq2 <= seq1 {
		t.Fatalf("seq2=%d <= seq1=%d", seq2, seq1)
	}
	maxSeq, err = s.MaxArchiveSeq(ctx)
	archiveOK(t, err)
	if maxSeq != seq2 {
		t.Fatalf("MaxArchiveSeq = %d, want %d", maxSeq, seq2)
	}
	// Multi-member archive group tail lookup returns remaining sibling at same seq.
	tail, err := s.CatalogSeqTail(ctx, seq1, "a")
	archiveOK(t, err)
	if len(tail) != 1 || tail[0].ReplyID != "b" || tail[0].ArchiveSeq != seq1 {
		t.Fatalf("CatalogSeqTail = %+v, want [b]", tail)
	}
	// Promoting an archived row stamps a fresh MAX+1 archive_seq so since-mode reports it.
	archiveOK(t, s.PromoteBegin(ctx, archiveIntent("a", "p1")))
	seq3, err := s.PromoteCommit(ctx, "a", 1234, nil)
	archiveOK(t, err)
	if seq3 <= seq2 {
		t.Fatalf("PromoteCommit seq = %d, want > %d", seq3, seq2)
	}
	maxSeq, err = s.MaxArchiveSeq(ctx)
	archiveOK(t, err)
	if maxSeq != seq3 {
		t.Fatalf("MaxArchiveSeq after promote = %d, want %d", maxSeq, seq3)
	}
	since, err := s.CatalogArchivedSince(ctx, seq2, 50)
	archiveOK(t, err)
	if len(since) != 1 || since[0].ReplyID != "a" || since[0].Location != ArchiveHot || since[0].ArchiveSeq != seq3 {
		t.Fatalf("CatalogArchivedSince(%d) = %+v, want promoted hot row a at seq %d", seq2, since, seq3)
	}
	// CatalogPutBatchSeq also advances archive_seq atomically.
	conflict := archiveRow("c")
	conflict.Location = ArchiveConflict
	seq4, err := s.CatalogPutBatchSeq(ctx, []CatalogRow{conflict}, nil)
	archiveOK(t, err)
	if seq4 <= seq3 {
		t.Fatalf("CatalogPutBatchSeq seq = %d, want > %d", seq4, seq3)
	}
	since2, err := s.CatalogArchivedSince(ctx, seq3, 50)
	archiveOK(t, err)
	if len(since2) != 1 || since2[0].ReplyID != "c" || since2[0].Location != ArchiveConflict || since2[0].ArchiveSeq != seq4 {
		t.Fatalf("CatalogArchivedSince(%d) = %+v, want conflict row c at seq %d", seq3, since2, seq4)
	}
}

func TestShadowEmptyPatchRevisionDeleteAndAtomicFault(t *testing.T) {
	fault := false
	opts := testOpts()
	opts.Fault = func(stage string) error {
		if fault && stage == "before-commit" {
			return errors.New("injected")
		}
		return nil
	}
	s, _ := importedStoreWithOptions(t, opts)
	ctx := context.Background()
	row := LayoutShadowRow{Scope: "w", ReplyID: "cold", Starred: true}
	archiveOK(t, s.UpdateRailLayoutWithShadow(ctx, RailLayoutPatch{}, []LayoutShadowRow{row}, nil))
	archiveOK(t, s.UpdateRailLayoutWithShadow(ctx, RailLayoutPatch{}, []LayoutShadowRow{row}, nil))
	shadows, err := s.ShadowRows(ctx)
	archiveOK(t, err)
	if len(shadows) != 1 || shadows[0].Revision != 2 {
		t.Fatal(shadows)
	}
	before, err := s.Load(ctx)
	archiveOK(t, err)
	patch := RailLayoutPatch{OrderChanged: true, WorkspaceOrder: []string{"changed"}, PutWorkspaces: map[string]json.RawMessage{"changed": json.RawMessage("{}")}}
	fault = true
	err = s.UpdateRailLayoutWithShadow(ctx, patch, []LayoutShadowRow{{Scope: "w", ReplyID: "new"}}, []ShadowKey{{Scope: "w", ReplyID: "cold"}})
	if err == nil {
		t.Fatal("fault did not abort")
	}
	fault = false
	after, err := s.Load(ctx)
	archiveOK(t, err)
	now, err := s.ShadowRows(ctx)
	archiveOK(t, err)
	if !reflect.DeepEqual(before.RailLayout, after.RailLayout) || !reflect.DeepEqual(shadows, now) {
		t.Fatal("partial commit")
	}
	archiveOK(t, s.UpdateRailLayoutWithShadow(ctx, RailLayoutPatch{}, nil, []ShadowKey{{Scope: "w", ReplyID: "cold"}}))
	if archiveCount(t, s, "session_layout_shadow") != 0 {
		t.Fatal("delete failed")
	}
}

func TestCatalogPageKeysetAndLimits(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	var rows []CatalogRow
	for i := 0; i < 260; i++ {
		r := archiveRow(fmt.Sprintf("row%04d", i))
		r.ArchiveActivity = int64(i / 2)
		r.BucketDate = fmt.Sprintf("202612%02d", i/100+1)
		r.ArchiveSeq = int64(i + 1)
		if i%3 == 0 {
			r.Location = ArchiveConflict
		} else if i%3 == 1 {
			r.Location = ArchivePendingHot
		}
		rows = append(rows, r)
	}
	for _, loc := range []ArchiveLocation{ArchiveHot, ArchiveMissing} {
		r := archiveRow(string(loc))
		r.Location = loc
		r.BucketDate = "99999999"
		rows = append(rows, r)
	}
	archiveOK(t, s.CatalogPutBatch(ctx, rows, nil))
	page, err := s.CatalogPage(ctx, nil, 999)
	archiveOK(t, err)
	if len(page) != 200 {
		t.Fatal(len(page))
	}
	def, err := s.CatalogPage(ctx, nil, 0)
	archiveOK(t, err)
	if len(def) != 50 {
		t.Fatal(len(def))
	}
	one, err := s.CatalogPage(ctx, nil, -1)
	archiveOK(t, err)
	if len(one) != 1 {
		t.Fatal(len(one))
	}
	var all []CatalogRow
	var cursor *CatalogCursor
	for {
		page, err = s.CatalogPage(ctx, cursor, 17)
		archiveOK(t, err)
		if len(page) == 0 {
			break
		}
		all = append(all, page...)
		r := page[len(page)-1]
		cursor = &CatalogCursor{r.BucketDate, r.ArchiveActivity, r.ReplyID}
	}
	if len(all) != 260 {
		t.Fatal(len(all))
	}
	seen := map[string]bool{}
	for i, r := range all {
		if seen[r.ReplyID] || r.Location == ArchiveHot || r.Location == ArchiveMissing {
			t.Fatal(r)
		}
		seen[r.ReplyID] = true
		if i > 0 {
			a := all[i-1]
			if a.BucketDate < r.BucketDate || a.BucketDate == r.BucketDate && (a.ArchiveActivity < r.ArchiveActivity || a.ArchiveActivity == r.ArchiveActivity && a.ReplyID >= r.ReplyID) {
				t.Fatalf("out of order %v %v", a, r)
			}
		}
	}
	since, err := s.CatalogArchivedSince(ctx, 258, 20)
	archiveOK(t, err)
	if len(since) != 2 || since[0].ArchiveSeq != 259 || since[1].ArchiveSeq != 260 {
		t.Fatal(since)
	}
	by, err := s.CatalogByLocation(ctx, ArchiveHot, "", 20)
	archiveOK(t, err)
	if len(by) != 1 || by[0].ReplyID != "hot" {
		t.Fatal(by)
	}
	by, err = s.CatalogByLocation(ctx, ArchiveHot, "hot", 20)
	archiveOK(t, err)
	if len(by) != 0 {
		t.Fatal(by)
	}
}
func TestCatalogCountsDeleteAndChunking(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	var rows []CatalogRow
	var ids []string
	for i := 0; i < 1101; i++ {
		id := fmt.Sprintf("id%04d", i)
		ids = append(ids, id)
		rows = append(rows, archiveRow(id))
	}
	archiveOK(t, s.CatalogPutBatch(ctx, rows, nil))
	got, err := s.CatalogGet(ctx, ids)
	archiveOK(t, err)
	if len(got) != len(ids) {
		t.Fatal(len(got))
	}
	found, err := s.CatalogSetCounts(ctx, ids[0], 1, 2, 3)
	archiveOK(t, err)
	if !found {
		t.Fatal("missing")
	}
	writes := s.dirtyWrites
	got, err = s.CatalogGet(ctx, ids[:1])
	archiveOK(t, err)
	stamp := got[ids[0]].UpdatedAt
	found, err = s.CatalogSetCounts(ctx, ids[0], 1, 2, 3)
	archiveOK(t, err)
	if !found || s.dirtyWrites != writes {
		t.Fatal("unchanged counts committed")
	}
	got, err = s.CatalogGet(ctx, ids[:1])
	archiveOK(t, err)
	if got[ids[0]].UpdatedAt != stamp {
		t.Fatal(got)
	}
	found, err = s.CatalogSetCounts(ctx, "absent", 1, 2, 3)
	archiveOK(t, err)
	if found || s.dirtyWrites != writes {
		t.Fatal("missing row written")
	}
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent(ids[0], "g")}, []LayoutShadowRow{{Scope: "w", ReplyID: ids[0]}}))
	archiveOK(t, s.PutSessionIndex(ctx, SessionIndexEntry{ReplyID: ids[0], RegistrationJSON: []byte("{}")}))
	archiveOK(t, s.CatalogDelete(ctx, ids))
	for _, table := range []string{"session_archive_catalog", "session_layout_shadow", "session_archive_intents", "session_index", "session_index_acks"} {
		if archiveCount(t, s, table) != 0 {
			t.Fatal(table)
		}
	}
}

func TestArchiveSnapshotExcludesColdButRecordIsLazyFull(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	archiveOK(t, s.PutRecord(ctx, "cold", "gen", []byte(`{"holder_id":"holder","value":1}`)))
	archiveOK(t, s.PatchRecord(ctx, "cold", map[string]json.RawMessage{"value": json.RawMessage("2")}))
	archiveOK(t, s.SetHolderCursor(ctx, "cold", "holder", 23))
	archiveOK(t, s.CatalogPutBatch(ctx, []CatalogRow{archiveRow("cold")}, nil))
	archiveOK(t, s.PutSessionIndex(ctx, SessionIndexEntry{ReplyID: "cold", RegistrationJSON: []byte("{}"), CountUnheldAcks: 4}))
	// Corrupt a cold delta: a bounded snapshot must never decode it.
	archiveOK(t, s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE agent_record_deltas SET patch_json='invalid' WHERE reply_id='cold'")
		return err
	}))
	snap, err := s.Load(ctx)
	archiveOK(t, err)
	if _, ok := snap.Records["cold"]; ok {
		t.Fatal("cold record loaded")
	}
	if _, ok := snap.SessionIndex["cold"]; ok {
		t.Fatal("cold index loaded")
	}
	active, err := s.LoadActiveRecords(ctx)
	archiveOK(t, err)
	if _, ok := active["cold"]; ok {
		t.Fatal("cold active record")
	}
	archiveOK(t, s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE agent_record_deltas SET patch_json='{"value":2}' WHERE reply_id='cold'`)
		return err
	}))
	for _, load := range []func(context.Context, string) (AgentRecord, bool, error){s.Record, s.LoadRecord} {
		rec, ok, err := load(ctx, "cold")
		archiveOK(t, err)
		if !ok || rec.Deltas != 1 || rec.HolderCursors["holder"] != 23 || !strings.Contains(string(rec.JSON), `"value":2`) || !strings.Contains(string(rec.JSON), `"holder_seq":23`) {
			t.Fatal(rec)
		}
	}
	full, err := s.Records(ctx)
	archiveOK(t, err)
	if _, ok := full["cold"]; !ok {
		t.Fatal("full records filtered")
	}
}

func TestArchiveMigrationRoundTripAndBatchRollback(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	m, err := s.ArchiveMigrationState(ctx)
	archiveOK(t, err)
	if m != (ArchiveMigration{Phase: "classify"}) {
		t.Fatal(m)
	}
	want := ArchiveMigration{Phase: "move", Cursor: "after", Classified: true}
	archiveOK(t, s.CatalogPutBatch(ctx, []CatalogRow{archiveRow("cold")}, &want))
	m, err = s.ArchiveMigrationState(ctx)
	archiveOK(t, err)
	if m != want {
		t.Fatal(m)
	}
	bad := ArchiveMigration{Phase: "invalid"}
	if err = s.CatalogPutBatch(ctx, []CatalogRow{archiveRow("rollback")}, &bad); err == nil {
		t.Fatal("bad phase accepted")
	}
	got, err := s.CatalogGet(ctx, []string{"rollback"})
	archiveOK(t, err)
	if len(got) != 0 {
		t.Fatal("partial catalog batch")
	}
	want.Phase = "done"
	want.Complete = true
	archiveOK(t, s.PutArchiveMigration(ctx, want))
	m, err = s.ArchiveMigrationState(ctx)
	archiveOK(t, err)
	if m != want {
		t.Fatal(m)
	}
}

func TestArchiveImportFenceAndIDValidation(t *testing.T) {
	s := openTest(t, t.TempDir(), testOpts())
	ctx := context.Background()
	if _, err := s.CatalogGet(ctx, []string{"cold"}); !errors.Is(err, ErrNotImported) {
		t.Fatal(err)
	}
	if err := s.CatalogPutBatch(ctx, []CatalogRow{archiveRow("cold")}, nil); !errors.Is(err, ErrNotImported) {
		t.Fatal(err)
	}
	archiveOK(t, func() error { _, err := s.Commit(ctx, testCommit()); return err }())
	if _, err := s.CatalogGet(ctx, []string{"../bad"}); err == nil {
		t.Fatal("bad id")
	}
	if _, _, err := s.LoadRecord(ctx, "../bad"); err == nil {
		t.Fatal("bad id")
	}
}

func TestArchiveShadowRowsForUsesReplyIDIndex(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	var shadows []LayoutShadowRow
	for i := 0; i < 100; i++ {
		shadows = append(shadows, LayoutShadowRow{Scope: "/w", ReplyID: fmt.Sprintf("cold%03d", i)})
	}
	archiveOK(t, s.UpdateRailLayoutWithShadow(ctx, RailLayoutPatch{}, shadows, nil))
	rows, err := s.ShadowRowsFor(ctx, "cold050")
	archiveOK(t, err)
	if len(rows) != 1 || rows[0].ReplyID != "cold050" {
		t.Fatalf("read rows=%+v", rows)
	}
	archiveOK(t, s.read(ctx, func(q querier) error {
		return archiveEach(ctx, q, "EXPLAIN QUERY PLAN SELECT scope,reply_id FROM session_layout_shadow WHERE reply_id=? ORDER BY scope,reply_id", func(row scanner) error {
			var id, parent, unused int
			var detail string
			if err := row.Scan(&id, &parent, &unused, &detail); err != nil {
				return err
			}
			if strings.Contains(detail, "SCAN session_layout_shadow") {
				return fmt.Errorf("unbounded shadow read: %s", detail)
			}
			return nil
		}, "cold050")
	}))
}
