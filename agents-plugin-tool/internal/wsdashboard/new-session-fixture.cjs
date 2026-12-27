const { readAssetSource } = require('./testdata/asset-source.cjs');
const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const { installModelPicker, flushScheduler, popupOf, optionsOf } = require('./testdata/model-picker-fixture.cjs');

function makeEnv(opts = {}) {
  const doc = { listeners: {}, activeElement: null, hidden: false };
  const camelToKebab = (s) => String(s).replace(/[A-Z]/g, (m) => '-' + m.toLowerCase());
  const kebabToCamel = (s) => String(s).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
  function matchCompound(el, sel) {
    if (!el || el.nodeType !== 1) return false;
    let s = sel.trim();
    if (!s) return false;
    if (s.includes(':disabled')) {
      if (!el.disabled) return false;
      s = s.replace(':disabled', '');
    }
    if (s.includes(':enabled')) {
      if (el.disabled) return false;
      s = s.replace(':enabled', '');
    }
    if (!s) return true;
    const tagM = s.match(/^[a-zA-Z][a-zA-Z0-9-]*/);
    if (tagM) {
      if (el.tagName !== tagM[0].toUpperCase()) return false;
      s = s.slice(tagM[0].length);
    }
    for (const m of s.matchAll(/#([\w-]+)/g)) if (el.id !== m[1]) return false;
    s = s.replace(/#[\w-]+/g, '');
    for (const m of s.matchAll(/\.([\w-]+)/g)) if (!el.classList.contains(m[1])) return false;
    s = s.replace(/\.[\w-]+/g, '');
    for (const m of s.matchAll(/\[([\w-]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\]]*)))?\]/g)) {
      const name = m[1], expected = m[2] !== undefined ? m[2] : (m[3] !== undefined ? m[3] : m[4]);
      if (!el.hasAttribute(name)) return false;
      if (expected !== undefined && el.getAttribute(name) !== expected) return false;
    }
    s = s.replace(/\[[^\]]*\]/g, '');
    return s.trim() === '';
  }
  function matches(el, selector) {
    return String(selector).split(',').some((part) => {
      const tokens = part.trim().split(/\s+/).filter(Boolean);
      if (!tokens.length) return false;
      if (!matchCompound(el, tokens[tokens.length - 1])) return false;
      let cur = el.parentNode;
      for (let i = tokens.length - 2; i >= 0; i--) {
        while (cur && !matchCompound(cur, tokens[i])) cur = cur.parentNode;
        if (!cur) return false;
        cur = cur.parentNode;
      }
      return true;
    });
  }
  function makeEventTarget(obj) {
    obj._listeners = {};
    obj.addEventListener = function (type, fn, options) {
      if (!fn) return;
      const capture = typeof options === 'boolean' ? options : !!(options && options.capture);
      const signal = options && typeof options === 'object' ? options.signal : null;
      if (signal && signal.aborted) return;
      const entry = { fn, capture };
      (this._listeners[type] ||= []).push(entry);
      if (signal) signal.addEventListener('abort', () => this.removeEventListener(type, fn, capture));
      if (this.events) {
        if (!this.events[type]) {
          this.events[type] = (...args) => this.dispatchEvent(Object.assign({ type }, args[0] || {}));
        }
      }
    };
    obj.removeEventListener = function (type, fn, options) {
      const capture = typeof options === 'boolean' ? options : !!(options && options.capture);
      const list = this._listeners[type];
      if (!list) return;
      this._listeners[type] = list.filter((e) => !(e.fn === fn && e.capture === capture));
    };
  }
  class FakeClassList {
    constructor(el) { this.el = el; this.set = new Set(); }
    _sync() { this.el._cls = [...this.set].join(' '); }
    _load(v) { this.set = new Set(String(v || '').split(/\s+/).filter(Boolean)); this._sync(); }
    add(...names) { names.forEach((n) => { if (n) this.set.add(n); }); this._sync(); }
    remove(...names) { names.forEach((n) => this.set.delete(n)); this._sync(); }
    toggle(n, on) { const next = on === undefined ? !this.set.has(n) : !!on; if (next) this.set.add(n); else this.set.delete(n); this._sync(); return next; }
    contains(n) { return this.set.has(n); }
  }
  class Element {
    constructor(tag, cls = '', text = '', isDoc = null) {
      this.tag = tag;
      this.tagName = String(tag).toUpperCase();
      this.nodeType = tag === '#text' ? 3 : 1;
      this.ownerDocument = isDoc;
      this.children = [];
      this.childNodes = this.children;
      this.attrs = {};
      this.events = {};
      this.listeners = this.events;
      this.style = {
        _props: Object.create(null),
        setProperty(k, v) { this._props[k] = String(v); this[k] = String(v); },
        removeProperty(k) { delete this._props[k]; delete this[k]; },
        getPropertyValue(k) { return this._props[k] || this[k] || ''; },
      };
      this.hidden = false;
      this.disabled = false;
      this.readOnly = false;
      this.checked = false;
      this.selected = false;
      this._value = '';
      this.parentNode = null;
      this.popover = null;
      this._text = text == null ? '' : String(text);
      this._cls = new Set();
      this.classList = new FakeClassList(this);
      this.classList._load(cls || '');
      this._dataset = {};
      const el = this;
      this.dataset = new Proxy(this._dataset, {
        get(target, prop) { return target[prop]; },
        set(target, prop, value) {
          target[prop] = String(value);
          el.attrs['data-' + camelToKebab(prop)] = String(value);
          return true;
        },
      });
      makeEventTarget(this);
    }
    get className() { return this.cls || ''; }
    set className(v) { this._cls = String(v || ''); if (this.classList) this.classList.set = new Set(String(v || '').split(/\s+/).filter(Boolean)); }
    set cls(v) { this._cls = String(v || ''); if (this.classList) this.classList.set = new Set(String(v || '').split(/\s+/).filter(Boolean)); }
    get cls() { return this._cls || ''; }
    set tag(v) { this._tag = String(v); this.tagName = String(v).toUpperCase(); }
    get tag() { return this._tag; }
    set id(v) { this.attrs.id = String(v); }
    get id() { return this.attrs.id || ''; }
    set title(v) { this.attrs.title = String(v); }
    get title() { return this.attrs.title || ''; }
    set text(v) { this._text = v == null ? '' : String(v); }
    get text() { return this._text; }
    set textContent(v) {
      this.children.forEach((c) => { c.parentNode = null; });
      this.children.length = 0;
      this._text = v == null ? '' : String(v);
    }
    get textContent() {
      return this._text + this.children.map((c) => c.textContent).join('');
    }
    get value() { return this._value || (this.tag === 'select' && this.children[0] ? this.children[0].value : ''); }
    set value(v) { this._value = String(v == null ? '' : v); }
    get firstChild() { return this.children[0] || null; }
    get lastChild() { return this.children[this.children.length - 1] || null; }
    get nextSibling() { if (!this.parentNode) return null; const a = this.parentNode.children; return a[a.indexOf(this) + 1] || null; }
    get previousSibling() { if (!this.parentNode) return null; const a = this.parentNode.children; return a[a.indexOf(this) - 1] || null; }
    get parentElement() { return this.parentNode && this.parentNode.nodeType === 1 ? this.parentNode : null; }
    get isConnected() { let n = this; while (n) { if (n === doc.body) return true; n = n.parentNode; } return false; }
    setAttribute(k, v) {
      v = String(v);
      this.attrs[k] = v;
      if (k === 'class') this.classList._load(v);
      if (k.startsWith('data-')) this._dataset[kebabToCamel(k.slice(5))] = v;
    }
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
    removeAttribute(k) { delete this.attrs[k]; if (k.startsWith('data-')) delete this._dataset[kebabToCamel(k.slice(5))]; }
    toggleAttribute(k, on) {
      const next = on === undefined ? !this.hasAttribute(k) : !!on;
      if (next) this.setAttribute(k, ''); else this.removeAttribute(k);
      return next;
    }
    appendChild(c) {
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      this.children.push(c);
      return c;
    }
    insertBefore(c, ref) {
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      const idx = ref ? this.children.indexOf(ref) : -1;
      if (idx < 0) this.children.push(c); else this.children.splice(idx, 0, c);
      return c;
    }
    append(...items) { for (const c of items) this.appendChild(typeof c === 'string' ? new Element('#text', '', c, doc) : c); }
    removeChild(c) {
      const i = this.children.indexOf(c);
      if (i >= 0) {
        this.children.splice(i, 1); c.parentNode = null;
        if (doc.activeElement && c.contains(doc.activeElement)) doc.activeElement = null;
      }
      return c;
    }
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
    after(...items) {
      if (!this.parentNode) return;
      const parent = this.parentNode, ref = this.nextSibling;
      for (const item of items) parent.insertBefore(item, ref);
    }
    replaceChildren(...items) {
      for (const c of this.children.slice()) this.removeChild(c);
      for (const item of items) this.appendChild(item);
    }
    get nextElementSibling() { let n = this.nextSibling; while (n && n.nodeType !== 1) n = n.nextSibling; return n; }
    get previousElementSibling() { let n = this.previousSibling; while (n && n.nodeType !== 1) n = n.previousSibling; return n; }
    get firstElementChild() { return this.children.find((c) => c.nodeType === 1) || null; }
    click() { return this.dispatchEvent({ type: 'click' }); }
    contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; }
    matches(sel) { return matches(this, sel); }
    closest(sel) { for (let n = this; n && n.nodeType === 1; n = n.parentNode) if (matches(n, sel)) return n; return null; }
    descendants() {
      const out = [];
      const walk = (n) => n.children.forEach((c) => { out.push(c); walk(c); });
      walk(this);
      return out;
    }
    querySelectorAll(sel) {
      if (sel === '.is-active' || /^\.[\w-]+$/.test(sel)) return this.descendants().filter((n) => matches(n, sel));
      if (sel === '[role="option"]') return this.descendants().filter((n) => n.getAttribute('role') === 'option');
      return this.descendants().filter((n) => matches(n, sel));
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    findByClass(cls) { return this.descendants().find((n) => n.cls.split(/\s+/).includes(cls)) || null; }
    focus() {
      if (doc.activeElement === this) return;
      doc.activeElement = this;
      if (!this._suppressFocus) dispatchEventOn(this, { type: 'focus' });
    }
    blur() {
      if (doc.activeElement === this) doc.activeElement = null;
      if (this.events.blur) this.events.blur({ type: 'blur', target: this });
    }
    getBoundingClientRect() {
      return this.rect || { top: 10, left: 10, bottom: 34, right: 130, width: 120, height: 24, x: 10, y: 10 };
    }
    getClientRects() { return [this.getBoundingClientRect()]; }
    scrollIntoView() {}
    showModal() { this.open = true; }
    close() { this.open = false; if (this.events.close) this.events.close({ type: 'close', target: this }); }
    showPopover() {}
    hidePopover() {}
    dispatchEvent(ev) {
      if (!ev.type) throw new Error('event type required');
      ev.target = ev.target || this;
      return dispatchEventOn(this, ev);
    }
  }
  const Node = Element;
  class HTMLInputElement {
    static [Symbol.hasInstance](obj) { return !!obj && obj.tagName === 'INPUT'; }
  }
  function listenerCall(list, ev, wantCapture) {
    for (const entry of (list || []).slice()) {
      if (!!entry.capture !== !!wantCapture) continue;
      if (!ev._listeners) ev._listeners = [];
      if (!ev._listeners.includes(entry)) ev._listeners.push(entry);
      entry.fn.call(ev.currentTarget, ev);
      if (ev._stopImmediate) break;
    }
  }
  function dispatchEventOn(target, ev) {
    if (!ev.preventDefault) ev.preventDefault = function () { this.defaultPrevented = true; };
    if (!ev.stopPropagation) ev.stopPropagation = function () { this._stopped = true; };
    if (!ev.stopImmediatePropagation) ev.stopImmediatePropagation = function () { this._stopped = true; this._stopImmediate = true; };
    ev.defaultPrevented = !!ev.defaultPrevented;
    ev.target = ev.target || target;
    ev._listeners = [];
    // Build path from target to document root.
    const path = [];
    let n = target;
    while (n) { path.push(n); if (n === doc || n === doc.body) break; n = n.parentNode; }
    if (path[path.length - 1] !== doc) path.push(doc);
    // Capture phase (outer to inner).
    ev._capture = { removed: !!ev._capture };
    for (let i = path.length - 1; i >= 0; i--) {
      if (ev._stopped) break;
      ev.currentTarget = path[i];
      if (path[i]._listeners) listenerCall(path[i]._listeners[ev.type], ev, true);
    }
    // Bubble phase (inner to outer) unless stopped or non-bubbling on ancestor.
    if (!ev._stopped) {
      for (let i = 0; i < path.length; i++) {
        if (ev._stopped) break;
        if (i > 0 && ev.bubbles === false) break;
        if (i === 0 && ev.bubbles === false && path[i] !== target) break;
        ev.currentTarget = path[i];
        if (path[i]._listeners) listenerCall(path[i]._listeners[ev.type], ev, false);
      }
    }
    ev.currentTarget = null;
    return !ev.defaultPrevented;
  }
  doc.createElement = (tag) => new Element(tag, '', '', doc);
  // Document supports event listeners directly (capture outside clicks, account change).
  makeEventTarget(doc);
  doc.documentElement = new Element('html', '', '', doc);
  doc.body = new Element('body', '', '', doc);
  doc.documentElement.appendChild(doc.body);
  doc.documentElement.clientWidth = opts.innerWidth || 1024;
  doc.documentElement.clientHeight = opts.innerHeight || 768;
  doc.body.parentNode = doc.documentElement;
  doc.getElementById = (id) => doc.body.descendants().find((n) => n.id === id) || null;
  doc.dispatchEvent = function (ev) { return dispatchEventOn(this, ev); };
  doc.fire = function (type, target, extra = {}) {
    return dispatchEventOn(target || doc, Object.assign({ type, bubbles: true }, extra));
  };
  class FakeEvent {
    constructor(type, init = {}) {
      this.type = type;
      this.bubbles = !!init.bubbles;
      this.detail = init.detail;
      this.key = init.key;
      this.defaultPrevented = false;
    }
    preventDefault() { this.defaultPrevented = true; }
    stopPropagation() { this._stopped = true; }
    stopImmediatePropagation() { this._stopped = true; this._stopImmediate = true; }
  }

  const dialogs = [], sessionWrites = [], docEvents = [], fetchCalls = [];
  const win = {
    document: doc,
    Node, Element, HTMLInputElement,
    Event: FakeEvent,
    CustomEvent: FakeEvent,
    AbortController: globalThis.AbortController,
    AbortSignal: globalThis.AbortSignal,
    performance: { now: () => Date.now() },
    innerWidth: opts.innerWidth || 1024,
    innerHeight: opts.innerHeight || 768,
    getComputedStyle: () => ({ getPropertyValue: () => '', visibility: 'visible', display: 'block' }),
    location: { origin: 'http://127.0.0.1' },
    parent: null,
    localStorage: opts.localStorage || { getItem: () => null, setItem() {} },
  };
  makeEventTarget(win);
  win.window = win;
  win.parent = win;
  const makeFetchResponse = (status, data) => {
    const text = typeof data === 'string' ? data : JSON.stringify(data === undefined ? {} : data);
    return { ok: status >= 200 && status < 300, status, async text() { return text; }, async json() { return text ? JSON.parse(text) : null; } };
  };
  const fetchImpl = opts.fetch || ((url, init = {}) => {
    fetchCalls.push({ url: String(url), init });
    if (String(url) === '/api/ext/chat/plugins') return makeFetchResponse(200, { plugins: opts.plugins || [] });
    if (String(url) === '/support/choices') return makeFetchResponse(200, { harnesses: (opts.supChoices && opts.supChoices.harnesses) || [] });
    return makeFetchResponse(404, {});
  });
  win.fetch = fetchImpl;
  const c = {
    window: win,
    document: doc,
    Node, Element, HTMLInputElement,
    Event: FakeEvent,
    CustomEvent: FakeEvent,
    AbortController: globalThis.AbortController,
    AbortSignal: globalThis.AbortSignal,
    structuredClone: globalThis.structuredClone,
    fetch: fetchImpl,
    setTimeout: globalThis.setTimeout, clearTimeout: globalThis.clearTimeout,
    mode: 'index', root: { hasAttribute: () => false }, supChoices: opts.supChoices ?? null,
    localStorage: opts.localStorage || { getItem: () => null, setItem() {} },
    sessionStorage: { setItem(k, v) { sessionWrites.push([k, v]); } },
    doc,
    supHarness(k) { return c.supChoices && c.supChoices.harnesses.find(h => h.harness === k); },
    tkFetch: opts.tkFetch || (() => {}),
    wsT: opts.wsT || ((k, ...a) => a.length ? [k, ...a].join('|') : k),
    mk: (tag, cls, text) => new Element(tag, cls, text, doc),
    rpPop: () => new Element('div', 'rpop', '', doc),
    rpBtn: (cls, text) => { const b = new Element('button', cls, text, doc); b.type = 'button'; return b; },
    rpId: () => 'id' + (++rpSeq),
    gIcon: () => new Element('icon', '', '', doc),
    rpLive: () => true, railPopPlace() {}, railPopClose() {}, railOpen() {}, saveDraft() {}, notifAsk() {}, go() {}, toast() {},
    WsRail: { leadBody: (root, v) => v },
    railPost: opts.railPost || (() => {}),
    requestAnimationFrame: () => 1, cancelAnimationFrame() {},
  };
  let rpSeq = 0;
  // Keep production code's globals aligned with window.
  for (const k of ['document', 'Event', 'CustomEvent', 'AbortController', 'AbortSignal', 'requestAnimationFrame', 'cancelAnimationFrame']) {
    if (!(k in c)) c[k] = win[k];
  }
  // dialogs collects modal roots appended to body (excluding model popups).
  const origAppend = doc.body.appendChild.bind(doc.body);
  doc.body.appendChild = function (child) {
    origAppend(child);
    if (child && !(child.cls || '').split(/\s+/).includes('ws-model-pop')) dialogs.push(child);
    return child;
  };
  const rawDocDispatch = doc.dispatchEvent;
  doc.dispatchEvent = function (ev) { docEvents.push(ev); return rawDocDispatch.call(this, ev); };
  vm.createContext(c);
  if (!opts.withoutModelPicker) installModelPicker(c, { classes: { Node, Element, HTMLInputElement } });
  else {
    win.WsInfoTip = require('../../frontend/src/lib/info-tooltip.ts').infoTip;
    const layoutSrc = require('./testdata/model-picker-fixture.cjs').assetSource('wb/layout-phase.js');
    vm.runInContext(layoutSrc, c, { filename: 'layout-phase.js' });
  }
  if (!win.wsLayoutScheduler) {
    const read = (fn) => { fn(); return { cancel() {} }; };
    win.wsLayoutScheduler = { version: 1, readPhase: read, writePhase: read, cancelOwner() {}, phase: () => '', pending: () => ({ reads: 0, writes: 0, postReads: 0, trailingWrites: 0 }), flush() {} };
  }
  if (!win.wsReadPhase) win.wsReadPhase = win.wsLayoutScheduler.readPhase;
  if (!win.wsWritePhase) win.wsWritePhase = win.wsLayoutScheduler.writePhase;
  c.wsReadPhase = win.wsReadPhase;
  c.wsWritePhase = win.wsWritePhase;
  c.wsLayoutScheduler = win.wsLayoutScheduler;
  // withoutDraft models a source build that lacks the generated controls asset.
  if (!opts.withoutDraft) {
    vm.runInContext(fs.readFileSync(__dirname + '/assets/generated/session-controls-classic.mjs', 'utf8'), c, { filename: 'session-controls-classic.mjs' });
  }
  const source = readAssetSource('wsdashboard', 'dashboard-lead-permissions.js');
  const modal = fs.readFileSync(__dirname + '/assets/dashboard-new-session.js', 'utf8');
  vm.runInContext(fs.readFileSync(__dirname + '/assets/dashboard-tier-picker.js', 'utf8') + source + modal, c);
  const p = c.rpLeadMake(), btn = new Element('button', '', '', doc);
  // The real rail popover host attaches the session popover to the document.
  origAppend(p.el);
  const rawOpen = p.open;
  p.open = function () {
    if (doc.activeElement && p.el.contains(doc.activeElement)) doc.activeElement = null;
    return rawOpen.apply(this, arguments);
  };
  const all = (el, pred) => [ ...(pred(el) ? [el] : []), ...el.children.flatMap(x => all(x, pred)) ];
  const find = (el, pred) => all(el, pred)[0];
  const texts = (el) => [el.text || '', ...el.children.flatMap(texts)].join(' ');
  const tierInput = find(p.el, e => e.attrs['data-tier-picker']);
  const tierBox = tierInput.parentNode.parentNode;
  const tierList = tierBox.children[1];
  const modelInput = find(p.el, e => e.attrs['data-model-input']);
  const modelBox = modelInput.parentNode.parentNode;
  const modelToggle = find(modelBox, e => e.cls.split(/\s+/).includes('ns-cb-tg'));
  const modelTag = find(p.el, e => e.cls.split(/\s+/).includes('ns-tag'));
  const effortKnob = find(p.el, e => e.attrs['data-effort-knob']);
  const effortReset = find(p.el, e => e.cls.split(/\s+/).includes('ns-rst'));
  const start = find(p.el, e => e.cls.split(/\s+/).includes('ns-cta') && e.tag === 'button');
  const closeBtn = find(p.el, e => e.cls.split(/\s+/).includes('ns-x'));
  const nativeCap = find(p.el, e => e.cls.split(/\s+/).includes('ns-native-cap'));
  const seg = find(p.el, e => e.attrs['aria-label'] === 'js.sup.harness');
  function flushAll() {
    // Drive both the picker layout scheduler and any inline rAF callbacks.
    flushScheduler(win);
  }
  function openModel() {
    if (!popupOf(doc)) {
      dispatchEventOn(modelToggle, { type: 'click', bubbles: true });
      flushAll();
    }
    return popupOf(doc);
  }
  function pickTier(val) {
    const li = tierList.children.find(x => x.attrs['data-val'] === val);
    assert(li, 'tier option exists: ' + val);
    dispatchEventOn(li, { type: 'mousedown', bubbles: true, preventDefault() {} });
  }
  function typeModel(val) {
    modelInput.value = val;
    dispatchEventOn(modelInput, { type: 'input', bubbles: true });
    flushAll();
  }
  function pickModel(val) {
    const pop = openModel();
    const opt = optionsOf(pop).find((o) => o.dataset.value === String(val));
    assert(opt, 'model option exists: ' + val);
    dispatchEventOn(opt, { type: 'click', bubbles: true });
    flushAll();
  }
  function modelOptions() {
    const pop = openModel();
    return optionsOf(pop).map((o) => o.dataset.value);
  }
  function effortDots() {
    return effortKnob.children[0].children.filter(d => d.cls.split(/\s+/).includes('ns-jog-dot')).map(d => d.attrs['data-effort']);
  }
  function pickEffort(val) {
    if (!val) { effortKnob.events.keydown({ key: 'Backspace', preventDefault() {} }); return; }
    const dots = effortDots();
    const idx = dots.indexOf(val);
    assert(idx >= 0, 'effort dot exists: ' + val);
    effortKnob.events.keydown({ key: 'Home', preventDefault() {} });
    for (let i = 0; i < idx; i++) effortKnob.events.keydown({ key: 'ArrowRight', preventDefault() {} });
  }
  function pickMode(m) {
    const b = nativeCap.children.find(x => x.attrs['data-mode'] === m);
    assert(b, 'native mode capsule exists: ' + m);
    dispatchEventOn(b, { type: 'click', bubbles: true });
  }
  function checkedMode() {
    const b = nativeCap.children.find(x => x.attrs['aria-checked'] === 'true');
    return b ? b.attrs['data-mode'] : '';
  }
  function pickHarness(h) {
    const b = find(seg, e => e.attrs['data-harness'] === h);
    assert(b, 'harness button exists: ' + h);
    dispatchEventOn(seg, { type: 'click', bubbles: true, target: b });
    return b;
  }
  return {
    c, p, btn, dialogs, sessionWrites, docEvents, fetchCalls, all, find, texts, doc, win,
    controlsHost: find(p.el, e => (e.cls || '').split(/\s+/).includes('ns-controls')),
    panelRow(key) { const host = find(p.el, e => (e.cls || '').split(/\s+/).includes('ns-controls')); return host ? host.querySelector('[data-control="' + key + '"]') : null; },
    tierInput, tierBox, tierList, pickTier,
    modelInput, modelToggle, modelBox, modelTag, typeModel, pickModel, modelOptions, openModel,
    effortKnob, effortReset, effortDots, pickEffort,
    nativeCap, pickMode, checkedMode,
    seg, pickHarness, start, closeBtn,
  };
}

module.exports = { makeEnv };
