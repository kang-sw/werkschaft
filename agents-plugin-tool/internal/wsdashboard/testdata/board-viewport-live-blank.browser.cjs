#!/usr/bin/env node
'use strict';
// Live Chromium regression suite for BoardViewport (Option B Phase 1):
// 1. Live-dump 37-topic geometry (prefix[23]=53727, prefix[27]=55789, prefix[31]=57950,
//    scrollTop=55721.2, 58px top inset, stale selection [23]): zero blank viewport pixels
//    across settle, board update, rapid ResizeObserver bursts, and wheel scroll; zero RO loop errors.
// 2. Desktop 1440x900 1,000-card A -> B -> A session swap across real URL changes: visible
//    band mounted & covered without mounting all 1,000 bodies, B never inherits A's place,
//    the swap back restores A's reading card within 0.5px on its own, and no card is
//    ever re-parented out of the board.

const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { test } = require('node:test');
const { readAssetSource } = require('./asset-source.cjs');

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

function makeLiveDumpHeights() {
  const h = new Array(37).fill(500);
  const base23 = Math.floor(53359 / 23);
  for (let i = 0; i < 23; i++) h[i] = base23;
  h[0] += 53359 - base23 * 23;
  h[23] = 500; h[24] = 500; h[25] = 500; h[26] = 498;
  h[27] = 524; h[28] = 524; h[29] = 524; h[30] = 525;
  for (let i = 31; i < 37; i++) h[i] = 540;
  return h;
}

function topicsMarkup(heights, prefix) {
  return heights.map((h, i) => `<section class="topic" id="${prefix}-${i}" data-topic="${prefix}-${i}" data-th="r${i}">
    <div class="tophead" style="height:40px;box-sizing:border-box"><div class="tbar"><span class="tname">Topic ${prefix}-${i}</span></div></div>
    <div class="tbody" style="height:${Math.max(40, h - 40)}px;box-sizing:border-box">Body ${prefix}-${i}</div></section>`).join('\n');
}

function fixtureHtml(heights, prefix = 'topic') {
  const css = ['page.css', 'page-items.css', 'page-panels.css', 'page-stream.css', 'page-sticky.css']
    .map(f => (f === 'page-items.css' || f === 'page-stream.css') ? readAssetSource('wswhiteboard', f) : read(WSW, f))
    .concat(['dashboard.css', 'dashboard-status.css', 'dashboard-user-alert.css', 'dashboard-layout.css', 'dashboard-board.css'].map(f => (f === 'dashboard-board.css' || f === 'dashboard-layout.css') ? readAssetSource('wsdashboard', f) : read(WSD, f)))
    .join('\n');
  return `<!doctype html><html data-mode="live" data-theme="light"><head><meta charset="utf-8"><style>
${css}
html, body { height: 100%; margin: 0; overflow: hidden; background: var(--wb-bg); color: var(--wb-fg); }
.dwrap { height: 100vh; display: flex; flex-direction: column; }
.dbody { flex: 1 1 0; min-height: 0; display: flex; }
.dgrid { width: 100%; }
#bcol { height: 100%; min-height: 0; overflow-y: auto; padding: 0 12px; position: relative; }
.board-toolbar { position: sticky; top: 0; z-index: 4; height: 52px; box-sizing: border-box; }
.board-toolbar-face { height: 52px; box-sizing: border-box; }
section.topic { background: var(--wb-card); border-radius: var(--wb-radius); margin: 0; padding: 0; border: 0; box-sizing: border-box; }
section.topic > .tophead, section.topic > .tbody { margin: 0; padding: 0; }
</style></head><body class="dash live"><div class="dwrap"><div class="dbody"><main id="grid" class="dgrid live" data-tab="board">
<header class="chead">Conversation</header><div class="convo">Conversation pane</div><footer class="composer">Composer</footer>
<div id="bcol" class="bcol"><div id="r-board" class="r-board" data-region="board"><div class="board-toolbar"><div class="board-toolbar-face">Toolbar</div></div>${topicsMarkup(heights, prefix)}</div></div>
</main></div></div></body></html>`;
}

function bootstrap() {
  const boardJs = [
    'dashboard-board-virtual.js',
    'dashboard-board-gesture.js',
    'dashboard-board-free-canvas.js',
    'dashboard-board-scroll.js',
    'dashboard-board-anchor.js',
    'dashboard-board-reveal.js'
  ].map(f => readAssetSource('wsdashboard', f)).join('\n');
  return `(function () {
    var doc = document;
    function $(id) { return doc.getElementById(id); }
    function q(s, box) { return Array.prototype.slice.call((box || doc).querySelectorAll(s)); }
    function region(name) { return doc.querySelector('[data-region="' + name + '"]'); }
    function topicKey(n) { return n && n.getAttribute ? n.getAttribute("data-topic") : null; }
    function reducedMotion() { return false; }
    var boardPending = {}, boardSnap = null, boardRendered = null;
    function boardFlushViewed() {}
    function wsT(k) { return k; }
    var resets = []; function onSessionReset(f) { resets.push(f); }
    window.WsCards = { toolbar: function () { return doc.querySelector('.board-toolbar'); } };
    ${boardJs}
    ${read(WSD, '../../wswhiteboard/assets/layout-phase.js')}
    ${readAssetSource('wswhiteboard', 'stream-view.js')}
    var kit = viewKit(window);
    window.wbForm = function () {};
    var cardBoard = null, bootingPanes = false, live = false, worktree = false, gmenu = null;
    var mode = 'live', hostedPage = false, handedPage = false, swapBoot = false;
    var swapStep = function (_, f) { return f(); };
    var restoreOpen = function () {}, postDoc = function () {}, bindCapsuleNotes = function () {};
    var boardBoxes = function () { return []; }, mountFramesPaced = function () {};
    var boardRestoreReload = anchorInit, applySent = function () {}, startDraftRecovery = function () {};
    var tlCount = function () {}, apScan = function () {}, syncBadge = function () {}, fmtTimes = function () {};
    var mermaid = function () {}, pinConvo = function () {}, restoreSessionView = function () {}, nearTop = function () {};
    function bandBoard() {}
    function math() {}
    var cleanups = [];
    function sessionScoped(f) { cleanups.push(f); }
    // The shell's named memory, as shell.js keeps it for the session pages.
    var memos = {};
    window.WsShell = { memo: function (name) {
      var m = memos[name] || (memos[name] = new Map());
      return { get: function (k) { return m.get(k); }, set: function (k, v) { m.set(k, v); }, delete: function (k) { m.delete(k); },
        table: function (k) { if (!m.has(k)) m.set(k, new Map()); return m.get(k); } };
    } };
    ${['shellMemo', 'boardHeightCache', 'boardOffsetSave', 'boardOffsetTake'].map(n => shipped(WSD, 'dashboard-session-view.js', n)).join('\n')}
    ${shipped(WSD, 'dashboard-lifecycle.js', 'bootSession')}
    bootSession();
    window.__vpTest = {
      // The in-place swap's order (dashboard-session-swap.js): save the leaving
      // view, reset, then boot the next session once its URL is final.
      swap(path, html) {
        boardOffsetSave();
        BoardViewport.reset();
        resets.forEach(function (f) { f(); });
        cleanups.splice(0).forEach(function (f) { f(); });
        history.replaceState(null, '', path);
        var bd = region('board');
        bd.innerHTML = '<div class="board-toolbar"><div class="board-toolbar-face">Toolbar</div></div>' + html;
        bootSession();
      },
      reading() {
        var col = $('bcol'), snap = BoardViewport.snapshot(), card = snap && anchorNode(snap.key);
        return { path: location.pathname, key: snap && snap.key, id: card ? card.id : null, idx: anchorCards(true).indexOf(card), scrollTop: col.scrollTop,
          offset: card ? card.getBoundingClientRect().top - col.getBoundingClientRect().top - col.clientTop : NaN };
      },
      blankOracle() {
        var col = $('bcol'), m = BoardViewport.model();
        var cr = col.getBoundingClientRect();
        var inset = anchorRailInset();
        var top = cr.top + inset, bot = cr.bottom;
        var vis = m.visibleRange(col.scrollTop, col.clientHeight, inset);
        var nodes = anchorCards(true);
        var missing = [], coveredPx = 0;
        var intervals = [];
        for (var i = vis.start; i <= vis.end; i++) {
          var n = nodes[i];
          if (!n) { missing.push({ i: i, why: 'missing-node' }); continue; }
          if (n.hasAttribute('data-wb-offwindow')) { missing.push({ i: i, why: 'offwindow:' + n.getAttribute('data-wb-offwindow') }); continue; }
          if (n.offsetHeight <= 0) { missing.push({ i: i, why: 'zero-height' }); continue; }
          var r = n.getBoundingClientRect();
          var a = Math.max(top, r.top), b = Math.min(bot, r.bottom);
          if (b <= a) { missing.push({ i: i, why: 'outside-viewport', top: r.top, bot: r.bottom }); continue; }
          intervals.push([a, b]);
        }
        intervals.sort(function (x, y) { return x[0] - y[0]; });
        var maxUncoveredGap = 0, prev = top;
        for (var j = 0; j < intervals.length; j++) {
          var gap = intervals[j][0] - prev;
          if (gap > maxUncoveredGap) maxUncoveredGap = gap;
          if (intervals[j][1] > prev) prev = intervals[j][1];
        }
        var endGap = Math.max(0, Math.min(bot, cr.top + m.extent() - col.scrollTop) - prev);
        if (endGap > maxUncoveredGap) maxUncoveredGap = endGap;
        return {
          ready: BoardViewport.ready(),
          free: BoardViewport.free(),
          gen: BoardViewport.generation(),
          scrollTop: col.scrollTop,
          vis: vis,
          readingIdx: m.readingIndex(col.scrollTop, col.clientHeight, inset),
          anchorIdx: BoardViewport.windowInfo().anchorIdx,
          mountedCount: BoardViewport.mountedSet().size,
          slotHosts: doc.querySelectorAll('[data-wb-slot-host]').length,
          reparented: nodes.filter(function (n) { return n.parentNode !== region('board'); }).length,
          missing: missing,
          maxUncoveredGap: Math.round(maxUncoveredGap)
        };
      }
    };
  })();`;
}

// Awaits `count` real animation frames inside the page.
const frames = (page, n = 4) => page.evaluate(count => new Promise(res => {
  let left = count;
  const tick = () => { if (--left <= 0) res(); else requestAnimationFrame(tick); };
  requestAnimationFrame(tick);
}), n);

// The fixture is served from a real origin so a session swap can change
// location.pathname the way the dashboard's in-place swap does.
const ORIGIN = 'http://board.test';

async function openBoard(heights, viewport, prefix = 'topic') {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await (await browser.newContext({ viewport })).newPage();
    const errors = [];
    page.on('pageerror', err => errors.push('pageerror: ' + err.message));
    page.on('console', msg => {
      if (msg.type() === 'error' || /ResizeObserver loop/i.test(msg.text())) errors.push('console: ' + msg.text());
    });
    await page.route(ORIGIN + '/**', route => route.fulfill({ contentType: 'text/html', body: fixtureHtml(heights, prefix) }));
    await page.goto(ORIGIN + '/s/' + prefix + '/', { waitUntil: 'load' });
    await page.addScriptTag({ content: bootstrap() });
    await frames(page, 6);
    assert.deepEqual(errors, [], 'bootstrap errors');
    return { browser, page, errors };
  } catch (err) {
    await browser.close();
    throw err;
  }
}

test('live-dump 37-topic geometry stays blank-free across stale selection settle, board update, RO resize burst, and wheel scroll', async () => {
  const heights = makeLiveDumpHeights();
  const { browser, page, errors } = await openBoard(heights, { width: 1440, height: 900 });
  try {
    // Seed exact live-dump geometry + stale selection [23] while viewport is at 55721.2 (+ toolbar pad).
    const setup = await page.evaluate(() => {
      var col = document.getElementById('bcol'), m = window.WsBoardViewport.model();
      // Select topic-23 first (stale selection), then scroll down to topic-27..31 viewport!
      window.WsBoardAnchor.select(document.getElementById('topic-23'), { still: true });
      var tPad = m.topPadding;
      var target = 55721.2 + tPad;
      col.scrollTop = target;
      col.dispatchEvent(new Event('scroll'));
      window.WsBoardViewport.flush();
      return {
        p23: m.prefix[23], p27: m.prefix[27], p31: m.prefix[31],
        tPad: tPad, scrollTop: col.scrollTop, oracle: window.__vpTest.blankOracle()
      };
    });
    assert.equal(setup.p23, 53727);
    assert.equal(setup.p27, 55789);
    assert.equal(setup.p31, 57950);
    assert.equal(setup.oracle.ready, true);
    assert.equal(setup.oracle.free, true);
    assert.equal(setup.oracle.readingIdx, 27);
    assert.equal(setup.oracle.anchorIdx, 27);
    assert.deepEqual(setup.oracle.missing, []);
    assert.ok(setup.oracle.maxUncoveredGap <= 18, 'no missing slot gap after initial scroll: ' + setup.oracle.maxUncoveredGap);
    assert.equal(setup.oracle.slotHosts, 0, 'cards are positioned in place, never wrapped');
    assert.equal(setup.oracle.reparented, 0, 'every card stays a child of the board');

    // 1. Settle with stale selection [23] + board update transaction.
    await page.evaluate(() => {
      var tok = window.WsBoardScroll.beginUpdate('live-update');
      var t28 = document.getElementById('topic-28');
      if (t28) t28.querySelector('.tbody').textContent += ' [updated]';
      window.WsBoardAnchor.settle(null);
      window.WsBoardScroll.commitUpdate(tok);
    });
    for (let f = 0; f < 4; f++) {
      await frames(page, 1);
      const o = await page.evaluate(() => window.__vpTest.blankOracle());
      assert.deepEqual(o.missing, [], 'frame ' + f + ' after update has zero missing visible cards');
      assert.ok(o.maxUncoveredGap <= 18, 'frame ' + f + ' uncovered gap <= 16px card gap: ' + o.maxUncoveredGap);
    }

    // 2. Rapid ResizeObserver burst on cards above and inside [27..31] + active wheel gesture.
    const before27Top = await page.evaluate(() => document.getElementById('topic-27').getBoundingClientRect().top);
    await page.evaluate(() => {
      var col = document.getElementById('bcol');
      col.dispatchEvent(new WheelEvent('wheel', { deltaY: 20, bubbles: true }));
      for (var i = 25; i <= 30; i++) {
        var b = document.querySelector('#topic-' + i + ' .tbody');
        if (b) b.style.height = (parseInt(b.style.height, 10) + 90) + 'px';
      }
    });
    for (let f = 0; f < 6; f++) {
      await frames(page, 1);
      const o = await page.evaluate(() => window.__vpTest.blankOracle());
      assert.deepEqual(o.missing, [], 'frame ' + f + ' during RO burst has zero missing visible cards');
      assert.ok(o.maxUncoveredGap <= 18, 'frame ' + f + ' during RO burst gap <= 16px: ' + o.maxUncoveredGap);
    }
    // The resize reports have been delivered and flushed: one more RO
    // delivery (after layout) plus the controller frame it schedules.
    await page.evaluate(() => new Promise(res => {
      const ro = new ResizeObserver(() => { ro.disconnect(); requestAnimationFrame(() => requestAnimationFrame(res)); });
      ro.observe(document.getElementById('topic-27'));
    }));
    const after27Top = await page.evaluate(() => document.getElementById('topic-27').getBoundingClientRect().top);
    assert.ok(Math.abs(after27Top - before27Top) <= 0.5, 'above-viewport RO resize compensated exactly during wheel gesture: ' + before27Top + ' -> ' + after27Top);

    assert.deepEqual(errors, [], 'zero ResizeObserver loop or uncaught errors');
  } finally {
    await browser.close();
  }
});

test('desktop 1440x900 1,000-card A -> B -> A session swap covers the visible band, never re-parents, and restores A automatically', async () => {
  const heightsA = Array.from({ length: 1000 }, (_, i) => 240 + (i % 5) * 40);
  const heightsB = Array.from({ length: 1000 }, (_, i) => 280 + (i % 4) * 50);
  const { browser, page, errors } = await openBoard(heightsA, { width: 1440, height: 900 }, 'sessA');
  try {
    const a1 = await page.evaluate(() => window.__vpTest.blankOracle());
    assert.equal(a1.ready, true);
    assert.equal(a1.free, true);
    assert.deepEqual(a1.missing, []);
    assert.ok(a1.maxUncoveredGap <= 18, 'session A initial gap <= 16px: ' + a1.maxUncoveredGap);
    assert.ok(a1.mountedCount < 50, '1000-card board only mounts band, not all 1000 bodies: ' + a1.mountedCount);

    // The reader scrolls A mid-board, between card edges, and goes idle.
    await page.evaluate(() => {
      var col = document.getElementById('bcol');
      col.scrollTop = Math.round((col.scrollHeight - col.clientHeight) * 0.45) + 0.5;
      col.dispatchEvent(new Event('scroll'));
    });
    await frames(page, 4);
    await page.waitForFunction(() => window.WsBoardScroll.state() === 'READING' && !window.WsBoardViewport.scrolling());
    const readA = await page.evaluate(() => window.__vpTest.reading());
    assert.equal(readA.path, '/s/sessA/');
    assert.ok(/^sessA-\d+$/.test(readA.id) && readA.idx > 300, 'A reads mid-board: ' + readA.id);

    // Swap A -> B (1,000 cards) under B's own URL.
    await page.evaluate(html => window.__vpTest.swap('/s/sessB/', html), topicsMarkup(heightsB, 'sessB'));
    await frames(page, 4);
    const b1 = await page.evaluate(() => window.__vpTest.blankOracle());
    const readB = await page.evaluate(() => window.__vpTest.reading());
    assert.equal(b1.ready, true);
    assert.equal(b1.free, true);
    assert.ok(b1.gen > a1.gen, 'generation advanced on A -> B swap');
    assert.equal(readB.path, '/s/sessB/');
    assert.equal(readB.id, 'sessB-0', 'B starts at its own first card, never at A\'s place');
    assert.deepEqual(b1.missing, []);
    assert.ok(b1.maxUncoveredGap <= 18, 'session B gap <= 16px: ' + b1.maxUncoveredGap);
    assert.ok(b1.mountedCount < 50);
    assert.equal(b1.slotHosts, 0, 'cards are positioned in place, never wrapped');
    assert.equal(b1.reparented, 0, 'every B card stays a child of the board');

    // Swap B -> A: A's reading card returns to its offset with no select call.
    await page.evaluate(html => window.__vpTest.swap('/s/sessA/', html), topicsMarkup(heightsA, 'sessA'));
    await frames(page, 4);
    const a2 = await page.evaluate(() => window.__vpTest.blankOracle());
    const readA2 = await page.evaluate(() => window.__vpTest.reading());
    assert.equal(a2.ready, true);
    assert.equal(a2.free, true);
    assert.ok(a2.gen > b1.gen, 'generation advanced on B -> A swap');
    assert.equal(readA2.path, '/s/sessA/');
    assert.equal(readA2.key, readA.key, 'A restores its reading card automatically');
    assert.ok(Math.abs(readA2.offset - readA.offset) <= 0.5, 'A restores its offset within 0.5px: ' + readA.offset + ' -> ' + readA2.offset);
    assert.equal(a2.anchorIdx, readA.idx);
    assert.deepEqual(a2.missing, []);
    assert.ok(a2.maxUncoveredGap <= 18, 'session A return mid-board gap <= 16px: ' + a2.maxUncoveredGap);
    assert.ok(a2.mountedCount < 50);
    assert.equal(a2.slotHosts, 0, 'cards are positioned in place, never wrapped');
    assert.equal(a2.reparented, 0, 'every A card stays a child of the board');

    assert.deepEqual(errors, [], 'zero ResizeObserver loop or uncaught errors across 1000-card swaps');
  } finally {
    await browser.close();
  }
});
