// Exec HUD keyed adapters over the real model: the background exec monitor
// (dashboard-bg-exec-monitor.js, loaded whole) and the peek tabs
// (dashboard-exec-hud-peek.js), each driven by the generated owner/subtree
// model (assets/generated/exec-hud-model-classic.mjs) through a DOM double in
// which a moved node loses the keyboard, as a browser's does. Covers the cold
// open, simultaneous updates placed by the model's plan, the selected tab's
// identity and keyboard, the group highlight, the keyed age schedule, stale
// stops, an unavailable or absent list, open notices, and the cost of a
// single change.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const assets = path.join(__dirname, 'assets');
const bgSrc = readAssetSource('wsdashboard', 'dashboard-bg-exec-monitor.js');
const hudSrc = readAssetSource('wsdashboard', 'dashboard-exec-hud.js');
const peekSrc = readAssetSource('wsdashboard', 'dashboard-exec-hud-peek.js');
const modelSrc = fs.readFileSync(path.join(assets, 'generated', 'exec-hud-model-classic.mjs'), 'utf8');

function fn(src, name) {
  const m = src.match(new RegExp('\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}'));
  assert.ok(m, 'production function exists: ' + name);
  return m[0];
}

// --- DOM double ---------------------------------------------------------------
function parseCompound(t) {
  const c = { tag: null, id: null, cls: [], attrs: [], notDisabled: false };
  const re = /(^[a-zA-Z][\w-]*)|#([\w-]+)|\.([\w-]+)|\[([\w-]+)(?:="([^"]*)")?\]|(:not\(:disabled\))/g;
  let m;
  while ((m = re.exec(t))) {
    if (m[1]) c.tag = m[1].toUpperCase();
    else if (m[2]) c.id = m[2];
    else if (m[3]) c.cls.push(m[3]);
    else if (m[4]) c.attrs.push([m[4], m[5]]);
    else if (m[6]) c.notDisabled = true;
  }
  return c;
}
function parseSel(sel) {
  return sel.split(',').map((s) => {
    const parts = [];
    let comb = ' ';
    for (const t of s.trim().replace(/\s*>\s*/g, ' > ').split(/\s+/)) {
      if (t === '>') { comb = '>'; continue; }
      parts.push({ comb, c: parseCompound(t) });
      comb = ' ';
    }
    return parts;
  });
}
function matchCompound(el, c) {
  return el.nodeType === 1 && (!c.tag || el.tagName === c.tag) && (!c.id || el.getAttribute('id') === c.id) &&
    c.cls.every((x) => el.classList.contains(x)) &&
    c.attrs.every(([k, v]) => el.hasAttribute(k) && (v === undefined || el.getAttribute(k) === v)) &&
    (!c.notDisabled || !el.disabled);
}
function matchParts(el, parts, i) {
  if (!matchCompound(el, parts[i].c)) return false;
  if (i === 0) return true;
  if (parts[i].comb === '>') return !!el.parentNode && el.parentNode.nodeType === 1 && matchParts(el.parentNode, parts, i - 1);
  for (let a = el.parentNode; a; a = a.parentNode) if (a.nodeType === 1 && matchParts(a, parts, i - 1)) return true;
  return false;
}

function makeDom() {
  const dom = { active: null, hidden: false, moved: new Set(), queries: [], focusCalls: 0 };
  function sib(n, d) {
    const p = n.parentNode;
    if (!p) return null;
    return p.childNodes[p.childNodes.indexOf(n) + d] || null;
  }
  function elSib(n, d) {
    for (let s = sib(n, d); s; s = sib(s, d)) if (s.nodeType === 1) return s;
    return null;
  }
  function detach(n) {
    const p = n.parentNode;
    if (!p) return;
    // A browser drops the keyboard from a node (or subtree) leaving its parent.
    if (dom.active && n.contains && n.contains(dom.active)) dom.active = null;
    p.childNodes.splice(p.childNodes.indexOf(n), 1);
    n.parentNode = null;
  }
  class TextNode {
    constructor(d) { this.nodeType = 3; this.data = String(d); this.parentNode = null; }
    get textContent() { return this.data; }
    set textContent(v) { this.data = String(v); }
    appendData(s) { this.data += s; }
    get nextSibling() { return sib(this, 1); }
    get previousSibling() { return sib(this, -1); }
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  }
  class El {
    constructor(tag, type) {
      this.nodeType = type || 1;
      this.tagName = String(tag).toUpperCase();
      this.childNodes = [];
      this.parentNode = null;
      this.attrs = new Map();
      this.listeners = Object.create(null);
      this.style = {};
      this.hidden = false;
      this.disabled = false;
      this.tabIndex = -1;
      this.title = '';
      this.type = '';
      this.scrollTop = 0;
      this.scrollHeight = 0;
      this.clientHeight = 0;
      const el = this;
      const get = () => el.className.split(/\s+/).filter(Boolean);
      const set = (a) => { el.className = a.join(' '); };
      this.classList = {
        add(...c) { const a = get(); c.forEach((x) => { if (!a.includes(x)) a.push(x); }); set(a); },
        remove(...c) { set(get().filter((x) => !c.includes(x))); },
        contains(c) { return get().includes(c); },
        toggle(c, force) {
          const has = get().includes(c), want = force === undefined ? !has : !!force;
          if (want && !has) this.add(c); else if (!want && has) this.remove(c);
          return want;
        }
      };
    }
    get className() { return this.attrs.get('class') || ''; }
    set className(v) { this.attrs.set('class', String(v)); }
    get id() { return this.attrs.get('id') || ''; }
    set id(v) { this.attrs.set('id', String(v)); }
    setAttribute(k, v) { this.attrs.set(k, String(v)); }
    getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
    hasAttribute(k) { return this.attrs.has(k); }
    removeAttribute(k) { this.attrs.delete(k); }
    get children() { return this.childNodes.filter((n) => n.nodeType === 1); }
    get firstChild() { return this.childNodes[0] || null; }
    get lastChild() { return this.childNodes[this.childNodes.length - 1] || null; }
    get firstElementChild() { return this.children[0] || null; }
    get lastElementChild() { const c = this.children; return c[c.length - 1] || null; }
    get nextSibling() { return sib(this, 1); }
    get previousSibling() { return sib(this, -1); }
    get nextElementSibling() { return elSib(this, 1); }
    get previousElementSibling() { return elSib(this, -1); }
    get isConnected() { let n = this; while (n.parentNode) n = n.parentNode; return n === dom.html; }
    get textContent() { return this.childNodes.map((n) => n.textContent).join(''); }
    set textContent(v) {
      this.childNodes.slice().forEach((n) => this.removeChild(n));
      if (v !== '' && v != null) this.appendChild(new TextNode(v));
    }
    appendChild(n) { return this.insertBefore(n, null); }
    insertBefore(n, ref) {
      if (n.nodeType === 11) { n.childNodes.slice().forEach((c) => this.insertBefore(c, ref)); return n; }
      if (ref && ref.parentNode !== this) throw new Error('insertBefore: the reference is not a child');
      if (n === ref) return n;
      if (n.parentNode) { dom.moved.add(n); detach(n); }
      const i = ref ? this.childNodes.indexOf(ref) : this.childNodes.length;
      this.childNodes.splice(i, 0, n);
      n.parentNode = this;
      return n;
    }
    removeChild(n) { detach(n); return n; }
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
    replaceWith(n) { const p = this.parentNode; if (!p) return; p.insertBefore(n, this); p.removeChild(this); }
    replaceChild(n, old) { this.insertBefore(n, old); this.removeChild(old); return old; }
    contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; }
    focus() { dom.focusCalls++; if (this.isConnected && !this.disabled) dom.active = this; }
    blur() { if (dom.active === this) dom.active = null; }
    addEventListener(t, f) { (this.listeners[t] = this.listeners[t] || []).push(f); }
    removeEventListener(t, f) { const l = this.listeners[t] || []; const i = l.indexOf(f); if (i >= 0) l.splice(i, 1); }
    dispatch(t, ev) { (this.listeners[t] || []).slice().forEach((f) => f(ev)); }
    matches(sel) { return parseSel(sel).some((p) => matchParts(this, p, p.length - 1)); }
    closest(sel) { for (let n = this; n && n.nodeType === 1; n = n.parentNode) if (n.matches(sel)) return n; return null; }
    querySelectorAll(sel) {
      const groups = parseSel(sel), out = [];
      const walk = (n) => {
        for (const c of n.childNodes) {
          if (c.nodeType !== 1) continue;
          if (groups.some((p) => matchParts(c, p, p.length - 1))) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    getBoundingClientRect() { return { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }; }
    getClientRects() { return []; }
    scrollIntoView() {}
  }
  dom.html = new El('html');
  dom.body = new El('body');
  dom.html.appendChild(dom.body);
  const listeners = Object.create(null);
  dom.doc = {
    get body() { return dom.body; },
    get documentElement() { return dom.html; },
    get activeElement() { return dom.active && dom.active.isConnected ? dom.active : dom.body; },
    get hidden() { return dom.hidden; },
    createElement: (t) => new El(t),
    createTextNode: (d) => new TextNode(d),
    createDocumentFragment: () => new El('#fragment', 11),
    getElementById: () => null,
    querySelectorAll(sel) { dom.queries.push(sel); return dom.html.querySelectorAll(sel); },
    querySelector(sel) { dom.queries.push(sel); return dom.html.querySelector(sel); },
    addEventListener(t, f) { (listeners[t] = listeners[t] || []).push(f); },
    removeEventListener() {},
    dispatch(t, ev) { (listeners[t] || []).slice().forEach((f) => f(ev || {})); }
  };
  dom.El = El;
  dom.noticeQueries = () => dom.queries.filter((q) => q.indexOf('exec-notice') >= 0).length;
  return dom;
}

function deferred() {
  let resolve, reject;
  const p = new Promise((a, b) => { resolve = a; reject = b; });
  return { p, resolve, reject };
}
const flush = async () => { for (let i = 0; i < 6; i++) await new Promise((r) => setImmediate(r)); };
const wsT = (k, ...a) => (a.length ? k + ':' + a.join(',') : k);

// --- background exec monitor harness -----------------------------------------
const AGG = { self_running: 2, descendant_running: 0, total_running: 2, total_finished: 1 };

function bgHarness(opts = {}) {
  const dom = makeDom(), doc = dom.doc;
  const clock = { now: 10_000_000 };
  const timers = new Map();
  let seq = 0;
  const net = { listCalls: 0, listQ: [], held: [], outputs: [], stops: [], warn: [] };
  const holds = [], log = [], resets = [];
  const abortErr = () => Object.assign(new Error('aborted'), { name: 'AbortError' });
  const resp = (r) => ({ status: r.status, ok: r.status >= 200 && r.status < 300, json: () => Promise.resolve(r.body), text: () => Promise.resolve('') });
  const badge = doc.createElement('button');
  dom.body.appendChild(badge);
  const win = {
    innerWidth: 1024, innerHeight: 768,
    AbortController,
    addEventListener() {},
    WsHoldConfirm: {
      isHolding: () => false,
      attach(btn, o) {
        const n = holds.length;
        const hd = { btn, o, destroyed: false, destroy() { this.destroyed = true; log.push('destroy:' + n); } };
        holds.push(hd);
        log.push('attach:' + n);
        return hd;
      }
    }
  };
  const ctx = {
    window: win, doc, rid: 'S1', bgbadge: badge, wsT,
    sessionAuxiliaryReady: () => true,
    relAgo: (ms) => Math.floor(ms / 60000) + 'm',
    hudXk: null, hudXkRoots: 0,
    pageHidden: () => dom.hidden,
    onSessionReset: (f) => resets.push(f),
    noteWarn: (s) => net.warn.push(s),
    navigator: {},
    getComputedStyle: () => ({ position: 'static' }),
    setTimeout(f, ms) { const id = ++seq; timers.set(id, { f, at: clock.now + (ms || 0), name: f.name }); return id; },
    clearTimeout(id) { timers.delete(id); },
    TextEncoder, TextDecoder, AbortController, console,
    __clock: clock,
    fetch(url, o) {
      if (/\/exec\/bg\/(changes|jobs)/.test(url)) {
        net.listCalls++;
        const d = deferred(), r = net.listQ.shift();
        if (r) d.resolve(resp(r)); else net.held.push(d);
        return d.p;
      }
      if (/\/output\?/.test(url)) {
        net.outputs.push(o.signal);
        return new Promise((_, rej) => o.signal.addEventListener('abort', () => rej(abortErr())));
      }
      if (/\/stop$/.test(url)) { const d = deferred(); net.stops.push(d); return d.p; }
      throw new Error('unexpected fetch ' + url);
    }
  };
  vm.createContext(ctx);
  if (opts.model !== false) vm.runInContext(modelSrc, ctx);
  vm.runInContext('Date.now = function () { return __clock.now; };', ctx);
  vm.runInContext(bgSrc, ctx, { filename: 'dashboard-bg-exec-monitor.js' });
  let cursor = 0;
  const h = {
    ctx, dom, doc, clock, timers, net, holds, log,
    delta(upserts, o = {}) {
      return Object.assign({ cursor: 'c' + (++cursor), reset: !!o.reset, upserts, removed: o.removed || [], can_control: o.canControl !== false }, AGG, o.agg || {});
    },
    // read answers the next list read: one in flight, else the wake's.
    async read(status, body) {
      const r = { status, body: body || null };
      if (net.held.length) net.held.shift().resolve(resp(r));
      else { net.listQ.push(r); ctx.bgExecWake(); }
      await flush();
    },
    list(upserts, o) { return h.read(200, h.delta(upserts, o)); },
    async open(upserts, o) {
      ctx.bgExecOpenPop();
      if (upserts) await h.list(upserts, Object.assign({ reset: true }, o || {}));
    },
    swap() { resets.forEach((f) => f()); },
    order() {
      return ctx.bgListEl.childNodes.map((n) => (n === ctx.bgListDivider ? '|' : n.getAttribute('data-bg-id') || '~' + n.textContent));
    },
    row(id) { return ctx.bgRows.get(id); },
    ticks() { return [...timers.values()].filter((t) => t.name === 'bgTickRun'); },
    fire(name) {
      const due = [...timers.entries()].filter(([, t]) => t.name === name && t.at <= clock.now);
      due.forEach(([id, t]) => { timers.delete(id); t.f(); });
      return due.length;
    },
    spy(name) {
      const orig = ctx[name], calls = [];
      ctx[name] = function (...a) { calls.push(a); return orig.apply(this, a); };
      return calls;
    }
  };
  return h;
}
function J(id, started, extra) {
  return Object.assign({ id, state: 'running', origin: 'agent', command: 'cmd ' + id, started_at: started, owner_depth: 1, owner_path: ['lead'] }, extra || {});
}
function ended(id, started, endedAt) { return J(id, started, { state: 'exited', exit_code: 0, ended_at: endedAt }); }
function dot(row) { return row.firstChild.className; }

test('a cold open draws cached rows, the loading line, an empty list and later rows', async () => {
  // Rows read for the HUD badges while closed: the opening draws them into an
  // empty list (no divider yet), a 304 keeps them, a delta adds to them.
  const h = bgHarness(), now = h.clock.now;
  h.ctx.hudXk = { setJobs() {}, sync() {} };
  h.ctx.hudXkRoots = 1;
  await h.list([J('a', now - 4000), ended('b', now - 9000, now - 8000)], { reset: true });
  assert.equal(h.ctx.bgListEl, null, 'a closed popup draws nothing');
  h.ctx.bgExecOpenPop();
  assert.deepEqual(h.order(), ['a', '|', 'b']);
  await h.read(304);
  assert.deepEqual(h.order(), ['a', '|', 'b']);
  await h.list([J('c', now - 1000), ended('d', now - 20000, now - 500)]);
  assert.deepEqual(h.order(), ['c', 'a', '|', 'd', 'b']);

  // No cached rows: the loading line until the first 200 lands.
  const g = bgHarness();
  g.ctx.bgExecOpenPop();
  assert.deepEqual(g.order(), ['~js.bgexec.loading']);
  await g.read(200, g.delta([ended('x', now - 9000, now - 7000), J('y', now - 3000)], { reset: true }));
  assert.deepEqual(g.order(), ['y', '|', 'x']);

  // An empty first list, then rows: the empty line goes, the rows are placed.
  const e = bgHarness();
  await e.open([]);
  assert.deepEqual(e.order(), ['~js.bgexec.empty']);
  await e.list([J('p', now - 2000), ended('q', now - 9000, now - 100)]);
  assert.deepEqual(e.order(), ['p', '|', 'q']);
});

for (const upserts of [['b', 'c'], ['c', 'b']]) {
  test('simultaneous endings place by the plan, moving only them (' + upserts.join(',') + ')', async () => {
    const h = bgHarness(), now = h.clock.now;
    await h.open([J('a', now - 1000), J('b', now - 2000), J('c', now - 3000), J('d', now - 4000)]);
    assert.deepEqual(h.order(), ['a', 'b', 'c', 'd']);
    const a = h.row('a'), b = h.row('b'), d = h.row('d');
    b.focus();
    h.dom.moved.clear();
    const rows = { b: ended('b', now - 2000, now - 23), c: ended('c', now - 3000, now - 45) };
    await h.list(upserts.map((id) => rows[id]));
    assert.deepEqual(h.order(), ['a', 'd', '|', 'b', 'c']);
    assert.equal(h.row('a'), a);
    assert.equal(h.row('d'), d);
    const moved = [...h.dom.moved].map((n) => (n === h.ctx.bgListDivider ? '|' : n.getAttribute('data-bg-id'))).sort();
    assert.ok(moved.every((id) => id === 'b' || id === 'c'), 'only the ended rows moved: ' + moved);
    assert.equal(h.doc.activeElement, b, 'the moved focused row keeps the keyboard');
    assert.equal(h.ctx.bgSt.selId, 'a', 'the selection stays');
  });
}

test('the last running row next to the divider stays put', async () => {
  const h = bgHarness(), now = h.clock.now;
  await h.open([J('a', now - 1000), J('b', now - 2000), ended('c', now - 9000, now - 100)]);
  assert.deepEqual(h.order(), ['a', 'b', '|', 'c']);
  h.dom.moved.clear();
  await h.list([J('b', now - 2000, { last_output_at: now - 10 })]);
  assert.deepEqual(h.order(), ['a', 'b', '|', 'c']);
  assert.equal(h.dom.moved.size, 0, 'neither the row nor the divider moved');
  await h.list([J('e', now - 500)]);
  assert.deepEqual(h.order(), ['e', 'a', 'b', '|', 'c']);
  assert.equal(h.dom.moved.size, 0, 'a new row is inserted, nothing moves');
});

test('a single change patches one row without a full pass', async () => {
  const h = bgHarness(), now = h.clock.now, rows = [];
  for (let i = 0; i < 200; i++) rows.push(J('j' + i, now - 1000 - i * 10));
  await h.open(rows);
  assert.equal(h.ctx.bgListEl.childNodes.length, 200);
  const full = h.spy('bgRenderListFull'), drawn = h.spy('bgRenderRow');
  h.dom.moved.clear();
  h.ctx.bgM.stats(true);
  await h.list([J('j120', now - 1000 - 1200, { last_output_at: now - 5 })]);
  const cost = h.ctx.bgM.stats(true);
  assert.equal(full.length, 0, 'no full pass');
  assert.equal(drawn.length, 1, 'one row drawn');
  assert.equal(h.dom.moved.size, 0);
  assert.ok(cost.visits < 20, 'model visits stay bounded: ' + JSON.stringify(cost));
});

test('the group highlight goes with removed and replaced rows, a close and a session reset', async () => {
  const h = bgHarness(), now = h.clock.now;
  await h.open([J('a', now - 1000), J('b', now - 2000), J('c', now - 3000)]);
  h.ctx.window.wsBgExecJump('a', null, ['a', 'b', 'c']);
  assert.deepEqual([...h.ctx.bgGroup], ['a', 'b', 'c']);
  assert.ok(h.row('b').classList.contains('is-group'));
  await h.list([], { removed: ['b'] });
  assert.deepEqual([...h.ctx.bgGroup], ['a', 'c']);
  assert.equal(h.ctx.bgGroupSet.b, undefined);
  await h.list([J('c', now - 100)], { removed: ['c'] });
  assert.deepEqual([...h.ctx.bgGroup], ['a']);
  assert.equal(h.row('c').classList.contains('is-group'), false, 'the job under a reused ID is no group member');
  const a = h.row('a');
  h.ctx.bgExecClose(false);
  assert.deepEqual([...h.ctx.bgGroup], []);
  assert.equal(a.classList.contains('is-group'), false);
  assert.equal(h.ctx.bgPendingGroup, null);

  h.ctx.bgExecOpenPop();
  h.ctx.window.wsBgExecJump('a', null, ['a', 'c']);
  assert.deepEqual([...h.ctx.bgGroup], ['a', 'c']);
  h.swap();
  assert.deepEqual([...h.ctx.bgGroup], []);
  assert.equal(Object.keys(h.ctx.bgGroupSet).length, 0);
  assert.equal(h.ctx.bgPendingGroup, null);
});

test('ages and clocks are keyed by job, bounded, never postponed, and idle while closed or hidden', async () => {
  const h = bgHarness(), t0 = h.clock.now;
  await h.open([J('a', t0 - 10000, { last_output_at: t0 - 5000 }), ended('b', t0 - 600000, t0 - 120000)]);
  const sched = h.ctx.bgAgeSched;
  assert.equal(sched.size, 2);
  assert.equal(h.ctx.bgAgeNodes.size, 2);
  assert.equal(h.ctx.bgClock.size, 1, 'only the running row ticks');
  assert.equal(h.ticks().length, 1);
  const due = h.ticks()[0].at;
  assert.ok(due <= t0 + 1000);

  // Tracking an unchanged row again keeps its one entry.
  h.ctx.bgTickTrack(h.row('a'), 'a', h.clock.now);
  assert.equal(sched.size, 2);
  // A burst of updates rebuilds the row but never pushes the tick out.
  for (let i = 1; i <= 3; i++) {
    h.clock.now = t0 + i * 300;
    await h.list([J('a', t0 - 10000, { last_output_at: h.clock.now })]);
    assert.equal(h.ticks().length, 1, 'one timer');
    assert.ok(h.ticks()[0].at <= due, 'the armed tick stands');
  }
  assert.equal(sched.size, 2);
  assert.ok(h.ctx.bgAgeNodes.get('a').n.isConnected, 'the rebuilt node is the tracked one');
  assert.ok(h.ctx.bgClock.get('a').n.isConnected);

  await h.list([], { removed: ['b'] });
  assert.equal(sched.size, 1);
  assert.equal(h.ctx.bgAgeNodes.has('b'), false);

  h.ctx.bgExecClose(false);
  assert.equal(h.ticks().length, 0, 'no timer while closed');
  h.clock.now = t0 + 5 * 60000;
  h.ctx.bgExecOpenPop();
  assert.equal(h.ticks().length, 1);
  assert.equal(h.ticks()[0].at, h.clock.now, 'an opening catches up at once');
  h.fire('bgTickRun');
  const lastOut = t0 + 900;
  assert.equal(h.ctx.bgAgeNodes.get('a').n.textContent, Math.floor((h.clock.now - lastOut) / 60000) + 'm');
  assert.equal(h.ctx.bgClock.get('a').n.textContent, h.ctx.bgFmtElapsed(h.clock.now - (t0 - 10000)));
  h.net.held.splice(0).forEach((d) => d.resolve({ status: 304, ok: false, json: () => Promise.resolve(null) }));
  await flush();

  h.dom.hidden = true;
  h.doc.dispatch('visibilitychange');
  assert.equal(h.ticks().length, 0, 'no timer while hidden');
  h.clock.now += 60000;
  h.dom.hidden = false;
  h.doc.dispatch('visibilitychange');
  assert.equal(h.ticks().length, 1);
  assert.equal(h.ticks()[0].at, h.clock.now, 'showing the page catches up at once');

  h.swap();
  assert.equal(sched.size, 0);
  assert.equal(h.ctx.bgAgeNodes.size, 0);
  assert.equal(h.ctx.bgClock.size, 0);
  assert.equal(h.ticks().length, 0);
});

test('a stop answered after a session swap or a removal touches nothing', async () => {
  for (const settle of ['resolve', 'reject']) {
    const h = bgHarness(), now = h.clock.now;
    await h.open([J('a', now - 1000), J('b', now - 2000)]);
    h.ctx.bgStopJob('a');
    assert.equal(h.net.stops.length, 1);
    assert.match(dot(h.row('a')), /is-stop/);
    h.swap();
    // The next session's popup is open when the late answer lands.
    h.ctx.bgExecOpenPop();
    await h.read(200, h.delta([], { reset: true }));
    const calls = h.net.listCalls;
    if (settle === 'resolve') h.net.stops[0].resolve({ ok: true, status: 200, json: () => Promise.resolve({}) });
    else h.net.stops[0].reject(new Error('boom'));
    await flush();
    assert.equal(h.net.listCalls, calls, settle + ': no read for the next session');
    assert.deepEqual(h.net.warn, [], settle + ': no warning in the next session');

    const g = bgHarness();
    await g.open([J('a', now - 1000), J('b', now - 2000)]);
    g.ctx.bgStopJob('a');
    await g.list([], { removed: ['a'] });
    const gc = g.net.listCalls;
    if (settle === 'resolve') g.net.stops[0].resolve({ ok: true, status: 200, json: () => Promise.resolve({}) });
    else g.net.stops[0].reject(new Error('boom'));
    await flush();
    assert.equal(g.net.listCalls, gc, settle + ': a removed job asks no read');
    assert.deepEqual(g.net.warn, []);
  }
});

test('a pending stop holds on unchanged rows and a same-lifetime reset, and retires on its terminal update', async () => {
  const h = bgHarness(), now = h.clock.now;
  await h.open([J('a', now - 1000), J('b', now - 2000)]);
  h.ctx.bgStopJob('a');
  const mark = h.ctx.bgSt.stopping.a;
  await h.read(304);
  await h.list([J('b', now - 2000, { last_output_at: now })]);
  await h.list([J('a', now - 1000), J('b', now - 2000)], { reset: true });
  assert.equal(h.ctx.bgSt.stopping.a, mark);
  assert.equal(h.ctx.bgStopBtn.disabled, true);
  await h.list([J('a', now - 1000, { state: 'stopped', ended_at: now })]);
  assert.equal(h.ctx.bgSt.stopping.a, undefined);
  assert.equal(mark.gone, true);
  const calls = h.net.listCalls;
  h.net.stops[0].resolve({ ok: true, status: 200, json: () => Promise.resolve({}) });
  await flush();
  assert.equal(h.net.listCalls, calls, 'a retired stop asks no read');
});

test('a stop success followed by a 304 clears the stopping row and dock', async () => {
  const h = bgHarness(), now = h.clock.now;
  await h.open([J('a', now - 1000)]);
  h.ctx.bgStopJob('a');
  assert.match(dot(h.row('a')), /is-stop/);
  assert.equal(h.ctx.bgStopBtn.disabled, true);
  h.net.stops[0].resolve({ ok: true, status: 200, json: () => Promise.resolve({}) });
  await flush();
  assert.equal(h.net.held.length, 1, 'the success asks for the list');
  await h.read(304);
  assert.equal(h.ctx.bgSt.stopping.a, undefined);
  assert.match(dot(h.row('a')), /is-run/);
  assert.equal(h.ctx.bgStopBtn.disabled, false);
});

test('a retired selected ID ends its held stop before the same-ID job takes the dock', async () => {
  const h = bgHarness(), now = h.clock.now;
  await h.open([J('a', now - 1000)]);
  assert.equal(h.holds.length, 1);
  h.ctx.bgStopBtn.focus();
  await h.list([J('a', now - 10)], { removed: ['a'] });
  assert.deepEqual(h.log, ['attach:0', 'destroy:0', 'attach:1']);
  assert.equal(h.doc.activeElement, h.ctx.bgStopBtn, 'the new stop button takes the keyboard');
  await h.list([J('a', now - 10)], { reset: true });
  assert.deepEqual(h.log.slice(3), ['destroy:1', 'attach:2']);
  assert.equal(h.holds[2].destroyed, false);
});

test('without the model bundle the open popup shows the error line, not loading', () => {
  const h = bgHarness({ model: false });
  h.ctx.bgExecOpenPop();
  assert.deepEqual(h.order(), ['~js.bgexec.error']);
  assert.equal(h.ctx.bgSt.loading, false);
  assert.equal(h.net.listCalls, 0);
  assert.equal(h.ticks().length, 0);
});

test('an absent list retires stops, group, selection and tail; a transient error keeps the rows', async () => {
  const h = bgHarness(), now = h.clock.now;
  await h.open([J('a', now - 1000), J('b', now - 2000)]);
  h.ctx.window.wsBgExecJump('a', null, ['a', 'b']);
  h.ctx.bgStopJob('a');
  h.fire('bgTailConnect');
  await flush();
  assert.equal(h.net.outputs.length, 1);
  await h.read(403);
  assert.equal(h.net.outputs[0].aborted, true, 'the tail closed');
  assert.equal(h.ctx.bgTailState, null);
  assert.equal(h.ctx.bgSt.selId, '');
  assert.equal(h.ctx.bgSt.canControl, false);
  assert.deepEqual([h.ctx.bgSt.selfRunning, h.ctx.bgSt.descRunning, h.ctx.bgSt.totalRunning, h.ctx.bgSt.totalFinished], [0, 0, 0, 0]);
  assert.deepEqual(Object.keys(h.ctx.bgSt.stopping), []);
  assert.deepEqual([...h.ctx.bgGroup], []);
  assert.deepEqual(h.order(), ['~js.bgexec.error']);
  assert.equal(h.ctx.bgDockEl.hidden, true);
  const calls = h.net.listCalls;
  h.net.stops[0].resolve({ ok: true, status: 200, json: () => Promise.resolve({}) });
  await flush();
  assert.equal(h.net.listCalls, calls);
  assert.deepEqual(h.net.warn, []);

  const g = bgHarness();
  await g.open([J('a', now - 1000)]);
  await g.read(500);
  assert.deepEqual(g.order(), ['a']);
  assert.equal(g.ctx.bgSt.error, true);
  assert.equal(g.ctx.bgSt.canControl, true);
});

test('a reset outdating a silent tail stream frees the tail for the next read', async () => {
  const h = bgHarness(), now = h.clock.now;
  await h.open([J('a', now - 1000)]);
  h.fire('bgTailConnect');
  await flush();
  assert.equal(h.net.outputs.length, 1);
  await h.list([J('a', now - 1000)], { reset: true });
  assert.equal(h.net.outputs[0].aborted, true, 'the outdated stream closed');
  assert.ok(h.fire('bgTailConnect') >= 1, 'a new read is scheduled');
  await flush();
  assert.equal(h.net.outputs.length, 2);
});

test('open notices: one sweep, none on a stable read, only affected ones after', async () => {
  const h = bgHarness(), now = h.clock.now;
  function notice(id, open) {
    const d = h.doc.createElement('details');
    d.className = 'exec-notice';
    d.setAttribute('data-exec-id', id);
    if (open) d.setAttribute('open', '');
    const btn = h.doc.createElement('button');
    btn.setAttribute('data-bg-exec-jump', id);
    const note = h.doc.createElement('span');
    note.className = 'exec-row-expired';
    note.hidden = true;
    d.appendChild(btn);
    d.appendChild(note);
    h.dom.body.appendChild(d);
    return { btn, note };
  }
  const na = notice('a', true), nz = notice('z', true);
  notice('b', false);
  await h.open([J('a', now - 1000), J('b', now - 2000)]);
  assert.equal(na.btn.hidden, false);
  assert.equal(nz.btn.hidden, true, 'a job not in the list shows expired');
  assert.equal(nz.note.hidden, false);

  const marks = h.spy('bgNoticeMark');
  let q = h.dom.noticeQueries();
  await h.read(304);
  assert.equal(h.dom.noticeQueries(), q, 'a stable read reads no notices');
  assert.equal(marks.length, 0);
  await h.list([J('b', now - 2000, { last_output_at: now })]);
  assert.equal(marks.length, 0, 'an update of a job without an open notice marks none');
  await h.list([], { removed: ['a'] });
  assert.equal(marks.length, 1);
  assert.equal(marks[0][0].getAttribute('data-exec-id'), 'a');
  assert.equal(na.btn.hidden, true);
  assert.equal(na.note.hidden, false);
});

// --- peek tabs harness --------------------------------------------------------
// The owner list holds only the user's own jobs; the agent-row cases (stop
// notices, sync agent rows leaving the order) drive the same peek code over a
// subtree model.
function peekHarness(scope = 'owner') {
  const dom = makeDom(), clock = { now: 5_000_000 };
  const ctx = {
    window: { addEventListener() {} }, doc: dom.doc, wsT,
    clearInterval() {}, xhConfT: 0, xhGroup: null, xhOut: null, xhPeekSince: null,
    xhPk: { open: false, id: '', origin: '', confirm: '', pinned: false, follow: true, pending: 0, wrap: true, cmdOpen: false, sig: '' },
    xhPeekEl: null, xhToastEl: null, xhTopEl: null, xhTabsEl: null, xhTabEls: Object.create(null), xhTabN: 0,
    xhOutEl: null, xhNoticeBusy: Object.create(null), xhStopWait: Object.create(null)
  };
  ctx.composer = dom.doc.createElement('div');
  dom.body.appendChild(ctx.composer);
  vm.createContext(ctx);
  vm.runInContext(modelSrc, ctx);
  ctx.XHM = ctx.window.WsExecHudModel;
  ctx.xoModel = ctx.XHM.createModel({ scope, now: () => clock.now });
  const stubs = [
    'function xhHideTip() {}', 'function xhRender() {}', 'function xhPollStart() {}', 'function xhPollNow() {}',
    'function xhPeekClick() {}', 'function xhClosePeek() { xhPk.open = false; }',
    'function xhPeekRender() { if (xhTabsEl && !xhTabsEl.parentNode) xhPeekEl.appendChild(xhTabsEl); }'
  ].join('\n');
  vm.runInContext(['xhEl', 'xhCmdHead', 'xhStopFlag', 'xhSt', 'xhEnded'].map((n) => fn(hudSrc, n)).join('') +
    ['xhBtn', 'xhPeekNode', 'xhPeekJobs', 'xhOpenPeek', 'xhPeekJobsChanged', 'xhSwitchTab', 'xhTabSig', 'xhTabBuild',
      'xhTabsNode', 'xhTabsFull', 'xhTabDraw', 'xhTabDrop', 'xhTabPut', 'xhTabsPatch', 'xhTabSelect'].map((n) => fn(peekSrc, n)).join('') +
    '\n' + stubs, ctx);
  let cursor = 0;
  return {
    ctx, dom, clock,
    list(upserts, o = {}) {
      const m = ctx.xoModel, tok = m.issueList();
      const u = m.applyList(tok, 200, Object.assign({ cursor: 'p' + (++cursor), reset: !!o.reset, upserts, removed: o.removed || [], can_control: true }, AGG));
      assert.equal(u.accepted, true);
      return u;
    },
    tabs() { return ctx.xhTabsEl.childNodes.map((t) => t.getAttribute('data-xtab')); }
  };
}

test('peek: a session swap frees notice retries; a late answer, resolved or rejected, unlocks nothing', () => {
  for (const settle of ['resolve', 'reject']) {
    const p = peekHarness('subtree'), now = p.clock.now, posts = [];
    vm.runInContext(['xhRetryNotice', 'xhNoticeState', 'xhStopApply', 'xhPeekDestroy'].map((n) => fn(peekSrc, n)).join('') +
      '\nfunction xhPollStop() {} function xhFetch() { __fetches.n++; } function xhToastRefresh() {} function xhOnRead() {}' +
      '\nfunction xhStopRequest(id, done) { __posts.push({ id, done }); }', Object.assign(p.ctx, { __posts: posts, __fetches: { n: 0 } }));
    const failed = { id: 'a', state: 'stopped', stopped_by_user: true, stop_notice: 'failed', origin: 'agent', command: 'old', started_at: now - 50, ended_at: now - 10 };
    p.list([failed], { reset: true });
    p.ctx.xhOpenPeek('a', 'a');
    p.ctx.xhPk.confirm = 'a';
    p.ctx.xhOut = { id: 'a', next: 4096 };
    p.ctx.xhRetryNotice('a');
    assert.equal(posts.length, 1);
    assert.equal(p.ctx.xhNoticeState(p.ctx.xoModel.get('a')), 'sending');

    // The swap: the old model goes, the HUD unmounts the peek, a new model reads.
    p.ctx.xoModel.resetSession();
    p.ctx.xhPeekDestroy();
    assert.equal(p.ctx.xhPk.confirm, '');
    assert.equal(p.ctx.xhOut, null, 'no old offsets');
    p.ctx.xoModel = p.ctx.XHM.createModel({ scope: 'subtree', now: () => p.clock.now });
    const fresh = Object.assign({}, failed, { command: 'fresh', started_at: now - 5, ended_at: now - 1 });
    p.list([fresh], { reset: true });
    assert.equal(p.ctx.xhNoticeState(p.ctx.xoModel.get('a')), 'failed', 'the same ID is retryable in the new session');
    p.ctx.xhRetryNotice('a');
    assert.equal(posts.length, 2, 'the new session sends its own retry');
    const fetches = p.ctx.__fetches.n;
    if (settle === 'resolve') posts[0].done({ ok: true, status: 200 }, { job: Object.assign({}, failed, { stop_notice: 'sent' }) }, '');
    else posts[0].done(null, null, 'unreachable');
    assert.equal(p.ctx.xhNoticeState(p.ctx.xoModel.get('a')), 'sending', settle + ': the old answer cannot unlock the current retry');
    assert.equal(p.ctx.__fetches.n, fetches, settle + ': the old answer reads nothing');
    posts[1].done({ ok: true, status: 200 }, null, '');
    assert.equal(p.ctx.xhNoticeState(p.ctx.xoModel.get('a')), 'failed', 'the current answer frees it');
  }
});

test('peek: the open tab that left the order keeps its place, identity and keyboard', () => {
  const p = peekHarness('subtree'), now = p.clock.now;
  const U = (id, s, extra) => Object.assign({ id, state: 'running', origin: 'agent', async: true, command: 'run ' + id, started_at: now - s }, extra || {});
  p.list([U('d', 4000), U('c', 3000, { async: false }), U('b', 2000), U('a', 1000)], { reset: true });
  p.ctx.xhOpenPeek('c', 'c');
  assert.deepEqual(p.tabs(), ['d', 'c', 'b', 'a']);
  const tc = p.ctx.xhTabEls.c, tb = p.ctx.xhTabEls.b;
  tc.focus();

  // The sync agent job ends and leaves the peek order; it stays the open tab.
  let u = p.list([U('c', 3000, { async: false, state: 'exited', exit_code: 0, ended_at: now })]);
  assert.deepEqual([...u.changed], ['c']);
  assert.equal(p.ctx.xoModel.keys('peek').includes('c'), false);
  p.ctx.xhPeekJobsChanged(u);
  assert.deepEqual(p.tabs(), ['d', 'c', 'b', 'a']);
  assert.equal(p.ctx.xhTabEls.c, tc, 'redrawn in place');
  assert.equal(tc.firstChild.getAttribute('data-st'), 'ok');

  // Its neighbour's output grows: nothing moves past the open tab.
  p.dom.moved.clear();
  u = p.list([U('d', 4000, { written: 4096, last_output_at: now })]);
  assert.deepEqual([...u.changed], ['d']);
  p.ctx.xhPeekJobsChanged(u);
  assert.deepEqual(p.tabs(), ['d', 'c', 'b', 'a']);
  assert.equal(p.dom.moved.size, 0);
  assert.equal(p.ctx.xhTabEls.c, tc);
  assert.equal(tc.getAttribute('aria-selected'), 'true');
  assert.equal(tc.tabIndex, 0);
  assert.equal(p.dom.doc.activeElement, tc);

  // The keyboard walks on from it; leaving drops the tab only being open kept.
  p.ctx.xhPeekEl.dispatch('keydown', { key: 'ArrowRight', target: tc, preventDefault() {} });
  assert.equal(p.ctx.xhPk.id, 'b');
  assert.deepEqual(p.tabs(), ['d', 'b', 'a']);
  assert.equal(p.ctx.xhTabEls.b, tb);
  assert.equal(tb.getAttribute('aria-selected'), 'true');
  assert.equal(p.dom.doc.activeElement, tb);
});
