'use strict';
// Full production page and websocket; only the store and network are fixtures.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {pathToFileURL} = require('node:url');
const {chromium} = require(process.env.WS_PLAYWRIGHT_MODULE);
const {applyDefaultTimeouts} = require('../../wstestutil/js/testwait.cjs');
const [origin, output, scenario] = process.argv.slice(2);
const reference = path.resolve('../../../ai-docs/tickets/assets/261115-feat-ws-dashboard-board-reorder-hold-rewrite/nav-capsule-accepted.html');
const report = {cases: [], screenshots: [], errors: []};
const keyed = scenario !== 'pill';

async function settled(page) {
  await page.evaluate(() => { __hold.quiet = 0; });
  await page.waitForFunction(() => {
    const s = WsBoardScroll;
    const idle = !Object.values(wsLayoutScheduler.pending()).some(Boolean) &&
      (!s.free() || (s.ready() && !s.active() && !s.scrolling() && !s.keeping())) &&
      !wbHistory.keeping(__holdScroller());
    __hold.quiet = idle ? __hold.quiet + 1 : 0;
    return __hold.quiet >= 3;
  });
}

async function noBadge(page) {
  assert.deepEqual(await page.evaluate(() => ({
    inserted: __hold.badges,
    mounted: document.querySelectorAll(__hold.retired).length,
    read: WsBoardState().pending.filter(p => p.reason === 'read' || p.reason === 'pending'),
  })), {inserted: 0, mounted: 0, read: []}, 'no transient badge, marker or reading hold');
}

async function fixture(page, documentMode) {
  const query = documentMode ? '?document=1' : '';
  const reset = await page.request.post(origin + '/reset' + query);
  assert(reset.ok(), await reset.text());
  await page.goto(origin + '/s/holdpill' + query, {waitUntil: 'domcontentloaded'});
  await page.waitForFunction(count => window.wbPill?.update && window.wbHistory &&
    document.querySelectorAll('section.topic').length === count, scenario === 'badges' || scenario === 'latest' ? 21 : keyed || documentMode ? 10 : 25);
  if (!(await page.locator('#bcol').isVisible())) await page.locator('#conv-right-group [data-cv-right="board"]').click();
  await page.waitForFunction(keyed => window.WsBoardState?.().latestHash &&
    (!keyed || WsBoardState().jsonStats.snapshots === 1), keyed);
  await page.evaluate(() => {
    const root = wbHistory.keep(document.querySelector('section.topic'), {capture: false}).scroller;
    window.__holdScroller = () => root;
    window.__topic = name => document.querySelector('section.topic[data-topic="' + name + '"]');
    window.__read = fn => new Promise((resolve, reject) => wsReadPhase(() => {
      try { resolve(fn()); } catch (error) { reject(error); }
    }));
  });
  await settled(page);
  assert.equal(await page.evaluate(() => __holdScroller() === document.scrollingElement), documentMode);
  assert.equal(await page.evaluate(() => WsBoardAnchor.free()), !documentMode);
  const pill = page.locator('.wb-oq-top .oq-pill:not([inert])');
  const section = name => page.locator('section.topic[data-topic="' + name + '"]');
  async function scroll(name, offset = 120) {
    await page.evaluate(async ({name, offset, documentMode}) => {
      const s = __holdScroller(), n = __topic(name);
      if (documentMode && !WsBoardAnchor.select(n, {still: true})) throw Error('cannot select ' + name);
      const y = await __read(() => s.scrollTop + n.getBoundingClientRect().top -
        (documentMode ? 0 : s.getBoundingClientRect().top) - offset);
      s.scrollTop = y;
    }, {name, offset, documentMode});
    await settled(page);
  }
  async function update(topic, op = 'log', rise = false) {
    const url = origin + '/update?topic=' + topic + '&op=' + op + (rise ? '&rise=1' : '');
    const response = await page.request.post(url);
    assert(response.ok(), await response.text());
    const receipt = await response.json();
    await page.waitForFunction(hash => WsBoardState().renderedHash === hash, receipt.hash);
    await settled(page);
    await noBadge(page);
    return receipt;
  }
  return {page, pill, section, scroll, update, idle: () => settled(page)};
}

(async () => {
  const browser = await chromium.launch({headless: true, args: ['--disable-background-networking', '--no-proxy-server']});
  let active;
  try {
    const matrix = keyed ? [] : [1440, 700].flatMap(width => ['light', 'dark'].flatMap(theme => [true, false].map(reduced => ({width, theme, reduced, documentMode: false}))));
    matrix.push({width: scenario === 'latest' ? 2560 : 1440, theme: 'light', reduced: true, documentMode: !keyed});
    for (const {width, theme, reduced, documentMode} of matrix) {
      const id = `${width}-${theme}-${reduced ? 'reduced' : 'motion'}${documentMode ? '-document' : ''}`;
      // At Home the order case samples T07 before scrolling. Keep it in overscan with the topic footers present.
      const height = scenario === 'order' ? 1020 : 900;
      const context = await browser.newContext({viewport: {width, height}, colorScheme: theme, reducedMotion: reduced ? 'reduce' : 'no-preference', locale: 'ko-KR'});
      applyDefaultTimeouts(context);
      await context.route('**/*', route => {
        const u = route.request().url();
        return u.startsWith(origin + '/') || u.startsWith('data:') || u === 'about:blank' ? route.continue() : route.abort();
      });
      await context.addInitScript(() => {
        const state = window.__hold = {scrolls: [], setters: [], mounts: 0, badges: 0,
          retired: '.oq-updates,.oq-pull,.board-hold-tag,.board-updated,.board-viewed-pending,[data-board-held]'};
        const scroll = Element.prototype.scrollTo;
        Element.prototype.scrollTo = function(...args) {
          if (this.id === 'bcol' || this === document.scrollingElement) state.scrolls.push({args, stack: new Error().stack});
          return scroll.apply(this, args);
        };
        const prop = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollTop');
        Object.defineProperty(Element.prototype, 'scrollTop', {...prop, set(value) {
          if (this.id === 'bcol' || this === document.scrollingElement) state.setters.push({value, stack: new Error().stack});
          return prop.set.call(this, value);
        }});
        new MutationObserver(records => {
          for (const r of records) for (const n of r.addedNodes) if (n.nodeType === 1) {
            if (n.matches(state.retired) || n.querySelector(state.retired)) state.badges++;
            state.mounts += (n.matches('iframe') ? 1 : 0) + n.querySelectorAll('iframe').length;
          }
        }).observe(document, {childList: true, subtree: true});
      });
      const page = active = await context.newPage();
      page.on('pageerror', e => report.errors.push(`${id}: ${e.stack || e}`));
      const env = await fixture(page, documentMode);
      if (keyed) {
        const live = scenario === 'latest' ? require('./board-latest-footer.browser.cjs') :
          scenario === 'badges' ? require('./board-inline-badge-sync.browser.cjs') : require('./board-live-topics.browser.cjs');
        await live[scenario](env);
        if (scenario === 'editors') {
          // A genuine stream interruption still drives the connection indicator.
          const indicator = page.locator('.dwrap > .top #sse');
          assert.equal(await indicator.count(), 1);
          assert.equal(await indicator.evaluate(n => n.classList.contains('off')), false);
          const drop = await page.request.post(origin + '/update?op=disconnect');
          assert(drop.ok());
          await page.locator('.dwrap > .top #sse.off').waitFor({state: 'attached'});
          await noBadge(page);
          await page.waitForFunction(() => WsBoardState().jsonStats.snapshots > 1 &&
            document.querySelector('.dwrap > .top #sse:not(.off)'));
          await env.idle();
        }
        await noBadge(page);
        const stats = await page.evaluate(() => WsBoardState().jsonStats);
        assert(stats.deltas > 0);
        assert.deepEqual([stats.rejections, stats.downgrades, stats.fallback], [0, 0, 0]);
        console.log('PASS', scenario, stats.deltas, 'JSON deltas');
      } else {
        await navigation(browser, env, {id, width, theme, reduced, documentMode});
      }
      await context.close();
    }
    assert.deepEqual(report.errors, [], 'no browser page errors');
  } catch (e) {
    report.failure = {message: e.message, stack: e.stack};
    if (active && !active.isClosed()) {
      await active.screenshot({path: path.join(output, scenario + '-failure.png')}).catch(() => {});
      report.failure.dom = await active.evaluate(() => ({
        state: window.WsBoardState?.(), pill: document.querySelector('.wb-oq-top')?.outerHTML,
        scroll: document.querySelector('#bcol')?.scrollTop,
        topics: [...document.querySelectorAll('section.topic')].slice(0, 10).map(n =>
          [n.dataset.topic, n.getBoundingClientRect().top, n.getBoundingClientRect().height, n.className])
      })).catch(() => null);
      console.error(JSON.stringify([report.errors, report.failure.dom]));
    }
    throw e;
  } finally {
    fs.writeFileSync(path.join(output, keyed ? scenario + '-report.json' : 'browser-report.json'), JSON.stringify(report, null, 2) + '\n');
    await browser.close();
  }
})().catch(e => {console.error(e.stack || e); process.exitCode = 1;});

async function navigation(browser, {page, pill, section, scroll, update, idle}, {id, width, theme, reduced, documentMode}) {
  const answer = section('T02').locator('.opt[data-opt]').first();
  await answer.click();
  assert.equal(await answer.getAttribute('aria-pressed'), 'true');
  const refContext = await browser.newContext({viewport: {width, height: 900}, colorScheme: theme, reducedMotion: reduced ? 'reduce' : 'no-preference'});
  applyDefaultTimeouts(refContext);
  const ref = await refContext.newPage();
  await ref.goto(pathToFileURL(reference).href);
  await ref.evaluate(width => { if (width === 700) document.querySelector('#ttPage').className = 'page n'; }, width);
  async function capture(state, counts) {
    await idle();
    await noBadge(page);
    const full = path.join(output, `impl-${id}-${state}.png`);
    await page.screenshot({path: full});
    const box = await pill.boundingBox();
    if (await page.evaluate(() => window.__holdScroller().scrollTop <= 4)) { assert.equal(box, null, `${id} ${state}: capsule hidden at the top`); return; }
    assert(box, `${id} ${state}: home capsule is always visible outside overview`);
    assert.equal(box.height, 28, `${id} ${state}: capsule retains accepted 28px height`);
    const clip = {x: Math.max(0, box.x + box.width / 2 - 200), y: Math.max(0, box.y - 20), width: 400, height: 76};
    const implCrop = await page.screenshot({clip});
    await ref.evaluate(counts => tt.set(counts), counts);
    await ref.evaluate(() => Promise.all(document.getAnimations().filter(a =>
      Number.isFinite(a.effect.getTiming().iterations)).map(a => a.finished.catch(() => {}))));
    const rb = await ref.locator('#cap').boundingBox();
    const refCrop = await ref.screenshot({clip: {x: rb.x + rb.width / 2 - 200, y: rb.y - 20, width: 400, height: 76}});
    const refPath = path.join(output, `ref-${id}-${state}.png`);
    fs.writeFileSync(refPath, refCrop);
    const pair = await refContext.newPage();
    await pair.setViewportSize({width: 808, height: 104});
    await pair.setContent(`<body style="margin:0;background:${theme === 'dark' ? '#141518' : '#f3f3f0'};font:12px system-ui;color:${theme === 'dark' ? '#eee' : '#222'}"><div style="display:flex;gap:8px"><div>Implementation · ${id} · ${state}<br><img src="data:image/png;base64,${implCrop.toString('base64')}"></div><div>Accepted reference<br><img src="data:image/png;base64,${refCrop.toString('base64')}"></div></div></body>`);
    const sbs = path.join(output, `sbs-${id}-${state}.png`);
    await pair.screenshot({path: sbs});
    await pair.close();
    const layout = await page.evaluate(() => {
      const rect = n => { if (!n) return null; const r = n.getBoundingClientRect(); return {x: r.x, y: r.y, w: r.width, h: r.height}; };
      const s = window.__holdScroller();
      return {scroll: s.scrollTop, toolbar: rect(document.querySelector('.board-toolbar')), wrap: rect(document.querySelector('.oq-wrap.wb-oq-top')), scroller: rect(s === document.scrollingElement ? document.documentElement : s)};
    });
    report.screenshots.push({id, state, full, reference: refPath, sideBySide: sbs, box, layout});
    if (layout.scroller && !documentMode) assert(box.y >= layout.scroller.y - 0.5 && box.x >= layout.scroller.x - 0.5 && box.x + box.width <= layout.scroller.x + layout.scroller.w + 0.5, `${id} ${state}: capsule lies inside the card scroll area`);
    if (layout.wrap) assert(Math.abs(layout.wrap.h) < 0.5, `${id} ${state}: top pill wrapper stays zero-height`);
  }
  await page.evaluate(() => { __holdScroller().scrollTop = 0; });
  await idle();
  assert.equal(await pill.locator('.oq-arr').isVisible(), false, 'home arrow is hidden at idle top');
  await capture('idle-top', {upd: 0, open: 0, ans: 0});
  await page.evaluate(() => { __holdScroller().scrollTop = 20; });
  await pill.waitFor();
  assert.equal(await pill.locator('.oq-seg:visible').count(), 0);
  await capture('idle-scrolled', {upd: 0, open: 0, ans: 0});
  await scroll('T04');
  const panel = section('T04').locator('iframe.doc-frame').first();
  await panel.waitFor({state: 'attached'});
  const frame = await panel.elementHandle();
  for (const name of ['T04', 'T04', 'T05']) {
    const {label} = await update(name, 'label');
    assert.equal(await section(name).locator('.tophead .tname').first().textContent(), label);
    assert.deepEqual(await page.evaluate(() => WsBoardState().pending), []);
  }
  assert(await panel.evaluate((node, old) => old === node, frame), 'panel frame survives live updates');
  const chips = await pill.locator('.oq-seg:visible').evaluateAll(nodes =>
    nodes.map(n => ({kind: n.dataset.k, h: n.getBoundingClientRect().height, count: n.querySelector('.n').textContent})));
  assert.deepEqual(chips.map(c => c.kind), ['open', 'ans']);
  assert(chips.every(c => c.h > 0 && c.count === '1'), JSON.stringify(chips));
  const style = await pill.evaluate(n => [getComputedStyle(n).animationName, getComputedStyle(n).animationDuration]);
  assert.deepEqual(style, ['none', '0s']);
  const mounts = await page.evaluate(() => __hold.mounts);
  await capture('live-chips', {upd: 0, open: 1, ans: 1});
  assert.equal(await page.evaluate(() => __hold.mounts), mounts, 'static viewport has zero iframe mount churn');
  const before = await page.evaluate(() => ({setters: __hold.setters.length, scrolls: __hold.scrolls.length}));
  async function home() {
    await pill.locator('.oq-arr').click();
    await page.waitForFunction(() => __holdScroller().scrollTop <= 1);
    await idle();
    assert.equal(await answer.getAttribute('aria-pressed'), 'true', 'home preserves the T02 draft');
  }
  await home();
  const {homeWrites, homeScrolls} = await page.evaluate(b => ({
    homeWrites: __hold.setters.slice(b.setters), homeScrolls: __hold.scrolls.slice(b.scrolls)
  }), before);
  if (!documentMode) {
    assert(homeWrites.every(s => s.stack.includes('writeTop')), 'BoardViewport owns direct home scroll writes');
    const scroll = homeScrolls[0];
    if (scroll) assert.equal(scroll.args[0].behavior, 'smooth');
    else assert(homeWrites.some(s => s.value === 0), 'the home action reaches the top through the canvas');
  } else {
    assert.equal(homeWrites.length, 0, 'no keep compensation writer during document home navigation');
    assert(homeScrolls.length >= 1 && homeScrolls.every(s => s.args[0].top === 0), 'the navigation owner targets absolute zero');
    assert.equal(homeScrolls[0].args[0].behavior, 'instant', 'the reduced-motion document scroll uses instant behavior');
  }
  await capture('after-click', {upd: 0, open: 0, ans: 0});
  const first = await update('T01', 'label');
  assert.equal(await section('T01').locator('.tophead .tname').first().textContent(), first.label);
  assert.equal(await page.evaluate(() => __holdScroller().scrollTop), 0);
  await scroll('T04');
  await update('T04');
  assert.match(await section('T04').textContent(), /Live review update/, 'viewed notes arrive before navigation');
  await section('T05').evaluate(n => WsBoardAnchor.select(n));
  await idle();
  assert.match(await section('T04').textContent(), /Live review update/);
  async function overview() {
    await page.locator('.board-overview').click();
    await page.waitForFunction(() => document.documentElement.hasAttribute('data-overview') && !document.querySelector('[data-overview-motion]'));
    assert.equal(await pill.isVisible(), false, 'capsule hidden in overview');
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => !document.documentElement.hasAttribute('data-overview'));
    await idle();
  }
  await overview();
  if (id === '1440-light-reduced') {
    const note = section('T02').locator('.card.policy .note-toggle').first();
    await note.click();
    await page.waitForFunction(() => BoardPopupComposer.shared().getElement()?.contains(document.activeElement));
    const key = await page.evaluate(() => BoardPopupComposer.shared().currentTarget().key);
    await page.keyboard.insertText('typed navigation draft');
    await page.keyboard.press('Escape');
    await page.waitForFunction(k => WsBoardNotes.get(k)?.text === 'typed navigation draft', key);
    await scroll('T05');
    await update('T02');
    async function protectedDraft() {
      assert.deepEqual(await page.evaluate(() => WsBoardState().pending), [{key: 'T02', reason: 'edit'}]);
      assert.equal(await page.evaluate(k => WsBoardNotes.get(k)?.text, key), 'typed navigation draft');
      assert.equal(await section('T02').locator('.wb-csr-conflict').count(), 0);
      assert.doesNotMatch(await section('T02').textContent(), /Live review update/);
      await noBadge(page);
    }
    await protectedDraft();
    await pill.locator('.oq-seg[data-k="open"]').click();
    await page.waitForFunction(() => {
      const r = __topic('T01').getBoundingClientRect(), sr = __holdScroller().getBoundingClientRect();
      return r.top >= sr.top && r.bottom <= sr.bottom;
    });
    await idle();
    await protectedDraft();
    await scroll('T05');
    await home();
    await protectedDraft();
    await overview();
    await protectedDraft();
    await note.click();
    await page.evaluate(() => BoardPopupComposer.shared().discard());
    await page.waitForFunction(() => !WsBoardState().pending.length && __topic('T02').textContent.includes('Live review update'));
    assert.equal(await page.evaluate(k => WsBoardNotes.get(k), key), null);
  }
  if (await pill.locator('.oq-arr').isVisible()) await home();
  const far = documentMode ? 'T10' : 'T20';
  await update(far, 'log', true);
  assert.match(await section(far).textContent(), /Live review update/, 'an offscreen rise admits immediately');
  await update('NEW', 'log', true);
  assert.equal(await section('NEW').count(), 1);
  assert.equal(await page.locator('section.topic').first().getAttribute('data-topic'), 'NEW');
  await noBadge(page);
  report.cases.push({id, style, homeBehavior: homeScrolls[0]?.args[0].behavior || 'auto', mounts, status: 'PASS'});
  console.log('PASS', id, 'live updates, capsule geometry, counts, home, overview, protected draft, stable iframe');
  await refContext.close();
}
