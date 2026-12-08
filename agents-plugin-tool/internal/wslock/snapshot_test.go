package wslock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func writeAttempt(t *testing.T, l *Lock, e entry, identity Identity) {
	t.Helper()
	data, err := json.Marshal(record{Version: 1, Identity: identity})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(l.dir, e.filename()), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotOrderAndDisplayOnly(t *testing.T) {
	now := time.Duration(0)
	l := testLock(t, t.TempDir(), Options{Now: func() time.Duration { return now }, SuspectAfter: 3 * time.Second})
	ids := []string{
		"00000000-0000-4000-8000-000000000001",
		"00000000-0000-4000-8000-000000000002",
		"00000000-0000-4000-8000-000000000003",
	}
	// Publish out of order; the second waiter has a dead domain, which Snapshot
	// must retain rather than fencing or garbage-collecting it.
	for _, i := range []int{2, 0, 1} {
		phase := "waiting"
		if i == 0 {
			phase = "held"
		}
		d := newFake(l)
		d.identity.Domain = ids[i]
		d.empty = i == 2
		l.peers[ids[i]] = &peer{identity: d.identity, domain: d}
		e := entry{boot: l.boot, ticket: 2, id: ids[i], generation: 1, phase: phase}
		writeAttempt(t, l, e, d.identity)
	}
	// Same attempt, later generation: only the latest phase appears.
	writeAttempt(t, l, entry{boot: l.boot, ticket: 2, id: ids[0], generation: 2, phase: "future"}, l.peers[ids[0]].identity)
	// Warm each seeded peer through the generation-keyed record loader before
	// measuring unchanged snapshots; the stub must obey the runtime contract.
	if _, err := l.Snapshot(testContext(t)); err != nil {
		t.Fatal(err)
	}
	before := l.CountFileIO()
	var snapshot Snapshot
	for n := 0; n < 5; n++ {
		now = time.Duration(n) * time.Second
		var err error
		snapshot, err = l.Snapshot(testContext(t))
		if err != nil {
			t.Fatal(err)
		}
	}
	after := l.CountFileIO()
	if after.Opens != before.Opens || after.Reads != before.Reads || after.Unlinks != before.Unlinks {
		t.Fatalf("display snapshot reopened or unlinked records: before=%+v after=%+v", before, after)
	}
	if snapshot.Dir != l.dir || snapshot.Boot != l.boot || len(snapshot.Attempts) != 3 {
		t.Fatalf("%+v", snapshot)
	}
	for i, a := range snapshot.Attempts {
		if a.ID != ids[i] || a.Position != i || a.Ticket != 2 {
			t.Fatalf("attempt %d: %+v", i, a)
		}
	}
	if snapshot.Attempts[0].Phase != "future" || !snapshot.Attempts[0].Suspected || snapshot.Attempts[2].Liveness != Dead {
		t.Fatalf("liveness/suspicion/phase: %+v", snapshot.Attempts)
	}
	if names, err := l.names(); err != nil || len(names) != 5 {
		t.Fatal("display deleted live or dead attempt", names, err)
	}
}

func TestSnapshotCachesRealPeerAndFenceLoadsUnseen(t *testing.T) {
	for _, inspectFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "warm-snapshot", false: "unseen-fence"}[inspectFirst], func(t *testing.T) {
			s := startSupervisor(t)
			holder := testLock(t, t.TempDir(), Options{})
			lease, err := holder.Acquire(testContext(t), s.domain)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.domain.Fence(testContext(t)); _ = lease.Release() })
			observer := testLock(t, holder.dir, Options{})
			if inspectFirst {
				snapshot, err := observer.Snapshot(testContext(t))
				if err != nil || len(snapshot.Attempts) != 1 || snapshot.Attempts[0].Identity != s.domain.Identity() || snapshot.Attempts[0].Liveness != Alive {
					t.Fatalf("snapshot %+v, %v", snapshot, err)
				}
				before := observer.CountFileIO()
				for n := 0; n < 10; n++ {
					if _, err := observer.Snapshot(testContext(t)); err != nil {
						t.Fatal(err)
					}
				}
				after := observer.CountFileIO()
				if after.Opens-before.Opens != 0 || after.Reads-before.Reads != 0 {
					t.Fatalf("steady snapshot I/O: before=%+v after=%+v", before, after)
				}
				t.Logf("10 unchanged snapshots: opens=%d reads=%d listings=%d stats=%d", after.Opens-before.Opens, after.Reads-before.Reads, after.Listings-before.Listings, after.Stats-before.Stats)
			}
			if err = observer.Fence(testContext(t), s.domain.Identity().Domain); err != nil {
				t.Fatal(err)
			}
			if empty, err := s.domain.Empty(); err != nil || !empty {
				t.Fatal("fenced domain not empty", empty, err)
			}
			if err = lease.Release(); err != nil {
				t.Fatal(err)
			}
			if err = observer.Fence(testContext(t), uuid.NewString()); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("absent fence", err)
			}
		})
	}
}

func TestSnapshotUnknownMalformedAndCancellation(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	e := entry{boot: l.boot, ticket: 1, id: uuid.NewString(), generation: 1, phase: "waiting"}
	if err := os.WriteFile(filepath.Join(l.dir, e.filename()), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := l.Snapshot(testContext(t))
	if err != nil || len(snapshot.Attempts) != 1 || snapshot.Attempts[0].Liveness != Unknown || snapshot.Attempts[0].Identity != (Identity{}) {
		t.Fatalf("%+v %v", snapshot, err)
	}
	if err := l.Fence(testContext(t), e.id); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatal("malformed peer falsely absent or fenced", err)
	}
	// A listed record can disappear before loadPeer; it is a benign missing peer.
	if err := os.Remove(filepath.Join(l.dir, e.filename())); err != nil {
		t.Fatal(err)
	}
	e.name = e.filename()
	if _, err := l.loadPeer(e); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.Snapshot(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestSnapshotTicketBeforeUUID(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	var want []string
	for n := 1; n <= 3; n++ {
		d := newFake(l)
		e := entry{boot: l.boot, ticket: uint64(n), id: d.identity.Domain, generation: 1, phase: "waiting"}
		writeAttempt(t, l, e, d.identity)
		l.peers[e.id] = &peer{identity: d.identity, domain: d}
		want = append(want, e.id)
	}
	snapshot, err := l.Snapshot(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for n, a := range snapshot.Attempts {
		got = append(got, a.ID)
		if a.Position != n+1 {
			t.Fatal(a)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got, want)
	}
}

type closeTrackDomain struct {
	*reapDomain
	closes int
}

func (d *closeTrackDomain) Close() error {
	d.closes++
	return nil
}

func TestSnapshotReconcilesCachedPeersWithoutFencing(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	d := &closeTrackDomain{reapDomain: &reapDomain{fakeDomain: newFake(l), state: Alive}}
	e := entry{boot: l.boot, ticket: 1, id: d.identity.Domain, generation: 1, phase: "held"}
	writeAttempt(t, l, e, d.identity)
	l.peers[e.id] = &peer{identity: d.identity, domain: d}

	snap, err := l.Snapshot(testContext(t))
	if err != nil || len(snap.Attempts) != 1 || d.closes != 0 || d.fences != 0 {
		t.Fatalf("live attempt snapshot: snap=%+v err=%v closes=%d fences=%d", snap, err, d.closes, d.fences)
	}

	// Remove the record, then fail Snapshot via cancelled context and via a malformed filename.
	if err := os.Remove(filepath.Join(l.dir, e.filename())); err != nil {
		t.Fatal(err)
	}
	cancelledCtx, cancel := context.WithCancel(testContext(t))
	cancel()
	if _, err := l.Snapshot(cancelledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	badPath := filepath.Join(l.dir, "junk")
	if err := os.WriteFile(badPath, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Snapshot(testContext(t)); !errors.Is(err, ErrProtocol) {
		t.Fatalf("expected ErrProtocol, got %v", err)
	}
	if len(l.peers) != 1 || d.closes != 0 || d.fences != 0 {
		t.Fatalf("failed snapshot discarded cached peer: peers=%d closes=%d fences=%d", len(l.peers), d.closes, d.fences)
	}

	// Once the directory recovers and Snapshot succeeds, absent peers are closed without fencing.
	if err := os.Remove(badPath); err != nil {
		t.Fatal(err)
	}
	snap, err = l.Snapshot(testContext(t))
	if err != nil || len(snap.Attempts) != 0 {
		t.Fatalf("reconcile snapshot: snap=%+v err=%v", snap, err)
	}
	if len(l.peers) != 0 || d.closes != 1 || d.fences != 0 {
		t.Fatalf("unexpected post-reconcile state: peers=%d closes=%d fences=%d", len(l.peers), d.closes, d.fences)
	}

	// Peers loaded concurrently with a newer epoch survive an older scan, then retire on the next scan.
	stale := &closeTrackDomain{reapDomain: &reapDomain{fakeDomain: newFake(l), state: Alive}}
	newer := &closeTrackDomain{reapDomain: &reapDomain{fakeDomain: newFake(l), state: Alive}}
	l.peers[stale.identity.Domain] = &peer{identity: stale.identity, domain: stale, epoch: 0}
	l.peers[newer.identity.Domain] = &peer{identity: newer.identity, domain: newer, epoch: l.scanSeq.Load() + 2}

	if _, err := l.Snapshot(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if stale.closes != 1 || stale.fences != 0 {
		t.Fatalf("stale peer not closed: closes=%d fences=%d", stale.closes, stale.fences)
	}
	if newer.closes != 0 || l.peers[newer.identity.Domain] == nil {
		t.Fatalf("concurrent peer prematurely evicted: closes=%d present=%v", newer.closes, l.peers[newer.identity.Domain] != nil)
	}
	if _, err := l.Snapshot(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if len(l.peers) != 0 || newer.closes != 1 || newer.fences != 0 {
		t.Fatalf("newer peer not closed on subsequent snapshot: peers=%d closes=%d fences=%d", len(l.peers), newer.closes, newer.fences)
	}
}

func TestSnapshotNormalReleaseClosesObservedHandles(t *testing.T) {
	dir := t.TempDir()
	holder := testLock(t, dir, Options{})
	observer := testLock(t, dir, Options{})
	ctx := testContext(t)

	for attempt := 0; attempt < 2; attempt++ {
		s := startSupervisor(t)
		lease, err := holder.Acquire(ctx, s.domain)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := observer.Snapshot(ctx)
		if err != nil || len(snap.Attempts) != 1 || snap.Attempts[0].Liveness != Alive {
			t.Fatalf("attempt %d live snapshot: snap=%+v err=%v", attempt, snap, err)
		}
		observer.peersMu.Lock()
		cachedCount := len(observer.peers)
		observer.peersMu.Unlock()
		if cachedCount != 1 {
			t.Fatalf("attempt %d expected 1 cached peer, got %d", attempt, cachedCount)
		}

		before := observer.CountFileIO()
		for n := 0; n < 5; n++ {
			if _, err := observer.Snapshot(ctx); err != nil {
				t.Fatal(err)
			}
		}
		after := observer.CountFileIO()
		if after.Opens != before.Opens || after.Reads != before.Reads {
			t.Fatalf("attempt %d steady snapshot reopened record: before=%+v after=%+v", attempt, before, after)
		}

		s.send(t, "EXIT")
		_ = s.cmd.Wait()
		wstestutil.Wait(t, "supervisor domain empty", func() (bool, string) {
			empty, err := s.domain.Empty()
			return err == nil && empty, fmt.Sprintf("empty=%v err=%v", empty, err)
		})
		if err := lease.Release(); err != nil {
			t.Fatal(err)
		}

		snap, err = observer.Snapshot(ctx)
		if err != nil || len(snap.Attempts) != 0 {
			t.Fatalf("attempt %d post-release snapshot: snap=%+v err=%v", attempt, snap, err)
		}
		observer.peersMu.Lock()
		cachedCount = len(observer.peers)
		observer.peersMu.Unlock()
		if cachedCount != 0 {
			t.Fatalf("attempt %d leaked cached peer handles after normal release: %d", attempt, cachedCount)
		}
	}
}
