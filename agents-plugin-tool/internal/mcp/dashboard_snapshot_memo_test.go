package mcp

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func snapshotMemoRoot(t *testing.T) *wsdevassets.Root {
	t.Helper()
	wsdevassets.Revert()
	t.Cleanup(func() { wsdevassets.Revert() })
	root, err := wsdevassets.Open(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestDashboardBoardSnapshotSwapBeforeStore(t *testing.T) {
	root := snapshotMemoRoot(t)
	f, src, reg, _ := hydrationFixture(t)
	_, _, rec, ok, err := src.lookupRecord(reg)
	if !ok || err != nil {
		t.Fatalf("lookup: ok=%t err=%v", ok, err)
	}
	// Swap after embedded rendering completes, before the memo is published.
	src.boards.beforeStore = func() { wsdevassets.Swap(root) }
	if _, ok := src.renderBoard(f.key, rec, reg.ReplyID, "en", nil); !ok {
		t.Fatal("render failed")
	}
	src.boards.mu.Lock()
	count := len(src.boards.entries)
	src.boards.mu.Unlock()
	if count != 0 {
		t.Fatalf("swapped render populated %d memo entries", count)
	}
}

func TestDashboardBoardSnapshotUnchangedMemo(t *testing.T) {
	snapshotMemoRoot(t)
	_, src, reg, _ := hydrationFixture(t)
	for i := 0; i < 2; i++ {
		readPageOK(t, src, reg)
	}
	before := boardRenders(src)
	readPageOK(t, src, reg)
	if boardRenders(src) != before {
		t.Fatal("unchanged embedded snapshot did not reuse memo")
	}
}

func TestDashboardTopicSnapshotGenerationsSeparateFlights(t *testing.T) {
	root := snapshotMemoRoot(t)
	_, src, reg, _ := hydrationFixture(t)
	entered, second, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var builds atomic.Int32
	var once sync.Once
	var wg sync.WaitGroup
	src.SetTopicHistoryObserver(func(stage string) {
		if stage != "topic-history-render" {
			return
		}
		switch builds.Add(1) {
		case 1:
			close(entered)
			<-release
		case 2:
			close(second)
		}
	})
	answers := make(chan hydrationAnswer, 2)
	read := func() {
		defer wg.Done()
		frags, ok := src.readTopicRequest(reg, "en", topicReadRequest{Mode: "full", Names: []string{"A"}})
		answers <- hydrationAnswer{frags, ok}
	}
	t.Cleanup(func() { once.Do(func() { close(release) }); wg.Wait() })
	wg.Add(1)
	go read()
	wstestutil.WaitSignal(t, "first generation reached render", entered)
	// Return to embedded assets at a new generation. Both responses must
	// succeed, but the second must build while the first is still blocked.
	wsdevassets.Swap(root)
	wsdevassets.Revert()
	wg.Add(1)
	go read()
	wstestutil.WaitSignal(t, "second generation reached its own render", second)
	once.Do(func() { close(release) })
	wg.Wait()
	for i := 0; i < 2; i++ {
		if answer := <-answers; !answer.ok || len(answer.frags) != 1 {
			t.Fatalf("invalid answer: %+v", answer)
		}
	}
	if builds.Load() != 2 {
		t.Fatalf("render builds=%d, want 2", builds.Load())
	}
}
