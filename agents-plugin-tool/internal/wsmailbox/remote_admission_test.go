package wsmailbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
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

func TestAdmitOnceTrimsOnlyOrdinaryMail(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	const target = "parent"
	hold := &testQueueHold{held: true}
	if fresh, err := store.AdmitOnce("held", target, Envelope{Content: "held"}, hold); err != nil || !fresh {
		t.Fatalf("held admission = %v, %v", fresh, err)
	}
	if err := store.Update("fill", func(tx *Tx) error {
		for i := range MaxQueueLen {
			if err := tx.Enqueue("", target, Envelope{Content: fmt.Sprint(i)}, nil); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, since, _, err := store.SessionMailSnapshotIfChanged(target, nil, SessionMailRevision{})
	if err != nil {
		t.Fatal(err)
	}
	if fresh, err := store.AdmitOnce("ordinary", target, Envelope{Content: "last"}, nil); err != nil || !fresh {
		t.Fatalf("ordinary admission = %v, %v", fresh, err)
	}
	snap, _, changed, err := store.SessionMailSnapshotIfChanged(target, nil, since)
	if err != nil || !changed || snap.ReplyQueueLen != MaxQueueLen+1 {
		t.Fatalf("after trim = %+v, changed=%v, %v", snap, changed, err)
	}
	q, err := store.ReplyQueueAutomatic(target)
	if err != nil || len(q) != MaxQueueLen || q[0].Content != "1" || q[len(q)-1].Content != "last" {
		t.Fatalf("visible after trim = %v, %v", contents(q), err)
	}
	hold.held = false
	q, err = store.ReplyQueueAutomatic(target)
	if err != nil || len(q) != MaxQueueLen+1 || q[0].Content != "held" || hold.queued != 1 || hold.removed != 0 {
		t.Fatalf("released = %v, %v, hold=%+v", contents(q), err, hold)
	}
}

func TestAdmitOnceBoundedQueueWork(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	// Leave the revision map at its limit with every tracked queue live.
	// Sweeping inactive keys would make no progress on the next admission.
	if err := store.WithReplyLock(func(reply *ReplyStore) error {
		for i := range maxTrackedRevKeys {
			id := fmt.Sprintf("peer%d", i)
			reply.Entries[id] = ReplyEntry{Contacts: map[string]Contact{"other": {}}}
			reply.Queues[id] = []Envelope{{Content: id}}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before := p.in.st.Reply
	key := "child-" + strings.Repeat("a", 64)
	allocs := testing.AllocsPerRun(3, func() {
		for _, want := range []bool{true, false} {
			if fresh, err := store.AdmitOnce(key, "local", Envelope{Content: "body"}, nil); err != nil || fresh != want {
				t.Fatalf("admit = %v, %v, want fresh=%v", fresh, err, want)
			}
		}
		if err := store.FinalizeRemote(key); err != nil {
			t.Fatal(err)
		}
	})
	// Even one full working copy allocates at least once per unrelated
	// queue and contact map. Allow ample room for the two JSONL encodes.
	if allocs >= maxTrackedRevKeys/4 {
		t.Fatalf("admit + duplicate + finalize allocated %.0f times", allocs)
	}
	after := p.in.st.Reply
	if reflect.ValueOf(before.Entries).Pointer() != reflect.ValueOf(after.Entries).Pointer() ||
		reflect.ValueOf(before.Queues).Pointer() != reflect.ValueOf(after.Queues).Pointer() ||
		&before.Queues["peer0"][0] != &after.Queues["peer0"][0] {
		t.Fatal("admission replaced registry maps or an unrelated queue")
	}
	if r := p.in.st.revs; len(r.replyID) > maxTrackedRevKeys || r.replyIDRev("peer0") >= r.replyIDRev("local") {
		t.Fatal("reply revisions kept growing or invalidating unrelated sessions after overflow")
	}
}

func TestFinalizeAdmissionsAtomicBatchAndRecovery(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	keys := []string{"child-" + strings.Repeat("a", 64), "child-" + strings.Repeat("f", 64)}
	for _, key := range keys {
		if fresh, err := store.AdmitOnce(key, "local", Envelope{Content: key}, nil); err != nil || !fresh {
			t.Fatalf("admit = %v, %v", fresh, err)
		}
	}
	sub := wswake.Mailbox.SubscribeStores()
	defer sub.Close()
	before := p.in.ring.size
	rev := p.in.st.revs.reply
	if err := store.FinalizeAdmissions([]string{keys[0], "bad:key"}); err == nil {
		t.Fatal("accepted an invalid batch")
	}
	if err := p.in.ring.file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.FinalizeAdmissions(keys); err == nil {
		t.Fatal("finalization ignored append failure")
	}
	hold := &testQueueHold{held: true}
	if fresh, err := store.AdmitOnce("failed", "local", Envelope{Content: "failed"}, hold); err == nil || fresh {
		t.Fatalf("failed admission = %v, %v", fresh, err)
	}
	if hold.queued != 0 || len(p.in.queueHolds) != 0 || len(p.in.st.Reply.Queues["local"]) != 2 ||
		p.in.ring.size != before || p.in.st.revs.reply != rev || len(sub.TakeStores()) != 0 {
		t.Fatal("failed append published a change")
	}
	assertChildren := func(want []string) {
		t.Helper()
		got, err := store.ChildAdmissions()
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("child witnesses = %v, %v, want %v", got, err, want)
		}
	}
	assertChildren(keys)
	f.kill(p)
	p = f.open()
	assertChildren(keys)

	before = p.in.ring.size
	rev = p.in.st.revs.reply
	snapshot, since, changed, err := store.LoadReplyIfChanged(ReplyRevision{})
	if err != nil || !changed {
		t.Fatalf("initial snapshot = %v, %v", changed, err)
	}
	batch := []string{keys[0], "absent", keys[1], keys[0]}
	if err := store.FinalizeAdmissions(batch); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p.in.ring.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	var rec record
	if err := json.Unmarshal(raw[before:], &rec); err != nil || rec.Reply == nil || len(rec.Reply.Queues) != 2 || len(rec.Reply.Entries) != 0 {
		t.Fatalf("expected one two-queue delta, got %s, %v", raw[before:], err)
	}
	for _, key := range keys {
		marker := remoteAdmissionPrefix + key
		d := rec.Reply.Queues[marker]
		if d.Drop != 1 || len(d.Add) != 0 || len(snapshot.Queues[marker]) != 1 {
			t.Fatalf("bad delta or mutated prior snapshot for %s", key)
		}
	}
	if _, _, changed, err := store.LoadReplyIfChanged(since); err != nil || !changed ||
		p.in.st.revs.reply != rev+1 || !slices.Equal(sub.TakeStores(), []string{p.in.replyPath}) {
		t.Fatalf("batch publication = %v, %v", changed, err)
	}
	before = p.in.ring.size
	if err := store.FinalizeAdmissions(batch); err != nil || p.in.ring.size != before ||
		p.in.st.revs.reply != rev+1 || len(sub.TakeStores()) != 0 || len(sub.Hard()) != 0 {
		t.Fatalf("idempotent cleanup wrote or woke: %v", err)
	}
	f.kill(p)
	p = f.open()
	assertChildren(nil)
	if err := p.in.ring.rotate(&p.in.st); err != nil {
		t.Fatal(err)
	}
	f.kill(p)
	assertChildren(nil) // transient read of the rotated snapshot
	if q, err := store.ReplyQueue("local"); err != nil || len(q) != 2 || q[0].Content != keys[0] || q[1].Content != keys[1] {
		t.Fatalf("recipient after rotation = %v, %v", q, err)
	}
}

func TestFinalizeAdmissionsClaimedChildAfterFailedAppendAndRotation(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	checkpointed := "child-" + strings.Repeat("a", 64)
	open := "child-" + strings.Repeat("b", 64)
	remote := strings.Repeat("c", 64)
	keys := []string{checkpointed, open, remote}
	for _, key := range keys {
		if fresh, err := store.AdmitOnce(key, "parent", Envelope{Content: key}, nil); err != nil || !fresh {
			t.Fatalf("admit %s = %v, %v", key, fresh, err)
		}
	}
	if err := store.Update("claim", func(tx *Tx) error {
		got, err := tx.ClaimQueue("", "parent", false)
		if err != nil {
			return err
		}
		if contents(got) != strings.Join(keys, ",") {
			return fmt.Errorf("claimed %v, want %v", got, keys)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	sub := wswake.Mailbox.Subscribe()
	defer sub.Close()
	// The parent has consumed all mail when the child's checkpoint commits.
	// Fail the actual delta append, then drop the daemon without exporting.
	if err := p.in.ring.file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.FinalizeAdmissions([]string{checkpointed}); err == nil {
		t.Fatal("finalization succeeded on a closed ring descriptor")
	}
	f.kill(p)
	p = f.open()
	rotateAndRestore := func(wantChildren []string) {
		t.Helper()
		if err := p.in.ring.rotate(&p.in.st); err != nil {
			t.Fatal(err)
		}
		f.kill(p)
		p = f.open()
		got, err := store.ChildAdmissions()
		slices.Sort(got)
		if err != nil || !slices.Equal(got, wantChildren) {
			t.Fatalf("rotated witnesses = %v, %v, want %v", got, err, wantChildren)
		}
		reply, err := store.LoadReply()
		if err != nil || len(reply.Queues) != len(wantChildren)+1 {
			t.Fatalf("restored queues = %+v, %v", reply.Queues, err)
		}
		for _, key := range append(slices.Clone(wantChildren), remote) {
			if !remoteAdmissionWitness(reply.Queues[remoteAdmissionPrefix+key], key) {
				t.Fatalf("missing restored witness for %s", key)
			}
			if fresh, err := store.AdmitOnce(key, "parent", Envelope{Content: key}, nil); err != nil || fresh {
				t.Fatalf("replayed %s = %v, %v", key, fresh, err)
			}
		}
		if q, err := store.ReplyQueue("parent"); err != nil || len(q) != 0 || len(sub.Hard()) != 0 {
			t.Fatalf("redelivery after rotation: queue=%+v wakes=%d err=%v", q, len(sub.Hard()), err)
		}
	}
	rotateAndRestore([]string{checkpointed, open})
	if err := store.FinalizeAdmissions([]string{checkpointed}); err != nil {
		t.Fatal(err)
	}
	rotateAndRestore([]string{open})
}

func TestChildAdmissionsOnlyExactPrivateWitnesses(t *testing.T) {
	store := newMemFixture(t).paths.Store()
	key := "child-" + strings.Repeat("0a", 32)
	wrong := "child-" + strings.Repeat("b", 64)
	sender := "child-" + strings.Repeat("c", 64)
	multiple := "child-" + strings.Repeat("d", 64)
	if err := store.WithReplyLock(func(r *ReplyStore) error {
		for _, k := range []string{key, key + "0", key[:len(key)-1], "child-" + strings.Repeat("A", 64),
			"child-" + strings.Repeat("g", 64), strings.Repeat("a", 64), "remote-" + key} {
			r.Queues[remoteAdmissionPrefix+k] = []Envelope{{Content: k}}
		}
		r.Queues[key] = []Envelope{{Content: key}}
		r.Queues[remoteAdmissionPrefix+wrong] = []Envelope{{Content: key}}
		r.Queues[remoteAdmissionPrefix+sender] = []Envelope{{Content: sender, ReplyTo: "id:peer"}}
		r.Queues[remoteAdmissionPrefix+multiple] = []Envelope{{Content: multiple}, {Content: multiple}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ChildAdmissions(); err != nil || !slices.Equal(got, []string{key}) {
		t.Fatalf("child witnesses = %v, %v", got, err)
	}
	want, err := store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	delete(want.Queues, remoteAdmissionPrefix+key)
	if err := store.FinalizeAdmissions([]string{key, wrong, sender, multiple}); err != nil {
		t.Fatal(err)
	}
	r, err := store.LoadReply()
	if err != nil || !reflect.DeepEqual(r.Queues, want.Queues) {
		t.Fatalf("finalized more than the exact witness: %v, %v", r.Queues, err)
	}
}

func TestAdmitOnceMoveReservationAndRecoveredPrefix(t *testing.T) {
	f := newMemFixture(t)
	f.open()
	store := f.paths.Store()
	const op = "src:dst"
	if err := store.ReserveMoveMail(op, "src", "dst", MaxQueueLen-2); err != nil {
		t.Fatal(err)
	}
	hold := &testQueueHold{held: true}
	for _, want := range []bool{true, false} {
		if fresh, err := store.AdmitOnce("first", "dst", Envelope{Content: "one"}, hold); err != nil || fresh != want {
			t.Fatalf("first admission = %v, %v, want fresh=%v", fresh, err, want)
		}
	}
	if fresh, err := store.AdmitOnce("second", "dst", Envelope{Content: "two"}, nil); err != nil || !fresh {
		t.Fatalf("last reserved slot = %v, %v", fresh, err)
	}
	if fresh, err := store.AdmitOnce("third", "dst", Envelope{Content: "three"}, hold); !errors.Is(err, ErrMoveMailCapacity) || fresh || hold.queued != 1 {
		t.Fatalf("overflow = %v, %v, hold=%+v", fresh, err, hold)
	}
	if found, err := store.HasAdmission("third"); err != nil || found {
		t.Fatalf("rejected admission left witness = %v, %v", found, err)
	}
	checkMigrationClaim(t, store, "", "dst", false, "")
	if err := store.ReleaseMoveMail(op, "dst"); err != nil {
		t.Fatal(err)
	}
	checkMigrationClaim(t, store, "", "dst", false, "one,two")
	if hold.removed != 1 {
		t.Fatalf("removed holds = %d", hold.removed)
	}

	// A protected prefix can outlive its in-memory Move reservation.
	if err := store.WithReplyLock(func(r *ReplyStore) error {
		r.Queues["dst"] = []Envelope{{Content: "old"}, {Content: "suffix"}}
		return protectPrefix(r.Queues, "dst", 1)
	}); err != nil {
		t.Fatal(err)
	}
	if fresh, err := store.AdmitOnce("third", "dst", Envelope{Content: "three"}, nil); err != nil || !fresh {
		t.Fatalf("retry = %v, %v", fresh, err)
	}
	checkMigrationClaim(t, store, "", "dst", false, "old,suffix,three")
}
