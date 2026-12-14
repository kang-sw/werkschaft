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

// nudgeSiteOps counts wsstate-counted operations whose call site is in
// whiteboard_nudges.go, between two FileIOCounters snapshots.
func nudgeSiteOps(before, after map[string]int64, op string) int64 {
	var total int64
	for k, v := range after {
		if strings.Contains(k, "mcp/whiteboard_nudges.go:") && strings.HasSuffix(k, ":"+op) {
			total += v - before[k]
		}
	}
	return total
}

func ageNudgeKeyDir(t *testing.T, n *WhiteboardNudges, key string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{n.dirs().partPath(key, partKey), n.dirs().keyDir(key)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
}

// A warm recovery pass over unchanged split keys touches no key file: before,
// one stat per split key per pass (the profile's metadata-stat cost); now the
// listing's directory stamp decides and only the two directory listings remain.
func TestWhiteboardNudgeWarmSplitPassZeroStatsZeroReads(t *testing.T) {
	n, target, path := nudgeCacheFixture(t)
	const extra = 60
	for i := 0; i < extra; i++ {
		key := fmt.Sprintf("split-nudge-%03d", i)
		nudgeWriteJSON(t, n.dirs().partPath(key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root})
		ageNudgeKeyDir(t, n, key)
	}
	ageNudgeKeyDir(t, n, target.key)
	var readHook int
	n.read = func(p string, value func() any) ([]byte, any, error) { readHook++; return readRecordFile(p, value) }
	want := map[nudgeTarget]time.Time{target: {}}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("cold: got %v, want %v", got, want)
	}
	if readHook != extra+1 || len(n.identities) != extra+1 {
		t.Fatalf("cold: reads=%d cached=%d, want %d", readHook, len(n.identities), extra+1)
	}
	readHook = 0
	before := wsstate.FileIOCounters()
	got := n.discover()
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("warm: got %v, want %v", got, want)
	}
	stats, reads, dirs := nudgeSiteOps(before, after, "stat"), nudgeSiteOps(before, after, "read_file"), nudgeSiteOps(before, after, "read_dir")
	t.Logf("warm pass over %d split keys: stat=%d (before %d) read_file=%d hook_reads=%d read_dir=%d", extra+1, stats, extra+1, reads, readHook, dirs)
	if stats != 0 || reads != 0 || readHook != 0 {
		t.Fatalf("warm pass: stat=%d read_file=%d reads=%d, want all 0", stats, reads, readHook)
	}
	if dirs != 2 {
		t.Fatalf("warm pass listed %d directories, want the two roots", dirs)
	}

	// Atomic replacement moves the directory stamp: the new identity is read.
	tmp := path + ".new"
	nudgeWriteJSON(t, tmp, sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root})
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	if got := n.discover(); len(got) != 0 {
		t.Fatalf("replaced lead still discovered: %v", got)
	}
	if n.known[target.key].Scope != string(roleDelegate) {
		t.Fatalf("replacement not read: %+v", n.known[target.key])
	}

	// A new split key is read; a removed one is dropped.
	fresh := nudgeTarget{"split-nudge-fresh", target.root}
	nudgeWriteJSON(t, n.dirs().partPath(fresh.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{fresh: {}}) {
		t.Fatalf("new key: got %v", got)
	}
	if err := os.RemoveAll(n.dirs().keyDir(fresh.key)); err != nil {
		t.Fatal(err)
	}
	if got := n.discover(); len(got) != 0 {
		t.Fatalf("removed key still discovered: %v", got)
	}
	if _, ok := n.known[fresh.key]; ok {
		t.Fatal("removed key kept in collision evidence")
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

// The listing stamp cannot see an in-place edit that leaves the directory
// alone (no in-tree writer does this): a pass re-checks it once the bound lapses.
func TestWhiteboardNudgeListedStampBoundedInPlaceEdit(t *testing.T) {
	t.Parallel()

	n, target, path := nudgeCacheFixture(t)
	ageNudgeKeyDir(t, n, target.key)
	want := map[nudgeTarget]time.Time{target: {}}
	n.discover()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("warm: %v", got)
	}
	editNudgeKeyInPlace(t, n, target.key, path)
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("within the bound the listing stamp is trusted: %v", got)
	}
	id := n.identities[target.key]
	id.verified = time.Now().Add(-2 * nudgeFullValidateInterval)
	n.identities[target.key] = id
	if got := n.discover(); len(got) != 0 || n.known[target.key].Scope != "xxxx" {
		t.Fatalf("lapsed bound: got %v known=%+v, want the edit seen", got, n.known[target.key])
	}
}

// A poke always stats the key file, so it sees an in-place edit at once.
func TestWhiteboardNudgePokeStatsPastListedStamp(t *testing.T) {
	t.Parallel()

	n, target, path := nudgeCacheFixture(t)
	ageNudgeKeyDir(t, n, target.key)
	n.discover()
	n.discover()
	editNudgeKeyInPlace(t, n, target.key, path)
	if n.discoverTarget(target) {
		t.Fatal("poked in-place edit still discovered as lead")
	}
}
