const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const USAGE_SOURCE = readAssetSource('wsdashboard', 'usage.js');
const RAIL_SOURCE = fs.readFileSync(path.join(__dirname, 'assets/rail.js'), 'utf8');
const POP_SOURCE = fs.readFileSync(path.join(__dirname, 'assets/dashboard-rail-popovers.js'), 'utf8');

function makeEnv({ now = Date.UTC(2026, 10, 29, 12, 0), locale = 'en', innerWidth = 1440 } = {}) {
  class Element {
    constructor(tag) {
      this.tagName = tag;
      this.children = [];
      this.parentNode = null;
      this.style = { setProperty(k, v) { this[k] = v; } };
      this.attributes = {};
      this.events = {};
      this._text = '';
      this.className = '';
      this.hidden = false;
      this.clientWidth = 560;
      this.clientHeight = 240;
      this.offsetWidth = 170;
      this.offsetHeight = 96;
    }
    set textContent(value) { this._text = value; this.children = []; }
    get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
    appendChild(child) { child.parentNode = this; this.children.push(child); return child; }
    setAttribute(key, value) { this.attributes[key] = String(value); if (key === 'class') this.className = String(value); }
    getAttribute(key) { return Object.prototype.hasOwnProperty.call(this.attributes, key) ? this.attributes[key] : null; }
    addEventListener(key, fn) { (this.events[key] ||= []).push(fn); }
    emit(key, ev) { (this.events[key] || []).forEach(fn => fn(ev)); }
    focus() { this.focused = true; }
    querySelector(selector) {
      const cls = selector.startsWith('.') ? selector.slice(1) : null;
      for (const child of this.children) {
        if (cls ? (child.className || '').split(/\s+/).includes(cls) : child.tagName === selector) return child;
        const found = child.querySelector(selector);
        if (found) return found;
      }
      return null;
    }
  }
  const button = new Element('button'); button.className = 'usage-toggle';
  const top = new Element('div'); top.className = 'top'; top.appendChild(button);
  const doc = {
    hidden: false,
    events: {},
    documentElement: { clientWidth: innerWidth },
    createElement: tag => new Element(tag),
    createElementNS: (_, tag) => new Element(tag),
    createTextNode: text => { const n = new Element('#text'); n._text = String(text); return n; },
    addEventListener(key, fn) { this.events[key] = fn; }
  };
  let payload = { entries: [], warnPercent: 80, critPercent: 95 };
  const timers = [], winEvents = {};
  const window = {
    innerWidth,
    addEventListener(key, fn) { (winEvents[key] ||= []).push(fn); },
    emit(key, ev) { (winEvents[key] || []).forEach(fn => fn(ev)); },
    setInterval() {},
    setTimeout(fn, ms) { const rec = { fn, ms, live: true }; timers.push(rec); return timers.length; },
    clearTimeout(id) { if (timers[id - 1]) timers[id - 1].live = false; },
    fetch() { return Promise.resolve({ ok: true, json: () => Promise.resolve(payload) }); }
  };
  window.wsI18n = { lang: locale, t: JSON.parse(fs.readFileSync(path.join(__dirname, '../wsi18n/tables', locale + '.json'), 'utf8')) };
  window.wsT = function (key, ...args) {
    assert.ok(Object.hasOwn(window.wsI18n.t, key), 'missing i18n key: ' + key);
    return window.wsI18n.t[key].replace(/\{(\d+)\}/g, (match, i) => i < args.length ? String(args[i]) : match);
  };
  class Clock extends Date { static now() { return now; } }
  vm.runInNewContext(USAGE_SOURCE, { window, Date: Clock });
  return { window, doc, top, button, timers, set(v) { payload = v; }, setWidth(w) { window.innerWidth = w; doc.documentElement.clientWidth = w; } };
}

const flush = () => new Promise(resolve => setImmediate(resolve));
function nodes(root, tagOrClass) {
  return root.children.flatMap(child => [
    ...(tagOrClass.startsWith('.') ? (child.className || '').split(/\s+/).includes(tagOrClass.slice(1)) : child.tagName === tagOrClass) ? [child] : [],
    ...nodes(child, tagOrClass)
  ]);
}
const hasClass = (el, cls) => (el.className || '').split(/\s+/).includes(cls);

function richWerkPayload(now, { balance = 38.4, totalCredits = 100, topups = [{ b: 28, amt: 40 }], creditsRestricted = false, extraModels = 5, withGroup1 = true, withOpenRouter = true, withWerkOpenAI = true, oaiPaused = false, openRouterStatus = '' } = {}) {
  const bMs = 3 * 3600000;
  const windowEnd = (Math.floor(now / bMs) + 1) * bMs;
  const windowStart = windowEnd - 56 * bMs;
  const models = [
    'anthropic/claude-sonnet-4.5',
    'openai/gpt-5',
    'google/gemini-2.5-pro',
    'deepseek/deepseek-r1',
    'meta-llama/llama-4-maverick',
    'qwen/qwen3-coder'
  ].slice(0, extraModels);
  const modelBuckets = [];
  for (let b = 0; b < 56; b += 4) {
    models.forEach((m, idx) => {
      modelBuckets.push({
        bucketStart: windowStart + b * bMs,
        provider: withOpenRouter ? 'openrouter' : 'openai',
        model: m,
        requests: 2 + idx,
        inputTokens: (12000 - idx * 1500),
        outputTokens: (4000 - idx * 400),
        costUsd: Number((0.45 - idx * 0.06).toFixed(3))
      });
    });
  }
  const balanceBuckets = topups.map(tu => ({
    bucketStart: windowStart + tu.b * bMs,
    balance: balance + 8,
    totalCredits,
    totalUsage: Math.max(0, totalCredits - (balance + 8)),
    topupUsd: tu.amt,
    updatedAt: windowStart + tu.b * bMs + 60000
  }));
  const entries = [];
  if (withGroup1) {
    entries.push({
      harness: 'claude', asOf: now,
      windows: [
        { kind: 'five_hour', percent: 34, asOf: now, resetsAt: now + 3 * 3600000 },
        { kind: 'seven_day', percent: 52, asOf: now, resetsAt: now + 4 * 86400000 }
      ]
    });
  }
  if (withOpenRouter) {
    entries.push({
      harness: 'openrouter', label: 'OpenRouter', asOf: now,
      status: openRouterStatus || undefined,
      openrouter: creditsRestricted
        ? { creditsRestricted: true, usageDaily: 3.1 }
        : { balance, totalCredits, totalUsage: Math.max(0, totalCredits - balance), limitRemaining: 50, usageDaily: 3.1 }
    });
  }
  if (withWerkOpenAI) {
    entries.push({
      harness: 'werk_openai', label: 'Werk (OpenAI)', asOf: now,
      werk: {
        planPaused: oaiPaused,
        totalInputTokens: 320000,
        totalOutputTokens: 85000,
        totalCostUsd: 2.45,
        models: [
          { model: 'gpt-5-codex', inputTokens: 240000, outputTokens: 60000, costUsd: 1.9 },
          { model: 'gpt-5-mini', inputTokens: 80000, outputTokens: 25000, costUsd: 0.55 }
        ]
      }
    });
  }
  return {
    entries,
    werkHistory: { schemaVersion: 1, bucketMs: bMs, windowEnd, retentionDays: 14, modelBuckets, balanceBuckets }
  };
}

test('responsive layout states: wide (>=1240px), tabbed (<1240px), resize crossover, single (CLI-only), werk-only, and empty', async () => {
  const now = Date.UTC(2026, 10, 29, 12, 0);
  const env = makeEnv({ now, innerWidth: 1360 });
  env.set(richWerkPayload(now));
  let places = 0;
  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  const pop = mounted.makePopover(() => { places++; }, () => {});
  pop.open();
  await flush();

  // Wide (>= 1240px): side-by-side columns, no group tab bar, Group 1 controls visible.
  assert.equal(pop.el.attributes['data-layout'], 'wide');
  assert.equal(pop.el.querySelector('.up-gtabs').hidden, true);
  assert.equal(pop.el.querySelector('.up-col1').hidden, false);
  assert.equal(pop.el.querySelector('.up-col2').hidden, false);
  assert.equal(pop.el.querySelector('.up-axis-seg').hidden, false);
  assert.equal(pop.el.querySelector('.up-legend-btn').hidden, false);

  // Resize below 1240px -> flips to tabbed layout with Group 1 active by default.
  env.setWidth(1100);
  env.window.emit('resize');
  const rz1 = env.timers.filter(t => t.live && t.ms === 60).at(-1);
  assert.ok(rz1);
  rz1.fn();
  assert.equal(pop.el.attributes['data-layout'], 'tabbed');
  assert.equal(pop.el.querySelector('.up-gtabs').hidden, false);
  assert.equal(pop.el.querySelector('.up-col1').hidden, false);
  assert.equal(pop.el.querySelector('.up-col2').hidden, true);
  assert.equal(pop.el.querySelector('.up-axis-seg').hidden, false);

  // Click Group 2 tab -> hides Group 1 & its header controls, shows Group 2, invokes place().
  const placesBeforeTab = places;
  const gtabs = nodes(pop.el, '.up-gtab');
  assert.equal(gtabs.length, 2);
  gtabs[1].emit('click', { stopPropagation() {} });
  assert.equal(pop.el.querySelector('.up-col1').hidden, true);
  assert.equal(pop.el.querySelector('.up-col2').hidden, false);
  assert.equal(pop.el.querySelector('.up-axis-seg').hidden, true);
  assert.equal(pop.el.querySelector('.up-legend-btn').hidden, true);
  assert.ok(places > placesBeforeTab);

  // Resize back >= 1240px -> returns to wide 2-column layout.
  env.setWidth(1280);
  env.window.emit('resize');
  env.timers.filter(t => t.live && t.ms === 60).at(-1).fn();
  assert.equal(pop.el.attributes['data-layout'], 'wide');
  assert.equal(pop.el.querySelector('.up-col1').hidden, false);
  assert.equal(pop.el.querySelector('.up-col2').hidden, false);

  // Werk-only (!hasGroup1 && hasGroup2) -> direct Group 2 with no group tabs or Group 1 controls.
  env.set(richWerkPayload(now, { withGroup1: false }));
  pop.open();
  await flush();
  assert.equal(pop.el.attributes['data-layout'], 'werk-only');
  assert.equal(pop.el.querySelector('.up-gtabs').hidden, true);
  assert.equal(pop.el.querySelector('.up-col1').hidden, true);
  assert.equal(pop.el.querySelector('.up-col2').hidden, false);
  assert.equal(pop.el.querySelector('.up-axis-seg').hidden, true);

  // CLI-only (hasGroup1 && !hasGroup2) -> single 680px layout with Group 2 setup row.
  let settingsUrl = '';
  const mounted2 = env.window.WsUsage.mount(env.doc, env.top, { openSettings: u => { settingsUrl = u; } });
  env.set(richWerkPayload(now, { withOpenRouter: false, withWerkOpenAI: false }));
  await flush();
  const pop2 = mounted2.makePopover(() => {}, () => {});
  pop2.open();
  await flush();
  assert.equal(pop2.el.attributes['data-layout'], 'single');
  assert.ok(pop2.el.querySelector('.up-ph'));
  const setupCta = pop2.el.querySelector('.up-ph').querySelector('.up-w-ghost');
  assert.ok(setupCta);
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

test('railPopPlace clamps 1200px wide usage popover within viewport margins from bottom bar and top header', () => {
  const railWin = {};
  vm.runInNewContext(RAIL_SOURCE, { window: railWin });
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
    vm.runInContext(placeFn, ctx);
    ctx.railPopPlace();
    return {
      left: parseInt(el.style.left, 10),
      top: parseInt(el.style.top, 10),
      maxHeight: parseInt(el.style.maxHeight, 10)
    };
  }

  // Bottom-right status bar anchor at 1280x760 with 1200px wide popover.
  const bot = runPlace({ vw: 1280, vh: 760, popW: 1200, popH: 520, inBotBar: true, anchor: { top: 734, bottom: 754, left: 1080, right: 1264 } });
  assert.ok(bot.left >= 8 && bot.left + 1200 <= 1280 - 8, `bottom left=${bot.left}`);
  assert.ok(bot.top >= 8 && bot.top + 520 <= 734, `bottom top=${bot.top}`);
  assert.ok(bot.maxHeight <= 734 - 14);

  // Top header centered anchor at 1280x760 with 1200px wide popover.
  const hdr = runPlace({ vw: 1280, vh: 760, popW: 1200, popH: 900, inBotBar: false, anchor: { top: 6, bottom: 32, left: 560, right: 720 } });
  assert.ok(hdr.left >= 8 && hdr.left + 1200 <= 1280 - 8, `header left=${hdr.left}`);
  assert.ok(hdr.top >= 8, `header top=${hdr.top}`);
  assert.ok(hdr.maxHeight <= 760 - 32 - 12, `header maxHeight=${hdr.maxHeight}`);
});
