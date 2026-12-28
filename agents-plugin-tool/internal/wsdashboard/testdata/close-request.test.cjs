const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { heldFilesSource } = require('./composer-files-harness.cjs');
const { readAssetSource } = require('./asset-source.cjs');
const root = path.join(__dirname, '../assets');
const dash = readAssetSource('wsdashboard', 'dashboard.js');
const cards = readAssetSource('wsdashboard', 'cards.js');
function fn(src, name) {
  const m = src.match(new RegExp('\\n  function ' + name + '\\([^]*?\\n  \\}\\n'));
  assert.ok(m, name); return m[0];
}
// The outbox section a message send hands its message to, through outboxSync.
const outbox = dash.match(/\n  \/\/ --- outbox [^]*?\n  function outboxSync\([^]*?\n  \}\n/);
assert.ok(outbox, 'outbox section');
class El {
  constructor(tag = 'div', cls = '') { this.tagName = tag.toUpperCase(); this.nodeType = 1; this.className = cls; this.children = []; this.attrs = {}; this.value = ''; this.listeners = {}; }
  get classList() { return { contains: c => this.className.split(' ').includes(c) }; }
  set textContent(v) { this.text = v; this.children = []; }
  get textContent() { return this.text || ''; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return this.attrs[k] ?? null; }
  removeAttribute(k) { delete this.attrs[k]; }
  hasAttribute(k) { return this.getAttribute(k) !== null; }
  querySelector(s) { return this.querySelectorAll(s)[0] || null; }
  appendChild(n) { n.remove(); n.parentNode = this; this.children.push(n); return n; }
  insertBefore(n, ref) { if (!ref) return this.appendChild(n); n.remove(); n.parentNode = this; this.children.splice(this.children.indexOf(ref), 0, n); return n; }
  remove() { if (this.parentNode) this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1); this.parentNode = null; }
  all() { return this.children.flatMap(n => [n, ...n.all()]); }
  matches(s) { return s.startsWith('.') ? this.classList.contains(s.slice(1)) : s === 'section.topic[data-topic]' ? this.tagName === 'SECTION' && this.classList.contains('topic') : s.startsWith('[') && this.getAttribute(s.slice(1, -1)) !== null; }
  closest(s) { for (let n = this; n; n = n.parentNode) if (n.matches(s)) return n; return null; }
  querySelectorAll(s) { return this.all().filter(n => n.matches(s)); }
  addEventListener(k, f) { this.listeners[k] = f; }
  focus() { doc.activeElement = this; }
  setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; }
}
const ctext = new El('textarea'), cchips = new El(), board = new El(), pins = new El();
const doc = { activeElement: null, querySelector: () => null, createElement: t => new El(t), createTextNode: s => { const n = new El(); n.textContent = s; return n; }, getElementById: id => id === 'ctext' ? ctext : null, addEventListener: (_, f) => { context.click = f; } };
const context = vm.createContext({ auditUI: null, cancelComposerFlush() {}, pumpComposerFlush() {}, cexecSend: () => false, console, doc, document: doc, ctext, cchips, board, pins, galEl: pins, cvPages: null, topics: {}, maxed: null, window: {}, closeRequests: [], stagedActions: [], TextEncoder, bmentions: [], bselections: [], mpend: null, cimgs: null, wpicks: [], wconsoles: [], voiceInput: false, restoring: false, draftStore: null, draftDetached: false, cmdSel: null, imgs: [], boardOwn: {}, posted: [], warns: [], draftSaves: 0 });
const noop = () => {};
Object.assign(context, {
  // Close-request fixtures isolate sends from the Computer Use picker.
  rid: 'close-request',
  composerComputerUseIntercept: () => false,
  wsT: (k, topic) => topic === undefined ? k : `${k}:${topic}`,
  q: (s, n) => n ? n.querySelectorAll(s) : [], dropImg: noop, release: noop, imgTrash: {},
  setTimeout: (f, ms) => setTimeout(f, ms).unref(), clearTimeout, child: (n, cls) => n.children.find(c => c.classList.contains(cls)) || null,
  syncUnheldAsks: noop, countTopics: noop, viewFlush: noop, wrapTopic: noop, unwrapTopic: noop, chipList: () => [], topicNotes: () => [], topicNoteEntries: () => [], wireTopicNotes: xs => xs || [], inlineEditor: () => null, queueDraft: () => context.draftSaves++,
  sendText: () => ctext.value, followConvo: noop, boardFlushViewed: noop, clearTrash: noop, clearMentions: noop,
  commitOpenMention: noop, syncVoicePin: () => false, recomputeVoiceInput: noop, noteVoiceInputCommitted: noop, grow: noop, renderImgs: noop, closeTopicNotes: noop, clearDraft: noop, saveDraft: noop,
  preRouterEligible: () => false,
  noteWarn: s => context.warns.push(s), post: (route, body, done) => { context.posted.push({ route, body }); context.done = done; },
  inBoard: n => { for (; n; n = n.parentNode) if (n === board || n === pins) return true; return false; },
  syncChips: () => context.renderChips(),
  allNums: () => ({}), markerNums: () => ({}), shiftMentions: noop, restoreTopics: () => [], validMentions: () => [], validPicks: () => [], validConsoles: () => [], imgSeq: 0,
  holdSync: false, syncMarkers: noop, MARKER: '\\[Image #([1-9][0-9]{0,5})\\]'
});
vm.runInContext(heldFilesSource(context.window), context);
vm.runInContext(fs.readFileSync(path.join(root, 'dashboard-bundles.js'), 'utf8'), context);
const docked = cards.match(/\n  function docked\(u\) \{[^\n]+\}/);
assert.ok(docked, 'docked sibling for decorate');
const decorateState = cards.match(/\n  var decorateQueue = \[\], decorateTimer = 0, decoratePassGen = 0;/);
assert.ok(decorateState, 'decorate state for decorate');
const decorateBudget = cards.match(/\n  var DECORATE_SYNC_HEAD = 12, CARD_SLICE_MS = 6;/);
assert.ok(decorateBudget, 'decorate budget for decorate');
vm.runInContext(decorateState[0], context);
vm.runInContext(decorateBudget[0], context);
vm.runInContext(fn(cards, 'cancelDecorateQueue'), context);
vm.runInContext(fn(cards, 'decorateTopicNode'), context);
vm.runInContext(docked[0] + ['mk', 'licon', 'ibtn', 'filtered', 'decorate'].map(n => fn(cards, n)).join('\n') + ['animationSpinBlocks', 'stampTopicTitle', 'validStagedActions', 'returnedStagedActions', 'composerHasDraft', 'cexecAttached', 'preRouterHasItems', 'preRouterBodyIsNonRouter', 'validCloseRequests', 'focusCloseRequest', 'addCloseRequest', 'removeCloseRequest', 'renderChips', 'renderSelectionChips', 'composerWindowSendError', 'hasWindowCapture', 'windowCaptureProtectionReady', 'boundedCapture', 'captureBlock', 'captureSingleLine', 'captureSegment', 'returnedCaptureSlots', 'returnedWindowCaptureSlots', 'restoreWindowCaptureHeld', 'sendMessageNow', 'sendMessage', 'inlineRows', 'restoreHeld', 'restoreHeldNow'].map(n => fn(dash, n)).join('\n') + outbox[0], context);
context.persistOutbox = done => done(true);
// Only the production delegated click block: the rest owns unrelated menus.
vm.runInContext(dash.slice(dash.indexOf('  doc.addEventListener("click", function (e) {', dash.indexOf('// --- clicks:')), dash.indexOf('  // --- link actions:')), context);
function topic(key, closed, host = board) {
  const sec = new El('section', 'topic' + (closed ? ' closed' : '')); sec.setAttribute('data-topic', key);
  const head = new El('div', 'tophead'), bar = new El('div', 'tbar'); head.appendChild(bar); sec.appendChild(head); host.appendChild(sec);
  bar.appendChild(new El('span', 'topic-state-badge')); bar.appendChild(new El('button', 'tnote-toggle'));
  return { sec, bar };
}
const a = topic('a"<&>', false), b = topic('b', false, pins), closed = topic('closed', true);
context.decorate(); context.decorate();
const close = row => row.bar.children.find(n => n.classList.contains('t-close-request'));
assert.equal(close(a), undefined); assert.equal(close(b), undefined); assert.equal(close(closed), undefined);
assert.ok(a.bar.children.some(n => n.classList.contains('topic-state-badge')));
const lookup = doc.getElementById; doc.getElementById = () => null;
context.decorate(); assert.equal(close(a), undefined, 'no dead action on a page without a composer');
doc.getElementById = lookup; context.decorate();
context.topics['a"<&>'] = { folded: true, el: a.sec };
context.decorate(); assert.equal(a.sec.getAttribute('data-size'), 'fold'); assert.equal(close(a), undefined);
const press = n => context.click({ target: n });
context.addCloseRequest('a"<&>'); const reason = doc.activeElement;
assert.equal(reason.getAttribute('data-close-reason'), 'a"<&>'); assert.equal(context.posted.length, 0, 'x is not a board mutation');
reason.value = 'keep & <reason>'; reason.listeners.input(); reason.setSelectionRange(2, 5);
context.renderChips(); assert.deepEqual([doc.activeElement.selectionStart, doc.activeElement.selectionEnd], [2, 5], 'reconciliation retains caret');
context.addCloseRequest('a"<&>'); assert.equal(context.closeRequests.length, 1); assert.equal(doc.activeElement.value, 'keep & <reason>');
context.addCloseRequest('b'); assert.equal(context.closeRequests.length, 2);
press(cchips.querySelectorAll('[data-unclose-request]')[0]); assert.equal(context.closeRequests.length, 1);
a.sec.className += ' closed'; context.decorate(); assert.equal(close(a), undefined);
// A disappearing/closed topic does not discard its already attached request.
b.sec.remove(); context.sendMessage(); assert.equal(context.posted.at(-1).body.closeRequests[0].topic, 'b'); assert.equal(context.posted.at(-1).body.text, '');
assert.equal(context.closeRequests.length, 0, 'a send takes its requests out of the composer at once');
context.done(false, 'offline'); assert.deepEqual(Array.from(context.closeRequests, r => r.topic), ['b'], 'failed send gives its requests back');
context.sendMessage(); context.addCloseRequest('new');
context.done(true, {}); assert.deepEqual(Array.from(context.closeRequests, r => r.topic), ['new'], 'a request attached while a send is unanswered belongs to the next send');
context.sendMessage(); context.done(true, {}); assert.equal(context.closeRequests.length, 0);
// Restoring an unrelated held message during a send must not change capsule identity.
context.addCloseRequest('in-flight'); context.sendMessage();
context.restoreHeld([{ text: 'unrelated held message' }]);
context.done(true, {});
assert.equal(context.closeRequests.length, 0, 'unrelated restore must not retain a successfully sent request');
ctext.value = '';
// A restore during a send brings back only the requests it holds.
context.addCloseRequest('sent'); context.addCloseRequest('other');
context.sendMessage();
context.restoreHeld([{ closeRequests: [{ topic: 'restored', reason: 'held' }, { topic: 'sent', reason: 'older' }] }]);
context.done(true, {});
assert.deepEqual(Array.from(context.closeRequests, r => r.topic), ['restored', 'sent'], 'restore during a send retains only the restored requests');
context.sendMessage();
assert.deepEqual(Array.from(context.posted.at(-1).body.closeRequests, r => r.topic), ['restored', 'sent'], 'the next send carries the restored requests once');
context.done(true, {});
assert.equal(context.closeRequests.length, 0);
// Cancel/interrupt restore dedupes held topics, newest held reason wins, draft wins over held.
context.addCloseRequest('draft'); context.closeRequests[0].reason = 'mine';
context.restoreHeld([{ sentAt: 2, closeRequests: [{ topic: 'held', reason: 'newest' }, { topic: 'draft', reason: 'old' }] }, { sentAt: 1, closeRequests: [{ topic: 'held', reason: 'older' }] }]);
assert.deepEqual(JSON.parse(JSON.stringify(context.closeRequests)), [{ topic: 'held', reason: 'newest', voiceInput: false }, { topic: 'draft', reason: 'mine' }]);
assert.deepEqual(JSON.parse(JSON.stringify(context.validCloseRequests([null, { topic: 'bad\n', reason: '' }, { topic: 'x' }]))), []);
// Staged topic actions: one lifecycle from the composer through a send and back.
{
  const plain = v => JSON.parse(JSON.stringify(v));
  const act = (topic, on, title = topic) => ({ kind: 'topic_rubber_stamp', topic, on, title });
  const decisions = () => Array.from(context.stagedActions, a => [a.topic, a.on, a.title]);
  const replaced = () => context.warns.filter(w => w === 'js.send.fail:board-replaced').length;
  const holds = dash.match(/\n  function holdsDraft\(\) \{[^\n]+\}\n/);
  assert.ok(holds, 'holdsDraft');
  vm.runInContext(holds[0], context);
  const titles = { 'topic:live': 'Live title' };
  Object.assign(context, {
    wbTopicTarget: t => 'topic:' + t, boardAnswers: () => 0, outboxUnsent: () => false,
    $: id => titles[id] ? { querySelector: () => ({ textContent: titles[id] }) } : null
  });
  context.closeRequests = []; context.warns.length = 0; ctext.value = '';
  const gates = () => [context.composerHasDraft(), context.cexecAttached(), context.holdsDraft()];
  assert.deepEqual(gates(), [false, false, false], 'control: an empty composer holds nothing');
  context.sendMessage();
  assert.equal(context.warns.at(-1), 'js.send.empty');

  // An action alone is a sendable message. An empty board token still names a board.
  for (const token of ['', '2026-12-28T00:00:00Z']) {
    context.boardIncarnation = token;
    context.stagedActions = [act('a', true, 'Local title'), act('b', false)];
    assert.deepEqual(gates(), [true, true, true]);
    context.sendMessage();
    const body = plain(context.posted.at(-1).body);
    assert.deepEqual(body.stagedActions, [{ kind: 'topic_rubber_stamp', topic: 'a', on: true }, { kind: 'topic_rubber_stamp', topic: 'b', on: false }], 'the title stays on the page');
    assert.equal(body.boardIncarnation, token);
    assert.equal(body.text, '');
    assert.deepEqual(gates(), [false, false, false], 'a send takes its actions at once');
    context.done(false, 'offline');
    assert.deepEqual(decisions(), [['a', true, 'Local title'], ['b', false, 'b']], 'a failed send gives its actions back');
    // A decision made while the send is unanswered is newer than the returned one.
    context.sendMessage();
    context.stagedActions = [act('b', true)];
    context.done(false, 'offline');
    assert.deepEqual(decisions(), [['a', true, 'Local title'], ['b', true, 'b']]);
    context.sendMessage(); context.done(true, {});
    assert.deepEqual(decisions(), []);
  }
  context.addCloseRequest('no action'); context.sendMessage();
  assert.equal('stagedActions' in context.posted.at(-1).body, false, 'an ordinary send names no actions');
  context.done(true, {});
  assert.equal(context.preRouterBodyIsNonRouter({ text: 'ok', stagedActions: [act('a', true)] }), true);
  assert.equal(context.preRouterBodyIsNonRouter({ text: 'ok', stagedActions: [] }), false);

  // A failed send whose board was replaced meanwhile cannot reattach.
  context.boardIncarnation = '';
  context.stagedActions = [act('a', true)];
  context.sendMessage();
  context.boardIncarnation = 'other';
  let seen = replaced();
  context.done(false, 'offline');
  assert.deepEqual(decisions(), []);
  assert.equal(replaced(), seen + 1, 'the dropped decision is reported');

  // The daemon's cancel answer names the board per action and no title.
  const held = (topic, on, incarnation) => ({ kind: 'topic_rubber_stamp', topic, on, incarnation });
  context.boardIncarnation = 'now';
  context.stagedActions = [act('mine', true)];
  context.restoreHeld([{ sentAt: 2, stagedActions: [held('live', false, 'now'), held('mine', false, 'now')] },
    { sentAt: 1, stagedActions: [held('live', true, 'now')] }]);
  assert.deepEqual(decisions(), [['live', false, 'Live title'], ['mine', true, 'mine']], 'newest send wins, the draft wins over it');
  context.stagedActions = [];
  seen = replaced();
  context.restoreHeld([{ stagedActions: [held('live', true, 'old')] }]);
  context.restoreHeld([{ stagedActions: [held('live', true)] }]);
  assert.deepEqual(decisions(), [], 'a missing token is the empty board token, not this one');
  assert.equal(replaced(), seen + 2);
  context.boardIncarnation = '';
  context.restoreHeld([{ stagedActions: [held('live', true)] }]);
  assert.deepEqual(decisions(), [['live', true, 'Live title']]);
  const kept = context.stagedActions;
  context.restoreHeld([{ text: 'no actions' }]);
  assert.equal(context.stagedActions, kept, 'an unrelated restore leaves the staged list alone');
  context.stagedActions = []; ctext.value = '';
}
const css = readAssetSource('wsdashboard', 'dashboard.css');
assert.doesNotMatch(css, /\.t-close-request/);
console.log('close requests: no topic header action; retained legacy composer restore and send; staged topic actions passed');
