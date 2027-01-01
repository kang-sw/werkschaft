'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readAssetSource } = require('./asset-source.cjs');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { ceilings } = require('./composite-budget.json');

const PLAYWRIGHT_MODULE = process.env.WS_PLAYWRIGHT_MODULE;
const { chromium } = PLAYWRIGHT_MODULE ? require(PLAYWRIGHT_MODULE) : { chromium: null };

function buildTopicHtml(idx, opts = {}) {
  const id = `topic-${idx}`;
  const state = opts.state || 'discussing';
  const rev = opts.rev || `rev-${idx}`;
  const title = opts.title || `Topic ${idx} — Overview Overlay`;
  const recap = opts.recap || `Recap summary for topic ${idx}.`;
  const bodyH = opts.bodyHeight || 260;
  const isStub = !!opts.stub;
  const stubAttrs = isStub ? ' data-wb-virtual="" data-wb-stub=""' : '';
  const bodyHtml = isStub
    ? ''
    : `<div class="tbody">
        <div class="tb-head" style="min-height:${bodyH}px;padding:8px;">
          <p class="tb-copy">${opts.copy || `Live body copy for topic ${idx}.`}</p>
          <details class="ov-deep">
            <summary class="ov-deep-sum">Expand details</summary>
            <div class="ov-deep-body" style="height:220px;padding:8px;">Expanded live details for topic ${idx}</div>
          </details>
        </div>
      </div>`;
  const historyHtml = Array.isArray(opts.history) && opts.history.length
    ? `<div class="wb-history">${opts.history.map(text => `<div class="wb-entry"><span class="entry-recap">${text}</span></div>`).join('')}</div>`
    : '';
  return `<section class="topic" id="${id}" data-topic="${id}" data-order-seq="${100 - idx}" data-order-at="${10000 - idx * 100}" data-state="${state}" data-th="${rev}" data-size="open"${stubAttrs}>
    <div class="tophead">
      <div class="tbar">
        <span class="tname">${title}</span><time class="tago" data-at="${10000 - idx * 100}"></time>
        <span class="chip policy" data-tbar-ask="open"><span class="n">${opts.openAsks != null ? opts.openAsks : 1}</span></span>
      </div>
      <div class="trecap"><div class="rtext">${recap}</div></div>
    </div>
    ${bodyHtml}
    ${historyHtml}
  </section>`;
}

function buildFixtureHtml(topicCount = 24, opts = {}) {
  const css = [
    readAssetSource('wswhiteboard', 'page.css'),
    readAssetSource('wsdashboard', 'dashboard.css'),
  ].join('\n');
  const topics = [];
  const stubSet = Array.isArray(opts.stubIndices) ? new Set(opts.stubIndices) : null;
  for (let i = 1; i <= topicCount; i++) {
    topics.push(buildTopicHtml(i, { stub: stubSet ? stubSet.has(i) : i === topicCount - 1 }));
  }
  return `<!doctype html>
<html data-mode="live" data-theme="dark">
<head>
<meta charset="utf-8">
<style>
${css}
html, body { margin: 0; padding: 0; height: 100vh; overflow: hidden; }
.dbody { display: flex; width: 100vw; height: 100vh; }
#rail { width: 200px; flex: none; height: 100vh; }
.dgrid { display: flex; flex: 1 1 0; min-width: 0; height: 100vh; }
#bcol { flex: 1 1 560px; min-width: 420px; height: 100vh; overflow-y: auto; position: relative; }
#bgal { flex: 1 1 560px; min-width: 420px; height: 100vh; display: flex; flex-direction: column; }
#bgal[hidden] { display: none; }
</style>
</head>
<body>
<div class="dbody">
<aside id="rail"></aside>
<main id="grid" class="dgrid live" data-layout="grid">
  <div id="bcol">
    <div id="r-board" class="r-board">
      ${topics.join('\n')}
    </div>
  </div>
</main>
</div>
</body>
</html>`;
}

function buildBootstrapScript(topicCount = 24) {
  const galleryJs = readAssetSource('wsdashboard', 'gallery.js');
  const cardsJs = readAssetSource('wsdashboard', 'cards.js').replace('function drop(u, to) {', `
    window.__dropTopic = function () { drop(unitOf(document.getElementById('topic-5')), {
      after: document.getElementById('topic-8'), before: document.getElementById('topic-9')
    }); };
    function drop(u, to) {`);
  const schedulerJs = require('./scheduler-source.cjs')();
  const overviewJs = readAssetSource('wsdashboard', 'overview.js');
  const controllerJs = ['virtual', 'stub', 'gesture', 'free-canvas', 'scroll', 'anchor']
    .map(f => readAssetSource('wsdashboard', 'dashboard-board-' + f + '.js')).join('\n');
  const boardJs = [
    readAssetSource('wsdashboard', 'dashboard-board.js'),
    readAssetSource('wsdashboard', 'dashboard-board-json.js'),
    readAssetSource('wsdashboard', 'dashboard-board-mount.js'),
    readAssetSource('wsdashboard', 'dashboard-board-export.js'),
    readAssetSource('wsdashboard', 'dashboard-board-staging.js'),
    readAssetSource('wsdashboard', 'dashboard-board-sheetkeep.js'),
    readAssetSource('wsdashboard', 'dashboard-stream-input.js'),
  ].join('\n');

  const resetJs = readAssetSource('wsdashboard', 'dashboard-session-reset.js');
  return [
    schedulerJs,
    `window.wsT = function (k) { return k; };`,
    `window.wbForm = function () {};`,
    galleryJs,
    cardsJs,
    overviewJs,
    `(function () {
      var doc = document, root = doc.documentElement, rid = "ov-overlay-test";
      var live = true, worktree = false, framed = false, layoutMode = "", cardIdentity = "ov-overlay-test";
      var cardBoard = doc.getElementById("r-board"), convo = null, grid = doc.getElementById("grid");
      var boardSnap = null, boardDragHeld = null, boardPending = {}, boardSeen = {}, boardRendered = null, boardLatest = null;
      var boardJsonActive = false, boardJsonLegacyApply = null;
      function boardChoiceResets() { return Object.create(null); }
      var shHidden = false, shStage = null, sseOn = true, PIN_WIDE = null, galFrame = 0, galNarrow = false;
      var cchips = null, ctext = null, mpend = null, tkApi = null, slash = null, railGate = null;
      var headHeld = null, railMinGen = 0, railRendered = null, railHoverUpdates = null;
      var NEAR = "100%", FAR = "400%", mountList = [], mountTask = false, topicNear = {}, topicRO = null;
      var TL_REGIONS = {}, tlHeld = {}, LAYOUT_KEY = "ws.layout";
      var TAB = { board: "board", entries: "convo", convlive: "convo" };
      var filesTab = null, sheetInstance = null, filesSheet = null, filePreviewBack = null, fpane = null, chead = null, mode = "live";
      function onSessionBoot() {}
      function onSessionReset() {}
      function visible() { return true; }
      function editing() { return false; }
      function $(id) { return doc.getElementById(id); }
      function q(s, b) { return Array.prototype.slice.call((b || doc).querySelectorAll(s)); }
      function region(name) { return name === "board" ? $("r-board") : null; }
      function boardBoxes() { return [$("r-board"), $("bgal")].filter(Boolean); }
      function boardQ(s) { return boardBoxes().reduce(function (a, b) { return a.concat(q(s, b)); }, []); }
      function boardRead(fn) { return boardBoxes().reduce(function (a, b) { return Object.assign(a, fn(b)); }, {}); }
      function inBoard(n) { return boardBoxes().some(function (b) { return b.contains(n); }); }
      function frag(html) { var t = doc.createElement("template"); t.innerHTML = html; return t.content; }
      function wsT(k) { return window.wsT(k); }
      function toast() {}
      function desktopShell() { return false; }
      function remountMockupFrame() {}
      function forceResyncBoard() {}
      window.__saved = {};
      function load(k) { return window.__saved[k] || null; }
      function save(k, v) { window.__saved[k] = v; }
      function post() { return Promise.resolve({}); }
      function browsePost() { return Promise.resolve({}); }
      function copyText() {}
      function gwRender() {}
      function railOpen() {}
      function railKey() {}
      function tabShown() { return true; }
      function setTab() {}
      function setCtab() {}
      function toggleStageFill() {}
      function docHidden() { return !!doc.hidden; }
      function pinned() { return false; }
      function pinConvo() {}
      function scrollState() { return null; }
      function restoreScroll() {}
      function watchBoard() {}
      function bandBoard() {}
      function restoreOpen() {}
      function forgetOpen() {}
      function fmtTimes() {}
      function sweepOutImgs() {}
      function syncSpinnerPhases() {}
      function mountFrames() {}
      function mountFramesPaced() {}
      function indexFrames() {}
      function frameHeights() { return {}; }
      function setFrameHeights() {}
      function postDoc() {}
      function postTheme() {}
      function scheduleFrameViewports() {}
      function bindCapsuleNotes() {}
      function mermaid() {}
      function math() {}
      function syncChips() {}
      function applySent() {}
      function outboxSync() {}
      function drawerSync() {}
      function drawerSwapped() {}
      function drawerWait() {}
      function agSwapped() {}
      function gitSwapped() {}
      function syncBadge() {}
      function syncChead() {}
      function connected() {}
      function labelSwapped() {}
      function leadSwapped() {}
      function apScan() {}
      function tlCount() {}
      function labelEditing() { return false; }
      function readAnswers() { return {}; }
      function writeAnswers() {}
      function pickKey() { return ""; }
      function queueGallery() {}
      function boardDialInit() {}
      function boardDialMark() {}
      function boardDialSync() {}
      function boardRevealInit() {}
      function boardFlushViewed() {}
      function boardKeep() { return { h: { apply: function () {}, end: function () {} }, scroller: function () { return $("bcol"); } }; }
      function boardReturnApply() {}
      function boardApplied() {}
      function boardStageInput(x) { return x; }
      function captureBoardHistory() { return null; }
      function syncWbUpdateItems() {}
      function wbUpdateInvalidateVirtual() {}
      function reducedMotion() { return true; }
      function sessionScoped() {}
      window.wbHistory = {
        navigate: function (n, opts) {
          if (!opts?.alignBottom || !n.matches(".overview-preview-stage > section.topic[data-overview-live]")) return;
          var stage = n.parentNode;
          window.wsReadPhase(function () {
            var top = n.scrollHeight - n.clientHeight;
            window.wsWritePhase(function () {
              if (n.parentNode === stage && n.isConnected) n.scrollTop = top;
            });
          });
          return n;
        },
        place: function (n, opts) {
          var col = $("bcol");
          if (!col || !n) return;
          var r = n.getBoundingClientRect(), cr = col.getBoundingClientRect();
          col.scrollTop += (r.top - cr.top) - (opts && opts.offset || 0);
        },
        capture: function () { return []; },
        init: function () {},
        prepare: function () {},
        restore: function () {},
        sweep: function () {},
        keep: function () { return { apply: function () {}, end: function () {} }; }
      };
      var stubFetches = [];
      window.__stubGate = { resolvers: [], fetches: stubFetches };
      window.fetch = function (url) {
        if (String(url).indexOf("/board/topics") < 0) return Promise.resolve({ ok: true, status: 200, json: function () { return Promise.resolve({ panels: [] }); } });
        stubFetches.push(String(url));
        var u = new URL(url, "http://localhost");
        var names = u.searchParams.getAll("name"), fail = !!window.__stubFail;
        return new Promise(function (resolve) {
          var finish = function () {
            resolve({
              ok: !fail,
              status: fail ? 503 : 200,
              json: function () {
                return Promise.resolve({
                  topics: names.map(function (name) {
                    var idx = parseInt(name.replace("topic-", ""), 10) || 1;
                    return {
                      name: name,
                      hash: "rev-" + idx,
                      html: ${JSON.stringify(buildTopicHtml(topicCount - 1, { copy: 'Hydrated async stub body!', history: ['Hydrated context alpha', 'Hydrated context beta'] }))}.replace(/topic-${topicCount - 1}/g, name).replace(/rev-${topicCount - 1}/g, "rev-" + idx)
                    };
                  })
                });
              }
            });
          };
          if (window.__stubHold) window.__stubGate.resolvers.push(finish);
          else queueMicrotask(finish);
        });
      };
      ${controllerJs}
      ${boardJs}
      ${resetJs}
      mountBoardOverview();
      anchorInit();
      window.__testApi = {
        swapBoard: function (hash, html) { swap("board", hash, html, true); },
        resetOverview: function () { window.WsOverview.reset(); },
        loadStubs: boardStubLoadAll,
        swapSession: function (html) {
          window.WsOverview.reset();
          resetSessionDoc();
          BoardViewport.reset();
          rid = cardIdentity = "ov-overlay-next";
          $("r-board").innerHTML = html;
          mountBoardOverview();
          anchorInit();
        },
        stubStatus: function () { var st = stubSt(); return { fails: st.fails, inflight: !!st.load }; },
        buildTopicHtml: ${buildTopicHtml.toString()},
        viewportState: function () {
          return {
            free: window.WsBoardAnchor.free(),
            ready: window.WsBoardScroll.ready(),
            state: window.WsBoardScroll.state(),
            scrollTop: $("bcol").scrollTop,
          };
        },
      };
    })();`,
  ].join('\n');
}

async function waitFrames(page, n = 4) {
  await page.evaluate(count => new Promise(resolve => {
    let left = count;
    (function step() { if (--left <= 0) resolve(); else requestAnimationFrame(step); })();
  }), n);
}

async function openHarness(browser, viewport = { width: 2560, height: 960 }, opts = {}) {
  const ctx = await browser.newContext({ viewport, reducedMotion: 'reduce' });
  const page = await ctx.newPage();
  applyDefaultTimeouts(page);
  const errors = [];
  page.on('pageerror', e => errors.push(String(e)));
  const topicCount = opts.topicCount || 24;
  await page.setContent(buildFixtureHtml(topicCount, opts.fixture), { waitUntil: 'domcontentloaded' });
  if (opts.stubHold) await page.evaluate(() => { window.__stubHold = true; });
  if (opts.stubFail) await page.evaluate(() => { window.__stubFail = true; });
  if (opts.phaseAssert) await page.evaluate(mode => { window.wsLayoutPhaseAssert = mode; }, opts.phaseAssert);
  await page.addScriptTag({ content: buildBootstrapScript(topicCount) });
  await waitFrames(page, 6);
  assert.deepEqual(errors, [], 'bootstrap errors');
  return { ctx, page, errors };
}

test('Overview translucent overlay regressions (4 required invariants and opening alignment)', { skip: !PLAYWRIGHT_MODULE }, async (t) => {
  const browser = await chromium.launch({ headless: true });
  t.after(async () => { await browser.close(); });

  await t.test('Quick Look retains hand placement and fetched closed pages across live updates', async () => {
    const { ctx, page, errors } = await openHarness(browser);
    try {
      await page.evaluate(() => window.__dropTopic());
      const before = await page.evaluate(() => JSON.parse(window.__saved['ws.dashboard.cards.ov-overlay-test']).topics);
      assert.ok(before.some(r => r.n === 'topic-5' && r.a));
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-card[data-ov-topic="topic-5"]', { state: 'attached' });
      await page.evaluate(() => {
        document.querySelector('.d-ov-card[data-ov-topic="topic-5"]').dispatchEvent(new PointerEvent('pointermove', { bubbles: true }));
      });
      await page.waitForFunction(() => window.WsOverview.previewNode()?.dataset.topic === 'topic-5');
      await page.evaluate(() => {
        window.__html = Array.from({ length: 24 }, (_, i) => window.__testApi.buildTopicHtml(i + 1, { stub: i === 22, rev: i === 9 ? 'other' : undefined })).join('');
        window.__testApi.swapBoard('moved-update', window.__html);
      });
      await waitFrames(page);
      const after = await page.evaluate(() => ({
        topics: JSON.parse(window.__saved['ws.dashboard.cards.ov-overlay-test']).topics,
        order: [...document.querySelector('#r-board').children].map(n => n.dataset.topic || n.dataset.overviewTargetTopic),
      }));
      assert.deepEqual(after.topics, before);
      assert.ok(after.order.indexOf('topic-8') < after.order.indexOf('topic-5'));
      assert.ok(after.order.indexOf('topic-5') < after.order.indexOf('topic-9'));
      await page.evaluate(() => {
        window.WsOverview.toggle();
        window.__more = '<button class="closed-more" data-closed-next="24" data-closed-more="10"></button>';
        window.__testApi.swapBoard('more', window.__html + window.__more);
        const p = document.createElement('div'); p.className = 'closed-page';
        p.innerHTML = window.__testApi.buildTopicHtml(25).replace('class="topic"', 'class="topic closed"') + window.__more;
        document.querySelector('#r-board > .closed-more').replaceWith(p);
        window.WsOverview.toggle();
      });
      await page.waitForSelector('.d-ov-card[data-ov-topic="topic-25"]', { state: 'attached' });
      await page.evaluate(() => {
        document.querySelector('.d-ov-card[data-ov-topic="topic-25"]').dispatchEvent(new PointerEvent('pointermove', { bubbles: true }));
      });
      await page.waitForFunction(() => window.WsOverview.previewNode()?.dataset.topic === 'topic-25');
      await page.evaluate(() => {
        window.__ph = window.WsOverview.placeholderNode(); window.__preview = window.WsOverview.previewNode();
        window.__testApi.swapBoard('older-update', window.__html.replace('other', 'other2') + window.__more);
      });
      await waitFrames(page);
      assert.equal(await page.evaluate(() => window.__ph.isConnected && window.__ph.closest('.closed-page') !== null && window.WsOverview.previewNode() === window.__preview), true);
      await page.evaluate(() => document.querySelector('.d-ov-card[data-ov-topic="topic-6"]').dispatchEvent(new PointerEvent('pointermove', { bubbles: true })));
      await page.waitForFunction(() => window.WsOverview.previewNode()?.dataset.topic === 'topic-6');
      await page.evaluate(() => {
        window.__ph = window.WsOverview.placeholderNode(); window.__preview = window.WsOverview.previewNode();
        const order = [2, 1, 3, 4, 5, ...Array.from({ length: 18 }, (_, i) => i + 7)];
        window.__testApi.swapBoard('removed', order.map(i => window.__testApi.buildTopicHtml(i, { stub: i === 23 })).join(''));
      });
      await page.waitForFunction(() => document.querySelector('.d-ov-card[data-ov-topic]')?.dataset.ovTopic === 'topic-2');
      assert.equal(await page.evaluate(() => {
        const ov = window.WsOverview, visible = window.WsBoardAnchor.captureOrder();
        return ov.holding() && ov.previewNode() === window.__preview && ov.placeholderNode() === window.__ph &&
          window.__ph.isConnected && window.__preview.isConnected && visible.size === 1 &&
          visible.get('topic-6') === window.__preview;
      }), true, 'only the original Quick Look stays viewed while summary tiles reorder');
      await page.keyboard.press('Escape');
      await page.waitForFunction(() => !window.WsOverview.holding() && !window.__ph.isConnected && !window.__preview.isConnected);
      assert.equal(await page.locator('section[data-topic="topic-6"], [data-overview-target-topic="topic-6"]').count(), 0);
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('Opening centers the main viewport centerline topic independently, including edge clamping', async () => {
    for (const width of [1280, 2560]) {
      const { ctx, page, errors } = await openHarness(browser, { width, height: 960 });
      try {
        for (const position of ['middle', 'top', 'bottom']) {
          await page.evaluate(position => {
            const col = document.getElementById('bcol');
            col.scrollTop = position === 'top' ? 0 : position === 'bottom' ? col.scrollHeight : 2400;
          }, position);
          await waitFrames(page, 6);
          const before = await page.evaluate(() => {
            const col = document.getElementById('bcol');
            const mid = col.getBoundingClientRect().top + col.clientTop + col.clientHeight / 2;
            const topics = [...document.querySelectorAll('#r-board > section.topic')];
            const target = topics.find(n => n.getBoundingClientRect().bottom > mid) || topics.at(-1);
            // Selection deliberately disagrees: opening must follow viewport geometry.
            window.WsBoardAnchor.select(topics[0], { still: true });
            return { id: target.dataset.topic, top: col.scrollTop };
          });
          await page.evaluate(() => window.WsOverview.toggle());
          await page.waitForSelector('.d-ov-scroll', { state: 'visible' });
          await waitFrames(page, 3);
          const after = await page.evaluate(id => {
            const sc = document.querySelector('.d-ov-scroll'), sr = sc.getBoundingClientRect();
            const card = document.querySelector('.d-ov-card[data-ov-topic="' + id + '"]'), cr = card.getBoundingClientRect();
            const ideal = sc.scrollTop + (cr.top + cr.bottom - sr.top - sr.bottom) / 2;
            return { top: document.getElementById('bcol').scrollTop, scroll: sc.scrollTop,
              desired: Math.max(0, Math.min(sc.scrollHeight - sc.clientHeight, ideal)),
              focused: document.activeElement?.dataset.ovTopic,
              overflow: getComputedStyle(sc).overflowY };
          }, before.id);
          assert.equal(after.top, before.top, width + '/' + position + ': main viewport stays fixed');
          assert.equal(after.focused, before.id, width + '/' + position + ': centerline overrides selected topic');
          assert.ok(Math.abs(after.scroll - after.desired) <= 1, width + '/' + position + ': centered or clamped ' + JSON.stringify(after));
          assert.equal(after.overflow, 'auto');
          await page.keyboard.press('Escape');
          await waitFrames(page, 3);
        }
        assert.deepEqual(errors, []);
      } finally { await ctx.close(); }
    }
  });

  await t.test('Terminal stub failure clears Quick Look loading and aria-busy without moving the board', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2560, height: 960 }, { stubHold: true, stubFail: true });
    try {
      await page.evaluate(() => window.WsBoardAnchor.select(document.getElementById('topic-6'), { smooth: false }));
      await waitFrames(page, 6);
      const top = await page.evaluate(() => document.getElementById('bcol').scrollTop);
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-card[data-ov-topic="topic-23"]', { state: 'attached' });
      await page.evaluate(() => {
        document.querySelector('.d-ov-card[data-ov-topic="topic-23"]').dispatchEvent(new PointerEvent('pointermove', { bubbles: true }));
      });
      await page.waitForFunction(() => window.WsOverview.previewNode()?.dataset.topic === 'topic-23');
      for (let attempt = 1; attempt <= 4; attempt++) {
        await page.waitForFunction(() => window.__stubGate.resolvers.length > 0);
        assert.equal(await page.locator('.overview-preview-stage').getAttribute('aria-busy'), 'true');
        // Observe the shared request at settlement. A later frame may
        // already have started another retry for the wanted stub.
        const { fetches, status, state } = await page.evaluate(async () => {
          const request = window.__testApi.loadStubs();
          window.__stubGate.resolvers.shift()();
          await request;
          return {
            fetches: window.__stubGate.fetches.length,
            status: window.__testApi.stubStatus(),
            state: {
              loading: !document.querySelector('.d-ov-loading').hidden,
              busy: document.querySelector('.overview-preview-stage').getAttribute('aria-busy'),
              top: document.getElementById('bcol').scrollTop,
            },
          };
        });
        assert.equal(fetches, attempt);
        assert.deepEqual(status, { fails: attempt, inflight: false });
        assert.deepEqual(state, { loading: attempt < 4, busy: attempt < 4 ? 'true' : null, top });
        if (attempt < 4) await page.evaluate(() => { window.__testApi.loadStubs(); });
      }
      assert.equal(await page.evaluate(() => window.__stubGate.fetches.length), 4);
      assert.equal(await page.evaluate(() => window.WsOverview.previewNode().hasAttribute('data-wb-stub')), true);
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('Session A terminal rejection cannot clear Session B pending Quick Look loading', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2560, height: 960 }, { stubHold: true, stubFail: true });
    try {
      for (let attempt = 1; attempt <= 3; attempt++) {
        await page.waitForFunction(() => window.__stubGate.resolvers.length > 0);
        await page.evaluate(() => window.__stubGate.resolvers.shift()());
        await page.waitForFunction(n => window.__testApi.stubStatus().fails === n, attempt);
        await page.evaluate(() => { window.__testApi.loadStubs(); });
      }
      await page.waitForFunction(() => window.__stubGate.resolvers.length > 0);
      await page.evaluate(() => {
        window.__oldFailure = window.__stubGate.resolvers.shift();
        window.__oldRequest = window.__testApi.loadStubs();
        const html = Array.from({ length: 24 }, (_, i) => window.__testApi.buildTopicHtml(i + 1, { stub: i === 22 })).join('');
        window.__stubFail = false;
        window.__testApi.swapSession(html);
        window.WsBoardAnchor.select(document.getElementById('topic-6'), { smooth: false });
      });
      await waitFrames(page, 6);
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-card[data-ov-topic="topic-23"]', { state: 'attached' });
      await page.evaluate(() => {
        document.querySelector('.d-ov-card[data-ov-topic="topic-23"]').dispatchEvent(new PointerEvent('pointermove', { bubbles: true }));
      });
      await page.waitForFunction(() => window.WsOverview.previewNode()?.dataset.topic === 'topic-23' && window.__testApi.stubStatus().inflight);
      await waitFrames(page, 6);
      const top = await page.evaluate(() => document.getElementById('bcol').scrollTop);
      await page.evaluate(async () => { window.__oldFailure(); await window.__oldRequest; });
      const state = await page.evaluate(() => ({
        ...window.__testApi.stubStatus(), loading: !document.querySelector('.d-ov-loading').hidden,
        busy: document.querySelector('.overview-preview-stage').getAttribute('aria-busy'),
        top: document.getElementById('bcol').scrollTop,
      }));
      assert.deepEqual(state, { fails: 0, inflight: true, loading: true, busy: 'true', top });
      await page.waitForFunction(() => window.__stubGate.resolvers.length > 0);
      await page.evaluate(() => window.__stubGate.resolvers.shift()());
      await page.waitForFunction(() => {
        const n = window.WsOverview.previewNode();
        return n && !n.hasAttribute('data-wb-stub') && !n.hasAttribute('data-wb-virtual') && !!n.querySelector('.tb-copy');
      });
      assert.equal(await page.locator('.overview-preview-stage').getAttribute('aria-busy'), null);
      assert.equal(await page.locator('.d-ov-loading').isHidden(), true);
      assert.equal(await page.evaluate(() => document.getElementById('bcol').scrollTop), top);
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('1. Open -> scroll overlay up/down -> dismiss (Esc & backdrop click): 0px #bcol.scrollTop delta and BoardViewport never SUSPENDED', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 1280, height: 900 });
    t.after(async () => { await ctx.close(); });

    // Scroll #bcol to a mid-board position and record baseline.
    await page.evaluate(() => {
      window.WsBoardAnchor.select(document.getElementById('topic-8'), { smooth: false });
    });
    await waitFrames(page, 6);
    const before = await page.evaluate(() => {
      const seenNotReady = [];
      window.__ovProbe = setInterval(() => { if (!window.WsBoardViewport.ready()) seenNotReady.push(window.WsBoardScroll.state()); }, 16);
      window.__ovSeen = seenNotReady;
      return {
        scrollTop: document.getElementById('bcol').scrollTop,
        free: window.WsBoardAnchor.free(),
        ready: window.WsBoardViewport.ready(),
      };
    });
    assert.ok(before.scrollTop > 200, 'mid-board scrollTop established');
    assert.equal(before.free, true);
    assert.equal(before.ready, true);

    // Open Overview, scroll .d-ov-scroll down and up, dismiss via Escape.
    await page.evaluate(() => { window.WsOverview.toggle(); });
    await page.waitForSelector('.d-ov-layer .d-ov-scroll', { state: 'visible' });
    await page.waitForSelector('.d-ov-card[data-ov-topic="topic-8"]', { state: 'attached' });
    await waitFrames(page, 2);
    await page.evaluate(() => {
      const sc = document.querySelector('.d-ov-scroll');
      sc.scrollTop = sc.scrollHeight;
    });
    await waitFrames(page, 3);
    const midOv = await page.evaluate(() => ({
      ovScrollTop: document.querySelector('.d-ov-scroll').scrollTop,
      bcolScrollTop: document.getElementById('bcol').scrollTop,
      free: window.WsBoardAnchor.free(),
      ready: window.WsBoardViewport.ready(),
    }));
    assert.ok(midOv.ovScrollTop > 0, 'overlay scrolled independently');
    assert.equal(midOv.bcolScrollTop, before.scrollTop, '#bcol.scrollTop untouched while scrolling overlay');
    assert.equal(midOv.free, true, 'BoardViewport stays in READY(free) while Overview is open');
    assert.equal(midOv.ready, true);

    await page.keyboard.press('Escape');
    await page.waitForFunction(() => !document.documentElement.hasAttribute('data-overview'));
    await waitFrames(page, 4);
    const afterEsc = await page.evaluate(() => document.getElementById('bcol').scrollTop);
    assert.equal(afterEsc, before.scrollTop, 'Esc dismiss leaves #bcol.scrollTop delta 0px');

    // Open again, scroll overlay, dismiss via backdrop scrim click.
    await page.evaluate(() => { window.WsOverview.toggle(); });
    await page.waitForSelector('.d-ov-scrim', { state: 'visible' });
    await page.evaluate(() => { document.querySelector('.d-ov-scroll').scrollTop = 250; });
    await waitFrames(page, 2);
    const hitClass = await page.evaluate(() => document.elementFromPoint(40, 200)?.className || '');
    assert.equal(hitClass, 'd-ov-scrim', 'backdrop click target must hit .d-ov-scrim');
    await page.mouse.click(40, 200); // scrim over #rail outside .d-ov-panel and .board-toolbar
    await page.waitForFunction(() => !document.documentElement.hasAttribute('data-overview'));
    await waitFrames(page, 4);

    const afterScrim = await page.evaluate(() => {
      clearInterval(window.__ovProbe);
      return {
        scrollTop: document.getElementById('bcol').scrollTop,
        suspendedSeen: window.__ovSeen.length > 0,
        free: window.WsBoardAnchor.free(),
        ready: window.WsBoardViewport.ready(),
      };
    });
    assert.equal(afterScrim.scrollTop, before.scrollTop, 'backdrop click dismiss leaves #bcol.scrollTop delta 0px');
    assert.equal(afterScrim.suspendedSeen, false, 'BoardViewport never entered SUSPENDED');
    assert.equal(afterScrim.free, true);
    assert.equal(afterScrim.ready, true);
    assert.deepEqual(errors, []);
  });

  await t.test('2. Clicking a far-off virtualized topic summary card closes overlay and commits cleanly with zero blank gap or bounce', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 1280, height: 900 });
    t.after(async () => { await ctx.close(); });

    const preVirtual = await page.evaluate(() => document.getElementById('topic-20').hasAttribute('data-wb-offwindow'));
    assert.equal(preVirtual, true, 'topic-20 starts off-window');

    await page.evaluate(() => { window.WsOverview.toggle(); });
    await page.waitForSelector('.d-ov-card[data-ov-topic="topic-20"]', { state: 'attached' });
    await page.evaluate(() => {
      document.querySelector('.d-ov-card[data-ov-topic="topic-20"]').scrollIntoView({ block: 'center' });
    });
    await page.locator('.d-ov-card[data-ov-topic="topic-20"]').click();
    await page.waitForFunction(() => !document.documentElement.hasAttribute('data-overview'));
    await waitFrames(page, 6);

    const landed = await page.evaluate(() => {
      const col = document.getElementById('bcol');
      const t20 = document.getElementById('topic-20');
      const cr = col.getBoundingClientRect();
      const tr = t20.getBoundingClientRect();
      return {
        current: document.querySelector('section.topic[data-current]')?.getAttribute('data-topic'),
        offwindow: t20.hasAttribute('data-wb-offwindow'),
        virtual: t20.hasAttribute('data-wb-virtual'),
        visibleInCol: tr.height > 100 && tr.bottom > cr.top && tr.top < cr.bottom,
        scrollTop: col.scrollTop,
      };
    });
    await waitFrames(page, 10);
    const settledScrollTop = await page.evaluate(() => document.getElementById('bcol').scrollTop);

    assert.equal(landed.current, 'topic-20');
    assert.equal(landed.offwindow, false, 'target topic mounted in viewport');
    assert.equal(landed.virtual, false, 'target topic hydrated');
    assert.equal(landed.visibleInCol, true, 'target topic visible with zero blank gap');
    assert.ok(Math.abs(settledScrollTop - landed.scrollTop) <= 1, `no post-land bounce (${landed.scrollTop} vs ${settledScrollTop})`);
    assert.deepEqual(errors, []);
  });

  await t.test('3. 4-col Quick Look on on-screen & off-screen data-wb-stub cards: height-locked placeholder, live disclosure, reading-line preservation, and clean restore/reset', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2560, height: 960 }, { stubHold: true });
    t.after(async () => { await ctx.close(); });

    // Anchor on topic-6 so topic-5 is above reading card and topic-23 is an off-window data-wb-stub.
    await page.evaluate(() => {
      window.WsBoardAnchor.select(document.getElementById('topic-6'), { smooth: false });
    });
    await waitFrames(page, 6);
    const base = await page.evaluate(() => {
      const col = document.getElementById('bcol');
      const t5 = document.getElementById('topic-5');
      const t6 = document.getElementById('topic-6');
      const wi = window.WsBoardAnchor.windowInfo();
      return {
        scrollTop: col.scrollTop,
        t5Top: t5.style.top,
        t5CachedH: wi.heightOf(t5),
        t6RectTop: t6.getBoundingClientRect().top,
      };
    });

    // Open Overview -> switch Quick Look to mounted topic-5 (above reading card topic-6).
    await page.evaluate(() => { window.WsOverview.toggle(); });
    await page.waitForSelector('.d-ov-card[data-ov-topic="topic-5"]', { state: 'visible' });
    await page.evaluate(() => { document.querySelector('.d-ov-card[data-ov-topic="topic-5"]').scrollIntoView({ block: 'center' }); });
    const box5 = await page.locator('.d-ov-card[data-ov-topic="topic-5"]').boundingBox();
    await page.mouse.move(box5.x + 40, box5.y + 15);
    await page.waitForFunction(() => window.WsOverview.previewNode()?.getAttribute('data-topic') === 'topic-5');
    await waitFrames(page, 4);

    // Placeholder holds exact locked height and prefix-sum top with 0px #bcol shift.
    const phCheck = await page.evaluate(() => {
      const ph = document.querySelector('#r-board .overview-placeholder[data-overview-target-topic="topic-5"]');
      const wi = window.WsBoardAnchor.windowInfo();
      return {
        inert: ph ? ph.inert : false,
        ariaHidden: ph ? ph.getAttribute('aria-hidden') : null,
        styleTop: ph ? ph.style.top : null,
        cachedH: ph ? wi.heightOf(ph) : 0,
        scrollTop: document.getElementById('bcol').scrollTop,
      };
    });
    assert.equal(phCheck.inert, true);
    assert.equal(phCheck.ariaHidden, 'true');
    assert.equal(phCheck.styleTop, base.t5Top, 'BoardViewportDOM keeps exact placeholder style.top');
    assert.equal(phCheck.cachedH, base.t5CachedH, 'placeholder locks exact cached height');
    assert.equal(phCheck.scrollTop, base.scrollTop, '0px #bcol shift when opening Quick Look');

    // Expand <details> inside Quick Look live topic-5 -> #bcol does NOT shift while previewed (skipsMeasure/RO isolation).
    await page.locator('.overview-preview-stage section.topic[data-topic="topic-5"] summary.ov-deep-sum').click();
    await waitFrames(page, 4);
    const duringExpand = await page.evaluate(() => ({
      open: document.querySelector('.overview-preview-stage section.topic[data-topic="topic-5"] details.ov-deep').open,
      scrollTop: document.getElementById('bcol').scrollTop,
    }));
    assert.equal(duringExpand.open, true, 'live disclosure interaction works inside Quick Look');
    assert.equal(duringExpand.scrollTop, base.scrollTop, 'preview-time height mutation isolated from #bcol while hosted in #bgal');

    // Switch Quick Look to off-screen data-wb-stub topic-23: topic-5 returns to #bcol and re-measures,
    // compensating topic-6's reading line within 0.5px, while stub topic-23 hydrates asynchronously in preview stage.
    await page.evaluate(() => {
      document.querySelector('.d-ov-card[data-ov-topic="topic-23"]').scrollIntoView({ block: 'center' });
    });
    const box23 = await page.locator('.d-ov-card[data-ov-topic="topic-23"]').boundingBox();
    await page.mouse.move(box23.x + 40, box23.y + 15);
    await page.waitForFunction(() => window.WsOverview.previewNode()?.getAttribute('data-topic') === 'topic-23');
    await waitFrames(page, 6);

    const stubPending = await page.evaluate(() => ({
      loadingVisible: !document.querySelector('.overview-preview-stage .d-ov-loading').hidden,
      stillStub: document.querySelector('.overview-preview-stage > section.topic[data-topic="topic-23"]').hasAttribute('data-wb-stub'),
      t6RectTop: document.getElementById('topic-6').getBoundingClientRect().top,
      t5Height: document.getElementById('topic-5').getBoundingClientRect().height,
      t5BackInBoard: !!document.querySelector('#r-board > section.topic[data-topic="topic-5"]'),
    }));
    assert.equal(stubPending.t5BackInBoard, true, 'topic-5 restored cleanly to #bcol on target switch');
    assert.ok(stubPending.t5Height > base.t5CachedH + 20, `topic-5 grew after live disclosure (${stubPending.t5Height} vs ${base.t5CachedH})`);
    assert.ok(Math.abs(stubPending.t6RectTop - base.t6RectTop) <= 0.5, `reading card topic-6 preserved within 0.5px after topic-5 grew (${stubPending.t6RectTop} vs ${base.t6RectTop})`);
    assert.equal(stubPending.loadingVisible, true, 'async off-window stub shows loading state until fetch lands');

    // Release stub fetch -> topic-23 hydrates cleanly inside .overview-preview-stage without .gal-pbody wrapping.
    const scrollBeforeHydrate = await page.evaluate(() => document.getElementById('bcol').scrollTop);
    await page.evaluate(() => {
      window.__stubHold = false;
      while (window.__stubGate.resolvers.length) window.__stubGate.resolvers.shift()();
    });
    await page.waitForFunction(() => {
      const n = document.querySelector('.overview-preview-stage > section.topic[data-topic="topic-23"]');
      return n && !n.hasAttribute('data-wb-stub') && !n.hasAttribute('data-wb-virtual') && !!n.querySelector('.tb-copy');
    });
    await waitFrames(page, 4);

    const stubHydrated = await page.evaluate(() => {
      const n = document.querySelector('.overview-preview-stage > section.topic[data-topic="topic-23"]');
      return {
        text: n.querySelector('.tb-copy').textContent,
        hasGalPbody: !!n.querySelector('.gal-pbody'),
        loadingHidden: document.querySelector('.overview-preview-stage .d-ov-loading').hidden,
        scrollTop: document.getElementById('bcol').scrollTop,
      };
    });
    assert.equal(stubHydrated.text, 'Hydrated async stub body!');
    assert.equal(stubHydrated.hasGalPbody, false, 'Quick Look stub hydration must not wrap in docked .gal-pbody');
    assert.equal(stubHydrated.loadingHidden, true);
    assert.equal(stubHydrated.scrollTop, scrollBeforeHydrate, 'async stub hydration inside Quick Look leaves #bcol.scrollTop untouched');

    // Session-swap reset while Quick Look is active restores live card cleanly with zero orphaned placeholders.
    await page.evaluate(() => { window.__testApi.resetOverview(); });
    await waitFrames(page, 3);
    const afterReset = await page.evaluate(() => ({
      active: window.WsOverview.active(),
      layers: document.querySelectorAll('.d-ov-layer').length,
      placeholders: document.querySelectorAll('.overview-placeholder').length,
      liveAttrs: document.querySelectorAll('[data-overview-live]').length,
      t23InBoard: !!document.querySelector('#r-board section.topic[data-topic="topic-23"]'),
    }));
    assert.deepEqual(afterReset, { active: false, layers: 0, placeholders: 0, liveAttrs: 0, t23InBoard: true });
    assert.deepEqual(errors, []);
  });

  await t.test('4. Live board update while Overview is open refreshes summary cards & Quick Look without freezing #bcol, preserving reading reference', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2560, height: 960 });
    t.after(async () => { await ctx.close(); });

    await page.evaluate(() => {
      window.WsBoardAnchor.select(document.getElementById('topic-6'), { smooth: false });
    });
    await waitFrames(page, 6);
    await page.evaluate(() => { window.WsOverview.toggle(); });
    await page.waitForSelector('.d-ov-card[data-ov-topic="topic-6"]', { state: 'attached' });
    await page.evaluate(() => document.querySelector('.d-ov-card[data-ov-topic="topic-6"]').dispatchEvent(new PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' })));
    await page.waitForFunction(() => window.WsOverview.previewNode()?.getAttribute('data-topic') === 'topic-6');
    await waitFrames(page, 4);

    const before = await page.evaluate(() => ({
      scrollTop: document.getElementById('bcol').scrollTop,
      phTop: document.querySelector('#r-board .overview-placeholder[data-overview-target-topic="topic-6"]').getBoundingClientRect().top,
    }));

    // (a) Live board update BELOW reading line (topic-10 grows) + active Quick Look (topic-6 updates): 0px scrollTop delta.
    await page.evaluate(() => {
      const html = Array.from({ length: 24 }, (_, idx) => {
        const i = idx + 1;
        return window.__testApi.buildTopicHtml(i, {
          rev: i === 6 ? 'rev-6-v2' : i === 10 ? 'rev-10-v2' : `rev-${i}`,
          title: i === 10 ? 'Topic 10 — Live Updated Title' : undefined,
          recap: i === 10 ? 'Updated recap from live SSE!' : undefined,
          copy: i === 6 ? 'Quick Look live patched body!' : undefined,
          bodyHeight: i === 10 ? 520 : 260,
          stub: i === 23,
        });
      }).join('\n');
      window.__testApi.swapBoard('h-below', html);
    });
    await waitFrames(page, 6);

    const afterBelow = await page.evaluate(() => ({
      ov10Title: document.querySelector('.d-ov-card[data-ov-topic="topic-10"] .d-ov-title')?.textContent,
      ov10Recap: document.querySelector('.d-ov-card[data-ov-topic="topic-10"] .d-ov-recap')?.textContent,
      t10LiveRev: document.getElementById('topic-10')?.getAttribute('data-th'),
      ql6Body: document.querySelector('.overview-preview-stage > section.topic[data-topic="topic-6"] .tb-copy')?.textContent,
      scrollTop: document.getElementById('bcol').scrollTop,
    }));
    assert.equal(afterBelow.ov10Title, 'Topic 10 — Live Updated Title', 'overlay summary card title refreshed live');
    assert.equal(afterBelow.ov10Recap, 'Updated recap from live SSE!', 'overlay summary card recap refreshed live');
    assert.equal(afterBelow.t10LiveRev, 'rev-10-v2', '#bcol updated live without freeze');
    assert.equal(afterBelow.ql6Body, 'Quick Look live patched body!', 'Quick Look preview topic updated live');
    assert.equal(afterBelow.scrollTop, before.scrollTop, '0px #bcol.scrollTop delta when updates land below reading line');

    // (b) Live board update ABOVE reading line (topic-4 grows by +200px): reading reference preserved within 0.5px.
    await page.evaluate(() => {
      const html = Array.from({ length: 24 }, (_, idx) => {
        const i = idx + 1;
        return window.__testApi.buildTopicHtml(i, {
          rev: i === 4 ? 'rev-4-v2' : i === 6 ? 'rev-6-v2' : i === 10 ? 'rev-10-v2' : `rev-${i}`,
          title: i === 10 ? 'Topic 10 — Live Updated Title' : undefined,
          recap: i === 10 ? 'Updated recap from live SSE!' : undefined,
          copy: i === 6 ? 'Quick Look live patched body!' : undefined,
          bodyHeight: i === 4 ? 460 : i === 10 ? 520 : 260,
          stub: i === 23,
        });
      }).join('\n');
      window.__testApi.swapBoard('h-above', html);
    });
    await waitFrames(page, 6);

    const afterAbove = await page.evaluate(() => ({
      phTop: document.querySelector('#r-board .overview-placeholder[data-overview-target-topic="topic-6"]').getBoundingClientRect().top,
      scrollTop: document.getElementById('bcol').scrollTop,
    }));
    assert.ok(afterAbove.scrollTop > before.scrollTop + 100, 'scrollTop compensated for growth above reading line');
    assert.ok(Math.abs(afterAbove.phTop - before.phTop) <= 0.5, `reading reference preserved within 0.5px (${afterAbove.phTop} vs ${before.phTop})`);
    assert.deepEqual(errors, []);
  });

  await t.test('Phase 1 step 2: 100+ topic Overview keeps virtualized rows and connected DOM within budget with independent scroll, focus, separator, and offscreen navigation', async () => {
    const topicCount = 128;
    const { ctx, page, errors } = await openHarness(browser, { width: 2400, height: 940 }, { topicCount });
    try {
      await page.evaluate(n => {
        const topics = [...document.querySelectorAll('#r-board > section.topic')];
        topics.slice(n - 8).forEach(sec => { sec.classList.add('closed'); sec.setAttribute('data-state', 'closed'); });
      }, topicCount);
      await waitFrames(page, 2);
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-scroll', { state: 'visible' });
      await page.waitForSelector('.d-ov-card', { state: 'attached' });
      await waitFrames(page, 4);

      const initial = await page.evaluate(() => {
        const sc = document.querySelector('.d-ov-scroll');
        const rows = [...document.querySelectorAll('.d-ov-row')];
        return {
          rowCount: rows.length,
          connected: document.querySelectorAll('*').length,
          ovScrollTop: sc.scrollTop,
          bcolTop: document.getElementById('bcol').scrollTop,
        };
      });
      assert.ok(initial.rowCount > 0 && initial.rowCount <= 33, `bounded initial rows (${initial.rowCount})`);
      assert.ok(initial.rowCount < topicCount, 'virtualized window renders fewer rows than topics');
      assert.ok(initial.connected <= ceilings.connectedPeak, `connected DOM ${initial.connected} within ${ceilings.connectedPeak}`);

      await page.evaluate(() => {
        const sc = document.querySelector('.d-ov-scroll');
        sc.scrollTop = Math.floor(sc.scrollHeight * 0.5);
      });
      await waitFrames(page, 4);
      const mid = await page.evaluate(() => ({
        ovScrollTop: document.querySelector('.d-ov-scroll').scrollTop,
        bcolTop: document.getElementById('bcol').scrollTop,
        rowCount: document.querySelectorAll('.d-ov-row').length,
        connected: document.querySelectorAll('*').length,
        topics: [...document.querySelectorAll('.d-ov-card')].map(c => c.dataset.ovTopic),
      }));
      assert.ok(mid.ovScrollTop > 0, 'overlay scroll moved independently');
      assert.equal(mid.bcolTop, initial.bcolTop, '#bcol.scrollTop untouched by overlay scroll');
      assert.ok(mid.rowCount > 0 && mid.rowCount <= 33, `bounded rows after scroll (${mid.rowCount})`);
      assert.ok(mid.connected <= ceilings.connectedPeak, `connected DOM ${mid.connected} within ${ceilings.connectedPeak}`);
      assert.ok(mid.topics.length > 0, 'scrolled window rendered cards');

      const focused = await page.evaluate(() => {
        const active = document.activeElement;
        const card = active && active.classList && active.classList.contains('d-ov-card') ? active : document.querySelector('.d-ov-card[tabindex="0"]');
        if (card && document.activeElement !== card) card.focus();
        return { topic: card?.dataset.ovTopic || null };
      });
      assert.ok(focused.topic, 'roving card focus established');
      await page.evaluate(() => { document.querySelector('.d-ov-scroll').scrollTop = 0; });
      await waitFrames(page, 4);
      const keptFocus = await page.evaluate(topic => {
        const active = document.activeElement;
        const card = document.querySelector('.d-ov-card[data-ov-topic="' + topic + '"]');
        return {
          activeTopic: active?.dataset?.ovTopic || null,
          connected: !!card && card.isConnected,
          rowCount: document.querySelectorAll('.d-ov-row').length,
        };
      }, focused.topic);
      assert.equal(keptFocus.activeTopic, focused.topic, 'focused card survives scroll out of window');
      assert.equal(keptFocus.connected, true, 'focused off-window card stays mounted as extra row');
      assert.ok(keptFocus.rowCount <= 33, `bounded rows with focused extra row (${keptFocus.rowCount})`);

      await page.evaluate(() => {
        const sc = document.querySelector('.d-ov-scroll');
        sc.scrollTop = sc.scrollHeight;
      });
      await waitFrames(page, 4);
      const bottom = await page.evaluate(n => {
        const seps = [...document.querySelectorAll('.d-ov-closed-sep')];
        const sep = seps[0] || null;
        const cards = [...document.querySelectorAll('.d-ov-card')];
        let sepBeforeClosed = false;
        if (sep) {
          const next = sep.nextElementSibling;
          const nextCard = next && (next.classList.contains('d-ov-card') ? next : next.querySelector('.d-ov-card'));
          sepBeforeClosed = !!(nextCard && nextCard.classList.contains('d-ov-closed'));
        }
        return {
          sepCount: seps.length,
          sepRole: sep ? sep.getAttribute('role') : null,
          sepBeforeClosed,
          closed: cards.filter(c => c.classList.contains('d-ov-closed')).map(c => c.dataset.ovTopic),
          rowCount: cards.length,
          connected: document.querySelectorAll('*').length,
          lastClosed: 'topic-' + n,
        };
      }, topicCount);
      assert.equal(bottom.sepCount, 1, 'single boundary separator rendered');
      assert.equal(bottom.sepRole, 'separator');
      assert.equal(bottom.sepBeforeClosed, true, 'separator precedes trailing closed block');
      assert.ok(bottom.closed.includes(bottom.lastClosed), 'trailing closed topics rendered after separator');
      assert.ok(bottom.rowCount <= 33, `bounded rows at bottom (${bottom.rowCount})`);
      assert.ok(bottom.connected <= ceilings.connectedPeak, `connected DOM ${bottom.connected} within ${ceilings.connectedPeak}`);

      const navTopic = await page.evaluate(() => {
        const card = [...document.querySelectorAll('.d-ov-card:not(.d-ov-closed)')]
          .find(c => Number(c.dataset.ovTopic.replace('topic-', '')) > 50);
        window.__navTopic = card.dataset.ovTopic;
        card.scrollIntoView({ block: 'center' });
        return card.dataset.ovTopic;
      });
      await waitFrames(page, 3);
      await page.locator(`.d-ov-card[data-ov-topic="${navTopic}"]`).click();
      await page.waitForFunction(() => !document.documentElement.hasAttribute('data-overview'));
      await waitFrames(page, 6);
      const landed = await page.evaluate(topic => ({
        current: document.querySelector('section.topic[data-current]')?.dataset.topic || null,
        offwindow: document.getElementById(topic)?.hasAttribute('data-wb-offwindow') || false,
        virtual: document.getElementById(topic)?.hasAttribute('data-wb-virtual') || false,
        connected: document.querySelectorAll('*').length,
      }), navTopic);
      assert.equal(landed.current, navTopic, 'clicking offscreen card navigates board to target');
      assert.equal(landed.offwindow, false, 'target topic mounted in viewport');
      assert.equal(landed.virtual, false, 'target topic hydrated');
      assert.ok(landed.connected <= ceilings.connectedPeak, `connected DOM after navigation ${landed.connected} within ${ceilings.connectedPeak}`);

      // Keyboard ArrowDown across an unmounted virtual boundary mounts, focuses,
      // reveals and previews the next key, then Enter commits the same target.
      await page.evaluate(() => { if (!window.WsOverview.active()) window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-scroll', { state: 'visible' });
      await page.waitForSelector('.d-ov-card', { state: 'attached' });
      await waitFrames(page, 4);
      assert.equal(await page.evaluate(() => window.WsCards.isFourCol()), true, 'wide layout enables Quick Look preview');
      await page.evaluate(() => { document.querySelector('.d-ov-scroll').scrollTop = 0; });
      await page.waitForFunction(() => !!document.querySelector('.d-ov-card[data-ov-topic="topic-1"]'));
      await waitFrames(page, 3);
      const boundary = await page.evaluate(() => {
        const cards = [...document.querySelectorAll('.d-ov-card:not(.d-ov-closed)')];
        const topics = cards.map(c => c.dataset.ovTopic).filter(Boolean)
          .sort((a, b) => Number(a.slice('topic-'.length)) - Number(b.slice('topic-'.length)));
        const last = topics[topics.length - 1];
        const next = 'topic-' + (Number(last.slice('topic-'.length)) + 1);
        const card = document.querySelector('.d-ov-card[data-ov-topic="' + last + '"]');
        card.focus({ preventScroll: true });
        return { last, next,
          active: document.activeElement?.dataset.ovTopic || null,
          nextMounted: !!document.querySelector('.d-ov-card[data-ov-topic="' + next + '"]'),
          nextClosed: document.getElementById(next)?.classList.contains('closed') || false };
      });
      assert.ok(boundary.last && boundary.next, 'identified last mounted open card and its next key');
      assert.equal(boundary.active, boundary.last, 'last mounted open card focused without scrolling');
      assert.equal(boundary.nextMounted, false, `next key ${boundary.next} is unmounted before ArrowDown`);
      assert.equal(boundary.nextClosed, false, 'next key is an open topic');
      await page.keyboard.press('ArrowDown');
      await page.waitForFunction(target => {
        const active = document.activeElement;
        if (!active || !active.classList.contains('d-ov-card') || active.dataset.ovTopic !== target) return false;
        if (active.getAttribute('tabindex') !== '0') return false;
        const sc = document.querySelector('.d-ov-scroll'), sr = sc.getBoundingClientRect(), cr = active.getBoundingClientRect();
        if (!(cr.height > 0 && cr.top >= sr.top && cr.bottom <= sr.bottom)) return false;
        const preview = window.WsOverview.previewNode();
        if (!preview || preview.dataset.topic !== target) return false;
        return document.querySelectorAll('.d-ov-row').length <= 33;
      }, boundary.next);
      const crossed = await page.evaluate(target => {
        const active = document.activeElement, sc = document.querySelector('.d-ov-scroll');
        const preview = window.WsOverview.previewNode();
        const stage = preview ? preview.closest('.overview-preview-stage') : null;
        return {
          active: active?.dataset?.ovTopic || null,
          roved: [...document.querySelectorAll('.d-ov-card[tabindex="0"]')].map(c => c.dataset.ovTopic),
          preview: preview?.dataset?.topic || null,
          previewInStage: !!(stage && stage.contains(preview)),
          previewMarked: document.querySelectorAll('.d-ov-card.d-ov-previewing[data-ov-topic="' + target + '"]').length,
          scrollTop: sc.scrollTop,
          rowCount: document.querySelectorAll('.d-ov-row').length,
        };
      }, boundary.next);
      assert.equal(crossed.active, boundary.next, 'ArrowDown activates exact unmounted next card');
      assert.deepEqual(crossed.roved, [boundary.next], 'exactly one roved card at next key');
      assert.equal(crossed.preview, boundary.next, 'Quick Look preview matches next key');
      assert.equal(crossed.previewInStage, true, 'preview node moved into Quick Look stage');
      assert.equal(crossed.previewMarked, 1, 'next key card marked previewing');
      assert.ok(crossed.scrollTop > 0, 'reveal scrolled overlay to next key');
      assert.ok(crossed.rowCount <= 33, `bounded rows after keyboard reveal (${crossed.rowCount})`);
      await page.keyboard.press('Enter');
      await page.waitForFunction(() => !document.documentElement.hasAttribute('data-overview'));
      await waitFrames(page, 6);
      const keyboardLanded = await page.evaluate(topic => ({
        current: document.querySelector('section.topic[data-current]')?.dataset.topic || null,
        offwindow: document.getElementById(topic)?.hasAttribute('data-wb-offwindow') || false,
        virtual: document.getElementById(topic)?.hasAttribute('data-wb-virtual') || false,
      }), boundary.next);
      assert.equal(keyboardLanded.current, boundary.next, 'Enter commits board navigation to same target');
      assert.equal(keyboardLanded.offwindow, false, 'keyboard target mounted in viewport');
      assert.equal(keyboardLanded.virtual, false, 'keyboard target hydrated');
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('Phase 1 step 2: Overview reuses cards, context, and badges across source-presence and local updates, and preserves preview marks', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2560, height: 960 }, { topicCount: 24, stubHold: true, fixture: { stubIndices: [3] } });
    try {
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-card[data-ov-topic="topic-2"]', { state: 'attached' });
      await waitFrames(page, 4);

      await page.evaluate(() => {
        const sec = document.getElementById('topic-2');
        const hist = document.createElement('div'); hist.className = 'wb-history';
        ['Context alpha', 'Context beta', 'Context gamma'].forEach(text => {
          const entry = document.createElement('div'); entry.className = 'wb-entry';
          const recap = document.createElement('span'); recap.className = 'entry-recap'; recap.textContent = text;
          entry.appendChild(recap); hist.appendChild(entry);
        });
        sec.appendChild(hist);
        window.WsOverview.refresh();
      });
      await waitFrames(page, 4);
      const captured = await page.evaluate(() => {
        const card = document.querySelector('.d-ov-card[data-ov-topic="topic-2"]');
        const context = [...card.querySelectorAll('.d-ov-context-item')];
        const badge = card.querySelector('.d-ov-badge');
        window.__ovReuse = { card, context, badge, badgeCount: badge && badge.querySelector('.d-ov-badge-count') };
        return {
          stamp: card._stamp,
          contexts: context.map(n => n.textContent),
          contextNodes: context.length,
          badgeCount: badge?.querySelector('.d-ov-badge-count')?.textContent || null,
        };
      });
      assert.equal(captured.contextNodes, 3);
      assert.deepEqual(captured.contexts, ['Context alpha', 'Context beta', 'Context gamma']);

      await page.evaluate(() => {
        const chip = document.querySelector('#topic-2 .chip.policy');
        chip.setAttribute('data-status-count', '4');
        chip.setAttribute('aria-label', '4 asks');
        window.WsOverview.refresh();
      });
      await waitFrames(page, 4);
      const local = await page.evaluate(() => {
        const card = document.querySelector('.d-ov-card[data-ov-topic="topic-2"]');
        const refs = window.__ovReuse;
        const badge = card.querySelector('.d-ov-badge');
        return {
          sameCard: card === refs.card,
          sameBadge: badge === refs.badge,
          sameCount: badge.querySelector('.d-ov-badge-count') === refs.badgeCount,
          count: badge.querySelector('.d-ov-badge-count')?.textContent,
          aria: badge.getAttribute('aria-label'),
          sameContexts: [...card.querySelectorAll('.d-ov-context-item')].every((n, i) => n === refs.context[i]),
          stamp: card._stamp,
        };
      });
      assert.equal(local.sameCard, true, 'card node reused for local badge freshness');
      assert.equal(local.sameBadge, true, 'badge node reused');
      assert.equal(local.sameCount, true, 'badge count node reused');
      assert.equal(local.count, '4');
      assert.equal(local.aria, '4 asks');
      assert.equal(local.sameContexts, true, 'context nodes reused for local update');
      assert.equal(local.stamp, captured.stamp, 'local badge update keeps source-presence stamp');

      await page.evaluate(() => {
        const sec = document.getElementById('topic-2');
        sec.setAttribute('data-th', 'rev-2-v2');
        sec.querySelector('.wb-history .wb-entry .entry-recap').textContent = 'Context alpha updated';
        const extra = document.createElement('div'); extra.className = 'wb-entry';
        const recap = document.createElement('span'); recap.className = 'entry-recap'; recap.textContent = 'Context delta';
        extra.appendChild(recap); sec.querySelector('.wb-history').appendChild(extra);
        window.WsOverview.refresh();
      });
      await waitFrames(page, 4);
      const reused = await page.evaluate(() => {
        const card = document.querySelector('.d-ov-card[data-ov-topic="topic-2"]');
        const refs = window.__ovReuse;
        const contexts = [...card.querySelectorAll('.d-ov-context-item')];
        return {
          sameCard: card === refs.card,
          sameBadge: card.querySelector('.d-ov-badge') === refs.badge,
          sameContexts: contexts.slice(0, refs.context.length).every((n, i) => n === refs.context[i]),
          contexts: contexts.map(n => n.textContent),
          stamp: card._stamp,
        };
      });
      assert.equal(reused.sameCard, true, 'card node reused for source change');
      assert.equal(reused.sameBadge, true, 'badge node reused for source change');
      assert.equal(reused.sameContexts, true, 'context item nodes reused for source change');
      assert.deepEqual(reused.contexts, ['Context alpha updated', 'Context beta', 'Context gamma', 'Context delta']);
      assert.notEqual(reused.stamp, captured.stamp, 'source change invalidates card stamp');

      const markBefore = await page.evaluate(() => ({
        preview: window.WsOverview.previewNode()?.dataset.topic || null,
        marked: [...document.querySelectorAll('.d-ov-card.d-ov-previewing')].map(n => n.dataset.ovTopic),
        order: [...document.querySelectorAll('.d-ov-card')].map(n => n.dataset.ovTopic),
      }));
      assert.equal(markBefore.marked.length, 1);
      assert.equal(markBefore.marked[0], markBefore.preview);
      const markIdx = markBefore.order.indexOf(markBefore.preview);
      const key = markIdx < markBefore.order.length - 1 ? 'ArrowDown' : 'ArrowUp';
      await page.keyboard.press(key);
      await page.waitForFunction(prev => window.WsOverview.previewNode()?.dataset.topic !== prev, markBefore.preview);
      await waitFrames(page, 3);
      const markAfter = await page.evaluate(() => ({
        preview: window.WsOverview.previewNode()?.dataset.topic || null,
        marked: [...document.querySelectorAll('.d-ov-card.d-ov-previewing')].map(n => n.dataset.ovTopic),
      }));
      assert.equal(markAfter.marked.length, 1);
      assert.equal(markAfter.marked[0], markAfter.preview);
      assert.notEqual(markAfter.preview, markBefore.preview, 'preview moved with roving navigation');

      await page.evaluate(() => {
        document.querySelector('#topic-2 .chip.policy').setAttribute('data-status-count', '6');
        window.WsOverview.refresh();
      });
      await waitFrames(page, 4);
      const markRefreshed = await page.evaluate(() => ({
        preview: window.WsOverview.previewNode()?.dataset.topic || null,
        marked: [...document.querySelectorAll('.d-ov-card.d-ov-previewing')].map(n => n.dataset.ovTopic),
      }));
      assert.equal(markRefreshed.preview, markAfter.preview);
      assert.deepEqual(markRefreshed.marked, markAfter.marked);

      const stubBefore = await page.evaluate(() => {
        const sec = document.getElementById('topic-3');
        const card = document.querySelector('.d-ov-card[data-ov-topic="topic-3"]');
        window.__stubCard = card;
        return {
          hash: sec?.getAttribute('data-th'),
          stub: sec?.hasAttribute('data-wb-stub'),
          stamp: card?._stamp || null,
          recap: card?.querySelector('.d-ov-recap')?.textContent || null,
          contextCount: card ? card.querySelectorAll('.d-ov-context-item').length : -1,
        };
      });
      assert.equal(stubBefore.stub, true, 'fixture topic-3 starts as stub');
      assert.ok(stubBefore.hash, 'stub carries data-th hash');

      await page.evaluate(() => { window.__testApi.loadStubs(); });
      await page.waitForFunction(() => window.__stubGate.resolvers.length > 0);
      await page.evaluate(() => {
        window.__stubHold = false;
        while (window.__stubGate.resolvers.length) window.__stubGate.resolvers.shift()();
      });
      await page.waitForFunction(() => {
        const sec = document.getElementById('topic-3');
        return sec && !sec.hasAttribute('data-wb-stub') && !!sec.querySelector('.tbody');
      });
      await waitFrames(page, 4);
      await page.evaluate(() => window.WsOverview.refresh());
      await waitFrames(page, 4);
      const stubAfter = await page.evaluate(() => {
        const sec = document.getElementById('topic-3');
        const card = document.querySelector('.d-ov-card[data-ov-topic="topic-3"]');
        return {
          hash: sec?.getAttribute('data-th'),
          stub: sec?.hasAttribute('data-wb-stub'),
          sameCard: card === window.__stubCard,
          stamp: card?._stamp || null,
          recap: card?.querySelector('.d-ov-recap')?.textContent || null,
          contexts: card ? [...card.querySelectorAll('.d-ov-context-item')].map(n => n.textContent) : [],
        };
      });
      assert.equal(stubAfter.hash, stubBefore.hash, 'hydration preserves data-th hash');
      assert.equal(stubAfter.stub, false, 'stub hydrated');
      assert.equal(stubAfter.sameCard, true, 'hydrated card node reused');
      assert.notEqual(stubAfter.stamp, stubBefore.stamp, 'source presence invalidates card stamp under same hash');
      assert.deepEqual(stubAfter.contexts, ['Hydrated context alpha', 'Hydrated context beta']);
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('Phase 1 step 2: 240ms hover dwell restarts on pointer motion and cancels on pointerleave using a fake clock', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2560, height: 960 });
    try {
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-card', { state: 'attached' });
      await waitFrames(page, 4);
      const setup = await page.evaluate(() => {
        const preview = window.WsOverview.previewNode()?.dataset.topic || null;
        const cards = [...document.querySelectorAll('.d-ov-card')].map(c => c.dataset.ovTopic);
        const targets = cards.filter(t => t !== preview);
        const nativeSet = window.setTimeout, nativeClear = window.clearTimeout;
        let now = 0, next = 1; const timers = new Map();
        window.__fakeClock = {
          advance(ms) {
            const target = now + ms;
            for (;;) {
              let id = null, at = Infinity;
              for (const [tid, t] of timers) if (t.at <= target && t.at < at) { at = t.at; id = tid; }
              if (id === null) break;
              const t = timers.get(id); timers.delete(id); now = t.at; t.fn(...t.args);
            }
            now = target;
          },
          now: () => now,
          pending: () => timers.size,
        };
        window.setTimeout = function (fn, ms, ...args) { const id = next++; timers.set(id, { fn, at: now + (Number(ms) || 0), args }); return id; };
        window.clearTimeout = function (id) { timers.delete(id); };
        window.__restoreFakeClock = function () { window.setTimeout = nativeSet; window.clearTimeout = nativeClear; timers.clear(); };
        return { preview, targets };
      });
      assert.ok(setup.preview, 'initial Quick Look preview active');
      assert.ok(setup.targets.length >= 3, 'distinct hover targets available');
      const [a, b, c] = setup.targets;
      const hover = topic => page.evaluate(t => {
        const card = document.querySelector('.d-ov-card[data-ov-topic="' + t + '"]');
        card.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' }));
      }, topic);
      const state = () => page.evaluate(() => ({
        preview: window.WsOverview.previewNode()?.dataset.topic || null,
        pending: window.__fakeClock.pending(),
      }));
      await hover(a);
      let st = await state();
      assert.equal(st.preview, setup.preview, 'hover does not preview immediately');
      await page.evaluate(() => window.__fakeClock.advance(239));
      st = await state();
      assert.equal(st.preview, setup.preview, '239ms is below the 240ms dwell');
      await page.evaluate(() => window.__fakeClock.advance(1));
      st = await state();
      assert.equal(st.preview, a, '240ms dwell shows the hovered preview');

      await hover(b);
      await page.evaluate(() => window.__fakeClock.advance(200));
      await hover(b);
      await page.evaluate(() => window.__fakeClock.advance(239));
      st = await state();
      assert.equal(st.preview, a, 'pointer motion restarts the 240ms dwell');
      await page.evaluate(() => window.__fakeClock.advance(1));
      st = await state();
      assert.equal(st.preview, b, 'restarted dwell previews at 240ms after last motion');

      await hover(c);
      await page.evaluate(() => window.__fakeClock.advance(100));
      await page.evaluate(() => { document.querySelector('.d-ov-list').dispatchEvent(new Event('pointerleave')); });
      await page.evaluate(() => window.__fakeClock.advance(1000));
      st = await state();
      assert.equal(st.preview, b, 'pointerleave cancels pending dwell preview');
      await page.evaluate(() => window.__restoreFakeClock());
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('Phase 1 step 4: computed Overview scrim and panel backdrop filters are absent', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 1280, height: 900 });
    try {
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-scrim', { state: 'visible' });
      await page.waitForSelector('.d-ov-panel', { state: 'visible' });
      const filters = await page.evaluate(() => {
        const read = el => {
          const cs = getComputedStyle(el);
          return {
            backdropFilter: cs.backdropFilter,
            webkitBackdropFilter: cs.webkitBackdropFilter || cs.getPropertyValue('-webkit-backdrop-filter'),
          };
        };
        return { scrim: read(document.querySelector('.d-ov-scrim')), panel: read(document.querySelector('.d-ov-panel')) };
      });
      for (const [name, f] of Object.entries(filters)) {
        assert.ok(f.backdropFilter === 'none' || f.backdropFilter === '', `${name} backdrop-filter absent: ${f.backdropFilter}`);
        assert.ok(f.webkitBackdropFilter === 'none' || f.webkitBackdropFilter === '', `${name} -webkit-backdrop-filter absent: ${f.webkitBackdropFilter}`);
      }
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('Phase 1 step 2: Overview scroll adapter defers geometry reads to the read phase', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2560, height: 960 });
    try {
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-scroll', { state: 'visible' });
      await page.waitForSelector('.d-ov-card', { state: 'attached' });
      await waitFrames(page, 4);
      const adapter = await page.evaluate(() => {
        const sc = document.querySelector('.d-ov-scroll');
        const proto = Element.prototype;
        const original = proto.getBoundingClientRect;
        let reads = 0;
        proto.getBoundingClientRect = function () { reads++; return original.apply(this, arguments); };
        try {
          sc.dispatchEvent(new Event('scroll'));
          const pending = window.wsLayoutScheduler.pending();
          return { reads, pendingReads: pending.reads, pendingFrame: pending.frame, phase: window.wsLayoutScheduler.phase() };
        } finally { proto.getBoundingClientRect = original; }
      });
      assert.equal(adapter.reads, 0, 'scroll handler performs no synchronous geometry read');
      assert.equal(adapter.phase, '', 'scroll handler does not run inside a write phase');
      assert.ok(adapter.pendingReads > 0 || adapter.pendingFrame, 'scroll handler queues read-phase work');
      await waitFrames(page, 4);
      const after = await page.evaluate(() => window.wsLayoutScheduler.pending());
      assert.equal(after.reads, 0, 'queued read work flushes through scheduler');
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('Phase 1 step 2: initial Overview viewport for 100+ topics is populated to the scroll bottom', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2400, height: 940 }, { topicCount: 128 });
    try {
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-scroll', { state: 'visible' });
      await waitFrames(page, 8);
      const layout = await page.evaluate(() => {
        const sc = document.querySelector('.d-ov-scroll');
        const sr = sc.getBoundingClientRect();
        const cards = [...document.querySelectorAll('.d-ov-card')];
        const bottoms = cards.map(c => c.getBoundingClientRect().bottom);
        return {
          rowCount: document.querySelectorAll('.d-ov-row').length,
          clientHeight: sc.clientHeight,
          scrollHeight: sc.scrollHeight,
          scrollBottom: sr.bottom,
          lastCardBottom: bottoms.length ? Math.max(...bottoms) : 0,
          scrollTop: sc.scrollTop,
        };
      });
      assert.ok(layout.clientHeight > 0, 'overlay scroll has visible height');
      assert.ok(layout.rowCount > 0, 'initial rows rendered');
      assert.ok(layout.lastCardBottom >= layout.scrollBottom - 8, `initial window fills viewport without blank gap: ${JSON.stringify(layout)}`);
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('Phase 1 step 2: Overview write-phase jobs perform no geometry reads', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2560, height: 960 }, { phaseAssert: 'record' });
    try {
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-scroll', { state: 'visible' });
      await page.waitForSelector('.d-ov-card', { state: 'attached' });
      await waitFrames(page, 4);
      await page.evaluate(() => { window.wsLayoutScheduler.violations.length = 0; });
      await page.evaluate(() => { document.querySelector('.d-ov-card[tabindex="0"]').focus(); });
      await page.keyboard.press('ArrowDown');
      await waitFrames(page, 4);
      await page.evaluate(() => {
        const sc = document.querySelector('.d-ov-scroll');
        sc.scrollTop = Math.floor(sc.scrollHeight / 2);
      });
      await waitFrames(page, 4);
      await page.evaluate(() => { window.WsOverview.refresh(); });
      await waitFrames(page, 4);
      const violations = await page.evaluate(() => window.wsLayoutScheduler.violations.slice());
      const overviewViolations = violations.filter(v => /^overview\//.test(v.detail));
      assert.deepEqual(overviewViolations, [], 'Overview write-phase jobs perform no geometry reads: ' + JSON.stringify(violations));
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('Phase 1 step 2: Overview window recomputes after height expansion without looping', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2400, height: 940 }, { topicCount: 128 });
    try {
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-scroll', { state: 'visible' });
      await page.waitForSelector('.d-ov-card', { state: 'attached' });
      await waitFrames(page, 8);
      const measure = () => page.evaluate(() => {
        const sc = document.querySelector('.d-ov-scroll');
        const sr = sc.getBoundingClientRect();
        const cards = [...document.querySelectorAll('.d-ov-card')];
        const bottoms = cards.map(c => c.getBoundingClientRect().bottom);
        const row = document.querySelector('.d-ov-row');
        return {
          rowCount: document.querySelectorAll('.d-ov-row').length,
          clientHeight: sc.clientHeight,
          scrollBottom: sr.bottom,
          lastCardBottom: bottoms.length ? Math.max(...bottoms) : 0,
          firstRowHeight: row ? row.getBoundingClientRect().height : 0,
          pending: window.wsLayoutScheduler.pending(),
        };
      });
      const initial = await measure();
      assert.ok(initial.lastCardBottom >= initial.scrollBottom - 8, `initial window fills viewport: ${JSON.stringify(initial)}`);
      await waitFrames(page, 6);
      const settled = await measure();
      assert.equal(settled.pending.reads, 0, 'no repeated recompute reads after settle');
      assert.equal(settled.pending.writes, 0, 'no repeated recompute writes after settle');
      assert.equal(settled.pending.frame, false, 'no continuous recompute frame after settle');
      assert.equal(settled.rowCount, initial.rowCount, 'settled window stays stable without looping');

      await page.setViewportSize({ width: 2400, height: 1300 });
      await waitFrames(page, 8);
      const expanded = await measure();
      assert.ok(expanded.clientHeight > initial.clientHeight, 'viewport height expanded');
      assert.ok(expanded.rowCount > initial.rowCount, 'expanded viewport renders additional rows');
      assert.ok(expanded.lastCardBottom >= expanded.scrollBottom - 8, `expanded window fills viewport: ${JSON.stringify(expanded)}`);

      await page.evaluate(() => {
        const topics = [...document.querySelectorAll('#r-board > section.topic')].slice(0, 12);
        topics.forEach((sec, i) => {
          const recap = sec.querySelector(':scope > .tophead .rtext');
          if (recap) recap.textContent = Array.from({ length: 12 }, (_, n) => 'Expanded recap line ' + i + '-' + n + ' for row height growth').join(' ');
          sec.setAttribute('data-th', (sec.getAttribute('data-th') || '') + '-tall');
        });
        window.WsOverview.refresh();
      });
      await waitFrames(page, 8);
      const tall = await measure();
      assert.ok(tall.firstRowHeight > expanded.firstRowHeight, `source row height expansion measured: ${JSON.stringify(tall)}`);
      assert.ok(tall.lastCardBottom >= tall.scrollBottom - 8, `window fills viewport after row height expansion: ${JSON.stringify(tall)}`);
      await waitFrames(page, 6);
      const tallSettled = await measure();
      assert.equal(tallSettled.pending.reads, 0, 'row expansion recompute settles without looping');
      assert.equal(tallSettled.pending.writes, 0, 'row expansion writes settle without looping');
      assert.equal(tallSettled.pending.frame, false, 'row expansion leaves no scheduled frame');
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });

  await t.test('Phase 1 step 2: unchanged Quick Look swaps skip full anchor settle while real changes still settle', async () => {
    const { ctx, page, errors } = await openHarness(browser, { width: 2560, height: 960 });
    try {
      await page.evaluate(() => { window.WsOverview.toggle(); });
      await page.waitForSelector('.d-ov-scroll', { state: 'visible' });
      await page.waitForSelector('.d-ov-card', { state: 'attached' });
      await waitFrames(page, 4);
      await page.waitForFunction(() => !!window.WsOverview.previewNode());
      await page.evaluate(() => {
        const nativeSet = window.setTimeout, nativeClear = window.clearTimeout;
        let now = 0, next = 1; const timers = new Map();
        window.__fakeClock = {
          advance(ms) {
            const target = now + ms;
            for (;;) {
              let id = null, at = Infinity;
              for (const [tid, t] of timers) if (t.at <= target && t.at < at) { at = t.at; id = tid; }
              if (id === null) break;
              const t = timers.get(id); timers.delete(id); now = t.at; t.fn(...t.args);
            }
            now = target;
          },
          pending: () => timers.size,
        };
        window.setTimeout = function (fn, ms, ...args) { const id = next++; timers.set(id, { fn, at: now + (Number(ms) || 0), args }); return id; };
        window.clearTimeout = function (id) { timers.delete(id); };
        window.__restoreFakeClock = function () { window.setTimeout = nativeSet; window.clearTimeout = nativeClear; timers.clear(); };
        const originalSettle = window.WsBoardAnchor.settle;
        window.__settleCalls = [];
        window.WsBoardAnchor.settle = function (opts) { window.__settleCalls.push(opts || null); return originalSettle.apply(this, arguments); };
      });
      const hover = topic => page.evaluate(t => {
        const card = document.querySelector('.d-ov-card[data-ov-topic="' + t + '"]');
        card.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' }));
      }, topic);
      const showTopic = async topic => {
        await hover(topic);
        await page.evaluate(() => window.__fakeClock.advance(240));
        await waitFrames(page, 2);
      };
      await showTopic('topic-2');
      await page.waitForFunction(() => window.WsOverview.previewNode()?.dataset.topic === 'topic-2');
      await page.evaluate(() => { window.__settleCalls.length = 0; });
      const swapSettles = [];
      for (const topic of ['topic-3', 'topic-5', 'topic-2']) {
        await showTopic(topic);
        swapSettles.push({ topic, calls: await page.evaluate(() => window.__settleCalls.splice(0)) });
      }
      assert.equal(await page.evaluate(() => window.WsOverview.previewNode()?.dataset.topic || null), 'topic-2');
      assert.deepEqual(swapSettles.filter(s => s.calls.length), [], 'unchanged preview swaps 2->3->5->2 must not trigger full anchor settle: ' + JSON.stringify(swapSettles));
      await page.evaluate(() => { window.WsOverview.syncPlaceholder(window.WsOverview.previewNode(), true); });
      await showTopic('topic-3');
      const afterChange = await page.evaluate(() => window.__settleCalls.length);
      assert.equal(afterChange, 1, 'structural preview change still performs required anchor settle');
      await page.evaluate(() => window.__restoreFakeClock());
      assert.deepEqual(errors, []);
    } finally { await ctx.close(); }
  });
});
