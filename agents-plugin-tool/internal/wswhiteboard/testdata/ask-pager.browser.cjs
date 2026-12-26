// args: page.html [shots-dir]. The open-question pager dock: all asks stay
// mounted in .wb-asks as direct children while greedy pages (short asks
// share one, a tall ask keeps its natural height alone) turn with prev/next
// and snap scrolling; the dock sticks to the bottom edge, follows the active
// page's height without trapping vertical scroll, collapses to its bar,
// carries a batch answer across pages, and never regroups or turns the page
// on an answer. Light and dark, 1280x900 and 1280x600.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { waitUntil } = require('../../wstestutil/js/testwait.cjs');

const url = pathToFileURL(process.argv[2]).href, shots = process.argv[3] || '';
if (shots) fs.mkdirSync(shots, { recursive: true });
const ASKS = '.topic[data-topic="t"] > .wb-asks';
const GAP = 8;

async function shot(p, name) {
  if (!shots) return;
  await p.mouse.move(0, 0);
  await waitUntil(`${name}: transitions settled`, () => p.evaluate(() => document.getAnimations().every(a => a.playState !== 'running')));
  await p.screenshot({ path: path.join(shots, name + '.png') });
}

// The dock as the pager laid it out, plus what a reader sees of it.
const model = p => p.evaluate(sel => {
  const a = document.querySelector(sel);
  if (!a) return null;
  const ar = a.getBoundingClientRect(), bar = a.querySelector(':scope > .wb-pg-bar');
  const units = [...a.children].filter(n => !n.classList.contains('wb-pg-ui'));
  const txt = s => { const n = a.querySelector(s); return n ? n.textContent : null; };
  return {
    state: a.getAttribute('data-wb-pg'), collapsed: a.hasAttribute('data-wb-pg-collapsed'), flow: a.hasAttribute('data-wb-pg-flow'),
    budget: a.wbPager ? a.wbPager.bucket : 0, width: a.clientWidth, scrollLeft: a.scrollLeft, scrollTop: a.scrollTop,
    height: ar.height, bottom: ar.bottom, vh: innerHeight, scrollY: scrollY,
    barFirst: a.firstElementChild === bar, barH: bar ? bar.getBoundingClientRect().height : 0,
    units: units.map(u => {
      const r = u.getBoundingClientRect();
      return { key: u.id || u.className, page: Number(u.style.getPropertyValue('--wb-pg-i')), y: parseFloat(u.style.getPropertyValue('--wb-pg-y')),
        h: r.height, left: r.left - ar.left, top: r.top - ar.top, hidden: getComputedStyle(u).visibility === 'hidden',
        ids: (u.matches('[id^="item-"]') ? [u.id] : []).concat([...u.querySelectorAll('[id^="item-"]')].map(n => n.id)) };
    }),
    ids: [...a.querySelectorAll('[id^="item-"]')].map(n => n.id),
    strip: [...a.querySelectorAll('.wb-pg-pg')].map(b => ({ on: b.hasAttribute('data-on'),
      dots: [...b.querySelectorAll('.wb-pg-dot')].map(d => d.className.replace(/wb-pg-(dot)?/g, '').trim() || 'open') })),
    title: txt('.wb-pg-t'), prog: txt('.wb-pg-prog'), num: txt('.wb-pg-num'),
    expanded: a.querySelector('.wb-pg-tog') && a.querySelector('.wb-pg-tog').getAttribute('aria-expanded'),
    reply: (document.getElementById('reply-text') || {}).value || ''
  };
}, ASKS);

const pageCount = m => m.units.reduce((n, u) => Math.max(n, u.page + 1), 0);
const pageHeights = m => {
  const hs = [];
  m.units.forEach(u => { hs[u.page] = (hs[u.page] === undefined ? 0 : hs[u.page] + GAP) + u.h; });
  return hs;
};
const active = m => m.strip.findIndex(s => s.on);
const near = (a, b, what) => assert(Math.abs(a - b) <= 1.5, `${what}: ${a} vs ${b}`);

// The paging invariants for one layout.
function checkPages(m, ids, what) {
  assert.equal(m.state, 'on', `${what}: pager on`);
  assert(m.barFirst, `${what}: the bar leads the stack`);
  assert.deepEqual(m.ids, ids, `${what}: every ask stays mounted in creation order`);
  const n = pageCount(m), hs = pageHeights(m);
  assert(n >= 2, `${what}: more than one page (${n})`);
  assert.equal(m.strip.length, n, `${what}: one strip segment per page`);
  m.units.forEach((u, i) => {
    assert(i === 0 ? u.page === 0 : u.page === m.units[i - 1].page || u.page === m.units[i - 1].page + 1, `${what}: pages follow creation order at ${u.key}`);
  });
  let packed = false;
  for (let k = 0; k < n; k++) {
    const on = m.units.filter(u => u.page === k);
    assert(on.length >= 1, `${what}: page ${k} holds an ask`);
    if (on.length > 1) { packed = true; assert(hs[k] <= m.budget + 1, `${what}: page ${k} (${hs[k]}) fits the budget ${m.budget}`); }
    if (k + 1 < n) {
      const first = m.units.find(u => u.page === k + 1);
      assert(hs[k] + GAP + first.h > m.budget - 1, `${what}: page ${k + 1} could not start on page ${k} (greedy)`);
    }
    let y = 0;
    on.forEach((u, j) => { if (j) y += GAP; near(u.y, y, `${what}: ${u.key} offset`); y += u.h; });
  }
  assert(packed, `${what}: short asks share a page`);
  m.units.filter(u => u.h > m.budget).forEach(u => {
    assert.equal(m.units.filter(v => v.page === u.page).length, 1, `${what}: the tall ${u.key} has its own page`);
  });
  const p = active(m);
  near(m.scrollLeft, p * m.width, `${what}: snapped to page ${p}`);
  m.units.forEach(u => near(u.left, u.page * m.width + 10 - m.scrollLeft, `${what}: ${u.key} on its page`));
  near(m.height, m.barH + 4 + hs[p] + 12, `${what}: the dock follows page ${p}`);
  m.units.filter(u => u.page === p).forEach(u => assert(u.top + u.h <= m.height + 1, `${what}: ${u.key} shows at natural height`));
  assert.equal(m.num, `${p + 1}/${n}`, `${what}: page counter`);
}

async function open(b, theme, size) {
  const p = await b.newPage({ viewport: size, colorScheme: theme });
  p.on('pageerror', e => p.errors.push(e.message));
  p.errors = [];
  await p.goto(url);
  await p.evaluate(theme => document.documentElement.setAttribute('data-theme', theme), theme);
  await waitUntil('pager dock laid out', async () => {
    const m = await model(p);
    return m && m.state === 'on' && m.strip.length >= 2 && m.width > 0;
  });
  return p;
}

async function settledAt(p, page, what) {
  await waitUntil(`${what}: page ${page} settled`, async () => {
    const m = await model(p);
    return active(m) === page && Math.abs(m.scrollLeft - page * m.width) <= 1.5 && m.num === `${page + 1}/${m.strip.length}`;
  });
  return model(p);
}

(async () => {
  const b = await chromium.launch();
  const out = {};
  try {
    for (const theme of ['dark', 'light']) for (const size of [{ width: 1280, height: 900 }, { width: 1280, height: 600 }]) {
      const tag = `${theme}-${size.width}x${size.height}`;
      const p = await open(b, theme, size);
      const ids = await p.evaluate(sel => [...document.querySelectorAll(sel + ' [id^="item-"]')].map(n => n.id), ASKS);
      assert.deepEqual(ids, ['item-1', 'item-2', 'item-3', 'item-4', 'item-5', 'item-6', 'item-7'], `${tag}: fixture asks`);
      const m0 = await model(p);
      assert.equal(m0.budget, size.height < 760 ? 220 : 300, `${tag}: page budget`);
      checkPages(m0, ids, `${tag} initial`);
      assert.equal(m0.title, '열린 질문 7건', `${tag}: toggle label`);
      assert.equal(m0.prog, '0/7 선택', `${tag}: progress`);
      assert.equal(m0.expanded, 'true', `${tag}: expanded`);

      // Stuck at the bottom edge while the topic runs past the pane; a
      // vertical wheel over the dock scrolls the board, not the dock.
      await p.evaluate(() => window.scrollTo(0, 0));
      await waitUntil(`${tag}: dock stuck at the bottom`, async () => { const m = await model(p); return m.scrollY === 0 && Math.abs(m.bottom - m.vh) <= 1; });
      await shot(p, `${tag}-1-expanded`);
      const box = await p.locator(ASKS).boundingBox();
      await p.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await p.mouse.wheel(0, 240);
      await waitUntil(`${tag}: vertical wheel reaches the board`, async () => (await model(p)).scrollY > 0);
      const mw = await model(p);
      assert.equal(mw.scrollTop, 0, `${tag}: no vertical scroll inside the dock`);
      await p.evaluate(() => window.scrollTo(0, 0));
      await waitUntil(`${tag}: back at the top`, async () => (await model(p)).scrollY === 0);

      // prev/next turn one page; the dock follows the page height.
      const n = m0.strip.length;
      await p.click(`${ASKS} .wb-pg-next`);
      checkPages(await settledAt(p, 1, `${tag} next`), ids, `${tag} next`);
      await shot(p, `${tag}-2-page2`);
      await p.click(`${ASKS} .wb-pg-prev`);
      checkPages(await settledAt(p, 0, `${tag} prev`), ids, `${tag} prev`);
      // A partial sideways scroll snaps to the nearest page.
      await p.evaluate(sel => { const a = document.querySelector(sel); a.scrollBy({ left: a.clientWidth * 0.62, behavior: 'instant' }); }, ASKS);
      checkPages(await settledAt(p, 1, `${tag} snap`), ids, `${tag} snap`);
      await p.click(`${ASKS} .wb-pg-pg[data-pg="0"]`);
      await settledAt(p, 0, `${tag} strip`);

      // Answering on page 0 neither regroups nor turns the page.
      const before = await model(p);
      const layout = mm => mm.units.map(u => u.key + '@' + u.page).join(' ');
      await p.click(`${ASKS} #item-1 .opt[data-opt]`);
      await waitUntil(`${tag}: pick recorded`, async () => { const m = await model(p); return m.prog === '1/7 선택' && m.reply !== ''; });
      const picked = await model(p);
      assert.equal(layout(picked), layout(before), `${tag}: no regroup on an answer`);
      assert.equal(active(picked), 0, `${tag}: no page turn on an answer`);
      near(picked.scrollLeft, 0, `${tag}: no scroll on an answer`);
      assert.equal(picked.strip[0].dots[0], 'ans', `${tag}: the strip marks the answer`);

      // An ask growing in place (a ^note memo opening) only re-stacks its
      // page: no regroup and no page turn (8294); the dock follows it. The
      // first ask of a multi-ask page grows past that page's slack, so a
      // live re-pack would push the page's last ask onto a new page.
      await p.click(`${ASKS} .wb-pg-pg[data-pg="1"]`);
      const onPage1 = await settledAt(p, 1, `${tag} grow page`);
      const k = onPage1.units.findIndex(u => u.page === 1);
      assert(onPage1.units.filter(u => u.page === 1).length > 1, `${tag}: page 1 holds several asks: ${layout(onPage1)}`);
      const GROW = onPage1.budget - pageHeights(onPage1)[1] + 1;
      const sizeUnit = grow => p.evaluate(({ sel, k, grow }) => {
        const u = [...document.querySelector(sel).children].filter(n => !n.classList.contains('wb-pg-ui'))[k];
        const h = u.getBoundingClientRect().height;
        u.style.minHeight = grow ? (h + grow) + 'px' : '';
        return h;
      }, { sel: ASKS, k, grow });
      const grownFrom = await sizeUnit(GROW);
      await waitUntil(`${tag}: the dock follows the grown ask`, async () => {
        const m = await model(p);
        return Math.abs(m.units[k].h - (grownFrom + GROW)) <= 1 && Math.abs(m.height - (m.barH + 4 + pageHeights(m)[1] + 12)) <= 1.5;
      });
      const grown = await model(p);
      assert(pageHeights(grown)[1] > grown.budget, `${tag}: the grown page overflows its budget`);
      assert.equal(layout(grown), layout(before), `${tag}: no regroup on a size change`);
      assert.equal(active(grown), 1, `${tag}: no page turn on a size change`);
      near(grown.scrollLeft, grown.width, `${tag}: no scroll on a size change`);
      let gy = 0;
      grown.units.filter(u => u.page === 1).forEach((u, j) => { if (j) gy += GAP; near(u.y, gy, `${tag}: ${u.key} re-stacked below the grown ask`); gy += u.h; });
      await sizeUnit(0);
      await waitUntil(`${tag}: the dock follows the restored ask`, async () => Math.abs((await model(p)).units[k].h - grownFrom) <= 1);
      assert.equal(layout(await model(p)), layout(before), `${tag}: no regroup after the ask shrinks back`);
      await p.click(`${ASKS} .wb-pg-pg[data-pg="0"]`);
      await settledAt(p, 0, `${tag} back to page 0`);

      // A batch answer spans pages: tick the closing check on the last page.
      const last = pageCount(picked) - 1, firstReply = picked.reply;
      await p.click(`${ASKS} .wb-pg-pg[data-pg="${last}"]`);
      await settledAt(p, last, `${tag} last page`);
      await p.click(`${ASKS} #item-7 label.ck`);
      await waitUntil(`${tag}: batch reply spans pages`, async () => { const m = await model(p); return m.prog === '2/7 선택' && m.reply !== firstReply; });
      const batch = await model(p);
      assert.equal(layout(batch), layout(before), `${tag}: no regroup on a second answer`);
      assert.equal(active(batch), last, `${tag}: still on the last page`);
      assert.match(batch.reply, /^01=/m, `${tag}: the reply keeps the page-0 pick`);
      assert.match(batch.reply, /^07=/m, `${tag}: the reply adds the last-page check`);
      assert.deepEqual(batch.ids, ids, `${tag}: every ask stays mounted`);

      // Collapse to the bar and expand back; the asks stay mounted.
      await p.click(`${ASKS} .wb-pg-pg[data-pg="0"]`);
      await settledAt(p, 0, `${tag} before collapse`);
      await p.click(`${ASKS} .wb-pg-tog`);
      await waitUntil(`${tag}: collapsed`, async () => { const m = await model(p); return m.collapsed && Math.abs(m.height - m.barH) <= 1; });
      const folded = await model(p);
      assert.equal(folded.expanded, 'false', `${tag}: collapsed toggle state`);
      assert.deepEqual(folded.ids, ids, `${tag}: collapsed asks stay mounted`);
      assert(folded.units.every(u => u.hidden), `${tag}: collapsed asks are hidden`);
      assert.equal(folded.title, '열린 질문 7건', `${tag}: collapsed label`);
      await p.evaluate(() => window.scrollTo(0, 0));
      await shot(p, `${tag}-3-collapsed`);
      await p.click(`${ASKS} .wb-pg-tog`);
      await waitUntil(`${tag}: expanded`, async () => { const m = await model(p); return !m.collapsed && m.expanded === 'true'; });
      checkPages(await model(p), ids, `${tag} expanded`);

      // An ask list change regroups.
      await p.evaluate(sel => document.querySelector(sel + ' > #item-1').remove(), ASKS);
      await waitUntil(`${tag}: regrouped after a list change`, async () => {
        const m = await model(p);
        return m.ids[0] === 'item-2' && m.units[0].page === 0 && m.strip.reduce((s, x) => s + x.dots.length, 0) === 6;
      });
      out[tag] = { pages: m0.strip.map(s => s.dots.length), budget: m0.budget, units: m0.units.map(u => `${u.key}@${u.page}:${Math.round(u.h)}`) };
      assert.deepEqual(p.errors, [], `${tag}: browser script errors`);
      await p.close();
    }
    console.log(JSON.stringify(out));
  } finally { await b.close(); }
})().catch(e => { console.error(e); process.exit(1); });
