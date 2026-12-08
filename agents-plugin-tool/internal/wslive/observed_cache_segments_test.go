package wslive

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func segmentCache(t *testing.T) (*ObservedCache, *time.Time) {
	t.Helper()
	clock := time.Now().Add(time.Hour)
	return &ObservedCache{now: func() time.Time { return clock }}, &clock
}

func cacheParity(t *testing.T, c *ObservedCache, dir string) *ObservedEvidence {
	t.Helper()
	got := c.Load(dir)
	want := logModels(readLog(t, dir))
	if got == nil || !reflect.DeepEqual(got.models, want) {
		t.Fatalf("cached fold differs: got=%+v want=%+v", got, want)
	}
	return got
}

func TestObservedCacheSegmentRoundTrip(t *testing.T) {
	dir := t.TempDir()
	records := []ObservedRecord{logRecord("", 1, "first"), logRecord("", 3, "last"), logRecord("", 2, "middle"), logRecord("child", 4, "child")}
	log := NewObservedLog(dir)
	appendLog(t, log, records...)
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	cache, _ := segmentCache(t)
	got := cacheParity(t, cache, dir)
	if !reflect.DeepEqual(got.models, logModels(records)) {
		t.Fatal("round trip differs from SeedObserved")
	}
}

// A second writer holds the old active handle across the first writer's
// rotation. Its next append grows previous, without another rotation.
func TestObservedCacheTailsBothSegments(t *testing.T) {
	dir := t.TempDir()
	stale := NewObservedLog(dir)
	defer stale.Close()
	appendLog(t, stale, logRecord("stale", 1, "first"))
	rotator := NewObservedLog(dir)
	defer rotator.Close()
	rotator.maxBytes = 1
	appendLog(t, rotator, logRecord("active", 2, "first"))
	cache, clock := segmentCache(t)
	var readBytes int
	cache.segmentRead = func(r io.Reader) ([]byte, error) {
		raw, err := io.ReadAll(r)
		readBytes += len(raw)
		return raw, err
	}
	cacheParity(t, cache, dir)
	for i, writer := range []*ObservedLog{stale, rotator} {
		// Keep the active writer below its next rotation trigger.
		rotator.maxBytes = observedLogSegmentBytes
		record := logRecord([]string{"stale", "active"}[i], 5+i, "next")
		before := cache.sessions[dir].read.segments[i]
		appendLog(t, writer, record)
		stat, err := wsstate.StatPath(filepath.Join(dir, []string{observedLogPreviousName, ObservedLogName}[i]))
		if err != nil {
			t.Fatal(err)
		}
		bytesBefore, opens := readBytes, cache.Opens()
		stats := logSiteCount("observed_cache_segments.go", "stat")
		*clock = clock.Add(observedValidationInterval)
		cacheParity(t, cache, dir)
		after := cache.sessions[dir].read.segments[i]
		if delta := readBytes - bytesBefore; int64(delta) != stat.Size-before.offset || before.offset == 0 {
			t.Fatalf("segment %d read=%d, want tail=%d from offset=%d", i, delta, stat.Size-before.offset, before.offset)
		}
		if cache.Opens()-opens != 1 || after.offset != stat.Size || after.stamp.ID != before.stamp.ID {
			t.Fatalf("segment %d did not tail one unchanged handle", i)
		}
		if delta := logSiteCount("observed_cache_segments.go", "stat") - stats; delta != 3 {
			t.Fatalf("segment %d stats=%d, want two paths and one handle", i, delta)
		}
	}
}

func TestObservedCacheSegmentRotationAndMissingActive(t *testing.T) {
	dir := t.TempDir()
	log := NewObservedLog(dir)
	defer log.Close()
	records := []ObservedRecord{logRecord("", 1, "first"), logRecord("", 3, "last"), logRecord("", 2, "middle")}
	appendLog(t, log, records...)
	cache, clock := segmentCache(t)
	first := cacheParity(t, cache, dir)
	// A duplicate triggers compaction without changing Current or History.
	log.maxBytes = 1
	appendLog(t, log, records[len(records)-1])
	opens := cache.Opens()
	*clock = clock.Add(observedValidationInterval)
	rotated := cacheParity(t, cache, dir)
	if cache.Opens()-opens != 2 || !reflect.DeepEqual(first.models, rotated.models) {
		t.Fatal("rotation did not rebuild both segments with the same fold")
	}
	// Model a crash after rename, before the new active opens.
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if err := wsstate.ReplaceFileOnce(ObservedLogPath(dir), filepath.Join(dir, observedLogPreviousName)); err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(observedValidationInterval)
	missing := cacheParity(t, cache, dir)
	if !reflect.DeepEqual(first.models, missing.models) || cache.sessions[dir].read.segments[1].present {
		t.Fatal("missing active lost previous evidence")
	}
	// A new active beside unchanged previous is a tail from offset zero.
	if err := WriteObserved(dir, []ObservedRecord{logRecord("", 4, "new")}); err != nil {
		t.Fatal(err)
	}
	opens = cache.Opens()
	*clock = clock.Add(observedValidationInterval)
	cacheParity(t, cache, dir)
	if cache.Opens()-opens != 1 {
		t.Fatal("active appearance reread unchanged previous")
	}
}

func TestObservedCacheAbsentLegacyAndIdentityAccounting(t *testing.T) {
	dir := t.TempDir()
	if err := WriteObserved(dir, []ObservedRecord{logRecord("", 1, "model")}); err != nil {
		t.Fatal(err)
	}
	cache, clock := segmentCache(t)
	first := cache.Load(dir)
	before := wsstate.FileIOCounters()
	*clock = clock.Add(observedValidationInterval)
	if cache.Load(dir) != first {
		t.Fatal("unchanged segments rebuilt")
	}
	after := wsstate.FileIOCounters()
	if after["file_io_total"]-before["file_io_total"] != 2 {
		t.Fatalf("jsonl validation operations=%d, want two counted path stats", after["file_io_total"]-before["file_io_total"])
	}
	for site, n := range after {
		delta := n - before[site]
		if delta > 0 && strings.HasPrefix(site, "file_io_site:") &&
			(!strings.HasPrefix(site, "file_io_site:wslive/observed_cache_segments.go:") || !strings.HasSuffix(site, ":stat")) {
			t.Fatalf("unexpected validation site %s delta=%d", site, delta)
		}
	}
	legacyStats, listings := 0, 0
	cache.stat = func(path string) (os.FileInfo, error) { legacyStats++; return wsstate.Stat(path) }
	cache.readDir = func(path string) ([]os.DirEntry, error) { listings++; return wsstate.ReadDir(path) }
	writeLogLegacy(t, dir, logRecord("legacy", 2, "legacy"))
	*clock = clock.Add(observedValidationInterval)
	cache.Load(dir)
	if legacyStats != 0 || listings != 0 {
		t.Fatal("absent legacy directory checked before its bound")
	}
	*clock = clock.Add(observedResweep)
	cacheParity(t, cache, dir)
	if legacyStats != 1 || listings != 1 {
		t.Fatal("legacy resweep did not discover the directory")
	}
}

func TestObservedCacheIncompleteSegmentLine(t *testing.T) {
	dir := t.TempDir()
	first, second := logRecord("", 1, "first"), logRecord("", 2, "second")
	if err := WriteObserved(dir, []ObservedRecord{first}); err != nil {
		t.Fatal(err)
	}
	cache, clock := segmentCache(t)
	before := cache.Load(dir)
	offset := cache.sessions[dir].read.segments[1].offset
	raw, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	appendRaw := func(raw []byte) {
		t.Helper()
		f, err := wsstate.OpenAppendShared(ObservedLogPath(dir), 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Write(raw); err != nil {
			t.Fatal(err)
		}
	}
	cut := len(raw) / 2
	appendRaw(raw[:cut])
	*clock = clock.Add(observedValidationInterval)
	if cache.Load(dir) != before || cache.sessions[dir].read.segments[1].offset != offset {
		t.Fatal("incomplete line consumed")
	}
	appendRaw(append(raw[cut:], '\n'))
	*clock = clock.Add(observedValidationInterval)
	cacheParity(t, cache, dir)
	if cache.sessions[dir].read.segments[1].offset <= offset {
		t.Fatal("completed tail not consumed")
	}
	appendRaw([]byte("{broken"))
	*clock = clock.Add(observedValidationInterval)
	cache.Load(dir)
	offset = cache.sessions[dir].read.segments[1].offset
	if err := WriteObserved(dir, []ObservedRecord{logRecord("", 3, "third")}); err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(observedValidationInterval)
	cacheParity(t, cache, dir)
	if cache.sessions[dir].read.segments[1].offset <= offset {
		t.Fatal("leading newline did not isolate torn tail")
	}
}
