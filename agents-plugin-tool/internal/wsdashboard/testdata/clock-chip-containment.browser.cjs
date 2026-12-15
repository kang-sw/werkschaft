const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE || 'playwright');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { readAssetSource } = require('./asset-source.cjs');

// Keep the same bounded cases as clock-chip-containment.test.cjs.
const min = 60_000, hour = 60 * min;
const samples = [0, 59_000, min, 59 * min + 59_000, hour, 99 * hour + 59 * min, 999 * hour + 59 * min];
const tables = path.resolve(__dirname, '../../wsi18n/tables');
const locales = fs.readdirSync(tables).filter(name => name.endsWith('.json')).sort();

// Use the actual rail hover card and live conversation layout paths. Size only
// the outer hosts; neither the timers nor their layout boundaries get overrides.
const markup = `
  <div style="width:300px"><div class="rhc-block rhc-act">
    <div class="rhc-bhd"><span class="rhc-lbl"></span><span class="rhc-since"><time class="t" data-ms="1700000000000" data-f="since">—</time></span></div>
  </div></div>
  <main class="dgrid live" data-layout="tabs" style="width:650px;height:500px">
    <section class="conv-gal" data-cv-active="main"><div class="conv-viewport"><div class="convo-shell">
      <div id="convo" class="convo"><div class="r-convlive"><div class="conv clive" data-phase="thinking">
        <div class="activity"><span class="spin"></span><span class="act-copy">…<time class="act-t" data-ms="1700000000000" data-f="since">—</time> <span class="act-turn">(<time class="act-t" data-ms="1700000000000" data-f="since">—</time>)</span></span></div>
      </div></div></div>
    </div></div></section>
  </main>`;

async function mount(page) {
  const css = readAssetSource('wswhiteboard', 'page.css') + readAssetSource('wsdashboard', 'dashboard.css');
  await page.setContent('<!doctype html><style>' + css + '</style>' + markup);
  // Only mount the formatters. Supply a deterministic now to fmtTime so each
  // marked interval contains one clock update and no background tick loop.
  const dashboard = readAssetSource('wsdashboard', 'dashboard.js');
  const ticks = readAssetSource('wsdashboard', 'dashboard-ticks.js');
  const start = dashboard.indexOf('  // --- times:');
  const end = dashboard.indexOf("  // A usage limit's pace:", start);
  const tickEnd = ticks.indexOf('  function tickTimes');
  assert.ok(start >= 0 && end > start && tickEnd > 0, 'dashboard time formatters');
  await page.addScriptTag({ content: ticks.slice(0, tickEnd) +
    readAssetSource('wsdashboard', 'dashboard-time-format.js') + dashboard.slice(start, end) });
}

async function measureLocale({ lang, table, samples, wrap }) {
  window.wsI18n = { lang, t: table };
  window.wsT = (key, ...args) => table[key].replace(/\{(\d+)\}/g, (_, i) => String(args[i]));
  document.documentElement.lang = lang;
  const rail = document.querySelector('time.t[data-f="since"]');
  const activity = document.querySelector('.activity');
  const copy = activity.querySelector('.act-copy');
  const phase = copy.querySelector(':scope > .act-t');
  const turn = copy.querySelector('.act-turn');
  document.querySelector('.rhc-lbl').textContent = wsT('hover.act');
  copy.firstChild.data = wsT('convo.activity', wsT('phase.thinking')) + ' · ';
  turn.firstChild.data = '(' + wsT('convo.activity.turn') + ' ';
  turn.querySelector('time').textContent = dur(samples.at(-1));
  await document.fonts.ready;
  // Read the whole boundary, including the auto-height activity row. The same
  // snapshot must detect growth when the wrapping control narrows the card.
  function snapshot(el) {
    const boxes = [];
    for (let p = el; p; p = p.parentElement) {
      const { x, y, width, height } = p.getBoundingClientRect();
      boxes.push({ name: p.className || p.tagName, x, y, width, height });
    }
    return boxes;
  }
  function textBox(node) {
    const range = document.createRange();
    range.selectNodeContents(node);
    return { ...range.getBoundingClientRect().toJSON(), fragments: range.getClientRects().length };
  }

  function copyFragments() {
    const range = document.createRange();
    range.selectNodeContents(copy);
    return Array.from(range.getClientRects(), r => r.toJSON());
  }
  const rows = [];
  for (const [kind, el] of [['rail', rail], ['inline', phase]]) {
    const boundary = kind === 'rail' ? rail : activity;
    for (const ms of samples) {
      const id = 'clock/' + lang + '/' + kind + '/' + ms;
      const expected = dur(ms);
      const before = el.textContent;
      const baseline = snapshot(boundary); // flush any locale changes before marking
      performance.mark(id + '/start');
      fmtTime(el, Number(el.dataset.ms) + ms);
      const box = el.getBoundingClientRect().toJSON(); // synchronously flush this tick
      const after = snapshot(boundary);
      performance.mark(id + '/end');
      const style = getComputedStyle(el);
      const row = {
        id, kind, expected, before, text: el.textContent, title: el.title,
        box, glyphs: textBox(el.firstChild), contain: style.contain, display: style.display,
        numeric: style.fontVariantNumeric, whiteSpace: style.whiteSpace, overflow: style.overflow,
      };
      if (JSON.stringify(baseline) !== JSON.stringify(after)) row.moved = { baseline, after };
      if (kind === 'inline') {
        row.activity = activity.getBoundingClientRect().toJSON();
        row.autoHeight = activity.computedStyleMap().get('height').toString();
        row.convHeight = after.find(b => b.name === 'conv clive').height;
        row.separator = phase.nextSibling.data;
        row.boundary = getComputedStyle(activity).contain;
        row.line = copyFragments();
        row.space = textBox(phase.nextSibling);
        row.next = turn.getBoundingClientRect().toJSON();
      }
      rows.push(row);
    }
  }
  let control;
  if (wrap) {
    const before = snapshot(activity);
    performance.mark('clock/control/start');
    document.querySelector('.dgrid').style.width = '180px';
    const after = snapshot(activity);
    performance.mark('clock/control/end');
    control = { before, after, line: copyFragments() };
  }
  return { rows, control };
}

// A localized line can contain multiple script runs with different metrics.
function singleLine(line) {
  return line.length > 0 && Math.max(...line.map(r => r.top)) < Math.min(...line.map(r => r.bottom));
}

function checkGeometry(row) {
  const { id, box, glyphs, text } = row;
  const evidence = id + ' ' + JSON.stringify(row);
  assert.ok(text && text !== row.before && text === row.expected && row.title.startsWith(text), evidence);
  assert.ok(!row.moved, 'ancestor moved: ' + evidence);
  assert.equal(row.numeric, 'tabular-nums', evidence);
  assert.equal(row.whiteSpace, 'nowrap', evidence);
  assert.ok(glyphs.width > 0 && glyphs.height > 0 && glyphs.fragments === 1, evidence);
  // DOMRects are quantized to fractions of a CSS pixel.
  const epsilon = 0.05;
  const inside = (inner, outer) => inner.left >= outer.left - epsilon && inner.right <= outer.right + epsilon &&
    inner.top >= outer.top - epsilon && inner.bottom <= outer.bottom + epsilon;
  assert.ok(inside(glyphs, box), 'clipped text: ' + evidence);
  if (row.kind === 'rail') {
    assert.equal(row.display, 'inline-block', evidence);
    assert.equal(row.contain, 'size layout style', evidence);
    assert.equal(row.overflow, 'clip', evidence);
    return;
  }

  assert.equal(row.autoHeight, 'auto', evidence);
  assert.equal(row.separator, ' ', evidence);
  assert.equal(row.boundary, 'layout paint', evidence);
  assert.equal(row.display, 'inline', evidence);
  assert.equal(row.contain, 'none', evidence);
  assert.equal(row.overflow, 'visible', evidence);
  assert.ok(Math.abs(box.width - glyphs.width) <= epsilon, 'reserved width: ' + evidence);
  const { line, space, next, activity } = row;
  assert.ok(singleLine(line) && line.every(r => inside(r, activity)), 'activity wrapped: ' + evidence);
  assert.ok(space.width > 0 && next.width > 0 && Math.abs(next.left - glyphs.right - space.width) <= epsilon, 'unexpected gap: ' + evidence);
}

function checkWrap({ before, after, line }) {
  const deltas = {};
  assert.ok(line.length > 1 && !singleLine(line), 'control must wrap');
  for (const name of ['activity', 'conv clive']) {
    const a = before.find(b => b.name === name);
    const b = after.find(b => b.name === name);
    assert.ok(b.width < a.width && b.height > a.height, 'narrow control ' + JSON.stringify({ a, b }));
    deltas[name] = [a.height, b.height];
  }
  return deltas;
}

function tickLayouts(events, id) {
  const start = events.filter(e => e.name === id + '/start');
  const end = events.filter(e => e.name === id + '/end');
  assert.equal(start.length, 1, id + ' start');
  assert.equal(end.length, 1, id + ' end');
  const within = events.filter(e => e.pid === start[0].pid && e.tid === start[0].tid &&
    e.ts >= start[0].ts && e.ts <= end[0].ts);
  const layouts = within.filter(e => e.name === 'Layout');
  assert.ok(layouts.length, id + ' has no Layout trace');
  const invalidations = within.filter(e => e.name === 'InvalidateLayout').map(e => e.args.data.nodeId);
  const changes = within.filter(e => e.name === 'LayoutInvalidationTracking')
    .map(e => e.args.data.nodeName + ' ' + e.args.data.reason);
  assert.ok(invalidations.length && invalidations.every(Number.isInteger), id + ' missing invalidation IDs');
  return layouts.map(e => {
    const roots = e.args.endData?.layoutRoots;
    const { partialLayout, dirtyObjects, totalObjects } = e.args.beginData;
    assert.ok(roots?.length && roots.every(r => Number.isInteger(r.nodeId) && r.nodeName) &&
      typeof partialLayout === 'boolean' && Number.isInteger(dirtyObjects) && dirtyObjects > 0 &&
      Number.isInteger(totalObjects) && totalObjects >= dirtyObjects, id + ' incomplete trace ' + JSON.stringify(e.args));
    return { invalidations, changes, roots: roots.map(({ nodeName, nodeId }) => ({ nodeName, nodeId })),
      partialLayout, dirtyObjects, totalObjects };
  });
}

function report(rows, events, chipID) {
  for (const kind of ['rail', 'inline']) {
    const group = rows.filter(r => r.kind === kind);
    assert.equal(group.length, locales.length * samples.length);
    const counts = new Map();
    for (const row of group) {
      checkGeometry(row);
      const layouts = tickLayouts(events, row.id);
      for (const layout of layouts) {
        const key = JSON.stringify(layout);
        counts.set(key, (counts.get(key) || 0) + 1);
        // Stable geometry alone cannot prove locality. Only the rail promises
        // that Chromium can lay out the chip independently of its ancestors.
        if (kind === 'rail') {
          assert.ok(layout.partialLayout && layout.roots.every(r => r.nodeId === chipID) &&
            layout.invalidations.every(id => id === chipID), row.id + ' escaped TIME.t ' + key);
        }
      }
    }
    const widest = group.reduce((a, b) => a.glyphs.width >= b.glyphs.width ? a : b);
    console.log(kind, group.length, 'ticks fit, ancestors stable; widest', widest.text,
      widest.glyphs.width, 'in', widest.box.width, 'px');
    if (kind === 'inline') {
      const range = fn => [Math.min(...group.map(fn)), Math.max(...group.map(fn))];
      console.log('inline geometry (px)', JSON.stringify({
        widths: range(r => r.box.width), gap: range(r => r.next.left - r.glyphs.right),
        space: range(r => r.space.width), activityWidth: range(r => r.activity.width),
        activityHeight: range(r => r.activity.height), convHeight: range(r => r.convHeight),
      }));
    }
    for (const [trace, count] of counts) console.log(kind, count, 'layouts', trace);
  }
}

test('localized clock ticks preserve rail layout locality and single-line activity geometry', async () => {
  assert.ok(locales.length >= 11, 'expected all shipped locale tables');
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage();
    applyDefaultTimeouts(page);
    await mount(page);
    const cdp = await page.context().newCDPSession(page);
    const { root } = await cdp.send('DOM.getDocument');
    const { nodeId } = await cdp.send('DOM.querySelector', { nodeId: root.nodeId, selector: 'time.t[data-f="since"]' });
    const { node: chip } = await cdp.send('DOM.describeNode', { nodeId });
    const events = [];
    cdp.on('Tracing.dataCollected', ({ value }) => {
      events.push(...value.filter(e => e.name.startsWith('clock/') ||
        e.name === 'Layout' || e.name === 'InvalidateLayout' || e.name === 'LayoutInvalidationTracking'));
    });
    await cdp.send('Tracing.start', {
      categories: 'devtools.timeline,blink.user_timing,disabled-by-default-devtools.timeline,' +
        'disabled-by-default-devtools.timeline.invalidationTracking',
      transferMode: 'ReportEvents',
    });
    const rows = [];
    let control;
    for (const name of locales) {
      const table = JSON.parse(fs.readFileSync(path.join(tables, name), 'utf8'));
      const result = await page.evaluate(measureLocale, {
        lang: path.basename(name, '.json'), table, samples, wrap: name === locales.at(-1),
      });
      rows.push(...result.rows);
      control = result.control;
    }
    const finished = new Promise(resolve => cdp.once('Tracing.tracingComplete', resolve));
    await cdp.send('Tracing.end');
    const complete = await finished;
    assert.ok(!complete.dataLossOccurred, 'trace data lost');
    report(rows, events, chip.backendNodeId);
    console.log('narrow control heights (px)', JSON.stringify(checkWrap(control)),
      'layouts', JSON.stringify(tickLayouts(events, 'clock/control')));
  } finally {
    await browser.close();
  }
});
