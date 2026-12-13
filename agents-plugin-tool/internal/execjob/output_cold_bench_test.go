package execjob

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestColdCombinedGCWALFootprint(t *testing.T) {
	s, now, path := coldFixture(t)
	noise := coldNoise()
	for _, id := range []string{"orphan", "expired", "old", "recent", "running"} {
		coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk(id, 0, noise)}))
	}
	coldCheck(t, s.TouchJobs([]string{"expired"}, now.Add(-15*24*time.Hour).UnixMilli()))
	coldCheck(t, s.TouchJobs([]string{"old"}, now.Add(-time.Hour).UnixMilli()))
	// The budget accommodates two chunks and schema pages, but not three.
	const capBytes = 350 << 10
	result, err := s.GC(ColdGCPolicy{
		Live:    map[string]struct{}{"expired": {}, "old": {}, "recent": {}, "running": {}},
		Running: map[string]struct{}{"running": {}}, Now: *now,
		TTL: 14 * 24 * time.Hour, Cap: capBytes, LowWater: capBytes,
	})
	coldCheck(t, err)
	if result.OverCap || result.Footprint > capBytes {
		t.Fatalf("reclaim=%+v", result)
	}
	for _, id := range []string{"orphan", "expired", "old"} {
		metas, err := s.ChunkMetas(id)
		coldCheck(t, err)
		if len(metas) != 0 {
			t.Fatalf("%s survived combined reclaim", id)
		}
	}
	for _, id := range []string{"recent", "running"} {
		_, ok, err := s.LoadChunk(ChunkKey{id, 0})
		coldCheck(t, err)
		if !ok {
			t.Fatalf("%s unnecessarily removed", id)
		}
	}
	var actual int64
	for _, name := range []string{path, path + "-wal"} {
		info, err := os.Stat(name)
		if os.IsNotExist(err) {
			continue
		}
		coldCheck(t, err)
		actual += info.Size()
	}
	if actual != result.Footprint || actual > capBytes {
		t.Fatalf("physical DB+WAL=%d reported=%d cap=%d", actual, result.Footprint, capBytes)
	}
}

// A fresh job per operation includes the fill and rolling phases. Both sizes
// must retain exactly 32 MiB with a fixed 192-cell rolling backing array.
// Per-MiB metrics expose amortized allocation/time independently of volume.
func BenchmarkRollingAppend64MiB(b *testing.B) {
	data := bytes.Repeat([]byte("append payload\n"), coldChunkBytes/15+1)[:coldChunkBytes]
	for _, mib := range []int{32, 64} {
		b.Run(fmt.Sprintf("%dMiB", mib), func(b *testing.B) {
			r := NewOutputRings(RingOptions{RAMBytes: -1, IdleTTL: -1})
			b.ReportAllocs()
			b.SetBytes(int64(mib << 20))
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				j := r.NewJob("")
				for k := 0; k < mib*8; k++ {
					r.Append(j, StreamStdout, data)
				}
				if r.Used() != 32<<20 || len(j.roll) != coldTailChunks || j.rollCount != coldTailChunks {
					b.Fatalf("retention grew: bytes=%d cells=%d count=%d", r.Used(), len(j.roll), j.rollCount)
				}
				r.Release(j)
			}
			b.StopTimer()
			runtime.ReadMemStats(&after)
			volume := float64(b.N) * float64(mib)
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/volume, "ns/MiB")
			b.ReportMetric(float64(after.TotalAlloc-before.TotalAlloc)/volume, "B/MiB")
			b.ReportMetric(float64(after.Mallocs-before.Mallocs)/volume, "allocs/MiB")
			b.ReportMetric(32, "resident-MiB")
		})
	}
}

func BenchmarkColdChunkRead(b *testing.B) {
	s, err := OpenColdOutputStore(filepath.Join(b.TempDir(), hostedExecOutputName), ColdStoreOptions{})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	chunk := coldTestChunk("benchmark", 0, coldNoise())
	if err := s.PutChunks([]ColdChunk{chunk}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(coldChunkBytes)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, ok, err := s.LoadChunk(chunk.Meta.ChunkKey)
		if err != nil || !ok || len(got.Records) != 1 || len(got.Records[0].Data) != coldChunkBytes {
			b.Fatalf("chunk load: ok=%v err=%v", ok, err)
		}
	}
}
