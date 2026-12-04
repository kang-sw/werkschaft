package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func openCutoverStore(t *testing.T, dir string) *Store {
	t.Helper()
	ctx := context.Background()
	s, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cutover(ctx, CutoverOptions{}); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	return s
}

func TestGlobalPanelsAndPresetsCRUDReorderAndReload(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := openCutoverStore(t, dir)
	defer func() {
		if s != nil {
			_ = s.Close()
		}
	}()

	if SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1 (T0 additive)", SchemaVersion)
	}
	for _, tbl := range keyedTables {
		if tbl == "global_panels" || tbl == "global_launch_presets" {
			t.Fatalf("new additive table %q must not be in keyedTables", tbl)
		}
	}

	// Empty reorder succeeds cleanly.
	if err := s.ReorderGlobalPanels(ctx, nil); err != nil {
		t.Fatalf("empty reorder: %v", err)
	}

	// Add panels with unknown extra fields inside body_json.
	body1 := []byte(`{"id":"gp-1","kind":"web","title":"Docs","data":{"url":"http://127.0.0.1:3000"},"future_ext":{"pin":true}}`)
	body2 := []byte(`{"id":"gp-2","kind":"scratchpad","title":"Notes","data":{"text":"hello"},"custom_badge":"gold"}`)
	body3 := []byte(`{"id":"gp-3","kind":"explorer","title":"Repo","source_workspace":"/repo/a","data":{"root":"/repo/a","dir":"src"}}`)

	if err := s.AddGlobalPanel(ctx, "gp-1", "web", "", body1); err != nil {
		t.Fatal(err)
	}
	if err := s.AddGlobalPanel(ctx, "gp-2", "scratchpad", "/repo/b", body2); err != nil {
		t.Fatal(err)
	}
	if err := s.AddGlobalPanel(ctx, "gp-3", "explorer", "/repo/a", body3); err != nil {
		t.Fatal(err)
	}
	// Duplicate panel_id rejected.
	if err := s.AddGlobalPanel(ctx, "gp-1", "web", "", body1); err == nil {
		t.Fatal("duplicate panel_id should fail")
	}
	// Invalid body JSON rejected.
	if err := s.AddGlobalPanel(ctx, "gp-bad", "web", "", []byte(`["not-an-object"]`)); err == nil {
		t.Fatal("non-object body_json should fail")
	}

	// Update existing panel preserves unknown fields when written back; missing returns os.ErrNotExist.
	updated2 := []byte(`{"id":"gp-2","kind":"scratchpad","title":"Notes v2","data":{"text":"updated"},"custom_badge":"gold"}`)
	if err := s.UpdateGlobalPanel(ctx, "gp-2", "scratchpad", "/repo/b", updated2); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateGlobalPanel(ctx, "gp-missing", "scratchpad", "", updated2); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("UpdateGlobalPanel missing = %v, want os.ErrNotExist", err)
	}

	// Reorder validation failures leave existing order untouched.
	for name, bad := range map[string][]string{
		"short":     {"gp-1", "gp-2"},
		"unknown":   {"gp-1", "gp-2", "gp-nope"},
		"duplicate": {"gp-1", "gp-1", "gp-2"},
	} {
		if err := s.ReorderGlobalPanels(ctx, bad); err == nil {
			t.Fatalf("reorder %s (%v) should fail", name, bad)
		}
	}

	// Valid reorder (including a second reorder to ensure no PK collisions).
	if err := s.ReorderGlobalPanels(ctx, []string{"gp-3", "gp-1", "gp-2"}); err != nil {
		t.Fatalf("reorder 1: %v", err)
	}
	if err := s.ReorderGlobalPanels(ctx, []string{"gp-2", "gp-3", "gp-1"}); err != nil {
		t.Fatalf("reorder 2: %v", err)
	}

	// Delete panel: true when present, false when absent.
	deleted, err := s.DeleteGlobalPanel(ctx, "gp-3")
	if err != nil || !deleted {
		t.Fatalf("DeleteGlobalPanel(gp-3) = (%v, %v), want (true, nil)", deleted, err)
	}
	deleted, err = s.DeleteGlobalPanel(ctx, "gp-3")
	if err != nil || deleted {
		t.Fatalf("DeleteGlobalPanel(gp-3) second = (%v, %v), want (false, nil)", deleted, err)
	}

	// Launch presets CRUD + unknown field preservation.
	p1 := []byte(`{"id":"gpr-1","kind":"url","label":"Local Dev","data":{"url":"http://127.0.0.1:5173"},"future_icon":"bolt"}`)
	p2 := []byte(`{"id":"gpr-2","kind":"file","label":"README","source_workspace":"/repo/a","data":{"root":"/repo/a","path":"README.md"}}`)
	if err := s.AddGlobalLaunchPreset(ctx, "gpr-1", "url", p1); err != nil {
		t.Fatal(err)
	}
	if err := s.AddGlobalLaunchPreset(ctx, "gpr-2", "file", p2); err != nil {
		t.Fatal(err)
	}
	if err := s.AddGlobalLaunchPreset(ctx, "gpr-1", "url", p1); err == nil {
		t.Fatal("duplicate preset_id should fail")
	}
	deleted, err = s.DeleteGlobalLaunchPreset(ctx, "gpr-2")
	if err != nil || !deleted {
		t.Fatalf("DeleteGlobalLaunchPreset(gpr-2) = (%v, %v), want (true, nil)", deleted, err)
	}
	deleted, err = s.DeleteGlobalLaunchPreset(ctx, "gpr-2")
	if err != nil || deleted {
		t.Fatalf("DeleteGlobalLaunchPreset(gpr-2) second = (%v, %v), want (false, nil)", deleted, err)
	}

	// Close and reopen to verify durable reload in display order.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = nil

	reopened, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	snap, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var gotPanelIDs []string
	for _, row := range snap.GlobalPanels {
		gotPanelIDs = append(gotPanelIDs, row.PanelID)
	}
	if want := []string{"gp-2", "gp-1"}; !reflect.DeepEqual(gotPanelIDs, want) {
		t.Fatalf("reloaded panel order = %v, want %v", gotPanelIDs, want)
	}
	var m2 map[string]any
	if err := json.Unmarshal(snap.GlobalPanels[0].Body, &m2); err != nil {
		t.Fatal(err)
	}
	if m2["custom_badge"] != "gold" || m2["title"] != "Notes v2" {
		t.Fatalf("panel gp-2 body = %v, want preserved custom_badge and updated title", m2)
	}
	var m1 map[string]any
	if err := json.Unmarshal(snap.GlobalPanels[1].Body, &m1); err != nil {
		t.Fatal(err)
	}
	ext, _ := m1["future_ext"].(map[string]any)
	if ext == nil || ext["pin"] != true {
		t.Fatalf("panel gp-1 lost future_ext: %v", m1)
	}

	if len(snap.GlobalLaunchPresets) != 1 || snap.GlobalLaunchPresets[0].PresetID != "gpr-1" {
		t.Fatalf("reloaded presets = %+v, want [gpr-1]", snap.GlobalLaunchPresets)
	}
	var pm1 map[string]any
	if err := json.Unmarshal(snap.GlobalLaunchPresets[0].Body, &pm1); err != nil {
		t.Fatal(err)
	}
	if pm1["future_icon"] != "bolt" {
		t.Fatalf("preset gpr-1 lost future_icon: %v", pm1)
	}
}

func TestGlobalPanelsT0DowngradeUpgradeRoundTrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// Step 1: Create a schema-1 database and drop the two new tables to simulate
	// an existing older schema-1 database before upgrade.
	s := openCutoverStore(t, dir)
	if _, err := s.AddGlobalMemo(ctx, GlobalMemo{
		ID:   "m-keep",
		Body: json.RawMessage(`{"id":"m-keep","text":"existing memo"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(dir, DBName)
	rawDB, err := sql.Open("sqlite", sqliteURI(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`DROP TABLE global_panels; DROP TABLE global_launch_presets;`); err != nil {
		_ = rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	// Step 2: Open with the new binary — additive tables appear cleanly, schema_version stays 1.
	upgraded, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("upgrade from pre-global-panels schema-1 failed: %v", err)
	}
	if err := upgraded.AddGlobalPanel(ctx, "gp-a", "scratchpad", "", []byte(`{"id":"gp-a","kind":"scratchpad","title":"A","data":{"text":"keep"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := upgraded.AddGlobalLaunchPreset(ctx, "gpr-a", "folder", []byte(`{"id":"gpr-a","kind":"folder","label":"Root","data":{"root":"/tmp","dir":""}}`)); err != nil {
		t.Fatal(err)
	}
	if err := upgraded.Close(); err != nil {
		t.Fatal(err)
	}

	// Step 3: Simulate an older schema-1 binary checking schema_version and writing global_memos
	// without knowing about global_panels or global_launch_presets.
	oldDB, err := sql.Open("sqlite", sqliteURI(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	var ver string
	if err := oldDB.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&ver); err != nil {
		_ = oldDB.Close()
		t.Fatal(err)
	}
	if ver != "1" {
		_ = oldDB.Close()
		t.Fatalf("schema_version = %q, want \"1\"", ver)
	}
	if _, err := oldDB.Exec(`INSERT INTO global_memos(position, memo_id, source_workspace, body_json) VALUES(-1, 'm-old', '', '{"id":"m-old","text":"from old binary"}')`); err != nil {
		_ = oldDB.Close()
		t.Fatal(err)
	}
	if err := oldDB.Close(); err != nil {
		t.Fatal(err)
	}

	// Step 4: Reopen with the new binary — both old writes and new tables survive intact.
	reopened, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	snap, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.GlobalMemos) != 2 {
		t.Fatalf("GlobalMemos = %d, want 2", len(snap.GlobalMemos))
	}
	if len(snap.GlobalPanels) != 1 || snap.GlobalPanels[0].PanelID != "gp-a" {
		t.Fatalf("GlobalPanels after old-binary round-trip = %+v, want [gp-a]", snap.GlobalPanels)
	}
	if len(snap.GlobalLaunchPresets) != 1 || snap.GlobalLaunchPresets[0].PresetID != "gpr-a" {
		t.Fatalf("GlobalLaunchPresets after old-binary round-trip = %+v, want [gpr-a]", snap.GlobalLaunchPresets)
	}
}
