'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const WSDASH_ASSETS = path.join(__dirname, '../assets');
const WSWB_ASSETS = path.join(__dirname, '../../wswhiteboard/assets');

const streamSrc = fs.readFileSync(path.join(WSWB_ASSETS, 'stream.js'), 'utf8').replace(/\r\n/g, '\n');
const streamPanelsSrc = fs.readFileSync(path.join(WSWB_ASSETS, 'stream-panels.js'), 'utf8').replace(/\r\n/g, '\n');
const streamNavSrc = fs.readFileSync(path.join(WSWB_ASSETS, 'stream-navigation.js'), 'utf8').replace(/\r\n/g, '\n');
const dashSrc = fs.readFileSync(path.join(WSDASH_ASSETS, 'dashboard.js'), 'utf8').replace(/\r\n/g, '\n');
const virtualSrc = fs.readFileSync(path.join(WSDASH_ASSETS, 'dashboard-board-virtual.js'), 'utf8').replace(/\r\n/g, '\n');

function extractFn(src, name) {
  const re = new RegExp(`function ${name}\\s*\\(`);
  const m = re.exec(src);
  assert.ok(m, `missing function ${name}`);
  const start = m.index;
  let i = src.indexOf('{', start);
  assert.ok(i >= 0, `missing body for ${name}`);
  let depth = 0;
  for (; i < src.length; i++) {
    const ch = src[i];
    if (ch === '{') depth++;
    else if (ch === '}') {
      depth--;
      if (depth === 0) return src.slice(start, i + 1);
    }
  }
  throw new Error(`unterminated function ${name}`);
}

function extractBlock(src, startMarker, endMarker) {
  const s = src.indexOf(startMarker);
  assert.ok(s >= 0, `missing start marker: ${startMarker}`);
  const e = src.indexOf(endMarker, s);
  assert.ok(e > s, `missing end marker: ${endMarker}`);
  return src.slice(s, e);
}

function matchSingle(el, part) {
  let s = part.trim();
  if (!s || !el || el.nodeType !== 1) return false;
  const tagM = s.match(/^[a-zA-Z0-9_-]+/);
  if (tagM) {
    if (el.tagName !== tagM[0].toUpperCase()) return false;
    s = s.slice(tagM[0].length);
  }
  for (const m of s.matchAll(/([.#])([\w-]+)|\[([\w-]+)(?:="([^"]*)")?\]/g)) {
    if (m[1] === '.' && !el.classList.contains(m[2])) return false;
    if (m[1] === '#' && el.id !== m[2]) return false;
    if (m[3]) {
      if (!el.hasAttribute(m[3])) return false;
      if (m[4] !== undefined && el.getAttribute(m[3]) !== m[4]) return false;
    }
  }
  return true;
}

function makeEl(tag, attrs = {}, children = []) {
  const attrMap = Object.create(null);
  const classes = new Set();
  let _hidden = false;
  for (const [k, v] of Object.entries(attrs)) {
    if (k === 'class') {
      String(v).split(/\s+/).filter(Boolean).forEach(c => classes.add(c));
    } else if (k === 'hidden') {
      _hidden = v !== false && v !== null;
    } else if (v !== false && v !== null && v !== undefined) {
      attrMap[k] = v === true ? '' : String(v);
    }
  }
  let _open = tag.toUpperCase() === 'DETAILS' ? Object.prototype.hasOwnProperty.call(attrMap, 'open') : false;
  const el = {
    nodeType: 1,
    tagName: tag.toUpperCase(),
    parentNode: null,
    children: [],
    listeners: new Map(),
    get parentElement() { return el.parentNode && el.parentNode.nodeType === 1 ? el.parentNode : null; },
    get id() { return attrMap.id || ''; },
    set id(v) { attrMap.id = String(v); },
    get className() { return Array.from(classes).join(' '); },
    get hidden() { return _hidden; },
    set hidden(v) {
      _hidden = !!v;
      if (_hidden) attrMap.hidden = '';
      else delete attrMap.hidden;
    },
    get open() { return el.tagName === 'DETAILS' ? _open : undefined; },
    set open(v) {
      if (el.tagName !== 'DETAILS') return;
      const next = !!v;
      const changed = _open !== next;
      _open = next;
      if (next) attrMap.open = '';
      else delete attrMap.open;
      if (changed && el._doc) {
        el._doc._queueToggle(el);
      }
    },
    classList: {
      contains: c => classes.has(c),
      add: (...cs) => cs.forEach(c => classes.add(c)),
      remove: (...cs) => cs.forEach(c => classes.delete(c)),
      toggle: (c, force) => {
        const on = force === undefined ? !classes.has(c) : !!force;
        if (on) classes.add(c);
        else classes.delete(c);
        return on;
      },
    },
    hasAttribute: k => k === 'class' ? classes.size > 0 : Object.prototype.hasOwnProperty.call(attrMap, k),
    getAttribute: k => k === 'class' ? (classes.size ? Array.from(classes).join(' ') : null) : (Object.prototype.hasOwnProperty.call(attrMap, k) ? attrMap[k] : null),
    setAttribute: (k, v) => {
      if (k === 'class') {
        classes.clear();
        String(v).split(/\s+/).filter(Boolean).forEach(c => classes.add(c));
        return;
      }
      if (k === 'open' && el.tagName === 'DETAILS') { _open = true; }
      attrMap[k] = String(v);
    },
    removeAttribute: k => {
      if (k === 'class') { classes.clear(); return; }
      if (k === 'open' && el.tagName === 'DETAILS') { _open = false; }
      delete attrMap[k];
    },
    toggleAttribute: (k, force) => {
      const on = force === undefined ? !el.hasAttribute(k) : !!force;
      if (on) el.setAttribute(k, '');
      else el.removeAttribute(k);
      return on;
    },
    appendChild(child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = el;
      el.children.push(child);
      if (el._doc) setDocRecursive(child, el._doc);
      return child;
    },
    removeChild(child) {
      const idx = el.children.indexOf(child);
      if (idx >= 0) {
        el.children.splice(idx, 1);
        child.parentNode = null;
      }
      return child;
    },
    matches(sel) {
      return sel.split(',').some(part => matchSingle(el, part));
    },
    closest(sel) {
      for (let cur = el; cur && cur.nodeType === 1; cur = cur.parentNode) {
        if (cur.matches(sel)) return cur;
      }
      return null;
    },
    contains(target) {
      for (let cur = target; cur; cur = cur.parentNode) if (cur === el) return true;
      return false;
    },
    querySelectorAll(sel) {
      const parts = sel.split(',').map(p => p.trim()).filter(Boolean);
      const out = [];
      for (const p of parts) {
        if (p.startsWith(':scope >')) {
          const chain = p.slice(':scope >'.length).split('>').map(x => x.trim()).filter(Boolean);
          let frontier = [el];
          for (const seg of chain) {
            const next = [];
            for (const f of frontier) {
              for (const ch of f.children) {
                if (matchSingle(ch, seg)) next.push(ch);
              }
            }
            frontier = next;
          }
          for (const n of frontier) if (!out.includes(n)) out.push(n);
        } else {
          const walk = node => {
            for (const ch of node.children) {
              if (matchSingle(ch, p) && !out.includes(ch)) out.push(ch);
              walk(ch);
            }
          };
          walk(el);
        }
      }
      return out;
    },
    querySelector(sel) {
      return el.querySelectorAll(sel)[0] || null;
    },
    dispatchEvent(ev) {
      if (el._doc) el._doc._dispatch(el, ev);
    },
    addEventListener() {},
    removeEventListener() {},
    getBoundingClientRect: () => ({ top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0 }),
    scrollTo() {},
  };
  for (const ch of children) el.appendChild(ch);
  return el;
}

function setDocRecursive(node, doc) {
  node._doc = doc;
  for (const ch of node.children || []) setDocRecursive(ch, doc);
}

function makeStorage() {
  const data = new Map();
  let setError = null;
  let getError = null;
  const store = {
    _data: data,
    setSetError(err) { setError = err; },
    setGetError(err) { getError = err; },
    getItem(k) {
      if (getError) throw getError;
      return data.has(k) ? data.get(k) : null;
    },
    setItem(k, v) {
      if (setError) throw setError;
      data.set(k, String(v));
    },
    removeItem(k) { data.delete(k); },
    clear() { data.clear(); },
  };
  return store;
}

function makeDoc(attrs = {}) {
  const html = makeEl('html', attrs);
  const body = makeEl('body');
  html.appendChild(body);
  const captureListeners = new Map();
  const pendingTimeouts = [];
  const doc = {
    documentElement: html,
    body,
    scrollingElement: html,
    _pendingTimeouts: pendingTimeouts,
    addEventListener(type, fn, capture) {
      if (!captureListeners.has(type)) captureListeners.set(type, []);
      captureListeners.get(type).push({ fn, capture: !!capture });
    },
    removeEventListener(type, fn) {
      const list = captureListeners.get(type);
      if (!list) return;
      const idx = list.findIndex(x => x.fn === fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    _dispatch(target, ev) {
      if (!ev.target) ev.target = target;
      if (!ev.preventDefault) ev.preventDefault = () => { ev.defaultPrevented = true; };
      const list = captureListeners.get(ev.type) || [];
      for (const entry of list.slice()) entry.fn(ev);
    },
    _queueToggle(target) {
      pendingTimeouts.push(() => doc._dispatch(target, { type: 'toggle', target }));
    },
    click(target, detail = 1) {
      doc._dispatch(target, { type: 'click', target, detail, preventDefault() {} });
    },
    flush() {
      let guard = 0;
      while (pendingTimeouts.length) {
        assert.ok(++guard < 200, 'toggle queue did not drain');
        const fn = pendingTimeouts.shift();
        fn();
      }
    },
    querySelector: sel => body.querySelector(sel),
    querySelectorAll: sel => body.querySelectorAll(sel),
    createElement: tag => makeEl(tag),
  };
  setDocRecursive(html, doc);
  return doc;
}

function makePanelFixture(panelId, entryId, opts = {}) {
  const articleAttrs = { class: opts.historical ? 'wb-entry panel historical' : 'wb-entry panel', 'data-entry': entryId };
  if (panelId) articleAttrs['data-panel'] = panelId;
  const panelAttrs = { class: 'entry-panel', 'data-key': opts.dataKey || (opts.historical ? `entry:${entryId}:history` : `entry:${entryId}`) };
  if (panelId && !opts.historical) panelAttrs.id = panelId;
  if (opts.open) panelAttrs['data-open'] = '';
  const head = makeEl('button', { type: 'button', class: 'entry-panel-head', 'aria-expanded': String(!!opts.open) }, [
    makeEl('span', { class: 'entry-recap' }),
    makeEl('span', { class: 'wb-panel-updated', hidden: true }),
  ]);
  const chev = makeEl('button', { type: 'button', class: 'pchev', 'aria-expanded': String(!!opts.open) });
  const tools = makeEl('span', { class: 'entry-panel-tools' }, [chev]);
  const body = makeEl('div', { class: 'entry-body', hidden: !opts.open });
  const panel = makeEl('div', panelAttrs, [head, tools, body]);
  const article = makeEl('article', articleAttrs, [panel]);
  return { article, panel, head, chev, body, badge: head.querySelector('.wb-panel-updated') };
}

function makeDetailsFixture(key, cls = 'tdoc', open = false) {
  const sum = makeEl('summary');
  const det = makeEl('details', Object.assign({ class: cls, 'data-key': key }, open ? { open: true } : {}), [sum]);
  return { det, sum };
}

function loadStreamPanels(opts = {}) {
  const doc = opts.doc || makeDoc(opts.htmlAttrs || { 'data-rid': 'session-a' });
  const localStorage = opts.localStorage || makeStorage();
  const sessionStorage = opts.sessionStorage || makeStorage();
  const win = {
    document: doc,
    localStorage,
    setTimeout(fn) { doc._pendingTimeouts.push(fn); },
    getComputedStyle: () => ({ overflowY: 'visible', visibility: 'visible', direction: 'ltr', paddingTop: '0', getPropertyValue: () => '' }),
    getSelection: () => ({ isCollapsed: true }),
    Event: class { constructor(t) { this.type = t; } },
  };
  if (opts.sessionStorageGetter) {
    Object.defineProperty(win, 'sessionStorage', { get: opts.sessionStorageGetter, configurable: true });
  } else {
    win.sessionStorage = sessionStorage;
  }
  const panelHelpers = extractBlock(streamSrc, '  function isPanelOpen(p)', '  window.wbPanel = ');
  const wbPanelLine = '  window.wbPanel = { isOpen: isPanelOpen, setOpen: setPanelOpen };\n';
  const kitSrc = extractBlock(streamPanelsSrc, '  function panelStateKit(win)', '\n  var kit = viewKit(window);');
  const discSrc = extractBlock(streamPanelsSrc, '  function disclosureKit(win)', '\n  var disclosure = disclosureKit(window);');

  const ctx = vm.createContext({
    window: win,
    document: doc,
    Event: win.Event,
    Map, Set, Array, Object, String, Number, Math, JSON, RegExp, Error,
  });
  ctx.window.wbHistory = {};
  vm.runInContext(
    panelHelpers + wbPanelLine + kitSrc + '\nvar panelState = panelStateKit(window);\n' + discSrc + '\nvar disclosure = disclosureKit(window);\n' +
    'window.wbHistory = {\n' +
    '  disclosure: disclosure,\n' +
    '  restorePanel: function (p) { if (!panelState) return false; var h = panelState.restore(p); return !!(h && panelState.hasRecord(p)); },\n' +
    '  panelToggle: function (p) { return !!panelState && panelState.toggle(p); }\n' +
    '};',
    ctx
  );
  return {
    ctx,
    win,
    doc,
    localStorage,
    sessionStorage,
    panelState: ctx.panelState,
    disclosure: ctx.disclosure,
    isPanelOpen: ctx.isPanelOpen,
    setPanelOpen: ctx.setPanelOpen,
  };
}

function loadDashboardDisclosure(sp, opts = {}) {
  const doc = sp.doc;
  const openState = opts.openState || {};
  const shutBacking = opts.shutBacking || new Map();
  const constants = dashSrc.match(/var SHUT_KEY = [^\n]+;/)[0];
  const migrate = dashSrc.match(/if \(load\(SHUT_OLD\) !== null\)[^\n]+/)[0];
  const clickListener = extractBlock(dashSrc, '  doc.addEventListener("click", function (e) {\n    var t = e && e.target;', '  doc.addEventListener("toggle", function (e) {');
  const toggleListener = dashSrc.match(/doc\.addEventListener\("toggle", function \(e\) \{\n[\s\S]*?\n  \}, true\);/)[0];
  const fns = [
    'isPanel', 'wbPanelApi', 'isFold', 'foldOpen', 'setFoldOpen',
    'shutId', 'shutList', 'shutHas', 'shutPut', 'isPeer', 'openKey',
    'syncTurnAria', 'restoreOpenOne', 'restoreOpen', 'forgetOpen',
  ].map(name => extractFn(dashSrc, name)).join('\n');

  const ctx = vm.createContext({
    window: sp.win,
    doc,
    document: doc,
    rid: doc.documentElement.getAttribute('data-rid') || 'session-a',
    openState,
    PEER_KEY: 'ws.dashboard.peer.',
    railSets: null,
    load: k => shutBacking.has(k) ? shutBacking.get(k) : null,
    save: (k, v) => { if (v === null) shutBacking.delete(k); else shutBacking.set(k, String(v)); },
    q: (sel, el) => (el || doc.body).querySelectorAll(sel),
    Array, Object, String, Number, JSON, RegExp, Map, Set,
  });
  vm.runInContext(constants + '\n' + migrate + '\n' + fns + '\n' + clickListener + '\n' + toggleListener, ctx);
  return {
    ctx,
    openState,
    shutBacking,
    setRid: r => { ctx.rid = r; },
    clearShutCache: () => { vm.runInContext('shutSet = null;', ctx); },
    restoreOpenOne: ctx.restoreOpenOne,
    restoreOpen: ctx.restoreOpen,
    forgetOpen: ctx.forgetOpen,
    setFoldOpen: ctx.setFoldOpen,
    shutPut: ctx.shutPut,
    shutHas: ctx.shutHas,
    shutId: ctx.shutId,
    openKey: ctx.openKey,
  };
}

// 1. Dynamic data-rid scope isolation across in-place swapSession in both disclosure and panelStateKit
test('dynamic data-rid scope isolates disclosure and panelStateKit across in-place swapSession', () => {
  const sp = loadStreamPanels({ htmlAttrs: { 'data-rid': 'session-a' } });
  const aPanel = makePanelFixture('p1', 'e1', { open: true });
  const aHist = makePanelFixture('', 'e1', { historical: true, open: false });
  sp.doc.body.appendChild(aPanel.article);
  sp.doc.body.appendChild(aHist.article);

  assert.equal(sp.disclosure.keyOf(aPanel.panel), 'session-a/panel:p1');
  assert.equal(sp.disclosure.keyOf(aHist.panel), 'session-a/entry:e1:history');

  // Fold p1 and open e1:history in session-a.
  sp.panelState.intend(aPanel.panel, false);
  sp.setPanelOpen(aPanel.panel, false);
  sp.panelState.toggle(aPanel.panel);
  sp.disclosure.set(sp.disclosure.keyOf(aHist.panel), true);
  sp.doc.flush();

  assert.equal(sp.panelState.hasRecord(aPanel.panel), true);
  assert.equal(sp.disclosure.get('session-a/panel:p1'), false);
  assert.equal(sp.disclosure.get('session-a/entry:e1:history'), true);

  // Simulate in-place swapSession: mutate data-rid without reloading scripts.
  sp.doc.documentElement.setAttribute('data-rid', 'session-b');
  const bPanel = makePanelFixture('p1', 'e1', { open: true });
  const bHist = makePanelFixture('', 'e1', { historical: true, open: false });
  assert.equal(sp.disclosure.keyOf(bPanel.panel), 'session-b/panel:p1');
  assert.equal(sp.disclosure.keyOf(bHist.panel), 'session-b/entry:e1:history');
  assert.equal(sp.disclosure.get(sp.disclosure.keyOf(bPanel.panel)), undefined);
  assert.equal(sp.disclosure.get(sp.disclosure.keyOf(bHist.panel)), undefined);
  assert.equal(sp.panelState.hasRecord(bPanel.panel), false);
  sp.panelState.restore(bPanel.panel);
  assert.equal(sp.isPanelOpen(bPanel.panel), true, 'session-b p1 keeps server default open');

  // Writing under session-b must not collide with session-a.
  sp.disclosure.set(sp.disclosure.keyOf(bPanel.panel), true);
  sp.disclosure.set(sp.disclosure.keyOf(bHist.panel), false);
  assert.equal(sp.disclosure.get('session-a/panel:p1'), false);
  assert.equal(sp.disclosure.get('session-a/entry:e1:history'), true);
  assert.equal(sp.disclosure.get('session-b/panel:p1'), true);
  assert.equal(sp.disclosure.get('session-b/entry:e1:history'), false);

  // Switch back to session-a and verify prior state restores cleanly.
  sp.doc.documentElement.setAttribute('data-rid', 'session-a');
  const aReload = makePanelFixture('p1', 'e1', { open: true });
  assert.equal(sp.panelState.hasRecord(aReload.panel), true);
  sp.panelState.restore(aReload.panel);
  assert.equal(sp.isPanelOpen(aReload.panel), false);

  // Fallback to data-wb-reply when data-rid is absent.
  sp.doc.documentElement.removeAttribute('data-rid');
  sp.doc.documentElement.setAttribute('data-wb-reply', 'standalone-reply');
  assert.equal(sp.disclosure.keyOf(aReload.panel), 'standalone-reply/panel:p1');
});

// 2. LRU CAP = 500 eviction in ws.wb.disclosure.v1
test('ws.wb.disclosure.v1 enforces LRU CAP=500, refreshes recency on set(), and preserves order on reload', () => {
  const sessionStorage = makeStorage();
  const sp = loadStreamPanels({ sessionStorage });
  assert.equal(sp.disclosure.CAP, 500);

  for (let i = 0; i < 500; i++) {
    sp.disclosure.set(`s/k${i}`, i % 2 === 0);
  }
  assert.equal(sp.disclosure.has('s/k0'), true);
  assert.equal(sp.disclosure.get('s/k0'), true);

  // Touch oldest key k0 to refresh its recency, flipping value to false.
  sp.disclosure.set('s/k0', false);
  // Insert 501st key -> should evict k1, keeping k0 and k500.
  sp.disclosure.set('s/k500', true);

  assert.equal(sp.disclosure.has('s/k1'), false, 'oldest untouched key k1 evicted');
  assert.equal(sp.disclosure.get('s/k1'), undefined);
  assert.equal(sp.disclosure.get('s/k0'), false, 'touched key k0 survives with updated value');
  assert.equal(sp.disclosure.get('s/k500'), true, 'newest key k500 present');

  const expected = [];
  for (let i = 2; i < 500; i++) expected.push([`s/k${i}`, i % 2 === 0]);
  expected.push(['s/k0', false], ['s/k500', true]);

  const raw = JSON.parse(sessionStorage.getItem('ws.wb.disclosure.v1'));
  assert.equal(raw.length, 500);
  assert.deepEqual(raw, expected);

  // Reload from sessionStorage preserves exact order and cap.
  const reloaded = loadStreamPanels({ sessionStorage });
  assert.equal(reloaded.disclosure.has('s/k1'), false);
  assert.equal(reloaded.disclosure.get('s/k0'), false);
  assert.equal(reloaded.disclosure.get('s/k500'), true);
  // Inserting one more evicts k2 (the next oldest after reload).
  reloaded.disclosure.set('s/k501', false);
  assert.equal(reloaded.disclosure.has('s/k2'), false);
  const rawAfter = JSON.parse(sessionStorage.getItem('ws.wb.disclosure.v1'));
  assert.equal(rawAfter.length, 500);
  assert.deepEqual(rawAfter.slice(-3), [['s/k0', false], ['s/k500', true], ['s/k501', false]]);

  // Oversized pre-seeded storage trims down to the 500 newest entries on load.
  const overSeed = makeStorage();
  const many = [];
  for (let i = 0; i < 505; i++) many.push([`s/p${i}`, true]);
  overSeed.setItem('ws.wb.disclosure.v1', JSON.stringify(many));
  const trimmed = loadStreamPanels({ sessionStorage: overSeed });
  assert.equal(trimmed.disclosure.has('s/p4'), false);
  assert.equal(trimmed.disclosure.has('s/p5'), true);
  assert.equal(trimmed.disclosure.has('s/p504'), true);
});

// 3. Quota try/catch + in-memory Map fallback + observable lastError + getter throw on init
test('ws.wb.disclosure.v1 catches QuotaExceededError with Map fallback and observable lastError', () => {
  const sessionStorage = makeStorage();
  const sp = loadStreamPanels({ sessionStorage });
  assert.equal(sp.disclosure.lastError, null);

  const quotaErr = new Error('quota exceeded');
  quotaErr.name = 'QuotaExceededError';
  sessionStorage.setSetError(quotaErr);

  assert.doesNotThrow(() => sp.disclosure.set('s/q1', true));
  assert.equal(sp.disclosure.get('s/q1'), true);
  assert.equal(sp.disclosure.has('s/q1'), true);
  assert.equal(sp.disclosure.lastError, quotaErr, 'lastError exposes storage write failure');

  // Successful subsequent set clears lastError and flushes pending Map contents.
  sessionStorage.setSetError(null);
  assert.equal(sp.disclosure.set('s/q2', false), true);
  assert.equal(sp.disclosure.lastError, null, 'lastError clears on successful write');
  assert.deepEqual(JSON.parse(sessionStorage.getItem('ws.wb.disclosure.v1')), [
    ['s/q1', true],
    ['s/q2', false],
  ]);

  // sessionStorage getter throwing on init falls back gracefully to in-memory Map.
  const secErr = new Error('security denied');
  secErr.name = 'SecurityError';
  const degraded = loadStreamPanels({
    sessionStorageGetter() { throw secErr; },
  });
  assert.equal(degraded.disclosure.lastError, secErr);
  assert.equal(degraded.disclosure.set('s/m1', true), true);
  assert.equal(degraded.disclosure.get('s/m1'), true);
  assert.equal(degraded.disclosure.has('s/m1'), true);
  assert.equal(degraded.disclosure.delete('s/m1'), true);
  assert.equal(degraded.disclosure.has('s/m1'), false);
});

// 4. Transient-key exclusion
test('disclosure.keyOf excludes history:*, .rended, .d-turn-live, and .peer', () => {
  const sp = loadStreamPanels({ htmlAttrs: { 'data-rid': 'session-a' } });

  assert.equal(sp.disclosure.keyOf(makeDetailsFixture('history:t1', 'hist').det), null);
  assert.equal(sp.disclosure.keyOf(makePanelFixture('', 'e1', { dataKey: 'history:t1' }).panel), null);
  assert.equal(sp.disclosure.keyOf(makeDetailsFixture('ended:1', 'rended').det), null);
  assert.equal(sp.disclosure.keyOf(makeDetailsFixture('turn:live', 'd-turn-live').det), null);
  assert.equal(sp.disclosure.keyOf(makeDetailsFixture('peer:abc', 'peer').det), null);
  assert.equal(sp.disclosure.keyOf(makeEl('div', { class: 'entry-panel rended', 'data-key': 'entry:e1' })), null);
  assert.equal(sp.disclosure.keyOf(makeEl('div', { class: 'entry-panel d-turn-live', 'data-key': 'entry:e2' })), null);
  assert.equal(sp.disclosure.keyOf(makeEl('div', { class: 'entry-panel peer', 'data-key': 'entry:e3' })), null);

  // Non-transient entries produce valid scoped keys.
  assert.equal(sp.disclosure.keyOf(makePanelFixture('p9', 'e9').panel), 'session-a/panel:p9');
  assert.equal(sp.disclosure.keyOf(makePanelFixture('', 'e9', { historical: true }).panel), 'session-a/entry:e9:history');
  assert.equal(sp.disclosure.keyOf(makeDetailsFixture('doc:alpha', 'tdoc').det), 'session-a/doc:alpha');
});

// 5. 3-tier precedence in restoreOpenOne, virtualRestoreOpen, and disclosure.restore
test('3-tier precedence, Tier 1->2 fallthrough on latest pN, openState-over-shutHas, and missing wbHistory', () => {
  // Helper builds fresh panelState + disclosure + dashboard helpers sharing storage.
  function makeStack(openState = {}) {
    const sp = loadStreamPanels({ htmlAttrs: { 'data-rid': 'session-a' } });
    const dash = loadDashboardDisclosure(sp, { openState });
    return { sp, dash };
  }

  // Tier 1 (ws.whiteboard.panels.v2) beats Tier 2 (ws.wb.disclosure.v1) and Tier 3 (server default).
  {
    const { sp, dash } = makeStack();
    const p = makePanelFixture('p1', 'e1', { open: true });
    sp.doc.body.appendChild(p.article);
    sp.panelState.intend(p.panel, false);
    sp.setPanelOpen(p.panel, false);
    sp.panelState.toggle(p.panel);
    sp.doc.flush();
    // Override Tier 2 to true; Tier 1 folded:true must still win.
    sp.disclosure.set('session-a/panel:p1', true);

    const pDash = makePanelFixture('p1', 'e1', { open: true });
    sp.doc.body.appendChild(pDash.article);
    dash.restoreOpenOne(pDash.panel);
    assert.equal(sp.isPanelOpen(pDash.panel), false, 'Tier 1 wins in restoreOpenOne');

    const pDisc = makePanelFixture('p1', 'e1', { open: true });
    sp.doc.body.appendChild(pDisc.article);
    sp.disclosure.restore(pDisc.panel);
    assert.equal(sp.isPanelOpen(pDisc.panel), false, 'Tier 1 wins in disclosure.restore');
  }

  // Tier 1 absent -> restorePanel clears unread badge and returns false, falling through to Tier 2.
  {
    const { sp, dash } = makeStack();
    const p = makePanelFixture('p2', 'e2', { open: true });
    p.badge.hidden = false;
    p.article.classList.add('wb-panel-pending');
    sp.doc.body.appendChild(p.article);
    sp.disclosure.set('session-a/panel:p2', false);

    assert.equal(sp.win.wbHistory.restorePanel(p.panel), false, 'restorePanel returns false when Tier 1 has no record');
    assert.equal(p.badge.hidden, true, 'restorePanel clears unread badge even with no record');
    assert.equal(p.article.classList.contains('wb-panel-pending'), false);
    assert.equal(sp.isPanelOpen(p.panel), true, 'restorePanel alone leaves server default untouched');

    dash.restoreOpenOne(p.panel);
    assert.equal(sp.isPanelOpen(p.panel), false, 'restoreOpenOne falls through to Tier 2 disclosure');

    const p2 = makePanelFixture('p2', 'e2', { open: true });
    sp.doc.body.appendChild(p2.article);
    sp.disclosure.restore(p2.panel);
    assert.equal(sp.isPanelOpen(p2.panel), false, 'disclosure.restore falls through to Tier 2');
  }

  // Tier 1b (shutHas) beats Tier 2 (disclosure=true), and openState beats shutHas.
  {
    const { sp, dash } = makeStack();
    const pShut = makePanelFixture('p3', 'e3', { open: true });
    sp.doc.body.appendChild(pShut.article);
    dash.shutPut('session-a/panel:p3', true);
    sp.disclosure.set('session-a/panel:p3', true);
    dash.restoreOpenOne(pShut.panel);
    assert.equal(sp.isPanelOpen(pShut.panel), false, 'Tier 1b shutHas beats Tier 2 disclosure');

    // openState beats shutHas (panel_shut_test.go:103-112).
    const pOpen = makePanelFixture('p4', 'e4', { open: false });
    sp.doc.body.appendChild(pOpen.article);
    dash.shutPut('session-a/panel:p4', true);
    dash.openState['k:panel:p4'] = true;
    dash.restoreOpenOne(pOpen.panel);
    assert.equal(sp.isPanelOpen(pOpen.panel), true, 'openState beats shutHas');
  }

  // virtualRestoreOpen follows the same Tier 1 -> Tier 1b -> Tier 2 -> Tier 3 order.
  {
    const { sp, dash } = makeStack();
    const vCtx = vm.createContext({
      window: sp.win,
      doc: sp.doc,
      openState: dash.openState,
      openKey: dash.openKey,
      isPanel: dash.ctx.isPanel,
      shutHas: dash.shutHas,
      shutId: dash.shutId,
      wbPanelApi: () => sp.win.wbPanel,
      Object,
    });
    vm.runInContext(extractFn(virtualSrc, 'virtualRestoreOpen'), vCtx);

    const topic = makeEl('section', { class: 'topic', 'data-topic': 'vt' });
    const p1 = makePanelFixture('p10', 'e10', { open: true });
    const p2 = makePanelFixture('p11', 'e11', { open: true });
    const p3 = makePanelFixture('p12', 'e12', { open: false });
    const p4 = makePanelFixture('p13', 'e13', { open: true });
    topic.appendChild(p1.article);
    topic.appendChild(p2.article);
    topic.appendChild(p3.article);
    topic.appendChild(p4.article);
    sp.doc.body.appendChild(topic);

    // p10: Tier 1 folded wins over Tier 2 true
    sp.panelState.intend(p1.panel, false);
    sp.setPanelOpen(p1.panel, false);
    sp.panelState.toggle(p1.panel);
    sp.doc.flush();
    sp.setPanelOpen(p1.panel, true);
    sp.doc.flush();
    sp.disclosure.set('session-a/panel:p10', true);

    // p11: Tier 1 absent, Tier 2 false wins over server-open true
    sp.disclosure.set('session-a/panel:p11', false);

    // p12: Tier 1b shutHas vs openState=true -> openState wins
    dash.shutPut('session-a/panel:p12', true);
    dash.openState['k:panel:p12'] = true;

    // p13: Tier 1b shutHas wins over Tier 2 true
    dash.shutPut('session-a/panel:p13', true);
    sp.disclosure.set('session-a/panel:p13', true);

    vCtx.virtualRestoreOpen(topic, [
      { key: 'entry:e10', id: 'p10', idx: 0, open: true },
      { key: 'entry:e11', id: 'p11', idx: 1, open: true },
      { key: 'entry:e12', id: 'p12', idx: 2, open: false },
      { key: 'entry:e13', id: 'p13', idx: 3, open: true },
    ], { stashed: true });

    assert.equal(sp.isPanelOpen(p1.panel), false, 'virtualRestoreOpen: Tier 1 wins');
    assert.equal(sp.isPanelOpen(p2.panel), false, 'virtualRestoreOpen: Tier 1 absent falls through to Tier 2');
    assert.equal(sp.isPanelOpen(p3.panel), true, 'virtualRestoreOpen: openState beats shutHas');
    assert.equal(sp.isPanelOpen(p4.panel), false, 'virtualRestoreOpen: shutHas beats Tier 2');
  }

  // Graceful behavior when window.wbHistory is absent or lacks .disclosure.
  {
    const { sp, dash } = makeStack();
    const det = makeDetailsFixture('doc:grace', 'tdoc', false).det;
    const pnl = makePanelFixture('p99', 'e99', { open: true }).panel;
    sp.doc.body.appendChild(det);
    sp.doc.body.appendChild(pnl);

    const saved = sp.win.wbHistory;
    delete sp.win.wbHistory;
    assert.doesNotThrow(() => dash.restoreOpenOne(det));
    assert.doesNotThrow(() => dash.restoreOpenOne(pnl));
    assert.doesNotThrow(() => dash.forgetOpen(sp.doc.body));
    sp.win.wbHistory = { restorePanel: () => false };
    assert.doesNotThrow(() => dash.restoreOpenOne(det));
    assert.doesNotThrow(() => dash.restoreOpenOne(pnl));
    assert.doesNotThrow(() => dash.forgetOpen(sp.doc.body));
    sp.win.wbHistory = saved;
  }
});

// 6. Non-persistence of server defaults
test('first sight, restore, and capture never persist server defaults to any store', () => {
  const sp = loadStreamPanels({ htmlAttrs: { 'data-rid': 'session-a' } });
  const dash = loadDashboardDisclosure(sp);
  const openP = makePanelFixture('p1', 'e1', { open: true });
  const closedP = makePanelFixture('p2', 'e2', { open: false });
  const openD = makeDetailsFixture('doc:open', 'tdoc', true).det;
  const closedD = makeDetailsFixture('doc:closed', 'tdoc', false).det;
  [openP.article, closedP.article, openD, closedD].forEach(n => sp.doc.body.appendChild(n));

  sp.panelState.restore(openP.panel);
  sp.panelState.restore(closedP.panel);
  sp.disclosure.restore(sp.doc.body);
  dash.restoreOpen(sp.doc.body);
  sp.panelState.capture(sp.doc.body);
  sp.doc.flush();

  assert.equal(sp.sessionStorage.getItem('ws.wb.disclosure.v1'), null);
  assert.equal(sp.localStorage.getItem('ws.whiteboard.panels.v2'), null);
  assert.equal(dash.shutBacking.has('ws.dashboard.panelshut.v2'), false);
  assert.deepEqual(Object.keys(dash.openState), []);
});

// 7. Programmatic <details> toggle suppression vs explicit user <details> toggle
test('programmatic <details> toggles are suppressed while explicit user toggles and summary clicks persist true/false', () => {
  const sp = loadStreamPanels({ htmlAttrs: { 'data-rid': 'session-a' } });
  const dash = loadDashboardDisclosure(sp);
  const { det, sum } = makeDetailsFixture('doc:t1', 'tdoc', false);
  sp.doc.body.appendChild(det);

  // setFoldOpen sets _wbProgToggle -> toggle event writes nothing.
  dash.setFoldOpen(det, true);
  assert.equal(det.open, true);
  sp.doc.flush();
  assert.equal(sp.disclosure.has('session-a/doc:t1'), false);
  assert.equal('k:doc:t1' in dash.openState, false);

  // setPanelOpen sets _wbProgToggle -> toggle event writes nothing.
  sp.setPanelOpen(det, false);
  assert.equal(det.open, false);
  sp.doc.flush();
  assert.equal(sp.disclosure.has('session-a/doc:t1'), false);
  assert.equal('k:doc:t1' in dash.openState, false);

  // virtualRestoreOpen sets _wbProgToggle -> toggle event writes nothing.
  const vCtx = vm.createContext({
    window: sp.win,
    doc: sp.doc,
    openState: dash.openState,
    openKey: dash.openKey,
    isPanel: dash.ctx.isPanel,
    shutHas: dash.shutHas,
    shutId: dash.shutId,
    wbPanelApi: () => sp.win.wbPanel,
    Object,
  });
  vm.runInContext(extractFn(virtualSrc, 'virtualRestoreOpen'), vCtx);
  const wrap = makeEl('section', { class: 'topic', 'data-topic': 'vt' }, [det]);
  sp.doc.body.appendChild(wrap);
  vCtx.virtualRestoreOpen(wrap, [{ key: 'doc:t1', id: '', idx: 0, open: true }]);
  sp.doc.flush();
  assert.equal(det.open, true);
  assert.equal(sp.disclosure.has('session-a/doc:t1'), false);
  assert.equal('k:doc:t1' in dash.openState, false);

  // Explicit user toggle writes true on open and false on close (never deleting).
  det.open = false;
  sp.doc.flush();
  assert.equal(sp.disclosure.get('session-a/doc:t1'), false);
  assert.equal(dash.openState['k:doc:t1'], false);

  // A pending _wbProgToggle is cleared when the user clicks <summary>.
  det._wbProgToggle = { open: true };
  sp.doc.click(sum);
  assert.equal(det._wbProgToggle, undefined, 'capture summary click clears pending _wbProgToggle');
  det.open = true;
  sp.doc.flush();
  assert.equal(sp.disclosure.get('session-a/doc:t1'), true);
  assert.equal(dash.openState['k:doc:t1'], true);
  assert.equal(sp.disclosure.has('session-a/doc:t1'), true);

  // M2: on dashboard pages (data-rid present), disclosureKit does not bind a duplicate click listener;
  // dashboard.js owns clearing _wbProgToggle on summary clicks.
  const dashOnly = loadStreamPanels({ htmlAttrs: { 'data-rid': 'session-b' } });
  const dd = makeDetailsFixture('doc:dash-only', 'tdoc', false);
  dashOnly.doc.body.appendChild(dd.det);
  dd.det._wbProgToggle = { open: true };
  dashOnly.doc.click(dd.sum);
  assert.deepEqual(dd.det._wbProgToggle, { open: true }, 'M2: disclosureKit skips duplicate click listener when data-rid is present');

  // Standalone stream-panels.js toggle listener (no data-rid) obeys the same guard.
  const standalone = loadStreamPanels({ htmlAttrs: { 'data-wb-reply': 'solo' } });
  const sd = makeDetailsFixture('doc:solo', 'tdoc', false);
  standalone.doc.body.appendChild(sd.det);
  standalone.setPanelOpen(sd.det, true);
  standalone.doc.flush();
  assert.equal(standalone.disclosure.has('solo/doc:solo'), false);
  sd.det.open = false;
  standalone.doc.flush();
  assert.equal(standalone.disclosure.get('solo/doc:solo'), false);
  sd.det._wbProgToggle = { open: true };
  standalone.doc.click(sd.sum);
  assert.equal(sd.det._wbProgToggle, undefined, 'M2: standalone disclosureKit clears _wbProgToggle on summary click');
  sd.det.open = true;
  standalone.doc.flush();
  assert.equal(standalone.disclosure.get('solo/doc:solo'), true);
});

// 8. restoreDisclosures (stream-navigation.js)
test('restoreDisclosures lets disclosure override stale saved.folds while keeping panelState final and system overlap intact', () => {
  const sp = loadStreamPanels({ htmlAttrs: { 'data-rid': 'session-a' } });
  const h = makeEl('div', { class: 'wb-history', 'data-history': 't1' });
  const dClose = makeDetailsFixture('doc:close', 'tdoc', true).det;
  const dOpen = makeDetailsFixture('doc:open', 'tdoc', false).det;
  const hClose = makePanelFixture('', 'e1', { historical: true, open: true }).panel;
  const hOpen = makePanelFixture('', 'e2', { historical: true, open: false }).panel;
  const latestP = makePanelFixture('p5', 'e5', { open: true });
  const sysOverlap = makeEl('details', { class: 'system-run', 'data-key': 'system:e20', 'data-stub': '0' }, [
    makeEl('div', { class: 'wb-entry', 'data-entry': 'e20' }),
    makeEl('div', { class: 'wb-entry', 'data-entry': 'e25' }),
  ]);
  const sysDisc = makeEl('details', { class: 'system-run', 'data-key': 'system:e30', 'data-stub': '0' }, [
    makeEl('div', { class: 'wb-entry', 'data-entry': 'e30' }),
    makeEl('div', { class: 'wb-entry', 'data-entry': 'e35' }),
  ]);
  const sysStubExpand = makeEl('details', { class: 'system-run', 'data-key': 'system:e40', 'data-stub': '1', 'data-entries': 'e40 e41' });
  const sysStubRestored = makeEl('details', { class: 'system-run', 'data-key': 'system:e50', 'data-stub': '1', 'data-entries': 'e50 e51' });
  [dClose, dOpen, hClose, hOpen, latestP.article, sysOverlap, sysDisc, sysStubExpand, sysStubRestored].forEach(n => h.appendChild(n));
  sp.doc.body.appendChild(h);

  // Persist explicit Tier 1 fold on latest p5.
  sp.panelState.intend(latestP.panel, false);
  sp.setPanelOpen(latestP.panel, false);
  sp.panelState.toggle(latestP.panel);
  sp.doc.flush();
  sp.setPanelOpen(latestP.panel, true);
  sp.doc.flush();

  // Explicit disclosure overrides (including explicit false closes).
  sp.disclosure.set('session-a/doc:close', false);
  sp.disclosure.set('session-a/doc:open', true);
  sp.disclosure.set('session-a/entry:e1:history', false);
  sp.disclosure.set('session-a/entry:e2:history', true);
  sp.disclosure.set('session-a/panel:p5', true);
  sp.disclosure.set('session-a/system:e30', false);
  sp.disclosure.set('session-a/system:e40', true);
  sp.disclosure.set('session-a/system:e50', true);

  const restoreFoldCalls = [];
  const expandFoldCalls = [];
  const navCtx = vm.createContext({
    window: sp.win,
    isPanelOpen: sp.isPanelOpen,
    setPanelOpen: sp.setPanelOpen,
    panelState: sp.panelState,
    rangeFlights: new Map(),
    isStub: fold => fold.getAttribute('data-stub') === '1',
    stubIDs: fold => (fold.getAttribute('data-entries') || '').split(' ').filter(Boolean),
    rangeEntries: fold => fold.querySelectorAll('.wb-entry'),
    primaryIDs: nodes => nodes.map(n => n.getAttribute('data-entry')).filter(Boolean),
    foldBounds: fold => {
      const ids = fold.querySelectorAll('.wb-entry').map(n => n.getAttribute('data-entry')).filter(id => /^e[1-9][0-9]*$/.test(id || ''));
      return ids.length ? { first: +ids[0].slice(1), last: +ids[ids.length - 1].slice(1) } : null;
    },
    restoreFold: fold => {
      restoreFoldCalls.push(fold.getAttribute('data-key'));
      if (fold === sysStubRestored) {
        fold.appendChild(makeEl('div', { class: 'wb-entry', 'data-entry': 'e50' }));
        return true;
      }
      return false;
    },
    expandFold: fold => { expandFoldCalls.push(fold.getAttribute('data-key')); },
    Map, Array,
  });
  vm.runInContext(
    extractFn(streamNavSrc, 'restoreSystems') + '\n' + extractFn(streamNavSrc, 'restoreDisclosures'),
    navCtx
  );

  // Stale saved.folds disagree with explicit disclosure and Tier 1.
  const saved = {
    folds: [
      ['doc:close', true],
      ['doc:open', false],
      ['entry:e1:history', true],
      ['entry:e2:history', false],
      ['entry:e5', true],
      // Coalesced system range [18, 22] overlaps sysOverlap [20, 25].
      ['system:e18', { first: 18, last: 22, stub: false, open: true, show: false }],
      ['system:e30', { first: 30, last: 35, stub: false, open: true, show: false }],
    ],
  };
  const changed = navCtx.restoreDisclosures(h, saved);
  // Drain queued toggle events and verify programmatic replay wrote nothing extra.
  sp.doc.flush();

  assert.equal(changed, true, 'M7: stub restoration mutating children reports changed=true');
  assert.equal(dClose.open, false, 'explicit false disclosure overrides stale saved.folds true on <details>');
  assert.equal(dOpen.open, true, 'explicit true disclosure overrides stale saved.folds false on <details>');
  assert.equal(sp.isPanelOpen(hClose), false, 'explicit false disclosure overrides stale saved.folds true on :history');
  assert.equal(sp.isPanelOpen(hOpen), true, 'explicit true disclosure overrides stale saved.folds false on :history');
  assert.equal(sp.isPanelOpen(latestP.panel), false, 'Tier 1 panelState remains final for latest pN');
  assert.equal(sysOverlap.open, true, 'coalesced system: [first,last] overlap still opens when no disclosure entry exists');
  assert.equal(sp.disclosure.has('session-a/system:e20'), false, 'programmatic restoreSystems open must not pollute disclosure');
  assert.equal(sysDisc.open, false, 'explicit disclosure false overrides coalesced system: saved open');
  assert.deepEqual(restoreFoldCalls, ['system:e40', 'system:e50'], 'M7: stubbed system-run folds with dv===true call restoreFold');
  assert.deepEqual(expandFoldCalls, ['system:e40'], 'M7: expandFold invoked only when restoreFold returns false');
  assert.equal(sysStubExpand.open, true, 'M7: stubbed system-run with dv===true opens via expandFold');
  assert.equal(sysStubRestored.open, true, 'M7: stubbed system-run with dv===true opens via restoreFold');
});

// 9. forgetOpen ((11070)=a)
test('forgetOpen clears non-panel <details> from openState and disclosure while preserving session-opened entry panels', () => {
  const sp = loadStreamPanels({ htmlAttrs: { 'data-rid': 'session-a' } });
  const dash = loadDashboardDisclosure(sp);
  const topic = makeEl('section', { class: 'topic closed', 'data-topic': 'closed-t' });
  const tdoc = makeDetailsFixture('doc:closed', 'tdoc', true).det;
  const sx = makeDetailsFixture('item:closed-1', 'sx', true).det;
  const latestP = makePanelFixture('p7', 'e7', { open: true }).panel;
  const histP = makePanelFixture('', 'e8', { historical: true, open: true }).panel;
  [tdoc, sx, latestP, histP].forEach(n => topic.appendChild(n));
  sp.doc.body.appendChild(topic);

  dash.openState['k:doc:closed'] = true;
  dash.openState['k:item:closed-1'] = true;
  dash.openState['k:panel:p7'] = true;
  dash.openState['k:entry:e8:history'] = true;

  sp.disclosure.set('session-a/doc:closed', true);
  sp.disclosure.set('session-a/item:closed-1', true);
  sp.disclosure.set('session-a/panel:p7', true);
  sp.disclosure.set('session-a/entry:e8:history', true);

  dash.forgetOpen(topic);

  assert.equal('k:doc:closed' in dash.openState, false, 'tdoc removed from openState');
  assert.equal('k:item:closed-1' in dash.openState, false, 'sx removed from openState');
  assert.equal(sp.disclosure.has('session-a/doc:closed'), false, 'tdoc removed from ws.wb.disclosure.v1');
  assert.equal(sp.disclosure.has('session-a/item:closed-1'), false, 'sx removed from ws.wb.disclosure.v1');

  assert.equal(dash.openState['k:panel:p7'], true, 'latest pN preserved in openState');
  assert.equal(dash.openState['k:entry:e8:history'], true, 'historical panel preserved in openState');
  assert.equal(sp.disclosure.get('session-a/panel:p7'), true, 'latest pN preserved in ws.wb.disclosure.v1');
  assert.equal(sp.disclosure.get('session-a/entry:e8:history'), true, 'historical panel preserved in ws.wb.disclosure.v1');
});

// 10. Batched deleteMany and O(1) idempotent tailKey set
test('deleteMany batches multiple removals into one sessionStorage write and idempotent tail set skips redundant writes', () => {
  const backing = makeStorage();
  let writeCount = 0;
  let failNext = false;
  const sessionStorage = {
    getItem(k) { return backing.getItem(k); },
    setItem(k, v) {
      writeCount++;
      if (failNext) {
        failNext = false;
        throw new Error('QuotaExceededError');
      }
      backing.setItem(k, v);
    },
    removeItem(k) { backing.removeItem(k); },
  };
  const sp = loadStreamPanels({ htmlAttrs: { 'data-rid': 'session-a' }, sessionStorage });

  sp.disclosure.set('session-a/doc:1', true);
  sp.disclosure.set('session-a/doc:2', true);
  sp.disclosure.set('session-a/doc:3', false);
  assert.equal(writeCount, 3, 'initial distinct writes persist once each');

  // Idempotent repeat of tailKey skips redundant serialize/write.
  sp.disclosure.set('session-a/doc:3', false);
  assert.equal(writeCount, 3, 'idempotent set on tailKey avoids redundant write');

  // Changing tailKey value persists once.
  sp.disclosure.set('session-a/doc:3', true);
  assert.equal(writeCount, 4, 'changing tailKey value writes once');

  // After a storage error, repeating tailKey retries persistence.
  failNext = true;
  sp.disclosure.set('session-a/doc:4', true);
  assert.equal(writeCount, 5);
  assert.ok(sp.disclosure.lastError, 'lastError records quota failure');
  sp.disclosure.set('session-a/doc:4', true);
  assert.equal(writeCount, 6, 'tailKey retry after lastError attempts persistence');
  assert.equal(sp.disclosure.lastError, null, 'successful retry clears lastError');

  // deleteMany with unknown keys performs zero writes.
  assert.equal(sp.disclosure.deleteMany(['session-a/missing-1', 'session-a/missing-2']), false);
  assert.equal(writeCount, 6, 'deleteMany no-op avoids sessionStorage write');

  // deleteMany removes multiple keys including tailKey in one write.
  assert.equal(sp.disclosure.deleteMany(['session-a/doc:1', 'session-a/doc:2', 'session-a/doc:4']), true);
  assert.equal(writeCount, 7, 'deleteMany batches all removals into a single write');
  assert.equal(sp.disclosure.has('session-a/doc:1'), false);
  assert.equal(sp.disclosure.has('session-a/doc:2'), false);
  assert.equal(sp.disclosure.has('session-a/doc:4'), false);
  assert.equal(sp.disclosure.get('session-a/doc:3'), true);
});
