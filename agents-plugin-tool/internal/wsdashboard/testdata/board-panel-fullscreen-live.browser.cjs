// Run by TestBoardPanelFullscreenLiveBrowser against real board region events.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2];
const budget = process.env.CI && !/^(false|0)$/i.test(process.env.CI) ? 30000 : 10000;

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 950 }, reducedMotion: 'reduce' });
    page.setDefaultTimeout(budget);
    const errors = [];
    page.on('pageerror', e => { errors.push(e.message); console.error('pageerror:', e.message); });
    await page.goto(base + '/s/wbfull');
    await page.waitForFunction(() => window.WsBoardAnchor?.free());
    await page.locator('section.topic[data-topic="fullscreen-repro"]').evaluate(el => window.WsBoardAnchor.select(el, { smooth: false }));
    await page.locator('#p1 iframe').waitFor();
    const panel = page.locator('#p1');
    await panel.locator('summary > .d-max').click();
    const source = await (await panel.locator('iframe').elementHandle()).contentFrame();
    await source.waitForFunction(() => document.documentElement.hasAttribute('data-wb-max'));
    await source.evaluate(() => {
      window.sheetMarker = 'interactive state';
      const scroller = document.createElement('div');
      scroller.id = 'scroll-probe';
      scroller.style.cssText = 'height:120px;overflow:auto';
      scroller.innerHTML = '<div style="height:1000px">Interactive scrolling content</div>';
      document.body.prepend(scroller);
      scroller.scrollTop = 230;
    });
    const scroll = await source.evaluate(() => document.querySelector('#scroll-probe').scrollTop);
    assert.ok(scroll > 0, 'the fullscreen document is scrollable');
    await page.evaluate(() => {
      const shell = document.querySelector('#p1'), frame = shell.querySelector('iframe');
      window.sheetProbe = { shell, frame, scrim: document.querySelector('.bc-scrim'), removals: [], attrs: [], loads: 0, samples: [], run: true };
      const p = window.sheetProbe;
      frame.addEventListener('load', () => p.loads++);
      new MutationObserver(records => {
        for (const r of records) {
          if (r.type === 'attributes' && r.target === shell) p.attrs.push(r.attributeName);
          if (r.type === 'attributes' && r.target === p.scrim && p.scrim.hidden) p.removals.push('scrim hidden');
          for (const n of r.removedNodes) {
            if (n === shell || n === frame || n.contains?.(shell) || n.contains?.(frame)) p.removals.push(n.nodeName);
          }
        }
      }).observe(document.body, { childList: true, subtree: true, attributes: true, attributeOldValue: true });
      function sample() {
        if (!p.run) return;
        const visible = [...shell.querySelectorAll('iframe:not(.doc-frame-next)')].filter(f => {
          const b = f.getBoundingClientRect(), s = getComputedStyle(f);
          return f.isConnected && b.width > 0 && b.height > 0 && s.visibility === 'visible' && s.opacity === '1';
        });
        p.samples.push({ count: visible.length, max: shell.hasAttribute('data-max'), scrim: !p.scrim.hidden });
        requestAnimationFrame(sample);
      }
      requestAnimationFrame(sample);
    });
    async function update(action) {
      const response = await page.request.post(base + '/s/wbfull/update?action=' + action);
      assert.equal(response.status(), 204);
    }
    for (const [action, marker] of [['log', 'New live log'], ['sibling', 'Sibling update']]) {
      await update(action);
      await page.getByText(marker, { exact: true }).waitFor();
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      assert.deepEqual(await page.evaluate(() => ({
        shell: sheetProbe.shell === document.querySelector('#p1'),
        frame: sheetProbe.frame === document.querySelector('#p1 iframe'),
        removals: sheetProbe.removals, attrs: sheetProbe.attrs, loads: sheetProbe.loads,
      })), { shell: true, frame: true, removals: [], attrs: [], loads: 0 }, action + ' leaves the entire sheet untouched');
      assert.equal(await source.evaluate(() => window.sheetMarker), 'interactive state');
      assert.equal(await source.evaluate(() => document.querySelector('#scroll-probe').scrollTop), scroll);
    }
    console.log('unchanged sheet: identical shell/frame, zero removal/reparent/attribute/load events, preserved scroll and interactive marker');

    // Gate only the production reveal callbacks. Loading and ordinary rAF
    // sampling keep running, so each superseding admission has a known pending
    // boundary, independent of browser speed. Release uses the original rAF.
    await page.evaluate(() => {
      window.revealGate = { raf: window.requestAnimationFrame, timer: window.setTimeout, callbacks: [] };
      window.requestAnimationFrame = function (fn) {
        if (String(fn).includes('frameReveal(f)')) { revealGate.callbacks.push(fn); return 0; }
        return revealGate.raf.call(window, fn);
      };
      window.setTimeout = function (fn, ms, ...args) {
        if (String(fn).includes('frameReveal(nf)')) return 0;
        return revealGate.timer.call(window, fn, ms, ...args);
      };
    });
    const pending = [];
    for (const version of [4, 5, 6]) {
      await update('panel');
      await page.waitForFunction(v => {
        const p = document.querySelector('#p1'), f = p?.querySelector('.doc-frame-next');
        return p?.dataset.key === 'entry:e' + v && f?.wbShowing;
      }, version);
      pending.push(await panel.locator('.doc-frame-next').elementHandle());
      assert.equal(await page.evaluate(() => sheetProbe.shell === document.querySelector('#p1')), true, 'updated version retains shell');
      assert.equal(await page.evaluate(() => sheetProbe.frame.isConnected && !sheetProbe.frame.classList.contains('doc-frame-next')), true, 'old frame stays connected and visible while loading');
      await page.evaluate(() => new Promise(resolve => revealGate.raf(() => revealGate.raf(resolve))));
    }
    assert.equal(await pending[0].evaluate(f => f.isConnected), false, 'superseded version 4 discarded');
    assert.equal(await pending[1].evaluate(f => f.isConnected), false, 'superseded version 5 discarded');
    await page.evaluate(() => {
      requestAnimationFrame = revealGate.raf;
      setTimeout = revealGate.timer;
      for (const fn of revealGate.callbacks) revealGate.raf.call(window, fn);
    });
    await page.waitForFunction(() => document.querySelector('#p1 iframe')?.dataset.docKey === 'entry:e6' && document.querySelectorAll('#p1 iframe').length === 1 && !document.querySelector('#p1 .doc-frame-next'));
    const latest = await (await panel.locator('iframe').elementHandle()).contentFrame();
    await latest.getByText('Version 6.', { exact: true }).waitFor();
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    const samples = await page.evaluate(() => { sheetProbe.run = false; return sheetProbe.samples; });
    assert.ok(samples.length >= 6, 'sampled visible frames throughout staging');
    assert.deepEqual(samples.filter(s => s.count !== 1 || !s.max || !s.scrim), [], 'every animation frame has one visible iframe, max shell and scrim');
    assert.equal(await page.evaluate(() => sheetProbe.shell === document.querySelector('#p1')), true);
    assert.equal(await pending[0].evaluate(f => f.classList.contains('doc-frame-next')), true, 'superseded version 4 was never revealed');
    assert.equal(await pending[1].evaluate(f => f.classList.contains('doc-frame-next')), true, 'superseded version 5 was never revealed');
    console.log('changed sheet: stable shell, old painted through staging, 3 rapid versions settle monotonically to 1 latest iframe');

    await update('remove');
    await page.waitForFunction(() => !document.documentElement.hasAttribute('data-board-max'));
    assert.equal(await page.locator('.doc-frame-next').count(), 0, 'removal leaves no staged frame');
    assert.equal(await page.locator('.bc-scrim').evaluate(e => e.hidden), true);
    assert.deepEqual(errors, []);
    console.log('panel removal closes cleanly');
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
