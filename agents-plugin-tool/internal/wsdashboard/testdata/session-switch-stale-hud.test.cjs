// Session-switch cleanup and error paths.
'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const assetsDir = path.join(__dirname, '..', 'assets');
const tmplSrc = fs.readFileSync(path.join(assetsDir, 'dashboard.tmpl'), 'utf8');
const composerCssSrc = fs.readFileSync(path.join(assetsDir, 'dashboard-composer.css'), 'utf8');

const scopeSrc = readAssetSource('wsdashboard', 'dashboard-session-scope.js');
const layoutSrc = readAssetSource('wsdashboard', 'dashboard-layout-phase.js');
const animSrc = readAssetSource('wsdashboard', 'dashboard-animation.js');
const hudSrc = readAssetSource('wsdashboard', 'dashboard-hud.js');
const statusSrc = readAssetSource('wsdashboard', 'dashboard-composer-status.js');
const resetSrc = readAssetSource('wsdashboard', 'dashboard-session-reset.js');
const swapSrc = readAssetSource('wsdashboard', 'dashboard-session-swap.js');
const lifeSrc = readAssetSource('wsdashboard', 'dashboard-lifecycle.js');
const convSrc = readAssetSource('wsdashboard', 'dashboard-conversation.js');
const leadsSrc = readAssetSource('wsdashboard', 'dashboard-leads.js');
const wpSrc = readAssetSource('wsdashboard', 'dashboard-workpanel.js');
const gitSrc = readAssetSource('wsdashboard', 'dashboard-git.js');
const gpSrc = readAssetSource('wsdashboard', 'dashboard-gitpage.js');
const wtSrc = readAssetSource('wsdashboard', 'dashboard-gitpage-wt.js');

function extractFn(src, name) {
  const at = src.indexOf('  function ' + name + '(');
  assert.ok(at >= 0, 'function ' + name + ' missing');
  const end = src.indexOf('\n  }\n', at);
  assert.ok(end > at, 'function ' + name + ' end missing');
  return src.slice(at, end + 4);
}

function splitClasses(s) {
  return String(s || '').trim().split(/\s+/).filter(Boolean);
}

function makeEl(tag = 'div', cls = '', text = '') {
  const el = {
    nodeType: 1,
    tagName: String(tag).toUpperCase(),
    className: cls,
    attrs: Object.create(null),
    dataset: Object.create(null),
    children: [],
    listeners: Object.create(null),
    _text: text ? String(text) : '',
    hidden: false,
    disabled: false,
    open: false,
    tabIndex: -1,
    value: '',
    title: '',
    scrollTop: 0,
    offsetWidth: 140,
    offsetHeight: 32,
    clientHeight: 32,
    parentNode: null,
    style: {
      width: '',
      height: '',
      transition: '',
      transform: '',
      animationDelay: '',
      setProperty(k, v) { this[k] = String(v); },
      removeProperty(k) { const prev = this[k] || ''; delete this[k]; return prev; },
      getPropertyValue(k) { return this[k] || ''; },
    },
    get classList() {
      return {
        contains(k) { return splitClasses(el.className).includes(k); },
        add(...ks) {
          const set = new Set(splitClasses(el.className));
          for (const k of ks) if (k) set.add(k);
          el.className = [...set].join(' ');
        },
        remove(...ks) {
          const drop = new Set(ks);
          el.className = splitClasses(el.className).filter(k => !drop.has(k)).join(' ');
        },
        toggle(k, force) {
          const has = this.contains(k);
          const on = force === undefined ? !has : !!force;
          if (on) this.add(k); else this.remove(k);
          return on;
        },
      };
    },
    get textContent() {
      if (el.children.length) return el._text + el.children.map(c => c.textContent || '').join('');
      return el._text;
    },
    set textContent(v) {
      el._text = v == null ? '' : String(v);
      el.children.forEach(c => { c.parentNode = null; });
      el.children = [];
    },
    get innerHTML() {
      return el._innerHTML != null ? el._innerHTML : el.textContent;
    },
    set innerHTML(v) {
      el._innerHTML = String(v || '');
      if (v === '') el.children = [];
    },
    get childNodes() { return el.children; },
    get firstChild() { return el.children[0] || null; },
    get firstElementChild() { return el.children.find(c => c.nodeType === 1) || null; },
    get lastElementChild() {
      for (let i = el.children.length - 1; i >= 0; i--) if (el.children[i].nodeType === 1) return el.children[i];
      return null;
    },
    get nextSibling() {
      if (!el.parentNode) return null;
      const i = el.parentNode.children.indexOf(el);
      return i >= 0 ? el.parentNode.children[i + 1] || null : null;
    },
    get nextElementSibling() { return el.nextSibling; },
    get previousSibling() {
      if (!el.parentNode) return null;
      const i = el.parentNode.children.indexOf(el);
      return i > 0 ? el.parentNode.children[i - 1] || null : null;
    },
    get parentElement() { return el.parentNode; },
    get isConnected() {
      let cur = el;
      while (cur && cur.parentNode) cur = cur.parentNode;
      return !!(cur && cur._isRoot);
    },
    setAttribute(k, v) {
      el.attrs[k] = String(v);
      if (k === 'id') el.id = String(v);
      if (k === 'class') el.className = String(v);
    },
    getAttribute(k) {
      if (k === 'id' && el.id) return el.id;
      if (k === 'class') return el.className;
      return Object.prototype.hasOwnProperty.call(el.attrs, k) ? el.attrs[k] : null;
    },
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(el.attrs, k); },
    removeAttribute(k) { delete el.attrs[k]; },
    toggleAttribute(k, force) {
      const on = force === undefined ? !el.hasAttribute(k) : !!force;
      if (on) el.setAttribute(k, ''); else el.removeAttribute(k);
      return on;
    },
    appendChild(child) { return el.insertBefore(child, null); },
    insertBefore(child, ref) {
      if (child && child.isFrag) {
        const items = child.children.slice();
        items.forEach(c => el.insertBefore(c, ref));
        return child;
      }
      if (child.parentNode) child.remove();
      const idx = ref ? el.children.indexOf(ref) : -1;
      if (idx >= 0) el.children.splice(idx, 0, child);
      else el.children.push(child);
      child.parentNode = el;
      return child;
    },
    replaceChild(next, old) {
      const idx = el.children.indexOf(old);
      if (idx < 0) return old;
      if (next.parentNode) next.remove();
      old.parentNode = null;
      next.parentNode = el;
      el.children[idx] = next;
      return old;
    },
    remove() {
      if (!el.parentNode) return;
      const arr = el.parentNode.children;
      const idx = arr.indexOf(el);
      if (idx >= 0) arr.splice(idx, 1);
      el.parentNode = null;
    },
    contains(x) {
      if (x === el) return true;
      return el.children.some(c => c && c.contains && c.contains(x));
    },
    addEventListener(k, fn) { (el.listeners[k] ||= []).push(fn); },
    removeEventListener(k, fn) {
      const list = el.listeners[k];
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    focus() { el.focused = true; },
    getClientRects() { return el.hidden ? [] : [{ width: el.offsetWidth, height: el.offsetHeight }]; },
    getBoundingClientRect() { return { left: 100, top: 20, right: 240, bottom: 52, width: el.offsetWidth, height: el.offsetHeight }; },
    matches(sel) { return matchSelector(el, sel); },
    closest(sel) {
      let cur = el;
      while (cur && cur.nodeType === 1) {
        if (matchSelector(cur, sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    },
    querySelectorAll(sel) {
      const parts = sel.split(',').map(s => s.trim()).filter(Boolean);
      const out = [];
      (function walk(node) {
        for (const c of node.children || []) {
          if (c.nodeType === 1) {
            if (parts.some(p => matchChain(c, p, el))) out.push(c);
            walk(c);
          }
        }
      })(el);
      return out;
    },
    querySelector(sel) {
      return el.querySelectorAll(sel)[0] || null;
    },
  };
  return el;
}

function matchSimple(el, part) {
  if (!el || el.nodeType !== 1) return false;
  let rest = part.trim();
  if (!rest || rest === '*') return true;
  if (rest.startsWith(':scope')) rest = rest.slice(6);
  const idM = rest.match(/^([a-zA-Z0-9_-]*)#([a-zA-Z0-9_-]+)/);
  if (idM) {
    if (idM[1] && el.tagName !== idM[1].toUpperCase()) return false;
    if (el.id !== idM[2]) return false;
    rest = rest.slice(idM[0].length);
  }
  const tagM = rest.match(/^([a-zA-Z0-9_-]+)/);
  if (tagM) {
    if (el.tagName !== tagM[1].toUpperCase()) return false;
    rest = rest.slice(tagM[0].length);
  }
  const classes = [...rest.matchAll(/\.([a-zA-Z0-9_-]+)/g)].map(m => m[1]);
  if (classes.some(c => !splitClasses(el.className).includes(c))) return false;
  const attrs = [...rest.matchAll(/\[([^\]=]+)(?:="([^"]*)")?\]/g)];
  for (const a of attrs) {
    if (!el.hasAttribute(a[1])) return false;
    if (a[2] !== undefined && el.getAttribute(a[1]) !== a[2]) return false;
  }
  return true;
}

function matchSelector(el, sel) {
  return sel.split(',').some(s => matchSimple(el, s.trim()));
}

function matchChain(el, chain, scopeRoot) {
  const tokens = chain.replace(/\s*>\s*/g, ' > ').trim().split(/\s+/);
  let i = tokens.length - 1, cur = el;
  if (!matchSimple(cur, tokens[i])) return false;
  i--;
  while (i >= 0) {
    if (tokens[i] === '>') {
      i--;
      cur = cur.parentNode;
      const want = tokens[i] === ':scope' ? cur === scopeRoot : matchSimple(cur, tokens[i]);
      if (!cur || !want) return false;
      i--;
    } else {
      cur = cur.parentNode;
      while (cur && !matchSimple(cur, tokens[i])) cur = cur.parentNode;
      if (!cur) return false;
      i--;
    }
  }
  return true;
}

function makeFakeDoc(rootEl) {
  const byId = Object.create(null);
  const body = makeEl('body', 'dash live');
  body.parentNode = rootEl;
  rootEl._isRoot = true;
  rootEl.children = [body];
  const listeners = Object.create(null);
  function reg(el) {
    if (el && el.id) byId[el.id] = el;
    (el.children || []).forEach(reg);
    return el;
  }
  const doc = {
    body,
    timeline: { currentTime: 1000 },
    hidden: false,
    visibilityState: 'visible',
    title: 'A',
    activeElement: null,
    querySelector: s => body.querySelector(s),
    querySelectorAll: s => body.querySelectorAll(s),
    contains: x => rootEl.contains(x),
    createElement: tag => makeEl(tag),
    createElementNS: (_ns, tag) => makeEl(tag),
    createTextNode: txt => ({ nodeType: 3, textContent: String(txt || ''), parentNode: null, remove() {} }),
    createDocumentFragment() {
      const f = makeEl('fragment');
      f.isFrag = true;
      return f;
    },
    addEventListener(k, fn) { (listeners[k] ||= []).push(fn); },
    removeEventListener() {},
    dispatchEvent() { return true; },
    _listeners: listeners,
    _register: reg,
    _byId: byId,
    $: id => byId[id] || body.querySelector('#' + id),
    getElementById: id => byId[id] || body.querySelector('#' + id),
  };
  return doc;
}

test('template and CSS define borderless tonal #agloading pill without :has()', () => {
  assert.ok(tmplSrc.includes('<div id="agloading" class="agview agloading" aria-hidden="true"><span class="spin"></span></div>'),
    'dashboard.tmpl adds #agloading .spin inside #agisland');
  assert.match(composerCssSrc, /\.agisland\[data-mode="loading"\]\s*\{[^}]*width:\s*48px;[^}]*height:\s*30px;[^}]*border-radius:\s*999px;/);
  assert.match(composerCssSrc, /\.dgrid\.live > \.agisland\[data-mode="loading"\]\s*\{[^}]*background:\s*color-mix\(in srgb, var\(--wb-fg\) 7%, var\(--wb-card\)\);[^}]*box-shadow:\s*none;/);
  assert.ok(composerCssSrc.includes('.agisland:not([data-mode="loading"]) > .agloading *, .agisland:not([data-mode="loading"]) > .agloading *::before, .agisland:not([data-mode="loading"]) > .agloading *::after { animation-play-state: paused !important; }'),
    'CSS pauses .agloading animations outside data-mode="loading"');
  assert.ok(composerCssSrc.includes('.agisland[data-mode="loading"] > .agloading'),
    'CSS reveals .agloading during data-mode="loading"');
});

test('resetSession enters #agisland loading spinner, applySwap+bootSession renders lazy stub synchronously, and swap failures clear loading', async () => {
  const root = makeEl('html');
  root.setAttribute('data-rid', 'A');
  root.setAttribute('data-mode', 'live');
  root.setAttribute('data-frame', '1');
  root.setAttribute('data-kind', 'live-full');
  const doc = makeFakeDoc(root);

  const convo = makeEl('div', 'convo ap-on'); convo.id = 'convo';
  const entries = makeEl('div', 'r-entries'); entries.id = 'r-entries';
  const convlive = makeEl('div', 'r-convlive'); convlive.id = 'r-convlive';
  const clive = makeEl('div', 'conv clive');
  clive.setAttribute('data-phase', 'thinking');
  clive.setAttribute('data-sub', '2');
  clive.setAttribute('data-bg', '1');
  clive.setAttribute('data-monitors', '1');
  convlive.appendChild(clive);
  convo.appendChild(entries); convo.appendChild(convlive);

  const island = makeEl('div', 'agisland'); island.id = 'agisland';
  island.setAttribute('data-mode', 'compact');
  island.style.width = '180px'; island.style.height = '48px';
  island.style.setProperty('--ag-cw', '180px');
  island.style.setProperty('--ag-ch', '48px');
  const compact = makeEl('div', 'agview agcompact'); compact.id = 'agcompact';
  const scroll = makeEl('div', 'hud-tree-scroll');
  const canvas = makeEl('div', 'hud-canvas');
  const lines = makeEl('svg', 'hud-lines');
  const roots = makeEl('div', 'hud-roots');
  canvas.appendChild(lines); canvas.appendChild(roots);
  scroll.appendChild(canvas); compact.appendChild(scroll);
  const idle = makeEl('div', 'agview agidle'); idle.id = 'agidle';
  const loading = makeEl('div', 'agview agloading'); loading.id = 'agloading';
  loading.setAttribute('aria-hidden', 'true');
  loading.appendChild(makeEl('span', 'spin'));
  const pop = makeEl('div', 'agpop'); pop.id = 'agpop'; pop.hidden = true;
  const rTree = makeEl('div', 'r-tree'); rTree.id = 'r-tree';
  pop.appendChild(rTree);
  const pin = makeEl('button', 'agpin'); pin.id = 'agpin'; pin.setAttribute('aria-pressed', 'true');
  const close = makeEl('button', 'agclose'); close.id = 'agclose';
  pop.appendChild(pin); pop.appendChild(close);
  island.appendChild(compact); island.appendChild(idle); island.appendChild(loading); island.appendChild(pop);

  const tooltip = makeEl('div', 'hud-tooltip'); tooltip.id = 'hud-tooltip';
  const ibadge = makeEl('button', 'ibadge busy'); ibadge.id = 'ibadge'; ibadge.hidden = false;
  ibadge.appendChild(makeEl('span', 'ilabel', 'Stop'));
  const sbadge = makeEl('button', 'sbadge'); sbadge.id = 'sbadge'; sbadge.hidden = false;
  sbadge.appendChild(makeEl('span', 'slabel', '2'));
  const bgbadge = makeEl('button', 'bgbadge has-exec'); bgbadge.id = 'bgbadge'; bgbadge.hidden = false;
  bgbadge.appendChild(makeEl('span', 'blabel', '1'));
  const monbadge = makeEl('span', 'bgbadge'); monbadge.id = 'monbadge'; monbadge.hidden = false;
  monbadge.appendChild(makeEl('span', 'blabel', '1'));
  const steerAllBtn = makeEl('button', 'd-convo-steer-all'); steerAllBtn.id = 'convo-steer-all-btn'; steerAllBtn.hidden = false;
  const board = makeEl('div', 'bcol'); board.id = 'r-board';

  [convo, island, tooltip, ibadge, sbadge, bgbadge, monbadge, steerAllBtn, board].forEach(el => {
    doc.body.appendChild(el);
    doc._register(el);
  });

  const store = new Map([['ws.dashboard.agpop.pin', '1']]);
  const regions = { tree: rTree, entries, convlive, board };
  const fetches = [];
  const shPosts = [];
  const replaced = [];
  let reloaded = 0;
  let treeIdleCalls = 0;

  function setLazyTree(id, rootsPayload) {
    rTree.innerHTML = '';
    rTree.children = [];
    const agSrc = makeEl('div', 'ag-source');
    agSrc.setAttribute('data-lazy-tree', '1');
    agSrc.setAttribute('data-sub', String(rootsPayload.length));
    agSrc.setAttribute('data-subdeep', '0');
    const dataEl = makeEl('script', 'ag-hud-data', JSON.stringify({ lead: 'coord', completed: 0, folded: 0, observationEnded: 0, peers: 0, roots: rootsPayload }));
    agSrc.appendChild(dataEl);
    rTree.appendChild(agSrc);
  }
  setLazyTree('A', [{ id: 'a1', label: 'alpha', harness: 'codex', state: 'thinking' }]);

  const nop = () => {};
  const ctx = {
    console, Promise, Object, Array, Map, Set, Number, String, JSON, Date, Math, Error, CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o && o.detail; } },
    AbortController,
    setTimeout, clearTimeout,
    requestAnimationFrame: () => 1, cancelAnimationFrame: () => {},
    SVGNS: 'http://www.w3.org/2000/svg',
    doc, document: doc, root, isMacPlatform: false, rid: 'A', worktree: '', framed: true, mode: 'live', hostedPage: false, handedPage: false,
    $: id => doc.$(id),
    q: (sel, inside) => (inside || doc).querySelectorAll(sel),
    region: name => regions[name] || null,
    wsT: (k, ...args) => k + (args.length ? ':' + args.join(',') : ''),
    wsTn: (k, n, c) => k + ':' + (c || n),
    load: k => (store.has(k) ? store.get(k) : null),
    save: (k, v) => { if (v == null) store.delete(k); else store.set(k, String(v)); },
    pinned: () => false, pinConvo: () => {}, pauseDocFrames: () => {}, mountFramesPaced: () => {},
    showRegions: () => {}, pageHidden: () => false, shUnstage: () => {},
    shPost: (t, d) => shPosts.push([t, d]),
    connect: () => {}, stopMainStream: () => {}, boardSeed: () => {}, tickTimes: () => {},
    fmtTimes: () => {}, mermaid: () => {}, math: () => {}, startDraftRecovery: () => {}, tlCount: () => {}, apScan: () => {},
    restoreSessionView: nop, nearTop: nop, revealPanes: nop, restoreOpen: nop,
    bindCapsuleNotes: nop, boardBoxes: () => [], bandBoard: nop, postDoc: nop, scheduleFrameViewports: nop, boardQ: () => [], boardItem: () => null, mountBoardOverview: nop, boardRestoreReload: nop,
    ConvoScroll: { pinPhased: nop, reset: nop },
    BoardViewport: { reset: nop },
    setLayout: nop, setInput: nop, setExtraMotion: nop, setTab: nop, setCtab: nop,
    gmenu: null, live: true, cardBoard: false, INPUT_KEY: 'in', EXTRA_MOTION_KEY: 'em',
    syncChead: () => {}, shStaged: false, swapBoot: false, swapGen: 0, swapping: false, swapReset: false, modeHash: '', hiddenRegions: {},
    SWAP_ROOT: ['data-rid', 'data-board-incarnation', 'data-can-edit-settings', 'data-handed'], compact: false,
    boardReleaseFrame: 0, swapDotFrame: 0, boardReleaseTimer: 0, swapDotTimer: 0, boardReturnTimer: 0,
    tlHeld: {}, tlPill: 0, tlAsks: -1, tlPerm: 0, tlN: -1, tlBase: null, openState: {}, lead: { cards: {}, answered: {} },
    bootSession: null, onTreeIdle: () => { treeIdleCalls++; },
    history: { state: null, replaceState: (_s, _t, u) => replaced.push(u) },
    location: { replace: u => replaced.push('replace:' + u), reload: () => { reloaded++; } },
    window: {
      addEventListener() {}, innerWidth: 1024, innerHeight: 768,
      WsShell: { src: m => m.path },
    },
    fetch: (url, opts) => new Promise((resolve, reject) => fetches.push({ url, opts, resolve, reject })),
  };
  ctx.bootSession = function () {};
  ctx.window.fetch = ctx.fetch;
  ctx.window.history = ctx.history;
  vm.createContext(ctx);
  vm.runInContext(
    scopeSrc + '\n' + layoutSrc + '\n' + animSrc + '\n' + hudSrc + '\n' + statusSrc + '\n' + resetSrc + '\n' +
    fs.readFileSync(path.join(__dirname, '../assets/dashboard-cancel-journal.js'), 'utf8') + '\n' +
    extractFn(swapSrc, 'prepareCancelLeave') + '\n' +
    extractFn(swapSrc, 'swapCapable') + '\n' +
    extractFn(swapSrc, 'swapSession') + '\n' +
    extractFn(swapSrc, 'swapShown') + '\n' +
    ['swapStepBegin', 'swapStep', 'applySwapContent', 'applySwap'].map(name => extractFn(swapSrc, name)).join('\n') + '\n' +
    extractFn(lifeSrc, 'bootSession') + '\n' +
    extractFn(swapSrc, 'treeLazy') + '\n' +
    'onSessionBoot(onTreeIdle);\n',
    ctx
  );
  const bind = ctx.bindSession;
  ctx.bindSession = boot => { bind(boot); if (boot._roots !== undefined) setLazyTree(ctx.rid, boot._roots); };
  ctx.window.requestAnimationFrame = ctx.requestAnimationFrame;

  // Prime session A HUD + state (plus stale lines, inline sizes, & visible tooltip)
  ctx.agSwapped();
  lines.appendChild(makeEl('path'));
  tooltip.hidden = false;
  island.style.width = '180px'; island.style.height = '48px';
  island.style.setProperty('--ag-cw', '180px');
  island.style.setProperty('--ag-ch', '48px');
  assert.equal(island.getAttribute('data-mode'), 'full', 'pinned session A opens full view');
  assert.equal(pop.hidden, false);
  assert.equal(roots.querySelectorAll('.hud-node').length, 1);

  // 1. resetSession() clears #agpop, HUD nodes/state, inline dimensions, and shows #agisland[data-mode="loading"]
  ctx.resetSession();
  assert.equal(pop.hidden, true, '#agpop closes on resetSession');
  assert.equal(store.get('ws.dashboard.agpop.pin'), '1', 'persisted agpop pin preference is preserved');
  assert.equal(sbadge.getAttribute('aria-expanded'), 'false');
  assert.equal(island.hidden, false, '#agisland shows loading pill immediately during fetch');
  assert.equal(island.getAttribute('data-mode'), 'loading', '#agisland enters data-mode="loading" immediately');
  assert.equal(island.style.width, '', 'stale inline width cleared so loading pill CSS dimensions apply');
  assert.equal(island.style.height, '', 'stale inline height cleared');
  assert.equal(island.style.getPropertyValue('--ag-cw'), '', 'stale --ag-cw cleared');
  assert.equal(roots.children.length, 0, 'stale .hud-roots cleared');
  assert.equal(lines.children.length, 0, 'stale .hud-lines cleared');
  assert.equal(tooltip.hidden, true, '#hud-tooltip hidden on reset');
  assert.ok(loading.querySelector('.spin').style.animationDelay, 'loading .spin runs syncSpinnerPhases');
  assert.equal(ibadge.hidden, true, 'stale interrupt badge hidden on reset');
  assert.equal(bgbadge.classList.contains('has-exec'), false, 'stale bg execution cleared on reset');
  assert.equal(bgbadge.querySelector('.blabel').textContent, 'js.bgtasks:0', 'reset shows the idle bg count');
  assert.equal(monbadge.hidden, true, 'stale monitor badge hidden on reset');
  assert.equal(steerAllBtn.hidden, true, 'stale steer-all button hidden on reset');
  assert.equal(sbadge.querySelector('.slabel').textContent, '0', 'sbadge resets to 0 during switch');

  let materializations = 0;
  ctx.treeMaterialize = () => { materializations++; };
  for (const click of sbadge.listeners.click) click();
  ctx.agOpen(true);
  assert.equal(sbadge.disabled, true);
  assert.equal(materializations, 0);
  assert.equal(island.getAttribute('data-mode'), 'loading');
  assert.equal(pop.hidden, true);
  assert.equal(roots.children.length, 0);

  // 2a. applySwap + bootSession with B's lazyTree stub (1 subagent) projects synchronously BEFORE treeIdle
  store.delete('ws.dashboard.agpop.pin');
  pin.setAttribute('aria-pressed', 'false');
  let projections = 0;
  const project = ctx.hudProject;
  ctx.hudProject = (...args) => { projections++; return project(...args); };
  ctx.applySwap({ v: 1, kind: 'live-full', boot: { rid: 'B', title: 'B', _roots: [{ id: 'b1', label: 'beta', harness: 'claude', state: 'tool' }] } });
  assert.equal(island.hidden, false);
  assert.equal(island.getAttribute('data-mode'), 'compact', 'B with subagents immediately switches from loading to compact');
  assert.equal(roots.querySelectorAll('.hud-node').length, 1);
  assert.equal(roots.querySelector('.hud-node').getAttribute('data-id'), 'b1', 'B renders b1 immediately from lazyTree stub');
  assert.equal(treeIdleCalls, 1);
  assert.equal(projections, 1, 'one HUD projection per swap');
  assert.ok(rTree.querySelector('[data-lazy-tree]'), 'projected before lazy tree materializes');

  assert.equal(sbadge.disabled, false);
  for (const click of sbadge.listeners.click) click();
  assert.equal(pop.hidden, false);
  ctx.agOpen(false);
  ctx.agOpen(true);
  assert.equal(island.getAttribute('data-mode'), 'full');
  assert.equal(roots.querySelector('.hud-node').getAttribute('data-id'), 'b1');
  assert.equal(materializations, 2);

  // 2b. Switching to C with 0 subagents clears loading and hides #agisland cleanly (not stuck in idle)
  ctx.resetSession();
  assert.equal(island.getAttribute('data-mode'), 'loading');
  assert.equal(island.hidden, false);
  ctx.applySwap({ v: 1, kind: 'live-full', boot: { rid: 'C', title: 'C', _roots: [] } });
  assert.equal(island.hidden, true, 'session with zero subagents hides #agisland cleanly instead of stuck in idle or loading');
  assert.equal(island.getAttribute('data-mode'), 'idle');
  assert.equal(sbadge.querySelector('.slabel').textContent, '0');

  function assertTerminalUnlocked() {
    assert.equal(sbadge.disabled, false);
    assert.equal(ctx.agAwaitingBoot, false);
    assert.equal(pop.hidden, true, 'terminal cleanup does not open retained tree');
    const before = materializations;
    ctx.agOpen(true);
    assert.equal(pop.hidden, false, 'direct opens are unlocked');
    assert.equal(materializations, before + 1);
    ctx.agOpen(false);
  }

  // 3a. swapSession failed /fragment fetch exits loading cleanly before location.replace
  ctx.agSwapped();
  ctx.swapSession({ rid: 'D', path: '/s/D' });
  await new Promise(r => setImmediate(r));
  assert.equal(island.getAttribute('data-mode'), 'loading');
  assert.equal(fetches.length, 1);
  fetches.shift().resolve({ ok: false, status: 500, json: async () => ({}) });
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
  assert.notEqual(island.getAttribute('data-mode'), 'loading', 'failed /fragment fetch clears loading mode');
  assert.equal(island.hidden, true);
  assert.equal(replaced.at(-1), 'replace:/s/D');
  assertTerminalUnlocked();

  // 3b. swapSession cancel (!m.rid) exits loading cleanly
  ctx.swapSession({ rid: 'E', path: '/s/E' });
  await new Promise(r => setImmediate(r));
  assert.equal(island.getAttribute('data-mode'), 'loading');
  const canceledFetch = fetches.shift();
  ctx.swapSession({ rid: '' });
  assert.notEqual(island.getAttribute('data-mode'), 'loading', 'cancelled swap exits loading mode');
  await new Promise(r => setImmediate(r));
  assert.equal(reloaded, 1);
  assertTerminalUnlocked();
  canceledFetch.reject(new Error('aborted'));
  await new Promise(r => setImmediate(r));

  // 3c. Superseded swap aborts first fetch without clearing second swap's loading spinner
  ctx.swapSession({ rid: 'F1', path: '/s/F1' });
  await new Promise(r => setImmediate(r));
  const f1 = fetches.shift();
  ctx.swapSession({ rid: 'F2', path: '/s/F2' });
  await new Promise(r => setImmediate(r));
  const f2 = fetches.shift();
  assert.equal(f1.opts.signal.aborted, true, 'resetSession aborts superseded /fragment fetch');
  f1.reject(new Error('AbortError'));
  await new Promise(r => setImmediate(r));
  assert.equal(island.getAttribute('data-mode'), 'loading', 'aborted old swap does not clobber newer loading state');
  assert.equal(sbadge.disabled, true);
  assert.equal(ctx.agAwaitingBoot, true);
  const beforeOpen = materializations;
  ctx.agOpen(true);
  assert.equal(materializations, beforeOpen);
  assert.equal(pop.hidden, true);
  assert.equal(island.getAttribute('data-mode'), 'loading');
  f2.resolve({ ok: true, status: 200, json: async () => ({ v: 1, kind: 'live-full', boot: { rid: 'F2', title: 'F2', _roots: [{ id: 'f2', label: 'zeta', harness: 'agy', state: 'thinking' }] } }) });
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
  assert.equal(island.getAttribute('data-mode'), 'compact');
  assert.equal(roots.querySelector('.hud-node').getAttribute('data-id'), 'f2');
});

test('companion hooks reset #apbox, #qcbox, handedEl, composerPop, #modelhistory-popover, Workpanel, and Git page cleanly without extra idle fetches', async () => {
  const root = makeEl('html');
  root.setAttribute('data-rid', 'A');
  root.setAttribute('data-hosted', '1');
  root.setAttribute('data-can-control', '1');
  const doc = makeFakeDoc(root);

  const banner = makeEl('div', 'banner'); banner.id = 'dash-banner';
  const convo = makeEl('div', 'convo ap-on'); convo.id = 'convo';
  const qcbox = makeEl('div', 'qcbox'); qcbox.id = 'qcbox'; qcbox.hidden = false; qcbox.appendChild(makeEl('div', 'stale-qc'));
  const apbox = makeEl('div', 'apbox'); apbox.id = 'apbox'; apbox.hidden = false; apbox.appendChild(makeEl('div', 'apcard'));
  const rHead = makeEl('div', 'r-head'); rHead.id = 'r-head';
  const rEntries = makeEl('div', 'r-entries'); rEntries.id = 'r-entries';
  const mhBtn = makeEl('button', 'chip modelhistory-trigger'); mhBtn.setAttribute('aria-expanded', 'true');
  const mhTpl = makeEl('template', 'shp-source modelhistory-source'); mhTpl.innerHTML = '<div>A history</div>';
  rEntries.appendChild(mhBtn); rEntries.appendChild(mhTpl);
  const rConvlive = makeEl('div', 'r-convlive'); rConvlive.id = 'r-convlive';
  const rTree = makeEl('div', 'r-tree'); rTree.id = 'r-tree';
  const composerPills = makeEl('div', 'composer-pills'); composerPills.id = 'composer-pills';
  const modelBtn = makeEl('button', 'pill'); modelBtn.setAttribute('data-pop', 'model'); modelBtn.setAttribute('aria-expanded', 'true');
  composerPills.appendChild(modelBtn);

  // Workpanel DOM
  const bgal = makeEl('div', 'bgal'); bgal.id = 'bgal';
  const wpDock = makeEl('div'); wpDock.id = 'wpdock';
  const wpSlot = makeEl('button', 'gal-dot sys wait'); wpSlot.setAttribute('data-sys', 'workpanel');
  wpSlot.setAttribute('aria-label', 'Workpanel; js.drawer.waiting');
  bgal.appendChild(wpSlot); bgal.appendChild(wpDock);
  const wproot = makeEl('section'); wproot.id = 'wproot';
  const wpmemory = makeEl('div'); wpmemory.id = 'wpmemory';
  const wpTodoCount = makeEl('span'); wpTodoCount.setAttribute('data-wp-count', 'todo'); wpTodoCount.textContent = '3/5';
  const wpNotesCnt = makeEl('span'); wpNotesCnt.setAttribute('data-wp-count', 'notes'); wpNotesCnt.textContent = '2';
  const wpChipRepo = makeEl('button', 'wp-lchip'); wpChipRepo.setAttribute('data-layer', 'repo'); wpChipRepo.appendChild(makeEl('em', '', '2'));
  const wpNotesList = makeEl('div'); wpNotesList.id = 'wpnoteslist'; wpNotesList.appendChild(makeEl('article', 'wp-note-row'));
  const wpManualsList = makeEl('div'); wpManualsList.id = 'wpmanualslist'; wpManualsList.appendChild(makeEl('ul'));
  const wpNotesQ = makeEl('input'); wpNotesQ.id = 'wpnotesq'; wpNotesQ.value = 'stale';
  const wpManualsQ = makeEl('input'); wpManualsQ.id = 'wpmanualsq'; wpManualsQ.value = 'stale-m';
  const wpNotesTs = makeEl('span'); wpNotesTs.id = 'wpnotests'; wpNotesTs.textContent = '1m'; wpNotesTs.title = 'old';
  const wpNotesRefresh = makeEl('button'); wpNotesRefresh.id = 'wpnotesrefresh'; wpNotesRefresh.disabled = true;
  const wpProg = makeEl('div'); wpProg.id = 'wpprog'; wpProg.style.transform = 'scaleX(0.6)';
  wproot.appendChild(wpmemory); wproot.appendChild(wpTodoCount); wproot.appendChild(wpNotesCnt);
  wproot.appendChild(wpChipRepo); wproot.appendChild(wpNotesList); wproot.appendChild(wpManualsList);
  wproot.appendChild(wpNotesQ); wproot.appendChild(wpManualsQ); wproot.appendChild(wpNotesTs);
  wproot.appendChild(wpNotesRefresh); wproot.appendChild(wpProg);

  // Git page DOM
  const gitDock = makeEl('div'); gitDock.id = 'gitdock';
  bgal.appendChild(gitDock);
  const gitPage = makeEl('section'); gitPage.id = 'gitpage';
  const gpRef = makeEl('div'); gpRef.id = 'gpref'; gpRef.appendChild(makeEl('span', 'gp-br', 'feat/old'));
  const gpPill = makeEl('button'); gpPill.id = 'gppill'; gpPill.hidden = false;
  const gpPillTx = makeEl('span'); gpPillTx.id = 'gppilltx'; gpPillTx.textContent = 'stale'; gpPill.appendChild(gpPillTx);
  const gpFmini = makeEl('button'); gpFmini.id = 'gpfmini'; gpFmini.hidden = false;
  const gpFminiTx = makeEl('span'); gpFminiTx.id = 'gpfminitx'; gpFminiTx.textContent = 'abc'; gpFmini.appendChild(gpFminiTx);
  const gpWtMode = makeEl('span'); gpWtMode.id = 'gpwtmode';
  const gpWtModeTx = makeEl('span'); gpWtModeTx.id = 'gpwtmodetx';
  const gpScan = makeEl('button'); gpScan.id = 'gpscan'; gpScan.disabled = true; gpScan.setAttribute('data-scan', 'done');
  const gpScanSub = makeEl('span', '', 'Cached or light'); gpScanSub.id = 'gpscansub';
  const gpScanTag = makeEl('span', '', '12 MB'); gpScanTag.id = 'gpscantag';
  const gpEmpty = makeEl('div'); gpEmpty.id = 'gpempty'; gpEmpty.hidden = true;
  const gpToast = makeEl('div'); gpToast.id = 'gptoast'; gpToast.hidden = false;
  const gpWtBtn = makeEl('button'); gpWtBtn.id = 'gpwtbtn'; gpWtBtn.setAttribute('aria-expanded', 'true');
  const gpWtPop = makeEl('div'); gpWtPop.id = 'gpwtpop'; gpWtPop.hidden = false;
  const wtList = makeEl('div'); wtList.id = 'wtlist'; wtList.appendChild(makeEl('div', 'wtrow'));
  const wtCount = makeEl('span'); wtCount.id = 'wtcount'; wtCount.textContent = '1/2';
  const wtNote = makeEl('span'); wtNote.id = 'wtnote'; wtNote.textContent = 'old note';
  const gmsg = makeEl('div'); gmsg.id = 'gmsg'; gmsg.textContent = 'old git msg'; gmsg.hidden = false;
  const glog = makeEl('div'); glog.id = 'glog';
  const glscroll = makeEl('div'); glscroll.id = 'glscroll';
  const glrows = makeEl('div'); glrows.id = 'glrows'; glrows.appendChild(makeEl('div', 'glr'));
  const glcount = makeEl('span'); glcount.id = 'glcount'; glcount.textContent = '5';
  const gitdata = makeEl('div'); gitdata.id = 'gitdata'; gitdata.setAttribute('data-state', 'ok'); gitdata.setAttribute('data-branch', 'branch-A');
  glscroll.appendChild(glrows); glog.appendChild(glscroll);
  [gpRef, gpPill, gpFmini, gpWtMode, gpWtModeTx, gpScan, gpScanSub, gpScanTag, gpEmpty, gpToast, gpWtBtn, gpWtPop, wtList, wtCount, wtNote, gmsg, glog, glcount, gitdata].forEach(n => gitPage.appendChild(n));

  [banner, convo, qcbox, apbox, rHead, rEntries, rConvlive, rTree, composerPills, bgal, wproot, gitPage].forEach(el => {
    doc.body.appendChild(el);
    doc._register(el);
  });

  const regions = { head: rHead, entries: rEntries, convlive: rConvlive, tree: rTree, panels: makeEl('div'), git: gitPage };
  const fetches = [];
  const tkCalls = [];
  let activeSys = 'workpanel';
  let galleryOpen = true;

  const ctx = {
    console, Promise, Object, Array, Map, Set, Number, String, JSON, Date, Math, Error, RegExp, isFinite, encodeURIComponent,
    setTimeout, clearTimeout,
    requestAnimationFrame: () => 1, cancelAnimationFrame: () => {},
    SVGNS: 'http://www.w3.org/2000/svg',
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o && o.detail; } },
    doc, document: doc, root, isMacPlatform: false, rid: 'A', worktree: '', framed: true, mode: 'live', hostedPage: true, handedPage: false, sseOn: true,
    convo,
    $: id => doc.$(id),
    q: (sel, inside) => (inside || doc).querySelectorAll(sel),
    region: name => regions[name] || null,
    wsT: (k, ...a) => k + (a.length ? ':' + a.join(',') : ''),
    wsTn: (k, n, c) => k + ':' + (c || n),
    wsI18n: { lang: 'en' },
    pinned: () => false, pinConvo: () => {}, queuePinConvo: () => {}, fmtTimes: () => {}, mermaid: () => {},
    histReset: () => {}, emitAuditEvent: () => {}, relAgo: () => '1s', glRel: () => '1s', num: n => String(n),
    toast: () => {}, copyText: () => {}, gIcon: () => makeEl('svg'), luIcon: () => makeEl('svg'),
    rpBtn: cls => makeEl('button', cls), rp: { P: null, kind: '' }, railPopClose: () => {}, railPopSync: () => {},
    railPost: () => {}, leadModels: () => ['m1'], leadEfforts: () => ['high'], leadModelLabels: () => ({}),
    permChip: () => {}, permObserved: () => false, permHarness: () => '', subagentClosing: {},
    tkFetch: (url, _b, cb) => tkCalls.push({ url, cb }),
    WsRail: {
      handedNotice: st => st && st.handed ? { command: st.handed } : null,
      popPlace: () => ({ top: 10, left: 10 }),
    },
    window: {
      innerWidth: 1200, innerHeight: 800,
      addEventListener() {},
      WsCards: {
        gallery: () => (galleryOpen ? bgal : null),
        activeSys: () => activeSys,
        onGalleryChange() {},
      },
    },
    fetch: (url, opts) => new Promise((resolve, reject) => fetches.push({ url, opts, resolve, reject })),
  };
  ctx.window.fetch = ctx.fetch;

  const mhStart = convSrc.indexOf('  var modelHistoryPop = null, modelHistoryOpen = false;');
  assert.ok(mhStart > 0);
  ctx._makeEl = makeEl;
  const resetStub =
    'var lead = { st: null, busy: false, again: false, gone: false, key: "", cards: {}, answered: {}, need: null, approvalChanged: false };\n' +
    'function mk(tag, cls, text) { return _makeEl(tag, cls, text); }\n';
  vm.createContext(ctx);
  vm.runInContext(
    scopeSrc + '\n' + resetStub +
    convSrc.slice(mhStart) + '\n' +
    leadsSrc + '\n' +
    wpSrc + '\n' +
    gitSrc + '\n' +
    gpSrc + '\n' +
    wtSrc + '\n' +
    'function _testState() {\n' +
    '  return { modelHistoryOpen, modelHistoryPop, composerPop, quotaState, handedEl, lead, wpNotes, wpManuals, wpOpenNotes, gpRefData, gpLedger, gl, gw };\n' +
    '}\n',
    ctx
  );
  await new Promise(r => setImmediate(r));
  fetches.length = 0;

  // Open popovers + commit window + set stale handedEl & in-flight leadFetch in session A
  vm.runInContext('modelHistoryToggle(doc.querySelector(".modelhistory-trigger"))', ctx);
  vm.runInContext('composerPop.slot = "model"; composerDrawPop(); composerPop.busy = true;', ctx);
  vm.runInContext('lead.st = { id: "A", lead: true, status: "handed_off", handed: "ws resume A" }; handedDraw({ handed: "ws resume A" }); lead.approvalChanged = true;', ctx);
  vm.runInContext('quotaState.busy = true; quotaState.sig = "ready";', ctx);
  vm.runInContext('wpNotes = { layers: [] }; wpManuals = []; wpOpenNotes["repo\\0x"] = true;', ctx);
  vm.runInContext('gwBuild(); gw.back.hidden = false; gw.oid = "deadbeef"; gw.worktree = true; gl.commits = [{ oid: "123" }]; gl.loaded = true;', ctx);
  ctx.leadFetch();
  assert.equal(tkCalls.length, 1);

  let st = ctx._testState();
  assert.equal(st.modelHistoryOpen, true);
  assert.equal(st.modelHistoryPop.hidden, false);
  assert.equal(st.composerPop.portal.hidden, false);
  assert.ok(st.handedEl && st.handedEl.isConnected);
  assert.equal(st.gw.back.hidden, false);

  // Trigger reset hooks as resetSession() does
  ctx.sessionEpoch++;
  ctx.sessionRun(ctx.sessionResetHooks);

  // Late response from A's in-flight leadFetch must be dropped cleanly
  tkCalls.shift().cb(200, { id: 'A', lead: true, status: 'running', approvals: [{ id: 'stale-ap', tool: 'bash' }] });

  st = ctx._testState();
  assert.equal(st.modelHistoryOpen, false, '#modelhistory-popover closes on reset');
  assert.equal(st.modelHistoryPop.hidden, true);
  assert.equal(mhBtn.getAttribute('aria-expanded'), 'false');

  assert.equal(st.composerPop.slot, '', 'composerPop closes on reset');
  assert.equal(st.composerPop.busy, false);
  assert.equal(st.composerPop.portal.hidden, true);
  assert.equal(modelBtn.getAttribute('aria-expanded'), 'false');

  assert.equal(apbox.hidden, true, '#apbox hidden on reset');
  assert.equal(apbox.children.length, 0, '#apbox cleared');
  assert.equal(convo.classList.contains('ap-on'), false, '#convo.ap-on removed');
  assert.equal(qcbox.hidden, true, '#qcbox hidden on reset');
  assert.equal(qcbox.children.length, 0, '#qcbox cleared');
  assert.equal(st.quotaState.sig, '');
  assert.equal(st.quotaState.busy, false);
  assert.equal(st.handedEl, null, 'handedEl cleared on reset');
  assert.equal(doc.querySelector('.handed'), null);
  assert.equal(st.lead.approvalChanged, false);
  assert.equal(Object.keys(st.lead.cards).length, 0);

  assert.equal(st.wpNotes, null, 'Workpanel notes cleared on reset');
  assert.equal(st.wpManuals, null, 'Workpanel manuals cleared on reset');
  assert.equal(Object.keys(st.wpOpenNotes).length, 0);
  assert.equal(wpNotesList.children.length, 0);
  assert.equal(wpManualsList.children.length, 0);
  assert.equal(wpNotesQ.value, '');
  assert.equal(wpManualsQ.value, '');
  assert.equal(wpNotesRefresh.disabled, false);
  assert.equal(wpSlot.classList.contains('wait'), false, 'Workpanel rail wait cleared on reset');

  assert.equal(st.gw.back.hidden, true, 'commit window closed on reset');
  assert.equal(gpWtPop.hidden, true, 'Worktrees popover closed on reset');
  assert.equal(gpRef.children.length, 0, 'Git strip cleared on reset');
  assert.equal(gpPill.hidden, true);
  assert.equal(gpFmini.hidden, true);
  assert.equal(glrows.children.length, 0);
  assert.equal(wtList.children.length, 0);
  assert.equal(gmsg.hidden, true);
  assert.equal(st.gl.commits.length, 0);
  assert.equal(st.gl.loaded, false);

  // Boot B with Workpanel + Git page BOTH hidden -> zero network fetches
  ctx.rid = 'B';
  gitdata.setAttribute('data-branch', 'branch-B');
  galleryOpen = false;
  activeSys = 'board';
  fetches.length = 0;
  ctx.sessionRun(ctx.sessionBootHooks);
  assert.equal(fetches.length, 0, 'hidden Workpanel & Git page issue zero network fetches on session boot');
  assert.ok(gpRef.textContent.includes('branch-B'), 'Git branch strip updates from B #gitdata without network fetch');

  // Boot C with Workpanel visible -> fetches notes cleanly
  ctx.rid = 'C';
  galleryOpen = true;
  activeSys = 'workpanel';
  ctx.sessionRun(ctx.sessionResetHooks);
  fetches.length = 0;
  ctx.sessionRun(ctx.sessionBootHooks);
  assert.equal(fetches.length, 1, 'visible Workpanel loads notes for session C');
  assert.equal(fetches[0].url, '/s/C/notes');

  // Boot D with Git page visible -> fetches git/status, git/log, /git POST, review-ledger for D
  ctx.rid = 'D';
  activeSys = 'git';
  gitdata.setAttribute('data-branch', 'branch-D');
  ctx.sessionRun(ctx.sessionResetHooks);
  fetches.length = 0;
  ctx.sessionRun(ctx.sessionBootHooks);
  // Git transport dispatches in a microtask so concurrent callers share it.
  await Promise.resolve();
  const urls = fetches.map(f => f.url).sort();
  assert.deepEqual(urls, ['/s/D/git', '/s/D/git/log', '/s/D/git/status', '/s/D/review-ledger']);
});


test('late A worktree scan completion leaves B scan controls busy', async () => {
  const scan = makeEl('button');
  const ctx = {
    console, Promise, JSON, Date, rid: 'A', wtSeq: 0, wtLast: null, gpScanning: false,
    wtlist: makeEl(), gpScanSub: 'Cached', gpWtMode: () => {}, wtnote: null,
    gpE: { scan, scansub: makeEl(), scantag: makeEl(), mode: makeEl(), modetx: makeEl() },
    wsT: k => k, wtDraw: () => {}, wtFail: () => {}, wtSize: n => String(n), wsI18n: { lang: 'en' },
  };
  const fetches = [];
  ctx.fetch = url => new Promise(resolve => fetches.push({ url, resolve }));
  ctx.window = ctx;
  vm.createContext(ctx);
  vm.runInContext(scopeSrc + '\n' + extractFn(gitSrc, 'wtGet') + '\n' + extractFn(gitSrc, 'wtLoad') + '\n' + extractFn(gpSrc, 'gpScan'), ctx);
  ctx.gpScan();
  const a = fetches.shift();
  ctx.sessionEpoch++;
  ctx.wtSeq++;
  ctx.gpScanning = false;
  ctx.rid = 'B';
  ctx.gpScan();
  const b = fetches.shift();
  assert.equal(a.url, '/s/A/worktrees');
  assert.equal(b.url, '/s/B/worktrees');
  const busy = () => {
    assert.equal(ctx.gpScanning, true);
    assert.equal(scan.disabled, true);
    assert.equal(scan.getAttribute('aria-busy'), 'true');
    assert.equal(scan.getAttribute('data-scan'), 'busy');
    assert.equal(ctx.gpE.scansub.textContent, 'js.gp.wt.scanning');
    assert.equal(ctx.gpE.mode.getAttribute('data-mode'), 'scanning');
  };
  busy();
  a.resolve({ ok: true, text: async () => JSON.stringify({ worktrees: [] }) });
  await new Promise(r => setImmediate(r));
  busy();
  b.resolve({ ok: true, text: async () => JSON.stringify({ worktrees: [] }) });
  await new Promise(r => setImmediate(r));
  assert.equal(ctx.gpScanning, false);
  assert.equal(scan.disabled, false);
  assert.equal(scan.getAttribute('data-scan'), 'done');
});
