// Run through TestBoardFrameResidencyBrowser, against a disposable fixture
// session. A tall open topic renders every latest panel open. The first
// history window admits a bounded share of them; a never-measured
// placeholder reserves its band; once the history holds them all, only
// frames near the view mount, and scrolling to a far panel mounts its frame.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, total] = process.argv.slice(2);
const SEL = 'section.topic[data-topic="tall"]', FRAMES = SEL + ' .doc-frame[data-srcdoc]';

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, locale: 'en-US', reducedMotion: 'reduce' });
    const tab = await context.newPage(), errors = [];
    tab.on('pageerror', e => errors.push(e.message));
    await tab.goto(base + '/s/boardsession');
    const host = tab.locator('iframe.sframe.on');
    await host.waitFor({ state: 'visible' });
    const page = await (await host.elementHandle()).contentFrame();
    await page.locator(SEL).waitFor({ state: 'attached' });
    await page.waitForFunction(sel => {
      const h = document.querySelector(sel + ' .wb-history');
      return h && h._wbHistoryBound && !h._wbHistoryFilling && !h._wbHistoryPending.length;
    }, SEL);
    // Every frame inside the NEAR band (a viewport above and below the
    // view) mounts; frames beyond it stay placeholders.
    const nearMounted = () => page.waitForFunction(sel => {
      const all = [...document.querySelectorAll(sel)];
      return all.some(f => f.tagName === 'IFRAME') && all.every(f => {
        const r = f.getBoundingClientRect();
        return f.tagName === 'IFRAME' || r.bottom < -innerHeight || r.top > 2 * innerHeight;
      });
    }, FRAMES);
    const census = () => page.evaluate(sel => {
      const all = [...document.querySelectorAll(sel + ' .doc-frame[data-srcdoc]')], far = all.filter(f => f.tagName !== 'IFRAME');
      return { panels: [...document.querySelectorAll(sel + ' details.entry-panel')].map(d => d.open), frames: all.length,
        mounted: all.length - far.length, far: far.map(f => f.getAttribute('data-doc-key')) };
    }, SEL);

    // The first window admits a bounded share of the open panels.
    await nearMounted();
    const load = await census();
    assert(load.panels.length >= 1 && load.panels.length < +total, 'first window is bounded ' + JSON.stringify(load));
    assert(load.panels.every(Boolean), 'latest panels render open ' + JSON.stringify(load));

    // A never-measured placeholder reserves the frame band; a kept height
    // (style) wins. Probed on an inert hidden pair, never a mount candidate.
    const reserve = await page.evaluate(sel => {
      const box = document.createElement('div');
      box.hidden = true;
      box.innerHTML = '<div class="doc-frame" data-srcdoc=""></div><div class="doc-frame" data-srcdoc="" style="height: 90px"></div>';
      document.querySelector(sel).appendChild(box);
      const out = [...box.children].map(n => getComputedStyle(n).minHeight);
      box.remove();
      return out;
    }, SEL);
    assert.deepEqual(reserve, ['240px', '0px'], 'unmeasured placeholder reserve');

    // Load the older panels, one explicit page per click, so the row holds
    // every panel: all render open, and frames far from the view stay
    // placeholders.
    for (let i = 0; await page.locator(SEL + ' .history-gap [data-load="up"]').count(); i++) {
      assert(i < 20, 'history gap ends');
      const before = (await census()).panels.length;
      await page.locator(SEL + ' .history-gap [data-load="up"]').first().click();
      await page.waitForFunction(([sel, n]) => document.querySelectorAll(sel + ' .entry-panel').length > n &&
        !document.querySelector(sel + ' .history-gap[data-loading]'), [SEL, before]);
    }
    await nearMounted();
    const all = await census();
    assert.equal(all.panels.length, +total, 'one panel per version');
    assert(all.panels.every(Boolean), 'every latest panel renders open ' + JSON.stringify(all));
    assert.equal(all.frames, +total, 'one frame per panel');
    assert(all.mounted < all.frames && all.far.length > 0, 'far frames stay unmounted ' + JSON.stringify(all));

    // Bringing the farthest placeholder into view mounts its frame (scrolled
    // again while frames above it land).
    const key = all.far[all.far.length - 1];
    await page.waitForFunction(k => {
      const f = document.querySelector(`[data-doc-key="${k}"]`);
      if (!f || f.tagName === 'IFRAME') return !!f;
      const r = f.getBoundingClientRect();
      if (r.top < 0 || r.bottom > innerHeight) f.scrollIntoView({ block: 'center' });
      return false;
    }, key);
    assert.deepEqual(errors, [], 'no browser errors');
    console.log(`frame residency: PASS (load ${load.mounted}/${load.panels.length} of ${total}; full ${all.mounted}/${all.frames} mounted)`);
  } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
