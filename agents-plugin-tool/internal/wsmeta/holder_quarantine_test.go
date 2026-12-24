package wsmeta

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// holderQuarantineStrictTimestamps mirrors the dashboard cutover's strict
// record check: closed_at/handed_off_at must be empty or RFC3339.
func holderQuarantineStrictTimestamps(id string, raw []byte) string {
	var shape holderRecordShape
	if err := json.Unmarshal(raw, &shape); err != nil {
		return "malformed"
	}
	for _, v := range []string{shape.ClosedAt, shape.HandedOffAt} {
		if v == "" {
			continue
		}
		if _, err := time.Parse(time.RFC3339, v); err != nil {
			return "invalid_record_timestamp"
		}
	}
	return ""
}

func holderQuarantineBatch(dir string) *wsquarantine.Batch {
	return wsquarantine.NewBatch(dir, "holder-quarantine-test", func() time.Time {
		return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	})
}

func holderQuarantineQueryOne(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	var out string
	if err := s.db.QueryRowContext(context.Background(), query, args...).Scan(&out); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return out
}

func holderQuarantineQueryCount(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return n
}

// A common projection the strict dashboard check rejects (invalid
// timestamp) retires alone in the single pass: the healthy durable record
// shadowing it and the healthy session_index display row both survive.
func TestHolderQuarantineStrictValidatorPreservesHealthyDurableAndIndex(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()

	badCommon := holderPreflightLegacyJSON(t, "alpha", map[string]any{
		"holder_id": "h-common", "closed_at": "not-a-timestamp",
	})
	if err := s.PutRecord(ctx, "alpha", "gen1", []byte(badCommon)); err != nil {
		t.Fatal(err)
	}
	goodDurable := holderPreflightLegacyJSON(t, "alpha", map[string]any{
		"backend": "codex", "holder_id": "h-durable", "closed_at": "2026-12-01T00:00:01Z",
	})
	if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: "alpha", Backend: "codex", JSON: json.RawMessage(goodDurable)}); err != nil {
		t.Fatal(err)
	}
	holderCandidateIndexRow(t, s, "alpha", holderCandidateRegJSON(t, "alpha", map[string]any{"ended_at": "2026-12-01T00:00:01Z"}))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	batch := holderQuarantineBatch(dir)
	if err := QuarantineHolderCutoverRecordsWithValidator(ctx, dir, batch, holderQuarantineStrictTimestamps); err != nil {
		t.Fatal(err)
	}

	s = openTest(t, dir, testOpts())
	defer func() { _ = s.Close() }()
	if got := holderQuarantineQueryOne(t, s, `SELECT record_json FROM durable_agent_records WHERE reply_id = 'alpha'`); got != goodDurable {
		t.Fatalf("healthy durable row = %q, want preserved %q", got, goodDurable)
	}
	if n := holderQuarantineQueryCount(t, s, `SELECT count(*) FROM agent_records WHERE reply_id = 'alpha'`); n != 0 {
		t.Fatalf("strict-bad common rows = %d, want 0 (retired alone)", n)
	}
	if n := holderQuarantineQueryCount(t, s, `SELECT count(*) FROM session_index WHERE reply_id = 'alpha'`); n != 1 {
		t.Fatalf("healthy session_index rows = %d, want 1 (display row preserved)", n)
	}
	found := false
	for _, e := range batch.Entries() {
		if e.Table == holderQuarantineTableCommon && e.Rows == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("batch entries = %+v, want preserved agent_records raw rows", batch.Entries())
	}
}

// Regression: a row replaced with healthy bytes after collection (stale
// preserved payload) must not be deleted by the retirement transaction.
// The tx recheck rolls back and the new row survives for reclassification.
func TestHolderQuarantineStaleRowReplacementKeepsNewRow(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()

	bad := holderPreflightLegacyJSON(t, "alpha", map[string]any{"closed_at": "not-a-timestamp"})
	if err := s.PutRecord(ctx, "alpha", "gen1", []byte(bad)); err != nil {
		t.Fatal(err)
	}
	// A delta overlay so the count/byte recheck covers more than the base.
	if err := s.PatchRecord(ctx, "alpha", map[string]json.RawMessage{"holder_id": json.RawMessage(`"h-patched"`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	entries, err := collectHolderQuarantineEntries(ctx, dir, holderQuarantineStrictTimestamps)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !entries[0].deleteCommon {
		t.Fatalf("entries = %+v, want one deleteCommon entry", entries)
	}
	if len(entries[0].rowsByTable[holderQuarantineTableCommon]) != 1 || len(entries[0].rowsByTable[holderQuarantineTableDeltas]) != 1 {
		t.Fatalf("preserved rows = %v, want common+delta snapshots", entries[0].rowsByTable)
	}

	// Replace the preserved evidence with healthy new bytes before retire.
	healthy := holderPreflightLegacyJSON(t, "alpha", map[string]any{
		"holder_id": "h-healthy", "closed_at": "2026-12-01T00:00:01Z",
	})
	s = openTest(t, dir, testOpts())
	holderPreflightExec(t, s, `UPDATE agent_records SET snapshot_json = ?, next_delta = 1 WHERE reply_id = 'alpha'`, healthy)
	holderPreflightExec(t, s, `DELETE FROM agent_record_deltas WHERE reply_id = 'alpha'`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	batch := holderQuarantineBatch(dir)
	err = retireHolderQuarantineEntries(ctx, dir, batch, entries)
	if err == nil || !strings.Contains(err.Error(), "preserved rows changed") {
		t.Fatalf("retire err = %v, want preserved-rows-changed refusal", err)
	}

	s = openTest(t, dir, testOpts())
	defer func() { _ = s.Close() }()
	if got := holderQuarantineQueryOne(t, s, `SELECT snapshot_json FROM agent_records WHERE reply_id = 'alpha'`); got != healthy {
		t.Fatalf("replaced row = %q, want healthy replacement preserved %q", got, healthy)
	}
	// A rerun reclassifies the healthy replacement as valid: no entry.
	entries, err = collectHolderQuarantineEntries(ctx, dir, holderQuarantineStrictTimestamps)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("rerun entries = %+v, want none for healthy replacement", entries)
	}
}

// When common and legacy projections are both individually valid but
// disagree and no durable record decides the entry, precedence determines
// the common projection as the effective source: only the disagreeing
// legacy shadow moves, the healthy common projection survives.
func TestHolderQuarantineAmbiguousProjectionsKeepDeterminedSource(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()
	common := holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-common"})
	if err := s.PutRecord(ctx, "alpha", "gen1", []byte(common)); err != nil {
		t.Fatal(err)
	}
	holderPreflightExec(t, s, `UPDATE meta SET value = 'staging' WHERE key = 'import_state'`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	legacy := holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-legacy"})
	holderPreflightWriteLegacy(t, dir, "alpha", legacy)

	batch := holderQuarantineBatch(dir)
	if err := QuarantineHolderCutoverRecordsWithValidator(ctx, dir, batch, holderQuarantineStrictTimestamps); err != nil {
		t.Fatal(err)
	}

	s = openTest(t, dir, testOpts())
	defer func() { _ = s.Close() }()
	if got := holderQuarantineQueryOne(t, s, `SELECT snapshot_json FROM agent_records WHERE reply_id = 'alpha'`); got != common {
		t.Fatalf("determined common projection = %q, want preserved %q", got, common)
	}
	if _, err := os.Stat(filepath.Join(dir, sessionsDirName, "alpha", "agent.json")); !os.IsNotExist(err) {
		t.Fatalf("legacy shadow agent.json err = %v, want moved to quarantine", err)
	}
}
