const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const USAGE_SOURCE = readAssetSource('wsdashboard', 'usage.js');

function makeEnv({ now = Date.UTC(2026, 10, 30, 12, 0), locale = 'en', innerWidth = 1440, withPerfHooks = false } = {}) {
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
      this.clientWidth = 620;
      this.clientHeight = 240;
      this.offsetWidth = 176;
      this.offsetHeight = 104;
    }
    set textContent(value) { this._text = value; this.children = []; }
    get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
    appendChild(child) { child.parentNode = this; this.children.push(child); return child; }
    setAttribute(key, value) { this.attributes[key] = String(value); if (key === 'class') this.className = String(value); }
    getAttribute(key) { return Object.prototype.hasOwnProperty.call(this.attributes, key) ? this.attributes[key] : null; }
    addEventListener(key, fn) { (this.events[key] ||= []).push(fn); }
    emit(key, ev = { stopPropagation() {} }) { (this.events[key] || []).forEach(fn => fn(ev)); }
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
  const observers = [], rafQueue = [], timers = [];
  const draws = { charts: 0, legend: 0 };
  let rafSeq = 0;
  const window = {
    innerWidth,
    addEventListener() {},
    setInterval() {},
    setTimeout(fn, ms) { timers.push({ fn, ms, live: true }); return timers.length; },
    clearTimeout(id) { if (timers[id - 1]) timers[id - 1].live = false; },
    fetch() {
      return Promise.resolve({ ok: true, json: () => Promise.resolve(payload) });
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
  window.wsI18n = { lang: locale, t: JSON.parse(fs.readFileSync(path.join(__dirname, '../wsi18n/tables', locale + '.json'), 'utf8')) };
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
    window, doc, top, button, observers, rafQueue, draws,
    flushResize() { timers.filter(t => t.live && t.ms === 60).forEach(t => { t.live = false; t.fn(); }); },
    set(v) { payload = v; },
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

const { roster, total, quotaFixture, tokenFixture } = require('./testdata/usage-token-fixture.cjs');
const now = Date.UTC(2026, 10, 30, 12);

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
function selected(pop) {
  return modeButtons(pop).filter(b => b.getAttribute('aria-selected') === 'true' && !b.parentNode.hidden)
    .map(b => b.getAttribute('data-v'));
}
function hidden(pop, cls) { return pop.el.querySelector(cls).hidden; }

test('three exclusive header choices and rolling matrix values', async () => {
  const env = makeEnv({ now });
  const payload = tokenFixture(now);
  const pop = await open(env, quotaFixture(now).slice(0, 1), payload);
  assert.deepEqual(modeButtons(pop).map(b => b.getAttribute('data-v')), ['progress', 'timeline', 'matrix']);
  assert.equal(nodes(pop.el.querySelector('.up-axis-seg'), '.up-as-opt').length, 2);
  assert.equal(nodes(pop.el.querySelector('.up-token-seg'), '.up-as-opt').length, 1);
  assert.equal(pop.el.querySelector('.up-tm'), null);
  assert.equal(pop.el.querySelector('.up-token-view').children.length, 0);

  modeButton(pop, 'matrix').emit('click');
  assert.deepEqual(selected(pop), ['matrix']);
  assert.ok(hidden(pop, '.up-body-grid') && hidden(pop, '.up-col1') && hidden(pop, '.up-col2'));
  const row = nodes(pop.el, '.up-tv-a-row')[0];
  assert.deepEqual(nodes(pop.el, '.up-tv-a-row').map(el => el.getAttribute('data-harness')), roster);
  assert.deepEqual(nodes(row, '.up-tv-a-num').map(el => el.title),
    ['3h', '24h', '7d', '35d'].map(range => total(payload.harnesses.claude.rolling[range].totals).toLocaleString('en')));
  const kpis = nodes(pop.el, '.up-tv-kpi-value');
  const grand = range => roster.reduce((sum, id) => sum + total(payload.harnesses[id].rolling[range].totals), 0);
  assert.equal(kpis.length, 4);
  assert.equal(kpis[0].title, grand('35d').toLocaleString('en'));
  assert.equal(kpis[2].title, grand('3h').toLocaleString('en'));
  assert.equal(nodes(pop.el, '.up-tv-a-models').length, 0);
  row.emit('click');
  assert.equal(nodes(pop.el, '.up-tv-a-models').length, 1);
  assert.equal(nodes(pop.el, '.up-tv-a-bar').length, 5);
  nodes(pop.el, '.up-tv-a-row').at(-1).emit('click');
  assert.match(pop.el.textContent, /No token usage in selected harness/);
  for (const name of ['timeline', 'progress']) {
    modeButton(pop, name).emit('click');
    assert.deepEqual(selected(pop), [name]);
    assert.equal(hidden(pop, '.up-body-grid'), false);
    assert.equal(pop.el.querySelector('.up-token-view').children.length, 0);
    assert.equal(pop.el.querySelector('.up-tm'), null);
  }
});

test('token group visibility and return to the preceding group tab across layouts', async () => {
  const base = quotaFixture(now);
  const token = tokenFixture(now);
  for (const [viewport, entries, quotaLayout, initial] of [
    [1440, base, 'wide', true],
    [1100, base, 'tabbed', true],
    [1100, [base[0]], 'single', true],
    [1100, [base[1]], 'werk-only', false],
    [1100, [], 'token', false]
  ]) {
    const pop = await open(makeEnv({ now, innerWidth: viewport }), entries, token);
    assert.equal(pop.el.getAttribute('data-layout'), quotaLayout);
    assert.equal(hidden(pop, '.up-axis-seg'), !initial);
    assert.equal(hidden(pop, '.up-token-seg'), false);
    if (quotaLayout === 'tabbed') {
      nodes(pop.el, '.up-gtab')[1].emit('click');
      assert.equal(hidden(pop, '.up-axis-seg'), true);
      assert.deepEqual(selected(pop), []);
    }
    modeButton(pop, 'matrix').emit('click');
    assert.deepEqual(selected(pop), ['matrix']);
    assert.equal(hidden(pop, '.up-gtabs'), true);
    assert.equal(hidden(pop, '.up-axis-seg'), !entries.length);
    if (entries.length) {
      modeButton(pop, 'timeline').emit('click');
      assert.equal(pop.el.getAttribute('data-layout'), quotaLayout);
      assert.equal(hidden(pop, '.up-axis-seg'), quotaLayout === 'werk-only' || quotaLayout === 'tabbed');
      if (quotaLayout === 'tabbed') {
        assert.equal(hidden(pop, '.up-col2'), false);
        assert.equal(hidden(pop, '.up-col1'), true);
        assert.deepEqual(selected(pop), []);
      }
    }
  }
  const pop = await open(makeEnv({ now }), [], undefined);
  assert.equal(pop.el.getAttribute('data-layout'), 'empty');
  assert.ok(hidden(pop, '.up-axis-seg') && hidden(pop, '.up-token-seg'));
});

test('token refresh and resize skip quota draws; absent data restores the stored mode', async () => {
  const env = makeEnv({ now, withPerfHooks: true });
  const entries = [quotaFixture(now)[0]];
  const tokenMatrix = tokenFixture(now);
  const pop = await open(env, entries, tokenMatrix);
  env.fireResize(680);
  pop.el.querySelector('.up-legend-btn').emit('click');
  assert.equal(env.draws.legend, 1);
  modeButton(pop, 'matrix').emit('click');
  assert.equal(pop.el.querySelector('.up-legend-btn').getAttribute('aria-expanded'), 'false');
  assert.ok(hidden(pop, '.up-legend-btn') && hidden(pop, '.up-legend'));
  const before = { ...env.draws };
  const refresh = async data => {
    env.set(data);
    pop.el.querySelector('.up-refresh-btn').emit('click');
    await flush();
  };
  env.fireResize(1080);
  env.fireResize(720);
  env.flushResize();
  await refresh({ entries });
  assert.equal(pop.el.querySelector('.up-tv-empty').textContent, 'No token usage recorded yet');
  assert.deepEqual(selected(pop), ['matrix']);
  await refresh({ entries: [] });
  assert.equal(pop.el.getAttribute('data-layout'), 'empty');
  assert.deepEqual(selected(pop), []);
  await refresh({ entries, tokenMatrix });
  assert.deepEqual(selected(pop), ['matrix']);
  assert.deepEqual(env.draws, before);
  pop.close();
  pop.el.hidden = true;
  await refresh({ entries, tokenMatrix });
  assert.equal(pop.el.querySelector('.up-token-view').children.length, 0);
  pop.open();
  assert.equal(pop.el.querySelector('.up-token-view').children.length, 0);
  pop.el.hidden = false;
  pop.focus();
  assert.equal(nodes(pop.el, '.up-tv-a-kpi').length, 4);
});
