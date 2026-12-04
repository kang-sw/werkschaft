package wsmeta

import (
	"context"
	"reflect"
	"testing"
)

func TestWerkEffortsPersistenceAndScopedKeys(t *testing.T) {
	ctx := context.Background()
	s, dir := importedStore(t)
	values := map[WerkEffortKey][]string{
		{"openai", "https://one.example/v1", "model"}:       {"low", "future-effort"},
		{"openai", "https://two.example/v1", "model"}:       {"high"},
		{"other", "https://one.example/v1", "model"}:        {"medium"},
		{"openai", "https://one.example/v1", "other-model"}: {"minimal"},
		{"openai", "", "nil"}:                               nil,
		{"openai", "", "empty"}:                             {},
	}
	for key, efforts := range values {
		if err := s.PutWerkEfforts(ctx, key, efforts); err != nil {
			t.Fatal(err)
		}
	}
	key := WerkEffortKey{"openai", "https://two.example/v1", "model"}
	values[key] = []string{"low", "high"}
	if err := s.PutWerkEfforts(ctx, key, values[key]); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{`, `[1]`, `"low"`} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO werk_model_efforts VALUES('broken', '', ?, ?)`, bad, bad); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTest(t, dir, testOpts())
	snap, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snap.WerkEfforts, values) {
		t.Fatalf("efforts = %#v, want %#v", snap.WerkEfforts, values)
	}
	if _, exists := snap.WerkEfforts[WerkEffortKey{"openai", "", "unknown"}]; exists {
		t.Fatal("unknown model became learned unsupported")
	}
}

// Open/migrate and the existing usage writer are unchanged. Removing exactly
// the new table reproduces the prior schema for old -> new -> old -> new.
func TestWerkEffortsPriorSchemaWriterPreservesUnknownTable(t *testing.T) {
	if SchemaVersion != 1 {
		t.Fatalf("schema boundary changed to %d", SchemaVersion)
	}
	current := schema
	prior := make([]string, 0, len(current)-1)
	for _, stmt := range current {
		if stmt != werkEffortsSchema {
			prior = append(prior, stmt)
		}
	}
	if len(prior) != len(current)-1 {
		t.Fatal("fixture must remove exactly the new table")
	}
	defer func() { schema = current }()
	ctx := context.Background()
	dir := t.TempDir()
	open := func() *Store {
		t.Helper()
		return openTest(t, dir, testOpts())
	}
	closeStore := func(s *Store) {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	add := func(s *Store, input int64) {
		t.Helper()
		if err := s.RecordHarnessTokenUsage(ctx, 1796083200000, "codex", "default", "model", input, 2, 3, 4, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	schema = prior
	old := open()
	if _, err := old.Commit(ctx, testCommit()); err != nil {
		t.Fatal(err)
	}
	add(old, 5)
	closeStore(old)

	schema = current
	upgraded := open()
	snap, err := upgraded.Load(ctx)
	if err != nil || len(snap.WerkEfforts) != 0 {
		t.Fatalf("upgrade snapshot=%+v err=%v", snap, err)
	}
	key := WerkEffortKey{"provider", "endpoint", "model"}
	want := []string{"low", "future"}
	if err := upgraded.PutWerkEfforts(ctx, key, want); err != nil {
		t.Fatal(err)
	}
	closeStore(upgraded)

	schema = prior
	downgraded := open()
	rows, err := downgraded.LoadHarnessTokenUsage(ctx, 0)
	if err != nil || len(rows) != 1 || rows[0].InputTokens != 5 {
		t.Fatalf("old read: %+v %v", rows, err)
	}
	add(downgraded, 11)
	closeStore(downgraded)

	schema = current
	restored := open()
	snap, err = restored.Load(ctx)
	if err != nil || !reflect.DeepEqual(snap.WerkEfforts[key], want) {
		t.Fatalf("new reopen: %+v %v", snap, err)
	}
	rows, err = restored.LoadHarnessTokenUsage(ctx, 0)
	if err != nil || len(rows) != 1 || rows[0].InputTokens != 16 {
		t.Fatalf("old writes lost: %+v %v", rows, err)
	}
	var version string
	if err := restored.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&version); err != nil || version != "1" {
		t.Fatalf("version=%s err=%v", version, err)
	}
}
