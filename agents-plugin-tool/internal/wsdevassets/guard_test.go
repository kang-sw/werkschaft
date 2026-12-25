package wsdevassets

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const conflictText = "<<<<<<< HEAD\nleft\n=======\nright\n>>>>>>> branch\n"

// gitTree builds a worktree whose mounted source root is either the worktree
// itself or its agents-plugin-tool child, with .git as a directory or a
// linked-worktree "gitdir:" pointer (relative or absolute). It returns the
// opened root and the gitdir the probe must resolve.
func gitTree(t *testing.T, kind string, inParent bool) (*Root, string) {
	t.Helper()
	base := wstestutil.CanonicalTempDir(t)
	wt := filepath.Join(base, "wt")
	src := wt
	if inParent {
		src = filepath.Join(wt, "agents-plugin-tool")
	}
	for _, sub := range AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var gitDir string
	switch kind {
	case "dir":
		gitDir = filepath.Join(wt, ".git")
		if err := os.MkdirAll(gitDir, 0o755); err != nil {
			t.Fatal(err)
		}
	case "linked-relative", "linked-absolute":
		gitDir = filepath.Join(base, "main", ".git", "worktrees", "wt")
		if err := os.MkdirAll(gitDir, 0o755); err != nil {
			t.Fatal(err)
		}
		pointer := "gitdir: ../main/.git/worktrees/wt\r\n"
		if kind == "linked-absolute" {
			pointer = "gitdir: " + filepath.ToSlash(gitDir) + "\n"
		}
		putSource(t, filepath.Join(wt, ".git"), pointer)
	default:
		t.Fatalf("unknown git tree kind %q", kind)
	}
	root, err := Open(src)
	if err != nil {
		t.Fatal(err)
	}
	return root, gitDir
}

func addMarker(t *testing.T, gitDir, name string) {
	t.Helper()
	path := filepath.Join(gitDir, name)
	if strings.HasPrefix(name, "rebase-") {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		return
	}
	putSource(t, path, "0123456789abcdef\n")
}

func TestGuardGitDirResolutionAndMarkers(t *testing.T) {
	for _, kind := range []string{"dir", "linked-relative", "linked-absolute"} {
		for _, inParent := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/inParent=%v", kind, inParent), func(t *testing.T) {
				root, want := gitTree(t, kind, inParent)
				if got := resolveGitDir(root.Dir()); got != want {
					t.Fatalf("resolveGitDir = %q, want %q", got, want)
				}
				if p := Probe(root); !p.Clean() || p.gitDir != want {
					t.Fatalf("clean probe = %q gitDir %q", p.HoldReason(), p.gitDir)
				}
				for _, m := range gitOpMarkers {
					addMarker(t, want, m.name)
					wantReason := fmt.Sprintf("git %s in progress (%s)", m.op, m.name)
					if got := gitOpReason(want); got != wantReason {
						t.Fatalf("marker %s: reason %q, want %q", m.name, got, wantReason)
					}
					if got := Probe(root).HoldReason(); got != wantReason {
						t.Fatalf("marker %s: probe reason %q", m.name, got)
					}
					if err := os.RemoveAll(filepath.Join(want, m.name)); err != nil {
						t.Fatal(err)
					}
				}
				if got := gitOpReason(want); got != "" {
					t.Fatalf("cleared gitdir reason = %q", got)
				}
			})
		}
	}
}

func TestGuardGitDirPriorityAndNonGit(t *testing.T) {
	root, gitDir := gitTree(t, "dir", true)
	addMarker(t, gitDir, "BISECT_LOG")
	addMarker(t, gitDir, "MERGE_HEAD")
	if got := gitOpReason(gitDir); got != "git merge in progress (MERGE_HEAD)" {
		t.Fatalf("priority reason = %q", got)
	}
	if got := Probe(root).HoldReason(); got != "git merge in progress (MERGE_HEAD)" {
		t.Fatalf("probe reason = %q", got)
	}
	plain := openTree(t)
	if got := resolveGitDir(plain.Dir()); got != "" {
		t.Fatalf("non-git temp dir resolved gitdir %q", got)
	}
	if p := Probe(plain); !p.Clean() {
		t.Fatalf("non-git temp dir held: %q", p.HoldReason())
	}
	if got := gitOpReason(""); got != "" {
		t.Fatalf("empty gitdir reason = %q", got)
	}
	for _, raw := range []string{"", "gitdir:", "gitdir:   \n", "not a pointer\n"} {
		if got := parseGitDirFile(plain.Dir(), []byte(raw)); got != "" {
			t.Fatalf("parseGitDirFile(%q) = %q", raw, got)
		}
	}
}

func TestGuardConflictMarkerScanner(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want bool
	}{
		{"two-way", conflictText, true},
		{"diff3", "a\n<<<<<<< ours\nx\n||||||| base\ny\n=======\nz\n>>>>>>> theirs\n", true},
		{"open at EOF", "x\n<<<<<<<", true},
		{"close at EOF", "x\n>>>>>>>", true},
		{"CRLF", "x\r\n<<<<<<<\r\nleft\r\n", true},
		{"tab", ">>>>>>>\tbranch\n", true},
		{"leftover close only", "fine\n>>>>>>> feature\n", true},
		{"CSS divider", "/* ======= */\n/* ======= Settings ======= */\n", false},
		{"bare separator", "=======\n", false},
		{"not column 0", " <<<<<<< HEAD\n\t>>>>>>> x\n", false},
		{"eight chars", "<<<<<<<< HEAD\n>>>>>>>>\n", false},
		{"inline", "a <<<<<<< b\n", false},
		{"six chars", "<<<<<<\n", false},
		{"word suffix", "<<<<<<<HEAD\n", false},
		{"empty", "", false},
	} {
		if got := hasConflictMarker([]byte(tc.text)); got != tc.want {
			t.Errorf("%s: hasConflictMarker = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func collectFiles(t *testing.T, root *Root) []fileMeta {
	t.Helper()
	var files []fileMeta
	sourceStateCollect(root, assetPaths(root), nil, filepath.WalkDir, &files)
	return files
}

func TestGuardScanMemoReadsOnlyChangedFiles(t *testing.T) {
	root := openTree(t)
	dash := filepath.Join(root.Dir(), AssetDirs[0])
	board := filepath.Join(root.Dir(), AssetDirs[1])
	putSource(t, filepath.Join(dash, "a.js"), "ok\n"+conflictText)
	putSource(t, filepath.Join(dash, "b.css"), "/* ======= */\nbody{}\n")
	putSource(t, filepath.Join(dash, "img.png"), conflictText)
	putSource(t, filepath.Join(dash, "blob.js"), "\x00\x01"+conflictText)
	var reads []string
	read := func(path string) ([]byte, error) {
		reads = append(reads, filepath.Base(path))
		return readScanFile(path)
	}
	memo, conflicts := scanMemo(nil).update(root, collectFiles(t, root), read)
	sort.Strings(reads)
	if strings.Join(reads, ",") != "a.js,b.css,blob.js" {
		t.Fatalf("first scan reads = %q (binary extensions must not be read)", reads)
	}
	if strings.Join(conflicts, ",") != "internal/wsdashboard/assets/a.js" {
		t.Fatalf("conflicts = %q", conflicts)
	}
	if got := holdReason("", conflicts); got != "conflict markers in internal/wsdashboard/assets/a.js" {
		t.Fatalf("reason = %q", got)
	}
	for i := 0; i < 3; i++ {
		reads = nil
		var again []string
		memo, again = memo.update(root, collectFiles(t, root), read)
		if len(reads) != 0 || strings.Join(again, ",") != strings.Join(conflicts, ",") {
			t.Fatalf("unchanged evaluation %d read %q, conflicts %q", i, reads, again)
		}
	}
	putSource(t, filepath.Join(board, "c.js"), conflictText)
	putSource(t, filepath.Join(dash, "b.css"), "/* ======= */\nbody{color:red}\n")
	reads = nil
	memo, conflicts = memo.update(root, collectFiles(t, root), read)
	sort.Strings(reads)
	if strings.Join(reads, ",") != "b.css,c.js" {
		t.Fatalf("changed scan reads = %q", reads)
	}
	if got := holdReason("git merge in progress (MERGE_HEAD)", conflicts); got != "git merge in progress (MERGE_HEAD); conflict markers in internal/wsdashboard/assets/a.js (+1 more)" {
		t.Fatalf("combined reason = %q", got)
	}
	if err := os.Remove(filepath.Join(dash, "a.js")); err != nil {
		t.Fatal(err)
	}
	reads = nil
	memo, conflicts = memo.update(root, collectFiles(t, root), read)
	if len(reads) != 0 || strings.Join(conflicts, ",") != "internal/wswhiteboard/assets/c.js" {
		t.Fatalf("after removal reads=%q conflicts=%q", reads, conflicts)
	}
	if _, ok := memo[filepath.Join(dash, "a.js")]; ok || len(memo) != 4 {
		t.Fatalf("vanished path not pruned: %d entries", len(memo))
	}
}

func TestGuardProbeCombinedReason(t *testing.T) {
	root, gitDir := gitTree(t, "dir", true)
	addMarker(t, gitDir, "MERGE_HEAD")
	putSource(t, filepath.Join(root.Dir(), AssetDirs[1], "z.js"), conflictText)
	putSource(t, filepath.Join(root.Dir(), AssetDirs[0], "gal-launch-helpers.js"), conflictText)
	want := "git merge in progress (MERGE_HEAD); conflict markers in internal/wsdashboard/assets/gal-launch-helpers.js (+1 more)"
	if got := Probe(root).HoldReason(); got != want {
		t.Fatalf("reason = %q, want %q", got, want)
	}
}

// registerTestCache registers cache and restores the global revert list.
func registerTestCache[T any](t *testing.T, cache *Cache[T]) {
	t.Helper()
	publication.Lock()
	prev := revertClears
	publication.Unlock()
	cache.RegisterRevertClear()
	t.Cleanup(func() {
		publication.Lock()
		if len(revertClears) > len(prev) {
			clear(revertClears[len(prev):])
		}
		revertClears = prev
		publication.Unlock()
	})
}

// useRealWatcher runs the production watcher for this test.
func useRealWatcher(t *testing.T) {
	t.Helper()
	replaceMountWatcher(t, watchRoot)
	drainRetirements(t)
}

type sourceLoader struct {
	cache  Cache[string]
	rel    string
	builds atomic.Int32
}

func (l *sourceLoader) load(snap *Snapshot) (string, error) {
	return l.cache.Load(snap, func() (string, error) {
		l.builds.Add(1)
		raw, err := snap.Root.ReadFile(l.rel)
		return string(raw), err
	}, nil)
}

func mustLoadSource(t *testing.T, l *sourceLoader, snap *Snapshot, want string) {
	t.Helper()
	got, err := l.load(snap)
	if err != nil || got != want {
		t.Fatalf("load = %q, %v; want %q", got, err, want)
	}
}

// waitEvaluated waits until the mount's watcher has evaluated a change newer
// than seq.
func waitEvaluated(t *testing.T, live *liveState, seq uint64, what string) {
	t.Helper()
	wstestutil.Wait(t, what, func() (bool, string) {
		s, st := live.seq.Load(), live.settled.Load()
		return s > seq && st >= s, fmt.Sprintf("seq=%d settled=%d", s, st)
	})
}

func waitHeld(t *testing.T, want bool, what string) PublicationStatus {
	t.Helper()
	var st PublicationStatus
	wstestutil.Wait(t, what, func() (bool, string) {
		st = CurrentStatus()
		return st.Held == want, fmt.Sprintf("held=%v reason=%q", st.Held, st.HoldReason)
	})
	return st
}

func TestGuardMergeHeadHoldsAndRecovers(t *testing.T) {
	useRealWatcher(t)
	root, gitDir := gitTree(t, "dir", true)
	rel := filepath.Join(AssetDirs[0], "page.js")
	path := filepath.Join(root.Dir(), rel)
	putSource(t, path, "first")
	warm, cold := &sourceLoader{rel: rel}, &sourceLoader{rel: rel}
	registerTestCache(t, &warm.cache)
	registerTestCache(t, &cold.cache)
	pinned := SwapWithStatus(root)
	if pinned.Held {
		t.Fatalf("clean mount held: %q", pinned.HoldReason)
	}
	mustLoadSource(t, warm, pinned.Snapshot, "first")
	addMarker(t, gitDir, "MERGE_HEAD")
	st := waitHeld(t, true, "MERGE_HEAD holds the mount")
	if st.HoldReason != "git merge in progress (MERGE_HEAD)" || st.Snapshot != pinned.Snapshot {
		t.Fatalf("held status = %+v, want pinned snapshot", st)
	}
	mustLoadSource(t, warm, Current(), "first")
	if _, err := cold.load(Current()); !errors.Is(err, ErrHeld) {
		t.Fatalf("cold held load err = %v", err)
	}
	if warm.builds.Load() != 1 || cold.builds.Load() != 0 {
		t.Fatalf("held loads built: warm=%d cold=%d", warm.builds.Load(), cold.builds.Load())
	}
	live := pinned.Snapshot.live
	before := live.seq.Load()
	putSource(t, path, "edited while merging")
	waitEvaluated(t, live, before, "held edit evaluated")
	if got := CurrentStatus(); !got.Held || got.Snapshot != pinned.Snapshot || Current().Gen != pinned.Snapshot.Gen || Current().Revision != pinned.Snapshot.Revision {
		t.Fatalf("held edit published: %+v", got)
	}
	mustLoadSource(t, warm, Current(), "first")
	if err := os.Remove(filepath.Join(gitDir, "MERGE_HEAD")); err != nil {
		t.Fatal(err)
	}
	waitHeld(t, false, "merge end releases the hold")
	wstestutil.WaitSignal(t, "withheld edit published on release", pinned.Snapshot.Changed())
	if got := Current(); got.Revision <= pinned.Snapshot.Revision {
		t.Fatalf("release revision = %d, pinned %d", got.Revision, pinned.Snapshot.Revision)
	}
	mustLoadSource(t, warm, Current(), "edited while merging")
}

func TestGuardConflictMarkersHoldAndRecover(t *testing.T) {
	useRealWatcher(t)
	root := openTree(t)
	rel := filepath.Join(AssetDirs[0], "gal-launch-helpers.js")
	path := filepath.Join(root.Dir(), rel)
	putSource(t, path, "first")
	loader := &sourceLoader{rel: rel}
	registerTestCache(t, &loader.cache)
	snap := Swap(root)
	mustLoadSource(t, loader, snap, "first")
	// A clean edit still hot-reloads.
	putSource(t, path, "clean edit")
	wstestutil.WaitSignal(t, "clean edit published", snap.Changed())
	wstestutil.Wait(t, "clean edit settled", func() (bool, string) {
		s, st := snap.live.seq.Load(), snap.live.settled.Load()
		return s == st, fmt.Sprintf("seq=%d settled=%d", s, st)
	})
	pinned := Current()
	if _, held := pinned.HoldReason(); held || pinned.Revision <= snap.Revision {
		t.Fatalf("clean edit: held=%v revision=%d", held, pinned.Revision)
	}
	mustLoadSource(t, loader, pinned, "clean edit")
	putSource(t, path, "x\n"+conflictText)
	st := waitHeld(t, true, "conflict markers hold the mount")
	if st.HoldReason != "conflict markers in internal/wsdashboard/assets/gal-launch-helpers.js" || st.Snapshot != pinned {
		t.Fatalf("held status = %+v", st)
	}
	mustLoadSource(t, loader, Current(), "clean edit")
	before := pinned.live.seq.Load()
	putSource(t, path, "still conflicted\n"+conflictText)
	waitEvaluated(t, pinned.live, before, "second conflicted edit evaluated")
	if Current() != pinned {
		t.Fatal("conflicted edit published a snapshot")
	}
	mustLoadSource(t, loader, Current(), "clean edit")
	putSource(t, path, "resolved")
	waitHeld(t, false, "resolution releases the hold")
	wstestutil.WaitSignal(t, "resolved revision published", pinned.Changed())
	if got := Current(); got.Revision <= pinned.Revision {
		t.Fatalf("resolved revision = %d, pinned %d", got.Revision, pinned.Revision)
	}
	mustLoadSource(t, loader, Current(), "resolved")
}

func TestGuardHeldColdLoadNeverBuilds(t *testing.T) {
	replaceWatcher(t, func(*Root, func()) (watcherStop, error) { return closedStop(), nil })
	root, other := openTree(t), openTree(t)
	rel := filepath.Join(AssetDirs[0], "a.js")
	putSource(t, filepath.Join(root.Dir(), rel), "good")
	putSource(t, filepath.Join(other.Dir(), rel), "other")
	warm, cold := &sourceLoader{rel: rel}, &sourceLoader{rel: rel}
	registerTestCache(t, &warm.cache)
	registerTestCache(t, &cold.cache)
	snapA := Swap(root)
	mustLoadSource(t, warm, snapA, "good")
	snapA.live.setHold("test hold")
	// The same-root refresh keeps the mount's guard state; its fresh
	// snapshot has no memo, so the held load serves same-root last-good.
	snapB := Swap(root)
	if snapB.live != snapA.live || !CurrentStatus().Held {
		t.Fatal("same-root refresh dropped the mount's hold")
	}
	mustLoadSource(t, warm, snapB, "good")
	var reports atomic.Int32
	_, err := cold.cache.Load(snapB, func() (string, error) { cold.builds.Add(1); return "dirty", nil }, func(error) { reports.Add(1) })
	var hold *HoldError
	if !errors.Is(err, ErrHeld) || !errors.As(err, &hold) || hold.Reason != "test hold" {
		t.Fatalf("cold held load err = %v", err)
	}
	if warm.builds.Load() != 1 || cold.builds.Load() != 0 || reports.Load() != 0 {
		t.Fatalf("held loads built or reported: warm=%d cold=%d reports=%d", warm.builds.Load(), cold.builds.Load(), reports.Load())
	}
	snapB.memoMu.Lock()
	_, warmEntry := snapB.memo[&warm.cache]
	_, coldEntry := snapB.memo[&cold.cache]
	snapB.memoMu.Unlock()
	if warmEntry || coldEntry {
		t.Fatal("held load left a memo entry")
	}
	// The hold belongs to the mount: another root starts clean and builds.
	snapO := Swap(other)
	if st := CurrentStatus(); st.Held || snapO.live == snapA.live {
		t.Fatalf("hold carried to another root: %+v", st)
	}
	mustLoadSource(t, cold, snapO, "other")
	// Unregistered caches hold the same way.
	snapO.live.setHold("plain hold")
	var plain Cache[string]
	if _, err := plain.Load(snapO, func() (string, error) { t.Fatal("held plain cache built"); return "", nil }, nil); !errors.Is(err, ErrHeld) {
		t.Fatalf("plain held load err = %v", err)
	}
}

func TestGuardUnsettledBuildNotMemoized(t *testing.T) {
	replaceWatcher(t, func(*Root, func()) (watcherStop, error) { return closedStop(), nil })
	for _, registered := range []bool{false, true} {
		t.Run(fmt.Sprintf("registered=%v", registered), func(t *testing.T) {
			var cache Cache[*int]
			if registered {
				registerCacheForTest(t, &cache)
			}
			snap := Swap(openTree(t))
			live := snap.live
			v1, v2, v3 := 1, 2, 3
			var builds atomic.Int32
			// A build overlapping a change-sequence bump is returned (with
			// any joined waiter) but neither memoized nor promoted.
			entered, release := make(chan struct{}), make(chan struct{})
			pending := goLoad(&cache, snap, func() (*int, error) {
				builds.Add(1)
				close(entered)
				<-release
				live.seq.Add(1)
				return &v1, nil
			}, nil)
			wstestutil.WaitSignal(t, "overlapping build entered", entered)
			waiter := goLoad(&cache, snap, func() (*int, error) { builds.Add(1); return &v3, nil }, nil)
			close(release)
			pending.wait(t, "overlapping build resolved")
			waiter.wait(t, "joined waiter resolved")
			if pending.value != &v1 || pending.err != nil {
				t.Fatalf("overlapping build = %v, %v", pending.value, pending.err)
			}
			if waiter.value != &v1 && waiter.value != &v3 {
				t.Fatalf("waiter = %v", waiter.value)
			}
			if cache.good.valid || cache.curEntry != nil {
				t.Fatal("unsettled build promoted or retained")
			}
			// seq != settled at start: still not memoized.
			before := builds.Load()
			for i := 0; i < 2; i++ {
				if got, err := cache.Load(snap, func() (*int, error) { builds.Add(1); return &v2, nil }, nil); err != nil || got != &v2 {
					t.Fatalf("unsettled load = %v, %v", got, err)
				}
			}
			if builds.Load() != before+2 || cache.good.valid {
				t.Fatalf("unsettled loads memoized: builds %d -> %d", before, builds.Load())
			}
			// Once the watcher settles the sequence the build memoizes.
			live.settle(live.seq.Load())
			for i := 0; i < 2; i++ {
				if got, err := cache.Load(snap, func() (*int, error) { builds.Add(1); return &v3, nil }, nil); err != nil || got != &v3 {
					t.Fatalf("settled load = %v, %v", got, err)
				}
			}
			if builds.Load() != before+3 || !cache.good.valid || cache.good.value != &v3 {
				t.Fatalf("settled build not memoized/promoted: builds=%d", builds.Load()-before)
			}
			// A hold arriving mid-build answers with last-good, else ErrHeld.
			fresh := Swap(snap.Root)
			got, err := cache.Load(fresh, func() (*int, error) { live.setHold("mid-build"); return &v1, nil }, nil)
			if err != nil || got != &v3 {
				t.Fatalf("mid-build hold with last-good = %v, %v", got, err)
			}
			live.setHold("")
			cache.Clear()
			newer := Swap(snap.Root)
			if _, err := cache.Load(newer, func() (*int, error) { live.setHold("mid-build"); return &v1, nil }, nil); !errors.Is(err, ErrHeld) {
				t.Fatalf("mid-build hold without last-good err = %v", err)
			}
		})
	}
}

func TestGuardDirtySwapHeldBeforePublication(t *testing.T) {
	var atConstruction []bool
	replaceMountWatcher(t, func(m *watchMount) (watcherStop, error) {
		_, held := m.live.holdReason()
		atConstruction = append(atConstruction, held)
		return closedStop(), nil
	})
	dirty, clean := openTree(t), openTree(t)
	putSource(t, filepath.Join(dirty.Dir(), AssetDirs[1], "board.js"), conflictText)
	st := SwapWithStatus(dirty)
	if !st.Held || st.HoldReason != "conflict markers in internal/wswhiteboard/assets/board.js" {
		t.Fatalf("dirty swap status = %+v", st)
	}
	if len(atConstruction) != 1 || !atConstruction[0] {
		t.Fatalf("hold not set before publication: %v", atConstruction)
	}
	if reason, held := Current().HoldReason(); !held || reason != st.HoldReason || !errors.Is(Current().HoldErr(), ErrHeld) {
		t.Fatalf("current hold = %q, %v", reason, held)
	}
	if st := SwapWithStatus(clean); st.Held || st.HoldReason != "" || Current().HoldErr() != nil {
		t.Fatalf("clean swap after hold = %+v", st)
	}
	if !Swap(dirty).Active() || !CurrentStatus().Held {
		t.Fatal("dirty remount not held")
	}
	reverted := Revert()
	if st := CurrentStatus(); st.Held || st.HoldReason != "" || reverted.HoldErr() != nil || reverted.live != nil {
		t.Fatalf("revert after hold = %+v", st)
	}
	p := Probe(dirty)
	if p.Clean() || p.Root() != dirty {
		t.Fatal("probe of dirty root clean")
	}
	if st := SwapProbed(p); !st.Held || p.scan != nil {
		t.Fatalf("SwapProbed status = %+v, scan handed over = %v", st, p.scan == nil)
	}
	if st := SwapProbed(nil); st.Snapshot.Active() || st.Held {
		t.Fatalf("SwapProbed(nil) = %+v", st)
	}
}

func TestGuardArmingScanCatchesPostPreflightConflict(t *testing.T) {
	useRealWatcher(t)
	root := openTree(t)
	putSource(t, filepath.Join(root.Dir(), AssetDirs[0], "a.js"), "first")
	p := Probe(root)
	if !p.Clean() {
		t.Fatalf("preflight held: %q", p.HoldReason())
	}
	// Written after the preflight and before arming: no native event and
	// already in the arming fingerprint, so only the arming scan sees it.
	putSource(t, filepath.Join(root.Dir(), AssetDirs[0], "a.js"), "x\n"+conflictText)
	SwapProbed(p)
	st := waitHeld(t, true, "arming scan holds the mount")
	if st.HoldReason != "conflict markers in internal/wsdashboard/assets/a.js" {
		t.Fatalf("arming hold reason = %q", st.HoldReason)
	}
}
