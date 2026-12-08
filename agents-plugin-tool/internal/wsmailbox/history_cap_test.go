package wsmailbox

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

var capTestNow = time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

func capTestSetup(t *testing.T) {
	t.Helper()
	oldCap, oldNow := historyByteCap, storeNow
	ResetActiveSessions()
	storeNow = func() time.Time { return capTestNow }
	t.Cleanup(func() { historyByteCap, storeNow = oldCap, oldNow; ResetActiveSessions() })
}

func capEntry(at time.Time, suffix string) HistoryEntry {
	return HistoryEntry{Name: at.Format("20060102T150405.000000000Z") + "-" + suffix + ".json", Direction: HistoryRecv, Counterparty: "peer", Body: "body"}
}

func capWindow(n int, start time.Time) []HistoryEntry {
	out := make([]HistoryEntry, n)
	for i := range out {
		out[i] = capEntry(start.Add(time.Duration(i)*time.Second), "aa")
	}
	return out
}

func assertHistoryAccounting(t *testing.T, st *state) {
	t.Helper()
	var total int64
	for key, window := range st.History {
		want := historyWindowBytes(window)
		if st.historyBytes[key] != want {
			t.Fatalf("%s bytes=%d want=%d", key, st.historyBytes[key], want)
		}
		total += want
	}
	if total != st.totalHistoryBytes {
		t.Fatalf("total=%d want=%d", st.totalHistoryBytes, total)
	}
}

func TestHistoryByteAccountingApplyTrimAndLoad(t *testing.T) {
	capTestSetup(t)
	st := emptyState()
	for i := 0; i < 130; i++ {
		e := capEntry(capTestNow.Add(time.Duration(i)*time.Second), "aa")
		e.Body = strings.Repeat("x", i)
		st.apply(&record{History: map[string][]HistoryEntry{"a": {e}}})
		assertHistoryAccounting(t, &st)
	}
	if len(st.History["a"]) != HistoryCap {
		t.Fatal("count cap lost")
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "historyBytes") {
		t.Fatal("runtime accounting leaked to wire")
	}
	var loaded state
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	loaded.fill()
	assertHistoryAccounting(t, &loaded)
}

func TestHistoryCapDeferralAndActiveSignals(t *testing.T) {
	capTestSetup(t)
	st := emptyState()
	old := capTestNow.Add(-time.Hour)
	for _, key := range []string{"closed", "snapshot", "listen", "reply", "recent"} {
		st.History[key] = capWindow(1, old)
	}
	st.History["recent"] = capWindow(1, capTestNow.Add(-time.Minute))
	st.Listening["listen"] = ListeningMarker{SessionKey: "listen"}
	st.Reply.Entries[ReplyID("reply")] = ReplyEntry{LastSeen: capTestNow.Add(-time.Minute).Format(time.RFC3339Nano)}
	st.recomputeHistoryBytes()
	historyByteCap = 1
	if removed := st.reapAt(capTestNow, ""); removed != 0 || len(st.History) != 5 {
		t.Fatal("unset snapshot did not defer cap")
	}
	ids := map[string]struct{}{ReplyID("snapshot"): {}}
	UpdateActiveSessions(ids)
	clear(ids)
	st.reap(capTestNow)
	if len(st.History) != 4 || len(st.History["closed"]) != 0 {
		t.Fatalf("active signals lost: %v", maps.Keys(st.History))
	}
	for _, key := range []string{"snapshot", "listen", "reply", "recent"} {
		if len(st.History[key]) != 1 {
			t.Fatalf("lost %s", key)
		}
	}
	if removed := st.reapAt(capTestNow, ""); removed != 0 {
		t.Fatal("protected floor churned")
	}
	assertHistoryAccounting(t, &st)
}

func TestHistoryCapTieredGlobalReselection(t *testing.T) {
	capTestSetup(t)
	old := capTestNow.Add(-time.Hour)
	t.Run("closed oldest then key", func(t *testing.T) {
		st := emptyState()
		st.History["b"] = capWindow(1, old)
		st.History["a"] = capWindow(1, old)
		st.History["c"] = capWindow(1, old.Add(time.Minute))
		st.recomputeHistoryBytes()
		historyByteCap = st.totalHistoryBytes - historyWindowBytes(st.History["a"])
		UpdateActiveSessions(nil)
		st.reap(capTestNow)
		if _, ok := st.History["a"]; ok || len(st.History) != 2 {
			t.Fatal("closed tie order")
		}
	})
	for _, n := range []int{12, 3} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			st := emptyState()
			st.History["a"] = capWindow(n, old.Add(10*time.Second))
			st.History["b"] = capWindow(n, old.Add(20*time.Second))
			st.History["a"][0] = capEntry(old, "aa")
			st.History["b"][0] = capEntry(old.Add(5*time.Second), "aa")
			st.History["b"][1] = capEntry(old.Add(6*time.Second), "aa")
			st.recomputeHistoryBytes()
			one := historyEntryBytes(st.History["a"][0])
			historyByteCap = st.totalHistoryBytes - 2*one
			UpdateActiveSessions(map[string]struct{}{ReplyID("a"): {}, ReplyID("b"): {}})
			st.reap(capTestNow)
			if len(st.History["a"]) != n-1 || len(st.History["b"]) != n-1 {
				t.Fatalf("global reselection lengths: %d %d", len(st.History["a"]), len(st.History["b"]))
			}
			if st.History["a"][0].Name != capEntry(old.Add(11*time.Second), "aa").Name || st.History["b"][0].Name != capEntry(old.Add(6*time.Second), "aa").Name {
				t.Fatal("wrong globally oldest entries")
			}
			assertHistoryAccounting(t, &st)
		})
	}
	t.Run("malformed timestamp before valid and newest floor", func(t *testing.T) {
		st := emptyState()
		bad := HistoryEntry{Name: "broken", Body: "bad"}
		st.History["a"] = append([]HistoryEntry{bad}, capWindow(2, old)...)
		st.History["b"] = capWindow(2, old)
		st.recomputeHistoryBytes()
		historyByteCap = st.totalHistoryBytes - historyEntryBytes(bad)
		UpdateActiveSessions(map[string]struct{}{ReplyID("a"): {}, ReplyID("b"): {}})
		st.reap(capTestNow)
		if len(st.History["a"]) != 2 || st.History["a"][0].Name == bad.Name {
			t.Fatal("malformed entry was not first")
		}
		historyByteCap = 1
		st.reap(capTestNow)
		for key, window := range st.History {
			if len(window) != 1 || window[0].Name != capEntry(old.Add(time.Second), "aa").Name {
				t.Fatalf("newest floor %s: %v", key, window)
			}
		}
		if st.reapAt(capTestNow, "") != 0 {
			t.Fatal("floor churn")
		}
	})
	t.Run("total order", func(t *testing.T) {
		at := old
		values := []historyOrder{{key: "z"}, {at: at, parsed: true, key: "a", name: "a"}, {at: at, parsed: true, key: "a", name: "b"}, {at: at, parsed: true, key: "b", name: "a"}}
		for i := 0; i < len(values)-1; i++ {
			if !values[i].before(values[i+1]) || values[i+1].before(values[i]) {
				t.Fatal("total order")
			}
		}
	})
}

func TestHistoryBaselineExpiryMtimeGuard(t *testing.T) {
	capTestSetup(t)
	root := t.TempDir()
	old := capEntry(capTestNow.Add(-31*24*time.Hour), "aa").Name
	recent := capEntry(capTestNow.Add(-time.Hour), "aa").Name
	st := emptyState()
	for _, key := range []string{"recent-dir", "old-dir", "absent", "bad", "recent-name"} {
		st.Baseline.History[key] = []string{old}
	}
	st.Baseline.History["bad"] = []string{"broken"}
	st.Baseline.History["recent-name"] = []string{recent}
	for _, key := range []string{"recent-dir", "old-dir"} {
		path := filepath.Join(root, key)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		at := capTestNow
		if key == "old-dir" {
			at = capTestNow.Add(-31 * 24 * time.Hour)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	beforeNamed, beforeReply := st.Baseline.Named, st.Baseline.Reply
	st.reapAt(capTestNow, root)
	for _, key := range []string{"old-dir", "absent"} {
		if _, ok := st.Baseline.History[key]; ok {
			t.Fatalf("not pruned %s", key)
		}
	}
	for _, key := range []string{"recent-dir", "bad", "recent-name"} {
		if _, ok := st.Baseline.History[key]; !ok {
			t.Fatalf("unsafe prune %s", key)
		}
	}
	if !reflect.DeepEqual(beforeNamed, st.Baseline.Named) || !reflect.DeepEqual(beforeReply, st.Baseline.Reply) {
		t.Fatal("reconciliation baselines changed")
	}
}

func TestHistoryStartupReliefPersistsAndInvalidates(t *testing.T) {
	capTestSetup(t)
	f := newMemFixture(t)
	p := f.open()
	st := &p.in.st
	old := capTestNow.Add(-time.Hour)
	st.apply(&record{History: map[string][]HistoryEntry{"closed": capWindow(2, old), "live": capWindow(3, old)}})
	f.send("inbox", "unread")
	st.Reply.Queues["return"] = []Envelope{{Content: "reply unread"}}
	st.Reply.Entries["return"] = ReplyEntry{LastSeen: capTestNow.Format(time.RFC3339Nano)}
	st.Listening["marker"] = ListeningMarker{SessionKey: "marker"}
	if err := p.in.ring.rotate(st); err != nil {
		t.Fatal(err)
	}
	f.kill(p)
	historyByteCap = 1
	p = f.open()
	st = &p.in.st
	if len(st.History) != 2 {
		t.Fatal("open evicted before roster")
	}
	store := f.paths.Store()
	_, closedRev, _, err := store.HistoryIfChanged("closed", HistoryRevision{})
	if err != nil {
		t.Fatal(err)
	}
	_, liveRev, _, err := store.HistoryIfChanged("live", HistoryRevision{})
	if err != nil {
		t.Fatal(err)
	}
	_, mailRev, _, err := store.SessionMailSnapshotIfChanged("return", []string{"closed", "live"}, SessionMailRevision{})
	if err != nil {
		t.Fatal(err)
	}
	beforeRevs, err := store.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	UpdateActiveSessions(map[string]struct{}{ReplyID("live"): {}})
	TriggerStartupRelief()
	after := wsstate.FileIOCounters()
	if after["file_io_atomic_replace"]-before["file_io_atomic_replace"] != 1 {
		t.Fatal("startup relief must rotate once")
	}
	if len(st.History["closed"]) != 0 || len(st.History["live"]) != 1 {
		t.Fatal("startup tiers")
	}
	for key, rev := range map[string]HistoryRevision{"closed": closedRev, "live": liveRev} {
		_, _, changed, err := store.HistoryIfChanged(key, rev)
		if err != nil || !changed {
			t.Fatalf("history memo %s changed=%v err=%v", key, changed, err)
		}
	}
	_, _, changed, err := store.SessionMailSnapshotIfChanged("return", []string{"closed", "live"}, mailRev)
	if err != nil || !changed {
		t.Fatal("session mail memo not invalidated", err)
	}
	afterRevs, err := store.Revisions()
	if err != nil || reflect.DeepEqual(beforeRevs, afterRevs) {
		t.Fatal("revisions unchanged", err)
	}
	TriggerStartupRelief()
	if wsstate.FileIOCounters()["file_io_atomic_replace"] != after["file_io_atomic_replace"] {
		t.Fatal("no-op relief rotated")
	}
	if contents(f.queue("inbox")) != "unread" || st.Reply.Queues["return"][0].Content != "reply unread" || len(st.Reply.Entries) != 1 || len(st.Listening) != 1 {
		t.Fatal("mail/presence lost")
	}
	f.kill(p)
	ResetActiveSessions()
	p = f.open()
	if len(p.in.st.History["closed"]) != 0 || len(p.in.st.History["live"]) != 1 {
		t.Fatal("relief not durable")
	}
	assertHistoryAccounting(t, &p.in.st)
}

func TestHistoryEvictionDoesNotReimportLegacy(t *testing.T) {
	capTestSetup(t)
	f := newMemFixture(t)
	key := "legacy"
	e := capEntry(capTestNow.Add(-time.Hour), "aa")
	path := filepath.Join(f.cache, HistoryDirName, key, e.Name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	p := f.open()
	if len(p.in.st.History[key]) != 1 {
		t.Fatal("legacy import missing")
	}
	historyByteCap = 1
	UpdateActiveSessions(nil)
	TriggerStartupRelief()
	if len(p.in.st.History[key]) != 0 || len(p.in.st.Baseline.History[key]) != 1 {
		t.Fatal("early eviction tombstone lost")
	}
	f.kill(p)
	ResetActiveSessions()
	p = f.open()
	if len(p.in.st.History[key]) != 0 {
		t.Fatal("evicted legacy file resurrected")
	}
}

func TestHistoryActiveSnapshotConcurrentRotation(t *testing.T) {
	capTestSetup(t)
	f := newMemFixture(t)
	p := f.open()
	historyByteCap = 1
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			UpdateActiveSessions(map[string]struct{}{ReplyID("live"): {}})
		}
	}()
	for i := 0; i < 30; i++ {
		p.in.mu.Lock()
		p.in.st.apply(&record{History: map[string][]HistoryEntry{"live": capWindow(2, capTestNow.Add(-time.Hour))}})
		p.in.reapState(capTestNow)
		err := p.in.ring.rotate(&p.in.st)
		p.in.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	assertHistoryAccounting(t, &p.in.st)
}

func TestHistoryPersistentInteractiveFileIO(t *testing.T) {
	capTestSetup(t)
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	before := wsstate.FileIOCounters()
	if _, err := store.History("key"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.NamedQueue(f.named, "inbox"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReplyQueue("reply"); err != nil {
		t.Fatal(err)
	}
	oldSize := p.in.ring.size
	if err := store.Update("history", func(tx *Tx) error {
		_, err := tx.AppendHistory("key", capTestNow, HistoryEntry{Body: "body"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	after := wsstate.FileIOCounters()
	for key, count := range after {
		if count != before[key] {
			t.Fatalf("interactive extra I/O %s=%d", key, count-before[key])
		}
	}
	if p.in.ring.size <= oldSize {
		t.Fatal("delta was not appended")
	}
	assertHistoryAccounting(t, &p.in.st)
}
