package mcp

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestWhiteboardNudgeBurstTargetsOnlyPokedBoards(t *testing.T) {
	f := newNudgeFixture(t)
	unrelated := f.n.dirs().partPath("unrelated-burst-key", partKey)
	nudgeWriteJSON(t, unrelated, f.record)
	var unrelatedReads atomic.Int64
	f.n.read = func(path string, newValue func() any) ([]byte, any, error) {
		if path == unrelated {
			unrelatedReads.Add(1)
		}
		return readRecordFile(path, newValue)
	}
	var mu sync.Mutex
	counts := map[string]int{}
	f.n.tickets = func(root string) wswhiteboard.TicketResolver {
		mu.Lock()
		counts[root]++
		mu.Unlock()
		return nil
	}
	f.n.Start()
	defer f.n.Close()
	wstestutil.Wait(t, "startup discovery processed boards", func() (bool, string) {
		mu.Lock()
		n := counts[f.target.root]
		mu.Unlock()
		return n >= 2, fmt.Sprintf("startup target root count=%d want>=2", n)
	})
	before := unrelatedReads.Load()
	if before == 0 {
		t.Fatal("startup did not discover unrelated key")
	}
	added := nudgeTarget{"new-burst-lead", t.TempDir()}
	nudgeWriteJSON(t, f.n.dirs().partPath(added.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: added.root})
	if _, err := whiteboardFolder(added.root, added.key).Open(&wswhiteboard.State{}); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		f.n.Poke(f.n.cache, f.target.root, f.target.key)
	}
	f.n.Poke(f.n.cache, added.root, added.key)
	wstestutil.Wait(t, "poked boards processed", func() (bool, string) {
		mu.Lock()
		addedCount, targetCount := counts[added.root], counts[f.target.root]
		mu.Unlock()
		return addedCount >= 1 && targetCount >= 3, fmt.Sprintf("added=%d target=%d", addedCount, targetCount)
	})
	if got := unrelatedReads.Load(); got != before {
		t.Fatalf("pokes revisited unrelated identity: %d -> %d", before, got)
	}
}

func TestWhiteboardNudgePokeDuringDiscoveryRetainsNewBoard(t *testing.T) {
	f := newNudgeFixture(t)
	identity := f.n.dirs().partPath(f.target.key, partKey)
	entered, release := make(chan struct{}), make(chan struct{})
	var blocked atomic.Bool
	f.n.read = func(path string, newValue func() any) ([]byte, any, error) {
		if path == identity && blocked.CompareAndSwap(false, true) {
			close(entered) // startup key enumeration has already finished
			<-release
		}
		return readRecordFile(path, newValue)
	}
	var mu sync.Mutex
	seen := map[string]bool{}
	f.n.tickets = func(root string) wswhiteboard.TicketResolver {
		mu.Lock()
		seen[root] = true
		mu.Unlock()
		return nil
	}
	f.n.Start()
	defer f.n.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	wstestutil.WaitSignal(t, "discovery reached its barrier", entered)
	added := nudgeTarget{"during-discovery-lead", t.TempDir()}
	nudgeWriteJSON(t, f.n.dirs().partPath(added.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: added.root})
	if _, err := whiteboardFolder(added.root, added.key).Open(&wswhiteboard.State{}); err != nil {
		close(release)
		t.Fatal(err)
	}
	f.n.Poke(f.n.cache, added.root, added.key)
	close(release)
	wstestutil.Wait(t, "poke arriving during enumeration processed", func() (bool, string) {
		mu.Lock()
		ok := seen[added.root]
		mu.Unlock()
		return ok, fmt.Sprintf("added root %q not yet processed", added.root)
	})
}

func TestWhiteboardNudgeRecoveryIsIndependentOfPokes(t *testing.T) {
	t.Parallel()
	f := newParallelNudgeFixture(t)
	caches := NewSessionRecordCaches()
	t.Cleanup(func() { _ = caches.Close() })
	f.n.ShareSessionRecords(caches)
	cache := caches.cache(f.n.dirs())
	start := time.Now()
	var clock, calls atomic.Int64
	clock.Store(start.UnixNano())
	f.n.now = func() time.Time {
		calls.Add(1)
		return time.Unix(0, clock.Load())
	}
	f.board(t, `<wb:topic name="Work"><wb:state value="waiting"/></wb:topic>`, start)
	identity := f.n.dirs().partPath(f.target.key, partKey)
	var reads atomic.Int64
	f.n.read = func(path string, newValue func() any) ([]byte, any, error) {
		if path == identity {
			reads.Add(1)
		}
		return readRecordFile(path, newValue)
	}
	processed := make(chan struct{}, 8)
	f.n.tickets = func(string) wswhiteboard.TicketResolver { processed <- struct{}{}; return nil }
	waitCalls := func(want int64) {
		t.Helper()
		wstestutil.Wait(t, fmt.Sprintf("scheduler turn calls >= %d", want), func() (bool, string) {
			got := calls.Load()
			return got >= want, fmt.Sprintf("calls=%d want=%d", got, want)
		})
	}
	f.n.Start()
	defer f.n.Close()
	wstestutil.WaitSignal(t, "startup discovery processed board", processed)
	waitCalls(3)
	startupReads := reads.Load()
	if startupReads == 0 {
		t.Fatal("startup did not read identity")
	}
	startupValidations := cache.lineageIndex().stats().validations
	if startupValidations == 0 {
		t.Fatal("startup did not validate lineage index")
	}
	clock.Store(start.Add(whiteboardNudgeRecoveryInterval - 100*time.Millisecond).UnixNano())
	f.n.Poke(f.n.cache, f.target.root, f.target.key)
	wstestutil.WaitSignal(t, "targeted poke processed board", processed)
	waitCalls(5)
	if got := cache.lineageIndex().stats().validations; got != startupValidations {
		t.Fatalf("targeted poke triggered lineage validation: %d -> %d", startupValidations, got)
	}
	if got := reads.Load(); got != startupReads {
		t.Fatalf("targeted poke reread identity via discovery reader: %d -> %d", startupReads, got)
	}
	clock.Store(start.Add(whiteboardNudgeRecoveryInterval).UnixNano())
	f.n.changed <- struct{}{}
	waitCalls(7)
	select {
	case <-processed:
		t.Fatal("recovery discarded an unchanged board's future deadline")
	default:
	}
	if got := cache.lineageIndex().stats().validations; got <= startupValidations {
		t.Fatalf("five-minute recovery scan did not validate lineage independently of poke: %d -> %d", startupValidations, got)
	}
}
