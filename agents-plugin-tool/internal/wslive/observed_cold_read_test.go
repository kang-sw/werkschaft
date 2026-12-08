package wslive

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Only evidence sites count: fixture setup and unrelated package I/O must not
// disguise extra source opens or listings in either cold reader.
func observedReadCounts() map[string]int64 {
	out := map[string]int64{}
	for site, n := range wsstate.FileIOCounters() {
		if strings.HasPrefix(site, "file_io_site:wslive/observed") {
			out[site[strings.LastIndexByte(site, ':')+1:]] += n
		}
	}
	return out
}

func TestObservedColdReadCounts(t *testing.T) {
	for _, legacyCount := range []int{0, 3} {
		t.Run(fmt.Sprintf("legacy-%d", legacyCount), func(t *testing.T) {
			dir := t.TempDir()
			var records []ObservedRecord
			for i := 0; i < 128; i++ {
				// Every record changes the model, so rotation retains all 128.
				records = append(records, logRecord("", i, fmt.Sprintf("m-%d", i%2)))
			}
			log := NewObservedLog(dir)
			log.maxBytes = 1
			appendLog(t, log, records[:64]...)
			appendLog(t, log, records[64:]...)
			if err := log.Close(); err != nil {
				t.Fatal(err)
			}
			// evidenceBytes also requires that both populated segments exist.
			for name, raw := range evidenceBytes(t, dir) {
				if len(raw) == 0 {
					t.Fatalf("empty segment %s", name)
				}
			}
			for i := 0; i < legacyCount; i++ {
				r := logRecord("legacy", i, fmt.Sprintf("old-%d", i))
				writeLogLegacy(t, dir, r)
				records = append(records, r)
			}
			for _, reader := range []string{"ReadObservedFold", "ObservedCache.Load"} {
				t.Run(reader, func(t *testing.T) {
					before := observedReadCounts()
					var cache ObservedCache
					if reader == "ReadObservedFold" {
						got := readLog(t, dir)
						if len(got) != len(records) || !reflect.DeepEqual(logModels(got), logModels(records)) {
							t.Fatal("cold fold lost evidence")
						}
					} else {
						got := cache.Load(dir)
						if got == nil || !reflect.DeepEqual(got.models, logModels(records)) {
							t.Fatal("cold cache lost evidence")
						}
					}
					after := observedReadCounts()
					delta := func(op string) int64 { return after[op] - before[op] }
					wantLists := int64(0)
					if legacyCount > 0 {
						wantLists = 1
					}
					if got := delta("read_dir"); got != wantLists {
						t.Fatalf("read_dir=%d, want %d", got, wantLists)
					}
					if reader == "ReadObservedFold" {
						// read_file counts the share-delete segment open/read;
						// open counts only the N separate legacy record files.
						if delta("read_file") != 2 || delta("open") != int64(legacyCount) {
							t.Fatalf("segment reads=%d legacy opens=%d, want 2 and %d", delta("read_file"), delta("open"), legacyCount)
						}
					} else {
						if delta("open") != int64(2+legacyCount) || delta("read") != 2 || delta("read_file") != 0 || cache.Opens() != int64(2+legacyCount) {
							t.Fatalf("opens=%d reads=%d read_file=%d cache.Opens=%d, want %d/2/0/%d", delta("open"), delta("read"), delta("read_file"), cache.Opens(), 2+legacyCount, 2+legacyCount)
						}
					}
					t.Logf("records=%d segment_reads=2 legacy_opens=%d read_dir=%d", len(records), legacyCount, delta("read_dir"))
				})
			}
		})
	}
}

func TestObservedColdReadCoherentAcrossRotation(t *testing.T) {
	t.Run("active-only-rotates-between-opens", func(t *testing.T) {
		dir := t.TempDir()
		records := []ObservedRecord{logRecord("", 1, "m1"), logRecord("child", 2, "m2")}
		if err := WriteObserved(dir, records); err != nil {
			t.Fatal(err)
		}
		rotated := false
		readFile := func(path string) ([]byte, error) {
			raw, err := wsstate.ReadFileShared(path)
			if !rotated && filepath.Base(path) == observedLogPreviousName && errors.Is(err, os.ErrNotExist) {
				rotated = true
				// Simulate a writer renaming active -> previous and pausing before creating new active.
				if rerr := wsstate.ReplaceFileOnce(ObservedLogPath(dir), path); rerr != nil {
					return nil, rerr
				}
			}
			return raw, err
		}
		got, _, _, complete := readObservedSourcesWith(dir, readFile, nil)
		if !rotated {
			t.Fatal("test did not trigger rotation between opens")
		}
		if !complete {
			t.Fatal("coherent retry after single rotation returned complete=false")
		}
		if !reflect.DeepEqual(logModels(got), logModels(records)) || len(got) != len(records) {
			t.Fatalf("records=%+v want=%+v", got, records)
		}
	})

	t.Run("settled-previous-replaced-between-opens", func(t *testing.T) {
		dir := t.TempDir()
		first := logRecord("", 1, "m1")
		second := logRecord("", 2, "m2")
		if err := WriteObserved(dir, []ObservedRecord{first}); err != nil {
			t.Fatal(err)
		}
		if err := wsstate.ReplaceFileOnce(ObservedLogPath(dir), filepath.Join(dir, observedLogPreviousName)); err != nil {
			t.Fatal(err)
		}
		if err := WriteObserved(dir, []ObservedRecord{first, second}); err != nil {
			t.Fatal(err)
		}
		rotated := false
		readFile := func(path string) ([]byte, error) {
			raw, err := wsstate.ReadFileShared(path)
			if !rotated && filepath.Base(path) == observedLogPreviousName && err == nil {
				rotated = true
				if rerr := wsstate.ReplaceFileOnce(ObservedLogPath(dir), path); rerr != nil {
					return nil, rerr
				}
			}
			return raw, err
		}
		got, _, _, complete := readObservedSourcesWith(dir, readFile, nil)
		if !rotated || !complete {
			t.Fatalf("rotated=%t complete=%t", rotated, complete)
		}
		if !reflect.DeepEqual(logModels(got), logModels([]ObservedRecord{first, second})) || len(got) != 2 {
			t.Fatalf("records=%+v", got)
		}
	})

	t.Run("continuous-rotation-returns-incomplete", func(t *testing.T) {
		dir := t.TempDir()
		records := []ObservedRecord{logRecord("", 1, "m1")}
		if err := WriteObserved(dir, records); err != nil {
			t.Fatal(err)
		}
		attempts := 0
		readFile := func(path string) ([]byte, error) {
			raw, err := wsstate.ReadFileShared(path)
			if filepath.Base(path) == observedLogPreviousName {
				attempts++
				if _, statErr := os.Stat(ObservedLogPath(dir)); errors.Is(statErr, os.ErrNotExist) {
					if werr := WriteObserved(dir, records); werr != nil {
						return nil, werr
					}
				}
				if rerr := wsstate.ReplaceFileOnce(ObservedLogPath(dir), path); rerr != nil {
					return nil, rerr
				}
			}
			return raw, err
		}
		_, _, _, complete := readObservedSourcesWith(dir, readFile, nil)
		if attempts != observedReadMaxAttempts {
			t.Fatalf("attempts=%d want=%d", attempts, observedReadMaxAttempts)
		}
		if complete {
			t.Fatal("incoherent read across all attempts returned complete=true")
		}
	})

	t.Run("cache-cold-rotation-between-stat-and-open", func(t *testing.T) {
		dir := t.TempDir()
		records := []ObservedRecord{logRecord("", 1, "m1"), logRecord("child", 2, "m2")}
		if err := WriteObserved(dir, records); err != nil {
			t.Fatal(err)
		}
		cache, _ := segmentCache(t)
		moved := false
		cache.segmentOpen = func(path string) (*os.File, error) {
			if !moved && filepath.Base(path) == ObservedLogName {
				moved = true
				if err := wsstate.ReplaceFileOnce(path, filepath.Join(dir, observedLogPreviousName)); err != nil {
					return nil, err
				}
			}
			return wsstate.OpenReadShared(path)
		}
		got := cache.Load(dir)
		if !moved || got == nil || !reflect.DeepEqual(got.models, logModels(records)) {
			t.Fatalf("cold cache lost evidence across rotation: moved=%t got=%+v", moved, got)
		}
	})
}
