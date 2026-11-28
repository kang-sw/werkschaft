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
  let accountPayload = null;
  const timers = [], winEvents = {};
  const window = {
    innerWidth,
    addEventListener(key, fn) { (winEvents[key] ||= []).push(fn); },
    emit(key, ev) { (winEvents[key] || []).forEach(fn => fn(ev)); },
    setInterval() {},
    setTimeout(fn, ms) { const rec = { fn, ms, live: true }; timers.push(rec); return timers.length; },
    clearTimeout(id) { if (timers[id - 1]) timers[id - 1].live = false; },
    fetch(url) {
      if (url === '/api/account/status') {
        if (!accountPayload) return Promise.resolve({ ok: false, json: () => Promise.resolve(null) });
        return Promise.resolve({ ok: true, json: () => Promise.resolve(accountPayload) });
      }
      return Promise.resolve({ ok: true, json: () => Promise.resolve(payload) });
    }
  };
  window.wsI18n = { lang: locale, t: JSON.parse(fs.readFileSync(path.join(__dirname, '../wsi18n/tables', locale + '.json'), 'utf8')) };
  window.wsT = function (key, ...args) {
    assert.ok(Object.hasOwn(window.wsI18n.t, key), 'missing i18n key: ' + key);
    return window.wsI18n.t[key].replace(/\{(\d+)\}/g, (match, i) => i < args.length ? String(args[i]) : match);
  };
  class Clock extends Date { static now() { return now; } }
  vm.runInNewContext(USAGE_SOURCE, { window, Date: Clock });
  return {
    window, doc, top, button, timers,
    set(v) { payload = v; },
    setAccount(v) { accountPayload = v; },
    setWidth(w) { window.innerWidth = w; doc.documentElement.clientWidth = w; }
  };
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
  assert.equal(pop.el.querySelector('.up-gtabs').hidden, true);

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

test('Option (a): folded .up-w-bstrip inside .up-w-top, compact SVG/donut sizes, and wide-mode stretch CSS', async () => {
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

  // CSS assertions: wide-mode bidirectional stretch & scoped flex isolation.
  const css = fs.readFileSync(path.join(__dirname, 'assets/usage.css'), 'utf8');
  assert.match(css, /\.usage-pop\[data-layout="wide"\]\s+\.up-body-grid\s*\{[^}]*align-items:\s*stretch;/);
  assert.doesNotMatch(css, /\.usage-pop\[data-layout="wide"\]\s+\.up-body-grid\s*\{[^}]*align-items:\s*start;/);
  assert.match(css, /\.usage-pop\[data-layout="wide"\]\s+\.up-grp1\s*>\s*\.up-rows\s*\{[^}]*flex:\s*1 1 auto;/);
  assert.match(css, /\.usage-pop\[data-layout="wide"\]\s+\.up-sess\s*\{[^}]*margin-top:\s*auto;/);
  assert.match(css, /\.usage-pop\[data-layout="wide"\]\s+\.up-w-bgrid\s*\{[^}]*flex:\s*1 1 auto;[^}]*align-items:\s*stretch;/);
  assert.match(css, /\.usage-pop\[data-layout="wide"\]\s+\.up-w-foot\s*\{[^}]*margin-top:\s*auto;/);
  assert.match(css, /\.up-w-bstrip\s*\{[^}]*border-top:\s*1px solid/);
});
