// args: base-url ids-json. Cross-topic re:#pN chips on the whiteboard:
// clicking a resolved chip in topic "plan" scrolls and flashes the pinned
// panel version in another topic without auto-expanding it, across loaded,
// history-gap, deferred-template, and lazy-fetched destinations.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, idsJSON] = process.argv.slice(2);
const ids = JSON.parse(idsJSON);
const errors = [];

const card = (p, id) => p.evaluate(id => {
  const a = document.getElementById(id), d = a && a.querySelector(':scope > .entry-panel');
  if (!d) return null;
  const r = d.getBoundingClientRect();
  return {
    tag: d.tagName,
    open: window.wbPanel.isOpen(d),
    flash: d.classList.contains('flash'),
    inView: r.top >= 0 && r.top < innerHeight,
    topic: a.closest('section.topic')?.getAttribute('data-topic') || '',
  };
}, id);
const clearFlash = p => p.evaluate(() => document.querySelectorAll('.flash').forEach(n => n.classList.remove('flash')));
async function clickChip(p, from, jump) {
  const chip = p.locator(`#${from} .wb-rechip`);
  await chip.scrollIntoViewIfNeeded();
  assert.equal(await chip.getAttribute('data-jump'), jump, `${from} chip target`);
  await chip.click();
}

(async () => {
  const b = await chromium.launch();
  try {
    // 1. Eager board: loaded other topic, history-gap other topic, deferred closed topic.
    let p = await b.newPage({ viewport: { width: 900, height: 800 }, colorScheme: 'dark' });
    p.on('pageerror', e => errors.push(e.message));
    await p.goto(base + '/');
    await p.waitForSelector(`#${ids.chipLoaded} .wb-rechip`);

    // 1a. Loaded destination panel in topic "design": fold it first, then click chip in "plan".
    await p.evaluate(id => {
      const d = document.getElementById(id).querySelector(':scope > .entry-panel');
      window.wbPanel.setOpen(d, false);
    }, ids.loadedPanel);
    assert.equal((await card(p, ids.loadedPanel)).open, false, 'loaded destination folded before click');
    await clearFlash(p);
    await clickChip(p, ids.chipLoaded, ids.loadedPanel);
    await p.waitForFunction(id => !!document.querySelector('[id="' + id + '"] > .entry-panel.flash'), ids.loadedPanel, { timeout: 5000 });
    let loaded = await card(p, ids.loadedPanel);
    assert(loaded && loaded.topic === 'design' && loaded.flash && loaded.inView && loaded.open === false, `eager cross-topic loaded: ${JSON.stringify(loaded)}`);

    // 1b. History-gap destination panel in topic "design": starts absent from live DOM.
    assert.equal(await card(p, ids.gapPanel), null, 'gap destination starts inert in template');
    const gapServedOpen = await p.evaluate(id => {
      for (const t of document.querySelectorAll('template[data-history-gap]')) {
        const d = t.content.querySelector('[id="' + id + '"] .entry-panel');
        if (d) return d.hasAttribute('data-open');
      }
      return null;
    }, ids.gapPanel);
    assert.notEqual(gapServedOpen, null, 'gap destination found in inert gap template');
    await clearFlash(p);
    await clickChip(p, ids.chipGap, ids.gapPanel);
    await p.waitForFunction(id => !!document.querySelector('[id="' + id + '"] > .entry-panel.flash'), ids.gapPanel, { timeout: 5000 });
    let gap = await card(p, ids.gapPanel);
    assert(gap && gap.topic === 'design' && gap.flash && gap.inView && gap.open === gapServedOpen, `eager cross-topic gap: ${JSON.stringify(gap)}`);

    // 1c. Deferred closed topic "c00": starts inside <template data-history-topic="c00">.
    assert.equal(await card(p, ids.closedPanel), null, 'deferred destination starts absent from live DOM');
    const deferredServedOpen = await p.evaluate(id => {
      const t = document.querySelector('template[data-history-topic="c00"]');
      if (!t) return 'no-template';
      let d = t.content.querySelector('[id="' + id + '"] .entry-panel');
      if (!d) {
        for (const g of t.content.querySelectorAll('template[data-history-gap]')) {
          d = g.content.querySelector('[id="' + id + '"] .entry-panel');
          if (d) break;
        }
      }
      return d ? d.hasAttribute('data-open') : 'missing:' + t.innerHTML.slice(0, 300);
    }, ids.closedPanel);
    assert.equal(deferredServedOpen, false, 'closed topic panel is served folded inside deferred template');
    await clearFlash(p);
    await clickChip(p, ids.chipDeferred, ids.closedPanel);
    await p.waitForFunction(id => !!document.querySelector('[id="' + id + '"] > .entry-panel.flash'), ids.closedPanel, { timeout: 5000 });
    let deferred = await card(p, ids.closedPanel);
    assert(deferred && deferred.topic === 'c00' && deferred.flash && deferred.inView && deferred.open === false, `eager cross-topic deferred: ${JSON.stringify(deferred)}`);
    await p.close();
    console.log('eager cross-topic ok');

    // 2. Lazy board (?hold keeps name= prefetch pending so target= fetch must drive hydration).
    p = await b.newPage({ viewport: { width: 900, height: 800 }, colorScheme: 'dark' });
    p.on('pageerror', e => errors.push(e.message));
    await p.goto(base + '/lazy?hold');
    await p.waitForSelector(`#${ids.chipGap} .wb-rechip`);

    // 2a. Lazy history-gap destination in topic "design".
    assert.equal(await card(p, ids.gapPanel), null, 'lazy gap panel starts absent');
    await clearFlash(p);
    await clickChip(p, ids.chipGap, ids.gapPanel);
    await p.waitForFunction(id => !!document.querySelector('[id="' + id + '"] > .entry-panel.flash'), ids.gapPanel, { timeout: 5000 });
    let queries = await p.evaluate(() => window.wbQueries);
    assert(queries.includes('target=' + ids.gapPanel), `lazy gap target= fetch: ${JSON.stringify(queries)}`);
    gap = await card(p, ids.gapPanel);
    assert(gap && gap.topic === 'design' && gap.flash && gap.inView && gap.open === gapServedOpen, `lazy cross-topic gap: ${JSON.stringify(gap)}`);

    // 2b. Lazy deferred closed topic "c00": template[data-history-topic="c00"][data-lazy] is empty.
    assert.equal(await card(p, ids.closedPanel), null, 'lazy deferred panel starts absent');
    assert.equal(await p.evaluate(() => !!document.querySelector('template[data-history-topic="c00"][data-lazy]')), true, 'c00 starts as lazy deferred template');
    await clearFlash(p);
    await clickChip(p, ids.chipDeferred, ids.closedPanel);
    await p.waitForFunction(id => !!document.querySelector('[id="' + id + '"] > .entry-panel.flash'), ids.closedPanel, { timeout: 5000 });
    queries = await p.evaluate(() => window.wbQueries);
    assert(queries.includes('target=' + ids.closedPanel), `lazy deferred target= fetch: ${JSON.stringify(queries)}`);
    deferred = await card(p, ids.closedPanel);
    assert(deferred && deferred.topic === 'c00' && deferred.flash && deferred.inView && deferred.open === false, `lazy cross-topic deferred: ${JSON.stringify(deferred)}`);
    await p.close();
    console.log('lazy cross-topic ok');

    assert.deepEqual(errors, [], 'browser script errors');
    console.log('ok');
  } finally { await b.close(); }
})().catch(e => { console.error(e); process.exit(1); });
