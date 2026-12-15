package wsmailbox

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswake"
)

func TestRemoteAdmissionWitnessSurvivesClaimEvictionRotationAndReopen(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	key, target := strings.Repeat("a", 64), "localsession"
	marker := remoteAdmissionPrefix + key
	env := Envelope{ReplyTo: "id:remote-12345678", Content: "remote body", SentAt: "2026-12-02T00:00:00Z"}
	if _, err := ParseAddress(marker); err == nil {
		t.Fatal("internal marker is addressable")
	}
	if _, err := ParseAddress("id:" + marker); err == nil {
		t.Fatal("internal marker is a reply address")
	}
	before := p.in.ring.size
	fresh, err := store.AdmitRemote(key, target, env)
	if err != nil || !fresh {
		t.Fatalf("admit = %v, %v", fresh, err)
	}
	// Actual target and witness occupy one delta record, never a fabricated entry.
	raw, err := os.ReadFile(p.in.ring.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	appended := string(raw[before:])
	if strings.Count(appended, "\n") != 1 || !strings.Contains(appended, marker) || !strings.Contains(appended, target) {
		t.Fatalf("not one atomic delta: %s", appended)
	}
	reply, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Entries) != 0 || !reflect.DeepEqual(reply.Queues[target], []Envelope{env}) || !reflect.DeepEqual(reply.Queues[marker], []Envelope{{Content: key}}) {
		t.Fatalf("admission state: %+v", reply)
	}
	// Replay is a true no-op, including ring bytes and unrelated queues.
	before = p.in.ring.size
	if fresh, err := store.AdmitRemote(key, target, env); err != nil || fresh {
		t.Fatalf("replay = %v, %v", fresh, err)
	}
	if p.in.ring.size != before {
		t.Fatal("replay appended a delta")
	}
	if err := store.Update("claim", func(tx *Tx) error {
		drained, err := tx.ClaimQueue("", target, false)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(drained, []Envelope{env}) {
			return fmt.Errorf("claim: %v", drained)
		}
		_, err = tx.AppendHistory("actual-session-key", time.Now(), HistoryEntry{Direction: HistoryRecv, Counterparty: env.ReplyTo, Body: env.Content})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Evict the matching envelope from the bounded history window.
	if err := store.Update("evict-history", func(tx *Tx) error {
		for i := 0; i < HistoryCap+1; i++ {
			if _, err := tx.AppendHistory("actual-session-key", time.Now(), HistoryEntry{Direction: HistorySent, Body: "later"}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	history, err := store.History("actual-session-key")
	if err != nil || len(history) != HistoryCap {
		t.Fatalf("history: %v, %v", history, err)
	}
	for _, h := range history {
		if h.Body == env.Content {
			t.Fatal("remote body not evicted")
		}
	}
	// Force the production snapshot/rotation path without relying on timing.
	if err := p.in.ring.rotate(&p.in.st); err != nil {
		t.Fatal(err)
	}
	f.kill(p)
	p = f.open()
	before = p.in.ring.size
	if found, err := store.HasAdmission(key); err != nil || !found {
		t.Fatalf("reopened witness after claim = %v, %v", found, err)
	}
	if fresh, err := store.AdmitRemote(key, target, env); err != nil || fresh {
		t.Fatalf("reopened replay = %v, %v", fresh, err)
	}
	if p.in.ring.size != before {
		t.Fatal("reopened replay mutated ring")
	}
	if queue, err := store.ReplyQueue(target); err != nil || len(queue) != 0 {
		t.Fatalf("redelivery: %v, %v", queue, err)
	}
	reply, err = store.LoadReply()
	if err != nil || len(reply.Queues[marker]) != 1 {
		t.Fatalf("witness lost: %+v, %v", reply, err)
	}
}

func TestRemoteAdmissionLegacyWriterPreservesWitness(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	key := "legacy-key"
	env := Envelope{ReplyTo: "id:remote-12345678", Content: "one"}
	if fresh, err := store.AdmitRemote(key, "local", env); err != nil || !fresh {
		t.Fatalf("admit: %v, %v", fresh, err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	// Exercise the legacy map reader/writer used by older binaries.
	if err := WithReplyFileLock(f.reply, func(reply *ReplyStore) error {
		// Older writers drop this unknown field on their whole-map rewrite.
		// Keeping it would intentionally identify the file as our own export.
		reply.ExportMark = ""
		delete(reply.Queues, "local")
		reply.Queues = AppendQueue(reply.Queues, "otherlocal", Envelope{Content: "old writer"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.open()
	if fresh, err := store.AdmitRemote(key, "local", env); err != nil || fresh {
		t.Fatalf("legacy replay: %v, %v", fresh, err)
	}
	if queue, _ := store.ReplyQueue("local"); len(queue) != 0 {
		t.Fatalf("replayed claimed legacy mail: %v", queue)
	}
	if queue, _ := store.ReplyQueue("otherlocal"); len(queue) != 1 {
		t.Fatalf("lost old writer mail: %v", queue)
	}
}

func TestRemoteAdmissionValidationAtomicFailureAndExactFinalize(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	env := Envelope{Content: "body"}
	for _, key := range []string{"", "../escape", "id:key", strings.Repeat("x", 129), "bad\nkey"} {
		if fresh, err := store.AdmitRemote(key, "local", env); err == nil || fresh {
			t.Fatalf("accepted key %q", key)
		}
		if found, err := store.HasAdmission(key); err == nil || found {
			t.Fatalf("witness lookup accepted key %q", key)
		}
		if err := store.FinalizeRemote(key); err == nil {
			t.Fatalf("finalize accepted key %q", key)
		}
	}
	for _, target := range []string{"", "id:local", "remote-12345678", "local@machine", "Upper", "../escape"} {
		if fresh, err := store.AdmitRemote("key", target, env); err == nil || fresh {
			t.Fatalf("accepted target %q", target)
		}
	}
	reply, err := store.LoadReply()
	if err != nil || len(reply.Queues) != 0 || len(reply.Entries) != 0 {
		t.Fatalf("validation side effects: %+v, %v", reply, err)
	}
	// Force append failure after the transaction has staged both queue updates.
	if err := p.in.ring.file.Close(); err != nil {
		t.Fatal(err)
	}
	if fresh, err := store.AdmitRemote("failed", "local", env); err == nil || fresh {
		t.Fatalf("failed append: %v, %v", fresh, err)
	}
	reply, _ = store.LoadReply()
	if len(reply.Queues) != 0 {
		t.Fatalf("partial transaction committed: %+v", reply)
	}
	f.kill(p)
	f.open()
	if fresh, err := store.AdmitRemote("key", "local", env); err != nil || !fresh {
		t.Fatalf("admit: %v, %v", fresh, err)
	}
	if fresh, err := store.AdmitRemote("other", "local", env); err != nil || !fresh {
		t.Fatalf("other: %v, %v", fresh, err)
	}
	sub := wswake.Mailbox.Subscribe()
	defer sub.Close()
	if err := store.FinalizeRemote("key"); err != nil {
		t.Fatal(err)
	}
	if err := store.FinalizeRemote("key"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sub.Hard():
		t.Fatal("finalize sent a hard wake")
	default:
	}
	reply, _ = store.LoadReply()
	if found, err := store.HasAdmission("key"); err != nil || found {
		t.Fatalf("finalized witness = %v, %v", found, err)
	}
	if _, ok := reply.Queues[remoteAdmissionPrefix+"key"]; ok {
		t.Fatal("finalize kept witness")
	}
	if len(reply.Queues[remoteAdmissionPrefix+"other"]) != 1 || len(reply.Queues["local"]) != 2 {
		t.Fatalf("finalize changed another queue: %+v", reply)
	}
	// A different value under a marker name is not this witness.
	if err := store.WithReplyLock(func(reply *ReplyStore) error {
		reply.Queues[remoteAdmissionPrefix+"key"] = []Envelope{{From: "peer@machine", Content: "key"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinalizeRemote("key"); err != nil {
		t.Fatal(err)
	}
	reply, _ = store.LoadReply()
	if found, err := store.HasAdmission("key"); err != nil || found {
		t.Fatalf("non-witness mail = %v, %v", found, err)
	}
	if len(reply.Queues[remoteAdmissionPrefix+"key"]) != 1 {
		t.Fatal("removed non-witness mail")
	}
}

func TestAdmitOnceHoldClaimRetryAndCleanup(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	const key, target = "once-key", "local"
	env := Envelope{Content: "body"}
	hold := &testQueueHold{held: true}
	before := p.in.ring.size
	if fresh, err := store.AdmitOnce(key, target, env, hold); err != nil || !fresh {
		t.Fatalf("admit = %v, %v", fresh, err)
	}
	raw, err := os.ReadFile(p.in.ring.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	delta := string(raw[before:])
	if strings.Count(delta, "\n") != 1 || !strings.Contains(delta, remoteAdmissionPrefix+key) || !strings.Contains(delta, target) {
		t.Fatalf("not one atomic delta: %s", delta)
	}
	retryHold := &testQueueHold{held: true}
	retry := func() {
		t.Helper()
		before := p.in.ring.size
		if fresh, err := store.AdmitOnce(key, target, env, retryHold); err != nil || fresh {
			t.Fatalf("retry = %v, %v", fresh, err)
		}
		if p.in.ring.size != before || hold.queued != 1 || retryHold.queued != 0 {
			t.Fatalf("retry changed ring or holds: original=%+v retry=%+v", hold, retryHold)
		}
	}
	claim := func(want []Envelope) {
		t.Helper()
		if err := store.Update("claim", func(tx *Tx) error {
			got, err := tx.ClaimQueue("", target, true)
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(got, want) {
				return fmt.Errorf("claim = %v, want %v", got, want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	retry()
	claim(nil)
	if hold.queued != 1 || hold.removed != 0 {
		t.Fatalf("held: %+v", hold)
	}
	hold.held = false
	claim([]Envelope{env})
	if hold.removed != 1 {
		t.Fatalf("claimed: %+v", hold)
	}
	retry()
	if queue, err := store.ReplyQueue(target); err != nil || len(queue) != 0 {
		t.Fatalf("redelivery: %v, %v", queue, err)
	}
	if err := store.FinalizeRemote(key); err != nil {
		t.Fatal(err)
	}
	if err := store.FinalizeRemote(key); err != nil {
		t.Fatal(err)
	}
	reply, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reply.Queues[remoteAdmissionPrefix+key]; ok {
		t.Fatal("witness retained")
	}
	if len(p.in.queueHolds) != 0 || hold.removed != 1 || retryHold.queued != 0 {
		t.Fatalf("cleanup: holds=%v original=%+v retry=%+v", p.in.queueHolds, hold, retryHold)
	}
}
