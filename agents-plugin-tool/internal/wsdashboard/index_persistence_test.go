package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type countingIndexStore struct {
	SessionIndexStore
	puts, batches, deletes int
	fail                   bool
}

func (s *countingIndexStore) PutSessionIndex(ctx context.Context, e wsmeta.SessionIndexEntry) error {
	s.puts++
	if s.fail {
		return errors.New("fixture write failure")
	}
	return s.SessionIndexStore.PutSessionIndex(ctx, e)
}
func (s *countingIndexStore) PutSessionIndexBatch(ctx context.Context, es []wsmeta.SessionIndexEntry, seed bool) error {
	s.batches++
	if s.fail {
		return errors.New("fixture batch failure")
	}
	return s.SessionIndexStore.PutSessionIndexBatch(ctx, es, seed)
}
func (s *countingIndexStore) DeleteSessionIndex(ctx context.Context, id string) error {
	s.deletes++
	if s.fail {
		return errors.New("fixture delete failure")
	}
	return s.SessionIndexStore.DeleteSessionIndex(ctx, id)
}

func loadIndexSnapshot(t *testing.T, s *wsmeta.Store) *wsmeta.Snapshot {
	t.Helper()
	snap, err := s.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestSessionIndexWriteThroughAndAgedStamp(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	store := &countingIndexStore{SessionIndexStore: meta}
	source := newFakeSource()
	now := time.Now().Truncate(time.Millisecond)
	x := NewIndex(IndexOptions{Dir: dir, Source: source, Now: func() time.Time { return now }, LabelLookup: func(string) string { return "" }, SessionIndex: store})
	// The empty install still commits an explicit marker.
	x.Refresh()
	if !loadIndexSnapshot(t, meta).SessionIndexSeeded {
		t.Fatal("empty install unseeded")
	}
	reg := register(t, dir, "persist001", project, now)
	reg.Hosted = true
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	source.set(reg.ReplyID, SessionData{HasBoard: true, CountPolicy: 2, OpenAskIDs: "a b", Resumable: true, Fingerprint: "a", NonLiveFingerprint: "non", LiveStores: LiveStoreFingerprint{known: AllLiveStores, parts: [4]string{"a", "b", "c", "d"}}, SnapshotUpdatedAt: now, SnapshotStaleAt: now.Add(time.Minute)})
	x.RefreshSession(reg.ReplyID)
	row := loadIndexSnapshot(t, meta).SessionIndex[reg.ReplyID]
	if row.DirIdentity != "" || !row.HasBoard || row.CountPolicy != 2 || row.SnapshotUpdatedAt != now.UnixMilli() {
		t.Fatalf("new row: %+v", row)
	}
	before := store.puts
	x.RefreshSession(reg.ReplyID)
	if store.puts != before {
		t.Fatal("no-op wrote SQLite")
	}
	reg.HeartbeatAt = stampFor(now.Add(time.Second))
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	x.RefreshSession(reg.ReplyID)
	if store.puts != before {
		t.Fatal("heartbeat wrote SQLite")
	}
	if err := WriteSessionHidden(dir, reg.ReplyID, true); err != nil {
		t.Fatal(err)
	}
	x.RefreshSession(reg.ReplyID)
	if !loadIndexSnapshot(t, meta).SessionIndex[reg.ReplyID].Hidden {
		t.Fatal("hidden not persisted")
	}
	reg.EndedAt = stampFor(now)
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	x.RefreshSession(reg.ReplyID)
	if loadIndexSnapshot(t, meta).SessionIndex[reg.ReplyID].EndedAt != reg.EndedAt {
		t.Fatal("end not persisted")
	}
	ageRegistration(t, dir, reg.ReplyID)
	before = store.puts
	x.Refresh()
	if row = loadIndexSnapshot(t, meta).SessionIndex[reg.ReplyID]; row.DirIdentity == "" || store.puts != before+1 {
		t.Fatalf("aged stamp not persisted once: %+v puts %d -> %d", row, before, store.puts)
	}
	x.Refresh()
	if store.puts != before+1 {
		t.Fatal("aged stamp wrote repeatedly")
	}
	// Persistence errors on a changed row retry even if the next read is a no-op.
	store.fail = true
	source.set(reg.ReplyID, SessionData{Fingerprint: "changed"})
	x.RefreshSession(reg.ReplyID)
	store.fail = false
	x.RefreshSession(reg.ReplyID)
	if loadIndexSnapshot(t, meta).SessionIndex[reg.ReplyID].Fingerprint != "changed" {
		t.Fatal("failed write not retried")
	}
	if err := os.RemoveAll(SessionDir(dir, reg.ReplyID)); err != nil {
		t.Fatal(err)
	}
	store.fail = true
	x.Refresh()
	store.fail = false
	x.Refresh()
	if _, ok := loadIndexSnapshot(t, meta).SessionIndex[reg.ReplyID]; ok {
		t.Fatal("failed deletion not retried")
	}
}

func TestSessionIndexRefreshListedPersistsAgedStatStampWhenListingLags(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	store := &countingIndexStore{SessionIndexStore: meta}
	source := newFakeSource()
	now := time.Now().Truncate(time.Millisecond)
	x := NewIndex(IndexOptions{Dir: dir, Source: source, Now: func() time.Time { return now }, LabelLookup: func(string) string { return "" }, SessionIndex: store})
	x.Refresh()
	reg := register(t, dir, "lagstamp01", project, now)
	reg.EndedAt = stampFor(now)
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	source.set(reg.ReplyID, SessionData{Fingerprint: "a"})
	x.RefreshSession(reg.ReplyID)
	ageRegistration(t, dir, reg.ReplyID)
	before := store.puts
	// Simulate Windows NTFS ReadDir returning a stale pre-Chtimes listing stamp
	// (zeroed as racy) while os.Stat sees the aged directory mtime.
	x.refreshListed(reg, wsstate.DirStamp{}, false, false, &RefreshSweep{})
	row := loadIndexSnapshot(t, meta).SessionIndex[reg.ReplyID]
	if row.DirIdentity == "" || store.puts != before+1 {
		t.Fatalf("aged stat stamp not persisted once: %+v puts %d -> %d", row, before, store.puts)
	}
	x.refreshListed(reg, wsstate.DirStamp{}, false, false, &RefreshSweep{})
	if store.puts != before+1 {
		t.Fatalf("aged stat stamp wrote repeatedly: puts %d -> %d", before+1, store.puts)
	}
}

func TestSessionIndexColdStartConstantIO(t *testing.T) {
	for _, n := range []int{10, 500} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			dir, project := t.TempDir(), t.TempDir()
			meta, _ := openTestMetaStore(t, dir)
			source := newFakeSource()
			now := time.Now().Truncate(time.Millisecond)
			opts := IndexOptions{Dir: dir, Source: source, Now: func() time.Time { return now }, LabelLookup: func(string) string { return "label" }, SessionIndex: meta}
			for i := 0; i < n; i++ {
				id := fmt.Sprintf("cold%05d", i)
				reg := register(t, dir, id, project, now.Add(-time.Hour))
				if i%2 == 0 {
					reg.EndedAt = stampFor(now.Add(-time.Minute))
					if err := WriteRegistration(dir, reg); err != nil {
						t.Fatal(err)
					}
				}
				// OpenUnheldAskIDs is unpersisted; hydration rebuilds it from CountPolicy.
				source.set(id, SessionData{HasBoard: true, CountPolicy: 2, OpenAskIDs: "1 2", OpenUnheldAskIDs: "1 2", CountUnheldAcks: 2, OpenAckIDs: "3 4", Fingerprint: id, NonLiveFingerprint: "non", Resumable: true, SnapshotUpdatedAt: now.Add(-time.Hour), SnapshotStaleAt: now.Add(-time.Minute), LiveStores: LiveStoreFingerprint{known: AllLiveStores, parts: [4]string{"1", "2", "3", "4"}}})
				ageRegistration(t, dir, id)
			}
			first := NewIndex(opts)
			first.Refresh()
			first.Settle() // Snapshot fixtures need complete store evidence.
			snap := loadIndexSnapshot(t, meta)
			first.Close() // Join before advancing the fixture clock.
			if !snap.SessionIndexSeeded || len(snap.SessionIndex) != n {
				t.Fatalf("backfill: %d rows seeded=%t", len(snap.SessionIndex), snap.SessionIndexSeeded)
			}
			// Simulate a process restart: no registration or source cache survives.
			registrationCache.mu.Lock()
			registrationCache.entries = nil
			registrationCache.mu.Unlock()
			coldSource := newFakeSource()
			opts.Source = coldSource
			changes := 0
			opts.OnChange = func(string) { changes++ }
			// A multi-day downtime must not expire all restored validation stamps.
			now = now.Add(72 * time.Hour)
			oldListedNow := registrationListedNow
			registrationListedNow = func() time.Time { return now }
			t.Cleanup(func() { registrationListedNow = oldListedNow })
			x := NewIndex(opts)
			before := wsstate.FileIOCounters()
			x.HydrateFromSnapshot(snap)
			if x.Loaded() {
				t.Fatal("hydration published readiness before reconciliation")
			}
			x.Refresh()
			after := wsstate.FileIOCounters()
			assertFrozenIndexIO(t, before, after)
			t.Logf("%d frozen rows at boot: stat=%d read_file=%d read_dir=%d", n, after["file_io_stat"]-before["file_io_stat"], after["file_io_read_file"]-before["file_io_read_file"], after["file_io_read_dir"]-before["file_io_read_dir"])
			if !x.Loaded() || len(x.Sessions()) != n || len(coldSource.readCounts()) != 0 || changes != 0 {
				t.Fatalf("cold hydration: loaded=%t count=%d reads=%v changes=%d", x.Loaded(), len(x.Sessions()), coldSource.readCounts(), changes)
			}
			s, _ := x.Session("cold00000")
			if s.Rev != 1 || s.Label != "label" || !s.HasBoard || s.CountPolicy != 2 || !s.Resumable || s.OpenAskIDs != "1 2" || s.CountUnheldAcks != 2 || s.OpenAckIDs != "3 4" {
				t.Fatalf("frozen session lost: %+v", s)
			}
			if !reflect.DeepEqual(first.sessions["cold00000"].data, x.sessions["cold00000"].data) {
				t.Fatal("frozen SessionData lost")
			}
			now = now.Add(5 * time.Minute)
			before = wsstate.FileIOCounters()
			x.Refresh()
			if _, err := ReadRegistrations(dir); err != nil {
				t.Fatal(err)
			}
			if got := pruneRegistrationsWith(dir, now, 180*24*time.Hour, func(string) (agentRecordEnd, bool) { return agentRecordEnd{}, false }, nil, nil); got != 0 {
				t.Fatal("non-expired pruned")
			}
			after = wsstate.FileIOCounters()
			if after["file_io_read_dir"]-before["file_io_read_dir"] != 3 {
				t.Fatal("unexpected steady-state listings")
			}
			for _, site := range []string{"registry.go", "registry_listed.go", "index_persistence.go"} {
				if ioDelta(before, after, site, "stat")+ioDelta(before, after, site, "read_file") != 0 {
					t.Fatalf("steady-state per-row I/O at %s", site)
				}
			}
			t.Logf("%d frozen rows: cold stat=%d read_file=%d read_dir=%d", n, after["file_io_stat"]-before["file_io_stat"], after["file_io_read_file"]-before["file_io_read_file"], after["file_io_read_dir"]-before["file_io_read_dir"])
		})
	}
}

func assertFrozenIndexIO(t *testing.T, before, after map[string]int64) {
	t.Helper()
	if d := after["file_io_read_dir"] - before["file_io_read_dir"]; d != 1 {
		t.Fatalf("cold ReadDir=%d want 1", d)
	}
	if d := after["file_io_stat"] - before["file_io_stat"]; d > 1 {
		t.Fatalf("cold Stat=%d want at most one project probe", d)
	}
	if d := after["file_io_read_file"] - before["file_io_read_file"]; d != 0 {
		t.Fatalf("cold ReadFile=%d want 0", d)
	}
}

func TestSessionIndexBackfillRetriesFailedListing(t *testing.T) {
	dir := t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	// A non-directory sessions path fails ReadDir without platform permissions.
	if err := os.WriteFile(filepath.Join(dir, sessionsDirName), []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	x := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), SessionIndex: meta})
	x.Refresh()
	if x.Loaded() || loadIndexSnapshot(t, meta).SessionIndexSeeded {
		t.Fatal("failed listing marked complete")
	}
	if err := os.Remove(filepath.Join(dir, sessionsDirName)); err != nil {
		t.Fatal(err)
	}
	x.Refresh()
	if !x.Loaded() || !loadIndexSnapshot(t, meta).SessionIndexSeeded {
		t.Fatal("listing retry failed")
	}
}

type boardHoldRestartSource struct {
	mu   sync.Mutex
	data SessionData
	held []int
}

func (s *boardHoldRestartSource) ReadSession(reg Registration) (SessionData, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data, true, nil
}

func (s *boardHoldRestartSource) SetBoardHold(_ Registration, itemID int, held bool) ([]int, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if held {
		s.held = []int{itemID}
		s.data.CountPolicy = 1
		s.data.OpenAskIDs = "2"
		s.data.Fingerprint = "held-fp"
		s.data.NonLiveFingerprint = "held-nonlive"
	}
	return append([]int(nil), s.held...), true, nil
}

func TestDaemonCloseDrainsAsyncBoardHoldRereadBeforeMetaClose(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	now := time.Now().Truncate(time.Millisecond)
	const id = "holdclose1"
	reg := register(t, dir, id, project, now.Add(-time.Hour))
	reg.EndedAt = stampFor(now.Add(-time.Minute))
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	ageRegistration(t, dir, id)

	src := &boardHoldRestartSource{data: SessionData{
		HasBoard:           true,
		CountPolicy:        2,
		OpenAskIDs:         "1 2",
		Fingerprint:        "initial-fp",
		NonLiveFingerprint: "initial-nonlive",
		Resumable:          true,
		SnapshotUpdatedAt:  now.Add(-time.Hour),
		SnapshotStaleAt:    now.Add(-time.Minute),
		LiveStores:         LiveStoreFingerprint{known: AllLiveStores, parts: [4]string{"1", "2", "3", "4"}},
	}}
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Sessions: src})
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "initial refresh done", d.InitialRefreshDone())
	// Re-age after initial audit/sidecar setup so the persisted DirStamp is aged
	// (matching a cold/ended session whose restart skips board reads).
	ageRegistration(t, dir, id)
	d.index.Refresh()
	// Prime lastScheduled so the board-hold Reread enters the 1s cooldown path.
	d.index.Reread(id)
	d.index.Settle()

	req := httptest.NewRequest(http.MethodPost, "/s/"+id+"/board/hold", bytes.NewBufferString(`{"id":1,"held":true}`))
	req.Host = "127.0.0.1"
	req.Header.Set("Origin", "http://127.0.0.1")
	rec := httptest.NewRecorder()
	d.handleBoardHold(rec, req, id)
	if rec.Code != http.StatusOK {
		t.Fatalf("board hold status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Close immediately while the async reread is in its cooldown window.
	// Daemon.Close must wake and flush it before closing d.meta.
	d.Close()

	// Reopen the SQLite store cleanly and verify cold hydration sees CountPolicy=1.
	registrationCache.mu.Lock()
	registrationCache.entries = nil
	registrationCache.mu.Unlock()
	reopened, snap := openTestMetaStore(t, dir)
	row, ok := snap.SessionIndex[id]
	if !ok {
		t.Fatalf("missing persisted row for %s", id)
	}
	if row.CountPolicy != 1 || row.NonLiveFingerprint != "held-nonlive" {
		t.Fatalf("stale row after Daemon.Close: CountPolicy=%d NonLiveFingerprint=%q", row.CountPolicy, row.NonLiveFingerprint)
	}

	coldSource := newFakeSource()
	x2 := NewIndex(IndexOptions{Dir: dir, Source: coldSource, SessionIndex: reopened})
	x2.HydrateFromSnapshot(snap)
	x2.Refresh()
	s, ok := x2.Session(id)
	if !ok || s.CountPolicy != 1 {
		t.Fatalf("hydrated session after restart = %+v (ok=%v), want CountPolicy=1", s, ok)
	}
}

func TestSessionIndexHydratedSkipWhenListingLagsBehindStatStamp(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	source := newFakeSource()
	now := time.Now().Truncate(time.Millisecond)
	const id = "laghydrate1"
	reg := register(t, dir, id, project, now.Add(-time.Hour))
	reg.Hosted = true
	reg.EndedAt = stampFor(now.Add(-time.Minute))
	if err := WriteRegistration(dir, reg); err != nil {
		t.Fatal(err)
	}
	ageRegistration(t, dir, id)
	source.set(id, SessionData{
		HasBoard:           true,
		CountPolicy:        1,
		OpenAskIDs:         "2",
		Fingerprint:        "fp-1",
		NonLiveFingerprint: "non-1",
		Resumable:          true,
		SnapshotUpdatedAt:  now.Add(-time.Hour),
		SnapshotStaleAt:    now.Add(-time.Minute),
		LiveStores:         LiveStoreFingerprint{known: AllLiveStores, parts: [4]string{"1", "2", "3", "4"}},
	})
	first := NewIndex(IndexOptions{Dir: dir, Source: source, SessionIndex: meta})
	first.Refresh()
	first.Settle() // Snapshot fixtures need complete store evidence.
	// Re-age and refresh the single session via os.Stat (simulating a second
	// SetFileTime or child update whose os.Stat stamp advances ahead of NTFS ReadDir).
	ageRegistration(t, dir, id)
	first.RefreshSession(id)
	snap := loadIndexSnapshot(t, meta)
	row := snap.SessionIndex[id]
	if row.DirIdentity == "" || row.CountPolicy != 1 {
		t.Fatalf("unexpected persisted row: %+v", row)
	}

	registrationCache.mu.Lock()
	registrationCache.entries = nil
	registrationCache.mu.Unlock()
	coldSource := newFakeSource()
	x2 := NewIndex(IndexOptions{Dir: dir, Source: coldSource, SessionIndex: meta})
	x2.HydrateFromSnapshot(snap)

	// Both a zeroed racy listing stamp and a stale older non-empty listing stamp
	// must verify against os.Stat and keep the hydrated row without reading Source.
	staleStamp := indexStamp(row)
	staleStamp.MtimeNS -= int64(time.Minute)
	for _, lagged := range []wsstate.DirStamp{{}, staleStamp} {
		x2.refreshListed(reg, lagged, true, false, &RefreshSweep{})
		s, ok := x2.Session(id)
		if !ok || s.CountPolicy != 1 || s.Rev != 1 || coldSource.readCounts()[id] != 0 {
			t.Fatalf("lagged stamp %+v caused reread: session=%+v ok=%v reads=%v", lagged, s, ok, coldSource.readCounts())
		}
	}

	// A real offline change updating SessionDir's os.Stat stamp must still be
	// detected even when ReadDir continues to return the stale stamp.
	if err := WriteSessionHidden(dir, id, true); err != nil {
		t.Fatal(err)
	}
	coldSource.set(id, SessionData{HasBoard: true, CountPolicy: 1, OpenAskIDs: "2", Fingerprint: "fp-1", NonLiveFingerprint: "non-1"})
	x2.refreshListed(reg, staleStamp, true, false, &RefreshSweep{})
	s, ok := x2.Session(id)
	if !ok || !s.Hidden || s.Rev != 2 || coldSource.readCounts()[id] != 1 {
		t.Fatalf("real change missed when listing lagged: session=%+v ok=%v reads=%v", s, ok, coldSource.readCounts())
	}
}

type laggingZeroDirEntry struct {
	os.DirEntry
}

func (laggingZeroDirEntry) Info() (os.FileInfo, error) {
	return nil, os.ErrNotExist
}

func setupHydratedPeriodicRevalidation(t *testing.T, id string, ended bool, clock *time.Time) (dir string, reg Registration, snap *wsmeta.Snapshot, restarted *fakeSource, x2 *Index, entries []os.DirEntry) {
	t.Helper()
	dir, project := t.TempDir(), t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	source := newFakeSource()
	oldListedNow := registrationListedNow
	registrationListedNow = func() time.Time { return *clock }
	t.Cleanup(func() { registrationListedNow = oldListedNow })

	reg = register(t, dir, id, project, clock.Add(-time.Hour))
	if ended {
		reg.EndedAt = stampFor(clock.Add(-time.Minute))
		if err := WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
	}
	ageRegistration(t, dir, id)
	source.set(id, SessionData{
		HasBoard:           true,
		CountPolicy:        1,
		OpenAskIDs:         "1",
		Fingerprint:        "fp-initial",
		NonLiveFingerprint: "non-initial",
		SnapshotUpdatedAt:  clock.Add(-time.Hour),
		SnapshotStaleAt:    clock.Add(-time.Minute),
		LiveStores:         LiveStoreFingerprint{known: AllLiveStores, parts: [4]string{"1", "2", "3", "4"}},
	})
	opts := IndexOptions{Dir: dir, Source: source, Now: func() time.Time { return *clock }, SessionIndex: meta}
	first := NewIndex(opts)
	first.Refresh()
	first.Settle() // Snapshot fixtures need complete store evidence.
	ageRegistration(t, dir, id)
	first.RefreshSession(id)
	snap = loadIndexSnapshot(t, meta)
	row := snap.SessionIndex[id]
	if row.DirIdentity == "" || row.CountPolicy != 1 {
		t.Fatalf("unexpected persisted row: %+v", row)
	}

	registrationCache.mu.Lock()
	registrationCache.entries = nil
	registrationCache.mu.Unlock()
	restarted = newFakeSource()
	// Simulate an in-place store change that leaves SessionDir's os.Stat stamp unchanged.
	restarted.set(id, SessionData{
		HasBoard:           true,
		CountPolicy:        3,
		OpenAskIDs:         "1 2 3",
		Fingerprint:        "fp-inplace",
		NonLiveFingerprint: "non-inplace",
		SnapshotUpdatedAt:  clock.Add(-time.Hour),
		SnapshotStaleAt:    clock.Add(-time.Minute),
		LiveStores:         LiveStoreFingerprint{known: AllLiveStores, parts: [4]string{"1", "2", "3", "4"}},
	})
	opts.Source = restarted
	x2 = NewIndex(opts)
	x2.HydrateFromSnapshot(snap)

	var err error
	entries, err = os.ReadDir(filepath.Join(dir, sessionsDirName))
	if err != nil || len(entries) != 1 {
		t.Fatalf("ReadDir = %d, err=%v", len(entries), err)
	}
	return dir, reg, snap, restarted, x2, entries
}

func TestSessionIndexHydratedListingLagPreservesPeriodicRevalidation(t *testing.T) {
	cases := []struct {
		name       string
		ended      bool
		revalidate time.Duration
	}{
		{name: "cold", ended: false, revalidate: registrationListedRevalidate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := time.Now().Truncate(time.Millisecond)
			dir, reg, snap, restarted, x2, entries := setupHydratedPeriodicRevalidation(t, "reval"+tc.name, tc.ended, &clock)
			id := reg.ReplyID
			row := snap.SessionIndex[id]

			staleStamp := indexStamp(row)
			staleStamp.MtimeNS -= int64(time.Minute)

			// Seed registration cache as if a prior lagged listing matched and set dirAt.
			listedInfo, err := entries[0].Info()
			if err != nil {
				t.Fatal(err)
			}
			registrationCache.mu.Lock()
			e := registrationCache.entries[RegistrationPath(dir, id)]
			e.dirInfo, e.dirStamp, e.dirAt = listedInfo, wsstate.DirStampOf(listedInfo), clock
			registrationCache.entries[RegistrationPath(dir, id)] = e
			registrationCache.mu.Unlock()

			// Before deadline expiry, lagged listing keeps the hydrated row without rereading.
			clock = clock.Add(tc.revalidate - time.Second)
			_, _, changedBefore, revalBefore, err := readRegistrationListedDetail(dir, entries[0])
			if err != nil || changedBefore || revalBefore {
				t.Fatalf("before deadline: changed=%v revalidated=%v err=%v", changedBefore, revalBefore, err)
			}
			x2.refreshListed(reg, staleStamp, true, revalBefore, &RefreshSweep{})
			if s, ok := x2.Session(id); !ok || s.CountPolicy != 1 || s.Rev != 1 || restarted.readCounts()[id] != 0 {
				t.Fatalf("reread before deadline: session=%+v ok=%v reads=%v", s, ok, restarted.readCounts())
			}

			// Once the revalidation deadline expires, refreshListed must still reread even
			// when the listing stamp lags and os.Stat matches the persisted stamp.
			clock = clock.Add(time.Second)
			gotReg, _, changedAt, revalAt, err := readRegistrationListedDetail(dir, entries[0])
			if err != nil || !changedAt || !revalAt {
				t.Fatalf("at deadline: changed=%v revalidated=%v err=%v", changedAt, revalAt, err)
			}
			x2.refreshListed(gotReg, staleStamp, changedAt, revalAt, &RefreshSweep{})
			if s, ok := x2.Session(id); !ok || s.CountPolicy != 3 || s.Rev != 2 || restarted.readCounts()[id] != 1 {
				t.Fatalf("deadline revalidation skipped under lagged listing: session=%+v ok=%v reads=%v", s, ok, restarted.readCounts())
			}
		})
	}
}

func TestSessionIndexHydratedZeroedListingChainedRevalidation(t *testing.T) {
	cases := []struct {
		name       string
		ended      bool
		revalidate time.Duration
	}{
		{name: "cold", ended: false, revalidate: registrationListedRevalidate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := time.Now().Truncate(time.Millisecond)
			dir, reg, _, restarted, x2, entries := setupHydratedPeriodicRevalidation(t, "chain"+tc.name, tc.ended, &clock)
			id := reg.ReplyID
			zeroEntry := laggingZeroDirEntry{DirEntry: entries[0]}

			// First zeroed sweep: ReadRegistration overwrites the registrationCache entry,
			// dropping dirInfo/dirStamp, while dirAt and entry.validatedAt remain anchored.
			gotReg1, gotStamp1, changed1, reval1, err := readRegistrationListedDetail(dir, zeroEntry)
			if err != nil || !changed1 || reval1 || gotStamp1.Identity != "" {
				t.Fatalf("sweep 1: stamp=%+v changed=%v reval=%v err=%v", gotStamp1, changed1, reval1, err)
			}
			x2.refreshListed(gotReg1, gotStamp1, changed1, reval1, &RefreshSweep{})
			if s, ok := x2.Session(id); !ok || s.CountPolicy != 1 || s.Rev != 1 || restarted.readCounts()[id] != 0 {
				t.Fatalf("sweep 1 reread unexpectedly: session=%+v ok=%v reads=%v", s, ok, restarted.readCounts())
			}

			// Second zeroed sweep just before deadline: knownStamp is now false, yet
			// listing lag must stay suppressed until the periodic deadline expires.
			clock = clock.Add(tc.revalidate - time.Second)
			gotReg2, gotStamp2, changed2, reval2, err := readRegistrationListedDetail(dir, zeroEntry)
			if err != nil || changed2 || reval2 || gotStamp2.Identity != "" {
				t.Fatalf("sweep 2 before deadline: stamp=%+v changed=%v reval=%v err=%v", gotStamp2, changed2, reval2, err)
			}
			x2.refreshListed(gotReg2, gotStamp2, changed2, reval2, &RefreshSweep{})
			if s, ok := x2.Session(id); !ok || s.CountPolicy != 1 || s.Rev != 1 || restarted.readCounts()[id] != 0 {
				t.Fatalf("sweep 2 reread before deadline: session=%+v ok=%v reads=%v", s, ok, restarted.readCounts())
			}

			// Third zeroed sweep once deadline expires: must force a reread despite zeroed
			// listing and unchanged os.Stat, picking up the in-place store edit.
			clock = clock.Add(time.Second)
			gotReg3, gotStamp3, changed3, reval3, err := readRegistrationListedDetail(dir, zeroEntry)
			if err != nil || !changed3 || !reval3 || gotStamp3.Identity != "" {
				t.Fatalf("sweep 3 at deadline: stamp=%+v changed=%v reval=%v err=%v", gotStamp3, changed3, reval3, err)
			}
			x2.refreshListed(gotReg3, gotStamp3, changed3, reval3, &RefreshSweep{})
			if s, ok := x2.Session(id); !ok || s.CountPolicy != 3 || s.Rev != 2 || restarted.readCounts()[id] != 1 {
				t.Fatalf("sweep 3 missed deadline revalidation: session=%+v ok=%v reads=%v", s, ok, restarted.readCounts())
			}

			// Fourth zeroed sweep immediately after revalidation: anchor updated so it does
			// not loop rereading before the next 1h/24h window.
			gotReg4, gotStamp4, changed4, reval4, err := readRegistrationListedDetail(dir, zeroEntry)
			if err != nil || changed4 || reval4 || gotStamp4.Identity != "" {
				t.Fatalf("sweep 4 post-reval: stamp=%+v changed=%v reval=%v err=%v", gotStamp4, changed4, reval4, err)
			}
			x2.refreshListed(gotReg4, gotStamp4, changed4, reval4, &RefreshSweep{})
			if s, ok := x2.Session(id); !ok || s.CountPolicy != 3 || s.Rev != 2 || restarted.readCounts()[id] != 1 {
				t.Fatalf("sweep 4 looped reread: session=%+v ok=%v reads=%v", s, ok, restarted.readCounts())
			}
		})
	}
}

func (s *boardHoldRestartSource) SetBoardHolds(reg Registration, ids []int, held bool) ([]int, []int, bool, error) {
	var all []int
	for _, id := range ids {
		var err error
		all, _, err = s.SetBoardHold(reg, id, held)
		if err != nil {
			return nil, nil, false, err
		}
	}
	return ids, all, true, nil
}

func TestSessionIndexHydrateParkedColdEligibility(t *testing.T) {
	for _, tc := range []struct {
		name                                    string
		owned, parked, external, changed, ended bool
		n                                       int
	}{
		{name: "parked", owned: true, parked: true, n: 50},
		{name: "resident_baseline", owned: true, n: 50},
		{name: "cold", n: 1},
		{name: "external", external: true, n: 1},
		{name: "parked_changed", owned: true, parked: true, changed: true, n: 1},
		{name: "parked_ended", owned: true, parked: true, ended: true, n: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, project := t.TempDir(), t.TempDir()
			meta, _ := openTestMetaStore(t, dir)
			now := time.Now().Truncate(time.Millisecond)
			source := newFakeSource()
			opts := IndexOptions{Dir: dir, Source: source, SessionIndex: meta, Now: func() time.Time { return now }, OwnedLive: func(string) bool { return tc.owned }}
			for i := 0; i < tc.n; i++ {
				id := fmt.Sprintf("parked%03d", i)
				beat := now.Add(-time.Hour)
				if tc.external {
					beat = now
				}
				reg := register(t, dir, id, project, beat)
				reg.Hosted = true
				if err := WriteRegistration(dir, reg); err != nil {
					t.Fatal(err)
				}
				ageRegistration(t, dir, id)
				source.set(id, SessionData{Fingerprint: "frozen", SnapshotStaleAt: now.Add(-time.Minute)})
			}
			first := NewIndex(opts)
			first.Refresh()
			first.Settle() // Snapshot fixtures need complete store evidence.
			snap := loadIndexSnapshot(t, meta)
			for id, row := range snap.SessionIndex {
				if row.DirIdentity == "" || row.CachedLive != (tc.owned || tc.external) {
					t.Fatalf("row %s: %+v", id, row)
				}
			}
			restarted := newFakeSource()
			opts.Source = restarted
			opts.OwnedParked = func(string) bool { return tc.parked }
			x := NewIndex(opts)
			x.HydrateFromSnapshot(snap)
			wantRetry := tc.external || (tc.owned && !tc.parked)
			for id, entry := range x.sessions {
				if entry.retry != wantRetry {
					t.Fatalf("%s retry=%v want %v", id, entry.retry, wantRetry)
				}
				if tc.owned && !entry.session.Registration.Live(now) {
					t.Fatal("owned presentation lost")
				}
			}
			if tc.changed || tc.ended {
				reg, err := ReadRegistration(dir, "parked000")
				if err != nil {
					t.Fatal(err)
				}
				if tc.ended {
					reg.EndedAt = stampFor(now)
				} else {
					reg.Project = t.TempDir()
				}
				if err := WriteRegistration(dir, reg); err != nil {
					t.Fatal(err)
				}
			}
			phase := wsstate.BeginStartupPhase()
			x.RefreshCounted(phase)
			counts := phase.Iterations()
			wantReads := int64(0)
			wantDeferred := int64(0)
			if wantRetry {
				wantReads = int64(tc.n)
			}
			if tc.changed || tc.ended {
				wantDeferred = int64(tc.n)
			}
			if counts["full_reads"] != wantReads || counts["deferred"] != wantDeferred || counts["cached_skipped"] != int64(tc.n)-wantReads-wantDeferred {
				t.Fatalf("counts=%v want reads=%d deferred=%d", counts, wantReads, wantDeferred)
			}
			x.Settle() // Source evidence may arrive after the registry barrier.
			reads := 0
			for _, n := range restarted.readCounts() {
				reads += n
			}
			if int64(reads) != wantReads+wantDeferred {
				t.Fatalf("source reads=%d want=%d", reads, wantReads+wantDeferred)
			}
			t.Logf("population=%d full_reads=%d cached_skipped=%d", tc.n, counts["full_reads"], counts["cached_skipped"])
		})
	}
}

func TestSessionIndexPreAckHydrationDefaults(t *testing.T) {
	reg := Registration{ReplyID: "oldcache", Project: t.TempDir()}
	raw, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	snap := &wsmeta.Snapshot{SessionIndexSeeded: true, SessionIndex: map[string]wsmeta.SessionIndexEntry{
		reg.ReplyID: {ReplyID: reg.ReplyID, RegistrationJSON: raw, CountPolicy: 2, OpenAskIDs: "1 2"},
	}}
	x := NewIndex(IndexOptions{Dir: t.TempDir(), Source: newFakeSource()})
	x.HydrateFromSnapshot(snap)
	s, ok := x.Session(reg.ReplyID)
	if !ok || s.CountPolicy != 2 || s.OpenAskIDs != "1 2" || s.CountUnheldAcks != 0 || s.OpenAckIDs != "" {
		t.Fatalf("legacy hydration: %+v", s)
	}
}

// OpenUnheldAskIDs is not persisted; hydration rebuilds it only when the
// persisted hold-excluding CountPolicy proves which IDs are unheld.
func TestSessionIndexHydratesUnheldAskIDs(t *testing.T) {
	for _, tc := range []struct {
		asks   string
		unheld int
		want   string
	}{
		{"1 2", 2, "1 2"},
		{"1 2", 0, ""},
		// Ambiguous: one of two asks is held, so no ID is surfaced.
		{"1 2", 1, ""},
		{"", 0, ""},
	} {
		reg := Registration{ReplyID: "unheldcache", Project: t.TempDir()}
		raw, err := json.Marshal(reg)
		if err != nil {
			t.Fatal(err)
		}
		snap := &wsmeta.Snapshot{SessionIndexSeeded: true, SessionIndex: map[string]wsmeta.SessionIndexEntry{
			reg.ReplyID: {ReplyID: reg.ReplyID, RegistrationJSON: raw, CountPolicy: tc.unheld, OpenAskIDs: tc.asks},
		}}
		x := NewIndex(IndexOptions{Dir: t.TempDir(), Source: newFakeSource()})
		x.HydrateFromSnapshot(snap)
		s, ok := x.Session(reg.ReplyID)
		if !ok || s.OpenAskIDs != tc.asks || s.OpenUnheldAskIDs != tc.want {
			t.Fatalf("hydrate asks=%q unheld=%d: %+v, want unheld IDs %q", tc.asks, tc.unheld, s, tc.want)
		}
	}
}
