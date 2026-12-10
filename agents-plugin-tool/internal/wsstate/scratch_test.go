package wsstate

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestScratchSegmentsAndPaths(t *testing.T) {
	for _, id := range []string{"", "..", "a/b", `a\b`, "A", strings.Repeat("a", 65)} {
		if ValidScratchSegment(id) {
			t.Errorf("accepted %q", id)
		}
	}
	if !ValidScratchSegment(strings.Repeat("a1", 32)) {
		t.Fatal("64 alphanumeric rejected")
	}
	base := wstestutil.CanonicalTempDir(t)
	session, err := SessionScratchDir(base, "rootaaa")
	if err != nil || session != filepath.Join(base, "scratch", "rootaaa") {
		t.Fatalf("%s %v", session, err)
	}
	child, err := ChildScratchDir(base, "rootaaa", "childbbb")
	if err != nil || child != filepath.Join(session, "agents", "childbbb") {
		t.Fatalf("%s %v", child, err)
	}
	if _, err := SessionScratchDir(base, ".."); err == nil {
		t.Fatal("invalid root accepted")
	}
	for _, ids := range [][2]string{{"..", "childbbb"}, {"rootaaa", ".."}} {
		if _, err := ChildScratchDir(base, ids[0], ids[1]); err == nil {
			t.Fatal("invalid child path accepted")
		}
	}
	for _, tc := range []struct {
		path string
		ok   bool
	}{{child, true}, {session, true}, {ScratchRootDir(base), false}, {filepath.Join(base, "outside"), false}, {filepath.Join(ScratchRootDir(base), "INVALID", "x"), false}} {
		id, ok := ScratchRootReplyIDOf(base, tc.path)
		if ok != tc.ok || ok && id != "rootaaa" {
			t.Errorf("%s: %s %v", tc.path, id, ok)
		}
	}
}
func TestScratchOccupancyLifecycle(t *testing.T) {
	const id = "occupancylifecycle"
	ForgetScratchOccupancy(id)
	t.Cleanup(func() { ForgetScratchOccupancy(id) })
	if _, ok := ScratchOccupancy(id); ok {
		t.Fatal("unexpected entry")
	}
	AddScratchOccupancy(id, 10)
	AddScratchOccupancy(id, -20)
	if n, ok := ScratchOccupancy(id); !ok || n != 0 {
		t.Fatalf("%d %v", n, ok)
	}
	SetScratchOccupancy(id, 42)
	if n, _ := ScratchOccupancy(id); n != 42 {
		t.Fatal(n)
	}
	SetScratchOccupancy(id, -1)
	if n, _ := ScratchOccupancy(id); n != 0 {
		t.Fatal(n)
	}
	ForgetScratchOccupancy(id)
	if _, ok := ScratchOccupancy(id); ok {
		t.Fatal("forgotten entry retained")
	}
	AddScratchOccupancy("INVALID", 1)
	SetScratchOccupancy("INVALID", 2)
	if _, ok := ScratchOccupancy("INVALID"); ok {
		t.Fatal("invalid id cached")
	}
}
func TestScratchOccupancyConcurrentAdd(t *testing.T) {
	const id = "occupancyconcurrent"
	ForgetScratchOccupancy(id)
	t.Cleanup(func() { ForgetScratchOccupancy(id) })
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				AddScratchOccupancy(id, 1)
				ScratchOccupancy(id)
			}
		}()
	}
	wg.Wait()
	if n, _ := ScratchOccupancy(id); n != 1600 {
		t.Fatalf("lost additions: %d", n)
	}
}
