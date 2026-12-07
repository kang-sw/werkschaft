package wsdevassets

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func openTree(t *testing.T) *Root {
	t.Helper()
	r, err := Open(writeTree(t))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSnapshotSwapRevertGenerations(t *testing.T) {
	t.Cleanup(func() { Revert() })
	Revert()
	start := Current()
	if start == nil || start.Root != nil || start.Active() {
		t.Fatalf("inactive Current = %+v", start)
	}
	if again := Revert(); again != start || again.Gen != start.Gen {
		t.Fatalf("Revert while inactive published %+v over %+v", again, start)
	}
	select {
	case <-start.Changed():
		t.Fatal("inactive Revert closed the current snapshot's Changed channel")
	default:
	}

	a, b := openTree(t), openTree(t)
	s1 := Swap(a)
	if s1.Root != a || s1.Gen != start.Gen+1 || Current() != s1 || !s1.Active() {
		t.Fatalf("Swap(a) = %+v (start gen %d), Current %+v", s1, start.Gen, Current())
	}
	select {
	case <-start.Changed():
	default:
		t.Fatal("Swap did not close the replaced snapshot's Changed channel")
	}
	s2 := Swap(a)
	if s2 == s1 || s2.Gen != s1.Gen+1 || s2.Root != a {
		t.Fatalf("Swap to the active root = %+v after %+v, want a new generation", s2, s1)
	}
	s3 := Swap(b)
	if s3.Gen != s2.Gen+1 || s3.Root != b {
		t.Fatalf("Swap(b) = %+v after %+v", s3, s2)
	}
	r1 := Revert()
	if r1.Root != nil || r1.Gen != s3.Gen+1 || Current() != r1 {
		t.Fatalf("Revert = %+v after %+v", r1, s3)
	}
	r2 := Revert()
	if r2 != r1 || r2.Gen != r1.Gen {
		t.Fatalf("second Revert = %+v, want the unchanged %+v", r2, r1)
	}
	if n := Swap(nil); n != r1 {
		t.Fatalf("Swap(nil) while inactive = %+v, want Revert's no-op %+v", n, r1)
	}
}

func TestSnapshotConcurrentSwapsKeepGenerationsUnique(t *testing.T) {
	t.Cleanup(func() { Revert() })
	root := openTree(t)
	base := Current().Gen
	const workers, each = 8, 50
	gens := make(chan uint64, workers*each)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				gens <- Swap(root).Gen
			}
		}()
	}
	wg.Wait()
	close(gens)
	seen := map[uint64]bool{}
	for g := range gens {
		if g <= base || seen[g] {
			t.Fatalf("generation %d repeated or not above base %d", g, base)
		}
		seen[g] = true
	}
	if got := Current().Gen; got != base+workers*each {
		t.Fatalf("final generation %d, want %d", got, base+workers*each)
	}
}

func TestEmbeddedSnapshotIsPinned(t *testing.T) {
	t.Cleanup(func() { Revert() })
	e := Embedded()
	if e.Root != nil || e.Gen != 0 || e.Active() || e.Changed() != nil {
		t.Fatalf("Embedded = %+v", e)
	}
	Swap(openTree(t))
	if Embedded() != e || e.Root != nil {
		t.Fatal("Embedded changed with a Swap")
	}
}

func TestObserveReadsSeesEveryRead(t *testing.T) {
	root := writeTree(t)
	rel := filepath.Join(AssetDirs[0], "a.css")
	if err := os.WriteFile(filepath.Join(root, rel), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	restore := ObserveReads(func(p string) { seen = append(seen, p) })
	if _, err := r.ReadFile(rel); err != nil {
		t.Fatal(err)
	}
	restore()
	if _, err := r.ReadFile(rel); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != rel {
		t.Fatalf("observed %q, want one read of %q", seen, rel)
	}
}

func setReadHook(t *testing.T, fn func(stage, rel string)) {
	t.Helper()
	readHook = fn
	t.Cleanup(func() { readHook = nil })
}

func TestReadFileRefusesFileSwappedForOutsideSymlinkBeforeOpen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	root := writeTree(t)
	rel := filepath.Join(AssetDirs[0], "page.tmpl")
	path := filepath.Join(root, rel)
	if err := os.WriteFile(path, []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	fired := false
	setReadHook(t, func(stage, got string) {
		if stage != "resolved" || got != rel || fired {
			return
		}
		fired = true
		// The race: rel resolved inside the root, then becomes a symlink out.
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(outside, path); err != nil {
			t.Error(err)
		}
	})
	got, err := r.ReadFile(rel)
	if !fired {
		t.Fatal("resolved hook did not fire")
	}
	if err == nil || strings.Contains(string(got), "secret") {
		t.Fatalf("ReadFile served the swapped file: %q, %v", got, err)
	}
	if !strings.Contains(err.Error(), "outside the source root") {
		t.Fatalf("error %v does not name the confinement", err)
	}
}

func TestReadFileRefusesFileReplacedAfterOpen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("replacing an open file needs POSIX rename semantics")
	}
	root := writeTree(t)
	rel := filepath.Join(AssetDirs[0], "page.tmpl")
	path := filepath.Join(root, rel)
	if err := os.WriteFile(path, []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, AssetDirs[0], "other.tmpl")
	if err := os.WriteFile(other, []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	fired := false
	setReadHook(t, func(stage, got string) {
		if stage != "opened" || got != rel || fired {
			return
		}
		fired = true
		// rel now names a different in-root file than the open handle.
		if err := os.Rename(other, path); err != nil {
			t.Error(err)
		}
	})
	got, err := r.ReadFile(rel)
	if !fired {
		t.Fatal("opened hook did not fire")
	}
	if err == nil {
		t.Fatalf("ReadFile served %q after its file was replaced", got)
	}
	if !strings.Contains(err.Error(), "changed while it was read") {
		t.Fatalf("error %v does not name the SameFile refusal", err)
	}
}
