package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type selfMetricsFakeCollector struct {
	reads, closes int
}

func (c *selfMetricsFakeCollector) Capabilities() wsostelemetry.SelfCapabilities {
	return wsostelemetry.SelfCapabilities{OSCPU: true, OSIOOps: true, OSIOOther: true, OSIOBytes: true, IOBytesKind: "transfer", RSS: true}
}
func (c *selfMetricsFakeCollector) Read() (wsostelemetry.SelfReading, error) {
	c.reads++
	n := uint64(c.reads)
	return wsostelemetry.SelfReading{CPU: time.Duration(n) * 617 * time.Millisecond, ReadOps: n * 617, WriteOps: n * 123, OtherOps: n * 83, ReadBytes: n * 711, WriteBytes: n * 217, OtherBytes: n * 333, RSSBytes: 1024}, nil
}
func (c *selfMetricsFakeCollector) Close() error { c.closes++; return nil }

func selfMetricsFixture(t *testing.T, audit func() wsauditstore.Counters) (*Daemon, *selfMetricsFakeCollector, *metricsFakeClock) {
	t.Helper()
	c := newMetricsFakeClock()
	s := &selfMetricsFakeCollector{}
	d := &Daemon{selfMetrics: newSelfMetricsManager(s, audit, c.clock())}
	t.Cleanup(d.selfMetrics.close)
	return d, s, c
}
func selfMetricsRequest(d *Daemon, method, query string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1"+SelfMetricsPath+query, nil)
	r.RemoteAddr = "127.0.0.1:1234"
	w := httptest.NewRecorder()
	d.handleSelfMetrics(w, r)
	return w
}
func selfMetricsAnswer(t *testing.T, d *Daemon, query string) selfMetricsResponse {
	t.Helper()
	w := selfMetricsRequest(d, "GET", query)
	var out selfMetricsResponse
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("metrics: %d %s", w.Code, w.Body.String())
	}
	return out
}
func selfMetricsKeys(t *testing.T, raw json.RawMessage, want string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		t.Fatalf("object %s: %v", raw, err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	expected := strings.Fields(want)
	sort.Strings(keys)
	sort.Strings(expected)
	if !reflect.DeepEqual(keys, expected) {
		t.Fatalf("keys=%v want=%v", keys, expected)
	}
	return m
}
func selfMetricsHeaders(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	for k, v := range map[string]string{"Cache-Control": "no-store", "Content-Type": "application/json", "X-Content-Type-Options": "nosniff"} {
		if w.Header().Get(k) != v {
			t.Fatalf("%s=%q", k, w.Header().Get(k))
		}
	}
}

func TestSelfMetricsSchemaAndHead(t *testing.T) {
	a := wsauditstore.Counters{RetentionPasses: 7, RingReloads: 3, ScanErrors: 2, Dropped: 1}
	d, _, c := selfMetricsFixture(t, func() wsauditstore.Counters { return a })
	cold := selfMetricsAnswer(t, d, "")
	if cold.Current.TS != 0 || cold.Current.Runtime != (selfMetricsRuntime{}) || cold.Current.PhysFootprintBytes != 0 || cold.Capabilities.PhysFootprint || cold.Series == nil || len(cold.Series) != 0 || cold.Current.TopFileIOSites == nil {
		t.Fatalf("cold=%+v", cold)
	}
	if c := cold.Current; c.HeapInuseBytes != 0 || c.HeapIdleBytes != 0 || c.HeapReleasedBytes != 0 || c.HeapStacksBytes != 0 || c.GCHeapGoalBytes != 0 || c.GCCyclesTotal != 0 || c.GCHeapLiveBytes != 0 || c.AllocBytesTotal != 0 || c.RuntimeTotalBytes != 0 || c.HeapSysBytes != 0 || c.OtherSysBytes != 0 {
		t.Fatalf("cold runtime=%+v", c)
	}
	// Add a counted site before sampling; the response must use the live map.
	wsstate.CountFileIO("self_metrics_fixture")
	d.selfMetrics.sampler.Sample(c.now())
	a.RetentionPasses += 2
	a.RingReloads++
	c.advance(wsostelemetry.RingBucket)
	d.selfMetrics.sampler.Sample(c.now())
	warm := selfMetricsAnswer(t, d, "").Current
	if warm.HeapAllocBytes == 0 || warm.HeapInuseBytes < warm.HeapAllocBytes || warm.HeapStacksBytes == 0 || warm.GCHeapGoalBytes == 0 || warm.HeapIdleBytes < warm.HeapReleasedBytes || warm.HeapSysBytes != warm.HeapInuseBytes+warm.HeapIdleBytes || warm.RuntimeTotalBytes < warm.HeapSysBytes+warm.HeapStacksBytes || warm.OSStacksBytes+warm.MSpanInuseBytes+warm.MetadataOtherBytes == 0 {
		t.Fatalf("warm runtime=%+v", warm)
	}
	w := selfMetricsRequest(d, "GET", "")
	selfMetricsHeaders(t, w)
	root := selfMetricsKeys(t, w.Body.Bytes(), "pid num_cpu started_at sample_interval_ms window capabilities current series")
	selfMetricsKeys(t, root["capabilities"], "os_cpu os_io_ops os_io_other os_io_bytes io_bytes_kind rss phys_footprint audit")
	current := selfMetricsKeys(t, root["current"], "ts_ms cpu_pct io_read_ops_s io_write_ops_s io_other_ops_s io_read_bytes_s io_write_bytes_s io_other_bytes_s rss_bytes phys_footprint_bytes runtime heap_alloc_bytes heap_inuse_bytes heap_idle_bytes heap_released_bytes heap_stacks_bytes gc_heap_goal_bytes gc_cycles_total gc_heap_live_bytes alloc_bytes_total goroutines runtime_total_bytes heap_sys_bytes mspan_inuse_bytes mspan_free_bytes mcache_inuse_bytes mcache_free_bytes metadata_other_bytes os_stacks_bytes profiling_buckets_bytes other_sys_bytes ws_file_io_ops_s audit_retention_passes audit_ring_reloads totals top_file_io_sites subsystems")
	selfMetricsKeys(t, current["totals"], "file_io_total audit_retention_passes audit_ring_reloads audit_scan_errors audit_dropped")
	subs := selfMetricsKeys(t, current["subsystems"], "streams sessions tracker rationale_corpus audit_store execjob")
	selfMetricsKeys(t, current["runtime"], "gogc_percent gomemlimit_bytes")
	auditInventory := selfMetricsKeys(t, subs["audit_store"], "resident_rings pinned_rings open_append_handles tracked_sessions queued_appends")
	execInventory := selfMetricsKeys(t, subs["execjob"], "resident_jobs running_jobs finished_jobs tombstone_jobs retiring_jobs metadata_bytes ring_ram_bytes ring_cold_bytes ring_jobs")
	for _, inventory := range []map[string]json.RawMessage{auditInventory, execInventory} {
		for k, v := range inventory {
			if string(v) != "0" {
				t.Fatalf("absent inventory %s=%s", k, v)
			}
		}
	}
	for _, k := range []string{"streams", "sessions", "tracker", "rationale_corpus"} {
		v := subs[k]
		if string(v) != "{}" {
			t.Fatalf("absent subsystem=%s", v)
		}
	}
	var sites, series []json.RawMessage
	_ = json.Unmarshal(current["top_file_io_sites"], &sites)
	_ = json.Unmarshal(root["series"], &series)
	if len(sites) == 0 || len(series) != 1 {
		t.Fatalf("sites=%s series=%s", current["top_file_io_sites"], root["series"])
	}
	selfMetricsKeys(t, sites[0], "site count")
	selfMetricsKeys(t, series[0], "ts_ms cpu_pct cpu_pct_max io_read_ops_s io_write_ops_s io_other_ops_s io_ops_s_max io_read_bytes_s io_write_bytes_s rss_bytes heap_alloc_bytes rss_max_bytes gc_heap_goal_bytes gc_heap_live_bytes alloc_bytes_delta goroutines ws_file_io_ops_s ws_file_io_ops_s_max audit_retention_passes audit_ring_reloads")
	out := selfMetricsAnswer(t, d, "")
	if out.PID <= 0 || out.NumCPU <= 0 || out.StartedAt != d.selfMetrics.startedAt.UTC().Format(time.RFC3339) || out.SampleIntervalMS != 5000 || out.Window != "1h" || !out.Capabilities.Audit {
		t.Fatalf("metadata=%+v", out)
	}
	if out.Current.CPUPct != 12.3 || out.Current.IOReadOpsS != 123.4 || out.Current.IOOtherBytesS != 66.6 || out.Series[0].CPUPctMax != 12.3 || out.Series[0].IOOpsSMax != 164.6 || out.Current.AuditRetentionPasses != 2 || out.Current.AuditRingReloads != 1 || out.Current.Totals.AuditScanErrors != 2 || out.Current.Totals.AuditDropped != 1 {
		t.Fatalf("values=%+v", out)
	}
	head := selfMetricsRequest(d, "HEAD", "")
	selfMetricsHeaders(t, head)
	if head.Code != 200 || head.Body.Len() != 0 {
		t.Fatalf("HEAD=%d %s", head.Code, head.Body.String())
	}
}

func TestSelfMetricsValidationAndUnavailable(t *testing.T) {
	d, _, _ := selfMetricsFixture(t, nil)
	for _, tc := range []struct{ query, code string }{{"?window=bad", "bad_window"}, {"?max_points=abc", "bad_max_points"}} {
		w := selfMetricsRequest(d, "GET", tc.query)
		if w.Code != 400 || !strings.Contains(w.Body.String(), tc.code) {
			t.Fatalf("%s: %d %s", tc.query, w.Code, w.Body.String())
		}
	}
	for _, daemon := range []*Daemon{{}, d} {
		if daemon == d {
			d.selfMetrics.close()
		}
		for _, method := range []string{"GET", "HEAD"} {
			w := selfMetricsRequest(daemon, method, "")
			if w.Code != 503 || !strings.Contains(w.Body.String(), "unavailable") {
				t.Fatalf("unavailable=%d %s", w.Code, w.Body.String())
			}
		}
	}
}

func TestSelfMetricsTopSites(t *testing.T) {
	counts := map[string]int64{"file_io_total": 9999, "unrelated": 9999}
	for i := 0; i < 30; i++ {
		counts[fmt.Sprintf("file_io_site:%02d", i)] = int64(i / 2)
	}
	sites := selfMetricsTopSites(counts)
	if len(sites) != 20 || sites[0].Site != "file_io_site:28" || sites[1].Site != "file_io_site:29" || sites[19].Site != "file_io_site:11" {
		t.Fatal(sites)
	}
	if got := selfMetricsTopSites(nil); got == nil || len(got) != 0 {
		t.Fatal(got)
	}
}

func TestSelfMetricsMaxPointsClamps(t *testing.T) {
	d, _, c := selfMetricsFixture(t, nil)
	d.selfMetrics.sampler.Sample(c.now())
	for i := 0; i < wsostelemetry.RingCapacity; i++ {
		c.advance(wsostelemetry.RingBucket)
		d.selfMetrics.sampler.Sample(c.now())
	}
	for _, tc := range []struct {
		query string
		want  int
	}{{"?window=24h&max_points=1", 10}, {"?window=24h&max_points=100000", 720}, {"?window=24h", 240}, {"?window=24h&max_points=", 240}} {
		if out := selfMetricsAnswer(t, d, tc.query); len(out.Series) != tc.want {
			t.Fatalf("%s: points=%d want %d", tc.query, len(out.Series), tc.want)
		}
	}
}

func startSelfMetricsLoop(t *testing.T, m *selfMetricsManager) func() {
	t.Helper()
	stop := make(chan struct{})
	var once sync.Once
	shutdown := func() { once.Do(func() { close(stop) }); wstestutil.WaitSignal(t, "self metrics loop joined", m.done) }
	t.Cleanup(shutdown)
	go m.run(stop)
	return shutdown
}

func TestSelfMetricsRunZeroFileIOAndNilAudit(t *testing.T) {
	// No real daemon or parallel fixtures: global wrapper counts isolate this loop.
	d, s, c := selfMetricsFixture(t, nil)
	stop := startSelfMetricsLoop(t, d.selfMetrics)
	c.wantDelay(t, wsostelemetry.RingBucket) // baseline completed
	if out := selfMetricsAnswer(t, d, ""); out.Current.TS != 0 || len(out.Series) != 0 {
		t.Fatalf("baseline=%+v", out)
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 5; i++ {
		c.advance(wsostelemetry.RingBucket)
		c.ticks <- c.now()
		c.wantDelay(t, wsostelemetry.RingBucket)
		out := selfMetricsAnswer(t, d, "?window=15m&max_points=720")
		if out.Current.TS != c.now().UnixMilli() || len(out.Series) != i+1 || out.Current.CPUPct != 12.3 {
			t.Fatalf("tick=%+v", out)
		}
		raw, _ := json.Marshal(out)
		var decoded map[string]any
		_ = json.Unmarshal(raw, &decoded)
		if out.Current.Subsystems.AuditStore != (wsauditstore.Inventory{}) || out.Current.Subsystems.Execjob != (execjob.HostedInventory{}) {
			t.Fatalf("unbound inventory=%+v", out.Current.Subsystems)
		}
		if out.Capabilities.Audit {
			t.Fatal("nil audit advertised")
		}
		var check func(any)
		check = func(v any) {
			switch value := v.(type) {
			case map[string]any:
				for k, child := range value {
					if (k == "audit_retention_passes" || k == "audit_ring_reloads" || k == "audit_scan_errors" || k == "audit_dropped") && child != float64(0) {
						t.Fatalf("%s=%v", k, child)
					}
					check(child)
				}
			case []any:
				for _, child := range value {
					check(child)
				}
			}
		}
		check(decoded)
	}
	if after := wsstate.FileIOCounters()["file_io_total"]; after != before {
		t.Fatalf("steady-state file I/O %d -> %d", before, after)
	}
	stop()
	wstestutil.WaitSignal(t, "self metrics timer stopped", c.stopped)
	if s.reads != 6 || s.closes != 1 {
		t.Fatalf("reads=%d closes=%d", s.reads, s.closes)
	}
	d.selfMetrics.close()
	if s.closes != 1 {
		t.Fatalf("duplicate close=%d", s.closes)
	}
}

func TestSelfMetricsStopBeforeBaseline(t *testing.T) {
	d, s, _ := selfMetricsFixture(t, nil)
	stop := make(chan struct{})
	close(stop)
	go d.selfMetrics.run(stop)
	wstestutil.WaitSignal(t, "stopped self metrics joined", d.selfMetrics.done)
	if s.reads != 0 || s.closes != 1 {
		t.Fatalf("reads=%d closes=%d", s.reads, s.closes)
	}
}

func TestSelfMetricsPublicHandlerAndDaemonCurl(t *testing.T) {
	for _, lan := range []bool{false, true} {
		t.Run(fmt.Sprintf("lan=%v", lan), func(t *testing.T) {
			options := []func(*DaemonOptions){func(o *DaemonOptions) { o.Pprof = false }}
			if lan {
				options = append(options, lanMode)
			}
			f := startPageFixture(t, options...)
			local := viewer{peer: "127.0.0.1:1234", host: "localhost"}
			for _, method := range []string{"GET", "HEAD"} {
				rec := serve(f.d, local, method, SelfMetricsPath, "")
				if rec.Code != 200 {
					t.Fatalf("%s=%d %s", method, rec.Code, rec.Body.String())
				}
				selfMetricsHeaders(t, rec)
				if method == "HEAD" && rec.Body.Len() != 0 {
					t.Fatalf("HEAD body=%s", rec.Body.String())
				}
			}
			rec := serve(f.d, local, "POST", SelfMetricsPath, "")
			if rec.Code != 401 {
				t.Fatalf("anonymous POST=%d %s", rec.Code, rec.Body.String())
			}
			local.localCookie = true
			rec = serve(f.d, local, "POST", SelfMetricsPath, "")
			if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
				t.Fatalf("authenticated POST=%d %v", rec.Code, rec.Header())
			}
			creds := []struct{ query, cookie string }{{}}
			if lan {
				token := readLANToken(t, f.dir)
				creds = append(creds, struct{ query, cookie string }{query: token}, struct{ query, cookie string }{cookie: token})
			}
			for _, v := range []viewer{{peer: "192.0.2.1:1234", host: "localhost"}, {peer: "127.0.0.1:1234", host: "remote.invalid"}} {
				for _, cred := range creds {
					v.query, v.cookie = cred.query, cred.cookie
					rec = serve(f.d, v, "GET", SelfMetricsPath, "")
					if rec.Code != 403 || !strings.Contains(rec.Body.String(), "forbidden") {
						t.Fatalf("remote=%+v status=%d body=%s", v, rec.Code, rec.Body.String())
					}
					// Local mode's outer hostGuard rejects foreign Host before accessGuard.
					if (lan || v.host == "localhost") && rec.Header().Get("Cache-Control") != "no-store" {
						t.Fatalf("metrics guard cache policy=%v", rec.Header())
					}
				}
			}
			for _, header := range []struct{ key, value string }{{"Origin", "https://foreign.invalid"}, {"Sec-Fetch-Site", "cross-site"}} {
				req := httptest.NewRequest("GET", "http://localhost"+SelfMetricsPath, nil)
				req.RemoteAddr = "127.0.0.1:1234"
				req.Header.Set(header.key, header.value)
				rec := httptest.NewRecorder()
				f.d.Handler().ServeHTTP(rec, req)
				if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
					t.Fatalf("%s=%d %s", header.key, rec.Code, rec.Body.String())
				}
			}
			response, err := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: "GET", Path: SelfMetricsPath})
			if err != nil || response.Status != 200 || !json.Valid([]byte(response.Body)) {
				t.Fatalf("curl=%+v err=%v", response, err)
			}
			manager := f.d.selfMetrics
			f.d.Close()
			wstestutil.WaitSignal(t, "daemon self metrics joined", manager.done)
			if rec := selfMetricsRequest(f.d, "GET", ""); rec.Code != 503 {
				t.Fatalf("after daemon close=%d", rec.Code)
			}
		})
	}
}

// blockedSelfMetricsWriter stalls every body write until released, modeling a
// slow local reader. The handler must not hold the manager mutex across the
// write, or close() would block on client throughput.
type blockedSelfMetricsWriter struct {
	httptest.ResponseRecorder
	entered, release chan struct{}
	once             sync.Once
}

func (w *blockedSelfMetricsWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	<-w.release
	return w.ResponseRecorder.Write(p)
}

func TestSelfMetricsCloseDuringStalledWrite(t *testing.T) {
	d, _, c := selfMetricsFixture(t, nil)
	d.selfMetrics.sampler.Sample(c.now())
	w := &blockedSelfMetricsWriter{entered: make(chan struct{}), release: make(chan struct{})}
	r := httptest.NewRequest("GET", "http://127.0.0.1"+SelfMetricsPath, nil)
	r.RemoteAddr = "127.0.0.1:1234"
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.handleSelfMetrics(w, r)
	}()
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(w.release) }) }
	t.Cleanup(func() {
		release()
		wstestutil.WaitSignal(t, "stalled metrics handler joined", done)
	})
	wstestutil.WaitSignal(t, "handler entered body write", w.entered)
	closed := make(chan struct{})
	go func() {
		d.selfMetrics.close()
		close(closed)
	}()
	// close() must complete while the body write is still blocked: daemon
	// shutdown waits on done before HTTP Shutdown and must not depend on
	// client throughput.
	wstestutil.WaitSignal(t, "close completed during stalled write", closed)
	release()
	wstestutil.WaitSignal(t, "handler joined after release", done)
	if w.Code != 200 {
		t.Fatalf("status=%d", w.Code)
	}
}

func TestSelfMetricsStopWinsQueuedTick(t *testing.T) {
	d, s, c := selfMetricsFixture(t, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	d.selfMetrics.clock.timer = func(delay time.Duration) lockMetricsTimer {
		timer := c.clock().timer(delay)
		close(entered)
		<-release
		return timer
	}
	stop := make(chan struct{})
	var stopOnce sync.Once
	shutdown := func() {
		stopOnce.Do(func() { close(stop) })
		unblock()
		wstestutil.WaitSignal(t, "self metrics raced shutdown joined", d.selfMetrics.done)
	}
	t.Cleanup(shutdown)
	go d.selfMetrics.run(stop)
	wstestutil.WaitSignal(t, "baseline reached timer construction", entered)
	c.advance(wsostelemetry.RingBucket)
	c.ticks <- c.now()
	shutdown() // release the loop with both stop and tick already ready
	if s.reads != 1 || s.closes != 1 {
		t.Fatalf("reads=%d closes=%d", s.reads, s.closes)
	}
}

func TestSelfMetricsRationaleCorpusCounters(t *testing.T) {
	d, _, _ := selfMetricsFixture(t, nil)
	corpus := func() string {
		t.Helper()
		var body struct {
			Current struct {
				Subsystems map[string]json.RawMessage
			}
		}
		w := selfMetricsRequest(d, "GET", "")
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
			t.Fatalf("metrics: %d %s", w.Code, w.Body.String())
		}
		return string(body.Current.Subsystems["rationale_corpus"])
	}
	d.rationaleCorpusCache = selfMetricsRecordCacheSource{counts: map[string]int64{"entries": 1, "bytes": 2048}}
	if got := corpus(); got != `{"bytes":2048,"entries":1}` {
		t.Fatalf("rationale_corpus=%s", got)
	}
	d.rationaleCorpusCache = selfMetricsRecordCacheSource{}
	if got := corpus(); got != "{}" {
		t.Fatalf("nil counters rationale_corpus=%s", got)
	}
}

type selfMetricsRecordCacheSource struct {
	*fakeSource
	counts map[string]int64
}

func (s selfMetricsRecordCacheSource) Counters() map[string]int64 { return s.counts }

func TestSelfMetricsSessionRecordCacheCounters(t *testing.T) {
	d, _, _ := selfMetricsFixture(t, nil)
	counts := map[string]int64{
		"record_cache_hits":          11,
		"record_cache_misses":        12,
		"record_cache_revalidated":   13,
		"record_cache_entries":       14,
		"record_cache_bytes":         15,
		"record_cache_evictions":     16,
		"record_cache_invalidations": 17,
	}
	d.source = selfMetricsRecordCacheSource{fakeSource: newFakeSource(), counts: counts}
	if got := selfMetricsAnswer(t, d, "").Current.Subsystems.Sessions; !reflect.DeepEqual(got, counts) {
		t.Fatalf("sessions counters=%v, want %v", got, counts)
	}
}

func TestSelfMetricsCurrentUsesNewestRuntime(t *testing.T) {
	clock := newMetricsFakeClock()
	var n uint64
	d := &Daemon{selfMetrics: newSelfMetricsManager(&selfMetricsFakeCollector{}, nil, clock.clock())}
	d.selfMetrics.sampler = wsostelemetry.NewSelfSampler(wsostelemetry.SelfSources{
		Collector: &selfMetricsFakeCollector{},
		Runtime: func() wsostelemetry.SelfRuntime {
			n++
			return wsostelemetry.SelfRuntime{GCHeapLiveBytes: n * 10, AllocBytesTotal: n * 1000}
		},
	}, wsostelemetry.RingBucket, wsostelemetry.RingCapacity)
	t.Cleanup(d.selfMetrics.close)
	for i := 0; i < 3; i++ {
		d.selfMetrics.sampler.Sample(clock.now())
		clock.advance(wsostelemetry.RingBucket)
	}
	// One point per bucket, so the two stored samples stay separate.
	out := selfMetricsAnswer(t, d, "?window=15m&max_points=720")
	if out.Current.GCHeapLiveBytes != 30 || out.Current.AllocBytesTotal != 3000 {
		t.Fatalf("current=%+v", out.Current)
	}
	if len(out.Series) != 2 || out.Series[1].GCHeapLiveBytes != 30 || out.Series[1].AllocBytesDelta != 1000 {
		t.Fatalf("series=%+v", out.Series)
	}
}

type selfMetricsFootprintCollector struct {
	selfMetricsFakeCollector
	footprint uint64
}

func (c *selfMetricsFootprintCollector) Capabilities() wsostelemetry.SelfCapabilities {
	caps := c.selfMetricsFakeCollector.Capabilities()
	caps.PhysFootprint = true
	return caps
}

func (c *selfMetricsFootprintCollector) Read() (wsostelemetry.SelfReading, error) {
	r, err := c.selfMetricsFakeCollector.Read()
	r.PhysFootprintBytes = c.footprint
	return r, err
}

func TestSelfMetricsNewestGCAndFootprint(t *testing.T) {
	clock := newMetricsFakeClock()
	collector := &selfMetricsFootprintCollector{}
	var rt wsostelemetry.SelfRuntime
	m := newSelfMetricsManager(collector, nil, clock.clock())
	// Replace the unused sampler before any reads, retaining the same collector.
	m.sampler = wsostelemetry.NewSelfSampler(wsostelemetry.SelfSources{
		Collector: collector,
		Runtime:   func() wsostelemetry.SelfRuntime { return rt },
	}, wsostelemetry.RingBucket, wsostelemetry.RingCapacity)
	d := &Daemon{selfMetrics: m}
	t.Cleanup(m.close)
	cold := selfMetricsAnswer(t, d, "")
	if !cold.Capabilities.PhysFootprint || cold.Current.PhysFootprintBytes != 0 || cold.Current.Runtime != (selfMetricsRuntime{}) {
		t.Fatalf("cold=%+v", cold)
	}
	m.sampler.Sample(clock.now())
	// Raw uint64 fixtures beyond float64 precision, with no assumption about
	// runtime-specific sentinels. The second sample replaces the same bucket.
	for i, tc := range []struct {
		advance                time.Duration
		gogc, limit, footprint uint64
		points                 int
	}{
		{wsostelemetry.RingBucket, 125, 123456789, 4096, 1},
		{time.Millisecond, ^uint64(0), ^uint64(0) - 1, 8192, 1},
		{wsostelemetry.RingBucket, 0, 0, 0, 2},
	} {
		rt = wsostelemetry.SelfRuntime{
			GOGCPercent: tc.gogc, GOMEMLIMITBytes: tc.limit,
			GCHeapLiveBytes: uint64(i+1) * 10, AllocBytesTotal: uint64(i+1) * 1000,
		}
		collector.footprint = tc.footprint
		clock.advance(tc.advance)
		if _, ok := m.sampler.Sample(clock.now()); !ok {
			t.Fatal("sample rejected")
		}
		// A GET must read retained samples, rather than resampling the sources.
		rt.GOGCPercent, rt.GOMEMLIMITBytes = 7, 8
		collector.footprint = 9
		beforeReads := collector.reads
		for j := 0; j < 2; j++ {
			out := selfMetricsAnswer(t, d, "?window=15m&max_points=720")
			if out.Current.Runtime != (selfMetricsRuntime{GOGCPercent: tc.gogc, GOMEMLIMITBytes: tc.limit}) ||
				out.Current.PhysFootprintBytes != tc.footprint || out.Current.RSSBytes != 1024 ||
				!out.Capabilities.PhysFootprint || out.Current.GCHeapLiveBytes != uint64(i+1)*10 ||
				out.Current.AllocBytesTotal != uint64(i+1)*1000 || len(out.Series) != tc.points {
				t.Fatalf("sample %d: %+v", i, out)
			}
			raw := selfMetricsRequest(d, "GET", "").Body.Bytes()
			var decoded struct {
				Current struct{ Runtime map[string]json.RawMessage }
				Series  []map[string]json.RawMessage
			}
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			if string(decoded.Current.Runtime["gogc_percent"]) != fmt.Sprint(tc.gogc) ||
				string(decoded.Current.Runtime["gomemlimit_bytes"]) != fmt.Sprint(tc.limit) {
				t.Fatalf("raw GC values=%s", raw)
			}
			for _, point := range decoded.Series {
				for _, key := range []string{"runtime", "gogc_percent", "gomemlimit_bytes", "phys_footprint_bytes", "subsystems"} {
					if _, present := point[key]; present {
						t.Fatalf("current-only field %q in history", key)
					}
				}
			}
		}
		if collector.reads != beforeReads {
			t.Fatal("GET sampled the collector")
		}
	}
}

func TestSelfMetricsInventoryLateBindingReadOnly(t *testing.T) {
	counters := wsauditstore.Counters{RetentionPasses: 17, RingReloads: 19, ScanErrors: 23, Dropped: 29}
	d, collector, _ := selfMetricsFixture(t, func() wsauditstore.Counters { return counters })
	worktreeCounts, sessionCounts := map[string]int{"worktree": 31}, map[string]int{"session": 37}
	hudCalls := 0
	d.execJobs = func() map[string]int { hudCalls++; return worktreeCounts }
	d.hostedExecJobs = func() map[string]int { hudCalls++; return sessionCounts }
	if got := selfMetricsAnswer(t, d, "").Current.Subsystems; got.Execjob != (execjob.HostedInventory{}) || got.AuditStore != (wsauditstore.Inventory{}) {
		t.Fatalf("unbound=%+v", got)
	}
	audit := wsauditstore.Inventory{ResidentRings: 5, PinnedRings: 2, OpenAppendHandles: 3, TrackedSessions: 11, QueuedAppends: 7}
	hosted := execjob.HostedInventory{
		ResidentJobs: 13, RunningJobs: 8, FinishedJobs: 5, TombstoneJobs: 2, RetiringJobs: 3,
		MetadataBytes: 12345, RingRAMBytes: 23456, RingColdBytes: 34567, RingJobs: 9,
	}
	auditCalls, execCalls := 0, 0
	d.selfMetrics.auditInventory = func() wsauditstore.Inventory { auditCalls++; return audit }
	d.SetExecInventory(func() execjob.HostedInventory { execCalls++; return hosted })
	beforeIO, beforeCounters := wsstate.FileIOCounters(), counters
	beforeAudit, beforeHosted := audit, hosted
	for i := 0; i < 10; i++ {
		out := selfMetricsAnswer(t, d, "")
		if !out.Capabilities.Audit || out.Current.Subsystems.AuditStore != audit || out.Current.Subsystems.Execjob != hosted {
			t.Fatalf("bound=%+v", out)
		}
		if out.Current.Totals.AuditRetentionPasses != counters.RetentionPasses || out.Current.Totals.AuditRingReloads != counters.RingReloads ||
			out.Current.Totals.AuditScanErrors != counters.ScanErrors || out.Current.Totals.AuditDropped != counters.Dropped {
			t.Fatalf("counters=%+v", out.Current.Totals)
		}
	}
	if auditCalls != 10 || execCalls != 10 || collector.reads != 0 ||
		counters != beforeCounters || audit != beforeAudit || hosted != beforeHosted || hudCalls != 0 {
		t.Fatalf("read side effects: audit=%d exec=%d collector=%d HUD=%d", auditCalls, execCalls, collector.reads, hudCalls)
	}
	if afterIO := wsstate.FileIOCounters(); !reflect.DeepEqual(afterIO, beforeIO) {
		t.Fatalf("GET performed file operations: before=%v after=%v", beforeIO, afterIO)
	}
	d.SetExecInventory(nil)
	if got := selfMetricsAnswer(t, d, "").Current.Subsystems; got.Execjob != (execjob.HostedInventory{}) || got.AuditStore != audit {
		t.Fatalf("cleared=%+v", got)
	}
	// Non-nil providers may also report idle zeros; audit availability remains
	// represented by the existing capability, independently of inventory values.
	audit, hosted = wsauditstore.Inventory{}, execjob.HostedInventory{}
	d.SetExecInventory(func() execjob.HostedInventory { return hosted })
	out := selfMetricsAnswer(t, d, "")
	if !out.Capabilities.Audit || out.Current.Subsystems.AuditStore != audit || out.Current.Subsystems.Execjob != hosted {
		t.Fatalf("idle=%+v", out)
	}
	d.SetExecInventory(nil)
	if hudCalls != 0 || !reflect.DeepEqual(d.execJobs(), worktreeCounts) || !reflect.DeepEqual(d.hostedExecJobs(), sessionCounts) || hudCalls != 2 {
		t.Fatal("inventory binding changed or invoked HUD callbacks")
	}
}

func TestSelfMetricsHeadAndGatesSkipInventory(t *testing.T) {
	auditCalls, inventoryCalls := 0, 0
	d, collector, _ := selfMetricsFixture(t, func() wsauditstore.Counters { auditCalls++; return wsauditstore.Counters{} })
	d.selfMetrics.auditInventory = func() wsauditstore.Inventory { inventoryCalls++; return wsauditstore.Inventory{} }
	d.SetExecInventory(func() execjob.HostedInventory { inventoryCalls++; return execjob.HostedInventory{} })
	for _, tc := range []struct {
		name, method, query, header, value string
		status                             int
	}{
		{name: "head", method: "HEAD", status: 200},
		{name: "method", method: "POST", status: 405},
		{name: "origin", method: "GET", header: "Origin", value: "https://foreign.invalid", status: 405},
		{name: "fetch", method: "GET", header: "Sec-Fetch-Site", value: "cross-site", status: 405},
		{name: "window", method: "GET", query: "?window=invalid", status: 400},
		{name: "points", method: "GET", query: "?max_points=invalid", status: 400},
		{name: "remote", method: "GET", status: 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "http://localhost"+SelfMetricsPath+tc.query, nil)
			r.RemoteAddr = "127.0.0.1:1234"
			if tc.name == "remote" {
				r.RemoteAddr = "192.0.2.1:1234"
			}
			if tc.header != "" {
				r.Header.Set(tc.header, tc.value)
			}
			w := httptest.NewRecorder()
			before := wsstate.FileIOCounters()
			d.handleSelfMetrics(w, r)
			if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("response=%d headers=%v body=%s", w.Code, w.Header(), w.Body.String())
			}
			if tc.method == "HEAD" {
				selfMetricsHeaders(t, w)
				if w.Body.Len() != 0 {
					t.Fatalf("HEAD body=%s", w.Body.String())
				}
			}
			if auditCalls != 0 || inventoryCalls != 0 || collector.reads != 0 {
				t.Fatalf("hooks invoked: audit=%d inventory=%d collector=%d", auditCalls, inventoryCalls, collector.reads)
			}
			if after := wsstate.FileIOCounters(); !reflect.DeepEqual(after, before) {
				t.Fatalf("request performed file operations: before=%v after=%v", before, after)
			}
		})
	}
	selfMetricsAnswer(t, d, "")
	if auditCalls != 1 || inventoryCalls != 2 {
		t.Fatalf("GET hooks: audit=%d inventory=%d", auditCalls, inventoryCalls)
	}
}

func TestSelfMetricsInventoryConcurrentRebinding(t *testing.T) {
	d, _, _ := selfMetricsFixture(t, nil)
	old := execjob.HostedInventory{ResidentJobs: 7, RunningJobs: 3, FinishedJobs: 4, RingColdBytes: 12345}
	newest := execjob.HostedInventory{ResidentJobs: 11, RunningJobs: 5, FinishedJobs: 6, RingRAMBytes: 23456}
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	d.SetExecInventory(func() execjob.HostedInventory { close(entered); <-release; return old })
	var response *httptest.ResponseRecorder
	go func() { defer close(finished); response = selfMetricsRequest(d, "GET", "") }()
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "in-flight inventory request joined", finished) })
	wstestutil.WaitSignal(t, "old inventory hook entered", entered)
	// Rebinding must finish while the old provider is still executing.
	bound := make(chan struct{})
	go func() { d.SetExecInventory(func() execjob.HostedInventory { return newest }); close(bound) }()
	wstestutil.WaitSignal(t, "replacement inventory published", bound)
	if got := selfMetricsAnswer(t, d, "").Current.Subsystems.Execjob; got != newest {
		t.Fatalf("replacement=%+v", got)
	}
	d.SetExecInventory(nil)
	if got := selfMetricsAnswer(t, d, "").Current.Subsystems.Execjob; got != (execjob.HostedInventory{}) {
		t.Fatalf("cleared=%+v", got)
	}
	unblock()
	wstestutil.WaitSignal(t, "old inventory request completed", finished)
	var out selfMetricsResponse
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &out) != nil || out.Current.Subsystems.Execjob != old {
		t.Fatalf("in-flight=%d %s", response.Code, response.Body.String())
	}
}
