'use strict';
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const [base, controls] = process.argv.slice(2);

const asks = [
  { id: 2, name: 'policy' },
  { id: 3, name: 'technical', row: true },
  { id: 4, name: 'announced', row: true },
  { id: 5, name: 'check', row: true }
];
const rows = asks.filter(ask => ask.row);
const cardKey = id => `item:${id}:why:card:0`;
const byKey = key => `.doc-frame[data-doc-key="${key}"]`;

async function run(browser) {
  const tab = await browser.newPage({ viewport: { width: 1440, height: 1400 }, reducedMotion: 'reduce' });
  applyDefaultTimeouts(tab);
  const errors = [];
  tab.on('pageerror', e => errors.push(e.message));
  await tab.goto(base + '/s/boardsession');
  const host = tab.locator('iframe.sframe.on');
  await host.waitFor();
  const page = await (await host.elementHandle()).contentFrame();

  const report = key => page.frameLocator('iframe' + byKey(key));
  const checkbox = id => page.locator(`#item-${id} label input[type="checkbox"]`);
  const scrollToKey = selector => page.waitForFunction(sel => {
    const el = document.querySelector(sel);
    if (!el) return false;
    el.scrollIntoView({ block: 'center' });
    return true;
  }, selector);
  // The runtime sets the height from the frame's own message, so a non-zero
  // inline height proves the document loaded, measured and reported.
  const mounted = async key => {
    const selector = byKey(key);
    await scrollToKey(selector);
    await page.waitForFunction(sel => {
      const all = document.querySelectorAll(sel), f = all[0];
      return all.length === 1 && f.tagName === 'IFRAME' && parseFloat(f.style.height) > 0 &&
        f.getBoundingClientRect().height > 0 && !f.wbNext && !f.wbOut;
    }, selector);
    return page.locator('iframe' + selector).elementHandle();
  };
  const current = (handle, key) => handle.evaluate((f, selector) => {
    const all = document.querySelectorAll(selector);
    return f.isConnected && all.length === 1 && all[0] === f;
  }, byKey(key));
  async function update(op) {
    const before = await page.evaluate(() => __wsBoardJsonStats.deltas);
    assert.equal((await fetch(controls + '?op=' + op)).status, 204);
    await page.waitForFunction(n => __wsBoardJsonStats.deltas > n, before);
    // Reading the page can stage an update behind the pill; release it.
    await page.evaluate(() => { if (wbPill.pending) wbPill.apply(); });
  }

  try {
    await page.waitForFunction(() => window.WsBoardAnchor?.select && window.__wsBoardJsonStats?.snapshots === 1);
    await page.locator('section.topic[data-topic="alpha"]').evaluate(el => WsBoardAnchor.select(el, { smooth: false }));

    // Every ask class mounts its view in a sandboxed frame with a real height.
    const frames = new Map();
    for (const ask of asks) {
      const key = cardKey(ask.id), frame = await mounted(key);
      frames.set(ask.id, frame);
      assert.deepEqual(await frame.evaluate(f => ({
        scripts: f.sandbox.contains('allow-scripts'), origin: f.sandbox.contains('allow-same-origin'),
        label: !!f.closest('label'), views: !!f.closest('.item-views')
      })), { scripts: true, origin: false, label: false, views: !!ask.row }, ask.name);
      await report(key).getByText('first ' + ask.id, { exact: true }).waitFor();
      // ws:act keeps its label and gives nothing to press.
      await report(key).getByText('Inert action ' + ask.id).waitFor();
      assert.equal(await report(key).locator('.wsact, [data-ws-act], [data-wsv-act-token]').count(), 0, ask.name + ' has no live action');
      assert.equal(await report(key).getByRole('button', { name: 'Inert action' }).count(), 0, ask.name + ' has no action button');
    }

    // A click inside the view stays inside it: the row's checkbox is not its
    // label's any more.
    for (const ask of asks) {
      const key = cardKey(ask.id), frame = frames.get(ask.id);
      const before = await frame.evaluate(f => parseFloat(f.style.height));
      await report(key).locator('.wsv-deep-trigger').click();
      await report(key).locator('.wsv-deep-trigger[aria-expanded="true"]').waitFor();
      await report(key).getByText('Folded detail ' + ask.id, { exact: true }).waitFor();
      await page.waitForFunction(([f, h]) => parseFloat(f.style.height) > h, [frame, before]);
      if (!ask.row) continue;
      await report(key).getByText('first ' + ask.id, { exact: true }).click();
      assert.equal(await checkbox(ask.id).isChecked(), false, ask.name + ' checkbox after clicks in the view');
    }

    // New prose and a new title leave the mounted frame, and the detail the
    // reader opened in it, alone.
    await update('prose');
    for (const ask of asks) {
      const card = page.locator('#item-' + ask.id), key = cardKey(ask.id);
      await card.getByText(`Open ${ask.name} prose`).waitFor();
      await card.getByText('Reworded ' + ask.id).waitFor();
      assert.equal(await current(frames.get(ask.id), key), true, ask.name + ' keeps its frame across a prose patch');
      assert.equal(await report(key).locator('.wsv-deep-trigger').getAttribute('aria-expanded'), 'true', ask.name + ' frame did not reload');
    }

    // A held row dims its view with the rest of the row until it is hovered.
    const opacity = (id, want) => page.waitForFunction(([selector, dim]) => {
      const value = Number(getComputedStyle(document.querySelector(selector)).opacity);
      return dim ? value < 1 : value === 1;
    }, [`#item-${id} > .item-views`, want === 'dim']);
    await tab.mouse.move(0, 0);
    for (const ask of rows) await opacity(ask.id, 'full');
    await update('hold');
    for (const ask of rows) {
      const row = page.locator(`#item-${ask.id}.wb-held`);
      await row.waitFor();
      await page.evaluate(() => document.activeElement?.blur());
      await tab.mouse.move(0, 0);
      await opacity(ask.id, 'dim');
      await row.locator('.title').hover();
      await opacity(ask.id, 'full');
      assert.equal(await current(frames.get(ask.id), cardKey(ask.id)), true, ask.name + ' keeps its frame when held');
    }
    await tab.mouse.move(0, 0);
    await update('unhold');
    for (const ask of rows) {
      await page.locator(`#item-${ask.id}:not(.wb-held)`).waitFor();
      await opacity(ask.id, 'full');
    }

    // A changed view replaces the frame under the same key.
    await update('view');
    for (const ask of asks) {
      const key = cardKey(ask.id), old = frames.get(ask.id);
      await scrollToKey(byKey(key));
      await page.waitForFunction(f => !f.isConnected, old);
      const next = await mounted(key);
      await report(key).getByText('second ' + ask.id, { exact: true }).waitFor();
      assert.equal(await report(key).getByText('first ' + ask.id, { exact: true }).count(), 0, ask.name + ' drops the old view');
      assert.equal(await current(next, key), true);
      if (ask.row) assert.equal(await checkbox(ask.id).isChecked(), false);
    }

    // Views in closed details wait as placeholders and mount when opened.
    const folded = await page.locator('.doc-frame[data-doc-key^="item:1:why:"]').evaluateAll(all => all.map(f => f.dataset.docKey));
    assert.equal(new Set(folded).size, folded.length, 'folded keys are unique: ' + folded);
    for (const surface of ['ask', 'answer', 'history']) {
      assert.ok(folded.some(key => key.startsWith(`item:1:why:${surface}:`)), `${surface} surface in ${folded}`);
    }
    for (const key of folded) {
      const placeholder = page.locator(byKey(key));
      // Open every outer fold but the view's own, outermost first.
      const outer = page.locator('details:not([open])').filter({ has: page.locator(byKey(key)) });
      while (await outer.count() > 1) {
        const fold = await outer.first().elementHandle();
        await outer.first().locator('> summary').click();
        await page.waitForFunction(d => d.open, fold);
      }
      assert.equal(await outer.count(), 1, key + ' starts inside closed details');
      const own = await outer.elementHandle(), summary = outer.locator('> summary');
      await summary.scrollIntoViewIfNeeded();
      // Two painted frames with the summary in view cover the runtime's own
      // observer and animation-frame passes.
      await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
      assert.deepEqual(await placeholder.evaluate(f => [f.tagName, !!f.dataset.srcdoc]), ['DIV', true], key + ' waits while closed');
      await summary.click();
      await page.waitForFunction(d => d.open, own);
      await mounted(key);
      await report(key).getByText('first 1', { exact: true }).waitFor();
      assert.equal(await report(key).locator('.wsact').count(), 0);
    }

    // The label still drives its checkbox, so the unchecked state above is
    // not an inert control. This stages an answer, so it runs last.
    for (const ask of rows) {
      await page.locator(`#item-${ask.id} label .title`).click();
      await page.waitForFunction(id => document.querySelector(`#item-${id} label input`).checked, ask.id);
    }
    assert.deepEqual(errors, []);
    console.log('ask-card views ok', JSON.stringify({ cards: asks.map(a => cardKey(a.id)), folded }));
  } catch (e) {
    console.error('ask-card diagnostics', errors, JSON.stringify(await page.evaluate(() => ({
      stats: window.__wsBoardJsonStats, pending: window.wbPill?.pending,
      frames: [...document.querySelectorAll('.doc-frame')].map(f => [f.tagName, f.dataset.docKey, f.style.height, !!f.closest('details:not([open])')])
    })), null, 1));
    throw e;
  }
}

(async () => {
  const browser = await chromium.launch();
  try { await run(browser); } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
