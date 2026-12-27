package wslockview

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
)

func TestTaskDomainsCachedLanesOnly(t *testing.T) {
	d := realViewDomain(t)
	id := d.Identity()
	root := t.TempDir()
	controller, err := wslock.New(filepath.Join(root, "build"), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = controller.Close() })
	lease, err := controller.Acquire(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = d.Fence(context.Background())
		if err := lease.Release(); err != nil {
			t.Error(err)
		}
	})
	p, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })

	if got := p.TaskDomains(); len(got) != 0 || p.rootListings != 0 {
		t.Fatalf("unread lanes: domains=%+v listings=%d", got, p.rootListings)
	}
	if _, err := p.State(); err != nil {
		t.Fatal(err)
	}
	lane := p.lanes["build"].(*wslock.Lock)
	fake := &usageObserver{}
	p.lanes["fake"] = fake
	before, listings, rev := lane.CountFileIO(), p.rootListings, p.Revision()
	for i := 0; i < 3; i++ {
		got := p.TaskDomains()
		if len(got) != 1 || got[0].Attempt != id.Domain || got[0].Identity != id || got[0].Degraded {
			t.Fatalf("cached domains = %+v, want %+v", got, id)
		}
		if runtime.GOOS != "windows" {
			if got[0].Members != nil {
				t.Fatalf("unexpected members: %+v", got[0])
			}
			continue
		}
		if got[0].Members[id.PID] != id.Start {
			t.Fatalf("supervisor %+v is missing from %+v", id, got[0].Members)
		}
		// The next read must not see a caller's change.
		clear(got[0].Members)
	}
	if after := lane.CountFileIO(); after != before || p.rootListings != listings || p.Revision() != rev || fake.snapshots != 0 {
		t.Fatalf("task domains refreshed: before=%+v after=%+v listings=%d/%d snapshots=%d", before, after, listings, p.rootListings, fake.snapshots)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if got := p.TaskDomains(); len(got) != 0 {
		t.Fatalf("closed projector: %+v", got)
	}
}
