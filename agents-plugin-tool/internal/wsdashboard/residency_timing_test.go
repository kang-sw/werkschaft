//go:build timing

package wsdashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// Run alone in a fresh process. No daemon, listener, authentication, or browser
// is needed: requests exercise the resource handler through its public path.
func TestDaemonResidencyMeasurement(t *testing.T) {
	home := t.TempDir()
	const packs, modelBytes = 4, 12 << 20
	for i := range packs {
		id := fmt.Sprintf("residency-%02d", i)
		dir := companionTestPack(t, home, id, companionTestVRMManifest(id, "model.vrm", ""))
		binary := make([]byte, modelBytes)
		binary[0] = byte(i)
		model := buildSyntheticGLB(`{"asset":{"version":"2.0"},"extensions":{"VRMC_vrm":{"specVersion":"1.0"}}}`, binary)
		if err := os.WriteFile(filepath.Join(dir, "model.vrm"), model, 0600); err != nil {
			t.Fatal(err)
		}
	}
	d := &Daemon{config: &ConfigBackend{Options: wsconfig.Options{ConfigHome: home}}}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	d.companionPacks.resident.now = func() time.Time { return now }
	var reads, readBytes atomic.Int64
	d.companionPacks.open = func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		file, err := openCompanionPackEntry(parent, name, directory)
		if err != nil {
			return nil, err
		}
		return &residencyCountedPackFile{companionPackFile: file, reads: &reads, bytes: &readBytes}, nil
	}
	residencyProcessSample(t, "before_scan")
	start := time.Now()
	snapshot := d.companionPacks.snapshot(d.companionOptions())
	if len(snapshot.packs) != packs || len(snapshot.errors) != 0 {
		t.Fatalf("fixture scan: packs=%d errors=%v", len(snapshot.packs), snapshot.errors)
	}
	t.Logf("action=scan packs=%d model_binary_bytes=%d latency=%s disk_read_calls=%d disk_read_bytes=%d", packs, modelBytes, time.Since(start), reads.Load(), readBytes.Load())
	payloadBytes := snapshot.byID["residency-00"].fileSize("model.vrm")
	sample := func(phase string, entries, bytes int, evictions uint64) {
		t.Helper()
		residencyCompanionSample(t, d, phase, entries, bytes, evictions, reads.Load(), readBytes.Load())
	}
	sample("after_scan", 0, 0, 0)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+companionPacksRoute+"/{id}/assets/{file...}", d.handleCompanionAsset)
	get := func(phase string) {
		t.Helper()
		beforeReads, beforeBytes := reads.Load(), readBytes.Load()
		start := time.Now()
		total := 0
		for i := range packs {
			id := fmt.Sprintf("residency-%02d", i)
			rev := d.companionPacks.active.Load().byID[id].info.Rev
			request := httptest.NewRequest(http.MethodGet, companionPacksRoute+"/"+id+"/assets/model.vrm?rev="+rev, nil)
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			if response.Code != http.StatusOK || response.Body.Len() <= modelBytes {
				t.Fatalf("asset GET: status=%d bytes=%d", response.Code, response.Body.Len())
			}
			total += response.Body.Len()
		}
		t.Logf("action=asset_get phase=%s packs=%d response_bytes=%d latency=%s disk_read_calls=%d disk_read_bytes=%d", phase, packs, total, time.Since(start), reads.Load()-beforeReads, readBytes.Load()-beforeBytes)
	}
	get("warm_up")
	sample("warm", packs-1, (packs-1)*payloadBytes, 1)
	now = now.Add(5*time.Minute + time.Second)
	start = time.Now()
	// Exercise the same byte trim invoked by the existing daemon tick.
	d.companionPacks.sweepBytes(now)
	t.Logf("action=idle_tick injected_idle=5m1s latency=%s", time.Since(start))
	sample("idle_5m_plus_tick", 0, 0, packs)
	get("after_idle")
	sample("after_idle_get", packs-1, (packs-1)*payloadBytes, packs+1)
	runtime.KeepAlive(d)
}

type residencyCountedPackFile struct {
	companionPackFile
	reads, bytes *atomic.Int64
}

func (f *residencyCountedPackFile) Read(p []byte) (int, error) {
	n, err := f.companionPackFile.Read(p)
	f.reads.Add(1)
	f.bytes.Add(int64(n))
	return n, err
}

func residencyCompanionSample(t *testing.T, d *Daemon, phase string, wantEntries, wantBytes int, wantEvictions uint64, reads, readBytes int64) {
	t.Helper()
	resident := &d.companionPacks.resident
	resident.mu.Lock()
	entries, bytes, evictions := len(resident.files), resident.bytes, resident.evictions
	resident.mu.Unlock()
	for _, pack := range d.companionPacks.active.Load().byID {
		for _, data := range pack.assets {
			if len(data) != 0 {
				t.Fatal("active snapshot retained a local payload")
			}
		}
		for _, data := range pack.clips {
			if len(data) != 0 {
				t.Fatal("active snapshot retained a local payload")
			}
		}
	}
	if entries != wantEntries || bytes != wantBytes || evictions != wantEvictions {
		t.Fatalf("phase=%s resident entries/bytes/evictions=%d/%d/%d want=%d/%d/%d", phase, entries, bytes, evictions, wantEntries, wantBytes, wantEvictions)
	}
	t.Logf("phase=%s resident_file_entries=%d resident_file_bytes=%d evictions=%d disk_read_calls_total=%d disk_read_bytes_total=%d", phase, entries, bytes, evictions, reads, readBytes)
	residencyProcessSample(t, phase)
	runtime.KeepAlive(d)
}

func residencyProcessSample(t *testing.T, phase string) {
	t.Helper()
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	collector := wsostelemetry.NewSelfCollector()
	defer collector.Close()
	osSample, err := collector.Read()
	if err != nil {
		t.Fatal(err)
	}
	fdDir := "/dev/fd"
	if runtime.GOOS == "linux" {
		fdDir = "/proc/self/fd"
	}
	fds := -1
	if dir, err := os.Open(fdDir); err == nil {
		names, readErr := dir.Readdirnames(-1)
		if readErr == nil {
			fds = len(names) - 1 // Exclude the enumeration handle itself.
		}
		_ = dir.Close()
	}
	t.Logf("phase=%s rss_supported=%t rss_bytes=%d heap_inuse=%d heap_sys=%d heap_alloc=%d fds=%d gc=one", phase, collector.Capabilities().RSS, osSample.RSSBytes, mem.HeapInuse, mem.HeapSys, mem.HeapAlloc, fds)
}
