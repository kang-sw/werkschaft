package wslockview

import (
	"context"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
)

type usageObserver struct {
	fakeObserver
	snapshots int
}

func (o *usageObserver) Snapshot(ctx context.Context) (wslock.Snapshot, error) {
	o.snapshots++
	return o.fakeObserver.Snapshot(ctx)
}

func TestProjectorUsageCachedLanesOnly(t *testing.T) {
	d := realViewDomain(t)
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
	if _, err := p.State(); err != nil {
		t.Fatal(err)
	}
	lane := p.lanes["build"].(*wslock.Lock)
	fake := &usageObserver{}
	p.lanes["fake"] = fake
	before, listings, rev := lane.CountFileIO(), p.rootListings, p.Revision()
	for i := 0; i < 10; i++ {
		got := p.Usage()
		if len(got) != 1 || got[0].Attempt != d.Identity().Domain {
			t.Fatalf("cached lane usage: %+v", got)
		}
		if (runtime.GOOS == "linux" || runtime.GOOS == "windows") && (got[0].Unavailable != "" || got[0].MemBytes == 0) {
			t.Fatalf("live %s usage: %+v", runtime.GOOS, got[0])
		}
	}
	if after := lane.CountFileIO(); after != before || p.rootListings != listings || p.Revision() != rev || fake.snapshots != 0 {
		t.Fatalf("usage refreshed: before=%+v after=%+v listings=%d/%d snapshots=%d", before, after, listings, p.rootListings, fake.snapshots)
	}
	// All view operations retain their existing mutex, while usage releases it
	// before touching domains. Closing a copied lane observer must be harmless.
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				p.Usage()
				_, _ = p.State()
				_ = p.Wake(WakeMeta{Domain: d.Identity().Domain, Lane: "build"})
			}
		}()
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if got := p.Usage(); len(got) != 0 {
		t.Fatalf("closed projector usage: %+v", got)
	}
}

func TestProjectorUsageIgnoresFakeObservers(t *testing.T) {
	p, _ := fixture(t)
	f := &usageObserver{}
	p.lanes["build"] = f
	before := p.rootListings
	if got := p.Usage(); len(got) != 0 || f.snapshots != 0 || p.rootListings != before {
		t.Fatalf("fake usage=%+v snapshots=%d listings=%d", got, f.snapshots, p.rootListings)
	}
}
