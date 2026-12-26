const { test } = require('node:test');
const assert = require('node:assert/strict');
const { makeEnv, flush, nodes } = require('./testdata/usage-werk-fixture.cjs');
const fx = require('./testdata/usage-openrouter-quota-fixture.cjs');

const UNIFIED_LABEL = 'Shared · Werk + Pi · Default';
const PI_LABEL = 'Pi · Work (work)';
const MULTI_HOLDER_LABEL = 'Shared · Werk + Pi · Default + Pi · Work (work)';
const RESET_HINT = '\u21bb ' + new Intl.DateTimeFormat('en', {
  weekday: 'short', hour: '2-digit', minute: '2-digit', hour12: false
}).format(new Date(fx.RESET));

function panel(pop, kind) {
  return nodes(pop.el, '.up-cpanel').find(p => p.attributes['data-kind'] === kind);
}
const hasK = (n, k) => n.attributes['data-k'] === k;
const orPins = pop => nodes(pop.el, '.up-pin').filter(n => hasK(n, 'or'));
const orLanes = pop => nodes(pop.el, '.up-gl').filter(n => hasK(n, 'or'));
const orSeries = pop => nodes(pop.el, '.up-clayer-ser').filter(n => hasK(n, 'or'));
const orFocus = pop => nodes(pop.el, '.up-clayer-focus').filter(n => hasK(n, 'or'));
const orCallouts = pop => nodes(pop.el, '.up-callout').filter(n => hasK(n, 'or'));
const pinText = pin => pin.children.find(c => c.tagName === 'text').textContent;
const calloutTitle = c => c.title || c.attributes.title || '';
const calloutSpans = c => c.children.filter(x => x.tagName === 'span' && !String(x.className).includes('up-'));
const textChild = (root, cls) => nodes(root, '.' + cls)[0];

function assertContinuousOrCurve(seriesLayer) {
  const paths = nodes(seriesLayer, '.usage-actual');
  assert.ok(paths.length >= 1, 'history/current curve rendered');
  let points = 0;
  for (const path of paths) {
    assert.equal(path.attributes.stroke, 'var(--k-or)');
    assert.equal(path.attributes['stroke-dasharray'], undefined, '6h observations stay a continuous run');
    points += (path.attributes.d.match(/[ML][\d.]+ [\d.]+/g) || []).length;
  }
  assert.ok(points >= 3, 'three quota observations stay plotted');
  const dot = nodes(seriesLayer, '.usage-point-current')[0];
  assert.equal(dot.attributes.fill, 'var(--k-or)');
  const last = paths.at(-1).attributes.d.match(/[ML]([\d.]+) ([\d.]+)/g).at(-1);
  const [, lx, ly] = last.match(/[ML]([\d.]+) ([\d.]+)/);
  assert.equal(lx, dot.attributes.cx);
  assert.equal(ly, dot.attributes.cy);
}

function assertNoOpaqueIds(pop) {
  const strings = [];
  const walk = node => {
    strings.push(node.textContent || '');
    for (const key of ['aria-label', 'title']) {
      if (node.attributes && node.attributes[key]) strings.push(node.attributes[key]);
    }
    for (const child of node.children || []) walk(child);
  };
  walk(pop.el);
  for (const value of strings) {
    assert.ok(!/\b[0-9a-f]{32}\b/i.test(value), 'opaque slot id leaked into display text: ' + value);
    for (const key of Object.keys(fx)) {
      const hidden = fx[key];
      if (typeof hidden === 'string' && /^[0-9a-f]{32}$/.test(hidden)) {
        assert.ok(!value.includes(hidden), 'raw slot id ' + key + ' leaked into display text');
      }
    }
  }
}

function legendItems(pop) {
  const btn = pop.el.querySelector('.up-legend-btn');
  const legend = pop.el.querySelector('.up-legend');
  assert.ok(btn && legend);
  if (legend.hidden) btn.emit('click', {});
  assert.equal(legend.hidden, false);
  return legend.children.map(item => ({
    text: item.textContent.trim(),
    fill: (() => {
      const svg = item.children.find(c => c.tagName === 'svg');
      const rect = svg && nodes(svg, 'rect')[0];
      return rect ? rect.attributes.fill : null;
    })()
  }));
}

function idealBurnD(env, W = 560) {
  const axis = env.window.WsUsage.sevenDayProgressAxis(fx.RESET - 7 * fx.DAY, fx.RESET);
  const x0 = 30, x1 = W - 46, y0 = 14, y1 = 186;
  const X = e => x0 + Math.max(0, Math.min(8, e)) / 8 * (x1 - x0);
  const Y = p => y1 - (p / 100) * (y1 - y0);
  return 'M' + X(axis.pace.start).toFixed(1) + ' ' + Y(0) + 'L' + X(axis.pace.end).toFixed(1) + ' ' + Y(100);
}

function assertFiveHourExcluded(pop) {
  const p5 = panel(pop, 'five_hour');
  assert.ok(p5, '5H panel rendered');
  assert.equal(nodes(p5, '.up-clayer-ser').filter(n => hasK(n, 'or')).length, 0);
  assert.equal(nodes(p5, '.up-callout').filter(n => hasK(n, 'or')).length, 0);
  assert.equal(nodes(p5, '.up-pin').filter(n => hasK(n, 'or')).length, 0);
  assert.equal(nodes(p5, '.up-gl').filter(n => hasK(n, 'or')).length, 0);
  assert.ok(!p5.textContent.includes('OpenRouter'), '5H must not mention OpenRouter');
  for (const note of nodes(p5, '.up-cp-note')) assert.ok(!/\bOR\b/.test(note.textContent));
  assert.equal(nodes(p5, '.up-cp-note').filter(n => /OpenRouter|\bOR\b/.test(n.textContent)).length, 0);
}

async function openUsage(t, payload, options = {}) {
  const now = options.now === undefined ? fx.NOW : options.now;
  const env = makeEnv({ now, locale: options.locale || 'en', innerWidth: options.innerWidth || 1440 });
  const fetches = [];
  const originalFetch = env.window.fetch;
  env.window.fetch = function (url, opts) {
    fetches.push({ url: String(url), method: (opts && opts.method) || 'GET' });
    return originalFetch(url, opts);
  };
  env.setAccount(fx.accountStatus(now));
  env.set(payload);
  const mounted = env.window.WsUsage.mount(env.doc, env.top, options.noSwitcher ? {} : { accountSwitcher: true });
  await flush(); await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  t.after(() => pop.close());
  pop.open();
  await flush(); await flush();
  return { env, pop, fetches };
}

function switchMode(pop, mode) {
  const seg = pop.el.querySelector('.up-axis-seg');
  const btn = nodes(seg, '.up-as-opt').find(b => b.attributes['data-v'] === mode);
  assert.ok(btn, 'mode button ' + mode);
  btn.emit('click');
}

async function refreshUsage(env, payload) {
  env.set(payload);
  env.doc.events.visibilitychange();
  await flush(); await flush(); await flush(); await flush();
}

test('progress mode plots a single shared weekly key as OR only on the 7D chart', async t => {
  const { env, pop } = await openUsage(t, fx.usagePayload(fx.sharedOnlySlots(fx.NOW), fx.NOW));
  const p7 = panel(pop, 'seven_day');
  const p5 = panel(pop, 'five_hour');
  assert.equal(pop.el.attributes['data-layout'], 'wide');
  assert.equal(nodes(pop.el, '.up-cpanel').length, 2);
  assert.equal(nodes(pop.el, '.up-axis-seg').length, 1);
  assertFiveHourExcluded(pop);
  assert.equal(nodes(p5, '.up-pin').length, 2, '5H still renders Claude and Codex');

  // 7D progress keeps baseline series plus one OR series with distinct chart identity.
  const pins = orPins(pop);
  assert.equal(pins.length, 1);
  const pin = pins[0];
  assert.equal(pin.attributes['data-chart-id'], 'or:' + fx.ID_SHARED);
  assert.equal(pin.attributes.role, 'button');
  assert.equal(pin.attributes.tabindex, '0');
  assert.equal(pin.attributes['aria-label'], 'OpenRouter 77% (−16%)');
  assert.equal(pin.attributes.title, 'OpenRouter 77% (−16%)');
  assert.equal(pinText(pin), 'OR', 'single key uses just OR');
  const rect = pin.children.find(c => c.tagName === 'rect');
  const text = pin.children.find(c => c.tagName === 'text');
  assert.equal(rect.attributes.fill, 'var(--k-or)');
  assert.equal(rect.attributes.stroke, 'none');
  assert.equal(text.attributes.fill, '#ffffff');

  const series = orSeries(pop);
  assert.equal(series.length, 1);
  assert.equal(series[0].attributes['data-chart-id'], 'or:' + fx.ID_SHARED);
  assertContinuousOrCurve(series[0]);
  const focus = orFocus(pop);
  assert.equal(focus.length, 1);
  assert.equal(nodes(focus[0], '.usage-area')[0].attributes.fill, 'var(--k-or)');
  assert.equal(nodes(focus[0], '.usage-excess')[0].attributes.fill, 'var(--wb-fail)');

  // Existing 7D geometry is reused: wash, pace corridor, day labels, and ideal-burn focus guide.
  assert.equal(nodes(p7, '.up-wash').length, 1);
  assert.equal(nodes(p7, '.usage-pace-corridor').length, 1);
  assert.deepEqual(nodes(p7, '.usage-day-label').map(n => n.textContent), ['1D', '2D', '3D', '4D', '5D', '6D', '7D', '8D']);
  const ideal = nodes(focus[0], '.up-fxd');
  assert.equal(ideal.length, 1);
  assert.equal(ideal[0].attributes.d, idealBurnD(env));

  // Callout/tooltip carries rounded percent, signed pace delta, reset hint, and no multi-key label.
  const callouts = orCallouts(pop);
  assert.equal(callouts.length, 1);
  assert.equal(callouts[0].attributes['data-chart-id'], 'or:' + fx.ID_SHARED);
  assert.equal(calloutTitle(callouts[0]), 'OpenRouter 77%');
  assert.equal(callouts[0].children.find(c => c.tagName === 'b').textContent, '77%');
  assert.equal(callouts[0].children.find(c => c.tagName === 'span' && c.className === 'up-hb sm').attributes['data-k'], 'or');
  assert.equal(nodes(callouts[0], '.up-c-label').length, 0);
  const spans = calloutSpans(callouts[0]);
  assert.deepEqual(spans.map(s => [s.className, s.textContent]), [
    ['under', '(−16%)'],
    ['dim', RESET_HINT]
  ]);
  assert.equal(callouts[0].hidden, true);

  // Legend reuses OR color and single-key description without raw identity.
  const legend = legendItems(pop).filter(item => item.text.startsWith('OR'));
  assert.equal(legend.length, 1);
  assert.equal(legend[0].text, 'OR OpenRouter');
  assert.equal(legend[0].fill, 'var(--k-or)');
  assertNoOpaqueIds(pop);
  assert.ok(!/NaN|undefined/.test(pop.el.textContent));
});

test('timeline mode plots the OR Gantt lane and pin with accessible labels and excludes 5H', async t => {
  const { env, pop } = await openUsage(t, fx.usagePayload(fx.sharedOnlySlots(fx.NOW), fx.NOW));
  switchMode(pop, 'timeline');
  assertFiveHourExcluded(pop);

  const lanes = orLanes(pop);
  assert.equal(lanes.length, 1);
  const lane = lanes[0];
  assert.equal(lane.attributes['data-chart-id'], 'or:' + fx.ID_SHARED);
  assert.equal(lane.attributes.role, 'button');
  assert.equal(lane.attributes.tabindex, '0');
  assert.equal(lane.attributes['aria-label'], 'OpenRouter 77%');
  assert.equal(lane.attributes.title, 'OpenRouter');
  const tag = textChild(lane, 'up-gl-tag');
  assert.equal(tag.textContent, 'OR');
  const track = nodes(lane, '.up-trk')[0];
  assert.match(track.attributes.fill, /--k-or/);
  const fill = nodes(lane, '.up-fillg')[0].children.find(c => c.tagName === 'rect');
  assert.equal(fill.attributes.fill, 'var(--k-or)');
  const resetLabel = nodes(lane, '.up-lbl')[0];
  assert.ok(resetLabel.textContent.startsWith('\u21bb '));
  const title = lane.children.find(c => c.tagName === 'title');
  assert.match(title.textContent, /^OpenRouter: 77% · Resets /);

  const pin = orPins(pop)[0];
  assert.equal(pin.attributes['aria-label'], 'OpenRouter 77% (−16%)');
  assert.equal(pinText(pin), 'OR');
  const callout = orCallouts(pop)[0];
  assert.equal(calloutTitle(callout), 'OpenRouter 77%');
  assert.equal(callout.hidden, true);
  assert.ok(nodes(panel(pop, 'seven_day'), '.usage-now').length === 1);
  assert.equal(legendItems(pop).filter(item => item.text.startsWith('OR')).length, 1);
  assertNoOpaqueIds(pop);

  // Switching back to progress redraws and preserves the single OR key.
  switchMode(pop, 'progress');
  assert.equal(orPins(pop).length, 1);
  assert.equal(orLanes(pop).length, 0);
  assert.equal(orPins(pop)[0].attributes['aria-label'], 'OpenRouter 77% (−16%)');
  assert.ok(env);
});

test('shared and Pi holders for one key dedupe to one OR curve and keep the safe slot label', async t => {
  const single = await openUsage(t, fx.usagePayload(fx.unifiedSlots(fx.NOW), fx.NOW));
  assert.equal(orPins(single.pop).length, 1);
  assert.equal(orSeries(single.pop).length, 1);
  assert.equal(orPins(single.pop)[0].attributes['data-chart-id'], 'or:' + fx.ID_UNIFIED);
  assert.equal(orPins(single.pop)[0].attributes['aria-label'], 'OpenRouter 77% (−16%)');
  assert.equal(pinText(orPins(single.pop)[0]), 'OR');
  assertContinuousOrCurve(orSeries(single.pop)[0]);
  const keys = nodes(single.pop.el, '.up-w-key');
  assert.equal(keys.length, 1);
  assert.equal(keys[0].textContent, UNIFIED_LABEL);
  assert.equal(keys[0].attributes['data-or-key'], fx.ID_UNIFIED);
  assert.equal(keys[0].attributes['aria-pressed'], 'true');
  assert.equal(keys[0].attributes.title || keys[0].attributes['aria-label'] || '', '');
  const legend = legendItems(single.pop).filter(item => item.text.startsWith('OR'));
  assert.equal(legend.length, 1);
  assert.equal(legend[0].text, 'OR OpenRouter', 'deduped single key stays unlabelled');
  assertNoOpaqueIds(single.pop);

  // One key held by shared credentials and two Pi slots also collapses to one series/lane.
  const holder = await openUsage(t, fx.usagePayload(fx.multiHolderSlots(fx.NOW), fx.NOW));
  assert.equal(orPins(holder.pop).length, 1);
  assert.equal(orPins(holder.pop)[0].attributes['aria-label'], 'OpenRouter 64% (−29%)');
  assert.equal(pinText(orPins(holder.pop)[0]), 'OR');
  const holderKeys = nodes(holder.pop.el, '.up-w-key');
  assert.equal(holderKeys.length, 1);
  assert.equal(holderKeys[0].textContent, MULTI_HOLDER_LABEL);
  assert.equal(legendItems(holder.pop).filter(item => item.text.startsWith('OR')).length, 1);
  switchMode(holder.pop, 'timeline');
  assert.equal(orLanes(holder.pop).length, 1);
  assert.equal(orLanes(holder.pop)[0].attributes['aria-label'], 'OpenRouter 64%');
  assert.equal(orLanes(holder.pop)[0].attributes.title, 'OpenRouter');
});

test('distinct keys render separate labelled OR curves; selecting a key focuses without account switch', async t => {
  const { pop, fetches } = await openUsage(t, fx.usagePayload(fx.multiSlots(fx.NOW), fx.NOW));
  assert.equal(nodes(pop.el, '.up-cpanel').length, 2);
  assertFiveHourExcluded(pop);
  const pins = orPins(pop);
  assert.equal(pins.length, 2);
  const byId = Object.fromEntries(pins.map(p => [p.attributes['data-chart-id'], p]));
  assert.equal(pinText(byId['or:' + fx.ID_UNIFIED]), 'OR·Werk + Pi · Default');
  assert.equal(byId['or:' + fx.ID_UNIFIED].attributes['aria-label'], 'OpenRouter · ' + UNIFIED_LABEL + ' 77% (−16%)');
  assert.equal(pinText(byId['or:' + fx.ID_PI]), 'OR·Pi · Work');
  assert.equal(byId['or:' + fx.ID_PI].attributes['aria-label'], 'OpenRouter · ' + PI_LABEL + ' 45% (−48%)');
  for (const pin of pins) {
    assert.equal(pin.children.find(c => c.tagName === 'title').textContent, pin.attributes['aria-label']);
    assert.equal(pin.children.find(c => c.tagName === 'rect').attributes.fill, 'var(--k-or)');
  }
  assert.deepEqual(orSeries(pop).map(s => s.attributes['data-chart-id']).sort(),
    ['or:' + fx.ID_PI, 'or:' + fx.ID_UNIFIED].sort());
  assert.equal(orFocus(pop).length, 2);
  assert.equal(nodes(panel(pop, 'seven_day'), '.usage-pace-corridor').length, 1);

  const callouts = orCallouts(pop);
  assert.equal(callouts.length, 2);
  const cUnified = callouts.find(c => c.attributes['data-chart-id'] === 'or:' + fx.ID_UNIFIED);
  const cPi = callouts.find(c => c.attributes['data-chart-id'] === 'or:' + fx.ID_PI);
  assert.equal(cUnified.children.find(c => c.tagName === 'span' && c.className === 'up-c-label').textContent, UNIFIED_LABEL);
  assert.equal(cPi.children.find(c => c.tagName === 'span' && c.className === 'up-c-label').textContent, PI_LABEL);
  assert.equal(calloutTitle(cPi), 'OpenRouter · ' + PI_LABEL + ' 45%');

  const legend = legendItems(pop).filter(item => item.text.startsWith('OR'));
  assert.deepEqual(legend.map(i => i.text), ['OR · ' + UNIFIED_LABEL, 'OR · ' + PI_LABEL]);
  assert.ok(legend.every(i => i.fill === 'var(--k-or)'));
  assertNoOpaqueIds(pop);

  const keys = nodes(pop.el, '.up-w-key');
  assert.equal(keys.length, 2);
  assert.deepEqual(keys.map(k => [k.attributes['data-or-key'], k.textContent, k.attributes['aria-pressed']]), [
    [fx.ID_UNIFIED, UNIFIED_LABEL, 'true'],
    [fx.ID_PI, PI_LABEL, 'false']
  ]);
  const fetchCount = fetches.length;
  const accountFetches = fetches.filter(f => f.url.startsWith('/api/account/'));

  // Selecting the other distinct key (never the already-selected button) focuses its OR curve.
  keys[1].emit('click', { stopPropagation() {} });
  const keysAfter = nodes(pop.el, '.up-w-key');
  assert.deepEqual(keysAfter.map(k => [k.attributes['data-or-key'], k.attributes['aria-pressed']]), [
    [fx.ID_UNIFIED, 'false'], [fx.ID_PI, 'true']
  ]);
  const seriesAfter = Object.fromEntries(orSeries(pop).map(s => [s.attributes['data-chart-id'], s.className]));
  assert.ok(seriesAfter['or:' + fx.ID_UNIFIED].includes('is-dim'));
  assert.ok(seriesAfter['or:' + fx.ID_PI].includes('is-focus'));
  assert.equal(orSeries(pop).length, 2, 'no qualified curve is removed by selection');
  const calloutsAfter = orCallouts(pop);
  assert.equal(calloutsAfter.find(c => c.attributes['data-chart-id'] === 'or:' + fx.ID_PI).hidden, false);
  assert.equal(calloutsAfter.find(c => c.attributes['data-chart-id'] === 'or:' + fx.ID_UNIFIED).hidden, true);
  assert.deepEqual(fetches.slice(fetchCount), [], 'selection performs no usage/account fetch');
  assert.equal(fetches.filter(f => f.url.startsWith('/api/account/') && f.method !== 'GET').length, 0);
  assert.deepEqual(accountFetches.map(f => f.url), ['/api/account/status']);

  // Switching to another distinct key is allowed, then Escape unlocks focus.
  keysAfter[0].emit('click', { stopPropagation() {} });
  assert.equal(nodes(pop.el, '.up-w-key')[0].attributes['aria-pressed'], 'true');
  assert.ok(orSeries(pop).find(s => s.attributes['data-chart-id'] === 'or:' + fx.ID_UNIFIED).className.includes('is-focus'));
  assert.equal(pop.back(), true);
  assert.ok(orSeries(pop).every(s => !s.className.includes('is-focus') && !s.className.includes('is-dim')));
  assert.ok(orCallouts(pop).every(c => c.hidden));
  assert.deepEqual(fetches.slice(fetchCount), [], 'focus changes never fetch');
});

test('chart hover, focus, keyboard, and lock expose full OR labels and preserve SVG identity', async t => {
  const { pop, fetches } = await openUsage(t, fx.usagePayload(fx.multiSlots(fx.NOW), fx.NOW));
  const chartNodes = nodes(pop.el, '.usage-chart');
  const pins = orPins(pop);
  const pinUnified = pins.find(p => p.attributes['data-chart-id'] === 'or:' + fx.ID_UNIFIED);
  const pinPi = pins.find(p => p.attributes['data-chart-id'] === 'or:' + fx.ID_PI);
  const seriesById = id => orSeries(pop).find(s => s.attributes['data-chart-id'] === id);
  const calloutById = id => orCallouts(pop).find(c => c.attributes['data-chart-id'] === id);
  const fetchCount = fetches.length;

  // Pointer hover on the chart pin focuses that OR curve without locking.
  pop.el.emit('mouseover', { target: pinPi });
  assert.ok(seriesById('or:' + fx.ID_PI).className.includes('is-focus'));
  assert.ok(seriesById('or:' + fx.ID_UNIFIED).className.includes('is-dim'));
  assert.equal(calloutById('or:' + fx.ID_PI).hidden, false);
  pop.el.emit('mouseleave', {});
  assert.ok(orSeries(pop).every(s => !s.className.includes('is-focus') && !s.className.includes('is-dim')));
  assert.ok(orCallouts(pop).every(c => c.hidden));

  // Focusin highlights, Enter locks, mouseleave keeps lock, Escape unlocks.
  pop.el.emit('focusin', { target: pinPi });
  assert.ok(seriesById('or:' + fx.ID_PI).className.includes('is-focus'));
  assert.equal(calloutById('or:' + fx.ID_PI).hidden, false);
  pop.el.emit('keydown', { target: pinPi, key: 'Enter', preventDefault() {}, stopPropagation() {} });
  pop.el.emit('mouseleave', {});
  assert.equal(calloutById('or:' + fx.ID_PI).hidden, false, 'Enter locks focus across mouseleave');
  assert.equal(pop.back(), true);
  assert.ok(orCallouts(pop).every(c => c.hidden));
  pop.el.emit('focusin', { target: pinUnified });
  pop.el.emit('keydown', { target: pinUnified, key: ' ', preventDefault() {}, stopPropagation() {} });
  assert.ok(seriesById('or:' + fx.ID_UNIFIED).className.includes('is-focus'));
  assert.equal(calloutById('or:' + fx.ID_UNIFIED).hidden, false);
  pop.el.emit('keydown', { target: pinUnified, key: 'Escape', preventDefault() {}, stopPropagation() {} });
  assert.ok(orCallouts(pop).every(c => c.hidden));

  // Clicking a pin toggles the same lock and blank click releases it without rebuilding SVGs.
  pop.el.emit('click', { target: pinPi });
  assert.ok(seriesById('or:' + fx.ID_PI).className.includes('is-focus'));
  pop.el.emit('click', { target: pop.el });
  assert.ok(orSeries(pop).every(s => !s.className.includes('is-focus') && !s.className.includes('is-dim')));
  assert.deepEqual(nodes(pop.el, '.usage-chart'), chartNodes, 'focus/hover never re-renders charts');
  assert.deepEqual(fetches.slice(fetchCount), []);

  // Timeline lanes carry the same focusable identity and full accessible labels.
  switchMode(pop, 'timeline');
  const lanes = orLanes(pop);
  assert.equal(lanes.length, 2);
  const laneUnified = lanes.find(l => l.attributes['data-chart-id'] === 'or:' + fx.ID_UNIFIED);
  const lanePi = lanes.find(l => l.attributes['data-chart-id'] === 'or:' + fx.ID_PI);
  assert.equal(laneUnified.attributes['aria-label'], 'OpenRouter · ' + UNIFIED_LABEL + ' 77%');
  assert.equal(laneUnified.attributes.title, 'OpenRouter · ' + UNIFIED_LABEL);
  assert.equal(lanePi.attributes['aria-label'], 'OpenRouter · ' + PI_LABEL + ' 45%');
  assert.equal(lanePi.attributes.title, 'OpenRouter · ' + PI_LABEL);
  assert.equal(textChild(lanePi, 'up-gl-tag').textContent, 'OR·Pi · Work');
  const laneSeries = Object.fromEntries(orSeries(pop).map(s => [s.attributes['data-chart-id'], s.className]));
  pop.el.emit('focusin', { target: lanePi });
  assert.ok(orSeries(pop).find(s => s.attributes['data-chart-id'] === 'or:' + fx.ID_PI).className.includes('is-focus'));
  pop.el.emit('keydown', { target: lanePi, key: 'Enter', preventDefault() {}, stopPropagation() {} });
  pop.el.emit('mouseleave', {});
  assert.equal(orCallouts(pop).find(c => c.attributes['data-chart-id'] === 'or:' + fx.ID_PI).hidden, false);
  pop.el.emit('keydown', { target: lanePi, key: 'Escape', preventDefault() {}, stopPropagation() {} });
  assert.ok(orCallouts(pop).every(c => c.hidden));
  assert.ok(Object.keys(laneSeries).length === 2);
});

test('ineligible, non-weekly, no-cap, pending, mismatched, and expired keys omit OR cleanly', async t => {
  for (const [name, payload] of [
    ['ineligible', fx.usagePayload(fx.ineligibleSlots(fx.NOW), fx.NOW)],
    ['expired', fx.usagePayload(fx.expiredSlots(fx.NOW), fx.NOW)],
    ['baseline-only', fx.usagePayload([], fx.NOW, { includeSlots: false })],
    ['empty-slots', fx.usagePayload([], fx.NOW)]
  ]) {
    const { pop } = await openUsage(t, payload);
    assert.equal(orPins(pop).length, 0, name + ' must not render 7D progress pins');
    assert.equal(orSeries(pop).length, 0, name + ' must not render 7D series');
    assert.equal(orFocus(pop).length, 0, name + ' must not render OR focus layers');
    assert.equal(orCallouts(pop).length, 0, name + ' must not render OR callouts');
    assertFiveHourExcluded(pop);
    const p7 = panel(pop, 'seven_day');
    assert.ok(p7, name + ' keeps baseline 7D panel');
    assert.ok(!nodes(p7, '.up-cp-note').some(n => /OpenRouter|\bOR\b/.test(n.textContent)));
    assert.equal(legendItems(pop).filter(i => i.text.startsWith('OR')).length, 0);
    assert.equal(nodes(panel(pop, 'five_hour'), '.up-pin').length, 2, name + ' keeps baseline 5H');
    switchMode(pop, 'timeline');
    assert.equal(orLanes(pop).length, 0, name + ' timeline omits OR lane');
    assert.equal(orPins(pop).length, 0, name + ' timeline omits OR pin');
    assertFiveHourExcluded(pop);
    assertNoOpaqueIds(pop);
  }

  // Zero qualifying keys with no Group 1 entries renders the empty chart area cleanly.
  const empty = await openUsage(t, {
    entries: [], openRouterSlots: fx.ineligibleSlots(fx.NOW), werkHistory: fx.werkHistory(fx.NOW),
    history: { schema_version: 1, status: 'empty', samples: [] }
  });
  assert.equal(nodes(empty.pop.el, '.up-cpanel').length, 0);
  assert.equal(orPins(empty.pop).length, 0);
  assert.equal(orCallouts(empty.pop).length, 0);
  assert.ok(!/NaN|undefined/.test(empty.pop.el.textContent));
  const noteText = nodes(empty.pop.el, '.up-cp-note').map(n => n.textContent).join(' ');
  assert.ok(!/OpenRouter|\bOR\b/.test(noteText));
});

test('five-hour windows on eligible OpenRouter slots never enter the 5H chart', async t => {
  const { pop } = await openUsage(t, fx.usagePayload(fx.fiveHourExclusionSlots(fx.NOW), fx.NOW));
  const p7 = panel(pop, 'seven_day');
  assert.equal(orPins(pop).length, 2);
  assert.equal(nodes(p7, '.usage-point-current').filter(n => n.attributes.fill === 'var(--k-or)').length, 2);
  assertFiveHourExcluded(pop);
  // The 5H window is 55% in the fixture; only Claude (34%) and Codex (18%) pins remain.
  assert.deepEqual(nodes(panel(pop, 'five_hour'), '.up-pin').map(pinText), ['Cl', 'Co']);
  switchMode(pop, 'timeline');
  assert.equal(orLanes(pop).length, 2);
  assertFiveHourExcluded(pop);
});

test('pacing and tooltip math follow elapsed weekly window and reuse 7D progress geometry', async t => {
  const { env, pop } = await openUsage(t, fx.usagePayload(fx.pacingSlots(fx.NOW), fx.NOW));
  const pins = Object.fromEntries(orPins(pop).map(p => [p.attributes['data-chart-id'], p]));
  assert.equal(pins['or:' + fx.ID_UNIFIED].attributes['aria-label'], 'OpenRouter · ' + UNIFIED_LABEL + ' 77% (−16%)');
  assert.equal(pins['or:' + fx.ID_PI].attributes['aria-label'], 'OpenRouter · ' + PI_LABEL + ' 95% (+2%)');
  assert.deepEqual(nodes(panel(pop, 'seven_day'), '.usage-day-label').map(n => n.textContent), ['1D', '2D', '3D', '4D', '5D', '6D', '7D', '8D']);
  assert.equal(nodes(panel(pop, 'seven_day'), '.usage-pace-corridor').length, 1);

  // Progress axis stays an 8-day local-midnight pace axis with 7 ticks and 8 labels.
  const start = fx.RESET - 7 * fx.DAY;
  const axis = env.window.WsUsage.sevenDayProgressAxis(start, fx.RESET);
  assert.deepEqual(Array.from(axis.ticks), [1, 2, 3, 4, 5, 6, 7]);
  assert.deepEqual(Array.from(axis.labels, label => ({ day: label.day, text: label.text })), [1, 2, 3, 4, 5, 6, 7, 8].map(day => ({ day, text: day + 'D' })));
  assert.equal(axis.pace.start, axis.offsetDays);
  assert.equal(axis.pace.end, axis.xDays(fx.RESET));
  assert.ok(axis.xDays(fx.NOW) > axis.pace.start && axis.xDays(fx.NOW) < axis.pace.end);
  assert.equal(axis.xDays(start - fx.DAY), 0, 'xDays clamps before window start');
  assert.ok(axis.xDays(fx.RESET + fx.DAY) <= 8);

  // Focus guide and clip reuse the exact progress-axis pace and 7D excess polygon.
  const focus = orFocus(pop).find(f => f.attributes['data-chart-id'] === 'or:' + fx.ID_PI);
  const pace = focus && nodes(focus, '.up-fxd')[0];
  assert.ok(pace, '7D focus carries ideal-burn guide');
  assert.equal(pace.attributes.d, idealBurnD(env));
  const excess = nodes(focus, '.usage-excess');
  assert.ok(excess.length >= 1);
  assert.ok(excess.every(p => p.attributes.fill === 'var(--wb-fail)'));

  // Pi 95% is over pace and its visible callout reports the full label + +2% delta.
  pop.el.emit('click', { target: pins['or:' + fx.ID_PI] });
  const cPi = orCallouts(pop).find(c => c.attributes['data-chart-id'] === 'or:' + fx.ID_PI);
  assert.equal(cPi.hidden, false);
  assert.equal(calloutTitle(cPi), 'OpenRouter · ' + PI_LABEL + ' 95%');
  assert.equal(nodes(cPi, '.up-c-label')[0].textContent, PI_LABEL);
  assert.equal(cPi.children.find(c => c.tagName === 'b').textContent, '95%');
  assert.deepEqual(calloutSpans(cPi).map(s => [s.className, s.textContent]), [
    ['over', '(+2%)'],
    ['dim', RESET_HINT]
  ]);

  // Explicit 0% and 100% stay clamped, with exact zero-delta rounding and tooltip classes.
  const bounds = await openUsage(t, fx.usagePayload([
    fx.weeklySlot(fx.ID_SHARED, { shared: true, percent: 0, usageWeekly: 0, asOf: fx.NOW, resetsAt: fx.RESET }),
    fx.weeklySlot(fx.ID_PI, { shared: false, piSlots: ['work'], percent: 100, usageWeekly: 50, asOf: fx.NOW, resetsAt: fx.RESET })
  ], fx.NOW));
  const bPins = Object.fromEntries(orPins(bounds.pop).map(p => [p.attributes['data-chart-id'], p]));
  assert.equal(bPins['or:' + fx.ID_SHARED].attributes['aria-label'], 'OpenRouter · Shared · Werk 0% (−93%)');
  assert.equal(bPins['or:' + fx.ID_PI].attributes['aria-label'], 'OpenRouter · Pi · Work (work) 100% (+7%)');
  assertNoOpaqueIds(bounds.pop);

  const zero = await openUsage(t, fx.usagePayload(fx.zeroDeltaSlots(fx.NOW), fx.NOW));
  const zPin = orPins(zero.pop)[0];
  assert.equal(zPin.attributes['aria-label'], 'OpenRouter 93% (0%)');
  zero.pop.el.emit('click', { target: zPin });
  const zCallout = orCallouts(zero.pop)[0];
  assert.equal(zCallout.hidden, false);
  assert.equal(calloutTitle(zCallout), 'OpenRouter 93%');
  assert.deepEqual(calloutSpans(zCallout).map(s => [s.className, s.textContent]), [
    ['dim', '(0%)'],
    ['dim', RESET_HINT]
  ]);
});

test('delegated OR key hover coalesces on rAF, survives bubbling, and real focus updates highlight', async t => {
  const { env, pop, fetches } = await openUsage(t, fx.usagePayload(fx.multiSlots(fx.NOW), fx.NOW));
  const raf = [];
  env.window.requestAnimationFrame = fn => { raf.push(fn); return raf.length; };
  env.window.cancelAnimationFrame = () => {};
  const flushRaf = () => { assert.equal(raf.length, 1, 'one coalesced frame scheduled'); raf.shift()(); };
  const series = id => orSeries(pop).find(s => s.attributes['data-chart-id'] === 'or:' + id);
  const callout = id => orCallouts(pop).find(c => c.attributes['data-chart-id'] === 'or:' + id);
  const keys = () => nodes(pop.el, '.up-w-key');
  const unified = keys().find(k => k.attributes['data-or-key'] === fx.ID_UNIFIED);
  const pi = keys().find(k => k.attributes['data-or-key'] === fx.ID_PI);
  for (const ev of ['mouseenter', 'mouseover', 'mouseleave', 'mouseout', 'focus', 'blur']) {
    assert.equal((unified.events[ev] || []).length, 0, 'no per-button ' + ev + ' listeners');
    assert.equal((pi.events[ev] || []).length, 0, 'no per-button ' + ev + ' listeners');
  }
  const fetchCount = fetches.length;
  pop.el.emit('mouseover', { target: pi });
  assert.equal(raf.length, 1);
  pop.el.emit('mouseover', { target: unified });
  assert.equal(raf.length, 1, 'mouseover coalesces to one pending frame');
  flushRaf();
  assert.ok(series(fx.ID_UNIFIED).className.includes('is-focus'));
  assert.ok(series(fx.ID_PI).className.includes('is-dim'));
  assert.equal(callout(fx.ID_UNIFIED).hidden, false);
  // Same-target bubbled mouseover cannot undo the hovered focus on the next frame.
  pop.el.emit('mouseover', { target: unified });
  assert.equal(raf.length, 0);
  assert.ok(series(fx.ID_UNIFIED).className.includes('is-focus'));
  pop.el.emit('mouseover', { target: pi });
  flushRaf();
  assert.ok(series(fx.ID_PI).className.includes('is-focus'));
  assert.ok(series(fx.ID_UNIFIED).className.includes('is-dim'));
  // Real focusin/focusout delegates the same OR key hover without duplicate listeners.
  pop.el.emit('focusin', { target: pi });
  assert.ok(series(fx.ID_PI).className.includes('is-focus'));
  pop.el.emit('focusout', { target: pi, relatedTarget: null });
  assert.ok(orSeries(pop).every(s => !s.className.includes('is-focus') && !s.className.includes('is-dim')));
  // Clicking the already-selected eligible key focuses and locks it.
  assert.equal(keys().find(k => k.attributes['data-or-key'] === fx.ID_UNIFIED).attributes['aria-pressed'], 'true');
  keys().find(k => k.attributes['data-or-key'] === fx.ID_UNIFIED).emit('click', { stopPropagation() {} });
  assert.ok(series(fx.ID_UNIFIED).className.includes('is-focus'));
  assert.equal(callout(fx.ID_UNIFIED).hidden, false);
  pop.el.emit('mouseleave', {});
  assert.equal(callout(fx.ID_UNIFIED).hidden, false, 'click lock survives mouseleave');
  assert.equal(pop.back(), true);
  assert.ok(orCallouts(pop).every(c => c.hidden));
  assert.ok(orSeries(pop).every(s => !s.className.includes('is-focus') && !s.className.includes('is-dim')));
  assert.deepEqual(fetches.slice(fetchCount), [], 'hover/focus/selection never fetch');
});

test('selecting an ineligible key while OR is locked clears the previous highlight without account switch', async t => {
  const { pop, fetches } = await openUsage(t, fx.usagePayload(fx.mixedSlots(fx.NOW), fx.NOW));
  const keys = () => nodes(pop.el, '.up-w-key');
  const unified = keys().find(k => k.attributes['data-or-key'] === fx.ID_UNIFIED);
  const ineligible = keys().find(k => k.attributes['data-or-key'] === fx.ID_NO_CAP);
  assert.ok(unified && ineligible);
  const fetchCount = fetches.length;
  // Already-selected eligible key locks its OR highlight.
  unified.emit('click', { stopPropagation() {} });
  assert.ok(orSeries(pop).find(s => s.attributes['data-chart-id'] === 'or:' + fx.ID_UNIFIED).className.includes('is-focus'));
  assert.equal(orCallouts(pop).find(c => c.attributes['data-chart-id'] === 'or:' + fx.ID_UNIFIED).hidden, false);
  // Selecting an ineligible key while locked clears the previous OR highlight.
  ineligible.emit('click', { stopPropagation() {} });
  assert.ok(orSeries(pop).every(s => !s.className.includes('is-focus') && !s.className.includes('is-dim')), 'no stale OR highlight');
  assert.ok(orCallouts(pop).every(c => c.hidden), 'no stale OR callout');
  assert.deepEqual(keys().map(k => [k.attributes['data-or-key'], k.attributes['aria-pressed']]), [
    [fx.ID_UNIFIED, 'false'], [fx.ID_NO_CAP, 'true']
  ]);
  assert.deepEqual(fetches.slice(fetchCount), [], 'selection performs no fetch');
  assert.equal(fetches.filter(f => f.url.startsWith('/api/account/') && f.method !== 'GET').length, 0, 'never switches accounts');
});

test('open legend updates on redraw when keys rotate or expire', async t => {
  const { env, pop } = await openUsage(t, fx.usagePayload(fx.multiSlots(fx.NOW), fx.NOW));
  const btn = pop.el.querySelector('.up-legend-btn');
  const box = pop.el.querySelector('.up-legend');
  btn.emit('click', { stopPropagation() {} });
  assert.equal(box.hidden, false);
  assert.equal(btn.attributes['aria-expanded'], 'true');
  let orLegend = legendItems(pop).filter(i => i.text.startsWith('OR'));
  assert.deepEqual(orLegend.map(i => i.text), ['OR · ' + UNIFIED_LABEL, 'OR · ' + PI_LABEL]);
  await refreshUsage(env, fx.usagePayload(fx.piOnlySlots(fx.NOW), fx.NOW));
  assert.equal(box.hidden, false, 'legend stays open across redraw');
  assert.equal(btn.attributes['aria-expanded'], 'true');
  orLegend = legendItems(pop).filter(i => i.text.startsWith('OR'));
  assert.deepEqual(orLegend.map(i => i.text), ['OR OpenRouter']);
  await refreshUsage(env, fx.usagePayload(fx.ineligibleSlots(fx.NOW), fx.NOW));
  assert.equal(box.hidden, false);
  assert.deepEqual(legendItems(pop).filter(i => i.text.startsWith('OR')), []);
  assert.ok(legendItems(pop).length >= 5, 'baseline legend entries remain');
});

test('collapsing into werk-only or no eligible quota refs clears stale OR focus lock', async t => {
  const { env, pop } = await openUsage(t, fx.usagePayload(fx.multiSlots(fx.NOW), fx.NOW), { noSwitcher: true });
  const keys = () => nodes(pop.el, '.up-w-key');
  const lockUnified = () => {
    keys().find(k => k.attributes['data-or-key'] === fx.ID_UNIFIED).emit('click', { stopPropagation() {} });
    assert.ok(orSeries(pop).find(s => s.attributes['data-chart-id'] === 'or:' + fx.ID_UNIFIED).className.includes('is-focus'));
  };
  lockUnified();
  await refreshUsage(env, {
    entries: [{ harness: 'werk_openai', label: 'Werk (OpenAI)', werk: { totalInputTokens: 10, totalOutputTokens: 5 } }],
    werkHistory: fx.werkHistory(fx.NOW),
    history: { schema_version: 1, status: 'empty', samples: [] }
  });
  assert.equal(pop.el.attributes['data-layout'], 'werk-only');
  assert.equal(pop.el.querySelector('.up-charts').hidden, true);
  await refreshUsage(env, fx.usagePayload(fx.multiSlots(fx.NOW), fx.NOW));
  assert.ok(orSeries(pop).every(s => !s.className.includes('is-focus') && !s.className.includes('is-dim')));
  assert.ok(orCallouts(pop).every(c => c.hidden));
  lockUnified();
  await refreshUsage(env, {
    entries: [{ harness: 'agy', label: 'Antigravity', status: 'sign-in required', windows: [] }],
    openRouterSlots: fx.ineligibleSlots(fx.NOW),
    werkHistory: fx.werkHistory(fx.NOW),
    history: { schema_version: 1, status: 'empty', samples: [] }
  });
  assert.equal(orSeries(pop).length, 0);
  await refreshUsage(env, fx.usagePayload(fx.multiSlots(fx.NOW), fx.NOW));
  assert.ok(orSeries(pop).every(s => !s.className.includes('is-focus') && !s.className.includes('is-dim')));
  assert.ok(orCallouts(pop).every(c => c.hidden));
});

test('pending summary with a fresh persisted weekly window still renders the OR series and legend', async t => {
  const { pop } = await openUsage(t, fx.usagePayload(fx.pendingRecoverySlots(fx.NOW), fx.NOW));
  const pins = orPins(pop);
  assert.equal(pins.length, 1);
  assert.equal(pins[0].attributes['data-chart-id'], 'or:' + fx.ID_PENDING);
  assert.equal(pins[0].attributes['aria-label'], 'OpenRouter 55% (−38%)');
  assert.equal(pinText(pins[0]), 'OR');
  assertContinuousOrCurve(orSeries(pop)[0]);
  assert.equal(orFocus(pop).length, 1);
  assert.equal(orCallouts(pop).length, 1);
  const legend = legendItems(pop).filter(i => i.text.startsWith('OR'));
  assert.equal(legend.length, 1);
  assertNoOpaqueIds(pop);
  switchMode(pop, 'timeline');
  assert.equal(orLanes(pop).length, 1);
  assert.equal(orLanes(pop)[0].attributes['aria-label'], 'OpenRouter 55%');
  assert.equal(nodes(panel(pop, 'five_hour'), '.up-clayer-ser').filter(n => hasK(n, 'or')).length, 0);
});

test('long multi-holder labels truncate with bounded distinguishing text while keeping full accessible labels', async t => {
  const { pop } = await openUsage(t, fx.usagePayload(fx.longLabelSlots(fx.NOW), fx.NOW));
  const pins = orPins(pop);
  assert.equal(pins.length, 2);
  const texts = pins.map(pinText);
  assert.notEqual(texts[0], texts[1], 'long pin labels remain visually distinguishable');
  for (const text of texts) {
    assert.ok(text.startsWith('OR·Werk + Pi · Default'), text);
    assert.ok(text.includes('…'), 'long label is truncated with ellipsis: ' + text);
    assert.ok(text.endsWith('n-east') || text.endsWith('n-west'), 'tail keeps key suffix: ' + text);
    assert.ok(Array.from(text).length <= 40, 'pin text is bounded: ' + text);
  }
  const arias = pins.map(p => p.attributes['aria-label']);
  for (const [i, aria] of arias.entries()) {
    assert.ok(aria.includes('OpenRouter · ' + 'Shared · Werk + Pi · Default'), aria);
    assert.ok(aria.includes('alpha-release-channel') && aria.includes('gamma-release-channel'), aria);
    assert.ok(aria.includes(i === 0 ? 'epsilon-east' : 'epsilon-west'), aria);
    assert.equal(pins[i].children.find(c => c.tagName === 'title').textContent, aria);
  }
  const legend = legendItems(pop).filter(i => i.text.startsWith('OR'));
  assert.equal(legend.length, 2);
  assert.notEqual(legend[0].text, legend[1].text);
  for (const item of legend) {
    assert.ok(item.text.includes('alpha-release-channel'));
    assert.ok(item.text.includes('epsilon-east') || item.text.includes('epsilon-west'));
    assert.equal(item.fill, 'var(--k-or)');
  }
  const callouts = orCallouts(pop);
  assert.equal(callouts.length, 2);
  assert.notEqual(calloutTitle(callouts[0]), calloutTitle(callouts[1]));
  assert.deepEqual(callouts.map(c => nodes(c, '.up-c-label')[0].textContent).sort(), [
    'Shared · Werk + Pi · Default + Pi · alpha-release-channel + Pi · beta-release-channel + Pi · gamma-release-channel + Pi · epsilon-east',
    'Shared · Werk + Pi · Default + Pi · alpha-release-channel + Pi · beta-release-channel + Pi · gamma-release-channel + Pi · epsilon-west'
  ]);
  switchMode(pop, 'timeline');
  const lanes = orLanes(pop);
  assert.equal(lanes.length, 2);
  const tags = lanes.map(l => textChild(l, 'up-gl-tag').textContent);
  assert.notEqual(tags[0], tags[1]);
  assert.ok(lanes.every(l => l.attributes['aria-label'].includes('epsilon-east') || l.attributes['aria-label'].includes('epsilon-west')));
  assertNoOpaqueIds(pop);
});

test('Pi-only fixture with no Group 1 entries keeps the OR chart, Group 2 key, and 5H empty state', async t => {
  const { pop } = await openUsage(t, {
    entries: [], openRouterSlots: fx.piOnlySlots(fx.NOW), werkHistory: fx.werkHistory(fx.NOW),
    history: { schema_version: 1, status: 'empty', samples: [] }
  });
  assert.equal(pop.el.attributes['data-layout'], 'wide');
  const p5 = panel(pop, 'five_hour');
  const p7 = panel(pop, 'seven_day');
  assert.ok(p5 && p7);
  assert.deepEqual(nodes(p5, '.up-pstatus').map(n => n.textContent), ['No connected harnesses']);
  assertFiveHourExcluded(pop);
  assert.equal(nodes(p5, '.up-cp-note').length, 0);
  const pins = orPins(pop);
  assert.equal(pins.length, 1);
  assert.equal(pins[0].attributes['data-chart-id'], 'or:' + fx.ID_PI);
  assert.equal(pins[0].attributes['aria-label'], 'OpenRouter 45% (−48%)');
  assert.equal(pinText(pins[0]), 'OR');
  const keys = nodes(pop.el, '.up-w-key');
  assert.equal(keys.length, 1);
  assert.equal(keys[0].attributes['data-or-key'], fx.ID_PI);
  assert.equal(keys[0].textContent, PI_LABEL);
  assert.equal(keys[0].attributes['aria-pressed'], 'true');
  assert.equal(legendItems(pop).filter(i => i.text.startsWith('OR')).length, 1);
  assertNoOpaqueIds(pop);
});
