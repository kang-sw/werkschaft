package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func expiryCatalogRow(id string, loc ArchiveLocation, class string, basisAt int64) CatalogRow {
	return CatalogRow{
		ReplyID:       id,
		Location:      loc,
		ExpiryClass:   class,
		ExpiryBasisAt: basisAt,
		BucketDate:    "20261212",
		DateSource:    "activity",
	}
}

func explainPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	var details []string
	archiveOK(t, s.read(context.Background(), func(q querier) error {
		return archiveEach(context.Background(), q, "EXPLAIN QUERY PLAN "+query, func(row scanner) error {
			var id, parent, unused int
			var detail string
			if err := row.Scan(&id, &parent, &unused, &detail); err != nil {
				return err
			}
			details = append(details, detail)
			return nil
		}, args...)
	}))
	return strings.Join(details, "; ")
}

func TestCatalogExpiryCandidatesQueryPlan(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	archiveOK(t, s.CatalogPutBatch(ctx, []CatalogRow{
		expiryCatalogRow("a", ArchiveHot, "ended_cli", 100),
		expiryCatalogRow("b", ArchiveArchived, "closed_subagent", 200),
		expiryCatalogRow("c", ArchivePendingHot, "retired_lead", 200),
	}, nil))

	for _, tc := range []struct {
		name  string
		basis int64
		id    string
	}{
		{name: "no_cursor", basis: 0, id: ""},
		{name: "with_cursor", basis: 200, id: "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainPlan(t, s, catalogExpiryCandidatesSQL, int64(500), tc.basis, tc.id, 64)
			if !strings.Contains(plan, "session_archive_catalog_expiry_key") || strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("unexpected plan for %s: %s", tc.name, plan)
			}
			if !strings.Contains(plan, "SEARCH") {
				t.Fatalf("expected index SEARCH for %s: %s", tc.name, plan)
			}
		})
	}

	marksPlan := explainPlan(t, s, expiryMarksSQL, 50)
	if !strings.Contains(marksPlan, "session_archive_expiry_order") || strings.Contains(marksPlan, "TEMP B-TREE") {
		t.Fatalf("unexpected expiry marks plan: %s", marksPlan)
	}
}

func TestCatalogArchiveSeqQueryPlan(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("a", "g1"), archiveIntent("b", "g1")}, nil))
	_, err := s.ArchiveCommit(ctx, "g1", []CatalogRow{
		expiryCatalogRow("a", ArchiveArchived, "closed_subagent", 100),
		expiryCatalogRow("b", ArchiveArchived, "closed_subagent", 100),
	})
	archiveOK(t, err)

	sinceSQL := "SELECT " + catalogColumns + " FROM session_archive_catalog " + catalogArchivedSinceSQL
	sincePlan := explainPlan(t, s, sinceSQL, int64(0), 50)
	if !strings.Contains(sincePlan, "session_archive_catalog_seq_key") || !strings.Contains(sincePlan, "SEARCH") || strings.Contains(sincePlan, "TEMP B-TREE") {
		t.Fatalf("unexpected CatalogArchivedSince plan: %s", sincePlan)
	}

	tailSQL := "SELECT " + catalogColumns + " FROM session_archive_catalog " + catalogSeqTailSQL
	tailPlan := explainPlan(t, s, tailSQL, int64(1), "a")
	if !strings.Contains(tailPlan, "session_archive_catalog_seq_key") || !strings.Contains(tailPlan, "SEARCH") || strings.Contains(tailPlan, "TEMP B-TREE") {
		t.Fatalf("unexpected CatalogSeqTail plan: %s", tailPlan)
	}

	for _, tc := range []struct {
		name string
		sql  string
	}{
		{name: "nextArchiveSeq", sql: nextArchiveSeqSQL},
		{name: "MaxArchiveSeq", sql: maxArchiveSeqSQL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainPlan(t, s, tc.sql)
			if !strings.Contains(plan, "session_archive_catalog_seq_key") || !strings.Contains(plan, "SEARCH") || strings.Contains(plan, "TEMP B-TREE") {
				t.Fatalf("unexpected %s plan: %s", tc.name, plan)
			}
		})
	}
}

func TestCatalogExpiryCandidatesFilterKeysetAndLimits(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	const cutoff = int64(1000)

	rows := []CatalogRow{
		// Eligible rows across all three valid locations and equal expiry_basis_at ties.
		expiryCatalogRow("e2", ArchiveArchived, "closed_subagent", 500),
		expiryCatalogRow("e1", ArchiveHot, "ended_cli", 500),
		expiryCatalogRow("e3", ArchivePendingHot, "retired_lead", 500),
		expiryCatalogRow("e0", ArchiveHot, "ended_cli", 100),
		expiryCatalogRow("e4", ArchiveArchived, "closed_subagent", cutoff),
		// Excluded rows.
		expiryCatalogRow("badconf", ArchiveConflict, "ended_cli", 100),
		expiryCatalogRow("badmiss", ArchiveMissing, "closed_subagent", 100),
		expiryCatalogRow("nonexp", ArchiveHot, "", 100),
		expiryCatalogRow("zerobasis", ArchiveArchived, "ended_cli", 0),
		expiryCatalogRow("aftercut", ArchiveHot, "ended_cli", cutoff+1),
	}
	archiveOK(t, s.CatalogPutBatch(ctx, rows, nil))

	var got []ExpiryCandidate
	var cursor *ExpiryCursor
	for {
		page, err := s.CatalogExpiryCandidates(ctx, cutoff, cursor, 2)
		archiveOK(t, err)
		if len(page) == 0 {
			break
		}
		if len(page) > 2 {
			t.Fatalf("limit exceeded: got %d", len(page))
		}
		got = append(got, page...)
		last := page[len(page)-1]
		cursor = &ExpiryCursor{BasisAt: last.ExpiryBasisAt, ReplyID: last.ReplyID}
	}

	want := []ExpiryCandidate{
		{ReplyID: "e0", Location: ArchiveHot, ExpiryClass: "ended_cli", ExpiryBasisAt: 100},
		{ReplyID: "e1", Location: ArchiveHot, ExpiryClass: "ended_cli", ExpiryBasisAt: 500},
		{ReplyID: "e2", Location: ArchiveArchived, ExpiryClass: "closed_subagent", ExpiryBasisAt: 500},
		{ReplyID: "e3", Location: ArchivePendingHot, ExpiryClass: "retired_lead", ExpiryBasisAt: 500},
		{ReplyID: "e4", Location: ArchiveArchived, ExpiryClass: "closed_subagent", ExpiryBasisAt: cutoff},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("candidates = %+v, want %+v", got, want)
	}

	if _, err := s.CatalogExpiryCandidates(ctx, cutoff, &ExpiryCursor{BasisAt: 100, ReplyID: "../bad"}, 10); err == nil {
		t.Fatal("expected error for invalid cursor reply_id")
	}

	// Verify archiveLimit clamping (0 -> 50, <1 -> 1, >200 -> 200).
	bulk := make([]CatalogRow, 0, 210)
	for i := 0; i < 210; i++ {
		bulk = append(bulk, expiryCatalogRow(fmt.Sprintf("b%03d", i), ArchiveArchived, "closed_subagent", int64(2000+i)))
	}
	archiveOK(t, s.CatalogPutBatch(ctx, bulk, nil))
	for _, tc := range []struct {
		limit int
		want  int
	}{
		{limit: -5, want: 1},
		{limit: 0, want: 50},
		{limit: 500, want: 200},
	} {
		page, err := s.CatalogExpiryCandidates(ctx, 5000, nil, tc.limit)
		archiveOK(t, err)
		if len(page) != tc.want {
			t.Fatalf("limit=%d got %d rows, want %d", tc.limit, len(page), tc.want)
		}
	}
}

func TestExpiryMarksRoundTripOrderingAndBatch(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()

	// Empty batch lookup returns empty map without querying.
	empty, err := s.ExpiryMarked(ctx, nil)
	archiveOK(t, err)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty lookup = %#v", empty)
	}

	m1 := ExpiryMark{
		ReplyID:   "m1",
		State:     ExpiryPending,
		Location:  "archive",
		Trash:     "trash/m1",
		CreatedAt: 100,
		UpdatedAt: 100,
	}
	archiveOK(t, s.MarkExpiry(ctx, m1))
	got, err := s.ExpiryMarked(ctx, []string{"m1", "absent"})
	archiveOK(t, err)
	if len(got) != 1 || got["m1"] != m1 {
		t.Fatalf("marked = %+v, want %+v", got, m1)
	}

	// Transition pending -> partial preserves location, trash, created_at.
	archiveOK(t, s.MarkExpiryPartial(ctx, "m1", 250))
	got, err = s.ExpiryMarked(ctx, []string{"m1"})
	archiveOK(t, err)
	wantM1 := m1
	wantM1.State = ExpiryPartial
	wantM1.UpdatedAt = 250
	if got["m1"] != wantM1 {
		t.Fatalf("after partial = %+v, want %+v", got["m1"], wantM1)
	}

	// Upsert via MarkExpiry updates state/location/trash/updated_at while preserving created_at.
	m1Upd := ExpiryMark{
		ReplyID:   "m1",
		State:     ExpiryPending,
		Location:  "hot",
		Trash:     "trash/m1v2",
		CreatedAt: 999,
		UpdatedAt: 300,
	}
	archiveOK(t, s.MarkExpiry(ctx, m1Upd))
	got, err = s.ExpiryMarked(ctx, []string{"m1"})
	archiveOK(t, err)
	wantM1Upd := m1Upd
	wantM1Upd.CreatedAt = 100
	if got["m1"] != wantM1Upd {
		t.Fatalf("after upsert = %+v, want %+v", got["m1"], wantM1Upd)
	}

	// Clear removes the row and is idempotent.
	archiveOK(t, s.ClearExpiryMark(ctx, "m1"))
	archiveOK(t, s.ClearExpiryMark(ctx, "m1"))
	got, err = s.ExpiryMarked(ctx, []string{"m1"})
	archiveOK(t, err)
	if len(got) != 0 {
		t.Fatalf("expected cleared mark, got %+v", got)
	}

	// Validation & CHECK constraint checks.
	if err := s.MarkExpiry(ctx, ExpiryMark{ReplyID: "../bad", State: ExpiryPending}); err == nil {
		t.Fatal("expected error for invalid reply_id")
	}
	if err := s.MarkExpiry(ctx, ExpiryMark{ReplyID: "badstate", State: "invalid"}); err == nil {
		t.Fatal("expected error for invalid state")
	}
	if err := s.MarkExpiryPartial(ctx, "../bad", 1); err == nil {
		t.Fatal("expected error for invalid reply_id")
	}
	if err := s.ClearExpiryMark(ctx, "../bad"); err == nil {
		t.Fatal("expected error for invalid reply_id")
	}
	if _, err := s.ExpiryMarked(ctx, []string{"../bad"}); err == nil {
		t.Fatal("expected error for invalid reply_id in batch")
	}

	// Ordering: partial first, then oldest updated_at, then reply_id.
	archiveOK(t, s.MarkExpiry(ctx, ExpiryMark{ReplyID: "pendold", State: ExpiryPending, CreatedAt: 10, UpdatedAt: 10}))
	archiveOK(t, s.MarkExpiry(ctx, ExpiryMark{ReplyID: "pendnew", State: ExpiryPending, CreatedAt: 20, UpdatedAt: 20}))
	archiveOK(t, s.MarkExpiry(ctx, ExpiryMark{ReplyID: "partb", State: ExpiryPartial, CreatedAt: 50, UpdatedAt: 50}))
	archiveOK(t, s.MarkExpiry(ctx, ExpiryMark{ReplyID: "parta", State: ExpiryPartial, CreatedAt: 50, UpdatedAt: 50}))
	archiveOK(t, s.MarkExpiry(ctx, ExpiryMark{ReplyID: "partearly", State: ExpiryPartial, CreatedAt: 40, UpdatedAt: 40}))

	marks, err := s.ExpiryMarks(ctx, 10)
	archiveOK(t, err)
	var ids []string
	for _, m := range marks {
		ids = append(ids, m.ReplyID)
	}
	if want := []string{"partearly", "parta", "partb", "pendold", "pendnew"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("marks order = %v, want %v", ids, want)
	}
	limited, err := s.ExpiryMarks(ctx, 2)
	archiveOK(t, err)
	if len(limited) != 2 || limited[0].ReplyID != "partearly" || limited[1].ReplyID != "parta" {
		t.Fatalf("limited marks = %+v", limited)
	}
}

func TestExpireCommitDeletesAllTablesIsIdempotentAndChecksIntent(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()

	seedSession := func(id string) {
		archiveOK(t, s.CatalogPutHot(ctx,
			[]CatalogRow{expiryCatalogRow(id, ArchiveHot, "ended_cli", 100)},
			[]HotDue{{ReplyID: id, DueAt: 200}},
			nil, nil,
		))
		archiveOK(t, s.PutSessionIndex(ctx, SessionIndexEntry{
			ReplyID:          id,
			RegistrationJSON: []byte("{}"),
			CountUnheldAcks:  2,
			OpenAckIDs:       "ack1",
		}))
		archiveOK(t, s.UpdateRailLayoutWithShadow(ctx, RailLayoutPatch{}, []LayoutShadowRow{
			{Scope: "w", ReplyID: id, Starred: true},
		}, nil))
		archiveOK(t, s.MarkExpiry(ctx, ExpiryMark{
			ReplyID:   id,
			State:     ExpiryPending,
			Location:  "hot",
			Trash:     "trash/" + id,
			CreatedAt: 300,
			UpdatedAt: 300,
		}))
	}

	seedSession("exp1")
	seedSession("keep1")

	allTables := []string{
		"session_archive_catalog",
		"session_layout_shadow",
		"session_index_acks",
		"session_index",
		"session_archive_hot_due",
		"session_archive_expiry",
	}

	// An active intent blocks ExpireCommit without deleting anything.
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("exp1", "g1")}, nil))
	if err := s.ExpireCommit(ctx, "exp1"); !errors.Is(err, ErrIntentPending) {
		t.Fatalf("ExpireCommit with intent = %v, want ErrIntentPending", err)
	}
	for _, table := range allTables {
		if n := archiveCount(t, s, table); n != 2 {
			t.Fatalf("table %s count after blocked ExpireCommit = %d, want 2", table, n)
		}
	}

	// Clear the intent (keeping shadow) and commit expiry for exp1 only.
	archiveOK(t, s.ClearIntent(ctx, "exp1", false))
	archiveOK(t, s.ExpireCommit(ctx, "exp1"))

	for _, table := range allTables {
		var nExp, nKeep int
		archiveOK(t, s.read(ctx, func(q querier) error {
			if err := q.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE reply_id = ?", "exp1").Scan(&nExp); err != nil {
				return err
			}
			return q.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE reply_id = ?", "keep1").Scan(&nKeep)
		}))
		if nExp != 0 {
			t.Fatalf("table %s still has %d rows for exp1", table, nExp)
		}
		if nKeep != 1 {
			t.Fatalf("table %s lost keep1 row (count=%d)", table, nKeep)
		}
	}

	// Idempotent on already-committed and absent IDs.
	archiveOK(t, s.ExpireCommit(ctx, "exp1"))
	archiveOK(t, s.ExpireCommit(ctx, "absent"))

	if err := s.ExpireCommit(ctx, "../bad"); err == nil {
		t.Fatal("expected error for invalid reply_id")
	}
}

func TestChildExpiryExpireCommitProtected(t *testing.T) {
	for _, class := range []string{"closed_subagent", "retired_lead"} {
		t.Run(class, func(t *testing.T) {
			ctx := context.Background()
			s, _ := importedStore(t)
			id := "expchild001"
			archiveOK(t, s.CatalogPutHot(ctx,
				[]CatalogRow{expiryCatalogRow(id, ArchiveHot, class, 100)},
				[]HotDue{{ReplyID: id, DueAt: 200}},
				nil, nil,
			))
			archiveOK(t, s.PutSessionIndex(ctx, SessionIndexEntry{ReplyID: id, RegistrationJSON: []byte("{}")}))
			archiveOK(t, s.UpdateRailLayoutWithShadow(ctx, RailLayoutPatch{}, []LayoutShadowRow{{Scope: "w", ReplyID: id}}, nil))
			archiveOK(t, s.MarkExpiry(ctx, ExpiryMark{ReplyID: id, State: ExpiryPending, Location: "hot", Trash: "trash/" + id, CreatedAt: 300, UpdatedAt: 300}))
			if class == "closed_subagent" {
				err := s.ExpireCommit(ctx, id)
				if !errors.Is(err, ErrChildExpiryProtected) {
					t.Fatalf("ExpireCommit(%s) = %v, want ErrChildExpiryProtected", class, err)
				}
				for _, table := range []string{"session_archive_catalog", "session_layout_shadow", "session_index_acks", "session_index", "session_archive_hot_due", "session_archive_expiry"} {
					if n := archiveCount(t, s, table); n != 1 {
						t.Fatalf("table %s count after protected ExpireCommit = %d, want 1", table, n)
					}
				}
				// Releasing the child proof removes catalog and derived rows.
				ok, err := s.ReleaseChildExpiry(ctx, id, 100)
				archiveOK(t, err)
				if !ok {
					t.Fatal("ReleaseChildExpiry refused valid proof")
				}
				if n := archiveCount(t, s, "session_archive_catalog"); n != 0 {
					t.Fatalf("catalog count after release = %d, want 0", n)
				}
				return
			}
			archiveOK(t, s.ExpireCommit(ctx, id))
			for _, table := range []string{"session_archive_catalog", "session_layout_shadow", "session_index_acks", "session_index", "session_archive_hot_due", "session_archive_expiry"} {
				if n := archiveCount(t, s, table); n != 0 {
					t.Fatalf("table %s count after non-child ExpireCommit = %d, want 0", table, n)
				}
			}
		})
	}
}

func TestExpirySchemaSurvivesReimportAndReopen(t *testing.T) {
	s, dir := importedStore(t)
	ctx := context.Background()

	want1 := ExpiryMark{ReplyID: "expa", State: ExpiryPending, Location: "hot", Trash: "t/expa", CreatedAt: 10, UpdatedAt: 20}
	want2 := ExpiryMark{ReplyID: "expb", State: ExpiryPartial, Location: "archive", Trash: "t/expb", CreatedAt: 30, UpdatedAt: 40}
	archiveOK(t, s.MarkExpiry(ctx, want1))
	archiveOK(t, s.MarkExpiry(ctx, want2))
	archiveOK(t, s.CatalogPutBatch(ctx, []CatalogRow{expiryCatalogRow("expa", ArchiveHot, "ended_cli", 100)}, nil))

	for _, table := range keyedTables {
		if table == "session_archive_expiry" {
			t.Fatalf("%s must not be in keyedTables", table)
		}
	}

	// Exercise the exact reimport clear-list.
	archiveOK(t, s.write(ctx, durable, func(tx *sql.Tx) error {
		for _, table := range keyedTables {
			if _, err := tx.Exec("DELETE FROM " + table); err != nil {
				return err
			}
		}
		return nil
	}))
	if archiveCount(t, s, "session_archive_expiry") != 2 {
		t.Fatalf("expiry count after clear = %d, want 2", archiveCount(t, s, "session_archive_expiry"))
	}
	if SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1", SchemaVersion)
	}

	archiveOK(t, s.Close())
	s = openTest(t, dir, testOpts())

	got, err := s.ExpiryMarked(ctx, []string{"expa", "expb"})
	archiveOK(t, err)
	if len(got) != 2 || got["expa"] != want1 || got["expb"] != want2 {
		t.Fatalf("after reopen = %+v", got)
	}

	var objects int
	archiveOK(t, s.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE
			(type='table' AND name='session_archive_expiry') OR
			(type='index' AND name IN ('session_archive_catalog_expiry_key','session_archive_expiry_order'))`).Scan(&objects)
	}))
	if objects != 3 {
		t.Fatalf("sqlite_master object count = %d, want 3", objects)
	}
}

func TestExpiryImportFence(t *testing.T) {
	s := openTest(t, t.TempDir(), testOpts())
	ctx := context.Background()

	if _, err := s.CatalogExpiryCandidates(ctx, 100, nil, 10); !errors.Is(err, ErrNotImported) {
		t.Fatalf("CatalogExpiryCandidates = %v, want ErrNotImported", err)
	}
	if err := s.MarkExpiry(ctx, ExpiryMark{ReplyID: "a", State: ExpiryPending}); !errors.Is(err, ErrNotImported) {
		t.Fatalf("MarkExpiry = %v, want ErrNotImported", err)
	}
	if err := s.MarkExpiryPartial(ctx, "a", 1); !errors.Is(err, ErrNotImported) {
		t.Fatalf("MarkExpiryPartial = %v, want ErrNotImported", err)
	}
	if err := s.ClearExpiryMark(ctx, "a"); !errors.Is(err, ErrNotImported) {
		t.Fatalf("ClearExpiryMark = %v, want ErrNotImported", err)
	}
	if _, err := s.ExpiryMarks(ctx, 10); !errors.Is(err, ErrNotImported) {
		t.Fatalf("ExpiryMarks = %v, want ErrNotImported", err)
	}
	if _, err := s.ExpiryMarked(ctx, []string{"a"}); !errors.Is(err, ErrNotImported) {
		t.Fatalf("ExpiryMarked = %v, want ErrNotImported", err)
	}
	if err := s.ExpireCommit(ctx, "a"); !errors.Is(err, ErrNotImported) {
		t.Fatalf("ExpireCommit = %v, want ErrNotImported", err)
	}
	// Empty ExpiryMarked must not hit the DB at all.
	empty, err := s.ExpiryMarked(ctx, nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty ExpiryMarked on unimported store = %#v, %v", empty, err)
	}
}
