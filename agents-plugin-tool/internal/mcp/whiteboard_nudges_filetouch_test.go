package mcp

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func ageNudgeKeyDir(t *testing.T, n *WhiteboardNudges, key string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{n.dirs().partPath(key, partKey), n.dirs().keyDir(key)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func ageNudgeRoots(t *testing.T, n *WhiteboardNudges) {
	t.Helper()
	d := n.dirs()
	for _, dir := range []string{d.sessions, d.legacy} {
		if _, err := os.Stat(dir); err == nil {
			backdateMtime(t, dir, time.Hour)
		}
	}
}

func wsstateOpDelta(before, after map[string]int64, op string) int64 {
	return after["file_io_"+op] - before["file_io_"+op]
}

// A warm recovery pass over unchanged split keys touches no key file and runs
// no directory listings: keyStoreMods stats only the two roots, and session
// lineage serves top-level eligible leads from RAM/DB.
func TestWhiteboardNudgeWarmSplitPassZeroStatsZeroReads(t *testing.T) {
	n, target, _ := nudgeCacheFixture(t)
	t.Cleanup(n.Close)
	const extra = 60
	for i := 0; i < extra; i++ {
		key := fmt.Sprintf("split-nudge-%03d", i)
		nudgeWriteJSON(t, n.dirs().partPath(key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root})
		ageNudgeKeyDir(t, n, key)
	}
	ageNudgeKeyDir(t, n, target.key)
	ageNudgeRoots(t, n)

	var readHook int
	n.read = func(p string, value func() any) ([]byte, any, error) { readHook++; return readRecordFile(p, value) }
	want := map[nudgeTarget]time.Time{target: {}}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("cold: got %v, want %v", got, want)
	}
	if readHook != extra+1 || len(n.known) != 1 {
		t.Fatalf("cold: reads=%d known=%d, want reads=%d known=1", readHook, len(n.known), extra+1)
	}

	readHook = 0
	before := wsstate.FileIOCounters()
	got := n.discover()
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("warm: got %v, want %v", got, want)
	}
	stats, reads, dirs := wsstateOpDelta(before, after, "stat"), wsstateOpDelta(before, after, "read_file"), wsstateOpDelta(before, after, "read_dir")
	t.Logf("warm pass over %d split keys: stat=%d (before %d) read_file=%d hook_reads=%d read_dir=%d", extra+1, stats, extra+1, reads, readHook, dirs)
	if stats != 2 || reads != 0 || dirs != 0 || readHook != 0 {
		t.Fatalf("warm pass: stat=%d read_file=%d read_dir=%d hook_reads=%d, want 2, 0, 0, 0", stats, reads, dirs, readHook)
	}

	// Incremental add reads only the new key; incremental remove drops it with 0 reads.
	fresh := nudgeTarget{"split-nudge-fresh", target.root}
	nudgeWriteJSON(t, n.dirs().partPath(fresh.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	readHook = 0
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}, fresh: {}}) {
		t.Fatalf("new key: got %v", got)
	}
	if readHook != 1 || len(n.known) != 2 {
		t.Fatalf("incremental add: reads=%d known=%d, want 1 and 2", readHook, len(n.known))
	}
	if err := os.RemoveAll(n.dirs().keyDir(fresh.key)); err != nil {
		t.Fatal(err)
	}
	readHook = 0
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("removed key still discovered: %v", got)
	}
	if _, ok := n.known[fresh.key]; ok || len(n.known) != 1 || readHook != 0 {
		t.Fatalf("incremental remove: known=%v reads=%d", n.known, readHook)
	}

	// Layout changes: split added over legacy takes precedence, and split
	// removal falls back to legacy. Each legacy resolution attempts the
	// split file first, then reads the legacy file.
	layout := nudgeTarget{"split-layout-lead", target.root}
	nudgeWriteJSON(t, n.dirs().legacyPath(layout.key), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	readHook = 0
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}, layout: {}}) || readHook != 2 {
		t.Fatalf("legacy layout add: got=%v reads=%d", got, readHook)
	}
	nudgeWriteJSON(t, n.dirs().partPath(layout.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root})
	readHook = 0
	if got := n.discover(); !reflect.DeepEqual(got, want) || readHook != 1 {
		t.Fatalf("split shadow over legacy: got=%v reads=%d", got, readHook)
	}
	if _, ok := n.known[layout.key]; ok {
		t.Fatalf("shadowed delegate remained in known: %v", n.known)
	}
	if err := os.RemoveAll(n.dirs().keyDir(layout.key)); err != nil {
		t.Fatal(err)
	}
	readHook = 0
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}, layout: {}}) || readHook != 2 {
		t.Fatalf("split removal with legacy retained: got=%v reads=%d", got, readHook)
	}
}

// editNudgeKeyInPlace changes the lead record's scope without changing its
// size or the key directory's stamp, as only a foreign in-place writer would.
func editNudgeKeyInPlace(t *testing.T, n *WhiteboardNudges, key, path string) {
	t.Helper()
	dirInfo, err := os.Stat(n.dirs().keyDir(key))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), `"lead"`, `"xxxx"`, 1)
	if len(edited) != len(raw) {
		t.Fatal("fixture edit changed size")
	}
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(n.dirs().keyDir(key), dirInfo.ModTime(), dirInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
}

// Discovery gates only on root directory stamps (keyStoreMods): an in-place
// edit that leaves the root stamp untouched is ignored by warm discovery,
// while standalone pokes and final delivery authority read the file afresh.
func TestWhiteboardNudgeListedStampBoundedInPlaceEdit(t *testing.T) {
	n, target, path := nudgeCacheFixture(t)
	t.Cleanup(n.Close)
	ageNudgeKeyDir(t, n, target.key)
	ageNudgeRoots(t, n)
	want := map[nudgeTarget]time.Time{target: {}}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("cold: %v", got)
	}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("warm: %v", got)
	}
	var readHook int
	n.read = func(p string, value func() any) ([]byte, any, error) { readHook++; return readRecordFile(p, value) }
	editNudgeKeyInPlace(t, n, target.key, path)
	before := wsstate.FileIOCounters()
	got := n.discover()
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("warm discovery unexpectedly re-read in-place edit: %v", got)
	}
	if readHook != 0 || wsstateOpDelta(before, after, "read_dir") != 0 || wsstateOpDelta(before, after, "read_file") != 0 || wsstateOpDelta(before, after, "stat") != 2 {
		t.Fatalf("warm pass counters: hook=%d stat=%d read_dir=%d read_file=%d", readHook, wsstateOpDelta(before, after, "stat"), wsstateOpDelta(before, after, "read_dir"), wsstateOpDelta(before, after, "read_file"))
	}
	if n.discoverTarget(target) {
		t.Fatal("standalone poke failed to catch in-place edit")
	}
	if readHook != 0 {
		t.Fatalf("standalone poke invoked bulk lineage n.read %d times", readHook)
	}
	if _, ok := n.known[target.key]; ok {
		t.Fatalf("invalidated key remained in known: %v", n.known)
	}
	if _, ok := n.identity(target); ok {
		t.Fatal("final authority accepted in-place edited non-lead")
	}
}

// A standalone poke always reads the key file afresh, so it sees an in-place
// edit at once.
func TestWhiteboardNudgePokeStatsPastListedStamp(t *testing.T) {
	t.Parallel()

	n, target, path := nudgeCacheFixture(t)
	t.Cleanup(n.Close)
	ageNudgeKeyDir(t, n, target.key)
	ageNudgeRoots(t, n)
	n.discover()
	n.discover()
	editNudgeKeyInPlace(t, n, target.key, path)
	if n.discoverTarget(target) {
		t.Fatal("poked in-place edit still discovered as lead")
	}
	if _, ok := n.identity(target); ok {
		t.Fatal("final authority accepted in-place edited non-lead")
	}
}
