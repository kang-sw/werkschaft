const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const ASSETS = path.join(__dirname, "assets");
const read = name => fs.readFileSync(path.join(ASSETS, name), "utf8");
// values built inside the vm context are cross-realm: compare by JSON shape
const eq = (a, b, m) => assert.deepEqual(JSON.parse(JSON.stringify(a)), b, m);

// --- a minimal fake DOM: enough for the composer, the resize grips, nothing more
function makeNode(tag, doc) {
  const n = {
    tagName: String(tag).toUpperCase(), className: "", title: "", type: "", rows: 1, placeholder: "",
    hidden: false, disabled: false, clientWidth: 0, scrollWidth: 0,
    children: [], attrs: {}, dataset: {}, listeners: {}, style: {}, parentNode: null, ownerDocument: doc,
    _text: "",
    get textContent() { return this._text + this.children.map(c => c.textContent).join(""); },
    set textContent(v) { this._text = String(v); this.children = []; },
    get lastChild() { return this.children[this.children.length - 1] || null; },
    get firstChild() { return this.children[0] || null; },
    classList: null,
    setAttribute(k, v) { this.attrs[k] = String(v); if (k === "class") this.className = String(v); },
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
    removeAttribute(k) { delete this.attrs[k]; },
    append(...kids) { kids.forEach(k => { k.parentNode = this; this.children.push(k); }); },
    appendChild(k) { this.append(k); return k; },
    removeChild(k) { this.children = this.children.filter(c => c !== k); k.parentNode = null; },
    replaceChildren(...kids) { this.children = []; this.append(...kids); },
    remove() { if (this.parentNode) this.parentNode.removeChild(this); },
    addEventListener(t, f) { (this.listeners[t] = this.listeners[t] || []).push(f); },
    removeEventListener(t, f) { this.listeners[t] = (this.listeners[t] || []).filter(x => x !== f); },
    fire(t, ev) { (this.listeners[t] || []).slice().forEach(f => f(Object.assign({ preventDefault() {} }, ev))); },
    get nextSibling() { const p = this.parentNode; return p ? p.children[p.children.indexOf(this) + 1] || null : null; },
    insertBefore(k, ref) {
      if (k.parentNode) k.parentNode.removeChild(k);
      k.parentNode = this;
      const i = ref ? this.children.indexOf(ref) : -1;
      if (i < 0) this.children.push(k); else this.children.splice(i, 0, k);
      return k;
    },
    querySelector(sel) { return queryAll(this, sel)[0] || null; },
    setPointerCapture(id) { this.captured = id; },
    hasPointerCapture(id) { return this.captured === id; },
    releasePointerCapture(id) { this.released = (this.released || []).concat(id); this.captured = null; }
  };
  n.classList = {
    contains: c => n.className.split(/\s+/).includes(c),
    add: (...cs) => { cs.forEach(c => { if (!n.classList.contains(c)) n.className = (n.className + " " + c).trim(); }); },
    remove: (...cs) => { n.className = n.className.split(/\s+/).filter(c => c && !cs.includes(c)).join(" "); },
    toggle: (c, on) => { const want = on === undefined ? !n.classList.contains(c) : !!on; want ? n.classList.add(c) : n.classList.remove(c); return want; }
  };
  return n;
}
// tiny selector engine: comma lists, descendant combinators, tag/#id/.class/[attr(="v")]
function compound(src) {
  const c = { tag: null, id: null, cls: [], attrs: [] };
  src.replace(/^[a-z][\w-]*|#([\w-]+)|\.([\w-]+)|\[([\w-]+)(?:="([^"]*)")?\]/gi, (m, id, cls, an, av) => {
    if (id) c.id = id; else if (cls) c.cls.push(cls); else if (an) c.attrs.push([an, av]); else c.tag = m.toUpperCase();
    return "";
  });
  return c;
}
function matchOne(n, c) {
  if (c.tag && n.tagName !== c.tag) return false;
  if (c.id && n.attrs.id !== c.id) return false;
  if (!c.cls.every(k => n.classList.contains(k))) return false;
  return c.attrs.every(([k, v]) => k in n.attrs && (v === undefined || n.attrs[k] === v));
}
function matchSel(n, parts) {
  if (!matchOne(n, parts[parts.length - 1])) return false;
  let i = parts.length - 2;
  for (let a = n.parentNode; a && i >= 0; a = a.parentNode) if (matchOne(a, parts[i])) i--;
  return i < 0;
}
function queryAll(root, sel) {
  const lists = sel.split(",").map(x => x.trim().split(/\s+/).map(compound)), out = [];
  (function walk(n) { n.children.forEach(k => { if (lists.some(l => matchSel(k, l))) out.push(k); walk(k); }); })(root);
  return out;
}
function emitter(o) {
  o.listeners = {};
  o.addEventListener = (t, f) => { (o.listeners[t] = o.listeners[t] || []).push(f); };
  o.removeEventListener = (t, f) => { o.listeners[t] = (o.listeners[t] || []).filter(x => x !== f); };
  o.fire = (t, ev) => (o.listeners[t] || []).slice().forEach(f => f(Object.assign({ preventDefault() {} }, ev)));
  return o;
}
function makeDoc(win) {
  const doc = emitter({
    defaultView: win || {},
    createElement: t => makeNode(t, doc),
    createElementNS: (ns, t) => makeNode(t, doc)
  });
  doc.body = makeNode("body", doc);
  doc.getElementById = id => queryAll(doc.body, "#" + id)[0] || null;
  doc.querySelector = sel => queryAll(doc.body, sel)[0] || null;
  return doc;
}
function load(files, globals) {
  const win = Object.assign({}, globals || {});
  win.window = win;
  vm.createContext(win);
  files.forEach(f => vm.runInContext(read(f), win, { filename: f }));
  return win;
}
function sandbox() {
  const win = load(["dashboard-compact-composer.js"]);
  return win.WsCompactComposer;
}
function find(node, cls) {
  if (node.className.split(/\s+/).includes(cls)) return node;
  for (const c of node.children) { const f = find(c, cls); if (f) return f; }
  return null;
}
function build(extra) {
  const cc = sandbox();
  const frames = [];
  const doc = makeDoc({});
  const inst = cc.create(doc, Object.assign({
    measure: (t) => String(t).length * 7, raf: fn => frames.push(fn),
    toolbar: { mic: true, harness: true, model: true, effort: true, ctx: true, stop: true, agents: true }
  }, extra || {}));
  const flush = () => { const f = frames.splice(0); f.forEach(fn => fn()); };
  return { cc, inst, doc, frames, flush };
}

module.exports = { ASSETS, read, eq, makeNode, compound, matchOne, matchSel, queryAll, emitter, makeDoc, load, sandbox, find, build };
