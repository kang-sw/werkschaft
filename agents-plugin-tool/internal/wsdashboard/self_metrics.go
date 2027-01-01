package wsdashboard

import (
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const SelfMetricsPath = "/api/self/metrics"

type selfMetricsManager struct {
	mu      sync.Mutex
	sampler *wsostelemetry.SelfSampler
	clock   lockMetricsClock
	audit   func() wsauditstore.Counters
	// Bound before publication; Inventory is memory-only and does not sample.
	auditInventory func() wsauditstore.Inventory
	pid, numCPU    int
	startedAt      time.Time
	done           chan struct{}
	closed         bool
	// capture saves heap profiles; nil (profiling off) does nothing. It is set
	// before run and never changed.
	capture *selfMetricsCapture
}

func newSelfMetricsManager(c wsostelemetry.SelfCollector, audit func() wsauditstore.Counters, clock lockMetricsClock) *selfMetricsManager {
	m := &selfMetricsManager{clock: clock, audit: audit, pid: os.Getpid(), numCPU: runtime.NumCPU(), startedAt: clock.now(), done: make(chan struct{})}
	m.sampler = wsostelemetry.NewSelfSampler(wsostelemetry.SelfSources{Collector: c, Counters: func() wsostelemetry.SelfCounters {
		out := wsostelemetry.SelfCounters{FileIOTotal: uint64(wsstate.FileIOTotal())}
		if audit != nil {
			a := audit()
			out.AuditRetentionPasses, out.AuditRingReloads = a.RetentionPasses, a.RingReloads
		}
		return out
	}}, wsostelemetry.RingBucket, wsostelemetry.RingCapacity)
	return m
}

func (m *selfMetricsManager) run(stop <-chan struct{}) {
	defer close(m.done)
	defer m.close()
	if m.capture != nil {
		defer m.capture.start()()
	}
	select {
	case <-stop:
		return
	default:
	}
	m.sampler.Sample(m.clock.now())
	timer := m.clock.timer(wsostelemetry.RingBucket)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C():
			// Shutdown wins over a tick already queued when stop was closed.
			select {
			case <-stop:
				return
			default:
			}
			if s, ok := m.sampler.Sample(m.clock.now()); ok && m.capture != nil {
				m.capture.tick(m.sampler, s)
			}
			timer.Reset(wsostelemetry.RingBucket)
		}
	}
}

func (m *selfMetricsManager) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.closed = true
		_ = m.sampler.Close()
	}
}

type selfMetricsCapabilities struct {
	OSCPU         bool   `json:"os_cpu"`
	OSIOOps       bool   `json:"os_io_ops"`
	OSIOOther     bool   `json:"os_io_other"`
	OSIOBytes     bool   `json:"os_io_bytes"`
	IOBytesKind   string `json:"io_bytes_kind"`
	RSS           bool   `json:"rss"`
	PhysFootprint bool   `json:"phys_footprint"`
	Audit         bool   `json:"audit"`
}
type selfMetricsTotals struct {
	FileIOTotal          int64  `json:"file_io_total"`
	AuditRetentionPasses uint64 `json:"audit_retention_passes"`
	AuditRingReloads     uint64 `json:"audit_ring_reloads"`
	AuditScanErrors      uint64 `json:"audit_scan_errors"`
	AuditDropped         uint64 `json:"audit_dropped"`
}
type selfMetricsSite struct {
	Site  string `json:"site"`
	Count int64  `json:"count"`
}

// Unavailable audit inventory reports zero; capabilities.audit identifies availability.
// Unbound Hosted inventory also reports zero, indistinguishable from idle inventory.
// Metadata bytes are retention budget charges; cold bytes are retained uncompressed
// ChunkMeta.Size bytes, not compressed data or physical database/WAL usage.
type selfMetricsSubsystems struct {
	AuditStore wsauditstore.Inventory  `json:"audit_store"`
	Execjob    execjob.HostedInventory `json:"execjob"`
	Streams    map[string]int64        `json:"streams"`
	Sessions   map[string]int64        `json:"sessions"`
	Tracker    map[string]int64        `json:"tracker"`

	RationaleCorpus map[string]int64 `json:"rationale_corpus"`
}

// GC settings preserve the runtime-provided uint64 values without normalization.
// Unsupported or non-uint64 metrics report zero; actual settings may also be zero.
// These settings and physical footprint are current-only, never history series fields.
type selfMetricsRuntime struct {
	GOGCPercent     uint64 `json:"gogc_percent"`
	GOMEMLIMITBytes uint64 `json:"gomemlimit_bytes"`
}

type selfMetricsCurrent struct {
	Runtime              selfMetricsRuntime    `json:"runtime"`
	PhysFootprintBytes   uint64                `json:"phys_footprint_bytes"`
	TS                   int64                 `json:"ts_ms"`
	CPUPct               float64               `json:"cpu_pct"`
	IOReadOpsS           float64               `json:"io_read_ops_s"`
	IOWriteOpsS          float64               `json:"io_write_ops_s"`
	IOOtherOpsS          float64               `json:"io_other_ops_s"`
	IOReadBytesS         float64               `json:"io_read_bytes_s"`
	IOWriteBytesS        float64               `json:"io_write_bytes_s"`
	IOOtherBytesS        float64               `json:"io_other_bytes_s"`
	RSSBytes             uint64                `json:"rss_bytes"`
	HeapAllocBytes       uint64                `json:"heap_alloc_bytes"`
	HeapInuseBytes       uint64                `json:"heap_inuse_bytes"`
	HeapIdleBytes        uint64                `json:"heap_idle_bytes"`
	HeapReleasedBytes    uint64                `json:"heap_released_bytes"`
	HeapStacksBytes      uint64                `json:"heap_stacks_bytes"`
	GCHeapGoalBytes      uint64                `json:"gc_heap_goal_bytes"`
	GCCyclesTotal        uint64                `json:"gc_cycles_total"`
	GCHeapLiveBytes      uint64                `json:"gc_heap_live_bytes"`
	AllocBytesTotal      uint64                `json:"alloc_bytes_total"`
	Goroutines           uint64                `json:"goroutines"`
	RuntimeTotalBytes    uint64                `json:"runtime_total_bytes"`
	HeapSysBytes         uint64                `json:"heap_sys_bytes"`
	MSpanInuseBytes      uint64                `json:"mspan_inuse_bytes"`
	MSpanFreeBytes       uint64                `json:"mspan_free_bytes"`
	MCacheInuseBytes     uint64                `json:"mcache_inuse_bytes"`
	MCacheFreeBytes      uint64                `json:"mcache_free_bytes"`
	MetadataOtherBytes   uint64                `json:"metadata_other_bytes"`
	OSStacksBytes        uint64                `json:"os_stacks_bytes"`
	ProfilingBucketBytes uint64                `json:"profiling_buckets_bytes"`
	OtherSysBytes        uint64                `json:"other_sys_bytes"`
	WSFileIOOpsS         float64               `json:"ws_file_io_ops_s"`
	AuditRetentionPasses uint64                `json:"audit_retention_passes"`
	AuditRingReloads     uint64                `json:"audit_ring_reloads"`
	Totals               selfMetricsTotals     `json:"totals"`
	TopFileIOSites       []selfMetricsSite     `json:"top_file_io_sites"`
	Subsystems           selfMetricsSubsystems `json:"subsystems"`
}

// selfMetricsResponse reports all process I/O attributed by the OS, including
// HTTP/SSE sockets and pipes. ws_file_io_ops_s and top_file_io_sites are the
// file-only signal. cpu_pct is single-core percent (100 = one busy core);
// num_cpu gives the logical CPU count. capabilities.io_bytes_kind is
// "transfer", "storage", or "" when byte accounting is unavailable.
type selfMetricsResponse struct {
	PID              int                             `json:"pid"`
	NumCPU           int                             `json:"num_cpu"`
	StartedAt        string                          `json:"started_at"`
	SampleIntervalMS int64                           `json:"sample_interval_ms"`
	Window           string                          `json:"window"`
	Capabilities     selfMetricsCapabilities         `json:"capabilities"`
	Current          selfMetricsCurrent              `json:"current"`
	Series           []wsostelemetry.SelfSeriesPoint `json:"series"`
}

func (d *Daemon) handleSelfMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !localViewer(r) {
		lockError(w, http.StatusForbidden, "forbidden", "")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		lockError(w, http.StatusMethodNotAllowed, "method_not_allowed", "")
		return
	}
	if crossSiteFetch(r) || r.Header.Get("Origin") != "" && !sameOrigin(r) {
		w.Header().Set("Allow", "GET, HEAD")
		lockError(w, http.StatusMethodNotAllowed, "method_not_allowed", "")
		return
	}
	name := r.URL.Query().Get("window")
	window, ok := wsostelemetry.ParseWindow(name)
	if !ok {
		lockError(w, http.StatusBadRequest, "bad_window", "")
		return
	}
	if name == "" {
		name = "1h"
	}
	maxPoints := 240
	if raw := r.URL.Query().Get("max_points"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			lockError(w, http.StatusBadRequest, "bad_max_points", "")
			return
		}
		maxPoints = max(10, min(wsostelemetry.SeriesMaxPoints, n))
	}
	m := d.selfMetrics
	if m == nil {
		lockError(w, http.StatusServiceUnavailable, "unavailable", "")
		return
	}
	// m.mu guards only the closed flag and the sampler reads. The audit,
	// file-I/O and subsystem computation and the client write run unlocked:
	// a slow reader must not hold the mutex across its body write, or
	// close() (and daemon shutdown) would wait on client throughput.
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		lockError(w, http.StatusServiceUnavailable, "unavailable", "")
		return
	}
	if r.Method == http.MethodHead {
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return
	}
	s, rt, _ := m.sampler.LatestWithRuntime()
	caps := m.sampler.Capabilities()
	series := m.sampler.Window(m.clock.now(), window, maxPoints)
	m.mu.Unlock()
	a := wsauditstore.Counters{}
	if m.audit != nil {
		a = m.audit()
	}
	files := wsstate.FileIOCounters()
	current := selfMetricsCurrent{
		TS: s.TS, CPUPct: tenth(s.CPUPct),
		PhysFootprintBytes: s.PhysFootprintBytes,
		Runtime:            selfMetricsRuntime{GOGCPercent: rt.GOGCPercent, GOMEMLIMITBytes: rt.GOMEMLIMITBytes},
		IOReadOpsS:         tenth(s.IOReadOpsS), IOWriteOpsS: tenth(s.IOWriteOpsS), IOOtherOpsS: tenth(s.IOOtherOpsS),
		IOReadBytesS: tenth(s.IOReadBytesS), IOWriteBytesS: tenth(s.IOWriteBytesS), IOOtherBytesS: tenth(s.IOOtherBytesS),
		RSSBytes: s.RSSBytes, HeapAllocBytes: s.HeapAllocBytes, Goroutines: s.Goroutines, WSFileIOOpsS: tenth(s.WSFileIOOpsS),
		HeapInuseBytes: rt.HeapInuseBytes, HeapIdleBytes: rt.HeapIdleBytes, HeapReleasedBytes: rt.HeapReleasedBytes,
		HeapStacksBytes: rt.HeapStacksBytes, GCHeapGoalBytes: rt.GCHeapGoalBytes, GCCyclesTotal: rt.GCCyclesTotal,
		RuntimeTotalBytes: rt.RuntimeTotalBytes, HeapSysBytes: rt.HeapSysBytes, MSpanInuseBytes: rt.MSpanInuseBytes, MSpanFreeBytes: rt.MSpanFreeBytes,
		MCacheInuseBytes: rt.MCacheInuseBytes, MCacheFreeBytes: rt.MCacheFreeBytes, MetadataOtherBytes: rt.MetadataOtherBytes,
		OSStacksBytes: rt.OSStacksBytes, ProfilingBucketBytes: rt.ProfilingBucketBytes, OtherSysBytes: rt.OtherSysBytes,
		GCHeapLiveBytes: rt.GCHeapLiveBytes, AllocBytesTotal: rt.AllocBytesTotal,
		AuditRetentionPasses: s.AuditRetentionPasses, AuditRingReloads: s.AuditRingReloads,
		Totals:         selfMetricsTotals{files["file_io_total"], a.RetentionPasses, a.RingReloads, a.ScanErrors, a.Dropped},
		TopFileIOSites: selfMetricsTopSites(files), Subsystems: d.selfMetricsSubsystems(),
	}
	for i := range series {
		p := &series[i]
		p.CPUPct, p.CPUPctMax = tenth(p.CPUPct), tenth(p.CPUPctMax)
		p.IOReadOpsS, p.IOWriteOpsS, p.IOOtherOpsS = tenth(p.IOReadOpsS), tenth(p.IOWriteOpsS), tenth(p.IOOtherOpsS)
		p.IOOpsSMax = tenth(p.IOOpsSMax)
		p.IOReadBytesS, p.IOWriteBytesS = tenth(p.IOReadBytesS), tenth(p.IOWriteBytesS)
		p.WSFileIOOpsS, p.WSFileIOOpsSMax = tenth(p.WSFileIOOpsS), tenth(p.WSFileIOOpsSMax)
	}
	writeJSON(w, http.StatusOK, selfMetricsResponse{
		PID: m.pid, NumCPU: m.numCPU, StartedAt: m.startedAt.UTC().Format(time.RFC3339),
		SampleIntervalMS: wsostelemetry.RingBucket.Milliseconds(), Window: name,
		Capabilities: selfMetricsCapabilities{caps.OSCPU, caps.OSIOOps, caps.OSIOOther, caps.OSIOBytes, caps.IOBytesKind, caps.RSS, caps.PhysFootprint, m.audit != nil},
		Current:      current, Series: series,
	})
}

func selfMetricsTopSites(counters map[string]int64) []selfMetricsSite {
	sites := make([]selfMetricsSite, 0)
	for site, count := range counters {
		if strings.HasPrefix(site, "file_io_site:") {
			sites = append(sites, selfMetricsSite{site, count})
		}
	}
	sort.Slice(sites, func(i, j int) bool {
		if sites[i].Count != sites[j].Count {
			return sites[i].Count > sites[j].Count
		}
		return sites[i].Site < sites[j].Site
	})
	if len(sites) > 20 {
		sites = sites[:20]
	}
	return sites
}

func (d *Daemon) selfMetricsSubsystems() selfMetricsSubsystems {
	out := selfMetricsSubsystems{Streams: map[string]int64{}, Sessions: map[string]int64{}, Tracker: map[string]int64{}, RationaleCorpus: map[string]int64{}}
	if m := d.selfMetrics; m != nil && m.auditInventory != nil {
		out.AuditStore = m.auditInventory()
	}
	if inventory := d.execInventory.Load(); inventory != nil {
		out.Execjob = (*inventory)()
	}
	if d.stats != nil {
		out.Streams = d.stats.snapshot()
		out.Streams["snapshot_cache_hits"], out.Streams["snapshot_cache_misses"] = d.snapshots.Counts()
		out.Streams["snapshot_cache_live_hits"] = d.snapshots.LiveHits()
	}
	if c, ok := d.source.(CounterSource); ok {
		if v := c.Counters(); v != nil {
			out.Sessions = v
		}
	}
	if c, ok := d.tracker.(CounterSource); ok {
		if v := c.Counters(); v != nil {
			out.Tracker = v
		}
	}
	if c := d.rationaleCorpusCache; c != nil {
		if v := c.Counters(); v != nil {
			out.RationaleCorpus = v
		}
	}
	return out
}

// SetExecInventory binds an optional O(1), read-only resident inventory provider.
// Nil clears the binding; providers must not scan, perform I/O or trigger retention.
// It is independent of the job HUD service and may be replaced concurrently.
func (d *Daemon) SetExecInventory(inventory func() execjob.HostedInventory) {
	if inventory == nil {
		d.execInventory.Store(nil)
		return
	}
	d.execInventory.Store(&inventory)
}
