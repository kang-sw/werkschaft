package wsauditstore

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func compactUnique(c string) string { return strings.Repeat(c, 32) }

func compactArchive(id segmentIdentity, name string, size int64) retainedSegment {
	return retainedSegment{id: id, session: id.dir, rawSize: -1, archiveSize: size, archiveName: name, sealed: true}
}

// assertProjection checks the reader-facing shape: full names, one copy per
// representation and the summed archive size.
func assertProjection(t *testing.T, seg retainedSegment, copies ...archiveCopyInfo) {
	t.Helper()
	var size int64
	for _, c := range copies {
		size += c.size
	}
	primary := ""
	if len(copies) > 0 {
		primary = copies[0].name
	}
	if seg.archiveName != primary || seg.archiveSize != size || !slices.Equal(seg.archiveCopies, copies) {
		t.Fatalf("projection name=%q size=%d copies=%v, want %q %d %v", seg.archiveName, seg.archiveSize, seg.archiveCopies, primary, size, copies)
	}
}

func compactSnapshot(t *testing.T, i *segmentInventory, id segmentIdentity) retainedSegment {
	t.Helper()
	all, _ := i.snapshot(id.dir)
	for _, seg := range all {
		if seg.id == id {
			return seg
		}
	}
	t.Fatalf("%+v missing from snapshot", id)
	return retainedSegment{}
}

func TestArchiveInventoryCompactSingletonAndDuplicate(t *testing.T) {
	i := newSegmentInventory()
	id := segmentIdentity{"sess", 1, 7}
	name := archiveName(id, compactUnique("a"))
	if !i.addArchive(compactArchive(id, name, 10)) {
		t.Fatal("first copy rejected")
	}
	if stored := i.entries[id]; len(stored.archiveName) != 16 || stored.archiveCopies != nil {
		t.Fatalf("singleton stored name len=%d copies=%v", len(stored.archiveName), stored.archiveCopies)
	}
	sessionRev, rev := i.sessionFence("sess")
	if i.addArchive(compactArchive(id, name, 10)) {
		t.Fatal("duplicate accepted")
	}
	if gotSession, got := i.sessionFence("sess"); gotSession != sessionRev || got != rev {
		t.Fatal("duplicate moved a revision")
	}

	// Callers own their projection, singleton copy slice included.
	first := compactSnapshot(t, i, id)
	assertProjection(t, first, archiveCopyInfo{name, 10})
	first.archiveCopies[0] = archiveCopyInfo{"changed", 99}
	live, ok := i.lookupLive(retainedSegment{id: id})
	if !ok {
		t.Fatal("lookup missed")
	}
	assertProjection(t, live, archiveCopyInfo{name, 10})
	if _, ok := i.lookupRaw(id); ok {
		t.Fatal("cold entry reported as RAW")
	}
}

func TestArchiveInventoryCompactKeepsNoncanonicalSpellings(t *testing.T) {
	for _, tc := range []struct {
		spelling string
		seal     int64
	}{
		{"007", 7},
		{"-0", 0},
		{"00", 0},
		{"-007", -7},
	} {
		t.Run(tc.spelling, func(t *testing.T) {
			odd := fmt.Sprintf("seg-%016d-%s-%s.jsonl.gz", 1, tc.spelling, compactUnique("b"))
			parsed, ok := parseArchive("sess", odd, 3)
			if !ok || parsed.id.seal != tc.seal {
				t.Fatalf("parse %q = %+v, %v", odd, parsed.id, ok)
			}
			canonical := archiveName(parsed.id, compactUnique("b"))
			i := newSegmentInventory()
			i.addArchive(parsed)
			if got := i.entries[parsed.id].archiveName; got != odd {
				t.Fatalf("stored noncanonical name = %q, want %q", got, odd)
			}
			// Same identity and unique bytes, but a different file on disk.
			if !i.addArchive(compactArchive(parsed.id, canonical, 5)) {
				t.Fatal("canonical spelling folded into the noncanonical one")
			}
			assertProjection(t, compactSnapshot(t, i, parsed.id), archiveCopyInfo{odd, 3}, archiveCopyInfo{canonical, 5})
			if got := i.forgetArchive(parsed.id, odd); got != 3 {
				t.Fatalf("forgot %d bytes, want 3", got)
			}
			assertProjection(t, compactSnapshot(t, i, parsed.id), archiveCopyInfo{canonical, 5})
		})
	}
}

func TestArchiveInventoryCompactMultiCopyPromotionAndPartialForget(t *testing.T) {
	i := newSegmentInventory()
	id := segmentIdentity{"sess", 1, 7}
	a := archiveCopyInfo{archiveName(id, compactUnique("a")), 1}
	b := archiveCopyInfo{archiveName(id, compactUnique("b")), 2}
	c := archiveCopyInfo{archiveName(id, compactUnique("c")), 4}
	for _, copy := range []archiveCopyInfo{a, b, c} {
		if !i.addArchive(compactArchive(id, copy.name, copy.size)) {
			t.Fatalf("copy %q rejected", copy.name)
		}
	}
	for _, copy := range []archiveCopyInfo{a, b, c} {
		if i.addArchive(compactArchive(id, copy.name, copy.size)) {
			t.Fatalf("duplicate %q accepted", copy.name)
		}
	}
	before := compactSnapshot(t, i, id)
	assertProjection(t, before, a, b, c)

	if got := i.forgetArchive(id, a.name); got != a.size {
		t.Fatalf("forgot %d, want %d", got, a.size)
	}
	assertProjection(t, compactSnapshot(t, i, id), b, c)
	assertProjection(t, before, a, b, c)
	if got := i.forgetArchive(id, a.name); got != 0 {
		t.Fatalf("forgot an absent copy: %d", got)
	}
	if got := i.forgetArchive(id, c.name); got != c.size {
		t.Fatalf("forgot %d, want %d", got, c.size)
	}
	if stored := i.entries[id]; stored.archiveCopies != nil || len(stored.archiveName) != 16 {
		t.Fatalf("demoted singleton name len=%d copies=%v", len(stored.archiveName), stored.archiveCopies)
	}
	assertProjection(t, compactSnapshot(t, i, id), b)
	i.addArchive(compactArchive(id, a.name, a.size))
	assertProjection(t, compactSnapshot(t, i, id), b, a)

	i.forgetArchive(id, b.name)
	i.forgetArchive(id, a.name)
	if all, _ := i.snapshot(""); len(all) != 0 || len(i.byDir) != 0 {
		t.Fatalf("emptied inventory holds entries=%v dirs=%v", all, i.byDir)
	}
}

func TestArchiveInventoryCompactRawPrimaryNameStaysFull(t *testing.T) {
	i := newSegmentInventory()
	first, newest := time.Unix(0, 100), time.Unix(0, 200)
	segs := []segment{{seq: 1, size: 11, modified: first}, {seq: 2, size: 13, modified: newest}}
	i.syncRaw("sess", "sess", segs)
	id := segmentIdentity{"sess", 1, first.UnixNano()}
	if i.rawSize() != 24 || i.freezableCandidates() != 1 {
		t.Fatalf("raw bytes/candidates = %d/%d", i.rawSize(), i.freezableCandidates())
	}

	a := archiveCopyInfo{archiveName(id, compactUnique("a")), 3}
	b := archiveCopyInfo{archiveName(id, compactUnique("b")), 5}
	i.addArchive(compactArchive(id, a.name, a.size))
	// The freeze path opens the stored primary name without a projection.
	if got := i.entries[id].archiveName; got != a.name {
		t.Fatalf("RAW singleton primary = %q, want %q", got, a.name)
	}
	if i.addArchive(compactArchive(id, a.name, a.size)) {
		t.Fatal("duplicate accepted on a RAW entry")
	}
	i.addArchive(compactArchive(id, b.name, b.size))
	if got := i.entries[id].archiveName; got != a.name {
		t.Fatalf("RAW multi-copy primary = %q, want %q", got, a.name)
	}
	raw, ok := i.lookupRaw(id)
	if !ok || raw.rawSize != 11 || !raw.sealed {
		t.Fatalf("lookupRaw = %+v, %v", raw, ok)
	}
	assertProjection(t, raw, a, b)
	i.forgetArchive(id, a.name)
	if got := i.entries[id].archiveName; got != b.name {
		t.Fatalf("promoted RAW primary = %q, want %q", got, b.name)
	}
	if i.rawSize() != 24 {
		t.Fatalf("archive changes moved raw bytes to %d", i.rawSize())
	}

	i.forgetRaw(id)
	if i.rawSize() != 13 || i.freezableCandidates() != 0 || len(i.entries[id].archiveName) != 16 {
		t.Fatalf("after unlink raw=%d candidates=%d name len=%d", i.rawSize(), i.freezableCandidates(), len(i.entries[id].archiveName))
	}
	if _, ok := i.lookupRaw(id); ok {
		t.Fatal("unlinked RAW still live")
	}
	assertProjection(t, compactSnapshot(t, i, id), b)
}

func TestArchiveInventoryCompactSealsOrderRevisionsAndRemoval(t *testing.T) {
	i := newSegmentInventory()
	// Ordered as snapshot("") must return them: seal, directory, sequence.
	ids := []segmentIdentity{{"a", 1, -1}, {"b", 1, 3}, {"a", 1, 5}, {"a", 2, 5}, {"b", 1, 5}}
	names := map[segmentIdentity]string{}
	for _, n := range []int{4, 2, 0, 3, 1} {
		id := ids[n]
		names[id] = archiveName(id, compactUnique("a"))
		i.addArchive(compactArchive(id, names[id], int64(n+1)))
	}
	all, rev := i.snapshot("")
	var got []segmentIdentity
	for _, seg := range all {
		got = append(got, seg.id)
		if seg.archiveName != names[seg.id] {
			t.Fatalf("%+v name = %q", seg.id, seg.archiveName)
		}
	}
	if !slices.Equal(got, ids) {
		t.Fatalf("global order = %v, want %v", got, ids)
	}
	a, snapshotRev, sessionRev := i.snapshotWithSessionRev("a")
	wantSession, wantRev := i.sessionFence("a")
	if len(a) != 3 || snapshotRev != rev || rev != wantRev || sessionRev != wantSession {
		t.Fatalf("dir snapshot len=%d rev=%d/%d session=%d/%d", len(a), snapshotRev, wantRev, sessionRev, wantSession)
	}
	for _, id := range ids {
		live, ok := i.lookupLive(retainedSegment{id: id})
		if !ok || live.id != id || live.archiveName != names[id] {
			t.Fatalf("lookup %+v = %+v, %v", id, live, ok)
		}
	}

	bSession, _ := i.sessionFence("b")
	if bytes := i.removeSession("a"); bytes != 1+3+4 {
		t.Fatalf("removed %d bytes, want 8", bytes)
	}
	afterA, afterRev := i.sessionFence("a")
	afterB, _ := i.sessionFence("b")
	if afterA <= sessionRev || afterRev <= rev || afterB != bSession {
		t.Fatalf("revisions a=%d->%d global=%d->%d b=%d->%d", sessionRev, afterA, rev, afterRev, bSession, afterB)
	}
	rest, _ := i.snapshot("")
	if len(rest) != 2 || rest[0].id != ids[1] || rest[1].id != ids[4] {
		t.Fatalf("remaining = %+v", rest)
	}
	if _, ok := i.lookupLive(retainedSegment{id: ids[2]}); ok {
		t.Fatal("removed session still resolves")
	}
	if len(a) != 3 || a[0].archiveName != names[ids[0]] {
		t.Fatal("removal changed an earlier snapshot")
	}
}

func TestArchiveInventoryCompactPageFences(t *testing.T) {
	s := windowStore(t)
	info := &sessionInfo{dir: "sess"}
	id := segmentIdentity{"sess", 1, 7}
	a, b := archiveName(id, compactUnique("a")), archiveName(id, compactUnique("b"))
	fence := func() pageFence {
		rev, _ := s.segments.sessionFence("sess")
		return s.pageFence(info, rev)
	}
	s.segments.addArchive(compactArchive(id, a, 1))
	old := fence()
	s.segments.addArchive(compactArchive(id, a, 1))
	other := segmentIdentity{"other", 1, 7}
	s.segments.addArchive(compactArchive(other, archiveName(other, compactUnique("a")), 1))
	if !s.pageCurrent(old) {
		t.Fatal("duplicate or foreign session invalidated the fence")
	}
	for _, change := range []struct {
		name  string
		apply func()
	}{
		{"add copy", func() { s.segments.addArchive(compactArchive(id, b, 2)) }},
		{"partial forget", func() { s.segments.forgetArchive(id, a) }},
		{"remove session", func() { s.segments.removeSession("sess") }},
	} {
		old = fence()
		change.apply()
		if s.pageCurrent(old) {
			t.Fatalf("%s left the fence current", change.name)
		}
		key := pageKey{pageFence: old, query: change.name}
		s.cachePage(key, EventPage{})
		if _, ok := s.cachedPage(key); ok {
			t.Fatalf("%s: stale page published", change.name)
		}
	}
}
