//go:build timing

package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// This is a controlled fixture probe, not a memory or latency budget. Run the
// same selector in a fresh process before and after a residency change.
func TestDaemonResidencyMeasurement(t *testing.T) {
	t.Run("boards", func(t *testing.T) {
		stores := NewWhiteboardStores(filepath.Join(t.TempDir(), "dashboard"), nil)
		t.Cleanup(func() {
			if err := stores.Close(); err != nil {
				t.Error(err)
			}
		})
		src := NewDashboardSessionSource(stores)
		root := t.TempDir()
		const count = 24
		residencyProcessSample(t, "empty")
		start := time.Now()
		for i := range count {
			state := &wswhiteboard.State{EntrySeq: 32, Seq: 32}
			doc := wswhiteboard.TopicDoc{Name: "history"}
			for j := range 32 {
				doc.Entries = append(doc.Entries, wswhiteboard.Entry{ID: fmt.Sprintf("e%d", j+1), Kind: wswhiteboard.EntryAgent, Seq: j + 1, Text: fmt.Sprintf("board-%02d log-%02d %s", i, j, strings.Repeat("h", 8192)), At: nudgeNow.Format(time.RFC3339Nano)})
			}
			state.Topics = []wswhiteboard.TopicDoc{doc}
			key := fmt.Sprintf("residency-board-%02d", i)
			if err := stores.use(root, key, state, true, func(slot *whiteboardSlot) error { return nil }); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("action=warm_boards boards=%d latency=%s", count, time.Since(start))
		read := func() {
			t.Helper()
			for i := range count {
				if err := stores.use(root, fmt.Sprintf("residency-board-%02d", i), nil, false, func(slot *whiteboardSlot) error {
					state := slot.board.State()
					if state == nil || len(state.Topics) != 1 || state.Topics[0].Name != "history" {
						return fmt.Errorf("persistent topic changed")
					}
					entries := state.Topics[0].Entries
					if len(entries) != 32 {
						return fmt.Errorf("persistent log count=%d want=32", len(entries))
					}
					for j, entry := range entries {
						if entry.Kind != wswhiteboard.EntryAgent || entry.Text != fmt.Sprintf("board-%02d log-%02d %s", i, j, strings.Repeat("h", 8192)) {
							return fmt.Errorf("persistent log changed: board=%d log=%d count=%d", i, j, len(entries))
						}
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
		read()
		warm := residencyBoardSample(t, stores, src, "warm", whiteboardIdleSlotCap)
		if warm["whiteboard_evictions"] < count-whiteboardIdleSlotCap || warm["whiteboard_reopens"] == 0 {
			t.Fatalf("warm workload did not exercise capacity eviction and reopen: %v", warm)
		}
		residencyExpireBoards(stores)
		idle := residencyBoardSample(t, stores, src, "idle_30m_plus_tick", 0)
		if idle["whiteboard_evictions"]-warm["whiteboard_evictions"] != whiteboardIdleSlotCap || idle["whiteboard_reopens"] != warm["whiteboard_reopens"] {
			t.Fatalf("idle close accounting: warm=%v idle=%v", warm, idle)
		}
		start = time.Now()
		read()
		t.Logf("action=cold_read_boards boards=%d latency=%s", count, time.Since(start))
		reopened := residencyBoardSample(t, stores, src, "reopened", whiteboardIdleSlotCap)
		if reopened["whiteboard_reopens"]-idle["whiteboard_reopens"] != count || reopened["whiteboard_evictions"]-idle["whiteboard_evictions"] != count-whiteboardIdleSlotCap {
			t.Fatalf("cold read accounting: idle=%v reopened=%v", idle, reopened)
		}
	})
	t.Run("unchanged_ticket_recovery", func(t *testing.T) {
		f := newNudgeFixture(t)
		f.board(t, `<wb:topic name="Work"><wb:state value="waiting" on="ticket:261208-feat-example"/></wb:topic>`, nudgeNow)
		f.n.tickets = func(string) wswhiteboard.TicketResolver {
			return nudgeTicketFunc(func(string) (string, bool) { return "ready", true })
		}
		_, present := f.n.processBoard(f.target, nudgeNow)
		if present != nudgePresent {
			t.Fatal("ticket board was not discovered")
		}
		future := nudgeNow.Add(24 * time.Hour)
		boards := map[nudgeTarget]time.Time{f.target: future}
		presence := map[nudgeTarget]nudgePresence{f.target: present}
		src := NewDashboardSessionSource(f.n.stores)
		for pass := range 3 {
			residencyExpireBoards(f.n.stores)
			start := time.Now()
			refresh := f.n.recoverSchedule(map[nudgeTarget]time.Time{f.target: future}, boards, presence, nil)
			for target := range refresh {
				_, presence[target] = f.n.processBoard(target, nudgeNow)
			}
			counters := src.Counters()
			t.Logf("action=unchanged_ticket_recovery pass=%d refreshes=%d open=%d latency=%s counters=%v", pass+1, len(refresh), counters["whiteboard_open"], time.Since(start), counters)
			if len(refresh) != 0 || counters["whiteboard_open"] != 0 || counters["whiteboard_full"] != 0 || counters["whiteboard_evictions"] != 1 || counters["whiteboard_reopens"] != 0 {
				t.Fatalf("unchanged ticket board reopened: refreshes=%d counters=%v", len(refresh), counters)
			}
		}
	})
}

func residencyExpireBoards(stores *WhiteboardStores) {
	stores.mu.Lock()
	slots := make(map[string]*whiteboardSlot, len(stores.slots))
	for dir, slot := range stores.slots {
		if slot.timer != nil {
			slot.timer.Stop()
		}
		// Inject the 30 minute lease's elapsed boundary; run its actual callback.
		slot.due = time.Now().Add(-time.Second)
		slots[dir] = slot
	}
	stores.mu.Unlock()
	for dir, slot := range slots {
		stores.expire(dir, slot)
	}
}

func residencyBoardSample(t *testing.T, stores *WhiteboardStores, src *DashboardSessionSource, phase string, wantOpen int64) map[string]int64 {
	t.Helper()
	wstestutil.Wait(t, "board capacity trim settled before sampling", func() (bool, string) {
		stores.mu.Lock()
		defer stores.mu.Unlock()
		return !stores.trimming && stores.idleLRU.Len() <= whiteboardIdleSlotCap,
			fmt.Sprintf("trimming=%v idle=%d", stores.trimming, stores.idleLRU.Len())
	})
	stores.mu.Lock()
	slots := make([]*whiteboardSlot, 0, len(stores.slots))
	for _, slot := range stores.slots {
		slots = append(slots, slot)
	}
	stores.mu.Unlock()
	open, rawBytes := 0, 0
	for _, slot := range slots {
		slot.mu.Lock()
		if slot.board != nil {
			open++
		}
		rawBytes += len(slot.rawBoard)
		slot.mu.Unlock()
	}
	counters := src.Counters()
	if counters["whiteboard_open"] != wantOpen || counters["whiteboard_full"] != wantOpen || int64(open) != wantOpen {
		t.Fatalf("phase=%s expected open/full=%d actual_open=%d counters=%v", phase, wantOpen, open, counters)
	}
	t.Logf("phase=%s base_open=%d raw_cache_bytes=%d counters=%v", phase, open, rawBytes, counters)
	residencyProcessSample(t, phase)
	runtime.KeepAlive(stores)
	return counters
}

func residencyProcessSample(t *testing.T, phase string) {
	t.Helper()
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	collector := wsostelemetry.NewSelfCollector()
	defer collector.Close()
	osSample, err := collector.Read()
	if err != nil {
		t.Fatal(err)
	}
	fdDir := "/dev/fd"
	if runtime.GOOS == "linux" {
		fdDir = "/proc/self/fd"
	}
	fds := -1
	if dir, err := os.Open(fdDir); err == nil {
		names, readErr := dir.Readdirnames(-1)
		if readErr == nil {
			fds = len(names) - 1 // Exclude the enumeration handle itself.
		}
		_ = dir.Close()
	}
	t.Logf("phase=%s rss_supported=%t rss_bytes=%d heap_inuse=%d heap_sys=%d heap_alloc=%d fds=%d gc=one", phase, collector.Capabilities().RSS, osSample.RSSBytes, mem.HeapInuse, mem.HeapSys, mem.HeapAlloc, fds)
}
