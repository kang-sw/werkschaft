// Voice-input provenance badge (ticket 261204 Phase 1, frontend leaf):
// composer #cchips badge lifecycle, draft/send/held-restore/session-reset
// state, the optimistic held bubble, and the shipped CSS/size invariants.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { heldFilesSource } = require('./testdata/composer-files-harness.cjs');
const { readAssetSource } = require('./testdata/asset-source.cjs');

const assetsDir = path.join(__dirname, 'assets');
const read = name => fs.readFileSync(path.join(assetsDir, name), 'utf8');
const voicePttJS = readAssetSource('wsdashboard', 'dashboard-voice-ptt.js');
const voiceJS = readAssetSource('wsdashboard', 'dashboard-voice.js');
const composerJS = read('dashboard-composer.js');

// extract returns one two-space-indented top-level function of a fragment.
function extract(file, name) {
  const m = readAssetSource('wsdashboard', file).match(new RegExp('\\n  function ' + name + '\\([^]*?\\n  \\}\\n'));
  assert.ok(m, file + ': ' + name);
  return m[0];
}

class FakeElement {
  constructor(tag, id, cls) {
    this.nodeType = 1;
    this.tagName = String(tag || 'div').toUpperCase();
    this.nodeName = this.tagName;
    this.id = id || '';
    this.className = cls || '';
    this.attrs = new Map();
    this.listeners = new Map();
    this.children = [];
    this.parentNode = null;
    this.style = {};
    this.hidden = false;
    this.disabled = false;
    this.title = '';
    this.type = '';
    this._text = '';
    this.value = '';
    this.selectionStart = 0;
    this.selectionEnd = 0;
    this.rect = { left: 100, top: 10, width: 400, height: 60 };
  }
  get childNodes() { return this.children; }
  get firstChild() { return this.children[0] || null; }
  get previousSibling() { const a = this.parentNode && this.parentNode.children; return a ? a[a.indexOf(this) - 1] || null : null; }
  get nextSibling() { const a = this.parentNode && this.parentNode.children; return a ? a[a.indexOf(this) + 1] || null : null; }
  get nextElementSibling() { let n = this.nextSibling; while (n && n.nodeType !== 1) n = n.nextSibling; return n; }
  get classList() {
    return {
      add: c => { const s = new Set(this.className.split(/\s+/).filter(Boolean)); s.add(c); this.className = [...s].join(' '); },
      contains: c => this.className.split(/\s+/).includes(c)
    };
  }
  get textContent() { return this._text + this.children.map(c => c.textContent).join(''); }
  set textContent(v) { this._text = String(v == null ? '' : v); this.children = []; }
  setAttribute(k, v) { this.attrs.set(k, String(v)); if (k === 'class') this.className = String(v); }
  getAttribute(k) { return k === 'class' ? this.className : this.attrs.has(k) ? this.attrs.get(k) : null; }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { this.attrs.delete(k); }
  appendChild(child) { if (child.parentNode) child.parentNode.removeChild(child); child.parentNode = this; this.children.push(child); return child; }
  insertBefore(child, ref) {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    const idx = ref ? this.children.indexOf(ref) : -1;
    if (idx >= 0) this.children.splice(idx, 0, child); else this.children.push(child);
    return child;
  }
  insertAdjacentElement(_pos, node) {
    if (this.parentNode) {
      const a = this.parentNode.children;
      if (node.parentNode) node.parentNode.removeChild(node);
      node.parentNode = this.parentNode;
      a.splice(a.indexOf(this) + 1, 0, node);
    }
    return node;
  }
  removeChild(child) {
    const idx = this.children.indexOf(child);
    if (idx >= 0) this.children.splice(idx, 1);
    child.parentNode = null;
    return child;
  }
  remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  contains(node) { return node === this || this.children.some(c => c.contains && c.contains(node)); }
  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(fn);
  }
  removeEventListener(type, fn) {
    const arr = this.listeners.get(type) || [];
    const idx = arr.indexOf(fn);
    if (idx >= 0) arr.splice(idx, 1);
  }
  dispatchEvent(ev) {
    for (const fn of (this.listeners.get(typeof ev === 'string' ? ev : ev.type) || []).slice()) fn(ev);
    return true;
  }
  click() { this.dispatchEvent({ type: 'click', preventDefault() {} }); }
  focus() { this.focused = true; if (this._doc) this._doc.activeElement = this; }
  getBoundingClientRect() { return this.rect; }
  setRangeText(replacement, start, end, selectMode) {
    const a = typeof start === 'number' ? start : this.selectionStart;
    const b = typeof end === 'number' ? end : this.selectionEnd;
    this.value = this.value.slice(0, a) + replacement + this.value.slice(b);
    if (selectMode === 'end') this.selectionStart = this.selectionEnd = a + replacement.length;
  }
  setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; }
  matches(sel) {
    if (sel.startsWith('.')) return this.className.split(/\s+/).includes(sel.slice(1));
    const eq = sel.match(/^\[([^=\]]+)="([^"]*)"\]$/);
    if (eq) return this.getAttribute(eq[1]) === eq[2];
    const has = sel.match(/^\[([^=\]]+)\]$/);
    if (has) return this.hasAttribute(has[1]);
    return false;
  }
  querySelectorAll(sel) {
    const out = [];
    const walk = node => node.children.forEach(c => { if (c.matches && c.matches(sel)) out.push(c); if (c.children) walk(c); });
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  closest(sel) {
    for (let n = this; n; n = n.parentNode) if (n.matches && n.matches(sel)) return n;
    return null;
  }
}

class FakeEvent {
  constructor(type, init) { this.type = type; Object.assign(this, init || {}); }
}

const flush = () => new Promise(r => setImmediate(r));

// ---- voice side: attachComposer onFinal is the one place that marks the draft ----

function createVoiceEnv() {
  const root = new FakeElement('html');
  const composer = new FakeElement('div', 'composer', 'composer');
  const field = new FakeElement('div', '', 'cfield');
  const ctext = new FakeElement('textarea', 'ctext');
  const editor = new FakeElement('div', '', 'wsc-editor');
  editor.setAttribute('contenteditable', 'true');
  ctext.wsc = { editor, anchor(pos) { return { x: 140 + pos * 4, top: 18, bottom: 36 }; } };
  const cap = new FakeElement('div', 'cvox-cap', 'cvox-cap');
  cap.hidden = true;
  field.appendChild(ctext);
  field.appendChild(cap);
  const btn = new FakeElement('button', 'cvox', 'cvox');
  btn.hidden = true;
  const csend = new FakeElement('button', 'csend', 'csend');
  composer.appendChild(field);
  composer.appendChild(btn);
  composer.appendChild(csend);
  const byId = { composer, ctext, csend, cvox: btn, 'cvox-cap': cap };
  const listeners = new Map();
  const target = {
    addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener(t, fn) { const a = listeners.get(t) || []; const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); },
    dispatchEvent(ev) { for (const fn of (listeners.get(typeof ev === 'string' ? ev : ev.type) || []).slice()) fn(ev); }
  };
  const doc = Object.assign({
    hidden: false,
    documentElement: root,
    getElementById: () => null,
    createElement(tag) { return new FakeElement(tag); }
  }, target);
  const win = Object.assign({ document: doc, navigator: {}, wsT: k => k }, target);
  win.top = win;
  const ctx = vm.createContext({
    window: win, document: doc, navigator: win.navigator, Blob, Event: FakeEvent, TextDecoder, TextEncoder,
    AbortController, ArrayBuffer, DataView, Float32Array, Uint8Array, Promise, Error, Math, JSON, Object, String,
    Array, console, setTimeout, clearTimeout
  });
  vm.runInContext(voicePttJS, ctx);
  vm.runInContext(voiceJS, ctx);
  doc.getElementById = id => byId[id] || null;
  const marks = [];
  win.WsComposer = { setVoiceInput(on) { marks.push(on); } };
  return { win, doc, ctext, editor, cap, btn, marks };
}

function nativeBackend(env, text) {
  env.win.WsVoiceInput.registerBackend({
    id: 'native-test', label: 'Native', kind: 'native',
    available: () => true,
    onPartial() {},
    start: () => Promise.resolve(),
    stop: () => Promise.resolve({ text }),
    cancel() {}
  });
}

async function dictate(env, text, extra) {
  nativeBackend(env, text);
  const handle = env.win.WsVoiceInput.attachComposer(Object.assign({ document: env.doc, autoDiscover: false }, extra || {}));
  handle.controller.setCapabilities({ selected: 'native-test', backends: [] });
  env.btn.click();
  env.btn.click();
  await flush();
  return handle;
}

test('a committed composer transcription marks the draft as voice input; a blank one does not', async () => {
  const env = createVoiceEnv();
  const handle = await dictate(env, 'hello there');
  assert.equal(env.ctext.value, 'hello there');
  assert.deepEqual(env.marks, [true]);
  handle.destroy();

  const blank = createVoiceEnv();
  const h2 = await dictate(blank, '   ');
  assert.deepEqual(blank.marks, [], 'whitespace-only final text never attaches the badge');
  h2.destroy();
});

test('attachComposer onVoiceCommitted overrides the shared composer bridge', async () => {
  const env = createVoiceEnv();
  const seen = [];
  const handle = await dictate(env, 'routed', { onVoiceCommitted: t => seen.push(t) });
  assert.deepEqual(seen, ['routed']);
  assert.deepEqual(env.marks, [], 'custom hook replaces the WsComposer call');
  handle.destroy();
});

test('non-composer voice fields commit through the span controller and never mark the composer', () => {
  const env = createVoiceEnv();
  const span = env.win.WsVoicePTT.createSpanController({ document: env.doc, ctext: env.ctext, capsule: env.cap });
  span.captureCaret();
  span.commitFinal('field text');
  assert.equal(env.ctext.value, 'field text');
  assert.deepEqual(env.marks, []);
  for (const name of ['dashboard-voice-field.js', 'dashboard-voice-ptt.js']) {
    assert.doesNotMatch(readAssetSource('wsdashboard', name), /WsComposer|setVoiceInput/, name + ' stays composer-agnostic');
  }
});

// ---- composer side: real dashboard-composer.js state with extracted collaborators ----

function createComposerEnv(opts) {
  opts = opts || {};
  const cchips = new FakeElement('div', 'cchips', 'cchips');
  const ctext = opts.noText ? null : new FakeElement('textarea', 'ctext');
  const textNode = s => ({
    nodeType: 3, nodeValue: String(s), parentNode: null,
    get textContent() { return this.nodeValue; },
    set textContent(v) { this.nodeValue = String(v == null ? '' : v); },
    get previousSibling() { const a = this.parentNode && this.parentNode.children; return a ? a[a.indexOf(this) - 1] || null : null; },
    get nextSibling() { const a = this.parentNode && this.parentNode.children; return a ? a[a.indexOf(this) + 1] || null : null; },
    contains(n) { return n === this; },
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  });
  const docListeners = new Map();
  let currentRange = null;
  const selObj = {
    get rangeCount() { return currentRange ? 1 : 0; },
    get anchorNode() { return currentRange && currentRange.startContainer; },
    get focusNode() { return currentRange && currentRange.endContainer; },
    getRangeAt() { return currentRange; },
    removeAllRanges() { currentRange = null; },
    addRange(r) { currentRange = r; }
  };
  const body = new FakeElement('body');
  const doc = {
    activeElement: null,
    body,
    createElement(tag) { const el = new FakeElement(tag); el._doc = doc; return el; },
    createTextNode: textNode,
    createElementNS(_ns, tag) { const el = new FakeElement(tag); el.ns = _ns; el._doc = doc; return el; },
    createRange() { return { startContainer: null, startOffset: 0, endContainer: null, endOffset: 0, setStart(n, o) { this.startContainer = n; this.startOffset = o; }, setEnd(n, o) { this.endContainer = n; this.endOffset = o; }, collapse() {} }; },
    execCommand() { return false; },
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener(t, fn) { if (!docListeners.has(t)) docListeners.set(t, []); docListeners.get(t).push(fn); }
  };
  body._doc = doc;
  cchips._doc = doc;
  if (ctext) ctext._doc = doc;
  const drafts = [];
  const ctx = vm.createContext({
    console, Object, Array, String, JSON, Math, Date, Set, Map, RegExp, Number, Boolean, Error,
    doc, document: doc, Event: FakeEvent, KeyboardEvent: FakeEvent, MutationObserver: class { observe() {} },
    setTimeout, clearTimeout,
    $: id => (id === 'ctext' ? ctext : id === 'cchips' ? cchips : null),
    q: (sel, root) => (root ? root.querySelectorAll(sel) : []),
    wsT: (k, v) => (v === undefined ? k : k + ':' + v),
    boardQ: () => [],
    region: () => null,
    queueDraft: () => drafts.push(1),
    cimgs: null, binFiles: [], binSeq: 0,
    renderImgs() {},
    topicNotes: () => [], topicNoteEntries: () => [],
    syncWbUpdateItems: undefined
  });
  ctx.window = ctx;
  ctx.getSelection = () => selObj;
  if (ctext && opts.inline) {
    doc.body.appendChild(ctext);
    if (opts.realCapsules) {
      vm.runInContext(readAssetSource('wsdashboard', 'capsules.js'), ctx);
      ctx.WsCapsules.attach(ctext);
    } else {
      ctext.wsc = { insertCapsule() {}, ordered: () => [], upsert() {}, remove() {}, snapshot: () => [], restore() {} };
    }
  }
  vm.runInContext(composerJS, ctx);
  return { ctx, doc, docListeners, cchips, ctext, drafts };
}

function badgeChip(cchips) { return cchips.querySelector('.vox-input-chip'); }

test('setVoiceInput renders a removable red mic chip first in #cchips and saves the draft on change only', () => {
  const env = createComposerEnv();
  const { ctx, cchips } = env;
  ctx.bmentions.push({ topic: 'design', text: 'quoted' });
  ctx.renderChips();
  assert.equal(badgeChip(cchips), null);
  assert.equal(ctx.getVoiceInput(), false);

  ctx.setVoiceInput(true);
  assert.equal(ctx.getVoiceInput(), true);
  assert.equal(env.drafts.length, 1);
  const chip = cchips.children[0];
  assert.equal(chip.className, 'vox-input-chip', 'badge chip leads the strip');
  assert.equal(chip.getAttribute('data-voice-input-chip'), '1');
  const badge = chip.children[0];
  assert.equal(badge.className, 'vox-badge');
  assert.equal(badge.getAttribute('role'), 'img');
  assert.equal(badge.getAttribute('aria-label'), 'js.voice.input.badge');
  assert.equal(badge.getAttribute('title'), 'js.voice.input.badge');
  const svg = badge.children[0];
  assert.equal(svg.ns, 'http://www.w3.org/2000/svg');
  assert.equal(svg.getAttribute('class'), 'i');
  assert.equal(svg.getAttribute('aria-hidden'), 'true');
  assert.equal(svg.children[0].getAttribute('href'), '#i-mic');
  const x = chip.children[1];
  assert.equal(x.className, 'vox-input-remove');
  assert.equal(x.type, 'button');
  assert.equal(x.getAttribute('data-unvoice-input'), '1');
  assert.equal(x.getAttribute('aria-label'), 'js.voice.input.remove');
  assert.equal(x.title, 'js.voice.input.remove');
  assert.equal(x.textContent, '×');
  assert.ok(cchips.children.length > 1 && cchips.children[1].className.includes('mchip'), 'other chips follow the badge');

  ctx.setVoiceInput(true);
  assert.equal(env.drafts.length, 1, 'no-op set does not re-save');
  assert.equal(ctx.window.WsComposer.setVoiceInput, ctx.setVoiceInput, 'bridged for dashboard-voice.js');
  assert.equal(ctx.window.WsComposer.getVoiceInput, ctx.getVoiceInput);
});

test('with inline editor, the badge pins at index 0 in .wsc-editor and #cchips stays empty', () => {
  const env = createComposerEnv({ inline: true, realCapsules: true });
  const { ctx, cchips, ctext } = env;
  const editor = ctext.wsc.editor;
  assert.ok(ctx.inlineEditor());
  assert.equal(ctx.updateNoteChips(), true, 'inline editor without badge keeps the strip');

  ctx.setVoiceInput(true);
  assert.equal(badgeChip(cchips), null, '#cchips stays empty when inline editor pins the badge');
  const pin = editor.children[0];
  assert.ok(pin, 'pinned badge sits inside .wsc-editor at index 0');
  assert.equal(pin.className, 'vox-input-chip wsc-voice-pin');
  assert.equal(pin.getAttribute('contenteditable'), 'false');
  assert.equal(pin.getAttribute('data-wsc-pin'), 'voice');
  assert.equal(editor.getAttribute('data-empty'), '1', 'empty inline editor keeps placeholder hook with badge');
  assert.equal(ctx.updateNoteChips(), true);

  // Typing or inserting text at offset 0 keeps the badge pinned at child index 0.
  ctext.setRangeText('hello', 0, 0, 'end');
  assert.equal(editor.childNodes[0], pin, 'pin remains strictly at child 0');
  assert.equal(ctext.value, 'hello');
  assert.equal(ctext.wsc.readDom().text, 'hello', 'readDom excludes pinned badge');
  assert.equal(editor.getAttribute('data-empty'), null);

  // Backspace at offset 0 removes only the voice pin cleanly, keeping following text.
  ctext.focus();
  ctext.setSelectionRange(0, 0);
  editor.dispatchEvent(new FakeEvent('keydown', { key: 'Backspace', preventDefault() { this.defaultPrevented = true; }, stopPropagation() {} }));
  assert.equal(ctx.voiceInput, false, 'Backspace at offset 0 clears voiceInput');
  assert.equal(badgeChip(editor), null, 'pin removed from .wsc-editor');
  assert.equal(ctext.value, 'hello', 'text after badge is preserved');

  // composerHasDraft() remains false when only the inline pinned voice badge is present.
  ctx.cmdSel = null;
  ctx.imgs = [];
  vm.runInContext(extract('dashboard-composer-delivery.js', 'composerHasDraft'), ctx);
  ctext.value = '';
  ctx.setVoiceInput(true);
  assert.ok(badgeChip(editor));
  assert.equal(ctx.composerHasDraft(), false, 'bare inline voice badge is never sendable');
  ctext.value = 'spoken';
  assert.equal(ctx.composerHasDraft(), true);

  // [data-unvoice-input] removes the inline badge from .wsc-editor cleanly.
  ctx.inBoard = () => false;
  ctx.syncChips = () => {};
  const actSrc = read('dashboard-actions.js');
  const clickHandler = actSrc.match(/\n  doc\.addEventListener\("click", function \(e\) \{[^]*?\n  \}\);\n/);
  assert.ok(clickHandler);
  vm.runInContext(clickHandler[0], ctx);
  env.docListeners.get('click')[0]({ target: editor.querySelector('[data-unvoice-input]') });
  assert.equal(ctx.voiceInput, false);
  assert.equal(badgeChip(editor), null);
  assert.equal(ctext.value, 'spoken');

  // session reset clears both voiceInput and inline pin without saving a draft.
  ctx.setVoiceInput(true);
  assert.ok(badgeChip(editor));
  const draftsBeforeReset = env.drafts.length;
  vm.runInContext(extract('dashboard-session-reset.js', 'resetSessionComposer'), ctx);
  ctx.resetSessionComposer();
  assert.equal(ctx.voiceInput, false);
  assert.equal(badgeChip(editor), null);
  assert.equal(env.drafts.length, draftsBeforeReset);
});

test('fallback renders beside the inline editor in #cchips when setPin is absent', () => {
  const env = createComposerEnv({ inline: true });
  const { ctx, cchips } = env;
  assert.ok(ctx.inlineEditor());
  assert.equal(ctx.updateNoteChips(), true, 'inline editor without badge keeps the strip');
  ctx.voiceInput = true;
  assert.equal(ctx.updateNoteChips(), false, 'missing badge forces a re-render even with the inline editor');
  ctx.renderChips();
  assert.ok(badgeChip(cchips));
  assert.equal(ctx.updateNoteChips(), true);
  ctx.voiceInput = false;
  assert.equal(ctx.updateNoteChips(), false, 'leftover badge forces a re-render');
});

test('[data-unvoice-input] removes the badge, and typing never re-attaches it', () => {
  const env = createComposerEnv();
  const { ctx, cchips } = env;
  ctx.inBoard = () => false;
  ctx.syncChips = () => {};
  const src = read('dashboard-actions.js');
  const m = src.match(/\n  doc\.addEventListener\("click", function \(e\) \{[^]*?\n  \}\);\n/);
  assert.ok(m, 'first delegated click handler');
  vm.runInContext(m[0], ctx);
  const onClick = env.docListeners.get('click')[0];

  ctx.setVoiceInput(true);
  const before = env.drafts.length;
  const x = cchips.querySelector('[data-unvoice-input]');
  onClick({ target: x });
  assert.equal(ctx.voiceInput, false);
  assert.equal(badgeChip(cchips), null);
  assert.equal(env.drafts.length, before + 1, 'removal saves the draft');

  env.ctext.value = 'typed more';
  env.ctext.dispatchEvent({ type: 'input' });
  ctx.renderChips();
  assert.equal(ctx.voiceInput, false);
  assert.equal(badgeChip(cchips), null, 'only a later voice commit re-attaches it');
});

function loadDraftFns(env) {
  const { ctx } = env;
  Object.assign(ctx, {
    draftOpenOut: () => ({}), draftOpenIn() {}, restoreOpen() {}, openState: {}, selectionPrefix: () => '', cmdSel: null, mentions: [],
    boardRead: () => ({}), imgs: [], live: false, grid: null, draftRetained: null, boardIncarnation: null,
    restoring: false, splitSelectionText: t => ({ text: t, cuts: [], groups: [] }), selectionRanges: r => r || [],
    marker: n => '[#' + n + ']', validMentions: l => (Array.isArray(l) ? l : []), validPicks: l => (Array.isArray(l) ? l : []),
    validConsoles: l => (Array.isArray(l) ? l : []), ccmd: null, noteWarn() {},
    // Page state with no held capture, cancel return or queued delivery.
    rid: 'voice', draftExitHeld: false, draftActiveAmbiguity: null, draftCaptureRow: null, draftCaptureProtected: false, draftCommittedContent: null,
    draftCancelReceipts: [], pendingCancelRestores: new Map(), draftCancelDeferred: '', draftRetainedImages: [], draftRetainedTextFiles: [], outbox: [],
    hasWindowCapture: () => false
  });
  vm.runInContext(extract('dashboard-drafts.js', 'savedImage') + extract('dashboard-drafts.js', 'draftInputSnapshot') + extract('dashboard-drafts.js', 'draftSeedRestored') +
    extract('dashboard-drafts.js', 'restoreDraftMarkers') + extract('dashboard-drafts.js', 'readDraft') + extract('dashboard-drafts.js', 'boardDraft') + extract('dashboard-drafts.js', 'restoreDraft'), ctx);
}

test('draft save and restore preserve voiceInput; a bare marker is not sendable content', () => {
  const env = createComposerEnv();
  const { ctx, cchips } = env;
  loadDraftFns(env);
  assert.equal(ctx.readDraft().voiceInput, false);
  ctx.setVoiceInput(true);
  env.ctext.value = 'spoken words';
  const saved = JSON.parse(JSON.stringify(ctx.readDraft()));
  assert.equal(saved.voiceInput, true);

  // A fresh page restores the badge from the stored draft (no composer text path).
  const fresh = createComposerEnv({ noText: true });
  loadDraftFns(fresh);
  fresh.ctx.restoreDraft({ text: '', voiceInput: true }, [], null);
  assert.equal(fresh.ctx.voiceInput, true);
  assert.ok(badgeChip(fresh.cchips), 'restored draft shows the badge');
  fresh.ctx.restoreDraft({ text: '' }, [], null);
  assert.equal(fresh.ctx.voiceInput, false, 'a draft saved without the marker clears it');

  // composerHasDraft ignores a bare marker.
  vm.runInContext(extract('dashboard-composer-delivery.js', 'composerHasDraft'), ctx);
  env.ctext.value = '';
  ctx.voiceInput = true;
  assert.equal(ctx.composerHasDraft(), false);
  env.ctext.value = 'x';
  assert.equal(ctx.composerHasDraft(), true);
  assert.ok(badgeChip(cchips));
  const rail = readAssetSource('wsdashboard', 'rail.js').match(/function emptyDraft\(d\) \{[^]*?\n  \}/);
  assert.ok(rail && !/voiceInput/.test(rail[0]), 'a bare marker stays an empty (ghost-free) draft');
});

function loadSend(env) {
  env.ctx.commitOpenMention = function () {};
  env.ctx.syncBoardNote = function () {};
  const { ctx } = env;
  const added = [];
  Object.assign(ctx, {
    composerWindowSendError: () => '', composerComputerUseIntercept: () => false,
    allNums: () => ({}), wireTopicNotes: notes => notes, textFiles: [],
    restoring: false, draftStore: null, draftLoaded: true, cmdSel: null, imgs: [], mpend: null,
    sendText: () => env.ctext.value, cexecSend: () => false, outboxInFlight: () => false, selectionPrefix: () => '',
    noteWarn: m => added.push({ warn: m }), boardOwn: {}, topicKey: () => '', saveDraft() {}, dropImg() {}, grow() {},
    clearMentions() {}, closeTopicNotes() {}, clearTrash() {}, lastUserEntry: () => '', compact: false,
    outboxAdd: m => added.push(m), location: { search: '' }
  });
  vm.runInContext(extract('dashboard-composer-delivery.js', 'sendMessageNow'), ctx);
  return added;
}

test('send() carries voiceInput, clears the composer marker, and keeps it on the held back copy', () => {
  const env = createComposerEnv();
  const { ctx, cchips } = env;
  const added = loadSend(env);
  ctx.setVoiceInput(true);
  env.ctext.value = 'dictated message';
  ctx.sendMessageNow();
  assert.equal(added.length, 1);
  assert.equal(added[0].body.voiceInput, true);
  assert.equal(added[0].body.text, 'dictated message');
  assert.equal(added[0].back.voiceInput, true);
  assert.equal(ctx.voiceInput, false);
  assert.equal(badgeChip(cchips), null);
  assert.equal(env.ctext.value, '');

  env.ctext.value = 'typed';
  ctx.sendMessageNow();
  assert.equal(added[1].body.voiceInput, undefined, 'typed sends add no field');
  assert.equal(added[1].back.voiceInput, false);

  // A bare marker with no content is the empty-send warning, never a post.
  ctx.voiceInput = true;
  env.ctext.value = '';
  ctx.sendMessageNow();
  assert.deepEqual(added[2], { warn: 'js.send.empty' });
  assert.equal(ctx.voiceInput, true, 'the refused send keeps the marker');
});

test('a command that clears the composer clears the marker; a fixed-args one keeps it', () => {
  const env = createComposerEnv();
  const { ctx } = env;
  const added = loadSend(env);
  ctx.ccmd = null;
  vm.runInContext(extract('dashboard-composer-pickers.js', 'submitCommand') + extract('dashboard-composer-pickers.js', 'sendCommand') + extract('dashboard-composer-pickers.js', 'sendInlineCommand'), ctx);
  ctx.setVoiceInput(true);
  ctx.cmdSel = { name: 'run', args: 'fixed' };
  ctx.clearCommand = () => { ctx.cmdSel = null; };
  ctx.sendCommand();
  assert.equal(ctx.voiceInput, true, 'fixed-args command leaves composer input intact');
  ctx.cmdSel = { name: 'run' };
  env.ctext.value = 'spoken args';
  ctx.sendCommand();
  assert.equal(ctx.voiceInput, false);
  assert.equal(badgeChip(env.cchips), null);
  ctx.setVoiceInput(true);
  env.ctext.value = '/go now';
  ctx.sendInlineCommand({ name: 'go', end: 3 });
  assert.equal(ctx.voiceInput, false);
  assert.equal(added.filter(m => m.body && m.body.command).length, 3);
});

function loadRestore(env) {
  const { ctx } = env;
  Object.assign(ctx, {
    rid: 'voice', returnedWindowCaptureSlots: () => [], boardIncarnation: null,
    cmdSel: null, imgSeq: 0, imgs: [], allNums: () => ({}), noteWarn() {}, MARKER: '\\[#(\\d+)\\]',
    marker: n => '[#' + n + ']', markerNums: () => ({}), splitSelectionText: t => ({ text: t, cuts: [], groups: [] }),
    attachSrc: n => n, grow() {}, shiftMentions() {}, validPicks: l => (Array.isArray(l) ? l : []),
    validConsoles: l => (Array.isArray(l) ? l : []), restoreTopics: () => [], clearMentions() {}
  });
  ctx.setCommand = (name, args) => { ctx.cmdSel = { name, args }; };
  vm.runInContext(heldFilesSource(ctx.window), ctx);
  vm.runInContext(extract('dashboard-composer-restore.js', 'validMentions') + extract('dashboard-composer-restore.js', 'returnedStagedActions') + extract('dashboard-composer-restore.js', 'restoreHeldNow'), ctx);
}

test('held cancel restores voiceInput and an interrupt OR-merges it across messages', () => {
  const env = createComposerEnv();
  const { ctx, cchips } = env;
  loadRestore(env);
  ctx.restoreHeldNow([{ text: 'one', sentAt: 1, voiceInput: true }]);
  assert.equal(ctx.voiceInput, true);
  assert.ok(badgeChip(cchips));
  assert.equal(env.ctext.value, 'one');

  const merged = createComposerEnv();
  loadRestore(merged);
  merged.ctx.restoreHeldNow([{ text: 'typed', sentAt: 1 }, { text: 'spoken', sentAt: 2, voiceInput: true }, { text: 'typed2', sentAt: 3 }]);
  assert.equal(merged.ctx.voiceInput, true, 'one voice message marks the merged draft');
  assert.equal(merged.ctext.value, 'typed\n\nspoken\n\ntyped2');

  const plain = createComposerEnv();
  loadRestore(plain);
  plain.ctx.restoreHeldNow([{ text: 'a', sentAt: 1 }]);
  assert.equal(plain.ctx.voiceInput, false);
});

test('a restored command clears voiceInput', () => {
  const env = createComposerEnv();
  const { ctx, cchips } = env;
  loadRestore(env);
  ctx.setVoiceInput(true);
  ctx.restoreHeldNow([{ text: 'spoken', sentAt: 1, voiceInput: true }, { command: { name: 'go', args: '' }, sentAt: 2 }]);
  assert.equal(ctx.cmdSel.name, 'go');
  assert.equal(ctx.voiceInput, false);
  assert.equal(badgeChip(cchips), null);
});

test('session reset clears voiceInput without saving a draft', () => {
  const env = createComposerEnv();
  const { ctx } = env;
  ctx.setVoiceInput(true);
  const before = env.drafts.length;
  vm.runInContext(extract('dashboard-session-reset.js', 'resetSessionComposer'), ctx);
  ctx.resetSessionComposer();
  assert.equal(ctx.voiceInput, false);
  assert.equal(env.cchips.children.length, 0);
  assert.equal(env.drafts.length, before, 'reset never queues a draft save');
});

test('outboxBubble puts the mic badge first in .bub, matching the server templates', () => {
  const env = createComposerEnv();
  const { ctx } = env;
  ctx.parseSelections = s => [{ text: s, selection: null }];
  ctx.icon = () => '';
  ctx.now = () => 0;
  ctx.clockText = () => '00:00';
  vm.runInContext(extract('dashboard-composer-delivery.js', 'heldAct') + extract('dashboard-composer-outbox-bubble.js', 'outboxBubble'), ctx);
  const voiced = ctx.outboxBubble({ id: 'held-1', back: { text: 'hello', voiceInput: true }, pics: [] });
  const bub = voiced.querySelector('.bub');
  assert.ok(bub);
  const first = bub.children[0];
  assert.equal(first.className, 'vox-badge');
  assert.equal(first.getAttribute('role'), 'img');
  assert.equal(first.getAttribute('aria-label'), 'js.voice.input.badge');
  assert.equal(first.children[0].children[0].getAttribute('href'), '#i-mic');
  assert.equal(voiced.querySelector('.mh').querySelector('.vox-badge'), null, 'never in .mh');
  const plain = ctx.outboxBubble({ id: 'held-2', back: { text: 'hello' }, pics: [] });
  assert.equal(plain.querySelector('.vox-badge'), null);

  const tmpl = read('dashboard.tmpl');
  const ssr = '<span class="vox-badge" role="img" aria-label="{{t "voice.input.badge"}}" title="{{t "voice.input.badge"}}">{{icon "mic"}}</span>';
  assert.equal(tmpl.split(ssr).length - 1, 2, 'held and userentry render the same badge');
});

test('CSS, i18n, and size invariants', () => {
  const css = read('dashboard-voice.css');
  assert.doesNotMatch(css, /:has\(/, 'zero :has() selectors');
  const rule = sel => {
    const m = css.match(new RegExp('(?:^|\\n)' + sel.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + ' \\{([^}]*)\\}'));
    assert.ok(m, 'missing rule ' + sel);
    return m[1];
  };
  const badge = rule('.vox-badge');
  for (const decl of [/width: 16px/, /height: 16px/, /border-radius: 50%/, /background: var\(--wb-fail\)/, /display: inline-flex/]) assert.match(badge, decl);
  assert.match(rule(':root[data-theme="dark"] .vox-badge'), /color: #1b0b0c/);
  assert.match(rule('.vox-input-chip'), /background: color-mix\(in srgb, var\(--wb-fail\) 14%, var\(--wb-muted\)\)/);
  assert.match(rule('.vox-input-chip'), /border: 0/);
  assert.match(rule('.vox-input-chip.wsc-voice-pin'), /user-select: none/);
  rule('.vox-input-remove:hover');
  assert.match(rule('.vox-input-remove:focus-visible'), /outline/);
  rule(':root[data-compact="1"] .vox-input-chip');
  rule(':root[data-compact="1"] .vox-input-chip.wsc-voice-pin');
  const inputCss = read('dashboard-composer-input.css');
  assert.match(inputCss, /\.wsc-editor\[data-empty="1"\]:not\(:empty\)::after/);
  rule('.msg.user .bub > .vox-badge');
  assert.match(rule('.msg.user.held .bub > .vox-badge + .hpart'), /display: inline/);
  const rules = css.replace(/\/\*[\s\S]*?\*\//g, '');
  assert.doesNotMatch(rules, /vox-badge[^{}]*::?(?:before|after)/, 'no pseudo-element badge');
  assert.doesNotMatch(rules, /\.mh[^{}]*vox-badge/, 'never styled inside .mh');

  const locales = ['en', 'ko', 'ja', 'zh-Hans', 'zh-Hant', 'de', 'es', 'fr', 'it', 'pt-BR', 'ru'];
  for (const loc of locales) {
    const tbl = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'wsi18n', 'tables', loc + '.json'), 'utf8'));
    for (const key of ['js.voice.input.badge', 'js.voice.input.remove']) {
      assert.equal(typeof tbl[key], 'string', loc + ' ' + key);
      assert.notEqual(tbl[key].trim(), '', loc + ' ' + key);
    }
  }

  const draftFragments = [
    'dashboard-drafts.js',
    'dashboard-drafts-store.js',
    'dashboard-drafts-commit-prep.js',
    'dashboard-drafts-commit.js',
    'dashboard-drafts-recovery.js',
  ];
  let draftBytes = 0;
  for (const name of draftFragments.concat('dashboard-voice.js', 'dashboard-voice-controller.js')) {
    const bytes = fs.statSync(path.join(assetsDir, name)).size;
    if (draftFragments.includes(name)) draftBytes += bytes;
    assert.ok(bytes < 40960, name + ' ' + bytes + ' bytes stays under 40 KiB');
  }
  // 261215-feat-composer-binary-file-drop-and-local-path-attach (4329)
  // The combined draft fragments retain the original 136810-byte ceiling.
  assert.ok(draftBytes <= 136810, 'draft fragments exceed the 136810-byte baseline at ' + draftBytes + ' bytes');
  for (const name of ['dashboard-voice.js', 'dashboard-voice-controller.js']) {
    assert.ok(read(name).split('\n').length < 1019, name + ' line count');
  }
});

test('derived voice sources union, dismissal and new dictation preserve inline pin', () => {
  const env = createComposerEnv({ inline: true, realCapsules: true });
  const { ctx, ctext } = env;
  let boardVoice = true, popupVoice = false;
  ctx.WsBoardNotes = { hasAnyVoiceInput: () => boardVoice };
  ctx.BoardPopupComposer = { shared: () => ({ isOpen: () => true, getVoiceInput: () => popupVoice }) };
  ctx.recomputeVoiceInput();
  assert.equal(ctx.composerVoiceInput, false);
  assert.ok(ctext.wsc.editor.querySelector('.wsc-voice-pin'));
  ctx.setVoiceInput(false);
  ctx.recomputeVoiceInput();
  assert.equal(ctx.getVoiceInput(), false);
  ctx.noteVoiceInputCommitted();
  assert.equal(ctx.getVoiceInput(), true);
  boardVoice = false;
  popupVoice = true;
  ctx.recomputeVoiceInput();
  assert.equal(ctx.getVoiceInput(), true);
  popupVoice = false;
  ctx.bselections = [{ voiceInput: true }];
  ctx.recomputeVoiceInput();
  assert.equal(ctx.getVoiceInput(), true);
  ctx.bselections = [];
  ctx.closeRequests = [{ voiceInput: true }];
  ctx.recomputeVoiceInput();
  assert.equal(ctx.getVoiceInput(), true);
  ctx.closeRequests = [];
  ctx.recomputeVoiceInput();
  assert.equal(ctx.getVoiceInput(), false);
});

test('empty main text sends derived board voice and keeps optimistic badge', () => {
  const env = createComposerEnv();
  const { ctx, ctext } = env;
  const added = loadSend(env);
  ctx.WsBoardNotes = { hasAnyVoiceInput: () => true, delete() {} };
  ctx.chips = { q1: { id: 'q1', answer: 'ok', note: 'dictated note' } };
  ctx.chipOrder = ['q1'];
  assert.equal(ctext.value, '');
  ctx.sendMessageNow();
  assert.equal(added[0].body.text, '');
  assert.equal(added[0].body.voiceInput, true);
  assert.equal(added[0].back.voiceInput, true);
  ctx.parseSelections = s => [{ text: s, selection: null }];
  ctx.icon = () => '';
  ctx.now = () => 0;
  ctx.clockText = () => '00:00';
  vm.runInContext(extract('dashboard-composer-delivery.js', 'heldAct') + extract('dashboard-composer-outbox-bubble.js', 'outboxBubble'), ctx);
  assert.ok(ctx.outboxBubble(added[0]).querySelector('.vox-badge'));
});

test('draft preserves dismissed derived provenance without promoting it to composer', () => {
  const env = createComposerEnv({ inline: true });
  loadDraftFns(env);
  env.ctx.bselections = [{ key: 's1', mentions: [], images: [], comment: 'spoken', voiceInput: true }];
  env.ctx.noteVoiceInputCommitted();
  env.ctx.setVoiceInput(false);
  const saved = env.ctx.readDraft();
  assert.equal(saved.composerVoiceInput, false);
  assert.equal(saved.voiceInputDismissed, true);
  const fresh = createComposerEnv({ inline: true });
  loadDraftFns(fresh);
  fresh.ctx.restoreDraft(saved, [], null);
  assert.equal(fresh.ctx.bselections[0].voiceInput, true);
  assert.equal(fresh.ctx.voiceInput, false);
  fresh.ctx.noteVoiceInputCommitted();
  assert.equal(fresh.ctx.voiceInput, true);
  fresh.ctx.boardIncarnation = 'next';
  const detached = fresh.ctx.boardDraft({ ...saved, boardIncarnation: 'old' });
  assert.equal(detached.selections.length, 0);
  assert.equal(detached.composerVoiceInput, false);
});
