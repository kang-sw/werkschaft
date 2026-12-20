// Run by TestUsageOpenRouterQuotaBrowser against a disposable fixture session.
// Synthetic /rail/usage payloads only: every /rail/usage, /api/account/status and
// /tracker/stores request is fulfilled locally, non-base requests are aborted and
// recorded, and Date.now is fixed to the fixture clock for reproducible captures.
'use strict';

const assert = require('node:assert/strict');
const { mkdirSync, readFileSync } = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const fx = require('./usage-openrouter-quota-fixture.cjs');

const [base, outArg] = process.argv.slice(2);
assert.ok(base, 'pass the fixture base URL');
assert.ok(outArg, 'pass the capture output directory');
const OUT = outArg;
mkdirSync(OUT, { recursive: true });

const UNIFIED_LABEL = 'Shared · Werk + Pi · Default';
const PI_LABEL = 'Pi · Work (work)';
const MULTI_HOLDER_LABEL = 'Shared · Werk + Pi · Default + Pi · Work (work)';
const RESET_HINT = '\u21bb ' + new Intl.DateTimeFormat('en', {
  weekday: 'short', hour: '2-digit', minute: '2-digit', hour12: false, timeZone: 'UTC'
}).format(new Date(fx.RESET));
const OR_RGB = 'rgb(106, 92, 240)';
const OPAQUE_IDS = Object.values(fx).filter(v => typeof v === 'string' && /^[0-9a-f]{32}$/.test(v));

const panel = (pop, kind) => pop.locator('.up-cpanel[data-kind="' + kind + '"]');
const orPins = pop => panel(pop, 'seven_day').locator('.up-pin[data-k="or"]');
const orLanes = pop => panel(pop, 'seven_day').locator('.up-gl[data-k="or"]');
const orCallout = (pop, id) => pop.locator('.up-callout[data-chart-id="or:' + id + '"]');
const orSeries = (pop, id) => panel(pop, 'seven_day').locator('.up-clayer-ser[data-chart-id="or:' + id + '"]');

const baselinePayload = fx.usagePayload([], fx.NOW, { includeSlots: false });
const piOnlyPayload = {
  entries: [], openRouterSlots: fx.piOnlySlots(fx.NOW), werkHistory: fx.werkHistory(fx.NOW),
  history: { schema_version: 1, status: 'empty', samples: [] }
};

let context;
let browser;
const pages = [];

async function openPage(payload, { now = fx.NOW, width = 1440, height = 1200, charts = true } = {}) {
  const page = await context.newPage();
  applyDefaultTimeouts(page);
  const record = { page, errors: [], external: [], api: [], blocked: [] };
  pages.push(record);
  page.on('pageerror', error => record.errors.push(error.message));
  await page.setViewportSize({ width, height });
  await page.addInitScript(clock => { Date.now = () => clock; }, now);

  // Catch-all first: allow only same-origin fixture assets, abort and record external URLs.
  await page.route('**/*', route => {
    const url = route.request().url();
    if (url !== base && !url.startsWith(base + '/') && !url.startsWith(base + '?')) {
      record.external.push(url);
      return route.abort();
    }
    return route.continue();
  });
  await page.route('**/api/account/**', route => {
    record.blocked.push(route.request().method() + ' ' + route.request().url());
    return route.abort();
  });
  await page.route('**/api/account/status', route => {
    record.api.push(route.request().method() + ' ' + route.request().url());
    return route.fulfill({ json: fx.accountStatus(now) });
  });
  await page.route('**/rail/usage*', route => {
    record.api.push(route.request().method() + ' ' + route.request().url());
    return route.fulfill({ json: typeof payload === 'function' ? payload() : payload });
  });
  await page.route('**/tracker/stores', route => route.fulfill({ json: { stores: [] } }));

  await page.goto(base + '/s/livesession');
  await page.locator('.usage-toggle').waitFor({ state: 'visible' });
  await page.locator('.usage-toggle').click();
  const pop = page.locator('.usage-pop');
  await pop.waitFor({ state: 'visible' });
  if (charts) await pop.locator('.up-csvg').first().waitFor({ state: 'visible' });
  return { page, pop, record };
}

async function closePage(entry) {
  await entry.page.close();
}

async function setMode(pop, mode) {
  await pop.locator('.up-as-opt[data-v="' + mode + '"]').click();
  if (mode === 'timeline') await panel(pop, 'seven_day').locator('.usage-chart .up-gl').first().waitFor({ state: 'attached' });
  else await panel(pop, 'seven_day').locator('.usage-chart .up-pin').first().waitFor({ state: 'attached' });
}

async function assertFiveHourExcluded(pop, label) {
  const p5 = panel(pop, 'five_hour');
  assert.equal(await p5.count(), 1, label + ': 5H panel exists');
  assert.equal(await p5.locator('[data-k="or"]').count(), 0, label + ': 5H has no OR visuals');
  assert.equal(await p5.locator('.up-pin[data-k="or"], .up-gl[data-k="or"], .up-callout[data-k="or"]').count(), 0, label + ': 5H has no OR pin/lane/callout');
  const text = await p5.innerText();
  assert.ok(!text.includes('OpenRouter'), label + ': 5H text has no OpenRouter');
  for (const note of await p5.locator('.up-cp-note').allInnerTexts()) {
    assert.ok(!/OpenRouter|\bOR\b/.test(note), label + ': 5H note has no OR: ' + note);
  }
}

async function assertNoOpaqueIds(pop) {
  const leaks = await pop.evaluate((root, { ids }) => {
    const bad = [];
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    let node;
    while ((node = walker.nextNode())) {
      const text = node.textContent;
      if (ids.some(id => text.includes(id)) || /\b[0-9a-f]{32}\b/i.test(text)) bad.push('text:' + text);
    }
    for (const el of root.querySelectorAll('*')) {
      for (const attr of ['aria-label', 'title']) {
        const value = el.getAttribute(attr);
        if (value && (ids.some(id => value.includes(id)) || /\b[0-9a-f]{32}\b/i.test(value))) bad.push(attr + ':' + value);
      }
    }
    return bad;
  }, { ids: OPAQUE_IDS });
  assert.deepEqual(leaks, []);
  assert.ok(!/NaN|undefined|Infinity/.test(await pop.innerText()), 'no NaN/undefined rendered text');
}

async function legendOrItems(pop) {
  const legend = pop.locator('.up-legend');
  if (await legend.isHidden()) await pop.locator('.up-legend-btn').click();
  await legend.waitFor({ state: 'visible' });
  return legend.evaluate(el => [...el.children].map(item => {
    const svg = item.querySelector('svg');
    const rect = svg && svg.querySelector('rect');
    const bold = item.querySelector('b');
    return {
      text: item.textContent.trim(),
      fill: rect ? getComputedStyle(rect).fill : null,
      bold: bold ? bold.textContent.trim() : ''
    };
  }).filter(item => item.text.startsWith('OR')));
}

async function closeLegend(pop) {
  const btn = pop.locator('.up-legend-btn');
  if (await btn.getAttribute('aria-expanded') === 'true') await btn.click();
  await pop.locator('.up-legend').waitFor({ state: 'hidden' });
}

async function assertPin(pop, id, expected) {
  const pin = panel(pop, 'seven_day').locator('.up-pin[data-chart-id="or:' + id + '"]');
  assert.equal(await pin.count(), 1, 'one pin for ' + id);
  const data = await pin.evaluate(el => {
    const rect = el.querySelector('rect.up-pb');
    const text = el.querySelector('text');
    return {
      chartId: el.getAttribute('data-chart-id'), role: el.getAttribute('role'), tabindex: el.getAttribute('tabindex'),
      aria: el.getAttribute('aria-label'), title: el.getAttribute('title'), text: text && text.textContent,
      titleChild: el.querySelector('title') ? el.querySelector('title').textContent : '',
      fill: rect && getComputedStyle(rect).fill, textFill: text && getComputedStyle(text).fill,
      inset: (() => {
        const stage = el.closest('.usage-chart').getBoundingClientRect();
        const r = el.getBoundingClientRect();
        return { left: r.left - stage.left, right: stage.right - r.right, top: r.top - stage.top, bottom: stage.bottom - r.bottom };
      })()
    };
  });
  assert.equal(data.chartId, 'or:' + id);
  assert.equal(data.role, 'button');
  assert.equal(data.tabindex, '0');
  if (expected.aria !== undefined) assert.equal(data.aria, expected.aria);
  if (expected.text !== undefined) assert.equal(data.text, expected.text);
  if (expected.title !== undefined) assert.equal(data.title, expected.title);
  assert.ok(data.aria && data.aria.length > 0);
  assert.equal(data.fill, OR_RGB);
  assert.equal(data.textFill, 'rgb(255, 255, 255)');
  if (expected.multi) assert.equal(data.titleChild, data.aria);
  assert.ok(data.inset.left >= -1.5 && data.inset.right >= -1.5 && data.inset.top >= -1.5 && data.inset.bottom >= -1.5,
    'pin stays inside chart: ' + JSON.stringify(data.inset));
  return data;
}

async function assertLane(pop, id, expected) {
  const lane = panel(pop, 'seven_day').locator('.up-gl[data-chart-id="or:' + id + '"]');
  assert.equal(await lane.count(), 1, 'one timeline lane for ' + id);
  const data = await lane.evaluate(el => {
    const tag = el.querySelector('.up-gl-tag');
    const title = [...el.children].find(c => c.tagName.toLowerCase() === 'title');
    const track = el.querySelector('.up-trk');
    const fillRect = el.querySelector('.up-fillg rect');
    const reset = el.querySelector('.up-lbl');
    const stage = el.closest('.usage-chart').getBoundingClientRect();
    const r = el.getBoundingClientRect();
    return {
      chartId: el.getAttribute('data-chart-id'), role: el.getAttribute('role'), tabindex: el.getAttribute('tabindex'),
      aria: el.getAttribute('aria-label'), title: el.getAttribute('title'),
      tag: tag && tag.textContent, titleChild: title && title.textContent,
      trackFill: track && track.getAttribute('fill'), fill: fillRect && getComputedStyle(fillRect).fill,
      reset: reset && reset.textContent,
      inside: r.left >= stage.left - 1.5 && r.right <= stage.right + 1.5 && r.top >= stage.top - 1.5 && r.bottom <= stage.bottom + 1.5
    };
  });
  assert.equal(data.chartId, 'or:' + id);
  assert.equal(data.role, 'button');
  assert.equal(data.tabindex, '0');
  if (expected.aria !== undefined) assert.equal(data.aria, expected.aria);
  if (expected.title !== undefined) assert.equal(data.title, expected.title);
  if (expected.tag !== undefined) assert.equal(data.tag, expected.tag);
  assert.ok(data.aria && data.aria.includes('OpenRouter'), 'lane accessible name includes OpenRouter');
  assert.match(data.reset || '', /^\u21bb /);
  assert.match(data.trackFill || '', /--k-or/);
  assert.equal(data.fill, OR_RGB);
  assert.equal(data.inside, true, 'lane stays inside chart');
  return data;
}

async function assertChartLayout(pop, mode, label) {
  const report = await pop.evaluate(root => {
    const overflows = [];
    const selector = '.up-scroll, .up-charts, .up-cgrid, .up-cpanel, .up-cp-body, .up-legend, .up-body-grid';
    for (const el of [root, ...root.querySelectorAll(selector)]) {
      if (!el.clientWidth && !el.clientHeight) continue;
      if (el.scrollWidth > el.clientWidth + 1) overflows.push((el.className || el.tagName) + ' ' + el.scrollWidth + '>' + el.clientWidth);
    }
    const issues = [];
    const r7 = root.querySelector('.up-cpanel[data-kind="seven_day"]');
    if (!r7) return { overflows, issues: ['missing 7D panel'] };
    const stage = r7.querySelector('.usage-chart');
    const sr = stage && stage.getBoundingClientRect();
    if (!stage) return { overflows, issues: ['missing 7D chart'] };
    const inside = (r, name) => {
      if (!r.width || !r.height) return;
      if (r.left < sr.left - 1.5 || r.right > sr.right + 1.5 || r.top < sr.top - 1.5 || r.bottom > sr.bottom + 1.5) {
        issues.push(name + ' outside chart ' + JSON.stringify({ l: r.left - sr.left, r: sr.right - r.right, t: r.top - sr.top, b: sr.bottom - r.bottom }));
      }
    };
    const overlaps = (a, b) => {
      const w = Math.min(a.right, b.right) - Math.max(a.left, b.left);
      const h = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
      return w > 1 && h > 1;
    };
    const pins = [...r7.querySelectorAll('.usage-chart .up-pin')].map(el => ({
      name: el.getAttribute('data-chart-id') || el.getAttribute('data-k'), r: el.getBoundingClientRect()
    }));
    pins.forEach(p => inside(p.r, 'pin ' + p.name));
    for (let i = 0; i < pins.length; i++) for (let j = i + 1; j < pins.length; j++) {
      if (overlaps(pins[i].r, pins[j].r)) issues.push('pins overlap ' + pins[i].name + ' / ' + pins[j].name);
    }
    const lanes = [...r7.querySelectorAll('.usage-chart .up-gl')].map(el => ({
      name: el.getAttribute('data-chart-id') || el.getAttribute('data-k'), r: el.getBoundingClientRect()
    }));
    lanes.forEach(l => inside(l.r, 'lane ' + l.name));
    for (let i = 0; i < lanes.length; i++) for (let j = i + 1; j < lanes.length; j++) {
      if (overlaps(lanes[i].r, lanes[j].r)) issues.push('lanes overlap ' + lanes[i].name + ' / ' + lanes[j].name);
    }
    for (const el of r7.querySelectorAll('.usage-chart svg text')) {
      const r = el.getBoundingClientRect();
      if (!r.width || !r.height) continue;
      if (r.left < sr.left - 1.5 || r.right > sr.right + 1.5 || r.top < sr.top - 1.5 || r.bottom > sr.bottom + 1.5) {
        issues.push('text outside chart: ' + JSON.stringify(el.textContent));
      }
    }
    const legend = root.querySelector('.up-legend');
    if (legend && !legend.hidden) {
      const lr = legend.getBoundingClientRect();
      for (const item of legend.children) {
        const r = item.getBoundingClientRect();
        if (r.width && (r.left < lr.left - 1 || r.right > lr.right + 1)) issues.push('legend item outside legend: ' + item.textContent.trim());
      }
    }
    const popRect = root.getBoundingClientRect();
    for (const callout of r7.querySelectorAll('.up-callout')) {
      if (callout.hidden) continue;
      const r = callout.getBoundingClientRect();
      if (r.left < popRect.left - 1 || r.right > popRect.right + 1) issues.push('callout outside popover: ' + callout.textContent);
    }
    return { overflows, issues };
  });
  assert.deepEqual(report.overflows, [], label + ' ' + mode + ' horizontal overflow');
  assert.deepEqual(report.issues, [], label + ' ' + mode + ' chart layout: ' + JSON.stringify(report.issues));
}

async function screenshot(pop, name) {
  await pop.screenshot({ path: path.join(OUT, name) });
  return name;
}

async function screenshotPanel(pop, name) {
  await panel(pop, 'seven_day').screenshot({ path: path.join(OUT, name) });
  return name;
}

async function compareShots(name, leftFile, rightFile, leftLabel, rightLabel) {
  const cmp = await context.newPage();
  applyDefaultTimeouts(cmp);
  try {
    await cmp.setViewportSize({ width: 2100, height: 1200 });
    const left = readFileSync(path.join(OUT, leftFile)).toString('base64');
    const right = readFileSync(path.join(OUT, rightFile)).toString('base64');
    await cmp.setContent('<!doctype html><body style="margin:0;padding:12px;background:#121316;color:#e7e7e4;font:12px system-ui"><div style="display:flex;gap:16px;align-items:flex-start"><div><b>' + leftLabel + '</b><br><img src="data:image/png;base64,' + left + '"></div><div><b>' + rightLabel + '</b><br><img src="data:image/png;base64,' + right + '"></div></div></body>');
    await cmp.screenshot({ path: path.join(OUT, name), fullPage: true });
    return name;
  } finally {
    await cmp.close();
  }
}

async function twoRafs(page) {
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
}

async function capturePairedViews(width) {
  const size = width >= 1200 ? 'wide' : 'narrow';
  const viewportW = width >= 1200 ? 1440 : width;
  const saved = {};
  for (const mode of ['progress', 'timeline']) {
    const baseEntry = await openPage(baselinePayload, { width: viewportW });
    if (mode === 'timeline') await setMode(baseEntry.pop, 'timeline');
    assert.equal(await orPins(baseEntry.pop).count(), 0, 'baseline ' + mode + ' has no OR pin');
    assert.equal(await orLanes(baseEntry.pop).count(), 0, 'baseline ' + mode + ' has no OR lane');
    assert.equal(await panel(baseEntry.pop, 'seven_day').locator('[data-k="or"], .up-callout[data-k="or"]').count(), 0, 'baseline ' + mode + ' has no OR chart visuals');
    await assertFiveHourExcluded(baseEntry.pop, 'baseline-' + size + '-' + mode);
    saved['baseline-' + mode] = await screenshot(baseEntry.pop, 'or7d-baseline-' + mode + '-' + size + '.png');
    if (mode === 'progress') saved['baseline-7d'] = await screenshotPanel(baseEntry.pop, 'or7d-baseline-progress-' + size + '-7d.png');
    await closePage(baseEntry);

    const orEntry = await openPage(fx.usagePayload(fx.multiSlots(fx.NOW), fx.NOW), { width: viewportW });
    if (mode === 'timeline') await setMode(orEntry.pop, 'timeline');
    await assertFiveHourExcluded(orEntry.pop, 'openrouter-' + size + '-' + mode);
    await assertPin(orEntry.pop, fx.ID_UNIFIED, { aria: 'OpenRouter · ' + UNIFIED_LABEL + ' 77% (−16%)', text: 'OR·Werk + Pi · Default', multi: true });
    await assertPin(orEntry.pop, fx.ID_PI, { aria: 'OpenRouter · ' + PI_LABEL + ' 45% (−48%)', text: 'OR·Pi · Work', multi: true });
    assert.equal(await orPins(orEntry.pop).count(), 2);
    if (mode === 'timeline') {
      await assertLane(orEntry.pop, fx.ID_UNIFIED, { aria: 'OpenRouter · ' + UNIFIED_LABEL + ' 77%', title: 'OpenRouter · ' + UNIFIED_LABEL });
      await assertLane(orEntry.pop, fx.ID_PI, { aria: 'OpenRouter · ' + PI_LABEL + ' 45%', title: 'OpenRouter · ' + PI_LABEL });
      assert.equal(await orLanes(orEntry.pop).count(), 2);
    } else {
      assert.equal(await orSeries(orEntry.pop, fx.ID_UNIFIED).count(), 1);
      assert.equal(await orSeries(orEntry.pop, fx.ID_PI).count(), 1);
      assert.equal(await panel(orEntry.pop, 'seven_day').locator('.usage-pace-corridor').count(), 1);
    }
    await assertNoOpaqueIds(orEntry.pop);
    await assertChartLayout(orEntry.pop, mode, size);
    saved['or-' + mode] = await screenshot(orEntry.pop, 'or7d-openrouter-' + mode + '-' + size + '.png');
    if (mode === 'progress') saved['or-7d'] = await screenshotPanel(orEntry.pop, 'or7d-openrouter-progress-' + size + '-7d.png');
    await closePage(orEntry);

    saved['compare-' + mode] = await compareShots('or7d-compare-' + mode + '-' + size + '.png',
      saved['baseline-' + mode], saved['or-' + mode], 'Baseline (' + size + ' ' + mode + ')', '+ OpenRouter keys (' + size + ' ' + mode + ')');
  }
  return saved;
}

(async () => {
  browser = await chromium.launch({ headless: true });
  context = await browser.newContext({
    locale: 'en', timezoneId: 'UTC', colorScheme: 'dark', viewport: { width: 1440, height: 1200 }
  });
  applyDefaultTimeouts(context);
  const captured = [];

  // 1. Paired baseline vs +OR captures and layout/overlap checks at wide and narrow widths.
  captured.push(...Object.values(await capturePairedViews(1440)));
  captured.push(...Object.values(await capturePairedViews(496)));

  // 2. Shared-only single key: OR label on both modes, 5H excluded, legend single uses OR.
  {
    const entry = await openPage(fx.usagePayload(fx.sharedOnlySlots(fx.NOW), fx.NOW));
    const { pop } = entry;
    await assertPin(pop, fx.ID_SHARED, { aria: 'OpenRouter 77% (−16%)', text: 'OR', multi: false });
    assert.equal(await orPins(pop).count(), 1);
    assert.equal(await panel(pop, 'seven_day').locator('.usage-pace-corridor').count(), 1);
    assert.equal(await panel(pop, 'seven_day').locator('.usage-day-label').allTextContents().then(a => a.join(',')), '1D,2D,3D,4D,5D,6D,7D,8D');
    await assertFiveHourExcluded(pop, 'shared-only');
    const legend = await legendOrItems(pop);
    assert.equal(legend.length, 1);
    assert.equal(legend[0].text, 'OR OpenRouter');
    assert.equal(legend[0].fill, OR_RGB);
    await closeLegend(pop);
    await assertNoOpaqueIds(pop);
    await assertChartLayout(pop, 'progress', 'shared-only');
    captured.push(await screenshot(pop, 'or7d-shared-only-progress-wide.png'));
    await setMode(pop, 'timeline');
    await assertLane(pop, fx.ID_SHARED, { aria: 'OpenRouter 77%', title: 'OpenRouter', tag: 'OR' });
    await assertFiveHourExcluded(pop, 'shared-only-timeline');
    await assertChartLayout(pop, 'timeline', 'shared-only');
    captured.push(await screenshot(pop, 'or7d-shared-only-timeline-wide.png'));
    await closePage(entry);
  }

  // 3. Pi-only fixture with entries=[] still lays out wide with Group 2 key and empty 5H state.
  {
    const entry = await openPage(piOnlyPayload);
    const { pop } = entry;
    assert.equal(await pop.getAttribute('data-layout'), 'wide');
    assert.deepEqual(await panel(pop, 'five_hour').locator('.up-pstatus').allInnerTexts(), ['No connected harnesses']);
    assert.equal(await panel(pop, 'five_hour').locator('.up-cp-note').count(), 0);
    await assertFiveHourExcluded(pop, 'pi-only');
    await assertPin(pop, fx.ID_PI, { aria: 'OpenRouter 45% (−48%)', text: 'OR', multi: false });
    const keys = pop.locator('.up-w-key');
    assert.equal(await keys.count(), 1);
    assert.equal(await keys.first().innerText(), PI_LABEL);
    assert.equal(await keys.first().getAttribute('data-or-key'), fx.ID_PI);
    assert.equal(await keys.first().getAttribute('aria-pressed'), 'true');
    assert.equal((await legendOrItems(pop)).length, 1);
    await closeLegend(pop);
    await assertNoOpaqueIds(pop);
    await assertChartLayout(pop, 'progress', 'pi-only');
    captured.push(await screenshot(pop, 'or7d-pi-only-progress-wide.png'));
    await setMode(pop, 'timeline');
    await assertLane(pop, fx.ID_PI, { aria: 'OpenRouter 45%', title: 'OpenRouter', tag: 'OR' });
    await assertFiveHourExcluded(pop, 'pi-only-timeline');
    await assertChartLayout(pop, 'timeline', 'pi-only');
    captured.push(await screenshot(pop, 'or7d-pi-only-timeline-wide.png'));
    await closePage(entry);
  }

  // 4. Same-key unified shared+Pi holder dedupes to one OR series; multi-holder keeps safe label on Group 2 key.
  {
    const entry = await openPage(fx.usagePayload(fx.unifiedSlots(fx.NOW), fx.NOW));
    const { pop } = entry;
    await assertPin(pop, fx.ID_UNIFIED, { aria: 'OpenRouter 77% (−16%)', text: 'OR', multi: false });
    assert.equal(await orPins(pop).count(), 1);
    assert.equal(await pop.locator('.up-w-key').count(), 1);
    assert.equal(await pop.locator('.up-w-key').innerText(), UNIFIED_LABEL);
    assert.equal((await legendOrItems(pop)).length, 1);
    await closeLegend(pop);
    await assertNoOpaqueIds(pop);
    await assertChartLayout(pop, 'progress', 'unified');
    captured.push(await screenshot(pop, 'or7d-unified-progress-wide.png'));
    await closePage(entry);
  }
  {
    const entry = await openPage(fx.usagePayload(fx.multiHolderSlots(fx.NOW), fx.NOW));
    const { pop } = entry;
    await assertPin(pop, fx.ID_MULTI, { aria: 'OpenRouter 64% (−29%)', text: 'OR', multi: false });
    assert.equal(await orPins(pop).count(), 1);
    assert.equal(await pop.locator('.up-w-key').innerText(), MULTI_HOLDER_LABEL);
    captured.push(await screenshot(pop, 'or7d-multi-holder-progress-wide.png'));
    await setMode(pop, 'timeline');
    await assertLane(pop, fx.ID_MULTI, { aria: 'OpenRouter 64%', title: 'OpenRouter' });
    assert.equal(await orLanes(pop).count(), 1);
    await closePage(entry);
  }

  // 5. Distinct keys: labelled pins/lanes/legend/tooltips, selection focus, hover, keyboard, full aria.
  {
    const entry = await openPage(fx.usagePayload(fx.multiSlots(fx.NOW), fx.NOW));
    const { page, pop, record } = entry;
    await assertPin(pop, fx.ID_UNIFIED, { aria: 'OpenRouter · ' + UNIFIED_LABEL + ' 77% (−16%)', text: 'OR·Werk + Pi · Default', multi: true });
    await assertPin(pop, fx.ID_PI, { aria: 'OpenRouter · ' + PI_LABEL + ' 45% (−48%)', text: 'OR·Pi · Work', multi: true });
    assert.equal(await orPins(pop).count(), 2);
    assert.equal(await panel(pop, 'seven_day').locator('.up-clayer-ser[data-chart-id^="or:"]').count(), 2);
    const legend = await legendOrItems(pop);
    assert.deepEqual(legend.map(i => i.text), ['OR · ' + UNIFIED_LABEL, 'OR · ' + PI_LABEL]);
    assert.ok(legend.every(i => i.fill === OR_RGB));
    await closeLegend(pop);
    const cUnified = orCallout(pop, fx.ID_UNIFIED);
    const cPi = orCallout(pop, fx.ID_PI);
    assert.equal(await cUnified.locator('.up-c-label').innerText(), UNIFIED_LABEL);
    assert.equal(await cPi.locator('.up-c-label').innerText(), PI_LABEL);
    assert.equal(await cUnified.locator('b').innerText(), '77%');
    assert.equal(await cPi.locator('b').innerText(), '45%');
    await assertFiveHourExcluded(pop, 'distinct');
    await assertNoOpaqueIds(pop);
    await assertChartLayout(pop, 'progress', 'distinct');
    captured.push(await screenshot(pop, 'or7d-distinct-progress-wide.png'));

    // Selecting the other distinct key focuses its OR curve without hiding others or switching accounts.
    assert.deepEqual(await pop.locator('.up-w-key').evaluateAll(els => els.map(e => [e.getAttribute('data-or-key'), e.getAttribute('aria-pressed')])),
      [[fx.ID_UNIFIED, 'true'], [fx.ID_PI, 'false']]);
    const apiBefore = record.api.length;
    const blockedBefore = record.blocked.length;
    await pop.locator('.up-w-key[data-or-key="' + fx.ID_PI + '"]').click();
    assert.deepEqual(await pop.locator('.up-w-key').evaluateAll(els => els.map(e => [e.getAttribute('data-or-key'), e.getAttribute('aria-pressed')])),
      [[fx.ID_UNIFIED, 'false'], [fx.ID_PI, 'true']]);
    assert.equal(record.api.length, apiBefore, 'key selection makes no usage/account status request');
    assert.equal(record.blocked.length, blockedBefore, 'key selection never posts an account switch');
    assert.equal(await panel(pop, 'seven_day').locator('.up-clayer-ser[data-chart-id^="or:"]').count(), 2, 'both OR curves remain visible');
    assert.ok((await orSeries(pop, fx.ID_PI).getAttribute('class')).includes('is-focus'));
    assert.ok((await orSeries(pop, fx.ID_UNIFIED).getAttribute('class')).includes('is-dim'));
    assert.equal(await orCallout(pop, fx.ID_PI).isVisible(), true);
    assert.equal(await orCallout(pop, fx.ID_UNIFIED).isVisible(), false);
    captured.push(await screenshot(pop, 'or7d-focus-progress-wide.png'));
    await page.keyboard.press('Escape');
    assert.ok(!(await orSeries(pop, fx.ID_PI).getAttribute('class')).includes('is-focus'));
    assert.equal(await orCallout(pop, fx.ID_PI).isVisible(), false);
    await assertNoOpaqueIds(pop);

    // Real pointer hover on the other chart pin emphasizes it; two RAFs flush the coalesced hover.
    const pinUnified = panel(pop, 'seven_day').locator('.up-pin[data-chart-id="or:' + fx.ID_UNIFIED + '"]');
    const pinPi = panel(pop, 'seven_day').locator('.up-pin[data-chart-id="or:' + fx.ID_PI + '"]');
    await pinUnified.hover();
    await twoRafs(page);
    assert.ok((await orSeries(pop, fx.ID_UNIFIED).getAttribute('class')).includes('is-focus'));
    assert.ok((await orSeries(pop, fx.ID_PI).getAttribute('class')).includes('is-dim'));
    assert.equal(await orCallout(pop, fx.ID_UNIFIED).isVisible(), true);
    await pop.locator('.up-hd').hover();
    await twoRafs(page);
    assert.ok(!(await orSeries(pop, fx.ID_UNIFIED).getAttribute('class')).includes('is-focus'));
    assert.equal(await orCallout(pop, fx.ID_UNIFIED).isVisible(), false);

    // Keyboard focus/Enter lock on the Pi pin survives pointer leave; Escape unlocks.
    await pinPi.focus();
    await twoRafs(page);
    assert.ok((await orSeries(pop, fx.ID_PI).getAttribute('class')).includes('is-focus'));
    assert.equal(await orCallout(pop, fx.ID_PI).isVisible(), true);
    await page.keyboard.press('Enter');
    await page.mouse.move(5, 5);
    await twoRafs(page);
    assert.ok((await orSeries(pop, fx.ID_PI).getAttribute('class')).includes('is-focus'), 'Enter locks focus');
    assert.equal(await orCallout(pop, fx.ID_PI).isVisible(), true);
    await page.keyboard.press('Escape');
    assert.ok(!(await orSeries(pop, fx.ID_PI).getAttribute('class')).includes('is-focus'));
    assert.equal(await orCallout(pop, fx.ID_PI).isVisible(), false);

    // Timeline lane keyboard focus/aria uses the same full accessible identity.
    await setMode(pop, 'timeline');
    await assertLane(pop, fx.ID_UNIFIED, { aria: 'OpenRouter · ' + UNIFIED_LABEL + ' 77%', title: 'OpenRouter · ' + UNIFIED_LABEL, tag: 'OR·Werk + Pi · Default' });
    await assertLane(pop, fx.ID_PI, { aria: 'OpenRouter · ' + PI_LABEL + ' 45%', title: 'OpenRouter · ' + PI_LABEL, tag: 'OR·Pi · Work' });
    const lanePi = panel(pop, 'seven_day').locator('.up-gl[data-chart-id="or:' + fx.ID_PI + '"]');
    await lanePi.focus();
    await twoRafs(page);
    const laneFocusClass = await orSeries(pop, fx.ID_PI).getAttribute('class');
    assert.ok(laneFocusClass.includes('is-focus'), 'lane focus reflects keyboard focus: ' + laneFocusClass);
    await page.keyboard.press('Enter');
    await page.mouse.move(5, 5);
    await twoRafs(page);
    assert.equal(await orCallout(pop, fx.ID_PI).isVisible(), true);
    await page.keyboard.press('Escape');
    assert.equal(await orCallout(pop, fx.ID_PI).isVisible(), false);
    await assertChartLayout(pop, 'timeline', 'distinct');
    await closePage(entry);
  }

  // 6. No-eligible-key and expired-reset fixtures leave baseline 7D layout intact with no OR or notes.
  {
    const entry = await openPage(fx.usagePayload(fx.ineligibleSlots(fx.NOW), fx.NOW));
    const { pop, record } = entry;
    assert.equal(await orPins(pop).count(), 0);
    assert.equal(await panel(pop, 'seven_day').locator('.up-clayer[data-k="or"], .up-callout[data-k="or"]').count(), 0);
    await assertFiveHourExcluded(pop, 'no-eligible');
    const p7 = panel(pop, 'seven_day');
    assert.equal(await p7.locator('.up-pin').count(), 2, 'baseline Claude/Codex 7D pins remain');
    assert.equal(await p7.locator('.up-cp-note').count(), 0);
    assert.equal((await legendOrItems(pop)).length, 0);
    await closeLegend(pop);
    await assertNoOpaqueIds(pop);
    await assertChartLayout(pop, 'progress', 'no-eligible');
    assert.equal(record.blocked.length, 0);
    captured.push(await screenshot(pop, 'or7d-no-eligible-progress-wide.png'));
    await setMode(pop, 'timeline');
    assert.equal(await orLanes(pop).count(), 0);
    assert.equal(await orPins(pop).count(), 0);
    await assertFiveHourExcluded(pop, 'no-eligible-timeline');
    await closePage(entry);
  }
  {
    const entry = await openPage(fx.usagePayload(fx.expiredSlots(fx.NOW), fx.NOW));
    const { pop } = entry;
    assert.equal(await orPins(pop).count(), 0);
    assert.equal(await panel(pop, 'seven_day').locator('.up-clayer[data-k="or"], .up-callout[data-k="or"]').count(), 0);
    await assertFiveHourExcluded(pop, 'expired');
    assert.equal(await panel(pop, 'seven_day').locator('.up-pin').count(), 2);
    assert.equal((await legendOrItems(pop)).length, 0);
    await closeLegend(pop);
    await assertNoOpaqueIds(pop);
    await assertChartLayout(pop, 'progress', 'expired');
    captured.push(await screenshot(pop, 'or7d-expired-progress-wide.png'));
    await setMode(pop, 'timeline');
    assert.equal(await orLanes(pop).count(), 0);
    assert.equal(await orPins(pop).count(), 0);
    await closePage(entry);
  }
  {
    // Zero qualifying keys and no Group 1 entries still render Group 2 cleanly with no chart/OR notes.
    const entry = await openPage({
      entries: [], openRouterSlots: fx.ineligibleSlots(fx.NOW), werkHistory: fx.werkHistory(fx.NOW),
      history: { schema_version: 1, status: 'empty', samples: [] }
    }, { charts: false });
    const { pop } = entry;
    assert.equal(await pop.locator('.up-cpanel').count(), 0);
    assert.equal(await pop.locator('.up-callout[data-k="or"]').count(), 0);
    assert.equal(await pop.locator('.up-cp-note').count(), 0);
    await assertNoOpaqueIds(pop);
    await closePage(entry);
  }

  // 7. Eligible 5H windows on the same slots never enter the 5H chart in either mode.
  {
    const entry = await openPage(fx.usagePayload(fx.fiveHourExclusionSlots(fx.NOW), fx.NOW));
    const { pop } = entry;
    assert.equal(await orPins(pop).count(), 2);
    assert.deepEqual(await panel(pop, 'five_hour').locator('.up-pin text').allTextContents(), ['Cl', 'Cx']);
    await assertFiveHourExcluded(pop, '5h-exclusion');
    await setMode(pop, 'timeline');
    assert.equal(await orLanes(pop).count(), 2);
    assert.equal(await panel(pop, 'five_hour').locator('.up-gl[data-k="or"]').count(), 0);
    await assertFiveHourExcluded(pop, '5h-exclusion-timeline');
    await closePage(entry);
  }

  // 8. Pacing/tooltip math: over-pace Pi key, under-pace unified key, +0% zero delta, reset hint and title.
  {
    const entry = await openPage(fx.usagePayload(fx.pacingSlots(fx.NOW), fx.NOW));
    const { pop } = entry;
    await assertPin(pop, fx.ID_UNIFIED, { aria: 'OpenRouter · ' + UNIFIED_LABEL + ' 77% (−16%)', multi: true });
    await assertPin(pop, fx.ID_PI, { aria: 'OpenRouter · ' + PI_LABEL + ' 95% (+2%)', multi: true });
    const pinPi = panel(pop, 'seven_day').locator('.up-pin[data-chart-id="or:' + fx.ID_PI + '"]');
    await pinPi.click();
    const cPi = orCallout(pop, fx.ID_PI);
    assert.equal(await cPi.isVisible(), true);
    assert.equal(await cPi.getAttribute('title'), 'OpenRouter · ' + PI_LABEL + ' 95%');
    assert.equal(await cPi.locator('b').innerText(), '95%');
    assert.equal(await cPi.locator('.up-c-label').innerText(), PI_LABEL);
    assert.deepEqual(await cPi.locator('span').evaluateAll(els => els.map(e => [e.className, e.textContent])), [
      ['up-hb sm', 'OR'], ['up-c-label', PI_LABEL], ['over', '(+2%)'], ['dim', RESET_HINT]
    ]);
    const focusPi = panel(pop, 'seven_day').locator('.up-clayer-focus[data-chart-id="or:' + fx.ID_PI + '"]');
    assert.equal(await focusPi.locator('.up-fxd').count(), 1);
    assert.match(await focusPi.locator('.up-fxd').getAttribute('d'), /^M[\d.]+ [\d.]+L[\d.]+ [\d.]+$/);
    await assertNoOpaqueIds(pop);
    await assertChartLayout(pop, 'progress', 'pacing');
    captured.push(await screenshot(pop, 'or7d-pacing-focus-progress-wide.png'));
    await closePage(entry);
  }
  {
    const entry = await openPage(fx.usagePayload(fx.zeroDeltaSlots(fx.NOW), fx.NOW));
    const { pop } = entry;
    await assertPin(pop, fx.ID_SHARED, { aria: 'OpenRouter 93% (0%)', text: 'OR', multi: false });
    await panel(pop, 'seven_day').locator('.up-pin[data-chart-id="or:' + fx.ID_SHARED + '"]').click();
    const c = orCallout(pop, fx.ID_SHARED);
    assert.equal(await c.isVisible(), true);
    assert.deepEqual(await c.locator('span').evaluateAll(els => els.map(e => [e.className, e.textContent])), [
      ['up-hb sm', 'OR'], ['dim', '(0%)'], ['dim', RESET_HINT]
    ]);
    await assertNoOpaqueIds(pop);
    await closePage(entry);
  }

  // 9. OR key button hover/focus, already-selected click lock, ineligible selection, open legend live refresh.
  {
    let current = fx.usagePayload(fx.multiSlots(fx.NOW), fx.NOW);
    const entry = await openPage(() => current);
    const { page, pop, record } = entry;
    const keyUnified = pop.locator('.up-w-key[data-or-key="' + fx.ID_UNIFIED + '"]');
    const keyPi = pop.locator('.up-w-key[data-or-key="' + fx.ID_PI + '"]');
    const apiBefore = record.api.length;
    await keyPi.hover();
    await twoRafs(page);
    assert.ok((await orSeries(pop, fx.ID_PI).getAttribute('class')).includes('is-focus'), 'hovered OR key button focuses its curve after rAF');
    assert.ok((await orSeries(pop, fx.ID_UNIFIED).getAttribute('class')).includes('is-dim'));
    assert.equal(await orCallout(pop, fx.ID_PI).isVisible(), true);
    await keyUnified.focus();
    await twoRafs(page);
    assert.ok((await orSeries(pop, fx.ID_UNIFIED).getAttribute('class')).includes('is-focus'), 'real focus on OR key button focuses its curve');
    await keyUnified.click();
    await page.mouse.move(5, 5);
    await twoRafs(page);
    assert.ok((await orSeries(pop, fx.ID_UNIFIED).getAttribute('class')).includes('is-focus'), 'clicking selected key locks focus');
    assert.equal(await orCallout(pop, fx.ID_UNIFIED).isVisible(), true);
    await page.keyboard.press('Escape');
    assert.ok(!(await orSeries(pop, fx.ID_UNIFIED).getAttribute('class')).includes('is-focus'));
    assert.equal(record.api.length, apiBefore, 'OR key hover/focus/selection makes no requests');
    assert.equal(record.blocked.length, 0);

    await pop.locator('.up-legend-btn').click();
    assert.equal(await pop.locator('.up-legend-btn').getAttribute('aria-expanded'), 'true');
    assert.deepEqual((await legendOrItems(pop)).map(i => i.text), ['OR · ' + UNIFIED_LABEL, 'OR · ' + PI_LABEL]);
    current = fx.usagePayload(fx.piOnlySlots(fx.NOW), fx.NOW);
    await pop.locator('.up-refresh-btn').click();
    await page.waitForFunction(id => {
      const pins = document.querySelectorAll('.up-pin[data-k="or"]');
      return document.querySelectorAll('.up-w-key').length === 1 && pins.length === 1 && pins[0].getAttribute('data-chart-id') === 'or:' + id;
    }, fx.ID_PI);
    assert.equal(await pop.locator('.up-legend').isVisible(), true, 'legend stays open across refresh');
    assert.equal(await pop.locator('.up-legend-btn').getAttribute('aria-expanded'), 'true');
    assert.deepEqual((await legendOrItems(pop)).map(i => i.text), ['OR OpenRouter']);
    current = fx.usagePayload(fx.ineligibleSlots(fx.NOW), fx.NOW);
    await pop.locator('.up-refresh-btn').click();
    await page.waitForFunction(() => document.querySelectorAll('.up-pin[data-k="or"]').length === 0);
    assert.equal(await pop.locator('.up-legend').isVisible(), true);
    assert.deepEqual(await legendOrItems(pop), []);
    assert.ok(await pop.locator('.up-legend > span').count() >= 5);
    await closePage(entry);
  }

  // 10. Selecting an ineligible key while OR is locked clears the previous highlight; no account switch.
  {
    const entry = await openPage(fx.usagePayload(fx.mixedSlots(fx.NOW), fx.NOW));
    const { pop, record } = entry;
    const apiBefore = record.api.length;
    await pop.locator('.up-w-key[data-or-key="' + fx.ID_UNIFIED + '"]').click();
    assert.ok((await orSeries(pop, fx.ID_UNIFIED).getAttribute('class')).includes('is-focus'));
    assert.equal(await orCallout(pop, fx.ID_UNIFIED).isVisible(), true);
    await pop.locator('.up-w-key[data-or-key="' + fx.ID_NO_CAP + '"]').click();
    await twoRafs(entry.page);
    assert.ok(!(await orSeries(pop, fx.ID_UNIFIED).getAttribute('class')).includes('is-focus'), 'stale OR highlight cleared');
    assert.ok(!(await orSeries(pop, fx.ID_UNIFIED).getAttribute('class')).includes('is-dim'));
    assert.equal(await orCallout(pop, fx.ID_UNIFIED).isVisible(), false);
    assert.deepEqual(await pop.locator('.up-w-key').evaluateAll(els => els.map(e => [e.getAttribute('data-or-key'), e.getAttribute('aria-pressed')])),
      [[fx.ID_UNIFIED, 'false'], [fx.ID_NO_CAP, 'true']]);
    assert.equal(record.api.length, apiBefore, 'ineligible selection makes no requests');
    assert.equal(record.blocked.length, 0, 'never switches accounts');
    await closePage(entry);
  }

  // 11. Pending summary with fresh persisted weekly quota still renders the OR series and callout.
  {
    const entry = await openPage(fx.usagePayload(fx.pendingRecoverySlots(fx.NOW), fx.NOW));
    const { pop } = entry;
    await assertPin(pop, fx.ID_PENDING, { aria: 'OpenRouter 55% (−38%)', text: 'OR', multi: false });
    assert.equal(await panel(pop, 'seven_day').locator('.up-clayer-ser[data-chart-id="or:' + fx.ID_PENDING + '"] .usage-actual').count() >= 1, true);
    assert.equal((await legendOrItems(pop)).length, 1);
    await closeLegend(pop);
    await setMode(pop, 'timeline');
    await assertLane(pop, fx.ID_PENDING, { aria: 'OpenRouter 55%', title: 'OpenRouter', tag: 'OR' });
    await assertChartLayout(pop, 'timeline', 'pending-recovery');
    await assertNoOpaqueIds(pop);
    await closePage(entry);
  }

  // 12. Long multi-holder labels: bounded distinguishable pins, unclipped callouts, full accessible text.
  {
    const entry = await openPage(fx.usagePayload(fx.longLabelSlots(fx.NOW), fx.NOW));
    const { pop, page } = entry;
    const pins = orPins(pop);
    assert.equal(await pins.count(), 2);
    const pinInfo = await pins.evaluateAll(els => els.map(el => {
      const rect = el.querySelector('rect.up-pb').getBoundingClientRect();
      const text = el.querySelector('text');
      const tr = text.getBoundingClientRect();
      return {
        chartId: el.getAttribute('data-chart-id'), text: text.textContent, aria: el.getAttribute('aria-label'),
        titleChild: el.querySelector('title') ? el.querySelector('title').textContent : '',
        inside: tr.left >= rect.left - 1 && tr.right <= rect.right + 1 && tr.top >= rect.top - 1 && tr.bottom <= rect.bottom + 1,
        fill: getComputedStyle(el.querySelector('rect.up-pb')).fill
      };
    }));
    assert.notEqual(pinInfo[0].text, pinInfo[1].text, 'long pin labels visually distinguishable');
    for (const info of pinInfo) {
      assert.ok(info.text.includes('…'), 'long pin label truncates: ' + info.text);
      assert.ok(info.text.endsWith('n-east') || info.text.endsWith('n-west'), 'tail distinguishes long labels: ' + info.text);
      assert.equal(info.inside, true, 'pin text stays inside its chip: ' + info.text);
      assert.equal(info.fill, OR_RGB, 'OR palette preserved');
      assert.ok(info.aria.includes('alpha-release-channel') && (info.aria.includes('epsilon-east') || info.aria.includes('epsilon-west')));
      assert.equal(info.titleChild, info.aria);
    }
    await assertChartLayout(pop, 'progress', 'long-labels');
    captured.push(await screenshot(pop, 'or7d-long-labels-progress-wide.png'));
    await pop.locator('.up-w-key[data-or-key="' + fx.ID_ELIGIBLE_2 + '"]').click();
    const callout = orCallout(pop, fx.ID_ELIGIBLE_2);
    assert.equal(await callout.isVisible(), true);
    const calloutInfo = await callout.evaluate(el => {
      const panel = el.closest('.up-cpanel').getBoundingClientRect();
      const r = el.getBoundingClientRect();
      const label = el.querySelector('.up-c-label');
      return {
        inside: r.left >= panel.left - 1 && r.right <= panel.right + 1 && r.top >= panel.top - 1 && r.bottom <= panel.bottom + 1,
        title: el.getAttribute('title'), labelText: label.textContent,
        labelClipped: label.scrollWidth > label.clientWidth + 1 && !getComputedStyle(label).textOverflow.includes('ellipsis')
      };
    });
    assert.equal(calloutInfo.inside, true, 'callout stays inside chart panel');
    assert.equal(calloutInfo.labelClipped, false, 'callout label ellipsizes rather than hard-clipping');
    assert.ok(calloutInfo.title.includes('alpha-release-channel') && calloutInfo.title.includes('epsilon-east'));
    assert.ok(calloutInfo.labelText.includes('alpha-release-channel') && calloutInfo.labelText.includes('epsilon-east'));
    await assertChartLayout(pop, 'progress', 'long-labels-focus');
    captured.push(await screenshot(pop, 'or7d-long-labels-focus-wide.png'));
    await setMode(pop, 'timeline');
    assert.equal(await orLanes(pop).count(), 2);
    const tags = await orLanes(pop).locator('.up-gl-tag').allTextContents();
    assert.notEqual(tags[0], tags[1], 'long lane tags remain distinguishable');
    assert.ok(tags.every(t => t.includes('…') || t.length < 40));
    await assertChartLayout(pop, 'timeline', 'long-labels');
    captured.push(await screenshot(pop, 'or7d-long-labels-timeline-wide.png'));
    await assertNoOpaqueIds(pop);
    await closePage(entry);
  }

  // Global isolation and error checks.
  for (let i = 0; i < pages.length; i++) {
    assert.deepEqual(pages[i].errors, [], 'page errors in page ' + i + ': ' + pages[i].errors.join('; '));
  }
  assert.deepEqual(pages.flatMap(p => p.external), [], 'no external network requests');
  assert.deepEqual(pages.flatMap(p => p.blocked), [], 'no unexpected /api/account requests (never switch accounts)');
  console.log('PASS: OpenRouter weekly 7D quota progress/timeline, shared/Pi-only/unified/distinct/multi-holder, focus/hover/keyboard/aria, no-eligible/expired, 5H exclusion, pacing math');
  console.log('Captured ' + captured.length + ' files in ' + OUT + ': ' + captured.join(', '));
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
}).finally(async () => {
  if (browser) await browser.close();
});
