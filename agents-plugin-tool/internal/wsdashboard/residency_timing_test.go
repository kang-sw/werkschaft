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
	residencyCompanionSample(t, d, "after_scan")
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
	residencyCompanionSample(t, d, "warm")
	// The baseline retains immutable asset slices and has no idle clock or
	// maintenance path. This seam is intentionally explicit so the after leaf
	// can backdate byte-cache access and call the existing daemon tick once.
	t.Log("action=idle_tick injected_idle=5m1s idle_hook_available=false")
	residencyCompanionSample(t, d, "idle_5m_plus_tick_unavailable")
	get("after_idle")
	residencyCompanionSample(t, d, "after_idle_get")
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

func residencyCompanionSample(t *testing.T, d *Daemon, phase string) {
	t.Helper()
	entries, bytes := 0, 0
	for _, pack := range d.companionPacks.active.Load().byID {
		for _, data := range pack.assets {
			entries++
			bytes += len(data)
		}
		for _, data := range pack.clips {
			entries++
			bytes += len(data)
		}
	}
	t.Logf("phase=%s resident_file_entries=%d resident_file_bytes=%d evictions=0 eviction_counter_available=false", phase, entries, bytes)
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
