package wsmeta

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func importedRefsStore(t *testing.T) *Store {
	t.Helper()
	s := openTest(t, filepath.Join(t.TempDir(), "dashboard"), testOpts())
	if _, err := s.Commit(context.Background(), testCommit()); err != nil {
		t.Fatal(err)
	}
	return s
}

func insertRawAgentRecord(t *testing.T, s *Store, replyID string, snapshot []byte) {
	t.Helper()
	if _, err := s.db.ExecContext(
		context.Background(),
		`INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta) VALUES(?, '', ?, 1)`,
		replyID, snapshot,
	); err != nil {
		t.Fatalf("insert agent_records %s: %v", replyID, err)
	}
}

func insertRawAgentDelta(t *testing.T, s *Store, replyID string, seq int, patch []byte) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.db.ExecContext(
		ctx,
		`INSERT INTO agent_record_deltas(reply_id, seq, patch_json) VALUES(?, ?, ?)`,
		replyID, seq, patch,
	); err != nil {
		t.Fatalf("insert agent_record_deltas %s[%d]: %v", replyID, seq, err)
	}
	if _, err := s.db.ExecContext(
		ctx,
		`UPDATE agent_records SET next_delta = ? WHERE reply_id = ?`,
		seq+1, replyID,
	); err != nil {
		t.Fatalf("update next_delta %s: %v", replyID, err)
	}
}

func assertSchemaVersionOne(t *testing.T, s *Store) {
	t.Helper()
	if SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1", SchemaVersion)
	}
	var got string
	if err := s.db.QueryRowContext(context.Background(), `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&got); err != nil {
		t.Fatalf("read meta schema_version: %v", err)
	}
	if got != "1" {
		t.Fatalf("meta schema_version = %q, want %q", got, "1")
	}
}

func assertStoreUnlocked(t *testing.T, s *Store, contextLabel string) {
	t.Helper()
	if !s.mu.TryLock() {
		t.Fatalf("%s: s.mu remained locked", contextLabel)
	}
	s.mu.Unlock()
}

func TestProtectedNativeSessionRefsPreimportClosedAndSchemaVersion(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, filepath.Join(t.TempDir(), "dashboard"), testOpts())

	if _, err := s.ProtectedNativeSessionRefs(ctx); !errors.Is(err, ErrNotImported) {
		t.Fatalf("preimport ProtectedNativeSessionRefs = %v, want ErrNotImported", err)
	}

	if _, err := s.Commit(ctx, testCommit()); err != nil {
		t.Fatal(err)
	}
	assertSchemaVersionOne(t, s)

	census, err := s.ProtectedNativeSessionRefs(ctx)
	if err != nil {
		t.Fatalf("empty imported ProtectedNativeSessionRefs: %v", err)
	}
	if len(census.KnownIDs) != 0 || len(census.Refs) != 0 {
		t.Fatalf("empty store census = %+v, want empty", census)
	}
	assertSchemaVersionOne(t, s)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.ProtectedNativeSessionRefs(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ProtectedNativeSessionRefs = %v, want context.Canceled", err)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProtectedNativeSessionRefs(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed ProtectedNativeSessionRefs = %v, want ErrClosed", err)
	}
}

func TestProtectedNativeSessionRefsFastPathCasesAndNoGoMerge(t *testing.T) {
	ctx := context.Background()
	s := importedRefsStore(t)

	records := []struct {
		id   string
		body string
	}{
		{
			id:   "fastemptybs",
			body: `{"reply_id":"fastemptybs","ws_session_key":"k-emptybs","root":"/repo/emptybs","backend":"codex","backend_session_id":"","holder_id":"h1","closed_at":"2026-12-14T00:00:00Z"}`,
		},
		{
			id:   "fastfull",
			body: `{"schema_version":1,"reply_id":"fastfull","ws_session_key":"k-full","root":"/repo/full","backend":"claude","backend_session_id":"bs-full","holder_id":"h-full","holder_seq":7,"closed_at":"2026-12-14T01:00:00Z","handed_off_at":"2026-12-14T02:00:00Z","native_discarded_at":"2026-12-14T03:00:00Z","future_extra":{"nested":true}}`,
		},
		{
			id:   "fastmin",
			body: `{"reply_id":"fastmin","ws_session_key":"k-min","root":"/repo/min"}`,
		},
		{
			id:   "fastnullall",
			body: `{"reply_id":"fastnullall","ws_session_key":"k-nullall","root":"/repo/nullall","backend":null,"backend_session_id":null,"holder_id":null,"closed_at":null,"handed_off_at":null,"native_discarded_at":null}`,
		},
		{
			id:   "fastnullsome",
			body: `{"reply_id":"fastnullsome","ws_session_key":"k-nullsome","root":"/repo/nullsome","backend":"pi","backend_session_id":"bs-nullsome","holder_id":null,"closed_at":null,"handed_off_at":"2026-12-14T04:00:00Z","native_discarded_at":null}`,
		},
		{
			id:   "fastomitopt",
			body: `{"reply_id":"fastomitopt","ws_session_key":"k-omitopt","root":"/repo/omitopt","backend_session_id":"bs-omitopt"}`,
		},
	}
	for _, r := range records {
		if err := s.PutRecord(ctx, r.id, "gen-1", []byte(r.body)); err != nil {
			t.Fatalf("PutRecord(%s): %v", r.id, err)
		}
	}

	probePaths := map[string]bool{}
	census, err := s.protectedNativeSessionRefs(ctx, func(fast bool, replyID string) {
		assertStoreUnlocked(t, s, "fast probe "+replyID)
		if !fast {
			t.Errorf("row %s fell back to Go merge, want SQL fast-path", replyID)
		}
		probePaths[replyID] = fast
	})
	if err != nil {
		t.Fatalf("protectedNativeSessionRefs: %v", err)
	}

	wantProbe := map[string]bool{
		"fastemptybs":  true,
		"fastfull":     true,
		"fastmin":      true,
		"fastnullall":  true,
		"fastnullsome": true,
		"fastomitopt":  true,
	}
	if !reflect.DeepEqual(probePaths, wantProbe) {
		t.Fatalf("probe paths = %v, want %v", probePaths, wantProbe)
	}

	want := NativeSessionCensus{
		KnownIDs: []string{"fastemptybs", "fastfull", "fastmin", "fastnullall", "fastnullsome", "fastomitopt"},
		Refs: []NativeSessionRef{
			{
				ReplyID:           "fastfull",
				Backend:           "claude",
				SessionID:         "bs-full",
				HolderID:          "h-full",
				ClosedAt:          "2026-12-14T01:00:00Z",
				HandedOffAt:       "2026-12-14T02:00:00Z",
				NativeDiscardedAt: "2026-12-14T03:00:00Z",
			},
			{
				ReplyID:     "fastnullsome",
				Backend:     "pi",
				SessionID:   "bs-nullsome",
				HandedOffAt: "2026-12-14T04:00:00Z",
			},
			{
				ReplyID:   "fastomitopt",
				SessionID: "bs-omitopt",
			},
		},
	}
	if !reflect.DeepEqual(census, want) {
		t.Fatalf("census = %+v, want %+v", census, want)
	}

	publicCensus, err := s.ProtectedNativeSessionRefs(ctx)
	if err != nil {
		t.Fatalf("ProtectedNativeSessionRefs: %v", err)
	}
	if !reflect.DeepEqual(publicCensus, want) {
		t.Fatalf("public census = %+v, want %+v", publicCensus, want)
	}
	assertSchemaVersionOne(t, s)
}

func TestProtectedNativeSessionRefsFallbackDeltaMergeDeletionAndMuRelease(t *testing.T) {
	ctx := context.Background()
	s := importedRefsStore(t)

	if err := s.PutRecord(ctx, "alphadelta", "g1", []byte(`{"reply_id":"alphadelta","ws_session_key":"k-a","root":"/repo/a","backend":"claude","backend_session_id":"bs-old","holder_id":"h1","closed_at":"2026-12-14T00:00:00Z"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchRecord(ctx, "alphadelta", map[string]json.RawMessage{
		"backend_session_id": json.RawMessage(`"bs-new"`),
		"handed_off_at":      json.RawMessage(`"2026-12-14T02:00:00Z"`),
		"closed_at":          json.RawMessage(`null`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchRecord(ctx, "alphadelta", map[string]json.RawMessage{
		"native_discarded_at": json.RawMessage(`"2026-12-14T03:00:00Z"`),
		"holder_id":           json.RawMessage(`null`),
	}); err != nil {
		t.Fatal(err)
	}

	// Delta deleting backend_session_id keeps reply_id in KnownIDs and drops it from Refs.
	if err := s.PutRecord(ctx, "betacleared", "g1", []byte(`{"reply_id":"betacleared","ws_session_key":"k-b","root":"/repo/b","backend":"codex","backend_session_id":"bs-drop"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchRecord(ctx, "betacleared", map[string]json.RawMessage{
		"backend_session_id": json.RawMessage(`null`),
	}); err != nil {
		t.Fatal(err)
	}

	// Snapshot missing required root is repaired by delta in fallback.
	insertRawAgentRecord(t, s, "deltacomplete", []byte(`{"reply_id":"deltacomplete","ws_session_key":"k-dc"}`))
	if err := s.PatchRecord(ctx, "deltacomplete", map[string]json.RawMessage{
		"root":               json.RawMessage(`"/repo/dc"`),
		"backend":            json.RawMessage(`"pi"`),
		"backend_session_id": json.RawMessage(`"bs-dc"`),
	}); err != nil {
		t.Fatal(err)
	}

	// Interleaved fast-path row to test mixed fast+fallback sorting and concurrent Store reads while fallback runs.
	if err := s.PutRecord(ctx, "gammafast", "g1", []byte(`{"reply_id":"gammafast","ws_session_key":"k-g","root":"/repo/g","backend":"claude","backend_session_id":"bs-g"}`)); err != nil {
		t.Fatal(err)
	}

	// Deleted record must not appear in KnownIDs, Refs, or probes.
	if err := s.PutRecord(ctx, "zdeleted", "g1", []byte(`{"reply_id":"zdeleted","ws_session_key":"k-z","root":"/repo/z","backend_session_id":"bs-z"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRecord(ctx, "zdeleted"); err != nil {
		t.Fatal(err)
	}

	probePaths := map[string]bool{}
	census, err := s.protectedNativeSessionRefs(ctx, func(fast bool, replyID string) {
		assertStoreUnlocked(t, s, "probe "+replyID)
		if !fast {
			// Re-entering Store.Record while fallback runs proves s.mu is released before Go merge/validation.
			if _, ok, err := s.Record(ctx, "gammafast"); err != nil || !ok {
				t.Fatalf("Record during fallback %s: ok=%v err=%v", replyID, ok, err)
			}
		}
		probePaths[replyID] = fast
	})
	if err != nil {
		t.Fatalf("protectedNativeSessionRefs: %v", err)
	}

	wantProbe := map[string]bool{
		"alphadelta":    false,
		"betacleared":   false,
		"deltacomplete": false,
		"gammafast":     true,
	}
	if !reflect.DeepEqual(probePaths, wantProbe) {
		t.Fatalf("probe paths = %v, want %v", probePaths, wantProbe)
	}

	want := NativeSessionCensus{
		KnownIDs: []string{"alphadelta", "betacleared", "deltacomplete", "gammafast"},
		Refs: []NativeSessionRef{
			{
				ReplyID:           "alphadelta",
				Backend:           "claude",
				SessionID:         "bs-new",
				HandedOffAt:       "2026-12-14T02:00:00Z",
				NativeDiscardedAt: "2026-12-14T03:00:00Z",
			},
			{
				ReplyID:   "deltacomplete",
				Backend:   "pi",
				SessionID: "bs-dc",
			},
			{
				ReplyID:   "gammafast",
				Backend:   "claude",
				SessionID: "bs-g",
			},
		},
	}
	if !reflect.DeepEqual(census, want) {
		t.Fatalf("census = %+v, want %+v", census, want)
	}

	// Folding alphadelta's deltas at RecordDeltaBound returns it to the SQL fast path.
	for i := 3; i <= RecordDeltaBound+1; i++ {
		raw, _ := json.Marshal(i)
		if err := s.PatchRecord(ctx, "alphadelta", map[string]json.RawMessage{"turn_seq": raw}); err != nil {
			t.Fatalf("PatchRecord %d: %v", i, err)
		}
	}
	compactedProbe := map[string]bool{}
	afterCompaction, err := s.protectedNativeSessionRefs(ctx, func(fast bool, replyID string) {
		assertStoreUnlocked(t, s, "post-compaction "+replyID)
		compactedProbe[replyID] = fast
	})
	if err != nil {
		t.Fatalf("protectedNativeSessionRefs after compaction: %v", err)
	}
	if !compactedProbe["alphadelta"] {
		t.Fatalf("alphadelta after compaction probe fast=%v, want true", compactedProbe["alphadelta"])
	}
	if !reflect.DeepEqual(afterCompaction, want) {
		t.Fatalf("census after compaction = %+v, want %+v", afterCompaction, want)
	}
}

func TestProtectedNativeSessionRefsNoCursorOverlay(t *testing.T) {
	ctx := context.Background()
	s := importedRefsStore(t)

	if err := s.PutRecord(ctx, "fastcur", "g1", []byte(`{"reply_id":"fastcur","ws_session_key":"k-fc","root":"/repo/fc","backend":"claude","backend_session_id":"bs-fc","holder_id":"h1","holder_seq":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHolderCursor(ctx, "fastcur", "h1", 99); err != nil {
		t.Fatal(err)
	}

	if err := s.PutRecord(ctx, "fbcur", "g1", []byte(`{"reply_id":"fbcur","ws_session_key":"k-fbc","root":"/repo/fbc","backend_session_id":"bs-fbc","holder_id":"h2","holder_seq":2}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchRecord(ctx, "fbcur", map[string]json.RawMessage{"backend": json.RawMessage(`"codex"`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHolderCursor(ctx, "fbcur", "h2", 88); err != nil {
		t.Fatal(err)
	}

	// Confirm Records still overlays holder_seq from agent_holder_cursors.
	fullRecords, err := s.Records(ctx)
	if err != nil {
		t.Fatalf("Records: %v", err)
	}
	var fastSeq struct {
		HolderSeq uint64 `json:"holder_seq"`
	}
	if err := json.Unmarshal(fullRecords["fastcur"].JSON, &fastSeq); err != nil || fastSeq.HolderSeq != 99 {
		t.Fatalf("Records(fastcur) holder_seq = %d, err=%v; want 99", fastSeq.HolderSeq, err)
	}

	// Insert an extra unmatched cursor row; ProtectedNativeSessionRefs must ignore cursor rows completely.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO agent_holder_cursors(reply_id, holder_id, holder_seq) VALUES('fastcur', 'h-stale', 500)`); err != nil {
		t.Fatal(err)
	}

	probePaths := map[string]bool{}
	census, err := s.protectedNativeSessionRefs(ctx, func(fast bool, replyID string) {
		assertStoreUnlocked(t, s, "cursor probe "+replyID)
		probePaths[replyID] = fast
	})
	if err != nil {
		t.Fatalf("protectedNativeSessionRefs: %v", err)
	}

	if !probePaths["fastcur"] || probePaths["fbcur"] {
		t.Fatalf("probe paths = %v, want fastcur=true fbcur=false", probePaths)
	}
	want := NativeSessionCensus{
		KnownIDs: []string{"fastcur", "fbcur"},
		Refs: []NativeSessionRef{
			{ReplyID: "fastcur", Backend: "claude", SessionID: "bs-fc", HolderID: "h1"},
			{ReplyID: "fbcur", Backend: "codex", SessionID: "bs-fbc", HolderID: "h2"},
		},
	}
	if !reflect.DeepEqual(census, want) {
		t.Fatalf("census = %+v, want %+v", census, want)
	}
}

func TestProtectedNativeSessionRefsFailClosedErrors(t *testing.T) {
	cases := []struct {
		name     string
		id       string
		snapshot []byte
		delta    []byte
		wantSub  string
	}{
		// Corrupted raw & non-object snapshots/deltas
		{name: "corrupt_json", id: "badjson", snapshot: []byte(`{broken`), wantSub: "not a JSON object"},
		{name: "corrupt_utf8", id: "badutf8", snapshot: []byte{0xff, 0xfe, 0x00}, wantSub: "not a JSON object"},
		{name: "non_object_array", id: "badarr", snapshot: []byte(`[]`), wantSub: "not a JSON object"},
		{name: "non_object_string", id: "badstr", snapshot: []byte(`"hello"`), wantSub: "not a JSON object"},
		{name: "non_object_null", id: "badnull", snapshot: []byte(`null`), wantSub: "not a JSON object"},
		{
			name:     "corrupt_delta",
			id:       "baddelta",
			snapshot: []byte(`{"reply_id":"baddelta","ws_session_key":"k","root":"/r"}`),
			delta:    []byte(`{bad`),
			wantSub:  "not a JSON object",
		},

		// Incomplete rows (omitted, empty, null required fields, or deleted via delta)
		{name: "omit_reply_id", id: "omitid", snapshot: []byte(`{"ws_session_key":"k","root":"/r"}`), wantSub: "not a complete agent record"},
		{name: "empty_reply_id", id: "emptyid", snapshot: []byte(`{"reply_id":"","ws_session_key":"k","root":"/r"}`), wantSub: "not a complete agent record"},
		{name: "null_reply_id", id: "nullid", snapshot: []byte(`{"reply_id":null,"ws_session_key":"k","root":"/r"}`), wantSub: "not a complete agent record"},
		{name: "omit_ws_key", id: "omitws", snapshot: []byte(`{"reply_id":"omitws","root":"/r"}`), wantSub: "not a complete agent record"},
		{name: "empty_ws_key", id: "emptyws", snapshot: []byte(`{"reply_id":"emptyws","ws_session_key":"","root":"/r"}`), wantSub: "not a complete agent record"},
		{name: "null_ws_key", id: "nullws", snapshot: []byte(`{"reply_id":"nullws","ws_session_key":null,"root":"/r"}`), wantSub: "not a complete agent record"},
		{name: "omit_root", id: "omitroot", snapshot: []byte(`{"reply_id":"omitroot","ws_session_key":"k"}`), wantSub: "not a complete agent record"},
		{name: "empty_root", id: "emptyroot", snapshot: []byte(`{"reply_id":"emptyroot","ws_session_key":"k","root":""}`), wantSub: "not a complete agent record"},
		{name: "null_root", id: "nullroot", snapshot: []byte(`{"reply_id":"nullroot","ws_session_key":"k","root":null}`), wantSub: "not a complete agent record"},
		{
			name:     "delta_deletes_root",
			id:       "delroot",
			snapshot: []byte(`{"reply_id":"delroot","ws_session_key":"k","root":"/r"}`),
			delta:    []byte(`{"root":null}`),
			wantSub:  "not a complete agent record",
		},

		// reply_id mismatch
		{name: "mismatch_snapshot", id: "mismatch1", snapshot: []byte(`{"reply_id":"other","ws_session_key":"k","root":"/r"}`), wantSub: "not a complete agent record"},
		{
			name:     "mismatch_delta",
			id:       "mismatch2",
			snapshot: []byte(`{"reply_id":"mismatch2","ws_session_key":"k","root":"/r"}`),
			delta:    []byte(`{"reply_id":"other"}`),
			wantSub:  "not a complete agent record",
		},

		// Type errors on required and all six protection fields
		{name: "type_reply_id", id: "typerid", snapshot: []byte(`{"reply_id":123,"ws_session_key":"k","root":"/r"}`)},
		{name: "type_ws_key", id: "typews", snapshot: []byte(`{"reply_id":"typews","ws_session_key":true,"root":"/r"}`)},
		{name: "type_root", id: "typeroot", snapshot: []byte(`{"reply_id":"typeroot","ws_session_key":"k","root":["/r"]}`)},
		{name: "type_backend_session_id", id: "typebsid", snapshot: []byte(`{"reply_id":"typebsid","ws_session_key":"k","root":"/r","backend_session_id":42}`)},
		{name: "type_backend", id: "typeback", snapshot: []byte(`{"reply_id":"typeback","ws_session_key":"k","root":"/r","backend":{"name":"claude"}}`)},
		{name: "type_holder_id", id: "typehold", snapshot: []byte(`{"reply_id":"typehold","ws_session_key":"k","root":"/r","holder_id":["h1"]}`)},
		{name: "type_closed_at", id: "typeclos", snapshot: []byte(`{"reply_id":"typeclos","ws_session_key":"k","root":"/r","closed_at":123}`)},
		{name: "type_handed_off_at", id: "typehand", snapshot: []byte(`{"reply_id":"typehand","ws_session_key":"k","root":"/r","handed_off_at":false}`)},
		{name: "type_native_discarded_at", id: "typedisc", snapshot: []byte(`{"reply_id":"typedisc","ws_session_key":"k","root":"/r","native_discarded_at":{}}`)},
		{
			name:     "type_in_delta",
			id:       "typedelta",
			snapshot: []byte(`{"reply_id":"typedelta","ws_session_key":"k","root":"/r"}`),
			delta:    []byte(`{"closed_at":999}`),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s := importedRefsStore(t)

			// Coexisting valid fast-path row proves failures still fail closed without returning partial data.
			if err := s.PutRecord(ctx, "aaavalid", "g1", []byte(`{"reply_id":"aaavalid","ws_session_key":"k-valid","root":"/repo/valid","backend_session_id":"bs-valid"}`)); err != nil {
				t.Fatal(err)
			}
			insertRawAgentRecord(t, s, tc.id, tc.snapshot)
			if tc.delta != nil {
				insertRawAgentDelta(t, s, tc.id, 1, tc.delta)
			}

			probePaths := map[string]bool{}
			_, err := s.protectedNativeSessionRefs(ctx, func(fast bool, replyID string) {
				assertStoreUnlocked(t, s, tc.name+" "+replyID)
				probePaths[replyID] = fast
			})
			if err == nil {
				t.Fatalf("protectedNativeSessionRefs(%s) succeeded, want fail-closed error", tc.id)
			}
			if !strings.Contains(err.Error(), tc.id) {
				t.Fatalf("error %q does not name reply_id %q", err.Error(), tc.id)
			}
			if tc.wantSub != "" && !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q missing %q", err.Error(), tc.wantSub)
			}
			wantProbe := map[string]bool{
				"aaavalid": true,
				tc.id:      false,
			}
			if !reflect.DeepEqual(probePaths, wantProbe) {
				t.Fatalf("probe paths = %v, want %v", probePaths, wantProbe)
			}

			if _, pubErr := s.ProtectedNativeSessionRefs(ctx); pubErr == nil || !strings.Contains(pubErr.Error(), tc.id) {
				t.Fatalf("ProtectedNativeSessionRefs(%s) = %v, want error naming %s", tc.id, pubErr, tc.id)
			}
		})
	}
}

func TestProtectedNativeSessionRefsCancelDuringProbe(t *testing.T) {
	for _, wantFast := range []bool{true, false} {
		name := "fallback"
		if wantFast {
			name = "fast"
		}
		t.Run(name, func(t *testing.T) {
			s := importedRefsStore(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			for _, id := range []string{"fastrow1", "fastrow2"} {
				if err := s.PutRecord(context.Background(), id, "g1", []byte(`{"reply_id":"`+id+`","ws_session_key":"k1","root":"/r1"}`)); err != nil {
					t.Fatal(err)
				}
			}
			if !wantFast {
				for _, id := range []string{"fbrow1", "fbrow2"} {
					if err := s.PutRecord(context.Background(), id, "g1", []byte(`{"reply_id":"`+id+`","ws_session_key":"k2","root":"/r2"}`)); err != nil {
						t.Fatal(err)
					}
					if err := s.PatchRecord(context.Background(), id, map[string]json.RawMessage{"backend": json.RawMessage(`"claude"`)}); err != nil {
						t.Fatal(err)
					}
				}
			}

			_, err := s.protectedNativeSessionRefs(ctx, func(fast bool, replyID string) {
				assertStoreUnlocked(t, s, "cancel probe "+replyID)
				if fast == wantFast {
					cancel()
				}
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("protectedNativeSessionRefs after cancel = %v, want context.Canceled", err)
			}
			assertStoreUnlocked(t, s, "after cancel")
		})
	}
}
