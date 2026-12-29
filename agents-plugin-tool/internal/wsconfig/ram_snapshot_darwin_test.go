package wsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

// darwinFDsOn counts this process's descriptors that refer to any of paths,
// matched by device and inode. Names suffice for /dev/fd: DirEntry metadata
// collection can fstat a descriptor that disappears during enumeration.
func darwinFDsOn(t *testing.T, paths ...string) int {
	t.Helper()
	wanted := map[[2]uint64]bool{}
	for _, path := range paths {
		var stat unix.Stat_t
		if err := unix.Stat(path, &stat); err != nil {
			t.Fatal(err)
		}
		wanted[[2]uint64{uint64(stat.Dev), stat.Ino}] = true
	}
	dir, err := os.Open("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, name := range names {
		fd, err := strconv.Atoi(name)
		if err != nil {
			t.Fatal(err)
		}
		var stat unix.Stat_t
		// Descriptors may close between enumeration and Fstat.
		if unix.Fstat(fd, &stat) == nil && wanted[[2]uint64{uint64(stat.Dev), stat.Ino}] {
			count++
		}
	}
	return count
}

// recordRealWatches admits native watches and records their targets.
func recordRealWatches(t *testing.T) *[]string {
	t.Helper()
	isolateWatchers(t)
	targets := new([]string)
	startConfigWatch = func(target string, changed func(), failed func()) (func(), error) {
		*targets = append(*targets, target)
		return wsdirwatch.StartFile(target, changed, failed)
	}
	return targets
}

func targetDirectory(t *testing.T, dir string) *configDirectory {
	t.Helper()
	snapshots.Lock()
	defer snapshots.Unlock()
	d := snapshots.dirs[dir]
	if d == nil {
		t.Fatalf("no watched directory for %q", dir)
	}
	return d
}

// waitNativeRearm waits without reading a snapshot, so that neither a lookup
// nor a fallback lease can stand in for the native event.
func waitNativeRearm(t *testing.T, d *configDirectory) {
	t.Helper()
	wstestutil.Wait(t, "native parent event", func() (bool, string) {
		return d.rearm.Load(), fmt.Sprintf("revision=%d healthy=%v", d.revision.Load(), d.healthy.Load())
	})
}

func TestRAMSnapshotTargetDarwinLargeFallback(t *testing.T) {
	targets := recordRealWatches(t)
	parent := targetTempDir(t)
	// Above the directory watcher's 128-handle cap.
	var siblings []string
	for i := range 140 {
		sibling := filepath.Join(parent, fmt.Sprintf("sibling-%d", i))
		writeSnapshotFixture(t, sibling, "sibling")
		siblings = append(siblings, sibling)
	}
	dir := filepath.Join(parent, "missing")
	path := filepath.Join(dir, "config.json")
	ancestors := 0
	for current := parent; current != filepath.Dir(current); current = filepath.Dir(current) {
		ancestors++
	}

	before := wsstate.FileIOCounters()
	loadTargetValue(t, path, "")
	after := wsstate.FileIOCounters()
	if n := after["file_io_read_dir"] - before["file_io_read_dir"]; n != 0 {
		t.Fatalf("fallback admission enumerated %d directories", n)
	}
	// One per ancestor, the parent, the absent target and the shared queue,
	// plus at most the snapshot read. No term grows with the sibling count.
	if n := after["file_io_open"] - before["file_io_open"]; n > int64(ancestors+4) {
		t.Fatalf("fallback admission opens=%d, ancestors=%d", n, ancestors)
	}
	if n := darwinFDsOn(t, siblings...); n != 0 {
		t.Fatalf("fallback holds %d sibling descriptors", n)
	}
	if n := darwinFDsOn(t, parent); n != 1 {
		t.Fatalf("fallback parent descriptors=%d, want 1", n)
	}
	d := targetDirectory(t, dir)
	if !d.healthy.Load() || d.rearm.Load() {
		t.Fatalf("fallback admission healthy=%v rearm=%v", d.healthy.Load(), d.rearm.Load())
	}

	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	waitNativeRearm(t, d)
	loadTargetValue(t, path, "")
	if want := []string{dir, path}; !slices.Equal(*targets, want) || !d.healthy.Load() {
		t.Fatalf("targets=%v healthy=%v, want %v", *targets, d.healthy.Load(), want)
	}

	revision := d.revision.Load()
	writeSnapshotFixture(t, path, "created")
	wstestutil.Wait(t, "native config creation", func() (bool, string) {
		n := d.revision.Load()
		return n > revision, fmt.Sprintf("revision=%d armed=%d healthy=%v", n, revision, d.healthy.Load())
	})
	loadTargetValue(t, path, "created")
	if !d.healthy.Load() {
		t.Fatal("config write was observed without a healthy native watch")
	}
	CloseWatchers()
	if n := darwinFDsOn(t, parent, dir, path); n != 0 {
		t.Fatalf("teardown left %d descriptors", n)
	}
}

func TestRAMSnapshotTargetDarwinAbsentToSymlink(t *testing.T) {
	// expire ends the fallback lease and retry interval without waiting.
	expire := func(path string) {
		snapshots.Lock()
		defer snapshots.Unlock()
		snapshots.files[path].checked = snapshots.files[path].checked.Add(-2 * configRevalidate)
		d := snapshots.dirs[filepath.Dir(path)]
		d.attempted = d.attempted.Add(-2 * configRevalidate)
	}

	t.Run("directory component", func(t *testing.T) {
		targets := recordRealWatches(t)
		parent := targetTempDir(t)
		external := targetTempDir(t)
		externalConfig := filepath.Join(external, "config.json")
		writeSnapshotFixture(t, externalConfig, "one")
		dir := filepath.Join(parent, "link")
		path := filepath.Join(dir, "config.json")
		loadTargetValue(t, path, "")
		d := targetDirectory(t, dir)

		if err := os.Symlink(external, dir); err != nil {
			t.Fatal(err)
		}
		waitNativeRearm(t, d)
		loadTargetValue(t, path, "one")
		check := func() {
			t.Helper()
			snapshots.Lock()
			canonical, stopped := d.canonicalDir, d.stop == nil
			snapshots.Unlock()
			if canonical != "" || !stopped || d.healthy.Load() || !slices.Equal(*targets, []string{dir}) {
				t.Fatalf("alias trusted: canonical=%q stopped=%v healthy=%v targets=%v", canonical, stopped, d.healthy.Load(), *targets)
			}
			if n := darwinFDsOn(t, parent, external, externalConfig); n != 0 {
				t.Fatalf("alias holds %d descriptors", n)
			}
		}
		check()

		writeSnapshotFixture(t, externalConfig, "two")
		expire(path)
		loadTargetValue(t, path, "two")
		check()
	})

	t.Run("config file", func(t *testing.T) {
		targets := recordRealWatches(t)
		dir := targetTempDir(t)
		external := filepath.Join(targetTempDir(t), "external.json")
		writeSnapshotFixture(t, external, "one")
		path := filepath.Join(dir, "config.json")
		loadTargetValue(t, path, "")
		d := targetDirectory(t, dir)
		revision := d.revision.Load()

		if err := os.Symlink(external, path); err != nil {
			t.Fatal(err)
		}
		wstestutil.Wait(t, "native symlink creation", func() (bool, string) {
			n := d.revision.Load()
			return n > revision, fmt.Sprintf("revision=%d armed=%d", n, revision)
		})
		loadTargetValue(t, path, "one")
		snapshots.Lock()
		untracked := snapshots.files[path].untracked
		snapshots.Unlock()
		if !untracked || !slices.Equal(*targets, []string{path}) {
			t.Fatalf("untracked=%v targets=%v", untracked, *targets)
		}
		if n := darwinFDsOn(t, external); n != 0 {
			t.Fatalf("watcher followed the symlink: %d descriptors", n)
		}

		writeSnapshotFixture(t, external, "two")
		expire(path)
		loadTargetValue(t, path, "two")
	})
}
