package wsmeta

import (
	"context"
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
