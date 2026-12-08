package wsmeta

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
)

func insightsRing() []wslive.RingRecord {
	at := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	entries := []wslive.RingEntry{
		{Kind: wslive.RingUser, Text: "hello"},
		{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 3, Failed: 1, Tools: []wslive.ToolTally{{Name: "exec.run", Calls: 3}}, Batches: []wslive.ToolBatch{{Names: []string{"exec.run"}, Calls: 3, Failed: 1}}}},
		{Kind: wslive.RingReply, Text: "non-clean: 2 critical/important: report.md"},
		{Kind: wslive.RingTurn, DurationMs: 4000},
	}
	out := make([]wslive.RingRecord, len(entries))
	for i, e := range entries {
		out[i] = wslive.RingRecord{RingEntry: e, Name: fmt.Sprintf("%08d.json", i), At: at.Add(time.Duration(i) * time.Second)}
	}
	return out
}

func TestInsightsDeltaAtomicResumeAndNoop(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	commits := 0
	fail := false
	open := func() *Store {
		t.Helper()
		s, err := Open(dir, Options{CheckpointIdle: -1, Observe: func(stage string) {
			if stage == "before-commit" {
				commits++
			}
		}, Fault: func(stage string) error {
			if fail && stage == "before-commit" {
				return errors.New("rollback")
			}
			return nil
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := open()
	baseCommits := commits
	info := wsinsights.Session{ID: "child", Workspace: "/repo", Harness: "codex", Role: "worker", IsChild: true}
	r := insightsRing()
	a := wsinsights.New(wsinsights.State{})
	write := func(b wsinsights.Batch) error { return s.ApplyInsights(ctx, b) }
	// Persist with the candidate reply still open; the turn arrives after restart.
	a.Ingest(info, r[:3])
	if err := a.Flush(write); err != nil {
		t.Fatal(err)
	}
	if commits-baseCommits != 1 {
		t.Fatalf("one batch commits=%d", commits-baseCommits)
	}
	if err := a.Flush(write); err != nil {
		t.Fatal(err)
	}
	if commits-baseCommits != 1 {
		t.Fatal("unchanged flush committed")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	state, err := s.LoadInsights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a = wsinsights.New(state)
	if n := a.Ingest(info, r); n != 1 {
		t.Fatalf("resume ingested=%d want=1", n)
	}
	fail = true
	if err := a.Flush(write); err == nil {
		t.Fatal("expected rollback")
	}
	state, err = s.LoadInsights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Cursors[0].Name != r[2].Name || state.Buckets[0].ReviewNeedsFix != 0 {
		t.Fatalf("partial cursor transaction: %+v", state)
	}
	fail = false
	if err := a.Flush(write); err != nil {
		t.Fatal(err)
	}
	state, err = s.LoadInsights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	whole := wsinsights.New(wsinsights.State{})
	whole.Ingest(info, r)
	restored := wsinsights.New(state)
	if !reflect.DeepEqual(restored.Buckets(wsinsights.Filter{}), whole.Buckets(wsinsights.Filter{})) || !reflect.DeepEqual(restored.Tools(wsinsights.Filter{}), whole.Tools(wsinsights.Filter{})) {
		t.Fatalf("delta restore=%+v", state)
	}
	if n := restored.Ingest(info, r); n != 0 {
		t.Fatal("restart double counted")
	}
	before := commits
	_ = s.ApplyInsights(ctx, wsinsights.Batch{})
	if commits != before {
		t.Fatal("empty direct write committed")
	}
	cut := wsinsights.FloorDay(r[0].At.Add(24 * time.Hour).UnixMilli())
	if n := restored.Prune(cut); n != 2 {
		t.Fatalf("pruned=%d", n)
	}
	if err := restored.Flush(write); err != nil {
		t.Fatal(err)
	}
	state, err = s.LoadInsights(ctx)
	if err != nil || len(state.Buckets) != 0 || len(state.Tools) != 0 || len(state.Cursors) != 1 {
		t.Fatalf("prune=%+v %v", state, err)
	}
}

// The old side uses the unchanged schema-1 Open/usage reader/writer with only
// the five insights tables removed from schema. This exercises old -> new -> old
// write -> new reopen, rather than two new implementations talking together.
func TestInsightsPriorSchemaWriterPreservesRowsAndCursor(t *testing.T) {
	if SchemaVersion != 1 {
		t.Fatal("insights introduced a schema boundary")
	}
	current := schema
	prior := []string{}
	for _, stmt := range current {
		if !strings.HasPrefix(stmt, "CREATE TABLE IF NOT EXISTS insights_") {
			prior = append(prior, stmt)
		}
	}
	if len(current)-len(prior) != 5 {
		t.Fatal("fixture must remove exactly the five insights tables")
	}
	defer func() { schema = current }()
	ctx := context.Background()
	dir := t.TempDir()
	at := insightsRing()[0].At.UnixMilli()
	open := func() *Store {
		t.Helper()
		s, err := Open(dir, Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	add := func(s *Store, n int64) {
		t.Helper()
		if err := s.RecordHarnessTokenUsage(ctx, at, "codex", "default", "gpt-5", n, 0, 0, 0, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	schema = prior
	s := open()
	add(s, 5)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	schema = current
	s = open()
	a := wsinsights.New(wsinsights.State{})
	info := wsinsights.Session{ID: "child", Role: "worker", IsChild: true}
	r := insightsRing()
	a.Ingest(info, r[:3])
	a.SetWatermark(wsinsights.RingWatermark{SessionID: "child", Fingerprint: "prior-preserved", CursorName: r[2].Name, CursorEntries: 3, UpdatedAt: at})
	if err := a.Flush(func(b wsinsights.Batch) error { return s.ApplyInsights(ctx, b) }); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	schema = prior
	s = open()
	rows, err := s.LoadHarnessTokenUsage(ctx, 0)
	if err != nil || len(rows) != 1 || rows[0].InputTokens != 5 {
		t.Fatalf("old read=%+v %v", rows, err)
	}
	add(s, 7)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	schema = current
	s = open()
	state, err := s.LoadInsights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Watermarks) != 1 || state.Watermarks[0].Fingerprint != "prior-preserved" {
		t.Fatalf("old writer lost watermark: %+v", state.Watermarks)
	}
	a = wsinsights.New(state)
	if n := a.Ingest(info, r); n != 1 {
		t.Fatalf("old writer destroyed cursor: n=%d state=%+v", n, state)
	}
	if got := a.Buckets(wsinsights.Filter{}); len(got) != 1 || got[0].ReviewNeedsFix != 1 || got[0].Sessions != 1 || got[0].ToolCalls != 3 {
		t.Fatalf("reopen=%+v", got)
	}
	rows, err = s.LoadHarnessTokenUsage(ctx, 0)
	if err != nil || len(rows) != 1 || rows[0].InputTokens != 12 {
		t.Fatalf("legacy writes lost=%+v %v", rows, err)
	}
	var version string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&version); err != nil || version != "1" {
		t.Fatalf("schema=%s %v", version, err)
	}
}

func TestInsightsWatermarkAtomicRollbackDeleteAndNoop(t *testing.T) {
	ctx := context.Background()
	fail := false
	commits := 0
	s, err := Open(t.TempDir(), Options{CheckpointIdle: -1, Observe: func(stage string) {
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
	defer s.Close()
	if _, err := s.Cutover(ctx, CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	a := wsinsights.New(wsinsights.State{})
	a.Ingest(wsinsights.Session{ID: "s"}, insightsRing())
	wm := wsinsights.RingWatermark{SessionID: "s", Fingerprint: "first", CursorName: "x", CursorEntries: 4, UpdatedAt: 123}
	a.SetWatermark(wm)
	write := func(b wsinsights.Batch) error { return s.ApplyInsights(ctx, b) }
	if err := a.Flush(write); err != nil {
		t.Fatal(err)
	}
	base := commits
	if err := a.Flush(write); err != nil {
		t.Fatal(err)
	}
	if commits != base {
		t.Fatal("empty batch committed")
	}
	wm.Fingerprint = "second"
	a.SetWatermark(wm)
	fail = true
	if err := a.Flush(write); err == nil {
		t.Fatal("expected rollback")
	}
	state, err := s.LoadInsights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Watermarks) != 1 || state.Watermarks[0].Fingerprint != "first" {
		t.Fatalf("rollback=%+v", state.Watermarks)
	}
	fail = false
	if err := a.Flush(write); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	state, err = s.LoadInsights(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Watermarks) != 0 || len(state.Cursors) != 1 || len(state.Buckets) == 0 {
		t.Fatalf("delete destroyed aggregate history: %+v", state)
	}
	a.SetWatermark(wm)
	if err := a.Flush(write); err != nil {
		t.Fatal(err)
	}
	a.DeleteWatermark("s")
	if err := a.Flush(write); err != nil {
		t.Fatal(err)
	}
	state, err = s.LoadInsights(ctx)
	if err != nil || len(state.Watermarks) != 0 {
		t.Fatalf("invalidation=%+v %v", state, err)
	}
}
