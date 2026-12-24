package wsdashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsquarantine"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

// The strict dashboard record check folds into the single wsmeta pass: a
// common projection with an invalid timestamp retires alone while the
// healthy durable record behind it and its healthy session_index display
// row survive, and the record then plans clean.
func TestHolderCutoverRecordsPlanQuarantineStrictShadow(t *testing.T) {
	ctx := context.Background()
	ended := "2026-12-01T00:00:01Z"
	badCommon := holderCutoverRecordJSON(t, "alpha", map[string]any{
		"holder_id": "h-common", "closed_at": "not-a-timestamp",
	})
	reg := holderCutoverRegJSON(t, "alpha", map[string]any{"ended_at": ended})
	dir := seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
		{id: "alpha", record: badCommon, reg: reg},
	})
	holderCutoverWriteSession(t, dir, "alpha", "", reg)

	goodDurable := holderCutoverRecordJSON(t, "alpha", map[string]any{
		"holder_id": "", "closed_at": ended,
	})
	store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutDurableAgentRecord(ctx, wsmeta.DurableAgentRecord{
		ReplyID: "alpha", Backend: "claude", JSON: json.RawMessage(goodDurable),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	batch := wsquarantine.NewBatch(dir, "holder-records-test", func() time.Time {
		return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	})
	if err := quarantineCutoverRecords(ctx, dir, batch); err != nil {
		t.Fatal(err)
	}

	plan, err := planHolderCutoverRecords(ctx, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.agentIDs) != 0 || len(plan.repairs) != 0 {
		t.Fatalf("plan after quarantine = %+v, want settled empty plan", plan)
	}

	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, wsmeta.DBName)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var durable, common, index int
	for _, q := range []struct {
		query string
		dest  *int
	}{
		{`SELECT count(*) FROM durable_agent_records WHERE reply_id = 'alpha'`, &durable},
		{`SELECT count(*) FROM agent_records WHERE reply_id = 'alpha'`, &common},
		{`SELECT count(*) FROM session_index WHERE reply_id = 'alpha'`, &index},
	} {
		if err := db.QueryRowContext(ctx, q.query).Scan(q.dest); err != nil {
			t.Fatal(err)
		}
	}
	if durable != 1 || common != 0 || index != 1 {
		t.Fatalf("rows durable=%d common=%d index=%d, want 1/0/1 (healthy shadow + display row preserved)", durable, common, index)
	}
	found := false
	for _, e := range batch.Entries() {
		if e.Table == "agent_records" && e.Rows == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("batch entries = %+v, want preserved agent_records raw rows", batch.Entries())
	}
}
