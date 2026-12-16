package wsconfig

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep canonical watches healthy but deliver events only at explicit test
// boundaries. The real writer's NotifyChanged must never refresh the reader.
func quietSnapshotWatches(t *testing.T) map[string]func(string) {
	t.Helper()
	cache := wstestutil.CanonicalTempDir(t)
	t.Setenv(wsstate.EnvCacheHome, cache)
	t.Cleanup(RegisterInProcessNotify(filepath.Join(cache, "dashboard"), nil))

	CloseWatchers()
	original := startConfigWatch
	t.Cleanup(func() { CloseWatchers(); startConfigWatch = original })
	events := make(map[string]func(string))
	startConfigWatch = func(dir string, changed func(string), _ func()) (func(), error) {
		events[dir] = changed
		return func() { delete(events, dir) }, nil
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

func mutateSnapshot(t *testing.T, path, operation string) {
	t.Helper()
	switch operation {
	case "publish":
		_, err := updateConfigFile(path, func(cfg *Config) error {
			cfg.Overrides["x"] = "new"
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	case "invalidate":
		writeSnapshotFixture(t, path, "new")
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

				mutateSnapshot(t, writer, operation)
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
				events[dir]("config.json")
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
				mutateSnapshot(t, writer, operation)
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
