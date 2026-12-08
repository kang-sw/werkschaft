// Shared DOM doubles for the companion shell/messenger/stage VM tests: a fake element tree with
// real parent links, a document with a #rail lookup, a rail + slot fixture, and a matchMedia double.

// A small DOM double with real parent links (append moves a node), enough for
// the entry, the messenger popup and the shell host.
function fakeElement(tag, doc) {
  const el = {
    tagName: tag.toUpperCase(), className: "", id: "", title: "", textContent: "", value: "", type: "", src: "",
    hidden: false, disabled: false, tabIndex: 0, rows: 1, scrollHeight: 28, scrollTop: 0, clientHeight: 300,
    offsetWidth: 160, offsetHeight: 32, children: [], dataset: {}, attrs: {}, listeners: {}, ownerDocument: doc, parentNode: null,
    style: { setProperty(k, v) { this[k] = v; }, getPropertyValue(k) { return this[k] || ""; }, removeProperty(k) { delete this[k]; } },
    classList: {
      add(...n) { el.className = [...new Set([...el.className.split(/\s+/).filter(Boolean), ...n])].join(" "); },
      remove(...n) { el.className = el.className.split(/\s+/).filter(c => c && !n.includes(c)).join(" "); },
      contains(n) { return el.className.split(/\s+/).includes(n); },
      toggle(n, on) { if (on === undefined ? !el.classList.contains(n) : on) el.classList.add(n); else el.classList.remove(n); }
    },
    setAttribute(k, v) {
      this.attrs[k] = String(v);
      if (k.startsWith("data-")) this.dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = String(v);
    },
    getAttribute(k) { return this.attrs[k] ?? null; },
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); },
    removeAttribute(k) {
      delete this.attrs[k];
      if (k.startsWith("data-")) delete this.dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())];
    },
    addEventListener(type, fn, opts) {
      (this.listeners[type] ||= []).push(fn);
      opts?.signal?.addEventListener("abort", () => { this.listeners[type] = this.listeners[type].filter(f => f !== fn); });
    },
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(event) { for (const fn of [...(this.listeners[event.type] || [])]) fn(event); },
    append(...items) {
      for (const item of items) {
        if (item && item.parentNode) item.parentNode.children = item.parentNode.children.filter(c => c !== item);
        if (item && typeof item === "object") item.parentNode = this;
        this.children.push(item);
      }
    },
    prepend(...items) { this.children.unshift(...items); },
    insertBefore(item) { this.children.push(item); },
    after(next) {
      if (next.parentNode) next.parentNode.children = next.parentNode.children.filter(c => c !== next);
      const siblings = this.parentNode.children;
      siblings.splice(siblings.indexOf(this) + 1, 0, next);
      next.parentNode = this.parentNode;
    },
    replaceWith(next) {
      const parent = this.parentNode;
      if (next.parentNode) next.parentNode.children = next.parentNode.children.filter(c => c !== next);
      parent.children[parent.children.indexOf(this)] = next;
      next.parentNode = parent;
      this.parentNode = null;
    },
    get nextSibling() { return this.parentNode ? this.parentNode.children[this.parentNode.children.indexOf(this) + 1] ?? null : null; },
    replaceChildren(...items) { this.children = [...items]; for (const i of items) if (i && typeof i === "object") i.parentNode = this; },
    remove() {
      this.removed = true;
      if (this.parentNode) this.parentNode.children = this.parentNode.children.filter(c => c !== this);
      this.parentNode = null;
    },
    setPointerCapture() {},
    getContext() { return null; },
    rect: null,
    getBoundingClientRect() { return this.rect || { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }; },
    all() { return this.children.flatMap(c => [c, ...(c && typeof c.all === "function" ? c.all() : [])]); },
    contains(other) { return other === this || this.all().includes(other); },
    querySelector(sel) { return sel.startsWith("#") ? this.all().find(c => c.id === sel.slice(1)) || null : null; },
    querySelectorAll() { return []; },
    focus() { this.focused = true; }
  };
  return el;
}

function fakeDoc() {
  const listeners = {};
  const created = [];
  const rootAttrs = {};
  const doc = {
    hidden: false,
    visibilityState: "visible",
    body: null,
    documentElement: {
      dataset: { rid: "s1" },
      classList: { contains: () => false },
      hasAttribute: k => Object.hasOwn(rootAttrs, k),
      getAttribute: k => rootAttrs[k] ?? null,
      setAttribute(k, v) { rootAttrs[k] = String(v); },
      removeAttribute(k) { delete rootAttrs[k]; }
    },
    rail: null,
    getElementById(id) { return id === "rail" ? doc.rail : null; },
    createElement: tag => { const el = fakeElement(tag, doc); created.push(el); return el; },
    createElementNS: (_ns, tag) => fakeElement(tag, doc),
    createTextNode: s => ({ nodeType: 3, textContent: String(s) }),
    addEventListener(type, fn, opts) {
      (listeners[type] ||= []).push(fn);
      opts?.signal?.addEventListener("abort", () => { listeners[type] = listeners[type].filter(f => f !== fn); });
    },
    removeEventListener(type, fn) { listeners[type] = (listeners[type] || []).filter(f => f !== fn); },
    dispatchEvent(event) { for (const fn of [...(listeners[event.type] || [])]) fn(event); }
  };
  doc.body = fakeElement("body", doc);
  doc.dispatch = event => { for (const fn of [...(listeners[event.type] || [])]) fn(event); };
  doc.listenerCount = () => Object.values(listeners).reduce((n, l) => n + l.length, 0);
  doc.created = created;
  return doc;
}

function railFixture(doc) {
  const rail = fakeElement("aside", doc);
  rail.id = "rail";
  const slot = fakeElement("div", doc);
  slot.id = "rail-companion-slot";
  slot.className = "rail-companion-slot";
  slot.hidden = true;
  rail.append(slot);
  doc.rail = rail;
  return { rail, slot };
}

// A matchMedia double whose answers the test flips; change listeners fire on flip.
function mediaFixture(initial = {}) {
  const state = { wide: false, narrow: false, ...initial };
  const lists = [];
  function matchMedia(query) {
    const key = query.includes("min-width: 1600px") ? "wide" : query.includes("max-width: 1099.98px") ? "narrow" : "";
    const listeners = [];
    const mql = {
      get matches() { return !!state[key]; },
      addEventListener(type, fn, opts) {
        listeners.push(fn);
        opts?.signal?.addEventListener("abort", () => { listeners.splice(listeners.indexOf(fn), 1); });
      },
      removeEventListener(type, fn) { listeners.splice(listeners.indexOf(fn), 1); },
      listeners
    };
    lists.push(mql);
    return mql;
  }
  return {
    matchMedia,
    set(next) { Object.assign(state, next); for (const l of lists) for (const fn of [...l.listeners]) fn({}); },
    listenerCount: () => lists.reduce((n, l) => n + l.listeners.length, 0)
  };
}

module.exports = { fakeElement, fakeDoc, railFixture, mediaFixture };
