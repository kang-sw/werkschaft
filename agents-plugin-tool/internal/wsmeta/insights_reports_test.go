package wsmeta

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestInsightsReportPriorSchemaWriteAndReopen(t *testing.T) {
	if SchemaVersion != 1 {
		t.Fatal("report index added schema boundary")
	}
	current := schema
	prior := []string{}
	for _, stmt := range schema {
		if stmt != insightsReportSchema {
			prior = append(prior, stmt)
		}
	}
	if len(current)-len(prior) != 1 {
		t.Fatal("fixture must remove only report index")
	}
	defer func() { schema = current }()
	at := time.Now().UnixMilli()
	dir := t.TempDir()
	ctx := context.Background()
	open := func() *Store {
		t.Helper()
		s, err := Open(dir, Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	schema = prior
	s := open()
	if err := s.RecordHarnessTokenUsage(ctx, at, "codex", "account", "model", 1, 0, 0, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	schema = current
	s = open()
	row := InsightsReport{ID: "report", LLM: true, Harness: "codex", Model: "reported-model", Tokens: &InsightsReportTokens{Input: 123, Output: 45, CacheRead: 67, CacheWrite: 8}, SchemaVersion: 2, Persona: "persona", Teaser: "teaser", Title: "title", ScopeLabel: "scope", WorkspaceKeys: []string{"/workspace"}, Metrics: []InsightsReportTile{{MetricKey: "metrics.sessions", Value: "3"}}, CSP: "default-src 'none'"}
	if err := s.InsertInsightsReport(ctx, row); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	schema = prior
	s = open()
	if err := s.RecordHarnessTokenUsage(ctx, at, "codex", "account", "model", 2, 0, 0, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	schema = current
	s = open()
	rows, err := s.LoadInsightsReports(ctx)
	if err != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], row) {
		t.Fatalf("report lost: %+v %v", rows, err)
	}
	usage, err := s.LoadHarnessTokenUsage(ctx, 0)
	if err != nil || len(usage) != 1 || usage[0].InputTokens != 3 {
		t.Fatalf("old writes lost: %+v %v", usage, err)
	}
	if err = s.DeleteInsightsReport(ctx, "report"); err != nil {
		t.Fatal(err)
	}
	rows, err = s.LoadInsightsReports(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatalf("deleted row retained: %+v %v", rows, err)
	}
}
