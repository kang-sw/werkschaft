package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This source uses the real session read/build/render pipeline, with the same
// no-board content shape DashboardSessionSource returns before board creation.
func TestSwitchReadFreshValidation(t *testing.T) {
	setup := time.Now()
	now := time.Date(setup.Year(), setup.Month(), setup.Day(), setup.Hour(), setup.Minute(), 50, 0, setup.Location())
	f := startStaticRefreshFixtureAt(t, now)
	f.src.putPage("livesession", PageContent{})
	var badges tierBadgeCache
	badges.close()
	pages := f.d.fragmentReader("livesession", "en", false)
	pages.now = func() time.Time { return now }
	pages.badges = &badges
	src := f.d.switchReadSourceForReader(context.Background(), wsdevassets.Embedded(), nil, "livesession", "", nil, pages)
	if pages.coldID == "" {
		src.fragment = pages.index
	}
	p := f.d.cache.acquire(src.key, nil)
	defer f.d.cache.release(src.key, p)
	read := func() pageRender { return f.d.cache.renderSwitch(p, src, true) }
	read()
	before := read() // first publication has no pre-read stamp
	generation, renders, reads := p.generation.Load(), f.d.stats.SessionRenders.Load(), f.src.readCount("livesession")
	p.mu.Lock()
	beforePub := p.published()
	p.mu.Unlock()
	timing := &ServerTiming{}
	src.timing = timing
	after := read()
	diagnose := func(label string, changed *pageRender) string {
		p.mu.Lock()
		pub := p.published()
		p.mu.Unlock()
		changedEqual := false
		if changed != nil {
			changedEqual = changed.view == after.view
		}
		return fmt.Sprintf("%s: view_equal=%t changed_view_equal=%t generation=%d->%d renders=%d->%d reads=%d->%d stamp=%q->%q stamp_ok=%t->%t timing=%q",
			label, after.view == before.view, changedEqual, generation, p.generation.Load(), renders, f.d.stats.SessionRenders.Load(), reads, f.src.readCount("livesession"), beforePub.stamp, pub.stamp, beforePub.stampOK, pub.stampOK, timing.header())
	}
	if after.view != before.view || p.generation.Load() != generation || f.d.stats.SessionRenders.Load() != renders {
		t.Fatal(diagnose("unchanged fresh read did not reuse publication", nil))
	}
	if f.src.readCount("livesession") <= reads || !strings.Contains(timing.header(), `render;`) || !strings.Contains(timing.header(), `desc="reuse"`) {
		t.Fatalf("reuse skipped fresh read or timing: %s (%s)", timing.header(), diagnose("reuse timing", nil))
	}
	// A prior publication with different dependency inputs must not be reused,
	// even if its stamp matches (the constructor owns the final input check).
	mismatch := before
	mismatch.inputs = refreshInputs{ids: []string{"different"}}
	if got := src.render(&liveRender{prev: mismatch}); got.view == before.view {
		t.Fatal(diagnose("input mismatch reused publication", &got))
	}
	// No broker wake: only the snapshot file changes, while metadata still match.
	brokerAt := f.d.cache.broker.current()
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: "changed without a broker wake"}}})
	if f.d.cache.broker.current() != brokerAt {
		t.Fatal("fixture unexpectedly raised a wake")
	}
	changed := read()
	found := false
	for _, region := range changed.regions {
		found = found || strings.Contains(string(region.content()), "changed without a broker wake")
	}
	if changed.view == after.view || !found {
		t.Fatal(diagnose("silent snapshot change reused stale render", &changed))
	}
}
func fullDocumentFragmentFor(snap *wsdevassets.Snapshot, p sessionPageData) ([]byte, error) {
	a := p.resolvedAssets
	var err error
	if a == nil {
		a, err = loadDashboardAssetsFor(snap)
	}
	if err != nil {
		return nil, err
	}
	p.resolvedAssets = a
	doc, err := renderSessionPageDataFor(snap, p)
	if err != nil {
		return nil, err
	}
	out, err := splitFramedPage(doc)
	if err != nil {
		return nil, err
	}
	out.V, out.Kind = fragmentVersion, p.Kind
	out.Assets.ID, out.Assets.Script, out.Assets.CSS = a.data.ID, a.data.FrameScriptFile, a.data.FrameCSSFile
	out.Boot.RID, out.Boot.Mode = p.ReplyID, p.Mode()
	out.Regions = make(map[string]fragmentRegion, len(p.regions))
	for name, r := range p.regions {
		out.Regions[name] = fragmentRegion{r.Hash, string(r.content())}
	}
	return json.Marshal(out)
}

func switchFlightFixture() (*pageCache, *sharedPage, pageSource) {
	c, p, src := flightFixture()
	src.render = func(previous *liveRender) pageRender {
		if previous != nil {
			return previous.prev
		}
		r := flightValue("switch")
		r.view = &SessionView{ReplyID: "session"}
		return r
	}
	c.renderFresh(p, src)
	return c, p, src
}

func TestSwitchReadEligibility(t *testing.T) {
	for _, name := range []string{"reuse", "assets", "partial", "stamp", "unknown-stamp", "wake", "inputs", "error", "absent", "panic"} {
		t.Run(name, func(t *testing.T) {
			c, p, src := switchFlightFixture()
			before, generation, at := p.r, p.generation.Load(), p.at
			stable, wantReuse := true, name == "reuse"
			switch name {
			case "assets":
				snap := &wsdevassets.Snapshot{Root: &wsdevassets.Root{}}
				if !snap.Active() {
					t.Fatal("fixture must have active dev assets")
				}
				stable = !snap.Active()
			case "partial":
				p.fullGeneration--
			case "stamp":
				src.stamp = func(refreshInputs) (string, bool) { return "changed", true }
			case "unknown-stamp":
				src.stamp = func(refreshInputs) (string, bool) { return "", false }
			case "wake":
				c.broker.wake("session")
			case "inputs":
				// Even when all metadata match, a different fresh read cannot reuse.
				original := src.render
				src.render = func(previous *liveRender) pageRender {
					if previous == nil {
						t.Error("fixture did not reach read comparison")
					}
					r := original(nil)
					r.inputs.ids = []string{"other"}
					return r
				}
			case "error":
				src.render = func(*liveRender) pageRender { return pageRender{err: errors.New("read failed")} }
			case "absent":
				src.render = func(*liveRender) pageRender { return pageRender{} }
			case "panic":
				src.render = func(*liveRender) pageRender { panic("read failed") }
			}
			var result pageRender
			func() {
				defer func() {
					if v := recover(); v != nil && name != "panic" {
						panic(v)
					}
				}()
				result = c.renderSwitch(p, src, stable)
			}()
			if p.flight != nil {
				t.Fatal("flight was stranded")
			}
			if name == "error" || name == "absent" || name == "panic" {
				if p.r.view != before.view || p.generation.Load() != generation {
					t.Fatal("failure changed publication")
				}
				return
			}
			if (result.view == before.view) != wantReuse {
				t.Fatalf("reuse=%v want %v", result.view == before.view, wantReuse)
			}
			if wantReuse && (p.generation.Load() != generation || p.at != at || p.checked.IsZero()) {
				t.Fatal("reuse changed generation/watermark")
			}
		})
	}
}

func TestSwitchReadWakeDuringRead(t *testing.T) {
	c, p, src := switchFlightFixture()
	before, generation := p.r, p.generation.Load()
	original := src.render
	src.render = func(previous *liveRender) pageRender {
		c.broker.wake("session")
		return original(previous)
	}
	if got := c.renderSwitch(p, src, true); got.view != before.view {
		t.Fatal("equal read did not reuse")
	}
	if p.generation.Load() != generation || c.broker.unchangedSince(p.r.deps, p.at) {
		t.Fatal("wake during reuse swallowed")
	}
	sub, cancel := c.broker.subscribe()
	defer cancel()
	c.broker.follow(sub, p.r.deps, p.at)
	wstestutil.WaitSignal(t, "trailing wake delivered", sub.ch)
	src.render = original
	c.renderSwitch(p, src, true)
	if p.generation.Load() != generation+1 {
		t.Fatal("pending wake did not force render")
	}
}

func TestSwitchReadSerializesWithStreamRefresh(t *testing.T) {
	c, p, src := switchFlightFixture()
	entered, release, done, refreshDone, waited := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "switch joined", done)
		wstestutil.WaitSignal(t, "refresh joined", refreshDone)
	})
	c.onFlightWait = func() { waited <- struct{}{} }
	blocking := src
	blocking.render = func(previous *liveRender) pageRender { close(entered); <-release; return src.render(previous) }
	go func() { c.renderSwitch(p, blocking, true); close(done) }()
	wstestutil.WaitSignal(t, "switch entered", entered)
	c.broker.wake("session")
	go func() { c.get(p, src, true); close(refreshDone) }()
	wstestutil.WaitSignal(t, "refresh joined flight", waited)
	unblock()
	wstestutil.WaitSignal(t, "refresh completed", refreshDone)
}

func TestSwitchReadEnvelopeParity(t *testing.T) {
	f := startPageFixture(t)
	snap := wsdevassets.Embedded()
	for _, tc := range []struct{ name, id, query string }{
		{"live", "livesession", ""}, {"history", "boardsession", ""}, {"compact", "livesession", "?compact=1&hide_composer=1"}, {"korean", "livesession", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/s/"+tc.id+"/fragment"+tc.query, nil)
			if tc.name == "korean" {
				r.Header.Set("Accept-Language", "ko")
			}
			page, pr, status := f.d.switchPageFor(snap, r, tc.id)
			if tc.name == "korean" && page.Lang != "ko" {
				t.Fatalf("language=%q", page.Lang)
			}
			if status != 0 || pr.assetErr != nil {
				t.Fatalf("page status=%d error=%v", status, pr.assetErr)
			}
			pr, err := pr.windowSplits(r.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			page.regions = frameLazyTree(frameWindowRegions(pr.regions, pr.entries, pr.board, ""), pr.view)
			// Include the capability-dependent slots and terminal skeleton explicitly.
			page.Hosted, page.CanEditSettings, page.WhiteboardCapable = true, true, true
			page.Terminal = "xterm.js"
			page.Kind = frameKindFor(snap, page)
			full, err := fullDocumentFragmentFor(snap, page)
			if err != nil {
				t.Fatal(err)
			}
			direct, err := sessionFragmentFor(snap, page)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(full, direct) {
				t.Fatalf("direct envelope differs from full document: full=%s direct=%s", full, direct)
			}
		})
	}
}

func TestSessionSwitchCancelledDuringPageRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var timing *ServerTiming
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Sessions = timingCaptureSource{SessionSource: o.Sessions, capture: &timing, work: func(*ServerTiming) { cancel() }}
	})
	req := httptest.NewRequest(http.MethodGet, "/s/livesession/fragment", nil).WithContext(ctx)
	lang, _ := requestLang(req)
	src := f.d.sessionPageSource("livesession", lang, requestTheme(req))
	p := f.d.cache.acquire(src.key)
	defer f.d.cache.release(src.key, p)
	before := f.d.cache.renderFresh(p, src)
	if !before.ok || before.view == nil || before.regions == nil {
		t.Fatalf("initial publication: %v / %v", before.err, before.assetErr)
	}
	gen, checked, renders := p.generation.Load(), p.checked, f.d.stats.SessionRenders.Load()
	w := httptest.NewRecorder()
	f.d.handleSessionFragment(w, req, "livesession")
	metrics := assertServerTiming(t, w.Result().Header, fragmentServerTimingNames)
	if w.Code != http.StatusServiceUnavailable || metrics["board"].desc != "hit" || metrics["render"].desc != "fresh" {
		t.Fatalf("cancelled switch: %d %s", w.Code, w.Header().Get("Server-Timing"))
	}
	for _, name := range []string{"lock", "board", "render", "total"} {
		if !timingMetricClosed(timing, name) {
			t.Errorf("missing %s span", name)
		}
	}
	for _, name := range []string{"contacts", "mailbox", "conv", "regions", "split", "envelope"} {
		if timingMetricClosed(timing, name) {
			t.Errorf("%s ran after source cancellation", name)
		}
	}
	if p.flight != nil || p.r.view != before.view || p.generation.Load() != gen || p.checked != checked || f.d.stats.SessionRenders.Load() != renders {
		t.Fatal("cancelled source rendered, stranded the flight or changed the last good publication")
	}
}

func TestSessionSwitchCancelledBeforePublication(t *testing.T) {
	c, p, src := switchFlightFixture()
	before, gen := p.published(), p.generation.Load()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src.requestCtx = ctx
	// The completion clock runs after rendering, just before finishFlight.
	c.now = func() time.Time {
		cancel()
		return before.completed.Add(time.Second)
	}
	got := c.renderSwitch(p, src, false)
	if !errors.Is(got.err, context.Canceled) || got.ok || got.regions != nil {
		t.Fatalf("cancelled render returned ok=%t err=%v", got.ok, got.err)
	}
	if p.flight != nil || p.r.view != before.r.view || p.generation.Load() != gen || p.checked != before.checked || p.completed != before.completed {
		t.Fatal("late cancellation changed publication or stranded the flight")
	}
}
