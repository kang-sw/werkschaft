package wsmeta

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestRetiredPiArchiveStamps(t *testing.T) {
	ctx := context.Background()
	s, _ := importedStore(t)
	if SchemaVersion != 1 {
		t.Fatalf("additive archive cache changed schema to %d", SchemaVersion)
	}
	var version string
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&version); err != nil || version != "1" {
		t.Fatalf("stored version = %q, %v", version, err)
	}
	stamp := RetiredPiArchiveStamp{
		ReplyID: "retiredpi", RecordSHA256: "digest", VerifiedAt: 9900000000,
		RegistrationPresent: true, RegistrationSize: 40, RegistrationMtime: 11,
		SnapshotPresent: true, SnapshotSize: 80, SnapshotMtime: 22,
		PiPresent: true, PiSize: 120, PiMtime: 33, PiHardlinked: true, PiIdentity: "source-file-id",
		RingSegmentCount: 4, RingLatestName: "seg-0000000000000004.jsonl", RingLatestSize: 160, RingLatestMtime: 44,
	}
	if err := s.PutRetiredPiArchive(ctx, stamp); err != nil {
		t.Fatal(err)
	}
	stamp.PiSize++
	stamp.PiHardlinked = false
	if err := s.PutRetiredPiArchive(ctx, stamp); err != nil {
		t.Fatal(err)
	}
	got, err := s.RetiredPiArchives(ctx)
	if err != nil || !reflect.DeepEqual(got, map[string]RetiredPiArchiveStamp{stamp.ReplyID: stamp}) {
		t.Fatalf("stamps = %+v, %v", got, err)
	}
	invalid := stamp
	invalid.ReplyID = "../bad"
	if err := s.PutRetiredPiArchive(ctx, invalid); err == nil {
		t.Fatal("invalid reply ID accepted")
	}
	if err := s.BeginRetiredPiPurge(ctx, stamp.ReplyID, "checkout"); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Load(ctx)
	if err != nil || snap.RetiredPiArchives[stamp.ReplyID] != stamp || snap.RetiredPiPurges[stamp.ReplyID] != "checkout" {
		t.Fatalf("snapshot = %+v, %v", snap, err)
	}
	// Fail the commit after both deletes: neither deletion may escape rollback.
	fault := errors.New("commit blocked")
	s.opts.Fault = func(stage string) error {
		if stage == "before-commit" {
			return fault
		}
		return nil
	}
	if err := s.FinishRetiredPiPurge(ctx, stamp.ReplyID); !errors.Is(err, fault) {
		t.Fatalf("finish fault = %v", err)
	}
	s.opts.Fault = nil
	got, err = s.RetiredPiArchives(ctx)
	pending, purgeErr := s.RetiredPiPurges(ctx)
	if err != nil || purgeErr != nil || got[stamp.ReplyID] != stamp || pending[stamp.ReplyID] != "checkout" {
		t.Fatalf("rollback = %+v / %+v, %v / %v", got, pending, err, purgeErr)
	}
	if err := s.FinishRetiredPiPurge(ctx, stamp.ReplyID); err != nil {
		t.Fatal(err)
	}
	snap, err = s.Load(ctx)
	if err != nil || len(snap.RetiredPiArchives) != 0 || len(snap.RetiredPiPurges) != 0 {
		t.Fatalf("finished snapshot = %+v, %v", snap, err)
	}
}
