'use strict';
// The explorer's native drag-and-drop and clipboard glue: files-dnd.js's pure
// helpers, a row's dragstart and the Download / Copy file(s) menu items and
// Ctrl/Cmd+C on the real files.js (driven through the fake DOM of
// testdata/files-dblclick-open.test.cjs), and the composer's drop of the
// explorer's paths.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ASSETS = path.join(__dirname, 'assets');
const MIME = 'application/x-ws-explorer-paths';

function loadDnd(props, extra) {
  const window = Object.assign({}, props);
  vm.runInNewContext(fs.readFileSync(path.join(ASSETS, 'files-dnd.js'), 'utf8'), Object.assign({ window, URL, setTimeout, clearTimeout }, extra));
  return window.WsFilesDnd;
}

// fakeTimers is a clock a test advances: the grace window is 400 ms and the
// hard cap a minute, neither of which a test should wait for.
function fakeTimers() {
  let now = 0, seq = 0;
  const queue = new Map();
  return {
    setTimeout(fn, ms) { const id = ++seq; queue.set(id, { at: now + ms, fn }); return id; },
    clearTimeout(id) { queue.delete(id); },
    advance(ms) {
      now += ms;
      for (;;) {
        let next = null;
        for (const [id, t] of queue) if (t.at <= now && (!next || t.at < next[1].at)) next = [id, t];
        if (!next) return;
        queue.delete(next[0]);
        next[1].fn();
      }
    },
    get pending() { return queue.size; },
  };
}

// fakeDocument records the document-level listeners files-dnd.js installs.
function fakeDocument() {
  const listeners = {};
  return {
    listeners,
    addEventListener(type, fn) { listeners[type] = fn; },
    event(type, extra) {
      return Object.assign({ type, defaultPrevented: false, dataTransfer: { dropEffect: '' }, preventDefault() { this.defaultPrevented = true; } }, extra);
    },
  };
}

// loadHarness borrows the explorer harness (a fake DOM and files.js loaded
// from the same fragment list as the page) from the dblclick test without
// running its tests, and adds the URL global a page has.
function loadHarness() {
  const file = path.join(__dirname, 'testdata', 'files-dblclick-open.test.cjs');
  const src = fs.readFileSync(file, 'utf8');
  const head = src.slice(0, src.indexOf("\ntest('single-click"));
  assert.ok(head.includes('function makeHarness('), 'harness source not found');
  const patched = head.replace('fetch: fetchControlled,', 'fetch: fetchControlled, URL,');
  assert.notEqual(patched, head, 'harness context no longer lists fetch');
  const req = id => require(id.startsWith('.') ? path.join(__dirname, 'testdata', id) : id);
  return new Function('require', patched + '\nreturn { makeHarness, settle };')(req);
}
const { makeHarness, settle } = loadHarness();

function transfer() {
  const data = {};
  return { data, effectAllowed: '', setData(type, value) { data[type] = value; } };
}

async function explorer(opts) {
  const h = makeHarness(Object.assign({
    entries: [{ name: 'a.txt' }, { name: 'b.png' }, { name: 'dir', dir: true }, { name: 'gone.txt', gone: true }],
  }, opts));
  h.win.location = { href: 'http://fixture.invalid/' };
  h.instance.shown();
  await settle();
  h.makeContainersVisible();
  return h;
}

function drag(h, name) {
  const dt = transfer();
  const ev = h.row(name).fire('dragstart', { dataTransfer: dt });
  return { dt, ev };
}

test('files-dnd helpers: names, DownloadURL header, mime, copy key, copy guards', () => {
  const D = loadDnd();
  assert.equal(D.PATHS_MIME, MIME);
  assert.equal(D.mimeOf('x.PNG'), 'image/png');
  assert.equal(D.mimeOf('x.unknownext'), 'application/octet-stream');
  assert.equal(D.mimeOf('Makefile'), 'application/octet-stream');
  assert.equal(D.safeName('a:b/c\\d\n.txt'), 'a_b_c_d_.txt');
  assert.equal(D.safeName(''), 'download');
  assert.equal(D.downloadHeader('r: e.png', 'http://h/x?y=1:2'), 'image/png:r_ e.png:http://h/x?y=1:2');
  assert.equal(D.downloadURL('http://h:1/', '/s/abc/', 'a b/é.txt', '/root dir'), 'http://h:1/s/abc/fs/download?path=a%20b%2F%C3%A9.txt&root=%2Froot%20dir');
  assert.equal(D.downloadURL('http://h:1/', '/s/abc/', 'a.txt', ''), 'http://h:1/s/abc/fs/download?path=a.txt');

  const key = (k, m) => Object.assign({ key: k }, m);
  assert.equal(D.isCopyKey(key('c', { ctrlKey: true })), true);
  assert.equal(D.isCopyKey(key('C', { metaKey: true })), true);
  for (const m of [{}, { ctrlKey: true, shiftKey: true }, { ctrlKey: true, altKey: true }, { shiftKey: true }]) assert.equal(D.isCopyKey(key('c', m)), false);
  assert.equal(D.isCopyKey(key('v', { ctrlKey: true })), false);
  // A Korean layout reports the C key as "ㅊ": the physical code decides.
  assert.equal(D.isCopyKey({ key: 'ㅊ', code: 'KeyC', ctrlKey: true }), true);
  assert.equal(D.isCopyKey({ key: 'Process', code: 'KeyC', metaKey: true }), true);
  assert.equal(D.isCopyKey({ key: 'ㅊ', code: 'KeyV', ctrlKey: true }), false);
  // Dvorak puts "j" on the physical C key: that is Ctrl/Cmd+J, never copy.
  assert.equal(D.isCopyKey({ key: 'j', code: 'KeyC', ctrlKey: true }), false);
  assert.equal(D.isCopyKey({ key: 'J', code: 'KeyC', metaKey: true }), false);
  // ...and its "c" sits on another physical key, which still copies.
  assert.equal(D.isCopyKey({ key: 'c', code: 'KeyJ', ctrlKey: true }), true);
  assert.equal(D.isCopyKey({ key: 'ㅊ', code: 'KeyC' }), false, 'no modifier');
  assert.equal(D.isCopyKey({ key: 'ㅊ', code: 'KeyC', ctrlKey: true, shiftKey: true }), false);
  // A keydown inside an IME composition is never the copy command.
  assert.equal(D.isCopyKey({ key: 'c', code: 'KeyC', ctrlKey: true, isComposing: true }), false);
  assert.equal(D.isCopyKey({ key: 'ㅊ', code: 'KeyC', ctrlKey: true, isComposing: true }), false);
  const ok = { focused: true, editable: false, textSelected: false, local: true, count: 2, busy: false };
  const ev = key('c', { ctrlKey: true });
  assert.equal(D.canCopy(ev, ok), true);
  for (const bad of [{ focused: false }, { editable: true }, { textSelected: true }, { local: false }, { count: 0 }, { busy: true }]) {
    assert.equal(D.canCopy(ev, Object.assign({}, ok, bad)), false, JSON.stringify(bad));
  }
  assert.equal(D.canCopy(ev, null), false);

  const one = transfer();
  assert.equal(D.start({ dataTransfer: one }, [{ path: 'a b.txt', name: 'a b.txt', dir: false }], 'http://h/dl'), true);
  assert.equal(one.effectAllowed, 'copy');
  assert.deepEqual(JSON.parse(one.data[MIME]), ['a b.txt']);
  assert.equal(one.data['text/plain'], 'a b.txt');
  assert.equal(one.data.DownloadURL, 'text/plain:a b.txt:http://h/dl');
  const many = transfer();
  D.start({ dataTransfer: many }, [{ path: 'a', name: 'a' }, { path: 'b', name: 'b' }], 'http://h/dl');
  assert.equal(many.data['text/plain'], 'a\nb');
  assert.equal('DownloadURL' in many.data, false);
  const folder = transfer();
  D.start({ dataTransfer: folder }, [{ path: 'd', name: 'd', dir: true }], 'http://h/dl');
  assert.equal('DownloadURL' in folder.data, false);
  assert.equal(D.start({ dataTransfer: transfer() }, [], ''), false);
});

test('a file row drags its path and a DownloadURL; a folder row drags its path only', async () => {
  const h = await explorer({});
  const { dt } = drag(h, 'a.txt');
  assert.equal(h.row('a.txt').draggable, true);
  // A local viewer may also move the row onto another folder (files-write.js).
  assert.equal(dt.effectAllowed, 'copyMove');
  assert.deepEqual(JSON.parse(dt.data[MIME]), ['a.txt']);
  assert.equal(dt.data['text/plain'], 'a.txt');
  assert.match(dt.data.DownloadURL, /^text\/plain:a\.txt:http:\/\/fixture\.invalid\/.*fs\/download\?path=a\.txt$/);
  // The row a drag starts on becomes the selection.
  assert.equal(h.instance.selection().path, 'a.txt');

  const folder = drag(h, 'dir');
  assert.deepEqual(JSON.parse(folder.dt.data[MIME]), ['dir']);
  assert.equal('DownloadURL' in folder.dt.data, false);
  assert.notEqual(h.row('gone.txt').draggable, true, 'a deleted entry is not draggable');
  h.instance.destroy();
});

test('dragging a selected row drags the whole selection; an unselected row drags alone', async () => {
  const h = await explorer({});
  h.row('a.txt').fire('click', {});
  h.row('b.png').fire('click', { ctrlKey: true });
  const sel = drag(h, 'b.png');
  assert.deepEqual(JSON.parse(sel.dt.data[MIME]), ['a.txt', 'b.png']);
  assert.equal(sel.dt.data['text/plain'], 'a.txt\nb.png');
  assert.equal('DownloadURL' in sel.dt.data, false, 'a multi-file drag has no single download');
  const other = drag(h, 'dir');
  assert.deepEqual(JSON.parse(other.dt.data[MIME]), ['dir']);
  assert.deepEqual(h.container.querySelectorAll('.fentry.sel').map(n => n.getAttribute('data-entry')), ['dir']);
  h.instance.destroy();
});

test('a remote viewer drags and downloads but has no Copy file(s)', async () => {
  const h = await explorer({ localViewer: false });
  const remoteDrag = drag(h, 'a.txt').dt;
  assert.match(remoteDrag.data.DownloadURL, /fs\/download\?path=a\.txt$/);
  assert.equal(remoteDrag.effectAllowed, 'copy', 'a remote viewer never moves');
  h.row('a.txt').fire('contextmenu', { clientX: 5, clientY: 5 });
  const labels = h.doc.querySelector('.fmenu').querySelectorAll('button').map(b => b.textContent);
  assert.ok(labels.includes('js.files.menu.download'), labels.join());
  assert.equal(labels.includes('js.files.menu.copyfiles'), false);
  h.instance.destroy();
});

test('the row menu downloads one file and copies the selection as files', async () => {
  const h = await explorer({});
  const anchors = [];
  const create = h.doc.createElement;
  h.doc.createElement = tag => { const n = create.call(h.doc, tag); if (tag === 'a') anchors.push(n); return n; };
  const item = label => h.doc.querySelector('.fmenu').querySelectorAll('button').find(b => b.textContent === label);

  h.row('a.txt').fire('contextmenu', { clientX: 5, clientY: 5 });
  item('js.files.menu.download').fire('click');
  assert.equal(anchors.length, 1);
  assert.match(anchors[0].href, /^http:\/\/fixture\.invalid\/.*fs\/download\?path=a\.txt$/);
  assert.equal(anchors[0].download, '');
  assert.equal(h.posts.length, 0);

  h.row('a.txt').fire('contextmenu', { clientX: 5, clientY: 5 });
  item('js.files.menu.copyfiles').fire('click');
  assert.deepEqual(h.posts, [{ route: 'fs/clipboard-copy', body: { paths: ['a.txt'], root: '' } }]);
  assert.equal(h.toasts.at(-1), 'js.files.clipboard.copied:1');

  h.row('a.txt').fire('click', {});
  h.row('b.png').fire('click', { ctrlKey: true });
  h.row('b.png').fire('contextmenu', { clientX: 5, clientY: 5 });
  const labels = h.doc.querySelector('.fmenu').querySelectorAll('button').map(b => b.textContent);
  assert.equal(labels.includes('js.files.menu.download'), false, 'no Download for a multi-selection');
  item('js.files.menu.copyfiles').fire('click');
  assert.deepEqual(h.posts.at(-1), { route: 'fs/clipboard-copy', body: { paths: ['a.txt', 'b.png'], root: '' } });
  assert.equal(h.toasts.at(-1), 'js.files.clipboard.copied:2');

  h.row('dir').fire('contextmenu', { clientX: 5, clientY: 5 });
  assert.equal(h.doc.querySelector('.fmenu').querySelectorAll('button').some(b => b.textContent === 'js.files.menu.download'), false, 'no Download for a folder');
  h.closeMenu();
  h.instance.destroy();
});

test('a failed copy toasts the refusal', async () => {
  const h = await explorer({ onPost: (route, body, cb) => cb(false, 'every path must name an entry inside the root') });
  h.row('a.txt').fire('click', {});
  h.row('a.txt').focus();
  const ev = h.doc.fire('keydown', { key: 'c', ctrlKey: true, target: h.row('a.txt') });
  assert.equal(ev.defaultPrevented, true);
  assert.equal(h.toasts.at(-1), 'js.files.clipboard.failed:every path must name an entry inside the root');
  h.instance.destroy();
});

test('Ctrl/Cmd+C copies the selection only when the explorer clearly owns the key', async () => {
  const h = await explorer({});
  const press = (target, mods) => h.doc.fire('keydown', Object.assign({ key: 'c', target }, mods || { ctrlKey: true }));
  const row = () => h.row('a.txt');
  const copies = () => h.posts.filter(p => p.route === 'fs/clipboard-copy').length;

  row().focus();
  assert.notEqual(press(row()).defaultPrevented, true, 'nothing selected: the browser copies');
  assert.equal(copies(), 0);

  row().fire('click', {});
  row().focus();
  assert.equal(press(row()).defaultPrevented, true);
  assert.deepEqual(h.posts.at(-1), { route: 'fs/clipboard-copy', body: { paths: ['a.txt'], root: '' } });
  assert.equal(copies(), 1);
  assert.equal(press(row(), { metaKey: true }).defaultPrevented, true, 'Cmd+C on macOS');
  assert.equal(copies(), 2);

  for (const mods of [{ ctrlKey: true, shiftKey: true }, { ctrlKey: true, altKey: true }, {}]) {
    assert.notEqual(press(row(), mods).defaultPrevented, true);
  }
  assert.equal(copies(), 2);

  // A text field keeps its own copy, even inside the pane.
  const q = h.container.querySelector('.fq');
  q.focus();
  assert.notEqual(press(q).defaultPrevented, true, 'the search box copies text');
  // Text selected on the page keeps the browser's copy.
  row().focus();
  h.win.getSelection = () => ({ isCollapsed: false, toString: () => 'some words' });
  assert.notEqual(press(row()).defaultPrevented, true, 'a text selection copies text');
  h.win.getSelection = () => ({ isCollapsed: true, toString: () => '' });
  assert.equal(press(row()).defaultPrevented, true, 'a collapsed caret does not count');
  assert.equal(copies(), 3);
  // Focus outside the pane.
  h.doc.body.focus();
  assert.notEqual(press(h.doc.body).defaultPrevented, true);
  // An open menu owns the keys.
  row().focus();
  row().fire('contextmenu', { clientX: 5, clientY: 5 });
  assert.notEqual(press(h.doc.querySelector('.fmenu')).defaultPrevented, true);
  h.closeMenu();
  assert.equal(copies(), 3);
  h.instance.destroy();

  // A remote viewer never copies: the host clipboard is not theirs.
  const remote = await explorer({ localViewer: false });
  remote.row('a.txt').fire('click', {});
  remote.row('a.txt').focus();
  assert.notEqual(remote.doc.fire('keydown', { key: 'c', ctrlKey: true, target: remote.row('a.txt') }).defaultPrevented, true);
  assert.equal(remote.posts.length, 0);
  remote.instance.destroy();
});

function composerDrop() {
  const src = fs.readFileSync(path.join(ASSETS, 'dashboard-composer-images.js'), 'utf8');
  const a = src.indexOf('// EXPLORER-DROP-BEGIN'), b = src.indexOf('// EXPLORER-DROP-END');
  assert.ok(a > 0 && b > a, 'explorer drop block not found');
  const classes = new Set(), listeners = {}, attached = [];
  const composer = {
    classList: { add: c => classes.add(c), remove: c => classes.delete(c) },
    addEventListener: (type, fn) => { listeners[type] = fn; },
  };
  const state = { focused: 0 };
  const ctext = { focus() { state.focused++; } };
  const native = { paths: null, consumed: 0 };
  const consume = () => { native.consumed++; native.paths = null; };
  new Function('attachExplorerPath', 'ctext', 'composer', 'nativeExplorer', 'nativeConsume', src.slice(a, b))(p => attached.push(p), ctext, composer, () => native.paths, consume);
  const event = (types, payload) => ({
    prevented: false, preventDefault() { this.prevented = true; },
    dataTransfer: { types, dropEffect: '', getData: t => (t === MIME ? payload : '') },
  });
  return { classes, listeners, attached, state, event, native };
}

test('the composer takes the explorer paths as @ references and never submits', () => {
  const c = composerDrop();
  const over = c.event(['Files']);
  c.listeners.dragover(over);
  assert.equal(over.prevented, false, 'a file drag is left to the image handler');
  assert.equal(c.classes.has('drop'), false);

  const hover = c.event([MIME, 'text/plain']);
  c.listeners.dragover(hover);
  assert.equal(hover.prevented, true);
  assert.equal(hover.dataTransfer.dropEffect, 'copy');
  assert.equal(c.classes.has('drop'), true);

  const drop = c.event([MIME, 'text/plain'], JSON.stringify(['a b.txt', 'dir/c.go']));
  c.listeners.drop(drop);
  assert.equal(drop.prevented, true);
  assert.equal(c.classes.has('drop'), false);
  assert.equal(c.state.focused, 1);
  assert.deepEqual(c.attached, ['a b.txt', 'dir/c.go']);

  // Text and image drops pass through untouched.
  const plain = c.event(['text/plain'], 'x');
  c.listeners.drop(plain);
  const files = c.event(['Files']);
  c.listeners.drop(files);
  assert.equal(plain.prevented || files.prevented, false);
  assert.equal(c.attached.length, 2);
});

test('the composer drop keeps only well-formed paths, at most 200', () => {
  const c = composerDrop();
  const many = Array.from({ length: 250 }, (_, i) => 'f' + i);
  for (const [payload, want] of [
    ['not json', []],
    ['{"a":1}', []],
    ['"a.txt"', []],
    [JSON.stringify(['ok.txt', 3, null, '', 'nul\u0000.txt', 'x'.repeat(4097), { p: 1 }, 'also.txt']), ['ok.txt', 'also.txt']],
    [JSON.stringify(many), many.slice(0, 200)],
  ]) {
    c.attached.length = 0;
    const ev = c.event([MIME], payload);
    c.listeners.drop(ev);
    assert.equal(ev.prevented, true);
    assert.deepEqual(c.attached, want, payload.slice(0, 40));
  }
});

test('the composer takes a native drag as explorer paths, not as files to attach', () => {
  const c = composerDrop();
  c.native.paths = ['a b.txt', 'dir'];
  const over = c.event(['Files']);
  c.listeners.dragover(over);
  assert.equal(over.prevented, true);
  assert.equal(over.dataTransfer.dropEffect, 'copy');
  assert.equal(c.classes.has('drop'), true);
  const drop = c.event(['Files']);
  c.listeners.drop(drop);
  assert.equal(drop.prevented, true);
  assert.deepEqual(c.attached, ['a b.txt', 'dir']);
  assert.equal(c.native.consumed, 1, 'the drop takes the paths out');
  // Files with no native drag under way stay the image handler's.
  c.native.paths = null;
  const other = c.event(['Files']);
  c.listeners.drop(other);
  assert.equal(other.prevented, false);
  assert.equal(c.attached.length, 2);
});

test('composer file handler stands aside during a native explorer drag', () => {
  const src = fs.readFileSync(path.join(ASSETS, 'dashboard-composer-images.js'), 'utf8');
  assert.match(src, /var hasFiles = function \(e\) \{ return !nativeExplorer\(\) && /);
});

test('nativeStart hands the shell a daemon ticket, never a path, and tracks the drag', async () => {
  assert.equal(loadDnd().nativeStart({ preventDefault() {} }, [{ path: 'a' }], () => {}), false, 'no bridge: the DOM drag goes on');
  const started = [];
  let finish;
  const D = loadDnd({ wsDaemonNativeDrag: { start: ticket => { started.push(ticket); return new Promise(r => { finish = r; }); } } });
  const ev = { prevented: false, preventDefault() { this.prevented = true; } };
  assert.equal(D.nativeStart(ev, [], () => {}), false);
  assert.equal(D.nativeStart(ev, [{ path: 'a' }], null), false);
  assert.equal(ev.prevented, false);
  let ready;
  assert.equal(D.nativeStart(ev, [{ path: 'a b' }, { path: 'dir/c' }], cb => { ready = cb; }), true);
  assert.equal(ev.prevented, true, 'the DOM drag is cancelled');
  assert.deepEqual(D.nativePaths(), ['a b', 'dir/c']);
  D.nativePaths().push('x');
  assert.deepEqual(D.nativePaths(), ['a b', 'dir/c'], 'a copy');
  ready('0123456789abcdef0123456789abcdef');
  assert.deepEqual(started, ['0123456789abcdef0123456789abcdef']);
  assert.notEqual(D.nativePaths(), null, 'held until the shell reports the session over');
  finish({ ok: true });
  await new Promise(r => setImmediate(r));
  assert.notEqual(D.nativePaths(), null, 'and a moment longer, for a drop the page has not seen yet');
  D.nativeConsume();
  assert.equal(D.nativePaths(), null);

  // A daemon refusal ends the drag without calling the shell.
  D.nativeStart(ev, [{ path: 'a' }], cb => cb(''));
  assert.equal(D.nativePaths(), null);
  D.nativeStart(ev, [{ path: 'a' }], cb => cb(42));
  assert.equal(started.length, 1);
  assert.equal(D.nativePaths(), null);
  // A shell that throws or has no promise releases the paths too.
  const bad = loadDnd({ wsDaemonNativeDrag: { start() { throw new Error('x'); } } });
  bad.nativeStart(ev, [{ path: 'a' }], cb => cb('t'.repeat(32)));
  assert.equal(bad.nativePaths(), null);
});

const TICKET = '0123456789abcdef0123456789abcdef';

// nativeRig starts one native drag on a fake clock and document; settle(res)
// is the shell's answer.
function nativeRig() {
  const timers = fakeTimers(), doc = fakeDocument(), errors = [];
  let settle;
  const D = loadDnd({ wsDaemonNativeDrag: { start: () => new Promise(r => { settle = r; }) } }, { setTimeout: timers.setTimeout, clearTimeout: timers.clearTimeout, document: doc });
  const ev = { preventDefault() {} };
  const begin = () => D.nativeStart(ev, [{ path: 'a b' }, { path: 'dir/c' }], cb => cb(TICKET), code => errors.push(code));
  const answer = async res => { settle(res); await Promise.resolve(); await Promise.resolve(); };
  return { D, timers, doc, errors, begin, answer };
}

test('a settled native drag keeps its paths for a grace window, a drop consumes them, and the window expires', async () => {
  // The Windows order: the shell answers first, the page's drop arrives after.
  const rig = nativeRig();
  assert.equal(rig.begin(), true);
  await rig.answer({ ok: true });
  assert.deepEqual(rig.D.nativePaths(), ['a b', 'dir/c'], 'the answer alone does not end it');
  rig.timers.advance(399);
  assert.deepEqual(rig.D.nativePaths(), ['a b', 'dir/c'], 'the drop 399 ms later still sees the paths');
  rig.D.nativeConsume();
  assert.equal(rig.D.nativePaths(), null, 'consumed at once');
  assert.equal(rig.timers.pending, 0, 'no timer is left behind');

  // Unconsumed, the window closes at 400 ms: a later drop of real files is not the explorer's.
  const late = nativeRig();
  late.begin();
  await late.answer({ ok: true });
  late.timers.advance(400);
  assert.equal(late.D.nativePaths(), null);
  assert.equal(late.timers.pending, 0);

  // "not_dropped" is a session that ran, so it gets the window too.
  const none = nativeRig();
  none.begin();
  await none.answer({ ok: false, error: 'not_dropped' });
  assert.notEqual(none.D.nativePaths(), null);
  none.timers.advance(400);
  assert.equal(none.D.nativePaths(), null);
  assert.deepEqual(none.errors, [], 'a drag nobody took is not an error');
});

test('a native drag the shell never answers is cut off, and a stale one never outlives the next drag', async () => {
  const rig = nativeRig();
  rig.begin();
  rig.timers.advance(59999);
  assert.notEqual(rig.D.nativePaths(), null);
  rig.timers.advance(1);
  assert.equal(rig.D.nativePaths(), null, 'a minute, not ten');
  assert.equal(rig.timers.pending, 0);

  const next = nativeRig();
  next.begin();
  next.D.nativeStart({ preventDefault() {} }, [{ path: 'second' }], cb => {}, null);
  assert.deepEqual(next.D.nativePaths(), ['second'], 'a new drag replaces the old one');
  next.timers.advance(60000);
  assert.equal(next.D.nativePaths(), null);
  assert.equal(next.timers.pending, 0);
});

test('a drag the shell refused ends at once, says busy, and stays quiet when the button was already up', async () => {
  const busy = nativeRig();
  busy.begin();
  await busy.answer({ ok: false, error: 'busy' });
  assert.equal(busy.D.nativePaths(), null, 'no OS drag ran, so nothing can drop the paths');
  assert.deepEqual(busy.errors, ['busy']);
  assert.equal(busy.timers.pending, 0);

  for (const error of ['no_drag', 'timeout']) {
    const quiet = nativeRig();
    quiet.begin();
    await quiet.answer({ ok: false, error });
    assert.equal(quiet.D.nativePaths(), null, error);
    assert.deepEqual(quiet.errors, [], error + ' is not worth a message');
    assert.equal(quiet.timers.pending, 0, error);
  }
  for (const error of ['ticket_refused', 'drag_unavailable', 'bad_request']) {
    const failed = nativeRig();
    failed.begin();
    await failed.answer({ ok: false, error });
    assert.equal(failed.D.nativePaths(), null, error);
    assert.deepEqual(failed.errors, [error]);
  }
});

test('while native paths are held a drop outside the composer is refused, not navigated to', async () => {
  const rig = nativeRig();
  const { listeners, event } = rig.doc;
  // No native drag: the document leaves every drag alone.
  const idle = event('dragover');
  listeners.dragover(idle);
  assert.equal(idle.defaultPrevented, false);

  rig.begin();
  const over = event('dragover');
  listeners.dragover(over);
  assert.equal(over.defaultPrevented, true);
  assert.equal(over.dataTransfer.dropEffect, 'none');
  // A target that took the drag (the composer) is not overridden.
  const taken = event('dragover', { defaultPrevented: true });
  listeners.dragover(taken);
  assert.equal(taken.dataTransfer.dropEffect, '');

  const drop = event('drop');
  listeners.drop(drop);
  assert.equal(drop.defaultPrevented, true, 'WebKit does not open the file');
  assert.notEqual(rig.D.nativePaths(), null, 'the grace window, not an immediate end');
  rig.timers.advance(400);
  assert.equal(rig.D.nativePaths(), null);
  const after = event('drop');
  listeners.drop(after);
  assert.equal(after.defaultPrevented, false, 'a later drop of real files is untouched');

  // dragend ends it the same way.
  const ended = nativeRig();
  ended.begin();
  ended.doc.listeners.dragend(ended.doc.event('dragend'));
  ended.timers.advance(400);
  assert.equal(ended.D.nativePaths(), null);
});

test('the shell bridge settles within a minute, and the shell answers a refused request', () => {
  const bridge = fs.readFileSync(path.join(__dirname, 'testdata', 'tauri-0.54', 'drag-bridge.js'), 'utf8');
  assert.match(bridge, /error: 'timeout' \}\), 60000\);/);
  assert.doesNotMatch(bridge, /600000/);
  const dnd = fs.readFileSync(path.join(ASSETS, 'files-dnd.js'), 'utf8');
  assert.match(dnd, /NATIVE_LIVE_MS = 60 \* 1000;/);
  assert.match(dnd, /NATIVE_GRACE_MS = 400;/);
});

test('with the desktop shell a row drag is a native drag through a daemon ticket', async () => {
  const ticket = 'f'.repeat(32);
  const h = await explorer({ onPost: (route, body, cb) => cb(true, { ticket, count: 1 }) });
  const started = [];
  h.win.wsDaemonNativeDrag = { start: t => { started.push(t); return Promise.resolve({ ok: true }); } };
  h.doc.documentElement.setAttribute('data-sysopen', '');
  h.row('a.txt').fire('click', {});
  h.row('b.png').fire('click', { ctrlKey: true });
  const { dt, ev } = drag(h, 'b.png');
  assert.equal(ev.defaultPrevented, true, 'the DOM drag is cancelled');
  assert.deepEqual(dt.data, {}, 'nothing rides the DOM drag');
  assert.deepEqual(h.posts.at(-1), { route: 'fs/drag-prepare', body: { paths: ['a.txt', 'b.png'], root: '' } });
  assert.deepEqual(started, [ticket]);
  await new Promise(r => setImmediate(r));
  h.win.WsFilesDnd.nativeConsume();
  assert.equal(h.win.WsFilesDnd.nativePaths(), null);

  // A refused prepare starts nothing and says why.
  h.posts.length = 0;
  const refused = await explorer({ onPost: (route, body, cb) => cb(false, 'every path must name an entry inside the root') });
  refused.win.wsDaemonNativeDrag = { start: t => { started.push(t); return Promise.resolve(); } };
  refused.doc.documentElement.setAttribute('data-sysopen', '');
  drag(refused, 'a.txt');
  assert.equal(started.length, 1);
  assert.equal(refused.toasts.at(-1), 'js.files.drag.failed:every path must name an entry inside the root');

  // A shell that is already running a drag says busy, and the row says so.
  const busy = await explorer({ onPost: (route, body, cb) => cb(true, { ticket, count: 1 }) });
  busy.win.wsDaemonNativeDrag = { start: () => Promise.resolve({ ok: false, error: 'busy' }) };
  busy.doc.documentElement.setAttribute('data-sysopen', '');
  drag(busy, 'a.txt');
  await new Promise(r => setImmediate(r));
  assert.equal(busy.toasts.at(-1), 'js.files.drag.failed:busy');
  assert.equal(busy.win.WsFilesDnd.nativePaths(), null, 'a refused drag holds no paths');

  // A remote viewer keeps the DOM drag even when a bridge is present.
  const remote = await explorer({ localViewer: false });
  remote.win.wsDaemonNativeDrag = { start: t => { started.push(t); return Promise.resolve(); } };
  const dom = drag(remote, 'a.txt');
  assert.notEqual(dom.ev.defaultPrevented, true);
  assert.deepEqual(JSON.parse(dom.dt.data[MIME]), ['a.txt']);
  assert.equal(started.length, 1);
  h.instance.destroy(); refused.instance.destroy(); remote.instance.destroy(); busy.instance.destroy();
});


test('native change listeners observe transitions, cleanup and unsubscribe', async () => {
  const rig = nativeRig(), seen = [];
  const off = rig.D.onNativeChange(active => seen.push(active));
  rig.D.onNativeChange(() => { throw new Error('listener'); });
  rig.begin();
  assert.deepEqual(seen, [true]);
  rig.D.nativeConsume(); rig.D.nativeConsume();
  assert.deepEqual(seen, [true, false]);
  rig.begin(); await rig.answer({ ok: true });
  rig.timers.advance(400);
  assert.deepEqual(seen, [true, false, true, false]);
  off(); rig.begin(); rig.timers.advance(60000);
  assert.deepEqual(seen, [true, false, true, false]);
});
