package mcp

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func nudgeCacheFixture(t *testing.T) (*WhiteboardNudges, nudgeTarget, string) {
	t.Helper()
	n := NewWhiteboardNudges(filepath.Join(t.TempDir(), "dashboard"), nil, io.Discard)
	target := nudgeTarget{"cache-nudge-lead", t.TempDir()}
	path := n.dirs().partPath(target.key, partKey)
	nudgeWriteJSON(t, path, sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	if err := os.Chtimes(path, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(whiteboardFolder(target.root, target.key).Dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(whiteboardFolder(target.root, target.key).Dir, "meta.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	return n, target, path
}

func TestWhiteboardNudgeCacheMetadataAndAuthority(t *testing.T) {
	n, target, path := nudgeCacheFixture(t)
	t.Cleanup(n.Close)
	ageNudgeKeyDir(t, n, target.key)
	ageNudgeRoots(t, n)

	var reads int
	n.read = func(p string, value func() any) ([]byte, any, error) { reads++; return readRecordFile(p, value) }
	want := map[nudgeTarget]time.Time{target: {}}
	check := func(label string, expected map[nudgeTarget]time.Time) {
		t.Helper()
		if got := n.discover(); !reflect.DeepEqual(got, expected) {
			t.Fatalf("%s: got %v, want %v", label, got, expected)
		}
	}

	check("cold", want)
	if reads != 1 || len(n.known) != 1 {
		t.Fatalf("cold: reads=%d known=%d", reads, len(n.known))
	}

	before := wsstate.FileIOCounters()
	check("warm", want)
	after := wsstate.FileIOCounters()
	if reads != 1 || after["file_io_stat"]-before["file_io_stat"] != 2 || after["file_io_read_dir"]-before["file_io_read_dir"] != 0 || after["file_io_read_file"]-before["file_io_read_file"] != 0 {
		t.Fatalf("warm: reads=%d stat=%d read_dir=%d read_file=%d", reads, after["file_io_stat"]-before["file_io_stat"], after["file_io_read_dir"]-before["file_io_read_dir"], after["file_io_read_file"]-before["file_io_read_file"])
	}

	// Same-size in-place edit leaves sessions/ root stamp unchanged: discovery
	// ignores it without re-reading, while standalone poke and final authority
	// read key.json afresh and reject it at once.
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	oldInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := []byte(strings.Replace(string(original), `"lead"`, `"xxxx"`, 1))
	if len(changed) != len(original) {
		t.Fatal("in-place fixture changed size")
	}
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, oldInfo.ModTime().Add(time.Second), oldInfo.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	beforeReads := reads
	before = wsstate.FileIOCounters()
	check("warm ignores in-place edit", want)
	after = wsstate.FileIOCounters()
	if reads != beforeReads || after["file_io_read_dir"]-before["file_io_read_dir"] != 0 || after["file_io_read_file"]-before["file_io_read_file"] != 0 {
		t.Fatalf("warm in-place edit triggered reads=%d read_dir=%d read_file=%d", reads-beforeReads, after["file_io_read_dir"]-before["file_io_read_dir"], after["file_io_read_file"]-before["file_io_read_file"])
	}
	if n.discoverTarget(target) {
		t.Fatal("standalone poke accepted in-place edited non-lead")
	}
	if reads != beforeReads {
		t.Fatalf("standalone poke invoked bulk lineage n.read: %d -> %d", beforeReads, reads)
	}
	if _, ok := n.identity(target); ok {
		t.Fatal("final authority accepted in-place edited non-lead")
	}

	// Restore lead and replace by equal-size, equal-mtime rename inside
	// sessions/<key>/. Because sessions/ root stamp is unchanged, warm
	// discovery on a fresh instance reading the restored file skips per-key
	// reads, while standalone poke and final authority catch the replacement.
	nudgeWriteJSON(t, path, sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	ageNudgeKeyDir(t, n, target.key)
	ageNudgeRoots(t, n)

	n2 := NewWhiteboardNudges(n.dir, nil, io.Discard)
	t.Cleanup(n2.Close)
	var reads2 int
	n2.read = func(p string, value func() any) ([]byte, any, error) { reads2++; return readRecordFile(p, value) }
	// Discard stale lineage DB from the first instance so n2 reads the restored key.json.
	if err := discardLineageDB(lineageDBPath(n2.dirs()), nil); err != nil {
		t.Fatal(err)
	}
	if got := n2.discover(); !reflect.DeepEqual(got, want) || reads2 != 1 {
		t.Fatalf("restored cold: got=%v reads=%d", got, reads2)
	}
	beforeStat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tmp := path + ".replacement"
	if err := os.WriteFile(tmp, []byte(strings.Replace(string(data), `"lead"`, `"xxxx"`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, beforeStat.ModTime(), beforeStat.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	if got := n2.discover(); !reflect.DeepEqual(got, want) || reads2 != 1 {
		t.Fatalf("warm rename inside key dir: got=%v reads=%d", got, reads2)
	}
	if n2.discoverTarget(target) {
		t.Fatal("standalone poke accepted equal-size rename replacement")
	}
	if reads2 != 1 {
		t.Fatalf("standalone poke invoked bulk lineage n.read: reads=%d", reads2)
	}
	if _, ok := n2.identity(target); ok {
		t.Fatal("final authority accepted equal-size rename replacement")
	}
}

func nilMap() map[nudgeTarget]time.Time { return map[nudgeTarget]time.Time{} }

func TestWhiteboardNudgeCacheFallbackErrorsAndRaces(t *testing.T) {
	n, target, path := nudgeCacheFixture(t)
	t.Cleanup(n.Close)
	ageNudgeRoots(t, n)

	want := map[nudgeTarget]time.Time{target: {}}
	check := func(label string, expected map[nudgeTarget]time.Time) {
		t.Helper()
		if got := n.discover(); !reflect.DeepEqual(got, expected) {
			t.Fatalf("%s: got %v, want %v", label, got, expected)
		}
	}

	// Transient read failure marks the key pending; restoring n.read recovers
	// without requiring a root stamp move or directory re-listing.
	n.read = func(string, func() any) ([]byte, any, error) { return nil, nil, errors.New("transient read") }
	check("transient read error", nilMap())
	if len(n.known) != 0 {
		t.Fatalf("transient error left known=%v", n.known)
	}
	n.read = nil
	before := wsstate.FileIOCounters()
	check("transient read recovery", want)
	after := wsstate.FileIOCounters()
	if after["file_io_read_dir"]-before["file_io_read_dir"] != 0 {
		t.Fatalf("pending retry re-listed directories: read_dir=%d", after["file_io_read_dir"]-before["file_io_read_dir"])
	}

	// Pending key directory (claim in progress, key.json absent yet) is picked
	// up once key.json lands, without moving sessions/ root stamp.
	pendingTarget := nudgeTarget{"pending-claim-lead", target.root}
	if err := os.MkdirAll(n.dirs().keyDir(pendingTarget.key), 0700); err != nil {
		t.Fatal(err)
	}
	// Backdate with a distinct age so root stamp moves cleanly and stays non-racy.
	backdateMtime(t, n.dirs().sessions, 30*time.Minute)
	check("pending empty key dir", want)
	nudgeWriteJSON(t, n.dirs().partPath(pendingTarget.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	before = wsstate.FileIOCounters()
	check("pending claim landed", map[nudgeTarget]time.Time{target: {}, pendingTarget: {}})
	after = wsstate.FileIOCounters()
	if after["file_io_read_dir"]-before["file_io_read_dir"] != 0 {
		t.Fatalf("landed pending key triggered re-listing: read_dir=%d", after["file_io_read_dir"]-before["file_io_read_dir"])
	}
	if err := os.RemoveAll(n.dirs().keyDir(pendingTarget.key)); err != nil {
		t.Fatal(err)
	}
	check("pending claim removed", want)

	// Corrupt split key.json is treated as pending/ineligible and recovers when repaired.
	corruptTarget := nudgeTarget{"corrupt-nudge-lead", target.root}
	corruptPath := n.dirs().partPath(corruptTarget.key, partKey)
	if err := os.MkdirAll(filepath.Dir(corruptPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corruptPath, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	backdateMtime(t, n.dirs().sessions, 20*time.Minute)
	check("corrupt split key", want)
	if _, ok := n.known[corruptTarget.key]; ok {
		t.Fatalf("corrupt split key entered known: %v", n.known)
	}
	nudgeWriteJSON(t, corruptPath, sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	check("repaired corrupt split key", map[nudgeTarget]time.Time{target: {}, corruptTarget: {}})
	if err := os.RemoveAll(n.dirs().keyDir(corruptTarget.key)); err != nil {
		t.Fatal(err)
	}

	// Layout transitions: split removal -> legacy fallback; unsupported split
	// shadows legacy; split removal with legacy retained -> legacy restored.
	if err := os.RemoveAll(n.dirs().keyDir(target.key)); err != nil {
		t.Fatal(err)
	}
	legacy := n.dirs().legacyPath(target.key)
	nudgeWriteJSON(t, legacy, sessionRecord{sessionKeyRecord: sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root}, Whiteboard: &wswhiteboard.State{}})
	check("legacy fallback", want)

	nudgeWriteJSON(t, path, sessionKeyRecord{SchemaVersion: 999, Scope: string(roleLead), Root: target.root})
	check("unsupported split shadows legacy", nilMap())

	if err := os.RemoveAll(n.dirs().keyDir(target.key)); err != nil {
		t.Fatal(err)
	}
	check("split removal with legacy retained", want)

	if err := os.Remove(legacy); err != nil {
		t.Fatal(err)
	}
	check("deleted legacy", nilMap())
	if len(n.known) != 0 {
		t.Fatalf("deleted key retained in known: %v", n.known)
	}

	// Corrupt legacy file stays ineligible and out of n.known.
	corruptLegacy := n.dirs().legacyPath("corrupt-legacy-lead")
	if err := os.MkdirAll(filepath.Dir(corruptLegacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corruptLegacy, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	check("corrupt legacy", nilMap())
	if len(n.known) != 0 {
		t.Fatalf("corrupt legacy entered known: %v", n.known)
	}
}

func TestWhiteboardNudgeCacheCollisionIntroducedAndRemoved(t *testing.T) {
	t.Parallel()

	// Exercise the association gate with a synthetic colliding association:
	// finding a real four-word hash collision is not a deterministic fixture.
	target := nudgeTarget{"collision-lead", t.TempDir()}
	id := wsmailbox.ReplyID(target.key)
	for _, count := range []int{1, 2, 1} {
		out := map[nudgeTarget]time.Time{target: {}}
		nudgeSuppressCollisions(out, map[string]int{id: count})
		if (len(out) == 1) != (count == 1) {
			t.Fatalf("association count %d: %v", count, out)
		}
	}

	synthReply := func(k string) string {
		if strings.HasPrefix(k, "collide-") {
			return "shared-reply"
		}
		return k
	}
	known := map[string]nudgeKeyIdentity{
		"collide-a":        {Root: target.root, Scope: string(roleLead)},
		"collide-delegate": {Root: target.root, Scope: string(roleDelegate)},
		"collide-child":    {Root: target.root, Scope: string(roleLead), Parent: "collide-a"},
	}
	if !nudgeIdentityUnique("collide-a", known, synthReply) {
		t.Fatal("non-lead or child key falsely collided with parentless lead")
	}
	if counts := nudgeAssociationCounts(known, synthReply); counts["shared-reply"] != 1 {
		t.Fatalf("counts=%v, want shared-reply=1", counts)
	}
	known["collide-b"] = nudgeKeyIdentity{Root: target.root, Scope: string(roleLead)}
	if nudgeIdentityUnique("collide-a", known, synthReply) {
		t.Fatal("colliding parentless lead not detected")
	}
	if counts := nudgeAssociationCounts(known, synthReply); counts["shared-reply"] != 2 {
		t.Fatalf("counts=%v, want shared-reply=2", counts)
	}
	delete(known, "collide-b")
	if !nudgeIdentityUnique("collide-a", known, synthReply) {
		t.Fatal("lead uniqueness not restored after removing colliding sibling")
	}
}

func TestWhiteboardNudgeCacheScopeRootAndParentChanges(t *testing.T) {
	t.Parallel()

	n, target, path := nudgeCacheFixture(t)
	t.Cleanup(n.Close)
	ageNudgeRoots(t, n)

	want := map[nudgeTarget]time.Time{target: {}}
	if got := n.discover(); !reflect.DeepEqual(got, want) || len(n.known) != 1 {
		t.Fatalf("cold: got=%v known=%v", got, n.known)
	}

	// Non-eligible top-level/invalid identities are excluded from both discover() and n.known.
	invalidKeys := map[string]sessionKeyRecord{
		"invalid-delegate": {SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root},
		"invalid-parented": {SchemaVersion: 2, Scope: string(roleLead), Root: target.root, Parent: "other"},
		"invalid-relroot":  {SchemaVersion: 2, Scope: string(roleLead), Root: "relative"},
		"invalid-version":  {SchemaVersion: 999, Scope: string(roleLead), Root: target.root},
	}
	for key, rec := range invalidKeys {
		nudgeWriteJSON(t, n.dirs().partPath(key, partKey), rec)
	}
	if got := n.discover(); !reflect.DeepEqual(got, want) || len(n.known) != 1 {
		t.Fatalf("invalid identities leaked: got=%v known=%v", got, n.known)
	}

	// In-place Scope/Parent/Root mutations without a root stamp change are
	// ignored by warm discovery, but caught by standalone poke and final authority.
	ageNudgeRoots(t, n)
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("warm settle: got=%v", got)
	}
	for _, rec := range []sessionKeyRecord{
		{SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root},
		{SchemaVersion: 2, Scope: string(roleLead), Root: target.root, Parent: "other"},
		{SchemaVersion: 2, Scope: string(roleLead), Root: "relative"},
	} {
		nudgeWriteJSON(t, path, rec)
		if got := n.discover(); !reflect.DeepEqual(got, want) {
			t.Fatalf("warm discovery re-read in-place mutation %+v: got=%v", rec, got)
		}
		if n.discoverTarget(target) {
			t.Fatalf("standalone poke accepted mutated identity %+v", rec)
		}
		if _, ok := n.identity(target); ok {
			t.Fatalf("final authority accepted mutated identity %+v", rec)
		}
	}

	if err := os.RemoveAll(n.dirs().keyDir(target.key)); err != nil {
		t.Fatal(err)
	}
	if got := n.discover(); len(got) != 0 || len(n.known) != 0 {
		t.Fatalf("removed identity retained: got=%v known=%v", got, n.known)
	}
}

func TestWhiteboardNudgeDiscoveryMissingRootsAndCacheRootNoDB(t *testing.T) {
	// Absent cache root: neither cache dir, key roots, nor session-lineage.db created.
	absentCache := NewWhiteboardNudges(filepath.Join(t.TempDir(), "absent-cache", "dashboard"), nil, io.Discard)
	t.Cleanup(absentCache.Close)
	if got := absentCache.discover(); len(got) != 0 || len(absentCache.known) != 0 {
		t.Fatalf("absent cache discovery: got=%v known=%v", got, absentCache.known)
	}
	if _, err := os.Stat(absentCache.cache); !os.IsNotExist(err) {
		t.Fatalf("discovery created absent cache root: %v", err)
	}
	if _, err := os.Stat(lineageDBPath(absentCache.dirs())); !os.IsNotExist(err) {
		t.Fatalf("discovery created lineage DB under absent cache: %v", err)
	}

	// Present cache root with both sessions/ and keys/ absent: no directories or
	// session-lineage.db created across repeated passes.
	presentCache := filepath.Join(t.TempDir(), "present-cache")
	if err := os.MkdirAll(filepath.Join(presentCache, "dashboard"), 0o700); err != nil {
		t.Fatal(err)
	}
	n := NewWhiteboardNudges(filepath.Join(presentCache, "dashboard"), nil, io.Discard)
	t.Cleanup(n.Close)
	for pass := range 2 {
		if got := n.discover(); len(got) != 0 || len(n.known) != 0 {
			t.Fatalf("pass %d both-roots-absent: got=%v known=%v", pass, got, n.known)
		}
	}
	for _, p := range []string{n.dirs().sessions, n.dirs().legacy, lineageDBPath(n.dirs())} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("discovery created %s when both roots absent: %v", p, err)
		}
	}

	// Legacy-only with missing sessions/: discovers eligible legacy leads without
	// creating sessions/, and warm passes run with 2 root stats and 0 listings/reads.
	root := t.TempDir()
	lead := nudgeTarget{"legacy-only-lead", root}
	nudgeWriteJSON(t, n.dirs().legacyPath(lead.key), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: root})
	nudgeWriteJSON(t, n.dirs().legacyPath("legacy-only-delegate"), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: root})
	ageNudgeRoots(t, n)

	want := map[nudgeTarget]time.Time{lead: {}}
	if got := n.discover(); !reflect.DeepEqual(got, want) || len(n.known) != 1 {
		t.Fatalf("legacy-only cold: got=%v known=%v", got, n.known)
	}
	if _, err := os.Stat(n.dirs().sessions); !os.IsNotExist(err) {
		t.Fatalf("legacy-only discovery created sessions/: %v", err)
	}
	before := wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("legacy-only warm: got=%v", got)
	}
	after := wsstate.FileIOCounters()
	if after["file_io_stat"]-before["file_io_stat"] != 2 || after["file_io_read_dir"]-before["file_io_read_dir"] != 0 || after["file_io_read_file"]-before["file_io_read_file"] != 0 {
		t.Fatalf("legacy-only warm I/O: stat=%d read_dir=%d read_file=%d", after["file_io_stat"]-before["file_io_stat"], after["file_io_read_dir"]-before["file_io_read_dir"], after["file_io_read_file"]-before["file_io_read_file"])
	}

	// Removing the legacy root clears n.known and returns empty.
	if err := os.RemoveAll(n.dirs().legacy); err != nil {
		t.Fatal(err)
	}
	if got := n.discover(); len(got) != 0 || len(n.known) != 0 {
		t.Fatalf("after removing legacy root: got=%v known=%v", got, n.known)
	}
}

// Mirror the pre-cache discover loop in the benchmark, including listings,
// board existence, and association suppression.
func oldNudgeDiscoveryForBenchmark(b *testing.B, n *WhiteboardNudges) map[nudgeTarget]time.Time {
	b.Helper()
	d := n.dirs()
	keys := map[string]bool{}
	for i, dir := range []string{d.sessions, d.legacy} {
		entries, err := wsstate.ReadDir(dir)
		if err != nil {
			b.Fatal(err)
		}
		for _, e := range entries {
			key := e.Name()
			if i == 0 && !e.IsDir() || i == 1 && e.IsDir() {
				continue
			}
			if i == 1 {
				var ok bool
				key, ok = strings.CutSuffix(key, ".json")
				if !ok {
					continue
				}
			}
			if sessionKeyFilenamePattern.MatchString(key) {
				keys[key] = true
			}
		}
	}
	read := n.read
	if read == nil {
		read = readRecordFile
	}
	out := map[nudgeTarget]time.Time{}
	associations := map[string]int{}
	for key := range keys {
		r, _, err := loadRecordWith(d, key, partKey, nil, read)
		if err != nil || r.Scope != string(roleLead) || r.Parent != "" || !filepath.IsAbs(r.Root) {
			continue
		}
		associations[wsmailbox.ReplyID(key)]++
		target := nudgeTarget{key, r.Root}
		for _, name := range []string{"meta.json", "pending.json", "committed.json"} {
			if _, err := wsstate.Stat(filepath.Join(whiteboardFolder(target.root, target.key).Dir, name)); err == nil {
				out[target] = time.Time{}
				break
			}
		}
	}
	nudgeSuppressCollisions(out, associations)
	return out
}

// These are source-level wsstate operation counters, not physical disk-I/O or
// process CPU measurements.
func BenchmarkWhiteboardNudgeDiscovery3500(b *testing.B) {
	cache, root := b.TempDir(), b.TempDir()
	n := NewWhiteboardNudges(filepath.Join(cache, "dashboard"), nil, io.Discard)
	b.Cleanup(n.Close)
	d := n.dirs()
	if err := os.MkdirAll(d.sessions, 0700); err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(d.legacy, 0700); err != nil {
		b.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	keys := make([]string, 3500)
	for i := range keys {
		key := fmt.Sprintf("bench-nudge-%04d", i)
		keys[i] = key
		rec := sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: root}
		if i%9 == 0 {
			rec.Scope = string(roleLead)
		} else if i%3 == 0 {
			rec.Parent = "bench-parent"
			rec.Scope = string(roleLead)
		}
		path := d.legacyPath(key)
		if i >= 2644 {
			path = d.partPath(key, partKey)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			b.Fatal(err)
		}
		data := fmt.Appendf(nil, `{"schema_version":%d,"scope":%q,"root":%q,"parent":%q}`, rec.SchemaVersion, rec.Scope, rec.Root, rec.Parent)
		if err := os.WriteFile(path, data, 0600); err != nil {
			b.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			b.Fatal(err)
		}
	}
	for _, dir := range []string{d.sessions, d.legacy} {
		if err := os.Chtimes(dir, old, old); err != nil {
			b.Fatal(err)
		}
	}
	n.discover() // warm; exclude fixture population and first read
	before := wsstate.FileIOCounters()
	n.discover()
	after := wsstate.FileIOCounters()
	if reads := after["file_io_read_file"] - before["file_io_read_file"]; reads > 0 {
		b.Fatalf("warm content reads %d/3500, want 0", reads)
	}
	b.Run("cached-warm", func(b *testing.B) {
		b.ReportAllocs()
		before := wsstate.FileIOCounters()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			n.discover()
		}
		b.StopTimer()
		after := wsstate.FileIOCounters()
		b.ReportMetric(float64(after["file_io_read_file"]-before["file_io_read_file"])/float64(b.N), "content-reads/op")
		b.ReportMetric(float64(after["file_io_stat"]-before["file_io_stat"])/float64(b.N), "metadata-stats/op")
		b.ReportMetric(float64(after["file_io_read_dir"]-before["file_io_read_dir"])/float64(b.N), "dir-listings/op")
	})
	b.Run("old-full-reread", func(b *testing.B) {
		b.ReportAllocs()
		before := wsstate.FileIOCounters()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			oldNudgeDiscoveryForBenchmark(b, n)
		}
		b.StopTimer()
		after := wsstate.FileIOCounters()
		b.ReportMetric(float64(after["file_io_read_file"]-before["file_io_read_file"])/float64(b.N), "content-reads/op")
		b.ReportMetric(float64(after["file_io_stat"]-before["file_io_stat"])/float64(b.N), "metadata-stats/op")
		b.ReportMetric(float64(after["file_io_read_dir"]-before["file_io_read_dir"])/float64(b.N), "dir-listings/op")
	})
}

func TestWhiteboardNudgeCacheSmallWarmReads(t *testing.T) {
	// The benchmark enforces the representative 3500-key reduction; this
	// smaller fixture pins the per-key hit without OS file-cache assumptions.
	n, target, _ := nudgeCacheFixture(t)
	t.Cleanup(n.Close)
	ageNudgeRoots(t, n)

	var reads int
	n.read = func(p string, value func() any) ([]byte, any, error) { reads++; return readRecordFile(p, value) }
	n.discover()
	before := wsstate.FileIOCounters()
	n.discover()
	after := wsstate.FileIOCounters()
	if reads != 1 || len(n.known) != 1 || target.root == "" {
		t.Fatalf("warm content reads=%d known=%d", reads, len(n.known))
	}
	if after["file_io_stat"]-before["file_io_stat"] != 2 || after["file_io_read_dir"]-before["file_io_read_dir"] != 0 || after["file_io_read_file"]-before["file_io_read_file"] != 0 {
		t.Fatalf("warm I/O: stat=%d read_dir=%d read_file=%d", after["file_io_stat"]-before["file_io_stat"], after["file_io_read_dir"]-before["file_io_read_dir"], after["file_io_read_file"]-before["file_io_read_file"])
	}
}

// TestWhiteboardNudgeDiscoveryListedLegacyIdentity: a warm recovery pass over
// legacy-only and split keys runs 2 root stats and 0 listings/reads; incremental
// legacy additions, split shadows, and split removals with legacy retained read
// only the changed keys, while n.known tracks only eligible leads.
func TestWhiteboardNudgeDiscoveryListedLegacyIdentity(t *testing.T) {
	n, target, _ := nudgeCacheFixture(t)
	t.Cleanup(n.Close)
	d := n.dirs()
	const legacyKeys = 10
	old := time.Now().Add(-time.Hour)
	for i := 0; i < legacyKeys; i++ {
		path := d.legacyPath(fmt.Sprintf("legacy-nudge-%02d", i))
		nudgeWriteJSON(t, path, sessionRecord{sessionKeyRecord: sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root}})
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	ageNudgeKeyDir(t, n, target.key)
	ageNudgeRoots(t, n)

	var legacyReads, splitReads int
	n.read = func(p string, value func() any) ([]byte, any, error) {
		if strings.Contains(p, "legacy-nudge-") && filepath.Dir(p) == d.legacy {
			legacyReads++
		} else {
			splitReads++
		}
		return readRecordFile(p, value)
	}
	want := map[nudgeTarget]time.Time{target: {}}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("cold: got %v, want %v", got, want)
	}
	if len(n.known) != 1 {
		t.Fatalf("cold: known=%d, want 1 eligible lead", len(n.known))
	}
	if legacyReads != legacyKeys || splitReads != legacyKeys+1 {
		t.Fatalf("cold: legacyReads=%d splitReads=%d, want %d and %d", legacyReads, splitReads, legacyKeys, legacyKeys+1)
	}

	legacyReads, splitReads = 0, 0
	before := wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("warm: got %v, want %v", got, want)
	}
	after := wsstate.FileIOCounters()
	if legacyReads != 0 || splitReads != 0 || after["file_io_stat"]-before["file_io_stat"] != 2 || after["file_io_read_dir"]-before["file_io_read_dir"] != 0 || after["file_io_read_file"]-before["file_io_read_file"] != 0 {
		t.Fatalf("warm: legacyReads=%d splitReads=%d stat=%d read_dir=%d read_file=%d", legacyReads, splitReads, after["file_io_stat"]-before["file_io_stat"], after["file_io_read_dir"]-before["file_io_read_dir"], after["file_io_read_file"]-before["file_io_read_file"])
	}

	// Incremental legacy add tries split first, then falls back to legacy.
	addedLegacy := nudgeTarget{"legacy-nudge-new", target.root}
	nudgeWriteJSON(t, d.legacyPath(addedLegacy.key), sessionRecord{sessionKeyRecord: sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root}})
	legacyReads, splitReads = 0, 0
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}, addedLegacy: {}}) {
		t.Fatalf("added legacy: got=%v", got)
	}
	if legacyReads != 1 || splitReads != 1 || len(n.known) != 2 {
		t.Fatalf("added legacy counts: legacyReads=%d splitReads=%d known=%d", legacyReads, splitReads, len(n.known))
	}

	// Split file created for a listed legacy key shadows legacy.
	splitShadow := nudgeTarget{"legacy-nudge-01", target.root}
	nudgeWriteJSON(t, d.partPath(splitShadow.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: target.root})
	legacyReads, splitReads = 0, 0
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}, addedLegacy: {}, splitShadow: {}}) {
		t.Fatalf("split shadow: got=%v", got)
	}
	if legacyReads != 0 || splitReads != 1 || len(n.known) != 3 {
		t.Fatalf("split shadow counts: legacyReads=%d splitReads=%d known=%d", legacyReads, splitReads, len(n.known))
	}

	// Split removal with legacy retained tries split first, then falls back to the legacy delegate record.
	if err := os.RemoveAll(d.keyDir(splitShadow.key)); err != nil {
		t.Fatal(err)
	}
	legacyReads, splitReads = 0, 0
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}, addedLegacy: {}}) {
		t.Fatalf("split removal with legacy retained: got=%v", got)
	}
	if legacyReads != 1 || splitReads != 1 || len(n.known) != 2 {
		t.Fatalf("split removal counts: legacyReads=%d splitReads=%d known=%d", legacyReads, splitReads, len(n.known))
	}
	if _, ok := n.known[splitShadow.key]; ok {
		t.Fatalf("legacy delegate remained in known: %v", n.known)
	}

	// In-place legacy edit with aged roots is ignored by warm discovery,
	// but caught immediately by standalone poke and final delivery authority.
	ageNudgeRoots(t, n)
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}, addedLegacy: {}}) {
		t.Fatalf("warm settle before in-place edit: got=%v", got)
	}
	nudgeWriteJSON(t, d.legacyPath(addedLegacy.key), sessionRecord{sessionKeyRecord: sessionKeyRecord{SchemaVersion: 2, Scope: string(roleDelegate), Root: target.root}})
	legacyReads, splitReads = 0, 0
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}, addedLegacy: {}}) || legacyReads != 0 || splitReads != 0 {
		t.Fatalf("warm discovery re-read in-place legacy edit: got=%v legacyReads=%d splitReads=%d", got, legacyReads, splitReads)
	}
	if n.discoverTarget(addedLegacy) {
		t.Fatal("standalone poke accepted in-place edited legacy non-lead")
	}
	if legacyReads != 0 || splitReads != 0 {
		t.Fatalf("standalone poke invoked bulk lineage n.read: legacyReads=%d splitReads=%d", legacyReads, splitReads)
	}
	if _, ok := n.identity(addedLegacy); ok {
		t.Fatal("final authority accepted in-place edited legacy non-lead")
	}
}
