package wsmeta

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPricingCatalogOneRowLoadAndRollback(t *testing.T) {
	ctx := context.Background()
	commits := 0
	fail := false
	store, err := Open(t.TempDir(), Options{CheckpointIdle: -1, Observe: func(stage string) {
		if stage == "before-commit" {
			commits++
		}
	}, Fault: func(stage string) error {
		if fail && stage == "before-commit" {
			return errors.New("injected rollback")
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, found, err := store.LoadPricingCatalog(ctx); err != nil || found {
		t.Fatalf("empty cache found=%v err=%v", found, err)
	}
	cache := PricingCatalogCache{Payload: []byte(`{"openai":{"models":{"gpt-5":{"cost":{"input":7}}}}}`), ETag: "first", AsOf: "2026-12-01T00:00:00Z"}
	if err := store.SavePricingCatalog(ctx, cache); err != nil {
		t.Fatal(err)
	}
	if commits != 1 {
		t.Fatalf("cache write used %d commits, want 1", commits)
	}
	for i := 0; i < 10; i++ {
		got, found, err := store.LoadPricingCatalog(ctx)
		if err != nil || !found || !bytes.Equal(got.Payload, cache.Payload) || got.ETag != cache.ETag || got.AsOf != cache.AsOf {
			t.Fatalf("cache=%+v found=%v err=%v", got, found, err)
		}
	}
	if commits != 1 {
		t.Fatal("loads committed")
	}
	fail = true
	if err := store.SavePricingCatalog(ctx, PricingCatalogCache{Payload: []byte(`{}`), ETag: "failed", AsOf: cache.AsOf}); err == nil {
		t.Fatal("expected rollback")
	}
	fail = false
	got, _, err := store.LoadPricingCatalog(ctx)
	if err != nil || !bytes.Equal(got.Payload, cache.Payload) {
		t.Fatalf("rollback lost cache: %+v %v", got, err)
	}
	cache.ETag = "replacement"
	if err := store.SavePricingCatalog(ctx, cache); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pricing_catalog`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("rows=%d err=%v", count, err)
	}
}

// This nonparallel fixture runs the prior schema's exact Open/migrate and
// usage read/write code: those functions are unchanged by the additive table.
// Only schema differs. Exercise old -> new -> old write -> new reopen, so a
// passing test cannot merely demonstrate that two new writers interoperate.
func TestPricingCatalogPriorSchemaWriterPreservesUnknownTable(t *testing.T) {
	if SchemaVersion != 1 {
		t.Fatalf("schema boundary changed to %d", SchemaVersion)
	}
	currentSchema := schema
	priorSchema := make([]string, 0, len(schema)-1)
	for _, stmt := range currentSchema {
		if !strings.HasPrefix(stmt, "CREATE TABLE IF NOT EXISTS pricing_catalog (") {
			priorSchema = append(priorSchema, stmt)
		}
	}
	if len(priorSchema) != len(currentSchema)-1 {
		t.Fatal("fixture must remove exactly the new table")
	}
	defer func() { schema = currentSchema }()
	ctx := context.Background()
	dir := t.TempDir()
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	open := func() *Store {
		t.Helper()
		st, err := Open(dir, Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		return st
	}
	add := func(st *Store, input int64) {
		t.Helper()
		if err := st.RecordHarnessTokenUsage(ctx, at, "codex", "default", "gpt-5", input, 2, 3, 4, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	closeStore := func(st *Store) {
		t.Helper()
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
	}

	schema = priorSchema
	old := open()
	add(old, 5)
	closeStore(old)

	schema = currentSchema
	upgraded := open()
	cache := PricingCatalogCache{Payload: []byte(`{"openai":{"models":{"gpt-5":{"cost":{"input":7}}}}}`), ETag: `"preserved"`, AsOf: "2026-12-01T00:00:00Z"}
	if err := upgraded.SavePricingCatalog(ctx, cache); err != nil {
		t.Fatal(err)
	}
	closeStore(upgraded)

	schema = priorSchema
	downgraded := open()
	rows, err := downgraded.LoadHarnessTokenUsage(ctx, 0)
	if err != nil || len(rows) != 1 || rows[0].InputTokens != 5 {
		t.Fatalf("old read: %+v %v", rows, err)
	}
	add(downgraded, 11)
	closeStore(downgraded)

	schema = currentSchema
	restored := open()
	got, found, err := restored.LoadPricingCatalog(ctx)
	if err != nil || !found || !bytes.Equal(got.Payload, cache.Payload) || got.ETag != cache.ETag || got.AsOf != cache.AsOf {
		t.Fatalf("new reopen: %+v found=%v %v", got, found, err)
	}
	rows, err = restored.LoadHarnessTokenUsage(ctx, 0)
	if err != nil || len(rows) != 1 || rows[0].InputTokens != 16 || rows[0].OutputTokens != 4 {
		t.Fatalf("old writes lost: %+v %v", rows, err)
	}
	var version string
	if err := restored.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&version); err != nil || version != "1" {
		t.Fatalf("version=%s %v", version, err)
	}
}
