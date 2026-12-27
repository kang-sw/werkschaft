// Run by TestBoardPanelFullscreenLiveBrowser against real board region events.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, updates] = process.argv.slice(2);
const budget = process.env.CI && !/^(false|0)$/i.test(process.env.CI) ? 30000 : 10000;

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const tab = await browser.newPage({ viewport: { width: 1440, height: 950 }, reducedMotion: 'reduce' });
    tab.setDefaultTimeout(budget);
    const errors = [];
    tab.on('pageerror', e => { errors.push(e.message); console.error('pageerror:', e.message); });
    await tab.goto(base + '/s/livesession');
    const active = tab.locator('iframe.sframe.on');
    await active.waitFor();
    const page = await (await active.elementHandle()).contentFrame();
    await page.waitForFunction(() => window.WsBoardAnchor?.free());
    await page.locator('section.topic[data-topic="fullscreen-repro"]').evaluate(el => window.WsBoardAnchor.select(el, { smooth: false }));
    await page.locator('#p1 iframe').waitFor();
    const panel = page.locator('#p1');
    await panel.locator('.entry-panel-tools > .d-max').click();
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
      window.sheetProbe = { shell, frame, width: shell.querySelector('.sheet-width'), maxLoss: [], scrim: document.querySelector('.bc-scrim'), removals: [], attrs: [], loads: 0, samples: [], run: true };
      const p = window.sheetProbe;
      frame.addEventListener('load', () => p.loads++);
      new MutationObserver(records => {
        for (const r of records) {
          if (r.type === 'attributes' && r.target === shell) p.attrs.push(r.attributeName);
          if (r.type === 'attributes' && r.target === p.scrim && r.attributeName === 'hidden' && r.oldValue === null) p.maxLoss.push('scrim hidden');
          if (r.type === 'attributes' && r.target === shell && r.attributeName === 'data-max' && r.oldValue !== null) p.maxLoss.push('max changed');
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
      const response = await tab.request.post(updates + '/?action=' + action);
      assert.equal(response.status(), 204);
    }
    for (const [action, marker] of [['log', 'New live log'], ['sibling', 'Sibling update']]) {
      await update(action);
      // A new log lands folded in a 1-line fold run, so its visible witness
      // is the run's summary preview rather than the (hidden) log body.
      const admitted = action === 'sibling'
        ? page.locator('#p2').getByText(marker, { exact: true })
        : page.locator('details.wb-lfold .wb-fpv').filter({ hasText: new RegExp('^' + marker + '$') });
      await admitted.waitFor();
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
      }, version).catch(async err => {
        console.error('stage state', await page.evaluate(() => ({ key: document.querySelector('#p1')?.dataset.key, same: sheetProbe.shell === document.querySelector('#p1'), max: document.querySelector('#p1')?.hasAttribute('data-max'), frames: [...document.querySelectorAll('#p1 .doc-frame')].map(f => ({ tag: f.tagName, key: f.dataset.docKey, next: f.wbNext, showing: f.wbShowing, classes: f.className })), callbacks: revealGate.callbacks.length, removals: sheetProbe.removals, panels: [...document.querySelectorAll('div.entry-panel')].map(p => [p.id,p.dataset.key]), updated: document.body.textContent.includes('Updated panel'), held: [...document.querySelectorAll('[data-board-held]')].map(n => n.dataset.topic), pending: document.querySelector('#board-pending')?.outerHTML })));
        throw err;
      });
      pending.push(await panel.locator('.doc-frame-next').elementHandle());
      assert.equal(await page.evaluate(() => sheetProbe.shell === document.querySelector('#p1')), true, 'updated version retains shell');
      assert.equal(await page.evaluate(() => sheetProbe.frame.isConnected && !sheetProbe.frame.classList.contains('doc-frame-next')), true, 'old frame stays connected and visible while loading');
      await page.evaluate(() => new Promise(resolve => revealGate.raf.call(window, () => revealGate.raf.call(window, resolve))));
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
    assert.match(await latest.locator('body').innerText(), /^Version 6\./, 'the loaded replacement contains the latest document');
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    const samples = await page.evaluate(() => { sheetProbe.run = false; return sheetProbe.samples; });
    assert.ok(samples.length >= 6, 'sampled visible frames throughout staging');
    assert.deepEqual(samples.filter(s => s.count !== 1 || !s.max || !s.scrim), [], 'every animation frame has one visible iframe, max shell and scrim');
    assert.equal(await page.evaluate(() => sheetProbe.shell === document.querySelector('#p1')), true);
    assert.equal(await pending[0].evaluate(f => f.classList.contains('doc-frame-next')), true, 'superseded version 4 was never revealed');
    assert.equal(await pending[1].evaluate(f => f.classList.contains('doc-frame-next')), true, 'superseded version 5 was never revealed');
    assert.deepEqual(await page.evaluate(() => sheetProbe.maxLoss), [], 'data-max and scrim never toggle during U/C');
    assert.equal(await page.evaluate(() => sheetProbe.width === document.querySelector('#p1 .sheet-width') && sheetProbe.width.isConnected), true, 'the sheet width control remains the same connected node');
    console.log('changed sheet: stable shell, old painted through staging, 3 rapid versions settle monotonically to 1 latest iframe');

    // Expose the sibling in the underlying topic while the sheet stays fixed.
    await page.locator('#p2').evaluate(p => p.scrollIntoView({ block: 'center' }));
    await page.waitForFunction(() => {
      const p = document.querySelector('#p2'), b = p.getBoundingClientRect();
      return window.wbHistory.rendered(p) && b.top < innerHeight && b.bottom > 0;
    });
    await update('sibling-held');
    await page.waitForFunction(() => window.wbPill.pending > 0);
    assert.equal(await page.locator('#p2').getAttribute('data-key'), 'entry:e3', 'the exposed sibling keeps its old bytes while its own change is deferred');
    assert.equal(await panel.getAttribute('data-max'), '', 'the sheet remains maximized during the sibling hold');
    await page.evaluate(() => window.wbPill.apply());
    await page.waitForFunction(() => document.querySelector('#p2')?.dataset.key === 'entry:e7');
    assert.equal(await page.evaluate(() => sheetProbe.shell === document.querySelector('#p1')), true);
    console.log('changed exposed sibling remains deferred until explicit apply');

    for (const [version, exit] of [[8, 'button'], [9, 'Escape']]) {
      // Pause the staged frame at its actual load event. Its production
      // fallback keeps the original deadline when the gate is released.
      await page.evaluate(() => {
        const gate = window.exitGate = { timer: window.setTimeout, frames: [], timers: [] };
        gate.load = e => {
          const f = e.target;
          if (f.tagName !== 'IFRAME' || !f.wbNext || !f.closest('#p1')) return;
          e.stopImmediatePropagation();
          gate.frames.push(f);
        };
        document.addEventListener('load', gate.load, true);
        window.setTimeout = function (fn, ms, ...args) {
          if (String(fn).includes('frameReveal(nf)')) {
            gate.timers.push({ fn, deadline: performance.now() + ms, args });
            return 0;
          }
          return gate.timer.call(window, fn, ms, ...args);
        };
      });
      await update('panel');
      await page.waitForFunction(v => {
        const p = document.querySelector('#p1'), f = p?.querySelector('.doc-frame-next');
        return p?.dataset.key === 'entry:e' + v && exitGate.frames.includes(f);
      }, version);
      const stage = await panel.locator('.doc-frame-next').elementHandle();
      const old = await panel.locator('iframe:not(.doc-frame-next)').elementHandle();
      const pair = await stage.evaluate(f => ({ key: f.dataset.docKey, srcdoc: f.dataset.srcdoc }));
      assert.equal(await stage.evaluate(f => !f.wbShowing && f.wbNext), true, 'load gate precedes reveal');
      if (exit === 'Escape') await page.locator('#p1 > .entry-panel-tools > .d-min').press('Escape');
      else await page.locator('#p1 > .entry-panel-tools > .d-min').click();
      await page.waitForFunction(() => !document.querySelector('#p1').hasAttribute('data-max'));
      assert.equal(await stage.evaluate(f => f.isConnected && f.wbNext), true, exit + ' keeps the admitted replacement pending');
      assert.equal(await stage.evaluate(f => f.style.width), '', 'exit releases fullscreen width before reveal');
      await page.evaluate(() => {
        const gate = exitGate;
        document.removeEventListener('load', gate.load, true);
        window.setTimeout = gate.timer;
        for (const t of gate.timers) gate.timer.call(window, t.fn, Math.max(0, t.deadline - performance.now()), ...t.args);
        for (const f of gate.frames) if (f.isConnected) f.dispatchEvent(new Event('load'));
      });
      await page.waitForFunction(v => {
        const frames = document.querySelectorAll('#p1 iframe');
        return frames.length === 1 && frames[0].dataset.docKey === 'entry:e' + v && !frames[0].classList.contains('doc-frame-next');
      }, version);
      assert.equal(await old.evaluate(f => f.isConnected), false, 'exit promotion removes the superseded iframe');
      assert.deepEqual(await panel.locator('iframe').evaluate(f => ({ key: f.dataset.docKey, srcdoc: f.dataset.srcdoc })), pair, 'ordinary panel shows the admitted identity pair');
      const promoted = await (await panel.locator('iframe').elementHandle()).contentFrame();
      assert.ok((await promoted.locator('body').innerText()).startsWith('Version ' + version + '.'), 'ordinary panel shows the new document');
      await panel.locator('.entry-panel-tools > .d-max').click();
      await page.waitForFunction(() => document.querySelector('#p1').hasAttribute('data-max'));
      assert.equal(await stage.evaluate(f => f.isConnected && !f.classList.contains('doc-frame-next')), true, 'reopen without a board event keeps the promoted iframe');
      assert.equal(await panel.locator('iframe').count(), 1);
      assert.equal(await panel.locator('.doc-frame-next').count(), 0);
      assert.deepEqual(await panel.locator('iframe').evaluate(f => ({ key: f.dataset.docKey, srcdoc: f.dataset.srcdoc })), pair, 'reopened sheet still shows the admitted identity pair');
      console.log(exit + ' during staged load settles and reopens version ' + version + ' without another board event');
    }

    await update('remove');
    await page.waitForFunction(() => !document.documentElement.hasAttribute('data-board-max'));
    assert.equal(await page.locator('.doc-frame-next').count(), 0, 'removal leaves no staged frame');
    assert.equal(await page.locator('.bc-scrim').evaluate(e => e.hidden), true);
    assert.deepEqual(errors, []);
    console.log('panel removal closes cleanly');
  } finally { await browser.close(); }
})().catch(err => { console.error(err); process.exitCode = 1; });
