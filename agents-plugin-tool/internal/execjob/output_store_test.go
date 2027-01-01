package execjob

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

func coldCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func coldFixture(t *testing.T) (*SQLiteColdOutputStore, *time.Time, string) {
	t.Helper()
	now := time.Unix(1000000, 0)
	path := filepath.Join(t.TempDir(), hostedExecOutputName)
	s, err := OpenColdOutputStore(path, ColdStoreOptions{Now: func() time.Time { return now }})
	coldCheck(t, err)
	t.Cleanup(func() { s.Close() })
	return s, &now, path
}
func coldTestChunk(job string, start int64, data []byte) ColdChunk {
	return ColdChunk{Meta: ChunkMeta{ChunkKey: ChunkKey{job, start}, First: [3]int64{start, 20, 30}, End: [3]int64{start + int64(len(data)), 40, 50}, LineStart: [3]int64{1, 2, 3}, LineCount: [3]int64{4, 5, 6}, Size: int64(len(data)), PinnedHead: start == 0, Jumps: []ChunkJump{{From: [3]int64{1, 2, 3}, To: [3]int64{4, 5, 6}}}}, Records: []ChunkRecord{{Stream: StreamStdout, CStart: start, SStart: 20, Data: data}}}
}
func TestChunkCodecRoundTrip(t *testing.T) {
	recs := []ChunkRecord{{Stream: StreamStdout, CStart: 0, SStart: 0, Data: []byte{0, 255}}, {Stream: StreamStderr, CStart: math.MaxInt64 - 1, SStart: math.MaxInt64 - 1, Data: []byte("x")}}
	payload, err := encodeChunkPayload(recs)
	coldCheck(t, err)
	got, err := decodeChunkPayload(payload)
	coldCheck(t, err)
	if !reflect.DeepEqual(got, recs) {
		t.Fatalf("%+v", got)
	}
	payload, err = encodeChunkPayload(nil)
	coldCheck(t, err)
	got, err = decodeChunkPayload(payload)
	coldCheck(t, err)
	if len(got) != 0 {
		t.Fatal(got)
	}
	for _, r := range []ChunkRecord{{Stream: StreamStdout}, {Stream: StreamCombined, Data: []byte("x")}, {Stream: StreamStdout, CStart: -1, Data: []byte("x")}, {Stream: StreamStdout, SStart: -1, Data: []byte("x")}, {Stream: StreamStdout, CStart: math.MaxInt64, Data: []byte("x")}} {
		if _, e := encodeChunkPayload([]ChunkRecord{r}); e == nil {
			t.Fatal("accepted invalid record", r)
		}
	}
	if _, e := encodeChunkPayload([]ChunkRecord{recs[0], recs[0]}); e == nil {
		t.Fatal("accepted duplicate offset")
	}
}
func TestChunkCodecMalformed(t *testing.T) {
	zip := func(b []byte) []byte {
		var out bytes.Buffer
		w := gzip.NewWriter(&out)
		_, e := w.Write(b)
		coldCheck(t, e)
		coldCheck(t, w.Close())
		return out.Bytes()
	}
	for _, body := range [][]byte{nil, {2}, {1, 0}, {1, 1}, {1, 1, 0, 0, 0}, {1, 1, 0, 0, 5, 1}, {1, 1, 0, 0, 1, 1, 2, 0, 0, 1, 2}, {1, 1, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255}} {
		if _, e := decodeChunkPayload(zip(body)); e == nil {
			t.Fatalf("accepted %v", body)
		}
	}
	p := zip([]byte{1, 1, 0, 0, 1, 2})
	for i := 0; i < len(p); i++ {
		if _, e := decodeChunkPayload(p[:i]); e == nil {
			t.Fatalf("accepted truncation %d", i)
		}
	}
	p[len(p)-1] ^= 1
	if _, e := decodeChunkPayload(p); e == nil {
		t.Fatal("accepted bad checksum")
	}
}
func TestChunkCodecJumps(t *testing.T) {
	j := []ChunkJump{{From: [3]int64{0, 127, 128}, To: [3]int64{999, 1 << 40, math.MaxInt64}, Lines: [3]int64{128, 1 << 32, 17}}}
	got, e := decodeChunkJumps(encodeChunkJumps(j))
	coldCheck(t, e)
	if !reflect.DeepEqual(got, j) {
		t.Fatal(got)
	}
	if encodeChunkJumps(nil) != nil {
		t.Fatal("non-nil empty encoding")
	}
	got, e = decodeChunkJumps(nil)
	coldCheck(t, e)
	if len(got) != 0 {
		t.Fatal(got)
	}
	for _, b := range [][]byte{{128}, {255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255}, {1}, {0, 1}, {1, 0, 0, 0, 0, 0, 128}} {
		if _, e := decodeChunkJumps(b); e == nil {
			t.Fatal("accepted", b)
		}
	}
}
func TestColdOutputStoreCRUD(t *testing.T) {
	s, now, path := coldFixture(t)
	a := coldTestChunk("a", coldChunkBytes, []byte("first"))
	b := coldTestChunk("a", 0, []byte("head"))
	coldCheck(t, s.PutChunks([]ColdChunk{a, b}))
	metas, e := s.ChunkMetas("a")
	coldCheck(t, e)
	if len(metas) != 2 || metas[0].Start != 0 || metas[1].Start != a.Meta.Start {
		t.Fatal(metas)
	}
	loaded, ok, e := s.LoadChunk(a.Meta.ChunkKey)
	coldCheck(t, e)
	if !ok {
		t.Fatal("missing")
	}
	expected := a.Meta
	expected.CreatedAt = now.UnixMilli()
	expected.LastAccessAt = expected.CreatedAt
	expected.CompressedSize = loaded.Meta.CompressedSize
	if expected.CompressedSize <= 0 || !reflect.DeepEqual(expected, loaded.Meta) || !reflect.DeepEqual(loaded.Records, a.Records) || !reflect.DeepEqual(metas[1], loaded.Meta) {
		t.Fatalf("roundtrip %+v expected %+v", loaded, expected)
	}
	created := loaded.Meta.CreatedAt
	*now = now.Add(time.Hour)
	a.Records[0].Data = []byte("replacement")
	a.Meta.Size = 11
	a.Meta.CreatedAt = 999
	coldCheck(t, s.PutChunks([]ColdChunk{a}))
	loaded, ok, e = s.LoadChunk(a.Meta.ChunkKey)
	coldCheck(t, e)
	if !ok || loaded.Meta.CreatedAt != created || loaded.Meta.LastAccessAt != now.UnixMilli() || string(loaded.Records[0].Data) != "replacement" {
		t.Fatal(loaded)
	}
	coldCheck(t, s.TouchJobs([]string{"a", "absent"}, 123))
	metas, e = s.ChunkMetas("a")
	coldCheck(t, e)
	for _, m := range metas {
		if m.LastAccessAt != 123 {
			t.Fatal(m)
		}
	}
	coldCheck(t, s.Close())
	reopened, e := OpenColdOutputStore(path, ColdStoreOptions{})
	coldCheck(t, e)
	defer reopened.Close()
	loaded, ok, e = reopened.LoadChunk(a.Meta.ChunkKey)
	coldCheck(t, e)
	if !ok || loaded.Meta.CreatedAt != created {
		t.Fatal(loaded)
	}
	coldCheck(t, reopened.DeleteChunk(b.Meta.ChunkKey))
	_, ok, e = reopened.LoadChunk(b.Meta.ChunkKey)
	coldCheck(t, e)
	if ok {
		t.Fatal("not deleted")
	}
	coldCheck(t, reopened.DeleteChunk(b.Meta.ChunkKey))
	coldCheck(t, reopened.DeleteJobs([]string{"a", "missing"}))
	_, ok, e = reopened.LoadChunk(a.Meta.ChunkKey)
	coldCheck(t, e)
	if ok {
		t.Fatal("not deleted")
	}
	coldCheck(t, reopened.Close())
	if _, e := reopened.ChunkMetas("a"); e == nil {
		t.Fatal("read after close")
	}
	if _, _, e := reopened.LoadChunk(ChunkKey{}); e == nil {
		t.Fatal("load after close")
	}
	for _, e := range []error{reopened.PutChunks(nil), reopened.DeleteChunk(ChunkKey{}), reopened.DeleteJobs(nil), reopened.TouchJobs(nil, 0)} {
		if e == nil {
			t.Fatal("write after close")
		}
	}
	if _, e := reopened.GC(ColdGCPolicy{}); e == nil {
		t.Fatal("GC after close")
	}
}
func TestColdOutputStoreGCOrphansTTL(t *testing.T) {
	s, now, _ := coldFixture(t)
	for _, job := range []string{"orphan", "terminal", "running", "fresh"} {
		coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk(job, 0, []byte("x"))}))
	}
	coldInventoryCheck(t, s, 4)
	coldCheck(t, s.TouchJobs([]string{"fresh"}, now.Add(2*time.Hour).UnixMilli()))
	live := map[string]struct{}{"terminal": {}, "running": {}, "fresh": {}}
	result, e := s.GC(ColdGCPolicy{Live: live})
	coldCheck(t, e)
	if !reflect.DeepEqual(result.DroppedJobs, []string{"orphan"}) {
		t.Fatal(result)
	}
	coldInventoryCheck(t, s, 3)
	result, e = s.GC(ColdGCPolicy{Running: map[string]struct{}{"running": {}}, Now: now.Add(2 * time.Hour), TTL: time.Hour})
	coldCheck(t, e)
	if !reflect.DeepEqual(result.DroppedJobs, []string{"terminal"}) {
		t.Fatal(result)
	}
	coldInventoryCheck(t, s, 2)
	for _, job := range []string{"running", "fresh"} {
		m, e := s.ChunkMetas(job)
		coldCheck(t, e)
		if len(m) != 1 {
			t.Fatal(job, m)
		}
	}
	result, e = s.GC(ColdGCPolicy{Live: map[string]struct{}{}})
	coldCheck(t, e)
	if len(result.DroppedJobs) != 2 {
		t.Fatal(result)
	}
	coldInventoryCheck(t, s, 0)
}
func coldNoise() []byte {
	b := make([]byte, coldChunkBytes)
	_, _ = rand.New(rand.NewSource(17)).Read(b)
	return b
}
func TestColdOutputStoreGCCapacityOrder(t *testing.T) {
	s, _, _ := coldFixture(t)
	noise := coldNoise()
	for _, job := range []string{"a", "b", "running"} {
		coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk(job, 0, noise)}))
	}
	coldInventoryCheck(t, s, 3*int64(len(noise)))
	coldCheck(t, s.TouchJobs([]string{"a"}, 10))
	coldCheck(t, s.TouchJobs([]string{"b"}, 20))
	coldCheck(t, s.TouchJobs([]string{"running"}, 1))
	before, e := s.GC(ColdGCPolicy{})
	coldCheck(t, e)
	result, e := s.GC(ColdGCPolicy{Running: map[string]struct{}{"running": {}}, Cap: before.Footprint - 4096, LowWater: before.Footprint - 64*1024})
	coldCheck(t, e)
	if !reflect.DeepEqual(result.DroppedJobs, []string{"a"}) || len(result.DroppedChunks) != 0 || result.Footprint > before.Footprint-64*1024 {
		t.Fatal(result)
	}
	coldInventoryCheck(t, s, 2*int64(len(noise)))
}
func TestColdOutputStoreGCRunningRolling(t *testing.T) {
	s, _, _ := coldFixture(t)
	noise := coldNoise()
	coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk("running", 0, noise), coldTestChunk("running", 2*coldChunkBytes, noise), coldTestChunk("running", coldChunkBytes, noise)}))
	coldInventoryCheck(t, s, 3*int64(len(noise)))
	before, e := s.GC(ColdGCPolicy{})
	coldCheck(t, e)
	result, e := s.GC(ColdGCPolicy{Running: map[string]struct{}{"running": {}}, Cap: before.Footprint - 4096, LowWater: before.Footprint - 64*1024})
	coldCheck(t, e)
	if len(result.DroppedJobs) != 0 || !reflect.DeepEqual(result.DroppedChunks, []ChunkKey{{"running", coldChunkBytes}}) || result.Footprint > before.Footprint-64*1024 {
		t.Fatal(result)
	}
	coldInventoryCheck(t, s, 2*int64(len(noise)))
	result, e = s.GC(ColdGCPolicy{Running: map[string]struct{}{"running": {}}, Cap: 1, LowWater: 1})
	coldCheck(t, e)
	if !result.OverCap || !reflect.DeepEqual(result.DroppedChunks, []ChunkKey{{"running", 2 * coldChunkBytes}}) {
		t.Fatal(result)
	}
	coldInventoryCheck(t, s, int64(len(noise)))
	m, e := s.ChunkMetas("running")
	coldCheck(t, e)
	if len(m) != 1 || !m[0].PinnedHead {
		t.Fatal(m)
	}
}
func TestColdOutputStoreGCWholeJobsBeforeRolling(t *testing.T) {
	s, _, _ := coldFixture(t)
	noise := coldNoise()
	for _, c := range []ColdChunk{coldTestChunk("old-running", 0, noise), coldTestChunk("old-running", coldChunkBytes, noise), coldTestChunk("terminal", 0, noise)} {
		coldCheck(t, s.PutChunks([]ColdChunk{c}))
	}
	coldCheck(t, s.TouchJobs([]string{"old-running"}, 1))
	coldCheck(t, s.TouchJobs([]string{"terminal"}, 2))
	result, e := s.GC(ColdGCPolicy{Running: map[string]struct{}{"old-running": {}}, Cap: 160 * 1024, LowWater: 150 * 1024})
	coldCheck(t, e)
	if !reflect.DeepEqual(result.DroppedJobs, []string{"terminal"}) || !reflect.DeepEqual(result.DroppedChunks, []ChunkKey{{"old-running", coldChunkBytes}}) || result.Footprint > 150*1024 || result.OverCap {
		t.Fatal(result)
	}
}
func TestColdOutputStoreOpenFresh(t *testing.T) {
	s, _, _ := coldFixture(t)
	for q, want := range map[string]int{"PRAGMA auto_vacuum": 2, "PRAGMA user_version": 1} {
		var got int
		coldCheck(t, s.db.QueryRow(q).Scan(&got))
		if got != want {
			t.Fatal(q, got)
		}
	}
}
func TestColdOutputStoreOpenNewer(t *testing.T) {
	path := filepath.Join(t.TempDir(), hostedExecOutputName)
	db, e := sql.Open("sqlite", wssqlite.FileURI(path))
	coldCheck(t, e)
	_, e = db.Exec(`PRAGMA user_version=2`)
	coldCheck(t, e)
	coldCheck(t, db.Close())
	before, e := os.ReadFile(path)
	coldCheck(t, e)
	s, e := OpenColdOutputStore(path, ColdStoreOptions{})
	if e == nil {
		s.Close()
		t.Fatal("accepted newer schema")
	}
	after, e := os.ReadFile(path)
	coldCheck(t, e)
	if !bytes.Equal(before, after) {
		t.Fatal("rewrote newer schema")
	}
}
func TestColdOutputStoreOpenCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), hostedExecOutputName)
	garbage := []byte("this is not a SQLite database")
	coldCheck(t, os.WriteFile(path, garbage, 0600))
	for _, suffix := range []string{".corrupt", ".corrupt-wal", ".corrupt-shm", "-wal", "-shm"} {
		data := []byte("current")
		if len(suffix) >= 8 {
			data = []byte("stale")
		}
		coldCheck(t, os.WriteFile(path+suffix, data, 0600))
	}
	s, e := OpenColdOutputStore(path, ColdStoreOptions{})
	coldCheck(t, e)
	defer s.Close()
	quarantined, e := os.ReadFile(path + ".corrupt")
	coldCheck(t, e)
	if !bytes.Equal(quarantined, garbage) {
		t.Fatal("quarantine mismatch")
	}
	// Sidecars may be removed by SQLite while closing the corrupt generation;
	// retained quarantine sidecars must belong to this generation, not an old one.
	for _, suffix := range []string{".corrupt-wal", ".corrupt-shm"} {
		b, e := os.ReadFile(path + suffix)
		if e != nil && !os.IsNotExist(e) {
			t.Fatal(e)
		}
		if e == nil && !bytes.Equal(b, []byte("current")) {
			t.Fatal("unexpected sidecar", suffix)
		}
	}
	m, e := s.ChunkMetas("anything")
	coldCheck(t, e)
	if len(m) != 0 {
		t.Fatal(m)
	}
	coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk("new", 0, []byte("recovered"))}))
}

func TestColdOutputStoreGCTieAndRunningOrder(t *testing.T) {
	s, _, _ := coldFixture(t)
	noise := coldNoise()
	for _, job := range []string{"b", "a", "running-new", "running-old"} {
		coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk(job, 0, noise)}))
		if job == "running-new" || job == "running-old" {
			coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk(job, coldChunkBytes, noise)}))
		}
	}
	coldCheck(t, s.TouchJobs([]string{"a", "b"}, 10))
	coldCheck(t, s.TouchJobs([]string{"running-old"}, 1))
	coldCheck(t, s.TouchJobs([]string{"running-new"}, 2))
	result, e := s.GC(ColdGCPolicy{Running: map[string]struct{}{"running-new": {}, "running-old": {}}, Cap: 1, LowWater: 1})
	coldCheck(t, e)
	if !reflect.DeepEqual(result.DroppedJobs, []string{"a", "b"}) || !reflect.DeepEqual(result.DroppedChunks, []ChunkKey{{"running-old", coldChunkBytes}, {"running-new", coldChunkBytes}}) || !result.OverCap {
		t.Fatal(result)
	}
}
func TestColdOutputStoreAtomicPut(t *testing.T) {
	s, _, _ := coldFixture(t)
	good := coldTestChunk("good", 0, []byte("x"))
	bad := coldTestChunk("bad", 0, nil)
	if e := s.PutChunks([]ColdChunk{good, bad}); e == nil {
		t.Fatal("accepted empty data record")
	}
	_, ok, e := s.LoadChunk(good.Meta.ChunkKey)
	coldCheck(t, e)
	if ok {
		t.Fatal("partial transaction committed")
	}
}
