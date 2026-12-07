package wslock

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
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
