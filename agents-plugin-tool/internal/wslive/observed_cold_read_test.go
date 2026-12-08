package wslive

import (
	"fmt"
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
