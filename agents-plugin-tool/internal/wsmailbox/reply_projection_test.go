package wsmailbox

import (
	"errors"
	"reflect"
	"sync"
	"testing"
)

// The bounded reply-entry reads must be exact projections of the full
// LoadReply registry: one entry (Contacts cloned, nil/empty preserved),
// its same-lock queue length, and peer metadata for id: contacts only.

func rpSeed(t *testing.T, store Store, entries map[string]ReplyEntry, queues map[string][]Envelope) {
	t.Helper()
	if err := store.WithReplyLock(func(s *ReplyStore) error {
		s.Entries = entries
		s.Queues = queues
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReplyLoadEntryParityWithFullLoad(t *testing.T) {
	f := newMemFixture(t)
	f.open() // held instance: nil-vs-empty Contacts survives only in memory
	store := f.paths.Store()
	peerOK := ReplyEntry{LastSeen: "2026-12-23T09:00:00Z", Harness: "pi", Cwd: "/ok"}
	peerHidden := ReplyEntry{LastSeen: "2026-12-23T08:00:00Z", Harness: "agy", Cwd: "/hidden", Hidden: true}
	target := ReplyEntry{
		LastSeen: "2026-12-23T09:30:00Z", Harness: "pi", Cwd: "/target",
		Contacts: map[string]Contact{
			"id:peerok":      {LastExchange: "2026-12-23T09:00:00Z", Harness: "pi", Cwd: "/ok"},
			"id:peerhidden":  {LastExchange: "2026-12-23T08:00:00Z", Harness: "agy", Cwd: "/hidden"},
			"id:peermissing": {LastExchange: "2026-12-23T07:00:00Z"},
			"named@worktree": {LastExchange: "2026-12-23T06:00:00Z"},
		},
	}
	rpSeed(t, store, map[string]ReplyEntry{
		"target":      target,
		"peerok":      peerOK,
		"peerhidden":  peerHidden,
		"nocontacts":  {LastSeen: "2026-12-23T09:00:00Z"},
		"emptycontct": {LastSeen: "2026-12-23T09:00:00Z", Contacts: map[string]Contact{}},
		"unrelated":   {LastSeen: "2026-12-23T09:00:00Z", Contacts: map[string]Contact{"id:target": {LastExchange: "2026-12-23T09:00:00Z"}}},
	}, map[string][]Envelope{
		"target":    {{Content: "one"}, {Content: "two"}},
		"unrelated": {{Content: "other"}},
	})

	full, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	entry, queueLen, err := store.LoadReplyEntry("target")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(entry, full.Entries["target"]) || queueLen != 2 {
		t.Fatalf("LoadReplyEntry = %+v, %d; want full entry %+v, 2", entry, queueLen, full.Entries["target"])
	}
	entryP, peers, err := store.LoadReplyEntryWithPeers("target")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(entryP, full.Entries["target"]) {
		t.Fatalf("LoadReplyEntryWithPeers entry = %+v; want %+v", entryP, full.Entries["target"])
	}
	wantPeers := map[string]ContactsPeerReply{
		"peerok":      {Present: true, LastSeen: peerOK.LastSeen, Cwd: peerOK.Cwd},
		"peerhidden":  {Present: true, Hidden: true, LastSeen: peerHidden.LastSeen, Cwd: peerHidden.Cwd},
		"peermissing": {},
	}
	if !reflect.DeepEqual(peers, wantPeers) {
		t.Fatalf("peers = %+v; want %+v (named contact must not appear)", peers, wantPeers)
	}
	if snap, _, err := store.LoadContactsReply("target"); err != nil || !reflect.DeepEqual(snap.Contacts, entryP.Contacts) || !reflect.DeepEqual(snap.Peers, peers) {
		t.Fatalf("LoadContactsReply parity: %+v, %v", snap, err)
	}

	// Missing id, nil Contacts, and empty Contacts stay three distinct shapes.
	if e, n, err := store.LoadReplyEntry("missing"); err != nil || n != 0 || e.Contacts != nil || e.LastSeen != "" {
		t.Fatalf("missing entry = %+v, %d, %v; want zero", e, n, err)
	}
	if e, peers, err := store.LoadReplyEntryWithPeers("missing"); err != nil || peers != nil || e.Contacts != nil {
		t.Fatalf("missing WithPeers = %+v, %v, %v; want zero, nil peers", e, peers, err)
	}
	if e, _, _ := store.LoadReplyEntry("nocontacts"); e.Contacts != nil {
		t.Fatalf("nil Contacts became %v", e.Contacts)
	}
	if e, peers, _ := store.LoadReplyEntryWithPeers("emptycontct"); e.Contacts == nil || len(e.Contacts) != 0 || peers != nil {
		t.Fatalf("empty Contacts = %v, peers %v; want empty non-nil, nil peers", e.Contacts, peers)
	}

	// Private clones: mutating a returned entry/peers never reaches the store.
	entry.Contacts["id:peerok"] = Contact{}
	delete(entry.Contacts, "id:peerhidden")
	peers["peerhidden"] = ContactsPeerReply{}
	delete(peers, "peerok")
	again, _, err := store.LoadReplyEntry("target")
	if err != nil || !reflect.DeepEqual(again, full.Entries["target"]) {
		t.Fatalf("store changed through returned entry: %+v, %v", again, err)
	}
	if _, peers2, _ := store.LoadReplyEntryWithPeers("target"); !reflect.DeepEqual(peers2, wantPeers) {
		t.Fatalf("store changed through returned peers: %+v", peers2)
	}
}

func TestReplyLoadEntryUnreadableStore(t *testing.T) {
	boom := errors.New("boom")
	bad := Store{err: boom}
	if full, err := bad.LoadReply(); !errors.Is(err, boom) || len(full.Entries) != 0 {
		t.Fatalf("LoadReply = %+v, %v; want boom", full, err)
	}
	if e, n, err := bad.LoadReplyEntry("target"); !errors.Is(err, boom) || n != 0 || e.Contacts != nil {
		t.Fatalf("LoadReplyEntry = %+v, %d, %v; want boom", e, n, err)
	}
	if e, peers, err := bad.LoadReplyEntryWithPeers("target"); !errors.Is(err, boom) || peers != nil || e.Contacts != nil {
		t.Fatalf("LoadReplyEntryWithPeers = %+v, %v, %v; want boom", e, peers, err)
	}
}

func TestReplyLoadEntryConcurrentWithQueueWrites(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	seed := ReplyEntry{LastSeen: "2026-12-23T09:00:00Z", Contacts: map[string]Contact{"id:peerok": {LastExchange: "2026-12-23T09:00:00Z"}}}
	rpSeed(t, store, map[string]ReplyEntry{
		"target": seed,
		"peerok": {LastSeen: "2026-12-23T09:00:00Z", Hidden: true},
	}, nil)

	const writes = 50
	errCh := make(chan error, 8)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range writes {
			err := store.Update("enqueue", func(tx *Tx) error {
				return tx.Enqueue("", "target", Envelope{Content: "queued"}, nil)
			})
			if err != nil {
				errCh <- err
				return
			}
		}
	}()
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range writes {
				entry, queueLen, err := store.LoadReplyEntry("target")
				if err != nil {
					errCh <- err
					return
				}
				if queueLen < 0 || queueLen > writes || !reflect.DeepEqual(entry.Contacts, seed.Contacts) {
					errCh <- errors.New("torn entry read")
					return
				}
				if _, peers, err := store.LoadReplyEntryWithPeers("target"); err != nil || !peers["peerok"].Hidden {
					errCh <- errors.New("torn peers read")
					return
				}
				if _, err := store.LoadReply(); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	if _, queueLen, err := store.LoadReplyEntry("target"); err != nil || queueLen != writes {
		t.Fatalf("final queueLen = %d, %v; want %d", queueLen, err, writes)
	}
}
