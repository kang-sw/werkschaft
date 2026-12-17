//go:build timing

package wsdashboard

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestSessionFragmentDemandProfile compares isolated in-process GETs with warm
// assets. File counts cover wsstate wrappers, not system calls. Synthetic holds
// expose ordering only. No elapsed time or flight placement is a pass criterion.
func TestSessionFragmentDemandProfile(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	sandboxHome(t, home)
	for _, key := range []string{"LOCALAPPDATA", "APPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "WS_CACHE_HOME", "TMPDIR", "TEMP", "TMP", "WS_SHARD_LOG_DIR"} {
		t.Setenv(key, home)
	}
	t.Setenv("PI_CODING_AGENT_DIR", "")
	if _, err := loadDashboardAssets(); err != nil {
		t.Fatal(err)
	}
	t.Logf("host=%s/%s go=%s transport=httptest.ResponseRecorder", runtime.GOOS, runtime.GOARCH, runtime.Version())
	for _, route := range []struct{ name, query string }{{"full", ""}, {"tree", "?regions=tree"}} {
		for _, mode := range []string{"warm", "pending", "hit", "row-wait", "flight-wait", "cancel", "failure"} {
			if mode == "hit" && route.query == "" {
				continue
			}
			t.Run(route.name+"/"+mode, func(t *testing.T) {
				profileFragmentDemand(t, route.query, mode)
			})
		}
	}
}

func profileFragmentDemand(t *testing.T, query, mode string) {
	const id = "livesession"
	project := t.TempDir()
	d := latencyDaemon(t, project)
	// Background tier loads can start directory watchers across samples,
	// contaminating the process-wide file operation counters.
	d.tierBadges.close()
	d.hudTiers.close()
	x := d.index
	pages := newPageFake()
	pages.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "profile board")})
	d.source = pages
	now := time.Now()
	sweep := &RefreshSweep{initial: true, sequences: x.snapshotRegistrations()}
	for _, target := range []string{id, "unrelated"} {
		reg := register(t, d.dir, target, project, now.Add(-time.Hour))
		if !x.deferListed(reg, wsstate.DirStamp{}, sweep, wsstate.StartupPhase{}) {
			t.Fatalf("could not defer %s", target)
		}
	}
	writeSnapshot(t, d.dir, id, liveSnap(now, wslive.Lead{}))
	x.loaded.Store(true)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/s/"+id+"/fragment"+query, nil).WithContext(ctx)
	lang, _ := requestLang(req)
	key := d.sessionPageSource(id, lang, requestTheme(req)).key
	p := d.cache.acquire(key)
	defer d.cache.release(key, p)
	flight := func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.flight != nil
	}

	// The board source is in memory. Hydration calls the real fingerprint
	// readers, with no startup worker competing for the two pending rows.
	reads := map[string]int{}
	var storeFlight bool
	var storeTime time.Duration
	var cancelledAt time.Time
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	x.opts.Source = stubSource(func(reg Registration) (SessionData, bool, error) {
		start := time.Now()
		defer func() { storeTime += time.Since(start) }()
		storeFlight = flight()
		target := reg.ReplyID
		reads[target+"/session"]++
		if mode == "cancel" && target == id && reads[target+"/session"] == 1 {
			cancelledAt = time.Now()
			cancel()
			close(entered)
			<-release
		}
		data, ok, err := pages.ReadSession(reg)
		data.LiveStores, data.SnapshotUpdatedAt, data.SnapshotStaleAt = d.snapshots.readLiveStoresClock(
			io.Discard, d.dir, target, now, LiveStoreFingerprint{}, AllLiveStores,
			func(tag string, read func() ([]string, error)) ([]string, error) {
				reads[target+"/"+tag]++
				return read()
			})
		if mode == "failure" {
			return SessionData{}, false, errors.New("profile session read failed")
		}
		return data, ok, err
	})
	if mode == "warm" || mode == "hit" || mode == "flight-wait" {
		if err := x.hydratePending(id); err != nil {
			t.Fatal(err)
		}
		clear(reads)
		storeTime, storeFlight = 0, false
	}
	if mode == "hit" || mode == "warm" && query == "" {
		prime := httptest.NewRecorder()
		d.handleSessionFragment(prime, req, id)
		if prime.Code != http.StatusOK {
			t.Fatalf("prime fragment: %d", prime.Code)
		}
	}

	w := httptest.NewRecorder()
	beforePage, renders, generation := pages.readCount(id), d.stats.SessionRenders.Load(), p.generation.Load()
	beforeIO := wsstate.FileIOTotal()
	var returned time.Time
	var elapsed time.Duration
	serve := func() {
		start := time.Now()
		d.handleSessionFragment(w, req, id)
		returned = time.Now()
		elapsed = returned.Sub(start)
	}
	switch mode {
	case "cancel":
		// Sample the handler during a fixed workload, then release the store
		// regardless of whether the cancelled viewer has returned.
		traceGatedHandler(t, entered, unblock, serve)
	case "row-wait":
		profileFragmentRowWait(t, x, id, flight, serve)
	case "flight-wait":
		// Model an existing flight that completes without a publication.
		p.flight = release
		d.cache.onFlightWait = sync.OnceFunc(func() { close(entered) })
		traceGatedHandler(t, entered, sync.OnceFunc(func() {
			p.mu.Lock()
			p.flight = nil
			unblock()
			p.mu.Unlock()
		}), serve)
	default:
		serve()
	}
	x.Settle() // include shared hydration even if the viewer left first
	ops := wsstate.FileIOTotal() - beforeIO
	metrics := assertServerTiming(t, w.Header(), fragmentServerTimingNames)
	t.Logf("GET %s status=%d cancelled=%t handler=%v file_ops=%d hydration=%v store_time=%v flight_at_store=%t page_reads=%d flight_ms=%.2f render=%s/%.2fms renders=%d generation=%d->%d pending=%t",
		req.URL, w.Code, ctx.Err() != nil, elapsed, ops, reads, storeTime, storeFlight, pages.readCount(id)-beforePage,
		metrics["flight"].dur, metrics["render"].desc, metrics["render"].dur, d.stats.SessionRenders.Load()-renders, generation, p.generation.Load(), x.hydrationPending(id))
	if mode == "cancel" {
		t.Logf("cancel_to_return=%v", returned.Sub(cancelledAt))
		return
	}
	want := http.StatusOK
	if mode == "failure" {
		want = http.StatusServiceUnavailable
	}
	if w.Code != want {
		t.Fatalf("status %d, want %d", w.Code, want)
	}
}

func profileFragmentRowWait(t *testing.T, x *Index, id string, flight func() bool, serve func()) {
	x.lanesMu.Lock()
	row := x.hold(id)
	x.lanesMu.Unlock()
	row.mu.Lock()
	release := sync.OnceFunc(func() {
		row.mu.Unlock()
		x.lanesMu.Lock()
		x.unhold(id, row)
		x.lanesMu.Unlock()
	})
	done := make(chan struct{})
	defer func() {
		release()
		wstestutil.WaitSignal(t, "row waiter returned", done)
	}()
	start := time.Now()
	go func() { defer close(done); serve() }()
	wstestutil.Wait(t, "request joined held row lane", func() (bool, string) {
		x.lanesMu.Lock()
		defer x.lanesMu.Unlock()
		return row.refs > 1, "no second lane reference"
	})
	occupied := flight()
	release()
	t.Logf("synthetic_lane_hold=%v flight_while_queued=%t", time.Since(start), occupied)
}
