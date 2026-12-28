// Minimal fake DOM shared by the HTTP auth settings and request-card Node
// suites (http-auth-settings.test.cjs, http-auth-requests.test.cjs). It models
// only what those assets touch: element trees, attributes, simple compound
// selectors, capture/bubble listeners on the target, focus, and isConnected.
// Each test builds its own document, so suites stay independent.
'use strict';

const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');

class FakeNode {
  constructor(doc, tag, text) {
    this.ownerDocument = doc;
    this.tagName = tag ? tag.toUpperCase() : '#text';
    this.nodeType = tag ? 1 : 3;
    this.children = [];
    this.parentNode = null;
    this.attrs = Object.create(null);
    this.listeners = [];
    this._text = text || '';
    this.className = '';
    this.value = '';
    this.disabled = false;
    this.hidden = false;
    this.type = '';
    this.title = '';
    this.placeholder = '';
    this.tabIndex = 0;
  }
  get id() { return this.attrs.id || ''; }
  set id(v) { this.attrs.id = String(v); }
  get isConnected() {
    let n = this;
    while (n.parentNode) n = n.parentNode;
    return n === this.ownerDocument.documentElement;
  }
  get nextSibling() {
    if (!this.parentNode) return null;
    const sib = this.parentNode.children;
    return sib[sib.indexOf(this) + 1] || null;
  }
  appendChild(c) {
    if (c.parentNode) c.parentNode.removeChild(c);
    c.parentNode = this;
    this.children.push(c);
    return c;
  }
  insertBefore(c, ref) {
    if (c.parentNode) c.parentNode.removeChild(c);
    const i = ref ? this.children.indexOf(ref) : -1;
    c.parentNode = this;
    if (i < 0) this.children.push(c); else this.children.splice(i, 0, c);
    return c;
  }
  append(...cs) { for (const c of cs) this.appendChild(typeof c === 'string' ? new FakeNode(this.ownerDocument, '', c) : c); }
  prepend(...cs) { cs.reverse().forEach((c) => this.insertBefore(c, this.children[0] || null)); }
  replaceChildren(...cs) {
    for (const c of this.children) c.parentNode = null;
    this.children = [];
    this.append(...cs);
  }
  removeChild(c) {
    const i = this.children.indexOf(c);
    if (i >= 0) this.children.splice(i, 1);
    c.parentNode = null;
    return c;
  }
  contains(n) {
    for (; n; n = n.parentNode) if (n === this) return true;
    return false;
  }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  hasAttribute(k) { return k in this.attrs; }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(type, fn, capture) { this.listeners.push({ type, fn, capture: !!capture }); }
  removeEventListener(type, fn) { this.listeners = this.listeners.filter((l) => l.type !== type || l.fn !== fn); }
  fire(type, ev) {
    const ls = this.listeners.filter((l) => l.type === type);
    for (const l of ls.filter((x) => x.capture)) l.fn(ev);
    for (const l of ls.filter((x) => !x.capture)) l.fn(ev);
  }
  focus() { this.ownerDocument.activeElement = this; }
  // No layout: only record that an asset asked for the node to be shown.
  scrollIntoView() { this.scrollCount = (this.scrollCount || 0) + 1; }
  get textContent() { return this.nodeType === 3 ? this._text : this.children.map((c) => c.textContent).join(''); }
  set textContent(v) {
    for (const c of this.children) c.parentNode = null;
    this.children = [];
    if (this.nodeType === 3) this._text = String(v);
    else if (v !== '' && v !== null && v !== undefined) this.appendChild(new FakeNode(this.ownerDocument, '', String(v)));
  }
  get innerHTML() { throw new Error('innerHTML must not be used'); }
  set innerHTML(v) { throw new Error('innerHTML must not be used'); }
  querySelectorAll(sel) { return all(this).slice(1).filter((n) => matches(n, sel)); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}

function parse(sel) {
  const out = { tag: '', id: '', classes: [], attrs: [] };
  const re = /^([a-z]+)|#([\w-]+)|\.([\w-]+)|\[([\w-]+)(?:="((?:[^"\\]|\\.)*)")?\]/gi;
  let m;
  let consumed = 0;
  while ((m = re.exec(sel))) {
    if (m.index !== consumed) break;
    consumed = re.lastIndex;
    if (m[1]) out.tag = m[1].toUpperCase();
    else if (m[2]) out.id = m[2];
    else if (m[3]) out.classes.push(m[3]);
    else out.attrs.push([m[4], m[5] === undefined ? null : m[5].replace(/\\(.)/g, '$1')]);
  }
  if (consumed !== sel.length) throw new Error('fake DOM cannot parse selector ' + sel);
  return out;
}

function matches(n, sel) {
  if (n.nodeType !== 1) return false;
  const p = parse(sel);
  if (p.tag && n.tagName !== p.tag) return false;
  if (p.id && n.id !== p.id) return false;
  const cls = n.className.split(/\s+/);
  if (!p.classes.every((c) => cls.includes(c))) return false;
  return p.attrs.every(([k, v]) => n.hasAttribute(k) && (v === null || n.getAttribute(k) === v));
}

function all(root, out = []) {
  out.push(root);
  for (const c of root.children) all(c, out);
  return out;
}

function makeDoc(opts) {
  const doc = { activeElement: null, visibilityState: 'visible', listeners: [] };
  doc.createElement = (tag) => new FakeNode(doc, tag);
  doc.createTextNode = (text) => new FakeNode(doc, '', text);
  doc.documentElement = new FakeNode(doc, 'html');
  if (!opts || opts.local !== false) doc.documentElement.setAttribute('data-sysopen', '1');
  doc.body = new FakeNode(doc, 'body');
  doc.documentElement.appendChild(doc.body);
  doc.getElementById = (id) => all(doc.body).find((n) => n.nodeType === 1 && n.id === id) || null;
  doc.addEventListener = (type, fn) => doc.listeners.push({ type, fn });
  doc.removeEventListener = (type, fn) => { doc.listeners = doc.listeners.filter((l) => l.type !== type || l.fn !== fn); };
  doc.fire = (type, ev) => { for (const l of doc.listeners.filter((x) => x.type === type)) l.fn(ev || {}); };
  return doc;
}

function makeWin() {
  const listeners = [];
  return {
    listeners,
    addEventListener(type, fn) { listeners.push({ type, fn }); },
    removeEventListener(type, fn) {
      const i = listeners.findIndex((l) => l.type === type && l.fn === fn);
      if (i >= 0) listeners.splice(i, 1);
    },
    count(type) { return listeners.filter((l) => l.type === type).length; },
    emit(type, detail) { for (const l of listeners.filter((x) => x.type === type)) l.fn({ type, detail }); },
  };
}

const ev = (trusted, extra) => Object.assign({ isTrusted: trusted, preventDefault() {} }, extra || {});

// Runs a classic dashboard asset in a fresh context whose window is the
// context global, with the given globals installed first.
function loadAsset(file, globals) {
  const sandbox = Object.assign({}, globals);
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  const src = fs.readFileSync(path.join(__dirname, '..', 'assets', file), 'utf8');
  vm.runInContext(src, sandbox, { filename: file });
  return sandbox;
}

// English renderer for wsT-style keys with {n} placeholders; unknown keys fail.
function makeTr(en) {
  const used = new Set();
  const tr = (key, ...args) => {
    if (!(key in en)) throw new Error('missing en.json key ' + key);
    used.add(key);
    return en[key].replace(/\{(\d+)\}/g, (_, i) => String(args[+i]));
  };
  return { tr, used };
}

module.exports = { FakeNode, makeDoc, makeWin, ev, all, matches, loadAsset, makeTr };
