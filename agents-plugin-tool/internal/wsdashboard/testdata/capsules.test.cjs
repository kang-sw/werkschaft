const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const root = path.join(__dirname, '../assets');

// A deterministic DOM/Range fixture, not a browser or layout acceptance test.
class Evt {
  constructor(type, opts = {}) { Object.assign(this, opts); this.type = type; this.defaultPrevented = !!opts.defaultPrevented; }
  preventDefault() { this.defaultPrevented = true; }
  stopPropagation() { this.propagationStopped = true; }
  stopImmediatePropagation() { this.stopped = true; this.propagationStopped = true; }
}
class El {
  constructor(name = 'div', type = 1) { this.nodeName = name.toUpperCase(); this.tagName = this.nodeName; this.nodeType = type; this.childNodes = []; this.attrs = {}; this.listeners = {}; this.style = {}; this.className = ''; this.scrollHeight = 38; this.offsetWidth = 100; this.offsetHeight = 20; }
  get value() { return this._value || ''; } set value(v) { this._value = v; }
  get classList() { return { add: c => { this.className += ' ' + c; }, contains: c => this.className.split(/\s+/).includes(c), remove: c => { this.className = this.className.split(/\s+/).filter(k => k !== c).join(' '); }, toggle() {} }; }
  get children() { return this.childNodes.filter(n => n.nodeType === 1); }
  get firstChild() { return this.childNodes[0]; }
  get previousSibling() { return this.parentNode?.childNodes[this.parentNode.childNodes.indexOf(this) - 1]; }
  get nextSibling() { return this.parentNode?.childNodes[this.parentNode.childNodes.indexOf(this) + 1]; }
  get nextElementSibling() { let n = this.nextSibling; while (n && n.nodeType !== 1) n = n.nextSibling; return n; }
  appendChild(n) { this.childNodes.push(n); n.parentNode = this; return n; }
  insertBefore(n, ref) { if (n.parentNode) n.parentNode.removeChild(n); n.parentNode = this; const idx = ref ? this.childNodes.indexOf(ref) : -1; if (idx >= 0) this.childNodes.splice(idx, 0, n); else this.childNodes.push(n); return n; }
  insertAdjacentElement(_, n) { const p = this.parentNode; p.childNodes.splice(p.childNodes.indexOf(this) + 1, 0, n); n.parentNode = p; }
  remove() { this.parentNode.childNodes.splice(this.parentNode.childNodes.indexOf(this), 1); this.parentNode = null; }
  removeChild(n) { n.remove(); }
  set textContent(v) { this.childNodes = []; if (this.nodeType === 3) this.nodeValue = v; else if (v) this.appendChild(textNode(v)); }
  get textContent() { return this.nodeType === 3 ? this.nodeValue : this.childNodes.map(n => n.textContent).join(''); }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return this.attrs[k] ?? null; }
  hasAttribute(k) { return k in this.attrs; }
  removeAttribute(k) { delete this.attrs[k]; }
  contains(n) { return this === n || this.childNodes.some(c => c.contains(n)); }
  matches(s) {
    if (s.startsWith('[') && s.endsWith(']')) { const m = s.slice(1, -1).split('='); return m.length === 2 ? this.getAttribute(m[0]) === m[1].replace(/^"|"$/g, '') : this.hasAttribute(m[0]); }
    return s.split('.').filter(Boolean).every(c => this.classList.contains(c));
  }
  closest(s) { return this.matches(s) ? this : this.parentNode?.closest(s); }
  querySelector(s) { return this.querySelectorAll(s)[0] || null; }
  querySelectorAll(s) { const out = []; for (const c of this.children) { if (c.matches(s)) out.push(c); out.push(...c.querySelectorAll(s)); } return out; }
  addEventListener(k, f) { (this.listeners[k] ||= []).push(f); }
  removeEventListener(k, f) { const a = this.listeners[k]; if (!a) return; const i = a.indexOf(f); if (i >= 0) a.splice(i, 1); }
  dispatchEvent(e) { e.target = this; for (const f of this.listeners[e.type] || []) { f(e); if (e.stopped) break; } return !e.defaultPrevented; }
  focus() { doc.activeElement = this; } blur() { doc.activeElement = null; }
  getBoundingClientRect() { return { left: 10, top: 500, bottom: 520, height: 20 }; }
  get outerHTML() { return '<span>' + this.textContent + '</span>'; }
  cloneNode(deep) { const n = new El(this.nodeName, this.nodeType); n.nodeValue = this.nodeValue; n.attrs = { ...this.attrs }; n.className = this.className; n._value = this._value; if (deep) this.childNodes.forEach(c => n.appendChild(c.cloneNode(true))); return n; }
}
function textNode(s) { const n = new El('#text', 3); n.nodeValue = s; return n; }
function prefix(root, end, offset) {
  let stopped = false;
  function copy(n) {
    const c = n.cloneNode(false);
    if (n === end) {
      if (n.nodeType === 3) c.nodeValue = n.nodeValue.slice(0, offset);
      else n.childNodes.slice(0, offset).forEach(k => c.appendChild(k.cloneNode(true)));
      stopped = true; return c;
    }
    for (const k of n.childNodes) { if (stopped) break; c.appendChild(copy(k)); }
    return c;
  }
  return copy(root);
}
let currentRange = null;
const selection = { get rangeCount() { return currentRange ? 1 : 0; }, get anchorNode() { return currentRange?.startContainer; }, get focusNode() { return currentRange?.endContainer; }, getRangeAt() { return currentRange; }, removeAllRanges() { currentRange = null; }, addRange(r) { currentRange = r; } };
const doc = { body: new El('body'), activeElement: null, createElement: n => new El(n), createTextNode: textNode,
  execCommand() { return false; }, createRange() { return { selectNodeContents(n) { this.root = n; }, setStart(n, a) { this.startContainer = n; this.startOffset = a; }, setEnd(n, a) { this.endContainer = n; this.endOffset = a; }, cloneContents() { return prefix(this.root, this.endContainer, this.endOffset); }, collapse() {}, getBoundingClientRect() { return { left: 10, top: 500, bottom: 520, height: 20 }; } }; } };
let clock = 0, timers = [], tid = 0;
function advance(ms) { clock += ms; for (;;) { const due = timers.filter(t => t.at <= clock); if (!due.length) return; timers = timers.filter(t => t.at > clock); due.forEach(t => t.f()); } }
const context = vm.createContext({ commitOpenMention() {}, boardPopup: null, composerVoiceInput: false, voiceInputDismissed: false, recomputeVoiceInput() { context.voiceInput = !context.voiceInputDismissed && !!context.composerVoiceInput; }, cancelComposerFlush() {}, pumpComposerFlush() {}, bangMode: () => false, cexecSend: () => false, console, document: doc, Event: Evt, KeyboardEvent: Evt, MutationObserver: class { observe() {} disconnect() {} }, getComputedStyle: () => ({}), innerWidth: 1000, innerHeight: 800, wsT: k => k, setTimeout(f, ms) { const id = ++tid; timers.push({ id, at: clock + ms, f }); return id; }, clearTimeout(id) { timers = timers.filter(t => t.id !== id); } });
context.window = context; context.getSelection = () => selection; context.addEventListener = () => {}; context.removeEventListener = () => {};
vm.runInContext(require('./composer-note-source.cjs'), context);
vm.runInContext(fs.readFileSync(path.join(root, 'mention.js'), 'utf8'), context);
vm.runInContext(readAssetSource('wsdashboard', 'capsules.js'), context);
const C = context.WsCapsules;
const plain = v => JSON.parse(JSON.stringify(v));
function make(value = '') { const field = doc.body.appendChild(new El('textarea')); field.value = value; C.attach(field); return field; }
function key(field, key, opts = {}) { const e = new Evt('keydown', { key, ...opts }); field.wsc.editor.dispatchEvent(e); return e; }
function fn(name) { const src = readAssetSource('wsdashboard', 'dashboard.js'); const start = src.indexOf('  function ' + name + '('); assert.notEqual(start, -1, name); return src.slice(start, src.indexOf('\n  }', start) + 4); }

// Clipboard identity never transfers a Desktop capture without its PNG.
{
  const mime = 'application/x-wsc-capsules+json';
  const transfer = () => {
    const data = new Map();
    return { setData: (k, v) => data.set(k, v), getData: k => data.get(k) || '', clearData: k => data.delete(k) };
  };
  const dispatch = (field, type, dt) => {
    const event = new Evt(type, { clipboardData: dt });
    field.wsc.editor.dispatchEvent(event);
    assert(event.defaultPrevented);
  };
  const source = make('ordinary ');
  const privateRow = source.wsc.insertCapsule('capture', {
    anchor: '[capture:private-window-marker]', plain: 'private flattened note',
    capture: { card: 'window', image: 1, note: 'private note', context: { v: 1, source: 'main', nodes: ['private DOM'] } }
  });
  source.focus(); source.setSelectionRange(privateRow.start, privateRow.end);
  const only = transfer(); dispatch(source, 'copy', only);
  assert.equal(only.getData('text/plain'), '[capture:window]');
  assert.equal(only.getData(mime), '', 'window-only copy has no hidden rich payload');
  source.setSelectionRange(source.value.length, source.value.length);
  const frame = source.wsc.insertCapsule('capture', {anchor: '[capture:/view.html]', plain: 'old frame note', capture: {card: 'frame', path: '/view.html', image: 2, note: 'old note'}});
  source.wsc.insert('topic', 'review', 'review', {start: source.value.length, end: source.value.length});
  source.focus(); source.setSelectionRange(0, source.value.length);
  const copied = transfer(); dispatch(source, 'copy', copied);
  assert(copied.getData('text/plain').includes('ordinary '));
  assert(copied.getData('text/plain').includes('old frame note'));
  const rich = JSON.parse(copied.getData(mime));
  assert.equal(rich.ranges.length, 2, 'frame and topic remain rich');
  assert.equal(rich.ranges[0].payload.capture.card, 'frame');
  assert.equal(C.valid(rich.text, rich.ranges).length, 2, 'offsets follow the shorter inert window anchor');
  assert(!JSON.stringify(rich).includes('private'), 'neither private marker nor metadata escapes');
  const dest = make(); dest.focus(); dispatch(dest, 'paste', copied);
  assert.deepEqual(plain(dest.wsc.snapshot().map(r => r.kind)), ['capture', 'topic']);
  assert.equal(dest.wsc.snapshot()[0].payload.capture.note, 'old note');
  const notices = []; let forwarded = 0;
  source.addEventListener('wsc:clipboard-blocked', e => notices.push(e.detail.action));
  source.addEventListener('paste', () => { forwarded++; source.value = 'destructive forwarded listener'; });
  const before = source.value, rows = plain(source.wsc.snapshot());
  source.focus(); source.setSelectionRange(0, source.value.length);
  dispatch(source, 'cut', transfer());
  assert.equal(source.value, before); assert.deepEqual(plain(source.wsc.snapshot()), rows);
  const incoming = transfer();
  incoming.setData('text/plain', 'private flattened note');
  incoming.setData(mime, JSON.stringify({text: privateRow.payload.anchor, ranges: [{...privateRow, start: 0, end: privateRow.payload.anchor.length}]}));
  for (const raw of [false, true]) {
    if (raw) key(source, 'V', {ctrlKey: true, shiftKey: true, code: 'KeyV'});
    dispatch(source, 'paste', incoming);
    assert.equal(source.value, before); assert.deepEqual(plain(source.wsc.snapshot()), rows);
  }
  assert.equal(forwarded, 0, 'protected paste never reaches field listeners');
  assert.deepEqual(notices, ['cut', 'paste', 'paste']);
  const old = make('text ');
  old.wsc.insertCapsule('capture', frame.payload);
  old.focus(); old.setSelectionRange(0, old.value.length);
  const cut = transfer(); dispatch(old, 'cut', cut);
  assert.equal(old.value, ''); assert.equal(old.wsc.snapshot().length, 0, 'old frame Cut still removes');
  const note = make(); note.focus(); dispatch(note, 'paste', cut);
  assert.equal(note.wsc.snapshot()[0].payload.capture.image, 2, 'old rich paste remains valid');
}

require('./capsules-cases.cjs').tokens({ C, plain });

const f = make('Please /lrv'); f.focus();
f.wsc.insert('skill', 'lead-review', 'lead-review', { start: 7, end: 11 });
assert.equal(f.value, 'Please lead-review ');
assert.equal(f.wsc.editor.textContent, 'Please /lead-review ');
assert.equal(C.command(f), null, 'mid-text skill identity never invokes');
assert.deepEqual(plain(f.wsc.snapshot()), [{ start: 7, end: 18, kind: 'skill', id: 'lead-review', label: 'lead-review' }]);
assert.equal(f._value, f.value, 'native backing value is current for board clone snapshots');
f.setSelectionRange(18, 18); assert.equal(f.selectionStart, 18);
assert.equal(key(f, 'Backspace').defaultPrevented, true);
assert.equal(f.value, 'Please  ', 'one Backspace removes the whole capsule');
assert.equal(f.wsc.snapshot().length, 0);

f.value = '/lrv'; f.wsc.insert('skill', 'lead-review', 'lead-review', { start: 0, end: 4 });
assert.deepEqual(plain(C.command(f)), { name: 'lead-review', end: 11 });
f.value = ' ' + f.value;
assert.equal(C.command(f), null, 'even leading whitespace makes a capsule ordinary text');
f.setSelectionRange(1, 1); key(f, 'Delete'); assert.equal(f.value, '  ', 'Delete removes an adjacent capsule');
f.value = 'See #cux'; f.wsc.insert('topic', 'composer-ux', 'Composer UX', { start: 4, end: 8 });
assert.equal(f.value, 'See [composer-ux] '); assert.equal(f.wsc.editor.textContent, 'See #Composer UX ');
const saved = plain(f.wsc.snapshot()), draft = f.value;
f.value = ''; f.value = draft; f.wsc.restore(saved);
assert.deepEqual(plain(f.wsc.snapshot()), saved, 'local draft identity and labels restore');
f.setSelectionRange(6, 8); f.setRangeText('x', 6, 8, 'end');
assert.equal(f.value, 'See x ', 'programmatic partial selection replaces the complete capsule');
f.value = draft; f.wsc.restore(saved); f.setSelectionRange(17, 17);
const before = f.value; key(f, 'Backspace', { isComposing: true }); key(f, 'Backspace', { keyCode: 229 });
assert.equal(f.value, before, 'IME confirmation cannot delete a capsule');
// The fallback path also preserves plain insertion and newlines when execCommand is unavailable.
f.value = 'first'; f.setSelectionRange(5, 5); key(f, 'Enter', { shiftKey: true }); assert.equal(f.value, 'first\n');
f.wsc.editor.dispatchEvent(new Evt('paste', { clipboardData: { types: ['text/plain'], getData: () => '<b>plain</b>' } }));
assert.equal(f.value, 'first\n<b>plain</b>', 'paste remains plain text, never markup or capsule identity');
let forwarded = 0; f.addEventListener('keydown', () => forwarded++);
key(f, 'k', { ctrlKey: true, defaultPrevented: true }); assert.equal(forwarded, 0, 'an upstream keyboard owner is not invoked twice');
let composition = [];
f.addEventListener('input', e => composition.push(e.isComposing));
f.wsc.editor.dispatchEvent(new Evt('compositionstart'));
f.wsc.editor.dispatchEvent(new Evt('input'));
f.wsc.editor.dispatchEvent(new Evt('compositionend'));
assert.equal(composition.at(-1), true, 'IME input reaches owners without opening pickers');
// notify is the backing field's only input, not a duplicate: the native
// contenteditable event must stop before reaching ancestor input owners.
const inputsBefore = composition.length;
for (let i = 0; i < 30; i++) {
  const native = new Evt('input', { bubbles: true });
  f.wsc.editor.dispatchEvent(native);
  assert.equal(native.propagationStopped, true, 'native editor input cannot bubble alongside the forwarded input');
}
assert.equal(composition.length - inputsBefore, 30, 'one backing-field input per native edit');

// Browser-produced line blocks and filler breaks are text, not phantom lines.
f.wsc.editor.textContent = '';
const a = f.wsc.editor.appendChild(new El('div')); a.appendChild(textNode('first'));
const b = f.wsc.editor.appendChild(new El('div')); b.appendChild(new El('br'));
f.wsc.editor.dispatchEvent(new Evt('input')); assert.equal(f.value, 'first\n');
f.wsc.editor.textContent = ''; f.wsc.editor.appendChild(new El('br'));
f.wsc.editor.dispatchEvent(new Evt('input')); assert.equal(f.value, '');
function lines(values, tag = 'div') {
  f.wsc.editor.textContent = '';
  for (const value of values) {
    const line = f.wsc.editor.appendChild(new El(tag));
    line.appendChild(value ? textNode(value) : new El('br'));
  }
  f.wsc.editor.dispatchEvent(new Evt('input'));
}
lines(['first', '', 'last']); assert.equal(f.value, 'first\n\nlast', 'an interior blank block is never collapsed');
f.setSelectionRange(7, 7); assert.equal(f.selectionStart, 7, 'caret offsets include the blank block boundary');
f.wsc.editor.dispatchEvent(new Evt('paste', { clipboardData: { getData: () => 'X' } }));
assert.equal(f.value, 'first\n\nXlast', 'editing after an interior blank line preserves its position');
lines(['first', '', '', 'last']); assert.equal(f.value, 'first\n\n\nlast', 'consecutive blank blocks each retain a line boundary');
lines(['', '', 'last'], 'p'); assert.equal(f.value, '\n\nlast', 'leading blank paragraph lines are preserved');
lines(['first', 'last']); f.wsc.editor.firstChild.appendChild(new El('br'));
f.wsc.editor.dispatchEvent(new Evt('input')); assert.equal(f.value, 'first\nlast', 'a trailing caret filler does not add a phantom blank line');
f.wsc.editor.textContent = 'first'; f.wsc.editor.appendChild(new El('br')); f.wsc.editor.appendChild(new El('br'));
f.wsc.editor.dispatchEvent(new Evt('input')); assert.equal(f.value, 'first\n');
f.setSelectionRange(6, 6); assert.equal(f.selectionStart, 6, 'caret offsets use the original DOM, not a truncated filler-break clone');

// Phantom newline regression: trailing empty text nodes after caret-filler BR,
// leading empty text before DIV/P blocks, and empty render() DOM hygiene.
const emptyField = make('');
assert.equal(emptyField.wsc.editor.childNodes.length, 0, 'empty render leaves editor childless for :empty::before placeholder');
emptyField.value = 'abc';
assert.equal(emptyField.wsc.editor.childNodes.length, 1);
emptyField.value = '';
assert.equal(emptyField.wsc.editor.childNodes.length, 0, 'clearing text leaves editor childless again');

// [BR, Text("")] and [Text(""), BR] read as "".
emptyField.wsc.editor.textContent = '';
emptyField.wsc.editor.appendChild(new El('br'));
emptyField.wsc.editor.appendChild(textNode(''));
emptyField.wsc.editor.dispatchEvent(new Evt('input'));
assert.equal(emptyField.value, '', '[BR, Text("")] reads as empty string');

emptyField.wsc.editor.textContent = '';
emptyField.wsc.editor.appendChild(textNode(''));
emptyField.wsc.editor.appendChild(new El('br'));
emptyField.wsc.editor.dispatchEvent(new Evt('input'));
assert.equal(emptyField.value, '', '[Text(""), BR] reads as empty string');

// [Text("foo"), BR, Text("")] reads as "foo", not "foo\n".
emptyField.wsc.editor.textContent = '';
emptyField.wsc.editor.appendChild(textNode('foo'));
emptyField.wsc.editor.appendChild(new El('br'));
emptyField.wsc.editor.appendChild(textNode(''));
emptyField.wsc.editor.dispatchEvent(new Evt('input'));
assert.equal(emptyField.value, 'foo', '[Text("foo"), BR, Text("")] does not produce phantom newline');

// [Text(""), <div>hello</div>] and [Text(""), <p>hello</p>] read as "hello", not "\nhello".
for (const tag of ['div', 'p']) {
  emptyField.wsc.editor.textContent = '';
  emptyField.wsc.editor.appendChild(textNode(''));
  const blk = emptyField.wsc.editor.appendChild(new El(tag));
  blk.appendChild(textNode('hello'));
  emptyField.wsc.editor.dispatchEvent(new Evt('input'));
  assert.equal(emptyField.value, 'hello', `[Text(""), <${tag}>hello</${tag}>] does not produce leading phantom newline`);
}

// [<div>hello</div>, Text("")] reads as "hello", not "hello\n".
emptyField.wsc.editor.textContent = '';
const trailingBlk = emptyField.wsc.editor.appendChild(new El('div'));
trailingBlk.appendChild(textNode('hello'));
emptyField.wsc.editor.appendChild(textNode(''));
emptyField.wsc.editor.dispatchEvent(new Evt('input'));
assert.equal(emptyField.value, 'hello', '[<div>hello</div>, Text("")] does not produce trailing phantom newline');

// Trailing empty text node IS preserved after a capsule chip, and [chip, BR, Text("")] reads cleanly without phantom "\n".
const chipField = make('/lrv'); chipField.focus();
chipField.wsc.insert('skill', 'lead-review', 'lead-review', { start: 0, end: 4 });
chipField.value = 'lead-review';
assert.equal(chipField.wsc.editor.childNodes.at(-1).nodeType, 3, 'trailing text node kept after capsule chip');
assert.equal(chipField.wsc.editor.childNodes.at(-1).nodeValue, '', 'trailing text node after capsule chip is empty');
const trailingEmpty = chipField.wsc.editor.childNodes.pop();
chipField.wsc.editor.appendChild(new El('br'));
chipField.wsc.editor.appendChild(trailingEmpty);
chipField.wsc.editor.dispatchEvent(new Evt('input'));
assert.equal(chipField.value, 'lead-review', '[chip, BR, Text("")] reads cleanly without phantom newline');

// Chromium may clone the reconciled inline line span into a native block around
// an Enter filler BR. Readers unwrap inline ancestors only when they reach that
// block boundary, while a root-level line span after a capsule remains a real break.
function readFixture(build) {
  const field = make('');
  const editor = field.wsc.editor;
  build(editor);
  editor.dispatchEvent(new Evt('input'));
  return { field, editor };
}
function readAt(field, node, offset) {
  const range = doc.createRange();
  range.setStart(node, offset); range.setEnd(node, offset);
  selection.removeAllRanges(); selection.addRange(range);
  return field.selectionStart;
}
function lineSpan() { const span = new El('span'); span.setAttribute('class', 'wsmd-line'); return span; }
function markerSpan() { const span = new El('span'); span.setAttribute('class', 'wsmd-marker'); return span; }
function appendText(el, value) { el.appendChild(textNode(value)); return el; }
function appendBlock(root, tag, child) { const block = root.appendChild(new El(tag)); block.appendChild(child); return block; }

{
  let nodes;
  const fixture = readFixture(editor => {
    appendText(editor.appendChild(new El('span')), 'abc');
    const block = appendBlock(editor, 'div', lineSpan());
    const br = block.firstChild.appendChild(new El('br'));
    nodes = { block, line: block.firstChild, br };
  });
  assert.equal(fixture.field.value, 'abc\n', 'cloned line span filler BR adds only the DIV boundary');
  for (const [node, offset] of [[nodes.block, 0], [nodes.line, 0], [nodes.br, 0], [nodes.line, 1], [nodes.block, 1]]) {
    assert.equal(readAt(fixture.field, node, offset), 4, 'cloned line span endpoint stays at the boundary');
  }
}

for (const tag of ['div', 'p']) {
  const fixture = readFixture(editor => {
    appendText(editor.appendChild(new El('span')), 'abc');
    const outer = lineSpan();
    const inner = tag === 'div' ? markerSpan() : outer;
    if (tag === 'div') outer.appendChild(inner);
    inner.appendChild(new El('br'));
    appendBlock(editor, tag, outer);
  });
  assert.equal(fixture.field.value, 'abc\n', `nested inline filler BR in ${tag.toUpperCase()} has one boundary`);
}

{
  const fixture = readFixture(editor => {
    appendText(editor.appendChild(new El('span')), 'abc');
    const line = lineSpan(); line.appendChild(new El('br')); line.appendChild(new El('br'));
    appendBlock(editor, 'div', line);
  });
  assert.equal(fixture.field.value, 'abc\n\n', 'two BRs inside a wrapped span preserve the second newline');
}

{
  const fixture = readFixture(editor => {
    const block = editor.appendChild(new El('div'));
    const line = block.appendChild(lineSpan()); appendText(line, 'hello'); line.appendChild(new El('br'));
    appendText(block.appendChild(new El('span')), 'world');
  });
  assert.equal(fixture.field.value, 'hello\nworld', 'meaningful sibling prevents the trailing BR exemption');
}

{
  const fixture = readFixture(editor => {
    const block = editor.appendChild(new El('div'));
    const line = block.appendChild(lineSpan()); appendText(line, 'hello'); line.appendChild(new El('br'));
    const pin = block.appendChild(new El('span')); pin.setAttribute('data-wsc-pin', '1');
    block.appendChild(textNode(''));
  });
  assert.equal(fixture.field.value, 'hello', 'ignored siblings leave a wrapped trailing BR as filler');
}

{
  const fixture = readFixture(editor => {
    const line = editor.appendChild(lineSpan()); appendText(line, 'see ');
    const capsule = line.appendChild(new El('span'));
    capsule.setAttribute('data-wsc-kind', 'topic'); capsule.setAttribute('data-wsc-id', 't1'); capsule.setAttribute('data-wsc-label', 't1');
    line.appendChild(new El('br'));
  });
  assert.equal(fixture.field.value, 'see [t1]\n', 'root-level capsule line BR remains a real newline');
}

// beforeinput forwarding from editor to backing field preserves inputType/data/isComposing and preventDefault().
const seenBeforeInput = [];
emptyField.addEventListener('beforeinput', e => {
  seenBeforeInput.push({ inputType: e.inputType, data: e.data, isComposing: e.isComposing });
  if (e.inputType === 'insertParagraph') e.preventDefault();
});
const bi1 = new Evt('beforeinput', { inputType: 'insertParagraph', data: null, isComposing: false, bubbles: true, cancelable: true });
emptyField.wsc.editor.dispatchEvent(bi1);
assert.equal(bi1.propagationStopped, true, 'native editor beforeinput stops propagation');
assert.equal(bi1.defaultPrevented, true, 'canceling forwarded beforeinput cancels native editor beforeinput');
const bi2 = new Evt('beforeinput', { inputType: 'insertCompositionText', data: '녕', isComposing: true, bubbles: true, cancelable: true });
emptyField.wsc.editor.dispatchEvent(bi2);
assert.equal(bi2.defaultPrevented, false, 'non-prevented beforeinput remains allowed');
assert.deepEqual(seenBeforeInput, [
  { inputType: 'insertParagraph', data: null, isComposing: false },
  { inputType: 'insertCompositionText', data: '녕', isComposing: true },
]);

// upsert() fast path: unchanged anchor mutates the existing .wsc-capsule node in place
// without wiping editor.textContent or dispatching synthetic input; anchor change renders once.
{
  const upField = make('Prefix ');
  const editor = upField.wsc.editor;
  let editorRebuilds = 0;
  const textDesc = Object.getOwnPropertyDescriptor(El.prototype, 'textContent');
  Object.defineProperty(editor, 'textContent', {
    configurable: true,
    get() { return textDesc.get.call(this); },
    set(v) { if (v === '') editorRebuilds++; textDesc.set.call(this, v); }
  });
  let upInputs = 0;
  const upChanges = [];
  upField.addEventListener('input', () => upInputs++);
  upField.addEventListener('wsc:change', e => upChanges.push(plain(e.detail)));

  upField.wsc.upsert('answer', '7', { label: '(7)=note', anchor: '(7)=note', plain: '(7)=note a', answer: { id: '7', answer: '', note: 'a' } });
  const origChip = editor.querySelectorAll('.wsc-capsule').find(n => n.getAttribute('data-wsc-kind') === 'answer' && n.getAttribute('data-wsc-key') === '7');
  assert.ok(origChip, 'initial answer capsule exists');

  editorRebuilds = 0; upInputs = 0; upChanges.length = 0;
  upField.wsc.upsert('answer', '7', { label: '(7)=note', anchor: '(7)=note', plain: '(7)=note ab', answer: { id: '7', answer: '', note: 'ab' } });
  const sameChip = editor.querySelectorAll('.wsc-capsule').find(n => n.getAttribute('data-wsc-kind') === 'answer' && n.getAttribute('data-wsc-key') === '7');
  assert.equal(editorRebuilds, 0, 'unchanged-anchor upsert does not clear/rebuild editor DOM');
  assert.equal(sameChip, origChip, 'unchanged-anchor upsert preserves exact .wsc-capsule DOM node identity');
  assert.equal(JSON.parse(origChip.getAttribute('data-wsc-payload')).answer.note, 'ab', 'DOM data-wsc-payload updated in place');
  assert.equal(upField.wsc.ordered().find(r => r.kind === 'answer' && r.key === '7').payload.answer.note, 'ab', 'ordered snapshot payload updated');
  assert.equal(upInputs, 0, 'unchanged-anchor upsert dispatches zero synthetic input events');
  assert.equal(upChanges.length, 1, 'unchanged-anchor upsert still emits wsc:change');
  assert.equal(upChanges[0].action, 'update');
  assert.equal(upChanges[0].updated.length, 1);

  // Label change with unchanged anchor and selector-hostile key updates data-wsc-label and textContent in place.
  const hostileKey = 'topic"1[x]';
  upField.wsc.upsert('topic-note', hostileKey, { label: '[topic"1[x]] first', anchor: '[note:topic"1[x]]', plain: '[topic"1[x]] first', topic: hostileKey, note: 'first' });
  const origTopicChip = editor.querySelectorAll('.wsc-capsule').find(n => n.getAttribute('data-wsc-kind') === 'topic-note' && n.getAttribute('data-wsc-key') === hostileKey);
  assert.ok(origTopicChip, 'topic-note capsule with selector-hostile key exists');

  editorRebuilds = 0; upInputs = 0; upChanges.length = 0;
  upField.wsc.upsert('topic-note', hostileKey, { label: '[topic"1[x]] second', anchor: '[note:topic"1[x]]', plain: '[topic"1[x]] second', topic: hostileKey, note: 'second' });
  const sameTopicChip = editor.querySelectorAll('.wsc-capsule').find(n => n.getAttribute('data-wsc-kind') === 'topic-note' && n.getAttribute('data-wsc-key') === hostileKey);
  assert.equal(editorRebuilds, 0, 'label-change with unchanged anchor does not rebuild editor DOM');
  assert.equal(sameTopicChip, origTopicChip, 'label-change preserves exact .wsc-capsule DOM node identity');
  assert.equal(origTopicChip.getAttribute('data-wsc-label'), '[topic"1[x]] second', 'data-wsc-label updated in place');
  assert.equal(origTopicChip.textContent, '[topic"1[x]] second', 'capsule textContent updated in place');
  assert.equal(upInputs, 0, 'label-change with unchanged anchor dispatches zero synthetic input events');
  assert.equal(upChanges.length, 1, 'label-change emits wsc:change');
  // Native editor input reads back the updated label and payload from the mutated DOM node.
  editor.dispatchEvent(new Evt('input'));
  const readBack = upField.wsc.ordered().find(r => r.kind === 'topic-note' && r.key === hostileKey);
  assert.equal(readBack.label, '[topic"1[x]] second', 'read() sees updated data-wsc-label');
  assert.equal(readBack.payload.note, 'second', 'read() sees updated data-wsc-payload');

  // Anchor change (e.g. switching option on a card) performs at most one render().
  editorRebuilds = 0; upInputs = 0; upChanges.length = 0;
  upField.wsc.upsert('answer', '7', { label: '(7)=a', anchor: '(7)=a', plain: '(7)=a ab', answer: { id: '7', answer: 'a', note: 'ab' } });
  assert.equal(editorRebuilds, 1, 'anchor-change upsert performs exactly one render(), not two');
  assert.equal(upInputs, 1, 'anchor-change upsert dispatches one input event');
  assert.equal(upChanges.length, 1, 'anchor-change upsert emits wsc:change');
  assert.ok(upField.value.includes('(7)=a'), 'canonical text reflects updated anchor');
  assert.equal(upField.wsc.ordered().find(r => r.kind === 'answer' && r.key === '7').label, '(7)=a');

  // Unexpected DOM drift (missing chip node) falls back safely to a single render().
  const driftChip = editor.querySelectorAll('.wsc-capsule').find(n => n.getAttribute('data-wsc-kind') === 'answer' && n.getAttribute('data-wsc-key') === '7');
  driftChip.remove();
  editorRebuilds = 0; upInputs = 0; upChanges.length = 0;
  upField.wsc.upsert('answer', '7', { label: '(7)=a', anchor: '(7)=a', plain: '(7)=a abc', answer: { id: '7', answer: 'a', note: 'abc' } });
  assert.equal(editorRebuilds, 1, 'DOM drift fallback renders once');
  assert.equal(upChanges.length, 1, 'DOM drift fallback emits wsc:change');
  assert.ok(editor.querySelectorAll('.wsc-capsule').find(n => n.getAttribute('data-wsc-kind') === 'answer' && n.getAttribute('data-wsc-key') === '7'), 'DOM drift fallback restores capsule node');
}

// Topics and image-marker removal retain surrounding references and identities.
const imgText = '[Image #1] [a] [Image #2] [b]';
const rs = [{ start: 11, end: 14, kind: 'topic', id: 'a', label: 'A' }, { start: 26, end: 29, kind: 'topic', id: 'b', label: 'B' }];
// Derive the last range from its actual source offset to keep this fixture readable.
rs[1].start = imgText.indexOf('[b]'); rs[1].end = rs[1].start + 3;
const stripped = plain(C.stripMarkers(imgText, rs, [1, 2]));
assert.equal(stripped.text, '[a] [b]'); assert.deepEqual(stripped.ranges.map(r => [r.id, r.start, r.end]), [['a', 0, 3], ['b', 4, 7]]);

// Exercise the actual reusable listbox and topic-only Enter ownership.
const note = make('#cux'); note.focus(); let candidates = [{ id: 'composer-ux', label: 'Composer UX' }];
const popup = C.topicPicker(note, done => done(candidates)); let sends = 0;
note.addEventListener('keydown', e => { if (e.key === 'Enter') sends++; });
note.setSelectionRange(4, 4); popup.sync(); advance(100);
assert.equal(key(note, 'Enter').defaultPrevented, true);
assert.equal(note.value, '[composer-ux] '); assert.equal(sends, 0, 'picker Enter inserts and never submits');
note.value = '/lrv'; note.setSelectionRange(4, 4); popup.sync(); advance(100);
assert.equal(popup.key(new Evt('keydown', { key: 'Enter' })), false, 'notes have no slash picker');
note.isConnected = false; const beforeSweep = doc.body.querySelectorAll('.wsm-pop').length; C.sweep();
assert.equal(doc.body.querySelectorAll('.wsm-pop').length, beforeSweep - 1, 'removed notes release their body popup and resize listener');

// The actual command source uses the same caret contract and fuzzy ranking.
context.cmdSel = null; context.commandList = () => [{ name: 'lead-review' }, { name: 'compact' }];
vm.runInContext(fn('slashToken') + '\n' + fn('commandRows'), context);
assert.deepEqual(plain(context.slashToken('Please /lrv', 11)), { start: 7, end: 11, q: 'lrv' });
assert.equal(context.slashToken('Please /lrv next', 11), null);
assert.deepEqual(plain(context.commandRows(context.commandList(), 'lrv')).map(r => r.name), ['lead-review']);
context.commandList = () => []; assert.equal(context.slashToken('/lrv', 4), null);

// The real composer submission functions keep structured commands separate.
vm.runInContext(fs.readFileSync(path.join(root, 'dashboard-bundles.js'), 'utf8'), context);
Object.assign(context, { ctext: f, cmdSel: null, sending: false, imgs: [], textFiles: [], binFiles: [], posted: [], warns: [], chips: {}, bmentions: [], closeRequests: [], stagedActions: [], validStagedActions: x => x || [], bselections: [], mpend: null, wpicks: [], wconsoles: [], voiceInput: false });
context.allNums = () => ({}); // Ordinary sends here have no image markers; image sends are guarded below.
context.sendText = () => f.value; context.followConvo = () => {}; context.noteWarn = s => context.warns.push(s); context.clearDraft = () => {}; context.grow = () => {}; context.clearMentions = () => {};
context.post = (route, body, done) => { context.posted.push(plain(body)); done(true, {}); };
context.composerComputerUseIntercept = () => false; context.topicNoteEntries = () => []; context.chipList = () => []; context.topicNotes = () => []; context.boardOwn = {}; context.boardFlushViewed = () => {}; context.clearTrash = () => {}; context.closeTopicNotes = () => {}; context.renderChips = () => {}; context.renderImgs = () => {};
context.inlineEditor = () => null;
context.inlineRows = kind => f.wsc.snapshot().filter(r => r.kind === kind);
// A message send goes through the outbox section; this fixture has no conversation.
Object.assign(context, { doc: { createElement: n => new El(n), querySelector: () => null }, q: () => [], dropImg: () => {}, release: () => {}, imgTrash: {}, imgSeq: 0, queueDraft: () => {}, saveDraft: () => {}, restoreHeld: () => {}, marker: n => '[Image #' + n + ']' });
const dashSrc = readAssetSource('wsdashboard', 'dashboard.js'), outbox = dashSrc.match(/\n  \/\/ --- outbox [^]*?\n  function outboxSync\([^]*?\n  \}\n/);
assert.ok(outbox, 'outbox section');
// Delivery rows use the shared spinner builder from this sibling fragment.
vm.runInContext(readAssetSource('wsdashboard', 'dashboard-animation.js'), context);
vm.runInContext(fn('submitCommand') + '\n' + fn('sendInlineCommand') + '\n' + ['composerWindowSendError', 'hasWindowCapture', 'windowCaptureProtectionReady', 'boundedCapture', 'captureBlock', 'captureSingleLine', 'captureSegment', 'sendMessageNow'].map(fn).join('\n') + '\n' + fn('sendMessage') + outbox[0], context);
Object.assign(context, { restoring: false, draftStore: null, draftDetached: false, preRouterEligible: () => false, persistOutbox: done => done(true) });
f.value = '/lrv'; f.wsc.insert('skill', 'lead-review', 'lead-review', { start: 0, end: 4 }); f.setRangeText('check [composer-ux]', f.value.length, f.value.length);
context.sendMessage(); assert.deepEqual(context.posted, [{ command: 'lead-review', args: 'check [composer-ux]' }]);
f.value = 'Please /lrv'; f.wsc.insert('skill', 'lead-review', 'lead-review', { start: 7, end: 11 });
context.sendMessage(); assert.equal(context.posted.at(-1).text, 'Please lead-review'); assert.equal('command' in context.posted.at(-1), false);
f.value = '/lrv'; f.wsc.insert('skill', 'lead-review', 'lead-review', { start: 0, end: 4 }); context.imgs = [{ n: 1 }]; const count = context.posted.length;
context.sendMessage(); assert.equal(context.posted.length, count); assert.equal(context.warns.at(-1), 'js.cmd.images');
context.imgs = []; const answers = [{ id: '12', answer: 'ok' }], topicNotes = [{ topic: 'other', value: 'note' }];
context.chipList = () => answers; context.topicNotes = () => topicNotes; context.bmentions = [{ topic: 'other', text: 'selection' }]; context.wpicks = [{ selector: '#x' }];
const heldGroup = { mentions: [{ topic: 'other', entry: 'e7', text: 'captured' }], comment: 'held memo', images: [] };
context.bselections = [heldGroup];
context.closeRequests = [{ topic: 'other', reason: '' }];
context.sendMessage(); assert.deepEqual(context.posted.at(-1), { command: 'lead-review', args: '' });
assert.equal(context.closeRequests.length, 1, 'a command leaves close requests held for a later message');
assert.equal(answers.length, 1); assert.equal(topicNotes.length, 1); assert.equal(context.bmentions.length, 1); assert.equal(context.wpicks.length, 1, 'command-only requests leave other components held for a later message');

assert.deepEqual(context.bselections, [heldGroup], 'command-only sends retain selection groups too');

// Candidate loading follows every unopened closed page of this selected session.
vm.runInContext(fn('capsuleTopics'), context);
(async () => {
  context.rid = 'selected'; context.shell = false; context.capsuleTopicLoad = null;
  context.region = () => ({ getAttribute: () => 'revision' });
  const topic = (id, label) => ({ getAttribute: () => id, querySelector: () => ({ label }) });
  context.paletteText = n => n.label; let from = 10, urls = [];
  context.boardQ = s => s.startsWith('button') ? [{ getAttribute: () => String(from) }] : [topic('open', 'Open label')];
  context.frag = html => ({ topics: [topic('closed-' + html, 'Closed label ' + html)], querySelector: () => html === '10' ? { getAttribute: () => '20' } : null });
  context.q = (_, n) => n.topics;
  context.fetch = async url => { urls.push(url); return { ok: true, json: async () => ({ html: url.split('=').at(-1) }) }; };
  const rows = await new Promise(resolve => context.capsuleTopics(resolve));
  assert.deepEqual(plain(rows), [{ id: 'open', label: 'Open label' }, { id: 'closed-10', label: 'Closed label 10' }, { id: 'closed-20', label: 'Closed label 20' }]);
  assert.deepEqual(urls, ['/s/selected/closed?from=10', '/s/selected/closed?from=20']);
  context.rid = ''; assert.deepEqual(plain(await new Promise(resolve => context.capsuleTopics(resolve))), []);
  assert.equal(urls.length, 2, 'no session issues no topic requests');
  {
    // Browser-faithful quirks: clearing children collapses a live Range inside the node to
    // (node, 0), and focusing a not-yet-active element fires its focus event synchronously.
    const textSet = Object.getOwnPropertyDescriptor(El.prototype, 'textContent').set;
    const focusFn = El.prototype.focus;
    Object.defineProperty(El.prototype, 'textContent', { configurable: true, get: Object.getOwnPropertyDescriptor(El.prototype, 'textContent').get, set(v) {
      const inside = currentRange && this.nodeType === 1 && (this.contains(currentRange.startContainer) || this.contains(currentRange.endContainer));
      textSet.call(this, v);
      if (inside) currentRange = { startContainer: this, startOffset: 0, endContainer: this, endOffset: 0 };
    } });
    El.prototype.focus = function () { const was = doc.activeElement === this; focusFn.call(this); if (!was) this.dispatchEvent(new Evt('focus')); };
    try {
      vm.runInContext(readAssetSource('wsdashboard', 'dashboard-voice-ptt.js'), context);
      const dom = field => { const r = currentRange; return r ? [r.startContainer, r.startOffset, r.endContainer, r.endOffset] : null; };
      const blurredLive = value => {
        const fld = make(value); fld.focus(); fld.setSelectionRange(5, 5);
        fld.wsc.editor.blur(); // blurred while the DOM Range stays inside the editor
        assert.ok(dom(fld) && fld.wsc.editor.contains(dom(fld)[0]), 'live unfocused range inside editor');
        return fld;
      };
      // capsules.js alone: blurred setRangeText -> programmatic focus lands after the insert.
      const a = blurredLive('hello world');
      a.setRangeText(' foo', 5, 5, 'end');
      a.focus();
      assert.deepEqual([a.selectionStart, a.selectionEnd], [9, 9], 'caret after inserted text, not 0');
      assert.equal(a.value, 'hello foo world');
      // The selected DOM point maps to the same offset.
      const d = dom(a);
      assert.ok(d, 'a live DOM range exists');
      assert.equal(d[0].nodeType, 3, 'DOM selection sits in a text node, not the editor element');
      assert.ok(a.wsc.editor.contains(d[0]) && d[0] !== a.wsc.editor, 'text node is inside the editor');
      assert.deepEqual([d[1], d[3]], [9, 9], 'DOM selection is collapsed at the same offset as the caret');
      assert.equal(d[2], d[0], 'range ends in the same node it starts in');
      // A selection outside the editor survives a blurred render untouched.
      const outside = doc.body.appendChild(new El('p')); const own = textNode('x'); outside.appendChild(own);
      const b = make('abc'); currentRange = { startContainer: own, startOffset: 0, endContainer: own, endOffset: 1 };
      b.setRangeText('Z', 0, 0, 'end');
      assert.equal(currentRange.startContainer, own, 'outside selection untouched');
      // A real user focus still reads the caret from the DOM.
      const c = make('abcdef'); c.focus(); c.wsc.editor.blur();
      const tn = c.wsc.editor.childNodes[0]; currentRange = { startContainer: tn, startOffset: 3, endContainer: tn, endOffset: 4 };
      c.wsc.editor.focus();
      assert.deepEqual([c.selectionStart, c.selectionEnd], [3, 4], 'user focus updates caret from DOM');
      // dashboard-voice-ptt commitFinal over the same blurred flow.
      for (const [val, caret, text, want, exp] of [['hello world', 5, 'foo', 9, 'hello foo world'], ['', 0, 'hi', 2, 'hi'], ['ab', 2, ' yo ', 5, 'ab yo']]) {
        const v = make(val); v.focus(); v.setSelectionRange(caret, caret);
        const ctl = context.WsVoicePTT.createSpanController({ document: doc, ctext: v });
        ctl.captureCaret(); v.wsc.editor.blur();
        ctl.commitFinal(text);
        assert.equal(v.value, exp); assert.deepEqual([v.selectionStart, v.selectionEnd], [want, want], 'commitFinal caret at end of ' + JSON.stringify(text));
      }
      const e0 = make('keep'); e0.focus(); e0.setSelectionRange(2, 2);
      const ctl0 = context.WsVoicePTT.createSpanController({ document: doc, ctext: e0 }); ctl0.captureCaret(); e0.wsc.editor.blur(); ctl0.commitFinal('  ');
      assert.equal(e0.value, 'keep'); assert.deepEqual([e0.selectionStart, e0.selectionEnd], [2, 2], 'empty final keeps caret');
    } finally {
      Object.defineProperty(El.prototype, 'textContent', { configurable: true, get: Object.getOwnPropertyDescriptor(El.prototype, 'textContent').get, set: textSet });
      El.prototype.focus = focusFn;
    }
  }
  require('./capsules-cases.cjs').navigation({ make });
  require('./capsules-caret-cases.cjs').caretOrder({ make });
  // Inline pinned voice-input chip: pinned at child index 0, excluded from logical text/caret,
  // normalized out of pre-pin selections, and removable via Backspace at offset 0.
  {
    const pinField = make('');
    const pinEd = pinField.wsc.editor;
    const pin = doc.createElement('span');
    pin.className = 'vox-input-chip wsc-voice-pin';
    pin.setAttribute('contenteditable', 'false');
    pin.setAttribute('data-wsc-pin', 'voice');
    const pinBtn = doc.createElement('button');
    pinBtn.setAttribute('data-unvoice-input', '1');
    pin.appendChild(pinBtn);
    let removedCount = 0;
    const onRemove = () => { removedCount++; pinField.wsc.setPin(null); };

    pinField.wsc.setPin(pin, onRemove);
    assert.equal(pinEd.childNodes[0], pin, 'pin sits at child index 0');
    assert.equal(pinEd.getAttribute('data-empty'), '1', 'data-empty marks empty editor with pin');
    assert.equal(pinField.wsc.readDom().text, '', 'readDom excludes pinned badge');
    const pt0 = pinField.wsc.point(0);
    assert.equal(pt0[0], pinEd, 'point(0) targets editor');
    assert.equal(pt0[1], 1, 'point(0) lands after the pin');

    // Typing/inserting at offset 0 always inserts after the pinned badge.
    pinField.setRangeText('hello', 0, 0, 'end');
    assert.equal(pinEd.childNodes[0], pin, 'pin remains child 0 after insert at offset 0');
    assert.equal(pinEd.childNodes[1].nodeType, 3);
    assert.equal(pinEd.childNodes[1].nodeValue, 'hello');
    assert.equal(pinField.wsc.readDom().text, 'hello');
    assert.equal(pinEd.getAttribute('data-empty'), null, 'data-empty clears once text exists');

    // A stray mutation before pinEl is pushed back behind index 0 on input.
    const stray = textNode('! ');
    pinEd.insertBefore(stray, pin);
    pinEd.dispatchEvent(new Evt('input'));
    assert.equal(pinEd.childNodes[0], pin, 'input re-pins badge strictly to child 0');
    assert.equal(pinField.value, '! hello');

    // Clicking or selecting before the pin clamps caret to logical offset 0 (after pin).
    pinField.focus();
    currentRange = { startContainer: pinEd, startOffset: 0, endContainer: pinEd, endOffset: 0 };
    pinEd.dispatchEvent(new Evt('click', { target: pin }));
    assert.equal(currentRange.startContainer, pinEd.childNodes[1], 'caret clamps into text node');
    assert.equal(currentRange.startOffset, 0, 'caret clamps to offset 0 after pin');

    // Clicking the remove button inside pin does not fight or crash selection normalization.
    pinEd.dispatchEvent(new Evt('click', { target: pinBtn }));

    // Backspace when caret is at [1, 1] does not remove pin; Backspace at [0, 0] removes pin cleanly without deleting text.
    pinField.setSelectionRange(1, 1);
    const bsMid = key(pinField, 'Backspace');
    assert.equal(bsMid.defaultPrevented, false);
    assert.equal(removedCount, 0);

    pinField.setSelectionRange(0, 0);
    const bs0 = key(pinField, 'Backspace');
    assert.equal(bs0.defaultPrevented, true, 'Backspace at offset 0 intercepts to remove pin');
    assert.equal(removedCount, 1);
    assert.equal(pinEd.childNodes[0].nodeType, 3, 'pin removed from DOM');
    assert.equal(pinField.value, '! hello', 'text after pin survives Backspace removal');

    // Re-pinning on empty editor hides data-empty while live [data-voice-span] is present.
    pinField.value = '';
    pinField.wsc.setPin(pin, onRemove);
    assert.equal(pinEd.getAttribute('data-empty'), '1');
    const vspan = doc.createElement('span');
    vspan.setAttribute('data-voice-span', 'listening');
    pinEd.appendChild(vspan);
    pinField.wsc.syncEmpty();
    assert.equal(pinEd.getAttribute('data-empty'), null, 'data-voice-span suppresses empty placeholder');
    vspan.remove();
    pinField.wsc.syncEmpty();
    assert.equal(pinEd.getAttribute('data-empty'), '1');

    // WsMdEditor reconciliation preserves pin at child 0.
    const origFrag = doc.createDocumentFragment;
    doc.createDocumentFragment = () => {
      const f = new El('#fragment', 11);
      return f;
    };
    const origAppend = El.prototype.appendChild;
    El.prototype.appendChild = function (n) {
      if (n && n.nodeType === 11) { n.childNodes.slice().forEach(c => origAppend.call(this, c)); return n; }
      return origAppend.call(this, n);
    };
    try {
      vm.runInContext(fs.readFileSync(path.join(root, 'md-parser.js'), 'utf8'), context);
      vm.runInContext(fs.readFileSync(path.join(root, 'md-editor.js'), 'utf8'), context);
      const mdCtl = context.WsMdEditor.attach(pinEd, {});
      mdCtl.reconcile();
      assert.equal(pinEd.childNodes[0], pin, 'empty markdown reconcile keeps pin at child 0');
      pinField.value = '**bold**';
      mdCtl.reconcile();
      assert.equal(pinEd.childNodes[0], pin, 'markdown render keeps pin at child 0');
      assert.equal(pinField.wsc.readDom().text, '**bold**', 'markdown + pin reads logical text cleanly');
      pinField.value = '';
      mdCtl.reconcile();
      assert.equal(pinEd.childNodes[0], pin, 'clearing back to empty preserves pin at child 0');
      assert.equal(pinEd.getAttribute('data-empty'), '1', 'data-empty restores after clearing back to empty');
      mdCtl.detach();
    } finally {
      doc.createDocumentFragment = origFrag;
      El.prototype.appendChild = origAppend;
    }
  }
  console.log('capsules: token, fuzzy, atomic DOM/caret, IME, drafts, notes, command wire, attachments and closed pagination passed');
})().catch(e => { console.error(e); process.exitCode = 1; });

// Detaching is an explicit owner operation; stale handles cannot alter a reattach.
{
  const savedObserver = context.MutationObserver;
  const selectionListeners = new Set(), observers = [], frames = new Map();
  let cancelledFrames = 0, frameID = 0;
  doc.addEventListener = (type, fn) => { if (type === 'selectionchange') selectionListeners.add(fn); };
  doc.removeEventListener = (type, fn) => { if (type === 'selectionchange') selectionListeners.delete(fn); };
  context.MutationObserver = class {
    constructor(fn) { this.fn = fn; this.disconnected = false; observers.push(this); }
    observe() {}
    disconnect() { this.disconnected = true; }
  };
  context.requestAnimationFrame = fn => { frames.set(++frameID, fn); return frameID; };
  context.cancelAnimationFrame = id => { frames.delete(id); cancelledFrames++; };
  const field = doc.createElement('textarea'); doc.body.appendChild(field);
  field.value = 'native retained value';
  const originalFocus = field.focus, originalSelection = field.setSelectionRange;
  const before = Object.getOwnPropertyDescriptor(field, 'value');
  const first = context.WsCapsules.attach(field);
  assert.equal(selectionListeners.size, 1);
  const oldEditor = first.editor;
  first.revealCaret();
  const staleFrame = [...frames.values()][0];
  const staleInput = (oldEditor.listeners.input || [])[0];
  let lateComposition = 0;
  field.addEventListener('compositionupdate', () => lateComposition++);
  oldEditor.dispatchEvent(new Evt('compositionstart'));
  oldEditor.dispatchEvent(new Evt('compositionupdate'));
  field.value = 'kept after rich editing';
  assert.equal(first.detach(), true);
  assert.equal(selectionListeners.size, 0);
  assert.equal(observers[0].disconnected, true);
  assert.equal(frames.size, 0);
  assert.equal(cancelledFrames, 1);
  assert.equal(field.value, 'kept after rich editing');
  assert.equal(field.wsc, undefined);
  assert.equal(field.focus, originalFocus);
  assert.equal(field.setSelectionRange, originalSelection);
  assert.deepEqual(Object.getOwnPropertyDescriptor(field, 'value'), before);
  assert.equal(field.classList.contains('wsc-backing'), false);
  assert.equal(oldEditor.parentNode, null);
  assert.equal((oldEditor.listeners.input || []).length, 0);
  const second = context.WsCapsules.attach(field);
  assert.equal(selectionListeners.size, 1);
  field.value = 'second owner';
  observers[0].fn();
  if (staleFrame) staleFrame();
  if (staleInput) staleInput(new Evt('input'));
  first.restore([]); first.revealCaret();
  advance(0);
  assert.equal(lateComposition, 0, 'queued callbacks cannot reach a new field owner');
  assert.equal(first.detach(), false);
  assert.equal(field.wsc, second);
  assert.equal(field.value, 'second owner');
  assert.equal(second.editor.parentNode, doc.body);
  assert.equal(second.detach(), true);
  assert.equal(second.detach(), false);
  assert.equal(selectionListeners.size, 0);
  assert.equal(observers[1].disconnected, true);
  field.remove();
  context.MutationObserver = savedObserver;
  delete context.requestAnimationFrame; delete context.cancelAnimationFrame;
  delete doc.addEventListener; delete doc.removeEventListener;
}
