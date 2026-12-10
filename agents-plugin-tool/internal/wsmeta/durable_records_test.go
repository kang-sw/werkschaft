package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

type agentTransferState struct {
	commonFound bool
	sessionGen  string
	snapshot    []byte
	nextDelta   int64
	deltas      [][]byte
	cursors     map[string]int64

	durableFound bool
	durable      DurableAgentRecord
}

func transferState(t *testing.T, store *Store, replyID string) agentTransferState {
	t.Helper()
	ctx := context.Background()
	state := agentTransferState{cursors: map[string]int64{}}
	err := store.db.QueryRowContext(ctx, `SELECT session_gen, snapshot_json, next_delta FROM agent_records WHERE reply_id = ?`, replyID).
		Scan(&state.sessionGen, &state.snapshot, &state.nextDelta)
	if errors.Is(err, sql.ErrNoRows) {
		state.commonFound = false
	} else if err != nil {
		t.Fatal(err)
	} else {
		state.commonFound = true
	}

	rows, err := store.db.QueryContext(ctx, `SELECT patch_json FROM agent_record_deltas WHERE reply_id = ? ORDER BY seq`, replyID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var delta []byte
		if err := rows.Scan(&delta); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		state.deltas = append(state.deltas, delta)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}

	rows, err = store.db.QueryContext(ctx, `SELECT holder_id, holder_seq FROM agent_holder_cursors WHERE reply_id = ? ORDER BY holder_id`, replyID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var holder string
		var seq int64
		if err := rows.Scan(&holder, &seq); err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		state.cursors[holder] = seq
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}

	var found bool
	state.durable, found, err = store.DurableAgentRecord(ctx, replyID)
	if err != nil {
		t.Fatal(err)
	}
	state.durableFound = found
	return state
}

func assertTransferState(t *testing.T, got, want agentTransferState) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("transfer state changed:\n got: %#v\nwant: %#v", got, want)
	}
}

func insertTransferCursor(t *testing.T, store *Store, replyID, holderID string, seq int64) {
	t.Helper()
	if _, err := store.db.ExecContext(context.Background(), `INSERT INTO agent_holder_cursors(reply_id, holder_id, holder_seq) VALUES (?, ?, ?)`, replyID, holderID, seq); err != nil {
		t.Fatal(err)
	}
}

func TestDurableAgentRecordsSurviveLegacyImportAndReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := openTest(t, dir, Options{})
	rec := DurableAgentRecord{ReplyID: "worker", Backend: "fixture", JSON: json.RawMessage(`{"turn_open":true,"generation":1}`)}
	if err := store.PutDurableAgentRecord(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Commit(ctx, testCommit()); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Record(ctx, rec.ReplyID); err != nil || found {
		t.Fatalf("legacy records include a private record: found %v, error %v", found, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = openTest(t, dir, Options{})
	items, err := store.DurableAgentRecords(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("private records = %v, error %v", items, err)
	}
	if got := items[0]; got.ReplyID != rec.ReplyID || got.Backend != rec.Backend || string(got.JSON) != string(rec.JSON) {
		t.Errorf("record = %+v", got)
	}
	if err := store.DeleteDurableAgentRecord(ctx, rec.ReplyID); err != nil {
		t.Fatal(err)
	}
	if items, err := store.DurableAgentRecords(ctx); err != nil || len(items) != 0 {
		t.Fatalf("after delete: %v, error %v", items, err)
	}
}

func TestDurableAgentRecordKeepsPriorStateOnCommitFailure(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("commit failure")
	var fail bool
	store := openTest(t, t.TempDir(), Options{Fault: func(stage string) error {
		if fail && stage == "before-commit" {
			return failure
		}
		return nil
	}})
	rec := DurableAgentRecord{ReplyID: "worker", Backend: "fixture", JSON: json.RawMessage(`{"turn_open":true}`)}
	if err := store.PutDurableAgentRecord(ctx, rec); err != nil {
		t.Fatal(err)
	}
	fail = true
	rec.JSON = json.RawMessage(`{"turn_open":false}`)
	if err := store.PutDurableAgentRecord(ctx, rec); !errors.Is(err, failure) {
		t.Fatalf("settlement commit error = %v", err)
	}
	items, err := store.DurableAgentRecords(ctx)
	if err != nil || len(items) != 1 || string(items[0].JSON) != `{"turn_open":true}` {
		t.Fatalf("after failed settlement: %v, error %v", items, err)
	}
}

func TestDurableAgentRecordPointLookup(t *testing.T) {
	ctx := context.Background()
	store := openTest(t, t.TempDir(), Options{})
	rec := DurableAgentRecord{ReplyID: "worker", Backend: "fixture", JSON: json.RawMessage(`{"closed":true}`)}
	if err := store.PutDurableAgentRecord(ctx, rec); err != nil {
		t.Fatal(err)
	}
	got, found, err := store.DurableAgentRecord(ctx, rec.ReplyID)
	if err != nil || !found || got.ReplyID != rec.ReplyID || got.Backend != rec.Backend || string(got.JSON) != string(rec.JSON) {
		t.Fatalf("%+v %v %v", got, found, err)
	}
	got, found, err = store.DurableAgentRecord(ctx, "missing")
	if err != nil || found || got.ReplyID != "" || got.Backend != "" || got.JSON != nil {
		t.Fatalf("%+v %v %v", got, found, err)
	}
}

func TestTransferAgentRecordWerkToExternal(t *testing.T) {
	ctx := context.Background()
	store, _ := importedStore(t)
	const replyID = "werktopexternal"

	if err := store.PutDurableAgentRecord(ctx, DurableAgentRecord{
		ReplyID: replyID,
		Backend: "werk-backend",
		JSON:    json.RawMessage(`{"turn":7,"durable":true}`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRecord(ctx, replyID, "old-generation", []byte(`{"reply_id":"werktopexternal","holder_id":"new-holder","holder_seq":1,"status":"old","stale_snapshot":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := store.PatchRecord(ctx, replyID, map[string]json.RawMessage{
		"status":      json.RawMessage(`"delta"`),
		"stale_delta": json.RawMessage(`true`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHolderCursor(ctx, replyID, "new-holder", 8); err != nil {
		t.Fatal(err)
	}
	insertTransferCursor(t, store, replyID, "old-holder", 4)

	common := json.RawMessage(`{"reply_id":"werktopexternal","holder_id":"new-holder","status":"external","fresh":true}`)
	if err := store.TransferAgentRecord(ctx, AgentRecordTransfer{ReplyID: replyID, Common: common}); err != nil {
		t.Fatal(err)
	}

	if _, found, err := store.DurableAgentRecord(ctx, replyID); err != nil || found {
		t.Fatalf("durable record after transfer: found=%v err=%v", found, err)
	}
	rec, found, err := store.Record(ctx, replyID)
	if err != nil || !found {
		t.Fatalf("common record after transfer: found=%v err=%v", found, err)
	}
	if rec.SessionGen != "" || rec.Deltas != 0 || !reflect.DeepEqual(rec.HolderCursors, map[string]uint64{"new-holder": 8}) {
		t.Fatalf("common metadata after transfer: %+v", rec)
	}
	state := transferState(t, store, replyID)
	if got, want := decode(t, state.snapshot), decode(t, common); !reflect.DeepEqual(got, want) {
		t.Fatalf("common snapshot = %#v, want %#v", got, want)
	}
	wantAssembled := decode(t, common)
	wantAssembled["holder_seq"] = float64(8)
	if got := decode(t, rec.JSON); !reflect.DeepEqual(got, wantAssembled) {
		t.Fatalf("assembled common projection = %#v, want %#v", got, wantAssembled)
	}
}

func TestTransferAgentRecordExternalToWerk(t *testing.T) {
	ctx := context.Background()
	store, _ := importedStore(t)
	const replyID = "externaltowerk"

	if err := store.PutRecord(ctx, replyID, "old-generation", []byte(`{"reply_id":"externaltowerk","status":"old"}`)); err != nil {
		t.Fatal(err)
	}
	if err := store.PatchRecord(ctx, replyID, map[string]json.RawMessage{
		"status":      json.RawMessage(`"delta"`),
		"stale_delta": json.RawMessage(`true`),
	}); err != nil {
		t.Fatal(err)
	}
	insertTransferCursor(t, store, replyID, "old-holder", 4)
	insertTransferCursor(t, store, replyID, "new-holder", 8)

	common := json.RawMessage(`{"reply_id":"externaltowerk","status":"werk-projection","history":{"kept":true}}`)
	durable := &DurableAgentRecord{ReplyID: replyID, Backend: "werk-backend", JSON: json.RawMessage(`{"turn":9,"durable":true}`)}
	if err := store.TransferAgentRecord(ctx, AgentRecordTransfer{ReplyID: replyID, Common: common, Durable: durable}); err != nil {
		t.Fatal(err)
	}

	gotDurable, found, err := store.DurableAgentRecord(ctx, replyID)
	if err != nil || !found || gotDurable.Backend != durable.Backend || string(gotDurable.JSON) != string(durable.JSON) {
		t.Fatalf("durable record after transfer: %+v found=%v err=%v", gotDurable, found, err)
	}
	rec, found, err := store.Record(ctx, replyID)
	if err != nil || !found {
		t.Fatalf("common record after transfer: found=%v err=%v", found, err)
	}
	if rec.SessionGen != "" || rec.Deltas != 0 || len(rec.HolderCursors) != 0 {
		t.Fatalf("common metadata after transfer: %+v", rec)
	}
	if got, want := decode(t, rec.JSON), decode(t, common); !reflect.DeepEqual(got, want) {
		t.Fatalf("common projection = %#v, want %#v", got, want)
	}
}

func TestTransferAgentRecordFaultRollsBackBothDirections(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("transfer rollback")

	t.Run("werk to external", func(t *testing.T) {
		fail := false
		store, _ := importedStoreWithOptions(t, Options{Fault: func(stage string) error {
			if fail && stage == "before-commit" {
				return failure
			}
			return nil
		}})
		const replyID = "faultwerkexternal"
		if err := store.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: replyID, Backend: "werk", JSON: json.RawMessage(`{"turn":1}`)}); err != nil {
			t.Fatal(err)
		}
		if err := store.PutRecord(ctx, replyID, "generation", []byte(`{"reply_id":"faultwerkexternal","holder_id":"holder","status":"before"}`)); err != nil {
			t.Fatal(err)
		}
		if err := store.PatchRecord(ctx, replyID, map[string]json.RawMessage{"status": json.RawMessage(`"delta"`)}); err != nil {
			t.Fatal(err)
		}
		insertTransferCursor(t, store, replyID, "holder", 2)
		before := transferState(t, store, replyID)
		fail = true
		err := store.TransferAgentRecord(ctx, AgentRecordTransfer{ReplyID: replyID, Common: json.RawMessage(`{"reply_id":"faultwerkexternal","status":"after"}`)})
		if !errors.Is(err, failure) {
			t.Fatalf("transfer error = %v", err)
		}
		assertTransferState(t, transferState(t, store, replyID), before)
	})

	t.Run("external to werk", func(t *testing.T) {
		fail := false
		store, _ := importedStoreWithOptions(t, Options{Fault: func(stage string) error {
			if fail && stage == "before-commit" {
				return failure
			}
			return nil
		}})
		const replyID = "faultexternaltowerk"
		if err := store.PutRecord(ctx, replyID, "generation", []byte(`{"reply_id":"faultexternaltowerk","status":"before"}`)); err != nil {
			t.Fatal(err)
		}
		if err := store.PatchRecord(ctx, replyID, map[string]json.RawMessage{"status": json.RawMessage(`"delta"`)}); err != nil {
			t.Fatal(err)
		}
		insertTransferCursor(t, store, replyID, "holder", 2)
		before := transferState(t, store, replyID)
		fail = true
		err := store.TransferAgentRecord(ctx, AgentRecordTransfer{
			ReplyID: replyID,
			Common:  json.RawMessage(`{"reply_id":"faultexternaltowerk","status":"after"}`),
			Durable: &DurableAgentRecord{ReplyID: replyID, Backend: "werk", JSON: json.RawMessage(`{"turn":2}`)},
		})
		if !errors.Is(err, failure) {
			t.Fatalf("transfer error = %v", err)
		}
		assertTransferState(t, transferState(t, store, replyID), before)
	})
}

func importedStoreWithOptions(t *testing.T, opts Options) (*Store, string) {
	t.Helper()
	dir := legacyFixture(t)
	store := openTest(t, dir, opts)
	if _, err := store.Commit(context.Background(), testCommit()); err != nil {
		t.Fatal(err)
	}
	return store, dir
}

func TestTransferAgentRecordValidationDoesNotWrite(t *testing.T) {
	cases := []struct {
		name     string
		transfer AgentRecordTransfer
	}{
		{
			name: "mismatched durable reply id",
			transfer: AgentRecordTransfer{
				ReplyID: "validation",
				Common:  json.RawMessage(`{"reply_id":"validation"}`),
				Durable: &DurableAgentRecord{ReplyID: "other", Backend: "werk", JSON: json.RawMessage(`{}`)},
			},
		},
		{
			name: "empty backend",
			transfer: AgentRecordTransfer{
				ReplyID: "validation",
				Common:  json.RawMessage(`{"reply_id":"validation"}`),
				Durable: &DurableAgentRecord{ReplyID: "validation", JSON: json.RawMessage(`{}`)},
			},
		},
		{
			name: "non-object common",
			transfer: AgentRecordTransfer{
				ReplyID: "validation",
				Common:  json.RawMessage(`[]`),
			},
		},
		{
			name: "non-object durable json",
			transfer: AgentRecordTransfer{
				ReplyID: "validation",
				Common:  json.RawMessage(`{"reply_id":"validation"}`),
				Durable: &DurableAgentRecord{ReplyID: "validation", Backend: "werk", JSON: json.RawMessage(`[]`)},
			},
		},
		{
			name: "invalid reply id",
			transfer: AgentRecordTransfer{
				ReplyID: "Not-A-Reply",
				Common:  json.RawMessage(`{"reply_id":"Not-A-Reply"}`),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, _ := importedStore(t)
			ctx := context.Background()
			if err := store.PutRecord(ctx, "validation", "generation", []byte(`{"reply_id":"validation","before":true}`)); err != nil {
				t.Fatal(err)
			}
			if err := store.PatchRecord(ctx, "validation", map[string]json.RawMessage{"delta": json.RawMessage(`true`)}); err != nil {
				t.Fatal(err)
			}
			if err := store.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: "validation", Backend: "old", JSON: json.RawMessage(`{"old":true}`)}); err != nil {
				t.Fatal(err)
			}
			before := transferState(t, store, "validation")
			if err := store.TransferAgentRecord(ctx, tc.transfer); err == nil {
				t.Fatal("invalid transfer succeeded")
			}
			assertTransferState(t, transferState(t, store, "validation"), before)
		})
	}
}

func TestTransferAgentRecordRequiresImport(t *testing.T) {
	store := openTest(t, t.TempDir(), testOpts())
	err := store.TransferAgentRecord(context.Background(), AgentRecordTransfer{
		ReplyID: "notimported",
		Common:  json.RawMessage(`{"reply_id":"notimported"}`),
	})
	if !errors.Is(err, ErrNotImported) {
		t.Fatalf("transfer before import = %v, want ErrNotImported", err)
	}
}
