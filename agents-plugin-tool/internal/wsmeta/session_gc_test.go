package wsmeta

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSessionGCRecordsParity(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	snapshot := []byte(`{ "closed": false, "keep": null, "remove": 1, "nested": {"a": 1}, "holder_id": "h" }`)
	for _, id := range []string{"gca", "gcraw", "gcunrelated"} {
		if err := s.PutRecord(ctx, id, "", snapshot); err != nil {
			t.Fatal(err)
		}
	}
	for _, patch := range []string{`{"closed":true,"remove":null,"nested":{"b":2}}`, `{"closed":false,"remove":2}`, `{"closed":true,"remove":null}`} {
		var p map[string]json.RawMessage
		if err := json.Unmarshal([]byte(patch), &p); err != nil {
			t.Fatal(err)
		}
		if err := s.PatchRecord(ctx, "gca", p); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetHolderCursor(ctx, "gca", "h", 99); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"gca", "gcdurable", "gcunrelated"} {
		if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: id, Backend: "test", JSON: json.RawMessage(`{"private":true}`)}); err != nil {
			t.Fatal(err)
		}
	}
	records, durable, err := s.SessionGCRecords(ctx, []string{"gca", "gcraw", "gcdurable", "gcmissing", "gca"})
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || !reflect.DeepEqual(durable, map[string]bool{"gca": true, "gcdurable": true}) {
		t.Fatalf("records=%v durable=%v", records, durable)
	}
	if string(records["gcraw"]) != string(snapshot) {
		t.Fatalf("raw snapshot changed: %s", records["gcraw"])
	}
	rec, found, err := s.Record(ctx, "gca")
	if err != nil || !found {
		t.Fatalf("Record: %v %v", found, err)
	}
	var got, want map[string]any
	if err := json.Unmarshal(records["gca"], &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rec.JSON, &want); err != nil {
		t.Fatal(err)
	}
	if want["holder_seq"] != float64(99) {
		t.Fatal("cursor fixture not applied")
	}
	delete(want, "holder_seq")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GC=%v Record=%v", got, want)
	}
	if _, ok := got["remove"]; ok || !got["closed"].(bool) {
		t.Fatalf("delta order/deletion lost: %v", got)
	}
	if v, ok := got["keep"]; !ok || v != nil {
		t.Fatalf("snapshot null lost: %v", got)
	}
}

func TestSessionGCRecordsBoundsAndErrors(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	ids := make([]string, 64)
	for i := range ids {
		ids[i] = fmt.Sprintf("gc%d", i)
	}
	for _, input := range [][]string{nil, ids} {
		r, d, err := s.SessionGCRecords(ctx, input)
		if err != nil || len(r) != 0 || len(d) != 0 {
			t.Fatalf("empty/missing: %v %v %v", r, d, err)
		}
	}
	for _, input := range [][]string{{""}, {"invalid/id"}, append(ids, "extra")} {
		r, d, err := s.SessionGCRecords(ctx, input)
		if err == nil || r != nil || d != nil {
			t.Fatalf("invalid input: %v %v %v", r, d, err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	r, d, err := s.SessionGCRecords(canceled, ids)
	if !errors.Is(err, context.Canceled) || r != nil || d != nil {
		t.Fatalf("canceled: %v %v %v", r, d, err)
	}
	fresh := openTest(t, filepath.Join(t.TempDir(), "dashboard"), testOpts())
	for _, input := range [][]string{nil, ids} {
		r, d, err = fresh.SessionGCRecords(ctx, input)
		if !errors.Is(err, ErrNotImported) || r != nil || d != nil {
			t.Fatalf("not imported: %v %v %v", r, d, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	r, d, err = s.SessionGCRecords(ctx, ids)
	if !errors.Is(err, ErrClosed) || r != nil || d != nil {
		t.Fatalf("closed: %v %v %v", r, d, err)
	}
}

func TestSessionGCRecordsFailClosed(t *testing.T) {
	for _, corrupt := range []string{"snapshot", "delta", "query"} {
		t.Run(corrupt, func(t *testing.T) {
			s, _ := importedStore(t)
			ctx := context.Background()
			if err := s.PutRecord(ctx, "gca", "", []byte(`{}`)); err != nil {
				t.Fatal(err)
			}
			var query string
			switch corrupt {
			case "snapshot":
				query = `UPDATE agent_records SET snapshot_json = '[]' WHERE reply_id = 'gca'`
			case "delta":
				query = `INSERT INTO agent_record_deltas(reply_id,seq,patch_json) VALUES('gca',1,'[]')`
			case "query":
				query = `DROP TABLE durable_agent_records`
			}
			if _, err := s.db.ExecContext(ctx, query); err != nil {
				t.Fatal(err)
			}
			r, d, err := s.SessionGCRecords(ctx, []string{"gca"})
			if err == nil || r != nil || d != nil {
				t.Fatalf("partial success: %v %v %v", r, d, err)
			}
		})
	}
}
