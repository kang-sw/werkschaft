function splitClasses(s) {
  return String(s || '').trim().split(/\s+/).filter(Boolean);
}

function makeEl(tag = 'div', cls = '', text = '') {
  const el = {
    nodeType: 1,
    tagName: String(tag).toUpperCase(),
    className: cls,
    attrs: Object.create(null),
    dataset: Object.create(null),
    children: [],
    listeners: Object.create(null),
    _text: text ? String(text) : '',
    hidden: false,
    disabled: false,
    open: false,
    tabIndex: -1,
    value: '',
    title: '',
    scrollTop: 0,
    offsetWidth: 140,
    offsetHeight: 32,
    clientHeight: 32,
    parentNode: null,
    style: {
      width: '',
      height: '',
      transition: '',
      transform: '',
      animationDelay: '',
      setProperty(k, v) { this[k] = String(v); },
      removeProperty(k) { const prev = this[k] || ''; delete this[k]; return prev; },
      getPropertyValue(k) { return this[k] || ''; },
    },
    get classList() {
      return {
        contains(k) { return splitClasses(el.className).includes(k); },
        add(...ks) {
          const set = new Set(splitClasses(el.className));
          for (const k of ks) if (k) set.add(k);
          el.className = [...set].join(' ');
        },
        remove(...ks) {
          const drop = new Set(ks);
          el.className = splitClasses(el.className).filter(k => !drop.has(k)).join(' ');
        },
        toggle(k, force) {
          const has = this.contains(k);
          const on = force === undefined ? !has : !!force;
          if (on) this.add(k); else this.remove(k);
          return on;
        },
      };
    },
    get textContent() {
      if (el.children.length) return el._text + el.children.map(c => c.textContent || '').join('');
      return el._text;
    },
    set textContent(v) {
      el._text = v == null ? '' : String(v);
      el.children.forEach(c => { c.parentNode = null; });
      el.children = [];
    },
    get innerHTML() {
      return el._innerHTML != null ? el._innerHTML : el.textContent;
    },
    set innerHTML(v) {
      el._innerHTML = String(v || '');
      if (v === '') el.children = [];
    },
    get childNodes() { return el.children; },
    get firstChild() { return el.children[0] || null; },
    get firstElementChild() { return el.children.find(c => c.nodeType === 1) || null; },
    get lastElementChild() {
      for (let i = el.children.length - 1; i >= 0; i--) if (el.children[i].nodeType === 1) return el.children[i];
      return null;
    },
    get nextSibling() {
      if (!el.parentNode) return null;
      const i = el.parentNode.children.indexOf(el);
      return i >= 0 ? el.parentNode.children[i + 1] || null : null;
    },
    get nextElementSibling() { return el.nextSibling; },
    get previousSibling() {
      if (!el.parentNode) return null;
      const i = el.parentNode.children.indexOf(el);
      return i > 0 ? el.parentNode.children[i - 1] || null : null;
    },
    get parentElement() { return el.parentNode; },
    get isConnected() {
      let cur = el;
      while (cur && cur.parentNode) cur = cur.parentNode;
      return !!(cur && cur._isRoot);
    },
    setAttribute(k, v) {
      el.attrs[k] = String(v);
      if (k === 'id') el.id = String(v);
      if (k === 'class') el.className = String(v);
    },
    getAttribute(k) {
      if (k === 'id' && el.id) return el.id;
      if (k === 'class') return el.className;
      return Object.prototype.hasOwnProperty.call(el.attrs, k) ? el.attrs[k] : null;
    },
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(el.attrs, k); },
    removeAttribute(k) { delete el.attrs[k]; },
    toggleAttribute(k, force) {
      const on = force === undefined ? !el.hasAttribute(k) : !!force;
      if (on) el.setAttribute(k, ''); else el.removeAttribute(k);
      return on;
    },
    // HUD rank insignia use native fragment insertion during session boot.
    insertAdjacentHTML(position, html) {
      if (position !== 'beforeend') throw Error('unsupported insertion position ' + position);
      const stack = [el];
      for (const token of String(html).matchAll(/<(\/?)([\w-]+)([^>]*?)>|([^<]+)/g)) {
        if (token[4]) { stack.at(-1)._text += token[4]; continue; }
        if (token[1]) { stack.pop(); continue; }
        const child = makeEl(token[2]);
        for (const attr of token[3].matchAll(/([\w:-]+)="([^"]*)"/g)) child.setAttribute(attr[1], attr[2]);
        stack.at(-1).appendChild(child);
        if (!token[3].endsWith('/')) stack.push(child);
      }
    },
    appendChild(child) { return el.insertBefore(child, null); },
    insertBefore(child, ref) {
      if (child && child.isFrag) {
        const items = child.children.slice();
        items.forEach(c => el.insertBefore(c, ref));
        return child;
      }
      if (child.parentNode) child.remove();
      const idx = ref ? el.children.indexOf(ref) : -1;
      if (idx >= 0) el.children.splice(idx, 0, child);
      else el.children.push(child);
      child.parentNode = el;
      return child;
    },
    replaceChild(next, old) {
      const idx = el.children.indexOf(old);
      if (idx < 0) return old;
      if (next.parentNode) next.remove();
      old.parentNode = null;
      next.parentNode = el;
      el.children[idx] = next;
      return old;
    },
    remove() {
      if (!el.parentNode) return;
      const arr = el.parentNode.children;
      const idx = arr.indexOf(el);
      if (idx >= 0) arr.splice(idx, 1);
      el.parentNode = null;
    },
    contains(x) {
      if (x === el) return true;
      return el.children.some(c => c && c.contains && c.contains(x));
    },
    addEventListener(k, fn) { (el.listeners[k] ||= []).push(fn); },
    removeEventListener(k, fn) {
      const list = el.listeners[k];
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    focus() { el.focused = true; },
    getClientRects() { return el.hidden ? [] : [{ width: el.offsetWidth, height: el.offsetHeight }]; },
    getBoundingClientRect() { return { left: 100, top: 20, right: 240, bottom: 52, width: el.offsetWidth, height: el.offsetHeight }; },
    matches(sel) { return matchSelector(el, sel); },
    closest(sel) {
      let cur = el;
      while (cur && cur.nodeType === 1) {
        if (matchSelector(cur, sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    },
    querySelectorAll(sel) {
      const parts = sel.split(',').map(s => s.trim()).filter(Boolean);
      const out = [];
      (function walk(node) {
        for (const c of node.children || []) {
          if (c.nodeType === 1) {
            if (parts.some(p => matchChain(c, p, el))) out.push(c);
            walk(c);
          }
        }
      })(el);
      return out;
    },
    querySelector(sel) {
      return el.querySelectorAll(sel)[0] || null;
    },
  };
  return el;
}

function matchSimple(el, part) {
  if (!el || el.nodeType !== 1) return false;
  let rest = part.trim();
  if (!rest || rest === '*') return true;
  if (rest.startsWith(':scope')) rest = rest.slice(6);
  const idM = rest.match(/^([a-zA-Z0-9_-]*)#([a-zA-Z0-9_-]+)/);
  if (idM) {
    if (idM[1] && el.tagName !== idM[1].toUpperCase()) return false;
    if (el.id !== idM[2]) return false;
    rest = rest.slice(idM[0].length);
  }
  const tagM = rest.match(/^([a-zA-Z0-9_-]+)/);
  if (tagM) {
    if (el.tagName !== tagM[1].toUpperCase()) return false;
    rest = rest.slice(tagM[0].length);
  }
  const classes = [...rest.matchAll(/\.([a-zA-Z0-9_-]+)/g)].map(m => m[1]);
  if (classes.some(c => !splitClasses(el.className).includes(c))) return false;
  const attrs = [...rest.matchAll(/\[([^\]=]+)(?:="([^"]*)")?\]/g)];
  for (const a of attrs) {
    if (!el.hasAttribute(a[1])) return false;
    if (a[2] !== undefined && el.getAttribute(a[1]) !== a[2]) return false;
  }
  return true;
}

function matchSelector(el, sel) {
  return sel.split(',').some(s => matchSimple(el, s.trim()));
}

function matchChain(el, chain, scopeRoot) {
  const tokens = chain.replace(/\s*>\s*/g, ' > ').trim().split(/\s+/);
  let i = tokens.length - 1, cur = el;
  if (!matchSimple(cur, tokens[i])) return false;
  i--;
  while (i >= 0) {
    if (tokens[i] === '>') {
      i--;
      cur = cur.parentNode;
      const want = tokens[i] === ':scope' ? cur === scopeRoot : matchSimple(cur, tokens[i]);
      if (!cur || !want) return false;
      i--;
    } else {
      cur = cur.parentNode;
      while (cur && !matchSimple(cur, tokens[i])) cur = cur.parentNode;
      if (!cur) return false;
      i--;
    }
  }
  return true;
}

function makeFakeDoc(rootEl) {
  const byId = Object.create(null);
  const body = makeEl('body', 'dash live');
  body.parentNode = rootEl;
  rootEl._isRoot = true;
  rootEl.children = [body];
  const listeners = Object.create(null);
  function reg(el) {
    if (el && el.id) byId[el.id] = el;
    (el.children || []).forEach(reg);
    return el;
  }
  const doc = {
    body,
    timeline: { currentTime: 1000 },
    hidden: false,
    visibilityState: 'visible',
    title: 'A',
    activeElement: null,
    querySelector: s => body.querySelector(s),
    querySelectorAll: s => body.querySelectorAll(s),
    contains: x => rootEl.contains(x),
    createElement: tag => makeEl(tag),
    createElementNS: (_ns, tag) => makeEl(tag),
    createTextNode: txt => ({ nodeType: 3, textContent: String(txt || ''), parentNode: null, remove() {} }),
    createDocumentFragment() {
      const f = makeEl('fragment');
      f.isFrag = true;
      return f;
    },
    addEventListener(k, fn) { (listeners[k] ||= []).push(fn); },
    removeEventListener() {},
    dispatchEvent() { return true; },
    _listeners: listeners,
    _register: reg,
    _byId: byId,
    $: id => byId[id] || body.querySelector('#' + id),
    getElementById: id => byId[id] || body.querySelector('#' + id),
  };
  return doc;
}

module.exports = { splitClasses, makeEl, matchSimple, matchSelector, matchChain, makeFakeDoc };
