package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Match the daemon's slot contract: ownership pins the ring before recovery.
type recoveryHost struct{}
type recoverySlot struct {
	fakeHostedSlot
	release func() error
}

func (recoveryHost) OpenHostedSlot(dir string) (wsdashboard.HostedSlot, bool) {
	return &recoverySlot{fakeHostedSlot: fakeHostedSlot{dir: dir}, release: wslive.PinRing(wslive.RingDir(dir))}, true
}
func (s *recoverySlot) Close() { _ = s.release() }

func TestLiveHubColdRecoveryIsSessionLocalAndLoadedOnce(t *testing.T) {
	t.Parallel()

	dirA, dirB := t.TempDir(), t.TempDir()
	ringDir := wslive.RingDir(dirA)
	const retained = 64
	entries := make([]wslive.RingEntry, retained)
	for i := range entries {
		entries[i] = wslive.RingEntry{Kind: wslive.RingReply, Text: fmt.Sprintf("retained-%d", i)}
	}
	// Unpinned legacy writes reproduce the expensive resumed-session path.
	if err := wslive.AppendRing(ringDir, entries); err != nil {
		t.Fatal(err)
	}
	entered, proceed := make(chan struct{}), make(chan struct{})
	var release sync.Once
	unblock := func() { release.Do(func() { close(proceed) }) }
	doneA, doneB := make(chan struct{}), make(chan struct{})
	var loads atomic.Int32
	h := &liveHub{host: recoveryHost{}}
	h.readRetained = func(dir string) ([]wslive.RingRecord, error) {
		if dir == ringDir {
			loads.Add(1)
			close(entered)
			<-proceed
		}
		return wslive.ReadRingRecords(dir)
	}
	open := func(key, dir string) *liveSession {
		ls, _ := h.session(key, dir, "", func() {}, func() bool { return true }, func(string, map[string]any) {})
		return ls
	}
	var a, b *liveSession
	startedB := false
	go func() { defer close(doneA); a = open("a", dirA) }()
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "cold initializer exits", doneA)
		if startedB {
			wstestutil.WaitSignal(t, "other initializer exits", doneB)
		}
		h.close()
	})
	wstestutil.WaitSignal(t, "cold recovery entered", entered)
	startedB = true
	go func() {
		defer close(doneB)
		b = open("b", dirB)
		if got := h.existing("b"); got != b {
			t.Error("other session lookup changed")
		}
	}()
	// A is demonstrably inside retained recovery and cannot finish until proceed.
	// B must finish both creation and lookup before A is released.
	wstestutil.WaitSignal(t, "other session serves while cold recovery is blocked", doneB)
	unblock()
	wstestutil.WaitSignal(t, "cold recovery completes", doneA)
	if again := open("a", dirA); again != a || loads.Load() != 1 {
		t.Fatal("duplicate recovery")
	}
	before, ok := wslive.ReadPinnedRingTail(ringDir, retained)
	if !ok || len(before) != retained {
		t.Fatalf("recovery did not warm owned ring: %d, %v", len(before), ok)
	}
	// Poison the legacy bodies after recovery: a second history pass at first
	// append would lose them. No timer or scheduler observation is involved.
	files, err := filepath.Glob(filepath.Join(ringDir, "*.json"))
	if err != nil || len(files) != retained {
		t.Fatalf("legacy fixture: %d files, %v", len(files), err)
	}
	for _, file := range files {
		if err := os.WriteFile(file, []byte("invalid"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := wslive.AppendRing(ringDir, []wslive.RingEntry{{Kind: wslive.RingReply, Text: "first write"}}); err != nil {
		t.Fatal(err)
	}
	after, ok := wslive.ReadPinnedRingTail(ringDir, retained+1)
	if !ok || len(after) != retained+1 || after[0].Text != before[0].Text {
		t.Fatalf("first write reloaded history: %d records, pinned=%v", len(after), ok)
	}
}
