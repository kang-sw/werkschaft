'use strict';

const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const { installDocumentFragments } = require('./document-fragments.cjs');

const gallerySrc = readAssetSource('wsdashboard', 'gallery.js');
const cardsSrc = readAssetSource('wsdashboard', 'cards.js');
const panelcardSrc = readAssetSource('wsdashboard', 'panelcard.js');
const previewSrc = readAssetSource('wsdashboard', 'preview.js');
const framesSrc = readAssetSource('wsdashboard', 'dashboard-frames.js');
const boardSrc = readAssetSource('wsdashboard', 'dashboard-board-staging.js');
const boardCss = readAssetSource('wsdashboard', 'dashboard-board.css');

function makeDomEnv() {
  const winListeners = {};
  const docListeners = {};

  function parseSimple(simple) {
    const m = simple.match(/^([a-z0-9*]*)(.*)$/i);
    if (!m) return null;
    const tag = m[1] ? m[1].toUpperCase() : '';
    let rest = m[2] || '';
    const checks = [];
    while (rest.length) {
      if (rest[0] === '.') {
        const cm = rest.match(/^\.([\w-]+)/);
        if (!cm) return null;
        checks.push(el => el.cls.has(cm[1]));
        rest = rest.slice(cm[0].length);
      } else if (rest[0] === '#') {
        const im = rest.match(/^#([\w-]+)/);
        if (!im) return null;
        checks.push(el => el.getAttribute('id') === im[1]);
        rest = rest.slice(im[0].length);
      } else if (rest[0] === '[') {
        const am = rest.match(/^\[([\w-]+)(?:="([^"]*)")?\]/);
        if (!am) return null;
        const k = am[1], v = am[2];
        if (v === undefined) checks.push(el => el.hasAttribute(k));
        else checks.push(el => el.getAttribute(k) === v);
        rest = rest.slice(am[0].length);
      } else if (rest.startsWith(':not(')) {
        const nm = rest.match(/^:not\(([^)]+)\)/);
        if (!nm) return null;
        const inner = parseSimple(nm[1]);
        if (!inner) return null;
        checks.push(el => !inner(el));
        rest = rest.slice(nm[0].length);
      } else {
        return null;
      }
    }
    return el => {
      if (!el || el.nodeType !== 1) return false;
      if (tag && tag !== '*' && el.tagName !== tag) return false;
      return checks.every(fn => fn(el));
    };
  }

  function matchComplex(el, sel, scopeEl) {
    return sel.split(',').some(part => {
      let s = part.trim();
      if (!s) return false;
      let requireScopeRoot = false;
      if (s.startsWith(':scope > ')) {
        requireScopeRoot = true;
        s = s.slice(':scope > '.length).trim();
      }
      // Split into tokens alternating simple selector and combinator ('>' or ' ').
      const tokens = [];
      let buf = '';
      let inBracket = false;
      for (let i = 0; i < s.length; i++) {
        const ch = s[i];
        if (ch === '[') inBracket = true;
        else if (ch === ']') inBracket = false;
        if (!inBracket && (ch === '>' || /\s/.test(ch))) {
          if (buf) { tokens.push(buf); buf = ''; }
          if (ch === '>') {
            tokens.push('>');
          } else if (tokens.length && tokens[tokens.length - 1] !== '>' && tokens[tokens.length - 1] !== ' ') {
            tokens.push(' ');
          }
          continue;
        }
        buf += ch;
      }
      if (buf) tokens.push(buf);
      while (tokens.length && tokens[tokens.length - 1] === ' ') tokens.pop();
      // Collapse ' > ' patterns into single '>' combinator.
      const clean = [];
      for (let i = 0; i < tokens.length; i++) {
        if (tokens[i] === ' ' && (tokens[i - 1] === '>' || tokens[i + 1] === '>')) continue;
        clean.push(tokens[i]);
      }
      function walk(node, idx) {
        const fn = parseSimple(clean[idx]);
        if (!fn || !fn(node)) return false;
        if (idx === 0) {
          return !requireScopeRoot || node.parentNode === scopeEl;
        }
        const comb = clean[idx - 1];
        if (comb === '>') {
          return !!node.parentNode && walk(node.parentNode, idx - 2);
        }
        let p = node.parentNode;
        while (p && p.nodeType === 1) {
          if (walk(p, idx - 2)) return true;
          p = p.parentNode;
        }
        return false;
      }
      return walk(el, clean.length - 1);
    });
  }

  class El {
    constructor(tag, cls) {
      this.tagName = String(tag).toUpperCase();
      this.nodeType = 1;
      this.children = [];
      this.parentNode = null;
      this.attrs = {};
      this.cls = new Set(cls || []);
      this._text = '';
      this._html = '';
      this._hidden = false;
      this._disabled = false;
      this._open = false;
      this.listeners = {};
      this.props = new Map();
      this.scrollTop = 0;
      this.scrollLeft = 0;
      this.offsetWidth = 640;
      this.offsetHeight = 480;
      this.clientWidth = 640;
      this.clientHeight = 480;
      this.scrollHeight = 10000; this.scrollWidth = 10000;
      this.contentWindow = this.tagName === 'IFRAME' ? { id: Symbol('win') } : null;
      const self = this;
      this.style = new Proxy({}, {
        get(_, k) {
          if (k === 'setProperty') return (p, v) => { self.props.set(String(p), String(v)); };
          if (k === 'getPropertyValue') return p => self.props.get(String(p)) || '';
          if (k === 'removeProperty') return p => { self.props.delete(String(p)); };
          return self.props.get(String(k)) || '';
        },
        set(_, k, v) {
          if (v === '' || v == null) self.props.delete(String(k));
          else self.props.set(String(k), String(v));
          return true;
        }
      });
      this.classList = {
        add: (...cs) => cs.forEach(c => { if (c) self.cls.add(c); }),
        remove: (...cs) => cs.forEach(c => self.cls.delete(c)),
        contains: c => self.cls.has(c),
        toggle: (c, on) => {
          const next = on === undefined ? !self.cls.has(c) : !!on;
          if (next) self.cls.add(c); else self.cls.delete(c);
          return next;
        }
      };
    }
    get childNodes() { return this.children; }
    get isConnected() { return root.contains(this); }
    get firstChild() { return this.children[0] || null; }
    get firstElementChild() { return this.children[0] || null; }
    get lastChild() { return this.children[this.children.length - 1] || null; }
    get lastElementChild() { return this.children[this.children.length - 1] || null; }
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.children.indexOf(this);
      return i >= 0 ? (this.parentNode.children[i + 1] || null) : null;
    }
    get nextElementSibling() { return this.nextSibling; }
    get previousSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode.children.indexOf(this);
      return i > 0 ? this.parentNode.children[i - 1] : null;
    }
    get previousElementSibling() { return this.previousSibling; }
    get id() { return this.attrs.id || ''; }
    set id(v) { this.attrs.id = String(v); }
    get className() { return Array.from(this.cls).join(' '); }
    set className(v) { this.cls = new Set(String(v).split(/\s+/).filter(Boolean)); }
    get hidden() { return this._hidden; }
    set hidden(v) { this._hidden = !!v; }
    get disabled() { return this._disabled; }
    set disabled(v) { this._disabled = !!v; }
    get open() { return this.hasAttribute('open'); }
    set open(v) { if (v) this.setAttribute('open', ''); else this.removeAttribute('open'); }
    get title() { return this.attrs.title || ''; }
    set title(v) { this.attrs.title = String(v); }
    get src() { return this.attrs.src || ''; }
    set src(v) { this.attrs.src = String(v); }
    get type() { return this.attrs.type || ''; }
    set type(v) { this.attrs.type = String(v); }
    get textContent() {
      if (this.children.length) return this.children.map(c => c.textContent).join('');
      return this._text;
    }
    set textContent(v) {
      this.children.forEach(c => { c.parentNode = null; });
      this.children = [];
      this._text = v == null ? '' : String(v);
    }
    get innerHTML() { return this._html; }
    set innerHTML(v) {
      this._html = String(v);
      // Materialize the refresh control's queried children in this DOM stub.
      if (this._html.includes('pv-refresh-dot')) {
        this.children.forEach(c => { c.parentNode = null; });
        this.children = [];
        for (const match of this._html.matchAll(/<(span|svg|rect) class="([^"]+)"/g)) {
          const child = new El(match[1]);
          child.className = match[2];
          this.appendChild(child);
        }
      }
      if (this._html === '') {
        this.children.forEach(c => { c.parentNode = null; });
        this.children = [];
      }
    }
    setAttribute(k, v) {
      k = String(k);
      v = String(v);
      if (k === 'class') this.className = v;
      else this.attrs[k] = v;
    }
    getAttribute(k) {
      k = String(k);
      if (k === 'class') return this.className;
      return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null;
    }
    hasAttribute(k) {
      k = String(k);
      if (k === 'class') return this.cls.size > 0;
      return Object.prototype.hasOwnProperty.call(this.attrs, k);
    }
    removeAttribute(k) {
      k = String(k);
      if (k === 'class') this.cls.clear();
      else delete this.attrs[k];
    }
    appendChild(ch) {
      if (!ch) return ch;
      if (ch.nodeType === 11) {
        ch.children.slice().forEach(n => this.appendChild(n));
        return ch;
      }
      if (ch.parentNode) ch.parentNode.removeChild(ch);
      ch.parentNode = this;
      this.children.push(ch);
      return ch;
    }
    insertBefore(ch, ref) {
      if (!ch) return ch;
      if (!ref) return this.appendChild(ch);
      if (ch.nodeType === 11) {
        ch.children.slice().forEach(n => this.insertBefore(n, ref));
        return ch;
      }
      if (ch.parentNode) ch.parentNode.removeChild(ch);
      const i = this.children.indexOf(ref);
      ch.parentNode = this;
      if (i < 0) this.children.push(ch);
      else this.children.splice(i, 0, ch);
      return ch;
    }
    removeChild(ch) {
      const i = this.children.indexOf(ch);
      if (i >= 0) { this.children.splice(i, 1); ch.parentNode = null; }
      return ch;
    }
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
    replaceWith(...nodes) {
      if (!this.parentNode) return;
      const p = this.parentNode;
      nodes.forEach(n => p.insertBefore(n, this));
      p.removeChild(this);
    }
    contains(n) {
      let cur = n;
      while (cur) {
        if (cur === this) return true;
        cur = cur.parentNode;
      }
      return false;
    }
    matches(sel) { return matchComplex(this, sel, this.parentNode); }
    closest(sel) {
      let cur = this;
      while (cur && cur.nodeType === 1) {
        if (matchComplex(cur, sel, cur.parentNode)) return cur;
        cur = cur.parentNode;
      }
      return null;
    }
    querySelectorAll(sel) {
      const out = [];
      const walk = node => {
        for (const ch of node.children) {
          if (matchComplex(ch, sel, this)) out.push(ch);
          walk(ch);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    addEventListener(type, fn, opts) {
      const capture = typeof opts === 'boolean' ? opts : !!(opts && opts.capture);
      (this.listeners[type] || (this.listeners[type] = [])).push({ fn, capture });
    }
    removeEventListener(type, fn, opts) {
      const capture = typeof opts === 'boolean' ? opts : !!(opts && opts.capture);
      const list = this.listeners[type];
      if (!list) return;
      this.listeners[type] = list.filter(item => item.fn !== fn || item.capture !== capture);
    }
    dispatchEvent(ev) {
      ev.target = ev.target || this;
      if (typeof ev.preventDefault !== 'function') ev.preventDefault = () => { ev.defaultPrevented = true; };
      if (typeof ev.stopPropagation !== 'function') ev.stopPropagation = () => { ev._stopped = true; };
      const path = [];
      let cur = this;
      while (cur) { path.push(cur); cur = cur.parentNode; }
      // Capture phase: doc then ancestors down to target.
      if (docListeners[ev.type]) {
        docListeners[ev.type].filter(l => l.capture).forEach(l => {
          if (!ev._stopped) { ev.currentTarget = doc; l.fn(ev); }
        });
      }
      for (let i = path.length - 1; i >= 0; i--) {
        const node = path[i];
        if (ev._stopped) break;
        const list = (node.listeners[ev.type] || []).filter(l => l.capture);
        for (const l of list) {
          if (ev._stopped) break;
          ev.currentTarget = node;
          l.fn(ev);
        }
      }
      // Bubble phase: target up through ancestors to doc.
      for (let i = 0; i < path.length; i++) {
        const node = path[i];
        if (ev._stopped) break;
        const list = (node.listeners[ev.type] || []).filter(l => !l.capture);
        for (const l of list) {
          if (ev._stopped) break;
          ev.currentTarget = node;
          l.fn(ev);
        }
      }
      if (!ev._stopped && docListeners[ev.type]) {
        docListeners[ev.type].filter(l => !l.capture).forEach(l => {
          if (!ev._stopped) { ev.currentTarget = doc; l.fn(ev); }
        });
      }
      return !ev.defaultPrevented;
    }
    getBoundingClientRect() { return { top: 20, left: 20, right: 660, bottom: 500, width: 640, height: 480 }; }
    focus() {}
    scrollTo(opts) { if (opts && typeof opts.top === 'number') this.scrollTop = opts.top; }
  }

  class Frag {
    constructor() { this.nodeType = 11; this.children = []; this.parentNode = null; }
    appendChild(ch) {
      if (ch.parentNode) ch.parentNode.removeChild(ch);
      ch.parentNode = this;
      this.children.push(ch);
      return ch;
    }
  }

  const root = new El('html');
  const head = new El('head');
  const body = new El('body');
  const board = new El('main');
  board.id = 'r-board';
  root.appendChild(head);
  root.appendChild(body);
  body.appendChild(board);
  root.setAttribute('data-rid', 's1');

  const doc = {
    documentElement: root,
    head,
    body,
    activeElement: null,
    createElement: tag => new El(tag),
    createElementNS: (_, tag) => new El(tag),
    createDocumentFragment: () => new Frag(),
    querySelector: sel => root.querySelector(sel),
    querySelectorAll: sel => root.querySelectorAll(sel),
    getElementById: id => root.querySelector('#' + id),
    addEventListener: (type, fn, opts) => {
      const capture = typeof opts === 'boolean' ? opts : !!(opts && opts.capture);
      (docListeners[type] || (docListeners[type] = [])).push({ fn, capture });
    },
    removeEventListener: (type, fn, opts) => {
      const capture = typeof opts === 'boolean' ? opts : !!(opts && opts.capture);
      const list = docListeners[type];
      if (!list) return;
      docListeners[type] = list.filter(i => i.fn !== fn || i.capture !== capture);
    },
    dispatchEvent: ev => {
      ev.target = ev.target || doc;
      if (typeof ev.preventDefault !== 'function') ev.preventDefault = () => { ev.defaultPrevented = true; };
      if (typeof ev.stopPropagation !== 'function') ev.stopPropagation = () => { ev._stopped = true; };
      (docListeners[ev.type] || []).forEach(l => { ev.currentTarget = doc; l.fn(ev); });
      return !ev.defaultPrevented;
    }
  };

  class FakeEvent {
    constructor(type, init = {}) {
      this.type = type;
      this.bubbles = init.bubbles !== false;
      this.defaultPrevented = false;
      this._stopped = false;
      Object.assign(this, init);
    }
    preventDefault() { this.defaultPrevented = true; }
    stopPropagation() { this._stopped = true; }
  }

  const win = {
    document: doc,
    Event: FakeEvent,
    Element: El,
    Map,
    Set,
    WeakMap,
    Promise,
    JSON,
    Math,
    Object,
    Array,
    Number,
    String,
    parseFloat,
    isFinite,
    setTimeout,
    clearTimeout,
    // Frames run synchronously, so no frame stays pending: return 0 so the
    // shared layout scheduler never waits on a frame that already ran.
    requestAnimationFrame: fn => { fn(0); return 0; },
    cancelAnimationFrame: () => {},
    getComputedStyle: () => ({ paddingTop: '0px' }),
    matchMedia: () => ({ matches: false }),
    wsT: (key, arg) => (arg !== undefined ? key + ':' + arg : key),
    fetch: () => Promise.reject(new Error('unexpected fetch')),
    addEventListener: (type, fn, opts) => {
      const capture = typeof opts === 'boolean' ? opts : !!(opts && opts.capture);
      (winListeners[type] || (winListeners[type] = [])).push({ fn, capture });
    },
    removeEventListener: (type, fn, opts) => {
      const capture = typeof opts === 'boolean' ? opts : !!(opts && opts.capture);
      const list = winListeners[type];
      if (!list) return;
      winListeners[type] = list.filter(i => i.fn !== fn || i.capture !== capture);
    },
    dispatchMessage: (data, source) => {
      const ev = { data, source, type: 'message' };
      (winListeners.message || []).forEach(l => l.fn(ev));
    }
  };
  win.window = win;
  // The whiteboard's panel disclosure (stream.js) over this DOM.
  win.wbPanel = {
    isOpen: p => p.hasAttribute('data-open'),
    setOpen: (p, on) => {
      if (on) p.setAttribute('data-open', ''); else p.removeAttribute('data-open');
      const body = p.querySelector('.entry-body');
      if (body) body.hidden = !on;
    }
  };
  win.self = win;
  win.parent = win;

  const ctx = vm.createContext(win);
  installDocumentFragments(ctx);
  vm.runInContext(gallerySrc, ctx);
  vm.runInContext(cardsSrc, ctx);
  vm.runInContext(panelcardSrc, ctx);
  vm.runInContext(previewSrc, ctx);

  let saved = {};
  ctx.WsCards.mount(board, {
    key: 'test-cards',
    load: () => saved,
    save: v => { saved = v; },
    host: body,
    mode: () => ({ width: 1200, tabs: false }),
    layout: () => {},
    toolbar: { overview: () => {} }
  });
  if (ctx.WsPanelCard && ctx.WsPanelCard.setup) {
    ctx.WsPanelCard.setup({
      mountFrames: container => {
        container.querySelectorAll('div.doc-frame[data-mockup-src], div.doc-frame[data-srcdoc]').forEach(ph => {
          const fr = doc.createElement('iframe');
          fr.className = ph.className;
          for (const [k, v] of Object.entries(ph.attrs)) fr.setAttribute(k, v);
          if (ph.hasAttribute('data-mockup-src')) {
            fr.setAttribute('src', ph.getAttribute('data-mockup-src'));
            fr.removeAttribute('data-mockup-src');
          }
          if (ph.hasAttribute('data-srcdoc')) {
            fr.setAttribute('srcdoc', ph.getAttribute('data-srcdoc'));
            fr.removeAttribute('data-srcdoc');
          }
          ph.replaceWith(fr);
          if (ph.hasAttribute('data-mockup-src') && ctx.WsCards.syncMockupElement) {
            ctx.WsCards.syncMockupElement(fr);
          }
        });
      }
    });
  }

  return { El, FakeEvent, doc, root, body, board, win: ctx };
}

function zoomButtons(grp) {
  return [
    grp.querySelector('.d-zoom-out'),
    grp.querySelector('.d-zoom-pct'),
    grp.querySelector('.d-zoom-in')
  ];
}

function makeTopicPanel(dom, { topicName, entryID, panelKey, docKey, isMockup, open = true, historical = false }) {
  const { doc } = dom;
  let sec = doc.querySelector('section.topic[data-topic="' + topicName + '"]');
  if (!sec) {
    sec = doc.createElement('section');
    sec.className = 'topic';
    sec.setAttribute('data-topic', topicName);
    const tophead = doc.createElement('div');
    tophead.className = 'tophead';
    const tbar = doc.createElement('div');
    tbar.className = 'tbar';
    tbar.textContent = topicName;
    tophead.appendChild(tbar);
    sec.appendChild(tophead);
    dom.board.appendChild(sec);
  }
  const art = doc.createElement('article');
  art.className = 'wb-entry panel' + (historical ? ' historical' : '');
  art.setAttribute('data-panel', panelKey);
  art.setAttribute('id', entryID);

  const det = doc.createElement('div');
  det.className = 'entry-panel';
  det.setAttribute('data-key', panelKey);
  if (open) det.setAttribute('data-open', '');

  const head = doc.createElement('button');
  head.type = 'button';
  head.className = 'entry-panel-head';
  head.setAttribute('aria-expanded', String(open));
  const sum = doc.createElement('span');
  sum.className = 'entry-panel-tools';
  const titleSpan = doc.createElement('span');
  titleSpan.className = 'panel-title';
  titleSpan.textContent = isMockup ? 'Mockup ' + docKey : 'Markdown ' + docKey;
  const maxBtn = doc.createElement('button');
  maxBtn.className = 'ibtn d-max';
  maxBtn.type = 'button';
  head.appendChild(titleSpan);
  sum.appendChild(maxBtn);
  const pchev = doc.createElement('button');
  pchev.type = 'button';
  pchev.className = 'pchev';
  sum.appendChild(pchev);
  det.appendChild(head);
  det.appendChild(sum);

  const docBody = doc.createElement('div');
  docBody.className = 'doc-body entry-body';
  docBody.hidden = !open;
  const wrap = doc.createElement('div');
  wrap.className = isMockup ? 'mockup-wrap' : 'doc-wrap';
  const iframe = doc.createElement('iframe');
  iframe.className = isMockup ? 'doc-frame mockup-frame' : 'doc-frame';
  iframe.setAttribute('data-doc-key', docKey);
  if (isMockup) {
    iframe.setAttribute('src', '/s/s1/board/mockup?entry=' + entryID);
  } else {
    iframe.setAttribute('srcdoc', '<h1>Markdown Doc</h1>');
  }
  wrap.appendChild(iframe);
  docBody.appendChild(wrap);
  det.appendChild(docBody);
  art.appendChild(det);
  sec.appendChild(art);

  return { sec, art, det, sum, maxBtn, docBody, wrap, iframe };
}


module.exports = {
  makeDomEnv,
  zoomButtons,
  makeTopicPanel,
  previewSrc,
  framesSrc,
  boardSrc,
  boardCss
};
