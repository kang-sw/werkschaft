package wsmeta

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func hotRow(id string, tier int, activity int64) CatalogRow {
	return CatalogRow{ReplyID: id, Location: ArchiveHot, Tier: tier, ArchiveActivity: activity, BucketDate: "20261212", DateSource: "activity"}
}

func TestCatalogEvictCandidatesLadderKeysetAndIndexPlan(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	rows := []CatalogRow{hotRow("t5", 5, 1), hotRow("t3b", 3, 9), hotRow("t1b", 1, 7), hotRow("t1a", 1, 7), hotRow("t2", 2, 1), hotRow("t0", 0, 1)}
	archived := archiveRow("cold")
	archived.Tier = 1
	pending := hotRow("pend", 4, 2)
	pending.Location = ArchivePendingHot
	conflict := hotRow("conf", 1, 1)
	conflict.Location = ArchiveConflict
	archiveOK(t, s.CatalogPutBatch(ctx, append(rows, archived, pending, conflict), nil))
	var got []string
	var cursor *EvictCursor
	for {
		page, err := s.CatalogEvictCandidates(ctx, cursor, 2)
		archiveOK(t, err)
		if len(page) == 0 {
			break
		}
		for _, r := range page {
			if r.RowJSON != nil {
				t.Fatalf("candidate %s read row body", r.ReplyID)
			}
			got = append(got, r.ReplyID)
		}
		last := page[len(page)-1]
		cursor = &EvictCursor{Tier: last.Tier, ArchiveActivity: last.ArchiveActivity, ReplyID: last.ReplyID}
	}
	if want := []string{"t1a", "t1b", "t2", "t3b", "pend"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ladder order=%v want %v", got, want)
	}
	for _, withCursor := range []bool{false, true} {
		// The exact production statement, so the covering assertion holds for it.
		where := "WHERE " + evictWhere
		var args []any
		if withCursor {
			where += " AND (tier, archive_activity, reply_id) > (?, ?, ?)"
			args = []any{1, 7, "t1a"}
		}
		query := "EXPLAIN QUERY PLAN " + evictCandidatesSQL(where)
		args = append(args, 64)
		var details []string
		archiveOK(t, s.read(ctx, func(q querier) error {
			return archiveEach(ctx, q, query, func(row scanner) error {
				var id, parent, unused int
				var detail string
				if err := row.Scan(&id, &parent, &unused, &detail); err != nil {
					return err
				}
				details = append(details, detail)
				return nil
			}, args...)
		}))
		plan := strings.Join(details, "; ")
		if !strings.Contains(plan, "USING COVERING INDEX session_archive_catalog_evict") || strings.Contains(plan, "TEMP B-TREE") {
			t.Fatalf("cursor=%v plan=%s", withCursor, plan)
		}
		if withCursor && !strings.Contains(plan, "SEARCH") {
			t.Fatalf("keyset cursor does not seek: %s", plan)
		}
	}
}

func TestCatalogPutHotMaintainsOnlyHotColumnsAndRacesLose(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	hot := hotRow("hot", 5, 10)
	hot.RowJSON = []byte(`{"ReplyID":"hot"}`)
	hot.UnreadMail, hot.GroupID = 3, "g"
	promoted := hotRow("prom", 5, 10)
	promoted.PromotedAt = 99
	archiveOK(t, s.CatalogPutBatch(ctx, []CatalogRow{hot, archiveRow("cold"), promoted}, nil))

	upd := CatalogRow{ReplyID: "hot", Tier: 1, ArchiveActivity: 20, BucketDate: "20261213", DateSource: "registered", ExpiryClass: "closed_subagent", ExpiryBasisAt: 5}
	coldUpd := CatalogRow{ReplyID: "cold", Tier: 2, ArchiveActivity: 1}
	staleProm := CatalogRow{ReplyID: "prom", Tier: 1, PromotedAt: 0}
	fresh := CatalogRow{ReplyID: "new", Tier: 2, ArchiveActivity: 3}
	archiveOK(t, s.CatalogPutHot(ctx, []CatalogRow{upd, coldUpd, staleProm, fresh}, []HotDue{{ReplyID: "hot", DueAt: 50}, {ReplyID: "new", DueAt: 70}}, nil, nil))
	got, err := s.CatalogGet(ctx, []string{"hot", "cold", "prom", "new"})
	archiveOK(t, err)
	h := got["hot"]
	if h.Tier != 1 || h.ArchiveActivity != 20 || h.ExpiryClass != "closed_subagent" || h.UnreadMail != 3 || h.GroupID != "g" || string(h.RowJSON) != `{"ReplyID":"hot"}` || h.Location != ArchiveHot {
		t.Fatalf("hot row=%+v", h)
	}
	if c := got["cold"]; c.Tier != 0 || c.Location != ArchiveArchived || c.ArchiveActivity != 123 {
		t.Fatalf("archived row changed: %+v", c)
	}
	if p := got["prom"]; p.Tier != 5 || p.PromotedAt != 99 {
		t.Fatalf("stale promotion stamp overwrote: %+v", p)
	}
	if n := got["new"]; n.Location != ArchiveHot || n.Tier != 2 || n.RowJSON != nil {
		t.Fatalf("new row=%+v", n)
	}
	due, err := s.HotDueBefore(ctx, 60, 10)
	archiveOK(t, err)
	if !reflect.DeepEqual(due, []string{"hot"}) {
		t.Fatalf("due=%v", due)
	}
	archiveOK(t, s.CatalogPutHot(ctx, nil, []HotDue{{ReplyID: "hot"}}, nil, nil))
	dues, err := s.HotDueGet(ctx, []string{"hot", "new"})
	archiveOK(t, err)
	if !reflect.DeepEqual(dues, map[string]int64{"new": 70}) {
		t.Fatalf("dues=%v", dues)
	}
	// Archival and deletion drop pending dues with the hot row.
	archiveOK(t, s.ArchiveBegin(ctx, []ArchiveIntent{archiveIntent("new", "g")}, nil))
	_, err = s.ArchiveCommit(ctx, "g", []CatalogRow{archiveRow("new")})
	archiveOK(t, err)
	if n := archiveCount(t, s, "session_archive_hot_due"); n != 0 {
		t.Fatalf("dues after commit=%d", n)
	}
	archiveOK(t, s.CatalogPutHot(ctx, nil, []HotDue{{ReplyID: "hot", DueAt: 1}}, nil, nil))
	archiveOK(t, s.CatalogDelete(ctx, []string{"hot"}))
	if n := archiveCount(t, s, "session_archive_hot_due"); n != 0 {
		t.Fatalf("dues after delete=%d", n)
	}
	if err := s.CatalogPutHot(ctx, []CatalogRow{{ReplyID: "../x"}}, nil, nil, nil); err == nil {
		t.Fatal("invalid id accepted")
	}
}

// Phantom hot rows (gone from the hot index) leave the candidate index;
// archived and pending-hot rows keep their tier.
func TestCatalogPutHotDemoteDropsOnlyHotHints(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	pending := hotRow("pend", 2, 3)
	pending.Location = ArchivePendingHot
	cold := archiveRow("cold")
	cold.Tier = 1
	archiveOK(t, s.CatalogPutBatch(ctx, []CatalogRow{hotRow("gone", 1, 1), hotRow("keep", 2, 2), hotRow("t5", 5, 1), pending, cold}, nil))
	archiveOK(t, s.CatalogPutHot(ctx, nil, nil, []string{"gone", "t5", "pend", "cold"}, nil))
	page, err := s.CatalogEvictCandidates(ctx, nil, 10)
	archiveOK(t, err)
	var got []string
	for _, r := range page {
		got = append(got, r.ReplyID)
	}
	if !reflect.DeepEqual(got, []string{"keep", "pend"}) {
		t.Fatalf("candidates after demote=%v", got)
	}
	rows, err := s.CatalogGet(ctx, []string{"gone", "t5", "cold"})
	archiveOK(t, err)
	if rows["gone"].Tier != 0 || rows["gone"].Location != ArchiveHot || rows["t5"].Tier != 5 || rows["cold"].Tier != 1 {
		t.Fatalf("rows after demote=%+v", rows)
	}
	if err := s.CatalogPutHot(ctx, nil, nil, []string{"../x"}, nil); err == nil {
		t.Fatal("invalid id accepted")
	}
}

func TestHotBackfillStateSurvivesReimportAndReopen(t *testing.T) {
	s, dir := importedStore(t)
	ctx := context.Background()
	b, err := s.HotBackfillState(ctx)
	archiveOK(t, err)
	if b != (HotBackfill{}) {
		t.Fatalf("initial=%+v", b)
	}
	archiveOK(t, s.CatalogPutHot(ctx, []CatalogRow{hotRow("a", 2, 1)}, []HotDue{{ReplyID: "a", DueAt: 9}}, nil, &HotBackfill{Version: 1, Cursor: "a"}))
	for _, table := range keyedTables {
		for _, own := range []string{"session_archive_hot_due", "session_archive_hot_backfill"} {
			if table == own {
				t.Fatalf("%s in clear-list", table)
			}
		}
	}
	archiveOK(t, s.write(ctx, durable, func(tx *sql.Tx) error {
		for _, table := range keyedTables {
			if _, err := tx.Exec("DELETE FROM " + table); err != nil {
				return err
			}
		}
		return nil
	}))
	archiveOK(t, s.Close())
	s = openTest(t, dir, testOpts())
	b, err = s.HotBackfillState(ctx)
	archiveOK(t, err)
	if b != (HotBackfill{Version: 1, Cursor: "a"}) || archiveCount(t, s, "session_archive_hot_due") != 1 {
		t.Fatalf("after reopen=%+v", b)
	}
	archiveOK(t, s.CatalogPutHot(ctx, nil, nil, nil, &HotBackfill{Version: 1, Complete: true}))
	b, err = s.HotBackfillState(ctx)
	archiveOK(t, err)
	if !b.Complete || b.Cursor != "" {
		t.Fatalf("complete=%+v", b)
	}
	if SchemaVersion != 1 {
		t.Fatal(fmt.Sprint(SchemaVersion))
	}
}
