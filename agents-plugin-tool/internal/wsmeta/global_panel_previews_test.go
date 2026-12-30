package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestGlobalPanelsOutsideAtomicPrivateMapping(t *testing.T) {
	ctx := context.Background()
	dir := wstestutil.CanonicalTempDir(t)
	s := openCutoverStore(t, dir)
	t.Cleanup(func() { _ = s.Close() })
	body := []byte(`{"id":"op-panel","kind":"preview_outside","title":"Outside preview","source_workspace":"","data":{"ref":"op-0123456789abcdef01234567","line":12},"future":{"keep":[1,true]}}`)
	private := OutsidePreview{Ref: "op-0123456789abcdef01234567", Path: "/private-fixture/report.md", Title: "Private report"}
	if err := s.AddOutsidePreviewPanel(ctx, "op-panel", body, private); err != nil {
		t.Fatal(err)
	}
	before, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mappings, err := s.LoadOutsidePreviews(ctx)
	if err != nil || !reflect.DeepEqual(mappings, map[string]OutsidePreview{"op-panel": private}) {
		t.Fatalf("private mappings = %+v, %v", mappings, err)
	}
	for name, tc := range map[string]struct {
		id string
		p  OutsidePreview
	}{
		"duplicate panel": {"op-panel", OutsidePreview{Ref: "op-fedcba9876543210fedcba98", Path: "/other", Title: "Other"}},
		"duplicate ref":   {"op-other", private},
		"empty ref":       {"op-other", OutsidePreview{Path: "/other"}},
		"empty path":      {"op-other", OutsidePreview{Ref: "op-fedcba9876543210fedcba98"}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := s.AddOutsidePreviewPanel(ctx, tc.id, body, tc.p); err == nil {
				t.Fatal("invalid or duplicate add succeeded")
			}
			after, err := s.Load(ctx)
			if err != nil || !reflect.DeepEqual(before.GlobalPanels, after.GlobalPanels) {
				t.Fatalf("failed add changed public rows: %+v, %v", after, err)
			}
			got, err := s.LoadOutsidePreviews(ctx)
			if err != nil || !reflect.DeepEqual(mappings, got) {
				t.Fatalf("failed add changed private rows: %+v, %v", got, err)
			}
		})
	}
	if len(before.GlobalPanels) != 1 || before.GlobalPanels[0].SourceWorkspace != "" {
		t.Fatalf("public rows = %+v", before.GlobalPanels)
	}
	var got, want any
	if err := json.Unmarshal(before.GlobalPanels[0].Body, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("public body changed: %s", before.GlobalPanels[0].Body)
	}
	if deleted, err := s.DeleteGlobalPanel(ctx, "op-panel"); err != nil || !deleted {
		t.Fatalf("delete = %v, %v", deleted, err)
	}
	gotMappings, err := s.LoadOutsidePreviews(ctx)
	if err != nil || len(gotMappings) != 0 {
		t.Fatalf("current deletion retained mapping: %+v, %v", gotMappings, err)
	}
}

// This simulates v0.57.1's generic body_json reader/writer and panel-only
// DELETE. It deliberately never calls the new mapping-aware deletion API.
func TestGlobalPanelsOutsideLegacyRewriteRecoveryAndOrphanSweep(t *testing.T) {
	ctx := context.Background()
	dir := wstestutil.CanonicalTempDir(t)
	s := openCutoverStore(t, dir)
	t.Cleanup(func() { _ = s.Close() })
	private := OutsidePreview{Ref: "op-0123456789abcdef01234567", Path: "/private-fixture/report.md", Title: "Private report"}
	body := []byte(`{"id":"op-keep","kind":"preview_outside","title":"Outside preview","data":{"ref":"op-0123456789abcdef01234567","line":9},"future":{"nested":[1,true,"keep"]}}`)
	if err := s.AddOutsidePreviewPanel(ctx, "op-keep", body, private); err != nil {
		t.Fatal(err)
	}
	gone := OutsidePreview{Ref: "op-fedcba9876543210fedcba98", Path: "/private-fixture/deleted.md"}
	if err := s.AddOutsidePreviewPanel(ctx, "op-gone", []byte(`{"id":"op-gone","kind":"preview_outside","data":{"ref":"op-fedcba9876543210fedcba98"}}`), gone); err != nil {
		t.Fatal(err)
	}
	future := []byte(`{"id":"gp-future","kind":"future_widget","future_top":{"keep":true},"data":{"unknown":[1,2]}}`)
	if err := s.AddGlobalPanel(ctx, "gp-future", "future_widget", "", future); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite", sqliteURI(s.path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = old.Close() })
	var version string
	if err := old.QueryRow("SELECT value FROM meta WHERE key = 'schema_version'").Scan(&version); err != nil || version != "1" || SchemaVersion != 1 {
		t.Fatalf("schema = %q, %v", version, err)
	}
	var raw []byte
	if err := old.QueryRow("SELECT body_json FROM global_panels WHERE panel_id = 'op-keep'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	reencoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec("UPDATE global_panels SET body_json = ? WHERE panel_id = 'op-keep'", reencoded); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec("DELETE FROM global_panels WHERE panel_id = 'op-gone'"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := old.QueryRow("SELECT COUNT(*) FROM global_panel_previews").Scan(&count); err != nil || count != 2 {
		t.Fatalf("legacy writer touched mappings: count=%d, %v", count, err)
	}
	if _, err := old.Exec(`INSERT INTO global_panels(position,panel_id,kind,source_workspace,body_json) VALUES(3,'gp-old','scratchpad','', '{"id":"gp-old","kind":"scratchpad","data":{"text":"old writer"}}')`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	mappings, err := s.LoadOutsidePreviews(ctx)
	if err != nil || !reflect.DeepEqual(mappings, map[string]OutsidePreview{"op-keep": private}) {
		t.Fatalf("re-upgrade mappings = %+v, %v", mappings, err)
	}
	if err := s.read(ctx, func(q querier) error {
		return q.QueryRowContext(driverCtx(ctx), "SELECT COUNT(*) FROM global_panel_previews").Scan(&count)
	}); err != nil || count != 1 {
		t.Fatalf("orphan sweep left %d mappings, %v", count, err)
	}
	snap, err := s.Load(ctx)
	if err != nil || len(snap.GlobalPanels) != 3 {
		t.Fatalf("re-upgrade public rows = %+v, %v", snap, err)
	}
	for _, row := range snap.GlobalPanels {
		if row.PanelID == "gp-old" {
			continue
		}
		expected := body
		if row.PanelID == "gp-future" {
			expected = future
		}
		var a, b any
		if err := json.Unmarshal(row.Body, &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(expected, &b); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("legacy rewrite lost semantic fields for %s: %s", row.PanelID, row.Body)
		}
	}
}
