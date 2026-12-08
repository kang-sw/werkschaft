package wslive

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestObservedCacheActiveLateTailAndCleaning(t *testing.T) {
	dir := t.TempDir()
	first, last := logRecord("", 1, "first"), logRecord("", 8, "last")
	if err := WriteObserved(dir, []ObservedRecord{first, last}); err != nil {
		t.Fatal(err)
	}
	cache, clock := segmentCache(t)
	before := cacheParity(t, cache, dir)
	late := logRecord("", 4, "middle")
	invalidAgent := logRecord("bad id", 9, "bad")
	invalidSource := logRecord("", 10, "bad")
	invalidSource.Source = "future.source"
	if err := WriteObserved(dir, []ObservedRecord{late, invalidAgent, invalidSource}); err != nil {
		t.Fatal(err)
	}
	opens := cache.Opens()
	*clock = clock.Add(observedValidationInterval)
	after := cacheParity(t, cache, dir)
	if cache.Opens()-opens != 1 || len(after.models[""].History) != 3 ||
		len(before.models[""].History) != 2 || len(after.models) != 1 {
		t.Fatal("late tail did not rebuild immutable history, or invalid records survived")
	}
}

func TestObservedCacheSegmentReadAccounting(t *testing.T) {
	dir := t.TempDir()
	record := logRecord("", 1, "first")
	if err := WriteObserved(dir, []ObservedRecord{record}); err != nil {
		t.Fatal(err)
	}
	cache, clock := segmentCache(t)
	counts := func() map[string]int64 {
		out := map[string]int64{}
		for site, n := range wsstate.FileIOCounters() {
			if strings.HasPrefix(site, "file_io_site:wslive/observed_cache") && !strings.Contains(site, "_test.go:") {
				out[site[strings.LastIndexByte(site, ':')+1:]] += n
			}
		}
		return out
	}
	delta := func(before map[string]int64) map[string]int64 {
		result := counts()
		for op, n := range before {
			result[op] -= n
		}
		for op, n := range result {
			if n == 0 {
				delete(result, op)
			}
		}
		return result
	}
	before := counts()
	cache.Load(dir)
	// Two segment path probes, one handle stat, and one absent legacy stat.
	want := map[string]int64{"stat": 4, "open": 1, "seek": 1, "read": 1, "close": 1}
	if got := delta(before); !reflect.DeepEqual(got, want) || cache.Opens() != 1 {
		t.Fatalf("cold jsonl cache I/O=%v opens=%d want=%v opens=1", got, cache.Opens(), want)
	}
	record = logRecord("", 2, "second")
	if err := WriteObserved(dir, []ObservedRecord{record}); err != nil {
		t.Fatal(err)
	}
	before = counts()
	*clock = clock.Add(observedValidationInterval)
	cache.Load(dir)
	want["stat"] = 3
	if got := delta(before); !reflect.DeepEqual(got, want) || cache.Opens() != 2 {
		t.Fatalf("tail cache I/O=%v opens=%d want=%v opens=2", got, cache.Opens(), want)
	}
	t.Log("jsonl cold: 4 stats + 1 shared open + seek/read/close, 0 read_dir; growth: 3 stats + 1 shared open + seek/read/close, 0 read_dir; unchanged validation: 2 stats")
}

func TestObservedCacheSegmentFailureCommitsNeitherTail(t *testing.T) {
	dir := t.TempDir()
	stale := NewObservedLog(dir)
	defer stale.Close()
	appendLog(t, stale, logRecord("stale", 1, "first"))
	rotator := NewObservedLog(dir)
	defer rotator.Close()
	rotator.maxBytes = 1
	appendLog(t, rotator, logRecord("active", 2, "first"))
	rotator.maxBytes = observedLogSegmentBytes
	cache, clock := segmentCache(t)
	fail := false
	cache.segmentOpen = func(path string) (*os.File, error) {
		if fail && filepath.Base(path) == ObservedLogName {
			return nil, io.ErrUnexpectedEOF
		}
		return wsstate.OpenReadShared(path)
	}
	before := cache.Load(dir)
	segments := cache.sessions[dir].read.segments
	appendLog(t, stale, logRecord("stale", 3, "tail"))
	appendLog(t, rotator, logRecord("active", 4, "tail"))
	fail = true
	*clock = clock.Add(observedValidationInterval)
	if cache.Load(dir) != before || !reflect.DeepEqual(cache.sessions[dir].read.segments, segments) {
		t.Fatal("second segment failure committed the first tail without its fold")
	}
	fail = false
	cacheParity(t, cache, dir)
}
