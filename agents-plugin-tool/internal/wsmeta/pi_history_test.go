package wsmeta

import (
	"context"
	"errors"
	"testing"
)

func TestRetiredPiPurgeIntentAndLegacyStamp(t *testing.T) {
	ctx := context.Background()
	s, _ := importedStore(t)
	if SchemaVersion != 1 {
		t.Fatalf("retired history changed schema to %d", SchemaVersion)
	}
	var version string
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&version); err != nil || version != "1" {
		t.Fatalf("stored version = %q, %v", version, err)
	}
	// Model a stamp written by an older binary. Keep its table and remove the
	// stale row atomically with the purge intent when deletion finishes.
	const id = "retiredpi"
	if _, err := s.db.Exec(`INSERT INTO retired_pi_archives VALUES (?, 'digest', 99, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, '', 0, '', 0, 0)`, id); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRetiredPiPurge(ctx, "../bad", "checkout"); err == nil {
		t.Fatal("invalid reply ID accepted")
	}
	if err := s.BeginRetiredPiPurge(ctx, id, "checkout"); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRetiredPiPurge(ctx, id, "different"); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		pending, err := s.RetiredPiPurges(ctx)
		var stamps int
		stampErr := s.db.QueryRow(`SELECT count(*) FROM retired_pi_archives WHERE reply_id = ?`, id).Scan(&stamps)
		if err != nil || stampErr != nil || len(pending) != want || stamps != want || (want != 0 && pending[id] != "checkout") {
			t.Fatalf("purges=%v stamps=%d errors=%v/%v, want %d", pending, stamps, err, stampErr, want)
		}
	}
	check(1)
	// Loading ordinary startup metadata leaves the retained legacy tables alone.
	if _, err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	check(1)
	fault := errors.New("commit blocked")
	s.opts.Fault = func(stage string) error {
		if stage == "before-commit" {
			return fault
		}
		return nil
	}
	if err := s.FinishRetiredPiPurge(ctx, id); !errors.Is(err, fault) {
		t.Fatalf("finish fault = %v", err)
	}
	s.opts.Fault = nil
	check(1)
	if err := s.FinishRetiredPiPurge(ctx, id); err != nil {
		t.Fatal(err)
	}
	check(0)
}
