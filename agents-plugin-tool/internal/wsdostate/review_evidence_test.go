package wsdostate

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsprovenance"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func reviewEvidenceStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestReviewEvidenceReceiptKeyedUpsertAndLookup(t *testing.T) {
	ctx := context.Background()
	s := reviewEvidenceStore(t, t.TempDir())

	rowA := ReviewReceipt{
		TicketStem: "261218-feat-review", Branch: "impl/develop/review", ReviewedHead: strings.Repeat("1", 40),
		ReviewerReplyID: "reviewer-a", ReviewerPlaybook: "code-reviewer", ReviewerTier: "small",
		Authority: "read-only", ReviewedBase: strings.Repeat("0", 40), Verdict: "clean",
		FindingsPath: "ai-docs/reviews/a.md", CreatedAt: "2026-12-18T01:00:00Z",
	}
	rowSameKeyDifferentReviewer := rowA
	rowSameKeyDifferentReviewer.ReviewerReplyID = "reviewer-b"
	rowOtherHead := rowA
	rowOtherHead.ReviewedHead = strings.Repeat("2", 40)
	rowOtherHead.ReviewerReplyID = "reviewer-c"
	rowOtherHead.Verdict = "non-clean"
	rowOtherBranch := rowA
	rowOtherBranch.Branch = "impl/develop/other"
	rowOtherStem := rowA
	rowOtherStem.TicketStem = "261218-feat-other"

	for _, row := range []ReviewReceipt{rowA, rowSameKeyDifferentReviewer, rowOtherHead, rowOtherBranch, rowOtherStem} {
		if err := s.UpsertReviewReceipt(ctx, row); err != nil {
			t.Fatalf("upsert %+v: %v", row, err)
		}
	}

	var changesBefore int64
	if err := s.db.QueryRow("SELECT total_changes()").Scan(&changesBefore); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertReviewReceipt(ctx, rowA); err != nil {
		t.Fatalf("idempotent upsert: %v", err)
	}
	var changesAfter int64
	if err := s.db.QueryRow("SELECT total_changes()").Scan(&changesAfter); err != nil {
		t.Fatal(err)
	}
	if changesAfter != changesBefore {
		t.Fatalf("identical upsert changed %d rows", changesAfter-changesBefore)
	}

	updated := rowA
	updated.Verdict = "blocked"
	updated.FindingsPath = "ai-docs/reviews/a-v2.md"
	updated.CreatedAt = "2026-12-18T02:00:00Z"
	if err := s.UpsertReviewReceipt(ctx, updated); err != nil {
		t.Fatalf("replace verdict: %v", err)
	}

	got, err := s.LookupReviewReceipts(ctx, rowA.TicketStem, rowA.Branch)
	if err != nil {
		t.Fatal(err)
	}
	want := []ReviewReceipt{updated, rowSameKeyDifferentReviewer, rowOtherHead}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lookup = %+v\nwant %+v", got, want)
	}
	for _, tc := range []struct {
		stem, branch string
		want         []ReviewReceipt
	}{
		{rowA.TicketStem, rowOtherBranch.Branch, []ReviewReceipt{rowOtherBranch}},
		{rowOtherStem.TicketStem, rowA.Branch, []ReviewReceipt{rowOtherStem}},
		{"261218-feat-absent", rowA.Branch, nil},
	} {
		got, err := s.LookupReviewReceipts(ctx, tc.stem, tc.branch)
		if err != nil || (len(tc.want) == 0 && len(got) != 0) || (len(tc.want) > 0 && !reflect.DeepEqual(got, tc.want)) {
			t.Fatalf("lookup(%s,%s) = %+v, %v; want %+v", tc.stem, tc.branch, got, err, tc.want)
		}
	}

	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM review_receipts").Scan(&count); err != nil || count != 5 {
		t.Fatalf("receipt rows = %d, err=%v; want 5", count, err)
	}
}

func TestReviewEvidenceOverrideAuditAppendOnly(t *testing.T) {
	ctx := context.Background()
	s := reviewEvidenceStore(t, t.TempDir())

	first := ReviewGateOverride{
		TicketStem: "261218-feat-review", Branch: "impl/develop/review", Head: strings.Repeat("a", 40),
		ActorReplyID: "lead-reply", ActorScope: "lead", Reason: "cross-machine review", CreatedAt: "2026-12-18T01:00:00Z",
	}
	second := first
	second.Reason = "emergency docs bypass"
	second.CreatedAt = "2026-12-18T02:00:00Z"
	for _, row := range []ReviewGateOverride{first, first, second} {
		if err := s.RecordReviewGateOverride(ctx, row); err != nil {
			t.Fatalf("record override: %v", err)
		}
	}

	rows, err := s.db.Query("SELECT ticket_stem,branch,head,actor_reply_id,actor_scope,reason,created_at FROM review_gate_overrides ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []ReviewGateOverride
	for rows.Next() {
		var row ReviewGateOverride
		if err := rows.Scan(&row.TicketStem, &row.Branch, &row.Head, &row.ActorReplyID, &row.ActorScope, &row.Reason, &row.CreatedAt); err != nil {
			t.Fatal(err)
		}
		got = append(got, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []ReviewGateOverride{first, first, second}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("override audit rows = %+v\nwant %+v", got, want)
	}
	var receiptCount int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM review_receipts").Scan(&receiptCount); err != nil || receiptCount != 0 {
		t.Fatalf("override audit created receipts=%d err=%v", receiptCount, err)
	}
}

func TestReviewEvidenceRejectedWritesAndBoundedContention(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := reviewEvidenceStore(t, dir)
	validReceipt := ReviewReceipt{
		TicketStem: "261218-feat-review", Branch: "impl/develop/review", ReviewedHead: strings.Repeat("a", 40),
		ReviewerReplyID: "reviewer", Authority: "read-only", Verdict: "clean", CreatedAt: "2026-12-18T01:00:00Z",
	}
	for _, mutate := range []func(*ReviewReceipt){
		func(r *ReviewReceipt) { r.TicketStem = "" },
		func(r *ReviewReceipt) { r.Branch = "" },
		func(r *ReviewReceipt) { r.ReviewedHead = "" },
		func(r *ReviewReceipt) { r.ReviewerReplyID = "" },
	} {
		row := validReceipt
		mutate(&row)
		if err := s.UpsertReviewReceipt(ctx, row); err == nil {
			t.Fatalf("accepted invalid receipt %+v", row)
		}
	}
	validOverride := ReviewGateOverride{
		TicketStem: "261218-feat-review", Branch: "impl/develop/review", Head: strings.Repeat("a", 40),
		ActorReplyID: "lead-reply", ActorScope: "lead", Reason: "approved", CreatedAt: "2026-12-18T01:00:00Z",
	}
	for _, mutate := range []func(*ReviewGateOverride){
		func(r *ReviewGateOverride) { r.TicketStem = "" },
		func(r *ReviewGateOverride) { r.Branch = "" },
		func(r *ReviewGateOverride) { r.Head = "" },
		func(r *ReviewGateOverride) { r.ActorReplyID = "" },
		func(r *ReviewGateOverride) { r.ActorScope = "" },
		func(r *ReviewGateOverride) { r.Reason = " \t\n" },
	} {
		row := validOverride
		mutate(&row)
		if err := s.RecordReviewGateOverride(ctx, row); err == nil {
			t.Fatalf("accepted invalid override %+v", row)
		}
	}

	release := holdProvenanceWriter(t, s.Path())
	err := runBoundedReviewCall(t, release, func() error { return s.UpsertReviewReceipt(ctx, validReceipt) })
	if err == nil || !isSQLiteBusyOrLocked(err) {
		t.Fatalf("contended receipt upsert: %v, want busy/locked", err)
	}
	err = runBoundedReviewCall(t, release, func() error { return s.RecordReviewGateOverride(ctx, validOverride) })
	if err == nil || !isSQLiteBusyOrLocked(err) {
		t.Fatalf("contended override audit: %v, want busy/locked", err)
	}
	release()
	var timeout int
	if err := s.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
		t.Fatalf("busy_timeout = %d, err=%v; want restored 5000", timeout, err)
	}
	if rows, err := s.LookupReviewReceipts(ctx, validReceipt.TicketStem, validReceipt.Branch); err != nil || len(rows) != 0 {
		t.Fatalf("contended writes persisted rows: %+v, %v", rows, err)
	}
	if err := s.UpsertReviewReceipt(ctx, validReceipt); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordReviewGateOverride(ctx, validOverride); err != nil {
		t.Fatal(err)
	}

	ro, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if err := ro.UpsertReviewReceipt(ctx, validReceipt); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only upsert = %v", err)
	}
	if err := ro.RecordReviewGateOverride(ctx, validOverride); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only override = %v", err)
	}
	s.Close()
	if err := s.UpsertReviewReceipt(ctx, validReceipt); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed upsert = %v", err)
	}
	if err := s.RecordReviewGateOverride(ctx, validOverride); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed override = %v", err)
	}
}

func runBoundedReviewCall(t *testing.T, release func(), fn func() error) error {
	t.Helper()
	done := make(chan struct{})
	var err error
	go func() { defer close(done); err = fn() }()
	t.Cleanup(func() { release(); wstestutil.WaitSignal(t, "review evidence call joined", done) })
	wstestutil.WaitSignal(t, "bounded review evidence call", done)
	return err
}

func legacyStoreDDL() []string {
	return []string{
		"CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)",
		commitProvenanceDDL,
		"CREATE TABLE IF NOT EXISTS kv_state (scope TEXT NOT NULL, scope_id TEXT NOT NULL, key TEXT NOT NULL, value_json TEXT NOT NULL, rev INTEGER NOT NULL, updated_at INTEGER NOT NULL, PRIMARY KEY(scope, scope_id, key))",
		"CREATE INDEX IF NOT EXISTS idx_kv_state_scope_updated ON kv_state(scope, scope_id, updated_at)",
		"CREATE TABLE IF NOT EXISTS kv_meta (name TEXT PRIMARY KEY, next_rev INTEGER NOT NULL)",
		"INSERT OR IGNORE INTO kv_meta(name, next_rev) VALUES('rev', 1)",
		"INSERT INTO meta(key, value) VALUES('schema_version', '1') ON CONFLICT(key) DO UPDATE SET value = excluded.value",
	}
}

func createLegacyReviewEvidenceDB(t *testing.T, dir string) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, DBName)))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range legacyStoreDDL() {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("legacy ddl %q: %v", stmt, err)
		}
	}
	for _, stmt := range []string{
		`INSERT INTO kv_state(scope,scope_id,key,value_json,rev,updated_at) VALUES('global','project','legacy','"old"',1,1)`,
		`INSERT INTO commit_provenance(commit_sha,harness,model,provider,effort,tier,playbook,wt,reply_id,branch,kind,created_at) VALUES('legacysha','codex','model','provider','high','small','worker','wt','reply','develop','commit','2026-12-17T00:00:00Z')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	var exists int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('review_receipts','review_gate_overrides')").Scan(&exists); err != nil || exists != 0 {
		t.Fatalf("legacy db review tables = %d, err=%v", exists, err)
	}
}

func TestReviewEvidenceT0OldNewOldNewRoundtrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	createLegacyReviewEvidenceDB(t, dir)

	// Pre-receipt legacy reads tolerate missing tables without migrating.
	legacyRO, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := legacyRO.LookupReviewReceipts(ctx, "261218-feat-review", "impl/develop/review"); err != nil || len(rows) != 0 {
		t.Fatalf("pre-receipt read-only lookup = %+v, %v", rows, err)
	}
	legacyRO.Close()

	// New binary opens the old v1 store, adds tables additively, and keeps legacy data.
	s := reviewEvidenceStore(t, dir)
	var version string
	if err := s.db.QueryRow("SELECT value FROM meta WHERE key='schema_version'").Scan(&version); err != nil || version != "1" {
		t.Fatalf("schema_version=%q err=%v, want 1", version, err)
	}
	value, rev, found, err := s.Get(ctx, ScopeGlobal, "project", "legacy")
	if err != nil || !found || value != `"old"` || rev != 1 {
		t.Fatalf("legacy value after new open = %q,%d,%v,%v", value, rev, found, err)
	}
	provenance, err := s.LookupCommitProvenance(ctx, []string{"legacysha"})
	if err != nil || provenance["legacysha"].Model != "model" {
		t.Fatalf("legacy provenance = %+v, %v", provenance, err)
	}
	receipt := ReviewReceipt{
		TicketStem: "261218-feat-review", Branch: "impl/develop/review", ReviewedHead: strings.Repeat("b", 40),
		ReviewerReplyID: "reviewer", ReviewerPlaybook: "code-reviewer", ReviewerTier: "small",
		Authority: "read-only", Verdict: "clean", FindingsPath: "ai-docs/reviews/r.md", CreatedAt: "2026-12-18T01:00:00Z",
	}
	if err := s.UpsertReviewReceipt(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	override := ReviewGateOverride{
		TicketStem: "261218-feat-review", Branch: "impl/develop/review", Head: strings.Repeat("b", 40),
		ActorReplyID: "lead-reply", ActorScope: "lead", Reason: "cross-machine review", CreatedAt: "2026-12-18T01:01:00Z",
	}
	if err := s.RecordReviewGateOverride(ctx, override); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set(ctx, ScopeGlobal, "project", "legacy", `"new"`, &rev); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCommitProvenance(ctx, "newsha", wsprovenance.Provenance{Model: "newmodel", ReplyID: "reply"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate an older binary: version-1 open/migration without the new tables,
	// legacy reads and writes, while leaving the unknown tables intact.
	oldDB, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, DBName)))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range legacyStoreDDL() {
		if _, err := oldDB.Exec(stmt); err != nil {
			t.Fatalf("old binary ddl %q: %v", stmt, err)
		}
	}
	var rawVersion string
	if err := oldDB.QueryRow("SELECT value FROM meta WHERE key='schema_version'").Scan(&rawVersion); err != nil || checkSchemaVersion(rawVersion) != nil || rawVersion != "1" {
		t.Fatalf("old binary schema check version=%q err=%v", rawVersion, err)
	}
	var oldValue string
	var oldRev int
	if err := oldDB.QueryRow("SELECT value_json,rev FROM kv_state WHERE scope='global' AND scope_id='project' AND key='legacy'").Scan(&oldValue, &oldRev); err != nil || oldValue != `"new"` || oldRev != 2 {
		t.Fatalf("old binary legacy read = %q,%d,%v", oldValue, oldRev, err)
	}
	for _, stmt := range []string{
		`UPDATE kv_state SET value_json='"oldwrite"', rev=3, updated_at=3 WHERE scope='global' AND scope_id='project' AND key='legacy'`,
		`INSERT OR REPLACE INTO commit_provenance(commit_sha,harness,model,provider,effort,tier,playbook,wt,reply_id,branch,kind,created_at) VALUES('oldwritesha','codex','oldmodel','provider','high','small','worker','wt','reply','develop','commit','2026-12-17T01:00:00Z')`,
	} {
		if _, err := oldDB.Exec(stmt); err != nil {
			t.Fatalf("old binary write: %v", err)
		}
	}
	var tableCount int
	if err := oldDB.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('review_receipts','review_gate_overrides')").Scan(&tableCount); err != nil || tableCount != 2 {
		t.Fatalf("old binary dropped or hid review tables: count=%d err=%v", tableCount, err)
	}
	var keptReceipts, keptOverrides int
	if err := oldDB.QueryRow("SELECT COUNT(*) FROM review_receipts").Scan(&keptReceipts); err != nil || keptReceipts != 1 {
		t.Fatalf("old binary receipt count=%d err=%v", keptReceipts, err)
	}
	if err := oldDB.QueryRow("SELECT COUNT(*) FROM review_gate_overrides").Scan(&keptOverrides); err != nil || keptOverrides != 1 {
		t.Fatalf("old binary override count=%d err=%v", keptOverrides, err)
	}
	if err := oldDB.Close(); err != nil {
		t.Fatal(err)
	}

	// New binary reopens after the old write round trip: both tables and all
	// legacy writes survive.
	s = reviewEvidenceStore(t, dir)
	if err := s.db.QueryRow("SELECT value FROM meta WHERE key='schema_version'").Scan(&version); err != nil || version != "1" {
		t.Fatalf("reopen schema_version=%q err=%v", version, err)
	}
	rows, err := s.LookupReviewReceipts(ctx, receipt.TicketStem, receipt.Branch)
	if err != nil || !reflect.DeepEqual(rows, []ReviewReceipt{receipt}) {
		t.Fatalf("reopen receipts = %+v, %v", rows, err)
	}
	var overrideCount int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM review_gate_overrides").Scan(&overrideCount); err != nil || overrideCount != 1 {
		t.Fatalf("reopen overrides=%d err=%v", overrideCount, err)
	}
	value, rev, found, err = s.Get(ctx, ScopeGlobal, "project", "legacy")
	if err != nil || !found || value != `"oldwrite"` || rev != 3 {
		t.Fatalf("reopen legacy value = %q,%d,%v,%v", value, rev, found, err)
	}
	provenance, err = s.LookupCommitProvenance(ctx, []string{"legacysha", "newsha", "oldwritesha"})
	if err != nil || len(provenance) != 3 || provenance["oldwritesha"].Model != "oldmodel" || provenance["newsha"].Model != "newmodel" || provenance["legacysha"].Model != "model" {
		t.Fatalf("reopen provenance = %+v, %v", provenance, err)
	}
	// Old timestamps are never swept.
	oldReceipt := receipt
	oldReceipt.ReviewedHead = strings.Repeat("c", 40)
	oldReceipt.CreatedAt = "2000-01-01T00:00:00Z"
	if err := s.UpsertReviewReceipt(ctx, oldReceipt); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reviewEvidenceStore(t, dir)
	rows, err = s.LookupReviewReceipts(ctx, oldReceipt.TicketStem, oldReceipt.Branch)
	if err != nil || len(rows) != 2 || rows[1].CreatedAt != oldReceipt.CreatedAt {
		t.Fatalf("old receipt not retained after reopen: %+v, %v", rows, err)
	}
	if _, err := os.Stat(filepath.Join(dir, DBName)); err != nil {
		t.Fatalf("store missing after reopen: %v", err)
	}
}
