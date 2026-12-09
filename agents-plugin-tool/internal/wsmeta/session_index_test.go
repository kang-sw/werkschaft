package wsmeta

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSessionIndexRoundTripAndDelete(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	e := SessionIndexEntry{ReplyID: "index001", RegistrationJSON: []byte(`{"reply_id":"index001","future":{"v":2}}`), Hidden: true, EndedAt: "end", UpdatedAt: 123, HasBoard: true, CountPolicy: 3, CountUnheldAcks: 2, OpenAckIDs: "8 9", OpenAskIDs: "a b", Resumable: true, Fingerprint: "fp", NonLiveFingerprint: "non", LiveStoresJSON: []byte(`{"known":15,"parts":["a","b","c","d"]}`), SnapshotUpdatedAt: 456, SnapshotStaleAt: 789, CachedLive: true, CachedSnapshotStale: true, DirMode: 42, DirSize: 99, DirMtimeNS: 222, DirIdentity: "1:2"}
	if err := s.PutSessionIndex(ctx, e); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.SessionIndexSeeded || !reflect.DeepEqual(e, snap.SessionIndex[e.ReplyID]) {
		t.Fatalf("unseeded round trip: %+v", snap)
	}
	if err := s.PutSessionIndexBatch(ctx, []SessionIndexEntry{e}, true); err != nil {
		t.Fatal(err)
	}
	snap, err = s.Load(ctx)
	if err != nil || !snap.SessionIndexSeeded {
		t.Fatalf("seeded: %v %v", snap, err)
	}
	if SchemaVersion != 1 {
		t.Fatal("additive table changed schema version")
	}
	if err := s.DeleteSession(ctx, e.ReplyID); err != nil {
		t.Fatal(err)
	}
	snap, err = s.Load(ctx)
	if err != nil || len(snap.SessionIndex) != 0 || !snap.SessionIndexSeeded {
		t.Fatalf("delete: %v %v", snap, err)
	}
	if err := s.PutSessionIndex(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSessionIndex(ctx, e.ReplyID); err != nil {
		t.Fatal(err)
	}
	snap, err = s.Load(ctx)
	if err != nil || len(snap.SessionIndex) != 0 {
		t.Fatalf("delete index: %v %v", snap, err)
	}
}

func TestSessionIndexBatchFailureKeepsMarkerUnset(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	if err := s.PutSessionIndexBatch(ctx, []SessionIndexEntry{{ReplyID: "index001", RegistrationJSON: []byte("{}")}, {ReplyID: "index002"}}, true); err == nil {
		t.Fatal("NULL registration succeeded")
	}
	snap, err := s.Load(ctx)
	if err != nil || snap.SessionIndexSeeded || len(snap.SessionIndex) != 0 {
		t.Fatalf("partial batch committed: %v %v", snap, err)
	}
}

// Additive cache data survives schema-1 writers that know only the original row.
func TestSessionIndexAckCacheT0(t *testing.T) {
	ctx := context.Background()
	s, dir := importedStore(t)
	e := SessionIndexEntry{ReplyID: "oldindex", RegistrationJSON: []byte("{}"), CountPolicy: 2, OpenAskIDs: "1 2"}
	if err := s.PutSessionIndex(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", sqliteURI(filepath.Join(dir, DBName)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("DROP TABLE session_index_acks"); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	snap, err := upgraded.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := snap.SessionIndex[e.ReplyID]
	if got.CountPolicy != 2 || got.OpenAskIDs != "1 2" || got.CountUnheldAcks != 0 || got.OpenAckIDs != "" {
		t.Fatalf("old row defaults: %+v", got)
	}
	e.CountUnheldAcks, e.OpenAckIDs = 1, "3"
	if err := upgraded.PutSessionIndex(ctx, e); err != nil {
		t.Fatal(err)
	}
	// This is the original schema-1 UPDATE contract: unknown tables are untouched.
	if _, err := upgraded.db.Exec("UPDATE session_index SET count_policy=1, open_ask_ids='2' WHERE reply_id='oldindex'"); err != nil {
		t.Fatal(err)
	}
	snap, err = upgraded.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got = snap.SessionIndex[e.ReplyID]
	if got.CountPolicy != 1 || got.OpenAskIDs != "2" || got.CountUnheldAcks != 1 || got.OpenAckIDs != "3" {
		t.Fatalf("old writer: %+v", got)
	}
	if err := upgraded.DeleteSession(ctx, e.ReplyID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := upgraded.db.QueryRow("SELECT count(*) FROM session_index_acks").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("orphan ack rows: %d", count)
	}
}
