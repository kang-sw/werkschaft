const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const USAGE_SOURCE = readAssetSource('wsdashboard', 'usage.js');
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
    set textContent(value) { this._text = value; this.children.forEach(child => { child.parentNode = null; }); this.children = []; }
    get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
    appendChild(child) { if (child.parentNode) child.parentNode.removeChild(child); child.parentNode = this; this.children.push(child); return child; }
    get firstChild() { return this.children[0] || null; }
    removeAttribute(name) { delete this.attributes[name]; }
    removeChild(child) { const index = this.children.indexOf(child); if (index >= 0) this.children.splice(index, 1); child.parentNode = null; return child; }
    insertBefore(child, ref) {
      if (child === ref) return child;
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      const index = this.children.indexOf(ref);
      this.children.splice(index < 0 ? this.children.length : index, 0, child);
      return child;
    }
    setAttribute(key, value) { this.attributes[key] = String(value); if (key === 'class') this.className = String(value); }
    getAttribute(key) { return Object.prototype.hasOwnProperty.call(this.attributes, key) ? this.attributes[key] : null; }
    addEventListener(key, fn) { (this.events[key] ||= []).push(fn); }
    emit(key, ev) { (this.events[key] || []).forEach(fn => fn(ev)); }
    focus() { doc.activeElement = this; this.focused = true; }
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
  window.wsI18n = { lang: locale, t: JSON.parse(fs.readFileSync(path.join(__dirname, '../../wsi18n/tables', locale + '.json'), 'utf8')) };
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

// Seven models, ten requests, $10 and 10K tokens. The two shared slugs
// straddle the chart's top-four cutoff. Only the table shows every model.
const deepseek = 'deepseek/deepseek-v4.1-flash-1214';
function openRouterPayload(now) {
  const payload = richWerkPayload(now, { extraModels: 0, topups: [], withGroup1: false });
  const { windowEnd, bucketMs, modelBuckets } = payload.werkHistory;
  const bucket = ago => windowEnd - ago * bucketMs;
  const actual = (usd, tokens) => ({ provider_actual: { usd, tokens, events: 1 } });
  const catalog = (usd, tokens) => ({ pricing_catalog_estimate: { usd, tokens } });
  const pi = { harness: 'pi', requests: 2, inputTokens: 1500, cachedTokens: 500, outputTokens: 500, tokens: 2000,
    costUsd: 2.5, costSources: { ...actual(1.5, 1000), pi_estimate: { usd: 1, tokens: 1000, events: 1 } } };
  const werk = { harness: 'werk', requests: 1, inputTokens: 500, cacheWriteTokens: 200, outputTokens: 300,
    tokens: 1000, costUsd: 1, costSources: actual(1, 1000) };
  modelBuckets.push({
    provider: 'openrouter', bucketStart: bucket(52), model: deepseek, requests: 3, tokens: 3000,
    inputTokens: 2000, cachedTokens: 500, cacheWriteTokens: 200, outputTokens: 800, costUsd: 3.5,
    costSources: { ...pi.costSources, provider_actual: { usd: 2.5, tokens: 2000, events: 2 } },
    harnesses: [pi, werk]
  });
  function single(ago, model, harness, tokens, costUsd, costSources, extra = {}) {
    const usage = { requests: 1, inputTokens: tokens, outputTokens: 0, tokens, costSources, ...extra };
    // The bucket omits zero costUsd. The harness breakdown always sends it.
    modelBuckets.push({ provider: 'openrouter', bucketStart: bucket(ago), model, ...usage,
      ...(costUsd ? { costUsd } : {}), harnesses: [{ harness, costUsd, ...usage }] });
  }
  single(44, 'vendor-a/shared', 'pi', 1000, 2.5, actual(2.5, 1000));
  single(36, 'old/model', 'werk', 1000, 2, {}, { legacyCostUsd: 2, legacyTokens: 1000 });
  single(28, 'example/catalog', 'pi', 1000, 1, catalog(1, 1000));
  single(20, 'vendor-b/shared', 'werk', 500, 0.5, actual(0.5, 500));
  single(12, deepseek, 'werk', 1000, 0.5, catalog(0.5, 1000));
  single(4, 'example/free', 'werk', 500, 0, actual(0, 500));
  single(1, 'example/unknown', 'werk', 2000, 0, {}, { unpricedTokens: 2000 });
  modelBuckets.push({ bucketStart: bucket(1), provider: 'openai', model: 'gpt-5-codex',
    requests: 7, inputTokens: 240000, outputTokens: 60000, costUsd: 1.9 });
  return payload;
}

// Telemetry has its own normalized token dimensions and provider-qualified IDs.
function openRouterMatrix(now) {
  const hour = 3600000, endMs = (Math.floor(now / hour) + 1) * hour;
  const pricing = { source: 'models.dev', asOf: '2026-11-01', url: 'https://models.dev/api.json',
    openRouterSource: 'openrouter', openRouterAsOf: '2026-12-02', openRouterURL: 'https://openrouter.ai/api/v1/models' };
  const reported = { provider_actual: { usd: 1.5, tokens: 1000, events: 1 }, pi_estimate: { usd: 1, tokens: 2000, events: 1 } };
  const catalog = { pricing_catalog_estimate: { usd: 0.5, tokens: 5000 } };
  const common = { cacheRead: 0, cacheWrite: 0, unpricedTokens: 0, unmatchedModelRows: 0 };
  const models = [
    { ...common, model: 'openrouter/' + deepseek, input: 4000, output: 1000, turns: 1,
      pricedUSD: 0.5, pricedTokens: 5000, inputSource: 'openrouter', outputSource: 'models.dev', costSources: catalog },
    { ...common, model: 'openrouter/vendor-a/shared', input: 2000, output: 1000, turns: 2,
      pricedUSD: 2.5, pricedTokens: 3000, inputSource: 'openrouter', costSources: reported },
    { ...common, model: 'openrouter/example/unknown', input: 2000, output: 0, turns: 1,
      pricedUSD: 0, pricedTokens: 0, unpricedTokens: 2000, unmatchedModelRows: 1, costSources: {} }
  ];
  const totals = { ...common, input: 8000, output: 2000, turns: 4, pricedUSD: 3, pricedTokens: 8000,
    unpricedTokens: 2000, unmatchedModelRows: 1, costSources: { ...reported, ...catalog } };
  const rolling = { '7d': { startMs: endMs - 168 * hour, endMs, totals, models } };
  return { bucketMs: hour, hourlyStart: endMs - 840 * hour, hourlyCount: 840, pricing,
    harnesses: { 'pi-rpc': { harness: 'pi-rpc', rolling, hourly: [[839, 8000, 2000, 0, 0, 4]] } } };
}

module.exports = { makeEnv, flush, nodes, hasClass, richWerkPayload, openRouterPayload, openRouterMatrix, deepseek };
