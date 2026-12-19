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

func TestSessionGCChildPages(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	for i := 0; i < 195; i++ {
		class, loc := "", "hot"
		if i >= 64 && i%2 == 0 {
			class = "closed_subagent"
		}
		if i >= 192 {
			loc = "archive"
		}
		if _, err := s.db.ExecContext(ctx, "INSERT INTO session_archive_catalog(reply_id,location,expiry_class) VALUES(?,?,?)", fmt.Sprintf("child%d", i), loc, class); err != nil {
			t.Fatal(err)
		}
	}
	var after int64
	total := 0
	for page := 0; page < 4; page++ {
		ids, next, err := s.SessionGCChildPage(ctx, after)
		if err != nil {
			t.Fatal(err)
		}
		if page == 0 && len(ids) != 0 {
			t.Fatal(ids)
		}
		total += len(ids)
		if page < 3 && next <= after {
			t.Fatalf("cursor %d after %d", next, after)
		}
		if page == 3 && next != 0 {
			t.Fatal(next)
		}
		after = next
	}
	if total != 64 {
		t.Fatal(total)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if ids, next, err := s.SessionGCChildPage(canceled, 0); err == nil || ids != nil || next != 0 {
		t.Fatalf("%v %d %v", ids, next, err)
	}
}

func TestSessionGCChildExpiry(t *testing.T) {
	for _, release := range []bool{false, true} {
		for _, veto := range []string{"none", "equal", "archive", "location-conflict", "location-missing", "class", "zero", "basis", "promotion", "unread", "asks", "acks", "durable", "intent", "common", "missing", "rollback"} {
			t.Run(fmt.Sprintf("%t/%s", release, veto), func(t *testing.T) {
				s, _ := importedStore(t)
				ctx := context.Background()
				exec := func(query string) {
					t.Helper()
					if _, err := s.db.ExecContext(ctx, query); err != nil {
						t.Fatal(err)
					}
				}
				exec("INSERT INTO session_archive_catalog(reply_id,location,expiry_class,expiry_basis_at) VALUES('child','hot','closed_subagent',10)")
				if !release {
					if err := s.PutRecord(ctx, "child", "", []byte("{}")); err != nil {
						t.Fatal(err)
					}
				}
				for _, id := range []string{"child", "other"} {
					exec(fmt.Sprintf("INSERT INTO session_layout_shadow(scope,reply_id) VALUES('test','%s')", id))
					exec(fmt.Sprintf("INSERT INTO session_index_acks(reply_id) VALUES('%s')", id))
					exec(fmt.Sprintf("INSERT INTO session_index(reply_id,registration_json,updated_at) VALUES('%s','{}',0)", id))
					exec(fmt.Sprintf("INSERT INTO session_archive_hot_due(reply_id,due_at) VALUES('%s',1)", id))
				}
				switch veto {
				case "equal":
					exec("UPDATE session_archive_catalog SET expiry_basis_at=20,promoted_at=20")
				case "archive":
					exec("UPDATE session_archive_catalog SET location='archive'") // archived children retain shared proof
				case "location-conflict":
					exec("UPDATE session_archive_catalog SET location='conflict'")
				case "location-missing":
					exec("UPDATE session_archive_catalog SET location='missing'")
				case "location":
					t.Fatal("obsolete location veto case")
				case "class":
					exec("UPDATE session_archive_catalog SET expiry_class=''")
				case "zero":
					exec("UPDATE session_archive_catalog SET expiry_basis_at=0")
				case "basis":
					exec("UPDATE session_archive_catalog SET expiry_basis_at=21")
				case "promotion":
					exec("UPDATE session_archive_catalog SET promoted_at=21")
				case "unread":
					exec("UPDATE session_archive_catalog SET unread_mail=1")
				case "asks":
					exec("UPDATE session_archive_catalog SET open_asks=1")
				case "acks":
					exec("UPDATE session_archive_catalog SET open_acks=1")
				case "durable":
					if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: "child", Backend: "test", JSON: json.RawMessage("{}")}); err != nil {
						t.Fatal(err)
					}
				case "intent":
					exec("INSERT INTO session_archive_intents(reply_id,group_id,op,src,dst,created_at) VALUES('child','','archive','','',1)")
				case "common":
					if release {
						if err := s.PutRecord(ctx, "child", "", []byte("{}")); err != nil {
							t.Fatal(err)
						}
					} else {
						exec("DELETE FROM agent_records")
					}
				case "missing":
					exec("DELETE FROM session_archive_catalog")
				case "rollback":
					if release {
						exec("DROP TABLE session_archive_hot_due")
					} else {
						exec("DROP TABLE durable_agent_records")
					}
				}
				var priorBasis int64
				if veto != "missing" {
					if err := s.db.QueryRowContext(ctx, "SELECT expiry_basis_at FROM session_archive_catalog WHERE reply_id='child'").Scan(&priorBasis); err != nil {
						t.Fatal(err)
					}
				}
				var ok bool
				var err error
				if release {
					ok, err = s.ReleaseChildExpiry(ctx, "child", 20)
				} else {
					ok, err = s.ConfirmChildExpiry(ctx, "child", 20)
				}
				allowed := veto == "none" || veto == "equal" || veto == "archive"
				if veto == "rollback" {
					if err == nil || ok {
						t.Fatalf("%v %v", ok, err)
					}
				} else if err != nil || ok != allowed {
					t.Fatalf("%v %v", ok, err)
				}
				var count int
				if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM session_archive_catalog WHERE reply_id='child'").Scan(&count); err != nil {
					t.Fatal(err)
				}
				want := 1
				if veto == "missing" || release && allowed {
					want = 0
				}
				if count != want {
					t.Fatalf("catalog count=%d want %d", count, want)
				}
				wantChild := 1
				if release && allowed {
					wantChild = 0
				}
				for _, table := range []string{"session_layout_shadow", "session_index_acks", "session_index", "session_archive_hot_due"} {
					if table == "session_archive_hot_due" && release && veto == "rollback" {
						continue
					}
					for _, id := range []string{"child", "other"} {
						wantCount := 1
						if id == "child" {
							wantCount = wantChild
						}
						if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE reply_id=?", id).Scan(&count); err != nil {
							t.Fatal(err)
						}
						if count != wantCount {
							t.Fatalf("%s %s count=%d want %d", table, id, count, wantCount)
						}
					}
				}
				if !release && veto != "missing" {
					var basis int64
					wantBasis := priorBasis
					if allowed {
						wantBasis = 20
					}
					if err := s.db.QueryRowContext(ctx, "SELECT expiry_basis_at FROM session_archive_catalog WHERE reply_id='child'").Scan(&basis); err != nil || basis != wantBasis {
						t.Fatalf("%d %v", basis, err)
					}
				}
			})
		}
	}
}

func TestSessionGCChildValidation(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "dashboard"), testOpts())
	ctx := context.Background()
	for _, fn := range []func(context.Context, string, int64) (bool, error){s.ConfirmChildExpiry, s.ReleaseChildExpiry} {
		for _, input := range []struct {
			id    string
			basis int64
		}{{"", 1}, {"invalid/id", 1}, {"child", 0}, {"child", -1}} {
			if ok, err := fn(ctx, input.id, input.basis); ok || err == nil {
				t.Fatalf("%v %v", ok, err)
			}
		}
		if ok, err := fn(ctx, "child", 1); ok || !errors.Is(err, ErrNotImported) {
			t.Fatalf("%v %v", ok, err)
		}
	}
	if ids, next, err := s.SessionGCChildPage(ctx, 0); ids != nil || next != 0 || !errors.Is(err, ErrNotImported) {
		t.Fatalf("%v %d %v", ids, next, err)
	}
}

func TestSessionGCChildPartialPage(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	for i, loc := range []string{"hot", "archive", "hot"} {
		if _, err := s.db.ExecContext(ctx, "INSERT INTO session_archive_catalog(reply_id,location,expiry_class) VALUES(?,?,'closed_subagent')", fmt.Sprintf("partial%d", i), loc); err != nil {
			t.Fatal(err)
		}
	}
	ids, next, err := s.SessionGCChildPage(ctx, 0)
	if err != nil || next != 0 || !reflect.DeepEqual(ids, []string{"partial0", "partial2"}) {
		t.Fatalf("%v %d %v", ids, next, err)
	}
}
