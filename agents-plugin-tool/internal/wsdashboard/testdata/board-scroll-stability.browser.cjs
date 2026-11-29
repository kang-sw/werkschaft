#!/usr/bin/env node
'use strict';
// Chromium contracts for main-window whiteboard scroll stability: a window resize or a
// pane-reveal restore leaves scrollTop alone, and a live wheel gesture is never fought by
// a programmatic scrollTop write (idle recenter / top rebase wait for it to settle).

const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { test } = require('node:test');

const DEFAULT_PW = 'C:\\Users\\user\\AppData\\Local\\npm-cache\\_npx\\e41f203b7505f1fb\\node_modules\\playwright';
const pwPath = process.env.WS_PLAYWRIGHT_MODULE || (fs.existsSync(DEFAULT_PW) ? DEFAULT_PW : 'playwright');
const { chromium } = require(pwPath);

const WSD = path.join(__dirname, '../assets');
const WSW = path.join(__dirname, '../../wswhiteboard/assets');
const read = (dir, name) => fs.readFileSync(path.join(dir, name), 'utf8');

function fixtureHtml(count) {
  const css = ['page.css', 'page-items.css', 'page-panels.css', 'page-stream.css', 'page-sticky.css']
    .map(f => read(WSW, f)).concat(['dashboard.css', 'dashboard-layout.css', 'dashboard-board.css'].map(f => read(WSD, f))).join('\n');
  const topics = Array.from({ length: count }, (_, i) => `<section class="topic" id="topic-${i}" data-topic="topic-${i}" data-th="r${i}">
      <div class="tophead"><div class="tbar"><span class="tname">Topic ${i}</span></div></div>
      <div class="tbody" style="height:420px">Body ${i}</div></section>`).join('\n');
  return `<!doctype html><html data-mode="live" data-theme="light"><head><meta charset="utf-8"><style>
${css}
html, body { height: 100%; margin: 0; overflow: hidden; background: var(--wb-bg); color: var(--wb-fg); }
.dwrap { height: 100vh; display: flex; flex-direction: column; }
.dbody { flex: 1 1 0; min-height: 0; display: flex; }
.dgrid { flex: 1 1 0; min-height: 0; width: 100%; display: grid; grid-template-columns: minmax(0, 1fr); }
#bcol { height: 100%; min-height: 0; overflow-y: auto; padding: 2px 12px 0 12px; }
section.topic { background: var(--wb-card); border-radius: var(--wb-radius); margin-bottom: 16px; }
</style></head><body class="dash live"><div class="dwrap"><div class="dbody"><main id="grid" class="dgrid live">
<div id="bcol" class="bcol"><div id="r-board" class="r-board" data-region="board">${topics}</div></div></main></div></div></body></html>`;
}

function bootstrap() {
  // The gesture guard ships next to the anchor; filtering keeps this suite runnable on older trees.
  const anchorJs = ['dashboard-board-virtual.js', 'dashboard-board-gesture.js', 'dashboard-board-free-canvas.js', 'dashboard-board-scroll.js', 'dashboard-board-anchor.js']
    .filter(f => fs.existsSync(path.join(WSD, f))).map(f => read(WSD, f)).join('');
  return `(function () {
    var doc = document;
    function $(id) { return doc.getElementById(id); }
    function q(s, box) { return Array.prototype.slice.call((box || doc).querySelectorAll(s)); }
    function region(name) { return doc.querySelector('[data-region="' + name + '"]'); }
    function topicKey(n) { return n && n.getAttribute ? n.getAttribute("data-topic") : null; }
    function reducedMotion() { return false; }
    var boardPending = {}, boardSnap = null;
    function boardFlushViewed() {}
    function wsT(k) { return k; }
    ${anchorJs}
    anchorInit();
  })();`;
}

const frames = (page, n = 4) => page.evaluate(count => new Promise(res => {
  let i = 0;
  (function tick() { if (++i >= count) res(); else requestAnimationFrame(tick); })();
}), n);

async function open(count, viewport) {
  const browser = await chromium.launch({ headless: true });
  const page = await (await browser.newContext({ viewport })).newPage();
  page.on('pageerror', err => { throw err; });
  await page.setContent(fixtureHtml(count), { waitUntil: 'load' });
  await page.addScriptTag({ content: bootstrap() });
  await frames(page, 6);
  return { browser, page };
}

const scrollTop = page => page.evaluate(() => document.getElementById('bcol').scrollTop);

test('a window resize and a pane-reveal restore leave whiteboard scrollTop unchanged', async () => {
  const { browser, page } = await open(14, { width: 1440, height: 900 });
  try {
    await page.evaluate(() => window.WsBoardAnchor.select(document.getElementById('topic-6'), { smooth: false }));
    await page.waitForTimeout(250);
    await page.mouse.move(1000, 450);
    await page.mouse.wheel(0, 130); // read part-way into the card, off the landing line
    await page.waitForTimeout(1900); // pins and idle timers have all expired
    await frames(page, 4);
    const base = await scrollTop(page);
    assert.ok(base > 0, 'fixture scrolled');
    for (const vp of [{ width: 1300, height: 900 }, { width: 1300, height: 700 }, { width: 1440, height: 900 }]) {
      await page.setViewportSize(vp);
      await page.evaluate(() => window.dispatchEvent(new Event('resize')));
      await page.waitForTimeout(350);
      await frames(page, 4);
      const now = await scrollTop(page);
      assert.ok(Math.abs(now - base) <= 1, `resize to ${vp.width}x${vp.height}: scrollTop ${now} vs ${base}`);
    }
    await page.evaluate(() => window.WsBoardAnchor.restore());
    await frames(page, 4);
    const after = await page.evaluate(() => ({ top: document.getElementById('bcol').scrollTop, pinning: window.WsBoardAnchor.pinning() }));
    assert.ok(Math.abs(after.top - base) <= 1, `restore keeps the reading offset: ${after.top} vs ${base}`);
    assert.equal(after.pinning, false, 'restore never pins');
  } finally { await browser.close(); }
});

// swallow=true models a momentum pause (no scrollend: the quiet-period timer alone settles the
// gesture); swallow=false lets Chromium's own scrollend settle it right after each wheel tick.
async function wheelGesture(swallow) {
  const { browser, page } = await open(30, { width: 1440, height: 900 });
  try {
    await page.evaluate(() => window.WsBoardAnchor.select(document.getElementById('topic-2'), { smooth: false }));
    await page.waitForTimeout(1900);
    await frames(page, 4);
    const info = await page.evaluate(swallowEnd => {
      const col = document.getElementById('bcol'), d = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollTop');
      window.__writes = [];
      // A momentum pause delivers no scrollend (headless wheel ticks fire one at once): swallow it
      // so the momentum-safe quiet period alone ends the gesture.
      if (swallowEnd) col.addEventListener('scrollend', e => e.stopImmediatePropagation(), true);
      Object.defineProperty(col, 'scrollTop', { configurable: true, get() { return d.get.call(this); }, set(v) { window.__writes.push({ t: performance.now(), v }); d.set.call(this, v); } });
      return { start: window.WsBoardAnchor.windowInfo().start, top: document.getElementById('topic-2').getBoundingClientRect().top };
    }, swallow);
    assert.equal(info.start, 0, 'window starts at card 0 so a card above the anchor can rebase the top boundary');
    await page.mouse.move(1000, 450);
    const t0 = await page.evaluate(() => performance.now());
    for (let i = 0; i < 5; i++) {
      await page.mouse.wheel(0, 60);
      if (i === 0) await page.evaluate(() => { document.querySelector('#topic-0 .tbody').style.height = '560px'; }); // +140px above the anchor
      await page.waitForTimeout(200); // longer than the 150ms idle recenter, shorter than the momentum-safe quiet period
    }
    const mid = await page.evaluate(t => window.__writes.filter(w => w.t >= t).length, t0);
    if (swallow) assert.equal(mid, 0, 'no programmatic scrollTop write while the gesture is live');
    await page.waitForTimeout(800); // quiet period -> deferred rebase flushes
    await frames(page, 4);
    const end = await page.evaluate(() => ({ top: document.getElementById('topic-2').getBoundingClientRect().top, writes: window.__writes.length }));
    assert.ok(Math.abs(end.top - (info.top - 300)) <= 2, `content moved only by the wheel: ${end.top} vs ${info.top - 300}`);
  } finally { await browser.close(); }
}

test('a wheel gesture with >150ms pauses (no scrollend) is never fought by a programmatic scrollTop write', () => wheelGesture(true));
test('a wheel gesture settled by scrollend still ends with the deferred top rebase applied once', () => wheelGesture(false));
