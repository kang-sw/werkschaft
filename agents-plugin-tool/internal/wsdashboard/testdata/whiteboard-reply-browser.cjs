// Run through TestWhiteboardReplyBrowser on a disposable daemon.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, output] = process.argv.slice(2);
const url = new URL(base);
assert(['localhost', '127.0.0.1', '[::1]'].includes(url.hostname) && url.port !== '29417');
async function activeSessionFrame(tab) {
  const deadline = Date.now() + 15000;
  while (Date.now() < deadline) {
    const el = tab.locator('iframe.sframe.on');
    if (await el.count()) {
      const handle = await el.elementHandle();
      const frame = handle && await handle.contentFrame();
      if (frame && await frame.locator('html').getAttribute('data-mode').catch(() => null) === 'history') return frame;
    }
    await new Promise(resolve => setTimeout(resolve, 40));
  }
  assert.fail('active production session frame did not reach history mode');
}
async function until(fn, label, ms = 8000) {
  const deadline = Date.now() + ms;
  let last;
  while (Date.now() < deadline) {
    last = await fn();
    if (last) return last;
    await new Promise(resolve => setTimeout(resolve, 30));
  }
  assert.fail(label + ' (last: ' + JSON.stringify(last) + ')');
}
// Two rendered frames with the page's own rAF, so ResizeObserver delivery ran.
const frames = page => page.evaluate(() => new Promise(r => window.__replyRaf(() => window.__replyRaf(() => r()))));
const replies = page => page.evaluate(() => [...document.querySelectorAll('.wbupdate-reply')].map(r => {
  const prose = r.querySelector('.wbupdate-reply-prose'), foot = r.querySelector('.wbupdate-reply-foot');
  const btn = r.querySelector('.wbupdate-reply-more'), cutEl = r.querySelector('.wbupdate-reply-cut'), aq = r.querySelector('.wbupdate-reply-aq');
  const R = r.getBoundingClientRect(), P = prose.getBoundingClientRect(), F = foot.getBoundingClientRect();
  const lh = parseFloat(getComputedStyle(prose).lineHeight);
  return {
    name: (prose.textContent.match(/[A-Z]+-REPLY/) || ['?'])[0], clone: r.hasAttribute('data-test-clone'),
    proseLeft: P.left - R.left, proseRight: R.right - P.right, footLeft: F.left - R.left, footRight: R.right - F.right,
    inRows: !!r.closest('.wbupdate-rows'), inWell: !!r.closest('.wbupdate-log-well'), lBadge: r.querySelectorAll('.wbupdate-l').length,
    more: prose.hasAttribute('data-more'), open: prose.hasAttribute('data-open'), expanded: btn.getAttribute('aria-expanded'),
    button: getComputedStyle(btn).display !== 'none' && btn.getBoundingClientRect().width > 0,
    fade: getComputedStyle(prose, '::after').content, height: P.height, lh, scroll: prose.scrollHeight,
    cut: !!cutEl && cutEl.getBoundingClientRect().width > 0 && getComputedStyle(cutEl).visibility !== 'hidden', cutLabel: cutEl ? cutEl.getAttribute('aria-label') : '',
    cutBesideJump: !!cutEl && cutEl.nextElementSibling === r.querySelector('.wbupdate-reply-jump'),
    jump: r.querySelector('.wbupdate-reply-jump') && r.querySelector('.wbupdate-reply-jump').getAttribute('data-wb-jump'),
    about: aq ? { text: aq.textContent, clipped: aq.scrollWidth > aq.clientWidth, oneLine: aq.getBoundingClientRect().height < 20, italic: getComputedStyle(aq).fontStyle } : null,
  };
}));
const byName = (list, name) => list.find(r => r.name === name && !r.clone);
const metrics = {};
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const theme of ['dark', 'light']) {
      const tab = await browser.newPage({ viewport: { width: 1280, height: 900 }, reducedMotion: 'reduce', locale: 'en-US', colorScheme: theme });
      tab.setDefaultTimeout(15000);
      const errors = [], consoleErrors = [];
      let requests = 0;
      // The fixture daemon runs no lock or alert-history service; their 503s
      // during the longer resize phase are unrelated to replies.
      tab.on('console', m => { if (m.type() === 'error' && !/\/api\/(locks|alerts\/history)\b/.test(m.location().url || '')) consoleErrors.push(m.text() + ' ' + JSON.stringify(m.location())); });
      tab.on('pageerror', e => errors.push(e.message));
      tab.on('request', () => { requests++; });
      await tab.route('**/favicon.ico', route => route.fulfill({ status: 204 }));
      await tab.goto(base + '/s/boardsession');
      const page = await activeSessionFrame(tab);
      const convo = page.locator('#convo');
      if (!(await convo.isVisible())) await page.locator('#tabbar [data-tab="convo"], #conv-sys-group [data-tab-id="main"]').first().click();
      await convo.waitFor({ state: 'visible' });
      await tab.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme);
      await page.evaluate(t => document.documentElement.setAttribute('data-theme', t), theme);
      await page.locator('.wbupdate-reply').nth(3).waitFor({ state: 'attached' });
      // Meter installed after load: layout reads, rAF requests (with callers),
      // and attribute/child mutations inside reply blocks.
      await page.evaluate(() => {
        const w = window, M = w.__replyMeter = { reads: 0, moduleReads: 0, raf: 0, rafStacks: [], muts: 0 };
        const read = () => { M.reads++; if (String(new Error().stack).includes('wbupdate-reply')) M.moduleReads++; };
        const raf = w.requestAnimationFrame.bind(w);
        w.__replyRaf = raf;
        w.requestAnimationFrame = cb => { M.raf++; M.rafStacks.push(String(new Error().stack)); return raf(cb); };
        for (const [proto, names] of [[Element.prototype, ['scrollHeight', 'clientHeight', 'scrollWidth', 'clientWidth']], [HTMLElement.prototype, ['offsetHeight', 'offsetWidth', 'offsetTop', 'offsetLeft']]]) {
          for (const n of names) {
            const d = Object.getOwnPropertyDescriptor(proto, n);
            Object.defineProperty(proto, n, { configurable: true, get() { read(); return d.get.call(this); } });
          }
        }
        const rect = Element.prototype.getBoundingClientRect;
        Element.prototype.getBoundingClientRect = function () { read(); return rect.call(this); };
        const cs = w.getComputedStyle;
        w.getComputedStyle = function (...a) { read(); return cs.apply(this, a); };
        new MutationObserver(rs => { for (const r of rs) if (r.target.closest && r.target.closest('.wbupdate-reply')) M.muts++; })
          .observe(document.documentElement, { attributes: true, childList: true, subtree: true });
      });
      await until(async () => (byName(await replies(page), 'LONG-REPLY') || {}).more, theme + ': long reply gets data-more from the clamp module');
      await frames(page);
      const meter = () => page.evaluate(() => ({ ...window.__replyMeter, rafStacks: undefined }));
      const resetMeter = () => page.evaluate(() => Object.assign(window.__replyMeter, { reads: 0, moduleReads: 0, raf: 0, rafStacks: [], muts: 0 }));

      let list = await replies(page);
      assert.equal(list.length, 4, 'four reply blocks');
      for (const r of list) {
        for (const k of ['proseLeft', 'proseRight', 'footLeft', 'footRight']) assert(Math.abs(r[k] - 22) <= 0.5, `${theme} ${r.name}: ${k} rail is 22px, got ${r[k]}`);
        assert(r.inRows && !r.inWell, `${r.name}: inside .wbupdate-rows, never a log well`);
        assert.equal(r.lBadge, 0, `${r.name}: no L badge`);
        assert(r.jump && /^e\d+$/.test(r.jump), `${r.name}: #eN jump present`);
      }
      const long = byName(list, 'LONG-REPLY'), short = byName(list, 'SHORT-REPLY'), medium = byName(list, 'MEDIUM-REPLY'), cut = byName(list, 'CUT-REPLY');
      assert(long.more && long.button && long.fade !== 'none' && long.expanded === 'false', 'long reply: fade and expander on overflow ' + JSON.stringify(long));
      assert(Math.abs(long.height - 5 * long.lh) <= 1, 'long reply clamps to five lines ' + JSON.stringify(long));
      assert(!short.more && !short.button && short.fade === 'none', 'short reply: no fade, no expander ' + JSON.stringify(short));
      assert.equal(short.about, null, 'reply without about omits the strip');
      assert(long.about && long.about.oneLine && long.about.clipped && long.about.italic === 'italic' && long.about.text.includes('<b>fold</b>'), 'about strip: escaped, italic, one ellipsized line ' + JSON.stringify(long.about));
      assert(cut.cut && cut.cutLabel && cut.cutBesideJump, 'cut reply shows a labelled marker beside #eN ' + JSON.stringify(cut));
      assert(!long.cut && !short.cut && !medium.cut, 'uncut replies show no cut marker');
      assert(!medium.more && !medium.button && medium.scroll <= 5 * medium.lh + 1, 'medium reply fits at 1280 ' + JSON.stringify(medium));
      const card = page.locator('.wbeffects').filter({ has: page.locator('.wbupdate-reply') }).first();
      await card.screenshot({ path: path.join(output, `reply-${theme}.png`) });

      // Toggle: writes only (aria-expanded + data-open), no layout read in
      // the click task, no navigation, no request.
      await resetMeter();
      const req0 = requests;
      const clickReads = await page.evaluate(() => {
        const btn = [...document.querySelectorAll('.wbupdate-reply')].find(r => r.textContent.includes('LONG-REPLY')).querySelector('.wbupdate-reply-more');
        const before = window.__replyMeter.reads, muts = window.__replyMeter.muts;
        btn.click();
        return { reads: window.__replyMeter.reads - before, sameTaskMutRecordsPending: window.__replyMeter.muts - muts };
      });
      await frames(page);
      const toggleMeter = await meter();
      // Module reads happen only inside ResizeObserver delivery, after layout;
      // other reads/rAF in the window belong to existing conversation code.
      metrics[theme + '.toggle'] = { clickTaskLayoutReads: clickReads.reads, moduleReadsAfterLayout: toggleMeter.moduleReads, pageReadsAllCode: toggleMeter.reads, replyMutations: toggleMeter.muts, pageRafAllCode: toggleMeter.raf, requests: requests - req0 };
      list = await replies(page);
      const opened = byName(list, 'LONG-REPLY');
      assert(opened.open && opened.expanded === 'true' && opened.button && opened.fade === 'none' && opened.height > 5 * opened.lh + 1, 'expanded long reply ' + JSON.stringify(opened));
      assert.equal(clickReads.reads, 0, 'toggle click reads no layout');
      assert.equal(toggleMeter.muts, 2, 'toggle writes exactly aria-expanded and data-open');
      assert(toggleMeter.moduleReads <= 3, 'one post-layout measurement of the toggled reply ' + toggleMeter.moduleReads);
      assert.equal(requests - req0, 0, 'toggle requests nothing');
      await card.screenshot({ path: path.join(output, `reply-${theme}-open.png`) });
      // Real pointer and keyboard input on the expander never navigate.
      const longBlock = page.locator('.wbupdate-reply').filter({ hasText: 'LONG-REPLY' }).first();
      const btn = longBlock.locator('.wbupdate-reply-more');
      await btn.click();
      assert.equal(await btn.getAttribute('aria-expanded'), 'false');
      await btn.focus();
      await tab.keyboard.press('Enter');
      assert.equal(await btn.getAttribute('aria-expanded'), 'true');
      await tab.keyboard.press('Space');
      assert.equal(await btn.getAttribute('aria-expanded'), 'false');
      await frames(page);
      await new Promise(r => setTimeout(r, 250));
      const nav = await page.evaluate(j => ({ active: document.activeElement && document.activeElement.className, status: [...document.querySelectorAll('.wbupdate-status')].map(s => s.textContent).join('') , focusedTarget: !!document.activeElement && document.activeElement.id === j }), long.jump);
      assert(nav.active === 'wbupdate-reply-more' && !nav.status && !nav.focusedTarget, 'expander never navigates ' + JSON.stringify(nav));

      // Resize recomputes: narrow until the medium reply's content passes the
      // clamp, then back.
      let narrow = null;
      await resetMeter();
      for (const width of [900, 720, 600, 480, 400, 360]) {
        await tab.setViewportSize({ width, height: 900 });
        if (!(await convo.isVisible())) await page.locator('#tabbar [data-tab="convo"], #conv-sys-group [data-tab-id="main"]').first().click();
        await frames(page);
        const m = byName(await replies(page), 'MEDIUM-REPLY');
        if (m.scroll > 5 * m.lh + 1) { narrow = width; break; }
      }
      assert(narrow, 'medium reply overflows at some narrow width');
      await until(async () => { const m = byName(await replies(page), 'MEDIUM-REPLY'); return m.more && m.button && m.fade !== 'none'; }, 'narrow resize reveals medium expander');
      await frames(page);
      metrics[theme + '.resizeNarrow'] = { narrowWidth: narrow, replyMutations: (await meter()).muts, moduleReads: (await meter()).moduleReads };
      await resetMeter();
      await tab.setViewportSize({ width: 1280, height: 900 });
      if (!(await convo.isVisible())) await page.locator('#tabbar [data-tab="convo"], #conv-sys-group [data-tab-id="main"]').first().click();
      await until(async () => { const m = byName(await replies(page), 'MEDIUM-REPLY'); return !m.more && !m.button; }, 'wide resize hides medium expander again');
      await frames(page);
      metrics[theme + '.resizeWide'] = { replyMutations: (await meter()).muts };
      assert.equal(metrics[theme + '.resizeNarrow'].replyMutations, 2, 'narrowing writes only the medium data-more and expander');
      assert.equal(metrics[theme + '.resizeWide'].replyMutations, 2, 'widening clears only the medium data-more and expander');
      await resetMeter();
      await tab.setViewportSize({ width: 1270, height: 900 });
      await frames(page); await frames(page);
      metrics[theme + '.resizeNoChange'] = { replyMutations: (await meter()).muts };
      assert.equal(metrics[theme + '.resizeNoChange'].replyMutations, 0, 'a resize that changes no overflow writes nothing');
      await tab.setViewportSize({ width: 1280, height: 900 });

      // Live insert: a fresh block (server markup state) gets the clamp.
      await resetMeter();
      await page.evaluate(() => {
        const src = [...document.querySelectorAll('.wbupdate-reply')].find(r => r.textContent.includes('LONG-REPLY'));
        const copy = src.cloneNode(true);
        copy.setAttribute('data-test-clone', '1');
        const prose = copy.querySelector('.wbupdate-reply-prose');
        prose.removeAttribute('data-more'); prose.removeAttribute('data-open');
        const b = copy.querySelector('.wbupdate-reply-more'); b.hidden = true; b.setAttribute('aria-expanded', 'false');
        src.parentNode.appendChild(copy);
      });
      await until(() => page.evaluate(() => { const c = document.querySelector('[data-test-clone] .wbupdate-reply-prose'); return !!c && c.hasAttribute('data-more') && !c.closest('.wbupdate-reply').querySelector('.wbupdate-reply-more').hidden; }), 'inserted reply gets the clamp');
      await frames(page);
      metrics[theme + '.liveInsert'] = { replyMutations: (await meter()).muts };
      assert.equal(metrics[theme + '.liveInsert'].replyMutations, 2, 'an inserted reply gets exactly data-more and its expander');
      await page.evaluate(() => document.querySelector('[data-test-clone]').remove());

      // Unrelated churn (a streaming-bubble-like subtree) does no reply work.
      await resetMeter();
      await page.evaluate(() => {
        const host = document.querySelector('#convo') || document.body;
        for (let i = 0; i < 20; i++) { const d = document.createElement('div'); d.className = 'msg'; d.innerHTML = '<div class="bub md"><p>stream ' + i + '</p></div>'; host.appendChild(d); d.remove(); }
      });
      await frames(page);
      const churn = await meter();
      metrics[theme + '.unrelatedChurn'] = { moduleReads: churn.moduleReads, replyMutations: churn.muts };
      assert.equal(churn.moduleReads + churn.muts, 0, 'unrelated mutations neither measure nor write replies');

      // Idle: no animation frames requested by the clamp module.
      await frames(page);
      await resetMeter();
      await page.evaluate(() => new Promise(r => setTimeout(r, 1000)));
      const idle = await page.evaluate(() => ({ raf: window.__replyMeter.raf, fromModule: window.__replyMeter.rafStacks.filter(s => s.includes('wbupdate-reply')).length, callers: [...new Set(window.__replyMeter.rafStacks.map(s => (s.split('\n')[2] || '').trim()))].slice(0, 5) }));
      metrics[theme + '.idle1s'] = idle;
      assert.equal(idle.fromModule, 0, 'clamp module requests no idle frames');

      // The #eN chip is the jump: it focuses the board entry.
      await longBlock.locator('.wbupdate-reply-jump').click();
      await until(() => page.evaluate(j => !!document.activeElement && document.activeElement.id === j, long.jump), theme + ': #eN jump focuses the board entry');

      assert.deepEqual(errors, []);
      assert.deepEqual(consoleErrors, []);
      console.log(`PASS ${theme}: rails 22px, placement, no L, clamp/fade/expander only on overflow, escaped about, cut marker, toggle w/o navigation, resize + live insert recompute, #eN jump`);
      await tab.close();
    }
    fs.writeFileSync(path.join(output, 'reply-metrics.json'), JSON.stringify(metrics, null, 2));
    console.log('METRICS ' + JSON.stringify(metrics));
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
