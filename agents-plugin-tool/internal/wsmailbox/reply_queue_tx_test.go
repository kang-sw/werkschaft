package wsmailbox

import (
	"errors"
	"reflect"
	"testing"
)

// Queue-only transactions stage a copyQueues delta and must never feed an
// empty Entries map into diffReply: untouched entries survive, rollback
// discards everything, and entry+queue edits merge in either call order.
// Assertions go through LoadReply/Revisions, not Tx staging fields.

var errReplyQueueTxAbort = errors.New("abort reply queue tx")

func rqSeedEntries() map[string]ReplyEntry {
	return map[string]ReplyEntry{
		"target": {
			LastSeen: "2026-12-23T09:00:00Z",
			Contacts: map[string]Contact{"id:peerok": {LastExchange: "2026-12-23T09:00:00Z"}},
		},
		"peerok": {LastSeen: "2026-12-23T09:00:00Z", Hidden: true},
	}
}

func rqQueueContents(t *testing.T, store Store, id string) string {
	t.Helper()
	full, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	return contents(full.Queues[id])
}

func TestReplyQueueOnlyTxPreservesEntriesRollbackAndRevisions(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	rpSeed(t, store, rqSeedEntries(), map[string][]Envelope{"target": {{Content: "seed"}}})
	wantEntries := rqSeedEntries()

	revBefore, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	// A staged-but-unchanged queue transaction commits no delta at all.
	if err := store.Update("noop", func(tx *Tx) error {
		_, _, _ = tx.queue("", "target")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if rev, _ := store.Revisions(); rev.Reply != revBefore.Reply {
		t.Fatalf("no-change queue tx bumped reply revision %d -> %d", revBefore.Reply, rev.Reply)
	}

	if err := store.Update("enqueue", func(tx *Tx) error {
		return tx.Enqueue("", "target", Envelope{Content: "queued"}, nil)
	}); err != nil {
		t.Fatal(err)
	}
	full, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(full.Entries, wantEntries) {
		t.Fatalf("queue-only commit changed entries: %+v; want %+v", full.Entries, wantEntries)
	}
	if got := contents(full.Queues["target"]); got != "seed,queued" {
		t.Fatalf("queue = %q, want seed,queued", got)
	}
	revAfterCommit, _ := store.Revisions()
	if revAfterCommit.Reply <= revBefore.Reply {
		t.Fatalf("queue-only commit did not bump reply revision: %d -> %d", revBefore.Reply, revAfterCommit.Reply)
	}

	// Rollback: the staged enqueue and a staged entry edit both vanish.
	err = store.Update("rollback", func(tx *Tx) error {
		if err := tx.Enqueue("", "target", Envelope{Content: "rolled-back"}, nil); err != nil {
			return err
		}
		tx.Reply().Entries["peerok"] = ReplyEntry{LastSeen: "rolled-back"}
		return errReplyQueueTxAbort
	})
	if !errors.Is(err, errReplyQueueTxAbort) {
		t.Fatalf("rollback err = %v", err)
	}
	full, err = store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(full.Entries, wantEntries) || contents(full.Queues["target"]) != "seed,queued" {
		t.Fatalf("rollback leaked: entries %+v queue %q", full.Entries, contents(full.Queues["target"]))
	}
	if rev, _ := store.Revisions(); rev.Reply != revAfterCommit.Reply {
		t.Fatalf("rollback bumped reply revision %d -> %d", revAfterCommit.Reply, rev.Reply)
	}
}

func TestReplyQueueTxMergesEntriesAndQueuesEitherOrder(t *testing.T) {
	edited := func() map[string]ReplyEntry {
		entries := rqSeedEntries()
		target := entries["target"]
		target.Contacts["id:peernew"] = Contact{LastExchange: "2026-12-23T09:15:00Z"}
		target.Cwd = "/edited"
		entries["target"] = target
		return entries
	}
	for name, run := range map[string]func(tx *Tx) error{
		// Queue first (incl. a *map replacement), then Reply() adopts the
		// staged queues and its own queue edit appends after them.
		"queue-first": func(tx *Tx) error {
			if err := tx.Enqueue("", "target", Envelope{Content: "from-queue"}, nil); err != nil {
				return err
			}
			_, queues, _ := tx.queue("", "target")
			*queues = AppendQueue(*queues, "peerok", Envelope{Content: "to-peer"})
			reply := tx.Reply()
			reply.Entries = edited()
			reply.Queues["target"] = append(reply.Queues["target"], Envelope{Content: "from-reply"})
			return nil
		},
		// Reply() first, then queue() edits the working copy's queues
		// through the same pointer (replacement map + Enqueue).
		"reply-first": func(tx *Tx) error {
			reply := tx.Reply()
			reply.Entries = edited()
			reply.Queues["target"] = append(reply.Queues["target"], Envelope{Content: "from-reply"})
			_, queues, _ := tx.queue("", "target")
			*queues = AppendQueue(*queues, "target", Envelope{Content: "from-queue"})
			return tx.Enqueue("", "peerok", Envelope{Content: "to-peer"}, nil)
		},
		// Targeted entries and queues are adopted even if generic access
		// occurs inside the edit callback, before its final in-place write.
		"targeted-then-generic": func(tx *Tx) error {
			if err := tx.Enqueue("", "target", Envelope{Content: "from-queue"}, nil); err != nil {
				return err
			}
			tx.EditReplyEntry("target", replyReapNow, func(entry *ReplyEntry) {
				entry.Contacts["id:peernew"] = Contact{LastExchange: "before-adoption"}
				reply := tx.Reply()
				reply.Queues["target"] = append(reply.Queues["target"], Envelope{Content: "from-reply"})
				entry.Contacts["id:peernew"] = Contact{LastExchange: "2026-12-23T09:15:00Z"}
				entry.Cwd = "/edited"
			})
			return tx.Enqueue("", "peerok", Envelope{Content: "to-peer"}, nil)
		},
		"generic-then-targeted": func(tx *Tx) error {
			reply := tx.Reply()
			reply.Entries["target"].Contacts["id:peernew"] = Contact{LastExchange: "before-targeted"}
			reply.Queues["target"] = append(reply.Queues["target"], Envelope{Content: "from-reply"})
			tx.EditReplyEntry("target", replyReapNow, func(entry *ReplyEntry) {
				entry.Contacts["id:peernew"] = Contact{LastExchange: "2026-12-23T09:15:00Z"}
				entry.Cwd = "/edited"
			})
			_, queues, _ := tx.queue("", "target")
			*queues = AppendQueue(*queues, "target", Envelope{Content: "from-queue"})
			return tx.Enqueue("", "peerok", Envelope{Content: "to-peer"}, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			replyEntryTxClock(t, replyReapNow)
			f := newMemFixture(t)
			f.open()
			store := f.paths.Store()
			rpSeed(t, store, rqSeedEntries(), map[string][]Envelope{"target": {{Content: "seed"}}})
			if err := store.Update("merge", run); err != nil {
				t.Fatal(err)
			}
			full, err := store.LoadReply()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(full.Entries, edited()) {
				t.Fatalf("merged entries = %+v; want entry edit kept", full.Entries)
			}
			wantTarget := "seed,from-queue,from-reply"
			if name == "reply-first" || name == "generic-then-targeted" {
				wantTarget = "seed,from-reply,from-queue"
			}
			if got := contents(full.Queues["target"]); got != wantTarget {
				t.Fatalf("target queue = %q, want %q (an edit was lost or duplicated)", got, wantTarget)
			}
			if got := contents(full.Queues["peerok"]); got != "to-peer" {
				t.Fatalf("peer queue = %q, want to-peer", got)
			}
		})
	}
}

func TestReplyQueueOnlyTxHoldsAndRestart(t *testing.T) {
	f := newMemFixture(t)
	persistent := f.open()
	store := f.paths.Store()
	rpSeed(t, store, rqSeedEntries(), nil)

	hold := &testQueueHold{held: true}
	if err := store.Update("enqueue-held", func(tx *Tx) error {
		return tx.Enqueue("", "target", Envelope{Content: "held"}, hold)
	}); err != nil {
		t.Fatal(err)
	}
	if hold.queued != 1 || hold.removed != 0 {
		t.Fatalf("committed hold callbacks = %+v, want one enqueue, no removal", hold)
	}
	rolledBack := &testQueueHold{held: true}
	if err := store.Update("enqueue-rolled-back", func(tx *Tx) error {
		if err := tx.Enqueue("", "target", Envelope{Content: "rolled-back"}, rolledBack); err != nil {
			return err
		}
		return errReplyQueueTxAbort
	}); !errors.Is(err, errReplyQueueTxAbort) {
		t.Fatalf("rollback err = %v", err)
	}
	if rolledBack.queued != 0 {
		t.Fatalf("rolled-back hold was enqueued: %+v", rolledBack)
	}
	if got := rqQueueContents(t, store, "target"); got != "held" {
		t.Fatalf("queue before restart = %q, want held", got)
	}

	f.kill(persistent)
	f.open()
	entry, queueLen, err := store.LoadReplyEntry("target")
	if err != nil || queueLen != 1 || !reflect.DeepEqual(entry, rqSeedEntries()["target"]) {
		t.Fatalf("after restart entry = %+v, queueLen %d, %v", entry, queueLen, err)
	}
	if got := rqQueueContents(t, store, "target"); got != "held" {
		t.Fatalf("queue after restart = %q, want held", got)
	}
}
