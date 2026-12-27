'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { installModelPicker } = require('./model-picker-fixture.cjs');
const tierPins = require('../../../frontend/src/tier-pins.ts');

class FakeNode {
  static [Symbol.hasInstance](obj) { return !!obj && typeof obj === 'object' && typeof obj.tagName === 'string' && typeof obj.contains === 'function'; }
}
class FakeInputElement {
  static [Symbol.hasInstance](obj) { return FakeNode[Symbol.hasInstance](obj) && obj.tagName === 'INPUT'; }
}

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

// Model capture and bubble phases so window guards run before dialog handlers.
function eventTarget(target) {
  target.listeners = {};
  const captures = {};
  target.addEventListener = function (type, fn, options) {
    const capture = options === true || !!(options && options.capture);
    const signal = options && typeof options === 'object' ? options.signal : null;
    if (signal && signal.aborted) return;
    const list = this.listeners[type] ||= [];
    const cap = captures[type] ||= new Set();
    if (!list.includes(fn)) {
      list.push(fn);
      if (signal) signal.addEventListener('abort', () => this.removeEventListener(type, fn, options), { once: true });
    }
    if (capture) cap.add(fn);
  };
  target.removeEventListener = function (type, fn, options) {
    const capture = options === true || !!(options && options.capture);
    if (!!captures[type]?.has(fn) !== capture) return;
    this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn);
    captures[type]?.delete(fn);
  };
  target._fire = function (event, capture) {
    for (const fn of [...(this.listeners[event.type] || [])]) {
      if (!!captures[event.type]?.has(fn) === capture) fn(event);
      if (event._immediateStopped) break;
    }
  };
  target.dispatchEvent = function (evt) {
    const event = Object.assign({target: this, bubbles: !this.tagName, defaultPrevented: false}, evt);
    const prevent = evt.preventDefault, stop = evt.stopPropagation;
    event.preventDefault = function () { this.defaultPrevented = true; if (prevent) prevent.call(this); };
    event.stopPropagation = function () { this.cancelBubble = true; if (stop) stop.call(this); };
    event.stopImmediatePropagation = function () { this._immediateStopped = true; this.stopPropagation(); };
    const path = [];
    for (let cur = event.target || this; cur; cur = cur.parentNode) path.push(cur);
    if (!path.includes(this)) path.push(this);
    const fire = (node, capture, phase) => {
      event.currentTarget = node;
      event.eventPhase = phase;
      if (node._fire) node._fire(event, capture);
    };
    for (let i = path.length - 1; i > 0; i--) {
      fire(path[i], true, 1);
      if (event.cancelBubble) return !event.defaultPrevented;
    }
    fire(path[0], true, 2);
    if (!event._immediateStopped) fire(path[0], false, 2);
    if (event.bubbles && !event.cancelBubble) {
      for (let i = 1; i < path.length; i++) {
        fire(path[i], false, 3);
        if (event.cancelBubble) break;
      }
    }
    return !event.defaultPrevented;
  };
  return target;
}

function makeFakeDoc() {
  let activeElement = null;
  let doc;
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
      if (typeof child === 'string') { const text = makeNode('#text'); text._text = child; child = text; }
      else if (child.parentNode) child.parentNode.children = child.parentNode.children.filter(c => c !== child);
      child.parentNode = el;
      setConnected(child, el.isConnected);
      if (front) el.children.unshift(child);
      else el.children.push(child);
    };
    const el = {
      tagName: tag.toUpperCase(),
      get ownerDocument() { return doc; },
      _className: '',
      _value: '',
      _text: '',
      dataset: {},
      attrs: {},
      children: [],
      listeners: {},
      style: {
        _props: {},
        setProperty(k, v) { this._props[k] = String(v); },
        removeProperty(k) { delete this._props[k]; },
        getPropertyValue(k) { return this._props[k] || ''; }
      },
      disabled: false,
      checked: false,
      offsetWidth: 100,
      offsetHeight: 26,
      clientWidth: 100,
      clientHeight: 26,
      hidden: false,
      parentNode: null,
      isConnected: true,
      tabIndex: 0,
      get className() { return el._className; },
      set className(v) { el._className = String(v || ''); },
      get textContent() {
        if (el.tagName === '#TEXT') return el._text;
        if (!el.children.length) return el._text;
        return el._text + el.children.map(c => c.textContent).join('');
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
      get firstChild() { return el.children[0] || null; },
      get lastChild() { return el.children[el.children.length - 1] || null; },
      get nextSibling() {
        if (!el.parentNode) return null;
        const i = el.parentNode.children.indexOf(el);
        return i >= 0 ? el.parentNode.children[i + 1] || null : null;
      },
      getBoundingClientRect: () => el._rect || ({ left: 0, right: 100, top: 0, bottom: 26, width: el.tagName === 'ASIDE' ? 360 : 100, height: el.tagName === 'ASIDE' ? 400 : 26 }),
      getClientRects() { return [el.getBoundingClientRect()]; },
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
        else if (k.startsWith('data-')) el.dataset[k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase())] = String(v);
        else el.attrs[k] = String(v);
      },
      getAttribute(k) {
        if (k.startsWith('data-')) return el.dataset[k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase())] ?? null;
        if (k === 'class') return el._className || null;
        return Object.prototype.hasOwnProperty.call(el.attrs, k) ? el.attrs[k] : null;
      },
      removeAttribute(k) {
        if (k.startsWith('data-')) delete el.dataset[k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase())];
        else delete el.attrs[k];
      },
      hasAttribute(k) {
        if (k.startsWith('data-')) return Object.prototype.hasOwnProperty.call(el.dataset, k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase()));
        return Object.prototype.hasOwnProperty.call(el.attrs, k);
      },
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
      click() { if (!el.disabled) el.dispatchEvent({ type: 'click', bubbles: true }); },
      appendChild(node) { el.append(node); return node; },
      removeChild(node) { if (node.parentNode === el) node.remove(); return node; },
      insertBefore(node, ref) {
        add(node);
        if (ref && el.children.includes(ref)) {
          el.children.pop();
          el.children.splice(el.children.indexOf(ref), 0, node);
        }
        return node;
      },
      matches(selector) { return matchSelector(el, selector); },
      select() {},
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
    eventTarget(el);
    if (el.tagName === 'DIALOG') {
      el.open = false;
      el.showModal = () => { el.open = true; el.attrs.open = ''; };
      el.close = () => {
        el.open = false;
        delete el.attrs.open;
        el.dispatchEvent({type: 'close'});
      };
    }
    return el;
  }
  doc = {
    get activeElement() { return activeElement; },
    body: makeNode('body'),
    documentElement: makeNode('html'),
    querySelector(selector) { return this.body.querySelector(selector); },
    createElement: makeNode,
    createTextNode: text => { const node = makeNode('#text'); node.textContent = text; return node; },
    createElementNS: (_, tag) => makeNode(tag),
  };
  eventTarget(doc);
  doc.documentElement.append(doc.body);
  doc.documentElement.parentNode = doc;

  return { doc, makeNode };
}

function buildView(routing, scope = 'global', callerHarness = 'claude', leadHarness = callerHarness, unavailable = {}, globalRouting = routing, projectRouting = scope === 'project' ? routing : null) {
  const SINGLE_SLOT_TIERS = {
    decision: 'small',
    'compaction-summary': 'small',
    'worker-supervisor-triage': 'small',
    'worker-supervisor-alert': 'medium',
    'whiteboard-executor': '@lead.medium',
    'whiteboard-explore': 'small'
  };
  const inherits = scope === 'project' && !routing;
  if (inherits) routing = globalRouting;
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
    'worker-supervisor-alert': 'role',
    decision: 'role',
    'compaction-summary': 'role',
    'whiteboard-executor': 'role',
    'whiteboard-explore': 'role'
  };
  const allNames = [...Object.keys(kinds), ...Object.keys(storedNodes).filter(n => !(n in kinds))];
  const rawNodes = {};
  for (const name of allNames) {
    const def = defaultsByNode[name] || {};
    const ov = storedNodes[name];
    const ptrs = Object.assign({}, def, ov || {});
    const singleTier = SINGLE_SLOT_TIERS[name];
    const kind = kinds[name] || (singleTier ? 'role' : 'user');
    rawNodes[name] = {
      name,
      kind,
      size: name === 'worker-supervisor-triage' ? 'small' : name === 'worker-supervisor-alert' ? 'medium' : kind === 'role' ? (singleTier ? singleTier.slice(singleTier.lastIndexOf('.') + 1) : 'large') : '',
      pointers: ptrs,
      defaults: def,
      overrides: ov
    };
  }
  // Mirror IsTierPin for normalized slots. Ownership determines shadowing
  // and references even when a Project pin is absent from the legacy card.
  const validPin = (name, b) => tierPins.isPin(name, b) && !tierPins.slotError(b) &&
    (!b.provider || (b.harness === 'werk' && /^(?:openrouter|openai|local\/[a-z0-9][a-z0-9-]{0,63})$/.test(b.provider)));
  const bundleList = (value, project = false) => Object.entries(value?.bundles || {}).map(([name, b]) => ({
    name, ...b, mode: b.slots ? 'multi' : 'legacy', legacy_project: project && !validPin(name, b),
    shadows_global_bundle: project && !!globalRouting?.bundles?.[name], read_only: scope === 'project',
    inbound: [], route: {token: name, harness: b.harness, model: b.model}
  }));
  const globalBundles = bundleList(globalRouting);
  const projectBundles = scope === 'project' && !inherits ? bundleList(routing, true) : [];
  const bundles = scope === 'project'
    ? [...globalBundles.filter(b => !projectBundles.some(p => p.name === b.name)), ...projectBundles]
    : globalBundles;

  function resolve(name, size, single) {
    let cur = name;
    let curSize = size;
    const hops = [];
    for (let i = 0; i < 8; i++) {
      const n = rawNodes[cur];
      if (!n) return { token: name + ':' + size, size, error: 'dangling node ' + cur, hops };
      const singleNode = single && cur === name;
      const exact = !singleNode && n.pointers[curSize] !== undefined ? n.pointers[curSize] : undefined;
      const ptr = singleNode ? (n.pointers['*'] || '') : (exact !== undefined ? exact : n.pointers['*'] || '');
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
    const single = n.kind === 'role' && Boolean(SINGLE_SLOT_TIERS[n.name]);
    const out = {
      name: n.name, kind: n.kind, size: n.size, pointers: n.pointers, defaults: n.defaults,
      single_slot: single,
      shadows_global_bundle: bundles.some(b => b.name === n.name),
      overrides: n.overrides, edges, depth: n.kind === 'role' ? 2 : 1, inbound: [],
      routes: ['small', 'medium', 'large', 'xlarge'].map(s => resolve(name, s))
    };
    if (single) out.nominal_tier = SINGLE_SLOT_TIERS[n.name];
    return out;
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
  nodes.forEach(n => {
    n.routes.forEach(availability);
    if (n.single_slot) {
      const nominal = SINGLE_SLOT_TIERS[n.name];
      const size = nominal.slice(nominal.lastIndexOf('.') + 1);
      n.single_route = availability(resolve(n.name, size, true));
    }
  });
  [...new Set([...bundles, ...globalBundles])].forEach(b => {
    const references = (value, refScope) => {
      const refs = [];
      for (const [node, pointers] of [...Object.entries(value?.nodes || {}), ['', value?.bare || {}]]) {
        for (const [selector, target] of Object.entries(pointers)) {
          if (target === b.name || target.startsWith(b.name + ':')) refs.push({scope: refScope, node, selector, target});
        }
      }
      return refs;
    };
    const project = projectBundles.includes(b);
    b.references = project ? references(projectRouting, 'project') : references(globalRouting, 'global');
    const shadowed = projectRouting?.bundles?.[b.name] || projectRouting?.nodes?.[b.name];
    if (!project && !shadowed) b.references.push(...references(projectRouting, 'project'));
    b.inbound = b.references.map(ref => (ref.node || 'bare') + ' ' + ref.selector);
    b.refs = b.references.length;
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
    stored: !inherits && routing && Object.keys(routing).length ? routing : undefined,
    inherits,
    bare: scope === 'project' ? ['small', 'medium', 'large', 'xlarge'].map(size => {
      const pointer = routing?.bare?.[size] || '';
      const bundle = bundles.find(b => b.name === pointer);
      if (bundle && !bundle.slots) return {size, pointer, effective: pointer, route: availability({
        token: size, size, bundle: pointer, harness: bundle.harness, model: bundle.model, effort: bundle.effort,
        hops: [{from: size, to: pointer, via: 'bare'}]
      })};
      const [target, sz] = pointer.split('.'), resolved = sz === '*' ? size : sz || size;
      const dynamic = !pointer || target.startsWith('@');
      const h = target === '@lead' ? leadHarness : dynamic ? callerHarness : target;
      return {size, pointer, effective: pointer, route: availability({token: size, size, resolved, harness: h,
        model: h + '-model', caller_fallthrough: !pointer,
        hops: [{from: size, to: h + '.' + resolved, via: dynamic ? target || 'caller' : 'bare'}]})};
    }) : undefined,
    harness: callerHarness,
    lead_harness: leadHarness,
    harnesses: ['claude', 'codex', 'agy', 'werk', 'pi-rpc'],
    sizes: ['small', 'medium', 'large', 'xlarge'],
    max_hops: 8,
    routing: routing || {},
    revision: 'rev-1',
    collisions: [],
    nodes,
    global_bundles: globalBundles,
    bundles
  };
}

async function mountEditor({ choices = {harnesses: []}, unavailable = {}, viewError = '', descriptions = {}, table = enTable, scope = 'global', editable = true, storedGlobal = null, storedProject = null, badges = null, tierBadges = null, bundleBadge = true, sessionStorageSeed = {}, sessionHarness = '', callerState = {}, storedCaller = '', storedLead = '', canOpenScope, openScope, openTransfer, failScope, selection, workspaceName, globalContextWorktree, snapshotPath, scopeHref, projectOverride, viewPath, refreshChoicesError = false, snapshot = null, harnessTiers = null, omitSingleSlotMetadata = false, adjustView = null, omitOnSaved = false, graphFailures = null, snapshotFailures = null, snapshotHandler = null } = {}) {
  const { doc } = makeFakeDoc();
  const sessionStorage = createMemoryStorage(sessionStorageSeed);
  const localStorage = createMemoryStorage({'ws.settings.tierCaller': storedCaller, 'ws.settings.tierLead': storedLead});
  const storageWrites = [];
  const storageSet = localStorage.setItem;
  localStorage.setItem = (key, value) => { storageWrites.push([key, value]); storageSet(key, value); };
  const requests = [];
  const requestUrls = [];
  const previews = [];
  const saves = [];
  const savePaths = [];
  const harnessRequests = [];
  const harnessSaves = [];
  const savedResults = [];
  const snapshotRequests = [];
  const graphFailureQueue = Array.isArray(graphFailures) ? graphFailures.slice() : null;
  const snapshotFailureQueue = Array.isArray(snapshotFailures) ? snapshotFailures.slice() : null;
  const harnessQueue = Array.isArray(harnessTiers) ? harnessTiers.slice() : null;
  let snapshotState = typeof snapshot === 'function' ? snapshot() : snapshot;
  let harnessHandler = typeof harnessTiers === 'function' ? harnessTiers : null;
  const holdHandles = [];
  const scopeRequests = [];
  const leadRequests = [];
  const choiceRefreshes = [];
  const mutationObservers = [];
  const ioObservers = [];
  const win = {
    wsT: trFrom(table),
    innerWidth: 1440, innerHeight: 1000,
    localStorage,
    sessionStorage,
    requestAnimationFrame(fn) { fn(); }
  };
  eventTarget(win);
  win.window = win;
  doc.parentNode = win;
  win.document = doc;
  doc.documentElement.clientWidth = win.innerWidth;
  doc.documentElement.clientHeight = win.innerHeight;
  // Load the real shared badge/label helpers by default (matching the live page)
  // while allowing no-module tests to opt out via bundleBadge: false. Stored Global
  // badge maps stay opt-in (rename moves, value prunes, body.badges/tier_badges replace).
  let storedBadges = badges ? JSON.parse(JSON.stringify(badges)) : null;
  let storedTierBadges = tierBadges ? JSON.parse(JSON.stringify(tierBadges)) : null;
  if (bundleBadge || badges || tierBadges) win.WsBundleBadge = require('../../../frontend/src/bundle-badge.ts');
  win.WsHoldConfirm = {
    attach(el, opts) {
      const handle = {
        sync() {},
        cancel(reason) { if (opts.onCancel) opts.onCancel(el, reason); },
        destroy() { const i = holdHandles.indexOf(handle); if (i >= 0) holdHandles.splice(i, 1); delete el._holdConfirm; }
      };
      el._holdConfirm = {
        confirm() { if (!el.disabled && holdHandles.includes(handle)) opts.onConfirm(el); },
        cancel: handle.cancel
      };
      holdHandles.push(handle);
      return handle;
    }
  };

  const sandbox = {
    window: win,
    document: doc,
    localStorage,
    sessionStorage,
    URLSearchParams,
    Event: class { constructor(type, options = {}) { Object.assign(this, {type}, options); } },
    setTimeout: fn => { fn(); return 1; },
    clearTimeout() {},
    requestAnimationFrame(fn) { fn(); },
    ResizeObserver: undefined,
    IntersectionObserver: class {
      constructor(fn, opts) { this.fn = fn; this.opts = opts; this.targets = []; this.disconnected = false; ioObservers.push(this); }
      observe(t) { this.targets.push(t); }
      unobserve(t) { const i = this.targets.indexOf(t); if (i >= 0) this.targets.splice(i, 1); }
      disconnect() { this.disconnected = true; this.targets = []; }
      fire(isIntersecting) { this.fn([{ isIntersecting: !!isIntersecting, target: this.targets[0] || null, intersectionRatio: isIntersecting ? 1 : 0 }], this); }
    },
    MutationObserver: class {
      constructor(fn) { this.fn = fn; mutationObservers.push(this); }
      observe() { this.active = true; }
      disconnect() { this.active = false; }
    },
    CSS: { escape: s => s },
    fetch: async (url, opts) => {
      if (url === '/support/choices/refresh') {
        choiceRefreshes.push(opts);
        if (refreshChoicesError) return {ok: false, status: 500, json: async () => ({error: 'refresh failed'})};
        return {ok: true, status: 200, json: async () => ({ok: true})};
      }
      if (url === '/support/choices' || url === '/api/config/tier-choices') {
        return {ok: true, status: 200, json: async () => choices};
      }
      if (url === '/api/config/set' || url === '/api/config/reset') {
        const body = JSON.parse(opts.body);
        saves.push(body);
        savePaths.push(url);
        let value = url.endsWith('/reset') ? null : body.value;
        if (body.scope === 'global' && body.bundle_rename) {
          const {from, to} = body.bundle_rename;
          assert.ok(value.bundles[from], 'rename source exists in posted value');
          assert.equal(value.bundles[to], undefined, 'rename target is not already stored');
          value = JSON.parse(JSON.stringify(value));
          value.bundles[to] = value.bundles[from];
          delete value.bundles[from];
          for (const pointers of [...Object.values(value.nodes || {}), value.bare || {}]) {
            for (const [selector, pointer] of Object.entries(pointers)) {
              if (pointer === from || pointer.startsWith(from + ':')) pointers[selector] = to + pointer.slice(from.length);
            }
          }
        }
        if (body.scope === 'project') storedProject = value;
        else storedGlobal = value;
        if (storedBadges && body.scope !== 'project') {
          if (body.badges) storedBadges = JSON.parse(JSON.stringify(body.badges));
          else if (body.bundle_rename && storedBadges[body.bundle_rename.from]) {
            storedBadges[body.bundle_rename.to] = storedBadges[body.bundle_rename.from];
            delete storedBadges[body.bundle_rename.from];
          }
          for (const slug of Object.keys(storedBadges)) if (!value || !value.bundles || !value.bundles[slug]) delete storedBadges[slug];
        }
        if ((storedTierBadges || body.tier_badges) && body.scope !== 'project') {
          if (value === null) {
            if (storedTierBadges) storedTierBadges = {};
          } else {
            if (body.tier_badges) storedTierBadges = JSON.parse(JSON.stringify(body.tier_badges));
            else if (body.bundle_rename && storedTierBadges && storedTierBadges[body.bundle_rename.from]) {
              storedTierBadges[body.bundle_rename.to] = storedTierBadges[body.bundle_rename.from];
              delete storedTierBadges[body.bundle_rename.from];
            }
            for (const slug of Object.keys(storedTierBadges)) {
              const b = value && value.bundles && value.bundles[slug];
              if (!b || !b.slots || typeof b.slots !== 'object') {
                delete storedTierBadges[slug];
                continue;
              }
              for (const sz of Object.keys(storedTierBadges[slug] || {})) {
                if (!b.slots[sz]) delete storedTierBadges[slug][sz];
              }
              if (!Object.keys(storedTierBadges[slug] || {}).length) delete storedTierBadges[slug];
            }
          }
        }
        return {ok: true, status: 200, json: async () => ({revision: 'rev-next', project_references_left: []})};
      }
      if (url.startsWith('/api/config/tier-routing?')) {
        requestUrls.push(url);
        if (graphFailureQueue && graphFailureQueue.length && graphFailureQueue.shift()) throw new Error('injected graph refresh failure');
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
        const h = ['claude', 'codex', 'agy', 'werk', 'pi-rpc'].includes(requested) ? requested : 'claude';
        const stored = sc === 'project' ? storedProject : storedGlobal;
        const v = buildView(stored, sc, h, u.searchParams.get("lead_harness") || h, unavailable, sc === 'project' ? storedGlobal : stored, storedProject);
        v.error = viewError;
        v.path = viewPath || (sc === 'project' ? '/ws/alpha/project.json' : '/home/.config/ws/config.json');
        if (sc === 'global') v.project_override = projectOverride !== undefined ? !!projectOverride : !!storedProject;
        if (storedBadges) v.badges = JSON.parse(JSON.stringify(storedBadges));
        if (storedTierBadges) v.tier_badges = JSON.parse(JSON.stringify(storedTierBadges));
        v.nodes.forEach(n => { if (Object.hasOwn(descriptions, n.name)) n.description = descriptions[n.name]; });
        if (omitSingleSlotMetadata) v.nodes.forEach(n => { delete n.single_slot; delete n.nominal_tier; delete n.single_route; });
        if (typeof adjustView === 'function') adjustView(v, {scope: sc, preview: false});
        return { ok: true, status: 200, json: async () => v };
      }
      if (url === '/api/config/tier-routing/preview') {
        const body = JSON.parse(opts.body);
        previews.push(body);
        const v = buildView(body.value, body.scope, body.harness || 'claude', body.lead_harness || body.harness || 'claude', unavailable, body.scope === 'project' ? storedGlobal : body.value, body.scope === 'project' ? body.value : storedProject);
        v.path = viewPath || (body.scope === 'project' ? '/ws/alpha/project.json' : '/home/.config/ws/config.json');
        if (omitSingleSlotMetadata) v.nodes.forEach(n => { delete n.single_slot; delete n.nominal_tier; delete n.single_route; });
        if (typeof adjustView === 'function') adjustView(v, {scope: body.scope, preview: true});
        return { ok: true, status: 200, json: async () => v };
      }
      if (url.startsWith('/api/config/snapshot')) {
        snapshotRequests.push(url);
        if (snapshotFailureQueue && snapshotFailureQueue.length && snapshotFailureQueue.shift()) throw new Error('injected snapshot failure');
        const u = new URL('http://localhost' + url);
        let payload = {
          scope: u.searchParams.get('scope') || 'global', target: u.searchParams.get('target') || '',
          context: {worktree: u.searchParams.get('worktree') || '', session: u.searchParams.get('session') || ''},
          path: snapshotPath || '',
          entries: snapshotState && Array.isArray(snapshotState.entries) ? JSON.parse(JSON.stringify(snapshotState.entries)) : []
        };
        if (typeof snapshotHandler === 'function') {
          let spec = snapshotHandler(url, {index: snapshotRequests.length - 1, snapshot: snapshotState});
          if (spec && typeof spec.then === 'function') spec = await spec;
          if (spec instanceof Error) throw spec;
          if (spec && typeof spec === 'object' && ('status' in spec || 'ok' in spec || 'json' in spec || 'body' in spec || 'throw' in spec)) {
            if (spec.throw) { if (spec.throw instanceof Error) throw spec.throw; throw new Error(String(spec.throw)); }
            const status = spec.status != null ? spec.status : (spec.ok === false ? 500 : 200);
            const ok = spec.ok != null ? spec.ok : (status >= 200 && status < 300);
            return { ok, status, json: async () => {
              if (spec.rejectJson || spec.plain) throw new Error('not json');
              if (typeof spec.json === 'function') return spec.json(url);
              if (spec.json !== undefined) return spec.json;
              if (spec.body !== undefined) return spec.body;
              return {};
            } };
          }
          if (spec && typeof spec === 'object') payload = Object.assign(payload, spec);
        }
        return { ok: true, status: 200, json: async () => payload };
      }
      if (url === '/api/config/harness-tiers') {
        const body = JSON.parse(opts.body);
        harnessRequests.push(body);
        harnessSaves.push(body);
        let spec;
        if (harnessHandler) spec = harnessHandler(body, {index: harnessRequests.length - 1, snapshot: snapshotState, storedGlobal, storedProject});
        else if (harnessQueue && harnessQueue.length) spec = harnessQueue.shift();
        else {
          const slots = {};
          const entries = (snapshotState && Array.isArray(snapshotState.entries)) ? snapshotState.entries : [];
          for (const size of ['small', 'medium', 'large', 'xlarge']) {
            const edit = (body.slots && body.slots[size]) || {action: 'reset'};
            const existing = entries.find(e => e && e.key === 'agents.tier' && e.selectors && e.selectors.harness === body.harness && e.selectors.tier === size);
            const dflt = (existing && existing.default) || {};
            if (edit.action === 'reset') slots[size] = {stored: null, resolved: JSON.parse(JSON.stringify(dflt))};
            else {
              const stored = {};
              ['backend', 'model', 'effort', 'provider'].forEach(k => { if (Object.prototype.hasOwnProperty.call(edit, k)) stored[k] = edit[k]; });
              slots[size] = {stored, resolved: Object.assign({}, JSON.parse(JSON.stringify(dflt)), JSON.parse(JSON.stringify(stored)))};
            }
          }
          spec = {scope: body.scope, target: body.target, context: body.context, harness: body.harness, slots};
        }
        if (typeof spec === 'function') spec = spec(body);
        if (spec && typeof spec.then === 'function') spec = await spec;
        if (spec instanceof Error) throw spec;
        if (spec === 'throw') throw new Error('injected harness-tiers transport failure');
        if (spec && spec.throw) { if (spec.throw instanceof Error) throw spec.throw; throw new Error(String(spec.throw)); }
        if (spec && typeof spec === 'object' && ('status' in spec || 'ok' in spec || 'json' in spec || 'body' in spec || 'plain' in spec || 'rejectJson' in spec)) {
          const status = spec.status != null ? spec.status : (spec.ok === false ? 500 : 200);
          const ok = spec.ok != null ? spec.ok : (status >= 200 && status < 300);
          return {
            ok, status,
            json: async () => {
              if (spec.rejectJson || spec.plain) throw new Error('not json');
              if (typeof spec.json === 'function') return spec.json(body);
              if (spec.json !== undefined) return spec.json;
              if (spec.body !== undefined) return spec.body;
              return {};
            }
          };
        }
        return { ok: true, status: 200, json: async () => spec };
      }
      throw new Error('unexpected fetch: ' + url);
    }
  };
  win.WsTierPins = tierPins;
  vm.createContext(sandbox);
  installModelPicker(sandbox, { classes: { Node: FakeNode, Element: FakeNode, HTMLInputElement: FakeInputElement } });
  for (const name of [
    'dashboard-settings-combobox.js',
    'dashboard-settings-tiers-model-reach.js',
    'dashboard-settings-tiers-model.js',
    'dashboard-settings-tiers-bundle-ops.js',
    'dashboard-settings-tiers-graph-layout.js',
    'dashboard-settings-tiers-graph.js',
    'dashboard-settings-tiers-badges.js',
    'dashboard-settings-tiers-bundle-matrix.js',
    'dashboard-settings-tiers-bundle-modal-controls.js',
    'dashboard-settings-tiers-bundle-modal-render.js',
    'dashboard-settings-tiers-bundle-modal.js',
    'dashboard-settings-tiers-tip.js',
    'dashboard-settings-tiers-drag.js',
    'dashboard-settings-tiers-inspector-helpers.js',
    'dashboard-settings-tiers-inspector.js',
    'dashboard-settings-tiers-state.js',
    'dashboard-settings-tiers-actions.js',
    'dashboard-settings-tiers.js'
  ]) {
    vm.runInContext(fs.readFileSync(path.join(assetsDir, name), 'utf8'), sandbox, { filename: name });
  }

  let state;
  const createModal = win.WsTierBundleModal.create;
  win.WsTierBundleModal.create = host => { state = host.S; return createModal(host); };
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
    snapshot: snapshotState ? () => snapshotState : undefined,
    onSaved: omitOnSaved ? undefined : function (result, written) {
      savedResults.push({result, written});
      if (!result || !result.entry) return;
      const snap = snapshotState;
      if (!snap || !Array.isArray(snap.entries)) return;
      const idOf = item => JSON.stringify([item.key, item.selectors && item.selectors.harness || '', item.selectors && item.selectors.tier || '']);
      const affected = new Map((result.affected_entries || [result.entry]).map(item => [idOf(item), item]));
      snap.entries = snap.entries.map(item => affected.get(idOf(item)) || item);
    },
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
  return { card, win, doc, state, saves, savePaths, holdHandles, sessionStorage, localStorage, storageWrites, previews, requests, requestUrls, scopeRequests, leadRequests, choiceRefreshes, ioObservers,
    harnessRequests, harnessSaves, savedResults, snapshotRequests,
    getSnapshot: () => snapshotState,
    replaceStored: (sc, value) => { if (sc === 'global') storedGlobal = value; else storedProject = value; },
    storedBadges: () => storedBadges,
    storedTierBadges: () => storedTierBadges,
    flushMutations: () => mutationObservers.filter(o => o.active).forEach(o => o.fn()) };
}

function selectNode(card, name) {
  const n = card.querySelector('[data-node="' + name + '"]');
  assert.ok(n, 'node ' + name + ' exists');
  n.dispatchEvent({ type: 'keydown', key: 'Enter', bubbles: true });
}

const tick = () => new Promise(r => setImmediate(r));

module.exports = { assetsDir, enTable, koTable, mountEditor, selectNode, tick };
