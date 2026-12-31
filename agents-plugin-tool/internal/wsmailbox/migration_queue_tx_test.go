package wsmailbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Check the committed record as well as the public projection: migration
// queue deltas must not serialize entries or invalidate unrelated contacts.
func migrationQueueTxStep(t *testing.T, p *Persistent, store Store, changed bool, run func() error) {
	t.Helper()
	before := replyEntryTxLoad(t, store)
	_, contactsRev, err := store.LoadContactsReply("target")
	if err != nil {
		t.Fatal(err)
	}
	rev, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	offset, seq := p.in.ring.size, p.in.ring.seq
	if err := run(); err != nil {
		t.Fatal(err)
	}
	after := replyEntryTxLoad(t, store)
	if !reflect.DeepEqual(after.Entries, before.Entries) {
		t.Fatal("migration changed entries/Contacts")
	}
	if ok, err := store.ContactsRevisionMatches(contactsRev); err != nil || !ok {
		t.Fatalf("unrelated contacts invalidated: %v, %v", ok, err)
	}
	next, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	bump := uint64(0)
	if changed {
		bump = 1
	}
	if next.Reply != rev.Reply+bump {
		t.Fatalf("reply revision %d -> %d, want bump %d", rev.Reply, next.Reply, bump)
	}
	if seq != p.in.ring.seq {
		t.Fatal("fixture rotated instead of appending a delta")
	}
	raw, err := os.ReadFile(p.in.ring.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	tail := raw[offset:]
	if !changed {
		if len(tail) != 0 {
			t.Fatalf("no-op appended %q", tail)
		}
		return
	}
	var rec record
	if bytes.Count(tail, []byte{'\n'}) != 1 {
		t.Fatalf("expected one delta, got %q", tail)
	}
	if err := json.Unmarshal(tail, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.State != nil || rec.Reply == nil || len(rec.Reply.Entries) != 0 || len(rec.Reply.Queues) == 0 {
		t.Fatalf("not a queue-only delta: %+v", rec)
	}
}

func TestMigrationQueueTxLifecycleReplayAndLateRecovery(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	rpSeed(t, store, rqSeedEntries(), map[string][]Envelope{"src": {{Content: "source"}}, "dst": {{Content: "destination"}}})
	const op = "src:dst"
	reserve := func() error { return store.ReserveMoveMail(op, "src", "dst", 1) }
	release := func() error { return store.ReleaseMoveMail(op, "dst") }
	transfer := func() error {
		_, err := store.TransferMigrationMail(op, "src", "dst", []Envelope{{Content: "claimed"}})
		return err
	}
	migrationQueueTxStep(t, p, store, true, reserve)
	witness := replyEntryTxLoad(t, store)
	if got := witness.Queues[migrationAdmission+"src"]; len(got) != 1 || got[0] != admissionWitness(op, 1) {
		t.Fatalf("admission witness = %+v", got)
	}
	for _, id := range []string{"src", "dst", migrationAdmission + "src"} {
		checkMigrationClaim(t, store, "", id, false, "")
	}
	migrationQueueTxStep(t, p, store, true, release)
	migrationQueueTxStep(t, p, store, false, release)
	migrationQueueTxStep(t, p, store, true, reserve)
	f.kill(p)
	p = f.open()
	if got := replyEntryTxLoad(t, store); !reflect.DeepEqual(got, witness) {
		t.Fatalf("witness/prefix replay = %+v, want %+v", got, witness)
	}
	migrationQueueTxStep(t, p, store, false, reserve) // Reinstall the runtime fence.
	migrationQueueTxStep(t, p, store, true, transfer)
	staged := replyEntryTxLoad(t, store)
	receipt, pos, err := readReceipt(staged.Queues, op)
	if err != nil || receipt.Source != "src" || receipt.Destination != "dst" || pos != 2 || len(staged.Queues[migrationAdmission+"src"]) != 0 {
		t.Fatalf("receipt = %+v, position %d, %v", receipt, pos, err)
	}
	batch, err := unwrapMail(staged.Queues[migrationBatch+op], nil)
	if err != nil || contents(batch) != "claimed,source,destination" {
		t.Fatalf("private batch = %v, %v", batch, err)
	}
	for _, id := range []string{"src", "dst", migrationBatch + op, migrationReceiptPrefix + op} {
		checkMigrationClaim(t, store, "", id, false, "")
	}
	migrationQueueTxStep(t, p, store, false, transfer)
	f.kill(p)
	p = f.open()
	if got := replyEntryTxLoad(t, store); !reflect.DeepEqual(got, staged) {
		t.Fatalf("receipt/batch replay = %+v, want %+v", got, staged)
	}
	migrationQueueTxStep(t, p, store, false, reserve)
	send := func(content string) error {
		return store.Update("late", func(tx *Tx) error { return tx.Enqueue("", "src", Envelope{Content: content}, nil) })
	}
	migrationQueueTxStep(t, p, store, true, func() error { return send("sweep-late") })
	migrationQueueTxStep(t, p, store, true, transfer) // Repeated claims must not duplicate.
	migrationQueueTxStep(t, p, store, true, func() error { return send("clear-late") })
	migrationQueueTxStep(t, p, store, true, func() error { return store.ClearMigrationReceipt(op) })
	migrationQueueTxStep(t, p, store, false, func() error { return store.ClearMigrationReceipt(op) })
	migrationQueueTxStep(t, p, store, false, release)
	checkMigrationClaim(t, store, "", "dst", false, "claimed,source,sweep-late,clear-late,destination")
	if got := replyEntryTxLoad(t, store); len(got.Queues) != 0 {
		t.Fatalf("private queues survived cleanup: %+v", got.Queues)
	}
}

func TestMigrationQueueTxAppendRollbackKeepsGuardsHoldsAndCapacity(t *testing.T) {
	for _, operation := range []string{"reserve", "release", "transfer", "clear"} {
		t.Run(operation, func(t *testing.T) {
			f := newMemFixture(t)
			p := f.open()
			store := f.paths.Store()
			rpSeed(t, store, rqSeedEntries(), nil)
			srcHold, dstHold := &testQueueHold{held: true}, &testQueueHold{held: true}
			if err := store.Update("seed", func(tx *Tx) error {
				if err := tx.Enqueue("", "src", Envelope{Content: "source"}, srcHold); err != nil {
					return err
				}
				return tx.Enqueue("", "dst", Envelope{Content: "destination"}, dstHold)
			}); err != nil {
				t.Fatal(err)
			}
			const op = "src:dst"
			reserve := func() error { return store.ReserveMoveMail(op, "src", "dst", 1) }
			release := func() error { return store.ReleaseMoveMail(op, "dst") }
			transfer := func() error {
				_, err := store.TransferMigrationMail(op, "src", "dst", []Envelope{{Content: "claimed"}})
				return err
			}
			clear := func() error { return store.ClearMigrationReceipt(op) }
			if operation != "reserve" {
				if err := reserve(); err != nil {
					t.Fatal(err)
				}
			}
			if operation == "clear" {
				if err := transfer(); err != nil {
					t.Fatal(err)
				}
			}
			run := map[string]func() error{"reserve": reserve, "release": release, "transfer": transfer, "clear": clear}[operation]
			before := replyEntryTxLoad(t, store)
			rev, err := store.Revisions()
			if err != nil {
				t.Fatal(err)
			}
			ring := reapRingListing(t, f.ring)
			key := moveKey{op, "dst"}
			guard := p.in.moves["dst"][key]
			remaining := 0
			if guard != nil {
				remaining = guard.remaining
			}
			holds := make(map[queueSlot][]QueueHold)
			for slot, tags := range p.in.queueHolds {
				holds[slot] = append([]QueueHold(nil), tags...)
			}
			srcBefore, dstBefore := *srcHold, *dstHold
			file := p.in.ring.file.Name()
			if err := p.in.ring.file.Close(); err != nil {
				t.Fatal(err)
			}
			if err := run(); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("append error = %v", err)
			}
			if got := replyEntryTxLoad(t, store); !reflect.DeepEqual(got, before) {
				t.Fatal("failed append changed committed entries/queues")
			}
			if got, err := store.Revisions(); err != nil || got != rev {
				t.Fatalf("failed append revisions = %+v, %v", got, err)
			}
			if !reflect.DeepEqual(reapRingListing(t, f.ring), ring) {
				t.Fatal("failed append changed ring bytes")
			}
			if got := p.in.moves["dst"][key]; got != guard || got != nil && got.remaining != remaining {
				t.Fatalf("failed append replaced/charged guard: %+v", got)
			}
			if (guard == nil && len(p.in.moves) != 0) || (guard != nil && p.in.moves["src"][key] != guard) {
				t.Fatal("failed append changed source fence")
			}
			if !reflect.DeepEqual(p.in.queueHolds, holds) || *srcHold != srcBefore || *dstHold != dstBefore {
				t.Fatal("failed append changed hold identity/callbacks")
			}
			// Repair only the injected descriptor failure, retaining the live guards
			// and hold callbacks so the retry exercises the original reservation.
			p.in.ring.file, err = os.OpenFile(file, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				t.Fatal(err)
			}
			migrationQueueTxStep(t, p, store, true, run)
			if operation == "reserve" || operation == "release" {
				if err := release(); err != nil {
					t.Fatal(err)
				}
				checkMigrationClaim(t, store, "", "src", false, "source")
				checkMigrationClaim(t, store, "", "dst", false, "destination")
			} else {
				if err := clear(); err != nil {
					t.Fatal(err)
				}
				if err := release(); err != nil {
					t.Fatal(err)
				}
				checkMigrationClaim(t, store, "", "dst", true, "claimed,source")
				if dstHold.removed != 0 {
					t.Fatal("publication consumed destination hold")
				}
				checkMigrationClaim(t, store, "", "dst", false, "destination")
			}
			if srcHold.queued != 1 || srcHold.removed != 1 || dstHold.queued != 1 || dstHold.removed != 1 {
				t.Fatalf("retry callbacks: source %+v, destination %+v", srcHold, dstHold)
			}
		})
	}
}

func TestMigrationQueueTxConcurrentSend(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	rpSeed(t, store, rqSeedEntries(), nil)
	const op = "src:dst"
	if err := store.ReserveMoveMail(op, "src", "dst", MaxQueueLen-1); err != nil {
		t.Fatal(err)
	}
	entered, release, sent, migrating, migrated := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var sendErr, moveErr error
	var moved bool
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	claims := make([]Envelope, MaxQueueLen-1)
	for i := range claims {
		claims[i].Content = "claimed"
	}
	// Cleanup releases and joins both workers before fixture stores are closed.
	t.Cleanup(func() { <-sent; <-migrated })
	t.Cleanup(unblock)
	go func() {
		defer close(sent)
		sendErr = store.Update("concurrent-send", func(tx *Tx) error {
			if err := tx.Enqueue("", "src", Envelope{Content: "last-slot"}, nil); err != nil {
				close(entered)
				return err
			}
			tx.EditReplyEntry("target", replyReapNow, func(e *ReplyEntry) { e.Cwd = "/sent" })
			close(entered)
			<-release
			return nil
		})
	}()
	go func() {
		defer close(migrated)
		<-entered
		close(migrating)
		moved, moveErr = store.TransferMigrationMail(op, "src", "dst", claims)
	}()
	wstestutil.WaitSignal(t, "send staged under mailbox mutex", entered)
	wstestutil.WaitSignal(t, "migration invoked while send holds mutex", migrating)
	unblock()
	wstestutil.WaitSignal(t, "send committed", sent)
	wstestutil.WaitSignal(t, "migration committed after send", migrated)
	if sendErr != nil || moveErr != nil || !moved {
		t.Fatalf("send=%v, migration moved=%v err=%v", sendErr, moved, moveErr)
	}
	if err := store.Update("over-capacity", func(tx *Tx) error { return tx.Enqueue("", "dst", Envelope{Content: "overflow"}, nil) }); !errors.Is(err, ErrMoveMailCapacity) {
		t.Fatalf("capacity after migration = %v", err)
	}
	if err := store.ClearMigrationReceipt(op); err != nil {
		t.Fatal(err)
	}
	if err := store.ReleaseMoveMail(op, "dst"); err != nil {
		t.Fatal(err)
	}
	var mail []Envelope
	if err := store.Update("claim", func(tx *Tx) error { var err error; mail, err = tx.ClaimQueue("", "dst", false); return err }); err != nil {
		t.Fatal(err)
	}
	if len(mail) != MaxQueueLen || mail[len(mail)-1].Content != "last-slot" {
		t.Fatalf("migration lost/reordered concurrent send: %v", mail)
	}
	for _, env := range mail[:len(mail)-1] {
		if env.Content != "claimed" {
			t.Fatalf("claim prefix = %+v", env)
		}
	}
	want := rqSeedEntries()
	entry := want["target"]
	entry.Cwd = "/sent"
	want["target"] = entry
	if got := replyEntryTxLoad(t, store); !reflect.DeepEqual(got.Entries, want) || len(got.Queues) != 0 {
		t.Fatalf("concurrent send edit/cleanup = %+v", got)
	}
}
