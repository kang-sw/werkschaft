package wsmailbox

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreIncarnationAndRevisionsUpdateOnEveryCommittedChange(t *testing.T) {
	f := newMemFixture(t)
	p, err := OpenPersistent(f.paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })

	store := f.paths.Store()
	r0, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if r0.Incarnation == 0 || r0.State == 0 || r0.RingDir != store.RingIdentity() {
		t.Fatalf("initial revisions = %+v, want non-zero incarnation/state and ringDir", r0)
	}

	// No-op transaction must not advance any revision.
	if err := store.Update("noop", func(tx *Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	rNoop, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if rNoop != r0 {
		t.Fatalf("noop tx moved revisions: got %+v, want %+v", rNoop, r0)
	}

	// Failed transaction must not advance any revision.
	boom := errors.New("boom")
	if err := store.WithReplyLock(func(rs *ReplyStore) error {
		rs.Entries["failed"] = ReplyEntry{LastSeen: "2026-12-06T00:00:00Z"}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("expected boom, got %v", err)
	}
	rFail, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if rFail != r0 {
		t.Fatalf("failed tx moved revisions: got %+v, want %+v", rFail, r0)
	}

	// Named presence/queue commit advances State and Named only.
	if err := store.WithLock(f.named, func(sf *StoreFile) error {
		sf.Presence["alice"] = Presence{Name: "alice", Scope: ScopeWorktree, Owner: "k1", LastSeen: "2026-12-06T00:00:00Z"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rNamed, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if rNamed.Incarnation != r0.Incarnation || rNamed.State <= r0.State || rNamed.Named <= r0.Named ||
		rNamed.Reply != r0.Reply || rNamed.History != r0.History || rNamed.Listening != r0.Listening {
		t.Fatalf("named commit revisions = %+v, prev = %+v", rNamed, r0)
	}

	// Reply entry and Hidden toggle advance State and Reply only.
	if err := store.WithReplyLock(func(rs *ReplyStore) error {
		rs.Entries["r1"] = ReplyEntry{LastSeen: "2026-12-06T00:00:00Z", Cwd: "/a"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rReply1, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if rReply1.Reply <= rNamed.Reply || rReply1.State <= rNamed.State || rReply1.Named != rNamed.Named {
		t.Fatalf("reply commit revisions = %+v, prev = %+v", rReply1, rNamed)
	}
	if err := store.WithReplyLock(func(rs *ReplyStore) error {
		e := rs.Entries["r1"]
		e.Hidden = true
		rs.Entries["r1"] = e
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rReplyHidden, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if rReplyHidden.Reply <= rReply1.Reply || rReplyHidden.State <= rReply1.State {
		t.Fatalf("hidden toggle did not advance reply rev: %+v vs %+v", rReplyHidden, rReply1)
	}

	// History append advances State and History only.
	if err := store.Update("history", func(tx *Tx) error {
		_, err := tx.AppendHistory("key-one", time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC), HistoryEntry{
			Direction: HistorySent, Counterparty: "id:peer", Body: "hi",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	rHist, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if rHist.History <= rReplyHidden.History || rHist.State <= rReplyHidden.State || rHist.Reply != rReplyHidden.Reply {
		t.Fatalf("history commit revisions = %+v, prev = %+v", rHist, rReplyHidden)
	}

	// Listening set and clear both advance State and Listening only.
	if err := f.paths.WriteListeningMarker(ListeningMarker{SessionKey: "key-one", PID: 123, StartedAt: "2026-12-06T01:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	rListenSet, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if rListenSet.Listening <= rHist.Listening || rListenSet.State <= rHist.State || rListenSet.History != rHist.History {
		t.Fatalf("listen set revisions = %+v, prev = %+v", rListenSet, rHist)
	}
	if err := f.paths.ClearListeningMarker("key-one", 123); err != nil {
		t.Fatal(err)
	}
	rListenClr, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if rListenClr.Listening <= rListenSet.Listening || rListenClr.State <= rListenSet.State {
		t.Fatalf("listen clear revisions = %+v, prev = %+v", rListenClr, rListenSet)
	}

	// Reopening persistent store mints a strictly new incarnation.
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p2, err := OpenPersistent(f.paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p2.Close() })
	rReopen, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if rReopen.Incarnation == r0.Incarnation || rReopen.Incarnation == 0 {
		t.Fatalf("reopen kept incarnation %d (want fresh != %d)", rReopen.Incarnation, r0.Incarnation)
	}
}

func TestStoreRevisionsUpdateOnLegacyReconcileAndRotationReap(t *testing.T) {
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	prevNow := storeNow
	storeNow = func() time.Time { return now }
	t.Cleanup(func() { storeNow = prevNow })

	prevSeg, prevMax := segmentBytes, maxSegmentBytes
	segmentBytes = 512
	maxSegmentBytes = segmentBytes
	t.Cleanup(func() { segmentBytes, maxSegmentBytes = prevSeg, prevMax })

	f := newMemFixture(t)
	p, err := OpenPersistent(f.paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	store := f.paths.Store()

	// 1. Lazy reconcileNamedPaths for a path not yet loaded on open.
	lazyPath := filepath.Join(filepath.Dir(f.named), "lazy-wt", storeFileName)
	if err := WithFileLock(lazyPath, func(sf *StoreFile) error {
		sf.Presence["bob"] = Presence{Name: "bob", Scope: ScopeWorktree, Owner: "kbob", LastSeen: now.Format(time.RFC3339)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	beforeLazy, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	loaded, namedRev, changed, err := store.LoadIfChanged(lazyPath, NamedRevision{})
	if err != nil || !changed || loaded.Presence["bob"].Owner != "kbob" {
		t.Fatalf("lazy load = %+v rev=%+v changed=%v err=%v", loaded, namedRev, changed, err)
	}
	afterLazy, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if afterLazy.Named <= beforeLazy.Named || afterLazy.State <= beforeLazy.State || namedRev.Rev == 0 {
		t.Fatalf("lazy reconcile did not advance named rev: before=%+v after=%+v namedRev=%+v", beforeLazy, afterLazy, namedRev)
	}

	// 2. Seed an old reply entry + old history window, capture conditional revisions.
	if err := store.Update("seed-reap", func(tx *Tx) error {
		rs := tx.Reply()
		rs.Entries["stale-peer"] = ReplyEntry{LastSeen: now.Format(time.RFC3339), Cwd: "/stale"}
		rs.Entries["live-peer"] = ReplyEntry{
			LastSeen: now.Add(40 * 24 * time.Hour).Format(time.RFC3339),
			Contacts: map[string]Contact{ReplyIDPrefix + "stale-peer": {LastExchange: now.Format(time.RFC3339)}},
		}
		_, err := tx.AppendHistory("stale-key", now, HistoryEntry{
			Direction: HistoryRecv, Counterparty: "id:stale-peer", Body: "old msg",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	_, replyRev, changed, err := store.LoadReplyIfChanged(ReplyRevision{})
	if err != nil || !changed {
		t.Fatalf("LoadReplyIfChanged cold: changed=%v err=%v", changed, err)
	}
	_, histRev, changed, err := store.HistoryIfChanged("stale-key", HistoryRevision{})
	if err != nil || !changed {
		t.Fatalf("HistoryIfChanged cold: changed=%v err=%v", changed, err)
	}
	_, contactsRev, err := store.LoadContactsReply("live-peer")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := store.ContactsRevisionMatches(contactsRev); err != nil || !ok {
		t.Fatalf("ContactsRevisionMatches before reap = %v, %v", ok, err)
	}
	beforeReap, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}

	// 3. Advance clock past both HistoryRetention and ReplyRetention, then trigger rotation via unrelated named write.
	now = now.Add(35 * 24 * time.Hour)
	big := strings.Repeat("x", 600)
	if err := store.WithLock(f.named, func(sf *StoreFile) error {
		sf.Queues["unrelated"] = AppendQueue(sf.Queues, "unrelated", Envelope{Content: big, SentAt: now.Format(time.RFC3339)})["unrelated"]
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	afterReap, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if afterReap.History <= beforeReap.History || afterReap.Reply <= beforeReap.Reply || afterReap.State <= beforeReap.State {
		t.Fatalf("rotation reap did not advance history/reply revs: before=%+v after=%+v", beforeReap, afterReap)
	}
	if entries, _, changed, err := store.HistoryIfChanged("stale-key", histRev); err != nil || !changed || len(entries) != 0 {
		t.Fatalf("HistoryIfChanged after reap = len=%d changed=%v err=%v", len(entries), changed, err)
	}
	if rs, _, changed, err := store.LoadReplyIfChanged(replyRev); err != nil || !changed {
		t.Fatalf("LoadReplyIfChanged after reap = changed=%v err=%v", changed, err)
	} else if _, still := rs.Entries["stale-peer"]; still {
		t.Fatalf("stale-peer should have been reaped")
	}
	if ok, err := store.ContactsRevisionMatches(contactsRev); err != nil || ok {
		t.Fatalf("ContactsRevisionMatches after reap = %v, %v; want false", ok, err)
	}

	// 4. Direct reconcileReply and reconcileHistory on live instance advance
	// Reply/History/State revisions.
	if err := WithReplyFileLock(f.reply, func(rs *ReplyStore) error {
		rs.Entries["legacy-peer"] = ReplyEntry{LastSeen: now.Format(time.RFC3339), Cwd: "/legacy"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	beforeLegacyReply, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	p.in.mu.Lock()
	rerr := p.in.reconcileReply()
	p.in.mu.Unlock()
	if rerr != nil {
		t.Fatalf("reconcileReply: %v", rerr)
	}
	afterLegacyReply, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if afterLegacyReply.Reply <= beforeLegacyReply.Reply || afterLegacyReply.State <= beforeLegacyReply.State {
		t.Fatalf("reconcileReply did not advance reply rev: before=%+v after=%+v", beforeLegacyReply, afterLegacyReply)
	}

	legacyHistDir := filepath.Join(f.cache, HistoryDirName, "legacy-hist-key")
	if err := os.MkdirAll(legacyHistDir, 0o755); err != nil {
		t.Fatal(err)
	}
	entryName, err := newHistoryName(now)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLegacyHistoryEntry(legacyHistDir, HistoryEntry{
		Name: entryName, Direction: HistoryRecv, Counterparty: "id:legacy-peer", Body: "legacy body",
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(legacyHistDir, now, now); err != nil {
		t.Fatal(err)
	}
	beforeLegacyHist, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	p.in.mu.Lock()
	herr := p.in.reconcileHistory()
	p.in.mu.Unlock()
	if herr != nil {
		t.Fatalf("reconcileHistory: %v", herr)
	}
	afterLegacyHist, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	if afterLegacyHist.History <= beforeLegacyHist.History || afterLegacyHist.State <= beforeLegacyHist.State {
		t.Fatalf("reconcileHistory did not advance history rev: before=%+v after=%+v", beforeLegacyHist, afterLegacyHist)
	}
}

func TestStoreConditionalSnapshotsSkipCloningOnWarmHit(t *testing.T) {
	f := newMemFixture(t)
	p, err := OpenPersistent(f.paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	store := f.paths.Store()

	t0 := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	if err := store.Update("seed", func(tx *Tx) error {
		named, err := tx.Named(f.named)
		if err != nil {
			return err
		}
		named.Presence["alice"] = Presence{Name: "alice", Scope: ScopeWorktree, Owner: "k-alice", PID: os.Getpid(), LastSeen: t0.Format(time.RFC3339)}
		rs := tx.Reply()
		rs.Entries["self"] = ReplyEntry{
			LastSeen: t0.Format(time.RFC3339),
			Contacts: map[string]Contact{
				"alice@worktree": {LastExchange: t0.Format(time.RFC3339)},
			},
		}
		rs.Entries["other"] = ReplyEntry{LastSeen: t0.Format(time.RFC3339)}
		if _, err := tx.AppendHistory("self-key", t0, HistoryEntry{Direction: HistorySent, Counterparty: "alice@worktree", Body: "hello"}); err != nil {
			return err
		}
		tx.SetListening(ListeningMarker{SessionKey: "self-key", PID: 42, StartedAt: t0.Format(time.RFC3339)})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Capture warm revisions for all conditional snapshot APIs.
	_, replyRev, changed, err := store.LoadReplyIfChanged(ReplyRevision{})
	if err != nil || !changed {
		t.Fatalf("LoadReplyIfChanged cold: %v %v", changed, err)
	}
	_, namedRev, changed, err := store.LoadIfChanged(f.named, NamedRevision{})
	if err != nil || !changed {
		t.Fatalf("LoadIfChanged cold: %v %v", changed, err)
	}
	_, histRev, changed, err := store.HistoryIfChanged("self-key", HistoryRevision{})
	if err != nil || !changed {
		t.Fatalf("HistoryIfChanged cold: %v %v", changed, err)
	}
	_, hasMarker, listenRev, changed, err := store.ListeningIfChanged("self-key", ListeningRevision{})
	if err != nil || !changed || !hasMarker {
		t.Fatalf("ListeningIfChanged cold: %v %v %v", hasMarker, changed, err)
	}
	_, mailRev, changed, err := store.SessionMailSnapshotIfChanged("self", []string{"self-key"}, SessionMailRevision{})
	if err != nil || !changed {
		t.Fatalf("SessionMailSnapshotIfChanged cold: %v %v", changed, err)
	}
	_, contactsRev, missingScope, err := store.LoadContactsSnapshot("self", map[Scope]string{ScopeWorktree: f.named})
	if err != nil || missingScope {
		t.Fatalf("LoadContactsSnapshot cold: missingScope=%v err=%v", missingScope, err)
	}

	// Warm hits must skip cloning and return zero data with changed=false.
	if rs, _, ch, err := store.LoadReplyIfChanged(replyRev); err != nil || ch || rs.Entries != nil || rs.Queues != nil {
		t.Fatalf("LoadReplyIfChanged warm = changed=%v entries=%v err=%v", ch, rs.Entries, err)
	}
	if sf, _, ch, err := store.LoadIfChanged(f.named, namedRev); err != nil || ch || sf.Presence != nil || sf.Queues != nil {
		t.Fatalf("LoadIfChanged warm = changed=%v presence=%v err=%v", ch, sf.Presence, err)
	}
	if entries, _, ch, err := store.HistoryIfChanged("self-key", histRev); err != nil || ch || entries != nil {
		t.Fatalf("HistoryIfChanged warm = changed=%v entries=%v err=%v", ch, entries, err)
	}
	if _, _, _, ch, err := store.ListeningIfChanged("self-key", listenRev); err != nil || ch {
		t.Fatalf("ListeningIfChanged warm = changed=%v err=%v", ch, err)
	}
	if snap, _, ch, err := store.SessionMailSnapshotIfChanged("self", []string{"self-key"}, mailRev); err != nil || ch || snap.Contacts != nil || snap.Keys != nil {
		t.Fatalf("SessionMailSnapshotIfChanged warm = changed=%v snap=%+v err=%v", ch, snap, err)
	}
	if ok, err := store.ContactsRevisionMatches(contactsRev); err != nil || !ok {
		t.Fatalf("ContactsRevisionMatches warm = %v, %v", ok, err)
	}

	// Unrelated session mutation must NOT invalidate self's per-key/per-id snapshots.
	if err := store.Update("unrelated-session", func(tx *Tx) error {
		rs := tx.Reply()
		e := rs.Entries["other"]
		e.LastSeen = t0.Add(time.Minute).Format(time.RFC3339)
		rs.Entries["other"] = e
		if _, err := tx.AppendHistory("other-key", t0.Add(time.Minute), HistoryEntry{Direction: HistorySent, Counterparty: "id:x", Body: "other"}); err != nil {
			return err
		}
		tx.SetListening(ListeningMarker{SessionKey: "other-key", PID: 99, StartedAt: t0.Format(time.RFC3339)})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, ch, err := store.HistoryIfChanged("self-key", histRev); err != nil || ch {
		t.Fatalf("unrelated history write invalidated self-key: ch=%v err=%v", ch, err)
	}
	if _, _, _, ch, err := store.ListeningIfChanged("self-key", listenRev); err != nil || ch {
		t.Fatalf("unrelated listening write invalidated self-key: ch=%v err=%v", ch, err)
	}
	if _, _, ch, err := store.SessionMailSnapshotIfChanged("self", []string{"self-key"}, mailRev); err != nil || ch {
		t.Fatalf("unrelated reply/history/listening write invalidated self MailPrint: ch=%v err=%v", ch, err)
	}
	if ok, err := store.ContactsRevisionMatches(contactsRev); err != nil || !ok {
		t.Fatalf("unrelated reply write invalidated self contacts: ok=%v err=%v", ok, err)
	}
	// Global reply snapshot MUST see the unrelated reply mutation.
	if _, _, ch, err := store.LoadReplyIfChanged(replyRev); err != nil || !ch {
		t.Fatalf("global LoadReplyIfChanged missed reply write: ch=%v err=%v", ch, err)
	}
}

func TestStoreRevisionsAreRuntimeOnlyT0(t *testing.T) {
	f := newMemFixture(t)
	p, err := OpenPersistent(f.paths)
	if err != nil {
		t.Fatal(err)
	}
	store := f.paths.Store()
	if err := store.WithReplyLock(func(rs *ReplyStore) error {
		rs.Entries["r1"] = ReplyEntry{LastSeen: "2026-12-06T00:00:00Z"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(store.RingIdentity())
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, de := range entries {
		if !strings.HasSuffix(de.Name(), ".jsonl") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(store.RingIdentity(), de.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var doc map[string]any
			if err := json.Unmarshal([]byte(line), &doc); err != nil {
				t.Fatalf("decode ring line: %v", err)
			}
			for _, forbidden := range []string{"incarnation", "revs", "state_rev", "reply_rev"} {
				if _, found := doc[forbidden]; found {
					t.Fatalf("ring line contains forbidden runtime field %q: %s", forbidden, line)
				}
				if st, ok := doc["state"].(map[string]any); ok {
					if _, found := st[forbidden]; found {
						t.Fatalf("ring state contains forbidden runtime field %q: %s", forbidden, line)
					}
				}
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one ring JSONL record")
	}
}
