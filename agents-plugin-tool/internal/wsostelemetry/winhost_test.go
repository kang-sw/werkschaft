package wsostelemetry

import (
	"math"
	"sync"
	"testing"
	"time"
)

type fakeWinHost struct {
	mu sync.Mutex

	cpuOK         bool
	idle, k, u    uint64
	memOK         bool
	total, avail  uint64
	pdhAvail      bool
	openOK        bool
	addFailPath   string
	collectOK     bool
	readOK        bool
	writeOK       bool
	readVal       float64
	writeVal      float64
	nextQuery     uintptr
	nextCounter   uintptr
	readCounter   uintptr
	writeCounter  uintptr
	addedPaths    []string
	closedQueries []uintptr

	availCalls   int
	openCalls    int
	addCalls     int
	collectCalls int
	formatCalls  int
	closeCalls   int
}

func newFakeWinHost() *fakeWinHost {
	return &fakeWinHost{
		cpuOK:       true,
		idle:        1000,
		k:           1500,
		u:           500,
		memOK:       true,
		total:       1000,
		avail:       250,
		pdhAvail:    true,
		openOK:      true,
		collectOK:   true,
		readOK:      true,
		writeOK:     true,
		readVal:     1024.5,
		writeVal:    2048.25,
		nextQuery:   100,
		nextCounter: 200,
	}
}

func (f *fakeWinHost) ops() winHostOps {
	return winHostOps{
		systemTimes: func() (uint64, uint64, uint64, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.idle, f.k, f.u, f.cpuOK
		},
		memoryStatus: func() (uint64, uint64, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.total, f.avail, f.memOK
		},
		pdhAvailable: func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.availCalls++
			return f.pdhAvail
		},
		pdhOpen: func() (uintptr, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.openCalls++
			if !f.openOK {
				return 0, false
			}
			f.nextQuery++
			return f.nextQuery, true
		},
		pdhAddCounter: func(_ uintptr, path string) (uintptr, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.addCalls++
			f.addedPaths = append(f.addedPaths, path)
			if f.addFailPath == path {
				return 0, false
			}
			f.nextCounter++
			if path == pdhDiskReadCounter {
				f.readCounter = f.nextCounter
			} else if path == pdhDiskWriteCounter {
				f.writeCounter = f.nextCounter
			}
			return f.nextCounter, true
		},
		pdhCollect: func(query uintptr) bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.collectCalls++
			return f.collectOK && query != 0
		},
		pdhFormatted: func(counter uintptr) (float64, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.formatCalls++
			switch counter {
			case f.readCounter:
				return f.readVal, f.readOK
			case f.writeCounter:
				return f.writeVal, f.writeOK
			default:
				return 0, false
			}
		},
		pdhClose: func(query uintptr) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.closeCalls++
			f.closedQueries = append(f.closedQueries, query)
		},
	}
}

func TestWinHostSamplerCPUAndMemory(t *testing.T) {
	f := newFakeWinHost()
	s := newWinHostSampler(f.ops())
	defer s.Close()

	now := time.Unix(100, 0)
	p := s.Sample(now, false)
	if p.Status != StatusOK || p.CPUPct != 0 || p.MemTotalBytes != 1000 || p.MemUsedBytes != 750 || p.Disk || p.DiskUnavailableReason != "" {
		t.Fatalf("first sample: %+v", p)
	}
	near(t, p.MemPct, 75)
	if f.availCalls != 0 || f.openCalls != 0 {
		t.Fatalf("disk=false touched PDH: avail=%d open=%d", f.availCalls, f.openCalls)
	}

	// Delta kernel=700, idle=400, user=300 => total=1000, busy=(700-400)+300=600 => 60%.
	f.idle += 400
	f.k += 700
	f.u += 300
	p = s.Sample(now.Add(time.Second), false)
	if p.Status != StatusOK {
		t.Fatalf("second sample: %+v", p)
	}
	near(t, p.CPUPct, 60)

	// Kernel < idle is rejected as invalid CPU reading while retaining memory values.
	f.idle = 5000
	f.k = 4000
	p = s.Sample(now.Add(2*time.Second), false)
	if p.Status != StatusUnavailable || p.MemTotalBytes != 1000 {
		t.Fatalf("kernel<idle sample: %+v", p)
	}

	// Memory failure marks host unavailable independently of CPU.
	f.idle, f.k, f.u = 5000, 6000, 1000
	f.avail = 1200 // avail > total is invalid
	p = s.Sample(now.Add(3*time.Second), false)
	if p.Status != StatusUnavailable || p.MemTotalBytes != 0 {
		t.Fatalf("invalid memory sample: %+v", p)
	}

	// Disk failure leaves CPU/memory StatusOK.
	f.avail = 250
	f.openOK = false
	p = s.Sample(now.Add(4*time.Second), true)
	if p.Status != StatusOK || !p.Disk || p.DiskUnavailableReason != DiskOpenFailed {
		t.Fatalf("disk failure degraded host: %+v", p)
	}
}

func TestWinHostSamplerPDHWarmupReuseAndSuccess(t *testing.T) {
	f := newFakeWinHost()
	s := newWinHostSampler(f.ops())

	now := time.Unix(200, 0)
	// First disk=true opens PDH, registers both English counters, collects baseline,
	// and returns DiskWarmingUp without formatting the baseline sample.
	p := s.Sample(now, true)
	if p.Status != StatusOK || !p.Disk || p.DiskUnavailableReason != DiskWarmingUp || p.DiskReadBps != 0 || p.DiskWriteBps != 0 {
		t.Fatalf("warmup sample: %+v", p)
	}
	if f.openCalls != 1 || f.addCalls != 2 || f.collectCalls != 1 || f.formatCalls != 0 {
		t.Fatalf("warmup calls: open=%d add=%d collect=%d format=%d", f.openCalls, f.addCalls, f.collectCalls, f.formatCalls)
	}
	if len(f.addedPaths) != 2 || f.addedPaths[0] != pdhDiskReadCounter || f.addedPaths[1] != pdhDiskWriteCounter {
		t.Fatalf("counter paths: %v", f.addedPaths)
	}

	// Within hostMinInterval (500ms), reuse cached warm-up without touching PDH.
	p = s.Sample(now.Add(499*time.Millisecond), true)
	if p.DiskUnavailableReason != DiskWarmingUp || f.collectCalls != 1 || f.formatCalls != 0 {
		t.Fatalf("warmup reuse: %+v collect=%d format=%d", p, f.collectCalls, f.formatCalls)
	}

	// At hostMinInterval boundary, second collect formats read/write rates.
	p = s.Sample(now.Add(hostMinInterval), true)
	if p.Status != StatusOK || p.DiskUnavailableReason != "" {
		t.Fatalf("ready sample: %+v", p)
	}
	near(t, p.DiskReadBps, 1024.5)
	near(t, p.DiskWriteBps, 2048.25)
	if f.openCalls != 1 || f.collectCalls != 2 || f.formatCalls != 2 {
		t.Fatalf("ready calls: open=%d collect=%d format=%d", f.openCalls, f.collectCalls, f.formatCalls)
	}

	// Within hostMinInterval after ready, reuse cached rates without re-collecting.
	f.readVal, f.writeVal = 9999, 8888
	p = s.Sample(now.Add(hostMinInterval+200*time.Millisecond), true)
	if p.DiskUnavailableReason != "" || f.collectCalls != 2 || f.formatCalls != 2 {
		t.Fatalf("rate reuse: %+v collect=%d format=%d", p, f.collectCalls, f.formatCalls)
	}
	near(t, p.DiskReadBps, 1024.5)
	near(t, p.DiskWriteBps, 2048.25)

	// Next interval picks up updated formatted rates.
	p = s.Sample(now.Add(2*hostMinInterval), true)
	if p.DiskUnavailableReason != "" || f.collectCalls != 3 || f.formatCalls != 4 {
		t.Fatalf("updated sample: %+v collect=%d format=%d", p, f.collectCalls, f.formatCalls)
	}
	near(t, p.DiskReadBps, 9999)
	near(t, p.DiskWriteBps, 8888)

	// Close releases the held query handle once and is idempotent.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if f.closeCalls != 1 {
		t.Fatalf("closeCalls=%d want 1", f.closeCalls)
	}
	p = s.Sample(now.Add(3*time.Second), true)
	if p.Status != StatusUnavailable || p.DiskUnavailableReason != DiskOpenFailed || f.openCalls != 1 || f.collectCalls != 3 {
		t.Fatalf("closed sample: %+v open=%d collect=%d", p, f.openCalls, f.collectCalls)
	}
	p = s.Sample(now.Add(4*time.Second), false)
	if p.Status != StatusUnavailable || p.DiskUnavailableReason != "" {
		t.Fatalf("closed disk=false sample: %+v", p)
	}
}

func TestWinHostSamplerPDHOpenFailureAnd60sRetry(t *testing.T) {
	cases := []struct {
		name           string
		breakOpen      func(*fakeWinHost)
		fixOpen        func(*fakeWinHost)
		wantCloseOnErr int
	}{
		{
			name:           "pdh_dll_unavailable",
			breakOpen:      func(f *fakeWinHost) { f.pdhAvail = false },
			fixOpen:        func(f *fakeWinHost) { f.pdhAvail = true },
			wantCloseOnErr: 0,
		},
		{
			name:           "open_query_failed",
			breakOpen:      func(f *fakeWinHost) { f.openOK = false },
			fixOpen:        func(f *fakeWinHost) { f.openOK = true },
			wantCloseOnErr: 0,
		},
		{
			name:           "add_read_counter_failed_closes_query",
			breakOpen:      func(f *fakeWinHost) { f.addFailPath = pdhDiskReadCounter },
			fixOpen:        func(f *fakeWinHost) { f.addFailPath = "" },
			wantCloseOnErr: 1,
		},
		{
			name:           "add_write_counter_failed_closes_query",
			breakOpen:      func(f *fakeWinHost) { f.addFailPath = pdhDiskWriteCounter },
			fixOpen:        func(f *fakeWinHost) { f.addFailPath = "" },
			wantCloseOnErr: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeWinHost()
			tc.breakOpen(f)
			s := newWinHostSampler(f.ops())
			defer s.Close()

			t0 := time.Unix(1000, 0)
			p := s.Sample(t0, true)
			if p.Status != StatusOK || p.DiskUnavailableReason != DiskOpenFailed {
				t.Fatalf("initial failure: %+v", p)
			}
			if f.availCalls != 1 || f.closeCalls != tc.wantCloseOnErr {
				t.Fatalf("initial failure calls: avail=%d close=%d wantClose=%d", f.availCalls, f.closeCalls, tc.wantCloseOnErr)
			}

			// Fix the underlying PDH issue; sampler must still respect the 60s backoff.
			tc.fixOpen(f)
			for _, offset := range []time.Duration{time.Second, 30 * time.Second, 60*time.Second - time.Millisecond} {
				p = s.Sample(t0.Add(offset), true)
				if p.Status != StatusOK || p.DiskUnavailableReason != DiskOpenFailed || f.availCalls != 1 {
					t.Fatalf("backoff at %v: %+v avail=%d", offset, p, f.availCalls)
				}
			}

			// At exact 60s boundary, retry succeeds and enters warm-up.
			p = s.Sample(t0.Add(pdhRetryInterval), true)
			if p.Status != StatusOK || p.DiskUnavailableReason != DiskWarmingUp || f.availCalls != 2 {
				t.Fatalf("retry at 60s: %+v avail=%d", p, f.availCalls)
			}

			// After hostMinInterval, second collect produces formatted disk rates.
			p = s.Sample(t0.Add(pdhRetryInterval+hostMinInterval), true)
			if p.Status != StatusOK || p.DiskUnavailableReason != "" {
				t.Fatalf("post-retry ready: %+v", p)
			}
			near(t, p.DiskReadBps, f.readVal)
			near(t, p.DiskWriteBps, f.writeVal)
		})
	}
}

func TestWinHostSamplerPDHRuntimeFailureAnd60sRetry(t *testing.T) {
	cases := []struct {
		name    string
		fault   func(*fakeWinHost)
		recover func(*fakeWinHost)
	}{
		{
			name:    "collect_failed",
			fault:   func(f *fakeWinHost) { f.collectOK = false },
			recover: func(f *fakeWinHost) { f.collectOK = true },
		},
		{
			name:    "format_read_failed",
			fault:   func(f *fakeWinHost) { f.readOK = false },
			recover: func(f *fakeWinHost) { f.readOK = true },
		},
		{
			name:    "format_write_failed",
			fault:   func(f *fakeWinHost) { f.writeOK = false },
			recover: func(f *fakeWinHost) { f.writeOK = true },
		},
		{
			name:    "format_nan",
			fault:   func(f *fakeWinHost) { f.readVal = math.NaN() },
			recover: func(f *fakeWinHost) { f.readVal = 512 },
		},
		{
			name:    "format_pos_inf",
			fault:   func(f *fakeWinHost) { f.writeVal = math.Inf(1) },
			recover: func(f *fakeWinHost) { f.writeVal = 768 },
		},
		{
			name:    "format_neg_inf",
			fault:   func(f *fakeWinHost) { f.readVal = math.Inf(-1) },
			recover: func(f *fakeWinHost) { f.readVal = 512 },
		},
		{
			name:    "format_negative",
			fault:   func(f *fakeWinHost) { f.writeVal = -0.1 },
			recover: func(f *fakeWinHost) { f.writeVal = 768 },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeWinHost()
			s := newWinHostSampler(f.ops())
			defer s.Close()

			t0 := time.Unix(2000, 0)
			// Establish steady-state PDH sampling.
			if p := s.Sample(t0, true); p.DiskUnavailableReason != DiskWarmingUp {
				t.Fatalf("warmup: %+v", p)
			}
			if p := s.Sample(t0.Add(time.Second), true); p.DiskUnavailableReason != "" || p.DiskReadBps == 0 {
				t.Fatalf("steady state: %+v", p)
			}
			firstQuery := f.nextQuery

			// Inject runtime failure: closes query, clears rates, starts 60s retry timer.
			tc.fault(f)
			failAt := t0.Add(2 * time.Second)
			p := s.Sample(failAt, true)
			if p.Status != StatusOK || p.DiskUnavailableReason != DiskOpenFailed || p.DiskReadBps != 0 || p.DiskWriteBps != 0 {
				t.Fatalf("runtime failure: %+v", p)
			}
			if f.closeCalls != 1 || len(f.closedQueries) != 1 || f.closedQueries[0] != firstQuery {
				t.Fatalf("query not closed on runtime failure: closeCalls=%d closed=%v want=%v", f.closeCalls, f.closedQueries, firstQuery)
			}

			// Recover mock; must remain in backoff until 60s after failAt.
			tc.recover(f)
			p = s.Sample(failAt.Add(pdhRetryInterval-time.Millisecond), true)
			if p.DiskUnavailableReason != DiskOpenFailed || f.openCalls != 1 {
				t.Fatalf("premature retry: %+v openCalls=%d", p, f.openCalls)
			}

			// At failAt + 60s, reopens query and requires a fresh warm-up baseline.
			retryAt := failAt.Add(pdhRetryInterval)
			p = s.Sample(retryAt, true)
			if p.Status != StatusOK || p.DiskUnavailableReason != DiskWarmingUp || f.openCalls != 2 {
				t.Fatalf("post-backoff warmup: %+v openCalls=%d", p, f.openCalls)
			}

			// Second collect on the new query restores live rates.
			p = s.Sample(retryAt.Add(hostMinInterval), true)
			if p.Status != StatusOK || p.DiskUnavailableReason != "" {
				t.Fatalf("post-backoff ready: %+v", p)
			}
			near(t, p.DiskReadBps, f.readVal)
			near(t, p.DiskWriteBps, f.writeVal)
		})
	}
}

func TestWinHostSamplerConcurrentSampleAndClose(t *testing.T) {
	f := newFakeWinHost()
	s := newWinHostSampler(f.ops())
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				s.Sample(time.Unix(100+int64(worker*20+j), 0), j%2 == 0)
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
