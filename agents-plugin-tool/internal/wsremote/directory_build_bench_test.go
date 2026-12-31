package wsremote

import (
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type directoryBurstBenchProvider struct {
	mu      sync.Mutex
	entries []SessionDirectoryEntry
	builds  atomic.Int64
}

func (d *directoryBurstBenchProvider) ListSessions() []SessionDirectoryEntry {
	d.builds.Add(1)
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]SessionDirectoryEntry(nil), d.entries...)
}

func (d *directoryBurstBenchProvider) GetSession(id string) (SessionDirectoryEntry, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, entry := range d.entries {
		if entry.SessionReplyID == id {
			return entry, true
		}
	}
	return SessionDirectoryEntry{}, false
}

// The benchmark runs one actor synchronously. Cancelled and fired events are
// removed immediately, so fake timer storage stays bounded across iterations.
type directoryBurstBenchClock struct {
	now    time.Time
	nextID int
	timers map[int]directoryBurstBenchTimer
}

type directoryBurstBenchTimer struct {
	at time.Time
	fn func()
}

func (c *directoryBurstBenchClock) afterFunc(delay time.Duration, fn func()) func() {
	c.nextID++
	id := c.nextID
	c.timers[id] = directoryBurstBenchTimer{at: c.now.Add(delay), fn: fn}
	return func() { delete(c.timers, id) }
}

func (c *directoryBurstBenchClock) fireNext() bool {
	id := 0
	var next directoryBurstBenchTimer
	for candidate, timer := range c.timers {
		if id == 0 || timer.at.Before(next.at) || timer.at.Equal(next.at) && candidate < id {
			id, next = candidate, timer
		}
	}
	if id == 0 {
		return false
	}
	delete(c.timers, id)
	c.now = next.at
	next.fn()
	return true
}

func BenchmarkDirectoryBuildBurst(b *testing.B) {
	const size, burst = 128, 16
	clock := &directoryBurstBenchClock{
		now: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), timers: map[int]directoryBurstBenchTimer{},
	}
	now := func() time.Time { return clock.now }
	dir := b.TempDir()
	store, err := openFixtureBridgeStore(b, filepath.Join(dir, BridgeDBName), BridgeStoreOptions{Now: now, DefaultHostName: "benchmark host"})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := store.Close(); err != nil {
			b.Error(err)
		}
	})
	mailbox, err := Open(dir, Options{Now: now, Classify: func(string) SessionClass { return AutoWake }})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := mailbox.Close(); err != nil {
			b.Error(err)
		}
	})
	provider := &directoryBurstBenchProvider{}
	for i := 0; i < size; i++ {
		id := fmt.Sprintf("session%c%c", rune('a'+i/26), rune('a'+i%26))
		provider.entries = append(provider.entries, SessionDirectoryEntry{
			SessionReplyID: id, SessionLabel: "benchmark " + id, Harness: "codex", Hosted: true,
			DirName: "workspace", BranchName: "develop", WorkspaceKey: "benchmark-workspace",
			DeliveryMode: AutoWake, RemoteWakeable: true, Status: "active", TurnState: "idle", UpdatedAt: now(),
		})
		if i%2 == 0 {
			if err := mailbox.SetBinding(id, RemoteBound); err != nil {
				b.Fatal(err)
			}
		}
	}
	bridge, err := NewBridge(BridgeOptions{Store: store, Mailbox: mailbox, Directory: provider, Now: now, AfterFunc: clock.afterFunc})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := bridge.Close(); err != nil {
			b.Error(err)
		}
	})
	// No Start: all work stays on this goroutine with no network or expiry
	// worker. Publish a nonempty baseline before measuring task-only wakes.
	bridge.publishDirectory()
	if len(bridge.lastDirectory) != size {
		b.Fatal("initial directory is incomplete")
	}
	baseBuilds := provider.builds.Load()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for update := 0; update < burst; update++ {
			provider.mu.Lock()
			provider.entries[0].BackgroundTaskCount = (i*burst + update + 1) % 3
			provider.mu.Unlock()
			bridge.NotifyTaskCountsChanged()
			select {
			case <-bridge.directoryWake:
			default:
				b.Fatal("task count change did not queue a directory wake")
			}
			bridge.handleDirectoryWake()
		}
		// Advance every injected deadline, including separate rebuild and
		// emission timers. Calling the wake handler keeps the fixture usable
		// when rebuild coalescing is added without naming new timer fields.
		for pass := 0; clock.fireNext(); pass++ {
			if pass >= 8 {
				b.Fatal("directory timers failed to settle")
			}
			select {
			case <-bridge.directoryWake:
			default:
			}
			select {
			case <-bridge.dirTimerWake:
			default:
			}
			bridge.handleDirectoryWake()
		}
		if len(bridge.lastDirectory) != size || bridge.lastDirectory[0].BackgroundTaskCount != ((i+1)*burst)%3 {
			b.Fatal("deadline drain did not publish the final task count")
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(provider.builds.Load()-baseBuilds)/float64(b.N), "builds/op")
	b.ReportMetric(size, "sessions")
	b.ReportMetric(burst, "updates/op")
}
