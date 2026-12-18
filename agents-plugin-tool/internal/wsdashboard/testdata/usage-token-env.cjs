const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { pricedHistory } = require('./usage-token-fixture.cjs');
const { readAssetSource } = require('./asset-source.cjs');

const USAGE_SOURCE = readAssetSource('wsdashboard', 'usage.js');

// Match wsi18n's table and supplemental merge, including duplicate rejection.
function usageTable(locale) {
  const root = path.join(__dirname, '../../wsi18n');
  const table = require(path.join(root, 'tables', locale + '.json'));
  const merged = { ...table };
  const dir = path.join(root, 'supplemental');
  for (const file of fs.readdirSync(dir).sort()) {
    if (!file.endsWith('.json')) continue;
    for (const [key, value] of Object.entries(require(path.join(dir, file))[locale] || {})) {
      assert.ok(!Object.hasOwn(merged, key), 'duplicate i18n key: ' + key);
      merged[key] = value;
    }
  }
  return merged;
}

function makeEnv({ now = Date.UTC(2026, 10, 30, 12, 0), locale = 'en', innerWidth = 1440, withPerfHooks = false } = {}) {
  const ops = { created: 0, texts: 0, moves: 0, removed: 0, layouts: 0 };
  class Element {
    constructor(tag) {
      ops.created++;
      this.tagName = tag;
      this.children = [];
      this.parentNode = null;
      this.style = { setProperty(k, v) { this[k] = v; } };
      this.attributes = {};
      this.events = {};
      this._text = '';
      this.className = '';
      this.hidden = false;
      this.clientWidth = 620;
      this.clientHeight = 240;
      this.offsetWidth = 176;
      this.offsetHeight = 104;
    }
    set textContent(value) { ops.texts++; this._text = value; this.children.forEach(child => { child.parentNode = null; }); this.children = []; }
    get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
    appendChild(child) { if (child.parentNode) child.parentNode.removeChild(child); child.parentNode = this; this.children.push(child); return child; }
    removeChild(child) { ops.removed++; this.children.splice(this.children.indexOf(child), 1); child.parentNode = null; return child; }
    insertBefore(child, before) {
      ops.moves++;
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.children.splice(this.children.includes(before) ? this.children.indexOf(before) : this.children.length, 0, child);
      return child;
    }
    get firstChild() { return this.children[0] || null; }
    get classList() {
      const el = this;
      const names = () => (el.className || '').split(/\s+/).filter(Boolean);
      return {
        contains: name => names().includes(name),
        toggle(name, force) {
          const has = names().includes(name);
          const want = force === undefined ? !has : !!force;
          if (want !== has) el.className = want ? names().concat(name).join(' ') : names().filter(n => n !== name).join(' ');
          return want;
        }
      };
    }
    removeAttribute(name) { delete this.attributes[name]; }
    setAttribute(key, value) { this.attributes[key] = String(value); if (key === 'class') this.className = String(value); }
    getAttribute(key) { return Object.prototype.hasOwnProperty.call(this.attributes, key) ? this.attributes[key] : null; }
    addEventListener(key, fn) { (this.events[key] ||= []).push(fn); }
    emit(key, ev = { stopPropagation() {} }) { (this.events[key] || []).forEach(fn => fn(ev)); }
    focus() { this.focused = true; doc.activeElement = this; }
    scrollIntoView(options) { this.scrolled = options; }
    showModal() { this.open = true; }
    close() { this.open = false; }
    getBoundingClientRect() { ops.layouts++; return { left: 0, top: 0, width: this.clientWidth, height: this.clientHeight }; }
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
  const intervals = [], observers = [], rafQueue = [], timers = [];
  const draws = { charts: 0, legend: 0 };
  let rafSeq = 0;
  const window = {
    innerWidth,
    addEventListener() {},
    AbortController,
    setInterval(fn) { intervals.push(fn); return intervals.length; },
    setTimeout(fn, ms) { timers.push({ fn, ms, live: true }); return timers.length; },
    clearTimeout(id) { if (timers[id - 1]) timers[id - 1].live = false; },
    fetch(url) {
      const body = url === '/rail/usage/heatmap' ? pricedHistory(payload.tokenMatrix) : payload;
      return Promise.resolve({ ok: true, json: () => Promise.resolve(body) });
    }
  };
  if (withPerfHooks) {
    window.ResizeObserver = class ResizeObserver {
      constructor(cb) { this.cb = cb; observers.push(this); }
      observe(target) { this.target = target; }
    };
    window.requestAnimationFrame = fn => {
      const id = ++rafSeq;
      rafQueue.push({ id, fn, cancelled: false });
      return id;
    };
    window.cancelAnimationFrame = id => {
      const rec = rafQueue.find(r => r.id === id);
      if (rec) rec.cancelled = true;
    };
  }
  window.wsI18n = { lang: locale, t: usageTable(locale) };
  window.wsT = function (key, ...args) {
    assert.ok(Object.hasOwn(window.wsI18n.t, key), 'missing i18n key: ' + key);
    return window.wsI18n.t[key].replace(/\{(\d+)\}/g, (match, i) => i < args.length ? String(args[i]) : match);
  };
  class Clock extends Date { static now() { return now; } }
  const instrumented = USAGE_SOURCE
    .replace('function drawCharts(now) {', 'function drawCharts(now) { draws.charts++;')
    .replace('function renderLegend() {', 'function renderLegend() { draws.legend++;');
  vm.runInNewContext(instrumented, { window, Date: Clock, draws });
  return {
    window, doc, top, button, observers, rafQueue, draws, ops,
    poll() { intervals.forEach(fn => fn()); },
    flushResize() { timers.filter(t => t.live && t.ms === 60).forEach(t => { t.live = false; t.fn(); }); },
    set(v) { payload = v; },
    setNow(value) { now = value; },
    fireResize(w) { observers.forEach(o => { if (o.target) o.target.clientWidth = w; o.cb([]); }); },
    flushRaf() { while (rafQueue.length) { const r = rafQueue.shift(); if (!r.cancelled) r.fn(); } }
  };
}

const flush = () => new Promise(resolve => setImmediate(resolve));
function nodes(root, tagOrClass) {
  return root.children.flatMap(child => [
    ...(tagOrClass.startsWith('.') ? (child.className || '').split(/\s+/).includes(tagOrClass.slice(1)) : child.tagName === tagOrClass) ? [child] : [],
    ...nodes(child, tagOrClass)
  ]);
}

async function open(env, entries, tokenMatrix) {
  env.set({ entries, tokenMatrix });
  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  pop.open();
  pop.el.hidden = false;
  pop.focus();
  await flush();
  return pop;
}

function modeButtons(pop) { return nodes(pop.el, '.up-as-opt'); }
function modeButton(pop, name) { return modeButtons(pop).find(b => b.getAttribute('data-v') === name); }

module.exports = { makeEnv, flush, nodes, open, modeButtons, modeButton };
