package wsmeta_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func openMiniMeta(t *testing.T, dir string) *wsmeta.Store {
	t.Helper()
	s, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	return s
}
func miniSnapshot(t *testing.T, s *wsmeta.Store) *wsmeta.Snapshot {
	t.Helper()
	snap, err := s.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}
func TestMiniAssistantCRUDSnapshotUniqueAndDeleteSession(t *testing.T) {
	ctx := context.Background()
	s := openMiniMeta(t, filepath.Join(t.TempDir(), "dashboard"))
	rec := wsmeta.MiniAssistantRecord{LeadReplyID: "leada", ExplicitHarness: "claude", ExplicitProvider: "p", ExplicitModel: "m", ExplicitEffort: "low", UpdatedAt: 42}
	if err := s.PutMiniAssistant(ctx, rec); err != nil {
		t.Fatal(err)
	}
	other := wsmeta.MiniAssistantRecord{LeadReplyID: "leadb"}
	if err := s.PutMiniAssistant(ctx, other); err != nil {
		t.Fatalf("two uncreated minis: %v", err)
	}
	if got := miniSnapshot(t, s).MiniAssistants[rec.LeadReplyID]; got != rec {
		t.Fatalf("roundtrip: %+v", got)
	}
	rec.MiniReplyID = "minia"
	if err := s.PutMiniAssistant(ctx, rec); err != nil {
		t.Fatal(err)
	}
	other.MiniReplyID = "minia"
	if err := s.PutMiniAssistant(ctx, other); err == nil {
		t.Fatal("duplicate non-empty mini accepted")
	}
	if got := miniSnapshot(t, s).MiniAssistants[other.LeadReplyID]; got.MiniReplyID != "" {
		t.Fatalf("failed write changed row: %+v", got)
	}
	if err := s.DeleteMiniAssistantByMiniID(ctx, "minia"); err != nil {
		t.Fatal(err)
	}
	if len(miniSnapshot(t, s).MiniAssistants) != 1 {
		t.Fatal("delete by mini")
	}
	if err := s.DeleteMiniAssistant(ctx, "leadb"); err != nil {
		t.Fatal(err)
	}
	if len(miniSnapshot(t, s).MiniAssistants) != 0 {
		t.Fatal("delete by lead")
	}
	for _, deleted := range []string{"leada", "minia"} {
		if err := s.PutMiniAssistant(ctx, rec); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteSession(ctx, deleted); err != nil {
			t.Fatal(err)
		}
		if len(miniSnapshot(t, s).MiniAssistants) != 0 {
			t.Fatalf("DeleteSession(%s) retained mini", deleted)
		}
	}
}

func TestMiniAssistantT0OldV1SupportWritesSurviveReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := openMiniMeta(t, dir)
	if err := s.SetSupportLast(ctx, []byte(`{"harness":"claude","future":7}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSupportMapping(ctx, "store", "supportconv"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Build the pre-addition v1 shape, with a completed legacy import and real
	// support rows. Older v1 binaries do not know the additive mini table.
	old, err := sql.Open("sqlite", filepath.Join(dir, wsmeta.DBName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`DROP TABLE mini_assistant_state`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s2.Close() })
	before := miniSnapshot(t, s2)
	if string(before.Support.Last) != `{"harness":"claude","future":7}` || before.Support.Stores["store"] != "supportconv" {
		t.Fatalf("upgrade touched support: %+v", before.Support)
	}
	rec := wsmeta.MiniAssistantRecord{LeadReplyID: "leada", MiniReplyID: "minia", ExplicitHarness: "codex", ExplicitModel: "small", UpdatedAt: 99}
	if err := s2.PutMiniAssistant(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if err := s2.Close(); err != nil {
		t.Fatal(err)
	}
	old, err = sql.Open("sqlite", filepath.Join(dir, wsmeta.DBName))
	if err != nil {
		t.Fatal(err)
	}
	var version string
	if err := old.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != "1" || wsmeta.SchemaVersion != 1 {
		t.Fatalf("schema version %s / %d", version, wsmeta.SchemaVersion)
	}
	// Exact legacy SetSupportLast SQL: it updates only support_state.last_json.
	if _, err := old.Exec(`INSERT INTO support_state(id,last_json) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET last_json=excluded.last_json`, []byte(`{"harness":"agy"}`)); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s3, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s3.Close() })
	after := miniSnapshot(t, s3)
	if after.MiniAssistants["leada"] != rec {
		t.Fatalf("mini lost on downgrade/reopen: %+v", after.MiniAssistants)
	}
	if string(after.Support.Last) != `{"harness":"agy"}` || after.Support.Stores["store"] != "supportconv" {
		t.Fatalf("old writer changes lost: %+v", after.Support)
	}
}
