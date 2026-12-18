'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readAssetSource } = require('./asset-source.cjs');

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
  return `<section class="topic" id="${id}" data-topic="${id}" data-state="${state}" data-th="${rev}" data-size="open"${stubAttrs}>
    <div class="tophead">
      <div class="tbar">
        <span class="tname">${title}</span><time class="tago" data-at="${10000 - idx * 100}"></time>
        <span class="chip policy" data-tbar-ask="open"><span class="n">${opts.openAsks != null ? opts.openAsks : 1}</span></span>
      </div>
      <div class="trecap"><div class="rtext">${recap}</div></div>
    </div>
    ${bodyHtml}
  </section>`;
}

function buildFixtureHtml(topicCount = 24) {
  const css = [
    readAssetSource('wswhiteboard', 'page.css'),
    readAssetSource('wsdashboard', 'dashboard.css'),
  ].join('\n');
  const topics = [];
  for (let i = 1; i <= topicCount; i++) {
    topics.push(buildTopicHtml(i, { stub: i === topicCount - 1 }));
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
      function boardRecordPending() {}
      function boardPendingBadge() {}
      function boardHoldIndicators() {}
      function boardReturnApply() {}
      function boardApplied() {}
      function boardStageInput(x) { return x; }
      function captureBoardHistory() { return null; }
      function syncWbUpdateItems() {}
      function wbUpdateInvalidateVirtual() {}
      function reducedMotion() { return true; }
      function sessionScoped() {}
      window.wbHistory = {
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
                      html: ${JSON.stringify(buildTopicHtml(topicCount - 1, { copy: 'Hydrated async stub body!' }))}.replace(/topic-${topicCount - 1}/g, name).replace(/rev-${topicCount - 1}/g, "rev-" + idx)
                    };
                  })
                });
              }
            });
          };
          if (window.__stubHold) window.__stubGate.resolvers.push(finish);
          else setTimeout(finish, 15);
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
  const errors = [];
  page.on('pageerror', e => errors.push(String(e)));
  await page.setContent(buildFixtureHtml(24), { waitUntil: 'domcontentloaded' });
  if (opts.stubHold) await page.evaluate(() => { window.__stubHold = true; });
  if (opts.stubFail) await page.evaluate(() => { window.__stubFail = true; });
  await page.addScriptTag({ content: buildBootstrapScript(24) });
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
        window.__testApi.swapBoard('removed', Array.from({ length: 24 }, (_, i) => i === 5 ? '' : window.__testApi.buildTopicHtml(i + 1, { stub: i === 22 })).join(''));
      });
      await waitFrames(page);
      assert.equal(await page.evaluate(() => window.__ph.isConnected || window.__preview.isConnected), false);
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
        await page.evaluate(() => window.__stubGate.resolvers.shift()());
        await page.waitForFunction(n => {
          const st = window.__testApi.stubStatus();
          return st.fails === n && !st.inflight;
        }, attempt);
        const state = await page.evaluate(() => ({
          loading: !document.querySelector('.d-ov-loading').hidden,
          busy: document.querySelector('.overview-preview-stage').getAttribute('aria-busy'),
          top: document.getElementById('bcol').scrollTop,
        }));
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
});
