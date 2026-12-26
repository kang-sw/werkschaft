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
    more: prose.hasAttribute('data-more'), open: prose.hasAttribute('data-open'),
    button: !!btn,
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
      tab.on('response', r => { if (r.status() >= 400) console.log('HTTP ' + r.status() + ' ' + r.url()); });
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
      for (const r of list) assert(!r.more && !r.open && !r.button && r.fade === 'none' && r.height + 0.5 >= r.scroll, 'full reply: ' + JSON.stringify(r));
      assert(long.height > 5 * long.lh, 'long reply exceeds five lines');
      assert.equal(await page.locator('.wbupdate-reply-more').count(), 0);
      assert.equal(await page.locator('script[src*="/s/wbupdate-reply-"]').count(), 0);
      assert.equal(short.about, null, 'reply without about omits the strip');
      assert(long.about && long.about.oneLine && long.about.clipped && long.about.italic === 'italic' && long.about.text.includes('<b>fold</b>'), 'about strip: escaped, italic, one ellipsized line ' + JSON.stringify(long.about));
      assert(cut.cut && cut.cutLabel && cut.cutBesideJump, 'cut reply shows a labelled marker beside #eN ' + JSON.stringify(cut));
      assert(!long.cut && !short.cut && !medium.cut, 'uncut replies show no cut marker');
      const card = page.locator('.wbeffects').filter({ has: page.locator('.wbupdate-reply') }).first();
      await card.screenshot({ path: path.join(output, `reply-${theme}.png`) });

      const longBlock = page.locator('.wbupdate-reply').filter({ hasText: 'LONG-REPLY' }).first();
      for (const width of [480, 1280]) {
        await tab.setViewportSize({ width, height: 900 });
        if (!(await convo.isVisible())) await page.locator('#tabbar [data-tab="convo"], #conv-sys-group [data-tab-id="main"]').first().click();
        await frames(page);
        for (const r of await replies(page)) assert(!r.button && r.fade === 'none' && r.height + 0.5 >= r.scroll, 'resize keeps full reply: ' + JSON.stringify(r));
      }

      // Live insert: a fresh block stays fully visible without measurement.
      await resetMeter();
      await page.evaluate(() => {
        const src = [...document.querySelectorAll('.wbupdate-reply')].find(r => r.textContent.includes('LONG-REPLY'));
        const copy = src.cloneNode(true);
        copy.setAttribute('data-test-clone', '1');
        const prose = copy.querySelector('.wbupdate-reply-prose');
        prose.removeAttribute('data-more'); prose.removeAttribute('data-open');
        src.parentNode.appendChild(copy);
      });
      await frames(page);
      const inserted = (await replies(page)).find(r => r.clone);
      assert(inserted && !inserted.button && inserted.fade === 'none' && inserted.height + 0.5 >= inserted.scroll, 'inserted reply fully visible');
      metrics[theme + '.liveInsert'] = { replyMutations: (await meter()).muts };
      assert.equal(metrics[theme + '.liveInsert'].replyMutations, 0, 'insert needs no reply attribute mutations');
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

      // Idle: no animation frames requested by the reply code.
      await frames(page);
      await resetMeter();
      await page.evaluate(() => new Promise(r => setTimeout(r, 1000)));
      const idle = await page.evaluate(() => ({ raf: window.__replyMeter.raf, fromModule: window.__replyMeter.rafStacks.filter(s => s.includes('wbupdate-reply')).length, callers: [...new Set(window.__replyMeter.rafStacks.map(s => (s.split('\n')[2] || '').trim()))].slice(0, 5) }));
      metrics[theme + '.idle1s'] = idle;
      assert.equal(idle.fromModule, 0, 'reply code requests no idle frames');

      // The #eN chip is the jump: it focuses the board entry.
      await longBlock.locator('.wbupdate-reply-jump').click();
      await until(() => page.evaluate(j => !!document.activeElement && document.activeElement.id === j, long.jump), theme + ': #eN jump focuses the board entry');

      assert.deepEqual(errors, []);
      assert.deepEqual(consoleErrors, []);
      console.log(`PASS ${theme}: rails 22px, placement, no L, fully visible prose, zero expanders, escaped about, cut marker, resize + live insert full visibility, #eN jump`);
      await tab.close();
    }
    fs.writeFileSync(path.join(output, 'reply-metrics.json'), JSON.stringify(metrics, null, 2));
    console.log('METRICS ' + JSON.stringify(metrics));
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
