package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// v0.55.8 (3e8e6b207d60), legacy.go:214-241,398-408,461-464. For a
// graceful export the marked file is its own baseline and equals the ring.
// The multiset delta is empty, but even then the old importer keeps only
// the newest 200 entries of EACH queue. Pin this independently of both
// MaxQueueLen and the current unchanged-export fast path.
type legacyMoveQueues map[string][]wsmailbox.Envelope

func (q legacyMoveQueues) importExport() int {
	dropped := 0
	for name, entries := range q {
		if excess := len(entries) - 200; excess > 0 {
			dropped += excess
			q[name] = entries[excess:]
		}
	}
	return dropped
}

// queue_holds.go:47-55,110-122 and store.go:304-314 at the same revision.
// A newly opened old daemon has no in-memory holds. Automatic and explicit
// claims both take the entire addressed queue. Ordinary sends evict oldest.
func (q legacyMoveQueues) claim(name string) []wsmailbox.Envelope {
	got := q[name]
	delete(q, name)
	return got
}

func (q legacyMoveQueues) send(name, text string) {
	mail := append(q[name], wsmailbox.Envelope{Content: text})
	q[name] = mail[max(0, len(mail)-200):]
}

// Use real shutdown exports, import-clear, ring commits and re-export.
// Supply the legacy queue result from the marked files directly so the
// current opener's unchanged-export shortcut cannot mask a legacy trim.
func runLegacyMoveMailbox(t *testing.T, paths wsmailbox.Paths, reopen func(), wantDropped int, old func(reply, named legacyMoveQueues)) {
	t.Helper()
	p, err := wsmailbox.OpenPersistent(paths)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	replyPath, err := paths.ReplyRegistry()
	if err != nil {
		t.Fatal(err)
	}
	namedPath, err := paths.Machine()
	if err != nil {
		t.Fatal(err)
	}
	reply, err := wsmailbox.LoadReplyFile(replyPath)
	if err != nil || reply.ExportMark == "" || len(reply.Queues) == 0 {
		t.Fatalf("missing marked reply export, err %v", err)
	}
	named, err := wsmailbox.LoadFile(namedPath)
	if err != nil || len(named.Queues) > 0 && named.ExportMark == "" {
		t.Fatalf("invalid named export, err %v", err)
	}
	for _, queues := range []legacyMoveQueues{reply.Queues, named.Queues} {
		for name, entries := range queues {
			if !strings.HasPrefix(name, "_ws_migration_") {
				continue
			}
			_, advertised := named.Presence[name]
			if _, public := reply.Entries[name]; public || advertised {
				t.Fatalf("private queue advertised: %q", name)
			}
			for _, env := range entries {
				if !env.UndeliveredNotified || env.From != "" || env.ReplyTo != "" {
					t.Fatalf("private queue %q exposes sender or notification", name)
				}
			}
		}
	}
	legacy, err := wsmailbox.OpenPersistent(paths)
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.CloseBeforeTempDir(t, legacy.Close)
	store := paths.Store()
	if cur, err := store.LoadReply(); err != nil || !reflect.DeepEqual(cur.Queues, reply.Queues) {
		t.Fatalf("ring differs from marked reply export: %v", err)
	}
	if cur, err := store.Load(namedPath); err != nil || !reflect.DeepEqual(cur.Queues, named.Queues) {
		t.Fatalf("ring differs from marked named export: %v", err)
	}
	if cleared, err := wsmailbox.LoadReplyFile(replyPath); err != nil || len(cleared.Queues) != 0 {
		t.Fatalf("legacy reply import did not clear file: %v", err)
	}
	if cleared, err := wsmailbox.LoadFile(namedPath); err != nil || len(cleared.Queues) != 0 {
		t.Fatalf("legacy named import did not clear file: %v", err)
	}
	dropped := legacyMoveQueues(reply.Queues).importExport() + legacyMoveQueues(named.Queues).importExport()
	if dropped != wantDropped {
		t.Fatalf("legacy import trimmed %d envelopes, want %d", dropped, wantDropped)
	}
	commit := func(op string) {
		t.Helper()
		if err := store.Update(op, func(tx *wsmailbox.Tx) error {
			tx.Reply().Queues = reply.Queues
			scope, err := tx.Named(namedPath)
			if err != nil {
				return err
			}
			scope.Queues = named.Queues
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	commit("import")
	old(reply.Queues, named.Queues)
	commit("legacy activity")
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	reopen()
}

func TestSessionMigrationLegacyTrimControl(t *testing.T) {
	_, paths, reopen := migrationTestMailbox(t)
	store := paths.Store()
	// The same unchanged export preserved on R2 must lose its first two
	// entries on the simulated old open, then one more on ordinary send.
	want := moveMessages(202)
	mail := make([]wsmailbox.Envelope, len(want))
	for i, text := range want {
		mail[i].Content = text
	}
	if err := store.Update("restore", func(tx *wsmailbox.Tx) error {
		tx.PrependReply("dst", mail)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	runLegacyMoveMailbox(t, paths, reopen, 2, func(reply, named legacyMoveQueues) {
		reply.send("dst", "old send")
	})
	assertMoveClaim(t, store, "", "dst", false, append(want[3:], "old send")...)
}

func moveTestMeta(t *testing.T, dir string, opts wsmeta.Options) *wsmeta.Store {
	t.Helper()
	meta, err := wsmeta.Open(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.CloseBeforeTempDir(t, meta.Close)
	if _, err := meta.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	return meta
}

func assertMoveRetry(t *testing.T, meta *wsmeta.Store, stores *SessionMigrationStores, retry wsmeta.SessionMigrationRetry, receipt bool) {
	t.Helper()
	ctx := context.Background()
	if rows, err := meta.SessionMigrationRetries(ctx); err != nil || !reflect.DeepEqual(rows, []wsmeta.SessionMigrationRetry{retry}) {
		t.Fatalf("pending retries=%+v, err=%v", rows, err)
	}
	var want []string
	if receipt {
		want = []string{retry.OpID}
	}
	if ids, err := stores.MailReceiptIDs(ctx); err != nil || !slices.Equal(ids, want) {
		t.Fatalf("receipt IDs=%v want=%v err=%v", ids, want, err)
	}
}

func recoverMoveMailbox(t *testing.T, dir string, meta *wsmeta.Store, stores wsagent.SessionMigrationStores) {
	t.Helper()
	snap, err := meta.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	runner := wsagent.NewRunner(wsagent.Options{Dir: dir, SessionMigration: stores, Log: io.Discard})
	runner.SetMeta(meta, snap)
	runner.Start(nil)
	runner.Close()
}

func TestSessionMigrationActiveDowngrade(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		claims, queued       int
		beforeSweep, oldSend bool
	}{
		{"passive full batch", 1, 199, false, false},
		{"active full batch", 1, 199, false, true},
		{"admission witness before first sweep", 200, 0, true, true},
		{"below capacity", 1, 197, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stores, paths, reopen := migrationTestMailbox(t)
			ctx, store := context.Background(), paths.Store()
			const src, dst, op = "src", "dst", "src:dst"
			var fail atomic.Bool
			fault := errors.New("reject durable retry deletion")
			meta := moveTestMeta(t, stores.dashboardDir, wsmeta.Options{Fault: func(stage string) error {
				if stage == "before-commit" && fail.CompareAndSwap(true, false) {
					return fault
				}
				return nil
			}})
			texts := moveMessages(tc.claims + tc.queued)
			claims := texts[:tc.claims]
			raw, err := json.Marshal(wsagent.Record{ReplyID: src, Mail: claims})
			if err != nil {
				t.Fatal(err)
			}
			if err := meta.PutRecord(ctx, src, "gen", raw); err != nil {
				t.Fatal(err)
			}
			sendMoveMail(t, store, "", src, texts[tc.claims:]...)
			retry := wsmeta.SessionMigrationRetry{OpID: op, SourceReplyID: src, TargetReplyID: dst, ClaimedMail: claims, CreatedAt: 1}
			if err := stores.ReserveMoveMail(ctx, op, src, dst, len(claims)); err != nil {
				t.Fatal(err)
			}
			if err := meta.BeginSessionMigrationWithClaims(ctx, retry); err != nil {
				t.Fatal(err)
			}
			if err := meta.DeleteSession(ctx, src); err != nil {
				t.Fatal(err)
			}
			if !tc.beforeSweep {
				if err := stores.TransferMail(ctx, op, src, dst, claims); err != nil {
					t.Fatal(err)
				}
				if err := stores.TransferMail(ctx, op, src, dst, nil); err != nil {
					t.Fatal(err)
				}
				fail.Store(true)
				err := meta.CompleteSessionMigration(ctx, op)
				if !errors.Is(err, fault) {
					t.Fatalf("failed settlement = %v", err)
				}
			}
			assertMoveRetry(t, meta, stores, retry, !tc.beforeSweep)
			if err := meta.Close(); err != nil {
				t.Fatal(err)
			}
			runLegacyMoveMailbox(t, paths, reopen, 0, func(reply, named legacyMoveQueues) {
				if tc.oldSend {
					// No drain first: an exposed full queue would evict its head.
					reply.send(dst, "old suffix")
					texts = append(texts, "old suffix")
				}
			})
			meta = moveTestMeta(t, stores.dashboardDir, wsmeta.Options{})
			assertMoveRetry(t, meta, stores, retry, !tc.beforeSweep)
			recoverMoveMailbox(t, stores.dashboardDir, meta, stores)
			if rows, err := meta.SessionMigrationRetries(ctx); err != nil || len(rows) != 0 {
				t.Fatalf("unsettled retries=%+v, err=%v", rows, err)
			}
			if ids, err := stores.MailReceiptIDs(ctx); err != nil || len(ids) != 0 {
				t.Fatalf("surviving receipts=%v, err=%v", ids, err)
			}
			// Even the logical 201-message result must remain safe for a
			// second legacy import before it is consumed.
			runLegacyMoveMailbox(t, paths, reopen, 0, func(reply, named legacyMoveQueues) {})
			assertMoveClaim(t, store, "", dst, true, texts...)
			reopen()
			assertMoveClaim(t, store, "", dst, false)
			assertMoveClaim(t, store, "", src, false)
			if rs, err := store.LoadReply(); err != nil || len(rs.Queues) != 0 {
				t.Fatalf("leftover private mail: %v, err %v", rs.Queues, err)
			}
		})
	}
}

// Fail precisely the first startup transfer while keeping the real
// reservation, recipient fences and mailbox underneath the runner.
type failStartupTransfer struct {
	*SessionMigrationStores
	calls int
}

func (s *failStartupTransfer) TransferMail(ctx context.Context, op, src, dst string, claims []string) error {
	s.calls++
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	return s.SessionMigrationStores.TransferMail(cancelled, op, src, dst, claims)
}

func TestSessionMigrationFailedSweepsFIFO(t *testing.T) {
	stores, paths, reopen := migrationTestMailbox(t)
	ctx, store := context.Background(), paths.Store()
	src, dst := wsmailbox.ReplyID("source"), wsmailbox.ReplyID("recipient")
	op := src + ":" + dst
	meta := moveTestMeta(t, stores.dashboardDir, wsmeta.Options{})
	path, err := paths.Machine()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WithLock(path, func(named *wsmailbox.StoreFile) error {
		for _, owner := range []string{"source", "recipient"} {
			named.Presence[owner] = wsmailbox.Presence{Name: owner, Owner: owner, Scope: wsmailbox.ScopeMachine}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sendMoveMail(t, store, "", src, "first")
	sendMoveMail(t, store, path, "recipient", "own named")
	claims := []string{"claimed", "same", "same"}
	retry := wsmeta.SessionMigrationRetry{OpID: op, SourceReplyID: src, TargetReplyID: dst, ClaimedMail: claims, CreatedAt: 1}
	if err := stores.ReserveMoveMail(ctx, op, src, dst, len(claims)); err != nil {
		t.Fatal(err)
	}
	if err := meta.BeginSessionMigration(ctx, retry); err != nil {
		t.Fatal(err)
	}
	if err := stores.TransferMail(ctx, op, src, dst, claims); err != nil {
		t.Fatal(err)
	}
	sendMoveMail(t, store, "", src, "late")
	sendMoveMail(t, store, path, "source", "late named")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := stores.TransferMail(cancelled, op, src, dst, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("second sweep = %v", err)
	}
	checkFences := func() {
		t.Helper()
		assertMoveRetry(t, meta, stores, retry, true)
		assertMoveFenced(t, store, "", src)
		assertMoveFenced(t, store, "", dst)
		assertMoveFenced(t, store, path, "source")
		assertMoveFenced(t, store, path, "recipient")
	}
	checkFences()
	runLegacyMoveMailbox(t, paths, reopen, 0, func(reply, named legacyMoveQueues) {
		for _, id := range []string{src, dst} {
			if q := reply.claim(id); len(q) != 0 {
				t.Fatalf("old watcher drained %s: %v", id, q)
			}
		}
		for _, id := range []string{"source", "recipient"} {
			if q := named.claim(id); len(q) != 0 {
				t.Fatalf("old named claim drained %s: %v", id, q)
			}
		}
		reply.send(dst, "old suffix")
	})
	failed := &failStartupTransfer{SessionMigrationStores: stores}
	recoverMoveMailbox(t, stores.dashboardDir, meta, failed)
	if failed.calls != 1 {
		t.Fatalf("startup made %d transfer attempts", failed.calls)
	}
	checkFences()
	sendMoveMail(t, store, "", dst, "newer")
	checkFences()
	reopen()
	recoverMoveMailbox(t, stores.dashboardDir, meta, stores)
	assertMoveClaim(t, store, "", dst, false, "claimed", "same", "same", "first", "late", "late named", "old suffix", "newer")
	assertMoveClaim(t, store, path, "recipient", true, "own named")
	reopen()
	recoverMoveMailbox(t, stores.dashboardDir, meta, stores)
	assertMoveClaim(t, store, "", src, true)
	assertMoveClaim(t, store, "", dst, true)
	assertMoveClaim(t, store, path, "source", false)
	assertMoveClaim(t, store, path, "recipient", false)
	if rows, err := meta.SessionMigrationRetries(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("remaining retries %v, err %v", rows, err)
	}
	if ids, err := stores.MailReceiptIDs(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("remaining receipts %v, err %v", ids, err)
	}
}
