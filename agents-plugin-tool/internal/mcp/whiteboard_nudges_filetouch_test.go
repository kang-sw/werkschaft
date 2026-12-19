package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// nudgeSiteOps counts wsstate-counted operations whose call site is in
// whiteboard_nudges.go or whiteboard_nudges_records.go between snapshots.
func nudgeSiteOps(before, after map[string]int64, op string) int64 {
	var total int64
	for k, v := range after {
		if (strings.Contains(k, "mcp/whiteboard_nudges.go:") || strings.Contains(k, "mcp/whiteboard_nudges_records.go:")) && strings.HasSuffix(k, ":"+op) {
			total += v - before[k]
		}
	}
	return total
}

func TestWhiteboardNudgeWarmSplitPassZeroStatsZeroReads(t *testing.T) {
	n, caches, store, target := sharedNudgeDBFixture(t)
	const extra = 60
	for i := 0; i < extra; i++ {
		key := fmt.Sprintf("split-nudge-%03d", i)
		mustClaimSessionDBKey(t, caches.sessionDB, key, sessionKeyRecord{
			Scope: string(roleDelegate),
			Root:  target.root,
		}, "", nudgeNow)
	}

	want := map[nudgeTarget]time.Time{target: {}}
	before := wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("cold: got %v, want %v", got, want)
	}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("warm: got %v, want %v", got, want)
	}
	after := wsstate.FileIOCounters()
	stats := nudgeSiteOps(before, after, "stat") + nudgeSiteOps(before, after, "lstat")
	reads := nudgeSiteOps(before, after, "read_file")
	dirs := nudgeSiteOps(before, after, "read_dir")
	if stats != 0 || reads != 0 || dirs != 0 || recordIODelta(before, "") != 0 {
		t.Fatalf("SQLite pass touched filesystem: stat=%d read_file=%d read_dir=%d total=%d", stats, reads, dirs, recordIODelta(before, ""))
	}

	// SQLite demotion drops target immediately without stale caching.
	if err := store.mutateRecord(target.key, partKey, func(r *sessionRecord) error {
		r.Scope = string(roleDelegate)
		return nil
	}); err != nil {
		t.Fatalf("mutateRecord: %v", err)
	}
	if got := n.discover(); len(got) != 0 {
		t.Fatalf("demoted lead still discovered: %v", got)
	}
	if n.discoverTarget(target) || n.known[target.key].Scope != string(roleDelegate) {
		t.Fatalf("demotion not reflected in discoverTarget: known=%+v", n.known[target.key])
	}

	// New key claimed in SQLite is discovered; deleted key is dropped cleanly.
	fresh := nudgeTarget{"split-nudge-fresh", target.root}
	mustClaimSessionDBKey(t, caches.sessionDB, fresh.key, sessionKeyRecord{
		Scope: string(roleLead),
		Root:  target.root,
	}, "", nudgeNow)
	if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{fresh: {}}) {
		t.Fatalf("new key: got %v", got)
	}
	sessionTestDelete(t, store, fresh.key)
	if got := n.discover(); len(got) != 0 {
		t.Fatalf("removed key still discovered: %v", got)
	}
	if _, ok := n.known[fresh.key]; ok {
		t.Fatal("removed key kept in collision evidence")
	}
}

// SQL writes invalidate cached identity immediately (no stamp trust window),
// while post-import in-place edits on legacy disk are ignored with zero I/O.
func TestWhiteboardNudgeListedStampBoundedInPlaceEdit(t *testing.T) {
	cacheRoot := wstestutil.CanonicalTempDir(t)
	projectRoot := wstestutil.CanonicalTempDir(t)
	n := NewWhiteboardNudges(filepath.Join(cacheRoot, "dashboard"), nil, io.Discard)
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, func() error {
		n.Close()
		return caches.Close()
	})

	target := nudgeTarget{"imported-nudge-lead", projectRoot}
	path := n.dirs().partPath(target.key, partKey)
	nudgeWriteJSON(t, path, sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: projectRoot})

	if err := caches.BindSessions(n.cache); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	n.ShareSessionRecords(caches)
	nudgeImportSessions(t, n)

	want := map[nudgeTarget]time.Time{target: {}}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("imported discover: %v", got)
	}
	if !n.discoverTarget(target) {
		t.Fatal("imported target rejected")
	}

	// Post-import legacy file edit on disk is ignored with zero file touches.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), `"lead"`, `"xxxx"`, 1)
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("post-import disk edit altered SQLite authority: %v", got)
	}
	if !n.discoverTarget(target) {
		t.Fatal("post-import disk edit altered discoverTarget")
	}
	if delta := recordIODelta(before, ""); delta != 0 {
		t.Fatalf("post-import check touched filesystem: all-site I/O=%d", delta)
	}

	// SQLite update is immediately visible to discover, discoverTarget, and identity.
	store := &sessionStore{cacheHome: n.cache, records: caches}
	mutatedID, err := json.Marshal(sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: "xxxx", Root: projectRoot})
	if err != nil {
		t.Fatal(err)
	}
	sessionTestExec(t, store, target.key, `UPDATE sessions SET scope = 'xxxx', identity = ? WHERE key = ?`, mutatedID, target.key)
	before = wsstate.FileIOCounters()
	if got := n.discover(); len(got) != 0 {
		t.Fatalf("SQL update retained stale lead in discover: %v", got)
	}
	if n.discoverTarget(target) || n.known[target.key].Scope != "xxxx" {
		t.Fatalf("SQL update retained stale identity: known=%+v", n.known[target.key])
	}
	if _, ok := n.identity(target); ok {
		t.Fatal("SQL update retained stale delivery identity")
	}
	if delta := recordIODelta(before, ""); delta != 0 {
		t.Fatalf("SQL update check touched filesystem: all-site I/O=%d", delta)
	}
}

// Poke (discoverTarget) reflects SQL mutations and deletions at once with zero
// legacy file touches and never resurrects a deleted session from legacy disk.
func TestWhiteboardNudgePokeStatsPastListedStamp(t *testing.T) {
	n, _, store, target := sharedNudgeDBFixture(t)
	if got := n.discover(); len(got) != 1 {
		t.Fatalf("initial discover = %v", got)
	}
	if !n.discoverTarget(target) {
		t.Fatal("initial discoverTarget failed")
	}

	before := wsstate.FileIOCounters()
	if err := store.mutateRecord(target.key, partKey, func(r *sessionRecord) error {
		r.Scope = "xxxx"
		return nil
	}); err != nil {
		t.Fatalf("mutateRecord(xxxx): %v", err)
	}
	if n.discoverTarget(target) {
		t.Fatal("poked SQL edit still discovered as lead")
	}

	d, err := store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.writeParts(d, target.key, &sessionRecord{
		sessionKeyRecord: sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: target.root},
	}, partKey); err != nil {
		t.Fatalf("writeParts(restore): %v", err)
	}
	if !n.discoverTarget(target) {
		t.Fatal("poked restored lead rejected")
	}

	parentID, err := json.Marshal(sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Parent: "parent-lead", Root: target.root})
	if err != nil {
		t.Fatal(err)
	}
	sessionTestExec(t, store, target.key, `UPDATE sessions SET parent = 'parent-lead', identity = ? WHERE key = ?`, parentID, target.key)
	if n.discoverTarget(target) {
		t.Fatal("poked parented session still discovered as root lead")
	}

	sessionTestDelete(t, store, target.key)
	if n.discoverTarget(target) {
		t.Fatal("poked deleted session still discovered")
	}
	if delta := recordIODelta(before, ""); delta != 0 {
		t.Fatalf("poke checks touched filesystem: all-site I/O=%d, want 0", delta)
	}

	// Post-import legacy file on disk does not resurrect the deleted session.
	nudgeWriteJSON(t, n.dirs().partPath(target.key, partKey), sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: target.root})
	before = wsstate.FileIOCounters()
	if n.discoverTarget(target) {
		t.Fatal("poked deleted session resurrected from legacy disk")
	}
	if delta := recordIODelta(before, ""); delta != 0 {
		t.Fatalf("post-delete legacy poke touched filesystem: all-site I/O=%d, want 0", delta)
	}
}
