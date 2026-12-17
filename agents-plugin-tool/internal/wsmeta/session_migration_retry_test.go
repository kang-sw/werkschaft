package wsmeta

import (
	"context"
	"reflect"
	"slices"
	"testing"
)

func TestSessionMigrationRetrySurvivesPurgeAndSchemaOneReopen(t *testing.T) {
	s, dir := importedStore(t)
	ctx := context.Background()
	want := SessionMigrationRetry{"src:dst", "src", "dst", []string{"same", "same", "line\nnext"}, 123}
	if err := s.PutRecord(ctx, "src", "gen", []byte(`{"reply_id":"src"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginSessionMigration(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, "src"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, testOpts())
	var version string
	if err := s.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&version)
	}); err != nil || version != "1" || SchemaVersion != 1 || slices.Contains(keyedTables, "session_migration_retry") {
		t.Fatalf("schema=%q keyed=%v err=%v", version, keyedTables, err)
	}
	if rows, err := s.SessionMigrationRetries(ctx); err != nil || !reflect.DeepEqual(rows, []SessionMigrationRetry{want}) {
		t.Fatalf("pending=%+v err=%v", rows, err)
	}
	if err := s.CompleteSessionMigration(ctx, want.OpID); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.SessionMigrationRetries(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("pending after completion=%+v err=%v", rows, err)
	}
	if row, found, err := s.SessionRedirect(ctx, "src"); err != nil || !found || row.TargetReplyID != "dst" {
		t.Fatalf("lost permanent redirect %+v found=%v err=%v", row, found, err)
	}
}

func TestSessionMigrationRetryAtomicBeginAndRollback(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	first := SessionMigrationRetry{"src:dst", "src", "dst", nil, 1}
	if err := s.BeginSessionMigration(ctx, first); err != nil {
		t.Fatal(err)
	}
	// A failed retry insert must roll back the redirect update too.
	if err := s.BeginSessionMigration(ctx, SessionMigrationRetry{"src:other", "src", "other", nil, 2}); err == nil {
		t.Fatal("replaced pending transfer")
	}
	if row, found, err := s.SessionRedirect(ctx, "src"); err != nil || !found || row.TargetReplyID != "dst" {
		t.Fatalf("redirect %+v found=%v err=%v", row, found, err)
	}
	if err := s.DeleteSessionRedirect(ctx, "src"); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.SessionMigrationRetries(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("rollback left pending rows=%+v err=%v", rows, err)
	}
	if _, found, err := s.SessionRedirect(ctx, "src"); err != nil || found {
		t.Fatalf("rollback redirect found=%v err=%v", found, err)
	}
}
