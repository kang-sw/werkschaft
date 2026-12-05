'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const assetsDir = path.join(__dirname, '..', 'assets');
const tablesDir = path.join(__dirname, '..', '..', 'wsi18n', 'tables');
const enTable = JSON.parse(fs.readFileSync(path.join(tablesDir, 'en.json'), 'utf8'));
const koTable = JSON.parse(fs.readFileSync(path.join(tablesDir, 'ko.json'), 'utf8'));

function trFrom(table) {
  return (key, ...args) => {
    const raw = Object.prototype.hasOwnProperty.call(table, key) ? table[key] : key;
    return String(raw).replace(/\{(\d+)\}/g, (m, i) => (args[Number(i)] !== undefined ? String(args[Number(i)]) : m));
  };
}

function createMemoryStorage(seed = {}) {
  const map = new Map(Object.entries(seed));
  return {
    getItem: k => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => { map.set(k, String(v)); },
    removeItem: k => { map.delete(k); },
    dump: () => Object.fromEntries(map)
  };
}

function matchSimpleSelector(node, sel) {
  if (!node || !node.tagName || node.tagName === '#TEXT') return false;
  let rest = sel.trim();
  let tag = '';
  const tagMatch = rest.match(/^([a-zA-Z0-9_-]+)/);
  if (tagMatch) {
    tag = tagMatch[1].toLowerCase();
    rest = rest.slice(tagMatch[0].length);
  }
  if (tag && node.tagName.toLowerCase() !== tag) return false;
  while (rest.length) {
    if (rest.startsWith('.')) {
      const m = rest.match(/^\.([a-zA-Z0-9_-]+)/);
      if (!m || !node.classList.contains(m[1])) return false;
      rest = rest.slice(m[0].length);
    } else if (rest.startsWith('[')) {
      const m = rest.match(/^\[([a-zA-Z0-9_-]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\]\s]+)))?\]/);
      if (!m) return false;
      const attr = m[1];
      const expected = m[2] ?? m[3] ?? m[4];
      let actual;
      if (attr.startsWith('data-')) {
        const camel = attr.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        actual = Object.prototype.hasOwnProperty.call(node.dataset, camel) ? node.dataset[camel] : null;
      } else {
        actual = node.getAttribute(attr);
      }
      if (actual === null || actual === undefined) return false;
      if (expected !== undefined && String(actual) !== expected) return false;
      rest = rest.slice(m[0].length);
    } else {
      return false;
    }
  }
  return true;
}

function matchSelector(node, selector) {
  return selector.split(',').some(part => {
    const tokens = part.trim().split(/\s+/).filter(Boolean);
    if (!tokens.length) return false;
    if (!matchSimpleSelector(node, tokens[tokens.length - 1])) return false;
    let cur = node.parentNode;
    for (let i = tokens.length - 2; i >= 0; i--) {
      while (cur && !matchSimpleSelector(cur, tokens[i])) cur = cur.parentNode;
      if (!cur) return false;
      cur = cur.parentNode;
    }
    return true;
  });
}

function makeFakeDoc() {
  let activeElement = null;
  function makeNode(tag) {
    const setConnected = (node, connected) => {
      if (!node || typeof node !== 'object') return;
      node.isConnected = connected;
      for (const child of node.children || []) setConnected(child, connected);
    };
    const detachChildren = () => {
      for (const child of el.children) {
        if (child.parentNode === el) child.parentNode = null;
        setConnected(child, false);
      }
      el.children = [];
    };
    const add = (child, front = false) => {
      if (!child) return;
      if (typeof child === 'string') child = {tagName:'#TEXT', textContent:child, children:[], parentNode:el};
      else if (child.parentNode) child.parentNode.children = child.parentNode.children.filter(c => c !== child);
      child.parentNode = el;
      setConnected(child, el.isConnected);
      if (front) el.children.unshift(child);
      else el.children.push(child);
    };
    const el = {
      tagName: tag.toUpperCase(),
      _className: '',
      _value: '',
      _text: '',
      dataset: {},
      attrs: {},
      children: [],
      listeners: {},
      style: { setProperty() {} },
      disabled: false,
      checked: false,
      offsetWidth: 100,
      offsetHeight: 26,
      hidden: false,
      parentNode: null,
      isConnected: true,
      tabIndex: 0,
      get className() { return el._className; },
      set className(v) { el._className = String(v || ''); },
      get textContent() {
        if (el.tagName === '#TEXT') return el._text;
        if (!el.children.length) return el._text;
        return el.children.map(c => c.textContent).join('');
      },
      set textContent(v) {
        detachChildren();
        el._text = v === undefined || v === null ? '' : String(v);
      },
      get value() { return el._value; },
      set value(v) { el._value = v === undefined || v === null ? '' : String(v); },
      get options() {
        return el.tagName === 'SELECT' ? el.querySelectorAll('option') : [];
      },
      get lastChild() { return el.children[el.children.length - 1] || null; },
      getBoundingClientRect: () => el._rect || ({ left: 0, right: 100, top: 0, bottom: 26, width: el.tagName === 'ASIDE' ? 360 : 100, height: el.tagName === 'ASIDE' ? 400 : 26 }),
      scrollHeight: tag === 'aside' ? 400 : 26,
      remove() {
        if (el.parentNode) el.parentNode.children = el.parentNode.children.filter(c => c !== el);
        el.parentNode = null;
        setConnected(el, false);
      },
      classList: {
        add(...cls) {
          const cur = new Set(el._className.split(/\s+/).filter(Boolean));
          cls.forEach(c => { if (c) cur.add(c); });
          el._className = [...cur].join(' ');
        },
        remove(...cls) {
          const cur = new Set(el._className.split(/\s+/).filter(Boolean));
          cls.forEach(c => cur.delete(c));
          el._className = [...cur].join(' ');
        },
        toggle(c, force) {
          const has = this.contains(c);
          const want = force === undefined ? !has : !!force;
          if (want) this.add(c);
          else this.remove(c);
          return want;
        },
        contains(c) { return el._className.split(/\s+/).filter(Boolean).includes(c); }
      },
      setAttribute(k, v) {
        if (k === 'class') el._className = String(v);
        else el.attrs[k] = String(v);
      },
      getAttribute(k) {
        if (k.startsWith('data-')) return el.dataset[k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase())] ?? null;
        if (k === 'class') return el._className || null;
        return Object.prototype.hasOwnProperty.call(el.attrs, k) ? el.attrs[k] : null;
      },
      removeAttribute(k) { delete el.attrs[k]; },
      hasAttribute(k) { return Object.prototype.hasOwnProperty.call(el.attrs, k); },
      append(...nodes) {
        nodes.forEach(child => add(child));
        if (el.tagName === 'SELECT' && !el._value) {
          const first = el.options[0];
          if (first) el._value = first.value;
        }
      },
      prepend(...nodes) {
        for (let i = nodes.length - 1; i >= 0; i--) add(nodes[i], true);
      },
      replaceChildren(...nodes) {
        detachChildren();
        el._text = '';
        el.append(...nodes);
      },
      addEventListener(type, fn) { (el.listeners[type] ||= []).push(fn); },
      removeEventListener(type, fn) {
        if (!el.listeners[type]) return;
        el.listeners[type] = el.listeners[type].filter(f => f !== fn);
      },
      dispatchEvent(evt) {
        const event = Object.assign({ target: el, preventDefault() {}, stopPropagation() {} }, evt);
        let cur = el;
        while (cur) {
          for (const fn of (cur.listeners && cur.listeners[event.type]) || []) fn(event);
          if (!event.bubbles) break;
          cur = cur.parentNode;
        }
        return true;
      },
      click() { el.dispatchEvent({ type: 'click', bubbles: true }); },
      contains(other) {
        return el === other || el.children.some(c => typeof c.contains === 'function' && c.contains(other));
      },
      closest(selector) {
        let cur = el;
        while (cur) {
          if (matchSelector(cur, selector)) return cur;
          cur = cur.parentNode;
        }
        return null;
      },
      querySelectorAll(selector) {
        const out = [];
        const walk = node => {
          for (const child of node.children || []) {
            if (matchSelector(child, selector)) out.push(child);
            walk(child);
          }
        };
        walk(el);
        return out;
      },
      querySelector(selector) { return el.querySelectorAll(selector)[0] || null; },
      focus() { activeElement = el; }
    };
    return el;
  }
  const doc = {
    get activeElement() { return activeElement; },
    body: makeNode('body'),
    documentElement: makeNode('html'),
    querySelector(selector) { return this.body.querySelector(selector); },
    createElement: makeNode,
    createTextNode: text => { const node = makeNode('#text'); node.textContent = text; return node; },
    createElementNS: (_, tag) => makeNode(tag),
    listeners: {},
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(e) { for (const fn of [...(this.listeners[e.type] || [])]) fn(e); }
  };
  return { doc, makeNode };
}

function buildView(routing, scope = 'global', callerHarness = 'claude', leadHarness = callerHarness, unavailable = {}) {
  const storedNodes = (routing && routing.nodes) || {};
  const defaultsByNode = {
    explore: {},
    implement: {},
    review: {},
    'ticket-impl': { '*': 'implement:*' },
    'ticket-explore': { '*': 'explore:*' },
    'worker-supervisor-triage': {},
    'worker-supervisor-alert': {}
  };
  const kinds = {
    explore: 'group',
    implement: 'group',
    review: 'group',
    'ticket-impl': 'role',
    'ticket-explore': 'role',
    'worker-supervisor-triage': 'role',
    'worker-supervisor-alert': 'role'
  };
  const allNames = [...Object.keys(kinds), ...Object.keys(storedNodes).filter(n => !(n in kinds))];
  const rawNodes = {};
  for (const name of allNames) {
    const def = defaultsByNode[name] || {};
    const ov = storedNodes[name];
    const ptrs = Object.assign({}, def, ov || {});
    rawNodes[name] = {
      name,
      kind: kinds[name] || 'user',
      size: name === 'worker-supervisor-triage' ? 'small' : name === 'worker-supervisor-alert' ? 'medium' : kinds[name] === 'role' ? 'large' : '',
      pointers: ptrs,
      defaults: def,
      overrides: ov
    };
  }
  const bundles = Object.entries((routing && routing.bundles) || {}).map(([name, b]) => ({
    name, ...b, inbound: [], route: { token: name, harness: b.harness, model: b.model }
  }));

  function resolve(name, size) {
    let cur = name;
    let curSize = size;
    const hops = [];
    for (let i = 0; i < 8; i++) {
      const n = rawNodes[cur];
      if (!n) return { token: name + ':' + size, size, error: 'dangling node ' + cur, hops };
      const exact = n.pointers[curSize];
      const ptr = exact !== undefined ? exact : n.pointers['*'];
      const via = exact !== undefined ? 'exact' : 'default';
      if (!ptr) {
        hops.push({ from: cur + ':' + curSize, to: curSize, via: 'fallthrough' });
        const bare = scope === 'project' && routing?.bare?.[curSize];
        if (bare && !bare.startsWith('@') && bare.includes('.')) {
          const [h, sz] = bare.split('.'), next = sz === '*' ? curSize : sz;
          hops.push({ from: curSize, to: h + '.' + next, via: 'bare' });
          return { token: name + ':' + size, size, resolved: next, harness: h, model: h + '-model', hops };
        }
        hops.push({ from: curSize, to: callerHarness + '.' + curSize, via: 'caller' });
        return {
          token: name + ':' + size, size, resolved: curSize,
          harness: callerHarness, model: 'claude-sonnet', caller_fallthrough: true, hops
        };
      }
      if (ptr.startsWith('@')) {
        const [target, sz] = ptr.split('.');
        const next = sz === '*' ? curSize : sz, h = target === '@caller' ? callerHarness : leadHarness;
        hops.push({from: cur + ':' + curSize, to: h + '.' + next, via: target});
        return {token:name + ':' + size, size, resolved:next, harness:h, model:h + '-model', hops};
      }
      if (ptr.includes(':')) {
        const [to, sz] = ptr.split(':');
        const next = sz === '*' ? curSize : sz;
        hops.push({ from: cur + ':' + curSize, to: to + ':' + next, via });
        cur = to;
        curSize = next;
        continue;
      }
      if (ptr.includes('.')) {
        const [h, sz] = ptr.split('.');
        const next = sz === '*' ? curSize : sz;
        hops.push({ from: cur + ':' + curSize, to: h + '.' + next, via });
        return { token: name + ':' + size, size, resolved: next, harness: h, model: h + '-model', hops };
      }
      hops.push({ from: cur + ':' + curSize, to: ptr, via });
      const bundle = bundles.find(b => b.name === ptr);
      if (!bundle) return { token: name + ':' + size, size, error: 'dangling bundle ' + ptr, hops };
      const slot = bundle.slots ? bundle.slots[curSize] : bundle;
      if (!slot) {
        hops.push({from: ptr, to: callerHarness + '.' + curSize, via: 'caller_sink'});
        return {token: name + ':' + size, size, bundle: ptr, harness: callerHarness, model: 'fallback-model', hops};
      }
      return { token: name + ':' + size, size, bundle: ptr, harness: slot.harness, model: slot.model, hops };
    }
    return { token: name + ':' + size, size, error: 'hop limit' };
  }

  const nodes = allNames.map(name => {
    const n = rawNodes[name];
    const edges = [];
    const ptrKeys = Object.keys(n.pointers);
    if (!n.pointers['*']) edges.push({ selector: '*', kind: 'caller', to: callerHarness, size: '*' });
    for (const sel of ptrKeys) {
      const t = n.pointers[sel];
      if (!t) continue;
      if (t.startsWith('@')) {
        const [kind, sz] = t.split('.');
        edges.push({selector:sel, target:t, kind, to:kind === '@caller' ? callerHarness : leadHarness, size:sz});
      } else if (t.includes(':')) {
        const [to, sz] = t.split(':');
        edges.push({ selector: sel, target: t, kind: 'node', to, size: sz, dangling: !rawNodes[to] });
      } else if (t.includes('.')) {
        const [to, sz] = t.split('.');
        edges.push({ selector: sel, target: t, kind: 'harness', to, size: sz });
      } else {
        edges.push({ selector: sel, target: t, kind: 'bundle', to: t, dangling: !bundles.some(b => b.name === t) });
      }
    }
    return {
      name: n.name, kind: n.kind, size: n.size, pointers: n.pointers, defaults: n.defaults,
      shadows_global_bundle: bundles.some(b => b.name === n.name),
      overrides: n.overrides, edges, depth: n.kind === 'role' ? 2 : 1, inbound: [],
      routes: ['small', 'medium', 'large', 'xlarge'].map(s => resolve(name, s))
    };
  });

  const inbound = {};
  for (const n of nodes) {
    for (const e of n.edges) {
      if (e.kind === 'node') (inbound[e.to] ||= []).push(n.name + ' ' + e.selector);
    }
  }
  for (const n of nodes) n.inbound = inbound[n.name] || [];

  // The real backend currently checks availability independently of caller:
  // no production backend sets crossHarnessRefusal (ticket decision 2311).
  function availability(route) {
    if (route && unavailable[route.harness]) route.unavailable = unavailable[route.harness];
    return route;
  }
  nodes.forEach(n => n.routes.forEach(availability));
  bundles.forEach(b => {
    b.route = availability(b.route);
    if (b.slots) b.routes = ['small', 'medium', 'large', 'xlarge'].map(size => {
      const slot = b.slots[size];
      return availability(slot ? {token: b.name + ':' + size, size, harness: slot.harness, model: slot.model}
        : {token: b.name + ':' + size, size, harness: callerHarness, model: 'fallback-model',
          hops: [{from: b.name, to: callerHarness + '.' + size, via: 'caller_sink'}]});
    });
  });
  return {
    scope,
    unavailable,
    stored: routing && Object.keys(routing).length ? routing : undefined,
    inherits: scope === 'project' && !(routing && Object.keys(routing).length),
    bare: scope === 'project' ? ['small', 'medium', 'large', 'xlarge'].map(size => {
      const pointer = routing?.bare?.[size] || '';
      const [target, sz] = pointer.split('.'), resolved = sz === '*' ? size : sz || size;
      const dynamic = !pointer || target.startsWith('@');
      const h = target === '@lead' ? leadHarness : dynamic ? callerHarness : target;
      return {size, pointer, effective: pointer, route: availability({token: size, size, resolved, harness: h,
        model: h + '-model', caller_fallthrough: !pointer,
        hops: [{from: size, to: h + '.' + resolved, via: dynamic ? target || 'caller' : 'bare'}]})};
    }) : undefined,
    harness: callerHarness,
    lead_harness: leadHarness,
    harnesses: ['claude', 'codex', 'agy', 'werk'],
    sizes: ['small', 'medium', 'large', 'xlarge'],
    max_hops: 8,
    routing: routing || {},
    revision: 'rev-1',
    collisions: [],
    nodes,
    bundles
  };
}

async function mountEditor({ unavailable = {}, viewError = '', descriptions = {}, table = enTable, scope = 'global', editable = true, storedGlobal = null, storedProject = null, sessionStorageSeed = {}, sessionHarness = '', callerState = {}, storedCaller = '', storedLead = '', canOpenScope, openScope, openTransfer, failScope, selection, workspaceName, globalContextWorktree, snapshotPath, scopeHref, projectOverride, viewPath } = {}) {
  const { doc } = makeFakeDoc();
  const sessionStorage = createMemoryStorage(sessionStorageSeed);
  const localStorage = createMemoryStorage({'ws.settings.tierCaller': storedCaller, 'ws.settings.tierLead': storedLead});
  const storageWrites = [];
  const storageSet = localStorage.setItem;
  localStorage.setItem = (key, value) => { storageWrites.push([key, value]); storageSet(key, value); };
  const requests = [];
  const requestUrls = [];
  const previews = [];
  const scopeRequests = [];
  const leadRequests = [];
  const mutationObservers = [];
  const win = {
    wsT: trFrom(table),
    innerWidth: 1440, innerHeight: 1000,
    listeners: {},
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(e) { for (const fn of [...(this.listeners[e.type] || [])]) fn(e); },
    localStorage,
    sessionStorage,
    requestAnimationFrame(fn) { fn(); }
  };
  win.window = win;

  const sandbox = {
    window: win,
    document: doc,
    localStorage,
    sessionStorage,
    URLSearchParams,
    setTimeout: fn => { fn(); return 1; },
    clearTimeout() {},
    requestAnimationFrame(fn) { fn(); },
    ResizeObserver: undefined,
    MutationObserver: class {
      constructor(fn) { this.fn = fn; mutationObservers.push(this); }
      observe() { this.active = true; }
      disconnect() { this.active = false; }
    },
    CSS: { escape: s => s },
    fetch: async (url, opts) => {
      if (url.startsWith('/api/config/tier-routing?')) {
        requestUrls.push(url);
        const u = new URL('http://localhost' + url);
        const sc = u.searchParams.get('scope') || 'global';
        scopeRequests.push(sc);
        if (sc === failScope) {
          assert.equal(sessionStorage.getItem('ws.settings.tierNewGroup'), null, 'intent cleared before fetch');
          throw new Error('injected load failure');
        }
        const requested = u.searchParams.get('harness');
        requests.push(requested);
        leadRequests.push(u.searchParams.get("lead_harness"));
        const h = ['claude', 'codex', 'agy', 'werk'].includes(requested) ? requested : 'claude';
        const stored = sc === 'project' ? (storedProject || storedGlobal) : storedGlobal;
        const v = buildView(stored, sc, h, u.searchParams.get("lead_harness") || h, unavailable);
        v.error = viewError;
        v.path = viewPath || (sc === 'project' ? '/ws/alpha/project.json' : '/home/.config/ws/config.json');
        if (sc === 'global') v.project_override = projectOverride !== undefined ? !!projectOverride : !!storedProject;
        v.nodes.forEach(n => { if (Object.hasOwn(descriptions, n.name)) n.description = descriptions[n.name]; });
        if (sc === 'project' && !storedProject) {
          v.stored = undefined;
          v.inherits = true;
        }
        return { ok: true, status: 200, json: async () => v };
      }
      if (url === '/api/config/tier-routing/preview') {
        const body = JSON.parse(opts.body);
        previews.push(body);
        const v = buildView(body.value, body.scope, body.harness || 'claude', body.lead_harness || body.harness || 'claude', unavailable);
        v.path = viewPath || (body.scope === 'project' ? '/ws/alpha/project.json' : '/home/.config/ws/config.json');
        return { ok: true, status: 200, json: async () => v };
      }
      throw new Error('unexpected fetch: ' + url);
    }
  };
  vm.createContext(sandbox);
  for (const name of [
    'dashboard-settings-tiers-model.js',
    'dashboard-settings-tiers-graph.js',
    'dashboard-settings-tiers-tip.js',
    'dashboard-settings-tiers-drag.js',
    'dashboard-settings-tiers-inspector.js',
    'dashboard-settings-tiers.js'
  ]) {
    vm.runInContext(fs.readFileSync(path.join(assetsDir, name), 'utf8'), sandbox, { filename: name });
  }

  const effectiveSelection = selection || (scope === 'project'
    ? { scope: 'project', target: 'ws-1', context: { worktree: 'wt-1' } }
    : { scope, context: {} });
  const card = win.WsSettingsTierRouting.render({
    sessionHarness, callerState,
    entry: { key: 'agent.tier_routing' },
    editable,
    scope,
    selection: effectiveSelection,
    workspaceName: workspaceName || (scope === 'project' ? 'Alpha' : ''),
    globalContextWorktree: globalContextWorktree || '',
    snapshotPath: snapshotPath || '',
    label: 'Tier routing',
    description: 'desc',
    canOpenScope,
    openScope,
    scopeHref,
    openTransfer
  });
  doc.body.append(card);
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  return { card, win, doc, sessionStorage, localStorage, storageWrites, previews, requests, requestUrls, scopeRequests, leadRequests,
    replaceStored: (sc, value) => { if (sc === 'global') storedGlobal = value; else storedProject = value; },
    flushMutations: () => mutationObservers.filter(o => o.active).forEach(o => o.fn()) };
}

function selectNode(card, name) {
  const n = card.querySelector('[data-node="' + name + '"]');
  assert.ok(n, 'node ' + name + ' exists');
  n.dispatchEvent({ type: 'keydown', key: 'Enter', bubbles: true });
}

const tick = () => new Promise(r => setImmediate(r));

module.exports = { assetsDir, enTable, koTable, mountEditor, selectNode, tick };
