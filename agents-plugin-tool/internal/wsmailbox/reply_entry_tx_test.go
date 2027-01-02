package wsmailbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"
)

func replyEntryTxClock(t *testing.T, now time.Time) {
	t.Helper()
	previous := storeNow
	storeNow = func() time.Time { return now }
	t.Cleanup(func() { storeNow = previous })
}

// The generic oracle uses the original publication sequence, including a
// full reap against the same working queues and the publication clock.
func replyEntryTxEdit(tx *Tx, targeted bool, id string, now time.Time, edit func(*ReplyEntry)) {
	if targeted {
		tx.EditReplyEntry(id, now, edit)
		return
	}
	reply := tx.Reply()
	ReapReplyEntries(reply, now)
	entry := reply.Entries[id]
	edit(&entry)
	reply.Entries[id] = entry
}

func replyEntryTxLoad(t *testing.T, store Store) ReplyStore {
	t.Helper()
	reply, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

func replyEntryTxExpiry(p *Persistent) (time.Time, bool) {
	p.in.mu.Lock()
	defer p.in.mu.Unlock()
	return p.in.st.replyExpiryBound, p.in.st.replyExpiryValid
}

func replyEntryTxWantExpiry(t *testing.T, p *Persistent, bound time.Time, valid bool) {
	t.Helper()
	if got, ok := replyEntryTxExpiry(p); !got.Equal(bound) || ok != valid {
		t.Fatalf("expiry = (%v, %v), want (%v, %v)", got, ok, bound, valid)
	}
}

func TestReplyEntryTxGenericParityAndNoops(t *testing.T) {
	now := replyReapNow
	stamp := reapStamp(now)
	for _, tc := range []struct {
		name    string
		missing bool
		initial map[string]Contact
		edit    func(*ReplyEntry)
		want    map[string]Contact
		changed bool
	}{
		{"in-place", false, map[string]Contact{"id:peer": {Cwd: "/before"}}, func(e *ReplyEntry) {
			c := e.Contacts["id:peer"]
			c.Cwd = "/after"
			e.Contacts["id:peer"] = c
		}, map[string]Contact{"id:peer": {Cwd: "/after"}}, true},
		{"nil-noop", false, nil, func(*ReplyEntry) {}, nil, false},
		{"empty-noop", false, map[string]Contact{}, func(*ReplyEntry) {}, map[string]Contact{}, false},
		{"nil-to-empty-noop", false, nil, func(e *ReplyEntry) { e.Contacts = map[string]Contact{} }, nil, false},
		{"empty-to-nil-noop", false, map[string]Contact{}, func(e *ReplyEntry) { e.Contacts = nil }, map[string]Contact{}, false},
		{"remove-last-contact", false, map[string]Contact{"id:peer": {}}, func(e *ReplyEntry) { delete(e.Contacts, "id:peer") }, map[string]Contact{}, true},
		{"missing-starts-zero", true, nil, func(e *ReplyEntry) { e.LastSeen = stamp }, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var generic ReplyStore
			for _, targeted := range []bool{false, true} {
				replyEntryTxClock(t, now)
				f := newMemFixture(t)
				p := f.open()
				store := f.paths.Store()
				entries := map[string]ReplyEntry{"unrelated": {LastSeen: stamp, Contacts: map[string]Contact{"id:other": {Cwd: "/untouched"}}}}
				if !tc.missing {
					entries["owner"] = ReplyEntry{LastSeen: stamp, Contacts: tc.initial}
				}
				rpSeed(t, store, entries, nil)
				before := replyEntryTxLoad(t, store)
				rev, err := store.Revisions()
				if err != nil {
					t.Fatal(err)
				}
				ring := reapRingListing(t, f.ring)
				if err := store.Update("entry-parity", func(tx *Tx) error {
					replyEntryTxEdit(tx, targeted, "owner", now, func(e *ReplyEntry) {
						if tc.missing && !reflect.DeepEqual(*e, ReplyEntry{}) {
							t.Errorf("missing entry starts at %+v", *e)
							return
						}
						if len(tc.initial) > 0 && e.Contacts == nil {
							t.Error("existing Contacts missing before edit")
							return
						}
						tc.edit(e)
						if !reflect.DeepEqual(tx.in.st.Reply, before) {
							t.Error("callback changed committed entries or Contacts")
							return
						}
					})
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				after := replyEntryTxLoad(t, store)
				want := before
				want.Entries["owner"] = ReplyEntry{LastSeen: stamp, Contacts: tc.want}
				if !reflect.DeepEqual(after, want) {
					t.Fatalf("reply = %+v, want %+v", after, want)
				}
				if targeted && !reflect.DeepEqual(after, generic) {
					t.Fatalf("targeted = %+v, generic = %+v", after, generic)
				}
				generic = after
				next, err := store.Revisions()
				if err != nil {
					t.Fatal(err)
				}
				if tc.changed {
					if next.Reply != rev.Reply+1 {
						t.Fatalf("changed entry did not bump revision: %+v -> %+v", rev, next)
					}
					if afterRing := reapRingListing(t, f.ring); reflect.DeepEqual(afterRing, ring) {
						t.Fatalf("changed entry did not append to ring: %v -> %v", ring, afterRing)
					}
				} else {
					if next != rev {
						t.Fatalf("no-op changed revisions: %+v -> %+v", rev, next)
					}
					if afterRing := reapRingListing(t, f.ring); !reflect.DeepEqual(afterRing, ring) {
						t.Fatalf("no-op changed ring bytes: %v -> %v", ring, afterRing)
					}
				}
				// Empty Contacts may decode as nil, so assert logical equality
				// across replay while the in-memory assertion above is exact.
				f.kill(p)
				f.open()
				reopened := replyEntryTxLoad(t, store)
				if diffReply(after, reopened) != nil {
					t.Fatalf("replay differs: %+v -> %+v", after, reopened)
				}
			}
		})
	}
}

func TestReplyEntryTxRollbackEntriesQueuesHoldsAndExpiry(t *testing.T) {
	now := replyReapNow
	for _, failure := range []string{"callback", "append"} {
		for _, generic := range []bool{false, true} {
			t.Run(failure+map[bool]string{false: "/targeted", true: "/generic-adopted"}[generic], func(t *testing.T) {
				replyEntryTxClock(t, now)
				f := newMemFixture(t)
				p := f.open()
				store := f.paths.Store()
				rpSeed(t, store, map[string]ReplyEntry{
					"owner": {LastSeen: reapStamp(now), Contacts: map[string]Contact{"id:peer": {Cwd: "/before"}}},
					"old":   {LastSeen: reapStamp(now.Add(-ReplyRetention - time.Second)), Hidden: true},
					"bad":   {LastSeen: "bad"},
				}, nil)
				held, added := &testQueueHold{held: true}, &testQueueHold{held: true}
				if err := store.Update("seed-held", func(tx *Tx) error {
					return tx.Enqueue("", "owner", Envelope{Content: "held"}, held)
				}); err != nil {
					t.Fatal(err)
				}
				before := replyEntryTxLoad(t, store)
				rev, err := store.Revisions()
				if err != nil {
					t.Fatal(err)
				}
				bound, valid := replyEntryTxExpiry(p)
				ring := reapRingListing(t, f.ring)
				if failure == "append" {
					if err := p.in.ring.file.Close(); err != nil {
						t.Fatal(err)
					}
				}
				err = store.Update("entry-rollback", func(tx *Tx) error {
					if generic {
						tx.Reply()
					}
					claimed, err := tx.ClaimQueue("", "owner", false)
					if err != nil || contents(claimed) != "held" {
						t.Errorf("staged claim = %v, %v", claimed, err)
						return errReplyQueueTxAbort
					}
					tx.EditReplyEntry("owner", now, func(e *ReplyEntry) {
						e.Contacts["id:peer"] = Contact{Cwd: "/rolled-back"}
						e.Hidden = true
					})
					if _, ok := tx.ReplyPeer("old", now); ok {
						t.Error("due deletion not staged")
						return errReplyQueueTxAbort
					}
					if !reflect.DeepEqual(tx.in.st.Reply, before) || tx.in.st.replyExpiryValid != valid || !tx.in.st.replyExpiryBound.Equal(bound) {
						t.Error("entry/expiry staging mutated committed state")
						return errReplyQueueTxAbort
					}
					if err := tx.Enqueue("", "owner", Envelope{Content: "rolled-back"}, added); err != nil {
						return err
					}
					if failure == "callback" {
						return errReplyQueueTxAbort
					}
					return nil
				})
				if failure == "callback" && !errors.Is(err, errReplyQueueTxAbort) || failure == "append" && !errors.Is(err, os.ErrClosed) {
					t.Fatalf("%s error = %v", failure, err)
				}
				if after := replyEntryTxLoad(t, store); !reflect.DeepEqual(after, before) {
					t.Fatalf("failed transaction leaked: %+v -> %+v", before, after)
				}
				if next, err := store.Revisions(); err != nil || next != rev {
					t.Fatalf("failed transaction changed revisions: %+v -> %+v, %v", rev, next, err)
				}
				replyEntryTxWantExpiry(t, p, bound, valid)
				if held.queued != 1 || held.removed != 0 || added.queued != 0 || added.removed != 0 {
					t.Fatalf("rollback hold callbacks: original %+v, added %+v", held, added)
				}
				if holds := p.in.queueHolds[queueSlot{name: "owner"}]; len(holds) != 1 || holds[0] != held {
					t.Fatalf("rollback replaced hold identity: %v", holds)
				}
				if !reflect.DeepEqual(reapRingListing(t, f.ring), ring) {
					t.Fatal("failed transaction changed ring bytes")
				}
				f.kill(p)
				f.open()
				if after := replyEntryTxLoad(t, store); !reflect.DeepEqual(after, before) {
					t.Fatalf("failure persisted across replay: %+v", after)
				}
			})
		}
	}
}

func TestReplyEntryTxDueExpiryDeltaReplay(t *testing.T) {
	now := replyReapNow
	replyEntryTxClock(t, now)
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	rpSeed(t, store, map[string]ReplyEntry{
		"owner":  {LastSeen: reapStamp(now), Contacts: map[string]Contact{"id:peer": {Cwd: "/before"}}},
		"old":    {LastSeen: reapStamp(now.Add(-ReplyRetention - time.Second))},
		"bad":    {LastSeen: "bad"},
		"exact":  {LastSeen: reapStamp(now.Add(-ReplyRetention))},
		"queued": {LastSeen: "bad", Hidden: true},
	}, map[string][]Envelope{"owner": {{Content: "drain"}}, "queued": {{Content: "protected"}}})
	before := p.in.ring.size
	seq := p.in.ring.seq
	rev, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update("entry-replay", func(tx *Tx) error {
		if _, err := tx.ClaimQueue("", "owner", false); err != nil {
			return err
		}
		tx.EditReplyEntry("owner", now, func(e *ReplyEntry) { e.Contacts["id:peer"] = Contact{Cwd: "/after"} })
		return tx.Enqueue("", "owner", Envelope{Content: "new"}, nil)
	}); err != nil {
		t.Fatal(err)
	}
	if p.in.ring.seq != seq {
		t.Fatal("fixture rotated instead of exercising delta replay")
	}
	raw, err := os.ReadFile(p.in.ring.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	var rec record
	if tail := raw[before:]; bytes.Count(tail, []byte{'\n'}) != 1 {
		t.Fatalf("transaction appended %d lines", bytes.Count(tail, []byte{'\n'}))
	} else if err := json.Unmarshal(tail, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Kind != recordTx || rec.State != nil || rec.Reply == nil || len(rec.Reply.Entries) != 3 || len(rec.Reply.Queues) != 1 {
		t.Fatalf("unexpected delta: %+v", rec)
	}
	for _, id := range []string{"old", "bad"} {
		if deletion, present := rec.Reply.Entries[id]; !present || deletion != nil {
			t.Fatalf("%s deletion not serialized: %+v", id, rec.Reply.Entries)
		}
	}
	if d := rec.Reply.Queues["owner"]; d.Drop != 1 || contents(d.Add) != "new" {
		t.Fatalf("queue delta = %+v", d)
	}
	after := replyEntryTxLoad(t, store)
	if _, ok := after.Entries["old"]; ok {
		t.Fatal("old entry survived")
	}
	if _, ok := after.Entries["bad"]; ok {
		t.Fatal("malformed entry survived")
	}
	if _, exact := after.Entries["exact"]; !exact || after.Entries["owner"].Contacts["id:peer"].Cwd != "/after" || !after.Entries["queued"].Hidden || contents(after.Queues["queued"]) != "protected" {
		t.Fatalf("expiry/edit/protection result = %+v", after)
	}
	if next, err := store.Revisions(); err != nil || next.Reply != rev.Reply+1 {
		t.Fatalf("combined delta revisions: %+v -> %+v, %v", rev, next, err)
	}
	replyEntryTxWantExpiry(t, p, now, true)
	f.kill(p)
	p = f.open()
	if reopened := replyEntryTxLoad(t, store); !reflect.DeepEqual(reopened, after) {
		t.Fatalf("real delta replay = %+v, want %+v", reopened, after)
	}
	if err := store.ReapReply(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if present := reapPresent(t, store, "exact", "queued"); present["exact"] || !present["queued"] {
		t.Fatalf("strict boundary after replay: %v", present)
	}
}

func TestReplyEntryTxDirectExpiryAfterStagedClaim(t *testing.T) {
	now := replyReapNow
	for _, generic := range []bool{false, true} {
		for _, stamp := range []string{"bad", reapStamp(now.Add(-ReplyRetention - time.Second))} {
			t.Run(map[bool]string{false: "targeted/", true: "generic/"}[generic]+stamp, func(t *testing.T) {
				replyEntryTxClock(t, now)
				f := newMemFixture(t)
				p := f.open()
				store := f.paths.Store()
				old := ReplyEntry{LastSeen: stamp, Harness: "old", Hidden: true, Contacts: map[string]Contact{"id:stale": {Cwd: "/stale"}}}
				rpSeed(t, store, map[string]ReplyEntry{"caller": old, "peer": old}, nil)
				hold := &testQueueHold{held: true}
				if err := store.Update("seed-protection", func(tx *Tx) error {
					for _, id := range []string{"caller", "peer"} {
						if err := tx.Enqueue("", id, Envelope{Content: "held"}, hold); err != nil {
							return err
						}
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				if err := store.ReapReply(now); err != nil {
					t.Fatal(err)
				}
				replyEntryTxWantExpiry(t, p, time.Time{}, true) // no unprotected candidates
				if err := store.Update("claim-and-republish", func(tx *Tx) error {
					if generic {
						tx.Reply()
					}
					peer, ok := tx.ReplyPeer("peer", now)
					wantPeer := old
					wantPeer.Contacts = nil
					if !ok || !reflect.DeepEqual(peer, wantPeer) {
						t.Errorf("protected peer = %+v, %v", peer, ok)
						return errReplyQueueTxAbort
					}
					for _, id := range []string{"caller", "peer"} {
						claimed, err := tx.ClaimQueue("", id, false)
						if err != nil || contents(claimed) != "held" {
							t.Errorf("claim %s = %v, %v", id, claimed, err)
							return errReplyQueueTxAbort
						}
					}
					// The committed zero bound skips a global pass. Direct
					// checks must still see the emptied working queues.
					tx.EditReplyEntry("caller", now, func(e *ReplyEntry) {
						if !reflect.DeepEqual(*e, ReplyEntry{}) {
							t.Errorf("expired caller retained metadata/Contacts: %+v", *e)
							return
						}
						e.LastSeen, e.Harness = reapStamp(now), "new"
						if peer, ok := tx.ReplyPeer("peer", now); ok || !reflect.DeepEqual(peer, ReplyEntry{}) {
							t.Errorf("emptied peer = %+v, %v", peer, ok)
							return
						}
					})
					if tx.replyExpiryStaged {
						t.Error("protected bound unexpectedly scanned")
						return errReplyQueueTxAbort
					}
					if _, ok := tx.ReplyPeer("peer", now); ok {
						t.Error("staged peer deletion was not visible")
						return errReplyQueueTxAbort
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				want := ReplyStore{SchemaVersion: schemaVersion, Entries: map[string]ReplyEntry{"caller": {LastSeen: reapStamp(now), Harness: "new"}}, Queues: map[string][]Envelope{}}
				if after := replyEntryTxLoad(t, store); !reflect.DeepEqual(after, want) {
					t.Fatalf("direct expiry result = %+v, want %+v", after, want)
				}
				if hold.queued != 2 || hold.removed != 2 {
					t.Fatalf("successful claim callbacks = %+v", hold)
				}
			})
		}
	}
}

func TestReplyEntryTxExpiryBoundRefreshWithoutDeletions(t *testing.T) {
	now := replyReapNow
	for _, mode := range []string{"uninitialized", "stale-due", "future", "protected-uninitialized"} {
		for _, outcome := range []string{"noop", "append-failure", "callback-failure"} {
			for _, generic := range []bool{false, true} {
				t.Run(mode+"/"+outcome+map[bool]string{false: "/targeted", true: "/generic"}[generic], func(t *testing.T) {
					replyEntryTxClock(t, now)
					f := newMemFixture(t)
					p := f.open()
					store := f.paths.Store()
					entry := ReplyEntry{LastSeen: reapStamp(now)}
					if mode == "stale-due" {
						entry.LastSeen = reapStamp(now.Add(-ReplyRetention - time.Hour))
					}
					var queues map[string][]Envelope
					if mode == "protected-uninitialized" {
						entry.LastSeen = "bad"
						queues = map[string][]Envelope{"owner": {{Content: "protect"}}}
					}
					rpSeed(t, store, map[string]ReplyEntry{"owner": entry}, queues)
					if mode == "stale-due" {
						// A real refresh leaves the old conservative bound due.
						if err := store.ReapReply(now.Add(-2 * time.Hour)); err != nil {
							t.Fatal(err)
						}
						if err := store.WithReplyLock(func(reply *ReplyStore) error {
							reply.Entries["owner"] = ReplyEntry{LastSeen: reapStamp(now)}
							return nil
						}); err != nil {
							t.Fatal(err)
						}
						replyEntryTxWantExpiry(t, p, now.Add(-time.Hour), true)
					} else if mode == "future" {
						if err := store.ReapReply(now); err != nil {
							t.Fatal(err)
						}
					}
					before := replyEntryTxLoad(t, store)
					bound, valid := replyEntryTxExpiry(p)
					rev, err := store.Revisions()
					if err != nil {
						t.Fatal(err)
					}
					ring := reapRingListing(t, f.ring)
					if outcome == "append-failure" {
						if err := p.in.ring.file.Close(); err != nil {
							t.Fatal(err)
						}
					}
					err = store.Update("refresh-bound", func(tx *Tx) error {
						if generic {
							tx.Reply()
						}
						tx.EditReplyEntry("owner", now, func(e *ReplyEntry) {
							if outcome != "noop" {
								e.Cwd = "/rolled-back"
							}
						})
						if tx.replyExpiryStaged != (mode != "future") {
							t.Errorf("expiry pass staged = %v for %s", tx.replyExpiryStaged, mode)
							return errReplyQueueTxAbort
						}
						if outcome == "callback-failure" {
							return errReplyQueueTxAbort
						}
						return nil
					})
					switch outcome {
					case "noop":
						if err != nil {
							t.Fatal(err)
						}
						want := now.Add(ReplyRetention)
						if mode == "protected-uninitialized" {
							want = time.Time{}
						}
						replyEntryTxWantExpiry(t, p, want, true)
						// The refreshed gate is consumed by the next transaction.
						if err := store.Update("not-due-again", func(tx *Tx) error {
							tx.EditReplyEntry("owner", now, func(*ReplyEntry) {})
							if tx.replyExpiryStaged {
								t.Error("repeated a completed no-deletion scan")
								return errReplyQueueTxAbort
							}
							return nil
						}); err != nil {
							t.Fatal(err)
						}
					case "callback-failure":
						if !errors.Is(err, errReplyQueueTxAbort) {
							t.Fatalf("callback error = %v", err)
						}
						replyEntryTxWantExpiry(t, p, bound, valid)
					case "append-failure":
						if !errors.Is(err, os.ErrClosed) {
							t.Fatalf("append error = %v", err)
						}
						replyEntryTxWantExpiry(t, p, bound, valid)
					}
					if after := replyEntryTxLoad(t, store); !reflect.DeepEqual(after, before) {
						t.Fatalf("no-deletion transaction changed entries/queues: %+v", after)
					}
					if next, err := store.Revisions(); err != nil || next != rev {
						t.Fatalf("metadata-only/failed transaction changed revisions: %+v -> %+v, %v", rev, next, err)
					}
					if afterRing := reapRingListing(t, f.ring); !reflect.DeepEqual(afterRing, ring) {
						t.Fatalf("metadata-only/failed transaction changed ring bytes: %v -> %v", ring, afterRing)
					}
				})
			}
		}
	}
}

func TestReplyEntryTxStrictDirectExpiryBoundary(t *testing.T) {
	now := replyReapNow
	for _, generic := range []bool{false, true} {
		t.Run(map[bool]string{false: "targeted", true: "generic"}[generic], func(t *testing.T) {
			replyEntryTxClock(t, now)
			f := newMemFixture(t)
			p := f.open()
			store := f.paths.Store()
			entry := ReplyEntry{LastSeen: reapStamp(now.Add(-ReplyRetention)), Hidden: true, Contacts: map[string]Contact{"id:old": {Cwd: "/old"}}}
			rpSeed(t, store, map[string]ReplyEntry{"caller": entry, "peer": entry, "fresh": {LastSeen: reapStamp(now)}}, map[string][]Envelope{
				"caller": {{Content: "protect"}}, "peer": {{Content: "protect"}},
			})
			if err := store.ReapReply(now); err != nil {
				t.Fatal(err)
			}
			replyEntryTxWantExpiry(t, p, now.Add(ReplyRetention), true)
			if err := store.Update("direct-boundary", func(tx *Tx) error {
				if generic {
					tx.Reply()
				}
				for _, id := range []string{"caller", "peer"} {
					if _, err := tx.ClaimQueue("", id, false); err != nil {
						return err
					}
				}
				tx.EditReplyEntry("caller", now, func(e *ReplyEntry) {
					if !reflect.DeepEqual(*e, entry) {
						t.Errorf("caller expired at exact retention: %+v", *e)
						return
					}
				})
				if peer, ok := tx.ReplyPeer("peer", now); !ok || peer.Contacts != nil || peer.LastSeen != entry.LastSeen || !peer.Hidden {
					t.Errorf("peer at exact retention = %+v, %v", peer, ok)
					return errReplyQueueTxAbort
				}
				after := now.Add(time.Nanosecond)
				tx.EditReplyEntry("caller", after, func(e *ReplyEntry) {
					if !reflect.DeepEqual(*e, ReplyEntry{}) {
						t.Errorf("caller survived strict expiry: %+v", *e)
						return
					}
					e.LastSeen = reapStamp(now)
				})
				if peer, ok := tx.ReplyPeer("peer", after); ok || !reflect.DeepEqual(peer, ReplyEntry{}) {
					t.Errorf("peer survived strict expiry: %+v, %v", peer, ok)
					return errReplyQueueTxAbort
				}
				if tx.replyExpiryStaged {
					t.Error("direct checks ignored the future global bound")
					return errReplyQueueTxAbort
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			after := replyEntryTxLoad(t, store)
			if len(after.Entries) != 2 || len(after.Queues) != 0 || !reflect.DeepEqual(after.Entries["caller"], ReplyEntry{LastSeen: reapStamp(now)}) {
				t.Fatalf("strict direct expiry committed = %+v", after)
			}
		})
	}
}

func TestReplyEntryTxOwnDeltasFoldIntoBound(t *testing.T) {
	now := replyReapNow
	for _, view := range []string{"targeted", "generic-first", "generic-adopted"} {
		for _, stamp := range []string{reapStamp(now.Add(-ReplyRetention + time.Hour)), "bad"} {
			t.Run(view+"/"+stamp, func(t *testing.T) {
				replyEntryTxClock(t, now)
				f := newMemFixture(t)
				p := f.open()
				store := f.paths.Store()
				rpSeed(t, store, map[string]ReplyEntry{"owner": {LastSeen: reapStamp(now)}}, nil)
				if err := store.Update("own-delta", func(tx *Tx) error {
					if view == "generic-first" {
						tx.Reply()
					}
					tx.EditReplyEntry("owner", now, func(*ReplyEntry) {})
					if view == "generic-adopted" {
						tx.Reply()
					}
					tx.EditReplyEntry("new", now, func(e *ReplyEntry) { e.LastSeen = stamp })
					tx.EditReplyEntry("owner", now, func(*ReplyEntry) {})
					// A newly malformed staged entry survives another access
					// because the completed pass is not repeated in this Tx.
					if _, ok := tx.replyEntry("new"); !ok {
						t.Error("repeated global scan consumed own staged entry")
						return errReplyQueueTxAbort
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				if stamp == "bad" {
					replyEntryTxWantExpiry(t, p, time.Time{}, false)
				} else {
					replyEntryTxWantExpiry(t, p, now.Add(time.Hour), true)
				}
				if err := store.ReapReply(now.Add(time.Hour + time.Second)); err != nil {
					t.Fatal(err)
				}
				if present := reapPresent(t, store, "new", "owner"); present["new"] || !present["owner"] {
					t.Fatalf("own delta not folded into next reap: %v", present)
				}
			})
		}
	}
}

func TestReplyEntryTxTemporaryQueueProtectionRestoresBound(t *testing.T) {
	now := replyReapNow
	for _, generic := range []bool{false, true} {
		t.Run(map[bool]string{false: "targeted", true: "generic"}[generic], func(t *testing.T) {
			replyEntryTxClock(t, now)
			f := newMemFixture(t)
			p := f.open()
			store := f.paths.Store()
			rpSeed(t, store, map[string]ReplyEntry{
				"owner":     {LastSeen: reapStamp(now)},
				"candidate": {LastSeen: reapStamp(now.Add(-ReplyRetention + time.Hour))},
			}, nil)
			before := replyEntryTxLoad(t, store)
			rev, err := store.Revisions()
			if err != nil {
				t.Fatal(err)
			}
			ring := reapRingListing(t, f.ring)
			if err := store.Update("temporary-protection", func(tx *Tx) error {
				if generic {
					tx.Reply()
				}
				if err := tx.Enqueue("", "candidate", Envelope{Content: "temporary"}, nil); err != nil {
					return err
				}
				tx.EditReplyEntry("owner", now, func(*ReplyEntry) {})
				if !tx.replyExpiryStaged || !tx.replyExpiryBound.Equal(now.Add(ReplyRetention)) {
					t.Errorf("scan did not exclude temporarily protected candidate: %v", tx.replyExpiryBound)
					return errReplyQueueTxAbort
				}
				claimed, err := tx.ClaimQueue("", "candidate", false)
				if err != nil || contents(claimed) != "temporary" {
					t.Errorf("temporary queue claim = %v, %v", claimed, err)
					return errReplyQueueTxAbort
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			replyEntryTxWantExpiry(t, p, now.Add(time.Hour), true)
			if after := replyEntryTxLoad(t, store); !reflect.DeepEqual(after, before) {
				t.Fatalf("temporary queue failed to restore committed state: %+v", after)
			}
			if next, err := store.Revisions(); err != nil || next != rev {
				t.Fatalf("net unchanged queue bumped revisions: %+v -> %+v, %v", rev, next, err)
			}
			if afterRing := reapRingListing(t, f.ring); !reflect.DeepEqual(afterRing, ring) {
				t.Fatalf("net unchanged queue changed ring bytes: %v -> %v", ring, afterRing)
			}
			if err := store.ReapReply(now.Add(time.Hour + time.Second)); err != nil {
				t.Fatal(err)
			}
			if present := reapPresent(t, store, "candidate", "owner"); present["candidate"] || !present["owner"] {
				t.Fatalf("restored queue absence lost expiry candidate: %v", present)
			}
		})
	}
}

func TestReplyEntryTxRotationClockWinsExpiryBound(t *testing.T) {
	now := replyReapNow
	replyEntryTxClock(t, now)
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	warnings := captureRingWarnings(t)
	rpSeed(t, store, map[string]ReplyEntry{
		"owner": {LastSeen: reapStamp(now)},
		"early": {LastSeen: reapStamp(now.Add(-ReplyRetention + time.Hour))},
	}, nil)
	seq := p.in.ring.seq
	// Force the next successful append through the real maybeRotate path.
	// Its store clock is later than the supplied publication clock.
	storeNow = func() time.Time { return now.Add(2 * time.Hour) }
	if err := store.Update("rotation-bound", func(tx *Tx) error {
		tx.in.ring.sinceSnapshot = tx.in.ring.rotationThreshold()
		tx.EditReplyEntry("owner", now, func(e *ReplyEntry) { e.Cwd = "/after" })
		if !tx.replyExpiryBound.Equal(now.Add(time.Hour)) {
			t.Errorf("publication scan used the wrong clock: %v", tx.replyExpiryBound)
			return errReplyQueueTxAbort
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if p.in.ring.seq != seq+1 {
		t.Fatal("transaction did not rotate")
	}
	if present := reapPresent(t, store, "early", "owner"); present["early"] || !present["owner"] {
		t.Fatalf("rotation did not reap at store clock: %v", present)
	}
	replyEntryTxWantExpiry(t, p, now.Add(ReplyRetention), true)
	if got := warnings(); len(got) != 0 {
		t.Fatalf("rotation warnings: %v", got)
	}
	f.kill(p)
	p = f.open()
	if after := replyEntryTxLoad(t, store); len(after.Entries) != 1 || after.Entries["owner"].Cwd != "/after" {
		t.Fatalf("rotation snapshot replay = %+v", after)
	}
}

func TestReplyEntryTxPeerReadsCurrentView(t *testing.T) {
	now := replyReapNow
	for _, view := range []string{"targeted", "generic-first", "generic-adopted"} {
		t.Run(view, func(t *testing.T) {
			replyEntryTxClock(t, now)
			f := newMemFixture(t)
			f.open()
			store := f.paths.Store()
			peer := ReplyEntry{LastSeen: reapStamp(now), Harness: "pi", Cwd: "/committed", Hidden: true, Contacts: map[string]Contact{"id:private": {Cwd: "/private"}}}
			rpSeed(t, store, map[string]ReplyEntry{"owner": {LastSeen: reapStamp(now)}, "peer": peer}, nil)
			if err := store.Update("peer-view", func(tx *Tx) error {
				assertPeer := func(id string, want ReplyEntry, present bool) {
					t.Helper()
					got, ok := tx.ReplyPeer(id, now)
					want.Contacts = nil
					if ok != present || !reflect.DeepEqual(got, want) {
						t.Errorf("peer %s = %+v, %v, want %+v, %v", id, got, ok, want, present)
						return
					}
				}
				assertPeer("peer", peer, true)
				assertPeer("missing", ReplyEntry{}, false)
				if view == "generic-first" {
					full := tx.Reply()
					e := full.Entries["peer"]
					e.Cwd = "/generic"
					full.Entries["peer"] = e
					peer.Cwd = e.Cwd
					assertPeer("peer", peer, true)
				}
				tx.EditReplyEntry("peer", now, func(e *ReplyEntry) {
					e.Cwd = "/targeted"
					e.Contacts["id:private"] = Contact{Cwd: "/edited"}
					if view == "generic-adopted" {
						tx.Reply()
					}
				})
				peer.Cwd = "/targeted"
				tx.EditReplyEntry("owner", now, func(e *ReplyEntry) {
					assertPeer("peer", peer, true)
					assertPeer("missing", ReplyEntry{}, false)
					if e.Contacts == nil {
						e.Contacts = map[string]Contact{}
					}
					e.Contacts["id:peer"] = Contact{Cwd: peer.Cwd}
				})
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			after := replyEntryTxLoad(t, store)
			if after.Entries["peer"].Contacts["id:private"].Cwd != "/edited" || after.Entries["owner"].Contacts["id:peer"].Cwd != "/targeted" {
				t.Fatalf("peer reads changed Contacts or missed staged edit: %+v", after)
			}
		})
	}
}
