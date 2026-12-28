package wscodeindex

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

// sweepAll repeats bounded batches until one reports no remaining work and
// returns the batch count. maxBatches guards against a sweep that never ends.
func sweepAll(t *testing.T, db *sql.DB, live []string, lim gcLimits, maxBatches int) int {
	t.Helper()
	for i := 1; i <= maxBatches; i++ {
		more, err := sweepBatch(context.Background(), db, live, lim)
		if err != nil {
			t.Fatalf("sweep batch %d: %v", i, err)
		}
		if !more {
			return i
		}
	}
	t.Fatalf("sweep did not finish in %d batches", maxBatches)
	return 0
}

func blobExists(t *testing.T, db *sql.DB, oid, version string) bool {
	t.Helper()
	return countRows(t, db, `SELECT count(*) FROM blobs WHERE blob_oid = ? AND parser_version = ?`, oid, version) == 1
}

func ftsIntegrity(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO symbols_fts(symbols_fts) VALUES ('integrity-check')`); err != nil {
		t.Fatalf("fts integrity: %v", err)
	}
}

func TestStoreSweepPrunedRootsAndOrphansInBoundedBatches(t *testing.T) {
	db := openTestStore(t)
	a, b := seedWorktree(t, db, "/w/a"), seedWorktree(t, db, "/w/b")
	two := func(prefix string) []Symbol {
		return []Symbol{
			sym(kindFn, prefix+"One", prefix+"One", "", 1, 1, tierConfirmed),
			sym(kindFn, prefix+"Two", prefix+"Two", "", 2, 2, tierCandidate),
		}
	}
	for _, oid := range []string{"keepA", "onlyB", "shared", "orphan"} {
		seedBlob(t, db, oid, "go", two(oid)...)
	}
	mapPath(t, db, a, "a.go", "keepA", "go", false)
	mapPath(t, db, a, "s.go", "shared", "go", false)
	for i := 0; i < 5; i++ {
		mapPath(t, db, b, fmt.Sprintf("b%d.go", i), "onlyB", "go", false)
	}
	mapPath(t, db, b, "s.go", "shared", "go", false)
	go1 := parserVersion("go")

	// One tiny batch makes bounded progress and leaves work behind.
	more, err := sweepBatch(context.Background(), db, []string{"/w/a"}, gcLimits{rows: 2, blobs: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !more || countRows(t, db, `SELECT count(*) FROM worktree_files WHERE worktree_id = ?`, b) != 4 {
		t.Fatalf("first batch: more=%v B mappings=%d", more,
			countRows(t, db, `SELECT count(*) FROM worktree_files WHERE worktree_id = ?`, b))
	}
	batches := sweepAll(t, db, []string{"/w/a"}, gcLimits{rows: 2, blobs: 1}, 50)
	if batches < 3 {
		t.Fatalf("tiny limits finished in %d batches", batches)
	}
	if countRows(t, db, `SELECT count(*) FROM worktrees WHERE id = ?`, b) != 0 ||
		countRows(t, db, `SELECT count(*) FROM worktree_files WHERE worktree_id = ?`, b) != 0 {
		t.Fatal("pruned worktree survived")
	}
	if blobExists(t, db, "onlyB", go1) || blobExists(t, db, "orphan", go1) {
		t.Fatal("unreferenced blob survived")
	}
	if !blobExists(t, db, "keepA", go1) || !blobExists(t, db, "shared", go1) {
		t.Fatal("referenced blob deleted")
	}
	if n := countRows(t, db, `SELECT count(*) FROM symbols`); n != 4 {
		t.Fatalf("symbols = %d, want 4", n)
	}
	ftsIntegrity(t, db)
	if res := mustSearch(t, db, "/w/a", Query{Pattern: "orphanOne", MatchIn: matchInAll}); res.Confirmed != 0 {
		t.Fatal("deleted symbol still searchable")
	}
	// A finished cycle clears the cursor and a further sweep changes nothing.
	if countRows(t, db, `SELECT count(*) FROM meta WHERE key = ?`, gcCursorKey) != 0 {
		t.Fatal("cursor left after a full cycle")
	}
	if err := sweep(context.Background(), db, []string{"/w/a"}); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, `SELECT count(*) FROM blobs`); n != 2 {
		t.Fatalf("blobs = %d after idle sweep", n)
	}
}

func TestStoreSweepEmptyLiveRootsSkipsPruning(t *testing.T) {
	db := openTestStore(t)
	a := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "F", "F", "", 1, 1, tierConfirmed))
	mapPath(t, db, a, "a.go", "o1", "go", false)
	sweepAll(t, db, nil, gcLimits{rows: gcBatchRows, blobs: gcBatchBlobs}, 5)
	if countRows(t, db, `SELECT count(*) FROM worktree_files`) != 1 || !blobExists(t, db, "o1", parserVersion("go")) {
		t.Fatal("sweep without live roots pruned a worktree")
	}
}

func TestStoreSweepStaleParserVersion(t *testing.T) {
	db := openTestStore(t)
	a := seedWorktree(t, db, "/w/a")
	stale := "gotreesitter@v0.0.1+extractor-v0+go"
	seedRawBlob(t, db, "o1", stale, sym(kindFn, "Old", "Old", "", 1, 1, tierConfirmed))
	seedBlob(t, db, "o1", "go", sym(kindFn, "New", "New", "", 1, 1, tierConfirmed))
	seedBlob(t, db, "o2", "go", sym(kindFn, "Other", "Other", "", 1, 1, tierConfirmed))
	for i := 0; i < 3; i++ {
		if _, err := db.Exec(`INSERT INTO worktree_files VALUES (?, ?, 'o1', ?, 0)`, a, fmt.Sprintf("old%d.go", i), stale); err != nil {
			t.Fatal(err)
		}
	}
	mapPath(t, db, a, "new.go", "o1", "go", false)
	mapPath(t, db, a, "other.go", "o2", "go", false)
	sweepAll(t, db, []string{"/w/a"}, gcLimits{rows: 2, blobs: 1}, 50)
	if blobExists(t, db, "o1", stale) || countRows(t, db, `SELECT count(*) FROM worktree_files WHERE parser_version = ?`, stale) != 0 {
		t.Fatal("stale parser version survived")
	}
	if !blobExists(t, db, "o1", parserVersion("go")) || !blobExists(t, db, "o2", parserVersion("go")) ||
		countRows(t, db, `SELECT count(*) FROM worktree_files`) != 2 {
		t.Fatal("current version rows deleted")
	}
	var head sql.NullString
	if err := db.QueryRow(`SELECT head_oid FROM worktrees WHERE id = ?`, a).Scan(&head); err != nil {
		t.Fatal(err)
	}
	if head.Valid {
		t.Fatalf("head_oid %q not invalidated after unmapping stale rows", head.String)
	}
	if n := countRows(t, db, `SELECT count(*) FROM symbols WHERE parser_version = ?`, stale); n != 0 {
		t.Fatalf("stale symbols = %d", n)
	}
	ftsIntegrity(t, db)
}

func TestStoreSweepKeepsBlobMappedInSameTransaction(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	a := seedWorktree(t, db, "/w/a")
	// The indexer contract: blob rows and their mapping commit together.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertBlob(ctx, tx, "fresh", "go", []Symbol{sym(kindFn, "Fresh", "Fresh", "", 1, 1, tierConfirmed)}, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(mapFileSQL, a, "fresh.go", "fresh", parserVersion("go"), 1); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	// A blob committed without its mapping is fair game for the sweep.
	seedBlob(t, db, "unmapped", "go", sym(kindFn, "Lost", "Lost", "", 1, 1, tierConfirmed))
	sweepAll(t, db, []string{"/w/a"}, gcLimits{rows: gcBatchRows, blobs: gcBatchBlobs}, 5)
	if !blobExists(t, db, "fresh", parserVersion("go")) || blobExists(t, db, "unmapped", parserVersion("go")) {
		t.Fatal("sweep did not respect the mapping transaction")
	}
	if res := mustSearch(t, db, "/w/a", Query{Pattern: "Fresh"}); res.Confirmed != 1 {
		t.Fatalf("fresh blob not searchable: %+v", res)
	}
	// After the sweep removed it, mapping the lost blob refuses until reinserted.
	res, err := db.Exec(mapFileSQL, a, "lost.go", "unmapped", parserVersion("go"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 0 {
		t.Fatal("mapped a swept blob")
	}
}
