// args: base-url ids-json [shots-dir]. The paired reply card: header
// disclosure, the reply band that stays visible when folded, full-width
// placement, header tools, body mount on expand, re:#pN chips that scroll
// and flash without unfolding, the inert pending chip, unpaired panels, and
// #eR arrival on the band, eager and lazy, dark and light.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.argv[2], ids = JSON.parse(process.argv[3]), shots = process.argv[4] || '';
const topic = '.topic[data-topic="pair"]';
const errors = [];
async function shot(p, sel, name) {
  if (!shots) return;
  await p.mouse.move(0, 0); // no hover tint in a capture
  await p.locator(sel).first().screenshot({ path: path.join(shots, name + '.png') });
}
async function open(p, route, theme) {
  await p.goto(base + route);
  await p.evaluate(theme => {
    document.documentElement.setAttribute('data-theme', theme);
    // The dashboard mounts body frames once their disclosure is open and
    // sizes them from their messages, answering each with the pinned theme;
    // the paired card opens by data-open.
    function closed(n) { return n.tagName === 'DETAILS' ? !n.open : n.hasAttribute('hidden'); }
    function mount(root) {
      root.querySelectorAll('div.doc-frame[data-srcdoc]').forEach(p => {
        for (let n = p.parentElement; n; n = n.parentElement) if (closed(n)) return;
        const f = document.createElement('iframe');
        for (const a of p.attributes) if (a.name !== 'data-sandbox') f.setAttribute(a.name, a.value);
        f.setAttribute('sandbox', p.dataset.sandbox);
        f.srcdoc = p.dataset.srcdoc;
        p.replaceWith(f);
      });
    }
    const previous = window.wbBindBoard;
    window.wbBindBoard = root => { previous(root); mount(root); };
    document.addEventListener('toggle', e => { if (e.target.open || e.target.hasAttribute('data-open')) mount(e.target); }, true);
    window.addEventListener('message', e => {
      if (!e.data || e.data.wbDoc !== 'height') return;
      const f = [...document.querySelectorAll('iframe.doc-frame')].find(f => f.contentWindow === e.source);
      if (f) f.style.height = e.data.height + 'px';
      if (f) e.source.postMessage({ wbDoc: 'theme', docKey: e.data.docKey, theme }, '*');
    });
    mount(document);
    // The dashboard owns fragment routing; exercise its shared loader here.
    document.addEventListener('click', e => {
      const a = e.target.closest('a[href^="#"]');
      if (!a || e.defaultPrevented) return;
      const id = a.getAttribute('href').slice(1);
      if (!/^(?:e|p)[1-9][0-9]*$/.test(id)) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      window.wbHistory.loadTarget(document, id);
    }, true);
  }, theme);
  await p.waitForTimeout(400);
}
async function loadAll(p) {
  for (let i = 0; i < 20; i++) {
    const up = p.locator(`${topic} .history-gap [data-load="up"]:not([hidden])`);
    if (!await up.count()) return;
    await up.first().click();
    await p.waitForTimeout(150);
  }
  assert.fail('history gaps never finished loading');
}
async function tab(b, width, theme) {
  const p = await b.newPage({ viewport: { width, height: 900 }, colorScheme: theme });
  p.on('pageerror', e => errors.push(e.message));
  return p;
}
// The card's observable state; a missing card reads as absent.
const card = (p, id) => p.evaluate(id => {
  const a = document.getElementById(id), d = a && a.querySelector(':scope > .entry-panel');
  if (!d) return null;
  const r = d.getBoundingClientRect(), live = d.closest('.history-live').getBoundingClientRect();
  const head = d.querySelector(':scope > .entry-panel-head'), body = d.querySelector(':scope > .entry-body');
  const band = d.querySelector(':scope > .wb-pair-reply'), bandRect = band && band.getBoundingClientRect();
  return {
    tag: d.tagName, open: d.tagName === 'DETAILS' ? d.open : d.hasAttribute('data-open'),
    expanded: head && head.getAttribute('aria-expanded'), hidden: body ? body.hidden : null,
    bodyHeight: body ? body.getBoundingClientRect().height : null,
    band: bandRect ? { height: bandRect.height, display: getComputedStyle(band).display } : null,
    flash: d.classList.contains('flash'), inView: r.top >= 0 && r.top < innerHeight,
    notes: [...d.querySelectorAll(':scope > .pfprev, :scope > .pfoldnote')].filter(n => n.getBoundingClientRect().height > 0).length,
    left: r.left - live.left, width: r.width - live.width,
  };
}, id);
const clearFlash = p => p.evaluate(() => document.querySelectorAll('.flash').forEach(n => n.classList.remove('flash')));
const scrollTop = p => p.evaluate(() => { scrollTo(0, 0); document.querySelectorAll('.wb-history, .history-live').forEach(n => { n.scrollTop = 0; }); });
async function clickChip(p, from, jump) {
  const chip = p.locator(`#${from} .wb-rechip`);
  await chip.scrollIntoViewIfNeeded();
  if (jump) assert.equal(await chip.getAttribute('data-jump'), jump, `${from} chip target`);
  await scrollTop(p);
  await chip.click();
  await p.waitForTimeout(400);
}

(async () => {
  const b = await chromium.launch();
  try {
    for (const theme of ['dark', 'light']) for (const width of [806, 420]) {
      const tag = `${theme}-${width}`;
      let p = await tab(b, width, theme);
      await open(p, '/', theme);

      // Placement: the paired card spans the live column; its header holds
      // the disclosure and the tools on one row, maximize controls hidden.
      let v2 = await card(p, ids.v2);
      assert(v2 && v2.tag === 'DIV' && v2.open && v2.expanded === 'true' && !v2.hidden, `latest pair opens: ${JSON.stringify(v2)}`);
      assert(Math.abs(v2.left) <= 1 && Math.abs(v2.width) <= 1, `full width at 0 offset: ${JSON.stringify(v2)}`);
      const header = await p.evaluate(id => {
        const d = document.getElementById(id).querySelector(':scope > .entry-panel');
        const h = d.querySelector(':scope > .entry-panel-head').getBoundingClientRect(), t = d.querySelector(':scope > .entry-panel-tools');
        const tr = t.getBoundingClientRect(), band = d.querySelector(':scope > .wb-pair-reply').getBoundingClientRect();
        const shown = s => { const n = t.querySelector(s); return n ? getComputedStyle(n).display !== 'none' : null; };
        return {
          row: Math.abs(h.top - tr.top) <= 1 && band.top >= Math.max(h.bottom, tr.bottom) - 1,
          max: shown('.d-max'), min: shown('.d-min'), mention: shown('.pfmention'), diff: shown('.pdg-chip'),
          about: !!d.querySelector('.wb-pair-reply .wb-rabout'),
          tint: getComputedStyle(d.querySelector(':scope > .entry-panel-head')).backgroundColor === getComputedStyle(t).backgroundColor,
        };
      }, ids.v2);
      assert.deepEqual(header, { row: true, max: false, min: false, mention: true, diff: true, about: true, tint: true }, 'header row');
      await shot(p, `#${ids.v2}`, `pair-open-${tag}`);

      // Header tools: version links, the diff chip, the note button.
      const links = await p.evaluate(([v2, panel]) => {
        const d = document.getElementById(v2);
        return { mref: d.querySelector('.entry-panel-tools .mref').getAttribute('href'), prev: d.querySelector('.pfprev a').getAttribute('href'), name: d.querySelector('.pfname').textContent };
      }, [ids.v2, ids.panel]);
      assert.deepEqual(links, { mref: '#' + ids.panel, prev: '#' + ids.v1, name: 'analysis' });
      const diff = p.locator(`#${ids.v2} .pdg-chip`);
      await diff.click();
      assert.equal(await diff.getAttribute('aria-pressed'), 'true', 'diff chip toggles on');
      await diff.click();
      assert.equal(await diff.getAttribute('aria-pressed'), 'false', 'diff chip toggles off');
      await p.locator(`#${ids.v2} .entry-panel-tools .pfmention`).click();
      await p.waitForTimeout(150);
      await p.keyboard.press('Escape');
      assert.equal((await card(p, ids.v2)).open, true, 'header tools never toggle the card');

      // The header button folds the body; the reply stays.
      await p.locator(`#${ids.v2} .entry-panel-head`).click();
      await p.waitForTimeout(100);
      v2 = await card(p, ids.v2);
      assert(!v2.open && v2.expanded === 'false' && v2.hidden && v2.bodyHeight === 0 && v2.band.height > 0 && v2.band.display !== 'none' && v2.notes === 0, `folded: ${JSON.stringify(v2)}`);
      await shot(p, `#${ids.v2}`, `pair-folded-${tag}`);
      await p.locator(`#${ids.v2} .entry-panel-head`).focus();
      await p.keyboard.press('Enter');
      await p.waitForTimeout(100);
      v2 = await card(p, ids.v2);
      assert(v2.open && v2.expanded === 'true' && !v2.hidden && v2.bodyHeight > 0, `keyboard reopens: ${JSON.stringify(v2)}`);

      // re:#pN to a loaded card: scrolls and flashes it, leaves it folded.
      await p.locator(`#${ids.v2} .entry-panel-head`).click();
      await clearFlash(p);
      await clickChip(p, ids.second, ids.v2);
      v2 = await card(p, ids.v2);
      assert(v2.flash && v2.inView && !v2.open && v2.hidden, `loaded chip target: ${JSON.stringify(v2)}`);
      await shot(p, `#${ids.v2}`, `chip-flash-${tag}`);

      // re:#pN to a card still in the history gap: materialized, scrolled,
      // flashed, its disclosure as served.
      assert.equal(await card(p, ids.notes), null, 'notes starts in the gap');
      const served = await p.evaluate(id => {
        for (const t of document.querySelectorAll('template[data-history-gap]')) {
          const a = t.content.querySelector('[id="' + id + '"] .entry-panel');
          if (a) return a.open;
        }
        return null;
      }, ids.notes);
      assert.notEqual(served, null, 'notes is held in a gap template');
      await clearFlash(p);
      await clickChip(p, ids.toNotes, ids.notes);
      let notes = await card(p, ids.notes);
      assert(notes && notes.tag === 'DETAILS' && notes.flash && notes.inView && notes.open === served, `gap chip target: ${JSON.stringify(notes)}`);

      // An unpaired panel still folds by its summary.
      await p.locator(`#${ids.notes} .pmark`).click();
      await p.waitForTimeout(100);
      assert.equal((await card(p, ids.notes)).open, !served, 'unpaired details toggles');

      // The pending chip is inert.
      await clearFlash(p);
      const pending = p.locator(`#${ids.ghost} .wb-rechip.pending`);
      await pending.scrollIntoViewIfNeeded();
      const before = await p.evaluate(() => [scrollX, scrollY]);
      await pending.click({ force: true });
      await p.waitForTimeout(300);
      assert.deepEqual(await p.evaluate(() => [scrollX, scrollY, document.querySelectorAll('.flash').length]), [...before, 0], 'pending chip inert');
      await shot(p, `#${ids.ghost}`, `chip-pending-${tag}`);

      // Ordinary #eN navigation opens a folded historical pair in place.
      await p.locator(`#${ids.v2} .entry-panel-head`).click();
      await p.locator(`#${ids.v2} .pfprev a`).click();
      await p.waitForTimeout(300);
      let v1 = await card(p, ids.v1);
      assert(v1 && v1.open && v1.flash && !v1.hidden, `#eN opens the pair: ${JSON.stringify(v1)}`);
      await p.locator(`#${ids.v1} .entry-panel-head`).click();
      await p.waitForTimeout(100);
      v1 = await card(p, ids.v1);
      assert(!v1.open && v1.hidden && v1.band.height > 0 && v1.notes === 0, `historical fold: ${JSON.stringify(v1)}`);
      await shot(p, `#${ids.v1}`, `pair-historical-${tag}`);
      await p.close();

      // #eR lands on the band: loaded, then inside the gap.
      p = await tab(b, width, theme);
      await open(p, '/', theme);
      for (const id of [ids.r2, ids.r1]) {
        await scrollTop(p);
        await p.evaluate(id => window.wbHistory.loadTarget(document, id), id);
        await p.waitForTimeout(300);
        const band = await p.evaluate(id => { const n = document.getElementById(id), r = n && n.getBoundingClientRect(); return n && { band: n.matches('.wb-pair-reply'), flash: n.classList.contains('flash'), inView: r.top >= 0 && r.top < innerHeight }; }, id);
        assert.deepEqual(band, { band: true, flash: true, inView: true }, `#${id} lands on the band`);
      }
      // A historical pair's body mounts its frame once expanded.
      assert.equal(await p.locator(`#${ids.v1} .entry-body iframe.doc-frame`).count(), 0, 'folded body stays unmounted');
      await p.locator(`#${ids.v1} .entry-panel-head`).click();
      await p.waitForTimeout(300);
      assert((await p.frameLocator(`#${ids.v1} iframe.doc-frame`).locator('.doc-body').innerText()).includes('analysis-v1-marker'), 'expanded historical body mounts');
      await p.close();

      // Lazy board: #eR fetches target=eR and lands on the band; the
      // historical body fills and mounts on expand; a chip into a lazy gap
      // lands without unfolding.
      p = await tab(b, width, theme);
      await open(p, '/lazy?hold', theme);
      assert.equal(await card(p, ids.v1), null, 'lazy pair is not served');
      await p.evaluate(id => window.wbHistory.loadTarget(document, id), ids.r1);
      await p.waitForFunction(id => { const n = document.getElementById(id); return n && n.classList.contains('flash'); }, ids.r1, { timeout: 5000 });
      const queries = await p.evaluate(() => window.wbQueries);
      assert(queries.includes('target=' + ids.r1), `target=eR fetch: ${JSON.stringify(queries)}`);
      const lazyBand = await p.evaluate(id => { const r = document.getElementById(id).getBoundingClientRect(); return r.top >= 0 && r.top < innerHeight; }, ids.r1);
      assert(lazyBand, 'lazy #eR band in view');
      await p.locator(`#${ids.v1} .entry-panel-head`).click();
      await p.waitForFunction(id => !!document.querySelector('[id="' + id + '"] .entry-body iframe.doc-frame'), ids.v1, { timeout: 5000 });
      await p.waitForTimeout(300);
      assert((await p.frameLocator(`#${ids.v1} iframe.doc-frame`).locator('.doc-body').innerText()).includes('analysis-v1-marker'), 'lazy body mounts on expand');
      await p.close();
      p = await tab(b, width, theme);
      await open(p, '/lazy', theme);
      await p.waitForSelector(`#${ids.toNotes} .wb-rechip`, { timeout: 5000 });
      await clearFlash(p);
      await clickChip(p, ids.toNotes, ids.notes);
      await p.waitForFunction(id => { const a = document.getElementById(id), d = a && a.querySelector('.entry-panel'); return d && d.classList.contains('flash'); }, ids.notes, { timeout: 5000 });
      notes = await card(p, ids.notes);
      assert(notes.inView && notes.open === served, `lazy gap chip target: ${JSON.stringify(notes)}`);
      await p.close();
      console.log(tag, 'ok');
    }
    assert.deepEqual(errors, [], 'browser script errors');
    console.log('ok');
  } finally { await b.close(); }
})().catch(e => { console.error(e); process.exit(1); });
