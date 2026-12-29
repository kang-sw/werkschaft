// Unit contracts for pending composer whiteboard badge/capsule click navigation.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');

class El {
  constructor(tag = 'span') {
    this.nodeName = tag.toUpperCase();
    this.tagName = this.nodeName;
    this.childNodes = [];
    this.attrs = {};
    this.style = {};
    this.className = '';
  }
  get children() { return this.childNodes.filter(c => c instanceof El); }
  get firstChild() { return this.childNodes[0] || null; }
  appendChild(n) {
    if (n && typeof n === 'object') { n.parentNode = this; this.childNodes.push(n); }
    return n;
  }
  set textContent(v) {
    this.childNodes = [];
    if (v) this.appendChild({ nodeType: 3, textContent: String(v), nodeValue: String(v), parentNode: this });
  }
  get textContent() { return this.childNodes.map(c => c.textContent || '').join(''); }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  hasAttribute(k) { return k in this.attrs; }
  removeAttribute(k) { delete this.attrs[k]; }
  contains(n) { return this === n || this.childNodes.some(c => c instanceof El && c.contains(n)); }
  addEventListener() {}
  matches(sel) {
    return sel.split(',').map(s => s.trim()).some(part => {
      if (part === '*') return true;
      const cls = [...part.matchAll(/\.([a-zA-Z0-9_-]+)/g)].map(m => m[1]);
      const attrs = [...part.matchAll(/\[([^\]=]+)(?:="([^"]*)")?\]/g)];
      const tagMatch = /^([a-zA-Z0-9_-]+)/.exec(part);
      if (tagMatch && this.tagName !== tagMatch[1].toUpperCase()) return false;
      const classes = this.className.split(/\s+/).filter(Boolean);
      if (!cls.every(c => classes.includes(c))) return false;
      return attrs.every(([, k, v]) => v === undefined ? this.hasAttribute(k) : this.getAttribute(k) === v);
    });
  }
  closest(sel) {
    for (let n = this; n && n instanceof El; n = n.parentNode) {
      if (n.matches(sel)) return n;
    }
    return null;
  }
  querySelectorAll(sel) {
    const out = [];
    for (const c of this.children) {
      if (c.matches(sel)) out.push(c);
      out.push(...c.querySelectorAll(sel));
    }
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}

// 1. Delegated click/keydown navigation for pending inline capsules and fallback chips.
{
  const navSrc = readAssetSource('wsdashboard', 'dashboard-conv-navigation.js');
  const code = navSrc.slice(navSrc.indexOf('  function conversationBoardActivate('), navSrc.indexOf('  // --- chat block actions'));
  assert(code.includes('pendingComposerNav'), 'pendingComposerNav helper present');
  assert(code.includes('isSelectionPendingNav'), 'isSelectionPendingNav helper present');

  const handlers = {};
  const jumps = [];
  const focusedNotes = [];
  const toasts = [];
  let found = true, exact = true, collapsed = true;

  const editor = new El('div');
  editor.className = 'wsc-editor';
  const chipsBar = new El('div');
  chipsBar.className = 'cchips';

  const makeCapsule = (kind, key, wbTopic, wbNav, extraAttrs = {}) => {
    const cap = new El('span');
    cap.className = `wsc-capsule wsc-${kind}`;
    cap.setAttribute('data-wsc-kind', kind);
    cap.setAttribute('data-wsc-key', key);
    if (wbTopic != null) cap.setAttribute('data-wb-topic', wbTopic);
    if (wbNav != null) cap.setAttribute('data-wb-nav', wbNav);
    for (const [k, v] of Object.entries(extraAttrs)) cap.setAttribute(k, v);
    const inner = new El('span');
    inner.className = 'wsc-label';
    cap.appendChild(inner);
    editor.appendChild(cap);
    return { cap, inner };
  };

  const ctext = { wsc: { editor } };
  const bselections = [{ key: 'sel-key-1', mentions: [{ topic: 'Plan', entry: 'e7', text: 'quoted' }] }];
  const ctx = vm.createContext({
    doc: {
      addEventListener(type, fn) { (handlers[type] ||= []).push(fn); },
    },
    inBoard() { return false; },
    entriesBox() { return null; },
    region() { return null; },
    cchips: chipsBar,
    ctext,
    bselections,
    window: { getSelection() { return { isCollapsed: collapsed, rangeCount: 1, getRangeAt: () => ({ intersectsNode: n => n === ans.cap }) }; } },
    effectJump(topic, id, done, opts) {
      jumps.push({ topic, id, opts: opts ? JSON.parse(JSON.stringify(opts)) : undefined });
      done(found, exact);
    },
    focusTopicNote(name) { focusedNotes.push(name); },
    wsT(k) { return k; },
    toast(s) { toasts.push(s); },
  });
  vm.runInContext(code, ctx);

  function dispatch(type, target, extra = {}) {
    const evt = Object.assign({
      type,
      button: 0,
      target,
      defaultPrevented: false,
      preventDefault() { this.defaultPrevented = true; },
    }, extra);
    for (const fn of handlers[type] || []) fn(evt);
    return evt;
  }

  const wbHex = 'topic-506c616e';
  const ans = makeCapsule('answer', '44', wbHex, 'item-44');
  const tnote = makeCapsule('topic-note', 'Plan', wbHex, wbHex);
  const panel = makeCapsule('mention', 'p2', wbHex, 'p2');
  const selKnown = makeCapsule('mention', 'sel-key-1', wbHex, 'e7');
  const selPayload = makeCapsule('mention', 'sel-key-restored', wbHex, 'e8', {
    'data-wsc-payload': JSON.stringify({ selectionKey: 'sel-key-restored', kind: 'mention' }),
  });
  const pickWb = makeCapsule('pick', 'pk1', wbHex, 'item-51');
  const conWb = makeCapsule('console', 'c1', wbHex, wbHex);
  const skill = makeCapsule('skill', 'lead-review', null, null);
  const webCon = makeCapsule('console', 'c2', null, null);

  // Answer capsule click -> effectJump without preventFocus.
  dispatch('mousedown', ans.inner, { clientX: 50, clientY: 60 });
  let ev = dispatch('click', ans.inner, { clientX: 52, clientY: 61 });
  assert.equal(ev.defaultPrevented, true);
  assert.deepEqual(jumps.pop(), { topic: wbHex, id: 'item-44', opts: undefined });

  // Topic-note capsule click -> effectJump + focusTopicNote.
  dispatch('mousedown', tnote.inner, { clientX: 10, clientY: 10 });
  ev = dispatch('click', tnote.inner, { clientX: 10, clientY: 10 });
  assert.equal(ev.defaultPrevented, true);
  assert.deepEqual(jumps.pop(), { topic: wbHex, id: wbHex, opts: undefined });
  assert.deepEqual(focusedNotes.pop(), 'Plan');

  // Panel mention capsule click -> effectJump to p2.
  ev = dispatch('click', panel.inner);
  assert.equal(ev.defaultPrevented, true);
  assert.deepEqual(jumps.pop(), { topic: wbHex, id: 'p2', opts: undefined });

  // Selection capsules preserve popover focus via { preventFocus: true }.
  ev = dispatch('click', selKnown.inner);
  assert.equal(ev.defaultPrevented, true);
  assert.deepEqual(jumps.pop(), { topic: wbHex, id: 'e7', opts: { preventFocus: true } });

  ev = dispatch('click', selPayload.inner);
  assert.equal(ev.defaultPrevented, true);
  assert.deepEqual(jumps.pop(), { topic: wbHex, id: 'e8', opts: { preventFocus: true } });

  // Pick & console with wb targets navigate; non-wb skill/web-console do not.
  assert.equal(dispatch('click', pickWb.inner).defaultPrevented, true);
  assert.deepEqual(jumps.pop(), { topic: wbHex, id: 'item-51', opts: undefined });
  assert.equal(dispatch('click', conWb.inner).defaultPrevented, true);
  assert.deepEqual(jumps.pop(), { topic: wbHex, id: wbHex, opts: undefined });
  assert.equal(dispatch('click', skill.inner).defaultPrevented, false);
  assert.equal(dispatch('click', webCon.inner).defaultPrevented, false);
  assert.equal(jumps.length, 0);

  // Keydown in inline editor never hijacks Enter/Space.
  assert.equal(dispatch('keydown', ans.cap, { key: 'Enter' }).defaultPrevented, false);
  assert.equal(dispatch('keydown', ans.cap, { key: ' ' }).defaultPrevented, false);
  assert.equal(jumps.length, 0);

  // Pointer drag (>5px), non-collapsed selection, modifier keys, and secondary button are ignored.
  dispatch('mousedown', ans.inner, { clientX: 100, clientY: 100 });
  assert.equal(dispatch('click', ans.inner, { clientX: 112, clientY: 100 }).defaultPrevented, false);
  collapsed = false;
  assert.equal(dispatch('click', ans.inner, { clientX: 100, clientY: 100 }).defaultPrevented, false);
  collapsed = true;
  assert.equal(dispatch('click', ans.inner, { ctrlKey: true }).defaultPrevented, false);
  assert.equal(dispatch('click', ans.inner, { metaKey: true }).defaultPrevented, false);
  assert.equal(dispatch('click', ans.inner, { shiftKey: true }).defaultPrevented, false);
  assert.equal(dispatch('click', ans.inner, { button: 1 }).defaultPrevented, false);
  assert.equal(jumps.length, 0);

  // Missing topic or missing target shows missing toast and skips focusTopicNote.
  found = false;
  dispatch('click', tnote.inner);
  assert.equal(jumps.length, 1);
  jumps.pop();
  assert.equal(toasts.pop(), 'js.whiteboard.jump.itemmissing');
  assert.equal(focusedNotes.length, 0);
  found = true;

  // Fallback #cchips: clicking chip jumps, Enter/Space jumps, clicking × remove button never jumps.
  const fchip = new El('span');
  fchip.className = 'achip tchip';
  fchip.setAttribute('data-tchip', 'Plan');
  fchip.setAttribute('data-wb-topic', wbHex);
  fchip.setAttribute('data-wb-nav', wbHex);
  const ftext = new El('span');
  ftext.className = 'anote';
  const fx = new El('button');
  fx.className = 'unchip';
  fx.setAttribute('data-untchip', 'Plan');
  fchip.appendChild(ftext);
  fchip.appendChild(fx);
  chipsBar.appendChild(fchip);

  assert.equal(dispatch('click', ftext).defaultPrevented, true);
  assert.deepEqual(jumps.pop(), { topic: wbHex, id: wbHex, opts: undefined });
  assert.deepEqual(focusedNotes.pop(), 'Plan');

  assert.equal(dispatch('keydown', fchip, { key: 'Enter' }).defaultPrevented, true);
  assert.deepEqual(jumps.pop(), { topic: wbHex, id: wbHex, opts: undefined });
  assert.deepEqual(focusedNotes.pop(), 'Plan');

  assert.equal(dispatch('click', fx).defaultPrevented, false, 'clicking fallback remove button never jumps');
  assert.equal(jumps.length, 0);

  const selChipBtn = new El('button');
  selChipBtn.className = 'mchip-open selection-edit';
  selChipBtn.setAttribute('data-selection-edit', '0');
  selChipBtn.setAttribute('data-wb-topic', wbHex);
  selChipBtn.setAttribute('data-wb-nav', 'e7');
  chipsBar.appendChild(selChipBtn);
  assert.equal(dispatch('click', selChipBtn).defaultPrevented, true);
  assert.deepEqual(jumps.pop(), { topic: wbHex, id: 'e7', opts: { preventFocus: true } });
}

// 2. Production composer builders & fallback renderers emit matching data-wb-topic / data-wb-nav.
{
  const source = readAssetSource('wsdashboard', 'dashboard.js');
  const composerSlice = source.slice(source.indexOf('  // --- composer:'), source.indexOf('  function selectionNote('));
  const refsSlice = source.slice(source.indexOf('  function addPanelMention('), source.indexOf('  function addTicketMention('));
  const topicNotesMatch = source.match(/\n  function topicNotes\([\s\S]*?\n  \}\n/);
  const topicNoteEntriesMatch = source.match(/\n  function topicNoteEntries\([\s\S]*?\n  \}\n/);
  assert(topicNotesMatch && topicNoteEntriesMatch, 'topicNotes helpers found');

  const strip = new El('div');
  strip.className = 'cchips';
  const ctextEl = new El('textarea');
  ctextEl.value = '';
  const noteEl = { value: 'answer note' };
  const topicNoteEl = { value: 'topic memo', getAttribute: k => (k === 'data-topic' ? 'Plan' : null) };
  const cardEl = new El('section');
  cardEl.className = 'topic';
  cardEl.setAttribute('data-topic', 'Plan');
  const itemEl = new El('div');
  itemEl.className = 'card';
  itemEl.setAttribute('data-id', '44');
  itemEl.querySelector = s => (s === 'textarea.note' ? noteEl : s.startsWith('.opt') ? { getAttribute: () => 'yes' } : null);
  cardEl.appendChild(itemEl);

  const capCtx = vm.createContext({
    document: { createElement: tag => new El(tag), createTextNode: text => ({ nodeType: 3, textContent: String(text), nodeValue: String(text) }) },
    window: {},
    TextEncoder,
    MutationObserver: class { observe() {} },
    addEventListener() {},
    removeEventListener() {},
  });
  capCtx.window = capCtx;
  vm.runInContext(readAssetSource('wsdashboard', 'capsules.js'), capCtx);

  const doc = {
    body: new El('body'),
    createElement: tag => new El(tag),
    createTextNode: text => ({ nodeType: 3, textContent: String(text), nodeValue: String(text) }),
    activeElement: null,
  };
  const context = vm.createContext({
    document: doc,
    doc,
    TextEncoder,
    wsT: k => k,
    cimgs: null,
    window: { WsBoardNotes: { get: key => key === "item:44" ? { text: noteEl.value } : null, topics: () => [{ topic: "Plan", note: topicNoteEl.value }], entries: () => [{ key: "item:44", kind: "item", topic: "", id: "44", text: noteEl.value }, { key: "topic:Plan", kind: "topic", topic: "Plan", id: "", text: topicNoteEl.value }] }, WsCapsules: { attach() {}, navTarget: capCtx.WsCapsules.navTarget, topicTarget: capCtx.WsCapsules.topicTarget } },
    $: id => (id === 'cchips' ? strip : id === 'ctext' ? ctextEl : null),
    q: (s, el) => el.querySelectorAll(s),
    region: () => true,
    boardQ: s => (s === '.tnote[data-topic]' ? [topicNoteEl] : [itemEl]),
    boardItem: id => (id === '44' ? itemEl : null),
    queueDraft() {},
    effectJump() {},
    editSelection() {},
    focusTopicNote() {},
    hasCard() { return false; },
    markComposerLayoutDirty() {},
    refreshDraftHeight() {},
  });
  vm.runInContext(composerSlice + refsSlice + topicNotesMatch[0] + topicNoteEntriesMatch[0] + '\nfunction selectionNote() {}', context);

  // Raw names that resemble DOM IDs must still be encoded by the fallback helper.
  assert.equal(context.mentionNav({ topic: 'A' }).topic, 'topic-41');
  assert.equal(context.mentionNav({ topic: 'topic-41' }).topic, 'topic-746f7069632d3431');
  assert.equal(context.topicNoteCapsule({ topic: 'topic-41', value: 'memo' }).wbTopic, 'topic-746f7069632d3431');

  const ansCap = context.answerCapsule({ id: '44', answer: 'yes', note: 'why' }, itemEl);
  assert.equal(ansCap.wbTopic, 'topic-506c616e');
  assert.equal(ansCap.wbNav, 'item-44');

  const tnCap = context.topicNoteCapsule({ topic: 'Plan', value: 'topic memo' });
  assert.equal(tnCap.wbTopic, 'topic-506c616e');
  assert.equal(tnCap.wbNav, 'topic-506c616e');

  // Inline addPanelMention sets wbTopic and wbNav (preferring panel id).
  const inserted = [];
  ctextEl.wsc = { editor: new El('div'), insertCapsule(kind, payload) { const row = { kind, payload }; inserted.push(row); return row; } };
  const panelCap = context.addPanelMention({ panel: 'p2', topic: 'Plan', entry: 'e8', recap: 'Diff panel' });
  assert.equal(panelCap.payload.wbTopic, 'topic-506c616e');
  assert.equal(panelCap.payload.wbNav, 'p2');
  assert.equal(context.addPanelMention({ panel: '', topic: 'Review', text: 'Topic ref' }), null, 'addPanelMention requires pN panel id');

  // Fallback strip rendering emits data-wb-topic / data-wb-nav on interactive chips, not .unchip.
  ctextEl.wsc = null;
  context.addPanelMention({ panel: 'p2', topic: 'Plan', entry: 'e8', recap: 'Diff panel' });
  context.bmentions.push({ topic: 'Review', text: 'Topic ref' });
  context.bmentions.push({ text: 'Orphan ref' });
  context.bselections.push({ key: 's1', mentions: [{ topic: 'Plan', entry: 'e9', text: 'quote' }], comment: 'c', images: [] });
  context.wpicks.push({ selector: '.btn', topic: 'Plan', entry: 'e5' });
  context.wpicks.push({ selector: 'header', text: 'web card' });
  context.syncChips();

  const achip = strip.querySelector('[data-unchip="44"]').parentNode;
  assert.equal(achip.getAttribute('data-wb-topic'), 'topic-506c616e');
  assert.equal(achip.getAttribute('data-wb-nav'), 'item-44');
  assert.equal(achip.getAttribute('role'), 'link');
  assert.equal(achip.getAttribute('tabindex'), '0');
  assert.equal(strip.querySelector('[data-unchip="44"]').getAttribute('data-wb-nav'), null);

  const tchip = strip.querySelector('[data-tchip="Plan"]');
  assert.equal(tchip.getAttribute('data-wb-topic'), 'topic-506c616e');
  assert.equal(tchip.getAttribute('data-wb-nav'), 'topic-506c616e');
  assert.equal(tchip.getAttribute('role'), 'link');
  assert.equal(strip.querySelector('[data-untchip="Plan"]').getAttribute('data-wb-nav'), null);

  const mOpenPanel = strip.querySelector('.mchip-open[data-wb-nav="e8"]');
  assert.ok(mOpenPanel, 'fallback panel mention .mchip-open resolves entry target');
  assert.equal(mOpenPanel.getAttribute('data-wb-topic'), 'topic-506c616e');
  const mOpenTopic = strip.querySelector('.mchip-open[data-wb-nav="topic-526576696577"]');
  assert.ok(mOpenTopic, 'fallback topic mention .mchip-open resolves topic target');

  const selEdit = strip.querySelector('.selection-edit');
  assert.equal(selEdit.getAttribute('data-wb-topic'), 'topic-506c616e');
  assert.equal(selEdit.getAttribute('data-wb-nav'), 'e9');

  const wbPickChip = strip.querySelector('[data-unwpick="0"]').parentNode;
  assert.equal(wbPickChip.getAttribute('data-wb-nav'), 'e5');
  const webPickChip = strip.querySelector('[data-unwpick="1"]').parentNode;
  assert.equal(webPickChip.getAttribute('data-wb-nav'), null);
}

// 3. CSS pointer and hover affordance contract.
{
  const css = readAssetSource('wsdashboard', 'dashboard-composer-input.css');
  assert(css.includes('.wsc-editor .wsc-capsule[data-wb-nav] { cursor: pointer; }'));
  assert(css.includes('.wsc-editor .wsc-capsule[data-wb-nav]:hover'));
  assert(css.includes('.wsc-editor .wsc-console[data-wb-nav]:hover'));
  assert(css.includes('.cchips .achip[data-wb-nav] { cursor: pointer; }'));
  assert(css.includes('.cchips .mchip-open[data-wb-nav]:hover'));
}

console.log('composer pending nav unit contracts passed');

// Capsule inference receives raw topic names; only wbTopic explicitly carries a DOM ID.
{
  const ctx = vm.createContext({ document: {}, window: {}, TextEncoder });
  vm.runInContext(readAssetSource('wsdashboard', 'capsules.js'), ctx);
  const api = ctx.window.WsCapsules;
  assert.equal(api.topicTarget('A'), 'topic-41');
  assert.equal(api.topicTarget('topic-41'), 'topic-746f7069632d3431');
  for (const kind of ['answer', 'topic-note', 'mention', 'selection', 'panel', 'pick', 'console']) {
    const nav = api.navTarget(kind, '44', 'topic-41', { topic: 'topic-41' });
    assert.equal(nav.topic, 'topic-746f7069632d3431', kind);
  }
  assert.equal(api.navTarget('mention', '', '', { wbTopic: 'topic-41' }).topic, 'topic-41');
}
