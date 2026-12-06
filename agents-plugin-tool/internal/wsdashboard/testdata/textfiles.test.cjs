'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const textFile = require('../../../frontend/src/textfile.ts');

function readAssetFile(pkg, rel) {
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
  const fakeDB = {
    createObjectStore() {},
    transaction(_storeName, _mode) {
      const tx = {
        oncomplete: null,
        onabort: null,
        error: null,
        objectStore() {
          return {
            get(key) {
              const r = { result: idbData.has(key) ? idbData.get(key) : undefined, onsuccess: null };
              queueMicrotask(() => {
                if (r.onsuccess) r.onsuccess();
                if (tx.oncomplete) tx.oncomplete();
              });
              return r;
            },
            put(val, key) { idbData.set(key, val); },
            delete(key) { idbData.delete(key); },
            getAllKeys() {
              const r = { result: Array.from(idbData.keys()), onsuccess: null };
              queueMicrotask(() => { if (r.onsuccess) r.onsuccess(); });
              return r;
            },
          };
        },
      };
      return tx;
    },
  };
  const fakeIndexedDB = {
    _data: idbData,
    open(_name, _ver) {
      const req = { result: fakeDB, onupgradeneeded: null, onsuccess: null, onerror: null, onblocked: null };
      queueMicrotask(() => { if (req.onsuccess) req.onsuccess(); });
      return req;
    },
  };

  return { doc, root, body, register, FakeEvent, fakeIndexedDB, fakeDB, idbData };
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
  };

  const ctx = vm.createContext({ commitOpenMention() {}, boardPopup: null, composerVoiceInput: false, voiceInputDismissed: false, recomputeVoiceInput() { ctx.voiceInput = !ctx.voiceInputDismissed && !!ctx.composerVoiceInput; },
    window: windowObj,
    composerComputerUseIntercept: () => false,
    document: doc,
    doc,
    root,
    $: id => doc.getElementById(id),
    q: (sel, p) => (p || doc).querySelectorAll(sel),
    rid: 'sess-1',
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
    closeRequests: [],
    wpicks: [],
    wconsoles: [],
    voiceInput: false,
    chips: {},
    chipOrder: [],
    boardOwn: {},
    boardIncarnation: '2026-01-01T00:00:00Z',
    openState: {},
    railStore,
    draftCancelReceipts: [],
    cancelRestoreBooted: true,
    assetsSkewed: false,
    Event: FakeEvent,
    Blob,
    TextEncoder,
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
    cexecSend() { return false; },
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
    post(url, body, cb) {
      posts.push({ url, body });
      if (opts.onPost) { opts.onPost(url, body, cb); return; }
      const id = '20261201T000000.000000001Z-abcdef01';
      const tfCount = (body.textFiles ? body.textFiles.length : 0) + (body.textFileRefs ? body.textFileRefs.length : 0);
      cb(true, { ok: true, id, textFiles: tfCount });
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

  // Load rail.js + capsules.js + popover + images + textrefs + textfiles + delivery + restore + drafts.
  vm.runInContext(readAssetFile('wsdashboard', 'assets/rail.js'), ctx);
  ctx.WsRail = windowObj.WsRail;
  vm.runInContext(readAssetFile('wsdashboard', 'assets/capsules.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-icapsule-pop.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-images.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-textrefs.js'), ctx);
  ctx.window.WsTextFile = textFile;
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-composer-textfiles.js'), ctx);
  vm.runInContext(readAssetFile('wsdashboard', 'assets/dashboard-animation.js'), ctx);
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

test('4 KiB split at multibyte UTF-8 boundary and Ctrl+Shift+V raw paste stays inline', () => {
  const f = buildFullFixture();
  // 1365 * "가" (3 bytes each) = 4095 bytes + "a" = 4096 bytes (exact 4 KiB -> inline textRef).
  const atThreshold = '가'.repeat(1365) + 'a';
  assert.equal(new TextEncoder().encode(atThreshold).length, 4096);
  const ev1 = f.pastePlain(atThreshold, false);
  assert.equal(ev1.defaultPrevented, true);
  assert.equal(f.ctx.textRefs.length, 1);
  assert.equal(f.ctx.textFiles.length, 0);

  // +1 byte -> 4097 bytes -> file-backed textFiles Blob, no name.
  const overThreshold = '가'.repeat(1365) + 'ab';
  assert.equal(new TextEncoder().encode(overThreshold).length, 4097);
  const ev2 = f.pastePlain(overThreshold, false);
  assert.equal(ev2.defaultPrevented, true);
  assert.equal(f.ctx.textFiles.length, 1);
  assert.equal(f.ctx.textFiles[0].n, 2);
  assert.equal(f.ctx.textFiles[0].name, '');
  assert.equal(f.ctx.textFiles[0].bytes, 4097);
  assert.ok(f.ctext.value.includes('[Text #1]') && f.ctext.value.includes('[Text #2]'));

  // Ctrl+Shift+V raw paste bypasses collapse even when >4 KiB.
  const ev3 = f.pastePlain(overThreshold, true);
  assert.equal(ev3.defaultPrevented, false);
  assert.equal(f.ctx.textFiles.length, 1);
});

test('file drop and attach-button pick route image, small text (inline), large text, and refuse >10 MiB, non-UTF-8, and 9th attachment', async () => {
  const f = buildFullFixture();
  const imgFile = f.makeFile('pic.png', 'image/png', new Uint8Array([137, 80, 78, 71]));
  const smallTxtBody = '가'.repeat(1365) + 'a';
  const smallTxt = f.makeFile('short.txt', 'text/plain', smallTxtBody); // exact 4096 UTF-8 bytes -> inline textRef!
  const overThresholdTxt = f.makeFile('over-threshold.txt', 'text/plain', '가'.repeat(1365) + 'ab'); // 4097 UTF-8 bytes -> file-backed textfile!
  const largeBody = 'line one\r\nline two\r\n' + 'x'.repeat(70 * 1024) + '\n';
  const largeTxt = f.makeFile('dir/sub/server.log', 'text/plain', largeBody);

  // Clicking #cattach triggers hidden #cfile click; #cfile change routes through addFiles.
  f.cattach.click();
  assert.equal(f.cfile._clicked, 1);
  f.cfile.files = [imgFile, smallTxt, overThresholdTxt, largeTxt];
  f.cfile.dispatchEvent(new f.env.FakeEvent('change', { bubbles: true }));
  await f.flush();

  assert.equal(f.ctx.imgs.length, 1);
  assert.equal(f.ctx.textRefs.length, 1);
  assert.equal(f.ctx.textRefs[0].body, smallTxtBody);
  assert.equal(f.ctx.textFiles.length, 2);
  assert.ok(f.ctx.textFiles.some(file => file.name === 'over-threshold.txt' && file.bytes === 4097));
  const largeFile = f.ctx.textFiles.find(file => file.name === 'server.log');
  assert.ok(largeFile);
  assert.equal(largeFile.lines, 3); // matches daemon rule (CRLF counts once, trailing \n not +1)

  // Tile shows label, size, and line count visibly.
  const chip = f.cimgs.querySelector('[data-textfile-n="3"]');
  assert.ok(chip);
  assert.ok(chip.textContent.includes('server.log'));
  assert.ok(chip.textContent.includes('3 lines'));

  // Non-UTF-8 binary file refused.
  const badUtf8 = f.makeFile('bin.dat', 'application/octet-stream', new Uint8Array([0xff, 0xfe, 0x80]));
  await f.ctx.addFiles([badUtf8], f.ctext);
  assert.ok(f.warnings.some(w => w.includes('UTF-8')));

  // >10 MiB refused without reading into state.
  const huge = { name: 'huge.log', type: 'text/plain', size: 10 * 1024 * 1024 + 1 };
  await f.ctx.addFiles([huge], f.ctext);
  assert.ok(f.warnings.some(w => w.includes('10 MiB')));

  // Shared cap of 8: currently 1 image + 2 textFiles = 3; add 5 more large text files -> 8 total.
  const bigChunk = 'a'.repeat(65 * 1024);
  for (let i = 0; i < 5; i++) {
    await f.ctx.addFiles([f.makeFile(`f${i}.txt`, 'text/plain', bigChunk)], f.ctext);
  }
  assert.equal(f.ctx.imgs.length + f.ctx.textFiles.length, 8);

  // 9th attachment (both textFile and image) refused with inline warning.
  const beforeWarn = f.warnings.length;
  await f.ctx.addFiles([f.makeFile('ninth.txt', 'text/plain', bigChunk)], f.ctext);
  assert.equal(f.ctx.imgs.length + f.ctx.textFiles.length, 8);
  assert.ok(f.warnings.length > beforeWarn);

  const beforeImgWarn = f.warnings.length;
  f.ctx.addFiles([imgFile], f.ctext);
  assert.equal(f.ctx.imgs.length + f.ctx.textFiles.length, 8);
  assert.ok(f.warnings.length > beforeImgWarn);
});

test('pending-tile line count matches daemon rule', () => {
  const f = buildFullFixture();
  assert.equal(f.ctx.countTextFileLines(''), 0);
  assert.equal(f.ctx.countTextFileLines('a'), 1);
  assert.equal(f.ctx.countTextFileLines('a\n'), 1);
  assert.equal(f.ctx.countTextFileLines('a\nb'), 2);
  assert.equal(f.ctx.countTextFileLines('a\r\nb\r\n'), 2);
  assert.equal(f.ctx.countTextFileLines('a\r\nb'), 2);
});

test('(1966)=a send-cap promotion promotes largest inline paste first, respects 4096 reserve and 8-slot limit', async () => {
  // 1. Two inline candidates: larger (#2) promoted to file-backed, smaller (#1) stays inline.
  const f1 = buildFullFixture();
  const p1 = 'a'.repeat(2048);
  const p2 = 'b'.repeat(2049);
  f1.pastePlain(p1, false);
  f1.pastePlain(p2, false);
  // Widen the candidates after the paste gate so this test stays focused on
  // send-cap promotion rather than the >4 KiB paste rule.
  f1.ctx.textRefs[0].body = 'a'.repeat(40 * 1024);
  f1.ctx.textRefs[1].body = 'b'.repeat(41 * 1024);
  assert.equal(f1.ctx.textRefs.length, 2);
  assert.equal(f1.ctx.textFiles.length, 0);
  f1.ctx.sendMessage();
  await f1.flush();
  assert.equal(f1.posts.length, 1);
  const sent = f1.posts[0].body;
  assert.equal(sent.textFiles.length, 1);
  assert.equal(sent.textFiles[0].n, 2);
  assert.ok(sent.text.includes('<textref id="#1"'));
  assert.ok(!sent.text.includes('<textref id="#2"'));

  // 2. Near-cap prose + file-backed attachment refused with draft kept.
  const f2 = buildFullFixture();
  f2.pastePlain('c'.repeat(70 * 1024), false);
  f2.ctext.value = 'p'.repeat(64 * 1024 - 4096 + 10) + ' [Text #1]';
  f2.ctx.sendMessage();
  await f2.flush();
  assert.equal(f2.posts.length, 0);
  assert.equal(f2.ctx.textFiles.length, 1);
  assert.ok(f2.warnings.length > 0);

  // 3. Prose alone over 64 KiB refused with draft kept.
  const f3 = buildFullFixture();
  f3.ctext.value = 'z'.repeat(64 * 1024 + 5);
  f3.ctx.sendMessage();
  await f3.flush();
  assert.equal(f3.posts.length, 0);
  assert.equal(f3.ctext.value.length, 64 * 1024 + 5);

  // 4. Promotion needing more than free slots of 8 refused before posting.
  const f4 = buildFullFixture();
  for (let i = 0; i < 8; i++) {
    f4.ctx.imgs.push({ n: i + 1, name: `i${i}.png`, ref: `0123456789abcdef-${i + 1}.png`, url: `/a/${i}` });
  }
  f4.pastePlain(p1, false);
  f4.pastePlain(p2, false);
  f4.ctx.textRefs[0].body = 'a'.repeat(40 * 1024);
  f4.ctx.textRefs[1].body = 'b'.repeat(41 * 1024);
  f4.ctx.sendMessage();
  await f4.flush();
  assert.equal(f4.posts.length, 0, 'must refuse before posting when promotion exceeds 8 slots');
  assert.equal(f4.ctx.textRefs.length, 2, 'draft kept on slot refusal');
});

test('draft round-trip stores blob in IndexedDB, metadata-only in localStorage, reports missing blob, and persists outbox', async () => {
  const f = buildFullFixture();
  await f.ctx.startDraftRecovery();
  await f.flush();

  const body = 'hello\n' + 'x'.repeat(70 * 1024);
  await f.ctx.addFiles([f.makeFile('notes.md', 'text/plain', body)], f.ctext);
  await f.ctx.saveDraft();
  await f.flush();

  // localStorage projection has metadata only (no body/blob).
  const rawLegacy = f.localMem.get('ws.dashboard.draft.sess-1');
  assert.ok(rawLegacy);
  assert.ok(!rawLegacy.includes('x'.repeat(1000)), 'localStorage must not contain large body');
  const parsedLegacy = JSON.parse(rawLegacy);
  assert.equal(parsedLegacy.textFiles.length, 1);
  assert.equal(parsedLegacy.textFiles[0].name, 'notes.md');
  assert.equal(parsedLegacy.textFiles[0].bytes, body.length);
  assert.equal(f.ctx.WsRail.emptyDraft({ textFiles: parsedLegacy.textFiles }), false);

  // IndexedDB holds the Blob.
  const idbRec = f.env.idbData.get('sess-1');
  assert.ok(idbRec && idbRec.active && idbRec.active.textFiles.length === 1);
  assert.ok(idbRec.active.textFiles[0].blob);

  // Round-trip restore recovers Blob + metadata + txtSeq.
  f.ctx.textFiles = [];
  f.ctext.value = '';
  f.ctx.txtSeq = 0;
  f.ctx.restoreDraft(parsedLegacy, [], null, idbRec.active.textFiles);
  assert.equal(f.ctx.textFiles.length, 1);
  assert.equal(f.ctx.textFiles[0].name, 'notes.md');
  assert.ok(f.ctx.textFiles[0].blob);
  assert.ok(f.ctext.value.includes('[Text #1]'));

  // Missing-blob restore strips lost marker and reports warning like lost images.
  f.ctx.textFiles = [];
  f.ctext.value = '';
  const warnBefore = f.warnings.length;
  f.ctx.restoreDraft(parsedLegacy, [], null, []);
  assert.equal(f.ctx.textFiles.length, 0);
  assert.ok(!f.ctext.value.includes('[Text #1]'));
  assert.ok(f.warnings.length > warnBefore);

  // Outbox persistence strips base64 from body and restores paused delivery with Blob.
  f.ctx.restoreDraft(parsedLegacy, [], null, idbRec.active.textFiles);
  f.ctx.outbox.push({
    recoveryID: 'del-1',
    recoveryState: 'queued',
    body: { text: '[Text #1]', textFiles: [{ n: 1, data: 'SHOULD_BE_STRIPPED' }] },
    pics: [],
    tfiles: f.ctx.textFiles.slice(),
    back: { text: '[Text #1]' },
    own: [],
    acked: false,
    paused: true,
    row: f.doc.createElement('div'),
  });
  await f.ctx.saveDraft();
  await f.flush();
  const savedDel = f.env.idbData.get('sess-1').deliveries['del-1'];
  assert.equal(savedDel.body.textFiles, undefined, 'base64 textFiles stripped from persisted outbox body');
  assert.equal(savedDel.tfiles.length, 1);
  assert.ok(savedDel.tfiles[0].blob);

  f.ctx.outbox = [];
  f.ctx.restoreDeliveries([savedDel]);
  assert.equal(f.ctx.outbox.length, 1);
  assert.equal(f.ctx.outbox[0].tfiles.length, 1);
  assert.ok(f.ctx.outbox[0].tfiles[0].blob);
});

test('cancel round-trip restores <textfile> to ref tile and re-sends via textFileRefs', async () => {
  const f = buildFullFixture();
  const tag = '<textfile id="#1" bytes="90000" lines="420" preview="4" name="trace.log" path="/sess/attachments/0123456789abcdef-1.txt">head</textfile>';
  f.ctx.restoreHeld([{ text: 'Look at [Text #1]\n\n' + tag }]);
  assert.equal(f.ctx.textFiles.length, 1);
  assert.equal(f.ctx.textFiles[0].ref, '0123456789abcdef-1.txt');
  assert.equal(f.ctx.textFiles[0].name, 'trace.log');
  assert.equal(f.ctx.textFiles[0].bytes, 90000);
  assert.equal(f.ctx.textFiles[0].lines, 420);
  assert.equal(f.ctext.value, 'Look at [Text #1]');

  // Re-sending uses textFileRefs without uploading base64 textFiles.
  f.ctx.sendMessage();
  await f.flush();
  assert.equal(f.posts.length, 1);
  assert.equal(f.posts[0].body.textFiles, undefined);
  assert.deepEqual(JSON.parse(JSON.stringify(f.posts[0].body.textFileRefs)), [{ ref: '0123456789abcdef-1.txt', n: 1, name: 'trace.log' }]);

  // Path containing '&' (e.g. D:\R&D\...) matches Go grammar across cancel restore,
  // re-send, and capsules.js skipTextfile opacity; invalid name attrs stay literal.
  const fAmp = buildFullFixture();
  const ampPreview = 'line1 <mailbox id="id:inside"/>';
  const ampPath = 'D:\\R&D\\worktree\\inbox\\attachments\\0123456789abcdef-2.txt';
  const ampTag = `<textfile id="#2" bytes="90000" lines="50" preview="${Buffer.byteLength(ampPreview, 'utf8')}" name="r_and_d.log" path="${ampPath}">${ampPreview}</textfile>`;
  const badNameTag = '<textfile id="#3" bytes="10" lines="1" preview="2" name="a/b.log" path="/sess/attachments/0123456789abcdef-3.txt">hi</textfile>';
  fAmp.ctx.restoreHeld([{ text: 'Check [Text #2] ' + badNameTag + '\n\n' + ampTag }]);
  assert.equal(fAmp.ctx.textFiles.length, 1);
  assert.equal(fAmp.ctx.textFiles[0].n, 1);
  assert.equal(fAmp.ctx.textFiles[0].ref, '0123456789abcdef-2.txt');
  assert.equal(fAmp.ctx.textFiles[0].name, 'r_and_d.log');
  assert.equal(fAmp.ctext.value, 'Check [Text #1] ' + badNameTag);
  // Also verify capsules.js skipTextfile skips the &-path tag so inner <mailbox> stays opaque.
  const caps = fAmp.ctx.WsCapsules || (fAmp.ctx.window && fAmp.ctx.window.WsCapsules);
  assert.equal(typeof caps.scanMailboxTags, 'function');
  {
    let calls = 0;
    fAmp.ctx.window.WsTextFile = {...textFile, skipTextFile(...args) { calls++; return textFile.skipTextFile(...args); }};
    assert.equal(caps.scanMailboxTags('pre ' + ampTag + ' <mailbox id="id:outer"/>').length, 1);
    assert.equal(calls, 1);
  }
});

test('skew guard refuses send when assetsSkewed and missing-echo cancels just-held entry and restores draft', async () => {
  // 1. assetsSkewed refuses file-backed send before posting, keeping draft.
  const f1 = buildFullFixture();
  f1.pastePlain('x'.repeat(70 * 1024), false);
  f1.ctx.assetsSkewed = true;
  f1.ctx.sendMessage();
  await f1.flush();
  assert.equal(f1.posts.length, 0);
  assert.equal(f1.ctx.textFiles.length, 1);
  assert.ok(f1.warnings.some(w => w.includes('reload')));

  // 2. Older daemon returns 200 without textFiles echo -> cancels just-held id and restores draft.
  const f2 = buildFullFixture({
    onPost(url, body, cb) {
      if (url === 'message') {
        cb(true, { ok: true, id: '20261201T000000.000000002Z-12345678' }); // no textFiles!
      } else if (url.endsWith('/cancel') || url === 'cancel') {
        cb(true, { ok: true, text: '[Text #1]' });
      }
    },
  });
  f2.pastePlain('y'.repeat(70 * 1024), false);
  f2.ctx.sendMessage();
  await f2.flush();
  assert.equal(f2.posts.length, 2);
  assert.equal(f2.posts[0].url, 'message');
  assert.ok(f2.posts[1].url.endsWith('/cancel'));
  assert.equal(f2.posts[1].body.id, '20261201T000000.000000002Z-12345678');
  assert.equal(f2.ctx.textFiles.length, 1, 'restored draft preserves file-backed blob');
  assert.ok(f2.ctx.textFiles[0].blob);
  assert.ok(f2.warnings.some(w => w.includes('cancelled')));
});

test('lazy preview issues zero fetch on render, one Range fetch on click, pending Blob preview uses zero fetch, and 64 KiB mid-char slice has no U+FFFD', async () => {
  // Build a 64 KiB + 10 bytes buffer where byte 65536 splits a 3-byte Hangul character '가' (EA B0 80).
  const prefix = new Uint8Array(65535);
  prefix.fill(97); // 'a'
  const hangul = new TextEncoder().encode('가나'); // 6 bytes; byte 65535 is 0xEA (1st byte of '가')!
  const fullBytes = new Uint8Array(prefix.length + hangul.length);
  fullBytes.set(prefix, 0);
  fullBytes.set(hangul, prefix.length);

  const f = buildFullFixture({
    onFetch(_url, _init) {
      // Simulate daemon honoring Range: bytes=0-65535 (ends on byte 0xEA of '가').
      return Promise.resolve({
        ok: true,
        status: 206,
        arrayBuffer: () => Promise.resolve(fullBytes.slice(0, 65536).buffer),
      });
    },
  });

  // 1. Pending composer tile previews from Blob.slice(0, 65536) with ZERO network calls and NO U+FFFD.
  const pendingFile = f.makeFile('hangul.txt', 'text/plain', fullBytes);
  await f.ctx.addFiles([pendingFile], f.ctext);
  assert.equal(f.fetchCalls.length, 0, 'rendering pending tile must not fetch');
  const pendingChip = f.cimgs.querySelector('[data-textfile-n="1"]');
  f.ctx.icapsuleOpen(pendingChip, true);
  await f.flush();
  assert.equal(f.fetchCalls.length, 0, 'clicking pending Blob tile must not hit network');
  const popPre1 = f.doc.getElementById('icapsule-pop').querySelector('[data-textfile-body]');
  assert.equal(popPre1.textContent.length, 65535);
  assert.ok(!popPre1.textContent.includes('\uFFFD'), 'mid-char 64 KiB slice must not contain U+FFFD');

  // 2. Sent tile (outboxBubble) renders with zero fetch, then click issues exactly ONE Range fetch.
  const tag = '<textfile id="#1" bytes="65541" lines="1" preview="3" name="hangul.txt" path="/sess/attachments/0123456789abcdef-1.txt">aaa</textfile>';
  const bub = f.ctx.outboxBubble({
    id: '20261201T000000.000000003Z-deadbeef',
    pics: [],
    tfiles: [],
    back: { text: 'See [Text #1]\n\n' + tag },
  });
  f.env.body.appendChild(bub);
  assert.equal(f.fetchCalls.length, 0, 'rendering sent tile must issue zero fetch calls');
  const sentThumb = bub.querySelector('[data-textfile-src]');
  assert.ok(sentThumb);
  f.ctx.icapsuleOpen(sentThumb, true);
  await f.flush();
  assert.equal(f.fetchCalls.length, 1, 'clicking sent tile must issue exactly one Range fetch');
  assert.equal(f.fetchCalls[0].init.headers.Range, 'bytes=0-65535');
  const pop = f.doc.getElementById('icapsule-pop');
  const popPre2 = pop.querySelector('[data-textfile-body]');
  const popNote = pop.querySelector('[data-textfile-note]');
  const popRaw = pop.querySelector('.icapsule-pop-tf-raw');
  assert.equal(popPre2.textContent.length, 65535);
  assert.ok(!popPre2.textContent.includes('\uFFFD'));
  assert.ok(popNote.textContent.includes('Showing'));
  assert.equal(popRaw.target, '_blank');
  assert.equal(popRaw.rel, 'noopener noreferrer');
});

test('new textfile CSS rules add zero :has() selectors', () => {
  const inputCss = readAssetFile('wsdashboard', 'assets/dashboard-composer-input.css');
  const traceCss = readAssetFile('wsdashboard', 'assets/dashboard-conv-trace.css');
  assert.deepEqual(inputCss.split('\n').filter(line => line.includes(':has(')), ['.cchips .achip[data-wb-nav]:has(.unchip:hover) { background: color-mix(in srgb, var(--wb-primary) 14%, var(--wb-card)); }'], 'attachment styling adds no relational selectors beyond the existing navigation chip');
  const newTraceLines = traceCss.split('\n').filter(l => /icapsule-pop-tf|txtfile/.test(l));
  assert.ok(newTraceLines.length > 0);
  newTraceLines.forEach(l => assert.ok(!l.includes(':has('), 'new textfile CSS line must not use :has(): ' + l));
});

test('two renderers preserve foreign text and image blobs, tombstones and numbering', async () => {
  for (const mixed of [false, true]) {
    const a = buildFullFixture(), b = buildFullFixture();
    b.ctx.draftDB = a.ctx.draftDB;
    a.pastePlain('a'.repeat(70 * 1024), false);
    await a.ctx.saveDraft();
    if (mixed) {
      b.ctx.imgs.push({n: 1, name: 'image.png', blob: new Blob(['image']), ref: '', url: 'blob:test'});
      b.ctext.value = '[Image #1]';
    } else b.pastePlain('b'.repeat(71 * 1024), false);
    await b.ctx.saveDraft();
    const row = await a.ctx.draftTransaction(false);
    assert.equal(row.active.textFiles.length, mixed ? 1 : 2);
    assert.equal(row.active.images.length, mixed ? 1 : 0);
    assert.equal(await row.active.textFiles[0].blob.text(), mixed ? 'a'.repeat(70 * 1024) : 'b'.repeat(71 * 1024));
    const restored = buildFullFixture();
    const active = row.active;
    restored.ctx.restoreDraft(active.draft, active.images, new Set(active.mine), active.textFiles, new Set(active.textMine));
    assert.equal(restored.ctx.textFiles.length, mixed ? 1 : 2);
    assert.equal(new Set(restored.ctx.textFiles.map(f => f.n)).size, restored.ctx.textFiles.length);
    assert.equal(await restored.ctx.textFiles[0].blob.text(), mixed ? 'a'.repeat(70 * 1024) : 'b'.repeat(71 * 1024));
    if (!mixed) {
      a.ctx.unattachTextFile(1);
      await a.ctx.saveDraft();
      const removed = await a.ctx.draftTransaction(false);
      assert.equal(removed.active.textFiles.length, 1);
      assert.equal(await removed.active.textFiles[0].blob.text(), 'b'.repeat(71 * 1024));
    }
  }
});

for (const failure of ['409', 'network']) {
  test('skew cancellation ' + failure + ' retains uncertainty and pauses concurrent sends', async () => {
    let cancel;
    const f = buildFullFixture({onPost(url, body, cb) {
      if (url === 'message') cb(true, {id: '20261201T000000.000000002Z-12345678'});
      else cancel = cb;
    }});
    f.pastePlain('x'.repeat(70 * 1024), false);
    f.ctx.sendMessage();
    await f.flush();
    const entry = f.ctx.outbox[0];
    assert.equal(entry.paused, true);
    assert.equal(entry.id, '20261201T000000.000000002Z-12345678');
    f.ctext.value = 'new message';
    f.ctx.sendMessage();
    await f.flush();
    assert.equal(f.posts.filter(p => p.url === 'message').length, 2);
    assert.equal(f.ctx.outbox.filter(m => m === entry).length, 1);
    cancel(false, failure);
    await f.flush();
    const row = await f.ctx.draftTransaction(false);
    assert.equal(row.deliveries[entry.recoveryID].entryID, entry.id);
    assert.equal(entry.recoveryState, 'unknown');
    assert.equal(entry.paused, true);
    assert.equal(f.ctx.textFiles.length, 0);
    assert.ok(f.ctx.outbox.includes(entry));
    let writes = 0;
    const db = f.ctx.draftDB, transaction = db.transaction.bind(db);
    db.transaction = (store, mode) => { if (mode === 'readwrite') writes++; return transaction(store, mode); };
    await f.ctx.saveDraft();
    await f.ctx.saveDraft();
    assert.equal(writes, 0, 'unchanged unknown delivery does not rewrite recovery');
    entry.id += '-changed';
    await f.ctx.saveDraft();
    assert.equal(writes, 1, 'entryID-only change persists');
    await f.ctx.saveDraft();
    assert.equal(writes, 1);
  });
}

test('shared attachment overflow preserves saved bytes and reports the other draft unsaved', async () => {
  const a = buildFullFixture(), b = buildFullFixture();
  b.ctx.draftDB = a.ctx.draftDB;
  a.pastePlain('saved'.repeat(15000), false);
  await a.ctx.saveDraft();
  for (let n = 1; n <= 8; n++) {
    b.ctx.imgs.push({n, name: 'image.png', blob: new Blob(['image' + n]), ref: '', url: 'blob:' + n});
  }
  assert.equal(await b.ctx.saveDraft(), false);
  assert.equal(b.ctx.imgs.length, 8);
  const row = await a.ctx.draftTransaction(false);
  assert.equal(row.active.textFiles.length, 1);
  assert.equal(await row.active.textFiles[0].blob.text(), 'saved'.repeat(15000));
});

test('failed skew cancellation reveals recovery actions and pumps a queued message', async () => {
  let reply;
  const f = buildFullFixture({onPost(url, body, cb) {
    if (url !== 'message') return cb(false, '409');
    if (!reply) reply = cb;
    else cb(true, {id: '20261201T000000.000000003Z-12345678'});
  }});
  f.pastePlain('x'.repeat(70000), false);
  f.ctx.sendMessage();
  await f.flush();
  const entry = f.ctx.outbox[0];
  f.ctext.value = 'queued behind';
  f.ctx.sendMessage();
  await f.flush();
  assert.equal(f.posts.length, 1);
  reply(true, {id: '20261201T000000.000000002Z-12345678'});
  await f.flush();
  assert.equal(f.posts.filter(p => p.url === 'message').length, 2);
  assert.equal(entry.row.parentNode, null);
  assert.equal(f.ctx.recoveredRows.hidden, false);
  assert.equal(f.ctx.recoveredRows.querySelectorAll('button').length, 2);
});
