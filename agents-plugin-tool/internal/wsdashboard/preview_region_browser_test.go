//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestPreviewRegionBrowser drives the preview card region capture overlay in
// Chromium against the real dashboard bundle: camera availability on image
// and frame cards (session gallery, explorer pane, global gallery), the
// draw/resize/move clamping, the letterboxed image crop into a composer
// capsule, Esc cancel, the frame browser fallback, session loss, and the
// 360px header. Set WS_PREVIEW_REGION_SHOT_DIR to keep visual captures
// (never committed).
func TestPreviewRegionBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t, func(o *DaemonOptions) { o.Config, _ = workflowModeTestBackend(t) })
	addLivePeer(t, f)
	bindTestAlertHistory(t, f.d)
	projection, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer projection.Close()
	f.d.SetLockService(wakeLockService{projection})
	script := filepath.Join(t.TempDir(), "preview-region.cjs")
	if err := os.WriteFile(script, []byte(previewRegionBrowserScript), 0o600); err != nil {
		t.Fatal(err)
	}
	fallback := filepath.Join(t.TempDir(), "fallback.js")
	if err := os.WriteFile(fallback, []byte(previewLineageResponder), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{
		"capture_note_above_preview", "presence", "hidden", "session_loss", "draw_clamp", "crop", "escape", "frame", "narrow",
		"frame_context", "frame_geometry", "frame_fallback", "frame_svg", "frame_hostile", "frame_supersede", "frame_timeout", "frame_reload",
		"frame_electron", "frame_busy", "frame_busy_timeout", "frame_cancel", "frame_legacy",
		"coalesced_drag", "clear_note", "frame_clip", "frame_embed_clip",
		"frame_deep_dom", "frame_multi_items", "frame_center_gap", "frame_secondary",
		"image_annotate", "frame_annotate",
	} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, node, script, f.base, f.project, scenario, fallback).CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("Chromium preview region %s: %v", scenario, err)
			}
		})
	}
}

const previewRegionBrowserScript = `
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, root, scenario, fallback] = process.argv.slice(2);
const budget = process.env.CI && !/^(0|false)$/i.test(process.env.CI) ? 45000 : 15000;
const shots = process.env.WS_PREVIEW_REGION_SHOT_DIR;
const prefix = 'preview-region-' + scenario;
const pngName = prefix + '.png', wideName = prefix + '-wide.png', htmlName = prefix + '.html', txtName = prefix + '.txt';
const errors = [], dialogs = [];
let browser, ctx, tab, page, frameOffset;
const sessionCard = () => page.locator('.bcard[data-kind="preview"]:not([data-global-card])');
const camera = c => c.locator('[data-pv-camera]');
const layer = c => c.locator('[data-pv-capture-layer]');
const note = () => page.locator('.bpc-pop[data-kind="capture-note"]:not([hidden])');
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
const ko = (key, ...args) => page.evaluate(([k, a]) => wsT(k, ...a), [key, args]);
async function png(name, w, h, halves) {
  const data = await page.evaluate(({ w, h, halves }) => {
    const cv = document.createElement('canvas');
    cv.width = w; cv.height = h;
    const g = cv.getContext('2d');
    g.fillStyle = halves[0]; g.fillRect(0, 0, w / 2, h);
    g.fillStyle = halves[1]; g.fillRect(w / 2, 0, w / 2, h);
    return cv.toDataURL('image/png').split(',')[1];
  }, { w, h, halves });
  fs.writeFileSync(path.join(root, name), Buffer.from(data, 'base64'));
}
async function openSession(name) {
  await page.evaluate(name => { window.previewTestCard = WsPreview.open(name); }, name);
  const c = sessionCard();
  await drawn(c, name);
  return c;
}
async function drawn(c, name, source) {
  if (source) await wait(() => c.evaluate(el => !!el.querySelector('.pv-txt')), 'source drawn');
  else if (/\.png$/.test(name)) await wait(() => c.evaluate(el => { const i = el.querySelector('.pv-img img'); return !!(i && i.complete && i.naturalWidth); }), 'image drawn');
  else if (/\.(html|svg)$/.test(name)) await wait(() => c.evaluate(el => !!el.querySelector('.pv-sand-stage > iframe')), 'frame drawn');
  else await wait(() => c.evaluate(el => !!el.querySelector('.pv-txt')), 'text drawn');
  await frames();
}
async function globalAPI(body) {
  return page.evaluate(async body => {
    const res = await fetch('/api/gallery/global-panels', body ? {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body)
    } : {});
    if (!res.ok) throw new Error('global panels HTTP ' + res.status);
    return res.json();
  }, body);
}
// Global cards are host-owned, never session-owned, so the daemon answers
// HTML there as source rather than as a sandboxed frame.
async function globalCard(name) {
  for (const p of (await globalAPI()).panels || []) await globalAPI({ action: 'remove', id: p.id });
  const res = await globalAPI({ action: 'add', kind: 'preview', title: name, data: { root, path: name } });
  const id = res.panel.id;
  await page.locator('.gal-dot.global[data-global="' + id + '"]').click();
  const c = page.locator('.bcard[data-global-card="' + id + '"]');
  await drawn(c, name, /\.html$/.test(name));
  return c;
}
async function pane(name, renderActions) {
  const id = 'region-pane-' + (renderActions ? 'acts' : 'bare');
  await page.evaluate(({ id, name, renderActions }) => {
    let host = document.getElementById(id);
    if (!host) {
      host = document.createElement('section');
      host.id = id;
      host.style.cssText = 'position:fixed;left:' + (renderActions ? 20 : 600) + 'px;top:80px;width:520px;height:420px;display:flex;flex-direction:column;z-index:40;background:var(--wb-card)';
      document.body.appendChild(host);
      window[id] = WsPreview.createPane(host, null, renderActions ? { renderActions: true } : {});
    }
    window[id].open(name);
  }, { id, name, renderActions });
  const c = page.locator('#' + id);
  await drawn(c, name);
  return c;
}
// Local (frame) px to top-level mouse coordinates.
const at = (x, y) => ({ x: frameOffset.x + x, y: frameOffset.y + y });
async function drag(x0, y0, x1, y1) {
  const a = at(x0, y0), b = at(x1, y1);
  await tab.mouse.move(a.x, a.y);
  await tab.mouse.down();
  await tab.mouse.move((a.x + b.x) / 2, (a.y + b.y) / 2, { steps: 3 });
  await tab.mouse.move(b.x, b.y, { steps: 3 });
  await tab.mouse.up();
  await frames();
}
const rectOf = (c, sel) => c.evaluate((el, sel) => {
  const n = el.querySelector(sel);
  if (!n) return null;
  const r = n.getBoundingClientRect();
  return { x: r.left, y: r.top, w: r.width, h: r.height, r: r.right, b: r.bottom };
}, sel);
const box = c => rectOf(c, '.pv-rc-box:not([hidden])');
function near(a, b, label, tol = 1.01) { assert(Math.abs(a - b) <= tol, label + ': ' + a + ' vs ' + b); }
async function startCamera(c) {
  await camera(c).click();
  await layer(c).and(page.locator('[data-ready]')).waitFor();
  assert.equal(await camera(c).getAttribute('aria-pressed'), 'true');
}
async function select(c, x0, y0, x1, y1) {
  await drag(x0, y0, x1, y1);
  await note().waitFor({ state: 'visible' });
  return box(c);
}
async function selectViaStep2(c, x0, y0, x1, y1) {
  await drag(x0, y0, x1, y1);
  await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
  await c.locator('[data-annotate-action="next"]').click();
  await note().waitFor({ state: 'visible' });
  return box(c);
}
async function backToEdit(c) {
  await note().locator('.pv-rc-reselect').click();
  await wait(async () => await note().count() === 0, 'note closed on Back to edit');
  await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
}
async function reselect(c) {
  await note().locator('.pv-rc-reselect').click();
  await wait(async () => await note().count() === 0 && !(await box(c)), 'selection cleared');
}
async function noCapture(c) {
  await wait(async () => await layer(c).count() === 0, 'overlay removed');
  assert.equal(await c.evaluate(el => !!el.querySelector('[data-pv-capture]')), false, 'body capture marker removed');
  assert.equal(await camera(c).getAttribute('aria-pressed'), 'false');
}
async function composerState() {
  return page.evaluate(() => ({ rows: document.getElementById('ctext').wsc.snapshot().length, images: captureTest.images().length }));
}
async function shot(target, name) {
  if (!shots) return;
  fs.mkdirSync(shots, { recursive: true });
  await target.screenshot({ path: path.join(shots, name + '.png'), animations: 'allow' });
  console.log('capture ' + name + '.png');
}
async function geometry(c) {
  return c.evaluate(el => {
    const right = el.querySelector('.bc-in').getBoundingClientRect().right;
    const hd = el.querySelector('.bc-hd');
    const row = Array.from(hd.querySelectorAll('button')).filter(b => b.getClientRects().length && getComputedStyle(b).visibility !== 'hidden')
      .map(b => { const r = b.getBoundingClientRect(); return { cls: b.className, top: r.top, bottom: r.bottom, right: r.right }; });
    return { row, right, hdHeight: hd.getBoundingClientRect().height, cam: row.some(r => /pv-cam-btn/.test(r.cls)) };
  });
}
async function width(c, w) {
  await c.evaluate((el, w) => {
    el.style.setProperty('width', w + 'px', 'important');
    el.style.setProperty('min-width', w + 'px', 'important');
    el.style.setProperty('max-width', w + 'px', 'important');
  }, w);
  await frames();
}
async function frameSetup(mode, svg) {
  const name = svg ? prefix + '.svg' : htmlName;
  const script = mode ? '<script>(' + function (mode) {
    window.addEventListener('message', function (e) {
      const q = e.data && e.data.wsPreviewLineage;
      if (q) {
        e.stopImmediatePropagation();
        if (mode === 'hostile') {
          const long = 'div#' + 'x'.repeat(150) + '\n.a.b.c.d.e';
          parent.postMessage({ wsPreviewLineage: { id: q.id - 1, ok: true, chain: ['STALE'], target: 'STALE', text: 'STALE' } }, '*');
          parent.postMessage({ wsPreviewLineage: { id: q.id, ok: true, chain: Array(20).fill(long), target: 'h1#target\n.a.b.c.d.e',
            context: { v: 1, source: 'frame', nodes: [{ id: 1, parent: null, segment: 'div', children: [], value: 'private' }], hits: [1], partial: false, truncated: false }, text: ('long\n text ').repeat(80) } }, '*');
        }
      }
      const reply = e.data && e.data.testReply;
      if (reply) {
        parent.postMessage({ wsPreviewLineage: { id: reply.id, ok: true, chain: ['html', 'body'], target: reply.target, text: 'latest text' } }, '*');
        parent.postMessage({ testReplyDelivered: reply.id }, '*');
      }
    });
  }.toString() + ')(' + JSON.stringify(mode) + ')</script>' : '';
  fs.writeFileSync(path.join(root, name), svg
    ? '<svg xmlns="http://www.w3.org/2000/svg" width="600" height="300"><rect id="tile" class="paint" width="600" height="300" fill="#678"/></svg>'
    : '<!doctype html><body style="margin:0"><main id="content" class="preview"><h1 id="target" class="title" style="margin:0;height:200px">Region text</h1></main>' + script + '</body>');
  const c = await openSession(name);
  const fr = await (await c.locator('.pv-sand-stage > iframe').elementHandle()).contentFrame();
  await fr.waitForFunction(() => document.readyState === 'complete');
  await startCamera(c);
  const r = await rectOf(c, '.pv-sand-stage > iframe');
  await drag(r.x + 15, r.y + 12, r.x + 135, r.y + 72);
  return { c, fr, r };
}
async function settled() {
  await wait(() => page.evaluate(() => !previewTestCard._pvRegion.pending), 'latest result settled');
}
async function result() {
  return page.evaluate(() => {
    const s = previewTestCard._pvRegion;
    return { context: s.result && s.result.context, rect: s.result && s.result.rect, lineage: s.result && s.result.lineage, raster: s.result && s.result.raster,
      id: s.lineagePending && s.lineagePending.id, seq: s.resultSeq };
  });
}
async function captureWire(text) {
  const parts = await page.evaluate(text => window.WsCaptureCodec.parseCaptures(text), text);
  const captures = parts.filter(part => part.capture).map(part => part.capture);
  assert.equal(captures.length, 1, text);
  return captures[0];
}
async function attachFrame(text) {
  await note().waitFor({ state: 'visible' });
  if (text) await note().locator('.bpc-input').fill(text);
  await note().locator('.bpc-apply').click();
  await noCapture(sessionCard());
  return page.evaluate(() => captureTest.inlineSend());
}
async function replyLineage(fr, id, target) {
  await page.evaluate(() => {
    window.replyDelivered = 0;
    if (!window.replyObserver) {
      window.replyObserver = e => { if (e.data.testReplyDelivered) window.replyDelivered = e.data.testReplyDelivered; };
      window.addEventListener('message', window.replyObserver);
    }
  });
  await fr.evaluate(({ id, target }) => window.postMessage({ testReply: { id, target } }, '*'), { id, target });
  await wait(() => page.evaluate(id => window.replyDelivered === id, id), 'reply reached parent');
}
async function adjust(c, dx) {
  const b = await box(c);
  await drag(b.r, b.y + b.h / 2, b.r + dx, b.y + b.h / 2);
}
async function syntheticAdjust(dx) {
  // Native capture hides pointer chrome until IPC settles. Dispatch real
  // pointer events to exercise replacement while that boundary is held.
  await page.evaluate(dx => {
    const s = previewTestCard._pvRegion, b = s.box.getBoundingClientRect();
    const target = s.box.querySelector('.h-e');
    const event = (type, x) => new PointerEvent(type, { bubbles: true, pointerId: 77, isPrimary: true, pointerType: 'mouse', button: 0, clientX: x, clientY: b.top + b.height / 2 });
    target.dispatchEvent(event('pointerdown', b.right));
    s.layer.dispatchEvent(event('pointermove', b.right + dx));
    s.layer.dispatchEvent(event('pointerup', b.right + dx));
  }, dx);
}
async function captureStub(where, mode, legacy) {
  const target = where === 'outer' ? tab : page;
  await target.evaluate(({ mode, legacy }) => {
    window.__wsDesktopCaps = { shell: 'electron', apiVersion: 1, features: [legacy ? 'capture.v1' : 'capture.rect.v1'] };
    const state = window.captureStub = { calls: [], active: 0, peak: 0, mode, release: null };
    window.wsDaemonNativeCapture = { capture: async ({ rect }) => {
      state.active++; state.peak = Math.max(state.peak, state.active);
      const owner = window.previewTestCard ? window : document.querySelector('iframe.sframe.on').contentWindow;
      const s = owner.previewTestCard._pvRegion;
      const pop = owner.document.querySelector('.bpc-pop[data-kind="capture-note"]');
      const index = state.calls.length;
      state.calls.push({ rect, chrome: s.layer.getAttribute('data-chrome'), root: owner.document.documentElement.getAttribute('data-pv-capture-chrome'),
        overlayHidden: owner.getComputedStyle(s.layer).visibility === 'hidden',
        noteHidden: !pop || pop.hidden || owner.getComputedStyle(pop).visibility === 'hidden' });
      try {
        if (state.mode === 'hold') await new Promise(resolve => { state.release = resolve; });
        if (state.mode === 'always-busy' || (state.mode === 'busy' && index === 0)) return { ok: false, error: 'busy' };
        if (state.mode === 'error') return { ok: false, error: 'screenshot_unavailable' };
        const cv = document.createElement('canvas');
        cv.width = rect.width * 2; cv.height = rect.height * 2;
        cv.getContext('2d').fillRect(0, 0, cv.width, cv.height);
        return { ok: true, png_base64: cv.toDataURL('image/png').split(',')[1] };
      } finally { state.active--; }
    } };
  }, { mode, legacy });
  return target;
}
async function captureState(target) {
  return target.evaluate(() => ({ calls: captureStub.calls, peak: captureStub.peak, active: captureStub.active }));
}
async function assertCaptureRestored(c, target) {
  const st = await captureState(target);
  assert(st.calls.length > 0, 'native capture called');
  assert(st.calls.every(v => v.chrome === 'hidden' && v.root === 'hidden' && v.overlayHidden && v.noteHidden), JSON.stringify(st.calls));
  assert.equal(st.peak, 1, 'native requests serialized');
  assert.equal(await layer(c).getAttribute('data-chrome'), null);
  assert.equal(await page.evaluate(() => document.documentElement.getAttribute('data-pv-capture-chrome')), null);
  await note().waitFor({ state: 'visible' });
}

// Real sandboxed frame -> camera collector -> Apply-time projection -> composer
// -> HTTP send. Geometry is explicit so each scenario runs independently.
async function projectedFrame(kind) {
  let body;
  if (kind === 'deep') body = Array.from({length:10},(_,i) => '<div id="level'+i+'">').join('') +
    '<button id="deep" style="width:300px;height:150px">Deep action</button>'+'</div>'.repeat(10);
  else if (kind === 'multi') body = '<main id="many" style="position:relative;width:320px;height:100px">' +
    Array.from({length:7},(_,i) => '<button id="item'+i+'" style="position:absolute;left:'+(i*44)+'px;top:10px;width:38px;height:40px">Action '+i+'</button>').join('')+'</main>';
  else body = '<main id="gap" style="position:relative;width:320px;height:180px">' +
    [[0,0],[240,0],[0,100],[240,100]].map(([x,y],i) => '<button id="corner'+i+'" style="position:absolute;left:'+x+'px;top:'+y+'px;width:60px;height:40px">Corner '+i+'</button>').join('')+'</main>';
  fs.writeFileSync(path.join(root,htmlName),'<!doctype html><body style="margin:0">'+body+'</body>');
  const c = await openSession(htmlName);
  const fr = await (await c.locator('.pv-sand-stage > iframe').elementHandle()).contentFrame();
  await fr.waitForFunction(() => document.readyState === 'complete' && document.querySelector('button'));
  await startCamera(c);
  const r = await rectOf(c,'.pv-sand-stage > iframe');
  if (kind === 'deep') await select(c,r.x+15,r.y+12,r.x+135,r.y+72);
  else await select(c,r.x+2,r.y+2,r.x+310,r.y+(kind === 'multi' ? 70 : 150));
  await settled();
  const context = (await result()).context;
  assert(context && context.nodes.length && context.hits.length,'real camera context collected');
  const sent = await attachFrame('projected '+kind);
  const wire = await captureWire(sent.text);
  const stored = await page.evaluate(() => document.getElementById('ctext').wsc.snapshot()[0].payload.capture);
  assert.deepEqual(stored.context,context,'Apply keeps the original camera context');
  const {v,...dom} = stored.projection;
  assert.equal(v,1);
  assert.deepEqual(wire.dom,dom,'send consumes the projection stored at Apply');
  assert.equal(wire.lineageState,'ok');
  const request = tab.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/s/livesession/message'));
  await page.locator('#csend').click();
  const response = await request;
  assert.equal(response.status(),200,await response.text());
  assert.equal(response.request().postDataJSON().text,sent.text,'projected envelope reaches HTTP unchanged');
  return {wire,context};
}

const tests = {
  async frame_deep_dom() {
    const {wire} = await projectedFrame('deep');
    assert.equal(wire.dom.ancestorsTruncated,true);
    assert.deepEqual(wire.dom.context,['div#level4','div#level5','div#level6','div#level7','div#level8','div#level9']);
    // The crop clips the button's painted text, so its excerpt stays redacted.
    assert.deepEqual(wire.dom.items,[{selector:'button#deep',text:''}]);
  },
  async frame_multi_items() {
    const {wire,context} = await projectedFrame('multi');
    assert(context.hits.length > 5,'collector provides more than five candidates');
    assert.equal(wire.dom.itemsTruncated,true);
    assert.equal(wire.dom.items.length,5);
    assert.equal(wire.dom.items[0].selector,'button#item3','centre candidate remains first');
    assert(wire.dom.items.every(it => /^button#item[0-6]$/.test(it.selector)));
    assert.equal(new Set(wire.dom.items.map(it => it.selector)).size,5);
  },
  async frame_center_gap() {
    const {wire} = await projectedFrame('gap');
    assert.equal(wire.dom.center,'main#gap');
    assert.deepEqual(wire.dom.items.map(it => it.selector).sort(),
      ['button#corner0','button#corner1','button#corner2','button#corner3']);
    assert.equal(wire.dom.itemsTruncated,false);
  },
  async frame_secondary() {
    await tab.evaluate(() => {
      window.werkschaftSecondary = true;
      window.__wsDesktopCaps = {shell:'electron',apiVersion:1,features:['audio.duck.v1']};
    });
    await frameSetup();
    await settled();
    assert.equal((await result()).raster,'secondary-window');
    assert.equal(await note().locator('.pv-rc-omitted').textContent(),await ko('js.preview.capture.fallback.secondary-window'));
    const sent = await attachFrame('secondary fallback');
    assert.equal((await captureWire(sent.text)).raster,'secondary-window');
  },
  async coalesced_drag() {
    const c = await openSession(pngName);
    await startCamera(c);
    const img = await rectOf(c, '.pv-img img');
    await frames();
    const measured = await page.evaluate(async ({ x, y }) => {
      const s = previewTestCard._pvRegion, trace = [], restores = [];
      const event = (type, px, py) => new PointerEvent(type, { bubbles: true, pointerId: 81, isPrimary: true,
        pointerType: 'mouse', button: 0, clientX: px, clientY: py });
      s.layer.dispatchEvent(event('pointerdown', x, y));
      for (const el of [s.layer, s.anchor]) {
        const original = el.getBoundingClientRect;
        el.getBoundingClientRect = function () { trace.push('read'); return original.call(this); };
        restores.push(() => { el.getBoundingClientRect = original; });
      }
      const probe = (el, key) => {
        let proto = el, d;
        while (proto && !(d = Object.getOwnPropertyDescriptor(proto, key))) proto = Object.getPrototypeOf(proto);
        Object.defineProperty(el, key, { configurable: true, get() { trace.push('read'); return d.get.call(this); } });
        restores.push(() => { delete el[key]; });
      };
      for (const key of ['offsetWidth', 'offsetLeft', 'offsetTop']) probe(s.layer, key);
      for (const key of ['scrollLeft', 'scrollTop', 'clientWidth', 'clientHeight']) probe(s.card.body, key);
      const originalStyle = window.getComputedStyle;
      window.getComputedStyle = function (el) {
        if (el === s.anchor) trace.push('read');
        return originalStyle.apply(this, arguments);
      };
      restores.push(() => { window.getComputedStyle = originalStyle; });
      const style = s.box.style;
      const proxy = new Proxy(style, { set(target, key, value) {
        if (['left', 'top', 'width', 'height'].includes(key)) trace.push('write');
        return Reflect.set(target, key, value, target);
      } });
      Object.defineProperty(s.box, 'style', { configurable: true, get() { return proxy; } });
      restores.push(() => { delete s.box.style; });
      try {
        for (let i = 1; i <= 50; i++) s.layer.dispatchEvent(event('pointermove', x + i * 2, y + i * 1.2));
        const synchronous = trace.slice();
        await new Promise(resolve => requestAnimationFrame(resolve));
        const rendered = trace.slice();
        // A cancellation flushes the last queued position, ignoring the
        // cancellation event's zero coordinates.
        restores.splice(0).forEach(fn => fn());
        s.layer.dispatchEvent(event('pointermove', x + 110, y + 70));
        s.layer.dispatchEvent(event('pointercancel', 0, 0));
        return { synchronous, rendered };
      } finally { restores.splice(0).forEach(fn => fn()); }
    }, { x: img.x + 20, y: img.y + 20 });
    assert.deepEqual(measured.synchronous, [], 'pointer bursts perform no geometry reads or box writes');
    assert.equal(measured.rendered.filter(x => x === 'read').length, 10, JSON.stringify(measured));
    assert.equal(measured.rendered.filter(x => x === 'write').length, 4, JSON.stringify(measured));
    assert(!measured.rendered.slice(measured.rendered.indexOf('write')).includes('read'), 'all geometry reads precede writes');
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    assert.equal(await note().count(), 0, 'Step 2 Draw keeps capture note closed');
    const b = await box(c);
    near(b.w, 110, 'cancel flushes final width');
    near(b.h, 70, 'cancel flushes final height');
    await c.locator('[data-annotate-action="next"]').click();
    await note().waitFor({ state: 'visible' });
    const sent = await attachFrame();
    const wire = await captureWire(sent.text);
    assert.equal(wire.card, 'image');
    assert([110,111].includes(wire.rect.width) && [70,71].includes(wire.rect.height), sent.text);
    console.log('50 pointermoves: 0 synchronous probes/writes; one rAF: 10 geometry probes, 4 box writes, no read after write');
  },
  async clear_note() {
    const c = await openSession(pngName);
    await startCamera(c);
    const img = await rectOf(c, '.pv-img img');
    await drag(img.x + 20, img.y + 20, img.x + 90, img.y + 80);
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    const initialBox = await box(c);
    await c.locator('[data-annotate-action="next"]').click();
    await note().waitFor({ state: 'visible' });
    assert.equal(await note().locator('.pv-rc-reselect').textContent(), await ko('js.capture.annotate.back'));
    await note().locator('.bpc-input').fill('erase this note');
    await backToEdit(c);
    assert.deepEqual(await box(c), initialBox, 'Back to edit preserves selection box');
    await c.locator('[data-annotate-action="next"]').click();
    await note().waitFor({ state: 'visible' });
    assert.equal(await note().locator('.bpc-input').inputValue(), 'erase this note');
    await note().locator('.bpc-input').fill('');
    await backToEdit(c);
    assert.deepEqual(await box(c), initialBox, 'Back to edit preserves selection box after clear');
    await c.locator('[data-annotate-action="next"]').click();
    await note().waitFor({ state: 'visible' });
    assert.equal(await note().locator('.bpc-input').inputValue(), '', 'cleared note stays empty after Back to edit');
    const sent = await attachFrame();
    assert.equal((await captureWire(sent.text)).note, '');
  },
  async frame_clip() {
    const target = await captureStub('local', 'ok');
    const { c } = await frameSetup();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    await c.locator('[data-annotate-action="next"]').click();
    await settled();
    await note().waitFor({ state: 'visible' });
    await backToEdit(c);
    await tab.keyboard.press('Escape');
    await noCapture(c);
    await page.evaluate(() => {
      const body = previewTestCard.body, wrap = document.createElement('div');
      wrap.id = 'region-clip';
      wrap.style.cssText = 'position:relative;overflow:hidden;width:260px;height:160px;flex:none';
      // Keep the outer card tall: otherwise its own clip would legitimately
      // hide the overflow-y:visible content tested in the second stage.
      body.parentNode.style.minHeight = body.parentNode.getBoundingClientRect().height + 'px';
      body.parentNode.insertBefore(wrap, body);
      wrap.appendChild(body);
      body.style.cssText = 'width:800px;height:300px;flex:none';
    });
    await frames();
    await startCamera(c);
    for (const axis of ['both', 'x']) {
      if (axis === 'x') {
        await backToEdit(c);
        await tab.keyboard.press('Escape');
        await noCapture(c);
        await page.evaluate(() => {
          const wrap = document.getElementById('region-clip');
          wrap.style.overflowX = 'clip'; wrap.style.overflowY = 'visible'; wrap.style.height = '40px';
        });
        await frames();
        await startCamera(c);
      }
      const fr = await rectOf(c, '.pv-sand-stage > iframe'), clip = await rectOf(c, '#region-clip');
      await drag(fr.x + 15, fr.y + 12, fr.x + 500, fr.y + (axis === 'x' ? 100 : 250));
      await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
      await c.locator('[data-annotate-action="next"]').click();
      await settled();
      await note().waitFor({ state: 'visible' });
      const b = await box(c), st = await captureState(target), r = st.calls[st.calls.length - 1].rect, metadata = (await result()).rect;
      assert(b.r <= clip.r + 0.01, 'drawable bounds clip above card body');
      assert(r.x >= clip.x - 1 && r.x + r.width <= clip.r + 1, 'native capture stays inside the visible x intersection');
      if (axis === 'both') {
        assert(b.b <= clip.b + 0.01);
        assert(r.y >= clip.y - 1 && r.y + r.height <= clip.b + 1, 'native capture stays inside the visible y intersection');
      } else {
        assert(b.b > clip.b + 20, 'overflow-y:visible must not clip the y axis');
        near(b.b, fr.y + 100, 'unclipped bottom');
      }
      near(metadata.width, b.w, 'frame metadata uses clipped width');
      near(metadata.height, b.h, 'frame metadata uses clipped height');
    }
    await attachFrame();
  },
  async frame_embed_clip() {
    const target = await captureStub('outer', 'ok');
    const { c, r } = await frameSetup();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    await c.locator('[data-annotate-action="next"]').click();
    await settled();
    await note().waitFor({ state: 'visible' });
    await backToEdit(c);
    await c.locator('[data-annotate-action="adjust"]').click();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="adjust"]').waitFor();
    const clip = await tab.locator('iframe.sframe.on').evaluate((el, r) => {
      // Resize the existing parent instead of reparenting a live iframe,
      // which reloads its browsing context.
      const b = el.getBoundingClientRect(), wrap = el.parentElement, parent = wrap.getBoundingClientRect();
      el.style.width = b.width + 'px'; el.style.height = b.height + 'px';
      wrap.style.overflow = 'hidden';
      wrap.style.setProperty('max-width', Math.floor(b.left - parent.left + r.x + 90) + 'px', 'important');
      wrap.style.setProperty('max-height', Math.floor(b.top - parent.top + r.y + 50) + 'px', 'important');
      const c = wrap.getBoundingClientRect();
      return { x: c.left, y: c.top, r: c.right, b: c.bottom };
    }, r);
    await frames();
    await syntheticAdjust(20);
    await c.locator('[data-annotate-action="next"]').click();
    await settled();
    await assertCaptureRestored(c, target);
    const calls = (await captureState(target)).calls, native = calls[calls.length - 1].rect;
    assert(native.x + native.width <= clip.r + 1 && native.y + native.height <= clip.b + 1, 'embedding frame parent clips native capture');
    const metadata = (await result()).rect;
    assert(metadata.x + metadata.width <= 91 && metadata.y + metadata.height <= 51, JSON.stringify(metadata));
    const b = await box(c);
    assert(b.r + frameOffset.x <= clip.r + 1 && b.b + frameOffset.y <= clip.b + 1, 'drawable bounds include embedding frame clip');
  },

  async frame_geometry() {
    const value = await page.evaluate(async () => {
      const mod = await import(document.documentElement.dataset.previewRegionModule);
      const container = document.createElement('iframe');
      container.style.cssText = 'border:0;width:500px;height:300px;position:fixed;inset:0';
      container.srcdoc = '<!doctype html><body style="margin:0"><div style="position:absolute;left:10px;top:20px;width:105px;height:70px;overflow:hidden">' +
        '<iframe style="border:2px solid;width:120px;height:60px;transform:scale(2);transform-origin:0 0;display:block"></iframe></div>';
      await new Promise(resolve => { container.onload = resolve; document.body.appendChild(container); });
      const doc = container.contentDocument, child = doc.querySelector('iframe');
      await new Promise(resolve => {
        child.onload = resolve;
        child.srcdoc = '<!doctype html><body style="margin:0"><div id="scaled" style="position:absolute;left:5px;top:8px;width:80px;height:50px">entire phrase does not fit</div>' +
          '<div id="clipped" style="position:absolute;left:90px;top:8px">outside</div>';
      });
      const other = doc.createElement('iframe');
      other.setAttribute('sandbox','allow-scripts');
      other.style.cssText = 'position:absolute;top:110px;border:0;width:200px;height:100px';
      other.srcdoc = '<script>let count=0; onmessage=e=>{if(e.data.wsPreviewSnapshot)count++;if(e.data.check)parent.postMessage({count},"*")}</script>';
      await new Promise(resolve => { other.onload = resolve; doc.body.appendChild(other); });
      const snap = await mod.collectFrozenDOM(doc, { deadline: performance.now()+750, maxNodes: 1500 });
      const count = await new Promise(resolve => {
        doc.defaultView.onmessage = e => { if (e.source === other.contentWindow) resolve(e.data.count); };
        other.contentWindow.postMessage({check:true}, '*');
      });
      container.remove();
      return { snapshot: mod.validSnapshot(snap), count };
    });
    assert.equal(value.count, 0, 'no requests to unregistered opaque frames');
    assert(value.snapshot.partial, 'honest partial for unregistered frames');
    const scaled = value.snapshot.nodes.find(n => n.segment === 'div#scaled');
    assert.deepEqual(scaled.rect, { x: 24, y: 40, width: 91, height: 50 });
    assert.equal(scaled.text, undefined, 'partially clipped text omitted');
    assert(!JSON.stringify(value).includes('clipped'));
  },
  async frame_context() {
    const name = prefix + '.html';
    fs.writeFileSync(path.join(root, name), '<!doctype html><body style="margin:0">' +
      '<section style="position:relative;width:300px;height:200px;font:14px/20px sans-serif">' +
      '<div id="behind" style="position:absolute;left:25px;top:22px">Behind</div>' +
      '<div id="front" style="position:absolute;left:25px;top:22px;width:100px;height:50px;z-index:5">Front' +
      '<span hidden>hidden-leak</span><input style="position:absolute;top:40px" value="input-leak"><textarea style="position:absolute;top:40px">form-leak</textarea></div>' +
      '<span style="position:absolute;left:0;top:45px">clipped-leak</span>' +
      '<span style="position:absolute;top:100px">outside-leak</span>' +
      '<span id="secret-leak" style="position:absolute;left:25px;top:40px">Bearer token-leak</span>' +
      '<div contenteditable><b>editor-leak</b></div><div data-ws-dom-exclude="1">private-leak</div></section>');
    const c = await openSession(name);
    const fr = await (await c.locator('.pv-sand-stage > iframe').elementHandle()).contentFrame();
    await fr.waitForFunction(() => document.readyState === 'complete' && document.getElementById('front'));
    await page.evaluate(() => {
      const apply = WsComposer.addPreviewRegionCapture;
      WsComposer.addPreviewRegionCapture = spec => { window.submittedContext = spec.context; return apply(spec); };
    });
    await startCamera(c);
    const r = await rectOf(c, '.pv-sand-stage > iframe');
    await select(c, r.x+15, r.y+12, r.x+135, r.y+72);
    await settled();
    const value = await result(), context = value.context;
    assert.equal(value.raster, 'unavailable');
    assert.equal(value.lineage.target, 'div#front');
    assert.equal(value.lineage.text, 'Front');
    assert.equal(context.source, 'frame');
    const row = id => context.nodes.find(n => n.id === id);
    assert.equal(row(context.hits[0]).segment, 'div#front');
    assert(context.hits.some(id => row(id).text === 'Behind'));
    assert(!JSON.stringify(value).includes('-leak'), JSON.stringify(value));
    const frozen = await page.evaluate(async () => {
      const mod = await import(document.documentElement.dataset.previewRegionModule);
      // Dispatch both mismatches synchronously before the genuine reply.
      let injected = false;
      function spoof(e) {
        if (injected || !e.data?.wsPreviewSnapshot) return;
        injected = true;
        const wrong = structuredClone(e.data);
        wrong.wsPreviewSnapshot.snapshot.nodes = [];
        for (const source of [window, e.source]) {
          if (source === e.source) wrong.wsPreviewSnapshot.token += '-old';
          dispatchEvent(new MessageEvent('message', { source, origin: 'null', data: wrong }));
        }
      }
      addEventListener('message', spoof, true);
      try {
        const snap = await mod.collectFrozenDOM(document, { deadline: performance.now()+750, maxNodes: 1500 });
        return injected && mod.validSnapshot(snap);
      } finally { removeEventListener('message', spoof, true); }
    });
    assert(frozen.nodes.some(n => n.segment === 'div#front'), 'opaque frame joins a Desktop generation');
    assert(!/editor-leak|private-leak|hidden-leak|input-leak|form-leak|token-leak/.test(JSON.stringify(frozen)));
    await attachFrame();
    assert.deepEqual(await page.evaluate(() => window.submittedContext), context);
  },
  async frame_fallback() {
    const replies = await page.evaluate(async script => {
      const f = document.createElement('iframe');
      f.setAttribute('sandbox', 'allow-scripts');
      f.style.cssText = 'position:fixed;width:320px;height:230px;inset:0';
      f.srcdoc = '<!doctype html><body style="margin:0;font:14px/20px sans-serif">' +
        '<div id="visible" style="height:40px">Public<span hidden>hidden-leak</span><textarea hidden>private-leak</textarea></div>' +
        '<div contenteditable style="height:40px">edit-leak</div>' +
        '<div data-ws-dom-exclude="1" style="height:40px">private-leak</div>' +
        '<div style="height:40px;opacity:0">opacity-leak</div><script>' + script + '</script>';
      await new Promise(resolve => { f.onload = resolve; document.body.appendChild(f); });
      const ask = (id, x, y) => new Promise(resolve => {
        function receive(e) {
          if (e.source !== f.contentWindow || e.data?.wsPreviewLineage?.id !== id) return;
          removeEventListener('message', receive);
          resolve(e.data.wsPreviewLineage);
        }
        addEventListener('message', receive);
        f.contentWindow.postMessage({ wsPreviewLineage: { id, rect: { x, y, width: 150, height: 30 } } }, '*');
      });
      const all = await Promise.all([ask(1,0,0), ask(2,10,0), ask(3,0,40), ask(4,0,80), ask(5,0,120)]);
      f.remove();
      return all;
    }, fs.readFileSync(fallback,'utf8'));
    assert.equal(replies[0].target, 'div#visible');
    assert.equal(replies[0].text, 'Public');
    assert.equal(replies[1].text, '');
    assert(replies.slice(2).every(v => !v.ok));
    assert(!JSON.stringify(replies).includes('leak'));

    // Exercise both actual responders. frame_legacy tests the separate
    // missing-rect capability path, not the no-generated-module fallback.
    for (const [kind, script] of [
      ['classic', fs.readFileSync(fallback, 'utf8')],
      ['compiled', fs.readFileSync(path.join('assets', 'generated', 'capture-responder.mjs'), 'utf8')],
    ]) {
      const results = await page.evaluate(async script => {
        const results = [], text = 'Public phrase';
        const cases = [
          ['plain', '', true],
          ['masked', '-webkit-text-security:disc', false],
          ['inherited', '-webkit-text-security:square', false, 'span'],
          ['alpha', 'color:rgba(127,7,3,0)', false],
          ['fill', '-webkit-text-fill-color:rgba(0,220,0,0)', false],
          ['modern', 'color:color(display-p3 1 0 0 / 0)', false],
          ['filtered', 'filter:opacity(0%)', false],
          ['filter-child', 'filter:opacity(0)', false, 'span'],
          ['clip', 'position:absolute;clip:rect(0,0,0,0)', false],
          ['inset', 'clip-path:inset(100%)', false, 'span'],
          ['mask', 'mask-image:linear-gradient(transparent,transparent)', false, 'span'],
          ['visible', 'color:rgba(120,80,0,.72)', true],
          ['visible-filter', 'filter:opacity(.6)', true],
          ['override', 'color:transparent', true, 'span', 'color:red'],
          ['svg-alpha', 'fill:rgba(127,7,3,0)', false, 'svg'],
          ['svg-none', 'fill:none;stroke:none', false, 'svg'],
          ['svg-opacity', 'fill-opacity:0', false, 'svg'],
          ['svg-stroke-zero', 'fill:none;stroke:red;stroke-opacity:0', false, 'svg'],
          ['svg-visible', 'fill:rgba(210,20,50,.8);color:transparent', true, 'svg'],
          ['svg-stroke', 'fill:none;stroke:red;stroke-width:1;stroke-opacity:.5', true, 'svg'],
        ];
        // CSSOM writes work even when the dashboard's inherited CSP blocks
        // style attributes and inline style sheets in srcdoc markup.
        const setup = function(css, childCSS) {
          document.documentElement.style.cssText = 'width:320px;height:180px';
          document.body.style.cssText = 'margin:0;width:320px;height:180px;color:black;font:20px/180px sans-serif';
          const holder = document.getElementById('holder'), paint = document.getElementById('paint') || holder;
          holder.style.cssText = 'display:block;width:320px;height:180px;text-align:center;' + css;
          if (paint !== holder) paint.style.cssText = 'display:block;width:320px;height:180px;' + (childCSS || '');
          if (paint.namespaceURI === 'http://www.w3.org/2000/svg') {
            holder.style.textAlign = '';
            paint.style.pointerEvents = 'all';
          }
        };
        for (let i = 0; i < cases.length; i++) {
          const [name, css, visible, tag, childCSS] = cases[i];
          const f = document.createElement('iframe');
          f.sandbox = 'allow-scripts';
          f.style.cssText = 'position:fixed;inset:0;width:320px;height:180px;border:0';
          const markup = tag === 'svg' ? '<svg id="holder" width="320" height="180"><text id="paint" x="20" y="100" textLength="280" lengthAdjust="spacingAndGlyphs">' + text + '</text></svg>' :
            tag === 'span' ? '<div id="holder"><span id="paint">' + text + '</span></div>' : '<div id="holder">' + text + '</div>';
          const parentProbe = 'addEventListener("message",function(e){if(e.data?.probeParent){' +
            'dispatchEvent(new MessageEvent("message",{source:window,data:{wsPreviewLineage:{id:9000,rect:{x:0,y:0,width:320,height:180}}}}));' +
            'window.postMessage({checkedParent:true},"*");' +
            '}else if(e.source===window&&e.data?.checkedParent){parent.postMessage({checkedParent:true},"*");}});';
          f.srcdoc = '<!doctype html><body>' + markup + '<script>(' + setup.toString() + ')(' + JSON.stringify(css) + ',' + JSON.stringify(childCSS || '') + ');' + script + parentProbe + '</script>';
          await new Promise(resolve => { f.onload = resolve; document.body.appendChild(f); });
          const value = await new Promise(resolve => {
            function receive(e) {
              if (e.source !== f.contentWindow || e.origin !== 'null' || e.data?.wsPreviewLineage?.id !== i + 1) return;
              removeEventListener('message', receive);
              resolve(e.data.wsPreviewLineage);
            }
            addEventListener('message', receive);
            f.contentWindow.postMessage({ wsPreviewLineage: { id: i + 1, rect: { x: 0, y: 0, width: 320, height: 180 } } }, '*');
          });
          // The next posted event is a barrier after all microtasks from
          // the synthetic wrong-source request; no elapsed-time assertion.
          const parentOnly = await new Promise(resolve => {
            let wrongReply = false;
            function receive(e) {
              if (e.source !== f.contentWindow || e.origin !== 'null') return;
              if (e.data?.wsPreviewLineage?.id === 9000) wrongReply = true;
              if (!e.data?.checkedParent) return;
              removeEventListener('message', receive);
              resolve(!wrongReply);
            }
            addEventListener('message', receive);
            f.contentWindow.postMessage({ probeParent: true }, '*');
          });
          f.remove();
          results.push({ name, visible, value, parentOnly });
        }
        return results;
      }, script);
      for (const { name, visible, value, parentOnly } of results) {
        const label = kind + '/' + name;
        assert(parentOnly, label + ': only the direct parent can request lineage');
        assert.equal(value.text, visible ? 'Public phrase' : '', label + ': centre excerpt');
        if (visible) assert(value.ok, label + ': visible centre retained');
        if (kind === 'classic') assert.equal(value.context, undefined, label + ': single-centre fallback');
        else {
          const texts = value.context.nodes.flatMap(n => n.text ? [n.text] : []);
          assert.deepEqual(texts, visible ? ['Public phrase'] : [], label + ': multi-element context');
        }
      }
      console.log(kind + ': ' + results.length + ' sandboxed text paint cases passed');
    }
  },
  async frame_svg() {
    const { c } = await frameSetup(null, true);
    await settled();
    assert.deepEqual((await result()).lineage, { chain: ['svg'], target: 'rect#tile.paint', text: '' });
    const ctx = (await result()).context;
    assert.equal(ctx.nodes.find(n => n.id === ctx.hits[0]).segment, 'rect#tile.paint');
    const sent = await attachFrame();
    const wire = await captureWire(sent.text);
    assert.deepEqual(wire.dom.context, ['svg']);
    assert.equal(wire.dom.items[0].selector, 'rect#tile.paint');
  },
  async frame_hostile() {
    await frameSetup('hostile');
    await settled();
    const l = (await result()).lineage;
    assert.deepEqual((await result()).context, { v: 1, source: 'frame', nodes: [], hits: [], partial: true, truncated: false });
    assert.equal(l.chain.length, 12);
    assert(l.chain.every(s => s.length <= 120 && s.split('.').length <= 4 && !/[\r\n]/.test(s)));
    assert.equal(l.target, 'h1#target .a.b.c');
    assert.equal(l.text.length, 200);
    assert(!/[\r\n]/.test(l.text));
    const sent = await attachFrame('preserved note');
    const wire = await captureWire(sent.text);
    assert.equal(wire.note, 'preserved note');
    assert.equal(wire.dom, null, 'invalid legacy selector cannot become canonical DOM');
    assert.equal(wire.lineageState, 'unavailable');
  },
  async frame_supersede() {
    const { c, fr } = await frameSetup('defer');
    const first = (await result()).id;
    // Same id from an unregistered source cannot satisfy the request.
    await page.evaluate(id => window.postMessage({ wsPreviewLineage: { id, ok: true, target: 'SPOOF' } }, '*'), first);
    await frames();
    assert.equal((await result()).id, first);
    await adjust(c, 25);
    const second = (await result()).id;
    assert(second > first);
    await replyLineage(fr, first, 'OLD');
    assert.equal((await result()).id, second, 'stale reply did not consume pending id');
    await replyLineage(fr, second, 'LATEST');
    await settled();
    const sent = await attachFrame('latest note');
    const wire = await captureWire(sent.text);
    assert.deepEqual(wire.dom.context, ['html','body']);
    assert.deepEqual(wire.dom.items, [{selector:'LATEST',text:'latest text'}]);
    assert(!sent.text.includes('OLD') && !sent.text.includes('SPOOF'));
  },
  async frame_timeout() {
    await frameSetup('timeout');
    await settled();
    assert.equal((await result()).lineage, null);
    assert.equal((await result()).context.partial, true);
    const sent = await attachFrame('still attach');
    const wire = await captureWire(sent.text);
    assert.equal(wire.raster, 'unavailable');
    assert.equal(wire.dom, null);
    assert.equal(wire.lineageState, 'timeout');
    assert.equal(wire.note, 'still attach');
    assert.equal(wire.card, 'frame');
    assert(wire.path.startsWith('/'));
  },
  async frame_reload() {
    const { c, fr } = await frameSetup('defer');
    const first = (await result()).id;
    await fr.evaluate(() => location.reload());
    await wait(async () => (await result()).id > first, 'frame reload superseded id');
    const second = (await result()).id;
    await replyLineage(fr, first, 'BEFORE_RELOAD');
    assert.equal((await result()).id, second);
    await replyLineage(fr, second, 'AFTER_RELOAD');
    await settled();
    await camera(c).click();
    await noCapture(c);
    await replyLineage(fr, second, 'AFTER_EXIT');
    assert.equal(await note().count(), 0);
    assert.deepEqual(await composerState(), { rows: 0, images: 0 });
  },
  async frame_electron() {
    const target = await captureStub('outer', 'ok');
    // Nonzero iframe origin and border prove translation to the bridge host.
    await tab.locator('iframe.sframe.on').evaluate(el => { el.style.marginLeft = '17px'; el.style.border = '3px solid transparent'; });
    frameOffset = await tab.locator('iframe.sframe.on').boundingBox();
    frameOffset.x += 3; frameOffset.y += 3;
    const { c } = await frameSetup();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    assert.equal((await captureState(target)).calls.length, 0, 'native capture deferred until Next');
    await c.locator('[data-annotate-action="next"]').click();
    await settled();
    await assertCaptureRestored(c, target);
    const expected = await page.evaluate(() => {
      const r = previewTestCard._pvRegion.rect(), f = window.frameElement, b = f.getBoundingClientRect();
      const x = Math.floor(r.x + b.left + f.clientLeft), y = Math.floor(r.y + b.top + f.clientTop);
      return { x, y, width: Math.ceil(r.x + r.width + b.left + f.clientLeft) - x, height: Math.ceil(r.y + r.height + b.top + f.clientTop) - y };
    });
    assert.deepEqual((await captureState(target)).calls[0].rect, expected);
    await note().locator('.bpc-input').fill('keep typed note');
    // Three resize+Next replacements while the first native request is held
    // collapse to the latest, with no concurrent native IPC.
    await target.evaluate(() => { captureStub.mode = 'hold'; });
    await backToEdit(c);
    await c.locator('[data-annotate-action="adjust"]').click();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="adjust"]').waitFor();
    await adjust(c, 10);
    await c.locator('[data-annotate-action="next"]').click();
    await wait(async () => (await captureState(target)).active === 1, 'native capture held');
    await wait(() => page.evaluate(() => previewTestCard._pvRegion.annotate.step() === 'note'), 'held capture opened note');
    await page.evaluate(() => {
      document.querySelector('.bpc-pop[data-kind="capture-note"] .pv-rc-reselect').click();
      previewTestCard._pvRegion.layer.querySelector('[data-annotate-action="adjust"]').click();
    });
    await syntheticAdjust(15);
    await page.evaluate(() => previewTestCard._pvRegion.layer.querySelector('[data-annotate-action="next"]').click());
    await wait(() => page.evaluate(() => previewTestCard._pvRegion.annotate.step() === 'note'), 'second queued capture opened note');
    await page.evaluate(() => {
      document.querySelector('.bpc-pop[data-kind="capture-note"] .pv-rc-reselect').click();
      previewTestCard._pvRegion.layer.querySelector('[data-annotate-action="adjust"]').click();
    });
    await syntheticAdjust(20);
    await page.evaluate(() => previewTestCard._pvRegion.layer.querySelector('[data-annotate-action="next"]').click());
    assert.equal((await captureState(target)).calls.length, 2, 'intermediate requests wait');
    const latestWidth = await page.evaluate(() => {
      const r = previewTestCard._pvRegion.rect(), f = window.frameElement, b = f.getBoundingClientRect();
      return Math.ceil(r.x + r.width + b.left + f.clientLeft) - Math.floor(r.x + b.left + f.clientLeft);
    });
    await target.evaluate(() => { captureStub.mode = 'ok'; captureStub.release(); });
    await settled();
    await assertCaptureRestored(c, target);
    const st = await captureState(target);
    assert.equal(st.calls.length, 3, 'intermediate captures collapse');
    assert.equal(st.peak, 1, 'no concurrent native IPC');
    assert.equal(st.calls[2].rect.width, latestWidth);
    assert.equal(await note().locator('.bpc-input').inputValue(), 'keep typed note');
    await wait(() => note().locator('.pv-rc-thumb-img').evaluate(i => i.complete && i.naturalWidth > 0), 'latest thumbnail decoded');
    const size = await note().locator('.pv-rc-thumb-img').evaluate(i => [i.naturalWidth, i.naturalHeight]);
    assert.deepEqual(size, [st.calls[2].rect.width * 2, st.calls[2].rect.height * 2]);
    await shot(note(), 'region-frame-electron-note');
    await shot(c, 'region-frame-electron-card');
    const sent = await attachFrame();
    assert.equal((sent.text.match(/ image="[1-9][0-9]*"/g) || []).length, 1, sent.text);
    assert.equal((await captureWire(sent.text)).note, 'keep typed note');
    assert.equal((await composerState()).images, 1);
  },
  async frame_busy() {
    const target = await captureStub('local', 'busy');
    const { c } = await frameSetup();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    await c.locator('[data-annotate-action="next"]').click();
    await settled();
    assert.equal((await result()).raster, 'ok');
    assert.equal((await captureState(target)).calls.length, 2, 'busy retried');
    await assertCaptureRestored(c, target);
    const sent = await attachFrame();
    assert.equal((sent.text.match(/ image="[1-9][0-9]*"/g) || []).length, 1);
  },
  async frame_busy_timeout() {
    const target = await captureStub('local', 'always-busy');
    const { c } = await frameSetup();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    const b = await box(c);
    await drag(b.x + 15, b.y + 15, b.x + b.w - 15, b.y + 15);
    assert.equal(await page.evaluate(() => previewTestCard._pvRegion.annotate.hasStrokes()), true, 'stroke recorded before Next');
    await c.locator('[data-annotate-action="next"]').click();
    await settled();
    assert.equal((await result()).raster, 'capture-failed');
    assert.equal(await page.evaluate(() => previewTestCard._pvRegion.annotate.hasStrokes()), false, 'strokes silently dropped on capture-failed');
    assert.equal(await note().locator('.pv-rc-omitted').textContent(), await ko('js.preview.capture.rasterfailed'));
    const st = await captureState(target);
    assert(st.calls.length > 1 && st.calls.length < 20, 'bounded busy retry count ' + st.calls.length);
    await assertCaptureRestored(c, target);
    const sent = await attachFrame('no raster');
    assert.equal((await captureWire(sent.text)).raster, 'capture-failed');
    assert.equal((await composerState()).images, 0);
  },
  async frame_cancel() {
    const target = await captureStub('local', 'hold');
    const { c } = await frameSetup();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    await c.locator('[data-annotate-action="next"]').click();
    await wait(async () => (await captureState(target)).active === 1, 'native capture entered');
    // Camera exit via the keyboard while chrome is hidden must cancel the
    // UI wait and restore chrome without publishing the eventual PNG.
    await tab.keyboard.press('Escape');
    await noCapture(c);
    await target.evaluate(() => { captureStub.mode = 'ok'; captureStub.release(); });
    await wait(async () => (await captureState(target)).active === 0, 'native capture released');
    await frames();
    assert.equal(await note().count(), 0);
    assert.deepEqual(await composerState(), { rows: 0, images: 0 });
  },
  async frame_legacy() {
    const target = await captureStub('local', 'ok', true);
    await frameSetup();
    await settled();
    assert.equal((await captureState(target)).calls.length, 0, 'capture.v1 is insufficient');
    assert.equal((await result()).raster, 'older-shell');
    assert.equal(await note().locator('.pv-rc-omitted').textContent(), await ko('js.preview.capture.fallback.older-shell'));
    const sent = await attachFrame();
    assert.equal((await captureWire(sent.text)).raster, 'older-shell');
  },

  async capture_note_above_preview() {
    const p = await openSession(pngName);
    await p.evaluate(el => el.setAttribute('data-max', ''));
    await frames();
    assert.equal(await p.locator('.bc-in').evaluate(el => getComputedStyle(el).zIndex), '70');
    await startCamera(p);
    const img = await rectOf(p, '.pv-img img');
    frameOffset = await tab.locator('iframe.sframe.on').boundingBox();
    const hit = await p.evaluate(el => {
      const r = el.querySelector('.pv-img img').getBoundingClientRect();
      return el.querySelector('.pv-rc-layer').contains(document.elementFromPoint(r.x + 20, r.y + 20));
    });
    assert(hit, 'drag starts on the capture overlay above the maximized preview');
    await selectViaStep2(p, img.x + 20, img.y + 20, img.x + 90, img.y + 80);
    const stacking = await note().evaluate(el => {
      const r = el.getBoundingClientRect();
      const cx = r.left + r.width / 2, cy = r.top + r.height / 2;
      return { z: Number(getComputedStyle(el).zIndex),
        onTop: el.contains(document.elementFromPoint(cx, cy)) };
    });
    assert(stacking.z >= 75, 'capture note uses selection layer: ' + JSON.stringify(stacking));
    assert(stacking.onTop, 'capture note receives hits above the layer-70 preview: ' + JSON.stringify(stacking));
  },
  async presence() {
    let c = await openSession(pngName);
    await camera(c).waitFor({ state: 'visible' });
    assert.equal(await camera(c).getAttribute('aria-pressed'), 'false');
    assert.equal(await camera(c).getAttribute('title'), await ko('js.preview.capture.open'));
    assert.equal(await camera(c).isDisabled(), false);
    c = await openSession(htmlName);
    await camera(c).waitFor({ state: 'visible' });
    c = await openSession(txtName);
    assert.equal(await camera(c).count(), 0, 'no camera on text previews');
    for (const acts of [true, false]) {
      for (const name of [pngName, htmlName]) {
        const p = await pane(name, acts);
        await camera(p).waitFor({ state: 'visible' });
        if (!acts) assert.equal(await p.locator('.d-exp-acts .ibtn').count(), 1, 'bare panes carry only the camera');
      }
      const p = await pane(txtName, acts);
      assert.equal(await camera(p).count(), 0);
    }
    // In a pane, Esc leaves camera mode without closing the pane.
    const p = await pane(pngName, true);
    await startCamera(p);
    await tab.keyboard.press('Escape');
    await noCapture(p);
    assert.equal(await p.isVisible(), true, 'pane stays open');
    let g = await globalCard(pngName);
    await camera(g).waitFor({ state: 'visible' });
    assert.equal(await camera(g).isDisabled(), false);
    g = await globalCard(htmlName);
    assert.equal(await camera(g).count(), 0, 'global HTML renders as source: no camera');
  },
  async hidden() {
    await page.evaluate(() => { window.WsComposer.addPreviewRegionCapture = undefined; });
    const c = await openSession(pngName);
    assert.equal(await camera(c).count(), 0, 'no camera without the composer capture API');
    const p = await pane(htmlName, true);
    assert.equal(await camera(p).count(), 0);
    const g = await globalCard(pngName);
    assert.equal(await camera(g).count(), 0);
  },
  async session_loss() {
    const g = await globalCard(pngName);
    await startCamera(g);
    const img = await rectOf(g, '.pv-img img');
    await selectViaStep2(g, img.x + 10, img.y + 10, img.x + 60, img.y + 50);
    await page.evaluate(() => WsPreview.unmount());
    await noCapture(g);
    assert.equal(await note().count(), 0, 'capture note closed');
    assert.equal(await camera(g).isDisabled(), true, 'camera disabled without a session');
    assert.equal(await camera(g).getAttribute('title'), await ko('js.preview.capture.nosession'));
    const notice = await ko('js.preview.capture.cancelled.session');
    await wait(() => page.evaluate(t => Array.from(document.querySelectorAll('.wstoasts *')).some(n => n.textContent.includes(t)), notice), 'session-loss notice');
    assert.deepEqual(await composerState(), { rows: 0, images: 0 });
    await page.evaluate(() => WsPreview.setup({}));
    assert.equal(await camera(g).isDisabled(), false, 'camera re-enabled with a session');
    assert.equal(await camera(g).getAttribute('title'), await ko('js.preview.capture.open'));
  },
  async draw_clamp() {
    const c = await openSession(pngName);
    await startCamera(c);
    const img = await rectOf(c, '.pv-img img');
    assert(img.w === 200 && img.h === 150, 'natural-size image: ' + JSON.stringify(img));
    // Draw, with the far corner dragged out of the image -> enters Step 2 Draw.
    await drag(img.x + 20, img.y + 20, img.x + 400, img.y + 400);
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    let b = await box(c);
    near(b.x, img.x + 20, 'draw left'); near(b.y, img.y + 20, 'draw top');
    near(b.r, img.r, 'draw clamps right'); near(b.b, img.b, 'draw clamps bottom');
    assert.equal(await page.locator('.pv-rc-dims').textContent(), '180 × 130 px');
    // A press without a real drag keeps the selection.
    const keep = await box(c);
    await drag(img.x + 5, img.y + 5, img.x + 6, img.y + 6);
    assert.deepEqual(await box(c), keep, 'tiny drag ignored');
    // Switch to Adjust mode to exercise handles, shrink, move, and scrolled body.
    await c.locator('[data-annotate-action="adjust"]').click();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="adjust"]').waitFor();
    const freshAdjust = async (x0, y0, x1, y1) => {
      await tab.keyboard.press('Escape');
      await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
      await tab.keyboard.press('Escape');
      await noCapture(c);
      await startCamera(c);
      await drag(x0, y0, x1, y1);
      await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
      await c.locator('[data-annotate-action="adjust"]').click();
      await c.locator('[data-pv-capture-layer][data-annotate-mode="adjust"]').waitFor();
      return box(c);
    };
    // Every handle class clamps its own edges and leaves the others alone.
    const out = { n: [0, -300], s: [0, 300], e: [300, 0], w: [-300, 0], ne: [300, -300], nw: [-300, -300], se: [300, 300], sw: [-300, 300] };
    for (const h of Object.keys(out)) {
      const s = await freshAdjust(img.x + 60, img.y + 50, img.x + 120, img.y + 100);
      const hb = await rectOf(c, '.pv-rc-handle.h-' + h);
      const cx = hb.x + hb.w / 2, cy = hb.y + hb.h / 2;
      await drag(cx, cy, cx + out[h][0], cy + out[h][1]);
      b = await box(c);
      near(b.y, h.includes('n') ? img.y : s.y, h + ' top');
      near(b.b, h.includes('s') ? img.b : s.b, h + ' bottom');
      near(b.x, h.includes('w') ? img.x : s.x, h + ' left');
      near(b.r, h.includes('e') ? img.r : s.r, h + ' right');
    }
    // Shrinking stops at MIN_SELECTION.
    let s = await freshAdjust(img.x + 60, img.y + 50, img.x + 120, img.y + 100);
    let hb = await rectOf(c, '.pv-rc-handle.h-e');
    await drag(hb.x + hb.w / 2, hb.y + hb.h / 2, hb.x - 200, hb.y + hb.h / 2);
    near((await box(c)).w, 4, 'min width');
    // Moving by the grip and by the interior clamps inside the content.
    s = await freshAdjust(img.x + 60, img.y + 50, img.x + 120, img.y + 100);
    const grip = await rectOf(c, '.pv-rc-grip');
    await drag(grip.x + grip.w / 2, grip.y + grip.h / 2, grip.x + 500, grip.y + 500);
    b = await box(c);
    near(b.r, img.r, 'move clamps right'); near(b.b, img.b, 'move clamps bottom');
    near(b.w, s.w, 'move keeps width'); near(b.h, s.h, 'move keeps height');
    await drag(b.x + 6, b.y + 6, b.x - 400, b.y - 400);
    b = await box(c);
    near(b.x, img.x, 'interior move clamps left'); near(b.y, img.y, 'interior move clamps top');
    // A scrolled body keeps the overlay over the visible area and the box on the image.
    await page.evaluate(() => {
      const i = previewTestCard.body.querySelector('.pv-img img');
      i.style.cssText = 'width:200px;height:150px;margin:600px 0';
    });
    await page.evaluate(() => { previewTestCard.body.scrollTop = 520; });
    await wait(async () => {
      const r = await c.evaluate(el => { const l = el.querySelector('[data-pv-capture-layer]'); return l && l.offsetTop; });
      return r === await c.evaluate(el => el.querySelector('.bc-body').scrollTop);
    }, 'layer follows body scroll');
    const moved = await rectOf(c, '.pv-img img');
    const now = await box(c);
    near(now.x, moved.x, 'selection follows the scrolled image');
    near(now.y, moved.y, 'selection follows the scrolled image (top)');
    await shot(c, 'region-draw');
    // Esc in Adjust returns to Draw (stays open); Esc in Draw closes capture.
    await tab.keyboard.press('Escape');
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    assert.equal(await layer(c).count(), 1, 'Esc from Adjust returns to Draw without closing');
    await tab.keyboard.press('Escape');
    await noCapture(c);
  },
  async crop() {
    const c = await openSession(wideName);
    // Letterbox: 400x100 shown contained in a 240x240 box -> 240x60 content.
    await page.evaluate(() => {
      const i = previewTestCard.body.querySelector('.pv-img img');
      i.style.cssText = 'width:240px;height:240px;max-width:none;object-fit:contain';
    });
    await frames();
    await startCamera(c);
    const img = await rectOf(c, '.pv-img img');
    const content = { x: img.x, y: img.y + 90, r: img.r, b: img.y + 150 };
    // Drag from beyond the content's bottom-right to its middle, above the letterbox.
    const b = await selectViaStep2(c, img.r + 8, img.b - 20, content.x + 121, img.y + 10);
    near(b.y, content.y, 'clamped to content top'); near(b.b, content.b, 'clamped to content bottom');
    near(b.r, content.r, 'clamped to content right');
    const dims = await page.locator('.pv-rc-dims').textContent();
    const m = /^(\d+) × (\d+) px$/.exec(dims);
    assert(m, 'dims ' + dims);
    assert.equal(+m[2], 100, 'full intrinsic height through the letterbox');
    assert(Math.abs(+m[1] - 199) <= 2, 'intrinsic width ' + m[1]);
    await note().locator('.pv-rc-thumb-img').waitFor();
    const rectChip = await note().locator('.pv-rc-rect').textContent();
    assert.match(rectChip, new RegExp('^\\d+, 0 · ' + m[1] + '×100 px$'), 'rect chip ' + rectChip);
    assert.equal(await note().locator('.pv-rc-path').textContent(), '@' + wideName);
    await shot(note(), 'region-crop-note');
    await shot(c, 'region-crop-card');
    await page.locator('.bpc-pop[data-kind="capture-note"] .bpc-input').fill('make this blue darker');
    await tab.keyboard.press('Control+Enter');
    await noCapture(c);
    const sent = await page.evaluate(() => captureTest.inlineSend());
    const abs = await page.evaluate(() => previewTestCard._previewAbs);
    assert(/^\//.test(abs) && abs.endsWith('/' + wideName), 'absolute path ' + abs);
    const wire = await captureWire(sent.text);
    assert.equal(wire.path, abs);
    assert.equal(wire.card, 'image');
    assert.equal(wire.rect.height, 100);
    assert.equal(wire.rect.y, 0);
    assert.equal(wire.raster, 'attached');
    assert.equal(wire.note, 'make this blue darker');
    assert.equal(wire.rect.width + wire.rect.x, 400, 'crop reaches the intrinsic right edge');
    assert.equal(wire.rect.width, +m[1]);
    const decoded = await page.evaluate(async () => {
      const urls = captureTest.images().map(i => i.url);
      const im = new Image(); im.src = urls[0]; await im.decode();
      const cv = document.createElement('canvas'); cv.width = im.naturalWidth; cv.height = im.naturalHeight;
      const g = cv.getContext('2d'); g.drawImage(im, 0, 0);
      const px = g.getImageData(cv.width - 2, cv.height / 2, 1, 1).data;
      return { w: im.naturalWidth, h: im.naturalHeight, n: urls.length, px: Array.from(px) };
    });
    assert.equal(decoded.n, 1);
    assert.equal(decoded.w, wire.rect.width, 'PNG width equals the intrinsic crop');
    assert.equal(decoded.h, 100, 'PNG height equals the intrinsic crop');
    assert.deepEqual(decoded.px.slice(0, 3), [0, 0, 255], 'crop holds the right (blue) half');
    assert.equal(wire.image, 1);
  },
  async escape() {
    const c = await openSession(pngName);
    await startCamera(c);
    // Esc with no selection leaves camera mode.
    await tab.keyboard.press('Escape');
    await noCapture(c);
    // Drag -> Adjust -> Esc returns to Draw (stays open) -> Esc in Draw exits.
    await startCamera(c);
    const img = await rectOf(c, '.pv-img img');
    await drag(img.x + 20, img.y + 20, img.x + 90, img.y + 80);
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    await c.locator('[data-annotate-action="adjust"]').click();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="adjust"]').waitFor();
    await tab.keyboard.press('Escape');
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    assert.equal(await layer(c).count(), 1, 'Esc in Adjust returns to Draw without closing');
    await tab.keyboard.press('Escape');
    await noCapture(c);
    // Drag -> Next -> note -> type 'discard me' -> Esc exits & attaches nothing.
    await startCamera(c);
    await selectViaStep2(c, img.x + 20, img.y + 20, img.x + 90, img.y + 80);
    await page.locator('.bpc-pop[data-kind="capture-note"] .bpc-input').fill('discard me');
    await tab.keyboard.press('Escape');
    await wait(async () => await note().count() === 0, 'note closed');
    await noCapture(c);
    assert.deepEqual(await composerState(), { rows: 0, images: 0 }, 'Esc attaches nothing');
    // The camera toggle also exits.
    await startCamera(c);
    await camera(c).click();
    await noCapture(c);
    assert.equal(await sessionCard().isVisible(), true, 'card stays open');
  },
  async image_annotate() {
    const c = await openSession(pngName);
    await startCamera(c);
    const img = await rectOf(c, '.pv-img img');
    // Drag over the green right half of pngName (#ff0000 left / #00ff00 right).
    await drag(img.x + 105, img.y + 10, img.x + 195, img.y + 140);
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"][data-annotate-tool="pen"]').waitFor();
    assert.equal(await c.evaluate(el =>
      Array.from(el.querySelectorAll('.pv-rc-handle, .pv-rc-grip')).every(n => getComputedStyle(n).display === 'none')
    ), true, 'Draw mode hides handles and grip');
    await shot(c, 'region-annotate-draw-dark');

    const b = await box(c);
    // Draw a blue (#0A84FF, width 8) stroke and a white (#FFFFFF, width 4) stroke.
    await c.locator('[data-annotate-color="#0A84FF"]').click();
    await c.locator('[data-annotate-width="8"]').click();
    await drag(b.x + 15, b.y + 35, b.x + b.w - 15, b.y + 35);
    await c.locator('[data-annotate-color="#FFFFFF"]').click();
    await c.locator('[data-annotate-width="4"]').click();
    await drag(b.x + 15, b.y + 95, b.x + b.w - 15, b.y + 95);
    assert.equal(await page.evaluate(() => previewTestCard._pvRegion.annotate.strokes().length), 2);

    // Switch to Adjust mode, nudge box slightly keeping strokes anchored.
    await c.locator('[data-annotate-action="adjust"]').click();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="adjust"]').waitFor();
    await shot(c, 'region-annotate-adjust-dark');
    await drag(b.x + 6, b.y + 6, b.x + 10, b.y + 10);
    const nudged = await box(c);
    near(nudged.x, b.x + 4, 'nudged x');
    assert.equal(await page.evaluate(() => previewTestCard._pvRegion.annotate.strokes().length), 2, 'Adjust preserves anchored strokes');

    // Erase the white stroke with Eraser and verify Ctrl+Z / Ctrl+Y.
    await c.locator('[data-annotate-action="eraser"]').click();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"][data-annotate-tool="eraser"]').waitFor();
    await drag(b.x + b.w / 2, b.y + 85, b.x + b.w / 2, b.y + 105);
    assert.equal(await page.evaluate(() => previewTestCard._pvRegion.annotate.strokes().length), 1, 'white stroke erased');
    await tab.keyboard.press('Control+z');
    await wait(() => page.evaluate(() => previewTestCard._pvRegion.annotate.strokes().length === 2), 'Ctrl+Z restores white stroke');
    await tab.keyboard.press('Control+y');
    await wait(() => page.evaluate(() => previewTestCard._pvRegion.annotate.strokes().length === 1), 'Ctrl+Y re-erases white stroke');

    // Next -> verify Back to edit label -> screenshot -> Back to edit keeps selection & stroke.
    await c.locator('[data-annotate-action="next"]').click();
    await note().waitFor({ state: 'visible' });
    assert.equal(await note().locator('.pv-rc-reselect').textContent(), await ko('js.capture.annotate.back'));
    await shot(note(), 'region-annotate-note-dark');
    await backToEdit(c);
    assert.deepEqual(await box(c), nudged, 'Back to edit keeps nudged selection');
    assert.deepEqual(await page.evaluate(() => previewTestCard._pvRegion.annotate.strokes().map(s => s.color)), ['#0A84FF'], 'Back to edit keeps blue stroke');

    // Switch theme to light and capture region-annotate-draw-light.
    await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'light'));
    await frames();
    await shot(c, 'region-annotate-draw-light');

    // Next -> Attach -> decode attached PNG and verify blue stroke pixels on green background without erased white stroke.
    await c.locator('[data-annotate-action="next"]').click();
    await note().waitFor({ state: 'visible' });
    await attachFrame('annotated image');
    const decoded = await page.evaluate(async () => {
      const urls = captureTest.images().map(i => i.url);
      const im = new Image(); im.src = urls[0]; await im.decode();
      const cv = document.createElement('canvas'); cv.width = im.naturalWidth; cv.height = im.naturalHeight;
      const g = cv.getContext('2d'); g.drawImage(im, 0, 0);
      const d = g.getImageData(0, 0, cv.width, cv.height).data;
      let green = 0, blue = 0, white = 0;
      for (let i = 0; i < d.length; i += 4) {
        const r = d[i], gr = d[i + 1], bl = d[i + 2];
        if (r < 50 && gr > 200 && bl < 50) green++;
        if (bl > 200 && r < 80) blue++;
        if (r > 200 && gr > 200 && bl > 200) white++;
      }
      return { n: urls.length, green, blue, white };
    });
    assert.equal(decoded.n, 1);
    assert(decoded.green > 0, 'green background present: ' + JSON.stringify(decoded));
    assert(decoded.blue > 0, 'blue stroke baked onto PNG: ' + JSON.stringify(decoded));
    assert.equal(decoded.white, 0, 'erased white stroke absent: ' + JSON.stringify(decoded));
  },
  async frame_annotate() {
    const target = await captureStub('local', 'ok');
    const { c } = await frameSetup();
    await c.locator('[data-pv-capture-layer][data-annotate-mode="draw"]').waitFor();
    assert.equal((await captureState(target)).calls.length, 0, 'native capture deferred until Next');
    await c.locator('[data-annotate-color="#FF3B30"]').click();
    await c.locator('[data-annotate-width="8"]').click();
    const b = await box(c);
    await drag(b.x + 15, b.y + b.h / 2, b.x + b.w - 15, b.y + b.h / 2);
    assert.equal(await page.evaluate(() => previewTestCard._pvRegion.annotate.strokes().length), 1);
    await c.locator('[data-annotate-action="next"]').click();
    await settled();
    await assertCaptureRestored(c, target);
    assert.equal((await captureState(target)).calls.length, 1);
    await attachFrame('annotated frame');
    const decoded = await page.evaluate(async () => {
      const urls = captureTest.images().map(i => i.url);
      const im = new Image(); im.src = urls[0]; await im.decode();
      const cv = document.createElement('canvas'); cv.width = im.naturalWidth; cv.height = im.naturalHeight;
      const g = cv.getContext('2d'); g.drawImage(im, 0, 0);
      const d = g.getImageData(0, 0, cv.width, cv.height).data;
      let red = 0;
      for (let i = 0; i < d.length; i += 4) {
        if (d[i] > 200 && d[i + 1] < 100 && d[i + 2] < 100) red++;
      }
      return { n: urls.length, w: cv.width, h: cv.height, red };
    });
    assert.equal(decoded.n, 1);
    assert(Math.abs(decoded.w - b.w * 2) <= 4 && Math.abs(decoded.h - b.h * 2) <= 4, '2x native frame dimensions: ' + JSON.stringify(decoded));
    assert(decoded.red > 0, 'red stroke baked onto captured frame PNG: ' + JSON.stringify(decoded));
  },
  async frame() {
    const c = await openSession(htmlName);
    await startCamera(c);
    const fr = await rectOf(c, '.pv-sand-stage > iframe');
    await select(c, fr.x + 15, fr.y + 12, fr.x + 135, fr.y + 72);
    assert.equal(await note().locator('.pv-rc-omitted').textContent(), await ko('js.preview.capture.fallback.unavailable'));
    assert.equal(await note().locator('.pv-rc-lineage-chain').textContent(), 'html > body');
    assert.equal(await note().locator('.pv-rc-lineage').getAttribute('data-lineage'), 'ok');
    // The selection intersects the heading and the top of the paragraph box
    // below it (whose text lies outside the selection).
    const rows = await note().locator('.pv-rc-lineage-item').evaluateAll(ns => ns.map(n =>
      [n.querySelector('.pv-rc-lineage-sel').textContent, n.querySelector('.pv-rc-lineage-excerpt')?.textContent ?? null]));
    assert.deepEqual(rows.map(r => r[0]), ['h1', 'p']);
    assert.deepEqual(rows[0], ['h1', 'Region']);
    assert.equal(await note().locator('.pv-rc-thumb').count(), 0);
    const chip = /^\d+, \d+ · (\d+)×(\d+) css px$/.exec(await note().locator('.pv-rc-rect').textContent());
    assert(chip && Math.abs(+chip[1] - 120) <= 2 && Math.abs(+chip[2] - 60) <= 2, 'frame rect chip ' + (chip && chip[0]));
    await shot(note(), 'region-frame-note');
    await note().locator('.bpc-apply').click();
    await noCapture(c);
    const sent = await page.evaluate(() => captureTest.inlineSend());
    const wire = await captureWire(sent.text);
    assert(wire.path.endsWith('preview-region-frame.html'));
    assert.equal(wire.card, 'frame');
    assert.equal(wire.raster, 'unavailable');
    assert.deepEqual(wire.dom.context, ['html','body']);
    assert.deepEqual(wire.dom.items.map(it => it.selector), ['h1','p']);
    assert.deepEqual(wire.dom.items[0], {selector:'h1',text:'Region'});
    assert.deepEqual([wire.rect.width, wire.rect.height], [+chip[1], +chip[2]], 'sent rect matches the chip');
    assert(Math.abs(wire.rect.x - 15) <= 1 && Math.abs(wire.rect.y - 12) <= 1, 'frame-relative origin');
    assert.equal((await composerState()).images, 0, 'no raster in the browser fallback');
  },
  async narrow() {
    for (const name of [pngName, htmlName]) {
      const c = await openSession(name);
      await width(c, 360);
      let idle = 0;
      for (const pressed of [false, true]) {
        if (pressed) await startCamera(c);
        const g = await geometry(c);
        assert(g.cam, 'camera visible at 360px: ' + JSON.stringify(g));
        assert(Math.max(...g.row.map(r => r.top)) < Math.min(...g.row.map(r => r.bottom)), 'header buttons share one band: ' + JSON.stringify(g));
        assert(g.row.every(r => r.right <= g.right + 1), 'no clipping beyond .bc-in: ' + JSON.stringify(g));
        if (!pressed) idle = g.hdHeight;
        else assert.equal(g.hdHeight, idle, 'pressed camera keeps the header height');
        await shot(c.locator('.bc-hd'), 'region-narrow-' + path.extname(name).slice(1) + (pressed ? '-on' : ''));
      }
      await tab.keyboard.press('Escape');
      await noCapture(c);
    }
  }
};
(async () => {
  fs.writeFileSync(path.join(root, htmlName), '<!doctype html><body style="margin:0;background:#eef"><h1 style="margin:18px;font:20px/30px sans-serif">Region</h1><p>frame text</p></body>');
  fs.writeFileSync(path.join(root, txtName), 'plain text\n');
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
    tab.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
    tab.on('console', m => {
      if (m.type() !== 'error') return;
      const location = m.location().url || '';
      if (/favicon|\/tracker\/stores|\/tickets\/graph|\/api\/voice\/capabilities/.test(location)) return;
      errors.push(m.text() + ' ' + location);
    });
    tab.on('dialog', async d => { dialogs.push(d.type() + ': ' + d.message()); await d.dismiss(); });
    // Expose only composer closure state; the bundle under test is unchanged.
    const hooks = [
      'window.captureTest = {',
      ' inlineSend,',
      ' images: function () { return imgs.map(function (p) { return {n:p.n,url:p.url}; }); },',
      ' draftReady: function () { return draftLoaded; },',
      ' clear: function () { holdSync=true; imgs.forEach(release); Object.keys(imgTrash).forEach(function(k){release(imgTrash[k]);}); imgs=[]; imgTrash={}; ctext.value=""; bselections=[]; imgSeq=0; holdSync=false; renderImgs(); }',
      '};'
    ].join('\n');
    await tab.route(/\/s\/[^/?]+\.js(?:\?.*)?$/, async route => {
      const response = await route.fetch();
      let body = await response.text();
      if (body.includes('  function inlineSend() {')) body = body.replace('  function inlineSend() {', hooks + '\n  function inlineSend() {');
      await route.fulfill({ response, body });
    });
    await tab.goto(base + '/s/livesession', { waitUntil: 'domcontentloaded' });
    await tab.locator('iframe.sframe.on').waitFor();
    page = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
    await page.waitForFunction(() => window.WsPreview && window.WsCards && WsCards.gallery() && window.captureTest && captureTest.draftReady());
    await page.evaluate(() => captureTest.clear());
    assert.equal(await page.evaluate(() => wsI18n.lang), 'ko');
    assert(await page.evaluate(() => !!document.documentElement.getAttribute('data-preview-region-module')), 'region module advertised');
    frameOffset = await tab.locator('iframe.sframe.on').boundingBox();
    await png(pngName, 200, 150, ['#ff0000', '#00ff00']);
    await png(wideName, 400, 100, ['#ff0000', '#0000ff']);
    await tests[scenario]();
    assert.deepEqual(dialogs, [], 'no native dialogs');
    assert.deepEqual(errors, [], 'no pageerror or unexpected console.error');
    console.log('PASS ' + scenario);
  } finally {
    if (errors.length) console.log('Observed JS errors: ' + JSON.stringify(errors));
    if (page && !page.isDetached()) await page.evaluate(() => WsPreview.allowUnload(true)).catch(() => {});
    await browser.close();
  }
})().catch(e => { console.error(e.stack || e); process.exitCode = 1; });
`
