package wsmeta

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"
)

func assertPricingCache(t *testing.T, label string, got PricingCatalogCache, found bool, err error, want PricingCatalogCache) {
	t.Helper()
	if err != nil || !found {
		t.Fatalf("%s found=%v err=%v", label, found, err)
	}
	if !bytes.Equal(got.Payload, want.Payload) || got.ETag != want.ETag || got.AsOf != want.AsOf {
		t.Fatalf("%s cache = {payload:%s etag:%q asOf:%q}, want {payload:%s etag:%q asOf:%q}", label, got.Payload, got.ETag, got.AsOf, want.Payload, want.ETag, want.AsOf)
	}
}

func pricingCatalogColumns(t *testing.T, s *Store, table string) []string {
	t.Helper()
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}

func TestOpenRouterPricingCatalogSchemaOneRollbackAndCutoverReimport(t *testing.T) {
	if SchemaVersion != 1 {
		t.Fatalf("schema boundary changed to %d", SchemaVersion)
	}
	for _, table := range keyedTables {
		if table == "pricing_catalog" || table == "openrouter_pricing_catalog" {
			t.Fatalf("pricing cache table %q must stay outside keyedTables", table)
		}
	}
	currentSchema := schema
	priorSchema := make([]string, 0, len(schema)-1)
	for _, stmt := range currentSchema {
		if strings.HasPrefix(stmt, "CREATE TABLE IF NOT EXISTS openrouter_pricing_catalog (") {
			continue
		}
		priorSchema = append(priorSchema, stmt)
	}
	if len(priorSchema) != len(currentSchema)-1 {
		t.Fatal("fixture must remove exactly the openrouter_pricing_catalog table")
	}
	defer func() { schema = currentSchema }()

	ctx := context.Background()
	dir := legacyFixture(t)
	open := func() *Store {
		t.Helper()
		st, err := Open(dir, Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	closeStore := func(st *Store) {
		t.Helper()
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
	}
	legacyCache := PricingCatalogCache{
		Payload: []byte(`{"openai":{"models":{"gpt-5":{"cost":{"input":7,"output":10}}}}}`),
		ETag:    `"modelsdev-only"`,
		AsOf:    "2026-12-01T00:00:00Z",
	}
	orCache := PricingCatalogCache{
		Payload: []byte(`{"data":[{"id":"deepseek/deepseek-v4.1-flash-1214","pricing":{"prompt":"0.00000027","completion":"0.0000011"}}]}`),
		ETag:    `"openrouter-only"`,
		AsOf:    "2026-12-01T01:00:00Z",
	}
	legacyUpdated := PricingCatalogCache{
		Payload: []byte(`{"openai":{"models":{"gpt-5":{"cost":{"input":9,"output":10}}}}}`),
		ETag:    `"modelsdev-updated"`,
		AsOf:    "2026-12-02T00:00:00Z",
	}

	// Prior binary startup: exact old schema without the additive table.
	schema = priorSchema
	old := open()
	var oldTableCount int
	if err := old.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='openrouter_pricing_catalog'`).Scan(&oldTableCount); err != nil || oldTableCount != 0 {
		t.Fatalf("prior schema openrouter table count=%d err=%v", oldTableCount, err)
	}
	if err := old.SavePricingCatalog(ctx, legacyCache); err != nil {
		t.Fatal(err)
	}
	closeStore(old)

	// New binary startup adds the additive table and preserves the legacy cache.
	schema = currentSchema
	upgraded := open()
	var version string
	if err := upgraded.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&version); err != nil || version != "1" {
		t.Fatalf("schema version=%q err=%v", version, err)
	}
	gotLegacy, found, err := upgraded.LoadPricingCatalog(ctx)
	assertPricingCache(t, "upgraded legacy", gotLegacy, found, err, legacyCache)
	if _, found, err := upgraded.LoadOpenRouterPricingCatalog(ctx); err != nil || found {
		t.Fatalf("new OpenRouter cache found=%v err=%v", found, err)
	}
	orColumns := pricingCatalogColumns(t, upgraded, "openrouter_pricing_catalog")
	legacyColumns := pricingCatalogColumns(t, upgraded, "pricing_catalog")
	if !reflect.DeepEqual(orColumns, []string{"id", "payload", "etag", "as_of"}) || !reflect.DeepEqual(orColumns, legacyColumns) {
		t.Fatalf("openrouter columns=%v legacy columns=%v", orColumns, legacyColumns)
	}
	if err := upgraded.SaveOpenRouterPricingCatalog(ctx, orCache); err != nil {
		t.Fatal(err)
	}
	gotLegacy, found, err = upgraded.LoadPricingCatalog(ctx)
	assertPricingCache(t, "separate legacy after OpenRouter save", gotLegacy, found, err, legacyCache)
	gotOR, found, err := upgraded.LoadOpenRouterPricingCatalog(ctx)
	assertPricingCache(t, "openrouter after save", gotOR, found, err, orCache)
	if bytes.Contains(gotLegacy.Payload, []byte("deepseek/deepseek-v4.1-flash-1214")) || !bytes.Contains(gotOR.Payload, []byte("deepseek/deepseek-v4.1-flash-1214")) {
		t.Fatal("separate caches mixed payloads")
	}

	// Actual cutover reimport clears imported tables without touching either cache.
	if _, err := upgraded.Commit(ctx, testCommit()); err != nil {
		t.Fatal(err)
	}
	gotLegacy, found, err = upgraded.LoadPricingCatalog(ctx)
	assertPricingCache(t, "legacy after cutover reimport", gotLegacy, found, err, legacyCache)
	gotOR, found, err = upgraded.LoadOpenRouterPricingCatalog(ctx)
	assertPricingCache(t, "openrouter after cutover reimport", gotOR, found, err, orCache)
	closeStore(upgraded)

	// Rollback binary: prior schema reader/writer only knows pricing_catalog.
	schema = priorSchema
	downgraded := open()
	gotLegacy, found, err = downgraded.LoadPricingCatalog(ctx)
	assertPricingCache(t, "rollback legacy read", gotLegacy, found, err, legacyCache)
	if err := downgraded.SavePricingCatalog(ctx, legacyUpdated); err != nil {
		t.Fatal(err)
	}
	gotLegacy, found, err = downgraded.LoadPricingCatalog(ctx)
	assertPricingCache(t, "rollback legacy update", gotLegacy, found, err, legacyUpdated)
	var rawOR PricingCatalogCache
	if err := downgraded.db.QueryRowContext(ctx, `SELECT payload, etag, as_of FROM openrouter_pricing_catalog WHERE id=1`).Scan(&rawOR.Payload, &rawOR.ETag, &rawOR.AsOf); err != nil {
		t.Fatal(err)
	}
	assertPricingCache(t, "rollback raw openrouter row", rawOR, true, nil, orCache)
	closeStore(downgraded)

	// New binary reopen: legacy update and separate OpenRouter cache both survive.
	schema = currentSchema
	restored := open()
	gotLegacy, found, err = restored.LoadPricingCatalog(ctx)
	assertPricingCache(t, "reopened legacy", gotLegacy, found, err, legacyUpdated)
	gotOR, found, err = restored.LoadOpenRouterPricingCatalog(ctx)
	assertPricingCache(t, "reopened openrouter", gotOR, found, err, orCache)
	var legacyRows, orRows int
	if err := restored.db.QueryRowContext(ctx, `SELECT count(*) FROM pricing_catalog`).Scan(&legacyRows); err != nil {
		t.Fatal(err)
	}
	if err := restored.db.QueryRowContext(ctx, `SELECT count(*) FROM openrouter_pricing_catalog`).Scan(&orRows); err != nil {
		t.Fatal(err)
	}
	if legacyRows != 1 || orRows != 1 {
		t.Fatalf("row counts legacy=%d openrouter=%d", legacyRows, orRows)
	}
	if err := restored.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&version); err != nil || version != "1" {
		t.Fatalf("final schema version=%q err=%v", version, err)
	}
}

func TestOpenRouterPricingCatalogRoundTripCommitCounts(t *testing.T) {
	ctx := context.Background()
	if SchemaVersion != 1 {
		t.Fatalf("schema version = %d", SchemaVersion)
	}
	var commits int
	store, err := Open(t.TempDir(), Options{CheckpointIdle: -1, Observe: func(stage string) {
		if stage == "before-commit" {
			commits++
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, found, err := store.LoadOpenRouterPricingCatalog(ctx); err != nil || found {
		t.Fatalf("empty openrouter cache found=%v err=%v", found, err)
	}
	legacy := PricingCatalogCache{Payload: []byte(`{"openai":{"models":{"gpt-5":{"cost":{"input":7}}}}}`), ETag: `"legacy"`, AsOf: "2026-12-01T00:00:00Z"}
	or := PricingCatalogCache{Payload: []byte(`{"data":[{"id":"deepseek/deepseek-v4.1-flash-1214","pricing":{"prompt":"0.00000027"}}]}`), ETag: `"openrouter"`, AsOf: "2026-12-01T01:00:00Z"}
	if err := store.SavePricingCatalog(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	baseCommits := commits
	if err := store.SaveOpenRouterPricingCatalog(ctx, or); err != nil {
		t.Fatal(err)
	}
	if commits-baseCommits != 1 {
		t.Fatalf("OpenRouter save commits=%d, want 1", commits-baseCommits)
	}
	gotLegacy, found, err := store.LoadPricingCatalog(ctx)
	assertPricingCache(t, "legacy unchanged", gotLegacy, found, err, legacy)
	gotOR, found, err := store.LoadOpenRouterPricingCatalog(ctx)
	assertPricingCache(t, "openrouter saved", gotOR, found, err, or)
	for i := 0; i < 20; i++ {
		if got, found, err := store.LoadOpenRouterPricingCatalog(ctx); err != nil || !found || !bytes.Equal(got.Payload, or.Payload) || got.ETag != or.ETag || got.AsOf != or.AsOf {
			t.Fatalf("openrouter read %d = %+v found=%v err=%v", i, got, found, err)
		}
	}
	if commits-baseCommits != 1 {
		t.Fatal("loads committed")
	}
}
