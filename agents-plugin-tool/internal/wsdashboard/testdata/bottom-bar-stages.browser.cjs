// Run by TestIdeShellPhase2BottomBarJS/botWatchStages: the real bottom-bar CSS and
// rail.js on a static bar. The expected stage classes come from trial layouts of
// that bar (T.oracle below), which know nothing of how rail.js picks them; the live
// watcher must reach the same classes from observed sizes alone.
//
// A state is written as the letters of its classes:
//   C bu-compact, I bu-icons, P bu-percent, M bu (mini trigger), K bu-nokbd.
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const { fixedFont, COVERED } = require('./fixed-font.cjs');

// The widths where a stage starts, and so which stages a case meets, follow from the
// text widths. Host fonts would make them differ per machine: these fonts come with the test.
// The cases below hold for these widths; much wider labels hide the camera shortcut sooner.
const FONTS = { BarSans: fixedFont('BarSans', 440), BarMono: fixedFont('BarMono', 600) };
// geometricPrecision keeps fractional advances where the platform would round them to whole pixels.
const FONT_CSS = ':root { --wb-sans: BarSans; --wb-mono: BarMono; font-family: BarSans; } * { text-rendering: geometricPrecision; }';
// A font the browser refuses rejects here, before anything is measured.
const loadFonts = fonts => Promise.all(Object.entries(fonts).map(async ([name, base64]) => {
  const bytes = Uint8Array.from(atob(base64), c => c.charCodeAt(0));
  document.fonts.add(await new FontFace(name, bytes, { weight: '100 900' }).load());
}));

const meter = tag => `<span class="usage-meter"><span class="usage-wtag">${tag}</span><span class="qm"><i class="qm-track"></i></span><span class="usage-pct" aria-hidden="true">46%</span></span>`;
const quota = '<span class="usage-harness"><span class="usage-mark">C</span>' + meter('5h') + meter('wk') + '</span>';
const text = '<span class="usage-harness"><span class="usage-mark">R</span><span class="usage-column">' +
  '<span class="usage-current"><span class="usage-key">Bal</span><span class="usage-number">$4.12</span></span></span></span>';
// OpenRouter key slots: the source label is non-quota text, a status is not. The Antigravity label names a quota.
const slot = part => '<span class="usage-harness" data-or-key="k"><span class="usage-mark">R</span><span class="usage-group-label">Werk + Pi · Default</span>' + part + '</span>';
const slots = quota.replace('</span>', '</span><span class="usage-group-label">Claude/GPT</span>') + quota +
  slot('<span class="usage-column"><span class="usage-current"><span class="usage-key">Bal</span><span class="usage-number">$4.12</span></span></span>') +
  slot('<span class="usage-empty">Key rejected</span>');

// The left cell as dashboard.tmpl writes it, with the trace button that
// dashboard-frontend-dump.js appends and the armed state window-camera.ts sets.
const KEYS = 'Ctrl+Shift+A';
const icon = '<svg class="i li" viewBox="0 0 24 24" aria-hidden="true"></svg>';
const button = (cls, attrs, name, label, extra = '') =>
  `<button type="button" class="bot-btn ${cls}" ${attrs} title="${name}" aria-label="${name}">${icon}<span class="bot-lbl">${label}</span>${extra}</button>`;
const buttons = {
  home: () => button('rail-home', '', 'Home', 'Home'),
  memo: o => button('memo-count', 'id="memo-trigger"', 'Memo', 'Memo', `<span class="memo-badge" data-memo-count>${o.memo || 3}</span>`),
  config: () => button('r-config-global', 'data-scope-entry="global"', 'Open global settings', 'Werkschaft settings'),
  gear: () => button('settings-toggle', 'id="gear"', 'input, theme, and language', 'UI settings'),
  updates: o => button('up-toggle', 'id="upbtn"', 'Updates', 'Updates', `<span class="up-cnt" id="upcnt"${o.count ? '' : ' hidden'}>${o.count || ''}</span>`),
  camera: o => `<button type="button" class="bot-btn camera-toggle" id="camera" data-camera-state="${o.armed ? 'armed' : 'idle'}" ` +
    `title="Armed: press ${KEYS} to freeze" aria-label="Armed: press ${KEYS} to freeze">${icon}` +
    `<span class="wcam-dot" aria-hidden="true"></span><span class="wcam-kbd" aria-hidden="true">${o.armed ? KEYS : ''}</span></button>`,
  trace: o => `<button type="button" class="bot-btn trace-rec" id="trace-rec" data-trace-phase="recording" title="Stop" aria-label="Stop"${o.traceHidden ? ' hidden' : ''}>` +
    '<span class="trace-dot" aria-hidden="true"></span><span class="bot-lbl">REC</span></button>',
};
const LABELLED = ['home', 'memo', 'config', 'gear', 'updates'];
const markup = o => '<!doctype html><html data-can-control><body><footer class="shell-bottom" id="shell-bottom">' +
  `<div class="bot-left" id="slot-bot-left">${(o.left || LABELLED).map(name => buttons[name](o)).join('')}</div>` +
  `<div class="bot-center" id="slot-bot-center"><span class="talert" id="talert"${o.alert ? '' : ' hidden'}>${o.alert || ''}</span></div>` +
  '<div class="bot-right" id="slot-bot-right"><button class="usage-toggle"><span class="usage-mini">%</span>' + (o.handle || quota + quota + text) +
  '</button><span id="locks" style="flex:none;width:34px">Locks</span></div></footer></body></html>';

// Page side: the oracle, the live state and its geometry faults.
function helpers() {
  const CLASSES = { C: 'bu-compact', I: 'bu-icons', P: 'bu-percent', M: 'bu', K: 'bu-nokbd' };
  const ORDER = ['', 'C', 'CI', 'CIP', 'CIPM', 'CIPMK'];
  const MARGIN = 16;
  const $ = id => document.getElementById(id);
  const bar = $('shell-bottom'), left = $('slot-bot-left'), right = $('slot-bot-right'), alert = $('talert');
  const toggle = right.querySelector('.usage-toggle');
  const css = (el, pseudo) => getComputedStyle(el, pseudo), box = el => el.getBoundingClientRect();
  const near = (a, b) => Math.abs(a - b) < 0.5;
  const keyOf = () => Object.keys(CLASSES).filter(k => bar.classList.contains(CLASSES[k])).join('');
  const names = new Map([...left.children].map(el => [el, [el.title, el.getAttribute('aria-label')]]));
  // One real layout with the classes of key: does the handle fit its cell with
  // spare px left over, and how wide is the cell? alone empties the left cell.
  function trial(key, { spare = 0, alone = false } = {}) {
    for (const k in CLASSES) bar.classList.toggle(CLASSES[k], key.includes(k));
    left.style.display = alone ? 'none' : '';
    toggle.style.marginInlineStart = spare + 'px';
    const cell = box(right), handle = box(toggle);
    return { fits: handle.left - spare >= cell.left - 0.5 && handle.right <= cell.right + 0.5, cell: cell.width };
  }
  window.T = {
    key: keyOf,
    size: w => { bar.style.right = 'auto'; bar.style.width = w + 'px'; },
    // The state the ticket asks for at this width, for labels that are shown now
    // and for labels that are folded now, by trial alone.
    oracle() {
      const saved = bar.className, memo = new Map();
      const tried = (key, opts = {}) => {
        const id = key + JSON.stringify(opts);
        if (!memo.has(id)) memo.set(id, trial(key, opts));
        return memo.get(id);
      };
      trial('');
      // The 600px rule removes the labels outright: always icons, so always compact.
      const anyLabel = left.querySelector('.bot-lbl'), floor = !!anyLabel && css(anyLabel).display === 'none';
      const alertShown = css(alert).display !== 'none';
      const centred = alertShown && matchMedia('(min-width: 1100px)').matches;
      // Narrow alerts always get the mini trigger, even when the meters fit.
      const first = ORDER.find(key => (!floor || !alertShown || key.includes('M')) && tried(key).fits);
      const step = first === undefined ? ORDER.at(-1) : first;
      const pick = folded => {
        const spare = folded ? MARGIN : 0;
        let key = step;
        // Labels show only beside a compact handle that fits, and return only with the margin.
        if (key.length < 2 && (floor || !tried('C', { spare }).fits)) key = 'CI';
        // The capped cell beside a centred alert: too narrow for the compact handle even with
        // no left cell at all. The labels stay unless they are what the smaller handle needs,
        // or they leave the right cell nothing.
        if (key.length > 1 && centred && !floor && !tried('C', { alone: true, spare: -spare }).fits) {
          const handle = key.replace(/[IK]/g, '');
          const { cell } = tried(handle);
          if (cell > 0 && (tried(handle, { spare }).fits || tried(key).cell <= cell + 0.1)) key = handle;
        }
        return key;
      };
      // The fallback takes a right cell squeezed to nothing for an unrendered one and stops there.
      const fallback = ORDER.find(key => tried(key).fits || tried(key).cell === 0);
      const out = { shown: pick(false), folded: pick(true), step, fits: first !== undefined, fallback: fallback === undefined ? ORDER.at(-1) : fallback };
      left.style.display = toggle.style.marginInlineStart = '';
      bar.className = saved;
      return out;
    },
    sweep(from, to) {
      const saved = bar.style.cssText, out = [];
      for (let w = from; w >= to; w--) { this.size(w); out.push({ w, ...this.oracle() }); }
      bar.style.cssText = saved;
      return out;
    },
    // The fallback without ResizeObserver: its return value and the state it leaves.
    fallback() {
      const saved = bar.className, value = window.WsRail.botFit(bar, window), key = keyOf();
      bar.className = saved;
      return [value, key];
    },
    // What is wrong with the settled bar in state key. Only a bar that fits keeps its cells apart.
    faults(key, fits) {
      const out = [], on = k => key.includes(k), hidden = el => css(el).visibility === 'hidden' && box(el).width > 0;
      const r = box(right), l = box(left), t = box(toggle), c = box(alert);
      const inside = (el, host) => { const a = box(el), b = box(host); return a.width > 0 && a.left >= b.left - 0.5 && a.right <= b.right + 0.5 && a.top >= b.top - 0.5 && a.bottom <= b.bottom + 0.5; };
      // Painted, whole, and the topmost thing at its own centre: nothing clips or covers it.
      const readable = (el, host) => {
        const b = box(el);
        return css(el).visibility === 'visible' && inside(el, host) && (!fits || el.contains(document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2)));
      };
      if (fits) {
        if (l.right > r.left + 0.5) out.push('the cells overlap');
        if (t.left < r.left - 0.5 || t.right > r.right + 0.5) out.push('handle leaves the right cell');
        if (c.width && (c.left < l.right - 0.5 || c.right > t.left + 0.5)) out.push('alert overlap');
        if (r.right <= innerWidth && !readable(toggle, right)) out.push('handle unreachable');
      }
      // The mini trigger clips the whole handle, so there only the cells and buttons count.
      for (const el of [right, left, ...left.children, ...(on('M') ? [] : [toggle])]) if (el.scrollWidth > el.clientWidth + 1) out.push((el.id || el.className) + ' scrolls');
      for (const qm of toggle.querySelectorAll('.qm')) {
        if (!near(box(qm).width, on('C') ? 36 : 56)) out.push('meter width');
        if (hidden(qm) !== on('P')) out.push('meter');
      }
      for (const pct of toggle.querySelectorAll('.usage-pct')) {
        const p = box(pct), tag = box(pct.parentNode.querySelector('.usage-wtag')), shows = on('P') && !on('M');
        if (!(p.width > 0) || hidden(pct) === shows) out.push('percentage');
        if (shows && (p.left < tag.right || p.right > t.right)) out.push('percentage place');
      }
      for (const col of toggle.querySelectorAll('.usage-column')) if (hidden(col) !== on('C')) out.push('non-quota text');
      for (const label of toggle.querySelectorAll('.usage-group-label')) {
        if (hidden(label) !== on(label.parentNode.hasAttribute('data-or-key') ? 'C' : 'M')) out.push('group label ' + label.textContent);
      }
      for (const status of toggle.querySelectorAll('.usage-empty')) if (hidden(status) !== on('M')) out.push('status text');

      let edge = -Infinity;
      for (const el of left.children) {
        if (names.get(el).join() !== [el.title, el.getAttribute('aria-label')].join() || !el.title) out.push('button name ' + el.id);
        if (!box(el).width) continue;
        const what = el.id || el.className, label = el.querySelector('.bot-lbl'), svg = el.querySelector('svg');
        if (box(el).left < edge) out.push(what + ' overlaps its neighbour');
        edge = box(el).right;
        if (svg && !readable(svg, el)) out.push(what + ' icon');
        if (!label) continue;
        const gone = css(label).display === 'none'; // <= 600px
        if (gone ? !on('I') : hidden(label) !== on('I')) out.push(what + ' label');
        if (!on('I') && !readable(label, el)) out.push(what + ' label is cut');
        const wide = el.matches('.memo-count, .trace-rec');
        if (!wide && near(box(el).width, 22) !== on('I')) out.push(what + ' width ' + box(el).width);
      }
      const badge = left.querySelector('.memo-badge'), dot = left.querySelector('.trace-dot'), count = $('upcnt'), kbd = left.querySelector('.wcam-kbd');
      if (badge) {
        if (!readable(badge, badge.parentNode) || badge.scrollWidth > badge.clientWidth + 1 || parseFloat(css(badge).fontSize) < 10) out.push('memo count');
        if (box(badge).left < box(badge.parentNode.querySelector('svg')).right) out.push('memo count covers its icon');
      }
      if (dot && box(dot.parentNode).width && !(readable(dot, dot.parentNode) && near(box(dot).width, 7) && near(box(dot).height, 7))) out.push('trace dot');
      if (count && !count.hidden && box(count.parentNode).width) {
        const u = box(count.parentNode), n = box(count), mark = css(count, '::after');
        if (!on('I')) { if (!readable(count, count.parentNode)) out.push('update count'); }
        else if (mark.content === 'none' || mark.visibility !== 'visible' || mark.width !== '5px' || mark.height !== '5px' || !near(u.right - n.right, 3) || !near(n.top - u.top, 3) || !near(css(count).opacity * mark.opacity * 100, 80)) out.push('update dot');
      }
      if (kbd && kbd.textContent) {
        const gone = css(kbd).display === 'none', camera = kbd.parentNode;
        if (matchMedia('(max-width: 600px)').matches ? !gone : gone || hidden(kbd) !== on('K')) out.push('camera shortcut');
        if (!gone && !on('K') && !readable(kbd, camera)) out.push('camera shortcut is cut');
        if (!camera.title.includes(kbd.textContent)) out.push('camera title');
        if (css(camera.querySelector('.wcam-dot')).display !== 'block') out.push('camera dot');
      }
      return out;
    },
    // Class changes over rendered frames: a causal barrier, not a sleep.
    flips: () => new Promise(resolve => {
      const seen = [], mo = new MutationObserver(recs => recs.forEach(rec => seen.push(rec.oldValue + ' -> ' + bar.className)));
      mo.observe(bar, { attributes: true, attributeFilter: ['class'], attributeOldValue: true });
      let frames = 0;
      const tick = () => {
        if (++frames < 12) { requestAnimationFrame(tick); return; }
        mo.disconnect();
        resolve(seen);
      };
      requestAnimationFrame(tick);
    }),
  };
}

const LONG_ALERT = 'Approval waiting for a tool call';
const WIDE_ALERT = 'Approval waiting for a tool call that has been running for a long time in another session and needs attention';
const ALL = ['', 'C', 'CI', 'CIP', 'CIPM', 'CIPMK'];
// down: the states from wide to narrow. up: from narrow to wide, the same ones unless given.
const cases = [
  { name: 'base', down: ALL },
  { name: 'every badge', left: [...LABELLED, 'camera', 'trace'], armed: true, count: '12', memo: '128', down: ALL, keysHelp: true },
  { name: 'armed camera', left: [...LABELLED, 'camera'], armed: true, down: ALL, keysHelp: true },
  { name: 'idle camera', left: [...LABELLED, 'camera'], count: '3', down: ALL },
  { name: 'used up', handle: (quota + quota + text).replaceAll('46%', '100%'), down: ALL },
  { name: 'OpenRouter key slots', left: ['home', 'memo', 'updates'], handle: slots, down: ALL },
  // Percentages no narrower than the compact meter give nothing back: passed over.
  { name: 'percentages as wide as the meters', css: '.shell-bottom .usage-pct { width: 36px; }', down: ['', 'C', 'CI', 'CIPM', 'CIPMK'] },
  { name: 'percentages wider than the meters', css: '.shell-bottom .usage-pct { font-size: 24px; }', down: ['', 'C', 'CI', 'CIPM', 'CIPMK'] },
  { name: 'non-quota text only', handle: text, down: ['', 'C', 'CI', 'CIPM', 'CIPMK'] },
  { name: 'status only', handle: '<span class="usage-harness"><span class="usage-empty">Plan usage</span></span>', down: ['', 'CI', 'CIPM', 'CIPMK'] },
  // No label to fold: the stage is passed over on the way down.
  { name: 'no labelled button', left: ['camera'], to: 100, down: ['', 'C', 'CIP', 'CIPM', 'CIPMK'], up: ['CIPMK', 'CIPM', 'CIP', 'CI', 'C', ''] },
  // Centred alert. A wide left cell squeezes the handle itself, so its labels fold. Once the
  // cap is too narrow for the compact handle, they are back for as long as the mini trigger fits beside them.
  { name: 'alert, wide left cell', alert: LONG_ALERT, to: 560, down: ['', 'C', 'CI', 'CIP', 'CPM', 'CIPM'] },
  // A narrow left cell does not: the cap does, so the labels stay until they are in the way of the mini trigger.
  { name: 'alert, capped cell', left: ['home', 'memo'], alert: LONG_ALERT, to: 360, down: ['', 'C', 'CP', 'CPM', 'CIPM'] },
  { name: 'alert, capped cell, armed camera', left: ['home', 'camera'], armed: true, alert: LONG_ALERT, to: 460, down: ['', 'C', 'CP', 'CPM'] },
  // The labels leave the alert itself no room: its own width shows only after the fold.
  { name: 'alert squeezed by the left cell', left: [...LABELLED, 'camera', 'trace'], armed: true, count: '12', alert: WIDE_ALERT, viewport: 1800, to: 900, down: ['', 'C', 'CI', 'CIP', 'CIPM'] },
  // CSS already folds the labels at this viewport width.
  { name: 'icon-only viewport', viewport: 560, left: [...LABELLED, 'camera', 'trace'], armed: true, count: '12', handle: quota + text, down: ['CI', 'CIP', 'CIPM', 'CIPMK'] },
  { name: 'icon-only viewport, alert', viewport: 600, left: ['home', 'memo'], handle: quota, alert: 'Approval', to: 130, down: ['CIPM', 'CIPMK'] },
];

// The states met along rows, and [row before, row after] where they change.
function walk(rows, folded) {
  const path = rows.map(row => {
    const key = folded ? row.folded : row.shown;
    folded = key.includes('I');
    return { w: row.w, key, fits: row.fits };
  });
  return { path, edges: path.slice(1).flatMap((row, i) => row.key === path[i].key ? [] : [[path[i], row]]), keys: path.map(row => row.key).filter((key, i, all) => key !== all[i - 1]) };
}

// A page with one bar. folded follows the asserted states: it is the direction the margin depends on.
async function open(browser, opts) {
  const page = await browser.newPage();
  applyDefaultTimeouts(page);
  await page.setViewportSize({ width: opts.viewport || 1400, height: 400 });
  const html = markup(opts);
  assert.match(html, COVERED, 'the fixture fonts cover every character of the bar');
  await page.setContent(html);
  await page.addStyleTag({ content: FONT_CSS });
  await page.evaluate(loadFonts, FONTS);
  for (const file of ['dashboard-shell.css', 'dashboard-ide-shell.css', 'dashboard-ide-shell-handles.css', 'usage.css', 'memo.css']) {
    await page.addStyleTag({ content: readAssetSource('wsdashboard', file) });
  }
  if (opts.css) await page.addStyleTag({ content: opts.css });
  await page.addScriptTag({ content: readAssetSource('wswhiteboard', 'layout-phase.js') });
  await page.addScriptTag({ content: readAssetSource('wsdashboard', 'rail.js') });
  await page.evaluate(helpers);
  await page.evaluate(() => window.WsRail.botWatch(document.getElementById('shell-bottom'), window));
  let folded = false;
  // The watcher reaches the oracle's state.
  const reach = async (label, want) => {
    const oracle = await page.evaluate(() => window.T.oracle()), key = folded ? oracle.folded : oracle.shown;
    if (want !== undefined) assert.equal(key, want, `${label}: trial layouts (${JSON.stringify(oracle)}, labels ${folded ? 'folded' : 'shown'} before)`);
    try {
      await page.waitForFunction(k => window.T.key() === k, key);
    } catch (error) {
      throw new Error(`${label}: botWatch stays at "${await page.evaluate(() => window.T.key())}", trial layouts say "${key}" (${JSON.stringify(oracle)}, labels ${folded ? 'folded' : 'shown'} before)`, { cause: error });
    }
    folded = key.includes('I');
    return { key, oracle };
  };
  return {
    page, reach,
    // It also stays there and leaves the bar intact.
    async settle(label, want) {
      const { key, oracle } = await reach(label, want);
      assert.deepEqual(await page.evaluate(() => window.T.flips()), [], `${label}: classes flip`);
      assert.equal(await page.evaluate(() => window.T.key()), key, `${label}: state holds`);
      assert.deepEqual(await page.evaluate(([k, fits]) => window.T.faults(k, fits), [key, oracle.fits]), [], `${label}: geometry in state "${key}"`);
      return key;
    },
    size: w => page.evaluate(width => window.T.size(width), w),
    sweep: (from, to) => page.evaluate(([a, b]) => window.T.sweep(a, b), [from, to]),
  };
}

async function runCase(browser, c) {
  const bar = await open(browser, c), at = async (w, label, want) => { await bar.size(w); return bar.settle(`${c.name}, ${w}px ${label}`, want); };
  const widest = c.viewport || 1400, narrowest = c.to || 160;
  const rows = await bar.sweep(widest, narrowest), down = walk(rows, false), up = walk([...rows].reverse(), down.path.at(-1).key.includes('I'));
  const trace = JSON.stringify([down.edges, up.edges]);
  assert.deepEqual(down.keys, c.down, `${c.name}: states from wide to narrow (${trace})`);
  assert.deepEqual(up.keys, c.up || [...c.down].reverse(), `${c.name}: states from narrow to wide (${trace})`);
  if (c.keysHelp) assert.ok(down.edges.at(-1)[1].fits, `${c.name}: the bar fits once the shortcut is hidden (${trace})`);

  // Both sides of every boundary, in the direction that crosses it.
  await at(widest, 'at first', c.down[0]);
  for (const { edges, label } of [{ edges: down.edges, label: 'narrowing' }, { edges: up.edges, label: 'widening' }]) {
    for (const [before, after] of edges) {
      await at(before.w, label, before.key);
      const [value, key] = await bar.page.evaluate(() => window.T.fallback());
      const row = rows.find(r => r.w === before.w);
      assert.deepEqual([value, key], [row.fallback.includes('M') ? 1 : 0, row.fallback], `${c.name}, ${before.w}px: botFit tries the stages in order`);
      await at(after.w, label, after.key);
    }
    await at(label === 'narrowing' ? narrowest : widest, label);
  }

  // Straight into the middle of every state from either end.
  const middles = [widest, ...down.edges.map(([, after]) => after.w)].map((w, i, all) => Math.round((w + (i + 1 < all.length ? all[i + 1] : narrowest)) / 2));
  // The cap has a margin of its own: just past it, folded labels are still folded.
  const jumps = c.alert ? [...middles, ...down.edges.flatMap(([before, after]) => [before.w, after.w])] : middles;
  for (const w of jumps) {
    for (const [end, from] of [[widest, 'wide'], [narrowest, 'narrow']]) {
      await bar.size(end); await bar.reach(`${c.name}, ${end}px`);
      await at(w, `straight from the ${from} end`);
    }
  }

  // The return margin in the plain grid: 16px wide, where the labels keep the state they came with.
  const fold = down.edges.find(([before, after]) => !before.key.includes('I') && after.key.includes('I'));
  const back = up.edges.find(([before, after]) => before.key.includes('I') && !after.key.includes('I'));
  if (!c.alert && fold && c.left?.length !== 1) {
    assert.equal(back[1].w - fold[0].w, 16, `${c.name}: labels fold below ${fold[0].w}px and return at ${back[1].w}px`);
    const mid = fold[0].w + 8;
    await bar.size(widest); await bar.reach(`${c.name}, ${widest}px`);
    assert.ok(!(await at(mid, 'inside the margin, narrowing')).includes('I'), `${c.name}: labels stay shown inside the margin`);
    await bar.size(narrowest); await bar.reach(`${c.name}, ${narrowest}px`);
    assert.ok((await at(mid, 'inside the margin, widening')).includes('I'), `${c.name}: labels stay folded inside the margin`);
  }
  await bar.page.close();
}

// Live changes at a fixed width: counts, labels, hidden buttons, the camera, the locks and an alert.
async function runLive(browser) {
  const bar = await open(browser, { left: [...LABELLED, 'camera', 'trace'], traceHidden: true }), { page, settle } = bar;
  const { path } = walk(await bar.sweep(1400, 160), false);
  const last = key => path.filter(row => row.key === key).at(-1).w;
  const size = async (w, key) => { await bar.size(w); await settle(`live, ${w}px`, key); };
  const change = async (label, want, fn, arg) => { await page.evaluate(fn, arg); await settle('live: ' + label, want); };
  const text = ([sel, value]) => { document.querySelectorAll(sel).forEach(el => { el.textContent = value; }); };
  const hide = ([id, value]) => { document.getElementById(id).hidden = value; };
  const count = value => { const el = document.getElementById('upcnt'); el.textContent = value; el.hidden = !value; };
  const arm = keys => { const el = document.getElementById('camera'); el.dataset.cameraState = keys ? 'armed' : 'idle'; el.querySelector('.wcam-kbd').textContent = keys; };
  const locks = w => { document.getElementById('locks').style.width = w + 'px'; };
  const alert = value => { const el = document.getElementById('talert'); el.textContent = value; el.hidden = !value; };

  // Every addition to the left cell folds the labels at the last width they fit. Taking it
  // back leaves them folded: that width has nothing to spare. 16px more bring them back.
  const labels = last('C');
  for (const [label, add, remove] of [
    ['update count', () => page.evaluate(count, '3'), () => page.evaluate(count, '')],
    ['longer label', () => page.evaluate(text, ['#upbtn .bot-lbl', 'Aktualisierungen']), () => page.evaluate(text, ['#upbtn .bot-lbl', 'Updates'])],
    ['memo count', () => page.evaluate(text, ['.memo-badge', '128']), () => page.evaluate(text, ['.memo-badge', '3'])],
    ['trace button', () => page.evaluate(hide, ['trace-rec', false]), () => page.evaluate(hide, ['trace-rec', true])],
    ['armed camera', () => page.evaluate(arm, KEYS), () => page.evaluate(arm, '')],
    ['wider locks', () => page.evaluate(locks, 40), () => page.evaluate(locks, 34)],
  ]) {
    await size(labels + 16, 'C'); await size(labels, 'C');
    await add(); await settle(`live: ${label} added`, 'CI');
    await remove(); await settle(`live: ${label} removed`, 'CI');
  }
  // A right-side width that keeps moving by a few px does not toggle the labels either way.
  await size(labels + 8, 'CI');
  for (const w of [30, 38, 34]) await change(`folded, locks ${w}px`, 'CI', locks, w);
  await size(labels + 16, 'C'); await size(labels + 8, 'C');
  for (const w of [30, 38, 34]) await change(`shown, locks ${w}px`, 'C', locks, w);

  // A hidden button frees more than the margin.
  await size(labels - 1, 'CI');
  await change('button hidden', 'C', hide, ['upbtn', true]);
  await change('button shown', 'CI', hide, ['upbtn', false]);

  // The 600px rule takes the labels in any width; leaving it needs the margin again.
  await size(labels + 16, 'C'); await size(labels, 'C');
  await page.setViewportSize({ width: 600, height: 400 }); await settle('live: 600px viewport', 'CI');
  await bar.size(1400); await settle('live: 600px viewport with room to spare', 'CI');
  await bar.size(labels + 15); await settle('live: 600px viewport again', 'CI');
  await page.setViewportSize({ width: 601, height: 400 }); await settle('live: 601px viewport', 'CI');
  await size(labels + 16, 'C');
  await page.setViewportSize({ width: 1400, height: 400 }); await settle('live: 1400px viewport', 'C');

  // The later stages have no margin.
  await size(last('CIP'), 'CIP');
  await change('wider percentages', 'CIPM', text, ['.usage-pct', '100%']);
  await change('percentages restored', 'CIP', text, ['.usage-pct', '46%']);
  await size(last('CIPM'), 'CIPM');
  await change('camera armed', 'CIPMK', arm, KEYS);
  await change('camera idle', 'CIPM', arm, '');

  await size(1400, ''); await size(last(''), '');
  await page.evaluate(alert, LONG_ALERT);
  assert.notEqual(await settle('live: alert shown'), '', 'live: the alert takes room from the handle');
  await change('alert cleared', '', alert, '');
  await size(labels + 16, 'C');
  await page.evaluate(alert, WIDE_ALERT);
  assert.ok((await settle('live: alert squeezed by the labels')).includes('I'), 'live: the labels give way to the alert');
  await change('squeezed alert cleared', 'C', alert, '');
  // An alert that leaves the right cell nothing even beside icons: the labels stay folded.
  await size(1400, '');
  await page.evaluate(alert, WIDE_ALERT.repeat(3));
  const full = await bar.reach('live: alert as wide as the bar', 'CIPMK');
  assert.ok(await page.evaluate(() => document.getElementById('slot-bot-right').getBoundingClientRect().width === 0), 'live: the alert leaves the right cell nothing');
  assert.deepEqual(await page.evaluate(() => window.T.flips()), [], 'live: alert as wide as the bar: classes flip');
  assert.equal(await page.evaluate(() => window.T.key()), full.key, 'live: alert as wide as the bar: state holds');
  await change('widest alert cleared', '', alert, '');
  await page.close();
}

// With no Insights entry, only the alert's box changes when hidden toggles.
async function runNarrowAlert(browser) {
  const { page, settle } = await open(browser, { viewport: 600, handle: quota });
  try {
    await page.evaluate(text => { document.getElementById('talert').textContent = text; }, WIDE_ALERT);
    await settle('narrow alert initially hidden', 'CI');
    for (const [hidden, key] of [[false, 'CIPM'], [true, 'CI']]) {
      await page.evaluate(value => { document.getElementById('talert').hidden = value; }, hidden);
      // Let the watcher respond before the oracle tries any layouts.
      await page.waitForFunction(want => window.T.key() === want, key);
      await settle(hidden ? 'narrow alert hidden' : 'narrow alert shown', key);
      if (!hidden) {
        const alert = await page.locator('#talert').evaluate(el => {
          const style = getComputedStyle(el);
          return [el.textContent, style.display, style.whiteSpace, style.textOverflow, el.clientWidth > 0 && el.scrollWidth > el.clientWidth];
        });
        assert.deepEqual(alert, [WIDE_ALERT, 'block', 'nowrap', 'ellipsis', true], 'the long alert truncates on one line');
      }
    }
  } finally { await page.close(); }
}

async function run() {
  const browser = await chromium.launch({ headless: true,
    ...(process.env.WS_CHROMIUM_EXECUTABLE ? { executablePath: process.env.WS_CHROMIUM_EXECUTABLE } : {}) });
  const failures = [];
  try {
    const jobs = [() => runLive(browser), () => runNarrowAlert(browser), ...cases.map(c => () => runCase(browser, c))];
    const worker = async () => {
      for (let job = jobs.shift(); job; job = jobs.shift()) {
        try { await job(); } catch (error) { failures.push(error.stack + (error.cause ? '\n  cause: ' + error.cause.message : '')); }
      }
    };
    await Promise.all([worker(), worker(), worker(), worker()]);
  } finally { await browser.close(); }
  if (failures.length) throw new Error(`${failures.length} failed:\n${failures.join('\n')}`);
}

module.exports = { run };
