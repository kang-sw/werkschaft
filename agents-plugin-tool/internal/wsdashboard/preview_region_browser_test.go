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
)

// TestPreviewRegionBrowser drives the preview card region capture overlay in
// Chromium against the real dashboard bundle: camera availability on image
// and frame cards (session gallery, explorer pane, global gallery), the
// draw/resize/move clamping, the letterboxed image crop into a composer
// capsule, Esc cancel, the frame browser fallback, session loss, and the
// 360px header. Set WS_PREVIEW_REGION_SHOT_DIR to keep visual captures
// (never committed).
func TestPreviewRegionBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE and run without -short for Chromium preview region capture acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t)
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
	for _, scenario := range []string{
		"presence", "hidden", "session_loss", "draw_clamp", "crop", "escape", "frame", "narrow",
	} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, node, script, f.base, f.project, scenario).CombinedOutput()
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
const [base, root, scenario] = process.argv.slice(2);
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
  else if (/\.html$/.test(name)) await wait(() => c.evaluate(el => !!el.querySelector('.pv-sand-stage > iframe')), 'frame drawn');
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
const tests = {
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
    await select(g, img.x + 10, img.y + 10, img.x + 60, img.y + 50);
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
    // Draw, with the far corner dragged out of the image.
    let b = await select(c, img.x + 20, img.y + 20, img.x + 400, img.y + 400);
    near(b.x, img.x + 20, 'draw left'); near(b.y, img.y + 20, 'draw top');
    near(b.r, img.r, 'draw clamps right'); near(b.b, img.b, 'draw clamps bottom');
    assert.equal(await page.locator('.pv-rc-dims').textContent(), '180 × 130 px');
    // A press without a real drag keeps the selection.
    const keep = await box(c);
    await drag(img.x + 5, img.y + 5, img.x + 6, img.y + 6);
    assert.deepEqual(await box(c), keep, 'tiny drag ignored');
    // Every handle class clamps its own edges and leaves the others alone.
    const out = { n: [0, -300], s: [0, 300], e: [300, 0], w: [-300, 0], ne: [300, -300], nw: [-300, -300], se: [300, 300], sw: [-300, 300] };
    for (const h of Object.keys(out)) {
      await reselect(c);
      const s = await select(c, img.x + 60, img.y + 50, img.x + 120, img.y + 100);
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
    await reselect(c);
    let s = await select(c, img.x + 60, img.y + 50, img.x + 120, img.y + 100);
    let hb = await rectOf(c, '.pv-rc-handle.h-e');
    await drag(hb.x + hb.w / 2, hb.y + hb.h / 2, hb.x - 200, hb.y + hb.h / 2);
    near((await box(c)).w, 4, 'min width');
    // Moving by the grip and by the interior clamps inside the content.
    await reselect(c);
    s = await select(c, img.x + 60, img.y + 50, img.x + 120, img.y + 100);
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
    await tab.keyboard.press('Escape');
    await wait(async () => await note().count() === 0, 'note closed by Esc');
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
    const b = await select(c, img.r + 8, img.b - 20, content.x + 121, img.y + 10);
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
    const re = new RegExp('Preview capture: ' + abs.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + ' \\(image, (\\d+)x100 at (\\d+),0 px\\) \\[Image #(\\d+)\\]\\nNote: make this blue darker');
    const got = re.exec(sent.text);
    assert(got, 'inline send text: ' + JSON.stringify(sent.text));
    assert.equal(+got[1] + +got[2], 400, 'crop reaches the intrinsic right edge');
    assert.equal(+got[1], +m[1]);
    const decoded = await page.evaluate(async () => {
      const urls = captureTest.images().map(i => i.url);
      const im = new Image(); im.src = urls[0]; await im.decode();
      const cv = document.createElement('canvas'); cv.width = im.naturalWidth; cv.height = im.naturalHeight;
      const g = cv.getContext('2d'); g.drawImage(im, 0, 0);
      const px = g.getImageData(cv.width - 2, cv.height / 2, 1, 1).data;
      return { w: im.naturalWidth, h: im.naturalHeight, n: urls.length, px: Array.from(px) };
    });
    assert.equal(decoded.n, 1);
    assert.equal(decoded.w, +got[1], 'PNG width equals the intrinsic crop');
    assert.equal(decoded.h, 100, 'PNG height equals the intrinsic crop');
    assert.deepEqual(decoded.px.slice(0, 3), [0, 0, 255], 'crop holds the right (blue) half');
    assert.equal(+got[3], 1);
  },
  async escape() {
    const c = await openSession(pngName);
    await startCamera(c);
    // Esc with no selection leaves camera mode.
    await tab.keyboard.press('Escape');
    await noCapture(c);
    await startCamera(c);
    const img = await rectOf(c, '.pv-img img');
    await select(c, img.x + 20, img.y + 20, img.x + 90, img.y + 80);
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
  async frame() {
    const c = await openSession(htmlName);
    await startCamera(c);
    const fr = await rectOf(c, '.pv-sand-stage > iframe');
    await select(c, fr.x + 15, fr.y + 12, fr.x + 135, fr.y + 72);
    assert.equal(await note().locator('.pv-rc-omitted').textContent(), await ko('js.preview.capture.fallback'));
    assert.equal(await note().locator('.pv-rc-lineage-chain').textContent(), await ko('js.preview.capture.lineage.unavailable'));
    assert.equal(await note().locator('.pv-rc-thumb').count(), 0);
    const chip = /^\d+, \d+ · (\d+)×(\d+) css px$/.exec(await note().locator('.pv-rc-rect').textContent());
    assert(chip && Math.abs(+chip[1] - 120) <= 2 && Math.abs(+chip[2] - 60) <= 2, 'frame rect chip ' + (chip && chip[0]));
    await shot(note(), 'region-frame-note');
    await note().locator('.bpc-apply').click();
    await noCapture(c);
    const sent = await page.evaluate(() => captureTest.inlineSend());
    const got = /Preview capture: \/\S+preview-region-frame\.html \(frame, (\d+)x(\d+) at (\d+),(\d+) css px\) \[raster omitted: browser fallback\]\nDOM: \(lineage unavailable\)/.exec(sent.text);
    assert(got, 'frame send text: ' + JSON.stringify(sent.text));
    assert.deepEqual([+got[1], +got[2]], [+chip[1], +chip[2]], 'sent rect matches the chip');
    assert(Math.abs(+got[3] - 15) <= 1 && Math.abs(+got[4] - 12) <= 1, 'frame-relative origin ' + got[3] + ',' + got[4]);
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
  fs.writeFileSync(path.join(root, htmlName), '<!doctype html><body style="margin:0;background:#eef"><h1 style="margin:12px">Region</h1><p>frame text</p></body>');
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
