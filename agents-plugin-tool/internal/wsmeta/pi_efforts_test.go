package wsmeta

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"
	"time"
)

// loadPiEffortsForTest loads with generous caps unless a test asks otherwise.
func loadPiEffortsForTest(t *testing.T, s *Store, since time.Time) []PiEfforts {
	t.Helper()
	rows, err := s.LoadPiEfforts(context.Background(), since, 100000, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func piEffortsByModel(rows []PiEfforts) map[string]PiEfforts {
	out := make(map[string]PiEfforts, len(rows))
	for _, row := range rows {
		out[row.Key.Model] = row
	}
	return out
}

func TestPiEffortRoundTripUnknownVsEmptyUpsertAndKeyIsolation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := openTest(t, dir, testOpts())
	base := testNow

	unknownSupported := PiEfforts{
		Key:       PiEffortKey{Provider: "openrouter", Endpoint: "https://one.example/v1", Model: "vendor/model"},
		Supported: nil, // SQL NULL: unknown
		// Unsupported explicitly empty.
		Unsupported: []string{},
		UpdatedAt:   base,
	}
	offOnly := PiEfforts{
		Key:         PiEffortKey{Provider: "openrouter", Endpoint: "https://one.example/v1", Model: "vendor/off-only"},
		Supported:   []string{}, // "[]": explicitly off-only, not unknown
		Unsupported: nil,
		UpdatedAt:   base.Add(time.Hour),
	}
	sameModelOtherEndpoint := PiEfforts{
		Key:         PiEffortKey{Provider: "openrouter", Endpoint: "https://two.example/v1", Model: "vendor/model"},
		Supported:   []string{"low", "high"},
		Unsupported: []string{"xhigh"},
		UpdatedAt:   base.Add(2 * time.Hour),
	}
	sameModelOtherProvider := PiEfforts{
		Key:         PiEffortKey{Provider: "other", Endpoint: "https://one.example/v1", Model: "vendor/model"},
		Supported:   []string{"medium"},
		Unsupported: nil,
		UpdatedAt:   base.Add(3 * time.Hour),
	}
	zeroStamped := PiEfforts{
		Key:       PiEffortKey{Provider: "p", Endpoint: "e", Model: "zero-stamp"},
		Supported: []string{"low"},
		// Zero UpdatedAt: stamped from the store clock (testNow).
	}
	for _, row := range []PiEfforts{unknownSupported, offOnly, sameModelOtherEndpoint, sameModelOtherProvider, zeroStamped} {
		if err := s.PutPiEfforts(ctx, row); err != nil {
			t.Fatalf("PutPiEfforts %+v: %v", row.Key, err)
		}
	}

	// On disk the nil/empty distinction is SQL NULL versus "[]".
	assertColumn := func(model string, supported, unsupported sql.NullString) {
		t.Helper()
		var gotSupported, gotUnsupported sql.NullString
		err := s.db.QueryRowContext(ctx,
			`SELECT supported_efforts_json, unsupported_efforts_json FROM pi_model_efforts WHERE provider=? AND model=? AND endpoint=?`,
			// The row stressed here is on the one.example endpoint.
			"openrouter", model, "https://one.example/v1").Scan(&gotSupported, &gotUnsupported)
		if err != nil {
			t.Fatal(err)
		}
		if gotSupported != supported || gotUnsupported != unsupported {
			t.Fatalf("%s columns = (%+v, %+v), want (%+v, %+v)", model, gotSupported, gotUnsupported, supported, unsupported)
		}
	}
	assertColumn("vendor/model", sql.NullString{}, sql.NullString{String: "[]", Valid: true})
	assertColumn("vendor/off-only", sql.NullString{String: "[]", Valid: true}, sql.NullString{})

	rows := loadPiEffortsForTest(t, s, base.Add(-time.Hour))
	if len(rows) != 5 {
		t.Fatalf("loaded %d rows, want 5: %+v", len(rows), rows)
	}
	// Newest first overall; the zero-stamp row carries the store clock time.
	foundStamp := false
	for _, got := range rows {
		if got.Key.Model == "zero-stamp" {
			foundStamp = true
			if !got.UpdatedAt.Equal(base) {
				t.Fatalf("zero UpdatedAt stamped as %v, want store clock %v", got.UpdatedAt, base)
			}
		}
	}
	if !foundStamp {
		t.Fatal("zero-stamp row missing")
	}
	if !rows[0].UpdatedAt.Equal(base.Add(3 * time.Hour)) {
		t.Fatalf("newest-first violated: first row %+v", rows[0])
	}
	byModel := piEffortsByModel(rows)
	if row := byModel["vendor/off-only"]; row.Supported == nil || len(row.Supported) != 0 {
		t.Fatalf("off-only Supported = %#v, want non-nil empty", row.Supported)
	}
	if row := byModel["vendor/model"]; row.Supported != nil {
		t.Fatalf("unknown Supported = %#v, want nil", row.Supported)
	} else if row.Unsupported == nil || len(row.Unsupported) != 0 {
		t.Fatalf("explicit-empty Unsupported = %#v, want non-nil empty", row.Unsupported)
	}
	if want := sameModelOtherEndpoint; !reflect.DeepEqual(byModel["vendor/model"].Supported, want.Supported) {
		// byModel collapses the two vendor/model rows; check via full scan below.
		_ = want
	}
	found := 0
	for _, row := range rows {
		if row.Key.Model != "vendor/model" {
			continue
		}
		found++
		switch row.Key.Provider + "|" + row.Key.Endpoint {
		case "openrouter|https://one.example/v1":
			if row.Supported != nil || len(row.Unsupported) != 0 || row.Unsupported == nil {
				t.Fatalf("one.example row = %+v", row)
			}
		case "openrouter|https://two.example/v1":
			if !reflect.DeepEqual(row.Supported, []string{"low", "high"}) || !reflect.DeepEqual(row.Unsupported, []string{"xhigh"}) {
				t.Fatalf("two.example row = %+v", row)
			}
		case "other|https://one.example/v1":
			if !reflect.DeepEqual(row.Supported, []string{"medium"}) || row.Unsupported != nil {
				t.Fatalf("other-provider row = %+v", row)
			}
		default:
			t.Fatalf("unexpected key %+v", row.Key)
		}
	}
	if found != 3 {
		t.Fatalf("vendor/model rows = %d, want 3 (provider+endpoint isolation)", found)
	}

	// Upsert overwrites the same key in place; isolation rows are untouched.
	updated := unknownSupported
	updated.Supported = []string{"medium"}
	updated.Unsupported = []string{"max"}
	updated.UpdatedAt = base.Add(4 * time.Hour)
	if err := s.PutPiEfforts(ctx, updated); err != nil {
		t.Fatal(err)
	}
	rows = loadPiEffortsForTest(t, s, base.Add(-time.Hour))
	if len(rows) != 5 {
		t.Fatalf("after upsert loaded %d rows, want 5", len(rows))
	}
	count := 0
	for _, row := range rows {
		if row.Key == updated.Key {
			count++
			if !reflect.DeepEqual(row.Supported, updated.Supported) || !reflect.DeepEqual(row.Unsupported, updated.Unsupported) || !row.UpdatedAt.Equal(updated.UpdatedAt) {
				t.Fatalf("upserted row = %+v, want %+v", row, updated)
			}
		}
	}
	if count != 1 {
		t.Fatalf("upserted key appears %d times, want 1", count)
	}
	if row := piEffortsByModel(rows)["vendor/off-only"]; row.Supported == nil || len(row.Supported) != 0 {
		t.Fatalf("off-only row disturbed by upsert: %+v", row)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen: rows survive with the nil/empty distinction intact.
	reopened := openTest(t, dir, testOpts())
	rows = loadPiEffortsForTest(t, reopened, base.Add(-time.Hour))
	if len(rows) != 5 {
		t.Fatalf("reopened loaded %d rows, want 5", len(rows))
	}
	byModel = piEffortsByModel(rows)
	if byModel["vendor/off-only"].Supported == nil {
		t.Fatal("reopened off-only Supported became nil (unknown)")
	}
}

func TestPiEffortReopenToleratesCorruptRows(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := openTest(t, dir, testOpts())
	base := testNow

	valid := PiEfforts{
		Key:         PiEffortKey{Provider: "p", Endpoint: "e", Model: "valid"},
		Supported:   []string{"low", "high"},
		Unsupported: []string{"max"},
		UpdatedAt:   base,
	}
	if err := s.PutPiEfforts(ctx, valid); err != nil {
		t.Fatal(err)
	}
	// A stored JSON null reads as unknown (nil), not corruption.
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO pi_model_efforts(provider, endpoint, model, supported_efforts_json, unsupported_efforts_json, updated_at) VALUES('p','e','json-null',?, ?, ?)`,
		"null", `["xhigh"]`, base.Add(-time.Hour).UnixNano()); err != nil {
		t.Fatal(err)
	}
	corrupt := []struct {
		model     string
		supported any
		updatedAt any
	}{
		{"bad-json", `{`, base.Add(time.Hour).UnixNano()},
		{"numbers", `[1,2]`, base.Add(2 * time.Hour).UnixNano()},
		{"null-element", `["low",null]`, base.Add(3 * time.Hour).UnixNano()},
		{"too-many", `["off","minimal","low","medium","high","xhigh","max","low"]`, base.Add(4 * time.Hour).UnixNano()},
		{"not-array", `"low"`, base.Add(5 * time.Hour).UnixNano()},
		{"trailing", `["low"] trailing`, base.Add(6 * time.Hour).UnixNano()},
		{"text-ts", `["low"]`, "tomorrow"},
	}
	for _, row := range corrupt {
		if _, err := s.db.ExecContext(ctx,
			`INSERT INTO pi_model_efforts(provider, endpoint, model, supported_efforts_json, unsupported_efforts_json, updated_at) VALUES('p','e',?, ?, NULL, ?)`,
			row.model, row.supported, row.updatedAt); err != nil {
			t.Fatalf("insert corrupt %s: %v", row.model, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openTest(t, dir, testOpts())
	rows := loadPiEffortsForTest(t, reopened, base.Add(-48*time.Hour))
	byModel := piEffortsByModel(rows)
	if len(rows) != 2 {
		t.Fatalf("loaded %d rows, want valid + json-null only: %+v", len(rows), rows)
	}
	if got := byModel["valid"]; !reflect.DeepEqual(got.Supported, valid.Supported) || !reflect.DeepEqual(got.Unsupported, valid.Unsupported) {
		t.Fatalf("valid row = %+v, want %+v", got, valid)
	}
	if got := byModel["json-null"]; got.Supported != nil || !reflect.DeepEqual(got.Unsupported, []string{"xhigh"}) {
		t.Fatalf("json-null row = %+v, want Supported nil + Unsupported [xhigh]", got)
	}
	for _, row := range corrupt {
		if _, ok := byModel[row.model]; ok {
			t.Fatalf("corrupt row %q was loaded", row.model)
		}
	}
}

func TestPiEffortInclusiveCutoffAndIndexedExpiryCleanup(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir(), testOpts())
	base := testNow
	mk := func(model string, at time.Time) PiEfforts {
		return PiEfforts{
			Key:       PiEffortKey{Provider: "p", Endpoint: "e", Model: model},
			Supported: []string{"low"},
			UpdatedAt: at,
		}
	}
	for _, row := range []PiEfforts{
		mk("oldest", base.Add(-2*24*time.Hour)),
		mk("older", base.Add(-24*time.Hour)),
		mk("at-cutoff", base),
		mk("newer", base.Add(time.Hour)),
	} {
		if err := s.PutPiEfforts(ctx, row); err != nil {
			t.Fatal(err)
		}
	}

	// Inclusive cutoff: the row exactly at `since` is loaded, older are not.
	rows := loadPiEffortsForTest(t, s, base)
	if len(rows) != 2 || rows[0].Key.Model != "newer" || rows[1].Key.Model != "at-cutoff" {
		t.Fatalf("inclusive cutoff rows = %+v", rows)
	}

	// Index backing the newest-first scan / expiry delete exists.
	var indexName string
	if err := s.db.QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type='index' AND tbl_name='pi_model_efforts' AND name='pi_model_efforts_updated_at_idx'`).Scan(&indexName); err != nil || indexName == "" {
		t.Fatalf("updated_at index missing: name=%q err=%v", indexName, err)
	}

	// Expiry is strictly older than `before`, oldest first, in bounded batches.
	deleted, err := s.DeleteExpiredPiEfforts(ctx, base, 0)
	if err != nil || deleted != 0 {
		t.Fatalf("limit 0 delete = %d, %v; want 0, nil", deleted, err)
	}
	deleted, err = s.DeleteExpiredPiEfforts(ctx, base, 1)
	if err != nil || deleted != 1 {
		t.Fatalf("batch delete = %d, %v; want 1, nil", deleted, err)
	}
	rows = loadPiEffortsForTest(t, s, base.Add(-72*time.Hour))
	if _, ok := piEffortsByModel(rows)["oldest"]; ok || len(rows) != 3 {
		t.Fatalf("after 1-batch rows = %+v, want oldest gone, 3 remain", rows)
	}
	deleted, err = s.DeleteExpiredPiEfforts(ctx, base, 16)
	if err != nil || deleted != 1 {
		t.Fatalf("second delete = %d, %v; want 1, nil", deleted, err)
	}
	rows = loadPiEffortsForTest(t, s, base.Add(-72*time.Hour))
	byModel := piEffortsByModel(rows)
	if len(rows) != 2 {
		t.Fatalf("remaining rows = %+v, want at-cutoff + newer", rows)
	}
	if _, ok := byModel["at-cutoff"]; !ok {
		t.Fatal("row exactly at expiry bound was deleted (must be strictly older)")
	}
}

func TestPiEffortStartupBoundsCountRawAndRetainedBytes(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, t.TempDir(), testOpts())
	base := testNow
	mk := func(model string, at time.Time, supported []string) PiEfforts {
		return PiEfforts{
			Key:       PiEffortKey{Provider: "p", Endpoint: "e", Model: model},
			Supported: supported,
			UpdatedAt: at,
		}
	}
	newest := mk("newest", base.Add(2*time.Hour), []string{"low", "high"})
	middle := mk("middle", base.Add(time.Hour), []string{"low", "high"})
	oldest := mk("oldest", base, []string{"low", "high"})
	for _, row := range []PiEfforts{oldest, middle, newest} {
		if err := s.PutPiEfforts(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	since := base.Add(-time.Hour)

	// Count cap: newest first, at most maxRows visited.
	rows, err := s.LoadPiEfforts(ctx, since, 2, 1<<30)
	if err != nil || len(rows) != 2 || rows[0].Key.Model != "newest" || rows[1].Key.Model != "middle" {
		t.Fatalf("count cap rows = %+v err=%v", rows, err)
	}
	// Non-positive caps load nothing (without erroring on an open store).
	for _, caps := range [][2]int{{0, 100}, {-1, 100}, {2, 0}, {2, -5}} {
		rows, err = s.LoadPiEfforts(ctx, since, caps[0], caps[1])
		if err != nil || len(rows) != 0 {
			t.Fatalf("caps %v rows = %+v err=%v, want none", caps, rows, err)
		}
	}

	// Byte cap: room for exactly the newest row's accounted bytes
	// (raw stored bytes and retained SizeBytes agree for compact rows).
	size := newest.SizeBytes()
	rows, err = s.LoadPiEfforts(ctx, since, 10, size)
	if err != nil || len(rows) != 1 || rows[0].Key.Model != "newest" {
		t.Fatalf("one-row byte cap rows = %+v err=%v", rows, err)
	}
	// One byte short of the newest row loads nothing: exceeding a budget
	// stops the load instead of skipping to older rows.
	rows, err = s.LoadPiEfforts(ctx, since, 10, size-1)
	if err != nil || len(rows) != 0 {
		t.Fatalf("undersized byte cap rows = %+v err=%v, want none", rows, err)
	}

	// Raw-vs-retained: a newest row stored with 500 padding spaces inside
	// its JSON array consumes raw budget far beyond its compact retained
	// size. With a budget of exactly its raw length, the older rows are
	// stopped by the raw budget even though their retained bytes would fit.
	padded := `["low"` + strings.Repeat(" ", 500) + `]`
	paddedAt := base.Add(3 * time.Hour)
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO pi_model_efforts(provider, endpoint, model, supported_efforts_json, unsupported_efforts_json, updated_at) VALUES('p','e','padded',?,NULL,?)`,
		padded, paddedAt.UnixNano()); err != nil {
		t.Fatal(err)
	}
	retainedPadded := PiEfforts{Key: PiEffortKey{Provider: "p", Endpoint: "e", Model: "padded"}, Supported: []string{"low"}}
	rawPadded := len("p") + len("e") + len("padded") + len(padded)
	if retainedPadded.SizeBytes() >= rawPadded {
		t.Fatalf("fixture: retained %d must be < raw %d", retainedPadded.SizeBytes(), rawPadded)
	}
	rows, err = s.LoadPiEfforts(ctx, since, 10, rawPadded)
	if err != nil || len(rows) != 1 || rows[0].Key.Model != "padded" {
		t.Fatalf("raw-budget rows = %+v err=%v, want padded only", rows, err)
	}
	// With room for raw padded + newest, both load (retained stays small).
	rows, err = s.LoadPiEfforts(ctx, since, 10, rawPadded+size)
	if err != nil || len(rows) != 2 || rows[0].Key.Model != "padded" || rows[1].Key.Model != "newest" {
		t.Fatalf("raw+next rows = %+v err=%v, want padded, newest", rows, err)
	}

	// An oversized corrupt column (guarded to NULL by the SQL CASE) stops
	// the load at that row: nothing older is reached.
	hugeAt := base.Add(4 * time.Hour)
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO pi_model_efforts(provider, endpoint, model, supported_efforts_json, unsupported_efforts_json, updated_at) VALUES(?,?,?,NULL,NULL,?)`,
		"p", "e", strings.Repeat("x", 4096), hugeAt.UnixNano()); err != nil {
		t.Fatal(err)
	}
	rows, err = s.LoadPiEfforts(ctx, since, 10, 1024)
	if err != nil || len(rows) != 0 {
		t.Fatalf("oversize-stop rows = %+v err=%v, want none", rows, err)
	}
}

// T0 preservation: a prior-schema writer (no pi table/index) preserves pi
// rows written by the new schema and keeps its own writes intact.
func TestPiEffortPriorSchemaWriterPreservesTable(t *testing.T) {
	if SchemaVersion != 1 {
		t.Fatalf("schema boundary changed to %d", SchemaVersion)
	}
	current := schema
	prior := make([]string, 0, len(current)-2)
	for _, stmt := range current {
		if stmt != piEffortsSchema && stmt != piEffortsUpdatedIndex {
			prior = append(prior, stmt)
		}
	}
	if len(prior) != len(current)-2 {
		t.Fatal("fixture must remove exactly the pi table and its index")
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
	piRow := PiEfforts{
		Key:         PiEffortKey{Provider: "p", Endpoint: "e", Model: "m"},
		Supported:   []string{"low"},
		Unsupported: []string{"max"},
		UpdatedAt:   testNow,
	}

	schema = prior
	old := open()
	add(old, 5)
	closeStore(old)

	schema = current
	upgraded := open()
	if err := upgraded.PutPiEfforts(ctx, piRow); err != nil {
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
	loaded := loadPiEffortsForTest(t, restored, testNow.Add(-time.Hour))
	if len(loaded) != 1 || loaded[0].Key != piRow.Key ||
		!reflect.DeepEqual(loaded[0].Supported, piRow.Supported) ||
		!reflect.DeepEqual(loaded[0].Unsupported, piRow.Unsupported) {
		t.Fatalf("new reopen pi rows = %+v, want %+v", loaded, piRow)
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
