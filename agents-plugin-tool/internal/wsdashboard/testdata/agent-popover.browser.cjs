// The session's agents island (agisland, top-right in the conversation
// cell; its full view is agpop) in Chromium, through the shell page.
// env: AGPOP_BASE (daemon), AGPOP_UPDATES (swaps the agents region with a new
// caption or state=zero/nonlive fixture), AGPOP_ROWS ({keys, peers}: every row the agents region renders),
// AGPOP_SHOTS (optional screenshot directory).
const assert = require('node:assert/strict');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { closeFixture, preview } = require('./rail-close-browser-helpers.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const base = process.env.AGPOP_BASE, shots = process.env.AGPOP_SHOTS;
const rows = JSON.parse(process.env.AGPOP_ROWS);

// holdTreeIdle runs in every frame before the page's scripts. It parks the
// idle callback of treeIdle (dashboard-session-swap.js, the only one with a
// 2000ms timeout) so the lazy stub cannot materialize behind an assertion:
// until release, only the popover (opened or pinned) brings the list in.
// release hands the parked callbacks back to the browser and stops parking.
const holdTreeIdle = () => {
  if (!window.requestIdleCallback) return;
  const native = window.requestIdleCallback.bind(window), parked = [];
  let holding = true;
  window.requestIdleCallback = (fn, opts) => {
    if (holding && opts && opts.timeout === 2000) return parked.push([fn, opts]);
    return native(fn, opts);
  };
  window.wsTestTreeIdle = {
    parked: () => parked.length,
    release: () => { holding = false; parked.splice(0).forEach(([fn, opts]) => native(fn, opts)); }
  };
};
const releaseTreeIdle = (frame) => frame.evaluate(() => window.wsTestTreeIdle.release());
const lazyState = (frame) => frame.evaluate(() => [!!document.querySelector('#r-tree > .ag-source[data-lazy-tree]'), !!document.querySelector('#r-tree .agp-hd')]);

async function open(b, { width, scheme = 'dark', height = 900, ctx, stub = true }) {
  if (!ctx) {
    ctx = await b.newContext({ viewport: { width, height }, colorScheme: scheme, locale: 'ko-KR' });
    await ctx.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: base });
  }
  await ctx.addCookies([
    { name: 'ws_dashboard_lang', value: 'ko', url: base },
    { name: 'ws_dashboard_theme', value: scheme, url: base }
  ]);
  const tab = await ctx.newPage(), errors = [];
  applyDefaultTimeouts(tab);
  tab.on('pageerror', e => errors.push(e.message));
  await tab.addInitScript(holdTreeIdle);
  await tab.goto(base + '/s/livesession');
  const frame = await (await tab.locator('iframe.sframe.on').elementHandle()).contentFrame();
  await frame.locator('#sbadge:not([hidden])').waitFor();
  assert.equal(await frame.getAttribute('html', 'data-theme'), scheme, `${scheme}: dashboard theme cookie applied`);
  // First paint serves the agents region as its lazy stub (frame_window.go
  // lazyTree): the island reads its .ag-source, the list comes on open (a
  // pinned island opens at once, so it materializes the list on load).
  if (stub) assert.deepEqual(await lazyState(frame), [true, false], 'the first paint serves the lazy agents stub');
  await frame.waitForFunction(() => !!window.WsRailClose && document.querySelector('#agisland[data-mode]:not([data-mode="loading"])'));
  if (!stub) {
    await frame.locator('#agpop .agp-hd').waitFor(); // the pin, not the idle pass
    await releaseTreeIdle(frame);
  }
  return { ctx, tab, frame, errors };
}
// open is the full view's state; island and convo are the island's visible
// box and the conversation grid cell it overlays, after its size transition.
const state = async (frame) => {
  await frame.waitForFunction(() => !document.querySelector('#agisland').getAnimations()
    .some(a => a instanceof CSSTransition && a.playState === 'running'));
  return frame.evaluate(() => {
    const pop = document.getElementById('agpop'), badge = document.getElementById('sbadge'), island = document.getElementById('agisland');
    const box = el => { const r = el.getBoundingClientRect(); return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width }; };
    return { open: !pop.hidden, mode: island.getAttribute('data-mode'), expanded: badge.getAttribute('aria-expanded'), pinned: document.getElementById('agpin').getAttribute('aria-pressed'),
      island: box(island), shown: island.getClientRects().length > 0, convo: box(document.getElementById('convo')), vw: innerWidth, vh: innerHeight, label: badge.textContent.trim() };
  });
};
const shot = async (tab, name) => {
  if (!shots) return;
  await tab.mouse.move(1, 1);
  await tab.screenshot({ path: `${shots}/${name}.png` });
};
// geo is the open panel's width, whether it hangs below the strip the island
// keeps above it, flush with its right edge, and the stored width.
const geo = (frame) => frame.evaluate(() => {
  const island = document.getElementById('agisland'), pop = document.getElementById('agpop').getBoundingClientRect();
  const strip = document.getElementById(island.classList.contains('agp-has-run') ? 'agcompact' : 'agidle').getBoundingClientRect();
  return { w: Math.round(pop.width), below: pop.top >= strip.bottom - 1, flush: Math.abs(pop.right - strip.right) <= 1,
    stored: localStorage.getItem('ws.dashboard.agpop.width') };
});
// cap is the widest the island may render: its conversation grid area (the
// #convo cell) less the 16px gutter (the stored width can exceed it; the cell
// wins on screen).
const cap = (frame) => frame.evaluate(() => Math.floor(document.getElementById('convo').getBoundingClientRect().width - 16));
// wide asserts a rendered width w is want, or the cell cap when that is narrower.
const wide = (w, want, c, what) => assert(Math.abs(w - Math.min(want, c)) <= 1, `${what}: ${w} != min(${want}, ${c})`);
// drag pulls the panel's left-edge grip dx pixels (negative widens it).
const drag = async (tab, frame, dx) => {
  const bb = await frame.locator('#agpgrip').boundingBox(), x = bb.x + bb.width / 2, y = bb.y + bb.height / 2;
  await tab.mouse.move(x, y);
  await tab.mouse.down();
  await tab.mouse.move(x + dx / 2, y, { steps: 4 });
  await tab.mouse.move(x + dx, y, { steps: 4 });
  await tab.mouse.up();
  await frame.locator('#agpgrip:not(.is-dragging)').waitFor();
};
const fits = (s, what) => {
  const i = s.island, c = s.convo;
  assert(s.shown && s.mode === 'full', `${what}: the island is shown in full ${JSON.stringify(s)}`);
  assert(i.left >= 0 && i.right <= s.vw && i.top >= 0 && i.bottom <= s.vh, `${what}: island leaves the viewport ${JSON.stringify(s)}`);
  assert(i.left >= c.left - 1 && i.right <= c.right + 1 && i.top >= c.top - 1, `${what}: island leaves the conversation cell ${JSON.stringify(s)}`);
  assert(c.right - i.right <= 12 && i.top - c.top <= 12, `${what}: island sits away from the cell's top-right corner ${JSON.stringify(s)}`);
};
const alpha = (color) => {
  const slash = color.match(/\/\s*([0-9.]+)\s*\)?$/);
  if (slash) return Number(slash[1]);
  const rgba = color.match(/^rgba\([^,]+,[^,]+,[^,]+,\s*([0-9.]+)\)$/);
  return rgba ? Number(rgba[1]) : 1;
};
const parseColor = (value) => {
  const hex = value.match(/^#([0-9a-f]{3,8})$/i);
  if (hex) {
    const h = hex[1].length <= 4 ? hex[1].split('').map(ch => ch + ch).join('') : hex[1];
    return { r: parseInt(h.slice(0, 2), 16), g: parseInt(h.slice(2, 4), 16), b: parseInt(h.slice(4, 6), 16), a: h.length >= 8 ? parseInt(h.slice(6, 8), 16) / 255 : 1 };
  }
  const srgb = value.match(/^color\(srgb\s+([^\s]+)\s+([^\s]+)\s+([^\s/]+)(?:\s*\/\s*([0-9.]+))?\)$/);
  if (srgb) return { r: Number(srgb[1]) * 255, g: Number(srgb[2]) * 255, b: Number(srgb[3]) * 255, a: srgb[4] === undefined ? 1 : Number(srgb[4]) };
  const rgb = value.match(/^rgba?\(([^)]+)\)$/);
  if (!rgb) return null;
  const parts = rgb[1].replace('/', ',').split(/[\s,]+/).filter(Boolean).map(Number);
  return parts.length >= 3 ? { r: parts[0], g: parts[1], b: parts[2], a: parts[3] === undefined ? 1 : parts[3] } : null;
};
const blend = (top, under) => ({ r: top.r * top.a + under.r * (1 - top.a), g: top.g * top.a + under.g * (1 - top.a), b: top.b * top.a + under.b * (1 - top.a) });
const luminance = (c) => [c.r, c.g, c.b].map(v => v / 255).map(v => v <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0);
const contrast = (a, b) => { const hi = Math.max(luminance(a), luminance(b)), lo = Math.min(luminance(a), luminance(b)); return (hi + .05) / (lo + .05); };
const assertAlphaRange = (surface, scheme, stage, name) => {
  const value = alpha(surface.backgroundColor);
  assert(value >= .50 && value <= .72, `${scheme} ${stage}: ${name} alpha ${value} is outside the frosted range: ${surface.backgroundColor}`);
};
const assertGlass = async (frame, scheme, stage) => {
  const observed = await frame.evaluate(stageName => {
    const read = selector => {
      const el = document.querySelector(selector);
      if (!el) return null;
      const style = getComputedStyle(el);
      return { backgroundColor: style.backgroundColor, backdropFilter: style.backdropFilter || style.webkitBackdropFilter };
    };
    const island = document.getElementById('agisland');
    const surfaces = { island: read('#agisland') };
    if (stageName === 'expanded') {
      const strip = island.classList.contains('agp-has-run') ? '#agcompact' : '#agidle';
      Object.assign(surfaces, { parent: surfaces.island, strip: read(strip), pop: read('#agpop'), header: read('#agpop .agp-hd'), footer: read('#agpop .agfoot') });
      delete surfaces.island;
    } else if (stageName === 'idle') {
      Object.assign(surfaces, { idle: read('#agidle'), observation: read('#agidle .hud-obs') });
    }
    return { surfaces, nodes: stageName === 'compact' ? [...document.querySelectorAll('#agcompact .hud-node')].map(node => getComputedStyle(node).backgroundColor) : [] };
  }, stage);
  const surfaces = observed.surfaces;
  for (const [name, surface] of Object.entries(surfaces)) {
    assert(surface, `${scheme} ${stage}: missing ${name} glass surface`);
    if (name === 'parent') {
      assert.equal(alpha(surface.backgroundColor), 0, `${scheme} ${stage}: full parent paints an extra surface: ${surface.backgroundColor}`);
      assert.equal(surface.backdropFilter, 'none', `${scheme} ${stage}: full parent blurs the conversation column: ${surface.backdropFilter}`);
    } else if (name === 'header' || name === 'footer') {
      assert.equal(alpha(surface.backgroundColor), 0, `${scheme} ${stage}: ${name} repaints the glass: ${surface.backgroundColor}`);
      assert.equal(surface.backdropFilter, 'none', `${scheme} ${stage}: ${name} has a duplicate backdrop: ${surface.backdropFilter}`);
    } else {
      assert(alpha(surface.backgroundColor) < 1, `${scheme} ${stage}: ${name} is opaque: ${surface.backgroundColor}`);
      if (name === 'island' || name === 'strip' || name === 'pop') {
        assertAlphaRange(surface, scheme, stage, name);
        assert.match(surface.backdropFilter, /blur\(/, `${scheme} ${stage}: ${name} lacks blur: ${surface.backdropFilter}`);
      }
    }
  }
  assert(observed.nodes.every(background => alpha(background) <= .35), `${scheme} ${stage}: compact HUD tile is too opaque: ${observed.nodes.join(', ')}`);
};
const assertModeGlass = async (frame, scheme, mode) => {
  const surface = await frame.evaluate(modeName => {
    const island = document.getElementById('agisland'), previous = island.getAttribute('data-mode');
    island.setAttribute('data-mode', modeName);
    const style = getComputedStyle(island);
    const result = { backgroundColor: style.backgroundColor, backdropFilter: style.backdropFilter || style.webkitBackdropFilter };
    island.setAttribute('data-mode', previous);
    return result;
  }, mode);
  assertAlphaRange(surface, scheme, mode, 'island');
  assert.match(surface.backdropFilter, /blur\(/, `${scheme} ${mode}: island lacks blur: ${surface.backdropFilter}`);
};
const assertReadability = async (frame, scheme) => {
  const colors = await frame.evaluate(() => {
    const pop = document.getElementById('agpop'), root = getComputedStyle(document.documentElement), style = getComputedStyle(pop);
    return { foreground: style.color, surface: style.backgroundColor, underlay: root.getPropertyValue('--wb-bg').trim(), title: getComputedStyle(pop.querySelector('.agp-title')).color };
  });
  const foreground = parseColor(colors.foreground), surface = parseColor(colors.surface), underlay = parseColor(colors.underlay), title = parseColor(colors.title);
  assert(foreground && surface && underlay && title, `${scheme}: unable to inspect panel contrast ${JSON.stringify(colors)}`);
  assert.equal(foreground.a, 1, `${scheme}: panel text is translucent: ${colors.foreground}`);
  assert.equal(title.a, 1, `${scheme}: panel title is translucent: ${colors.title}`);
  assert(contrast(foreground, blend(surface, underlay)) >= 4.5, `${scheme}: panel text contrast is too low: ${JSON.stringify(colors)}`);
};
const assertObservationGlass = async (frame, scheme) => {
  const surface = await frame.evaluate(() => {
    const island = document.getElementById('agisland'), marker = document.createElement('span');
    marker.className = 'hud-obs';
    document.getElementById('agcompact').appendChild(marker);
    const style = getComputedStyle(island);
    const result = { backgroundColor: style.backgroundColor, backdropFilter: style.backdropFilter || style.webkitBackdropFilter };
    marker.remove();
    return result;
  });
  assert(alpha(surface.backgroundColor) < 1, `${scheme} observation: island is opaque: ${surface.backgroundColor}`);
  assert.match(surface.backdropFilter, /blur\(/, `${scheme} observation: island lacks blur: ${surface.backdropFilter}`);
};

(async () => {
  const b = await chromium.launch();
  const out = {};
  try {
    for (const scheme of ['dark', 'light']) {
      const { ctx, tab, frame, errors } = await open(b, { width: 1440, scheme });
      // Closed: no agents panel in the grid; the badge reads the running count.
      const layout = await frame.evaluate(() => ({ inGrid: !!document.querySelector('#grid > .r-tree, #grid > #splitter'), splitter: !!document.getElementById('splitter'),
        convoTop: document.getElementById('conv-strip').getBoundingClientRect().top - document.getElementById('grid').getBoundingClientRect().top }));
      assert.deepEqual([layout.inGrid, layout.splitter], [false, false], 'the agents panel and its splitter left the grid');
      assert(layout.convoTop < 4, 'the conversation starts at the top of its column: ' + layout.convoTop);
      let s = await state(frame);
      assert(!s.open && s.expanded === 'false', 'closed at load');
      assert.equal(s.mode, 'compact', 'live running/failed agents start in compact HUD mode');
      await frame.locator('#agcompact .hud-lines path[d*="M"]').first().waitFor({ state: 'attached' });
      const compactHud = await frame.evaluate(() => {
        const nodes = [...document.querySelectorAll('#agcompact .hud-node')];
        const svgPath = document.querySelector('#agcompact .hud-lines path')?.getAttribute('d') || '';
        return { count: nodes.length, hasPath: svgPath.includes('M') };
      });
      assert.deepEqual(compactHud, { count: 4, hasPath: true }, 'compact HUD renders visible forest, 완료 count, and SVG connectors');
      await assertGlass(frame, scheme, 'compact');
      await assertModeGlass(frame, scheme, 'loading');
      await assertModeGlass(frame, scheme, 'idle');
      await assertObservationGlass(frame, scheme);
      // The idle pass has come due and is parked, so the list is still out.
      await frame.waitForFunction(() => window.wsTestTreeIdle.parked() > 0);
      assert.deepEqual(await lazyState(frame), [true, false], 'the stub lasts until the popover or the idle pass');
      // Clicking the compact background opens the full popover. The left edge
      // at mid height: the (2,2) corner lies outside the island's rounded clip.
      await frame.click('#agcompact', { position: { x: 3, y: 20 } });
      await frame.locator('#agpop .agp-hd').waitFor(); // the first open brings the list in
      await releaseTreeIdle(frame);
      await assertGlass(frame, scheme, 'expanded');
      await assertReadability(frame, scheme);
      assert.equal((await state(frame)).open, true);
      assert.equal(await frame.getAttribute('#agcompact', 'aria-expanded'), 'true');
      await frame.click('#agclose');
      assert.match(s.label, /^2\(\+1\)\s*실행 중$/, 'badge shows the running count');
      await shot(tab, `closed-${scheme}-1440`);
      // Open: the island expands to full, top-right in the conversation cell.
      await frame.click('#sbadge');
      await frame.locator('#agpop .agp-hd').waitFor();
      s = await state(frame);
      assert(s.open && s.expanded === 'true', 'badge opens the island');
      fits(s, scheme + ' 1440');
      // Every row the agents region renders is in the island's full view, and none outside.
      const loss = await frame.evaluate((rows) => ({
        missing: rows.keys.filter(k => !document.querySelector(`#agpop details[data-key="${k}"]`)),
        outside: [...document.querySelectorAll('details[data-key^="agent-"]')].filter(d => !d.closest('#agpop')).length,
        peers: document.querySelectorAll('#agpop .peer').length }), rows);
      assert.deepEqual(loss, { missing: [], outside: 0, peers: rows.peers }, 'no row lost');
      const statuses = await frame.evaluate(() => ['a3', 'a4', 'a5'].map(id => {
        const row = document.querySelector(`#agpop details[data-key="agent-${id}"]`).closest('.agent');
        return { legacyClass: row.classList.contains('done'), label: row.querySelector('.agp-epill')?.textContent || '',
          hover: row.querySelector('template.shp-source').content.querySelector('.shp-hd .chip').textContent };
      }));
      assert.deepEqual(statuses, [
        { legacyClass: true, label: '완료', hover: '완료' },
        { legacyClass: true, label: '휴면', hover: '휴면' },
        { legacyClass: true, label: '완료', hover: '완료' }
      ], 'localized statuses preserve hosted sleep and show retired Pi as done');
      // Order: lead, running, ended, background, peers.
      const order = await frame.evaluate(() => {
        const sel = ['details[data-key="agent-lead"]', '.tgroup.run', '.tgroup.ended', '.tgroup.bg', '.pgroup'];
        const els = sel.map(s => document.querySelector('#agpop ' + s));
        return { present: els.map(Boolean), ordered: els.every((e, i) => i === 0 || (els[i - 1].compareDocumentPosition(e) & Node.DOCUMENT_POSITION_FOLLOWING)),
          run: [...document.querySelectorAll('#agpop .tgroup.run > .agent > details')].map(d => d.getAttribute('data-key')),
          ended: [...document.querySelectorAll('#agpop .tgroup.ended > .agent > details')].map(d => d.getAttribute('data-key')),
          child: !!document.querySelector('#agpop .tgroup.run details[data-key="agent-a1"] ~ .agp-kids details[data-key="agent-a7"]') };
      });
      assert.deepEqual(order, { present: [true, true, true, true, true], ordered: true, run: ['agent-a1', 'agent-a2'], ended: ['agent-a3', 'agent-a4', 'agent-a5', 'agent-a6'], child: true }, 'group order');
      // Header chips: running, done, failed, mail, background; the pin
      // control is a pushpin.
      const head = await frame.evaluate(() => ({ bg: document.querySelector('#agpop .agp-hd .agp-chip.bgt')?.textContent.trim(),
        chips: document.querySelectorAll('#agpop .agp-hd .agp-chip').length, pin: document.querySelector('#agpin use')?.getAttribute('href') }));
      assert.deepEqual(head, { bg: '백그라운드 2', chips: 5, pin: '#l-pin' }, 'header chips and pin icon');
      // The running count reconciles direct and deeper agents; direct
      // children are three-row cards, deeper ones two-row.
      const cards = await frame.evaluate(() => ({ run: document.querySelector('#agpop .agp-hd .agp-run').textContent.trim(),
        d1: !!document.querySelector('#agpop .agp-d1 > details[data-key="agent-a1"] > summary > .agp-r3'),
        kid: !!document.querySelector('#agpop .agp-kid > details[data-key="agent-a7"] > summary > .agp-r2'),
        kid3: !!document.querySelector('#agpop .agp-kid .agp-r3') }));
      assert.deepEqual(cards, { run: '실행 중 2 (+하위 1)', d1: true, kid: true, kid3: false }, 'running count and card rows');
      // The panel hangs below the strip at 560px; its left edge resizes it
      // within 480-680px and the width persists.
      let g = await geo(frame);
      assert.deepEqual(g, { w: 560, below: true, flush: true, stored: null }, 'default panel geometry');
      await shot(tab, `open-${scheme}-1440`);
      const c = await cap(frame);
      await drag(tab, frame, -300);
      g = await geo(frame);
      assert.deepEqual([g.stored, g.below, g.flush], ['680', true, true], 'widening clamps at 680: ' + JSON.stringify(g));
      wide(g.w, 680, c, 'widening clamps at 680');
      await drag(tab, frame, 400);
      g = await geo(frame);
      assert.deepEqual([g.w, g.stored], [480, '480'], 'narrowing clamps at 480: ' + JSON.stringify(g));
      await drag(tab, frame, -80);
      g = await geo(frame);
      assert.deepEqual([g.w, g.stored], [560, '560'], 'drag back to 560: ' + JSON.stringify(g));
      // Sticky header: only the list scrolls.
      const sticky = await frame.evaluate(() => {
        const t = document.getElementById('r-tree'); t.scrollTop = t.scrollHeight;
        const d = t.querySelector('.agp-hd').getBoundingClientRect().top - t.getBoundingClientRect().top;
        const r = { scrolls: t.scrollHeight > t.clientHeight, d }; t.scrollTop = 0; return r;
      });
      assert(!sticky.scrolls || Math.abs(sticky.d) <= 1, 'header stays while the list scrolls: ' + JSON.stringify(sticky));
      // Row expansion: newest four batches, then the full output.
      // The card's activity line replaces the old live slot line under a row.
      assert.equal(await frame.locator('#agpop .brows.live').count(), 0, 'no live slot line under any card');
      await frame.click('#agpop details[data-key="agent-a1"] > summary');
      const shown = () => frame.evaluate(() => [...document.querySelectorAll('#agpop details[data-key="agent-a1"] > .brows > li')].filter(li => li.offsetParent).length);
      assert.equal(await shown(), 4, 'expanded row shows its newest four batches');
      assert(await frame.isVisible('#agpop details[data-key="agent-a1"] > .afull'), 'full output action shows');
      await shot(tab, `expanded-${scheme}-1440`);
      await frame.click('#agpop details[data-key="agent-a1"] > .afull');
      assert.equal(await shown(), 7, 'full output shows every batch');
      assert(!(await frame.isVisible('#agpop details[data-key="agent-a1"] > .afull')), 'action hides once taken');
      // A region swap keeps the row open and full.
      await fetch(process.env.AGPOP_UPDATES + '?caption=' + scheme + '-swap');
      await frame.waitForFunction((c) => document.getElementById('r-tree').textContent.includes(c), scheme + '-swap');
      assert.equal(await frame.evaluate(() => document.querySelector('#agpop details[data-key="agent-a1"]').open), true, 'row stays open across a swap');
      assert.equal(await shown(), 7, 'full output survives a swap');
      assert.equal((await state(frame)).open, true, 'island stays open across a swap');
      // Expand-all opens every running card, then closes them together.
      const runOpen = () => frame.evaluate(() => ({ open: [...document.querySelectorAll('#agpop .tgroup.run > .agp-card > details')].map(d => d.open),
        pressed: document.querySelector('#agpop [data-agp-all]').getAttribute('aria-pressed') }));
      assert.deepEqual(await runOpen(), { open: [true, false], pressed: 'false' }, 'one running card open before expand-all');
      await frame.click('#agpop [data-agp-all]');
      await frame.locator('#agpop [data-agp-all][aria-pressed="true"]').waitFor();
      assert.deepEqual(await runOpen(), { open: [true, true], pressed: 'true' }, 'expand-all opens every running card');
      await shot(tab, `expandall-${scheme}-1440`);
      await frame.click('#agpop [data-agp-all]');
      await frame.locator('#agpop [data-agp-all][aria-pressed="false"]').waitFor();
      assert.deepEqual(await runOpen(), { open: [false, false], pressed: 'false' }, 'collapse-all closes them');
      // Copy writes the card's reply-id and shows its check for a moment.
      const a2 = '#agpop .agp-card:has(> details[data-key="agent-a2"])';
      await frame.click(`${a2} .agp-copy`);
      await frame.waitForFunction((sel) => document.querySelector(sel + ' .agp-copy').classList.contains('is-copied'), a2);
      assert.equal(await frame.evaluate(() => navigator.clipboard.readText()), 'csschild', 'copy writes the reply-id');
      assert.equal(await frame.evaluate((sel) => document.querySelector(sel + ' > details').open, a2), false, 'copy does not toggle the card');
      await frame.waitForFunction((sel) => !document.querySelector(sel + ' .agp-copy').classList.contains('is-copied'), a2);
      // The card shares the same confirmation and plan-token flow as the rail.
      const plan = { target: { id: 'csschild', label: 'worker-css', state: 'running' } };
      const calls = await closeFixture(tab, { csschild: plan });
      const stop = frame.locator(a2 + ' .aclose');
      await stop.click();
      const dialog = await preview(frame, plan);
      await shot(tab, 'interrupt-confirm-' + scheme + '-1440');
      await dialog.locator('.pbtn:not(.danger)').click();
      await dialog.waitFor({ state: 'detached' });
      assert.deepEqual(calls, ['csschild/close-preview']);
      assert.ok(await stop.evaluate(el => el === document.activeElement));
      await stop.click();
      await preview(frame, plan);
      await dialog.locator('.danger').click();
      await stop.waitFor({ state: 'hidden' });
      assert.deepEqual(calls, ['csschild/close-preview', 'csschild/close-preview', 'csschild/close', 'csschild/close-outcome']);
      // Esc, outside click and the close button collapse it.
      await tab.keyboard.press('Escape');
      assert.equal((await state(frame)).open, false, 'Esc closes');
      await frame.click('#sbadge');
      await frame.click('#convo', { position: { x: 3, y: 120 } });
      assert.equal((await state(frame)).open, false, 'outside click closes');
      await frame.click('#sbadge');
      await frame.click('#sbadge');
      assert.equal((await state(frame)).open, false, 'badge toggles');
      await frame.click('#sbadge');
      await frame.click('#agclose');
      assert.equal((await state(frame)).open, false, 'close button closes');
      // Pin: an outside click and Esc leave it open, and it opens again on
      // reload.
      await frame.click('#sbadge');
      await frame.click('#agpin');
      assert.notEqual(await frame.evaluate(() => getComputedStyle(document.querySelector('#agpin svg')).fill), 'none', 'a pinned pushpin is filled');
      await drag(tab, frame, -80);
      g = await geo(frame);
      assert.equal(g.stored, '640', 'a pinned panel resizes: ' + JSON.stringify(g));
      wide(g.w, 640, c, 'a pinned panel resizes');
      await shot(tab, `pinned-resized-${scheme}-1440`);
      await frame.click('#convo', { position: { x: 3, y: 120 } });
      s = await state(frame);
      assert(s.open && s.pinned === 'true', 'pinned island stays open on an outside click: ' + JSON.stringify(s));
      await tab.keyboard.press('Escape');
      s = await state(frame);
      assert(s.open && s.pinned === 'true', 'Esc leaves a pinned island open: ' + JSON.stringify(s));
      await tab.close();
      let again = await open(b, { width: 1440, scheme, ctx, stub: false });
      s = await state(again.frame);
      assert(s.open && s.pinned === 'true' && s.expanded === 'true', 'pin survives a reload');
      g = await geo(again.frame);
      assert.deepEqual([g.below, g.flush, g.stored], [true, true, '640'], 'the width survives a reload: ' + JSON.stringify(g));
      wide(g.w, 640, c, 'the width survives a reload');
      assert.equal(await again.frame.locator('#agpop .agent:not(.root)').count() > 0, true, 'a pinned reload materializes the list');
      // The strip above a panel that opened straight away still draws its connectors.
      await again.frame.waitForFunction(() => (document.querySelector('#agcompact .hud-lines path')?.getAttribute('d') || '').includes('M'));
      await again.frame.click('#agclose');
      await again.tab.close();
      again = await open(b, { width: 1440, scheme, ctx });
      s = await state(again.frame);
      assert(!s.open && s.pinned === 'false', 'close unpins: closed after reload');
      assert.deepEqual(errors.concat(again.errors), [], 'no page errors');
      await ctx.close();
      out[scheme] = 'ok';
    }
    // Narrow screens: the same island shrunk to the conversation cell. In the
    // one-column layout the board tab collapses the conversation gallery to
    // its strip, so Page 0 (composer badge and island) hides with it.
    for (const [width, scheme] of [[700, 'dark'], [700, 'light'], [420, 'dark']]) {
      const { ctx, tab, frame } = await open(b, { width, scheme });
      await shot(tab, `closed-${scheme}-${width}`);
      await frame.click('#sbadge');
      await frame.locator('#agpop .agp-hd').waitFor();
      let s = await state(frame);
      assert(s.open, `${width}: opens`);
      fits(s, `${scheme} ${width}`);
      assert(s.island.width <= s.vw - 16, `${width}: island narrower than the viewport ${JSON.stringify(s.island)}`);
      out[width + scheme] = { width: Math.round(s.island.width), vw: s.vw };
      // The title text node follows the header icon.
      assert.equal(await frame.evaluate(() => { const r = document.createRange(); r.selectNodeContents(document.querySelector('#agpop .agp-title > span')); return r.getClientRects().length; }), 1, `${width}: the island title stays on one line`);
      await frame.click('#agpop details[data-key="agent-a1"] > summary');
      await shot(tab, `open-${scheme}-${width}`);
      await frame.click('#agclose');
      if (await frame.isVisible('#conv-right-group [data-cv-right="board"]')) {
        await frame.click('#sbadge');
        await frame.click('#conv-right-group [data-cv-right="board"]');
        assert(!(await frame.isVisible('#sbadge')), `${width}: the board tab hides the badge with Page 0`);
        s = await state(frame);
        assert(!s.shown, `${width}: the board tab hides the island with the conversation cell ${JSON.stringify(s)}`);
        if (scheme === 'dark') await shot(tab, `board-open-${scheme}-${width}`);
      }
      await ctx.close();
    }
    // No running subagents: the badge remains a muted, usable island
    // trigger. A draft retains the same DOM when the adapter goes away,
    // exercising syncBadge with liveMode=false rather than reloading it.
    {
      const { ctx, tab, frame, errors } = await open(b, { width: 1440 });
      const draft = 'keep this draft while the adapter goes away';
      await frame.locator('#ctext + .wsc-editor').fill(draft);
      // A lazy tree draws no stream update until it is due, and the badge reads
      // the tree: let the idle pass run before pushing one.
      await releaseTreeIdle(frame);
      assert.equal((await fetch(process.env.AGPOP_UPDATES + '?state=zero')).status, 204);
      await frame.waitForFunction(() => document.querySelector('#sbadge .slabel').textContent === '0');
      await frame.locator('#ibadge:not([hidden])').waitFor();
      const checkIdle = async (what) => {
        const idle = await frame.evaluate(() => {
          const badge = document.getElementById('sbadge'), probe = document.createElement('span');
          probe.style.color = 'color-mix(in srgb, var(--wb-fg) 62%, transparent)'; badge.appendChild(probe);
          const idleInk = getComputedStyle(probe).color; probe.remove();
          return { visible: !badge.hidden && badge.getClientRects().length > 0, idle: badge.classList.contains('idle'),
            count: badge.querySelector('.slabel').textContent, spinner: getComputedStyle(badge.querySelector('.ws-spin-blocks, .spin')).display,
            color: getComputedStyle(badge).color, idleInk };
        });
        assert.deepEqual([idle.visible, idle.idle, idle.count, idle.spinner], [true, true, '0', 'none'], `${what}: zero badge stays visible and quiet`);
        assert.equal(idle.color, idle.idleInk, `${what}: idle badge uses 62% foreground`);
        assert.equal((await state(frame)).open, false, `${what}: starts closed`);
        assert.equal((await state(frame)).mode, 'idle', `${what}: empty HUD forest drops to idle pill`);
        await frame.waitForFunction(() => document.querySelector('#agidle .hud-obs'));
        await assertGlass(frame, 'dark', 'idle');
        await frame.click('#sbadge');
        await frame.locator('#agpop details[data-key*="ended"]').first().waitFor();
        const s = await state(frame);
        assert(s.open && s.expanded === 'true', `${what}: zero badge opens the island`);
        assert(await frame.isVisible('#agpop details[data-key*="ended"]'), `${what}: ended agent is accessible`);
        fits(s, what);
        await shot(tab, `${what}-1440`);
        await frame.click('#agclose');
      };
      await checkIdle('zero-running');
      assert.equal((await fetch(process.env.AGPOP_UPDATES + '?state=nonlive')).status, 204);
      await frame.locator('#dash-banner:not([hidden])').waitFor();
      // The lead was working in the zero-running fixture. Its interrupt
      // control now hides, proving the mode event made the page non-live.
      await frame.waitForFunction(() => document.getElementById('ibadge').hidden);
      assert.equal(await frame.inputValue('#ctext'), draft, 'non-live transition retains the draft');
      await checkIdle('non-live');
      assert.deepEqual(errors, [], 'idle and non-live fixtures have no page errors');
      await ctx.close();
      out.idle = 'zero-running and non-live ok';
    }
    console.log(JSON.stringify(out));
  } finally { await b.close(); }
})().catch(e => { console.error(e); process.exit(1); });
