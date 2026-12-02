// Real Chromium Playwright verification for the 4-part snap-deck feel fixes:
// 1. Wheel-virtualized deck transitions (Preset A): inner scroll, wall absorb,
//    single-flick no double-jump, rapid velocity-spike chain, discrete wheel.
// 2. Per-edge 100% full-span card height + 0px next-card peeking above bottom capsules.
// 3. Overview fast exit (0 data-overview-motion tags) + 0 idle rAF while Overview is open.
// 4. Maximize / expand stacking-context regression (assertSheetAboveScrim across
//    #bcol & #bgal, wide & narrow, standalone & shell iframe, topic/panel/bcard).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { readAssetSource } = require('./asset-source.cjs');

const pwMod = process.env.WS_PLAYWRIGHT_MODULE || 'playwright';
const { chromium } = require(pwMod);

const wbCss = [
  readAssetSource('wswhiteboard', 'page.css'),
  readAssetSource('wswhiteboard', 'page-items.css'),
  readAssetSource('wswhiteboard', 'page-panels.css'),
  readAssetSource('wswhiteboard', 'page-stream.css'),
  readAssetSource('wswhiteboard', 'page-sticky.css'),
].join('\n');
const dashCss = readAssetSource('wsdashboard', 'dashboard.css');

const railJs = readAssetSource('wswhiteboard', 'rail.js');
const galleryJs = readAssetSource('wsdashboard', 'gallery.js');
const cardsJs = readAssetSource('wsdashboard', 'cards.js');
const overviewJs = readAssetSource('wsdashboard', 'overview.js');
const anchorJs = [
  'dashboard-layout-phase.js',
  'dashboard-board-geometry.js', 'dashboard-board-dom.js', 'dashboard-board-viewport.js', 'dashboard-board-virtual.js',
  'dashboard-board-gesture.js',
  'dashboard-board-free-canvas.js',
  'dashboard-board-scroll.js',
  'dashboard-board-anchor.js',
].map(f => readAssetSource('wsdashboard', f)).join('');
const dialJs = readAssetSource('wsdashboard', 'dashboard-board-dial.js');
const framesJs = readAssetSource('wsdashboard', 'dashboard-frames.js');

function buildFixtureHtml(opts = {}) {
  const theme = opts.theme || 'light';
  const topicCount = opts.topics || 6;
  const topicsHtml = [];
  for (let i = 0; i < topicCount; i++) {
    const id = 'topic-' + i;
    const tall = i === 0 || i === 2 || i === topicCount - 1;
    const paras = [];
    const lines = tall ? 42 : 12;
    for (let p = 0; p < lines; p++) {
      paras.push('<p class="line" style="margin:6px 0;line-height:1.45">Topic ' + i + ' content line ' + p + ' — snap-deck full-span and scroll verification text.</p>');
    }
    topicsHtml.push(
      '<section class="topic" id="' + id + '" data-topic="' + id + '" data-th="h' + i + '">' +
        '<header class="tophead"><div class="tbar">' +
          '<h2 class="tname">Topic ' + i + '</h2>' +
          '<button type="button" class="ibtn d-max" aria-label="Maximize">⤢</button>' +
          '<button type="button" class="ibtn d-min" aria-label="Restore">⤡</button>' +
        '</div></header>' +
        '<div class="tbody">' +
          '<details class="entry-panel" data-key="panel-' + i + '" open>' +
            '<summary class="phead"><span class="ptitle">Panel ' + i + '</span>' +
              '<button type="button" class="ibtn d-max" aria-label="Maximize panel">⤢</button>' +
              '<button type="button" class="ibtn d-min" aria-label="Restore panel">⤡</button>' +
            '</summary>' +
            '<div class="pbody">' + paras.join('') + '</div>' +
          '</details>' +
          '<iframe class="doc-frame" style="height:40px" srcdoc="<html><body>frame ' + i + '</body></html>"></iframe>' +
        '</div>' +
      '</section>'
    );
  }
  const bcardHtml =
    '<div class="bcard" data-card="preview-1" data-kind="preview">' +
      '<div class="bc-in">' +
        '<div class="bc-bar"><span class="bc-title">Preview Card</span></div>' +
        '<div class="bc-body"><div style="height:600px;padding:12px">Unpinned preview card body</div></div>' +
      '</div>' +
    '</div>';
  return '<!doctype html><html data-theme="' + theme + '"' + (opts.framed ? ' data-frame' : '') + '><head><meta charset="utf-8"><style>' +
    wbCss + '\n' + dashCss +
    '\nhtml,body{margin:0;height:100%;overflow:hidden}' +
    '.dwrap{height:100vh;width:100vw;display:flex;flex-direction:column}' +
    '.dbody{flex:1 1 0;min-height:0}' +
    '.dgrid.live{height:100%;width:100%}' +
    '</style></head><body class="dash live"><div class="dwrap"><div class="dbody"><div class="rail"></div>' +
    '<div class="dgrid live" data-tab="board" data-layout="split">' +
      '<div class="convo" id="convo"><div class="chead">Convo</div><div class="clog"></div></div>' +
      '<div class="bcol" id="bcol">' +
        '<div class="r-board" data-region="board">' +
          topicsHtml.join('') +
          (opts.withCard ? bcardHtml : '') +
        '</div>' +
      '</div>' +
    '</div></div></div>' +
    '</body></html>';
}

function buildScripts() {
  const harness = `
    window.wsT = function (k) { return k; };
    window.wbHistory = {
      keep: function (n) { return { apply: function () {}, end: function () {} }; },
      place: function () {},
      rendered: function () { return true; }
    };
    (function () {
      var doc = document;
      function $(id) { return doc.getElementById(id); }
      function region(name) { return doc.querySelector('[data-region="' + name + '"]'); }
      function topicKey(n) { return n && n.getAttribute ? n.getAttribute('data-topic') : null; }
      function reducedMotion() { return !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches); }
      var boardPending = {}, boardSnap = null, shHidden = false;
      function boardFlushViewed() {}
      function boardKeep() { return null; }
      function postTheme() {}
      function convoFrameHeights() {} // This fixture has no conversation frames.
      ${anchorJs}
      var mark = anchorMark, capture = boardReadingCapture;
      window.__selectionTrace = [];
      function trace(value) { window.__selectionTrace.push(value); if (window.__selectionTrace.length > 24) window.__selectionTrace.shift(); }
      anchorMark = function (n, opt) {
        if (anchorId(n) !== anchorKey) trace({ mark: anchorId(n), top: BoardScroll.sampledTop, pin: freePin && anchorId(freePin.card), offset: freePin && freePin.offset, stack: new Error().stack });
        return mark(n, opt);
      };
      boardReadingCapture = function () {
        var saved = capture.apply(this, arguments);
        if (saved) trace({ capture: saved.primary.key, offset: saved.primary.offset, top: saved.top, pin: freePin && anchorId(freePin.card) });
        return saved;
      };
      ${dialJs}
      window.__anchorInit = anchorInit;
      window.__queueFrameHeight = (function () {
        ${framesJs.match(/\n  var frameSizes = new Map\(\)[\s\S]*?function applyFrameHeights\(\) \{[\s\S]*?\n  \}\n/)[0]}
        return queueFrameHeight;
      })();
    })();
  `;
  const mount = `
    (function () {
      var col = document.getElementById('bcol');
      var board = document.querySelector('[data-region="board"]');
      var mem = {};
      window.WsCards.mount(board, {
        key: 'test-rid',
        load: function (k) { return mem[k] || null; },
        save: function (k, v) { mem[k] = v; },
        mode: function () { return { width: window.innerWidth, tabs: false }; },
        layout: function (s) {
          var m = s && s.narrow ? 'narrow' : s && s.column ? 'col' : s && s.empty ? 'empty' : s && s.overlay ? 'drag' : '';
          if (m) document.documentElement.setAttribute('data-gal', m);
          else document.documentElement.removeAttribute('data-gal');
        },
        grid: document.querySelector('.dgrid'),
        toolbar: { overview: function () { window.WsOverview.toggle(); } }
      });
      window.__anchorInit();
      window.WsOverview.mount({
        rid: 'test-rid',
        board: board,
        toolbar: window.WsCards.toolbar(),
        keep: function () {},
        place: function (on) { window.WsCards.overview(on); }
      });
    })();
  `;
  return [galleryJs, cardsJs, overviewJs, harness, mount, railJs];
}

async function waitFrames(page, n = 4) {
  await page.evaluate(count => new Promise(resolve => {
    let i = 0;
    (function tick() { if (++i >= count) resolve(); else requestAnimationFrame(tick); })();
  }), n);
}

async function launchBrowser() {
  let executablePath;
  if (!fs.existsSync(chromium.executablePath())) {
    const fallback = 'C:\\Users\\user\\AppData\\Local\\ms-playwright\\chromium_headless_shell-1248\\chrome-headless-shell-win64\\chrome-headless-shell.exe';
    if (fs.existsSync(fallback)) executablePath = fallback;
  }
  return chromium.launch({ headless: true, executablePath });
}

async function setupPage(browser, viewport, opts = {}) {
  const ctx = await browser.newContext({ viewport });
  const page = await ctx.newPage();
  page.on('pageerror', err => { throw err; });
  await page.setContent(buildFixtureHtml(opts), { waitUntil: 'load' });
  for (const content of buildScripts()) await page.addScriptTag({ content });
  await waitFrames(page, 8);
  return { ctx, page };
}

async function assertSheetAboveScrim(page, selector, label) {
  const res = await page.evaluate(sel => {
    const target = document.querySelector(sel);
    const scrim = document.querySelector('.bc-scrim');
    if (!target || !scrim) return { ok: false, reason: 'missing target or scrim', hasTarget: !!target, hasScrim: !!scrim };
    const sheet = target.classList.contains('bcard') ? (target.querySelector(':scope > .bc-in') || target) : target;
    const r = sheet.getBoundingClientRect();
    const cx = Math.round(r.left + r.width / 2);
    const cy = Math.round(r.top + Math.min(r.height / 2, 160));
    const topEl = document.elementFromPoint(cx, cy);
    const stack = document.elementsFromPoint(cx, cy);
    const targetIdx = stack.findIndex(el => el === target || target.contains(el));
    const scrimIdx = stack.indexOf(scrim);
    const hitsScrim = topEl === scrim;
    const scrimZ = getComputedStyle(scrim).zIndex;
    const sheetZ = getComputedStyle(sheet).zIndex;
    const bg = getComputedStyle(sheet).backgroundColor;
    // Parse rgb(...) or rgba(r, g, b, a) / color(srgb ... / a)
    let alpha = 1;
    const rgba = bg.match(/rgba?\([^)]+\)/);
    if (bg === 'transparent') alpha = 0;
    else if (rgba) {
      const parts = rgba[0].replace(/rgba?\(|\)/g, '').split(/[\s,/]+/).filter(Boolean);
      if (parts.length >= 4) alpha = parseFloat(parts[3]);
    }
    return {
      ok: !hitsScrim && targetIdx >= 0 && (scrimIdx < 0 || targetIdx < scrimIdx) && scrimZ === '69' && sheetZ === '70' && alpha === 1,
      hitsScrim,
      targetIdx,
      scrimIdx,
      scrimZ,
      sheetZ,
      bg,
      alpha,
      topTag: topEl ? topEl.tagName + '.' + topEl.className : null,
      rect: { top: r.top, left: r.left, width: r.width, height: r.height }
    };
  }, selector);
  assert.equal(res.ok, true, label + ' must paint opaque (z=70) strictly above .bc-scrim (z=69): ' + JSON.stringify(res));
}

test('Part 1 & 2: Designated-Y free-canvas variable heights + native #bcol wheel scroll', async () => {
  const browser = await launchBrowser();
  try {
    const { ctx, page } = await setupPage(browser, { width: 1440, height: 900 }, { topics: 6 });
    try {
      // Verify #bcol uses Designated-Y free-canvas positioning without fixed-slot height stretching
      const freeState = await page.evaluate(() => {
        const col = document.getElementById('bcol');
        const t0 = document.getElementById('topic-0');
        const t1 = document.getElementById('topic-1');
        return {
          freeAttr: col.hasAttribute('data-board-free'),
          hasWheelObj: !!window.WsBoardAnchor.wheel,
          t0Pos: getComputedStyle(t0).position,
          t0Top: parseFloat(t0.style.top || '0'),
          t1Top: parseFloat(t1.style.top || '0'),
          t0H: Math.round(t0.getBoundingClientRect().height),
          t1H: Math.round(t1.getBoundingClientRect().height),
          t0OverflowY: getComputedStyle(t0).overflowY,
        };
      });
      assert.equal(freeState.freeAttr, true, '#bcol enters free-canvas mode');
      assert.equal(freeState.hasWheelObj, false, 'snap-deck WsBoardAnchor.wheel is retired');
      assert.equal(freeState.t0Pos, 'absolute', 'free-canvas cards use position: absolute');
      assert.notEqual(freeState.t0OverflowY, 'auto', 'topics have no inner overflow-y: auto trap');
      assert.ok(freeState.t1Top > freeState.t0Top + freeState.t0H, 'Topic 1 sits below Topic 0 with gap');

      // Native wheel scroll moves #bcol directly (never trapped inside topic-0)
      await page.evaluate(() => {
        window.WsBoardAnchor.select(document.getElementById('topic-0'), { smooth: false });
      });
      await waitFrames(page, 4);
      const center = await page.evaluate(() => {
        const r = document.getElementById('topic-0').getBoundingClientRect();
        return { x: Math.round(r.left + r.width / 2), y: Math.round(r.top + Math.min(r.height / 2, 200)) };
      });
      await page.mouse.move(center.x, center.y);
      await page.mouse.wheel(0, 240);
      await waitFrames(page, 4);
      const scrollCheck = await page.evaluate(() => ({
        innerTop: document.getElementById('topic-0').scrollTop,
        bcolTop: document.getElementById('bcol').scrollTop,
      }));
      assert.equal(scrollCheck.innerTop, 0, 'topic-0 does not trap wheel scroll internally');
      assert.ok(scrollCheck.bcolTop > 0, 'outer #bcol scrolls natively on wheel');

      // Synchronous jump selects and mounts target card immediately
      await page.evaluate(() => {
        window.WsBoardAnchor.select(document.getElementById('topic-4'), { smooth: false });
      });
      await waitFrames(page, 4);
      const jumped = await page.evaluate(() => ({
        key: window.WsBoardAnchor.key(), trace: window.__selectionTrace,
        off: document.getElementById('topic-4').getAttribute('data-wb-offwindow'),
      }));
      assert.equal(jumped.key, 't:topic-4', 'synchronous jump selects target card: ' + JSON.stringify(jumped));
      assert.equal(jumped.off, null, 'jumped target card is mounted in active window');
      await page.evaluate(() => {
        const col = document.getElementById('bcol');
        col.scrollTop += document.getElementById('topic-4').offsetHeight + col.clientHeight / 2;
      });
      await page.waitForFunction(() => window.WsBoardAnchor.key() !== 't:topic-4');
    } finally {
      await ctx.close();
    }
  } finally {
    await browser.close();
  }
});

test('wheel reversal takes over a pending board alignment during frame hydration', async () => {
  const browser = await launchBrowser();
  try {
    const { ctx, page } = await setupPage(browser, { width: 1440, height: 900 }, { topics: 12 });
    try {
      const start = await page.evaluate(() => {
        const col = document.getElementById('bcol');
        col.scrollTop = 620;
        const rect = col.getBoundingClientRect();
        return { x: rect.left + rect.width / 2, y: rect.top + 170, height: col.scrollHeight };
      });
      await waitFrames(page, 4);
      await page.mouse.move(start.x, start.y);
      await page.evaluate(() => {
        const col = document.getElementById('bcol');
        const topic = document.getElementById('topic-0');
        const frame = topic.querySelector('iframe.doc-frame');
        window.boardWheelTrace = [];
        col.addEventListener('wheel', e => window.boardWheelTrace.push(e.deltaY));
        // Hold a frame's first measured height until both wheel events arrive.
        new Promise(resolve => { window.releaseFrameHeight = resolve; })
          .then(() => window.__queueFrameHeight(frame, 180));
        window.WsBoardAnchor.select(topic, { smooth: true });
      });
      await page.mouse.wheel(0, 950);
      await page.mouse.wheel(0, -300);
      await page.evaluate(() => window.releaseFrameHeight());
      await page.waitForFunction(() => document.querySelector('#topic-0 iframe').style.height === '180px');
      // Chromium's superseded smooth scroll would otherwise keep settling at 0.
      await page.waitForTimeout(600);
      const result = await page.evaluate(() => {
        const col = document.getElementById('bcol');
        return { top: col.scrollTop, height: col.scrollHeight, wheels: window.boardWheelTrace };
      });
      assert.deepEqual(result.wheels, [950, -300], 'both native wheel events reached the board');
      assert.ok(result.top > 200, 'the wheel reversal stays clear of the stale top landing: ' + JSON.stringify(result));
      assert.equal(result.height, start.height, 'frame hydration keeps the board runway in place');
    } finally {
      await ctx.close();
    }
  } finally {
    await browser.close();
  }
});

test('a newly mounted tail keeps the runway through a scroll reversal while cards are loading', async () => {
  const browser = await launchBrowser();
  try {
    const { ctx, page } = await setupPage(browser, { width: 1440, height: 900 }, { topics: 10 });
    try {
      const loading = await page.addStyleTag({ content: '#bcol section.topic { height: 40px; overflow: clip; }' });
      await page.evaluate(() => window.WsBoardAnchor.settle());
      const result = await page.evaluate(() => new Promise(resolve => {
        const col = document.getElementById('bcol');
        const height = col.scrollHeight;
        // Native handlers only record. Sample the first owner frame, before
        // the quiet timer may shrink the runway, and reverse in that frame.
        col.addEventListener('scrollend', () => requestAnimationFrame(() => {
          const info = window.WsBoardAnchor.windowInfo();
          const tail = { mounted: info.end === info.list.length - 1, height: col.scrollHeight };
          col.scrollTop -= 300;
          resolve({ height, tail, top: col.scrollTop });
        }), { once: true });
        col.scrollTop = 1100;
      }));
      await loading.evaluate(el => el.remove());
      assert.equal(result.tail.mounted, true, 'the short tail is measured while the reversal is pending');
      assert.equal(result.tail.height, result.height, 'the loading tail leaves the runway intact');
      assert.equal(result.top, 800, 'the browser can apply the upward reversal without a clamp');
    } finally {
      await ctx.close();
    }
  } finally {
    await browser.close();
  }
});

test('a smooth topic jump holds its resting offset when a frame resizes in flight', async () => {
  const browser = await launchBrowser();
  try {
    async function jump(grow) {
      const { ctx, page } = await setupPage(browser, { width: 1440, height: 900 }, { topics: 12 });
      try {
        if (process.env.WS_VIEWPORT_DIAGNOSTIC) await page.evaluate(() => {
          const col = document.getElementById('bcol'), owner = window.WsBoardScroll;
          window.__motionTrace = [];
          const record = (event, extra) => window.__motionTrace.push({ event, top: col.scrollTop, mode: owner.state(), why: owner.last, ...extra });
          let proto = col; while (proto && !Object.getOwnPropertyDescriptor(proto, 'scrollTop')) proto = Object.getPrototypeOf(proto);
          const d = Object.getOwnPropertyDescriptor(proto, 'scrollTop');
          Object.defineProperty(col, 'scrollTop', { configurable: true, get() { return d.get.call(this); }, set(value) { record('write', { value }); d.set.call(this, value); } });
          const scroll = col.scrollTo; col.scrollTo = function (opt) { record('scrollTo', opt); return scroll.call(this, opt); };
          col.addEventListener('scroll', () => record('scroll'));
          col.addEventListener('scrollend', () => record('scrollend'));
        });
        const nativeEnd = await page.evaluate(grow => new Promise(resolve => {
          const col = document.getElementById('bcol');
          const target = document.getElementById('topic-1');
          if (grow) {
            col.addEventListener('scroll', () => {
              window.__queueFrameHeight(document.querySelector('#topic-0 iframe'), 180);
            }, { once: true });
          }
          col.addEventListener('scrollend', () => resolve(col.scrollTop), { once: true });
          window.WsBoardAnchor.select(target, { smooth: true });
        }), grow);
        await waitFrames(page);
        const final = await page.evaluate(() => {
          const col = document.getElementById('bcol');
          const target = document.getElementById('topic-1');
          return {
            top: col.scrollTop,
            offset: target.getBoundingClientRect().top - col.getBoundingClientRect().top,
          };
        });
        return { nativeEnd, ...final, trace: process.env.WS_VIEWPORT_DIAGNOSTIC ? await page.evaluate(() => window.__motionTrace) : undefined };
      } finally {
        await ctx.close();
      }
    }
    const control = await jump(false);
    const resized = await jump(true);
    if (process.env.WS_VIEWPORT_DIAGNOSTIC) console.log('DIAGNOSTIC smooth ordering', JSON.stringify({ control, resized }));
    assert.ok(control.nativeEnd > 200, 'the control reaches a distinct target');
    assert.ok(Math.abs(control.nativeEnd - resized.nativeEnd) <= 3, 'layout leaves the in-flight native destination alone');
    assert.ok(resized.top > resized.nativeEnd + 130, 'layout correction runs after the smooth scroll finishes: ' + JSON.stringify({ control, resized }));
    assert.ok(Math.abs(control.offset - resized.offset) <= 3, 'the topic holds the original resting offset');
  } finally {
    await browser.close();
  }
});

test('Part 3: Overview fast exit (0 data-overview-motion tags) + 0 idle rAF while open', async () => {
  const browser = await launchBrowser();
  try {
    const { ctx, page } = await setupPage(browser, { width: 1440, height: 900 }, { topics: 10 });
    try {
      await page.evaluate(() => {
        window.__motionTagged = 0;
        const mo = new MutationObserver(list => {
          list.forEach(m => {
            if (m.attributeName === 'data-overview-motion' && m.target.hasAttribute('data-overview-motion')) {
              window.__motionTagged++;
            }
          });
        });
        mo.observe(document.getElementById('bcol'), { attributes: true, subtree: true, attributeFilter: ['data-overview-motion'] });
      });

      // Enter Overview and wait for enter motion (240ms) to settle
      await page.evaluate(() => window.WsOverview.toggle());
      await page.waitForTimeout(320);
      await waitFrames(page, 4);
      assert.equal(await page.evaluate(() => window.WsOverview.active()), true);

      // Trigger frame height report while Overview is open and count rAF invocations over 180ms
      const rafCount = await page.evaluate(() => new Promise(resolve => {
        const orig = window.requestAnimationFrame;
        let count = 0;
        window.requestAnimationFrame = function (cb) { count++; return orig.call(window, cb); };
        const f = document.querySelector('iframe.doc-frame');
        window.__queueFrameHeight(f, 120);
        setTimeout(() => {
          window.requestAnimationFrame = orig;
          resolve(count);
        }, 180);
      }));
      assert.equal(rafCount, 0, 'Overview open must hold 0 idle rAF frames even when frame height arrives');

      // Reset counter right before exit so we measure exit mutations only
      await page.evaluate(() => { window.__motionTagged = 0; });
      // Exit Overview onto Topic 6
      await page.evaluate(() => window.WsOverview.pick(document.getElementById('topic-6')));
      await page.waitForTimeout(220);
      await waitFrames(page, 6);
      const afterExit = await page.evaluate(() => {
        const card = document.getElementById('topic-6');
        const col = document.getElementById('bcol');
        const rect = col.getBoundingClientRect();
        const contentTop = rect.top + col.clientTop;
        const top = contentTop + parseFloat(col.style.getPropertyValue('--wb-rail-inset') || 0);
        const bottom = rect.top + col.clientTop + col.clientHeight - 6;
        const cardRect = card.getBoundingClientRect();
        const centerOffset = Math.max(0, (bottom - top - cardRect.height) / 2);
        return {
          active: window.WsOverview.active(),
          hasAttr: document.documentElement.hasAttribute('data-overview'),
          key: window.WsBoardAnchor.key(), trace: window.__selectionTrace,
          motionTagged: window.__motionTagged,
          topDelta: +(cardRect.top - top - centerOffset).toFixed(2)
        };
      });
      assert.equal(afterExit.active, false);
      assert.equal(afterExit.hasAttr, false);
      assert.equal(afterExit.key, 't:topic-6', JSON.stringify(afterExit));
      assert.equal(afterExit.motionTagged, 0, 'snap-deck Overview exit must never tag cards with data-overview-motion');
      assert.ok(Math.abs(afterExit.topDelta) <= 2, 'card must land centered in the unobscured free canvas after fast Overview exit: ' + JSON.stringify(afterExit));
    } finally {
      await ctx.close();
    }
  } finally {
    await browser.close();
  }
});

test('Part 4: assertSheetAboveScrim across #bcol & #bgal, wide & narrow, standalone & shell iframe', async () => {
  const browser = await launchBrowser();
  try {
    // 1. Standalone wide (1680x900 for 4-col gallery): #bcol topic, #bcol entry-panel (+ data-has-panel-max), #bcol .bcard, #bgal docked topic & panel
    const { ctx, page } = await setupPage(browser, { width: 1680, height: 900 }, { topics: 4, withCard: true, theme: 'dark' });
    try {
      // #bcol section.topic[data-max]
      await page.click('#topic-0 > .tophead .d-max');
      await waitFrames(page, 3);
      await assertSheetAboveScrim(page, 'section.topic[data-max]', 'wide #bcol section.topic[data-max]');
      await page.click('#topic-0 > .tophead .d-min');
      await waitFrames(page, 3);

      // #bcol details.entry-panel[data-max] + explicit data-has-panel-max lifecycle
      // Set inline translate: 0px on .r-board beforehand (as gallery pull does) to verify :root[data-board-max] clears it!
      await page.evaluate(() => { document.querySelector('.r-board').style.translate = '0px'; });
      await page.click('#topic-0 details.entry-panel .d-max');
      await waitFrames(page, 3);
      const hostFlagsOn = await page.evaluate(() => ({
        topic: document.getElementById('topic-0').hasAttribute('data-has-panel-max'),
        body: document.querySelector('#topic-0 > .tbody').hasAttribute('data-has-panel-max'),
        boardTranslate: getComputedStyle(document.querySelector('.r-board')).translate
      }));
      assert.deepEqual(hostFlagsOn, { topic: true, body: true, boardTranslate: 'none' }, 'data-has-panel-max must be set on topic + body child and .r-board translate cleared');
      await assertSheetAboveScrim(page, 'details.entry-panel[data-max]', 'wide #bcol details.entry-panel[data-max]');
      await page.click('#topic-0 details.entry-panel .d-min');
      await page.evaluate(() => { document.querySelector('.r-board').style.translate = ''; });
      await waitFrames(page, 3);
      const hostFlagsOff = await page.evaluate(() => ({
        topic: document.getElementById('topic-0').hasAttribute('data-has-panel-max'),
        body: document.querySelector('#topic-0 > .tbody').hasAttribute('data-has-panel-max')
      }));
      assert.deepEqual(hostFlagsOff, { topic: false, body: false }, 'data-has-panel-max must be cleared on minimize');

      // #bcol .bcard[data-max]
      await page.evaluate(() => {
        const btn = document.querySelector('.bcard[data-card="preview-1"] .d-max');
        if (btn) btn.click();
      });
      await waitFrames(page, 3);
      if (await page.locator('.bcard[data-max]').count() > 0) {
        await assertSheetAboveScrim(page, '.bcard[data-max]', 'wide #bcol .bcard[data-max]');
        await page.keyboard.press('Escape');
        await waitFrames(page, 3);
      }

      // Dock Topic 1 into .bgal (wide 4-col at 1920px & narrow overlay at 900px)
      await page.setViewportSize({ width: 1920, height: 900 });
      await waitFrames(page, 4);
      await page.evaluate(() => {
        window.WsCards.move(document.getElementById('topic-1'), { pin: true });
        window.WsCards.relayout();
        window.WsCards.activate(document.querySelector('.bgal section.topic[data-topic="topic-1"]'));
      });
      await waitFrames(page, 6);
      const galDbg = await page.evaluate(() => {
        const g = document.querySelector('.bgal');
        const b = document.querySelector('.bgal section.topic[data-topic="topic-1"] > .tophead .d-max');
        return {
          galAttr: document.documentElement.getAttribute('data-gal'),
          galHidden: g && g.hidden,
          galRect: g && g.getBoundingClientRect().toJSON(),
          btnRect: b && b.getBoundingClientRect().toJSON(),
          btnDisplay: b && getComputedStyle(b).display
        };
      });
      if (!galDbg.btnRect || galDbg.btnRect.width === 0) throw new Error('wide .bgal debug: ' + JSON.stringify(galDbg));
      await page.click('.bgal section.topic[data-topic="topic-1"] > .tophead .d-max', { timeout: 4000 });
      await waitFrames(page, 3);
      await assertSheetAboveScrim(page, '.bgal section.topic[data-max]', 'wide .bgal section.topic[data-max]');
      await page.click('.bgal section.topic[data-topic="topic-1"] > .tophead .d-min', { timeout: 4000 });
      await waitFrames(page, 3);

      // Resize to narrow (900x800) so data-gal="narrow" activates the .bgal stacking-context trap!
      await page.setViewportSize({ width: 900, height: 800 });
      await waitFrames(page, 8);
      await page.evaluate(() => {
        window.WsCards.activate(document.querySelector('.bgal section.topic[data-topic="topic-1"]'));
      });
      await waitFrames(page, 6);
      const galMode = await page.evaluate(() => document.documentElement.getAttribute('data-gal'));
      assert.equal(galMode, 'narrow', '900px viewport with pinned topic must enter data-gal="narrow"');

      await page.click('.bgal section.topic[data-topic="topic-1"] > .tophead .d-max', { timeout: 4000 });
      await waitFrames(page, 3);
      await assertSheetAboveScrim(page, '.bgal section.topic[data-max]', 'narrow .bgal section.topic[data-max]');
      // Verify data-gal="drag" and wide sticky (.dash.board) stacking contexts too
      await page.evaluate(() => { document.documentElement.setAttribute('data-gal', 'drag'); });
      await waitFrames(page, 2);
      await assertSheetAboveScrim(page, '.bgal section.topic[data-max]', 'drag .bgal section.topic[data-max]');
      await page.setViewportSize({ width: 1920, height: 900 });
      await page.evaluate(() => {
        document.body.classList.remove('live');
        document.body.classList.add('board');
        document.documentElement.setAttribute('data-gal', 'col');
      });
      await waitFrames(page, 2);
      await assertSheetAboveScrim(page, '.bgal section.topic[data-max]', 'wide sticky .bgal section.topic[data-max]');
      await page.evaluate(() => {
        document.body.classList.remove('board');
        document.body.classList.add('live');
        document.documentElement.setAttribute('data-gal', 'narrow');
      });
      await page.setViewportSize({ width: 900, height: 800 });
      await waitFrames(page, 2);
      await page.click('.bgal section.topic[data-topic="topic-1"] > .tophead .d-min', { timeout: 4000 });
      await waitFrames(page, 3);

      await page.click('.bgal section.topic[data-topic="topic-1"] details.entry-panel .d-max', { timeout: 4000 });
      await waitFrames(page, 3);
      await assertSheetAboveScrim(page, '.bgal details.entry-panel[data-max]', 'narrow .bgal details.entry-panel[data-max]');
      // Verify .wb-chg-hit pointer-events inside dimmed vs maximized .bgal
      const chgPE = await page.evaluate(() => {
        const gal = document.querySelector('.bgal');
        const dimmedHit = document.createElement('div');
        dimmedHit.className = 'wb-chg-hit';
        gal.querySelector('.gal-rail').appendChild(dimmedHit);
        const maxHit = document.createElement('div');
        maxHit.className = 'wb-chg-hit';
        gal.querySelector('[data-max]').appendChild(maxHit);
        const res = {
          dimmed: getComputedStyle(dimmedHit).pointerEvents,
          maximized: getComputedStyle(maxHit).pointerEvents
        };
        dimmedHit.remove();
        maxHit.remove();
        return res;
      });
      assert.deepEqual(chgPE, { dimmed: 'none', maximized: 'auto' }, '.wb-chg-hit must be disabled in dimmed .bgal and enabled inside [data-max]');
      await page.click('.bgal section.topic[data-topic="topic-1"] details.entry-panel .d-min', { timeout: 4000 });
      await waitFrames(page, 3);
    } finally {
      await ctx.close();
    }

    // 2. Shell iframe host (data-shell outer + data-frame inner): verify maximize inside an embedded iframe
    const { ctx: shellCtx, page: shellPage } = await (async () => {
      const c = await browser.newContext({ viewport: { width: 1440, height: 900 } });
      const p = await c.newPage();
      p.on('pageerror', err => { throw err; });
      await p.setContent(
        '<!doctype html><html data-shell data-fdim><head><style>' +
        readAssetSource('wsdashboard', 'dashboard-shell.css') +
        '</style></head><body style="margin:0;height:100vh"><div class="frames"><iframe id="dash" class="on"></iframe></div></body></html>'
      );
      const frame = p.frameLocator('#dash');
      const childFrame = p.frames()[1];
      await childFrame.setContent(buildFixtureHtml({ topics: 4, theme: 'dark', framed: true }), { waitUntil: 'load' });
      for (const content of buildScripts()) await childFrame.addScriptTag({ content });
      await waitFrames(childFrame, 8);
      return { ctx: c, page: childFrame, frame };
    })();
    try {
      await shellPage.click('#topic-0 details.entry-panel .d-max');
      await waitFrames(shellPage, 3);
      await assertSheetAboveScrim(shellPage, 'details.entry-panel[data-max]', 'shell iframe details.entry-panel[data-max]');
      await shellPage.click('#topic-0 details.entry-panel .d-min');
      await waitFrames(shellPage, 3);
      await shellPage.click('#topic-0 > .tophead .d-max');
      await waitFrames(shellPage, 3);
      await assertSheetAboveScrim(shellPage, 'section.topic[data-max]', 'shell iframe section.topic[data-max]');
    } finally {
      await shellCtx.close();
    }
  } finally {
    await browser.close();
  }
});
