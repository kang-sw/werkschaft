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

module.exports = { makeEnv, flush, nodes, hasClass, richWerkPayload };
