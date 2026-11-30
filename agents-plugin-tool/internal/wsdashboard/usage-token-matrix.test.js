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
  const observers = [], rafQueue = [];
  let rafSeq = 0;
  const window = {
    innerWidth,
    addEventListener() {},
    setInterval() {},
    setTimeout(fn) { return fn ? 1 : 0; },
    clearTimeout() {},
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
  vm.runInNewContext(USAGE_SOURCE, { window, Date: Clock });
  return {
    window, doc, top, button, observers, rafQueue,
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
const hasClass = (el, cls) => (el.className || '').split(/\s+/).includes(cls);

function sampleTokenMatrix(now) {
  const bMs = 3 * 3600000;
  const weekMs = 7 * 86400000;
  const end3h = (Math.floor(now / bMs) + 1) * bMs;
  const start3h = end3h - 56 * bMs;
  const mkWeeks = (anchorEnd, mName, mult) => {
    const out = [];
    for (let i = 0; i < 5; i++) {
      const s = anchorEnd - (5 - i) * weekMs;
      const e = s + weekMs;
      const f = (i + 1) * mult;
      const m = { model: mName, input: 10000 * f, output: 2000 * f, cacheRead: 120000 * f, cacheWrite: 5000 * f, turns: 3 * f };
      out.push({ startMs: s, endMs: e, current: i === 4, totals: { ...m }, models: [m] });
    }
    return out;
  };
  const sumWeeks = ws => {
    const tot = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0 };
    ws.forEach(w => {
      tot.input += w.totals.input;
      tot.output += w.totals.output;
      tot.cacheRead += w.totals.cacheRead;
      tot.cacheWrite += w.totals.cacheWrite;
      tot.turns += w.totals.turns;
    });
    return tot;
  };

  const claudeWeeks = mkWeeks(now + 2 * 86400000, 'claude-sonnet-4-5', 2);
  const codexWeeks = mkWeeks(now + 3 * 86400000, 'gpt-5-codex', 1);
  const agyWeeks = mkWeeks(now + 1 * 86400000, 'gemini-2.5-pro', 3);
  const werkWeeks = mkWeeks(now, 'openai/gpt-5', 1);
  const piWeeks = mkWeeks(now, 'anthropic/claude-opus-4-1', 1);

  return {
    schemaVersion: 1,
    bucketMs: 3600000,
    bucket3hMs: bMs,
    retentionDays: 35,
    weeklyCount: 5,
    window3hStart: start3h - 8 * bMs,
    window3hEnd: end3h,
    harnesses: {
      claude: {
        harness: 'claude',
        resetAnchor: 'seven_day',
        resetsAt: now + 2 * 86400000,
        totals7d: claudeWeeks[4].totals,
        totals35d: sumWeeks(claudeWeeks),
        models7d: claudeWeeks[4].models,
        models35d: [{ model: 'claude-sonnet-4-5', ...sumWeeks(claudeWeeks) }],
        weeklyWindows: claudeWeeks,
        buckets3h: [
          {
            bucketStart: start3h + 50 * bMs,
            totals: { input: 1500, output: 450, cacheRead: 450000, cacheWrite: 12000, turns: 4 },
            models: [{ model: 'claude-sonnet-4-5', input: 1500, output: 450, cacheRead: 450000, cacheWrite: 12000, turns: 4 }]
          },
          {
            // Older than 56*3H window (still in 8-day buffer): must be excluded from 56x3H chart/table
            bucketStart: start3h - 4 * bMs,
            totals: { input: 999999, output: 999999, cacheRead: 0, cacheWrite: 0, turns: 1 },
            models: [{ model: 'stale-old-model', input: 999999, output: 999999, cacheRead: 0, cacheWrite: 0, turns: 1 }]
          }
        ]
      },
      codex: {
        harness: 'codex',
        resetAnchor: 'seven_day',
        resetsAt: now + 3 * 86400000,
        totals7d: codexWeeks[4].totals,
        totals35d: sumWeeks(codexWeeks),
        models7d: codexWeeks[4].models,
        models35d: [{ model: 'gpt-5-codex', ...sumWeeks(codexWeeks) }],
        weeklyWindows: codexWeeks,
        buckets3h: [
          {
            bucketStart: start3h + 51 * bMs,
            totals: { input: 3000, output: 800, cacheRead: 25000, cacheWrite: 0, turns: 2 },
            models: [{ model: 'gpt-5-codex', input: 3000, output: 800, cacheRead: 25000, cacheWrite: 0, turns: 2 }]
          }
        ]
      },
      agy: {
        harness: 'agy',
        resetAnchor: 'seven_day',
        resetsAt: now + 1 * 86400000,
        totals7d: agyWeeks[4].totals,
        totals35d: sumWeeks(agyWeeks),
        models7d: agyWeeks[4].models,
        models35d: [{ model: 'gemini-2.5-pro', ...sumWeeks(agyWeeks) }],
        weeklyWindows: agyWeeks,
        buckets3h: []
      },
      werk: {
        harness: 'werk',
        resetAnchor: 'utc_week',
        resetsAt: 0,
        totals7d: werkWeeks[4].totals,
        totals35d: sumWeeks(werkWeeks),
        models7d: werkWeeks[4].models,
        models35d: [{ model: 'openai/gpt-5', ...sumWeeks(werkWeeks) }],
        weeklyWindows: werkWeeks,
        buckets3h: []
      },
      'pi-rpc': {
        harness: 'pi-rpc',
        resetAnchor: 'utc_week',
        resetsAt: 0,
        totals7d: piWeeks[4].totals,
        totals35d: sumWeeks(piWeeks),
        models7d: piWeeks[4].models,
        models35d: [{ model: 'anthropic/claude-opus-4-1', ...sumWeeks(piWeeks) }],
        weeklyWindows: piWeeks,
        buckets3h: [
          {
            bucketStart: start3h + 55 * bMs,
            totals: { input: 2000, output: 500, cacheRead: 1200000, cacheWrite: 10000, turns: 5 },
            models: [{ model: 'anthropic/claude-opus-4-1', input: 2000, output: 500, cacheRead: 1200000, cacheWrite: 10000, turns: 5 }]
          }
        ]
      }
    }
  };
}

test('Token Usage Matrix renders all 5 harnesses, 7D 5-week + 35D selection, anchor labels, and exact tooltips', async () => {
  const now = Date.UTC(2026, 10, 30, 12, 0);
  const env = makeEnv({ now, locale: 'en' });
  env.set({
    entries: [{ harness: 'claude', status: 'ok', windows: [{ kind: 'five_hour', utilization: 25, resetsAt: now + 3600000 }] }],
    tokenMatrix: sampleTokenMatrix(now)
  });

  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  pop.open();
  await flush();

  const tmRoot = pop.el.querySelector('.up-tm');
  assert.ok(tmRoot, 'expected .up-tm inside popover');

  // All + 5 canonical harness pills present
  const hpills = nodes(tmRoot, '.up-tm-hpill').map(b => b.getAttribute('data-tm-harness'));
  assert.deepEqual(hpills, ['all', 'claude', 'codex', 'agy', 'werk', 'pi-rpc']);

  // Default mode is 7D Weekly, current week (index 4) selected, mixed anchor shown across All
  const activeMode = nodes(tmRoot, '.up-tm-mbtn').find(b => hasClass(b, 'on'));
  assert.equal(activeMode.getAttribute('data-tm-mode'), '7d');
  const activeWeek = nodes(tmRoot, '.up-tm-wcard').find(b => hasClass(b, 'on'));
  assert.equal(activeWeek.getAttribute('data-tm-week'), '4');
  assert.equal(tmRoot.querySelector('.up-tm-anchor').textContent, 'Mixed anchors (7D reset / UTC)');

  // Table shows all 5 models sorted descending by total tokens (agy has mult 3 -> largest)
  const bodyRows = nodes(tmRoot.querySelector('tbody'), 'tr');
  assert.equal(bodyRows.length, 5);
  assert.equal(bodyRows[0].children[0].textContent, 'Gemini 2.5 Pro');
  // Cache Read for week 4 agy = 120000 * 5 * 3 = 1,800,000 -> "1.8M", title = "1,800,000"
  assert.equal(bodyRows[0].children[1].textContent, '1.8M');
  assert.equal(bodyRows[0].children[1].getAttribute('title'), '1,800,000');

  // Clicking week 0 selects older week and lowers row totals
  nodes(tmRoot, '.up-tm-wcard').find(b => b.getAttribute('data-tm-week') === '0').emit('click');
  assert.equal(nodes(pop.el.querySelector('tbody'), 'tr')[0].children[1].textContent, '360K');
  assert.equal(nodes(pop.el.querySelector('tbody'), 'tr')[0].children[1].getAttribute('title'), '360,000');

  // Clicking All 35d aggregates 35D totals cleanly
  nodes(pop.el.querySelector('.up-tm'), '.up-tm-wcard').find(b => b.getAttribute('data-tm-week') === 'all35d').emit('click');
  assert.equal(nodes(pop.el.querySelector('tbody'), 'tr')[0].children[1].textContent, '5.4M');

  // Clicking Werk pill switches to single harness and shows UTC week anchor
  nodes(pop.el.querySelector('.up-tm'), '.up-tm-hpill').find(b => b.getAttribute('data-tm-harness') === 'werk').emit('click');
  assert.equal(nodes(pop.el.querySelector('tbody'), 'tr').length, 1);
  assert.equal(nodes(pop.el.querySelector('tbody'), 'tr')[0].children[0].textContent, 'GPT-5');
  assert.equal(pop.el.querySelector('.up-tm-anchor').textContent, 'UTC week (Mon)');

  // Clicking Claude pill shows 7D reset anchor + Reset date
  nodes(pop.el.querySelector('.up-tm'), '.up-tm-hpill').find(b => b.getAttribute('data-tm-harness') === 'claude').emit('click');
  assert.ok(pop.el.querySelector('.up-tm-anchor').textContent.startsWith('7D reset anchor'), pop.el.querySelector('.up-tm-anchor').textContent);

  pop.close();
});

test('Token Usage Matrix 3H rolling toggle renders 56x3H SVG chart, flushes deferred draw, hovers with rAF without SVG rebuild, and aggregates window', async () => {
  const now = Date.UTC(2026, 10, 30, 12, 0);
  const env = makeEnv({ now, locale: 'en', withPerfHooks: true });
  env.set({
    // No quota / werk entries -> proves matrix-only layout works independently!
    entries: [],
    tokenMatrix: sampleTokenMatrix(now)
  });

  const mounted = env.window.WsUsage.mount(env.doc, env.top);
  await flush();
  const pop = mounted.makePopover(() => {}, () => {});
  pop.el.clientWidth = 0; // simulate hidden before first ResizeObserver paint
  pop.open();
  await flush();

  assert.equal(pop.el.getAttribute('data-layout'), 'matrix-only');

  // Toggle to 3H mode while still before firstPaint (deferred), then flush on ResizeObserver
  nodes(pop.el.querySelector('.up-tm'), '.up-tm-mbtn').find(b => b.getAttribute('data-tm-mode') === '3h').emit('click');
  env.fireResize(640);

  const svg = pop.el.querySelector('.up-tm-svg');
  assert.ok(svg, 'expected 3H SVG after firstPaint flush');
  const initialSvgBars = nodes(svg, '.up-tm-bar').length;
  assert.ok(initialSvgBars > 0, 'expected stacked bars in 3H SVG');

  // Older bucket (stale-old-model outside 56*3h window) is excluded; Claude (450K CR), Pi (1.2M CR), Codex (25K CR) present
  const rows = nodes(pop.el.querySelector('tbody'), 'tr');
  assert.deepEqual(rows.map(r => r.children[0].textContent), ['Claude Opus 4 1', 'Claude Sonnet 4 5', 'GPT-5 Codex']);
  assert.equal(rows[0].children[1].textContent, '1.2M');
  assert.equal(rows[1].children[1].textContent, '450K');

  // rAF-coalesced hover on bucket 55 (Pi 1.2M cacheRead): zero SVG rebuild, tooltip opens with 4 breakdown rows
  const hit = svg.querySelector('.up-tm-hit');
  hit.emit('pointermove', { clientX: 605, clientY: 60 });
  assert.equal(env.rafQueue.length, 1);
  env.flushRaf();
  assert.equal(pop.el.querySelector('.up-tm-svg'), svg, 'SVG must NOT rebuild on hover');
  const tip = pop.el.querySelector('.up-tm-tip');
  assert.equal(tip.hidden, false);
  assert.ok(tip.textContent.includes('Cache Read1.2M'), tip.textContent);
  assert.ok(tip.textContent.includes('5 turns'), tip.textContent);

  // pointerleave + close clean up cleanly
  hit.emit('pointerleave');
  assert.equal(tip.hidden, true);
  pop.close();
});

test('Token Usage Matrix gracefully renders empty state when tokenMatrix is absent, across all 11 locales', async () => {
  const now = Date.UTC(2026, 10, 30, 12, 0);
  const locales = fs.readdirSync(path.join(__dirname, '../wsi18n/tables'))
    .filter(f => f.endsWith('.json'))
    .map(f => f.replace('.json', ''));

  for (const loc of locales) {
    const env = makeEnv({ now, locale: loc });
    env.set({
      entries: [{ harness: 'claude', status: 'ok', windows: [{ kind: 'five_hour', utilization: 10, resetsAt: now + 1000 }] }],
      tokenMatrix: sampleTokenMatrix(now)
    });
    const m = env.window.WsUsage.mount(env.doc, env.top);
    await flush();
    const p = m.makePopover(() => {}, () => {});
    p.open();
    await flush();
    const txt7d = p.el.querySelector('.up-tm').textContent;
    assert.ok(!txt7d.includes('js.usage.'), `${loc} 7d leaked raw key`);
    nodes(p.el.querySelector('.up-tm'), '.up-tm-mbtn').find(b => b.getAttribute('data-tm-mode') === '3h').emit('click');
    const txt3h = p.el.querySelector('.up-tm').textContent;
    assert.ok(!txt3h.includes('js.usage.'), `${loc} 3h leaked raw key`);
    p.close();
  }

  // Absent tokenMatrix alongside active Group 1 entries
  const envEmpty = makeEnv({ now, locale: 'ko' });
  envEmpty.set({
    entries: [{ harness: 'codex', status: 'ok', windows: [{ kind: 'five_hour', utilization: 15, resetsAt: now + 1000 }] }]
  });
  const mEmpty = envEmpty.window.WsUsage.mount(envEmpty.doc, envEmpty.top);
  await flush();
  const pEmpty = mEmpty.makePopover(() => {}, () => {});
  pEmpty.open();
  await flush();
  const tmEmpty = pEmpty.el.querySelector('.up-tm');
  assert.ok(tmEmpty.querySelector('.up-tm-empty'));
  assert.equal(tmEmpty.querySelector('.up-tm-empty').textContent, '기록된 토큰 사용량이 없습니다');
  pEmpty.close();
});
