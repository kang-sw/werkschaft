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
function shipped(dir, file, name) {
  const source = read(dir, file), start = source.indexOf('  function ' + name + '(');
  assert.ok(start >= 0, name);
  const end = source.indexOf('\n  }', start);
  return source.slice(start, end + 4);
}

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
.dgrid { width: 100%; }
#bcol { height: 100%; min-height: 0; overflow-y: auto; padding: 2px 12px 0 12px; }
section.topic { background: var(--wb-card); border-radius: var(--wb-radius); margin-bottom: 16px; }
</style></head><body class="dash live"><div class="dwrap"><div class="dbody"><main id="grid" class="dgrid live" data-tab="board"><header class="chead">Conversation</header><div class="convo">Conversation pane</div><footer class="composer">Composer</footer>
<div id="bcol" class="bcol"><div id="r-board" class="r-board" data-region="board">${topics}</div></div></main></div></div></body></html>`;
}

function bootstrap() {
  // The gesture guard ships next to the anchor; filtering keeps this suite runnable on older trees.
  const anchorJs = ['dashboard-board-virtual.js', '../../wswhiteboard/assets/layout-phase.js',
  'dashboard-board-gesture.js', 'dashboard-board-free-canvas.js', 'dashboard-board-scroll.js', 'dashboard-board-anchor.js', 'dashboard-board-reveal.js']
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
    var resets = []; function onSessionReset(f) { resets.push(f); }
    ${anchorJs}

    ${read(WSD, '../../wswhiteboard/assets/layout-phase.js')}
    ${read(WSW, 'stream-view.js')}
    var foldEpoch = 0;
    var board = region('board');
    var kit = viewKit(window);
    var histories = function () { return q('.wb-history'); }, gaps = function () { return []; };
    var syncGapAttrs = function () {}, panelState = null, initialOps = null;
    var resume = function () {}, bandBoard = function () {};
    var topicVisible = function () { return true; }, fillLater = function () {};
    var fill = function () {}, progressBatch = function () {}, arm = function () {};
    ${shipped(WSW, 'stream-navigation.js', 'init')}
    var keeps = 0, keep = kit.keep;
    kit.keep = function (n, opt) {
      if (!BoardScroll.owns($('bcol')) || kit.owner($('bcol')) !== BoardScroll) throw Error('history before owner');
      keeps++;
      return keep(n, Object.assign({}, opt, {scroller: $('bcol')}));
    };
    window.wbForm = function () { init(doc); };
    var cardBoard = null, bootingPanes = false, live = false, worktree = false, gmenu = null;
    var mode = 'live', hostedPage = false, handedPage = false, swapBoot = false;
    var swapStep = function (_, f) { return f(); };
    var restoreOpen = function () {}, postDoc = function () {}, bindCapsuleNotes = function () {};
    var boardBoxes = function () { return []; }, mountFramesPaced = function () {};
    var boardRestoreReload = anchorInit, applySent = function () {}, startDraftRecovery = function () {};
    var tlCount = function () {}, apScan = function () {}, syncBadge = function () {}, fmtTimes = function () {};
    var mermaid = function () {}, math = function () {}, pinConvo = function () {}, restoreSessionView = function () {}, nearTop = function () {};
    ${shipped(WSD, 'dashboard-lifecycle.js', 'bootSession')}
    var history = doc.createElement('div');
    history.className = 'wb-history';
    history.innerHTML = '<div class="history-live">History</div>';
    $('topic-0').querySelector('.tbody').appendChild(history);
    var legacy = kit.owner($('bcol'));
    var cleanups = [];
    function sessionScoped(f) { cleanups.push(f); }
    bootSession();
    ${shipped(WSD, 'cards-toolbar.js', 'captureFreeOffset')}
    ${shipped(WSD, 'cards-toolbar.js', 'suspendFreeNode')}
    ${shipped(WSD, 'cards-toolbar.js', 'restoreFreeNode')}
    ${shipped(WSD, 'cards-sheet.js', 'shrinkNode')}
    ${shipped(WSD, 'cards-sheet.js', 'sizeSheetFrames')}
    ${shipped(WSD, 'cards-sheet.js', 'shrink')}
    var sheetBtn = function () { return null; }, syncHoldAll = function () {};
    var dg = null, raf = 0, over = function () {};
    ${shipped(WSD, 'cards-drag.js', 'autoScroll')}
    window.__board = {
      settle: function () { anchorSettle(null); },
      warm: function () {
        cleanups.splice(0).forEach(function (f) { f(); });
        resets.forEach(function (f) { f(); });
        history._wbHistoryBound = false;
        bootSession(); wsLayoutFlush();
        if (kit.owner($('bcol')) !== BoardScroll || !legacy.dead) throw Error('adoption/swap');
        return keeps;
      },
      inner: function (node) { kit.jump(node, {behavior:'instant', block:'start'}); },
      capture: captureFreeOffset, release: suspendFreeNode, restore: restoreFreeNode,
      maximize: function (node) { var t = {topic:true, el:node, freeOffset:captureFreeOffset(node)}; suspendFreeNode(node); node.setAttribute('data-max',''); return t; },
      minimize: function (t) { shrink(t); restoreFreeNode(t.el,t.freeOffset); },
      drag: function () { dg = {on:true, edge:1, scr:$('bcol')}; autoScroll(); dg=null; }
    };

  })();`;
}

const frames = (page, n = 4) => page.evaluate(count => new Promise(res => {
  let i = 0;
  (function tick() { if (++i >= count) res(); else requestAnimationFrame(tick); })();
}), n);

async function open(count, viewport, hidden = false) {
  const browser = await chromium.launch({ headless: true });
  const page = await (await browser.newContext({ viewport })).newPage();
  page.on('pageerror', err => { throw err; });
  await page.setContent(hidden ? fixtureHtml(count).replace('data-tab="board"','data-tab="convo"').replace('id="bcol"','id="bcol" style="display:none"') : fixtureHtml(count), { waitUntil: 'load' });
  await page.addScriptTag({ content: bootstrap() + '\n//# sourceURL=board-viewport-scroll-source.js' });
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
    const after = await page.evaluate(() => ({ top: document.getElementById('bcol').scrollTop }));
    assert.ok(Math.abs(after.top - base) <= 1, `restore keeps the reading offset: ${after.top} vs ${base}`);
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
      const scrollTo = col.scrollTo.bind(col); col.scrollTo = function (o) { window.__writes.push({t:performance.now(), v:o.top, method:'scrollTo'}); return scrollTo(o); };
      Object.defineProperty(col, 'scrollTop', { configurable: true, get() { return d.get.call(this); }, set(v) { window.__writes.push({ t: performance.now(), v }); d.set.call(this, v); } });
      return { start: window.WsBoardAnchor.windowInfo().start, top: document.getElementById('topic-2').getBoundingClientRect().top };
    }, swallow);
    assert.equal(info.start, 0, 'window starts at card 0 so a card above the anchor can rebase the top boundary');
    await page.mouse.move(1000, 450);
    const t0 = await page.evaluate(() => performance.now());
    for (let i = 0; i < 5; i++) {
      await page.mouse.wheel(0, 60);
      if (i === 0) await page.waitForFunction(() => window.WsBoardScroll.active());
      if (i === 0) await page.evaluate(() => { document.querySelector('#topic-0 .tbody').style.height = '560px'; window.__board.settle(); }); // +140px above the anchor
      await page.waitForTimeout(200); // longer than the 150ms idle recenter, shorter than the momentum-safe quiet period
    }
    const mid = await page.evaluate(t => window.__writes.filter(w => w.t >= t).length, t0);
    if (swallow) assert.ok(mid <= 1, 'at most one prefix-compensation write for above-anchor +140px resize: ' + mid);
    await page.waitForTimeout(800);
    await frames(page, 4);
    const end = await page.evaluate(() => ({ top: document.getElementById('topic-2').getBoundingClientRect().top, writes: window.__writes.length }));
    assert.ok(Math.abs(end.top - (info.top - 300)) <= 2, `content moved only by the wheel: ${end.top} vs ${info.top - 300}`);
  } finally { await browser.close(); }
}

test('a wheel gesture with >150ms pauses (no scrollend) is never fought by a programmatic scrollTop write', () => wheelGesture(true));
test('a wheel gesture settled by scrollend still ends with the deferred top rebase applied once', () => wheelGesture(false));

for (const viewport of [{width:390,height:844}, {width:1440,height:900}]) {
  test('production layout ownership, dock/sheet/Overview/drag/inner matrix ' + viewport.width, async () => {
    const {browser,page} = await open(30,viewport);
    try {
      console.log('Chromium ' + browser.version() + ', viewport ' + viewport.width + 'x' + viewport.height);
      const layout = await page.evaluate(() => ({
        cols:getComputedStyle(document.getElementById('grid')).gridTemplateColumns.split(' ').length,
        owned:document.getElementById('bcol').wbScrollOwner,
        anchor:getComputedStyle(document.getElementById('bcol')).overflowAnchor
      }));
      assert.equal(layout.cols,viewport.width>1100 ? 2 : 1);
      assert.equal(layout.owned,true); assert.equal(layout.anchor,'none');
      // Cold boot + warm swap each run one kit.keep via snap.scroller (d41a4a338).
      assert.ok(await page.evaluate(() => window.__board.warm()) >= 2);
      await frames(page,6);
      await page.evaluate(() => window.WsBoardAnchor.select(document.getElementById('topic-6'),{smooth:false}));
      await page.waitForTimeout(350); await frames(page);
      await page.evaluate(() => {
        const col=document.getElementById('bcol'), d=Object.getOwnPropertyDescriptor(Element.prototype,'scrollTop');
        window.__writes=[];
        Object.defineProperty(col,'scrollTop',{configurable:true,get(){return d.get.call(this)},set(v){window.__writes.push(['set',v]);d.set.call(this,v)}});
        const to=col.scrollTo.bind(col); col.scrollTo=o=>{window.__writes.push(['scrollTo',o.top]);to(o)};
      });
      const before=await scrollTop(page);
      await page.evaluate(() => { window.__sheet=window.__board.maximize(document.getElementById('topic-6')); });
      await frames(page);
      await page.evaluate(() => window.__board.minimize(window.__sheet));
      await frames(page,6);
      assert.ok(Math.abs(await scrollTop(page)-before)<=1,'maximize/restore');
      await page.evaluate(() => {
        const n=document.getElementById('topic-6');
        window.__dock={node:n, next:n.nextSibling, parent:n.parentNode, offset:window.__board.capture(n)};
        window.__gal=document.createElement('aside'); window.__gal.style.cssText='position:fixed;width:240px;height:400px;overflow:auto;left:0;top:0';
        window.__board.release(n);
        document.body.appendChild(window.__gal); window.__gal.appendChild(n); window.__board.settle();
      });
      await frames(page);
      await page.evaluate(() => { const d=window.__dock; d.parent.insertBefore(d.node,d.next); window.__gal.remove(); window.__board.restore(d.node,d.offset); });
      await frames(page,6);
      assert.ok(Math.abs(await scrollTop(page)-before)<=1,'dock/undock ' + await scrollTop(page) + ' vs ' + before);
      const beforeOv=await scrollTop(page);
      await page.evaluate(() => { document.documentElement.setAttribute('data-overview',''); });
      await frames(page);
      assert.equal(await page.evaluate(() => window.WsBoardAnchor.free() && window.WsBoardScroll.ready()),true,'Overview overlay leaves BoardViewport in READY(free)');
      assert.equal(await scrollTop(page),beforeOv,'Overview overlay leaves #bcol.scrollTop untouched (0px delta)');
      await page.evaluate(() => { document.documentElement.removeAttribute('data-overview'); window.__board.settle(); });
      await frames(page,6);
      assert.equal(await page.evaluate(() => window.WsBoardAnchor.free()),true,'Overview exit keeps free canvas active');
      assert.equal(await page.evaluate(() => window.WsBoardScroll.ready()),true,'Overview exit keeps owner active without selection '+await page.evaluate(()=>JSON.stringify({state:WsBoardScroll.state(),top:document.getElementById('bcol').scrollTop,last:WsBoardScroll.last})));
      assert.equal(await scrollTop(page),beforeOv,'Overview dismiss leaves #bcol.scrollTop untouched (0px delta)');
      await page.evaluate(() => {
        const col=document.getElementById('bcol'), node=document.createElement('div');
        node.style.cssText='height:90px;overflow:auto'; node.wbScrollOwner=true;
        node.innerHTML='<div style="height:400px"></div><p id="inner-target">Inner target</p><div style="height:300px"></div>';
        const topic=window.WsBoardAnchor.visibleCards()[0];
        if (!topic) throw Error('no visible card after Overview');
        topic.appendChild(node);
        window.__inner=node;
      });
      await frames(page,6);
      await page.evaluate(() => { window.__outer=document.getElementById('bcol').scrollTop; window.__board.inner(document.getElementById('inner-target')); });
      await page.waitForTimeout(400); await frames(page);
      assert.equal(await scrollTop(page),await page.evaluate(() => window.__outer),'inner navigation leaves outer top');
      assert.ok(await page.evaluate(() => window.__inner.scrollTop)>0,'inner navigation moved its own pane');
      const box=await page.locator('#bcol').boundingBox();
      await page.mouse.move(box.x+box.width/2,box.y+box.height/2); await page.mouse.down();
      const drag=await page.evaluate(() => {
        const col=document.getElementById('bcol'), before=col.scrollTop;
        window.__writes=[]; window.__board.drag();
        const after=col.scrollTop;
        window.WsBoardScroll.set(after+100,'geometry',{knownTop:after});
        return {before,after,writes:window.__writes.length,state:window.WsBoardScroll.state(),last:window.WsBoardScroll.last};
      });
      assert.equal(drag.after,drag.before+8); assert.equal(drag.writes,1);
      assert.equal(drag.state,'GESTURING'); assert.equal(drag.last,'jump');
      await page.mouse.up(); await page.waitForTimeout(400); await frames(page);
    } finally { await browser.close(); }
  });
}

test('mobile hidden cold boot reveals a measured owner before the first real wheel and warm swap',async()=>{
  const {browser,page}=await open(14,{width:390,height:844},true);
  try {
    assert.equal(await page.evaluate(()=>window.WsBoardScroll.state()),'IDLE');
    await page.evaluate(()=>{
      document.getElementById('grid').setAttribute('data-tab','board');
      document.getElementById('bcol').style.display='';
      window.WsBoardAnchor.reveal();
    });
    await frames(page,8);
    assert.equal(await page.evaluate(()=>window.WsBoardScroll.ready()),true);
    const box=await page.locator('#bcol').boundingBox();
    await page.mouse.move(box.x+box.width/2,box.y+box.height/2); await page.mouse.wheel(0,120);
    await page.waitForFunction(()=>window.WsBoardScroll.active());
    await page.waitForFunction(()=>window.WsBoardScroll.ready());
    assert.equal(await page.evaluate(()=>window.WsBoardScroll.ready()),true);
    assert.ok(await page.evaluate(()=>window.__board.warm())>=2);
    await page.waitForFunction(()=>window.WsBoardScroll.ready());
    assert.equal(await page.evaluate(()=>window.WsBoardScroll.ready()),true);
  } finally {await browser.close();}
});

test('steady board scroll has zero forced layouts and phase violations', async () => {
  const { browser, page } = await open(30, {width: 1440, height: 900});
  try {
    await page.evaluate(() => window.WsBoardAnchor.select(document.getElementById('topic-10'), {smooth: false}));
    await frames(page, 4);
    // Boot's tracked inline read-join exception has completed. Install the
    // assertion-enabled scheduler around the ordinary scroll transaction.
    await page.evaluate(() => { window.wsLayoutPhaseAssert = 'throw'; delete window.wsLayoutScheduler; });
    await page.addScriptTag({content: read(WSW, 'layout-phase.js')});
    const client = await page.context().newCDPSession(page), events = [];
    client.on('Tracing.dataCollected', e => events.push(...e.value));
    await client.send('Tracing.start', {categories: 'devtools.timeline,disabled-by-default-devtools.timeline.stack', transferMode: 'ReportEvents'});
    await page.evaluate(async () => {
      const col = document.getElementById('bcol');
      for (let i = 0; i < 20; i++) {
        await new Promise(resolve => requestAnimationFrame(resolve));
        col.scrollTop += 1;
        col.dispatchEvent(new Event('scroll'));
        window.wsLayoutScheduler.flush();
      }
    });
    const complete = new Promise(resolve => client.once('Tracing.tracingComplete', resolve));
    await client.send('Tracing.end'); await complete;
    const forced = events.filter(e => e.name === 'Layout' && (e.args?.beginData?.stackTrace || []).some(f => (f.url || '').includes('board-viewport-scroll-source.js')));
    assert.equal(forced.length, 0, 'board viewport forced layouts');
    assert.deepEqual(await page.evaluate(() => window.wsLayoutScheduler.violations), []);
  } finally { await browser.close(); }
});
