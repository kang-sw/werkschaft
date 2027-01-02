package wsmailbox

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Store.ReapReply applies the 30-day rule read-only: malformed stamps
// expire, queued entries are protected, expiry is strict (exactly
// ReplyRetention old is kept), and the pre-scan bound makes a not-due reap
// free of revisions, ring writes, and allocations. State is asserted
// through LoadReply/Revisions only.

var replyReapNow = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

func reapStamp(at time.Time) string { return at.Format(time.RFC3339) }

func reapPresent(t *testing.T, store Store, ids ...string) map[string]bool {
	t.Helper()
	full, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	present := make(map[string]bool, len(ids))
	for _, id := range ids {
		_, present[id] = full.Entries[id]
	}
	return present
}

func TestReplyReapStrictBoundaryInvalidAndQueued(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	now := replyReapNow
	rpSeed(t, store, map[string]ReplyEntry{
		"exact":     {LastSeen: reapStamp(now.Add(-ReplyRetention))},
		"old":       {LastSeen: reapStamp(now.Add(-ReplyRetention - time.Second))},
		"badstamp":  {LastSeen: "not-a-time"},
		"queuedold": {LastSeen: reapStamp(now.Add(-40 * 24 * time.Hour))},
		"queuedbad": {LastSeen: ""},
		"fresh":     {LastSeen: reapStamp(now.Add(-time.Hour))},
	}, map[string][]Envelope{
		"queuedold": {{Content: "keep"}},
		"queuedbad": {{Content: "keep"}},
	})
	ids := []string{"exact", "old", "badstamp", "queuedold", "queuedbad", "fresh"}
	revSeed, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReapReply(now); err != nil {
		t.Fatal(err)
	}
	present := reapPresent(t, store, ids...)
	want := map[string]bool{"exact": true, "old": false, "badstamp": false, "queuedold": true, "queuedbad": true, "fresh": true}
	if !reflect.DeepEqual(present, want) {
		t.Fatalf("after reap at boundary present = %v; want %v", present, want)
	}
	revReaped, _ := store.Revisions()
	if revReaped.Reply <= revSeed.Reply {
		t.Fatalf("reap that removed entries did not bump reply revision: %d -> %d", revSeed.Reply, revReaped.Reply)
	}
	// Same instant again: exactly-at-retention is still not due.
	if err := store.ReapReply(now); err != nil {
		t.Fatal(err)
	}
	if rev, _ := store.Revisions(); rev.Reply != revReaped.Reply {
		t.Fatalf("repeat reap at boundary bumped revision %d -> %d", revReaped.Reply, rev.Reply)
	}
	// One second past the bound the exact entry expires (bound re-armed).
	if err := store.ReapReply(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if present := reapPresent(t, store, ids...); present["exact"] || !present["fresh"] || !present["queuedold"] {
		t.Fatalf("after boundary+1s present = %v; want exact gone, fresh/queued kept", present)
	}
}

func TestReplyReapNoExpiryNoRevisionWriteOrAlloc(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	now := replyReapNow
	rpSeed(t, store, map[string]ReplyEntry{
		"fresh":     {LastSeen: reapStamp(now.Add(-time.Hour))},
		"queuedold": {LastSeen: reapStamp(now.Add(-40 * 24 * time.Hour))},
	}, map[string][]Envelope{"queuedold": {{Content: "keep"}}})
	// First reap initializes the expiry bound; nothing is due.
	if err := store.ReapReply(now); err != nil {
		t.Fatal(err)
	}
	revBefore, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	ringBefore := reapRingListing(t, f.ring)

	allocs := testing.AllocsPerRun(20, func() {
		if err := store.ReapReply(now.Add(time.Hour)); err != nil {
			t.Error(err)
		}
	})
	if allocs != 0 {
		t.Fatalf("not-due reap allocated %v per run, want 0 (bound fast path)", allocs)
	}
	for _, at := range []time.Time{now.Add(time.Hour), now.Add(24 * time.Hour)} {
		if err := store.ReapReply(at); err != nil {
			t.Fatal(err)
		}
	}
	if rev, _ := store.Revisions(); rev != revBefore {
		t.Fatalf("not-due reap changed revisions %+v -> %+v", revBefore, rev)
	}
	if after, _ := store.LoadReply(); !reflect.DeepEqual(after, before) {
		t.Fatalf("not-due reap changed registry: %+v -> %+v", before, after)
	}
	if listing := reapRingListing(t, f.ring); !reflect.DeepEqual(listing, ringBefore) {
		t.Fatalf("not-due reap touched the ring: %v -> %v", ringBefore, listing)
	}
}

type ringFileSnapshot struct {
	Size   int
	SHA256 string
}

func reapRingListing(t *testing.T, ring string) map[string]ringFileSnapshot {
	t.Helper()
	entries, err := os.ReadDir(ring)
	if err != nil {
		t.Fatal(err)
	}
	listing := make(map[string]ringFileSnapshot, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			t.Fatalf("unexpected directory in ring: %s", e.Name())
		}
		// Skip the ring coordination lock file: Windows mandatory LockFileEx
		// byte-range locks forbid reading a held lock file via another handle.
		if e.Name() == ringLockName {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(ring, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		listing[e.Name()] = ringFileSnapshot{Size: len(raw), SHA256: hex.EncodeToString(sum[:])}
	}
	return listing
}

func TestReplyReapQueueEmptyingRearmsDueAndReaderIsolation(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	now := replyReapNow
	rpSeed(t, store, map[string]ReplyEntry{
		"oldqueued": {LastSeen: reapStamp(now.Add(-40 * 24 * time.Hour))},
		"badqueued": {LastSeen: "junk"},
		"fresh":     {LastSeen: reapStamp(now.Add(-time.Hour))},
	}, map[string][]Envelope{
		"oldqueued": {{Content: "drain-me"}},
		"badqueued": {{Content: "drain-me"}},
	})
	// Initialize the bound while both old entries are queue-protected: the
	// only candidate is fresh's future expiry.
	if err := store.ReapReply(now); err != nil {
		t.Fatal(err)
	}
	if present := reapPresent(t, store, "oldqueued", "badqueued", "fresh"); !present["oldqueued"] || !present["badqueued"] || !present["fresh"] {
		t.Fatalf("queued reap removed protected entries: %v", present)
	}
	// Empty both queues through a queue-only transaction.
	if err := store.Update("drain", func(tx *Tx) error {
		for _, id := range []string{"oldqueued", "badqueued"} {
			_, queues, _ := tx.queue("", id)
			delete(*queues, id)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before, err := store.LoadReply() // old reader snapshot, taken pre-reap
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReapReply(now); err != nil {
		t.Fatal(err)
	}
	if present := reapPresent(t, store, "oldqueued", "badqueued", "fresh"); present["oldqueued"] || present["badqueued"] || !present["fresh"] {
		t.Fatalf("emptied entries not reaped on re-armed bound: %v", present)
	}
	if _, ok := before.Entries["oldqueued"]; !ok {
		t.Fatalf("pre-reap snapshot lost oldqueued; readers must stay isolated")
	}
	if _, ok := before.Entries["badqueued"]; !ok {
		t.Fatalf("pre-reap snapshot lost badqueued; readers must stay isolated")
	}

	// Re-arm again through an entry delta: a newly committed malformed and
	// a newly committed already-old empty-queue entry are both due at once.
	if err := store.WithReplyLock(func(s *ReplyStore) error {
		s.Entries["badnew"] = ReplyEntry{LastSeen: "junk"}
		s.Entries["oldnew"] = ReplyEntry{LastSeen: reapStamp(now.Add(-40 * 24 * time.Hour))}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReapReply(now); err != nil {
		t.Fatal(err)
	}
	if present := reapPresent(t, store, "badnew", "oldnew", "fresh"); present["badnew"] || present["oldnew"] || !present["fresh"] {
		t.Fatalf("delta-committed due entries not reaped: %v", present)
	}
}

func TestReplyReapWithoutPersistentInstanceIsNoop(t *testing.T) {
	f := newMemFixture(t)
	store := f.paths.Store()
	now := replyReapNow
	rpSeed(t, store, map[string]ReplyEntry{
		"old": {LastSeen: reapStamp(now.Add(-40 * 24 * time.Hour))},
	}, nil)
	// No persistent instance is registered for this root: ReapReply must
	// not open the ring or delete anything (the daemon sweep owns it).
	if err := store.ReapReply(now); err != nil {
		t.Fatal(err)
	}
	if present := reapPresent(t, store, "old"); !present["old"] {
		t.Fatalf("transient reap deleted old entry: %v", present)
	}
}
