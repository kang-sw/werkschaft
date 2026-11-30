package wsmeta

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"
)

func wsHash(ws string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(ws)))
}

func TestGlobalMemosSchemaVersionAndOneTimeIdempotentMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Cutover(ctx, CutoverOptions{}); err != nil {
		t.Fatal(err)
	}

	// Seed two separate workspaces with per-workspace memos, one shared memo_id
	// to exercise deduplication and unknown JSON field preservation.
	if _, err := s.AddMemo(ctx, wsHash("/repo/a"), "/repo/a", Memo{ID: "m1", Body: json.RawMessage(`{"id":"m1","text":"alpha","color":"gold"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMemo(ctx, wsHash("/repo/a"), "/repo/a", Memo{ID: "shared", Body: json.RawMessage(`{"id":"shared","text":"shared from a","tag":"keep"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMemo(ctx, wsHash("/repo/b"), "/repo/b", Memo{ID: "shared", Body: json.RawMessage(`{"id":"shared","text":"duplicate ignored"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMemo(ctx, wsHash("/repo/b"), "/repo/b", Memo{ID: "m2", Body: json.RawMessage(`{"id":"m2","text":"beta"}`)}); err != nil {
		t.Fatal(err)
	}

	snap0, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1", SchemaVersion)
	}
	if snap0.GlobalMemosMigrated {
		t.Fatal("GlobalMemosMigrated should be false before first migration")
	}

	migratedRows, ran, err := s.MigrateGlobalMemos(ctx, 1700000000000)
	if err != nil {
		t.Fatal(err)
	}
	if !ran {
		t.Fatal("first MigrateGlobalMemos should report ran=true")
	}
	if len(migratedRows) != 3 {
		t.Fatalf("migrated rows = %d (%+v), want 3 deduplicated rows", len(migratedRows), migratedRows)
	}

	// Verify unknown fields and source_workspace preservation, plus untouched legacy tables.
	snap1, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snap1.GlobalMemosMigrated {
		t.Fatal("GlobalMemosMigrated should be true after migration")
	}
	if len(snap1.Memos) != 2 {
		t.Fatalf("legacy memos tables must remain untouched, got %d docs", len(snap1.Memos))
	}
	var foundShared, foundBeta bool
	for _, gm := range snap1.GlobalMemos {
		var body map[string]any
		if err := json.Unmarshal(gm.Body, &body); err != nil {
			t.Fatal(err)
		}
		if gm.ID == "shared" {
			foundShared = true
			if body["text"] != "shared from a" || body["tag"] != "keep" || body["source_workspace"] != "/repo/a" {
				t.Fatalf("shared memo metadata unexpected: %v", body)
			}
		}
		if gm.ID == "m2" {
			foundBeta = true
			if gm.SourceWorkspace != "/repo/b" || body["source_workspace"] != "/repo/b" {
				t.Fatalf("beta memo source_workspace unexpected: row=%q body=%v", gm.SourceWorkspace, body)
			}
		}
	}
	if !foundShared || !foundBeta {
		t.Fatalf("expected migrated memos missing: shared=%v beta=%v", foundShared, foundBeta)
	}

	// Add, update, and delete via global WAL operations, then verify 2nd migration
	// is a no-op and never resurrects deleted legacy memos.
	posAdded, err := s.AddGlobalMemo(ctx, GlobalMemo{
		ID:              "m3",
		SourceWorkspace: "",
		Body:            json.RawMessage(`{"id":"m3","text":"newest"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateGlobalMemo(ctx, posAdded, GlobalMemo{
		ID:   "m3",
		Body: json.RawMessage(`{"id":"m3","text":"newest edited"}`),
	}); err != nil {
		t.Fatal(err)
	}
	for _, gm := range snap1.GlobalMemos {
		if gm.ID == "m1" {
			if err := s.DeleteGlobalMemo(ctx, gm.Position); err != nil {
				t.Fatal(err)
			}
		}
	}

	if _, ran2, err := s.MigrateGlobalMemos(ctx, 1700000001000); err != nil || ran2 {
		t.Fatalf("second MigrateGlobalMemos = (ran=%v, err=%v), want (false, nil)", ran2, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	snap2, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !snap2.GlobalMemosMigrated {
		t.Fatal("marker lost across reopen")
	}
	if len(snap2.GlobalMemos) != 3 {
		t.Fatalf("reopened global memos = %d, want 3 (m3, shared, m2; deleted m1 must stay deleted)", len(snap2.GlobalMemos))
	}
	if snap2.GlobalMemos[0].ID != "m3" {
		t.Fatalf("newest memo should order first, got %q", snap2.GlobalMemos[0].ID)
	}
}
