'use strict';

const test = require('node:test');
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
    createElementNS: (_, tag) => makeNode(tag),
    listeners: {},
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(e) { for (const fn of [...(this.listeners[e.type] || [])]) fn(e); }
  };
  return { doc, makeNode };
}

function buildView(routing, scope = 'global', callerHarness = 'claude', leadHarness = callerHarness) {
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
      const exact = n.pointers[curSize];
      const ptr = exact !== undefined ? exact : n.pointers['*'];
      const via = exact !== undefined ? 'exact' : 'default';
      if (!ptr) {
        hops.push({ from: cur + ':' + curSize, to: curSize, via: 'fallthrough' });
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
      return { token: name + ':' + size, size, bundle: ptr, harness: 'claude', model: 'bundle-model', hops };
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
        edges.push({ selector: sel, target: t, kind: 'node', to, size: sz });
      } else if (t.includes('.')) {
        const [to, sz] = t.split('.');
        edges.push({ selector: sel, target: t, kind: 'harness', to, size: sz });
      } else {
        edges.push({ selector: sel, target: t, kind: 'bundle', to: t });
      }
    }
    return {
      name: n.name, kind: n.kind, size: n.size, pointers: n.pointers, defaults: n.defaults,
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

  return {
    scope,
    stored: routing && Object.keys(routing).length ? routing : undefined,
    inherits: scope === 'project' && !(routing && Object.keys(routing).length),
    bare: scope === 'project' ? ['small', 'medium', 'large', 'xlarge'].map(s => ({ size: s, pointer: '', effective: '', route: { token: s, size: s, harness: callerHarness, caller_fallthrough: true } })) : undefined,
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

async function mountEditor({ descriptions = {}, table = enTable, scope = 'global', editable = true, storedGlobal = null, storedProject = null, sessionStorageSeed = {}, sessionHarness = '', callerState = {}, storedCaller = '', canOpenScope, openScope, openTransfer, failScope, selection, workspaceName, globalContextWorktree, snapshotPath, scopeHref, projectOverride, viewPath } = {}) {
  const { doc } = makeFakeDoc();
  const sessionStorage = createMemoryStorage(sessionStorageSeed);
  const localStorage = createMemoryStorage({'ws.settings.tierCaller': storedCaller});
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
        const v = buildView(stored, sc, h, u.searchParams.get("lead_harness") || h);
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
        const v = buildView(body.value, body.scope, body.harness || 'claude', body.lead_harness || body.harness || 'claude');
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
  return { card, win, doc, sessionStorage, previews, requests, requestUrls, scopeRequests, leadRequests,
    replaceStored: (sc, value) => { if (sc === 'global') storedGlobal = value; else storedProject = value; },
    flushMutations: () => mutationObservers.filter(o => o.active).forEach(o => o.fn()) };
}

function selectNode(card, name) {
  const n = card.querySelector('[data-node="' + name + '"]');
  assert.ok(n, 'node ' + name + ' exists');
  n.dispatchEvent({ type: 'keydown', key: 'Enter', bubbles: true });
}

test('role per-size override dropdown uses "Inherit default (*)" and never "Caller (no pointer)" across EN and KO', async () => {
  for (const [label, table, wantFollow, wantCaller] of [
    ['en', enTable, 'Inherit default (*)', 'Caller (no pointer)'],
    ['ko', koTable, '기본값(*) 따름', 'Caller (호출자 하네스 유지)']
  ]) {
    const { card } = await mountEditor({
      table,
      storedGlobal: { nodes: { review: { '*': 'codex.*' }, 'my-group': {} } }
    });
    selectNode(card, 'ticket-impl');
    const excSel = card.querySelector('[data-exception="small"] select');
    const opts = excSel.options.map(o => ({ value: o.value, text: o.textContent }));
    assert.equal(opts.filter(o => o.value === 'none:').length, 0, `${label}: no none: option on per-size role override`);
    assert.equal(opts.filter(o => o.value === 'inherit:').length, 1, `${label}: exactly one inherit: option`);
    assert.equal(opts[0].text, wantFollow, `${label}: inherit option reads as ${wantFollow}`);
    assert.ok(!opts.some(o => o.text.includes(wantCaller)), `${label}: role per-size options never advertise Caller (no pointer)`);

    const optgroups = card.querySelector('[data-tier-inspector] .prow optgroup');
    assert.equal(optgroups.label, table['js.settings.tier_routing.group.nodes']);
    const myGroupOpt = opts.find(o => o.value === 'node:my-group');
    assert.ok(myGroupOpt && myGroupOpt.text.includes(table['js.settings.tier_routing.kind.user']));

    selectNode(card, 'my-group');
    const primaryOpts = card.querySelector('[data-tier-inspector] .prow select').options.map(o => ({ value: o.value, text: o.textContent }));
    assert.ok(primaryOpts.some(o => o.value === 'none:' && o.text.includes(wantCaller)), `${label}: primary * slot keeps Caller (no pointer)`);
    const groupExcOpts = card.querySelector('[data-exception="small"] select').options.map(o => ({ value: o.value, text: o.textContent }));
    assert.equal(groupExcOpts.filter(o => o.value === 'none:').length, 0);
    assert.equal(groupExcOpts[0].value, 'inherit:');
    assert.equal(groupExcOpts[0].text, wantCaller, `${label}: unpointed node per-size slot shows Caller wording`);
    assert.ok(card.querySelector('.tr-caller-hint'), `${label}: caller hint renders when * has no pointer`);
  }
});

test('toolbar cache preserves unchanged buttons and restores focused replacements', async () => {
  const { card, doc } = await mountEditor();
  const caller = card.querySelector('[data-tier-caller="claude"]');
  caller.focus();
  caller.click();
  await tick();
  assert.equal(card.querySelector('[data-tier-caller="claude"]'), caller);

  const old = card.querySelector('[data-tier-lead="codex"]');
  old.focus();
  old.click();
  await tick();
  const replacement = card.querySelector('[data-tier-lead="codex"]');
  assert.notEqual(replacement, old);
  assert.equal(doc.activeElement, replacement);
});

test('adding a * pointer to a custom Level 1 group switches its per-size label to Inherit default (*)', async () => {
  const { card } = await mountEditor({ storedGlobal: { nodes: { 'my-group': {} } } });
  selectNode(card, 'my-group');
  assert.equal(card.querySelector('[data-exception="small"] select').options[0].textContent, 'Caller (no pointer)');

  const primary = card.querySelector('[data-tier-inspector] .prow select');
  primary.value = 'harness:codex';
  primary.dispatchEvent({ type: 'change', bubbles: true });
  for (let i = 0; i < 10; i++) await Promise.resolve();

  const afterExc = card.querySelector('[data-exception="small"] select').options[0];
  assert.equal(afterExc.textContent, 'Inherit default (*)');
  assert.equal(card.querySelector('.tr-caller-hint'), null, 'caller hint disappears once * targets codex.*');
});

test('role pointing to an empty custom Level 1 group keeps Inherit default (*) and shows effective caller parent hint', async () => {
  const { card } = await mountEditor({
    storedGlobal: { nodes: { 'my-l1': {}, 'ticket-impl': { '*': 'my-l1:*' } } }
  });
  selectNode(card, 'ticket-impl');
  assert.equal(card.querySelector('[data-exception="small"] select').options[0].textContent, 'Inherit default (*)');
  const hint = card.querySelector('.tr-caller-hint');
  assert.ok(hint, 'effective caller hint renders');
  assert.match(hint.textContent, /my-l1:\*/);
  assert.match(hint.textContent, /claude\.\*/);
});

test('Builtin read-only view exposes + Group and Global/Project switches and opens group creation after jumping', async () => {
  const jumped = [];
  const ro = await mountEditor({
    scope: 'builtin',
    editable: false,
    canOpenScope: s => s === 'global' || s === 'project',
    openScope: (s, opts) => { jumped.push({ scope: s, opts }); return true; }
  });
  const addBtn = ro.card.querySelector('.tr-add-group-ro');
  assert.ok(addBtn && !addBtn.disabled, '+ Group button is clickable from Builtin view');
  assert.ok(ro.card.querySelector('[data-tier-open-scope="global"]'));
  assert.ok(ro.card.querySelector('[data-tier-open-scope="project"]'));

  addBtn.click();
  assert.deepEqual(JSON.parse(JSON.stringify(jumped)), [{ scope: 'global', opts: { openGroup: true } }]);
  const savedSeed = ro.sessionStorage.dump();
  assert.equal(savedSeed['ws.settings.tierNewGroup'], 'global');

  const dest = await mountEditor({ scope: 'global', editable: true, sessionStorageSeed: savedSeed });
  assert.ok(dest.card.querySelector('.grp-form input'), '+ Group form opens automatically after jumping from Builtin');
  assert.equal(dest.sessionStorage.getItem('ws.settings.tierNewGroup'), null, 'pending flag is consumed once');
});

for (const scope of ['global', 'project']) {
  const key = 'ws.settings.tierNewGroup';
  test(`${scope} matching handoff opens once after Builtin navigation`, async () => {
    const source = await mountEditor({ scope: 'builtin', editable: false,
      canOpenScope: s => s === scope, openScope: () => true });
    source.card.querySelector('.tr-add-group-ro').click();
    assert.equal(source.sessionStorage.getItem(key), scope);
    const dest = await mountEditor({ scope, sessionStorageSeed: source.sessionStorage.dump() });
    assert.ok(dest.card.querySelector('.grp-form'));
    assert.equal(dest.sessionStorage.getItem(key), null);
    const revisit = await mountEditor({ scope, sessionStorageSeed: dest.sessionStorage.dump() });
    assert.equal(revisit.card.querySelector('.grp-form'), null);
  });
  for (const failScope of scope === 'project' ? ['global', 'project'] : ['global']) {
    test(`${scope} handoff expires when ${failScope} API fetch rejects`, async () => {
      const dest = await mountEditor({ scope, failScope, sessionStorageSeed: { [key]: scope } });
      assert.equal(dest.sessionStorage.getItem(key), null);
      assert.equal(dest.card.querySelector('.grp-form'), null);
      const revisit = await mountEditor({ scope, sessionStorageSeed: dest.sessionStorage.dump() });
      assert.equal(revisit.card.querySelector('.grp-form'), null);
    });
  }
  test(`${scope} mount expires another scope's handoff without opening creation`, async () => {
    const dest = await mountEditor({ scope, sessionStorageSeed: { [key]: scope === 'global' ? 'project' : 'global' } });
    assert.equal(dest.sessionStorage.getItem(key), null);
    assert.equal(dest.card.querySelector('.grp-form'), null);
  });
}

for (const throws of [false, true]) {
  test(`Builtin handoff expires when navigation ${throws ? 'throws' : 'returns false'}`, async () => {
    const source = await mountEditor({ scope: 'builtin', editable: false,
      canOpenScope: () => true,
      openScope: () => { if (throws) throw new Error('navigation failed'); return false; } });
    source.card.querySelector('.tr-add-group-ro').click();
    assert.equal(source.sessionStorage.getItem('ws.settings.tierNewGroup'), null);
  });
}

test('tier-matrix wires canOpenScope and openScope from ctx.scopeHref and ctx.navigate', () => {
  const calls = [];
  const sandbox = { window: { WsSettingsTierRouting: { render: opts => opts } } };
  vm.createContext(sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-rows.js'), 'utf8'), sandbox);
  vm.runInContext(fs.readFileSync(path.join(assetsDir, 'dashboard-settings-tier-matrix.js'), 'utf8'), sandbox);
  const matrix = sandbox.window.WsSettingsTierMatrix.create({
    el: () => ({}),
    button: () => ({}),
    append: () => ({}),
    buckets: new Map(),
    tr: k => k,
    getScope: () => 'builtin',
    getSelection: () => ({}),
    getSnapshot: () => ({ entries: [] }),
    enabledWhenMet: () => true,
    scopeHref: s => (s === 'global' ? '/settings?scope=global&section=tier_routing' : ''),
    navigate: href => calls.push(href),
    rows: { reasonLabel: () => 'Builtin', entryID: e => e.key }
  });
  const renderedOpts = matrix.tierRoutingRow({ key: 'agent.tier_routing', editable: false, disabled_reason: 'builtin_read_only' }, { label: 'l', description: 'd' });
  assert.equal(renderedOpts.editable, false);
  assert.equal(renderedOpts.canOpenScope('global'), true);
  assert.equal(renderedOpts.canOpenScope('project'), false);
  assert.equal(renderedOpts.openScope('project'), false);
  assert.equal(renderedOpts.openScope('global'), true);
  assert.deepEqual(calls, ['/settings?scope=global&section=tier_routing']);
});

test('custom Level 1 group creation supports Caller {} and harness targets, rejects legacy tier names, and lets Level 2 roles attach with T0 JSON', async () => {
  const { card, previews } = await mountEditor({ scope: 'global', editable: true });

  card.querySelector('.tr-add-group').click();
  const form = card.querySelector('.grp-form');
  const input = form.querySelector('input');
  const targetSel = form.querySelector('.grp-target');
  const hint = form.querySelector('.grp-hint');
  assert.equal(targetSel.value, '');
  assert.match(hint.textContent, /Saves \{\}/);

  input.value = 'small';
  form.dispatchEvent({ type: 'submit', bubbles: true });
  assert.match(form.querySelector('.grp-err').textContent, /reserved tier size name/);
  assert.equal(previews.length, 0);

  input.value = 'l1-caller';
  form.dispatchEvent({ type: 'submit', bubbles: true });
  for (let i = 0; i < 10; i++) await Promise.resolve();
  assert.deepEqual(JSON.parse(JSON.stringify(previews.at(-1).value)), { nodes: { 'l1-caller': {} } });
  const callerNodeCard = card.querySelector('[data-node="l1-caller"]');
  assert.ok(callerNodeCard, 'custom group card renders');
  assert.equal(callerNodeCard.dataset.drop, 'node:l1-caller', 'custom group is a Level 1 drop target');
  assert.equal(callerNodeCard.querySelector('.tag.mine').textContent, 'custom group');
  assert.equal(callerNodeCard.querySelector('.tag.caller-pill').textContent, '→ Caller');

  card.querySelector('.tr-add-group').click();
  const form2 = card.querySelector('.grp-form');
  form2.querySelector('input').value = 'l1-codex';
  const sel2 = form2.querySelector('.grp-target');
  sel2.value = 'codex.*';
  sel2.dispatchEvent({ type: 'change', bubbles: true });
  assert.match(form2.querySelector('.grp-hint').textContent, /codex\.\*/);
  form2.dispatchEvent({ type: 'submit', bubbles: true });
  for (let i = 0; i < 10; i++) await Promise.resolve();
  assert.deepEqual(JSON.parse(JSON.stringify(previews.at(-1).value)), {
    nodes: { 'l1-caller': {}, 'l1-codex': { '*': 'codex.*' } }
  });
  assert.equal(card.querySelector('[data-node="l1-codex"] .tag.caller-pill'), null, 'pointed group omits caller pill');

  selectNode(card, 'ticket-impl');
  const rolePrimary = card.querySelector('[data-tier-inspector] .prow select');
  rolePrimary.value = 'node:l1-caller';
  rolePrimary.dispatchEvent({ type: 'change', bubbles: true });
  for (let i = 0; i < 10; i++) await Promise.resolve();

  const savedDraft = JSON.parse(JSON.stringify(previews.at(-1).value));
  assert.deepEqual(savedDraft, {
    nodes: {
      'l1-caller': {},
      'l1-codex': { '*': 'codex.*' },
      'ticket-impl': { '*': 'l1-caller:*' }
    }
  });
  const serialized = JSON.stringify(savedDraft);
  assert.ok(!serialized.includes('caller.'), 'no non-T0 caller.* target');
  assert.ok(!serialized.includes('""'), 'no non-T0 empty string target');
  assert.match(card.querySelector('[data-tier-inspector] .tlines').textContent, /l1-caller:large/);
});

test('Project scope + Group hint notes Project bare caveat when {} is chosen', async () => {
  const { card } = await mountEditor({ scope: 'project', editable: true });
  card.querySelector('.tr-add-group').click();
  assert.match(card.querySelector('.grp-hint').textContent, /Project bare/);
});

test('terminal cards, size chips and bundles highlight upstream on hover and keyboard focus', async () => {
  const { card } = await mountEditor({ storedGlobal: {
    nodes: { review: { '*': 'codex.*' }, 'my-group': {} },
    bundles: { deep: { harness: 'claude', model: 'opus' } }
  } });
  for (const selector of ['[data-id="caller"]', '[data-id="h:codex"]',
    '[data-drop="harness:codex:small"]', '[data-id="b:deep"]']) {
    const target = card.querySelector(selector);
    assert.ok(target, selector);
    const term = target.closest('.term');
    for (const type of ['mouseover', 'focusin']) {
      target.dispatchEvent({ type, bubbles: true });
      assert.ok(term.classList.contains('lit'), selector + ' ' + type);
      if (term.dataset.id === 'h:codex') {
        assert.ok(card.querySelector('[data-node="review"]').classList.contains('lit'));
        assert.ok(!card.querySelector('[data-node="my-group"]').classList.contains('lit'));
      }
    }
    target.dispatchEvent({ type: 'focusout', bubbles: true, relatedTarget: null });
    assert.ok(!term.classList.contains('lit'));
  }
});

test('Add Group lives below depth-1 cards and retains the creation flow', async () => {
  for (const editable of [true, false]) {
    const { card } = await mountEditor({ editable });
    const add = card.querySelector('.tr-add-group');
    const col = add.closest('[data-depth="1"]');
    assert.ok(col, 'button belongs to depth 1');
    assert.equal(col.children.at(-1), add.parentNode, 'footer follows all cards');
    assert.equal(add.disabled, !editable);
    if (editable) {
      add.click();
      assert.ok(card.querySelector('.grp-form'));
    }
  }
});

test('node hover patches classes without rebuilding cards or measuring layout', async () => {
  const { card } = await mountEditor();
  const role = card.querySelector('[data-node="ticket-impl"]');
  const group = card.querySelector('[data-node="implement"]');
  const caller = card.querySelector('[data-id="caller"]');
  for (const n of card.querySelectorAll('[data-id]')) {
    n.getBoundingClientRect = () => { throw new Error('hover must not measure layout'); };
  }
  role.dispatchEvent({ type: 'mouseover', bubbles: true });
  assert.ok(role.classList.contains('lit'));
  assert.ok(group.classList.contains('lit'));
  assert.ok(caller.classList.contains('lit'));
  group.dispatchEvent({ type: 'mouseover', bubbles: true });
  assert.ok(role.classList.contains('lit'), 'incoming role stays lit');
  assert.ok(group.classList.contains('lit'));
  assert.ok(caller.classList.contains('lit'), 'outgoing terminal stays lit');
  assert.equal(card.querySelector('[data-node="ticket-impl"]'), role);
  assert.equal(card.querySelector('[data-node="implement"]'), group);
});

test('Project pointers can pin a Global bundle without copying its definition', async () => {
  const { card, previews } = await mountEditor({
    scope: 'project',
    storedGlobal: { bundles: { 'cost-saver': { slots: { small: { harness: 'claude', model: 'haiku' } } } } }
  });
  const matrix = card.querySelector('[data-bundle-matrix="global"]');
  assert.ok(matrix.textContent.includes('Read-only'));
  assert.equal(matrix.querySelectorAll('.bm-cell.is-sink').length, 3);
  assert.ok(card.querySelector('[data-id="h:pi-rpc"]'));
  selectNode(card, 'review');
  const [target, size] = card.querySelectorAll('[data-tier-inspector] .prow select');
  target.value = 'bundle:cost-saver';
  target.dispatchEvent({ type: 'change', bubbles: true });
  assert.equal(size.disabled, false);
  assert.equal(previews.at(-1).value.nodes.review['*'], 'cost-saver:*');
  assert.equal(previews.at(-1).value.bundles, undefined);
  size.value = 'large';
  size.dispatchEvent({ type: 'change', bubbles: true });
  assert.equal(previews.at(-1).value.nodes.review['*'], 'cost-saver:large');
});

for (const sessionHarness of ['claude', 'codex', 'agy', 'werk', 'pi-rpc', '']) {
  test('session caller priority and manual persistence: ' + sessionHarness, async () => {
    const callerState = {};
    const first = await mountEditor({sessionHarness, callerState, storedCaller:'codex'});
    const expected = sessionHarness && sessionHarness !== 'pi-rpc' ? sessionHarness : 'codex';
    assert.equal(first.card.querySelector('[data-tier-caller="' + expected + '"]').getAttribute('aria-pressed'), 'true');
    if (sessionHarness) assert.equal(first.requests[0], sessionHarness);
    first.card.querySelector('[data-tier-caller="agy"]').click();
    await new Promise(r => setImmediate(r));
    const next = await mountEditor({sessionHarness:'claude', callerState, storedCaller:'codex'});
    assert.equal(next.requests[0], 'agy');
  });
}
test('excluded session with stale stored caller uses daemon default', async () => {
  const result = await mountEditor({sessionHarness:'pi-rpc', storedCaller:'removed'});
  assert.equal(result.requests[0], 'pi-rpc');
  assert.equal(result.requests[1], 'removed');
  assert.equal(result.card.querySelector('[data-tier-caller="claude"]').getAttribute('aria-pressed'), 'true');
});


for (const width of [1440, 800]) {
  test('all editor surfaces use one card-contained floating popover at ' + width, async () => {
    const { card, win, doc } = await mountEditor({storedGlobal: {
      nodes: { 'my-group': {} }, bundles: { deep: { harness: 'claude', model: 'opus' } }
    }});
    win.innerWidth = width;
    const openers = [
      () => selectNode(card, 'ticket-impl'),
      () => selectNode(card, 'review'),
      () => selectNode(card, 'my-group'),
      () => card.querySelector('[data-bundle="deep"]').click(),
      () => card.querySelector('.tr-add-group').click(),
      () => card.querySelector('.addb').click()
    ];
    for (const open of openers) {
      card.querySelector('.gscroll').scrollLeft = 170;
      open();
      const pop = card.querySelector('[data-tier-inspector]');
      assert.equal(pop.parentNode, card, 'popover stays in scoped card outside graph');
      assert.equal(pop.style.top, '32px', 'six pixels directly below trigger');
      assert.equal(card.querySelector('.gscroll').scrollLeft, 170, 'selection preserves horizontal pan');
      assert.equal(card.querySelector('.has-insp'), null, 'no reserved inspector column');
      assert.equal(card.querySelector('.tool-bar .grp-form'), null, 'creation never uses inline toolbar');
      assert.equal(doc.listeners.pointerdown.length, 1);
      assert.equal(win.listeners.resize.length, 2);
      assert.equal(win.listeners.scroll.length, 2);
      pop.querySelector('.close').click();
      assert.equal(card.querySelector('[data-tier-inspector]'), null);
      assert.equal(doc.listeners.pointerdown.length, 0);
      assert.equal(win.listeners.resize.length, 1);
      assert.equal(win.listeners.scroll.length, 1);
    }
  });
}

test('floating geometry flips, clamps, reacquires anchors and ignores internal scroll', async () => {
  const { card, win } = await mountEditor();
  selectNode(card, 'review');
  const pop = card.querySelector('[data-tier-inspector]');
  const target = card.querySelector('[data-node="review"]');
  target._rect = {left: 1400, top: 900, bottom: 926, width: 100, height: 26};
  win.dispatchEvent({type: 'scroll', target: card.querySelector('.gscroll')});
  assert.equal(pop.style.top, 'auto');
  assert.equal(pop.style.bottom, '106px');
  assert.equal(pop.style.left, '1072px');
  assert.equal(pop.style.maxHeight, '886px');
  win.innerWidth = 800;
  win.innerHeight = 320;
  target._rect = {left: -200, top: 140, bottom: 166, width: 100, height: 26};
  win.dispatchEvent({type: 'resize'});
  assert.equal(pop.style.left, '8px');
  assert.equal(pop.style.top, '172px', 'below wins when it has more room');
  assert.equal(pop.style.maxHeight, '140px');
  const before = pop.style.top;
  target._rect.top = 0;
  win.dispatchEvent({type: 'scroll', target: pop});
  assert.equal(pop.style.top, before, 'internal scroll does not cause layout');
});

test('outside dismissal preserves triggers; nested combobox and Escape close one layer', async () => {
  const { card, win, doc } = await mountEditor();
  card.querySelector('.addb').click();
  const pop = card.querySelector('[data-tier-inspector]');
  const menu = doc.createElement('ul');
  menu.className = 'scb-pop';
  doc.body.append(menu);
  doc.dispatchEvent({type: 'pointerdown', target: menu});
  assert.equal(card.querySelector('[data-tier-inspector]'), pop);
  let comboOpen = true;
  win.WsSettingsCombobox = { closeActive() { const wasOpen = comboOpen; comboOpen = false; return wasOpen; } };
  const escape = () => win.dispatchEvent({type: 'keydown', key: 'Escape', target: pop, preventDefault() {}, stopPropagation() {}});
  escape();
  assert.equal(comboOpen, false);
  assert.equal(card.querySelector('[data-tier-inspector]'), pop);
  escape();
  assert.equal(card.querySelector('[data-tier-inspector]'), null);
  selectNode(card, 'review');
  const target = card.querySelector('[data-node="ticket-impl"]');
  doc.dispatchEvent({type: 'pointerdown', target});
  assert.equal(card.querySelector('[data-tier-inspector]'), null);
  assert.equal(card.querySelector('[data-node="ticket-impl"]'), target, 'outside pointerdown preserves pending click/drag');
  card.querySelector('.tr-add-group').click();
  const saveTarget = card.querySelector('.dock .tr-save');
  doc.dispatchEvent({type: 'pointerdown', target: saveTarget});
  assert.equal(card.querySelector('[data-tier-inspector]'), null);
  assert.equal(card.querySelector('.dock .tr-save'), saveTarget, 'outside dismissal preserves pending Save click');
  card.querySelector('.tr-add-group').click();
  win.dispatchEvent({type: 'pagehide'});
  assert.equal(win.listeners.keydown.length, 0);
  assert.equal(win.listeners.pagehide.length, 0);
  assert.equal(win.listeners.resize.length, 0);
  assert.equal(win.listeners.scroll.length, 0);
  assert.equal(doc.listeners.pointerdown.length, 0);
});

test('Settings section removal tears down popup and lifetime listeners immediately', async () => {
  const {card, win, doc, flushMutations} = await mountEditor();
  card.querySelector('.tr-add-group').click();
  card.remove();
  flushMutations();
  for (const name of ['keydown', 'pagehide', 'resize', 'scroll']) assert.equal(win.listeners[name].length, 0, name);
  assert.equal(doc.listeners.pointerdown.length, 0);
  assert.equal(card.querySelector('[data-tier-inspector]'), null);
});

test('read-only cards open anchored inspectors on click and keep editing disabled', async () => {
  const {card} = await mountEditor({editable:false});
  card.querySelector('[data-node="review"]').click();
  const pop = card.querySelector('[data-tier-inspector]');
  assert.ok(pop);
  assert.equal(pop.parentNode, card);
  assert.ok(pop.querySelectorAll('select').every(n => n.disabled));
  assert.equal(pop.querySelector('.close').disabled, false);
});

test('supervisor roles use localized stage titles with stable inspectable slugs', async () => {
  for (const table of [enTable, koTable]) {
    const { card } = await mountEditor({table});
    for (const [name, size] of [['worker-supervisor-triage', 'small'], ['worker-supervisor-alert', 'medium']]) {
      const node = card.querySelector('[data-node="' + name + '"]');
      assert.equal(node.querySelector('.nm').textContent, table['js.settings.tier_routing.role.' + name.replaceAll('-', '_')]);
      assert.equal(node.title, name);
      selectNode(card, name);
      const primary = card.querySelector('[data-tier-inspector] .prow select');
      assert.ok(primary.options.some(o => o.value === 'none:'), name + ' can return to Caller');
    }
  }
});

test('transfer shortcut opens shared Export dialog with routing and fixed tiers', async () => {
  const opened = [];
  const {card} = await mountEditor({openTransfer: (...args) => opened.push(args)});
  const shortcut = card.querySelector('[data-tier-transfer]');
  assert.ok(shortcut);
  shortcut.click();
  assert.equal(opened[0][0], 'export');
  assert.deepEqual(Array.from(opened[0][1]), ['tier_routing', 'fixed_tiers']);
  assert.equal(opened[0][2], shortcut);
});

test('transfer refresh rereads active global scope and preserves dirty edits with a conflict', async () => {
  const f = await mountEditor({storedGlobal: {nodes: {review: {'*': 'codex.*'}}}});
  f.card.querySelector('[data-tier-lead="codex"]').click();
  await new Promise(r => setImmediate(r));
  const baseline = f.scopeRequests.length;
  assert.equal(await f.card.wsRefreshAfterTransfer(), false);
  assert.deepEqual(f.scopeRequests.slice(baseline), ['global']);
  selectNode(f.card, 'review');
  const primary = f.card.querySelector('[data-tier-inspector] .prow select');
  primary.value = 'lead:@lead';
  primary.dispatchEvent({type: 'change', bubbles: true});
  await new Promise(r => setImmediate(r));
  f.replaceStored('global', {nodes: {review: {'*': 'agy.*'}}});
  const count = f.scopeRequests.length;
  assert.equal(await f.card.wsRefreshAfterTransfer(), true);
  assert.deepEqual(f.scopeRequests.slice(count), ['global']);
  assert.equal(f.previews.at(-1).value.nodes.review['*'], '@lead.*', 'local draft survives imported stored graph');
  assert.equal(f.previews.at(-1).lead_harness, 'codex');
  assert.match(f.card.textContent, /draft_conflict|draft|Draft/);
});

test('transfer refresh at project scope rereads both global and targeted project scopes', async () => {
  const f = await mountEditor({
    scope: 'project',
    selection: { scope: 'project', target: 'ws-alpha', context: { worktree: 'wt-alpha' } },
    storedGlobal: { nodes: { review: { '*': 'codex.*' } } }
  });
  const baseline = f.scopeRequests.length;
  const urlBase = f.requestUrls.length;
  assert.equal(await f.card.wsRefreshAfterTransfer(), false);
  assert.deepEqual(f.scopeRequests.slice(baseline).sort(), ['global', 'project']);
  const projReq = f.requestUrls.slice(urlBase).find(u => u.includes('scope=project'));
  assert.ok(projReq && projReq.includes('target=ws-alpha'), 'project refresh carries workspace target');
});

test('transfer refresh preserves unfinished inspector input before it becomes a graph edit', async () => {
  const f = await mountEditor();
  f.card.querySelector('.tr-add-group').click();
  const name = f.card.querySelector('[data-tier-inspector] input');
  assert.ok(name);
  name.value = 'unfinished-group';
  f.replaceStored('global', {nodes: {review: {'*': 'agy.*'}}});
  assert.equal(await f.card.wsRefreshAfterTransfer(true), true);
  assert.equal(f.card.querySelector('[data-tier-inspector] input'), name);
  assert.equal(name.value, 'unfinished-group');
  assert.deepEqual(f.scopeRequests.slice(-1), ['global']);
});

test('transfer controls and dialog preserve the inspector and own their keyboard events', async () => {
  const {card, doc, win} = await mountEditor({openTransfer() {}});
  card.querySelector('.tr-add-group').click();
  const pop = card.querySelector('[data-tier-inspector]');
  const input = pop.querySelector('input');
  input.value = 'unfinished-draft';
  const toolbar = card.querySelector('[data-tier-transfer]');
  const header = doc.createElement('button');
  header.dataset.settingsTransfer = 'import';
  doc.body.append(header);
  const dialog = doc.createElement('dialog');
  dialog.className = 'settings-transfer';
  dialog.setAttribute("open", "");
  const control = doc.createElement('button');
  dialog.append(control);
  doc.body.append(dialog);
  for (const target of [toolbar, header, control]) {
    doc.dispatchEvent({type: 'pointerdown', target});
    assert.equal(card.querySelector('[data-tier-inspector]'), pop);
    assert.equal(input.value, 'unfinished-draft');
  }
  let intercepted = false;
  win.dispatchEvent({type: 'keydown', key: 'Escape', target: control,
    preventDefault() { intercepted = true; }, stopPropagation() { intercepted = true; }});
  win.dispatchEvent({type: 'keydown', key: 'Escape', target: doc.body,
    preventDefault() { intercepted = true; }, stopPropagation() { intercepted = true; }});
  assert.equal(intercepted, false, 'native transfer dialog receives Escape even when disabling Apply moved focus to body');
  assert.equal(card.querySelector('[data-tier-inspector]'), pop);
});

const tick = () => new Promise(r => setImmediate(r));
test('all node kinds and exception controls offer explicit caller/lead, keep sizes, and show bare hint', async () => {
  for (const name of ['review', 'ticket-impl', 'caller', 'lead']) {
    const {card, previews} = await mountEditor({storedGlobal:{nodes:{caller:{},lead:{}}}});
    selectNode(card, name);
    for (const row of card.querySelectorAll('[data-tier-inspector] .prow')) {
      const [target, size] = row.querySelectorAll('select');
      for (const kind of ['caller','lead']) {
        assert.ok(target.options.some(o => o.value === kind + ':@' + kind));
      }
      assert.deepEqual(size.options.map(o => o.value), ['*','small','medium','large','xlarge']);
    }
    assert.match(card.querySelector('.tr-explicit-hint').textContent, /skip project bare/);
    const target = card.querySelector('[data-tier-inspector] .prow select');
    target.value = 'lead:@lead';
    target.dispatchEvent({type:'change'});
    await tick();
    assert.equal(previews.at(-1).value.nodes[name]['*'], '@lead.*');
    const size = card.querySelectorAll('[data-tier-inspector] .prow select')[1];
    size.value = 'large';
    size.dispatchEvent({type:'change'});
    await tick();
    assert.equal(previews.at(-1).value.nodes[name]['*'], '@lead.large');
    const exc = card.querySelector('[data-exception="small"] select');
    exc.value = 'caller:@caller';
    exc.dispatchEvent({type:'change'});
    await tick();
    assert.equal(previews.at(-1).value.nodes[name].small, '@caller.*');
    assert.match(card.querySelector('[data-node="' + name + '"] .ovs').textContent, /@caller/);
  }
});
test('root-lead simulator sends GET and dirty POST with distinct harness and draws independent terminals/traces', async () => {
  const {card, win, previews, leadRequests} = await mountEditor({storedGlobal:{nodes:{
    caller:{'*':'@caller.*'},lead:{'*':'@lead.large'}, review:{}
  }}});
  card.querySelector('[data-tier-lead="codex"]').click();
  await tick();
  assert.equal(leadRequests.at(-1), 'codex');
  assert.equal(card.querySelector('[data-id="@lead"] .tsub').textContent, 'codex.*');
  assert.equal(card.querySelector('[data-id="@caller"] .tsub').textContent, 'claude.*');
  assert.equal(win.localStorage.getItem('ws.settings.tierLead'), 'codex');
  selectNode(card, 'lead');
  assert.ok(card.querySelector('[data-via="@lead"]').textContent.includes('codex.large'));
  assert.ok(card.querySelector('.wire.explicit-lead'));
  const target = card.querySelector('[data-tier-inspector] .prow select');
  target.value = 'caller:@caller';
  target.dispatchEvent({type:'change'});
  await tick();
  assert.equal(previews.at(-1).lead_harness, 'codex');
  assert.equal(previews.at(-1).harness, 'claude');
  assert.equal(previews.at(-1).value.nodes.caller['*'], '@caller.*');
  assert.ok(Object.hasOwn(previews.at(-1).value.nodes, 'lead'));
});
test('bare controls offer both dynamic targets at every size and explain clearing', async () => {
  const {card,previews} = await mountEditor({scope:'project'});
  for (const row of card.querySelectorAll('[data-bare]')) {
    for (const kind of ['caller','lead']) for (const size of ['*','small','medium','large','xlarge']) {
      assert.ok(row.querySelector('select').options.some(o => o.value === '@' + kind + '.' + size));
    }
  }
  assert.match(card.querySelector('.bare .tr-explicit-hint').textContent, /Clearing/);
  const select = card.querySelector('[data-bare="large"] select');
  select.value = '@lead.small';
  select.dispatchEvent({type:'change'});
  await tick();
  assert.equal(previews.at(-1).value.bare.large, '@lead.small');
});
test('caller/lead names remain valid for groups and bundles while sigil names are refused', async () => {
  for (const name of ['caller','lead']) {
    const {card,previews} = await mountEditor();
    card.querySelector('.tr-add-group').click();
    const form = card.querySelector('.grp-form');
    form.querySelector('input').value = '@' + name;
    form.dispatchEvent({type:'submit'});
    assert.equal(previews.length, 0);
    form.querySelector('input').value = name;
    form.dispatchEvent({type:'submit'});
    await tick();
    assert.deepEqual(JSON.parse(JSON.stringify(previews.at(-1).value.nodes[name])), {});
    const bundles = await mountEditor({storedGlobal:{bundles:{[name]:{harness:'claude',model:'opus'}}}});
    bundles.card.querySelector('[data-bundle="' + name + '"]').click();
    assert.equal(bundles.card.querySelector('[data-tier-inspector] input').value, name);
  }
});

test('playbook help localizes shared hover and inspector text, positions once and suppresses ports/click/drag', async () => {
  const key = 'js.tiers.playbook.ticket-impl.description';
  const {card, win, doc} = await mountEditor({descriptions: {'ticket-impl': 'English fallback'},
    table: {...enTable, [key]: 'Localized description'}});
  let role = card.querySelector('[data-node="ticket-impl"]');
  const tip = card.querySelector('.playbook-tip');
  let reads = 0;
  role.getBoundingClientRect = () => { reads++; return {left: 40, top: 100, bottom: 140}; };
  tip.getBoundingClientRect = () => { reads++; return {height: 60}; };
  role.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, false);
  assert.match(tip.textContent, /ticket-impl/);
  assert.equal(tip.querySelector('.sz').textContent, 'L');
  assert.equal(tip.querySelector('p').textContent, 'Localized description');
  assert.equal(tip.style.left, '48px');
  assert.equal(tip.style.top, '148px');
  role.dispatchEvent({type: 'mouseover', bubbles: true});
  assert.equal(reads, 2, 'repeat hover neither rebuilds nor measures');
  role.querySelector('[data-port]').dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, true, 'direct transition to port hides immediately');
  win.innerHeight = 180;
  role.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.style.top, '32px', 'flips above near viewport bottom');
  role.dispatchEvent({type: 'pointerdown', button: 0, clientX: 50, clientY: 110, bubbles: true});
  assert.equal(tip.hidden, true);
  doc.elementFromPoint = () => null;
  win.dispatchEvent({type: 'pointermove', clientX: 70, clientY: 130, target: role, preventDefault() {}});
  role.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, true, 'drag suppresses re-entry');
  win.dispatchEvent({type: 'pointercancel'});
  role.dispatchEvent({type: 'pointerover', bubbles: true});
  role.click();
  assert.equal(tip.hidden, true);
  role.dispatchEvent({type: 'keydown', key: 'Enter', bubbles: true});
  const panel = card.querySelector('aside.insp');
  assert.equal(panel.children[1].className, 'playbook-description', 'directly after inspector header');
  assert.equal(panel.children[1].textContent, 'Localized description');
  card.querySelector('[data-node="implement"]').dispatchEvent({type: 'keydown', key: 'Enter', bubbles: true});
  assert.equal(card.querySelector('.playbook-description'), null, 'group has no playbook block');
});

test('optional playbook descriptions fall back safely and render text literally', async () => {
  for (const description of [undefined, '', '   ', 42, '<b>English fallback</b>']) {
    const {card, win, doc} = await mountEditor({editable: false, descriptions: {'ticket-impl': description},
      table: {}});
    const role = card.querySelector('[data-node="ticket-impl"]');
    role.dispatchEvent({type: 'mouseover', bubbles: true});
    const tip = card.querySelector('.playbook-tip');
    const valid = typeof description === 'string' && !!description.trim();
    assert.equal(tip.hidden, !valid);
    if (valid) assert.equal(tip.querySelector('p').textContent, description);
    role.click();
    assert.equal(card.querySelector('.playbook-description')?.textContent, valid ? description : undefined);
    win.dispatchEvent({type: 'pagehide'});
  }
});

test('click dismissal survives boundary events through empty graph until physical pointer departure', async () => {
  const {card, win} = await mountEditor({editable: false, descriptions: {'ticket-impl': 'Description'}});
  const original = card.querySelector('[data-node="ticket-impl"]');
  const tip = card.querySelector('.playbook-tip');
  original.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, false);
  original.click();
  const replacement = card.querySelector('[data-node="ticket-impl"]');
  assert.notEqual(replacement, original);
  const body = card.querySelector('.body');
  body.dispatchEvent({type: 'mouseleave'});
  for (const target of [body, replacement]) for (const type of ['pointerover', 'mouseover']) {
    target.dispatchEvent({type, bubbles: true});
    assert.equal(tip.hidden, true, 'redraw boundary events must not clear dismissal');
  }
  win.dispatchEvent({type: 'pointermove', target: body, clientX: 0, clientY: 0});
  replacement.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, true, 'unchanged pointer coordinates preserve dismissal');
  win.dispatchEvent({type: 'pointermove', target: body, clientX: 10, clientY: 10});
  replacement.dispatchEvent({type: 'pointerover', bubbles: true});
  assert.equal(tip.hidden, false, 'physical departure then re-entry restores help');
  win.dispatchEvent({type: 'pagehide'});
  assert.equal(win.listeners.pointermove.length, 0, 'global movement listener is disposed');
});

test('page-scope unity: no per-card scope bar, header displays workspace/machine + save path, global sends context.worktree without target', async () => {
  const g = await mountEditor({
    scope: 'global',
    workspaceName: 'Alpha',
    globalContextWorktree: 'wt-alpha',
    projectOverride: true,
    viewPath: '/home/.config/ws/config.json'
  });
  assert.equal(g.card.querySelector('.scope-box'), null, 'per-card scope bar is removed');
  assert.deepEqual(g.scopeRequests, ['global'], 'global scope fetches global only');
  const gUrl = new URL('http://localhost' + g.requestUrls[0]);
  assert.equal(gUrl.searchParams.get('scope'), 'global');
  assert.equal(gUrl.searchParams.get('worktree'), 'wt-alpha', 'global sends active workspace worktree as context');
  assert.equal(gUrl.searchParams.get('target'), null, 'global never sends target');
  assert.match(g.card.querySelector('.tr-scope-ident').textContent, /Global \(machine\)/);
  assert.equal(g.card.querySelector('[data-tier-save-path]').textContent, '/home/.config/ws/config.json');
  assert.match(g.card.querySelector('[data-tier-shadowed="1"]').textContent, /Alpha overrides this graph/);

  const p = await mountEditor({
    scope: 'project',
    selection: { scope: 'project', target: 'ws-beta', context: { worktree: 'wt-beta' } },
    workspaceName: 'Beta',
    viewPath: '/cache/ws/projects/ws-beta/config.json'
  });
  assert.equal(p.card.querySelector('.scope-box'), null, 'per-card scope bar is removed on project');
  assert.deepEqual(p.scopeRequests.slice().sort(), ['global', 'project']);
  const pReq = new URL('http://localhost' + p.requestUrls.find(u => u.includes('scope=project')));
  const pGlobalReq = new URL('http://localhost' + p.requestUrls.find(u => u.includes('scope=global')));
  assert.equal(pReq.searchParams.get('target'), 'ws-beta');
  assert.equal(pReq.searchParams.get('worktree'), 'wt-beta');
  assert.equal(pGlobalReq.searchParams.get('target'), null);
  assert.match(p.card.querySelector('.tr-scope-ident').textContent, /Project.*Beta/);
  assert.equal(p.card.querySelector('[data-tier-save-path]').textContent, '/cache/ws/projects/ws-beta/config.json');

  selectNode(p.card, 'review');
  const sel = p.card.querySelector('[data-tier-inspector] .prow select');
  sel.value = 'harness:codex';
  sel.dispatchEvent({ type: 'change', bubbles: true });
  await tick();
  assert.equal(p.previews.at(-1).scope, 'project');
  assert.equal(p.previews.at(-1).target, 'ws-beta');
  assert.equal(p.previews.at(-1).context.worktree, 'wt-beta');
});

for (const unsupportedScope of ['repo', 'session']) {
  test(`${unsupportedScope} scope renders read-only unsupported banner with Global/Project links and zero tier-routing requests`, async () => {
    const opened = [];
    const res = await mountEditor({
      scope: unsupportedScope,
      editable: false,
      workspaceName: 'Alpha',
      canOpenScope: s => s === 'global' || s === 'project',
      openScope: s => { opened.push(s); return true; },
      scopeHref: s => (s === 'global' ? '/settings?scope=global&section=tier_routing' : '/settings?scope=project&target=ws-1&section=tier_routing')
    });
    assert.deepEqual(res.requestUrls, [], 'unsupported scope issues zero tier-routing API requests');
    const banner = res.card.querySelector(`[data-tier-unsupported="${unsupportedScope}"]`);
    assert.ok(banner, 'unsupported banner renders');
    assert.equal(res.card.querySelector('.scope-bar').hidden, true);
    assert.equal(res.card.querySelector('.tool-bar').hidden, true);
    assert.equal(res.card.querySelector('.dock').hidden, true);
    const globalLink = banner.querySelector('[data-tier-open-scope="global"]');
    const projectLink = banner.querySelector('[data-tier-open-scope="project"]');
    assert.ok(globalLink && globalLink.href.includes('scope=global'));
    assert.ok(projectLink && projectLink.href.includes('scope=project&target=ws-1'));
    globalLink.click();
    projectLink.click();
    assert.deepEqual(opened, ['global', 'project']);
  });
}
