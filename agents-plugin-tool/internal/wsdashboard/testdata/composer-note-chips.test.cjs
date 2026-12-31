// Offline contract for the production board-input/chip synchronization path.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { readAssetSource } = require('./asset-source.cjs');
const source = readAssetSource('wsdashboard', 'dashboard.js');
function func(name) {
  const match = source.match(new RegExp('\\n  function ' + name + '\\([^\\n]*\\{[^\\n]*\\}\\n|\\n  function ' + name + '\\([\\s\\S]*?\\n  \\}\\n'));
  assert(match, 'missing production function ' + name);
  return match[0];
}
let rebuilds = 0;
class El {
  constructor(tag = 'span') { this.tagName = tag; this.childNodes = []; this.attrs = {}; this.listeners = {}; }
  appendChild(node) { node.parentNode = this; this.childNodes.push(node); return node; }
  removeChild(node) {
    assert.equal(node.parentNode, this);
    this.childNodes.splice(this.childNodes.indexOf(node), 1);
    node.parentNode = null;
    return node;
  }
  get children() { return this.childNodes.filter(n => n.tagName !== '#text'); }
  get firstChild() { return this.childNodes[0]; }
  set textContent(value) { if (this === strip) rebuilds++; this.childNodes = []; if (value) this.appendChild(text(value)); }
  get textContent() { return this.tagName === '#text' ? this.nodeValue : this.childNodes.map(n => n.textContent).join(''); }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  removeAttribute(k) { delete this.attrs[k]; }
  hasAttribute(k) { return k in this.attrs; }
  getAttribute(k) { return this.attrs[k] ?? null; }
  querySelectorAll(selector) {
    const matches = n => selector[0] === '.' ? (n.className || '').split(' ').includes(selector.slice(1)) : selector.slice(1, -1) in n.attrs;
    return this.children.flatMap(n => (matches(n) ? [n] : []).concat(n.querySelectorAll(selector)));
  }
  querySelector(s) { return this.querySelectorAll(s)[0] || null; }
  addEventListener(k, fn) { this.listeners[k] = fn; }
  focus() { doc.activeElement = this; }
  setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; }
}
function text(value) { const n = new El('#text'); n.nodeValue = value; return n; }
const strip = new El('div'), note = { value: 'first' }, topic = { value: 'topic first', getAttribute() { return 'topic-1'; } };
let answer = '';
const item = {
  getAttribute() { return '7'; }, hasAttribute() { return false; },
  querySelector(s) { return s.startsWith('.opt') && answer ? { getAttribute() { return answer; } } : null; }
};
const doc = { createElement: tag => new El(tag), createTextNode: text, activeElement: null };
const context = vm.createContext({ doc, TextEncoder, wsT: k => k, cimgs: null, window: {},
  $: id => id === 'cchips' ? strip : null,
  q: (s, el) => el.querySelectorAll(s), region: () => true,
  boardQ: () => [item],
  queueDraft() {}, effectJump() {}
});
vm.runInContext(readAssetSource('wswhiteboard', 'board-popup-composer.js'), context);
function syncNotes() {
  context.window.WsBoardNotes.set('item:7', { note: note.value });
  context.window.WsBoardNotes.set('topic:topic-1', { note: topic.value });
}
syncNotes();
// Use the real state owners, reader, synchronization and complete renderer.
const composer = source.slice(source.indexOf('  // --- composer:'), source.indexOf('  function selectionNote('));
vm.runInContext(composer + func('topicNotes') + func('topicNoteEntries') + '\nfunction selectionNote() {}', context);
context.closeRequests.push({ topic: 'close-me', reason: 'keep focus' });
context.bmentions.push({ topic: 'reference', text: 'retained reference' });
context.syncChips();
const original = strip.children.slice(), itemText = original[0].querySelector('.anote').firstChild, topicText = original[1].querySelector('.anote').firstChild;
const reason = strip.querySelector('[data-close-reason]');
reason.focus(); reason.setSelectionRange(2, 4);
const before = rebuilds;
for (let i = 0; i < 50; i++) {
  note.value += '가'; topic.value += '한'; syncNotes();
  context.syncChips();
  assert.deepEqual(strip.children, original, 'all chip nodes survive note input');
}
assert.equal(rebuilds, before, 'unchanged chip set never clears the strip');
assert.equal(original[0].querySelector('.anote').firstChild, itemText, 'update the existing text node');
assert.equal(itemText.nodeValue, note.value);
assert.equal(topicText.nodeValue, topic.value);
assert.equal(doc.activeElement, reason);
assert.deepEqual([reason.selectionStart, reason.selectionEnd], [2, 4]);
context.syncChips(); assert.equal(rebuilds, before, 'input/change with identical values is a no-op');
answer = 'ok'; context.syncChips();
assert.equal(original[0].childNodes[1].nodeValue, ' ok', 'answer changes remain visible');
assert.equal(rebuilds, before);
note.value = ''; topic.value = '  '; answer = ''; syncNotes(); context.syncChips();
assert.equal(strip.querySelector('[data-unchip]'), null, 'clearing a note removes its chip');
assert.equal(strip.querySelector('[data-tchip]'), null, 'whitespace-only topic notes have no chip');
assert.equal(context.bmentions.length, 1, 'references remain held');
note.value = 'new'; topic.value = 'new topic'; syncNotes(); context.syncChips();
assert.equal(strip.querySelector('[data-unchip]').getAttribute('data-unchip'), '7');
assert.equal(strip.querySelector('[data-tchip]').getAttribute('data-tchip'), 'topic-1');
assert.equal(context.chipList()[0].note, 'new', 'send/draft state stays synchronous');
assert.equal(context.topicNotes()[0].value, 'new topic');
// Exercise registration, head-only replacement, delivery and a session swap
// with the real composer, session lifetime and empty-outbox paths.
function testStampComposer() {
  const root = new El(), marker = new El(), section = new El(), label = new El();
  const field = new El('textarea'), chips = new El(), live = new El(), notices = [], held = [];
  const document = Object.assign(new El(), doc, { activeElement: null,
    removeEventListener(k, f) { if (this.listeners[k] === f) delete this.listeners[k]; } });
  const stamps = new El(), drafts = [];
  const nodes = { ctext: field, cchips: chips, rsbadges: stamps, composer: new El(), 'topic-61': section };
  field.isConnected = chips.isConnected = stamps.isConnected = true;
  chips.hidden = stamps.hidden = true;
  root.setAttribute('data-rid', 'r');
  root.setAttribute('data-board-incarnation', '');
  section.setAttribute('data-topic', 'a');
  section.classList = { contains: () => false };
  section.querySelector = s => s.endsWith('.tname') ? label : null;
  label.textContent = 'A <topic>';
  function header(committed) {
    const b = new El('button');
    b.setAttribute('data-stamp-committed', committed);
    b.hidden = committed === 'off';
    b.disabled = committed === 'on';
    b.matches = s => s === 'button.wb-topic-rubber-stamp';
    b.closest = s => s === 'section.topic[data-topic]' ? section : null;
    return b;
  }
  function failure(id, reason) {
    const row = live.appendChild(new El());
    row.setAttribute('data-stamp-failure', id);
    row.setAttribute('data-stamp-topic', 'a');
    row.setAttribute('data-stamp-reason', reason);
    return row;
  }
  failure('initial', 'unconfirmed');
  let button = header('off'), scans = 0, closed = 0;
  const host = vm.createContext({ doc: document, root, TextEncoder, rid: 'r', boardIncarnation: '',
    window: { WsToast: { show(message, opts) {
      notices.push(message);
      return { close() { closed++; opts.onClose(); } };
    } } }, wsT: k => k, gIcon: () => new El('svg'), $: id => nodes[id],
    q: (s, el) => s === '.held .rs-cap' ? held : el.querySelectorAll(s),
    region: name => name === 'convlive' ? live : { querySelector: () => marker },
    boardQ: () => { scans++; return [button]; }, inBoard: el => el === button,
    boardAfterApply: [], outbox: [], hideComposer: false, cimgs: null,
    queueDraft() { drafts.push(Array.from(host.stagedActions, a => ({ ...a }))); }
  });
  vm.runInContext(readAssetSource('wsdashboard', 'dashboard-session-scope.js') +
    func('boardApplied') + func('outboxSync') + composer + func('topicNoteEntries'), host);
  const click = (changes = {}) => document.listeners['wb-topic-rubber-stamp']({ target: button,
    detail: { rid: 'r', incarnation: '', topic: 'a', on: true, ...changes } });
  const pending = () => button.getAttribute('data-stamp-pending');
  assert.equal(button.hidden, false);
  assert.equal(button.title, 'js.wb.stamp.enable');
  assert.deepEqual(notices, ['A <topic> · js.wb.stamp.unconfirmed']);
  click({ rid: 'old' }); click({ incarnation: null }); click({ on: false });
  assert.equal(host.stagedActions.length, 0);
  const action = { kind: 'topic_rubber_stamp', topic: 'a', on: true };
  const valid = host.validStagedActions([action, { ...action, on: false }, { ...action, on: 1 },
    { ...action, incarnation: 'old' }, { ...action, topic: 'a\n' }, { ...action, kind: 'unknown' }]);
  assert.deepEqual(Array.from(valid, a => a.on), [false]);
  click();
  assert.equal(pending(), 'staged-on');
  assert.equal(chips.hidden, true, 'staging alone reserves no chips row');
  assert.equal(chips.children.length, 0);
  assert.equal(stamps.hidden, false);
  assert.equal(button.getAttribute('data-stamp-committed'), 'off');
  const staged = stamps.firstChild, name = staged.querySelector('.rs-cap-topic');
  const remove = staged.querySelector('[data-remove-action]');
  assert.equal(name.textContent, label.textContent);
  assert.equal(name.title, label.textContent);
  assert.equal(remove.getAttribute('data-remove-action'), 'a');
  const before = scans;
  host.renderChips(); host.outboxSync();
  assert.equal(scans, before);
  button = header('off');
  const oldTitle = label.textContent;
  label.textContent = 'Renamed <topic> & details';
  document.activeElement = remove;
  host.boardApplied();
  assert.equal(pending(), 'staged-on');
  assert.equal(stamps.firstChild, staged);
  assert.equal(staged.querySelector('[data-remove-action]'), remove);
  assert.equal(document.activeElement, remove);
  assert.equal(name.textContent, label.textContent);
  assert.equal(name.title, label.textContent);
  assert.equal(remove.getAttribute('aria-label'), 'js.wb.stamp.unstage · ' + label.textContent);
  assert.deepEqual(drafts.at(-1), [{ ...action, title: label.textContent }]);
  const queued = drafts.length;
  host.boardApplied();
  assert.equal(drafts.length, queued, 'unchanged board does not queue another draft');

  // A second restored action and a focused ordinary chip survive toggling a.
  host.stagedActions = host.validStagedActions([...host.stagedActions, { ...action, topic: 'b' }]);
  host.closeRequests.push({ topic: 'other', reason: 'retained' });
  host.renderChips();
  assert.equal(stamps.firstChild, staged);
  const other = stamps.children[1], reason = chips.querySelector('[data-close-reason]');
  assert.equal(other.getAttribute('data-stamp-topic'), 'b');
  assert.equal(chips.hidden, false);
  document.activeElement = reason;
  reason.setSelectionRange(1, 4);
  click();
  assert.equal(pending(), null);
  assert.equal(stamps.firstChild, other);
  assert.equal(stamps.children.length, 1);
  assert.equal(stamps.hidden, false);
  assert.deepEqual(drafts.at(-1).map(a => a.topic), ['b']);
  click();
  assert.equal(stamps.firstChild, other);
  assert.equal(stamps.children.length, 2);
  assert.equal(chips.querySelector('[data-close-reason]'), reason);
  assert.equal(document.activeElement, reason);
  assert.deepEqual([reason.selectionStart, reason.selectionEnd], [1, 4]);
  click();
  host.removeStagedAction('b');
  assert.deepEqual(drafts.at(-1), []);
  assert.equal(stamps.children.length, 0);
  assert.equal(stamps.hidden, true);
  assert.equal(chips.hidden, false);
  document.activeElement = null;
  host.closeRequests.length = 0;
  host.renderChips();
  assert.equal(chips.hidden, true);
  label.textContent = oldTitle;
  function readOnly() {
    assert.equal(button.hidden, false);
    assert.equal(button.disabled, true);
    assert.equal(button.title, 'js.wb.stamp.active');
    assert.equal(button.getAttribute('aria-label'), button.title);
    assert.equal(pending(), null);
  }
  button = header('on');
  document.listeners['wb-topic-rubber-stamp-sync']();
  assert.equal(button.title, 'js.wb.stamp.disable');
  assert.equal(button.disabled, false);
  stamps.isConnected = false;
  host.boardApplied();
  click({ on: false });
  assert.equal(host.stagedActions.length, 0);
  readOnly();
  stamps.isConnected = true;
  field.isConnected = false;
  host.boardApplied();
  readOnly();
  field.isConnected = true;
  marker.setAttribute('data-board-incarnation', 'new');
  click({ on: false });
  host.boardApplied();
  readOnly();
  assert.equal(host.stagedActions.length, 0);
  marker.removeAttribute('data-board-incarnation');
  host.boardApplied();
  click({ on: false });
  assert.equal(pending(), 'staged-off');
  const cap = host.stagedActionChip(host.stagedActions[0], false);
  assert.equal(cap.querySelector('[data-remove-action]'), null);
  cap.closest = () => live;
  held.push(cap);
  host.removeStagedAction('a');
  host.outboxSync();
  assert.equal(pending(), 'held-off');
  click({ on: false });
  assert.equal(host.stagedActions.length, 0);
  assert.equal(notices.at(-1), 'js.wb.stamp.held');
  cap.setAttribute('data-stamp-incarnation', 'old');
  failure('later', 'superseded'); failure('later', 'internal reason');
  failure('retry', 'store').setAttribute('data-stamp-retry', '');
  host.outboxSync(); host.outboxSync();
  assert.equal(pending(), null);
  assert.deepEqual(notices.slice(2), ['A <topic> · js.wb.stamp.superseded\nA <topic> · js.wb.stamp.failed',
    'A <topic> · js.wb.stamp.retry']);
  click({ on: false });
  assert.equal(stamps.children.length, 1);
  host.sessionDispose();
  assert.equal(stamps.hidden, true);
  assert.equal(stamps.children.length, 0);
  assert.equal(host.stagedCaps.size, 0);
  assert.equal(document.listeners['wb-topic-rubber-stamp-sync'], undefined);
  assert.equal(closed, 4);
  assert.equal(host.stagedActions.length, 0);
  readOnly();
  assert.equal(document.listeners['wb-topic-rubber-stamp'], undefined);
  host.hideComposer = true;
  host.sessionRun(host.sessionBootHooks);
  readOnly();
  host.hideComposer = false;
  host.sessionRun(host.sessionBootHooks);
  assert.equal(button.hidden, false);
  assert.equal(button.disabled, false);
  assert.equal(button.title, 'js.wb.stamp.disable');
  assert.equal(pending(), null);
  assert.equal(notices.length, 4);
}
testStampComposer();

function testCompactRows() {
  const chips = new El(), images = new El(), field = new El('textarea');
  const nodes = { ctext: field, cchips: chips, cimgs: images };
  const host = vm.createContext({
    window: {}, doc: { ...doc, activeElement: null, querySelector: () => null },
    $: id => nodes[id], wsT: k => k, topicNoteEntries: () => [], heldAct: () => null,
    cimgs: images, mimgs: new El(), boardPopup: null, imgs: [], boardNotes: () => [],
    imgHomes: () => host.imgs.map(() => host.home), home: -1,
    imgRenderSignature: '', imgRenderTargets: []
  });
  vm.runInContext(composer + func('renderImgs') + func('resetSessionComposer') + func('outboxBubble'), host);
  host.renderChips();
  assert.equal(chips.hidden, true);
  assert.equal(images.hidden, true);
  host.imgs.push({ n: 1, name: 'preview', url: '/preview' });
  host.renderImgs();
  assert.equal(images.hidden, false);
  host.home = -2;
  host.renderImgs();
  assert.equal(host.mimgs.children.length, 1);
  assert.equal(images.hidden, true, 'an image in the popup reserves no composer row');

  host.voiceInput = true;
  host.renderChips();
  assert.equal(chips.hidden, false);
  assert.ok(chips.querySelector('[data-voice-input-chip]'));
  field.wsc = { insertCapsule() {}, setPin(pin) { this.pin = pin; } };
  assert.equal(host.updateNoteChips(), true);
  assert.ok(field.wsc.pin);
  assert.equal(chips.children.length, 0);
  assert.equal(chips.hidden, true, 'inline pin removes the last chip without a rebuild');

  field.wsc = null;
  host.home = -1;
  host.renderChips();
  assert.equal(chips.hidden, false);
  assert.equal(images.hidden, false);
  host.resetSessionComposer();
  assert.equal(chips.children.length, 0);
  assert.equal(images.children.length, 0);
  assert.equal(chips.hidden, true);
  assert.equal(images.hidden, true);

  for (const note of ['', ' ', 'a\nb']) {
    const bubble = host.outboxBubble({ id: 'held', pics: [], back: { topics: [{ topic: 'a', note }] } });
    const chip = bubble.querySelector('.tchip');
    assert.equal(chip.hasAttribute('title'), !!note);
    assert.equal(chip.querySelector('.anote')?.textContent, note || undefined);
  }
}
testCompactRows();
// Rules outside the grid read the mirrored layout, never a body :has()
// scanning unrelated mutations.
const css = readAssetSource('wsdashboard', 'dashboard.css');
assert(!css.includes('body:not(.tk-paged):not(:has(#grid'));
context.grid = { setAttribute(k, v) { this[k] = v; } };
context.doc.body = new El('body'); context.live = context.worktree = context.cardBoard = false;
context.q = () => [];
vm.runInContext(func('setLayout'), context);
for (const mode of ['tabs', 'split', 'auto', 'invalid']) {
  context.setLayout(mode);
  assert.equal(context.doc.body.getAttribute('data-dashboard-layout'), 'auto');
  assert.equal(context.grid['data-layout'], context.doc.body.getAttribute('data-dashboard-layout'));
}
console.log('composer note chips: in-place text, stable references/focus, add/remove, synchronous send state and layout mirror passed');
