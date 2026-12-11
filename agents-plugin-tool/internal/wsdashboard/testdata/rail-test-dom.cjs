'use strict';

// Small deterministic DOM for rail parser/merger tests; Chromium covers native DOM.
function makeMiniDOM(onParse = () => {}) {
  class Node {
    constructor(nodeType) {
      this.nodeType = nodeType;
      this.parentNode = null;
      this.childNodes = [];
    }
    contains(n) { for (; n; n = n.parentNode) if (n === this) return true; return false; }
    get parentElement() { return this.parentNode && this.parentNode.nodeType === 1 ? this.parentNode : null; }
    get firstElementChild() { return this.childNodes.find(c => c.nodeType === 1) || null; }
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.childNodes.indexOf(this);
      return i >= 0 ? this.parentNode.childNodes[i + 1] || null : null;
    }
    appendChild(c) {
      if (c.nodeType === 11) { for (const n of [...c.childNodes]) this.appendChild(n); return c; }
      c.remove(); c.parentNode = this; this.childNodes.push(c); return c;
    }
    replaceChildren(...nodes) { for (const c of [...this.childNodes]) c.remove(); for (const n of nodes) this.appendChild(n); }
    removeChild(n) { n.remove(); return n; }
    replaceChild(n, old) { old.replaceWith(n); return old; }
    replaceWith(n) {
      const p = this.parentNode;
      if (!p) return;
      const i = p.childNodes.indexOf(this);
      if (i < 0) return;
      if (n.parentNode) {
        const siblings = n.parentNode.childNodes;
        siblings.splice(siblings.indexOf(n), 1);
      }
      n.parentNode = p;
      this.parentNode = null;
      p.childNodes[i] = n;
    }
    remove() {
      const p = this.parentNode;
      if (!p) return;
      const i = p.childNodes.indexOf(this);
      if (i >= 0) p.childNodes.splice(i, 1);
      this.parentNode = null;
    }
  }
  class Comment extends Node {
    constructor(text) { super(8); this.data = text; }
    get outerHTML() { return `<!--${this.data}-->`; }
  }
  class Text extends Node {
    constructor(text) { super(3); this.textContent = text; }
    get outerHTML() { return this.textContent; }
  }
  class Element extends Node {
    constructor(tag, attrs = {}, doc = null) {
      super(1);
      this.tagName = tag.toUpperCase();
      this.attrs = { ...attrs };
      this.ownerDocument = doc;
      const me = this;
      this.classList = {
        contains: c => me.className.split(/\s+/).includes(c),
        add: c => { const s = new Set(me.className.split(/\s+/).filter(Boolean)); s.add(c); me.className = [...s].join(' '); },
        remove: c => { const s = new Set(me.className.split(/\s+/).filter(Boolean)); s.delete(c); me.className = [...s].join(' '); },
        toggle: (c, on) => { const has = me.classList.contains(c); const next = on === undefined ? !has : !!on; if (next) me.classList.add(c); else me.classList.remove(c); }
      };
    }
    get id() { return this.getAttribute("id") || ""; }
    get className() { return this.attrs.class || ''; }
    set className(v) { this.attrs.class = v; }
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    removeAttribute(k) { delete this.attrs[k]; }
    hasAttribute(k) { return k in this.attrs; }
    get dataset() {
      return Object.fromEntries(Object.entries(this.attrs).filter(([k]) => k.startsWith('data-'))
        .map(([k,v]) => [k.slice(5).replace(/-([a-z])/g, (_,c) => c.toUpperCase()), v]));
    }
    get children() { return this.childNodes.filter(n => n.nodeType === 1); }
    get attributes() { return Object.entries(this.attrs).map(([name,value]) => ({name,value})); }
    get textContent() { return this.childNodes.map(n => n.nodeType === 8 ? '' : n.textContent).join(''); }
    set textContent(text) { this.replaceChildren(); if (text) this.appendChild(new Text(text)); }
    matches(sel) {
      if (sel.includes(',')) return sel.split(',').some(s => this.matches(s.trim()));
      const parts = sel.trim().split(/\s+/), last = parts.pop();
      if (parts.length) {
        if (!this.matches(last)) return false;
        if (parts[parts.length - 1] === '>') {
          parts.pop();
          return !!this.parentElement?.matches(parts.join(' '));
        }
        return !!this.parentElement?.closest(parts.join(' '));
      }
      const tag = sel.match(/^[a-zA-Z][\w-]*/)?.[0];
      if (tag && this.tagName !== tag.toUpperCase()) return false;
      for (const [,name] of sel.matchAll(/\.([\w-]+)/g)) if (!this.classList.contains(name)) return false;
      for (const [,name,value] of sel.matchAll(/\[([\w-]+)(?:="([^"]*)")?\]/g)) {
        if (!this.hasAttribute(name) || value !== undefined && this.getAttribute(name) !== value) return false;
      }
      return true;
    }
    closest(sel) {
      for (let e = this; e && e.nodeType === 1; e = e.parentElement) if (e.matches(sel)) return e;
      return null;
    }
    querySelectorAll(sel) {
      if (sel.startsWith(':scope > ')) {
        const sub = sel.slice(':scope > '.length);
        return this.childNodes.filter(c => c.nodeType === 1 && c.matches(sel) || (c.nodeType === 1 && c.matches(sub)));
      }
      const out = [];
      const walk = n => {
        for (const c of n.childNodes) {
          if (c.nodeType === 1) {
            if (c.matches(sel)) out.push(c);
            walk(c);
          }
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    cloneNode(deep) {
      const c = new Element(this.tagName.toLowerCase(), this.attrs, this.ownerDocument);
      if (deep) {
        for (const ch of this.childNodes) {
          if (ch.nodeType === 1) c.appendChild(ch.cloneNode(true));
          else if (ch.nodeType === 3) c.appendChild(new Text(ch.textContent));
          else if (ch.nodeType === 8) c.appendChild(new Comment(ch.data));
        }
      }
      return c;
    }
    get innerHTML() { return this.childNodes.map(c => c.outerHTML).join(''); }
    set innerHTML(html) {
      onParse(html);
      this.childNodes = [];
      const stack = [this];
      const tokenRe = /<!--([^]*?)-->|<\/([a-zA-Z0-9-]+)>|<([a-zA-Z0-9-]+)([^>]*)>|([^<]+)/g;
      let m;
      while ((m = tokenRe.exec(html))) {
        const parent = stack[stack.length - 1];
        if (m[1] !== undefined) {
          parent.appendChild(new Comment(m[1]));
        } else if (m[2] !== undefined) {
          if (stack.length > 1) stack.pop();
        } else if (m[3] !== undefined) {
          const attrs = {};
          const attrRe = /([a-zA-Z0-9:-]+)(?:="([^"]*)")?/g;
          let am;
          while ((am = attrRe.exec(m[4] || ''))) attrs[am[1]] = am[2] ?? '';
          const el = new Element(m[3], attrs, this.ownerDocument);
          parent.appendChild(el);
          if (!m[4].trim().endsWith('/')) stack.push(el);
        } else if (m[5]) {
          parent.appendChild(new Text(m[5]));
        }
      }
    }
    get outerHTML() {
      const attrStr = Object.entries(this.attrs).map(([k, v]) => ` ${k}="${v}"`).join('');
      return `<${this.tagName.toLowerCase()}${attrStr}>${this.innerHTML}</${this.tagName.toLowerCase()}>`;
    }
  }
  const doc = {
    createElement: tag => new Element(tag, {}, doc),
    createComment: text => new Comment(text),
    createDocumentFragment() { const n = new Element('fragment', {}, doc); n.nodeType = 11; return n; },
    createTreeWalker(root, mask) {
      const nodes = [];
      function walk(n) { for (const c of n.childNodes) { if (c.nodeType === 8 && mask === 128) nodes.push(c); walk(c); } }
      walk(root); let i = 0; return { nextNode: () => nodes[i++] || null };
    }
  };
  return { doc, Element };
}

module.exports = { makeMiniDOM };
