// Minimal DOM and virtual clock, like the dashboard's existing asset harnesses.
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const { readAssetSource } = require('./asset-source.cjs');
class El {
  constructor(tag = 'div', cls = '') { this.tagName = tag; this.className = cls; this.children = []; this.attrs = {}; this.on = {}; this.hidden = false; this.value = ''; this.type = ''; this.checked = false; this.disabled = false; this.style = { setProperty() {} }; }
  set textContent(s) { this.children = []; this.text = s; }
  get textContent() { return (this.text || '') + this.children.map(c => c.textContent).join(''); }
  appendChild(c) { if (c.parentNode) c.parentNode.children = c.parentNode.children.filter(x => x !== c); this.children.push(c); c.parentNode = this; return c; }
  // Layout stand-ins: a note is as tall as its text is long; the list is two columns wide.
  get offsetHeight() { return this.tagName === 'article' ? 20 + 10 * this.textContent.length : 0; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return this.attrs[k]; }
  addEventListener(type, fn) { (this.on[type] ||= []).push(fn); }
  fire(type, props = {}) {
    const e = { target: this, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, ...props };
    let cur = this;
    (this.on[type] || []).forEach(fn => fn(e));
    if (props.bubbles) {
      while ((cur = cur.parentNode)) (cur.on[type] || []).forEach(fn => fn(e));
    }
  }
  focus() { focused = this; } blur() { if (focused === this) focused = null; }
  matches(sel) {
    return sel.split(',').some(part => {
      let s = part.trim();
      const attrRe = /\[([^\]=]+)(?:="([^"]*)")?\]/g;
      let m;
      while ((m = attrRe.exec(s))) {
        const val = this.getAttribute(m[1]);
        if (m[2] !== undefined ? val !== m[2] : val === undefined) return false;
      }
      s = s.replace(attrRe, '');
      const classes = [];
      s = s.replace(/\.([A-Za-z0-9_-]+)/g, (_, c) => { classes.push(c); return ''; });
      if (s && this.tagName !== s) return false;
      return classes.every(c => this.className.split(' ').includes(c));
    });
  }
  closest(sel) { return this.matches(sel) ? this : this.parentNode?.closest(sel); }
  querySelectorAll(sel) {
    const bits = sel.split(' '), out = [];
    function walk(el) { for (const c of el.children) { if (c.matches(bits.at(-1)) && (bits.length === 1 || c.parentNode.closest(bits[0]))) out.push(c); walk(c); } }
    walk(this); return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  getBoundingClientRect() { return { right: 352, width: 340, top: 12 }; }
}
let focused, timerID = 0, now = 0, timers = [];
const ids = {};
for (const id of ['memo-input', 'memo-list', 'memo-workspace', 'memo-n', 'memo-status', 'memo-undo', 'memo-close']) ids[id] = new El(id === 'memo-input' ? 'textarea' : 'div');
ids['memo-undo'].appendChild(new El('button')); ids['memo-list'].clientWidth = 444;
const rail = new El(), ws = rail.appendChild(new El('section', 'rws'));
ws.setAttribute('data-ws', '/repo'); ws.appendChild(new El('span', 'nm')).textContent = 'repo';
const row = ws.appendChild(new El('div', 'rs')); row.setAttribute('data-rid', 'session');
const badge = ws.appendChild(new El('button', 'memo-count')); badge.setAttribute('id', 'memo-trigger');
const badgeSpan = badge.appendChild(new El('span', 'memo-badge')); badgeSpan.setAttribute('data-memo-count', '');
ids['memo-trigger'] = badge;
let activeFrame = null;
const doc = {
  body: null,
  get activeElement() { return focused; },
  querySelector: sel => sel === '.sframe.on' ? activeFrame : null,
  querySelectorAll: sel => sel === '[data-memo-count]' ? [badgeSpan] : (sel === '.memo-count' ? [badge] : []),
  getElementById: id => ids[id],
  createElement: tag => new El(tag),
  createTextNode: text => { const e = new El('#text'); e.textContent = text; return e; }
};
let remote = [], nextID = 0, calls = [], local = true, pendingRead = null, failWrite = false, writeHook = null;
const storage = new Map(), pickers = [];
const capsuleStub = {
  attach(field) { field.wsc = { editor: {} }; },
  topicPicker(field, source) {
    assert.ok(field.wsc, 'capsules attach before picker');
    assert.equal((field.on.keydown || []).length, 0, 'picker attaches before save key handler');
    const picker = { field, source, closed: 0, close() { this.closed++; } };
    pickers.push(picker);
    field.addEventListener('keydown', e => { if (e.pickerEnter) e.preventDefault(); });
    return picker;
  }
};
const winOn = {};
const window = { WsCapsules: capsuleStub, document: { documentElement: { getAttribute: () => 'standalone' } }, addEventListener(type, fn) { (winOn[type] ||= []).push(fn); }, sessionStorage: { setItem: (k,v) => storage.set(k,v), getItem: k => storage.get(k), removeItem: k => storage.delete(k) }, fetch: async (url, opts) => {
  calls.push([url, opts]);
  if (opts.method === 'POST') {
    const req = JSON.parse(opts.body);
    const apply = () => {
      if (failWrite) { failWrite = false; return { ok: false, text: async () => 'save failed' }; }
      if (req.action === 'add') remote.unshift({ id: String(++nextID), text: req.text.trim() });
      if (req.action === 'edit') {
        const hit = remote.find(m => m.id === req.id);
        if (hit) hit.text = req.text.trim();
      }
      if (req.action === 'delete') remote = remote.filter(m => m.id !== req.id);
      return { ok: true, json: async () => ({ memos: remote.map(m => ({ ...m })), writable: local }) };
    };
    if (writeHook) return writeHook(req, apply);
    return apply();
  } else if (pendingRead) { const hold = pendingRead; pendingRead = null; return hold; }
  return { ok: true, json: async () => ({ memos: remote.map(m => ({ ...m })), writable: local }) };
} };
const root = fs.existsSync('assets/memo.js') ? '.' : 'agents-plugin-tool/internal/wsdashboard';
const vmCtx = vm.createContext({ window, Promise, URL, wsT: (k, ...a) => k + '|' + a.join('|'), setTimeout(fn, ms) { const id = ++timerID; timers.push({ id, at: now + ms, fn }); return id; }, clearTimeout(id) { timers = timers.filter(t => t.id !== id); } });
vm.runInContext(fs.readFileSync(path.join(root, 'assets/md-parser.js'), 'utf8'), vmCtx, { filename: 'md-parser.js' });
vm.runInContext(readAssetSource('wsdashboard', 'memo.js'), vmCtx, { filename: 'memo.js' });
async function flush() { for (let i = 0; i < 15; i++) await Promise.resolve(); }
function advance(ms) { now += ms; for (const t of timers.filter(t => t.at <= now)) t.fn(); timers = timers.filter(t => t.at > now); }
(async () => {
  let toggleState = null;
  const panel = new El(), memo = window.WsMemo.mount(doc, rail, panel, on => { toggleState = on; });
  memo.sync('session'); memo.open(true, false); await flush();
  assert.equal(focused, ids['memo-input']);
  const source = pickers[0].source;
  const candidates = [{ id: 'active-topic', label: 'Active topic' }];
  let received, delayed;
  activeFrame = { contentWindow: { document: { documentElement: { getAttribute: () => 'session' } }, wsCapsuleTopics(done) { done(candidates); } } };
  source(rows => { received = rows; });
  assert.equal(received, candidates, 'memo reads selected active frame topics');
  memo.sync(''); received = null; source(rows => { received = rows; });
  assert.equal(received.length, 0, 'no selected session has no candidates');
  memo.sync('session');
  activeFrame.contentWindow.wsCapsuleTopics = done => { delayed = done; };
  let delivered = false; source(() => { delivered = true; });
  const closed = pickers[0].closed;
  memo.sync('other-session'); delayed(candidates);
  assert.equal(delivered, false, 'delayed old-session topics are dropped');
  assert.ok(pickers[0].closed > closed, 'session change closes popup');
  received = null; source(rows => { received = rows; });
  assert.equal(received.length, 0, 'active frame with wrong rid is excluded');
  activeFrame = null; window.wsCapsuleTopics = done => done(candidates);
  memo.sync('standalone'); source(rows => { received = rows; });
  assert.equal(received, candidates, 'matching standalone session uses same-window source');
  memo.sync('session');
  ids['memo-input'].value = 'picker draft';
  for (const props of [{ keyCode: 229 }, { defaultPrevented: true }, { pickerEnter: true }, { ctrlKey: true, keyCode: 229 }, { ctrlKey: true, defaultPrevented: true }, { ctrlKey: true, pickerEnter: true }]) {
    ids['memo-input'].fire('keydown', { key: 'Enter', ...props }); await flush();
    assert.equal(remote.length, 0, 'IME and picker-owned Enter do not save add draft');
  }
  ids['memo-input'].value = '<b>plain</b> https://example.com\nsecond line';
  ids['memo-input'].fire('keydown', { key: 'Enter' }); await flush();
  assert.equal(remote.length, 0, 'plain Enter stays a newline');
  ids['memo-input'].fire('keydown', { key: 'Enter', shiftKey: true }); await flush();
  assert.equal(remote.length, 0, 'Shift+Enter stays a newline');
  ids['memo-input'].fire('keydown', { key: 'Enter', ctrlKey: true, altKey: true }); await flush();
  assert.equal(remote.length, 0, 'Ctrl+Alt+Enter does not save');
  ids['memo-input'].fire('keydown', { key: 'Enter', isComposing: true, ctrlKey: true }); await flush();
  assert.equal(remote.length, 0, 'IME Ctrl+Enter does not save');
  ids['memo-input'].fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  assert.equal(remote.length, 1); assert.equal(ids['memo-input'].value, '');
  assert.equal(ids['memo-list'].querySelectorAll('a').length, 1, 'only URL is a link');
  assert.equal(ids['memo-list'].querySelectorAll('b').length, 0, 'HTML stays text');
  assert.equal(badge.querySelector('span').textContent, '1');
  const firstMemoText = ids['memo-list'].querySelector('.memo-text');
  assert.equal(firstMemoText.getAttribute('role'), undefined, '.memo-text drops role="button"');
  assert.equal(firstMemoText.getAttribute('aria-label'), undefined, '.memo-text drops aria-label');
  assert.equal(firstMemoText.getAttribute('aria-description'), 'Click or press Enter to edit');
  assert.equal(firstMemoText.getAttribute('tabindex'), '0');
  ids['memo-input'].value = 'newest'; ids['memo-input'].fire('keydown', { key: 'Enter', metaKey: true }); await flush();
  assert.equal(remote[0].text, 'newest', 'Cmd+Enter (metaKey) saves add draft');
  ids['memo-list'].querySelector('.memo-text').fire('click');
  let area = ids['memo-list'].querySelector('textarea'); area.value = 'cancelled'; area.fire('keydown', { key: 'Escape' });
  assert.equal(remote[0].text, 'newest'); assert.equal(ids['memo-list'].querySelector('textarea'), null);
  ids['memo-list'].querySelector('.memo-text').fire('click');
  area = ids['memo-list'].querySelector('textarea'); area.value = 'edited';
  assert.equal(pickers.at(-1).field, area, 'edit field has topic picker');
  for (const props of [{}, { shiftKey: true }, { ctrlKey: true, altKey: true }, { keyCode: 229, ctrlKey: true }, { isComposing: true, ctrlKey: true }, { defaultPrevented: true, ctrlKey: true }, { pickerEnter: true, ctrlKey: true }]) {
    area.fire('keydown', { key: 'Enter', ...props }); await flush();
    assert.equal(remote[0].text, 'newest', 'plain/Shift/Alt/IME/picker Enter do not save edit');
  }
  area.fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  assert.equal(remote[0].text, 'edited');
  ids['memo-list'].querySelector('.memo-text').fire('click');
  area = ids['memo-list'].querySelector('textarea'); area.value = 'edited-meta';
  area.fire('keydown', { key: 'Enter', metaKey: true }); await flush();
  assert.equal(remote[0].text, 'edited-meta', 'Cmd+Enter (metaKey) saves edit');
  ids['memo-list'].querySelector('.memo-text').fire('click');
  area = ids['memo-list'].querySelector('textarea'); area.value = 'edited';
  area.fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  assert.equal(remote[0].text, 'edited');
  ids['memo-list'].querySelector('.memo-text').fire('click');
  area = ids['memo-list'].querySelector('textarea'); area.value = 'unsaved'; failWrite = true;
  area.fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  assert.equal(ids['memo-list'].querySelector('textarea').value, 'unsaved', 'failed save keeps the edit');
  assert.equal(ids['memo-status'].textContent, 'save failed'); area.fire('keydown', { key: 'Escape' });
  ids['memo-list'].querySelector('.memo-delete').fire('click'); await flush();
  assert.equal(remote.length, 1); assert.equal(ids['memo-undo'].hidden, false);
  ids['memo-input'].value = 'unsent draft';
  ids['memo-undo'].querySelector('button').fire('click'); await flush();
  assert.equal(ids['memo-input'].value, 'unsent draft', 'undo preserves the new memo draft');
  assert.equal(remote.length, 2); assert.equal(remote[0].text, 'edited'); assert.equal(ids['memo-undo'].hidden, true);
  ids['memo-list'].querySelector('.memo-delete').fire('click'); await flush(); advance(5000);
  assert.equal(ids['memo-undo'].hidden, true, 'undo expires after five seconds');
  // The server caps trimmed text at 8000 UTF-8 bytes; a CJK char is 3 bytes but 1 UTF-16 unit.
  const posts = () => calls.filter(c => c[1] && c[1].method === 'POST').length;
  let before = posts();
  ids['memo-input'].value = '  ' + '가'.repeat(2667) + '  '; // 8001 bytes, 2667 units
  ids['memo-input'].fire('input');
  assert.equal(ids['memo-status'].textContent, 'js.memo.toolong|8001|8000', 'input over the byte cap says so');
  ids['memo-input'].fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  assert.equal(posts(), before, 'over-limit add is not POSTed');
  assert.equal(ids['memo-input'].value.includes('가'), true, 'refused draft is kept');
  ids['memo-input'].value = '가'.repeat(2666) + 'ab'; ids['memo-input'].fire('input');
  assert.equal(ids['memo-status'].textContent, '', 'refusal clears once the text fits');
  ids['memo-input'].fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  assert.equal(posts(), before + 1, 'exactly 8000 bytes is POSTed'); assert.equal(remote[0].text.length, 2668);
  ids['memo-list'].querySelector('.memo-text').fire('click');
  area = ids['memo-list'].querySelector('textarea'); area.value = '가'.repeat(2667) + 'a'; before = posts();
  area.fire('input'); assert.equal(ids['memo-status'].textContent, 'js.memo.toolong|8002|8000', 'edit input over the byte cap says so');
  area.fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  assert.equal(posts(), before, 'over-limit edit is not POSTed'); assert.equal(ids['memo-list'].querySelector('textarea').value.length, 2668);
  area.value = '😀'.repeat(2000); area.fire('input'); // 4 bytes, 2 units each: 8000 bytes
  assert.equal(ids['memo-status'].textContent, '', 'a surrogate pair counts as 4 bytes');
  area.value = '😀'.repeat(2000) + 'a'; area.fire('input');
  assert.equal(ids['memo-status'].textContent, 'js.memo.toolong|8001|8000');
  area.fire('keydown', { key: 'Escape' });
  assert.equal(ids['memo-status'].textContent, '', 'cancelling an over-limit edit clears its refusal');
  memo.remember(); assert.equal(memo.resume(), true); assert.equal(memo.resume(), false);
  memo.open(false, false); remote = [{ id: 'other', text: 'from another tab' }];
  memo.open(true, true); await flush(); assert.equal(ids['memo-list'].textContent.includes('from another tab'), true);
  local = false; memo.open(true, true); await flush();
  assert.equal(ids['memo-input'].hidden, true); assert.equal(ids['memo-list'].querySelectorAll('button').length, 0);
  assert.equal(ids['memo-status'].textContent, 'Read-only on LAN');
  const otherWS = rail.appendChild(new El('section', 'rws')); otherWS.setAttribute('data-ws', '/other');
  otherWS.appendChild(new El('span', 'nm')).textContent = 'other';
  const otherRow = otherWS.appendChild(new El('div', 'rs')); otherRow.setAttribute('data-rid', 'other-session');
  local = true;
  ids['memo-input'].value = 'keep across session switch';
  memo.sync('other-session'); await flush();
  assert.equal(ids['memo-input'].value, 'keep across session switch', 'session switch preserves global memo draft');
  assert.equal(calls.at(-1)[0], '/rail/memos', 'global memo route ignores workspace');
  let release;
  pendingRead = new Promise(resolve => { release = resolve; });
  memo.open(true, false); memo.open(false, false);
  release({ ok: true, json: async () => ({ memos: [], writable: true }) }); await flush();
  assert.notEqual(focused, ids['memo-input'], 'closed panel does not steal focus after delayed read');

  // Live SSE push (receive): updates list & global badge live, updates badge while closed,
  // and defers DOM replacement while an edit textarea is open until editing finishes.
  memo.receive({ memos: [{ id: 's1', text: 'while closed' }], count: 1 });
  assert.equal(badgeSpan.textContent, '1', 'SSE updates badge while memo pad is closed');
  remote = [{ id: 's1', text: 'first live' }, { id: 's2', text: 'second live' }];
  memo.open(true, true); await flush();
  assert.equal(badgeSpan.textContent, '2');
  memo.receive({ memos: [{ id: 's1', text: 'first live' }, { id: 's2', text: 'second live' }, { id: 's3', text: 'from brain' }], count: 3 });
  assert.equal(badgeSpan.textContent, '3');
  assert.equal(ids['memo-list'].textContent.includes('from brain'), true, 'SSE updates open memo list live');
  ids['memo-list'].querySelector('.memo-text').fire('click');
  area = ids['memo-list'].querySelector('textarea');
  area.value = 'typing in progress';
  memo.receive({ memos: [{ id: 's4', text: 'concurrent sse' }], count: 1 });
  assert.equal(ids['memo-list'].querySelector('textarea'), area, 'SSE does not replace DOM while edit textarea is open');
  assert.equal(area.value, 'typing in progress', 'typing is preserved across SSE update');
  assert.equal(badgeSpan.textContent, '1', 'badge still reflects SSE count while edit is deferred');
  area.fire('keydown', { key: 'Escape' });
  assert.equal(ids['memo-list'].querySelector('textarea'), null);
  assert.equal(ids['memo-list'].textContent.includes('concurrent sse'), true, 'deferred SSE update applies when edit finishes');
  memo.open(false, false);
  memo.toggle();
  assert.equal(toggleState, true, 'toggle opens when closed');
  memo.open(true, false);
  memo.toggle();
  assert.equal(toggleState, false, 'toggle closes when open');

  // Masonry: shortest column first in list order, ties left; an edit save keeps
  // every note's column, add and delete re-place.
  const { layout, toggleTaskItem } = window.WsMemo;
  assert.deepEqual({ ...layout(['a', 'b', 'c', 'd'], [100, 50, 30, 30], 2, null) }, { a: 0, b: 1, c: 1, d: 1 });
  assert.deepEqual({ ...layout(['a', 'b', 'c', 'd'], [100, 50, 60, 10], 2, null) }, { a: 0, b: 1, c: 1, d: 0 }, 'each note goes to the currently shorter column');
  assert.deepEqual({ ...layout(['a', 'b'], [40, 40], 2, null) }, { a: 0, b: 1 }, 'ties go left');
  assert.deepEqual({ ...layout(['a', 'b', 'c'], [10, 10, 10], 2, { a: 1, b: 1, c: 1 }) }, { a: 1, b: 1, c: 1 }, 'kept columns hold');
  assert.deepEqual({ ...layout(['a', 'b'], [10, 10], 1, { a: 1, b: 0 }) }, { a: 0, b: 0 }, 'a column that no longer exists is re-placed');
  const columns = () => ids['memo-list'].children.filter(c => c.className === 'memo-col').map(col => col.children.map(row => row.children[0].textContent));
  local = true; remote = [{ id: 'a', text: 'x'.repeat(30) }, { id: 'b', text: 'short' }, { id: 'c', text: 'mid text' }, { id: 'd', text: 'tiny' }];
  memo.open(true, false); await flush();
  assert.deepEqual(columns(), [['x'.repeat(30)], ['short', 'mid text', 'tiny']], 'load places shortest-column-first');
  assert.equal(ids['memo-n'].textContent, '4', 'header shows the memo count');
  ids['memo-list'].querySelectorAll('.memo-text').find(t => t.textContent === 'short').fire('click');
  area = ids['memo-list'].querySelector('textarea'); area.value = 'y'.repeat(60);
  assert.equal(area.parentNode.className, 'memo-note memo-editing');
  area.fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  assert.deepEqual(columns(), [['x'.repeat(30)], ['y'.repeat(60), 'mid text', 'tiny']], 'saving an edit keeps placement');
  ids['memo-input'].value = 'n'; ids['memo-input'].fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  assert.deepEqual(columns(), [['n', 'y'.repeat(60)], ['x'.repeat(30), 'mid text', 'tiny']], 'add re-places');
  ids['memo-list'].querySelector('.memo-delete').fire('click'); await flush();
  assert.deepEqual(columns(), [['x'.repeat(30), 'mid text', 'tiny'], ['y'.repeat(60)]], 'delete re-places');
  ids['memo-undo'].querySelector('button').fire('click'); await flush();
  assert.deepEqual(columns(), [['n', 'y'.repeat(60)], ['x'.repeat(30), 'mid text', 'tiny']], 'undo re-places');
  const editText = text => { ids['memo-list'].querySelectorAll('.memo-text').find(t => t.textContent === text).fire('click'); return ids['memo-list'].querySelector('textarea'); };
  const resize = width => { ids['memo-list'].clientWidth = width; (winOn.resize || []).forEach(fn => fn()); };
  area = editText('n'); area.value = 'z'.repeat(80); area.fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  const kept = [['z'.repeat(80), 'y'.repeat(60)], ['x'.repeat(30), 'mid text', 'tiny']];
  assert.deepEqual(columns(), kept, 'a growing edit keeps its column');
  editText('mid text').fire('keydown', { key: 'Escape' });
  assert.deepEqual(columns(), kept, 'Esc keeps placement');
  area = editText('tiny'); resize(400);
  assert.equal(ids['memo-list'].querySelector('textarea'), area, 'a width change does not tear down an open edit');
  assert.deepEqual(columns(), kept);
  area.fire('keydown', { key: 'Escape' });
  assert.deepEqual(columns(), [['z'.repeat(80), 'mid text', 'tiny'], ['x'.repeat(30), 'y'.repeat(60)]], 'the deferred width change re-places on the next render');
  resize(300);
  assert.deepEqual(columns(), [['z'.repeat(80), 'x'.repeat(30), 'y'.repeat(60), 'mid text', 'tiny']], 'a narrow pad has one column');
  resize(444);

  // Markdown rendering: headings, inline formats, fenced code, task lists, allowlisted links, table, raw HTML
  const richText = [
    '# Heading One',
    '**b** _i_ ~~s~~ `code` ![alt text](https://img.example/pic.png)',
    '```',
    '- [ ] not a task',
    '```',
    '- [ ] a',
    '  * [X] nested',
    '+ [x] c',
    '[ok](https://example.com) [bad](javascript:alert(1)) <https://e.org> [https://a.com](https://b.com) www.plain.example',
    '| Col A | Col B |',
    '| --- | --- |',
    '| 1 | 2 |',
    '<b>raw</b>'
  ].join('\n');
  remote = [{ id: 'rich', text: richText }];
  memo.open(true, false); await flush();
  const richCard = ids['memo-list'].querySelector('.memo-note');
  const cbs = richCard.querySelectorAll('input[type="checkbox"]');
  assert.equal(cbs.length, 3, 'exactly three checkboxes rendered (fenced task excluded)');
  assert.deepEqual(cbs.map(c => c.getAttribute('data-task-idx')), ['0', '1', '2']);
  assert.deepEqual(cbs.map(c => c.checked), [false, true, true]);
  assert.equal(cbs[0].getAttribute('aria-label'), 'a');
  assert.equal(cbs[1].getAttribute('aria-label'), 'nested');
  assert.equal(cbs[2].getAttribute('aria-label'), 'c');
  const pres = richCard.querySelectorAll('pre');
  assert.equal(pres.length, 1, 'fenced block renders as pre');
  assert.equal(pres[0].textContent, '- [ ] not a task');
  const anchors = richCard.querySelectorAll('a');
  assert.deepEqual(anchors.map(a => a.href), ['https://example.com', 'https://e.org', 'https://b.com'], 'only three allowlisted links become anchors');
  for (const a of anchors) {
    assert.equal(a.target, '_blank');
    assert.equal(a.rel, 'noopener noreferrer');
    assert.equal(a.querySelectorAll('a').length, 0, 'no nested anchor inside anchor');
  }
  assert.equal(anchors[2].textContent, 'https://a.com', 'URL-labeled inline link keeps label as text inside single anchor');
  assert.equal(richCard.querySelectorAll('b').length, 0, 'raw <b> stays plain text');
  assert.equal(richCard.querySelectorAll('img').length, 0, 'images never render <img>');
  assert.ok(richCard.textContent.includes('alt text'), 'image alt renders as plain text');
  assert.ok(richCard.textContent.includes('| --- | --- |'), 'table delimiter row shows raw text');
  assert.ok(richCard.querySelector('[role="heading"]'), 'heading renders with role="heading"');
  assert.equal(richCard.querySelector('[role="heading"]').getAttribute('aria-level'), '1');
  assert.equal(richCard.querySelector('strong').textContent, 'b');
  assert.equal(richCard.querySelector('em').textContent, 'i');
  assert.equal(richCard.querySelector('s').textContent, 's');
  assert.equal(richCard.querySelector('code.memo-md-code').textContent, 'code');

  // Pure helper toggleTaskItem unit cases
  assert.equal(toggleTaskItem('- [ ] a', 0), '- [x] a');
  assert.equal(toggleTaskItem('* [ ] b', 0), '* [x] b');
  assert.equal(toggleTaskItem('+ [ ] c', 0), '+ [x] c');
  assert.equal(toggleTaskItem('  * [X] nested  \r\nnext', 0), '  * [ ] nested  \r\nnext', 'nested [X] -> [ ] keeps every other byte identical');
  assert.equal(
    toggleTaskItem('- [x] **bold** _em_\n- [ ] second', 1),
    '- [x] **bold** _em_\n- [x] second',
    'checked line with inline formatting does not shift task index'
  );
  assert.equal(
    toggleTaskItem('- [x] **bold** _em_\n- [ ] second', 0),
    '- [ ] **bold** _em_\n- [ ] second'
  );
  const fencedSample = '```\n- [ ] backtick fence\n```\n~~~\n- [ ] tilde fence\n~~~\n`- [ ] inline code`\n- [ ] real task\n';
  assert.equal(
    toggleTaskItem(fencedSample, 0),
    '```\n- [ ] backtick fence\n```\n~~~\n- [ ] tilde fence\n~~~\n`- [ ] inline code`\n- [x] real task\n',
    'fenced (``` and ~~~) and inline-code lines are skipped'
  );
  assert.equal(toggleTaskItem(fencedSample, 1), null, 'out-of-range index returns null');
  assert.equal(toggleTaskItem(fencedSample, -1), null, 'negative index returns null');
  assert.equal(toggleTaskItem(fencedSample, 0.5), null, 'non-integer index returns null');
  assert.equal(toggleTaskItem(null, 0), null, 'non-string input returns null');

  // Hold A's response across a stale unrelated SSE, then write B before A's echo.
  for (const editing of [false, true]) {
    remote = [{ id: 'overlap', text: '- [ ] A\n- [ ] B' }, { id: 'editor', text: 'draft' }];
    memo.open(true, false); await flush();
    if (editing) ids['memo-list'].querySelector('[data-memo-id="editor"] .memo-text').fire('click');
    let held;
    writeHook = (req, apply) => new Promise(resolve => { held = { req, apply, resolve }; });
    const a = ids['memo-list'].querySelector('[data-memo-id="overlap"] [data-task-idx="0"]');
    a.checked = true; a.fire('change');
    assert.equal(held.req.text, '- [x] A\n- [ ] B');
    memo.receive({ memos: remote.map(m => ({ ...m, text: m.id === 'editor' ? 'unrelated SSE' : m.text })) });
    held.resolve(held.apply());
    await flush();
    writeHook = null;
    const b = ids['memo-list'].querySelector('[data-memo-id="overlap"] [data-task-idx="1"]');
    assert.equal(b.disabled, false, 'settled toggle allows the next task');
    b.checked = true; b.fire('change');
    await flush();
    assert.equal(remote[0].text, '- [x] A\n- [x] B', 'B preserves A before A echo, editing=' + editing);
    memo.receive({ memos: remote.map(m => ({ ...m })) });
    if (editing) ids['memo-list'].querySelector('textarea').fire('keydown', { key: 'Escape' });
  }

  // Toggle lifecycle: held POST, no edit open, disabled controls on toggling memo only,
  // #memo-input stays enabled with draft, second toggle on same memo ignored, toggle on other memo proceeds,
  // masonry columns unchanged after settle, focus restored.
  remote = [
    { id: 'm1', text: 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\n- [ ] first\n- [ ] second' },
    { id: 'm2', text: '- [ ] other' },
    { id: 'm3', text: 'mid text' },
    { id: 'm4', text: 'tiny' }
  ];
  memo.open(true, false); await flush();
  const colsBeforeToggle = columns();
  ids['memo-input'].value = 'draft stays alive';
  let heldRequests = [];
  writeHook = (req, apply) => new Promise(resolve => { heldRequests.push({ req, apply, resolve }); });
  const m1Row = ids['memo-list'].querySelector('[data-memo-id="m1"]');
  const m1Cb0 = m1Row.querySelector('[data-task-idx="0"]');
  const m1Cb1 = m1Row.querySelector('[data-task-idx="1"]');
  const m1Del = m1Row.querySelector('.memo-delete');
  // Clicking the checkbox or its label wrapper must not open inline editor
  m1Cb0.focus();
  m1Cb0.fire('click', { bubbles: true });
  m1Cb0.parentNode.fire('click', { bubbles: true });
  assert.equal(ids['memo-list'].querySelector('textarea'), null, 'clicking checkbox/label does not open editor');
  m1Cb0.checked = true;
  m1Cb0.fire('change');
  assert.equal(heldRequests.length, 1, 'toggle sends one POST');
  assert.deepEqual(heldRequests[0].req, {
    action: 'edit',
    id: 'm1',
    text: 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\n- [x] first\n- [ ] second'
  });
  assert.equal(m1Cb0.disabled, true, 'toggling memo checkbox 0 disabled while held');
  assert.equal(m1Cb1.disabled, true, 'toggling memo checkbox 1 disabled while held');
  assert.equal(m1Del.disabled, true, 'toggling memo delete button disabled while held');
  assert.equal(ids['memo-input'].disabled, false, '#memo-input stays enabled during toggle');
  assert.equal(ids['memo-input'].value, 'draft stays alive', '#memo-input draft preserved');
  // Clicking .memo-text on a memo with a pending toggle refuses to open edit
  m1Row.querySelector('.memo-text').fire('click');
  assert.equal(ids['memo-list'].querySelector('textarea'), null, 'edit() refuses to open during pending toggle');
  // Second change on same memo while held sends nothing
  m1Cb1.checked = true;
  m1Cb1.fire('change');
  assert.equal(heldRequests.length, 1, 'second toggle on same memo while held sends nothing');
  assert.equal(m1Cb1.checked, false, 'ignored second toggle restores unchecked state');
  // Toggle on another memo proceeds independently
  const m2Row = ids['memo-list'].querySelector('[data-memo-id="m2"]');
  const m2Cb0 = m2Row.querySelector('[data-task-idx="0"]');
  m2Cb0.checked = true;
  m2Cb0.fire('change');
  assert.equal(heldRequests.length, 2, 'toggle on another memo proceeds while first is held');
  assert.deepEqual(heldRequests[1].req, { action: 'edit', id: 'm2', text: '- [x] other' });

  // SSE receive while m1 toggle is held renders pending state with m1's ✕ and checkboxes still disabled
  memo.receive({ memos: remote.map(m => ({ ...m })), count: remote.length });
  const m1RowAfterSSE = ids['memo-list'].querySelector('[data-memo-id="m1"]');
  assert.equal(m1RowAfterSSE.querySelector('[data-task-idx="0"]').checked, true, 'SSE during held toggle preserves optimistic checked state');
  assert.equal(m1RowAfterSSE.querySelector('[data-task-idx="0"]').disabled, true, 'SSE during held toggle keeps checkbox disabled');
  assert.equal(m1RowAfterSSE.querySelector('.memo-delete').disabled, true, 'SSE during held toggle keeps delete button disabled');

  // Settle both toggles (note: syncGen bumped by SSE above, so also deliver SSE echo for final settled state)
  heldRequests[0].resolve(heldRequests[0].apply());
  heldRequests[1].resolve(heldRequests[1].apply());
  heldRequests = [];
  writeHook = null;
  await flush();
  memo.receive({ memos: remote.map(m => ({ ...m })), count: remote.length });
  assert.deepEqual(columns(), colsBeforeToggle, 'columns unchanged after toggle settle and SSE text-only echo');
  assert.equal(ids['memo-list'].querySelector('[data-memo-id="m1"] [data-task-idx="0"]').checked, true);
  assert.equal(ids['memo-list'].querySelector('[data-memo-id="m2"] [data-task-idx="0"]').checked, true);

  // Focus restore on clean toggle settle (without intervening SSE)
  const m1Cb1Fresh = ids['memo-list'].querySelector('[data-memo-id="m1"] [data-task-idx="1"]');
  m1Cb1Fresh.focus();
  m1Cb1Fresh.checked = true;
  m1Cb1Fresh.fire('change');
  await flush();
  assert.equal(focused, ids['memo-list'].querySelector('[data-memo-id="m1"] [data-task-idx="1"]'), 'focus returns to toggled checkbox after settle');

  // Toggle failure rollback: checkbox returns to prior state, #memo-status shows error, remote unchanged
  const beforeFailText = remote.find(m => m.id === 'm2').text;
  failWrite = true;
  const m2CbFail = ids['memo-list'].querySelector('[data-memo-id="m2"] [data-task-idx="0"]');
  m2CbFail.checked = false;
  m2CbFail.fire('change');
  await flush();
  assert.equal(ids['memo-list'].querySelector('[data-memo-id="m2"] [data-task-idx="0"]').checked, true, 'failed toggle restores prior checked state');
  assert.equal(ids['memo-status'].textContent, 'save failed', 'failed toggle reports error in #memo-status');
  assert.equal(remote.find(m => m.id === 'm2').text, beforeFailText, 'remote unchanged on failed toggle');

  // SSE text-only update keeps columns even after an edit kept placement; same when deferred during an inline edit and applied on Esc
  ids['memo-list'].querySelector('[data-memo-id="m2"] .memo-text').fire('click');
  area = ids['memo-list'].querySelector('textarea');
  area.value = '- [x] ' + 'w'.repeat(70);
  area.fire('keydown', { key: 'Enter', ctrlKey: true }); await flush();
  const colsAfterGrowingEdit = columns();
  memo.receive({
    memos: remote.map(m => m.id === 'm2' ? { id: m.id, text: '- [ ] ' + 'w'.repeat(70) } : { ...m }),
    count: remote.length
  });
  assert.deepEqual(columns(), colsAfterGrowingEdit.map(col => col.map(t => t)), 'SSE text-only update keeps placement');
  // Defer a text-only SSE update during inline edit, then cancel with Esc -> placement kept
  ids['memo-list'].querySelector('[data-memo-id="m3"] .memo-text').fire('click');
  area = ids['memo-list'].querySelector('textarea');
  area.value = 'editing m3';
  memo.receive({
    memos: remote.map(m => m.id === 'm2' ? { id: m.id, text: '- [x] ' + 'w'.repeat(70) } : { ...m }),
    count: remote.length
  });
  area.fire('keydown', { key: 'Escape' });
  assert.deepEqual(columns(), colsAfterGrowingEdit, 'deferred text-only SSE applied on Esc keeps placement');

  // Open inline edit on another memo survives a toggle settle
  heldRequests = [];
  writeHook = (req, apply) => new Promise(resolve => { heldRequests.push({ req, apply, resolve }); });
  const m1ToggleCb = ids['memo-list'].querySelector('[data-memo-id="m1"] [data-task-idx="0"]');
  m1ToggleCb.checked = false;
  m1ToggleCb.fire('change');
  assert.equal(heldRequests.length, 1);
  // Open inline edit on m3 while m1 toggle is held
  ids['memo-list'].querySelector('[data-memo-id="m3"] .memo-text').fire('click');
  const openEditArea = ids['memo-list'].querySelector('textarea');
  openEditArea.value = 'still typing on m3';
  heldRequests[0].resolve(heldRequests[0].apply());
  heldRequests = [];
  writeHook = null;
  await flush();
  assert.equal(ids['memo-list'].querySelector('textarea'), openEditArea, 'open inline edit on another memo survives toggle settle');
  assert.equal(openEditArea.value, 'still typing on m3', 'open inline edit value preserved across toggle settle');
  const m1CbSettledInPlace = ids['memo-list'].querySelector('[data-memo-id="m1"] [data-task-idx="0"]');
  assert.equal(m1CbSettledInPlace.checked, false, 'settled toggle updates checkbox in place during edit');
  assert.equal(m1CbSettledInPlace.disabled, false, 'settled toggle re-enables checkbox in place during edit');
  // Chained toggle on another task of the same memo while the other editor stays open must read
  // the latest settled state (preserving the first toggle instead of reverting to render-time m.text).
  const m1Cb1InPlace = ids['memo-list'].querySelector('[data-memo-id="m1"] [data-task-idx="1"]');
  m1Cb1InPlace.checked = false;
  m1Cb1InPlace.fire('change');
  await flush();
  assert.equal(ids['memo-list'].querySelector('textarea'), openEditArea, 'second toggle during open edit still preserves textarea');
  assert.equal(openEditArea.value, 'still typing on m3');
  assert.equal(
    remote.find(m => m.id === 'm1').text,
    'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\n- [ ] first\n- [ ] second',
    'chained toggle during open edit preserves both task changes'
  );
  openEditArea.fire('keydown', { key: 'Escape' });
  assert.equal(ids['memo-list'].querySelector('[data-memo-id="m1"] [data-task-idx="0"]').checked, false);
  assert.equal(ids['memo-list'].querySelector('[data-memo-id="m1"] [data-task-idx="1"]').checked, false);

  // Deferred SSE structural drift (insertion, removal, reordering) while another memo's inline
  // editor is open must never apply a stale taskIdx to a different task, and must keep the open editor intact.
  // 1) Insertion: original task shifts from index 0 to index 1
  remote = [{ id: 'a', text: '- [ ] original' }, { id: 'b', text: 'editor host' }];
  memo.open(true, false); await flush();
  ids['memo-list'].querySelector('[data-memo-id="b"] .memo-text').fire('click');
  let bEdit = ids['memo-list'].querySelector('textarea');
  bEdit.value = 'editing b during insert';
  remote = [{ id: 'a', text: '- [ ] inserted\n- [ ] original' }, { id: 'b', text: 'editor host' }];
  memo.receive({ memos: remote.map(m => ({ ...m })), count: remote.length });
  let postsBefore = posts();
  const staleInsertCb = ids['memo-list'].querySelector('[data-memo-id="a"] [data-task-idx="0"]');
  staleInsertCb.checked = true;
  staleInsertCb.fire('change');
  await flush();
  assert.equal(posts(), postsBefore, 'stale checkbox after SSE insertion sends no POST');
  assert.equal(remote[0].text, '- [ ] inserted\n- [ ] original', 'unseen inserted task is not wrongly checked');
  assert.equal(ids['memo-list'].querySelector('textarea'), bEdit, 'open inline editor on memo b survives reconciliation');
  assert.equal(bEdit.value, 'editing b during insert');
  const reconciledInsertCbs = ids['memo-list'].querySelectorAll('[data-memo-id="a"] input[type="checkbox"]');
  assert.deepEqual(reconciledInsertCbs.map(c => c.getAttribute('aria-label')), ['inserted', 'original'], 'card reconciles in place with current tasks');
  // Clicking the reconciled original checkbox (now index 1) toggles the intended task
  reconciledInsertCbs[1].checked = true;
  reconciledInsertCbs[1].fire('change');
  await flush();
  assert.equal(remote[0].text, '- [ ] inserted\n- [x] original', 'subsequent toggle after reconciliation checks original task');
  assert.equal(ids['memo-list'].querySelector('textarea'), bEdit, 'editor b still intact after reconciled toggle');
  bEdit.fire('keydown', { key: 'Escape' });

  // 2) Removal: removing the first task shifts the second task to index 0
  remote = [{ id: 'a', text: '- [ ] first\n- [ ] second' }, { id: 'b', text: 'editor host' }];
  memo.open(true, false); await flush();
  ids['memo-list'].querySelector('[data-memo-id="b"] .memo-text').fire('click');
  bEdit = ids['memo-list'].querySelector('textarea');
  bEdit.value = 'editing b during removal';
  remote = [{ id: 'a', text: '- [ ] second' }, { id: 'b', text: 'editor host' }];
  memo.receive({ memos: remote.map(m => ({ ...m })), count: remote.length });
  postsBefore = posts();
  const staleRemoveCb = ids['memo-list'].querySelector('[data-memo-id="a"] [data-task-idx="0"]');
  staleRemoveCb.checked = true;
  staleRemoveCb.fire('change');
  await flush();
  assert.equal(posts(), postsBefore, 'stale checkbox after SSE removal sends no POST');
  assert.equal(remote[0].text, '- [ ] second', 'remaining task is not wrongly toggled after removal');
  assert.equal(ids['memo-list'].querySelector('textarea'), bEdit, 'editor b survives removal reconciliation');
  assert.deepEqual(ids['memo-list'].querySelectorAll('[data-memo-id="a"] input[type="checkbox"]').map(c => c.getAttribute('aria-label')), ['second']);
  bEdit.fire('keydown', { key: 'Escape' });

  // 3) Reordering: swapping tasks changes which task lives at index 0
  remote = [{ id: 'a', text: '- [ ] first\n- [ ] second' }, { id: 'b', text: 'editor host' }];
  memo.open(true, false); await flush();
  ids['memo-list'].querySelector('[data-memo-id="b"] .memo-text').fire('click');
  bEdit = ids['memo-list'].querySelector('textarea');
  bEdit.value = 'editing b during reorder';
  remote = [{ id: 'a', text: '- [ ] second\n- [ ] first' }, { id: 'b', text: 'editor host' }];
  memo.receive({ memos: remote.map(m => ({ ...m })), count: remote.length });
  postsBefore = posts();
  const staleReorderCb = ids['memo-list'].querySelector('[data-memo-id="a"] [data-task-idx="0"]');
  staleReorderCb.checked = true;
  staleReorderCb.fire('change');
  await flush();
  assert.equal(posts(), postsBefore, 'stale checkbox after SSE reorder sends no POST');
  assert.equal(remote[0].text, '- [ ] second\n- [ ] first', 'reordered task is not wrongly checked');
  assert.equal(ids['memo-list'].querySelector('textarea'), bEdit, 'editor b survives reorder reconciliation');
  const reconciledReorderCbs = ids['memo-list'].querySelectorAll('[data-memo-id="a"] input[type="checkbox"]');
  assert.deepEqual(reconciledReorderCbs.map(c => c.getAttribute('aria-label')), ['second', 'first']);
  reconciledReorderCbs[1].checked = true;
  reconciledReorderCbs[1].fire('change');
  await flush();
  assert.equal(remote[0].text, '- [ ] second\n- [x] first', 'toggling reconciled task after reorder checks intended task');
  bEdit.fire('keydown', { key: 'Escape' });

  // Read-only (local = false): checkboxes render disabled
  local = false;
  remote = [{ id: 'ro', text: '- [ ] readonly task' }];
  memo.open(true, false); await flush();
  const roCb = ids['memo-list'].querySelector('input[type="checkbox"]');
  assert.ok(roCb, 'checkbox renders in read-only mode');
  assert.equal(roCb.disabled, true, 'checkbox is disabled when read-only');

  // Fallback without WsMdParser: renders via textLinks(), no checkboxes, toggleTaskItem returns null
  const savedParser = window.WsMdParser;
  window.WsMdParser = null;
  local = true;
  remote = [{ id: 'fb', text: '- [ ] plain https://example.com' }];
  memo.open(true, false); await flush();
  assert.equal(ids['memo-list'].querySelectorAll('input[type="checkbox"]').length, 0, 'no checkboxes without WsMdParser');
  assert.equal(ids['memo-list'].querySelectorAll('a').length, 1, 'fallback textLinks still links URLs');
  assert.equal(toggleTaskItem('- [ ] a', 0), null, 'toggleTaskItem returns null without WsMdParser');
  window.WsMdParser = savedParser;

  remote = []; memo.open(true, false); await flush();
  assert.equal(ids['memo-list'].querySelector('.memo-empty').textContent, 'No memos yet.');
  assert.equal(ids['memo-n'].textContent, '0');
})().catch(e => { console.error(e); process.exitCode = 1; });
