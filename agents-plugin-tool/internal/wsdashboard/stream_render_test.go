package wsdashboard

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func flightFixture() (*pageCache, *sharedPage, pageSource) {
	b, _ := manualWakeBroker()
	c := newPageCache(b, b.stats)
	c.wait = func(time.Duration) {}
	p := &sharedPage{}
	src := pageSource{
		stamp:  func(refreshInputs) (string, bool) { return "stable", true },
		render: func(*liveRender) pageRender { return flightValue("published") },
	}
	c.renderFresh(p, src)
	return c, p, src
}

func flightValue(text string) pageRender {
	return pageRender{ok: true, deps: []string{"session", liveDep("session")}, reads: struct{}{},
		regions: regionSet{regionHead: newRegion(text)}}
}

func TestRenderFlightEligibleReadersUsePublished(t *testing.T) {
	c, p, src := flightFixture()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "fresh render joined", done) })
	fresh := src
	fresh.render = func(live *liveRender) pageRender {
		if live != nil {
			t.Error("fresh render reused live reads")
		}
		close(entered)
		<-release
		return flightValue("fresh")
	}
	go func() { c.renderFresh(p, fresh); close(done) }()
	wstestutil.WaitSignal(t, "fresh render entered", entered)
	for _, refresh := range []bool{false, true} {
		// The refresh reader's stamp contract is satisfied before it starts.
		if refresh {
			p.mu.Lock()
			p.checked = time.Now()
			p.mu.Unlock()
		}
		readDone := make(chan struct{})
		t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "eligible reader joined", readDone) })
		go func() {
			r, _ := c.get(p, src, refresh)
			if string(r.regions[regionHead].HTML) != "published" {
				t.Error("reader lost published render")
			}
			close(readDone)
		}()
		// This completion is required while the renderer remains blocked on
		// release: it proves the reader never joined the fresh flight.
		wstestutil.WaitSignal(t, "eligible reader completed before fresh release", readDone)
	}
	unblock()
	wstestutil.WaitSignal(t, "fresh publication completed", done)
	r, _ := c.get(p, src, false)
	if string(r.regions[regionHead].HTML) != "fresh" {
		t.Fatal("fresh publication missing")
	}
}

func TestRenderFlightFreshWaitsForLiveThenReadsFresh(t *testing.T) {
	c, p, src := flightFixture()
	entered, release, liveDone, freshDone, waited := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "live joined", liveDone)
		wstestutil.WaitSignal(t, "fresh joined", freshDone)
	})
	c.onFlightWait = func() { waited <- struct{}{} }
	live := src
	live.render = func(previous *liveRender) pageRender {
		if previous == nil {
			t.Error("expected live read reuse")
		}
		close(entered)
		<-release
		return flightValue("live")
	}
	c.broker.wake(liveDep("session"))
	go func() { c.get(p, live, false); close(liveDone) }()
	wstestutil.WaitSignal(t, "live renderer entered", entered)
	fresh := src
	var freshReads atomic.Int32
	fresh.render = func(previous *liveRender) pageRender {
		if previous != nil {
			t.Error("fresh caller joined live-only reads")
		}
		freshReads.Add(1)
		return flightValue("fresh")
	}
	go func() { c.renderFresh(p, fresh); close(freshDone) }()
	wstestutil.WaitSignal(t, "fresh caller waiting on live flight", waited)
	if freshReads.Load() != 0 {
		t.Fatal("fresh render overlapped live render")
	}
	unblock()
	wstestutil.WaitSignal(t, "fresh caller completed", freshDone)
	if freshReads.Load() != 1 {
		t.Fatal("fresh=true read was swallowed by live flight")
	}
	r, _ := c.get(p, src, false)
	if string(r.regions[regionHead].HTML) != "fresh" {
		t.Fatal("fresh render not published")
	}
}

func TestRenderFlightWakeDuringFreshAndHandoff(t *testing.T) {
	c, p, src := flightFixture()
	sub, cancel := c.broker.subscribe()
	defer cancel()
	fresh := src
	fresh.render = func(*liveRender) pageRender {
		c.broker.wake("session")
		return flightValue("fresh")
	}
	c.renderFresh(p, fresh)
	p.mu.Lock()
	r, at := p.r, p.at
	p.mu.Unlock()
	if c.broker.unchangedSince(r.deps, at) {
		t.Fatal("wake during render swallowed")
	}
	c.broker.follow(sub, r.deps, at)
	wstestutil.WaitSignal(t, "handoff rearmed pending wake", sub.ch)
	var reads int
	src.render = func(*liveRender) pageRender { reads++; return flightValue("next") }
	c.get(p, src, false)
	if reads != 1 {
		t.Fatal("pending wake did not refresh")
	}
	reads = 0
	c.renderFresh(p, src)
	c.get(p, src, false)
	if reads != 1 {
		t.Fatal("fragment-to-SSE handoff read twice")
	}
}

func TestRenderFlightDistinctFailurePolicies(t *testing.T) {
	c, p, src := flightFixture()
	original := p.r.regions[regionHead]
	fail := src
	transient := errors.New("temporary")
	fail.render = func(*liveRender) pageRender { return pageRender{err: transient} }
	generation := p.generation.Load()
	if r := c.renderFresh(p, fail); !errors.Is(r.err, transient) {
		t.Fatal("fresh error missing")
	}
	if p.r.err != nil || p.r.regions[regionHead] != original || p.generation.Load() != generation {
		t.Fatal("fresh failure clobbered last good render")
	}
	fail.render = func(*liveRender) pageRender { return pageRender{} }
	c.renderFresh(p, fail)
	if p.r.regions[regionHead] != original || !p.r.ok {
		t.Fatal("fresh missing session clobbered render")
	}
	c.broker.wake("session")
	fail.render = func(*liveRender) pageRender { return pageRender{err: transient} }
	r, _ := c.get(p, fail, false)
	if !errors.Is(r.err, transient) || !r.ok || r.regions[regionHead] != original {
		t.Fatal("ordinary refresh failed to retain last good render")
	}
	if p.flight != nil {
		t.Fatal("error left render flight open")
	}
	c.get(p, src, true)
	if p.r.err != nil {
		t.Fatal("ordinary refresh did not recover")
	}
}

type fragmentFlightSource struct {
	*pageFake
	armed            atomic.Bool
	entered, release chan struct{}
}

func (s *fragmentFlightSource) ReadPage(reg Registration) (PageContent, bool, error) {
	if s.armed.CompareAndSwap(true, false) {
		close(s.entered)
		<-s.release
	}
	return s.pageFake.ReadPage(reg)
}

// Exercise the actual routes, not just the gate: a fresh fragment blocked
// inside the source must leave board-topic hydration and the SSE baseline free.
func TestFragmentFlightDoesNotBlockTopicsOrSSEBaseline(t *testing.T) {
	var source *fragmentFlightSource
	f := startPageFixture(t, func(o *DaemonOptions) {
		source = &fragmentFlightSource{pageFake: o.Sessions.(*pageFake), entered: make(chan struct{}), release: make(chan struct{})}
		o.Sessions = source
	})
	request := func(path string) *http.Request { return httptest.NewRequest(http.MethodGet, path, nil) }
	initial := httptest.NewRecorder()
	f.d.handleSessionFragment(initial, request("/s/livesession/fragment"), "livesession")
	if initial.Code != http.StatusOK {
		t.Fatalf("initial fragment: %d %s", initial.Code, initial.Body.String())
	}
	done := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(source.release) }) }
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "fragment handler joined", done) })
	source.armed.Store(true)
	fragment := httptest.NewRecorder()
	go func() {
		f.d.handleSessionFragment(fragment, request("/s/livesession/fragment"), "livesession")
		close(done)
	}()
	wstestutil.WaitSignal(t, "fresh fragment source entered", source.entered)
	topicsDone := make(chan struct{})
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "topics handler joined", topicsDone) })
	topics := httptest.NewRecorder()
	go func() {
		f.d.handleBoardTopics(topics, request("/s/livesession/board/topics?name=main"), "livesession")
		close(topicsDone)
	}()
	wstestutil.WaitSignal(t, "topics returned before fresh fragment released", topicsDone)
	if topics.Code != http.StatusOK {
		t.Fatalf("topics=%d %s", topics.Code, topics.Body.String())
	}
	baselineDone := make(chan struct{})
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "baseline reader joined", baselineDone) })
	go func() { defer close(baselineDone); sharedRender(t, f, "livesession") }()
	wstestutil.WaitSignal(t, "SSE baseline returned before fresh fragment released", baselineDone)
	unblock()
	wstestutil.WaitSignal(t, "fresh fragment completed", done)
	if fragment.Code != http.StatusOK {
		t.Fatalf("fragment=%d %s", fragment.Code, fragment.Body.String())
	}
}

// Stamp and cadence can be slow independently of template work. Both must
// leave the publication mutex available to readers whose contract is met.
func TestRenderFlightStampAndCadenceLeavePublishedAvailable(t *testing.T) {
	for _, phase := range []string{"stamp", "cadence"} {
		t.Run(phase, func(t *testing.T) {
			c, p, src := flightFixture()
			p.mu.Lock()
			p.checked = time.Time{}
			p.mu.Unlock()
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "refresh joined", done) })
			refresh := src
			if phase == "stamp" {
				refresh.stamp = func(refreshInputs) (string, bool) { close(entered); <-release; return "changed", true }
			} else {
				refresh.minInterval = time.Hour
				c.wait = func(time.Duration) { close(entered); <-release }
			}
			go func() { c.get(p, refresh, true); close(done) }()
			wstestutil.WaitSignal(t, phase+" entered", entered)
			readerDone := make(chan struct{})
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "published reader joined", readerDone) })
			go func() {
				r, _ := c.get(p, src, false)
				if string(r.regions[regionHead].HTML) != "published" {
					t.Error("lost published render")
				}
				close(readerDone)
			}()
			wstestutil.WaitSignal(t, "reader returned during "+phase, readerDone)
			unblock()
			wstestutil.WaitSignal(t, "refresh completed", done)
		})
	}
}

func TestRenderFlightRefreshTickRechecksAfterLiveOnlyFlight(t *testing.T) {
	c, p, src := flightFixture()
	c.renderFresh(p, src) // establish a valid pre-render stamp
	entered, release, liveDone, refreshDone, waited := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "live joined", liveDone)
		wstestutil.WaitSignal(t, "refresh joined", refreshDone)
	})
	c.onFlightWait = func() { waited <- struct{}{} }
	live := src
	live.render = func(previous *liveRender) pageRender {
		if previous == nil {
			t.Error("expected live-only flight")
		}
		close(entered)
		<-release
		return flightValue("live")
	}
	c.broker.wake(liveDep("session"))
	go func() { c.get(p, live, false); close(liveDone) }()
	wstestutil.WaitSignal(t, "live-only render entered", entered)
	refresh := src
	var reads atomic.Int32
	refresh.stamp = func(refreshInputs) (string, bool) { return "changed", true }
	refresh.render = func(previous *liveRender) pageRender {
		if previous != nil {
			t.Error("changed stamp reused live reads")
		}
		reads.Add(1)
		return flightValue("full")
	}
	go func() { c.get(p, refresh, true); close(refreshDone) }()
	wstestutil.WaitSignal(t, "refresh tick waiting on live flight", waited)
	unblock()
	wstestutil.WaitSignal(t, "refresh tick completed", refreshDone)
	if reads.Load() != 1 {
		t.Fatal("refresh tick silently joined live-only flight")
	}
}

func TestRenderFlightWakeDuringStampRemainsPending(t *testing.T) {
	c, p, src := flightFixture()
	c.renderFresh(p, src)
	c.broker.wake(liveDep("session"))
	refresh := src
	refresh.stamp = func(refreshInputs) (string, bool) {
		c.broker.wake("session")
		return "stable", true
	}
	refresh.render = func(previous *liveRender) pageRender {
		if previous == nil {
			t.Error("fixture must exercise live reuse selected before stamp")
		}
		return flightValue("live")
	}
	r, at := c.get(p, refresh, true)
	if c.broker.unchangedSince(r.deps, at) {
		t.Fatal("non-live wake during stamp was swallowed by live publication")
	}
	var fullReads int
	src.render = func(previous *liveRender) pageRender {
		if previous != nil {
			t.Error("pending non-live wake reused full reads")
		}
		fullReads++
		return flightValue("full")
	}
	c.get(p, src, false)
	if fullReads != 1 {
		t.Fatal("pending non-live wake failed to reread full state")
	}
}

func TestRenderFlightPanicReleasesFlight(t *testing.T) {
	for _, phase := range []string{"fresh", "stamp", "live"} {
		t.Run(phase, func(t *testing.T) {
			c, p, src := flightFixture()
			bad := src
			if phase == "stamp" {
				bad.stamp = func(refreshInputs) (string, bool) { panic("source panic") }
			} else {
				bad.render = func(*liveRender) pageRender { panic("source panic") }
			}
			if phase == "live" {
				c.broker.wake(liveDep("session"))
			}
			func() {
				defer func() {
					if recover() == nil {
						t.Error("source panic was lost")
					}
				}()
				if phase == "fresh" {
					c.renderFresh(p, bad)
				} else {
					c.get(p, bad, phase == "stamp")
				}
			}()
			done := make(chan struct{})
			go func() { c.renderFresh(p, src); close(done) }()
			wstestutil.WaitSignal(t, "render after source panic", done)
		})
	}
}

func TestRenderFlightStampValidatedLiveRefreshSharesCheckWindow(t *testing.T) {
	c, p, src := flightFixture()
	c.renderFresh(p, src)
	c.broker.wake(liveDep("session"))
	var stamps int
	src.stamp = func(refreshInputs) (string, bool) { stamps++; return "stable", true }
	c.get(p, src, true)
	c.get(p, src, true)
	if stamps != 1 {
		t.Fatalf("validated live refresh stamped %d times", stamps)
	}
}
