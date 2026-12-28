'use strict';

const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const textFile = require('../../../frontend/src/textfile.ts');

function readAssetFile(pkg, rel) {
  if (pkg === 'wsdashboard' && (rel === 'assets/dashboard-drafts.js' || rel === 'assets/rail.js' || rel === 'assets/ws-input.js' || rel === 'assets/capsules.js' || rel === 'assets/dashboard-composer-exec.js' || rel === 'assets/dashboard-composer-delivery.js')) return readAssetSource(pkg, rel.slice('assets/'.length));
  return fs.readFileSync(path.join(__dirname, '..', '..', pkg, rel), 'utf8');
}

// Lightweight DOM + Event + IndexedDB harness mirroring textrefs.test.cjs.
function createEnv() {
  const listeners = new Map();
  function addEvent(map, type, fn) {
    if (!map.has(type)) map.set(type, []);
    map.get(type).push(fn);
  }
  function dispatchOn(map, ev) {
    const list = map.get(ev.type);
    if (!list) return !ev.defaultPrevented;
    for (const fn of list.slice()) fn(ev);
    return !ev.defaultPrevented;
  }

  class FakeEvent {
    constructor(type, init) {
      this.type = type;
      this.bubbles = !!(init && init.bubbles);
      this.cancelable = !!(init && init.cancelable);
      this.defaultPrevented = false;
      this.target = null;
      this.currentTarget = null;
      this.detail = init && init.detail;
    }
    preventDefault() { if (this.cancelable) this.defaultPrevented = true; }
    stopPropagation() {}
  }

  class FakeClassList {
    constructor(el) { this.el = el; this.set = new Set(); }
    _sync() { this.el._className = Array.from(this.set).join(' '); }
    add(...c) { c.forEach(x => x && this.set.add(x)); this._sync(); }
    remove(...c) { c.forEach(x => this.set.delete(x)); this._sync(); }
    toggle(c, f) { if (f === undefined) f = !this.set.has(c); if (f) this.set.add(c); else this.set.delete(c); this._sync(); return f; }
    contains(c) { return this.set.has(c); }
    setFromString(s) { this.set = new Set(String(s || '').split(/\s+/).filter(Boolean)); this._sync(); }
  }

  class FakeNode {
    constructor(nodeType, tag) {
      this.nodeType = nodeType;
      this.tagName = tag ? tag.toUpperCase() : '';
      this.nodeName = this.tagName;
      this.parentNode = null;
      this.childNodes = [];
      this.attributes = new Map();
      this.classList = new FakeClassList(this);
      this._listeners = new Map();
      this._text = '';
      this.style = {};
      this.hidden = false;
      this.disabled = false;
      this.isConnected = false;
      this.title = '';
      this.href = '';
      this.target = '';
      this.rel = '';
      this.src = '';
      this.alt = '';
      this.type = '';
      this.value = '';
      this.files = [];
      this.selectionStart = 0;
      this.selectionEnd = 0;
    }
    get id() { return this.attributes.get('id') || ''; }
    set id(v) { this.attributes.set('id', String(v)); }
    get className() { return this._className || ''; }
    set className(v) { this.classList.setFromString(v); }
    get children() { return this.childNodes.filter(n => n.nodeType === 1); }
    get firstChild() { return this.childNodes[0] || null; }
    setAttribute(k, v) {
      this.attributes.set(k, String(v));
      if (k === 'class') this.classList.setFromString(v);
      if (k === 'title') this.title = String(v);
      if (k === 'href') this.href = String(v);
    }
    getAttribute(k) { return this.attributes.has(k) ? this.attributes.get(k) : null; }
    hasAttribute(k) { return this.attributes.has(k); }
    removeAttribute(k) { this.attributes.delete(k); }
    appendChild(child) {
      if (child.nodeType === 11) {
        const kids = child.childNodes.slice();
        kids.forEach(k => this.appendChild(k));
        return child;
      }
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.childNodes.push(child);
      const propagate = (n, conn) => { n.isConnected = conn; n.childNodes.forEach(c => propagate(c, conn)); };
      if (this.isConnected) propagate(child, true);
      return child;
    }
    append(...nodes) { nodes.forEach(n => this.appendChild(typeof n === 'string' ? doc.createTextNode(n) : n)); }
    insertBefore(child, ref) {
      if (!ref) return this.appendChild(child);
      const idx = this.childNodes.indexOf(ref);
      if (idx < 0) return this.appendChild(child);
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.childNodes.splice(idx, 0, child);
      return child;
    }
    removeChild(child) {
      const i = this.childNodes.indexOf(child);
      if (i >= 0) { this.childNodes.splice(i, 1); child.parentNode = null; child.isConnected = false; }
      return child;
    }
    replaceChildren(...nodes) {
      this.childNodes.slice().forEach(c => this.removeChild(c));
      nodes.forEach(n => this.appendChild(n));
    }
    get textContent() {
      if (this.nodeType === 3) return this._text;
      return this.childNodes.map(c => c.textContent).join('');
    }
    set textContent(v) {
      this._text = String(v == null ? '' : v);
      if (this.nodeType === 1) {
        this.childNodes.forEach(c => { c.parentNode = null; c.isConnected = false; });
        this.childNodes = [];
        if (this._text) {
          const tn = new FakeNode(3);
          tn._text = this._text;
          tn.parentNode = this;
          this.childNodes.push(tn);
        }
      }
    }
    cloneNode(deep) {
      const c = new FakeNode(this.nodeType, this.tagName);
      c._text = this._text;
      c.className = this.className;
      c.title = this.title;
      c.href = this.href;
      c.target = this.target;
      c.rel = this.rel;
      c.src = this.src;
      c.alt = this.alt;
      c.type = this.type;
      this.attributes.forEach((v, k) => c.attributes.set(k, v));
      if (deep) this.childNodes.forEach(ch => c.appendChild(ch.cloneNode(true)));
      if (this.tagName === 'TEMPLATE' && this.content && deep) {
        c.content = this.content.cloneNode(true);
      }
      return c;
    }
    addEventListener(type, fn) { addEvent(this._listeners, type, fn); }
    dispatchEvent(ev) {
      ev.target = ev.target || this;
      ev.currentTarget = this;
      dispatchOn(this._listeners, ev);
      if (ev.bubbles && this.parentNode) this.parentNode.dispatchEvent(ev);
      else if (ev.bubbles && this.isConnected) dispatchOn(listeners, ev);
      return !ev.defaultPrevented;
    }
    contains(n) { for (let p = n; p; p = p.parentNode) if (p === this) return true; return false; }
    matches(sel) {
      return sel.split(',').some(part => {
        const s = part.trim();
        if (s.startsWith('.')) return this.classList.contains(s.slice(1));
        if (s.startsWith('#')) return this.id === s.slice(1);
        const attrMatch = /^\[([a-z0-9-]+)(?:="([^"]*)")?\]$/i.exec(s);
        if (attrMatch) {
          if (!this.hasAttribute(attrMatch[1])) return false;
          return attrMatch[2] === undefined || this.getAttribute(attrMatch[1]) === attrMatch[2];
        }
        return this.tagName === s.toUpperCase();
      });
    }
    closest(sel) { for (let p = this; p; p = p.parentNode) if (p.nodeType === 1 && p.matches(sel)) return p; return null; }
    querySelectorAll(sel) {
      const out = [];
      const walk = n => {
        n.children.forEach(c => {
          if (c.matches(sel)) out.push(c);
          walk(c);
        });
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    focus() { doc.activeElement = this; }
    click() {
      this._clicked = (this._clicked || 0) + 1;
      const ev = new FakeEvent('click', { bubbles: true, cancelable: true });
      this.dispatchEvent(ev);
    }
    setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; }
    setRangeText(s, a, b) {
      this.value = this.value.slice(0, a) + s + this.value.slice(b);
      this.selectionStart = this.selectionEnd = a + s.length;
    }
    getBoundingClientRect() { return { left: 20, top: 20, right: 80, bottom: 50, width: 60, height: 30 }; }
    getClientRects() { return [{ left: 20, top: 20, width: 60, height: 30 }]; }
  }

  const root = new FakeNode(1, 'html');
  root.isConnected = true;
  root.clientWidth = 1024;
  root.clientHeight = 768;
  root.setAttribute('data-assets', 'assets-v1');
  const body = new FakeNode(1, 'body');
  root.appendChild(body);
  const byId = new Map();

  const doc = {
    documentElement: root,
    body,
    activeElement: null,
    hidden: false,
    createElement(tag) {
      const el = new FakeNode(1, tag);
      if (tag.toLowerCase() === 'template') el.content = new FakeNode(11, '');
      return el;
    },
    createElementNS(_ns, tag) { return new FakeNode(1, tag); },
    createTextNode(t) { const n = new FakeNode(3); n._text = String(t); return n; },
    getElementById(id) { return byId.get(id) || body.querySelector('#' + id); },
    querySelector(sel) { return body.querySelector(sel); },
    querySelectorAll(sel) { return body.querySelectorAll(sel); },
    addEventListener(type, fn) { addEvent(listeners, type, fn); },
    dispatchEvent(ev) { return dispatchOn(listeners, ev); },
    execCommand() { return false; },
  };
  function register(el, id) { el.id = id; byId.set(id, el); return el; }

  // Fake IndexedDB backed by a plain Map so drafts & outbox blobs round-trip in memory.
  const idbData = new Map();
  function fakeDatabase(data) {
    const tables = new Map([["drafts", data], ["sessions", new Map()]]);
    return {
    createObjectStore() {},
    transaction(_storeName, _mode) {
      const tx = {
        oncomplete: null,
        onabort: null,
        error: null,
        objectStore(name = "drafts") {
          const store = tables.get(name);
          return {
            get(key) {
              const r = { result: structuredClone(store.get(key)), onsuccess: null };
              queueMicrotask(() => {
                if (r.onsuccess) r.onsuccess();
                if (tx.oncomplete) tx.oncomplete();
              });
              return r;
            },
            put(val, key) { store.set(key, structuredClone(val)); },
            delete(key) { store.delete(key); },
            getAll() {
              const r = { result: Array.from(store.values()), onsuccess: null };
              queueMicrotask(() => { if (r.onsuccess) r.onsuccess(); });
              return r;
            },
            getAllKeys() {
              const r = { result: Array.from(store.keys()), onsuccess: null };
              queueMicrotask(() => { if (r.onsuccess) r.onsuccess(); });
              return r;
            },
          };
        },
      };
      return tx;
    },
  };
  }
  const fakeDB = fakeDatabase(idbData);
  const namedDBs = new Map([["ws.dashboard.recovery", fakeDB]]);
  const fakeIndexedDB = {
    _data: idbData,
    open(name, _ver) {
      // Separate database names must never expose ordinary rows as captures.
      if (!namedDBs.has(name)) namedDBs.set(name, fakeDatabase(new Map()));
      const req = { result: namedDBs.get(name), onupgradeneeded: null, onsuccess: null, onerror: null, onblocked: null };
      queueMicrotask(() => { if (req.onsuccess) req.onsuccess(); });
      return req;
    },
  };

  return { doc, root, body, register, FakeEvent, FakeNode, fakeIndexedDB, fakeDB, idbData };
}

function buildFullFixture(opts) {
  opts = opts || {};
  const env = createEnv();
  const { doc, root, body, register, FakeEvent, fakeIndexedDB } = env;

  const composer = register(doc.createElement('div'), 'composer');
  const crow = doc.createElement('div');
  crow.className = 'crow';
  const cimgs = register(doc.createElement('div'), 'cimgs');
  const ctext = register(doc.createElement('textarea'), 'ctext');
  const cattach = register(doc.createElement('button'), 'cattach');
  const cfile = register(doc.createElement('input'), 'cfile');
  cfile.type = 'file';
  composer.appendChild(cimgs);
  crow.appendChild(ctext);
  const foot = doc.createElement('div');
  composer.appendChild(foot);
  foot.appendChild(cattach);
  crow.appendChild(cfile);
  composer.appendChild(crow);
  body.appendChild(composer);

  const convo = register(doc.createElement('div'), 'convo');
  const entries = register(doc.createElement('div'), 'r-entries');
  const convlive = register(doc.createElement('div'), 'r-convlive');
  const clive = doc.createElement('div');
  clive.className = 'clive';
  convlive.appendChild(clive);
  convo.appendChild(entries);
  convo.appendChild(convlive);
  body.appendChild(convo);

  const warnings = [];
  const oks = [];
  const posts = [];
  const fetchCalls = [];
  const localMem = new Map();
  const railStore = {
    load(k) { return localMem.has(k) ? localMem.get(k) : null; },
    save(k, v) { if (v === null) localMem.delete(k); else localMem.set(k, String(v)); return true; },
  };

  const enTable = JSON.parse(readAssetFile('wsi18n', 'tables/en.json'));
  function wsT(key, ...args) {
    let s = enTable[key] || key;
    args.forEach((a, i) => { s = s.replaceAll('{' + i + '}', String(a)); });
    return s;
  }

  class FakeFileReader {
    readAsDataURL(blob) {
      Promise.resolve(blob.arrayBuffer ? blob.arrayBuffer() : new Uint8Array(0)).then(buf => {
        const b64 = Buffer.from(buf).toString('base64');
        this.result = 'data:application/octet-stream;base64,' + b64;
        if (this.onload) this.onload();
      });
    }
    readAsArrayBuffer(blob) {
      Promise.resolve(blob.arrayBuffer ? blob.arrayBuffer() : new Uint8Array(0)).then(buf => {
        this.result = buf;
        if (this.onload) this.onload();
      });
    }
  }

  const windowObj = {
    innerWidth: 1024,
    innerHeight: 768,
    location: { origin: 'http://localhost', reload() {} },
    addEventListener() {},
    getSelection() { return { isCollapsed: true }; },
    indexedDB: fakeIndexedDB,
    crypto: globalThis.crypto,
    MutationObserver: class { observe() {} disconnect() {} },
    WsCapsules: null,
    WsRail: null,
    WsCards: { dismissFiles() {} },
  };

  const ctx = vm.createContext({ commitOpenMention() {}, boardPopup: null, composerVoiceInput: false, voiceInputDismissed: false, recomputeVoiceInput() { ctx.voiceInput = !ctx.voiceInputDismissed && !!ctx.composerVoiceInput; },
    window: windowObj,
    composerComputerUseIntercept: () => false,
    document: doc,
    Element: env.FakeNode,
    doc,
    root,
    $: id => doc.getElementById(id),
    q: (sel, p) => (p || doc).querySelectorAll(sel),
    rid: opts.rid || 'sess-1',
    shell: false,
    framed: false,
    mode: 'live',
    live: true,
    grid: doc.createElement('div'),
    convo,
    ctext,
    cimgs,
    cchips: null,
    ccmd: null,
    mimgs: null,
    mnote: null,
    mpend: null,
    cmdSel: null,
    mentions: [],
    bmentions: [],
    bselections: [],
    closeRequests: [], stagedActions: [], validStagedActions: x => x || [],
    wpicks: [],
    wconsoles: [],
    voiceInput: false,
    chips: {},
    chipOrder: [],
    boardOwn: {},
    boardIncarnation: '2026-01-01T00:00:00Z',
    openState: {},
    railStore,
    protectedCancelPayload: payload => ctx.hasWindowCapture(payload) || !!(payload && payload.windowCaptureCancelGroup),
    pendingCancelRestores: new Map(),
    cancelOriginals: () => [],
    draftCancelReceipts: [],
    cancelRestoreBooted: true,
    assetsSkewed: false,
    Event: FakeEvent,
    Blob,
    TextEncoder,
    structuredClone,
    TextDecoder,
    Uint8Array,
    Buffer,
    btoa: s => Buffer.from(s, 'binary').toString('base64'),
    URL: { createObjectURL: () => 'blob:fake-' + Math.random().toString(36).slice(2), revokeObjectURL() {} },
    FileReader: FakeFileReader,
    setTimeout(fn, ms) { const t = setTimeout(fn, ms); if (t && t.unref) t.unref(); return t; },
    clearTimeout,
    console,
    wsT,
    noteWarn(msg) { warnings.push(msg); },
    noteOk(msg) { oks.push(msg); },
    queueDraft() {},
    grow() {},
    clearMentions() {},
    paintMentions() {},
    shiftMentions() {},
    renderChips() {},
    syncChips() {},
    trackMentions() {},
    closeTopicNotes() {},
    dropChip() {},
    putChip() {},
    setItem() {},
    boardItem() { return null; },
    boardQ() { return []; },
    boardRead() { return {}; },
    boardBoxes() { return []; },
    boardFlushViewed() {},
    chipList() { return []; },
    inlineEditor() { return null; },
    inlineRows() { return []; },
    sendText() { return ctext.value; },
    selectionPrefix() { return ''; },
    splitSelectionText(t) { return { text: t || '', groups: [], cuts: [] }; },
    selectionRanges(r) { return r || []; },
    validCloseRequests(l) { return Array.isArray(l) ? l : []; },
    validPicks(l) { return Array.isArray(l) ? l : []; },
    validConsoles(l) { return Array.isArray(l) ? l : []; },
    followConvo() {},
    inBoard() { return false; },
    lockMention() {},
    region(name) { return doc.getElementById('r-' + name); },
    entriesBox() { return entries; },
    restoreOpen() {},
    shutHas() { return false; },
    liveMention() { return false; },
    mentionWas: '',
    readCancelRecords() { return () => new Map(); },
    readLocalCancels() { return []; },
    applyCancelRestores() {},
    cancelReceipts() { return []; },
    retireSavedCancels() {},
    persistCancelRestores() {},
    trackCancelResponse(fn) { return fn; },
    queueCancelRestore() {},
    preRouterEligible: () => false,
    post(url, body, cb) {
      posts.push({ url, body });
      if (opts.onPost) { opts.onPost(url, body, cb); return; }
      const id = '20261201T000000.000000001Z-abcdef01';
      const tfCount = (body.textFiles ? body.textFiles.length : 0) + (body.textFileRefs ? body.textFileRefs.length : 0);
      const files = (body.files || []).length + (body.fileRefs || []).length;
      cb(true, { ok: true, id, textFiles: tfCount, files });
    },
    fetch(url, init) {
      fetchCalls.push({ url, init });
      if (opts.onFetch) return opts.onFetch(url, init);
      return Promise.resolve({
        ok: true,
        status: 206,
        arrayBuffer: () => Promise.resolve(new TextEncoder().encode('fetched body').buffer),
      });
    },
  });

  // Use the real capability, mention and input handlers for drops, picks and undo.
  vm.runInContext(require('./composer-note-source.cjs'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/rail.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-desktop-caps.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/mention.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/ws-input.js'), ctx);
  ctx.WsRail = windowObj.WsRail;
  vm.runInContext(readAssetFile('wsdashboard', 'assets/capsules.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-icapsule-pop.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-images.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-textrefs.js'), ctx);
  ctx.window.WsTextFile = textFile;
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-textfiles.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-binfiles.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-exec.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-keyboard.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-animation.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-bundles.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-delivery.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-outbox-bubble.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-restore.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-drafts.js'), ctx);
  ctx.draftDB = env.fakeDB;
  ctx.draftLoaded = true;

  function makeFile(name, type, bytesOrStr) {
    const data = typeof bytesOrStr === 'string' ? new TextEncoder().encode(bytesOrStr) : bytesOrStr;
    const blob = new Blob([data], { type });
    blob.name = name;
    return blob;
  }

  function pastePlain(plain, rawBypass) {
    if (rawBypass) ctx.rawPasteFallback = true;
    const ev = new FakeEvent('paste', { bubbles: true, cancelable: true });
    ev.clipboardData = {
      types: ['text/plain'],
      items: [],
      files: [],
      getData(k) { return k === 'text/plain' ? plain : ''; },
    };
    ctext.dispatchEvent(ev);
    return ev;
  }

  async function flush() {
    for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
  }

  return {
    env, ctx, doc, root, ctext, cimgs, cattach, cfile, composer, warnings, oks, posts, fetchCalls, localMem, railStore,
    makeFile, pastePlain, flush,
  };
}

module.exports = { buildFullFixture, createEnv, readAssetFile, textFile };
