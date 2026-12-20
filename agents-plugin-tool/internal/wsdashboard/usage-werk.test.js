const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');
const { makeEnv, flush, nodes, hasClass, richWerkPayload, openRouterPayload, deepseek } = require('./testdata/usage-werk-fixture.cjs');

const RAIL_SOURCE = fs.readFileSync(path.join(__dirname, 'assets/rail.js'), 'utf8');
const POP_SOURCE = readAssetSource('wsdashboard', 'dashboard-rail-popovers.js');

test('unified wide layout normalizes tabbed below 1240px without redraw; single and werk-only', async () => {
  const now = Date.UTC(2026, 10, 29, 12, 0);
  const env = makeEnv({ now, innerWidth: 1360 });
  env.set(richWerkPayload(now));
  let places = 0;
  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  const pop = mounted.makePopover(() => { places++; }, () => {});
  pop.open();
  await flush();

  // Unified layout: both columns, no group tab bar, Group 1 controls visible.
  assert.equal(pop.el.attributes['data-layout'], 'wide');
  assert.equal(pop.el.querySelector('.up-gtabs'), null);
  assert.equal(pop.el.querySelector('.up-col1').hidden, false);
  assert.equal(pop.el.querySelector('.up-col2').hidden, false);
  assert.equal(pop.el.querySelector('.up-axis-seg').hidden, false);
  assert.equal(pop.el.querySelector('.up-legend-btn').hidden, false);

  const group = pop.el.querySelector('.up-col2').children[0];
  for (const width of [1100, 1280]) {
    env.setWidth(width);
    env.window.emit('resize');
    env.timers.filter(t => t.live && t.ms === 60).at(-1).fn();
    assert.equal(pop.el.attributes['data-layout'], 'wide');
    assert.equal(pop.el.querySelector('.up-col1').hidden, false);
    assert.equal(pop.el.querySelector('.up-col2').hidden, false);
    assert.equal(pop.el.querySelector('.up-col2').children[0], group);
  }
  assert.ok(pop.el.querySelector('.up-bottom-split'));
  assert.match(readAssetSource('wsdashboard', 'usage.css'), /\.up-bottom-split/);

  // Werk-only (!hasGroup1 && hasGroup2) -> direct Group 2 with no group tabs or Group 1 controls.
  env.set(richWerkPayload(now, { withGroup1: false }));
  pop.open();
  await flush();
  assert.equal(pop.el.attributes['data-layout'], 'werk-only');
  assert.equal(pop.el.querySelector('.up-gtabs'), null);
  assert.equal(pop.el.querySelector('.up-col1').hidden, true);
  assert.equal(pop.el.querySelector('.up-col2').hidden, false);
  assert.equal(pop.el.querySelector('.up-axis-seg').hidden, true);

  // CLI-only (hasGroup1 && !hasGroup2) -> single unified layout with Group 2 setup row.
  let settingsUrl = '';
  const mounted2 = env.window.WsUsage.mount(env.doc, env.top, { openSettings: u => { settingsUrl = u; } });
  env.set(richWerkPayload(now, { withOpenRouter: false, withWerkOpenAI: false }));
  await flush();
  const pop2 = mounted2.makePopover(() => {}, () => {});
  pop2.open();
  await flush();
  assert.equal(pop2.el.attributes['data-layout'], 'single');
  assert.equal(pop2.el.querySelector('.up-col2').hidden, true);
  assert.equal(pop2.el.querySelector('.up-grp2').hidden, false);
  assert.equal(pop2.el.querySelector('.up-bottom-split').attributes['data-split'], '1');
  assert.ok(pop2.el.querySelector('.up-grp2').className.includes('is-werk-slim'));
  assert.equal(pop2.el.querySelector('.up-grp2').parentNode, pop2.el.querySelector('.up-body-grid'));
  assert.equal(pop2.el.querySelector('.up-bottom-split').getAttribute('data-after-werk'), 'empty');
  const setupCta = pop2.el.querySelector('.up-w-slim').querySelector('.up-w-ghost');
  assert.ok(setupCta);
  assert.match(pop2.el.querySelector('.up-w-slim-title').textContent, /OpenRouter · Not connected/);
  setupCta.emit('click', { preventDefault() {}, stopPropagation() {} });
  assert.equal(settingsUrl, '/settings?section=account');

  pop.close();
  pop2.close();
});

test('Tab 1 bars, 2-piece top-up split burn curve, donut/legend pin sync, Tab 2 strata, filter chips, and OpenRouter CTA', async () => {
  const now = Date.UTC(2026, 10, 29, 12, 0);
  const env = makeEnv({ now, innerWidth: 1440 });
  env.set(richWerkPayload(now, { balance: 44.0, totalCredits: 100, topups: [{ b: 28, amt: 50 }], extraModels: 6 }));
  let settingsHref = '';
  const mounted = env.window.WsUsage.mount(env.doc, env.top, { openSettings: href => { settingsHref = href; } });
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  pop.open();
  await flush();

  // Top-up badge, 5 models (top 4 + Other), Tab 1 bars + burn curve + top-up label + skipped range.
  assert.ok(pop.el.textContent.includes('+$50 top-up'));
  assert.ok(nodes(pop.el, '.up-w-bar').length > 0);
  assert.ok(nodes(pop.el, '.up-w-up').length >= 1, 'top-up arrow label rendered');
  assert.equal(nodes(pop.el, '.up-w-lr').length, 5, 'top 4 models + Other');
  assert.equal(nodes(pop.el, '.up-w-lr')[4].textContent.includes('Other'), true);

  // Pinning a legend row syncs donut slices, legend rows, and stacked bars without rebuilding SVG.
  const svg1Before = pop.el.querySelector('.up-w-svg');
  const legRows = nodes(pop.el, '.up-w-lr');
  legRows[0].emit('click', { stopPropagation() {} });
  assert.equal(pop.el.querySelector('.up-w-svg'), svg1Before);
  assert.ok(hasClass(legRows[0], 'is-pin'));
  assert.ok(hasClass(legRows[1], 'is-dim'));
  const m0Bars = nodes(pop.el, '.up-w-bar').filter(b => b.getAttribute('data-m') === '0');
  const m1Bars = nodes(pop.el, '.up-w-bar').filter(b => b.getAttribute('data-m') === '1');
  assert.ok(m0Bars.every(b => hasClass(b, 'is-hi')));
  assert.ok(m1Bars.every(b => hasClass(b, 'is-dim')));

  // Toggle right Y-axis to $0 Baseline and metric to Tokens.
  const zeroBtn = nodes(pop.el, '.up-w-as-opt').find(b => b.getAttribute('data-wa') === 'zero');
  zeroBtn.emit('click', { stopPropagation() {} });
  assert.ok(pop.el.querySelector('.up-w-svg').textContent.includes('$0'));
  const tokBtn = nodes(pop.el, '.up-w-as-opt').find(b => b.getAttribute('data-wm') === 'tok');
  tokBtn.emit('click', { stopPropagation() {} });
  assert.ok(pop.el.querySelector('.up-w-svg').textContent.includes('Daily tok'));

  // Werk OpenAI SIWC badge hover opens in-panel tooltip.
  const estrip = pop.el.querySelector('.up-w-estrip');
  assert.ok(estrip);
  estrip.emit('pointerenter', { clientX: 200, clientY: 90 });
  const oaiTip = nodes(pop.el, '.up-w-tip').find(n => !n.hidden);
  assert.ok(oaiTip && oaiTip.textContent.includes('GPT-5 Codex'));
  estrip.emit('pointerleave', {});
  assert.equal(oaiTip.hidden, true);

  // Switch to Tab 2 -> hides right Y-axis toggle, renders strata bands/lines and filter chips.
  const tab2Btn = nodes(pop.el, '.up-w-tab').find(b => b.getAttribute('data-wt') === 'tab2');
  tab2Btn.emit('click', { stopPropagation() {} });
  assert.equal(nodes(pop.el, '.up-w-as-opt').find(b => b.getAttribute('data-wa') === 'dyn'), undefined);
  assert.equal(nodes(pop.el, '.up-w-strata-band').length, 5);
  assert.equal(nodes(pop.el, '.up-w-strata-line').length, 5);
  const chips = nodes(pop.el, '.up-w-fchip');
  assert.equal(chips.length, 5);
  assert.equal(chips[0].getAttribute('aria-pressed'), 'true', 'pin carries across tabs');
  chips[1].emit('click', { stopPropagation() {} });
  assert.equal(chips[1].getAttribute('aria-pressed'), 'true');
  assert.equal(chips[0].getAttribute('aria-pressed'), 'false');

  // OpenRouter Key Management CTA invokes openSettings.
  const manageBtn = pop.el.querySelector('.up-w-foot').querySelector('.up-w-ghost');
  manageBtn.emit('click', { stopPropagation() {} });
  assert.equal(settingsHref, '/settings?section=account');
  pop.close();
});

test('truthful edge-case degradation: warn/fail banner, creditsRestricted, zero-spend, <=4 models, multi-top-up, and Werk-OpenAI-only', async () => {
  const now = Date.UTC(2026, 10, 29, 12, 0);

  // 1. Dynamic warn vs fail low-balance banner + <=4 models (no Other).
  const envWarn = makeEnv({ now });
  envWarn.set(richWerkPayload(now, { balance: 8.4, totalCredits: 100, topups: [], extraModels: 2, withGroup1: false }));
  const mWarn = envWarn.window.WsUsage.mount(envWarn.doc, envWarn.top); await flush();
  const pWarn = mWarn.makePopover(() => {}, () => {}); pWarn.open(); await flush();
  assert.ok(hasClass(pWarn.el.querySelector('.up-w-banner'), 'warn'), 'runway between 3d and 7d uses warn class');
  assert.equal(nodes(pWarn.el, '.up-w-lr').length, 2, '<=4 models must not invent Other');
  pWarn.close();

  const envFail = makeEnv({ now });
  envFail.set(richWerkPayload(now, { balance: 2.5, totalCredits: 0, topups: [], extraModels: 2, withGroup1: false }));
  const mFail = envFail.window.WsUsage.mount(envFail.doc, envFail.top); await flush();
  const pFail = mFail.makePopover(() => {}, () => {}); pFail.open(); await flush();
  assert.ok(hasClass(pFail.el.querySelector('.up-w-banner'), 'fail'), 'runway <3d uses fail class');
  assert.equal(pFail.el.querySelector('.up-w-bbal'), null, 'totalCredits=0 hides balance progress bar without NaN');
  assert.ok(!pFail.el.innerHTML?.includes('NaN'));
  pFail.close();

  // 2. creditsRestricted hides balance KPI & burn curve while retaining local spend bars.
  const envRestr = makeEnv({ now });
  envRestr.set(richWerkPayload(now, { creditsRestricted: true, topups: [], extraModels: 3, withGroup1: false }));
  const mRestr = envRestr.window.WsUsage.mount(envRestr.doc, envRestr.top); await flush();
  const pRestr = mRestr.makePopover(() => {}, () => {}); pRestr.open(); await flush();
  assert.ok(pRestr.el.textContent.includes('Credits restricted'));
  assert.equal(pRestr.el.querySelector('.up-w-bal'), null);
  assert.equal(pRestr.el.querySelector('.up-w-cdot'), null);
  assert.ok(nodes(pRestr.el, '.up-w-bar').length > 0);
  pRestr.close();

  // 3. Multiple top-ups in 7d render all jump arrows cleanly without NaN.
  const envMulti = makeEnv({ now });
  envMulti.set(richWerkPayload(now, { balance: 65, totalCredits: 150, topups: [{ b: 14, amt: 25 }, { b: 40, amt: 30 }], extraModels: 3, withGroup1: false }));
  const mMulti = envMulti.window.WsUsage.mount(envMulti.doc, envMulti.top); await flush();
  const pMulti = mMulti.makePopover(() => {}, () => {}); pMulti.open(); await flush();
  assert.equal(nodes(pMulti.el, '.up-w-up').length, 2);
  assert.ok(pMulti.el.textContent.includes('+$55 top-up'));
  pMulti.close();

  // 4. Zero-spend empty state (no NaN) and Werk-OpenAI-only (no empty OpenRouter hero card).
  const envEmpty = makeEnv({ now });
  envEmpty.set({
    entries: [{ harness: 'werk_openai', label: 'Werk (OpenAI)', asOf: now, werk: { planPaused: true, totalInputTokens: 12000, totalOutputTokens: 3000, totalCostUsd: 0.12, models: [] } }],
    werkHistory: { schemaVersion: 1, bucketMs: 3 * 3600000, windowEnd: now, retentionDays: 14, modelBuckets: [], balanceBuckets: [] }
  });
  const mEmpty = envEmpty.window.WsUsage.mount(envEmpty.doc, envEmpty.top); await flush();
  const pEmpty = mEmpty.makePopover(() => {}, () => {}); pEmpty.open(); await flush();
  assert.equal(pEmpty.el.attributes['data-layout'], 'werk-only');
  assert.ok(pEmpty.el.textContent.includes('Plan paused'));
  assert.ok(pEmpty.el.querySelector('.up-w-empty'));
  assert.equal(pEmpty.el.querySelector('.up-w-bal'), null);
  pEmpty.close();
});

async function openRouterCardWith(t, payload, locale, setup) {
  const env = makeEnv({ now: payload.werkHistory.windowEnd - 1, locale });
  if (setup) setup(env);
  env.set(payload);
  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  t.after(() => pop.close());
  pop.open();
  await flush();
  return { card: pop.el.querySelector('.up-grp2'), env, pop };
}

async function openRouterCard(t, payload, locale = 'en') {
  return openRouterCardWith(t, payload, locale);
}

const modelRow = (card, id) => nodes(card, '.up-w-model').find(row => row.getAttribute('data-model') === id);
const values = row => ['cost', 'tokens', 'requests', 'share'].map(key =>
  row.querySelector('.up-w-values').querySelector('.up-w-' + key).textContent);
function details(row, kind) {
  return Object.fromEntries(nodes(row.querySelector('.up-w-detail'), 'span')
    .filter(span => span.getAttribute('data-' + kind))
    .map(span => [span.getAttribute('data-' + kind), span.textContent]));
}

test('OpenRouter counts every model once across buckets, harnesses and cost sources', async t => {
  const { card } = await openRouterCard(t, openRouterPayload(Date.UTC(2026, 10, 29, 12)));
  const title = card.querySelector('.up-grp-t');
  assert.ok(title.textContent.startsWith('OpenRouter'));
  assert.match(title.querySelector('small').textContent, /Pi \+ Werk/);
  assert.equal(card.querySelector('.up-w-estrip').querySelector('.nm').textContent, 'Werk (OpenAI)');
  assert.equal(card.querySelector('.up-w-delta').textContent, '−$10.00 / 7d · Partial');
  const table = card.querySelector('.up-w-models');
  assert.equal(table.tagName, 'table');
  assert.deepEqual(nodes(table.querySelector('thead'), 'th').map(n => n.textContent),
    ['Model', 'Cost', 'Tokens', 'Requests', 'Cost · Share']);
  const rows = nodes(table, 'tbody');
  assert.equal(rows.length, 7);
  assert.deepEqual(Object.fromEntries(rows.map(row => [row.getAttribute('data-model'), values(row)])), {
    [deepseek]: ['$4.00', '4K', '4', '40.0%'],
    'vendor-a/shared': ['$2.50', '1K', '1', '25.0%'],
    'old/model': ['$2.00', '1K', '1', '20.0%'],
    'example/catalog': ['$1.00', '1K', '1', '10.0%'],
    'vendor-b/shared': ['$0.50', '500', '1', '5.0%'],
    'example/free': ['$0.00', '500', '1', '0.0%'],
    'example/unknown': ['—', '2K', '1', '—']
  });
  const mixed = modelRow(card, deepseek);
  assert.deepEqual(details(mixed, 'harness'), {
    pi: 'Pi $2.50 (62.5%) · 2K tok (50.0%)', werk: 'Werk $1.50 (37.5%) · 2K tok (50.0%)'
  });
  assert.deepEqual(details(mixed, 'source'), {
    provider_actual: 'Provider actual $2.50 · 2K tok', pi_estimate: 'Pi estimate $1.00 · 1K tok',
    pricing_catalog_estimate: 'Pricing-catalog estimate $0.50 · 1K tok'
  });
  const legend = nodes(card, '.up-w-lr');
  assert.equal(legend.length, 5);
  assert.equal(legend.at(-1).querySelector('.n').textContent, 'Other');
  for (const kind of ['harness', 'source']) {
    for (const line of Object.values(details(mixed, kind))) assert.ok(legend[0].title.includes(line), line);
  }
  const footer = table.querySelector('tfoot');
  assert.ok(hasClass(footer, 'up-w-total'));
  assert.deepEqual(values(footer), ['$10.00', '10K', '10', '100.0%']);
  assert.deepEqual(details(footer, 'harness'), {
    pi: 'Pi $6.00 (60.0%) · 4K tok (40.0%)', werk: 'Werk $4.00 (40.0%) · 6K tok (60.0%)'
  });
  assert.deepEqual(details(footer, 'source'), {
    provider_actual: 'Provider actual $5.50 · 4K tok', pi_estimate: 'Pi estimate $1.00 · 1K tok',
    pricing_catalog_estimate: 'Pricing-catalog estimate $1.50 · 2K tok',
    legacy: 'Historical spend (source unknown) $2.00 · 1K tok', unmatched: 'Unmatched 2K tok'
  });
});

test('OpenRouter chart filter isolates an Other member and keeps full-window shares, KPI and balance', async t => {
  const { card, env } = await openRouterCard(t, openRouterPayload(Date.UTC(2026, 10, 29, 12)));
  const id = 'vendor-b/shared';
  const click = el => el.emit('click', { stopPropagation() {} });
  const choose = model => click(modelRow(card, model).querySelector('.up-w-select'));
  const table = () => card.querySelector('.up-w-models').textContent;
  const openingBalance = () => {
    const chart = card.querySelector('.up-w-chart');
    const hit = chart.querySelector('.up-w-hit');
    hit.emit('pointerenter', { clientX: 0 });
    const row = nodes(chart, '.up-w-tp-r').find(el => el.querySelector('.up-w-tp-l').textContent === 'Balance');
    hit.emit('pointerleave');
    return row.querySelector('.up-w-tp-v').textContent;
  };
  const all = table(), kpi = card.querySelector('.up-w-kpi').textContent;
  assert.equal(openingBalance(), '$48.40');
  assert.ok(card.querySelector('.up-w-filter').hidden);
  click(modelRow(card, id));
  assert.equal(env.doc.activeElement, modelRow(card, id).querySelector('.up-w-select'));
  assert.equal(openingBalance(), '$48.40');
  assert.equal(nodes(card, '.up-w-bar').length, 1);
  assert.equal(nodes(card, '.up-w-dslice').length, 1);
  assert.deepEqual(nodes(card, '.up-w-lr').map(n => n.querySelector('.n').textContent), [id]);
  assert.equal(table(), all);
  click(nodes(card, '.up-w-tab').find(n => n.getAttribute('data-wt') === 'tab2'));
  assert.equal(nodes(card, '.up-w-strata-band').length, 1);
  assert.deepEqual(nodes(card, '.up-w-fchip').map(n => n.querySelector('.v').textContent), ['$0.50']);
  assert.equal(table(), all);
  choose('vendor-a/shared');
  assert.deepEqual(nodes(card, '.up-w-fchip').map(n => n.querySelector('.v').textContent), ['$2.50']);
  assert.equal(modelRow(card, id).querySelector('.up-w-select').getAttribute('aria-pressed'), 'false');
  choose('vendor-a/shared');
  assert.ok(card.querySelector('.up-w-filter').hidden);
  assert.equal(nodes(card, '.up-w-strata-band').length, 5);
  choose('example/free');
  assert.equal(card.querySelector('.up-w-empty').textContent, 'Cost $0.00');
  choose('example/unknown');
  assert.equal(card.querySelector('.up-w-empty').textContent, 'Cost —');
  click(nodes(card, '.up-w-as-opt').find(n => n.getAttribute('data-wm') === 'tok'));
  assert.equal(card.querySelector('.up-w-fchip').querySelector('.v').textContent, '2K');
  assert.equal(nodes(card.querySelector('thead'), 'th').at(-1).textContent, 'Tokens · Share');
  assert.equal(values(modelRow(card, 'example/unknown'))[3], '20.0%');
  assert.equal(values(modelRow(card, 'example/free'))[3], '5.0%');
  assert.equal(values(modelRow(card, 'vendor-a/shared'))[3], '10.0%');
  assert.deepEqual(values(card.querySelector('.up-w-total')), ['$10.00', '10K', '10', '100.0%']);
  const tokenTable = table();
  click(card.querySelector('.up-w-clear'));
  assert.equal(table(), tokenTable);
  assert.equal(card.querySelector('.up-w-kpi').textContent, kpi);
  assert.equal(nodes(card, '.up-w-strata-band').length, 5);
});

test('OpenRouter retains model controls across refresh and filters the latest sorted window', async t => {
  const now = Date.UTC(2026, 10, 29, 12);
  const { card, env } = await openRouterCard(t, openRouterPayload(now));
  const id = 'vendor-b/shared';
  const table = card.querySelector('.up-w-models');
  const row = modelRow(card, id), button = row.querySelector('.up-w-select');
  const clear = card.querySelector('.up-w-clear');
  const stable = modelRow(card, deepseek), cost = stable.querySelector('.up-w-cost');
  const source = stable.querySelector('.up-w-sources').querySelector('b');
  const legend = () => nodes(card, '.up-w-lr').map(el => el.querySelector('.v').textContent);
  async function refresh(payload) {
    const svg = card.querySelector('.up-w-svg');
    env.set(payload);
    env.doc.events.visibilitychange();
    await flush();
    const updated = card.querySelector('.up-w-svg');
    assert.ok(svg && updated && updated !== svg, 'chart redrawn');
    assert.equal(card.querySelector('.up-w-models'), table);
    assert.equal(modelRow(card, id), row);
    assert.equal(row.querySelector('.up-w-select'), button);
    assert.equal(env.doc.activeElement, button);
    assert.equal(modelRow(card, deepseek), stable);
    assert.equal(stable.querySelector('.up-w-cost'), cost);
    assert.equal(stable.querySelector('.up-w-sources').querySelector('b'), source);
  }
  button.emit('click');
  await refresh(openRouterPayload(now));
  assert.deepEqual(legend(), ['$0.50']);

  // Move two buckets to the selected model so it overtakes DeepSeek.
  const next = openRouterPayload(now);
  for (const bucket of next.werkHistory.modelBuckets) {
    if (['vendor-a/shared', 'old/model'].includes(bucket.model)) bucket.model = id;
    if (bucket.model === 'example/free') bucket.model = 'new/free';
  }
  await refresh(next);
  assert.deepEqual(nodes(table, 'tbody').map(el => el.getAttribute('data-model')),
    [id, deepseek, 'example/catalog', 'example/unknown', 'new/free']);
  assert.deepEqual(values(row), ['$5.00', '2.5K', '3', '50.0%']);
  assert.deepEqual(details(row, 'source'), {
    provider_actual: 'Provider actual $3.00 · 1.5K tok', legacy: 'Historical spend (source unknown) $2.00 · 1K tok'
  });
  assert.equal(button.getAttribute('aria-pressed'), 'true');
  assert.deepEqual(legend(), ['$5.00']);
  assert.equal(card.querySelector('.up-w-clear'), clear);
  clear.emit('click');
  assert.deepEqual(legend(), ['$5.00', '$4.00', '$1.00', '—', '$0.00']);
  button.emit('click');
  assert.deepEqual(legend(), ['$5.00']);
  assert.deepEqual(values(table.querySelector('tfoot')), ['$10.00', '10K', '10', '100.0%']);
});

test('OpenRouter falls back to the chart tabs when the focused model disappears and releases the card on close', async t => {
  const now = Date.UTC(2026, 10, 29, 12);
  const { card, env, pop } = await openRouterCard(t, openRouterPayload(now));
  const removed = modelRow(card, deepseek);
  const button = removed.querySelector('.up-w-select');
  button.emit('click');
  assert.equal(env.doc.activeElement, button);
  const next = openRouterPayload(now);
  next.werkHistory.modelBuckets = next.werkHistory.modelBuckets.filter(b => b.model !== deepseek);
  env.set(next);
  env.doc.events.visibilitychange();
  await flush();
  assert.equal(removed.parentNode, null);
  assert.equal(modelRow(card, deepseek), undefined);
  assert.equal(env.doc.activeElement, card.querySelector('.up-w-tab'));
  assert.ok(card.querySelector('.up-w-filter').hidden);
  assert.equal(nodes(card, '.up-w-lr').length, 5);
  assert.deepEqual(values(card.querySelector('tfoot')), ['$6.00', '6K', '6', '100.0%']);
  pop.close();
  assert.equal(card.children.length, 0);
});

test('OpenRouter history alone preserves pre-ledger spend without claiming verified coverage', async t => {
  const payload = richWerkPayload(Date.UTC(2026, 10, 29, 12), { extraModels: 1, topups: [] });
  payload.entries = [];
  const { card } = await openRouterCard(t, payload);
  const total = card.querySelector('.up-w-total');
  assert.deepEqual(values(total), ['$6.30', '224K', '28', '100.0%']);
  assert.deepEqual(details(total, 'source'), { legacy: 'Historical spend (source unknown) $6.30 · 224K tok' });
  assert.deepEqual(details(total, 'harness'), {});
  assert.equal(card.querySelector('.up-w-bal'), null);
});

test('OpenRouter table and filter controls use the selected locale in all eleven languages', async t => {
  for (const file of fs.readdirSync(path.join(__dirname, '../wsi18n/tables'))) {
    const locale = file.replace('.json', '');
    const { card, env } = await openRouterCard(t, openRouterPayload(Date.UTC(2026, 10, 29, 12)), locale);
    const tr = (key, ...args) => env.window.wsT('js.usage.' + key, ...args);
    const table = card.querySelector('.up-w-models');
    assert.ok(table.querySelector('caption').textContent.includes(tr('werk_models')), locale);
    assert.deepEqual(nodes(table.querySelector('thead'), 'th').map(n => n.textContent),
      [tr('tm_col_model'), tr('col_cost'), tr('col_tokens'), tr('werk_requests'), tr('col_cost') + ' · ' + tr('tm_d_share')], locale);
    for (const [id, text] of Object.entries(details(table.querySelector('tfoot'), 'source'))) {
      assert.ok(text.startsWith(tr(id === 'legacy' ? 'werk_legacy' : 'tm_d_' + id)), locale + ' ' + id);
    }
    const button = modelRow(card, deepseek).querySelector('.up-w-select');
    assert.equal(button.getAttribute('aria-label'), tr('werk_filter_model', deepseek), locale);
    button.emit('click');
    assert.equal(card.querySelector('.up-w-clear').textContent, tr('werk_clear_filter'), locale);
    assert.doesNotMatch(card.textContent, /js\.usage\./, locale);
  }
});

test('all 11 locales localize Group 2 Tab 1 & Tab 2 without raw js.usage.* keys', async () => {
  const now = Date.UTC(2026, 10, 29, 12, 0);
  const locales = fs.readdirSync(path.join(__dirname, '../wsi18n/tables')).map(f => f.replace('.json', ''));
  assert.equal(locales.length, 11);
  for (const loc of locales) {
    const env = makeEnv({ now, locale: loc, innerWidth: 1440 });
    env.set(richWerkPayload(now, { balance: 10.0, totalCredits: 100, topups: [{ b: 28, amt: 25 }] }));
    const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
    const pop = mounted.makePopover(() => {}, () => {});
    pop.open(); await flush();
    assert.doesNotMatch(pop.el.textContent, /js\.usage\./, loc + ' Tab 1');
    const tab2 = nodes(pop.el, '.up-w-tab').find(b => b.getAttribute('data-wt') === 'tab2');
    tab2.emit('click', { stopPropagation() {} });
    assert.doesNotMatch(pop.el.textContent, /js\.usage\./, loc + ' Tab 2');
    pop.close();
  }
});

test('railPopPlace clamps 1000px wide usage popover within viewport margins from bottom bar and top header', () => {
  const railWin = {};
  vm.runInNewContext(RAIL_SOURCE, { window: railWin });
  const boxFn = POP_SOURCE.match(/\n  function railPopBox\([\s\S]*?\n  \}/)[0];
  const placeFn = POP_SOURCE.match(/\n  function railPopPlace\([\s\S]*?\n  \}/)[0];

  function runPlace({ vw, vh, popW, popH, inBotBar, anchor }) {
    const el = { style: {}, offsetWidth: popW, offsetHeight: popH };
    const btn = { getBoundingClientRect: () => anchor };
    const ctx = {
      window: { innerWidth: vw, innerHeight: vh },
      root: { clientWidth: vw, clientHeight: vh },
      botBarEl: { contains: x => inBotBar && x === btn },
      railEl: { getBoundingClientRect: () => ({ left: 0, right: 240, width: 240 }) },
      WsRail: railWin.WsRail,
      rp: { P: { el }, kind: 'usage', btn },
      railPopBtn: () => btn,
      hdPlace() {}
    };
    vm.createContext(ctx);
    vm.runInContext(boxFn + '\n' + placeFn, ctx);
    ctx.railPopPlace();
    return {
      left: parseInt(el.style.left, 10),
      top: parseInt(el.style.top, 10),
      maxHeight: parseInt(el.style.maxHeight, 10)
    };
  }

  // Bottom-right status bar anchor at 1280x760 with 1000px wide popover.
  const bot = runPlace({ vw: 1280, vh: 760, popW: 1000, popH: 620, inBotBar: true, anchor: { top: 734, bottom: 754, left: 1000, right: 1264 } });
  assert.ok(bot.left >= 8 && bot.left + 1000 <= 1280 - 8, `bottom left=${bot.left}`);
  assert.ok(bot.top >= 8 && bot.top + 620 <= 734, `bottom top=${bot.top}`);
  assert.ok(bot.maxHeight <= 734 - 14);

  // Top header centered anchor at 1280x760 with 1000px wide popover.
  const hdr = runPlace({ vw: 1280, vh: 760, popW: 1000, popH: 620, inBotBar: false, anchor: { top: 6, bottom: 32, left: 560, right: 720 } });
  assert.ok(hdr.left >= 8 && hdr.left + 1000 <= 1280 - 8, `header left=${hdr.left}`);
  assert.ok(hdr.top >= 8, `header top=${hdr.top}`);
  assert.ok(hdr.maxHeight <= 760 - 32 - 12, `header maxHeight=${hdr.maxHeight}`);
});

test('Finding #2: live-daemon empty slot maps and uninstalled pi-rpc keep werk-only and empty layouts accurate', async () => {
  const now = Date.UTC(2026, 10, 29, 12, 0);
  const env = makeEnv({ now, innerWidth: 1440 });
  const mounted = env.window.WsUsage.mount(env.doc, env.top, { accountSwitcher: true });
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});

  // 1. Live daemon always prepends implicit default slots for claude/codex and empty/uninstalled pi-rpc.
  env.setAccount({
    loopback_peer: true,
    pi_runtime: { installed: false },
    slots: {
      claude: [{ id: 'default', harness: 'claude', label: 'Default', implicit: true, active: true }],
      codex: [{ id: 'default', harness: 'codex', label: 'Default', implicit: true, active: true }],
      agy: [],
      'pi-rpc': [{ id: 'default', harness: 'pi-rpc', label: 'Default', implicit: true, active: true }]
    },
    harness_auth: [{ harness: 'other', single_slot: true, available: true }],
    conversations: []
  });
  env.set(richWerkPayload(now, { withGroup1: false }));
  pop.open(); await flush();
  assert.equal(pop.el.attributes['data-layout'], 'werk-only');
  assert.equal(pop.el.querySelector('.up-col1').hidden, true);
  assert.equal(pop.el.querySelector('.up-col2').hidden, false);
  assert.equal(pop.el.querySelector('.up-gtabs'), null);

  // Without Group 2, same live-daemon implicit-only slot map activates empty layout.
  env.set({ entries: [], warnPercent: 80, critPercent: 95 });
  pop.open(); await flush();
  assert.equal(pop.el.attributes['data-layout'], 'empty');
  assert.equal(pop.el.querySelector('.up-empty-state').hidden, false);
  assert.equal(pop.el.querySelector('.up-scroll').hidden, true);

  // 2. Empty slot arrays + non-bare unknown agy group entry also keep werk-only / empty accurate (parity with drawGroup1).
  env.setAccount({
    loopback_peer: true,
    slots: { claude: [], codex: [], agy: [], 'pi-rpc': [] },
    conversations: []
  });
  env.set({
    entries: [{ harness: 'agy', group: 'unregistered_group', status: 'ok' }].concat(richWerkPayload(now, { withGroup1: false }).entries),
    werkHistory: richWerkPayload(now, { withGroup1: false }).werkHistory,
    warnPercent: 80, critPercent: 95
  });
  pop.open(); await flush();
  assert.equal(pop.el.attributes['data-layout'], 'werk-only');

  env.set({ entries: [{ harness: 'agy', group: 'unregistered_group', status: 'ok' }], warnPercent: 80, critPercent: 95 });
  pop.open(); await flush();
  assert.equal(pop.el.attributes['data-layout'], 'empty');

  // 2b. Adding a non-implicit custom slot activates Group 1 -> wide with Group 2, single without Group 2.
  env.setAccount({
    loopback_peer: true,
    pi_runtime: { installed: false },
    slots: {
      claude: [
        { id: 'default', harness: 'claude', label: 'Default', implicit: true, active: true },
        { id: 'work', harness: 'claude', label: 'Work', active: false }
      ],
      codex: [{ id: 'default', harness: 'codex', label: 'Default', implicit: true, active: true }],
      'pi-rpc': [{ id: 'default', harness: 'pi-rpc', label: 'Default', implicit: true, active: true }]
    },
    conversations: []
  });
  env.set(richWerkPayload(now, { withGroup1: false }));
  pop.open(); await flush();
  assert.equal(pop.el.attributes['data-layout'], 'wide');

  env.set({ entries: [], warnPercent: 80, critPercent: 95 });
  pop.open(); await flush();
  assert.equal(pop.el.attributes['data-layout'], 'single');

  // 3. Installed pi-rpc (or multi-slot pi-rpc) activates Group 1 -> wide with Group 2, single without Group 2.
  env.setAccount({
    loopback_peer: true,
    pi_runtime: { installed: true },
    slots: {
      claude: [],
      codex: [],
      'pi-rpc': [{ id: 'default', harness: 'pi-rpc', label: 'Default', implicit: true, active: true }]
    },
    conversations: []
  });
  env.set(richWerkPayload(now, { withGroup1: false }));
  pop.open(); await flush();
  assert.equal(pop.el.attributes['data-layout'], 'wide');

  env.set({ entries: [], warnPercent: 80, critPercent: 95 });
  pop.open(); await flush();
  assert.equal(pop.el.attributes['data-layout'], 'single');

  // 4. Multi-slot pi-rpc activates Group 1 even when pi_runtime.installed is false (mirrors drawGroup1).
  env.setAccount({
    loopback_peer: true,
    pi_runtime: { installed: false },
    slots: {
      claude: [],
      codex: [],
      'pi-rpc': [
        { id: 'default', harness: 'pi-rpc', label: 'Default', implicit: true, active: true },
        { id: 'work', harness: 'pi-rpc', label: 'Work', active: false }
      ]
    },
    conversations: []
  });
  env.set(richWerkPayload(now, { withGroup1: false }));
  pop.open(); await flush();
  assert.equal(pop.el.attributes['data-layout'], 'wide');
  pop.close();
});

test('Finding #3: non-midnight rolling window keeps all 56 buckets, aligns bars/curve/strata on X(ts), and hovers Today accurately', async () => {
  // 04:30 local time ensures rolling [windowStart, windowEnd] splits day 0 and Today asymmetrically in every timezone.
  const now = new Date(2026, 10, 29, 4, 30, 0, 0).getTime();
  const bMs = 3 * 3600000;
  const windowEnd = (Math.floor(now / bMs) + 1) * bMs;
  const windowStart = windowEnd - 56 * bMs;
  const b0Ts = windowStart;
  const b55Ts = windowEnd - bMs;

  const env = makeEnv({ now, innerWidth: 1440 });
  env.set({
    entries: [{
      harness: 'openrouter', label: 'OpenRouter', asOf: now,
      openrouter: { balance: 40, totalCredits: 100, totalUsage: 60, limitRemaining: 50 }
    }],
    werkHistory: {
      schemaVersion: 1, bucketMs: bMs, windowEnd, retentionDays: 14,
      modelBuckets: [
        // Out-of-window bucket before windowStart: must NOT leak into perDay or model list.
        { bucketStart: windowStart - bMs, provider: 'openrouter', model: 'ghost/out-of-window', requests: 1, inputTokens: 9000, outputTokens: 1000, costUsd: 9.99 },
        // Earliest rolling bucket b=0 (before local today-6d midnight): must NOT be dropped from daily bars.
        { bucketStart: b0Ts, provider: 'openrouter', model: 'anthropic/claude-sonnet-4.5', requests: 2, inputTokens: 8000, outputTokens: 2000, costUsd: 1.25 },
        // Latest rolling bucket b=55 (Today): must align with rightmost Today bar and burn curve.
        { bucketStart: b55Ts, provider: 'openrouter', model: 'openai/gpt-5', requests: 3, inputTokens: 10000, outputTokens: 3000, costUsd: 2.50 }
      ],
      balanceBuckets: []
    }
  });
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  pop.open(); await flush();

  // Ghost out-of-window model excluded; 7d total equals exact sum of rolling buckets ($1.25 + $2.50 = $3.75).
  assert.equal(nodes(pop.el, '.up-w-lr').length, 2);
  assert.ok(!pop.el.textContent.includes('Out Of Window'));
  assert.ok(pop.el.textContent.includes('$3.75'));

  // Both day 0 (b=0) and Today (b=55) rendered as bars on shared time axis X(ts).
  const bars = nodes(pop.el, '.up-w-bar');
  assert.equal(bars.length, 2, 'rolling b=0 must not be dropped from daily bars');
  const svg1 = pop.el.querySelector('.up-w-svg');
  const clipRect = nodes(svg1, 'clipPath')[0].children[0];
  const L = Number(clipRect.getAttribute('x'));
  const plotW = Number(clipRect.getAttribute('width')) - 2;
  const Xt = ts => L + ((ts - windowStart) / (windowEnd - windowStart)) * plotW;

  const day0Date = new Date(b0Ts); day0Date.setHours(0, 0, 0, 0);
  const day0Next = new Date(day0Date.getFullYear(), day0Date.getMonth(), day0Date.getDate() + 1).getTime();
  const todayDate = new Date(b55Ts); todayDate.setHours(0, 0, 0, 0);
  const todayNext = new Date(todayDate.getFullYear(), todayDate.getMonth(), todayDate.getDate() + 1).getTime();

  const bar0Center = Number(bars[0].getAttribute('x')) + Number(bars[0].getAttribute('width')) / 2;
  const barLastCenter = Number(bars[1].getAttribute('x')) + Number(bars[1].getAttribute('width')) / 2;
  const wantDay0Center = (Xt(Math.max(windowStart, day0Date.getTime())) + Xt(Math.min(windowEnd, day0Next))) / 2;
  const wantTodayCenter = (Xt(Math.max(windowStart, todayDate.getTime())) + Xt(Math.min(windowEnd, todayNext))) / 2;
  assert.ok(Math.abs(bar0Center - wantDay0Center) < 1.5, `bar0 center ${bar0Center} != ${wantDay0Center}`);
  assert.ok(Math.abs(barLastCenter - wantTodayCenter) < 1.5, `today bar center ${barLastCenter} != ${wantTodayCenter}`);

  // Hovering inside the rightmost Today bar shows Today's date & $2.50 day total (not yesterday's).
  const hit = pop.el.querySelector('.up-w-hit');
  const stage = pop.el.querySelector('.up-w-stage');
  const vb = svg1.getAttribute('viewBox').split(' ').map(Number);
  stage.getBoundingClientRect = () => ({ left: 0, top: 0, width: vb[2], height: vb[3] });
  const tip = nodes(pop.el, '.up-w-tip')[0];
  hit.emit('pointerenter', { clientX: barLastCenter });
  assert.equal(tip.hidden, false);
  const todayTag = (todayDate.getMonth() + 1) + '/' + todayDate.getDate();
  assert.ok(tip.textContent.includes(todayTag), `Today hover must show ${todayTag}: ${tip.textContent}`);
  assert.ok(tip.textContent.includes('$2.50'), `Today hover must include $2.50 day total: ${tip.textContent}`);

  // Hovering earliest bucket b=0 includes day 0's $1.25 day total footer (previously omitted).
  hit.emit('pointermove', { clientX: L + 1 });
  const day0Tag = (day0Date.getMonth() + 1) + '/' + day0Date.getDate();
  assert.ok(tip.textContent.includes(day0Tag), `b=0 hover must show ${day0Tag}: ${tip.textContent}`);
  assert.ok(tip.textContent.includes('$1.25'), `b=0 hover must include $1.25 day total: ${tip.textContent}`);
  hit.emit('pointerleave');

  // Tab 2 midnight vertical gridlines align to true local midnights on X(ts).
  const tab2Btn = nodes(pop.el, '.up-w-tab').find(b => b.getAttribute('data-wt') === 'tab2');
  tab2Btn.emit('click', { stopPropagation() {} });
  const svg2 = pop.el.querySelector('.up-w-svg');
  const clip2 = nodes(svg2, 'clipPath')[0].children[0];
  const L2 = Number(clip2.getAttribute('x'));
  const plotW2 = Number(clip2.getAttribute('width')) - 2;
  const Xt2 = ts => L2 + ((ts - windowStart) / (windowEnd - windowStart)) * plotW2;
  const expectedMids = [];
  let cur = new Date(windowStart); cur.setHours(0, 0, 0, 0);
  while (cur.getTime() < windowEnd) {
    if (cur.getTime() > windowStart) expectedMids.push(Xt2(cur.getTime()));
    cur = new Date(cur.getFullYear(), cur.getMonth(), cur.getDate() + 1);
  }
  const mgls = nodes(svg2, '.up-w-mgl').map(n => Number(n.getAttribute('x1')));
  assert.equal(mgls.length, expectedMids.length);
  expectedMids.forEach((want, idx) => {
    assert.ok(Math.abs(mgls[idx] - want) < 0.25, `Tab 2 gridline ${idx}: got ${mgls[idx]}, want ${want}`);
  });
  pop.close();
});

test('Finding #4: sub-cent spend stays visible without rounding to $0, and $0-cost tokens default to tok while respecting explicit choice', async () => {
  const now = Date.UTC(2026, 10, 29, 12, 0);
  const bMs = 3 * 3600000;
  const windowEnd = (Math.floor(now / bMs) + 1) * bMs;
  const windowStart = windowEnd - 56 * bMs;

  // 1. Sub-cent spend ($0.0001 bucket + $0.0019 bucket = $0.0020 total, both below old werkR3/werkR2 thresholds).
  const envSub = makeEnv({ now, innerWidth: 1440 });
  envSub.set({
    entries: [{
      harness: 'openrouter', label: 'OpenRouter', asOf: now,
      openrouter: { creditsRestricted: true }
    }],
    werkHistory: {
      schemaVersion: 1, bucketMs: bMs, windowEnd, retentionDays: 14,
      modelBuckets: [
        { bucketStart: windowStart + 10 * bMs, provider: 'openrouter', model: 'google/gemini-2.5-flash', requests: 1, inputTokens: 800, outputTokens: 200, costUsd: 0.0001 },
        { bucketStart: windowStart + 50 * bMs, provider: 'openrouter', model: 'google/gemini-2.5-flash', requests: 4, inputTokens: 8000, outputTokens: 2000, costUsd: 0.0019 }
      ],
      balanceBuckets: []
    }
  });
  const mSub = envSub.window.WsUsage.mount(envSub.doc, envSub.top); await flush();
  const pSub = mSub.makePopover(() => {}, () => {}); pSub.open(); await flush();
  assert.equal(pSub.el.querySelector('.up-w-empty'), null, 'sub-cent spend must not collapse to empty state');
  assert.ok(nodes(pSub.el, '.up-w-bar').length >= 2, 'both sub-cent buckets must render bars');
  assert.ok(pSub.el.textContent.includes('$0.0020'), `expected $0.0020 total: ${pSub.el.textContent}`);

  // Hovering the $0.0001 bucket displays $0.0001 in tooltip.
  const svgSub = pSub.el.querySelector('.up-w-svg');
  const vbSub = svgSub.getAttribute('viewBox').split(' ').map(Number);
  const clipSub = nodes(svgSub, 'clipPath')[0].children[0];
  const LSub = Number(clipSub.getAttribute('x')), plotWSub = Number(clipSub.getAttribute('width')) - 2;
  pSub.el.querySelector('.up-w-stage').getBoundingClientRect = () => ({ left: 0, top: 0, width: vbSub[2], height: vbSub[3] });
  pSub.el.querySelector('.up-w-hit').emit('pointerenter', { clientX: LSub + (10.5 / 56) * plotWSub });
  const subTip = nodes(pSub.el, '.up-w-tip')[0];
  assert.ok(subTip.textContent.includes('$0.0001'), `expected $0.0001 in bucket tooltip: ${subTip.textContent}`);
  pSub.el.querySelector('.up-w-hit').emit('pointerleave');

  // Tab 2 also renders sub-cent strata and $0.0020 final total.
  nodes(pSub.el, '.up-w-tab').find(b => b.getAttribute('data-wt') === 'tab2').emit('click', { stopPropagation() {} });
  assert.equal(pSub.el.querySelector('.up-w-empty'), null);
  assert.equal(nodes(pSub.el, '.up-w-strata-band').length, 1);
  assert.ok(pSub.el.querySelector('.up-w-svg').textContent.includes('$0.0020'));
  pSub.close();

  // 2. $0 cost + non-zero tokens (e.g. Werk-OpenAI / :free models) defaults metric to "tok".
  const envFree = makeEnv({ now, innerWidth: 1440 });
  envFree.set({
    entries: [{
      harness: 'werk_openai', label: 'Werk (OpenAI)', asOf: now,
      werk: { planPaused: false, totalInputTokens: 18000, totalOutputTokens: 6000, totalCostUsd: 0, models: [] }
    }],
    werkHistory: {
      schemaVersion: 1, bucketMs: bMs, windowEnd, retentionDays: 14,
      modelBuckets: [
        { bucketStart: windowStart + 52 * bMs, provider: 'openai', model: 'gpt-5-codex', requests: 3, inputTokens: 18000, outputTokens: 6000, costUsd: 0 }
      ],
      balanceBuckets: []
    }
  });
  const mFree = envFree.window.WsUsage.mount(envFree.doc, envFree.top); await flush();
  const pFree = mFree.makePopover(() => {}, () => {}); pFree.open(); await flush();
  const tokOpt = nodes(pFree.el, '.up-w-as-opt').find(b => b.getAttribute('data-wm') === 'tok');
  const costOpt = nodes(pFree.el, '.up-w-as-opt').find(b => b.getAttribute('data-wm') === 'cost');
  assert.equal(tokOpt.getAttribute('aria-selected'), 'true', 'zero-cost non-zero tokens must default to tok');
  assert.equal(costOpt.getAttribute('aria-selected'), 'false');
  assert.equal(pFree.el.querySelector('.up-w-empty'), null, 'Tab 1 must render token bars instead of empty state');
  assert.ok(nodes(pFree.el, '.up-w-bar').length >= 1);
  assert.ok(pFree.el.textContent.includes('24K'));

  // Tab 2 renders cumulative token strata in auto-defaulted tok mode.
  nodes(pFree.el, '.up-w-tab').find(b => b.getAttribute('data-wt') === 'tab2').emit('click', { stopPropagation() {} });
  assert.equal(pFree.el.querySelector('.up-w-empty'), null);
  assert.equal(nodes(pFree.el, '.up-w-strata-band').length, 1);

  // Explicit user click on "Cost" is preserved across redraws even when weeklyCost === 0.
  nodes(pFree.el, '.up-w-as-opt').find(b => b.getAttribute('data-wm') === 'cost').emit('click', { stopPropagation() {} });
  assert.equal(nodes(pFree.el, '.up-w-as-opt').find(b => b.getAttribute('data-wm') === 'cost').getAttribute('aria-selected'), 'true');
  assert.ok(pFree.el.querySelector('.up-w-empty'), 'explicit Cost selection shows empty cost state');
  pFree.open(); await flush();
  assert.equal(nodes(pFree.el, '.up-w-as-opt').find(b => b.getAttribute('data-wm') === 'cost').getAttribute('aria-selected'), 'true', 'explicit user metric choice must survive redraw');
  pFree.close();

  // 3. Single $0.0001 spend produces distinct Tab 1 and Tab 2 Y-axis tick labels (no duplicate "$0.0001").
  const envTiny1 = makeEnv({ now, innerWidth: 1440 });
  envTiny1.set({
    entries: [{ harness: 'openrouter', label: 'OpenRouter', asOf: now, openrouter: { creditsRestricted: true } }],
    werkHistory: {
      schemaVersion: 1, bucketMs: bMs, windowEnd, retentionDays: 14,
      modelBuckets: [
        { bucketStart: windowStart + 50 * bMs, provider: 'openrouter', model: 'google/gemini-2.5-flash', requests: 1, inputTokens: 800, outputTokens: 200, costUsd: 0.0001 }
      ],
      balanceBuckets: []
    }
  });
  const mTiny1 = envTiny1.window.WsUsage.mount(envTiny1.doc, envTiny1.top); await flush();
  const pTiny1 = mTiny1.makePopover(() => {}, () => {}); pTiny1.open(); await flush();
  const svgT1 = pTiny1.el.querySelector('.up-w-svg');
  const glsT1 = nodes(svgT1, '.up-w-gl');
  const ticksT1 = nodes(svgT1, 'text').filter(n => n.getAttribute('text-anchor') === 'end' && !n.getAttribute('class')).map(n => n.textContent);
  assert.equal(ticksT1.length, glsT1.length);
  assert.equal(new Set(ticksT1).size, ticksT1.length, `Tab 1 $0.0001 Y-axis ticks must be distinct: ${JSON.stringify(ticksT1)}`);

  // 4. Micro-costs (1e-9 and 1e-12) in Tab 1 & Tab 2 stay bounded with all gridlines within [T, yb].
  for (const microCost of [1e-9, 1e-12]) {
    const envMicro = makeEnv({ now, innerWidth: 1440 });
    envMicro.set({
      entries: [{ harness: 'openrouter', label: 'OpenRouter', asOf: now, openrouter: { creditsRestricted: true } }],
      werkHistory: {
        schemaVersion: 1, bucketMs: bMs, windowEnd, retentionDays: 14,
        modelBuckets: [
          { bucketStart: windowStart + 50 * bMs, provider: 'openrouter', model: 'google/gemini-2.5-flash', requests: 1, inputTokens: 100, outputTokens: 20, costUsd: microCost }
        ],
        balanceBuckets: []
      }
    });
    const mMicro = envMicro.window.WsUsage.mount(envMicro.doc, envMicro.top); await flush();
    const pMicro = mMicro.makePopover(() => {}, () => {}); pMicro.open(); await flush();
    for (const tab of ['tab1', 'tab2']) {
      if (tab === 'tab2') nodes(pMicro.el, '.up-w-tab').find(b => b.getAttribute('data-wt') === 'tab2').emit('click', { stopPropagation() {} });
      const svgM = pMicro.el.querySelector('.up-w-svg');
      const clipM = nodes(svgM, 'clipPath')[0].children[0];
      const topY = Number(clipM.getAttribute('y')), botY = topY + Number(clipM.getAttribute('height'));
      const glsM = nodes(svgM, '.up-w-gl');
      assert.ok(glsM.length >= 2 && glsM.length <= 8, `${tab} microCost=${microCost} gridline count=${glsM.length}`);
      glsM.forEach(gl => {
        const y = Number(gl.getAttribute('y1'));
        assert.ok(y >= topY - 1 && y <= botY + 1, `${tab} microCost=${microCost} gridline y=${y} outside [${topY}, ${botY}]`);
      });
    }
    pMicro.close();
  }
  pTiny1.close();
});

test('Option (a): folded .up-w-bstrip inside .up-w-top, compact SVG/donut sizes, and bottom-split CSS', async () => {
  const now = Date.UTC(2026, 10, 29, 12, 0);
  const env = makeEnv({ now, innerWidth: 1440 });
  env.set(richWerkPayload(now, { balance: 44.0, totalCredits: 100, topups: [{ b: 28, amt: 50 }], extraModels: 5 }));
  const mounted = env.window.WsUsage.mount(env.doc, env.top); await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  pop.open(); await flush();

  // .up-w-bstrip is folded inside .up-w-top (never a direct child of .up-w-root).
  const wRoot = pop.el.querySelector('.up-w-root');
  const topCard = pop.el.querySelector('.up-w-top');
  const bstrip = pop.el.querySelector('.up-w-bstrip');
  assert.ok(topCard && bstrip);
  assert.equal(bstrip.parentNode, topCard);
  assert.equal(wRoot.children.some(c => hasClass(c, 'up-w-bstrip')), false);

  // .up-w-bbal-t uses standalone phrasing without duplicating the $44.00 balance KPI.
  const bbalText = pop.el.querySelector('.up-w-bbal-t').textContent;
  assert.equal(bbalText, '44.0% of $100.00 left');
  assert.equal(pop.el.querySelector('.up-w-bal').textContent, '$44.00');

  // Compact donut (106x106) and Tab 1 chart (H=188 at narrow bodyEl, or 182 at >=360).
  const donutSvg = pop.el.querySelector('.up-w-dsvg');
  assert.equal(donutSvg.getAttribute('width'), '106');
  assert.equal(donutSvg.getAttribute('height'), '106');
  assert.equal(donutSvg.getAttribute('viewBox'), '0 0 106 106');

  const tab1Svg = pop.el.querySelector('.up-w-svg');
  const tab1Vb = tab1Svg.getAttribute('viewBox').split(' ').map(Number);
  assert.ok(tab1Vb[3] >= 182 && tab1Vb[3] <= 188, `expected compact Tab 1 height 182..188, got ${tab1Vb[3]}`);

  // Tab 2 chart uses compact height (190 at <440, 182 at >=440).
  nodes(pop.el, '.up-w-tab').find(b => b.getAttribute('data-wt') === 'tab2').emit('click', { stopPropagation() {} });
  const tab2Svg = pop.el.querySelector('.up-w-svg');
  const tab2Vb = tab2Svg.getAttribute('viewBox').split(' ').map(Number);
  assert.ok(tab2Vb[3] >= 182 && tab2Vb[3] <= 190, `expected compact Tab 2 height 182..190, got ${tab2Vb[3]}`);
  pop.close();

  // Werk-OpenAI-only omits .up-w-bstrip and binds OpenAI breakdown tooltip on .up-w-kpi.
  const envWo = makeEnv({ now, innerWidth: 1440 });
  envWo.set(richWerkPayload(now, { withGroup1: false, withOpenRouter: false, withWerkOpenAI: true }));
  const mWo = envWo.window.WsUsage.mount(envWo.doc, envWo.top); await flush();
  const pWo = mWo.makePopover(() => {}, () => {});
  pWo.open(); await flush();
  assert.equal(pWo.el.querySelector('.up-w-bstrip'), null);
  const kpi = pWo.el.querySelector('.up-w-kpi');
  kpi.emit('pointerenter', { clientX: 160, clientY: 50 });
  const woTip = nodes(pWo.el, '.up-w-tip').find(n => !n.hidden);
  assert.ok(woTip && woTip.textContent.includes('GPT-5 Codex'));
  kpi.emit('pointerleave', {});
  assert.equal(woTip.hidden, true);
  pWo.close();

  const css = readAssetSource('wsdashboard', 'usage.css');
  assert.match(css, /\.up-bottom-split\s*\{[^}]*grid-template-columns: minmax\(0, 1.08fr\) minmax\(0, 0.92fr\)/);
  assert.match(css, /\.up-col2 > \.up-sess\s*\{[^}]*margin-top: 0/);
  assert.match(css, /\.up-w-bstrip\s*\{[^}]*border-top:\s*1px solid/);
});

test('slim Werk survives initial and subsequent ResizeObserver redraws', async () => {
  const env = makeEnv();
  let observer, target;
  env.window.ResizeObserver = class {
    constructor(cb) { observer = cb; }
    observe(node) { target = node; }
  };
  env.set({ entries: [{ harness: 'claude', asOf: Date.UTC(2026, 10, 29, 12), windows: [] }] });
  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  pop.open(); pop.el.hidden = false; pop.focus(); await flush();
  const slim = pop.el.querySelector('.up-w-slim');
  assert.ok(slim);
  for (const width of [1000, 720, 420]) {
    target.clientWidth = width;
    observer([]);
    env.timers.filter(t => t.live && t.ms === 60).forEach(t => { t.live = false; t.fn(); });
    assert.equal(pop.el.querySelector('.up-w-slim'), slim);
    assert.ok(hasClass(pop.el.querySelector('.up-grp2'), 'is-werk-slim'));
  }
});

for (const entry of [
  ...['keyRejected', 'keyPending', 'creditsRestricted', 'unavailable'].map(status => ({ harness: 'openrouter', openrouter: { [status]: true } })),
  { harness: 'werk_openai', windows: [] },
  { harness: 'openrouter', openrouter: { creditsRestricted: true, usage: 0 } }
]) test('connected Werk retains full Column 2 for ' + JSON.stringify(entry), async () => {
  const now = Date.UTC(2026, 10, 29, 12);
  const env = makeEnv({ now });
  env.set({ entries: [{ harness: 'claude', asOf: now, windows: [] }, { ...entry, asOf: now }] });
  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  pop.open(); await flush();
  const group = pop.el.querySelector('.up-grp2');
  assert.equal(group.parentNode, pop.el.querySelector('.up-col2'));
  assert.ok(!hasClass(group, 'is-werk-slim'));
  assert.ok(group.querySelector('.up-w-root'));
  assert.equal(group.querySelector('.up-w-slim'), null);
});

function keyedOpenRouterPayload() {
  const payload = openRouterPayload(Date.UTC(2026, 10, 29, 12));
  const history = payload.werkHistory;
  const rows = (...ids) => history.modelBuckets.filter(row => ids.includes(row.model));
  const entry = (balance, limitRemaining) => ({ harness: 'openrouter', openrouter: { balance, limitRemaining } });
  // Both keys use the same model. Its cost, provenance and share must follow the key.
  const workRows = rows('vendor-a/shared', 'example/catalog').map(row =>
    row.model === 'vendor-a/shared' ? { ...row, model: deepseek } : row);
  const firstBucket = history.windowEnd - history.bucketMs * 56;
  payload.entries = payload.entries.filter(row => row.harness === 'openrouter');
  payload.openRouterSlots = [
    { id: 'combined', shared: true, piSlots: ['default'], activePiSlot: 'default', entry: entry(31, 17),
      history: { ...history, modelBuckets: rows(deepseek, 'vendor-b/shared'),
        balanceBuckets: [{ bucketStart: firstBucket, balance: 39 }] } },
    { id: 'separate', piSlots: ['work'], entry: entry(13, 8),
      history: { ...history, modelBuckets: workRows, balanceBuckets: [{ bucketStart: firstBucket, balance: 21 }] } }
  ];
  const legacy = rows('old/model');
  payload.openRouterUnattributed = {
    usage: { totalCostUsd: 2, totalInputTokens: 1000, models: legacy },
    history: { ...history, modelBuckets: legacy }
  };
  return payload;
}

// The VM has no native default actions. Enter and Space on enabled buttons
// dispatch a click with zero detail, on keydown and keyup respectively.
function activateButton(button, key) {
  assert.equal(button.tagName, 'button');
  assert.equal(button.type, 'button');
  assert.ok(!button.disabled && button.getAttribute('aria-disabled') !== 'true');
  assert.notEqual(button.getAttribute('tabindex'), '-1');
  button.focus();
  const event = { key, target: button, preventDefault() { this.defaultPrevented = true; } };
  const click = () => button.emit('click', { target: button, detail: 0, stopPropagation() {} });
  button.emit('keydown', event);
  if (key === 'Enter' && !event.defaultPrevented) click();
  button.emit('keyup', event);
  if (key === ' ' && !event.defaultPrevented) click();
}

test('Pi OpenRouter keys scope both charts, full model shares, provenance and keyboard filter resets', async t => {
  const { card, env } = await openRouterCard(t, keyedOpenRouterPayload());
  const list = card.querySelector('.up-w-key-list');
  assert.equal(list.getAttribute('role'), 'group');
  assert.equal(list.getAttribute('aria-label'), 'OpenRouter keys');
  const keys = nodes(list, 'button');
  assert.deepEqual(keys.map(key => key.getAttribute('data-or-key')), ['combined', 'separate']);
  const pressed = el => el.getAttribute('aria-pressed');
  const model = () => modelRow(card, deepseek);
  const select = () => model().querySelector('.up-w-select');
  const legend = () => nodes(card, '.up-w-lr').map(el => el.querySelector('.v').textContent);
  const totals = () => values(card.querySelector('tfoot'));
  function checkBalance(live, limit, opening) {
    assert.equal(card.querySelector('.up-w-bal').textContent, live);
    assert.ok(card.querySelector('.up-w-kpi').textContent.includes('Key limit ' + limit + ' left'));
    const chart = card.querySelector('.up-w-chart');
    const hit = chart.querySelector('.up-w-hit');
    hit.emit('pointerenter', { clientX: 0 });
    const balance = nodes(chart, '.up-w-tp-r').find(row => row.querySelector('.up-w-tp-l').textContent === 'Balance');
    assert.equal(balance.querySelector('.up-w-tp-v').textContent, opening);
    hit.emit('pointerleave');
  }

  assert.deepEqual(keys.map(pressed), ['true', 'false']);
  checkBalance('$31.00', '$17.00', '$39.00');
  assert.deepEqual(totals(), ['$4.50', '4.5K', '5', '100.0%']);
  assert.deepEqual(values(model()), ['$4.00', '4K', '4', '88.9%']);
  assert.deepEqual(Object.keys(details(model(), 'harness')), ['pi', 'werk']);
  const sources = {
    provider_actual: 'Provider actual $2.50 · 2K tok', pi_estimate: 'Pi estimate $1.00 · 1K tok',
    pricing_catalog_estimate: 'Pricing-catalog estimate $0.50 · 1K tok'
  };
  assert.deepEqual(details(model(), 'source'), sources);
  for (const label of Object.values(sources)) assert.ok(card.querySelector('.up-w-lr').title.includes(label));
  assert.equal(nodes(card, '.up-w-bar').length, 3);
  assert.equal(select().getAttribute('aria-label'), 'Filter chart by ' + deepseek);
  activateButton(select(), 'Enter');
  assert.equal(pressed(select()), 'true');
  assert.deepEqual(legend(), ['$4.00']);
  assert.equal(nodes(card, '.up-w-bar').length, 2);
  assert.deepEqual(values(model()), ['$4.00', '4K', '4', '88.9%']);

  activateButton(keys[1], ' ');
  assert.equal(env.doc.activeElement, keys[1]);
  assert.deepEqual(keys.map(pressed), ['false', 'true']);
  assert.equal(pressed(select()), 'false');
  assert.ok(card.querySelector('.up-w-filter').hidden);
  assert.equal(modelRow(card, 'vendor-b/shared'), undefined);
  checkBalance('$13.00', '$8.00', '$21.00');
  assert.deepEqual(legend(), ['$2.50', '$1.00']);
  assert.deepEqual(totals(), ['$3.50', '2K', '2', '100.0%']);
  assert.deepEqual(values(model()), ['$2.50', '1K', '1', '71.4%']);
  assert.deepEqual(details(model(), 'source'), { provider_actual: 'Provider actual $2.50 · 1K tok' });
  assert.deepEqual(Object.keys(details(model(), 'harness')), ['pi']);
  const table = card.querySelector('.up-w-models').textContent;
  activateButton(select(), ' ');
  assert.equal(nodes(card, '.up-w-bar').length, 1);
  assert.equal(nodes(card, '.up-w-dslice').length, 1);
  activateButton(select(), 'Enter');
  assert.deepEqual(legend(), ['$2.50', '$1.00']);
  nodes(card, '.up-w-tab').find(el => el.getAttribute('data-wt') === 'tab2').emit('click');
  select().emit('click');
  assert.equal(nodes(card, '.up-w-strata-band').length, 1);
  assert.equal(card.querySelector('.up-w-fchip').querySelector('.v').textContent, '$2.50');
  assert.equal(card.querySelector('.up-w-models').textContent, table);
  activateButton(card.querySelector('.up-w-clear'), 'Enter');
  assert.equal(env.doc.activeElement, select());
  assert.equal(pressed(select()), 'false');
  assert.equal(nodes(card, '.up-w-strata-band').length, 2);
  assert.equal(card.querySelector('.up-w-models').textContent, table);
});

test('Pi OpenRouter legacy costs stay outside key totals and remain a read-only summary after the last key disappears', async t => {
  const payload = keyedOpenRouterPayload();
  const { card, env } = await openRouterCard(t, payload);
  function checkSummary(value) {
    const section = card.querySelector('.up-w-legacy');
    assert.equal(section.tagName, 'section');
    assert.equal(section.getAttribute('aria-label'), 'Unattributed OpenRouter costs (legacy records)');
    assert.equal(section.querySelector('b').textContent, section.getAttribute('aria-label'));
    assert.equal(section.querySelector('strong').textContent, value);
    assert.equal(section.getAttribute('data-or-key'), null);
    assert.equal(section.querySelector('button'), null);
    assert.equal(section.querySelector('a'), null);
    assert.ok(!section.events.click && !section.events.keydown);
    return section;
  }
  checkSummary('$2.00 · 1K tok');
  assert.equal(modelRow(card, 'old/model'), undefined);
  assert.equal(card.querySelector('.up-w-delta').textContent, '−$4.50 / 7d');
  activateButton(card.querySelector('.up-w-key'), 'Enter');
  env.set({ entries: [], openRouterSlots: [], openRouterUnattributed: payload.openRouterUnattributed });
  env.doc.events.visibilitychange();
  await flush();
  assert.equal(env.doc.activeElement, checkSummary('$2.00 · 1K tok'));
  for (const cls of ['.up-w-key-list', '.up-w-kpi', '.up-w-chart', '.up-w-models', '.up-w-foot']) {
    assert.equal(card.querySelector(cls), null, cls);
  }
  assert.equal(env.button.querySelector('.usage-harness'), null);

  // Legacy-only summaries can omit the key collection. Explicit lifetime
  // zero must still win over a nonzero overlapping history projection.
  const { entries, werkHistory, openRouterUnattributed } = payload;
  env.set({ entries, werkHistory, openRouterUnattributed: {
    usage: { totalCostUsd: 0, totalInputTokens: 500 }, history: openRouterUnattributed.history
  } });
  env.doc.events.visibilitychange();
  await flush();
  checkSummary('$0.00 · 500 tok');
  assert.equal(card.querySelector('.up-w-bal'), null);
  assert.equal(env.button.querySelector('.usage-harness'), null);

  env.set({ entries, werkHistory });
  env.doc.events.visibilitychange();
  await flush();
  assert.equal(card.querySelector('.up-w-legacy'), null);
  assert.equal(card.querySelector('.up-w-key-list'), null);
  assert.equal(card.querySelector('.up-w-bal').textContent, '$38.40');
  assert.deepEqual(values(card.querySelector('tfoot')), ['$10.00', '10K', '10', '100.0%']);
});

function openRouterResetPayload(now, patch) {
  const payload = openRouterPayload(now);
  const entry = payload.entries.find(row => row.harness === 'openrouter');
  if (patch) {
    if (Object.hasOwn(patch, 'limitReset')) entry.openrouter.limitReset = patch.limitReset;
    if (Object.hasOwn(patch, 'resetsAt')) entry.openrouter.resetsAt = patch.resetsAt;
  }
  return payload;
}

const resetStamp = (iso, locale = 'en') => new Date(iso).toLocaleString(locale);

test('OpenRouter KPI reset metadata repaints reset-only updates and removals on an existing KPI', async t => {
  const now = Date.UTC(2026, 10, 29, 12);
  const iso1 = '2026-12-21T06:30:00.000Z';
  const iso2 = '2026-12-22T07:45:00.000Z';
  const { card, env } = await openRouterCard(t, openRouterResetPayload(now, { limitReset: 'weekly', resetsAt: iso1 }));
  const resetPill = () => card.querySelector('.up-w-reset');
  const refresh = async patch => {
    env.set(openRouterResetPayload(now, patch));
    env.doc.events.visibilitychange();
    await flush();
  };
  assert.ok(resetPill());
  assert.ok(hasClass(resetPill(), 'up-pill'));
  assert.equal(resetPill().textContent, 'Weekly · Resets ' + resetStamp(iso1));
  const firstKpi = card.querySelector('.up-w-kpi');

  // Identical payload keeps the existing KPI; reset-only changes must repaint it.
  await refresh({ limitReset: 'weekly', resetsAt: iso1 });
  assert.equal(card.querySelector('.up-w-kpi'), firstKpi);
  await refresh({ limitReset: 'daily', resetsAt: iso1 });
  assert.notEqual(card.querySelector('.up-w-kpi'), firstKpi);
  assert.equal(resetPill().textContent, 'Daily · Resets ' + resetStamp(iso1));
  await refresh({ limitReset: 'daily', resetsAt: iso2 });
  assert.equal(resetPill().textContent, 'Daily · Resets ' + resetStamp(iso2));

  // Removing one field leaves the other; removing both drops the reset pill.
  await refresh({ limitReset: 'monthly' });
  assert.equal(resetPill().textContent, 'Monthly');
  await refresh({ resetsAt: iso1 });
  assert.equal(resetPill().textContent, 'Resets ' + resetStamp(iso1));
  await refresh({});
  assert.equal(resetPill(), null);
  assert.ok(card.querySelector('.up-w-kpi').textContent.includes('Key limit $50.00 left'));
});

test('OpenRouter reset metadata localizes across all eleven locales with fallback parity', async t => {
  const now = Date.UTC(2026, 10, 29, 12);
  const iso = '2026-12-21T06:30:00.000Z';
  const locales = fs.readdirSync(path.join(__dirname, '../wsi18n/tables'))
    .filter(file => file.endsWith('.json')).map(file => file.replace('.json', ''));
  assert.equal(locales.length, 11);
  for (const loc of locales) {
    const table = JSON.parse(fs.readFileSync(path.join(__dirname, '../wsi18n/tables', loc + '.json'), 'utf8'));
    const tr = (key, ...args) => table['js.usage.' + key]
      .replace(/\{(\d+)\}/g, (match, i) => i < args.length ? String(args[i]) : match);
    const stamp = resetStamp(iso, loc);
    const localized = tr('werk_reset_weekly') + ' · ' + tr('tm_resets_at', stamp);

    const normalized = await openRouterCard(t, openRouterResetPayload(now, { limitReset: ' WEEkly ', resetsAt: iso }), loc);
    assert.equal(normalized.card.querySelector('.up-w-reset').textContent, localized, loc);
    assert.doesNotMatch(normalized.card.querySelector('.up-w-kpi').textContent, /js\.usage\./, loc);

    const unknown = await openRouterCard(t, openRouterResetPayload(now, { limitReset: '  every-3-hours  ', resetsAt: iso }), loc);
    assert.equal(unknown.card.querySelector('.up-w-reset').textContent,
      'every-3-hours · ' + tr('tm_resets_at', stamp), loc + ' unknown');

    // Empty locale lookup falls back to the trimmed provider cadence in every locale.
    const fallback = await openRouterCardWith(t, openRouterResetPayload(now, { limitReset: ' Weekly ', resetsAt: iso }), loc, env => {
      const original = env.window.wsT;
      env.window.wsT = function (key, ...args) {
        if (key === 'js.usage.werk_reset_weekly') return '';
        return original.call(this, key, ...args);
      };
    });
    assert.equal(fallback.card.querySelector('.up-w-reset').textContent,
      'Weekly · ' + tr('tm_resets_at', stamp), loc + ' fallback');
    assert.doesNotMatch(fallback.card.querySelector('.up-w-kpi').textContent, /js\.usage\./, loc + ' fallback');
  }
});

test('OpenRouter reset metadata ignores unnormalized shapes and safely omits invalid or untrusted values', async t => {
  const now = Date.UTC(2026, 10, 29, 12);
  const iso = '2026-12-21T06:30:00.000Z';
  const stamp = resetStamp(iso);

  // JS consumes only normalized camelCase rail fields; raw upstream names and old payloads stay unchanged.
  for (const raw of [
    { limit_reset: 'weekly', resets_at: iso },
    { effective_budget: { reset_interval: 'weekly', resets_at: iso } },
    null
  ]) {
    const payload = openRouterResetPayload(now);
    if (raw) Object.assign(payload.entries.find(row => row.harness === 'openrouter').openrouter, raw);
    const { card } = await openRouterCard(t, payload);
    assert.equal(card.querySelector('.up-w-reset'), null, JSON.stringify(raw));
    assert.equal(card.querySelector('.up-w-bal').textContent, '$38.40');
    assert.ok(card.querySelector('.up-w-kpi').textContent.includes('Key limit $50.00 left'));
  }

  const { card, env } = await openRouterCard(t, openRouterResetPayload(now, { limitReset: null, resetsAt: null }));
  const resetText = async patch => {
    env.set(openRouterResetPayload(now, patch));
    env.doc.events.visibilitychange();
    await flush();
    const pill = card.querySelector('.up-w-reset');
    return pill ? pill.textContent : null;
  };
  assert.equal(await resetText({ limitReset: null, resetsAt: null }), null);
  assert.equal(await resetText({ limitReset: 123, resetsAt: 456 }), null);
  assert.equal(await resetText({ limitReset: '   ', resetsAt: '   ' }), null);
  assert.equal(await resetText({ limitReset: 'weekly', resetsAt: 'not-a-date' }), 'Weekly');
  assert.equal(await resetText({ limitReset: 'weekly', resetsAt: '2026-13-40T99:99:99Z' }), 'Weekly');
  assert.equal(await resetText({ limitReset: 'weekly', resetsAt: { at: iso } }), 'Weekly');
  assert.equal(await resetText({ limitReset: 7, resetsAt: iso }), 'Resets ' + stamp);
  assert.equal(await resetText({ limitReset: '  hourly  ', resetsAt: iso }), 'hourly · Resets ' + stamp);
  assert.equal(await resetText({ limitReset: 'DAILY', resetsAt: ' ' + iso + ' ' }), 'Daily · Resets ' + stamp);

  const untrusted = '<img src=x onerror="window.__pwn=1">';
  assert.equal(await resetText({ limitReset: untrusted, resetsAt: iso }), untrusted + ' · Resets ' + stamp);
  const pill = card.querySelector('.up-w-reset');
  assert.equal(pill.children.length, 0);
  assert.equal(nodes(card, 'img').length, 0);
  assert.equal(env.window.__pwn, undefined);
  assert.equal(await resetText({ limitReset: 'weekly', resetsAt: iso }), 'Weekly · Resets ' + stamp);

  // Keyed rail slots carry the same normalized camelCase fields per slot.
  const keyed = keyedOpenRouterPayload();
  keyed.openRouterSlots[0].entry.openrouter.limitReset = 'weekly';
  keyed.openRouterSlots[0].entry.openrouter.resetsAt = iso;
  keyed.openRouterSlots[1].entry.openrouter.limit_reset = 'monthly';
  keyed.openRouterSlots[1].entry.openrouter.resets_at = iso;
  const keyedView = await openRouterCard(t, keyed);
  assert.equal(keyedView.card.querySelector('.up-w-reset').textContent, 'Weekly · Resets ' + stamp);
  const keys = nodes(keyedView.card.querySelector('.up-w-key-list'), 'button');
  assert.equal(keys.length, 2);
  activateButton(keys[1], ' ');
  assert.equal(keyedView.card.querySelector('.up-w-reset'), null);
});
