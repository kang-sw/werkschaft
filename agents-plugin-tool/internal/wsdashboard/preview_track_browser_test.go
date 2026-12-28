//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestPreviewTrackBrowser drives the preview card's persistent Refresh node
// against the real /fs/preview and /fs/watch routes: click-only fallbacks,
// the 0.75s pointer/keyboard hold, the compact counter and its visibility
// pause, real file writes and deletes, and the edit-mode exclusion. Set
// WS_PREVIEW_TRACK_SHOT_DIR to keep visual captures (never committed).
func TestPreviewTrackBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t, func(o *DaemonOptions) { o.Config, _ = workflowModeTestBackend(t) })
	// All 35 scenarios share this daemon, and every page load sends one benign
	// "ResizeObserver loop" report, which together exceed the 30/min
	// /api/frontend-errors limit. Put each admission in a fresh window; the
	// production limiter stays tested in frontend_error_route_test.go.
	if f.d == nil {
		t.Fatal("gallery fixture has no daemon")
	}
	baseTime := time.Now()
	var tick atomic.Int64
	f.d.frontendErrors.now = func() time.Time {
		return baseTime.Add(time.Duration(tick.Add(1)) * (frontendErrorWindow + time.Second))
	}
	addLivePeer(t, f)
	// The peer must stay live, with its conversation gallery, for the whole
	// suite: a stale one is a page of another kind, which no swap reaches.
	writeSnapshot(t, f.dir, "livepeer", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 3600000})
	trackSnapshot := addTrackSession(t, f)
	bindTestAlertHistory(t, f.d)
	projection, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer projection.Close()
	f.d.SetLockService(wakeLockService{projection})
	script := filepath.Join(t.TempDir(), "preview-track.cjs")
	if err := os.WriteFile(script, []byte(previewTrackBrowserScript), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{
		"click_only", "pointer_hold", "keyboard_hold", "counter", "file_change",
		"image_change", "end_deleted", "eye_stops", "edit_clean", "edit_dirty", "narrow",
		"late_open", "window_blur", "change_burst", "pending_eye",
	} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, node, script, f.base, f.project, scenario).CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("Chromium preview tracking %s: %v", scenario, err)
			}
		})
	}
	// The remembered watch across swaps, reloads and page exits. Every scenario
	// has its own browser, files and storage, so each runs alone.
	for _, scenario := range []string{
		"swap_rearm", "reload_rearm", "stop_clears", "close_clears", "retarget_clears",
		"delete_clears", "edit_clears", "failed_clears", "dirty_skips", "second_tab",
		"deferred_keeps", "global_card", "hidden_defers", "no_convo_gallery",
		"exit_window", "exit_outside", "exit_hold_refresh", "hold_resume_race", "malformed_store", "throwing_store",
	} {
		t.Run("persist_"+scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, node, "testdata/preview-track-persist.browser.cjs", f.base, f.project, scenario, trackSnapshot).CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("Chromium preview tracking persistence %s: %v", scenario, err)
			}
		})
	}
}

// addTrackSession adds a session of its own for the no_convo_gallery scenario,
// which rewrites the returned snapshot file to serve the same session with and
// without its conversation gallery.
func addTrackSession(t *testing.T, f *pageFixture) string {
	t.Helper()
	const id = "livetrack"
	now := time.Now()
	register(t, f.dir, id, f.project, now)
	f.src.setPage(id, PageContent{HasBoard: true, Seq: 2, Board: boardRegions(t, "track board text")})
	writeSnapshot(t, f.dir, id, &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: now.UnixMilli(), HeartbeatMs: 3600000})
	f.d.Index().Refresh()
	wstestutil.Wait(t, id+" in the index", func() (bool, string) {
		_, ok := f.d.Index().Session(id)
		return ok, id + " session in daemon index"
	})
	return wslive.SnapshotPath(SessionDir(f.dir, id))
}

const previewTrackBrowserScript = `
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, root, scenario] = process.argv.slice(2);
const budget = process.env.CI && !/^(0|false)$/i.test(process.env.CI) ? 45000 : 15000;
const shots = process.env.WS_PREVIEW_TRACK_SHOT_DIR;
const prefix = 'preview-track-' + scenario;
const textName = prefix + '.txt', mdName = prefix + '.md', pngName = prefix + '.png';
const write = (name, text) => fs.writeFileSync(path.join(root, name), text);
const read = name => fs.readFileSync(path.join(root, name), 'utf8');
const errors = [], dialogs = [], previews = [], watches = [];
let browser, ctx, tab, page;
const card = () => page.locator('.bcard[data-kind="preview"]:not([data-global-card])');
const refresh = c => c.locator('.bc-acts [data-pv-refresh]');
const eye = c => c.locator('[data-pv-eye]');
const editor = c => c.locator('textarea.pv-editor');
async function wait(fn, label) {
  const deadline = Date.now() + budget;
  let value;
  do {
    value = await fn();
    if (value) return value;
    // Bounded condition polling, never a fixed settling sleep.
    await new Promise(resolve => setTimeout(resolve, 25));
  } while (Date.now() < deadline);
  throw new Error('timed out: ' + label);
}
async function frames() {
  await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
}
const tr = () => page.evaluate(() => {
  const t = window.previewTestCard && window.previewTestCard._pvTrack;
  return t ? { tracking: t.tracking, starting: t.starting, timer: !!t.timer, stream: !!t.stream, hold: !!t.hold, notice: t.notice } : null;
});
const ko = key => page.evaluate(k => wsT(k), key);
async function tracking(c, on) {
  await wait(async () => (await refresh(c).getAttribute('data-tracking')) === String(on) && (await tr()).tracking === on, 'tracking=' + on);
}
async function open(name = textName) {
  await page.evaluate(name => { window.previewTestCard = WsPreview.open(name); }, name);
  const c = card();
  await refresh(c).waitFor({ state: 'visible' });
  await wait(async () => (await refresh(c).getAttribute('data-trackable')) === 'true', 'watchable answer');
  return c;
}
async function center(c) {
  const b = await refresh(c).boundingBox();
  return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
}
async function pointerHold(c) {
  const p = await center(c), was = (await tr()).tracking;
  await tab.mouse.move(p.x, p.y);
  await tab.mouse.down();
  await wait(async () => { const t = await tr(); return t.tracking !== was || t.starting; }, 'hold completes');
  await tab.mouse.up();
}
async function startTracking(c) {
  const n = previews.length;
  await pointerHold(c);
  await tracking(c, true);
  await wait(() => watches.some(w => !w.closed), 'watch socket open');
  // The start reconciliation runs once the socket opens.
  await settle(n + 1);
}
async function shot(c, name) {
  if (!shots) return;
  fs.mkdirSync(shots, { recursive: true });
  await c.screenshot({ path: path.join(shots, 'live-' + name + '.png'), animations: 'allow' });
  console.log('capture live-' + name + '.png');
}
async function width(c, w) {
  await c.evaluate((el, w) => {
    el.style.setProperty('width', w + 'px', 'important');
    el.style.setProperty('min-width', w + 'px', 'important');
    el.style.setProperty('max-width', w + 'px', 'important');
  }, w);
  await frames();
}
async function settle(count) {
  // A reload is one fetch; wait for its draw before asserting the next count.
  await wait(() => previews.length >= count, count + ' preview fetches');
  await frames();
}
function setAge(ms) {
  // One synchronous turn: backdate, repaint, and read the label, so a
  // concurrent watch reload cannot land between the write and the read.
  return page.evaluate(ms => {
    const t = window.previewTestCard._pvTrack;
    t.lastSync = Date.now() - ms;
    document.dispatchEvent(new Event('visibilitychange'));
    return t.rel.textContent;
  }, ms);
}
async function settled(c) {
  // Only the infinite live pulse may keep running once the pill has expanded.
  await wait(() => c.evaluate(el => el.querySelector('[data-pv-refresh]').getAnimations({ subtree: true })
    .every(a => a.effect && a.effect.getComputedTiming().iterations === Infinity)), 'refresh transitions settled');
}
async function png(w, h, color) {
  const data = await page.evaluate(({ w, h, color }) => {
    const cv = document.createElement('canvas');
    cv.width = w; cv.height = h;
    const g = cv.getContext('2d');
    g.fillStyle = color; g.fillRect(0, 0, w, h);
    return cv.toDataURL('image/png').split(',')[1];
  }, { w, h, color });
  fs.writeFileSync(path.join(root, pngName), Buffer.from(data, 'base64'));
}
async function geometry(c) {
  return c.evaluate(el => {
    const right = el.querySelector('.bc-in').getBoundingClientRect().right;
    const hd = el.querySelector('.bc-hd');
    const row = Array.from(hd.querySelectorAll('button')).filter(b => b.getClientRects().length && getComputedStyle(b).visibility !== 'hidden')
      .map(b => { const r = b.getBoundingClientRect(); return { cls: b.className, top: r.top, bottom: r.bottom, right: r.right }; });
    return { row, right, hdHeight: hd.getBoundingClientRect().height };
  });
}
const tests = {
  async click_only() {
    await ctx.route(/\/fs\/preview\?/, async route => {
      const response = await route.fetch(), json = await response.json();
      delete json.watchable;
      await route.fulfill({ response, json });
    });
    let c = card();
    await page.evaluate(name => { window.previewTestCard = WsPreview.open(name); }, textName);
    await wait(async () => await c.locator('.pv-txt').count() > 0, 'text drawn');
    assert.equal(await refresh(c).getAttribute('data-trackable'), 'false');
    assert.equal(await refresh(c).getAttribute('aria-pressed'), null, 'click-only has no toggle state');
    assert.equal(await refresh(c).getAttribute('title'), await ko('js.preview.reload'));
    let n = previews.length;
    // A long press without watchable is still one plain click.
    const p = await center(c);
    await tab.mouse.move(p.x, p.y); await tab.mouse.down();
    // The press itself must outlast HOLD_DURATION_MS; nothing is awaited here.
    await page.evaluate(() => new Promise(r => setTimeout(r, 900)));
    await tab.mouse.up();
    await settle(n + 1);
    assert.equal(previews.length, n + 1, 'click-only press reloads once');
    assert.equal((await tr()).tracking, false);
    assert.equal(watches.length, 0, 'no watch stream without watchable');
    await c.locator('.bc-close').click();
    await ctx.unroute(/\/fs\/preview\?/);
    // Without window.WsOpenStream a watchable answer is still click-only.
    await page.evaluate(() => { window.__openStream = window.WsOpenStream; window.WsOpenStream = undefined; });
    await page.evaluate(name => { window.previewTestCard = WsPreview.open(name); }, textName);
    c = card();
    await wait(async () => await c.locator('.pv-txt').count() > 0, 'text drawn without stream');
    assert.equal(await refresh(c).getAttribute('data-trackable'), 'false');
    n = previews.length;
    await refresh(c).click();
    await settle(n + 1);
    assert.equal(watches.length, 0);
    await page.evaluate(() => { window.WsOpenStream = window.__openStream; });
  },
  async pointer_hold() {
    assert.equal(await page.evaluate(() => typeof window.WsOpenStream), 'function', 'session frame exposes WsOpenStream');
    const c = await open();
    assert.equal(await refresh(c).getAttribute('aria-pressed'), 'false');
    assert.equal(await refresh(c).getAttribute('title'), await ko('js.preview.track.tip.idle'));
    await shot(c, 'idle');
    // Short click: exactly one reload, no tracking.
    let n = previews.length;
    await refresh(c).click();
    await settle(n + 1);
    assert.equal(previews.length, n + 1);
    assert.equal((await tr()).tracking, false);
    // Mid-hold: freeze the hold's rAF to capture and check the ring.
    await page.evaluate(() => {
      const raf = window.requestAnimationFrame.bind(window);
      window.__held = [];
      window.requestAnimationFrame = cb => window.__pause ? (window.__held.push(cb), 0) : raf(cb);
    });
    const p = await center(c);
    await tab.mouse.move(p.x, p.y); await tab.mouse.down();
    await wait(() => refresh(c).evaluate(b => {
      const arc = b.querySelector('.pv-hold-arc'), per = parseFloat(arc.style.strokeDasharray), off = parseFloat(arc.style.strokeDashoffset);
      return b.classList.contains('is-holding') && off < per * 0.55;
    }), 'ring half filled');
    await page.evaluate(() => { window.__pause = true; });
    const ring = await refresh(c).evaluate(b => {
      const svg = b.querySelector('.pv-hold-ring'), rect = b.querySelector('.pv-hold-arc');
      return { vb: svg.getAttribute('viewBox'), w: b.offsetWidth, h: b.offsetHeight, rx: +rect.getAttribute('rx'), tip: b.querySelector('.pv-hold-tip').textContent, open: b.querySelector('.pv-hold-tip').classList.contains('is-open') };
    });
    assert.equal(ring.vb, '0 0 ' + ring.w + ' ' + ring.h, 'ring sized to the live button');
    assert(ring.rx > 0 && ring.rx <= 6.5, 'idle ring keeps the rounded-rect radius');
    assert(ring.open && /^트래킹 모드 전환 중… 0\.\d\d초$/.test(ring.tip), 'hold tip text: ' + ring.tip);
    await shot(c, 'mid-hold');
    n = previews.length;
    await page.evaluate(() => { window.__pause = false; const h = window.__held; window.__held = []; h.forEach(cb => requestAnimationFrame(cb)); });
    await wait(async () => (await tr()).tracking, 'hold completes into tracking');
    await tab.mouse.up();
    await tracking(c, true);
    // The only allowed fetch is the start reconciliation after the socket opens.
    await settle(n + 1);
    await wait(async () => (await c.locator('.pv-refresh-rel').textContent()) !== '', 'counter live');
    assert.equal(previews.length, n + 1, 'post-hold click is suppressed');
    assert.equal(await refresh(c).getAttribute('aria-pressed'), 'true');
    await wait(() => watches.some(w => !w.closed && /\/fs\/watch\?path=/.test(w.url) && !/text=1/.test(w.url)), 'watch socket at /fs/watch');
    // Hold again to stop; the socket closes.
    await pointerHold(c);
    await tracking(c, false);
    await wait(() => watches.every(w => w.closed), 'watch socket closed');
    // A cancelled hold (pointer leaves) neither toggles nor reloads.
    n = previews.length;
    await tab.mouse.move(p.x, p.y); await tab.mouse.down();
    await wait(async () => (await tr()).hold, 'hold started');
    await tab.mouse.move(p.x, p.y + 80);
    await wait(async () => !(await tr()).hold, 'pointerleave cancels');
    await tab.mouse.up();
    await frames();
    assert.equal(previews.length, n);
    assert.equal((await tr()).tracking, false);
  },
  async keyboard_hold() {
    const c = await open();
    await refresh(c).focus();
    let n = previews.length;
    await tab.keyboard.press(' ');
    await settle(n + 1);
    assert.equal(previews.length, n + 1, 'short Space reloads once');
    n = previews.length;
    await tab.keyboard.press('Enter');
    await settle(n + 1);
    assert.equal(previews.length, n + 1, 'short Enter reloads once');
    // Escape cancels a keyboard hold without toggling or reloading.
    n = previews.length;
    await tab.keyboard.down('Enter');
    await wait(async () => (await tr()).hold, 'keyboard hold started');
    await tab.keyboard.press('Escape');
    await wait(async () => !(await tr()).hold, 'Escape cancels');
    await tab.keyboard.up('Enter');
    await frames();
    assert.equal(previews.length, n, 'cancelled hold does not reload');
    assert.equal((await tr()).tracking, false);
    // A full Space hold starts tracking with exactly one load.
    await tab.keyboard.down(' ');
    await wait(async () => (await tr()).tracking, 'keyboard hold completes');
    await tab.keyboard.up(' ');
    await tracking(c, true);
    await settle(n + 1);
    await frames();
    assert.equal(previews.length, n + 1, 'key release after hold is suppressed');
    assert.equal(await page.evaluate(() => document.activeElement && document.activeElement.hasAttribute('data-pv-refresh')), true, 'focus survives header rebuilds');
    await tab.keyboard.down('Enter');
    await wait(async () => !(await tr()).tracking, 'keyboard hold stops tracking');
    await tab.keyboard.up('Enter');
    await tracking(c, false);
  },
  async counter() {
    const c = await open();
    const rel = () => c.locator('.pv-refresh-rel').textContent();
    assert.equal((await tr()).timer, false, 'idle card keeps no ticker');
    await startTracking(c);
    await wait(async () => await rel() === '0초', '0초');
    assert.equal((await tr()).timer, true, 'ticker only while tracking');
    const idleFetches = previews.length;
    for (const [age, want] of [[59000, '59초'], [60000, '1분'], [59 * 60000 + 59000, '59분'], [3600000, '1시간+'], [2 * 3600000 + 5000, '2시간+']]) {
      assert.equal(await setAge(age), want, 'counter for ' + age + 'ms');
    }
    assert.equal(await page.evaluate(() => {
      const t = window.previewTestCard._pvTrack;
      t.lastSync = Date.now() - (2 * 3600000 + 5000);
      document.dispatchEvent(new Event('visibilitychange'));
      return t.btn.title === wsT('js.preview.track.tip.on', '2시간+');
    }), true, 'tracking title carries the counter');
    // Hidden pages pause the ticker; restoring snaps the label. One synchronous
    // turn, because a watch-driven reload may legitimately repaint at any time
    // (each successful load restarts the counter, hidden or not).
    assert.deepEqual(await page.evaluate(() => {
      const t = window.previewTestCard._pvTrack;
      Object.defineProperty(document, 'hidden', { get: () => true, configurable: true });
      document.dispatchEvent(new Event('visibilitychange'));
      const hiddenTimer = !!t.timer;
      t.lastSync = Date.now() - 5000;
      delete document.hidden;
      document.dispatchEvent(new Event('visibilitychange'));
      return { hiddenTimer, restored: t.rel.textContent, timer: !!t.timer };
    }), { hiddenTimer: false, restored: '5초', timer: true }, 'hidden page keeps no ticker; restore snaps');
    // Each successful load resets the counter.
    assert.equal(await setAge(42000), '42초');
    console.log('counter: watch-driven reloads while idle=' + (previews.length - idleFetches));
    const n = previews.length;
    await refresh(c).click();
    await settle(n + 1);
    await wait(async () => await rel() === '0초', 'reload resets counter');
    await shot(c, 'tracking');
    await pointerHold(c);
    await tracking(c, false);
    assert.equal((await tr()).timer, false, 'stopping clears the ticker');
    assert.equal(await rel(), '');
  },
  async file_change() {
    const c = await open();
    await width(c, 600);
    await startTracking(c);
    await c.evaluate(el => { el.querySelector('[data-pv-refresh]').__persist = 1; });
    await setAge(30000);
    write(textName, 'changed by an external writer\n');
    await wait(async () => (await c.locator('.pv-txt').textContent()).includes('changed by an external writer'), 'change event reloads the preview');
    assert.equal(await c.evaluate(el => el.querySelector('[data-pv-refresh]').__persist), 1, 'Refresh node persists across head() rebuilds');
    assert.equal(await c.locator('[data-pv-refresh]').count(), 1);
    await wait(async () => await c.locator('.pv-refresh-rel').textContent() === '0초', 'counter reset by the change reload');
    assert.equal(await refresh(c).getAttribute('data-tracking'), 'true');
    assert.equal(await c.locator('.pv-hold-ring rect').count(), 2, 'ring survives');
    await shot(c, 'tracking-change');
  },
  async image_change() {
    await png(40, 20, '#3a7');
    const c = await open(pngName);
    await startTracking(c);
    const img = c.locator('.pv-img img');
    // The opening draw has no token; the tracking start load redraws with one.
    await wait(async () => await img.evaluate(el => el.complete && el.naturalWidth === 40 && /[?&]v=\d+$/.test(el.getAttribute('src'))), 'tracking load carries the reload token');
    const first = await img.getAttribute('src');
    await png(64, 32, '#c33');
    await wait(async () => await img.evaluate(el => el.complete && el.naturalWidth === 64), 'new picture after change');
    const second = await img.getAttribute('src');
    assert.notEqual(second, first, 'each reload gets a fresh page-wide token');
  },
  async end_deleted() {
    const c = await open();
    await width(c, 600);
    await startTracking(c);
    fs.unlinkSync(path.join(root, textName));
    const banner = c.locator('[data-pv-banner="track-error"]');
    await banner.waitFor({ state: 'visible' });
    await tracking(c, false);
    assert.equal(await banner.locator('.pv-banner-title').textContent(), await ko('js.preview.track.error.title'));
    assert.equal(await banner.locator('.pv-banner-meta').textContent(), await ko('js.preview.track.error.deleted'));
    await wait(() => watches.every(w => w.closed), 'stream closed after end');
    await shot(c, 'watch-error');
    await c.locator('[data-pv-track-error="dismiss"]').click();
    await banner.waitFor({ state: 'detached' });
    // No reconnect: the card stays click-only-capable but not tracking.
    assert.equal((await tr()).tracking, false);
    assert.equal(watches.length, 1, 'no reconnect after end');
  },
  async eye_stops() {
    const c = await open();
    await width(c, 600);
    await startTracking(c);
    await eye(c).click();
    await editor(c).waitFor({ state: 'visible' });
    await tracking(c, false);
    await wait(() => watches.every(w => w.closed), 'Eye closes the stream');
    const info = c.locator('[data-pv-banner="track-stopped"]');
    await info.waitFor({ state: 'visible' });
    assert.equal(await info.locator('.pv-banner-title').textContent(), await ko('js.preview.track.stopped.edit'));
    const chip = c.locator('.pv-incompat-chip');
    assert.equal(await chip.isVisible(), true, 'edit bar names the exclusion');
    assert.equal(await refresh(c).getAttribute('title'), await ko('js.preview.track.tip.edit'));
    await shot(c, 'eye-stopped');
    await info.locator('.pv-banner-dismiss').click();
    await info.waitFor({ state: 'detached' });
  },
  async pending_eye() {
    const c = await open();
    await width(c, 600);
    await page.evaluate(() => {
      const orig = window.WsOpenStream;
      window.__pendingOpen = null;
      window.WsOpenStream = (path, on) => {
        const open = on.open;
        on.open = () => { window.__pendingOpen = open; };
        return orig(path, on);
      };
    });
    let release, entered, fulfilled;
    const held = new Promise(resolve => release = resolve);
    const requested = new Promise(resolve => entered = resolve);
    const delivered = new Promise(resolve => fulfilled = resolve);
    await ctx.route(/\/fs\/source\?/, async route => {
      const response = await route.fetch();
      entered();
      await held;
      await route.fulfill({ response });
      fulfilled();
    });
    await eye(c).click();
    await requested;
    await pointerHold(c);
    await tracking(c, true);
    await wait(() => page.evaluate(() => !!window.__pendingOpen), 'socket open deferred');
    const response = tab.waitForResponse(/\/fs\/source\?/);
    release();
    await delivered;
    await (await response).finished();
    await ctx.unroute(/\/fs\/source\?/);
    await frames();
    assert.equal(await editor(c).count(), 0, 'pending Eye cannot enter edit during tracking');
    const n = previews.length;
    await page.evaluate(() => window.__pendingOpen());
    await settle(n + 1);
    await eye(c).click();
    await editor(c).waitFor({ state: 'visible' });
    await editor(c).fill('retained draft');
    await frames();
    assert.equal(await editor(c).inputValue(), 'retained draft');
    await tracking(c, false);
  },
  async edit_clean() {
    const c = await open();
    await width(c, 600);
    await eye(c).click();
    await editor(c).waitFor({ state: 'visible' });
    await startTracking(c);
    await editor(c).waitFor({ state: 'detached' });
    assert.equal(await c.evaluate(el => el.classList.contains('pv-is-view-only')), true, 'clean edit switches to view-only');
    await wait(async () => await c.locator('.pv-txt').count() > 0, 'preview redrawn');
  },
  async edit_dirty() {
    const original = read(textName);
    const c = await open();
    await width(c, 600);
    await eye(c).click();
    await editor(c).waitFor({ state: 'visible' });
    await editor(c).fill('unsaved draft\n');
    await wait(() => c.evaluate(el => el.classList.contains('pv-is-dirty')), 'dirty');
    assert.equal(await refresh(c).getAttribute('title'), await ko('js.preview.track.tip.dirty'));
    await pointerHold(c);
    const guard = c.locator('[data-pv-banner="guard"]');
    await guard.waitFor({ state: 'visible' });
    assert.equal(await guard.locator('.pv-banner-title').textContent(), await ko('js.preview.edit.guard.track'));
    assert.equal(await guard.locator('[data-pv-guard="save"]').textContent(), await ko('js.preview.track.guard.save'));
    assert.equal(await guard.locator('[data-pv-guard="discard"]').textContent(), await ko('js.preview.track.guard.discard'));
    await shot(c, 'edit-guard');
    await c.locator('[data-pv-guard="cancel"]').click();
    await guard.waitFor({ state: 'hidden' });
    assert.equal(await editor(c).inputValue(), 'unsaved draft\n', 'cancel keeps editing');
    assert.equal((await tr()).tracking, false);
    assert.equal(watches.length, 0);
    await pointerHold(c);
    await guard.waitFor({ state: 'visible' });
    await c.locator('[data-pv-guard="discard"]').click();
    await tracking(c, true);
    await editor(c).waitFor({ state: 'detached' });
    assert.equal(read(textName), original, 'discard leaves disk untouched');
    await wait(async () => (await c.locator('.pv-txt').textContent()) === original, 'preview shows disk text');
  },
  async late_open() {
    const c = await open();
    // Test hook: hold the stream's open callback and drop change events until
    // released, as if a write landed between the preview fetch and watch admission.
    await page.evaluate(() => {
      const orig = window.WsOpenStream;
      window.__gate = { dropped: 0, ready: false, release: null };
      window.WsOpenStream = (p, on) => {
        let released = false;
        const o = on.open, ch = on.events.change;
        on.open = () => { window.__gate.ready = true; window.__gate.release = () => { released = true; if (o) o(); }; };
        on.events.change = d => { if (released) ch(d); else window.__gate.dropped++; };
        return orig(p, on);
      };
    });
    const n = previews.length;
    await pointerHold(c);
    await tracking(c, true);
    await wait(() => page.evaluate(() => window.__gate.ready), 'socket open held');
    await frames();
    assert.equal(previews.length, n, 'no start reconciliation before the socket opens');
    write(textName, 'written before admission\n');
    await wait(() => page.evaluate(() => window.__gate.dropped > 0), 'change event withheld');
    assert.equal(previews.length, n, 'withheld change causes no reload');
    assert.equal(await refresh(c).getAttribute('data-tracking'), 'true');
    await page.evaluate(() => window.__gate.release());
    await wait(async () => (await c.locator('.pv-txt').textContent()).includes('written before admission'), 'open reconciles the latest content');
    assert.equal(previews.length, n + 1, 'exactly one reconciliation load');
  },
  async window_blur() {
    const c = await open();
    const idle = () => refresh(c).evaluate(b => {
      const arc = b.querySelector('.pv-hold-arc');
      return !b.classList.contains('is-holding') && arc.style.strokeDashoffset === arc.style.strokeDasharray;
    });
    const n = previews.length;
    const p = await center(c);
    await tab.mouse.move(p.x, p.y); await tab.mouse.down();
    await wait(async () => (await tr()).hold, 'pointer hold started');
    await page.evaluate(() => window.dispatchEvent(new Event('blur')));
    await wait(async () => !(await tr()).hold, 'window blur cancels the pointer hold');
    // The press must outlast HOLD_DURATION_MS; nothing is awaited here.
    await page.evaluate(() => new Promise(r => setTimeout(r, 900)));
    await tab.mouse.up();
    await frames();
    assert.equal((await tr()).tracking, false, 'no transition after pointer blur');
    assert.equal((await tr()).starting, false);
    assert.equal(previews.length, n, 'no reload after pointer blur');
    assert.equal(await idle(), true, 'ring cleared');
    await refresh(c).focus();
    await tab.keyboard.down('Enter');
    await wait(async () => (await tr()).hold, 'keyboard hold started');
    await page.evaluate(() => window.dispatchEvent(new Event('blur')));
    await wait(async () => !(await tr()).hold, 'window blur cancels the keyboard hold');
    await page.evaluate(() => new Promise(r => setTimeout(r, 900)));
    await tab.keyboard.up('Enter');
    await frames();
    assert.equal((await tr()).tracking, false, 'no transition after keyboard blur');
    assert.equal(previews.length, n, 'no reload after keyboard blur');
    assert.equal(await idle(), true, 'ring cleared');
    assert.equal(watches.length, 0);
  },
  async change_burst() {
    const c = await open();
    await startTracking(c);
    await wait(async () => previews.length >= 2 && (await c.locator('.pv-txt').count()) > 0, 'start reconciliation');
    await frames();
    let inflight = 0, maxInflight = 0, delay = 400;
    await ctx.route(/\/fs\/preview\?/, async route => {
      inflight++; maxInflight = Math.max(maxInflight, inflight);
      try {
        // Deliberately slow responses; the delay is the scenario input.
        await new Promise(r => setTimeout(r, delay));
        await route.fetch().then(res => route.fulfill({ response: res }));
      } catch (e) {} finally { inflight--; }
    });
    const n = previews.length;
    const seen = new Set();
    const txt = () => c.locator('.pv-txt').textContent().catch(() => '');
    for (let i = 0; i < 20; i++) {
      write(textName, 'burst ' + i + '\n');
      await new Promise(r => setTimeout(r, 100));
      seen.add(await txt());
    }
    write(textName, 'burst final\n');
    await wait(async () => { seen.add(await txt()); return (await txt()).includes('burst final'); }, 'card shows the final content');
    assert(maxInflight <= 1, 'at most one tracking reload in flight, saw ' + maxInflight);
    assert(previews.length - n < 20, 'requests coalesce: ' + (previews.length - n));
    assert(Array.from(seen).filter(s => s.includes('burst')).length >= 2, 'preview advances during sustained writes: ' + JSON.stringify(Array.from(seen)));
    // Stop while a slow reload is in flight and another change is pending.
    delay = 2000;
    write(textName, 'stop one\n');
    await wait(() => inflight >= 1, 'slow reload in flight');
    write(textName, 'stop two\n');
    await wait(async () => (await page.evaluate(() => window.previewTestCard._pvTrack.pending)), 'second change pending');
    await pointerHold(c);
    await tracking(c, false);
    assert.deepEqual(await page.evaluate(() => { const t = window.previewTestCard._pvTrack; return [t.pending, !!t.flight]; }), [false, false], 'stop clears pending and in-flight state');
    const m = previews.length;
    // Negative check: wait past the delayed response; no trailing request may follow.
    await page.evaluate(() => new Promise(r => setTimeout(r, 2600)));
    assert.equal(previews.length, m, 'no request after stopTracking');
    assert.equal(inflight, 0);
  },
  async narrow() {
    const c = await open();
    await width(c, 360);
    const idle = await geometry(c);
    await startTracking(c);
    for (const age of [59000, 59 * 60000, 2 * 3600000]) {
      await setAge(age);
      await settled(c);
      const g = await geometry(c);
      assert(g.row.length > 0);
      assert(Math.max(...g.row.map(r => r.top)) < Math.min(...g.row.map(r => r.bottom)), 'header buttons share one band: ' + JSON.stringify(g));
      assert(g.row.every(r => r.right <= g.right + 1), 'no clipping beyond .bc-in: ' + JSON.stringify(g));
      assert.equal(g.hdHeight, idle.hdHeight, 'header height stays with the expanded counter');
    }
    await setAge(59000);
    await settled(c);
    await shot(c, 'narrow-360');
  }
};
(async () => {
  write(textName, 'name: preview tracking\nmode: live\n'); write(mdName, '# Tracking\n');
  browser = await chromium.launch({ headless: true });
  try {
    ctx = await browser.newContext({ viewport: { width: 1920, height: 1100 }, locale: 'ko-KR', colorScheme: 'dark', deviceScaleFactor: 1 });
    ctx.setDefaultTimeout(budget);
    await ctx.addCookies([
      { name: 'ws_dashboard_lang', value: 'ko', url: base },
      { name: 'ws_dashboard_theme', value: 'dark', url: base }
    ]);
    tab = await ctx.newPage();
    tab.on('pageerror', e => errors.push(e.message));
    tab.on('console', m => {
      if (m.type() !== 'error') return;
      const location = m.location().url || '';
      if (/favicon|\/tracker\/stores|\/tickets\/graph|\/api\/voice\/capabilities/.test(location)) return;
      errors.push(m.text() + ' ' + location);
    });
    tab.on('dialog', async d => { dialogs.push(d.type() + ': ' + d.message()); await d.dismiss(); });
    tab.on('request', r => { if (/\/fs\/preview\?/.test(r.url())) previews.push(r.url()); });
    tab.on('websocket', ws => {
      if (!/\/fs\/watch\?/.test(ws.url())) return;
      const w = { url: ws.url(), closed: false };
      watches.push(w);
      ws.on('close', () => { w.closed = true; });
    });
    await tab.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
    await tab.locator('iframe.sframe.on').waitFor();
    page = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await page.waitForFunction(() => window.WsPreview && window.WsCards && WsCards.gallery() && window.wsCanSwapSession);
    assert.equal(await page.evaluate(() => wsI18n.lang), 'ko');
    await tests[scenario]();
    assert.deepEqual(dialogs, [], 'no native dialogs');
    assert.deepEqual(errors, [], 'no pageerror or unexpected console.error');
    console.log('PASS ' + scenario + '; preview fetches=' + previews.length + '; watch sockets=' + watches.length);
  } finally {
    if (errors.length) console.log('Observed JS errors: ' + JSON.stringify(errors));
    if (page && !page.isDetached()) await page.evaluate(() => WsPreview.allowUnload(true)).catch(() => {});
    await browser.close();
  }
})().catch(e => { console.error(e.stack || e); process.exitCode = 1; });
`
