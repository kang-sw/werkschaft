// Run locally: node agents-plugin-tool/internal/wsdashboard/testdata/permission-controls.test.cjs
// Common permission level controls (dashboard-leads.js): the creation
// popover and the session menu against the production source, on a small
// DOM that keeps parent links, so the native mode row's moves and the
// warning dialog are observable. Checks: absent support sends no level
// (never a silent fallback), the three levels and their native mapping,
// "full" needs the warning's box and only its grant carries
// permission_full_ack (cancel leaves the selection and sends nothing), a
// stream drop (a replaced daemon) makes support unknown until a fresh
// read, a refused selection route is never retried on the legacy route,
// and the session menu's state/selection consumer.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

const source = readAssetSource('wsdashboard', 'dashboard.js');
// The choices and permission helpers live in dashboard-lead-permissions.js ahead of the
// session menu; the creation popover maker is dashboard-new-session.js.
const leadsHead = [["dashboard-lead-permissions.js", "dashboard-lead-hero.js",
  "dashboard-harness-popover.js", "dashboard-harness-switch.js"]
  .map(name => { const src = readAssetSource("wsdashboard", name);
    return name === "dashboard-lead-permissions.js" ? src.slice(src.indexOf("  var LEAD_MODES")) : src; }).join("\n")];
const modalMaker = readAssetSource('wsdashboard', 'dashboard-new-session.js').match(/  var LEAD_DANGER_MODE = [\s\S]*?\n  function rpLeadMake\(\) \{[\s\S]*?\n  \}\n/);
const region = leadsHead && modalMaker && [leadsHead[0] + modalMaker[0]];
assert(region,'production lead choices, permission helpers and creation popover exist');
const sessMaker = source.match(/\n  var leadActions = new Set\(\);\n  function rpSessMake\(inRow\) \{[\s\S]*?\n  \}\n/);
assert(sessMaker, 'production session menu maker exists');
const gone = source.match(/\n  function leadGone\(st\) \{.*\}\n/);
const connected = source.match(/\n  function connected\(on\) \{[\s\S]*?\n  \}\n/);
assert(gone && connected, 'leadGone and the stream connected hook exist');
const supHarness = source.match(/\n  function supHarness\(name\) \{[\s\S]*?\n  \}\n/)[0];
const tierPicker = readAssetSource('wsdashboard', 'dashboard-tier-picker.js');
const rail = readAssetSource('wsdashboard', 'rail.js');

function matchPart(el, sel) {
  if (!el || el.nodeType !== 1) return false;
  let s = sel.trim();
  if (!s) return false;
  if (s.includes(':disabled')) { if (!el.disabled) return false; s = s.replace(':disabled', '').trim(); }
  if (s.includes(':enabled')) { if (el.disabled) return false; s = s.replace(':enabled', '').trim(); }
  if (!s) return true;
  const tag = /^[a-zA-Z][a-zA-Z0-9-]*/.exec(s);
  if (tag) { if (el.tagName !== tag[0].toUpperCase()) return false; s = s.slice(tag[0].length); }
  for (const m of s.matchAll(/#([\w-]+)/g)) if (el.id !== m[1]) return false;
  s = s.replace(/#[\w-]+/g, '');
  for (const m of s.matchAll(/\.([\w-]+)/g)) if (!el.classList.contains(m[1])) return false;
  s = s.replace(/\.[\w-]+/g, '');
  for (const m of s.matchAll(/\[([\w-]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\]]*)))?\]/g)) {
    const name = m[1], expected = m[2] !== undefined ? m[2] : (m[3] !== undefined ? m[3] : m[4]);
    if (el.getAttribute(name) === null) return false;
    if (expected !== undefined && el.getAttribute(name) !== expected) return false;
  }
  s = s.replace(/\[[^\]]*\]/g, '');
  return s.trim() === '';
}
function matchesSel(el, selector) {
  return String(selector).split(',').some((part) => {
    const tokens = part.trim().split(/\s+/).filter(Boolean);
    if (!tokens.length) return false;
    if (!matchPart(el, tokens[tokens.length - 1])) return false;
    let cur = el.parentNode;
    for (let i = tokens.length - 2; i >= 0; i--) {
      while (cur && !matchPart(cur, tokens[i])) cur = cur.parentNode;
      if (!cur) return false;
      cur = cur.parentNode;
    }
    return true;
  });
}

class Node {
  constructor(tag, cls, text) {
    this.tag = tag; this.tagName = String(tag).toUpperCase(); this.nodeType = 1;
    this.cls = cls || ''; this.children = []; this.parentNode = null; this.ownerDocument = null;
    this.attrs = {}; this.listeners = {}; this.style = {
      _props: Object.create(null),
      setProperty(k, v) { this._props[k] = String(v); this[k] = String(v); },
      removeProperty(k) { this._props[k] = ''; delete this[k]; },
      getPropertyValue(k) { return this._props[k] || this[k] || ''; }
    };
    this.hidden = false; this.disabled = false; this.readOnly = false; this.value = ''; this.text = '';
    this.hidden = false; this._dataset = {};
    if (text != null) this.text = String(text);
    const self = this;
    this.dataset = new Proxy(this._dataset, {
      get(t, p) { return t[p]; },
      set(t, p, v) { t[p] = String(v); self.attrs['data-' + String(p).replace(/[A-Z]/g, m => '-' + m.toLowerCase())] = String(v); return true; },
      deleteProperty(t, p) { delete t[p]; return true; }
    });
    this.classList = {
      toggle(k, on) { const s = new Set(self.cls.split(' ').filter(Boolean)); if (on === undefined ? !s.has(k) : on) s.add(k); else s.delete(k); self.cls = [...s].join(' '); },
      contains(k) { return self.cls.split(' ').includes(k); },
      add(...ks) { for (const k of ks) this.toggle(k, true); },
      remove(...ks) { for (const k of ks) this.toggle(k, false); }
    };
  }
  get className() { return this.cls; }
  set className(v) { this.cls = String(v || ''); }
  get id() { return this.attrs.id || ''; }
  set id(v) { this.attrs.id = String(v); }
  get title() { return this.attrs.title || ''; }
  set title(v) { this.attrs.title = String(v); }
  get parentElement() { return this.parentNode && this.parentNode.nodeType === 1 ? this.parentNode : null; }
  get isConnected() { return true; }
  append(...items) { for (const c of items) this.appendChild(c); }
  appendChild(c) {
    if (c.parentNode) c.parentNode.removeChild(c);
    c.parentNode = this; if (this.ownerDocument && !c.ownerDocument) c.ownerDocument = this.ownerDocument;
    this.children.push(c); return c;
  }
  insertBefore(c, ref) {
    if (c.parentNode) c.parentNode.removeChild(c);
    const i = ref ? this.children.indexOf(ref) : -1;
    c.parentNode = this; if (this.ownerDocument && !c.ownerDocument) c.ownerDocument = this.ownerDocument;
    if (i < 0) this.children.push(c); else this.children.splice(i, 0, c);
    return c;
  }
  removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) this.children.splice(i, 1); c.parentNode = null; return c; }
  remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  get firstChild() { return this.children[0] || null; }
  get lastChild() { return this.children[this.children.length - 1] || null; }
  get firstElementChild() { return this.children.find(c => c.nodeType === 1) || null; }
  get nextSibling() { if (!this.parentNode) return null; const a = this.parentNode.children; return a[a.indexOf(this) + 1] || null; }
  get nextElementSibling() { let n = this.nextSibling; while (n && n.nodeType !== 1) n = n.nextSibling; return n; }
  get previousElementSibling() { let n = this.parentNode ? this.parentNode.children[this.parentNode.children.indexOf(this) - 1] : null; while (n && n.nodeType !== 1) n = n.parentNode ? n.parentNode.children[n.parentNode.children.indexOf(n) - 1] : null; return n || null; }
  after(...items) { if (!this.parentNode) return; const p = this.parentNode, ref = this.nextSibling; for (const it of items) p.insertBefore(it, ref); }
  replaceChildren(...items) { for (const c of this.children.slice()) this.removeChild(c); for (const it of items) this.appendChild(it); }
  replaceChild(c, old) { this.insertBefore(c, old); this.removeChild(old); return old; }
  get textContent() { return this.text + this.children.map(c => c.textContent).join(''); }
  set textContent(v) { this.children.forEach(c => { c.parentNode = null; }); this.children = []; this.text = String(v == null ? '' : v); }
  setAttribute(k, v) { v = String(v); this.attrs[k] = v; if (k === 'class') this.cls = v; if (k === 'id') this.id = v; if (k.startsWith('data-')) this._dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = v; }
  getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; }
  hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); }
  removeAttribute(k) { delete this.attrs[k]; if (k.startsWith('data-')) delete this._dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())]; }
  toggleAttribute(k, on) { const next = on === undefined ? !this.hasAttribute(k) : !!on; if (next) this.setAttribute(k, ''); else this.removeAttribute(k); return next; }
  addEventListener(k, f, options) {
    const capture = typeof options === 'boolean' ? options : !!(options && options.capture);
    const signal = options && typeof options === 'object' ? options.signal : null;
    if (signal && signal.aborted) return;
    const entry = { fn: f, capture };
    (this.listeners[k] = this.listeners[k] || []).push(entry);
    if (signal) signal.addEventListener('abort', () => this.removeEventListener(k, f, capture));
  }
  removeEventListener(k, f, options) {
    const capture = typeof options === 'boolean' ? options : !!(options && options.capture);
    this.listeners[k] = (this.listeners[k] || []).filter(e => !((e.fn || e) === f && (e.capture || false) === capture));
  }
  fire(k, e) { (this.listeners[k] || []).forEach(entry => { const f = entry.fn || entry; f(Object.assign({ target: this, currentTarget: this, preventDefault() {}, stopPropagation() {} }, e)); }); }
  dispatchEvent(ev) {
    if (!ev.target) ev.target = this;
    if (!ev.preventDefault) ev.preventDefault = () => { ev.defaultPrevented = true; };
    if (!ev.stopPropagation) ev.stopPropagation = () => { ev._stopped = true; };
    const path = [];
    for (let n = this; n; n = n.parentNode) path.push(n);
    for (const n of path) {
      ev.currentTarget = n;
      n.fire(ev.type, ev);
      if (ev._stopped) break;
    }
    return !ev.defaultPrevented;
  }
  click() { this.fire('click'); }
  focus() { if (this.ownerDocument) this.ownerDocument.activeElement = this; Node.focused = this; }
  showModal() { this.open = true; }
  close() { this.open = false; }
  matches(sel) { return matchesSel(this, sel); }
  closest(sel) { for (let n = this; n; n = n.parentNode) if (n.matches && n.matches(sel)) return n; return null; }
  contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; }
  all(pred) { return [...(pred(this) ? [this] : []), ...this.children.flatMap(c => c.all(pred))]; }
  find(pred) { return this.all(pred)[0]; }
  querySelectorAll(sel) { return this.all(n => n !== this && n.nodeType === 1 && matchesSel(n, sel)); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  getBoundingClientRect() { return { top: 10, left: 10, bottom: 34, right: 130, width: 120, height: 24 }; }
  getClientRects() { return [this.getBoundingClientRect()]; }
  scrollIntoView() {}
  showPopover() {}
  hidePopover() {}
}
const shown = n => { for (; n; n = n.parentNode) if (n.hidden) return false; return true; };
const byCls = (root, cls) => root.find(n => n.cls.split(' ').includes(cls));
const plain = v => JSON.parse(JSON.stringify(v));
// selectOf is the option row's select labelled key, wherever the row is.
const selectOf = (root, key) => root.find(n => n.tag === 'select' && n.parentNode.children[0].textContent === key);

const LEVELS = ['read-only', 'workdir-write', 'full'];
const MODES = ['auto', 'default', 'acceptEdits', 'plan', 'dontAsk', 'bypassPermissions'];
function choices(levels = LEVELS, piLevels = LEVELS, claude = {}) {
  return { harnesses: [
    { harness: 'claude', lead: true, available: true, models: [{ id: 'opus' }], efforts: ['high'], permission_modes: MODES, ...(levels ? { permission_levels: levels } : {}), ...claude },
    { harness: 'pi', lead: true, available: true, models: [{ id: 'pi-model' }], efforts: ['off'], permission_modes: [], ...(piLevels ? { permission_levels: piLevels } : {}) },
    { harness: 'codex', lead: true, available: true, models: [{ id: 'codex-model' }], efforts: ['high'], permission_modes: ['read-only', 'workspace-write', 'danger-full-access'], ...(levels ? { permission_levels: levels } : {}) }
  ] };
}

function installBridge(ctx) {
  if (!ctx.window.WsInfoTip) {
    const picker = fs.readFileSync(path.join(__dirname, '..', 'assets', 'generated', 'model-picker-classic.mjs'), 'utf8');
    vm.runInContext(picker, ctx, { filename: 'model-picker-classic.mjs' });
  }
  const src = fs.readFileSync(path.join(__dirname, '..', 'assets', 'generated', 'session-controls-classic.mjs'), 'utf8');
  vm.runInContext(src, ctx, { filename: 'session-controls-classic.mjs' });
  return ctx.window.WsSessionControls;
}
module.exports = { source, leadsHead, modalMaker, region, sessMaker, gone, connected, supHarness, tierPicker, rail, Node, shown, byCls, plain, selectOf, LEVELS, MODES, choices, installBridge };
