package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func migrationTestMailbox(t *testing.T) (*SessionMigrationStores, wsmailbox.Paths, func()) {
	t.Helper()
	setupMailboxTestEnv(t)
	dir := t.TempDir()
	mail := NewLeadMailbox(dir)
	t.Cleanup(mail.server.Close)
	paths := mail.server.mailboxPaths()
	open := func() *wsmailbox.Persistent {
		t.Helper()
		p, err := wsmailbox.OpenPersistent(paths)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := p.Close(); err != nil {
				t.Error(err)
			}
		})
		return p
	}
	p := open()
	reopen := func() {
		t.Helper()
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		p = open()
	}
	return NewSessionMigrationStores(SessionMigrationStoresOptions{DashboardDir: dir, Mailbox: mail}), paths, reopen
}

func TestSessionMigrationReceiptReplayFIFO(t *testing.T) {
	stores, paths, reopen := migrationTestMailbox(t)
	store := paths.Store()
	ctx := context.Background()
	const owner, dst = "migration-source", "destination"
	src := wsmailbox.ReplyID(owner)
	opID := src + ":" + dst
	key := "_ws_migration_receipt:" + opID
	path, err := paths.Machine()
	if err != nil {
		t.Fatal(err)
	}
	seed := func(namedText string) {
		t.Helper()
		if err := store.Update("seed", func(tx *wsmailbox.Tx) error {
			named, err := tx.Named(path)
			if err != nil {
				return err
			}
			named.Presence["owned"] = wsmailbox.Presence{Name: "owned", Owner: owner, Scope: wsmailbox.ScopeMachine}
			if err := tx.Enqueue("", src, wsmailbox.Envelope{Content: "same"}, nil); err != nil {
				return err
			}
			return tx.Enqueue(path, "owned", wsmailbox.Envelope{Content: namedText}, nil)
		}); err != nil {
			t.Fatal(err)
		}
	}
	sendDst := func(body string) {
		t.Helper()
		if err := store.Update("send", func(tx *wsmailbox.Tx) error {
			return tx.Enqueue("", dst, wsmailbox.Envelope{Content: body}, nil)
		}); err != nil {
			t.Fatal(err)
		}
	}
	claimed := []string{"claimed", "same", "same"}
	seed("first named")
	sendDst("existing destination")

	// No commit before restart. Recovery must still deliver every claim.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := stores.TransferMail(cancelled, opID, src, dst, claimed); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled transfer = %v", err)
	}
	reopen()
	if err := stores.TransferMail(ctx, opID, src, dst, claimed); err != nil {
		t.Fatal(err)
	}
	// Restart after commit with stale Record.Mail and new source arrivals.
	reopen()
	seed("late named")
	if err := stores.TransferMail(ctx, opID, src, dst, claimed); err != nil {
		t.Fatal(err)
	}
	sendDst("post commit")
	reopen()
	before, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.TransferMail(ctx, opID, src, dst, claimed); err != nil {
		t.Fatal(err)
	}
	after, err := store.Revisions()
	if err != nil || before.State != after.State {
		t.Fatalf("empty replay changed revisions %v -> %v, err %v", before, after, err)
	}
	reply, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	named, err := store.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Queues[src]) != 0 || len(named.Queues["owned"]) != 0 {
		t.Fatal("source queues were not drained")
	}
	assertMoveFenced(t, store, "", dst)
	assertMoveFenced(t, store, "", key)
	assertMoveFenced(t, store, "", "_ws_migration_batch:"+opID)
	if len(reply.Queues[key]) != 1 {
		t.Fatalf("receipt = %+v", reply.Queues[key])
	}
	receipt := reply.Queues[key][0]
	if _, ok := reply.Entries[key]; ok || receipt.From != "" || receipt.ReplyTo != "" || !receipt.UndeliveredNotified {
		t.Fatalf("public receipt entry or sender: %+v", receipt)
	}
	var fields map[string]string
	if err := json.Unmarshal([]byte(receipt.Content), &fields); err != nil || len(fields) != 4 ||
		fields["op_id"] != opID || fields["src_reply_id"] != src || fields["dst_reply_id"] != dst {
		t.Fatalf("receipt payload = %s, err %v", receipt.Content, err)
	}
	if _, err := time.Parse(time.RFC3339Nano, fields["transferred_at"]); err != nil {
		t.Fatal(err)
	}
	if ids, err := stores.MailReceiptIDs(ctx); err != nil || !slices.Equal(ids, []string{opID}) {
		t.Fatalf("private receipt IDs = %v, err %v", ids, err)
	}
	sub := stores.mailbox.wake.Subscribe()
	defer sub.Close()
	if err := stores.ClearMailReceipt(ctx, opID); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "standalone receipt published", sub.Hard())
	reply, err = store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, env := range reply.Queues[dst] {
		got = append(got, env.Content)
	}
	want := []string{"claimed", "same", "same", "same", "first named", "same", "late named", "existing destination", "post commit"}
	if !slices.Equal(got, want) {
		t.Fatalf("destination = %q, want %q", got, want)
	}
	reopen()
	cleared, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if len(cleared.Queues) != 1 || !slices.Equal(cleared.Queues[dst], reply.Queues[dst]) {
		t.Fatalf("receipt cleanup changed mail or left private queue: %+v", cleared.Queues)
	}
}

func TestSessionMigrationReceiptPrivateAfterDelivery(t *testing.T) {
	stores, paths, reopen := migrationTestMailbox(t)
	root := t.TempDir()
	initGit(t, root)
	s := NewServer(root, "test")
	defer s.Close()
	user := mailboxLogin(t, s, 1, root)
	store := paths.Store()
	ctx := context.Background()
	transfer := func() {
		t.Helper()
		if err := stores.TransferMail(ctx, "src:dst", "src", "dst", []string{"claimed"}); err != nil {
			t.Fatal(err)
		}
	}
	// R1 published directly alongside a surviving receipt. Recreate that
	// on-disk state, then actually consume it before recovery.
	if err := store.WithReplyLock(func(rs *wsmailbox.ReplyStore) error {
		rs.Queues["dst"] = []wsmailbox.Envelope{{Content: "claimed"}}
		rs.Queues["_ws_migration_receipt:src:dst"] = []wsmailbox.Envelope{{
			Label: "1", UndeliveredNotified: true,
			Content: `{"op_id":"src:dst","src_reply_id":"src","dst_reply_id":"dst","transferred_at":"2026-12-14T12:00:00Z"}`,
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	assertMoveClaim(t, store, "", "dst", true, "claimed")
	reopen()
	transfer()
	reply, err := store.LoadReply()
	if err != nil || len(reply.Queues) != 1 || len(reply.Queues["_ws_migration_receipt:src:dst"]) != 1 {
		t.Fatalf("expected only the private receipt after replay: %+v, err %v", reply.Queues, err)
	}
	// Exercise the scanner and peer listing with a live private batch
	// alongside the consumed R1 receipt.
	if err := stores.TransferMail(ctx, "newsrc:newdst", "newsrc", "newdst", []string{"pending"}); err != nil {
		t.Fatal(err)
	}
	assertMoveFenced(t, store, "", "newdst")
	peers := lookupPeersJSON(t, s, 2, user, "machine")
	if len(peers.Peers) != 0 || len(peers.Correspondents) != 0 {
		t.Fatalf("receipt exposed via peers: %+v", peers)
	}
	sweep, err := wsmailbox.NewUndeliveredSweep(paths)
	if err != nil {
		t.Fatal(err)
	}
	path, err := paths.ReplyRegistry()
	if err != nil {
		t.Fatal(err)
	}
	posted, next, err := sweep.Sweep(wsmailbox.QueueStore{Path: path}, time.Now(), 0)
	if err != nil || posted != 0 || !next.IsZero() {
		t.Fatalf("receipt scanner posted %d, next %v, err %v", posted, next, err)
	}
}

func TestSessionMigrationTransferHoldsAndRollback(t *testing.T) {
	stores, paths, _ := migrationTestMailbox(t)
	store := paths.Store()
	hold := &peekTestQueueHold{}
	hold.held.Store(true)
	if err := store.Update("seed", func(tx *wsmailbox.Tx) error {
		return tx.Enqueue("", "dst", wsmailbox.Envelope{Content: "held"}, hold)
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, body := range []string{"first", "second"} {
		if err := store.Update("seed", func(tx *wsmailbox.Tx) error {
			return tx.Enqueue("", "src", wsmailbox.Envelope{Content: body}, nil)
		}); err != nil {
			t.Fatal(err)
		}
		if err := stores.TransferMail(ctx, "src:dst", "src", "dst", nil); err != nil {
			t.Fatal(err)
		}
	}
	assertMoveFenced(t, store, "", "dst")
	if err := stores.ClearMailReceipt(ctx, "src:dst"); err != nil {
		t.Fatal(err)
	}
	visible, err := store.ReplyQueueAutomatic("dst")
	if err != nil || len(visible) != 2 || visible[0].Content != "first" || visible[1].Content != "second" {
		t.Fatalf("automatic queue = %+v, err %v", visible, err)
	}
	// Stage the same three entries again. A reversal while a forward
	// receipt exists must retain that receipt through rollback.
	if err := stores.TransferMail(ctx, "src:dst", "src", "dst", nil); err != nil {
		t.Fatal(err)
	}
	assertMoveFenced(t, store, "", "dst")
	if err := stores.TransferMail(ctx, "", "dst", "src", nil); err != nil {
		t.Fatal(err)
	}
	reply, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if q := reply.Queues["src"]; len(q) != 3 || q[0].Content != "first" || q[1].Content != "second" || q[2].Content != "held" ||
		len(reply.Queues) != 2 || len(reply.Queues["_ws_migration_receipt:src:dst"]) != 1 {
		t.Fatalf("rollback changed receipt or lost mail: %+v", reply.Queues)
	}
	if err := stores.ClearMailReceipt(ctx, "src:dst"); err != nil {
		t.Fatal(err)
	}
	assertMoveClaim(t, store, "", "src", true, "first", "second", "held")
	assertMoveClaim(t, store, "", "dst", false)
}

func TestSessionMigrationReceiptPreservesFullQueueOnReopen(t *testing.T) {
	stores, paths, reopen := migrationTestMailbox(t)
	store := paths.Store()
	if err := store.Update("seed", func(tx *wsmailbox.Tx) error {
		for range 200 {
			if err := tx.Enqueue("", "src", wsmailbox.Envelope{Content: "queued"}, nil); err != nil {
				return err
			}
		}
		return tx.Enqueue("", "dst", wsmailbox.Envelope{Content: "tail"}, nil)
	}); err != nil {
		t.Fatal(err)
	}
	before, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := stores.TransferMail(context.Background(), "src:dst", "src", "dst", []string{"claimed"}); !errors.Is(err, wsagent.ErrMoveMailCapacity) {
			t.Fatalf("202-envelope transfer = %v, want capacity refusal", err)
		}
		reopen()
		after, err := store.LoadReply()
		if err != nil || len(after.Queues) != 2 || !slices.Equal(after.Queues["src"], before.Queues["src"]) ||
			!slices.Equal(after.Queues["dst"], before.Queues["dst"]) {
			t.Fatalf("refusal or reopen changed queues: %+v, err %v", after.Queues, err)
		}
	}
}

func TestSessionMigrationUnchangedOversizeExport(t *testing.T) {
	_, paths, reopen := migrationTestMailbox(t)
	store := paths.Store()
	// Simulate a queue already accepted by R1, independent of Move admission.
	mail := []wsmailbox.Envelope{{Content: "claimed"}}
	for range 200 {
		mail = append(mail, wsmailbox.Envelope{Content: "queued"})
	}
	mail = append(mail, wsmailbox.Envelope{Content: "tail"})
	if err := store.Update("restore", func(tx *wsmailbox.Tx) error {
		tx.PrependReply("dst", mail)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reopen()
	if got, err := store.ReplyQueue("dst"); err != nil || !slices.Equal(got, mail) {
		t.Fatalf("unchanged export restored %d of %d messages, err %v", len(got), len(mail), err)
	}
}
