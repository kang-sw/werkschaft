package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// BenchmarkMailboxWriteRoots uses only APIs available before the write-root
// refactor, so copy this file unchanged for matched before/after measurements.
// Use -benchtime=10x (or 20x) -count=3: one op is one real committed call.
// Migration setup advances to the named lifecycle step untimed; release measures
// an aborted reservation so it restores mail and removes a real witness.
//
// N=2000 matches idle_churn_test.go: 2,000 entries, 8,016 contacts (4 each,
// target 20), one queued envelope, LastSeen one hour old. idle1000 is renamed
// to the caller's actual ReplyID. Empty claim leaves the envelope on a peer;
// senderless claim removes its sender. N=0 has no entries, even for operations
// which add one. A fixed fresh clock prevents publication from becoming a no-op.
//
// Each iteration recreates the same isolated persistent store from immutable
// legacy JSON. Import, any initial snapshot rotation, lifecycle preparation,
// validation and shutdown are untimed. Only the actual operation is timed;
// appends and commits are never replaced. Reusing one directory bounds setup
// storage, and checking segment names/lengths detects accidental timed rotation.
func BenchmarkMailboxWriteRoots(b *testing.B) {
	now := time.Now().UTC()
	originalNow := mailboxNow
	mailboxNow = func() time.Time { return now }
	b.Cleanup(func() { mailboxNow = originalNow })

	for _, n := range []int{0, 2000} {
		b.Run(fmt.Sprintf("N=%d", n), func(b *testing.B) {
			for _, op := range []string{
				"claim_empty", "claim_senderless", "claim_contact",
				"publish", "send",
				"migration_reserve", "migration_transfer", "migration_clear", "migration_release",
			} {
				b.Run(op, func(b *testing.B) {
					b.StopTimer()
					if b.N > 100 {
						b.Skip("fixture reset is intentionally bounded; use -benchtime=10x or -benchtime=20x -count=3")
					}
					fx := newMailboxWriteFixture(b, n, op, now)
					b.ReportAllocs()
					b.ResetTimer()
					for range b.N {
						fx.reset(b, op)
						before := fx.ringFiles(b)
						switch op {
						case "claim_empty", "claim_senderless", "claim_contact":
							b.StartTimer()
							mail, history, keys, err := fx.server.claimMail(mailboxWriteKey, fx.entry, false)
							b.StopTimer()
							if err != nil {
								b.Fatal(err)
							}
							want := 1
							if op == "claim_empty" {
								want = 0
							}
							if len(mail) != want || len(history) != want || len(keys) != want {
								b.Fatalf("claim mail/history/keys = %d/%d/%d, want %d", len(mail), len(history), len(keys), want)
							}
							if want == 1 && mail[0] != fx.initial.Queues[fx.target][0] {
								b.Fatalf("claim returned wrong envelope: %+v", mail)
							}
						case "publish":
							b.StartTimer()
							id, err := fx.server.publishReplyID(mailboxWriteKey, fx.entry.root, "")
							b.StopTimer()
							if err != nil || id != fx.target {
								b.Fatalf("publish = %q, %v", id, err)
							}
						case "send":
							b.StartTimer()
							delivery, err := fx.server.deliverMailboxCopy(mailboxWriteKey, fx.entry, mailboxSendIdentity{},
								wsmailbox.Address{Kind: wsmailbox.AddressReplyID, ReplyID: mailboxWritePeer},
								mailboxWriteBody, fx.now.Format(time.RFC3339))
							b.StopTimer()
							if err != nil {
								b.Fatal(err)
							}
							if delivery.targetReplyID != mailboxWritePeer || len(delivery.historyNames) != 1 {
								b.Fatalf("send target/history = %q/%v", delivery.targetReplyID, delivery.historyNames)
							}
						case "migration_reserve":
							b.StartTimer()
							err := fx.store.ReserveMoveMail(fx.moveID, fx.target, mailboxWritePeer, 0)
							b.StopTimer()
							if err != nil {
								b.Fatal(err)
							}
						case "migration_transfer":
							b.StartTimer()
							moved, err := fx.store.TransferMigrationMail(fx.moveID, fx.target, mailboxWritePeer, nil)
							b.StopTimer()
							if err != nil || !moved {
								b.Fatalf("transfer moved = %v, err = %v", moved, err)
							}
						case "migration_clear":
							b.StartTimer()
							err := fx.store.ClearMigrationReceipt(fx.moveID)
							b.StopTimer()
							if err != nil {
								b.Fatal(err)
							}
						case "migration_release":
							b.StartTimer()
							err := fx.store.ReleaseMoveMail(fx.moveID, mailboxWritePeer)
							b.StopTimer()
							if err != nil {
								b.Fatal(err)
							}
						}
						fx.check(b, n, op, before)
					}
					commits := 1.0
					if op == "claim_empty" {
						commits = 0
					}
					b.ReportMetric(commits, "commits/op")
				})
			}
		})
	}
}

const (
	mailboxWriteKey  = "mailbox-write-root-benchmark"
	mailboxWritePeer = "idle0001"
	mailboxWriteBody = "idle churn probe"
)

type mailboxWriteFixture struct {
	server     *Server
	entry      sessionEntry
	store      wsmailbox.Store
	persistent *wsmailbox.Persistent
	cacheHome  string
	initial    wsmailbox.ReplyStore
	seed       []byte
	target     string
	moveID     string
	now        time.Time
}

func newMailboxWriteFixture(b *testing.B, n int, op string, now time.Time) *mailboxWriteFixture {
	b.Helper()
	root := wstestutil.CanonicalTempDir(b)
	cacheHome := filepath.Join(root, "cache")
	server := NewServerWithOptions(ServerOptions{
		Root: root, Version: "test",
		Env: []string{"WS_CACHE_HOME=" + cacheHome, "WS_CONFIG_HOME=" + filepath.Join(root, "config")},
	})
	b.Cleanup(server.Close)
	fx := &mailboxWriteFixture{
		server: server, entry: sessionEntry{root: root}, cacheHome: cacheHome,
		target: server.mailboxReplyID(mailboxWriteKey), now: now,
	}
	fx.store = server.mailboxPaths().Store()
	fx.moveID = fx.target + ":" + mailboxWritePeer
	fx.initial = wsmailbox.ReplyStore{
		SchemaVersion: 1,
		Entries:       make(map[string]wsmailbox.ReplyEntry, n),
		Queues:        map[string][]wsmailbox.Envelope{},
	}
	for i := range n {
		id, count := fmt.Sprintf("idle%04d", i), 4
		if i == 1000 {
			id, count = fx.target, wsmailbox.MaxContacts
		}
		contacts := make(map[string]wsmailbox.Contact, count)
		for j := range count {
			contacts[fmt.Sprintf("id:peer%04d-%d", i, j)] = wsmailbox.Contact{
				LastExchange: now.Add(-time.Duration(j+1) * time.Hour).Format(time.RFC3339),
				Harness:      "pi", Cwd: "/work/project/agents-plugin-tool/internal/wsmailbox",
			}
		}
		fx.initial.Entries[id] = wsmailbox.ReplyEntry{
			LastSeen: now.Add(-time.Hour).Format(time.RFC3339),
			Harness:  "pi", Cwd: "/work/project/agents-plugin-tool/internal/wsmailbox", Contacts: contacts,
		}
	}
	queue := fx.target
	env := wsmailbox.Envelope{From: "id:" + mailboxWritePeer, Content: mailboxWriteBody, SentAt: now.Format(time.RFC3339)}
	if op == "claim_empty" {
		queue = mailboxWritePeer
	}
	if op == "claim_senderless" {
		env.From = ""
	}
	fx.initial.Queues[queue] = []wsmailbox.Envelope{env}
	var err error
	fx.seed, err = json.Marshal(fx.initial)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if fx.persistent != nil {
			if err := fx.persistent.Close(); err != nil {
				b.Error(err)
			}
		}
	})
	return fx
}

func (fx *mailboxWriteFixture) reset(b *testing.B, op string) {
	b.Helper()
	if fx.persistent != nil {
		if err := fx.persistent.Close(); err != nil {
			b.Fatal(err)
		}
		fx.persistent = nil
	}
	// cacheHome is always the dedicated child of this benchmark's TempDir.
	if err := os.RemoveAll(fx.cacheHome); err != nil {
		b.Fatal(err)
	}
	path, err := fx.server.mailboxPaths().ReplyRegistry()
	if err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(path, fx.seed, 0o600); err != nil {
		b.Fatal(err)
	}
	fx.persistent, err = wsmailbox.OpenPersistent(fx.server.mailboxPaths())
	if err != nil {
		b.Fatal(err)
	}
	// Reply-file import appends without maybeRotate. Force any pending large
	// import rotation via real untimed queue commits, then restore the queue
	// map exactly before measuring. This never inserts a reply entry at N=0.
	const warmupQueue = "benchmarkwarmup"
	if err := fx.store.Update("benchmark-settle", func(tx *wsmailbox.Tx) error {
		return tx.Enqueue("", warmupQueue, wsmailbox.Envelope{Content: "settle fixture", SentAt: fx.now.Format(time.RFC3339)}, nil)
	}); err != nil {
		b.Fatal(err)
	}
	if err := fx.store.Update("benchmark-unsettle", func(tx *wsmailbox.Tx) error {
		mail, err := tx.ClaimQueue("", warmupQueue, false)
		if err == nil && len(mail) != 1 {
			return fmt.Errorf("settle claim returned %d envelopes", len(mail))
		}
		return err
	}); err != nil {
		b.Fatal(err)
	}
	loaded, err := fx.store.LoadReply()
	if err != nil || !reflect.DeepEqual(loaded.Entries, fx.initial.Entries) || !reflect.DeepEqual(loaded.Queues, fx.initial.Queues) {
		b.Fatalf("reset did not restore exact registry/queues: %v", err)
	}
	if op == "migration_transfer" || op == "migration_clear" || op == "migration_release" {
		if err := fx.store.ReserveMoveMail(fx.moveID, fx.target, mailboxWritePeer, 0); err != nil {
			b.Fatal(err)
		}
	}
	if op == "migration_clear" {
		if moved, err := fx.store.TransferMigrationMail(fx.moveID, fx.target, mailboxWritePeer, nil); err != nil || !moved {
			b.Fatalf("prepare transfer moved = %v, err = %v", moved, err)
		}
	}
}

func (fx *mailboxWriteFixture) ringFiles(b *testing.B) map[string]int64 {
	b.Helper()
	files, err := os.ReadDir(fx.store.RingIdentity())
	if err != nil {
		b.Fatal(err)
	}
	sizes := map[string]int64{}
	for _, file := range files {
		if strings.HasSuffix(file.Name(), ".jsonl") {
			info, err := file.Info()
			if err != nil {
				b.Fatal(err)
			}
			sizes[file.Name()] = info.Size()
		}
	}
	if len(sizes) == 0 {
		b.Fatal("fixture has no real restore ring")
	}
	return sizes
}

func (fx *mailboxWriteFixture) check(b *testing.B, n int, op string, before map[string]int64) {
	b.Helper()
	after := fx.ringFiles(b)
	if len(after) != len(before) {
		b.Fatal("timed operation rotated the ring")
	}
	var appended int64
	for name, old := range before {
		size, ok := after[name]
		if !ok || size < old {
			b.Fatal("timed operation replaced a ring segment")
		}
		appended += size - old
	}
	if (appended == 0) != (op == "claim_empty") {
		b.Fatalf("ring grew by %d bytes for %s", appended, op)
	}
	reply, err := fx.store.LoadReply()
	if err != nil {
		b.Fatal(err)
	}
	wantEntries := n
	published := op == "publish" || op == "send" || op == "claim_contact"
	if published && n == 0 {
		wantEntries++
	}
	if len(reply.Entries) != wantEntries {
		b.Fatalf("entries = %d, want %d", len(reply.Entries), wantEntries)
	}
	if published {
		entry := reply.Entries[fx.target]
		if entry.LastSeen != fx.now.Format(time.RFC3339) || entry.Cwd != fx.entry.root {
			b.Fatalf("publication did not change caller: %+v", entry)
		}
		if op != "publish" {
			if _, ok := entry.Contacts["id:"+mailboxWritePeer]; !ok {
				b.Fatal("contact was not recorded")
			}
		}
	} else if !reflect.DeepEqual(reply.Entries, fx.initial.Entries) {
		b.Fatal("queue-only operation changed reply entries")
	}
	switch op {
	case "claim_empty", "migration_release":
		if !reflect.DeepEqual(reply.Queues, fx.initial.Queues) {
			b.Fatal("empty claim/released reservation changed original queues")
		}
	case "claim_senderless", "claim_contact":
		if len(reply.Queues[fx.target]) != 0 {
			b.Fatal("claim did not consume caller queue")
		}
	case "send", "migration_clear":
		queue := reply.Queues[mailboxWritePeer]
		if len(queue) != 1 || queue[0].Content != mailboxWriteBody {
			b.Fatalf("destination queue = %+v", queue)
		}
	}
	if strings.HasPrefix(op, "migration_") {
		ids, err := fx.store.MigrationReceiptIDs()
		if err != nil {
			b.Fatal(err)
		}
		want := 0
		if op == "migration_transfer" {
			want = 1
		}
		if len(ids) != want || (want == 1 && ids[0] != fx.moveID) {
			b.Fatalf("migration receipts = %v, want count %d", ids, want)
		}
	}
}
