// Fake DOM for the audit-row controller tests (frontend-audit-rows.test.js).
function makeFakeDOM() {
  class ClassList {
    constructor(el) {
      this.el = el;
      this.set = new Set();
    }
    _syncFrom(cls) {
      this.set = new Set(String(cls || '').trim().split(/\s+/).filter(Boolean));
    }
    _push() {
      this.el._className = Array.from(this.set).join(' ');
    }
    add(...names) {
      for (const n of names) if (n) this.set.add(n);
      this._push();
    }
    remove(...names) {
      for (const n of names) this.set.delete(n);
      this._push();
    }
    contains(n) {
      return this.set.has(n);
    }
    toggle(n, force) {
      const on = force === undefined ? !this.set.has(n) : !!force;
      if (on) this.set.add(n);
      else this.set.delete(n);
      this._push();
      return on;
    }
  }

  class El {
    constructor(tag) {
      this.tagName = String(tag || 'DIV').toUpperCase();
      this.attrs = Object.create(null);
      this.children = [];
      this.parentNode = null;
      this._className = '';
      this.classList = new ClassList(this);
      this.listeners = Object.create(null);
      this._textContent = '';
      this.tabIndex = 0;
      this.focused = false;
      this.id = '';
      this.hidden = false;
      this.scrollTop = 0;
      this.offsetWidth = 320;
      this.offsetHeight = 160;
      // The bar-height sync writes a custom property onto the conversation el.
      this.style = { props: Object.create(null), setProperty(k, v) { this.props[k] = String(v); } };
    }
    get parentElement() { return this.parentNode; }
    cloneNode(deep) {
      const copy = new El(this.tagName);
      copy.className = this.className;
      copy.hidden = this.hidden;
      for (const [k, v] of Object.entries(this.attrs)) copy.setAttribute(k, v);
      if (deep) {
        if (this.children.length === 0) copy._textContent = this._textContent;
        else for (const ch of this.children) copy.appendChild(ch.cloneNode(true));
      }
      return copy;
    }
    get isConnected() {
      let cur = this;
      while (cur.parentNode) cur = cur.parentNode;
      return cur._isRoot === true;
    }
    get className() {
      return this._className;
    }
    set className(v) {
      this._className = String(v || '');
      this.classList._syncFrom(this._className);
    }
    get textContent() {
      if (this.children.length === 0) return this._textContent;
      return this.children.map((c) => c.textContent).join('');
    }
    set textContent(v) {
      this.children = [];
      this._textContent = String(v || '');
    }
    setAttribute(k, v) {
      if (k === 'id') this.id = String(v);
      this.attrs[k] = String(v);
    }
    getAttribute(k) {
      if (k === 'id' && this.id) return this.id;
      return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null;
    }
    hasAttribute(k) {
      return Object.prototype.hasOwnProperty.call(this.attrs, k);
    }
    removeAttribute(k) {
      delete this.attrs[k];
    }
    toggleAttribute(k, force) {
      const on = force === undefined ? !this.hasAttribute(k) : !!force;
      if (on) this.attrs[k] = '';
      else delete this.attrs[k];
      return on;
    }
    appendChild(child) {
      if (child.tagName === '#text') {
        this._textContent += child._textContent;
        return child;
      }
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.children.push(child);
      return child;
    }
    insertBefore(child, ref) {
      if (!ref) return this.appendChild(child);
      if (child.parentNode) child.parentNode.removeChild(child);
      const idx = this.children.indexOf(ref);
      child.parentNode = this;
      if (idx < 0) this.children.push(child);
      else this.children.splice(idx, 0, child);
      return child;
    }
    removeChild(child) {
      const idx = this.children.indexOf(child);
      if (idx >= 0) {
        this.children.splice(idx, 1);
        child.parentNode = null;
      }
      return child;
    }
    get firstChild() { return this.children[0] || null; }
    get firstElementChild() { return this.children[0] || null; }
    get lastElementChild() { return this.children[this.children.length - 1] || null; }
    contains(node) {
      for (let cur = node; cur; cur = cur.parentNode) {
        if (cur === this) return true;
      }
      return false;
    }
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.children.indexOf(this);
      return i >= 0 ? this.parentNode.children[i + 1] || null : null;
    }
    get nextElementSibling() { return this.nextSibling; }
    get previousElementSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.children.indexOf(this);
      return i > 0 ? this.parentNode.children[i - 1] || null : null;
    }
    addEventListener(ev, fn) {
      if (!this.listeners[ev]) this.listeners[ev] = [];
      this.listeners[ev].push(fn);
    }
    dispatchEvent(ev) {
      ev.target = ev.target || this;
      for (const fn of this.listeners[ev.type] || []) fn(ev);
    }
    focus() { this.focused = true; }
    scrollIntoView() {}
    matches(sel) {
      for (const rawPart of sel.split(',')) {
        const part = rawPart.trim();
        if (!part) continue;
        if (matchSingle(this, part)) return true;
      }
      return false;
    }
    closest(sel) {
      let cur = this;
      while (cur && cur.tagName) {
        if (cur.matches(sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => {
        for (const c of n.children || []) {
          if (c.matches(sel)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) {
      return this.querySelectorAll(sel)[0] || null;
    }
  }

  function matchSingle(el, part) {
    if (part.includes(' ')) {
      const segs = part.trim().split(/\s+/);
      if (!matchSimple(el, segs[segs.length - 1])) return false;
      let cur = el.parentNode;
      let idx = segs.length - 2;
      while (cur && idx >= 0) {
        if (matchSimple(cur, segs[idx])) idx--;
        cur = cur.parentNode;
      }
      return idx < 0;
    }
    return matchSimple(el, part);
  }

  function matchSimple(el, simple) {
    let rest = simple;
    const idMatch = /^#([A-Za-z0-9_-]+)/.exec(rest);
    if (idMatch) {
      if (el.id !== idMatch[1]) return false;
      rest = rest.slice(idMatch[0].length);
    }
    const tagMatch = /^([A-Za-z0-9_-]+)/.exec(rest);
    if (tagMatch) {
      if (el.tagName !== tagMatch[1].toUpperCase()) return false;
      rest = rest.slice(tagMatch[0].length);
    }
    const clsMatches = rest.match(/\.[A-Za-z0-9_-]+/g) || [];
    for (const c of clsMatches) {
      if (!el.classList.contains(c.slice(1))) return false;
    }
    const attrMatches = rest.match(/\[[^\]]+\]/g) || [];
    for (const am of attrMatches) {
      const eq = am.indexOf('=');
      if (eq < 0) {
        const k = am.slice(1, -1);
        if (!el.hasAttribute(k)) return false;
      } else {
        const k = am.slice(1, eq);
        const v = am.slice(eq + 1, -1).replace(/^['"]|['"]$/g, '');
        if (el.getAttribute(k) !== v) return false;
      }
    }
    return true;
  }

  const rootEl = new El('HTML');
  rootEl._isRoot = true;
  rootEl.setAttribute('data-rid', 's1');
  const body = new El('BODY');
  const convo = new El('DIV');
  convo.id = 'convo';
  const rEntries = new El('DIV');
  rEntries.id = 'r-entries';
  const centries = new El('DIV');
  centries.className = 'centries';
  rEntries.appendChild(centries);
  convo.appendChild(rEntries);
  body.appendChild(convo);
  rootEl.appendChild(body);

  const doc = {
    body,
    listeners: Object.create(null),
    createElement(tag) { return new El(tag); },
    createTextNode(t) {
      const n = new El('#text');
      n._textContent = String(t);
      return n;
    },
    getElementById(id) {
      if (id === 'convo') return convo;
      if (id === 'r-entries') return rEntries;
      return rootEl.querySelector('#' + id);
    },
    addEventListener(ev, fn) {
      if (!this.listeners[ev]) this.listeners[ev] = [];
      this.listeners[ev].push(fn);
    },
    dispatchEvent(ev) {
      for (const fn of this.listeners[ev.type] || []) fn(ev);
    }
  };
  return { El, rootEl, body, convo, rEntries, centries, doc };
}

module.exports = { makeFakeDOM };
