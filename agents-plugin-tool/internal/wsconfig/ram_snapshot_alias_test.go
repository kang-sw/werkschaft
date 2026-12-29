package wsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep canonical watches healthy but deliver events only at explicit test
// boundaries. The real writer's NotifyChanged must never refresh the reader.
// Events are keyed by the exact watch target: the config file of a direct watch,
// or the missing component of a parent watch.
func quietSnapshotWatches(t *testing.T) map[string]func() {
	t.Helper()
	cache := wstestutil.CanonicalTempDir(t)
	t.Setenv(wsstate.EnvCacheHome, cache)
	t.Cleanup(RegisterInProcessNotify(filepath.Join(cache, "dashboard"), nil))

	CloseWatchers()
	original := startConfigWatch
	t.Cleanup(func() { CloseWatchers(); startConfigWatch = original })
	events := make(map[string]func())
	startConfigWatch = func(target string, changed func(), _ func()) (func(), error) {
		events[target] = changed
		return func() { delete(events, target) }, nil
	}
	return events
}

func snapshotAlias(t *testing.T, target string) string {
	t.Helper()
	link := filepath.Join(wstestutil.CanonicalTempDir(t), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	return link
}

func writeSnapshotFixture(t *testing.T, path, value string) []byte {
	t.Helper()
	raw := []byte(`{"overrides":{"x":"` + value + `"}}`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return raw
}

func checkSnapshotValue(t *testing.T, path, want string) *fileSnapshot {
	t.Helper()
	snap, err := configSnapshot(path)
	if err != nil {
		t.Fatalf("read %q: %v", path, err)
	}
	if got := snap.cfg.Overrides["x"]; got != want {
		t.Errorf("%q: x = %q, want %q", path, got, want)
	}
	return snap
}

// Pin both fallback clocks so a slow run cannot pass via a watch retry or
// lease expiry. Canonical readers must still have real watch trust.
func pinSnapshotLeases(t *testing.T, canonicalDirs ...string) {
	t.Helper()
	snapshots.Lock()
	defer snapshots.Unlock()
	for _, dir := range canonicalDirs {
		if d := snapshots.dirs[dir]; d == nil || !d.healthy.Load() {
			t.Fatalf("canonical watch unavailable: %s", dir)
		}
	}
	future := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	for path, snap := range snapshots.files {
		if d := snapshots.dirs[filepath.Dir(path)]; !d.healthy.Load() {
			d.attempted, snap.checked = future, future
		}
	}
}

func mutateSnapshot(t *testing.T, path, operation, value string) {
	t.Helper()
	switch operation {
	case "publish":
		_, err := updateConfigFile(path, func(cfg *Config) error {
			if cfg.Overrides == nil {
				cfg.Overrides = make(map[string]string)
			}
			cfg.Overrides["x"] = value
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	case "invalidate":
		writeSnapshotFixture(t, path, value)
		InvalidatePath(path)
	default:
		t.Fatal(operation)
	}
}

func TestRAMSnapshotAliasVisibility(t *testing.T) {
	testSnapshotAliasVisibility(t, snapshotAlias)
}

func testSnapshotAliasVisibility(t *testing.T, aliasFor func(*testing.T, string) string) {
	for _, operation := range []string{"publish", "invalidate"} {
		for _, direction := range []string{"alias-writer", "canonical-writer", "both-known"} {
			t.Run(operation+"/"+direction, func(t *testing.T) {
				dir := wstestutil.CanonicalTempDir(t)
				real := filepath.Join(dir, "config.json")
				alias := filepath.Join(aliasFor(t, dir), "config.json")
				other := filepath.Join(wstestutil.CanonicalTempDir(t), "config.json")
				sibling := filepath.Join(dir, "other.json")
				quietSnapshotWatches(t)
				writeSnapshotFixture(t, real, "old")
				writeSnapshotFixture(t, other, "other")
				writeSnapshotFixture(t, sibling, "sibling")

				writer, reader := alias, real
				if direction == "canonical-writer" {
					writer, reader = real, alias
				}
				checkSnapshotValue(t, reader, "old")
				if direction == "both-known" {
					checkSnapshotValue(t, writer, "old")
				}
				otherBefore := checkSnapshotValue(t, other, "other")
				siblingBefore := checkSnapshotValue(t, sibling, "sibling")
				pinSnapshotLeases(t, dir, filepath.Dir(other))

				mutateSnapshot(t, writer, operation, "new")
				checkSnapshotValue(t, reader, "new")
				if direction == "both-known" {
					checkSnapshotValue(t, writer, "new")
				}
				if checkSnapshotValue(t, other, "other") != otherBefore {
					t.Error("refreshed config in an unrelated directory")
				}
				if checkSnapshotValue(t, sibling, "sibling") != siblingBefore {
					t.Error("refreshed an unrelated basename")
				}

				unknown := filepath.Join(dir, "unknown.json")
				InvalidatePath(unknown)
				snapshots.Lock()
				defer snapshots.Unlock()
				if direction != "both-known" && snapshots.files[writer] != nil {
					t.Errorf("admitted absent writer spelling %q", writer)
				}
				if snapshots.files[unknown] != nil {
					t.Errorf("admitted unknown path %q", unknown)
				}
			})
		}
	}
}

func TestRAMSnapshotSteadyReadsAlias(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	real := filepath.Join(dir, "config.json")
	alias := filepath.Join(snapshotAlias(t, dir), "config.json")
	quietSnapshotWatches(t)
	advance := withNotifyCanonicalClock(t)
	writeSnapshotFixture(t, real, "old")
	checkSnapshotValue(t, real, "old")
	checkSnapshotValue(t, alias, "old")
	pinSnapshotLeases(t, dir)

	advance(notifyCanonicalLease)
	before := wsstate.FileIOCounters()
	for range 1000 {
		checkSnapshotValue(t, real, "old")
		checkSnapshotValue(t, alias, "old")
	}
	after := wsstate.FileIOCounters()
	for _, key := range []string{"file_io_total", "file_io_eval_symlinks"} {
		if delta := after[key] - before[key]; delta != 0 {
			t.Errorf("steady reads: %s increased by %d", key, delta)
		}
	}
}

func TestRAMSnapshotPublicationCannotSwallowExternalEventAlias(t *testing.T) {
	for _, boundary := range []string{"event", "reopened"} {
		t.Run(boundary, func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			real := filepath.Join(dir, "config.json")
			alias := filepath.Join(snapshotAlias(t, dir), "config.json")
			events := quietSnapshotWatches(t)
			writeSnapshotFixture(t, real, "old")
			checkSnapshotValue(t, real, "old")
			checkSnapshotValue(t, alias, "old")
			pinSnapshotLeases(t, dir)

			publication := captureConfigPublication(alias)
			raw := writeSnapshotFixture(t, alias, "writer")
			writeSnapshotFixture(t, real, "external")
			if boundary == "event" {
				events[real]()
			} else {
				// A replacement subscription may reuse the old revision number.
				CloseWatchers()
				checkSnapshotValue(t, real, "external")
			}
			publishConfigPath(alias, raw, publication)
			checkSnapshotValue(t, real, "external")
		})
	}
}

func leasedSnapshotAlias(t *testing.T) (a, b, alias string) {
	t.Helper()
	first, second := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	link := snapshotAlias(t, first)
	quietSnapshotWatches(t)
	withNotifyCanonicalClock(t)
	a = filepath.Join(first, "config.json")
	b = filepath.Join(second, "config.json")
	alias = filepath.Join(link, "config.json")
	writeSnapshotFixture(t, a, "A")
	writeSnapshotFixture(t, b, "B")
	checkSnapshotValue(t, a, "A")
	checkSnapshotValue(t, b, "B")
	checkSnapshotValue(t, alias, "A")
	pinSnapshotLeases(t, first, second)
	if canonicalNotifyKey(link) != canonicalNotifyKey(first) {
		t.Fatal("alias did not resolve to A")
	}
	return a, b, alias
}

func retargetSnapshotAlias(t *testing.T, alias, target string) {
	t.Helper()
	link := filepath.Dir(alias)
	leased := canonicalNotifyKey(link)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(target), link); err != nil {
		t.Fatal(err)
	}
	if canonicalNotifyKey(link) != leased {
		t.Fatal("alias lease expired before mutation")
	}
}

func TestRAMSnapshotAliasRetarget(t *testing.T) {
	for _, operation := range []string{"publish", "invalidate"} {
		for _, role := range []string{"writer", "reader"} {
			t.Run(operation+"/"+role, func(t *testing.T) {
				a, b, alias := leasedSnapshotAlias(t)
				secondAlias := filepath.Join(snapshotAlias(t, filepath.Dir(b)), "config.json")
				checkSnapshotValue(t, secondAlias, "B")
				pinSnapshotLeases(t, filepath.Dir(b))
				retargetSnapshotAlias(t, alias, b)
				writer := b
				if role == "writer" {
					writer = alias
				}
				mutateSnapshot(t, writer, operation, "new")
				checkSnapshotValue(t, a, "A")
				checkSnapshotValue(t, b, "new")
				checkSnapshotValue(t, alias, "new")
				checkSnapshotValue(t, secondAlias, "new")
			})
		}
	}
}

func TestRAMSnapshotAliasRetargetDuringPublication(t *testing.T) {
	for _, when := range []string{"before-replace", "after-replace", "reader"} {
		t.Run(when, func(t *testing.T) {
			a, b, alias := leasedSnapshotAlias(t)
			writer := alias
			if when == "reader" {
				writer = a
			}
			publication := captureConfigPublication(writer)
			// The captured target, committed file and current alias may disagree.
			// Each reader must reflect its own path even without a native event.
			wantA, wantB := "new", "B"
			if when == "before-replace" {
				retargetSnapshotAlias(t, alias, b)
				wantA, wantB = "A", "new"
			}
			raw := writeSnapshotFixture(t, writer, "new")
			if when != "before-replace" {
				retargetSnapshotAlias(t, alias, b)
			}
			publishConfigPath(writer, raw, publication)
			checkSnapshotValue(t, a, wantA)
			checkSnapshotValue(t, b, wantB)
			checkSnapshotValue(t, alias, wantB)
		})
	}
}

func warmSnapshotWriter(t *testing.T, root, operation string) string {
	t.Helper()
	quietSnapshotWatches(t)
	withNotifyCanonicalClock(t)
	writer := filepath.Join(root, "config.json")
	writeSnapshotFixture(t, writer, "old")
	checkSnapshotValue(t, writer, "old")
	canonicalNotifyKey(root)
	pinSnapshotLeases(t, root)
	// Warm writer notification routing as well as its canonical hint.
	mutateSnapshot(t, writer, operation, "warmup")
	checkSnapshotValue(t, writer, "warmup")
	return writer
}

func measureSnapshotMutation(t *testing.T, writer, operation, value string, unresolved int) map[string]int64 {
	t.Helper()
	before := wsstate.FileIOCounters()
	mutateSnapshot(t, writer, operation, value)
	after := wsstate.FileIOCounters()
	delta := make(map[string]int64)
	for _, key := range []string{"file_io_stat", "file_io_eval_symlinks", "file_io_total"} {
		delta[key] = after[key] - before[key]
	}
	if delta["file_io_eval_symlinks"] != 0 {
		t.Errorf("warm %s: symlink resolutions = %d, want 0", value, delta["file_io_eval_symlinks"])
	}
	// Each pass can stat the writer and each unresolved alias. Publication
	// also captures before rename and stats the file to preserve its mode.
	statLimit := int64(1 + unresolved)
	if operation == "publish" {
		statLimit = 2*statLimit + 1
	}
	if delta["file_io_stat"] > statLimit {
		t.Errorf("warm %s %s: stats = %d, want <= %d", operation, value, delta["file_io_stat"], statLimit)
	}
	checkSnapshotValue(t, writer, value)
	return delta
}

// Mutation cost must depend on matching aliases, not every absent optional
// config sharing the basename. Quiet watches suppress native delivery.
func TestRAMSnapshotAliasMutationIO(t *testing.T) {
	for _, operation := range []string{"publish", "invalidate"} {
		spellings := []string{"exact"}
		if runtime.GOOS == "windows" {
			spellings = []string{"case-folded"}
		} else if runtime.GOOS == "darwin" {
			spellings = append(spellings, "case-folded")
		}
		for _, spelling := range spellings {
			t.Run(operation+"/"+spelling, func(t *testing.T) {
				root := filepath.Join(wstestutil.CanonicalTempDir(t), "MiXeD")
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
				writer := warmSnapshotWriter(t, root, operation)
				measure := func(value string) map[string]int64 {
					t.Helper()
					// Darwin accepts case-folded watch names too. Seed the leased
					// equivalent deterministically; Windows produces it naturally.
					if runtime.GOOS == "darwin" && spelling == "case-folded" {
						notifyCanonicalCache.mu.Lock()
						storeNotifyCanonicalLocked(notifyRawPath(root), strings.ToLower(root), notifyCanonicalCurrentTimeLocked())
						notifyCanonicalCache.mu.Unlock()
					}
					return measureSnapshotMutation(t, writer, operation, value, 0)
				}
				before := measure("first")
				for i := range 32 {
					parent := filepath.Join(root, fmt.Sprintf("other%d", i))
					if err := os.Mkdir(parent, 0700); err != nil {
						t.Fatal(err)
					}
					dir := filepath.Join(parent, ".ws-workflow")
					path := filepath.Join(dir, "config.json")
					checkSnapshotValue(t, path, "")
					canonicalNotifyKey(dir)
					pinSnapshotLeases(t, dir)
					snapshots.Lock()
					id := snapshots.dirs[dir].watchedID
					snapshots.Unlock()
					if id != (wsstate.FileID{}) {
						t.Fatalf("absent directory unexpectedly has a direct watch: %s", dir)
					}
				}
				after := measure("second")
				t.Logf("mutation I/O with 0 versus 32 unrelated absent configs: before=%v after=%v", before, after)
				for _, key := range []string{"file_io_stat", "file_io_eval_symlinks", "file_io_total"} {
					if after[key] > before[key] {
						t.Errorf("%s grew with unrelated absent configs: %d -> %d", key, before[key], after[key])
					}
				}

				// Creation must be visible before the parent watch event arrives.
				dir := filepath.Join(root, "other0", ".ws-workflow")
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				created := filepath.Join(dir, "config.json")
				mutateSnapshot(t, created, operation, "created")
				checkSnapshotValue(t, created, "created")
			})
		}
	}
}

func TestRAMSnapshotAliasMissingTarget(t *testing.T) {
	for _, operation := range []string{"publish", "invalidate"} {
		for _, readerKind := range []string{"dangling-alias", "missing-canonical"} {
			t.Run(operation+"/"+readerKind, func(t *testing.T) {
				parent := wstestutil.CanonicalTempDir(t)
				dir := filepath.Join(parent, "target")
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				// Create while the target exists so Windows records a directory
				// symlink, then remove only the empty target before admission.
				link := snapshotAlias(t, dir)
				if err := os.Remove(dir); err != nil {
					t.Fatal(err)
				}
				real := filepath.Join(dir, "config.json")
				alias := filepath.Join(link, "config.json")
				reader, writer := alias, real
				if readerKind == "missing-canonical" {
					reader, writer = real, alias
				}
				events := quietSnapshotWatches(t)
				withNotifyCanonicalClock(t)
				checkSnapshotValue(t, reader, "")
				if readerKind == "missing-canonical" {
					pinSnapshotLeases(t, filepath.Dir(reader))
					if events[dir] == nil || events[real] != nil {
						t.Fatalf("expected a parent watch on the missing %q", dir)
					}
				} else {
					pinSnapshotLeases(t)
				}

				// Withhold the parent's creation event. The mutation alone must
				// refresh the admitted empty reader without admitting the writer.
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				writeSnapshotFixture(t, real, "old")
				mutateSnapshot(t, writer, operation, "new")
				checkSnapshotValue(t, reader, "new")
				snapshots.Lock()
				admitted := snapshots.files[writer] != nil
				snapshots.Unlock()
				if admitted {
					t.Errorf("admitted absent writer spelling %q", writer)
				}
				if readerKind == "missing-canonical" {
					changed := events[real]
					if changed == nil {
						t.Fatal("mutation did not re-arm a direct watch on the new directory")
					}
					writeSnapshotFixture(t, real, "external")
					changed()
					checkSnapshotValue(t, reader, "external")
				}
			})
		}
	}
}

func TestRAMSnapshotAliasDanglingWatchRetries(t *testing.T) {
	parent := wstestutil.CanonicalTempDir(t)
	target := filepath.Join(parent, "target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	link := snapshotAlias(t, target)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(link, "config.json")
	quietSnapshotWatches(t)
	quietStart := startConfigWatch
	starts := 0
	startConfigWatch = func(target string, changed func(), failed func()) (func(), error) {
		if target != path {
			t.Errorf("watch target = %q, want %q", target, path)
		}
		starts++
		return quietStart(target, changed, failed)
	}
	t.Cleanup(func() { startConfigWatch = quietStart })

	checkSnapshotValue(t, path, "")
	initialStarts := starts
	expire := func() {
		t.Helper()
		snapshots.Lock()
		defer snapshots.Unlock()
		snap := snapshots.files[path]
		d := snapshots.dirs[filepath.Dir(path)]
		if snap == nil || d == nil {
			t.Fatal("dangling alias snapshot was not admitted")
		}
		snap.checked = time.Time{}
		d.attempted = time.Time{}
	}
	for range 2 {
		expire()
		checkSnapshotValue(t, path, "")
	}
	if starts != initialStarts {
		t.Fatalf("dangling alias retried native watcher setup: started %d times after initial %d", starts, initialStarts)
	}

	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	writeSnapshotFixture(t, filepath.Join(target, "config.json"), "recovered")
	expire()
	checkSnapshotValue(t, path, "recovered")
}

func TestRAMSnapshotAliasMissingMutationIO(t *testing.T) {
	for _, operation := range []string{"publish", "invalidate"} {
		t.Run(operation, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			writer := warmSnapshotWriter(t, root, operation)
			before := measureSnapshotMutation(t, writer, operation, "first", 0)
			const unresolved = 32
			for range unresolved {
				target := wstestutil.CanonicalTempDir(t)
				link := snapshotAlias(t, target)
				missing := filepath.Join(link, ".ws-workflow", "config.json")
				checkSnapshotValue(t, missing, "")
				canonicalNotifyKey(filepath.Dir(missing))
			}
			// Alias readers use fallback revalidation; pin it without requiring
			// healthy native watches on these unresolved optional directories.
			pinSnapshotLeases(t, root)
			after := measureSnapshotMutation(t, writer, operation, "second", unresolved)
			t.Logf("mutation I/O with 0 versus 32 missing configs under symlinked roots: before=%v after=%v", before, after)
			if after["file_io_eval_symlinks"] > before["file_io_eval_symlinks"] {
				t.Errorf("symlink resolutions grew with unrelated missing alias configs: %d -> %d", before["file_io_eval_symlinks"], after["file_io_eval_symlinks"])
			}
		})
	}
}

func TestRAMSnapshotAliasReplacedDirectDirectory(t *testing.T) {
	for _, operation := range []string{"publish", "invalidate"} {
		t.Run(operation, func(t *testing.T) {
			parent := wstestutil.CanonicalTempDir(t)
			aDir, bDir := filepath.Join(parent, "A"), filepath.Join(parent, "B")
			for _, dir := range []string{aDir, bDir} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			snapshotAlias(t, bDir)
			quietSnapshotWatches(t)
			quietStart := startConfigWatch
			var aFailed func()
			startConfigWatch = func(target string, changed func(), failed func()) (func(), error) {
				switch target {
				case filepath.Join(aDir, "config.json"):
					aFailed = failed
				case filepath.Join(bDir, "config.json"):
				default:
					t.Errorf("unexpected watch target %q", target)
				}
				return quietStart(target, changed, failed)
			}
			t.Cleanup(func() { startConfigWatch = quietStart })
			withNotifyCanonicalClock(t)
			a, b := filepath.Join(aDir, "config.json"), filepath.Join(bDir, "config.json")
			original := writeSnapshotFixture(t, a, "A")
			writeSnapshotFixture(t, b, "B")
			checkSnapshotValue(t, a, "A")
			checkSnapshotValue(t, b, "B")
			pinSnapshotLeases(t, aDir, bDir)
			canonicalNotifyKey(aDir)
			canonicalNotifyKey(bDir)
			if aFailed == nil {
				t.Fatal("A has no native failure callback")
			}
			failed := aFailed
			NotifyChanged(b)
			moved := filepath.Join(parent, "moved-A")
			if err := os.Rename(aDir, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(bDir, aDir); err != nil {
				t.Fatal(err)
			}
			measureSnapshotMutation(t, b, operation, "new", 0)
			// wsdirwatch reports a watched directory rename via failed, not
			// changed(config.json). Release that withheld event explicitly.
			failed()
			checkSnapshotValue(t, a, "new")
			raw, err := os.ReadFile(filepath.Join(moved, "config.json"))
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != string(original) {
				t.Errorf("moved A config changed: %s", raw)
			}
		})
	}
}

func cachedSnapshotCandidate(t *testing.T, path string) configCandidate {
	t.Helper()
	snapshots.Lock()
	defer snapshots.Unlock()
	c := configCandidateLocked(filepath.Dir(path), path)
	if c.snapshot == nil {
		t.Fatalf("missing cached snapshot for %q", path)
	}
	return c
}

func parentWatchedSnapshot(t *testing.T, dir string) (string, func()) {
	t.Helper()
	events := quietSnapshotWatches(t)
	withNotifyCanonicalClock(t)
	path := filepath.Join(dir, "config.json")
	checkSnapshotValue(t, path, "")
	pinSnapshotLeases(t, dir)
	changed := events[dir]
	c := cachedSnapshotCandidate(t, path)
	if changed == nil || c.watchedID != (wsstate.FileID{}) || c.canonicalDir != dir {
		t.Fatalf("expected a parent watch for %q, got %+v", dir, c)
	}
	return path, changed
}

func TestRAMSnapshotAliasRelativeWriterBeforeParentEvent(t *testing.T) {
	for _, operation := range []string{"publish", "invalidate"} {
		t.Run(operation, func(t *testing.T) {
			dir := filepath.Join(wstestutil.CanonicalTempDir(t), ".ws-workflow")
			cwd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			relative, err := filepath.Rel(cwd, dir)
			if err != nil {
				if runtime.GOOS == "windows" && !strings.EqualFold(filepath.VolumeName(cwd), filepath.VolumeName(dir)) {
					t.Skipf("cannot address temp directory relative to cwd across volumes: %v", err)
				}
				t.Fatal(err)
			}
			reader, _ := parentWatchedSnapshot(t, dir)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			// Seed a direct watch under the relative key. Its leased absolute
			// name must still select the zero-ID reader before parent delivery.
			writer := filepath.Join(relative, "config.json")
			checkSnapshotValue(t, writer, "")
			pinSnapshotLeases(t, relative, dir)
			direct := cachedSnapshotCandidate(t, writer)
			hint := canonicalNotifyKey(relative)
			if filepath.IsAbs(relative) || direct.watchedID == (wsstate.FileID{}) ||
				direct.canonicalDir != dir || !configWatchNameEqual(hint, dir) {
				t.Fatalf("relative writer %q with hint %q did not acquire direct watch: %+v", writer, hint, direct)
			}
			mutateSnapshot(t, writer, operation, "new")
			checkSnapshotValue(t, reader, "new")
		})
	}
}

// Give an unadmitted writer spelling the live directory's identity without
// requiring symlink privileges. Reader stats still use their original paths.
func aliasWriterProbe(writerDir, dir string) configPathProbe {
	p := nativeConfigPathProbe()
	p.statPath = func(path string) (wsstate.FileStamp, error) {
		if path == writerDir {
			path = dir
		}
		return wsstate.StatPath(path)
	}
	return p
}

func TestRAMSnapshotAliasWindowsDottedIBeforeParentEvent(t *testing.T) {
	for _, operation := range []string{"publish", "invalidate"} {
		t.Run(operation, func(t *testing.T) {
			parent := wstestutil.CanonicalTempDir(t)
			dir := filepath.Join(parent, "İ")
			reader, _ := parentWatchedSnapshot(t, dir)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			// Only the lowercase hint can select this zero-ID reader.
			writerDir := filepath.Join(parent, "i")
			writer := filepath.Join(writerDir, "config.json")
			p := aliasWriterProbe(writerDir, dir)
			p.goos = "windows"
			probed := false
			stat := p.statPath
			p.statPath = func(path string) (wsstate.FileStamp, error) {
				if path == dir {
					probed = true
				}
				return stat(path)
			}
			var publication configPublication
			if operation == "publish" {
				publication = p.capture(writer)
				m, ok := publication[reader]
				if !ok || !probed || m.uncertain || m.target == (wsstate.FileID{}) ||
					m.writer.hint != strings.ToLower(dir) || strings.EqualFold(dir, m.writer.hint) {
					t.Fatalf("missing verified dotted-I capture with lowercase hint: %+v", m)
				}
			}
			raw := writeSnapshotFixture(t, reader, "new")
			if operation == "invalidate" {
				raw = nil
			}
			probed = false
			p.publish(writer, raw, publication)
			if !probed {
				t.Fatal("zero-ID reader skipped before parent callback")
			}
			checkSnapshotValue(t, reader, "new")
		})
	}
}

func TestRAMSnapshotAliasStalePublicationAfterInvalidate(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	path := filepath.Join(dir, "config.json")
	quietSnapshotWatches(t)
	writeSnapshotFixture(t, path, "old")
	checkSnapshotValue(t, path, "old")
	pinSnapshotLeases(t, dir)
	// Keep the reader out of both writer lookups so the writer's own
	// snapshot guard cannot mask a missing alias pointer check.
	writerDir := filepath.Join(dir, "alternate")
	writer := filepath.Join(writerDir, "config.json")
	probe := aliasWriterProbe(writerDir, dir)
	publication := probe.capture(writer)
	before := publication[path]
	if before.uncertain || before.target == (wsstate.FileID{}) || before.target != before.watchedID {
		t.Fatalf("expected verified capture: %+v", before)
	}
	raw := writeSnapshotFixture(t, path, "writer")
	writeSnapshotFixture(t, path, "external")
	InvalidatePath(path)

	replacement := cachedSnapshotCandidate(t, path)
	if replacement.snapshot == before.snapshot || replacement.snapshot.cfg.Overrides["x"] != "external" {
		t.Fatal("invalidation did not replace the old snapshot with the external write")
	}
	// Isolate the file pointer. Even the directory watch and its revision
	// must be identical, and no event will rescue an incorrect publication.
	want := before.configCandidate
	want.snapshot = replacement.snapshot
	if replacement != want {
		t.Fatalf("invalidation changed directory state: got %+v, want %+v", replacement, want)
	}
	probe.publish(writer, raw, publication)
	if got := cachedSnapshotCandidate(t, path).snapshot.cfg.Overrides["x"]; got != "external" {
		t.Fatalf("stale publication replaced cached external data with %q", got)
	}
	checkSnapshotValue(t, path, "external")
}

func TestRAMSnapshotAliasMissingDirectoryBecomesSymlink(t *testing.T) {
	dir := filepath.Join(wstestutil.CanonicalTempDir(t), ".ws-workflow")
	target := wstestutil.CanonicalTempDir(t)
	writeSnapshotFixture(t, filepath.Join(target, "config.json"), "target")
	reader, changed := parentWatchedSnapshot(t, dir)
	if err := os.Symlink(target, dir); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	changed()
	checkSnapshotValue(t, reader, "target")
}

func TestRAMSnapshotAliasAfterDirectIdentityRecovery(t *testing.T) {
	for _, operation := range []string{"publish", "invalidate"} {
		t.Run(operation, func(t *testing.T) {
			quietSnapshotWatches(t)
			parent := wstestutil.CanonicalTempDir(t)
			dir := filepath.Join(parent, "reader")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			reader := filepath.Join(dir, "config.json")
			writeSnapshotFixture(t, reader, "old")
			checkSnapshotValue(t, reader, "old")
			oldID := cachedSnapshotCandidate(t, reader).watchedID
			// Retain the old directory so its inode cannot be reused.
			if err := os.Rename(dir, filepath.Join(parent, "retained")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			writeSnapshotFixture(t, reader, "recovered")
			newID := nativeConfigPathProbe().directoryID(dir)
			if oldID == (wsstate.FileID{}) || newID == (wsstate.FileID{}) || oldID == newID {
				t.Fatal("fixture requires distinct nonzero directory identities")
			}
			InvalidatePath(reader)
			checkSnapshotValue(t, reader, "recovered")
			c := cachedSnapshotCandidate(t, reader)
			if !c.healthy || c.directory.rearm.Load() {
				t.Fatal("direct reader did not recover a healthy watch")
			}
			pinSnapshotLeases(t, dir)
			writerDir := filepath.Join(parent, "distinct-alias")
			writer := filepath.Join(writerDir, "config.json")
			p := aliasWriterProbe(writerDir, dir)
			if p.directoryID(writerDir) != newID {
				t.Fatal("alias probe does not match replacement identity")
			}
			var publication configPublication
			if operation == "publish" {
				publication = p.capture(writer)
			}
			raw := writeSnapshotFixture(t, reader, "updated")
			if operation == "invalidate" {
				raw = nil
			}
			p.publish(writer, raw, publication)
			checkSnapshotValue(t, reader, "updated")
		})
	}
}
