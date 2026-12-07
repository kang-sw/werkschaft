package wslock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type reapDomain struct {
	*fakeDomain
	state         Liveness
	fences        int
	fenceErr      error
	leaveNonempty bool
}

func (d *reapDomain) Probe() Liveness { return d.state }
func (d *reapDomain) Fence(context.Context) error {
	d.fences++
	if d.fenceErr == nil && !d.leaveNonempty {
		d.empty = true
	}
	return d.fenceErr
}

func TestReapIfDeadProofAndG3(t *testing.T) {
	for _, state := range []Liveness{Alive, Unknown, Dead} {
		t.Run(map[Liveness]string{Alive: "alive", Unknown: "unknown", Dead: "dead"}[state], func(t *testing.T) {
			l := testLock(t, t.TempDir(), Options{})
			d := &reapDomain{fakeDomain: newFake(l), state: state}
			l.peers[d.identity.Domain] = &peer{identity: d.identity, domain: d}
			for n := 1; n <= 2; n++ {
				writeAttempt(t, l, entry{boot: l.boot, ticket: 1, id: d.identity.Domain, generation: uint64(n), phase: "held"}, d.identity)
			}
			reaped, err := l.ReapIfDead(testContext(t), d.identity.Domain)
			if err != nil || reaped != (state == Dead) {
				t.Fatalf("reaped=%v err=%v", reaped, err)
			}
			if state == Dead {
				if d.fences != 1 || !d.empty {
					t.Fatal("missing fence and Empty proof")
				}
			} else if d.fences != 0 {
				t.Fatal("fenced a live/unknown domain")
			}
			entries, err := l.list()
			if err != nil || (len(entries) == 0) != (state == Dead) {
				t.Fatal(entries, err)
			}
		})
	}
}
func TestReapIfDeadRetainsFailedProof(t *testing.T) {
	for _, fenceErr := range []error{nil, ErrAccessDenied} {
		l := testLock(t, t.TempDir(), Options{})
		d := &reapDomain{fakeDomain: newFake(l), state: Dead, leaveNonempty: true, fenceErr: fenceErr}
		l.peers[d.identity.Domain] = &peer{identity: d.identity, domain: d}
		writeAttempt(t, l, entry{boot: l.boot, ticket: 1, id: d.identity.Domain, generation: 1, phase: "held"}, d.identity)
		reaped, err := l.ReapIfDead(testContext(t), d.identity.Domain)
		want := ErrDomainNotEmpty
		if fenceErr != nil {
			want = fenceErr
		}
		if reaped || !errors.Is(err, want) {
			t.Fatal(reaped, err)
		}
		if entries, err := l.list(); err != nil || len(entries) != 1 {
			t.Fatal(entries, err)
		}
	}
}
func TestReapIfDeadAbsentAndUnverified(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	if reaped, err := l.ReapIfDead(testContext(t), uuid.NewString()); reaped || err != nil {
		t.Fatal(reaped, err)
	}
	e := entry{boot: l.boot, ticket: 1, id: uuid.NewString(), generation: 1, phase: "waiting"}
	if err := os.WriteFile(filepath.Join(l.dir, e.filename()), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if reaped, err := l.ReapIfDead(testContext(t), e.id); reaped || err != nil {
		t.Fatal(reaped, err)
	}
}
func TestReapIfDeadLoadsRealUnseenPeer(t *testing.T) {
	s := startSupervisor(t)
	holder := testLock(t, t.TempDir(), Options{})
	lease, err := holder.Acquire(testContext(t), s.domain)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.domain.Fence(testContext(t)); _ = lease.Release() })
	observer := testLock(t, holder.dir, Options{})
	if reaped, err := observer.ReapIfDead(testContext(t), s.domain.Identity().Domain); reaped || err != nil {
		t.Fatal("live", reaped, err)
	}
	if err = s.domain.Fence(testContext(t)); err != nil {
		t.Fatal(err)
	}
	_ = s.cmd.Wait()
	// A fresh observer must load the identity from disk, rather than relying on
	// the live observer's cache, before it can authorize dead-peer cleanup.
	fresh := testLock(t, holder.dir, Options{})
	if reaped, err := fresh.ReapIfDead(testContext(t), s.domain.Identity().Domain); !reaped || err != nil {
		t.Fatal("dead", reaped, err)
	}
	if snapshot, err := fresh.Snapshot(testContext(t)); err != nil || len(snapshot.Attempts) != 0 {
		t.Fatal(snapshot, err)
	}
	if err = lease.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestReapIfDeadDiscardsMissingPeerHandle(t *testing.T) {
	for _, state := range []Liveness{Dead, Alive, Unknown} {
		t.Run(fmt.Sprintf("cached-missing-%v", state), func(t *testing.T) {
			l := testLock(t, t.TempDir(), Options{})
			d := &closeTrackDomain{reapDomain: &reapDomain{fakeDomain: newFake(l), state: state}}
			id := d.identity.Domain
			l.peers[id] = &peer{identity: d.identity, domain: d}

			reaped, err := l.ReapIfDead(testContext(t), id)
			if reaped || err != nil {
				t.Fatalf("reaped=%v err=%v", reaped, err)
			}
			if d.fences != 0 || d.closes != 1 || len(l.peers) != 0 {
				t.Fatalf("expected discarded peer without fencing: fences=%d closes=%d peers=%d", d.fences, d.closes, len(l.peers))
			}
		})
	}

	t.Run("normal-release-missing", func(t *testing.T) {
		s := startSupervisor(t)
		holder := testLock(t, t.TempDir(), Options{})
		ctx := testContext(t)
		lease, err := holder.Acquire(ctx, s.domain)
		if err != nil {
			t.Fatal(err)
		}
		observer := testLock(t, holder.dir, Options{})
		snap, err := observer.Snapshot(ctx)
		if err != nil || len(snap.Attempts) != 1 {
			t.Fatalf("snapshot=%+v err=%v", snap, err)
		}
		id := s.domain.Identity().Domain
		observer.peersMu.Lock()
		if len(observer.peers) != 1 || observer.peers[id] == nil {
			observer.peersMu.Unlock()
			t.Fatalf("expected cached peer for %s", id)
		}
		observer.peersMu.Unlock()

		s.send(t, "EXIT")
		_ = s.cmd.Wait()
		wstestutil.Wait(t, "supervisor domain empty", func() (bool, string) {
			empty, err := s.domain.Empty()
			return err == nil && empty, fmt.Sprintf("empty=%v err=%v", empty, err)
		})
		if err := lease.Release(); err != nil {
			t.Fatal(err)
		}

		reaped, err := observer.ReapIfDead(ctx, id)
		if reaped || err != nil {
			t.Fatalf("reaped=%v err=%v", reaped, err)
		}
		observer.peersMu.Lock()
		remaining := len(observer.peers)
		observer.peersMu.Unlock()
		if remaining != 0 {
			t.Fatalf("expected missing peer discarded by ReapIfDead, got %d", remaining)
		}
	})
}
