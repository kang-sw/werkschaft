'use strict';
// The explorer's writes (files-write.js, files-dnd.js): Ctrl/Cmd+X and
// Ctrl/Cmd+V on any layout, the cut's dimming and Escape, paste as copy or
// move, a row dragged onto a folder, files dropped or pasted from the OS, and
// how those drops stand beside the composer's and the document's.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ASSETS = path.join(__dirname, 'assets');
const MIME = 'application/x-ws-explorer-paths';

function loadDnd(props) {
  const window = Object.assign({}, props);
  vm.runInNewContext(fs.readFileSync(path.join(ASSETS, 'files-dnd.js'), 'utf8'), { window, URL, setTimeout, clearTimeout });
  return window.WsFilesDnd;
}

// loadHarness borrows the explorer harness of the dblclick test, with the
// URL and FormData globals a page has.
function loadHarness() {
  const file = path.join(__dirname, 'testdata', 'files-dblclick-open.test.cjs');
  const src = fs.readFileSync(file, 'utf8');
  const head = src.slice(0, src.indexOf("\ntest('single-click"));
  assert.ok(head.includes('function makeHarness('), 'harness source not found');
  const patched = head.replace('fetch: fetchControlled,', 'fetch: fetchControlled, URL, FormData,');
  assert.notEqual(patched, head, 'harness context no longer lists fetch');
  const req = id => require(id.startsWith('.') ? path.join(__dirname, 'testdata', id) : id);
  return new Function('require', patched + '\nreturn { makeHarness, settle };')(req);
}
const { makeHarness, settle } = loadHarness();

const ENTRIES = dir => ({
  '': [{ name: 'a.txt' }, { name: 'b.png' }, { name: 'dir', dir: true }, { name: 'other', dir: true }],
  dir: [{ name: 'sub', dir: true }, { name: 'c.go' }],
}[dir] || []);

async function explorer(opts) {
  const h = makeHarness(Object.assign({ entries: ENTRIES }, opts));
  h.win.location = { href: 'http://fixture.invalid/' };
  h.instance.shown();
  await settle();
  h.makeContainersVisible();
  return h;
}

// fileEntry and dirEntry are the FileSystemEntry shapes webkitGetAsEntry
// yields; item wraps one as a DataTransferItem.
function fileEntry(name, size) {
  return { name, isFile: true, isDirectory: false, file: ok => ok(Object.assign(new Blob(['x'.repeat(size || 1)]), { name })) };
}
function dirEntry(name, children) {
  return {
    name, isFile: false, isDirectory: true,
    createReader() { let given = false; return { readEntries(ok) { const l = given ? [] : children; given = true; ok(l); } }; },
  };
}
function item(entry) {
  return { kind: 'file', webkitGetAsEntry: () => entry, getAsFile: () => (entry.isFile ? Object.assign(new Blob(['x']), { name: entry.name }) : null) };
}

const press = (h, target, key, extra) => h.doc.fire('keydown', Object.assign({ key, target, ctrlKey: true }, extra));

test('cut and paste keys follow the typed letter, then the physical key, as copy does', () => {
  const D = loadDnd();
  assert.equal(D.isCutKey({ key: 'x', code: 'KeyX', ctrlKey: true }), true);
  assert.equal(D.isCutKey({ key: 'X', code: 'KeyX', metaKey: true }), true);
  // Dvorak: "q" sits on the physical X key and "x" on the physical B key.
  assert.equal(D.isCutKey({ key: 'q', code: 'KeyX', ctrlKey: true }), false);
  assert.equal(D.isCutKey({ key: 'x', code: 'KeyB', ctrlKey: true }), true);
  // Dvorak: "." sits on the physical V key; its "v" on the physical period.
  assert.equal(D.isPasteKey({ key: 'v', code: 'Period', metaKey: true }), true);
  assert.equal(D.isPasteKey({ key: 'k', code: 'KeyV', ctrlKey: true }), false);
  // A non-Latin key (Korean "ㅌ" / "ㅍ") falls back to the physical key.
  assert.equal(D.isCutKey({ key: 'ㅌ', code: 'KeyX', ctrlKey: true }), true);
  assert.equal(D.isPasteKey({ key: 'ㅍ', code: 'KeyV', ctrlKey: true }), true);
  assert.equal(D.isPasteKey({ key: 'ㅍ', code: 'KeyX', ctrlKey: true }), false);
  for (const bad of [{ ctrlKey: false }, { shiftKey: true }, { altKey: true }, { isComposing: true }]) {
    assert.equal(D.isCutKey(Object.assign({ key: 'x', code: 'KeyX', ctrlKey: true }, bad)), false, JSON.stringify(bad));
    assert.equal(D.isPasteKey(Object.assign({ key: 'v', code: 'KeyV', ctrlKey: true }, bad)), false, JSON.stringify(bad));
  }
  const ok = { focused: true, editable: false, textSelected: false, local: true, count: 1, busy: false };
  const x = { key: 'x', ctrlKey: true }, v = { key: 'v', ctrlKey: true };
  assert.equal(D.canCut(x, ok), true);
  for (const bad of [{ focused: false }, { editable: true }, { textSelected: true }, { local: false }, { count: 0 }, { busy: true }]) {
    assert.equal(D.canCut(x, Object.assign({}, ok, bad)), false, JSON.stringify(bad));
  }
  assert.equal(D.canPaste(v, Object.assign({}, ok, { count: 0 })), true, 'a paste needs no selection');
  for (const bad of [{ focused: false }, { editable: true }, { local: false }, { busy: true }]) {
    assert.equal(D.canPaste(v, Object.assign({}, ok, bad)), false, JSON.stringify(bad));
  }
  assert.equal(D.canPaste(x, ok), false);
});

test('clipboard, paste source, move targets and drop kinds', () => {
  const D = loadDnd();
  assert.equal(D.setClip('cut', 'k', []), null);
  D.setClip('cut', 'k', ['dir/a.txt', 'b']);
  assert.deepEqual(D.getClip().names, ['a.txt', 'b']);
  // The OS clipboard holding the explorer's own copy pastes the clip.
  assert.equal(D.pasteSource(D.getClip(), ['b', 'a.txt'], 'k'), 'internal');
  assert.equal(D.pasteSource(D.getClip(), [], 'k'), 'internal');
  assert.equal(D.pasteSource(D.getClip(), ['photo.jpg'], 'k'), 'external');
  assert.equal(D.pasteSource(D.getClip(), [], 'other root'), '');
  assert.equal(D.pasteSource(null, ['photo.jpg'], 'k'), 'external');
  assert.equal(D.pasteSource(null, [], 'k'), '');
  D.clearClip();
  assert.equal(D.getClip(), null);

  assert.equal(D.moveTargets(['dir'], 'dir'), null, 'into itself');
  assert.equal(D.moveTargets(['dir'], 'dir/sub/deeper'), null, 'below itself');
  assert.equal(D.moveTargets(['a.txt', 'dir'], 'dir/sub'), null, 'one bad path refuses all');
  assert.deepEqual(D.moveTargets(['dir'], 'dirt'), ['dir'], 'a name prefix is not a parent');
  assert.deepEqual(D.moveTargets(['dir/c.go', 'a.txt'], 'dir'), ['a.txt'], 'already there');
  assert.deepEqual(D.moveTargets(['a.txt'], ''), []);
  assert.equal(D.moveTargets(['.'], 'dir'), null);

  const mine = { key: 'k', paths: ['a.txt'] };
  assert.equal(D.dropKind([MIME, 'text/plain'], mine, null, 'k'), 'move');
  assert.equal(D.dropKind([MIME], mine, null, 'other'), '', 'another root or session');
  assert.equal(D.dropKind([MIME], null, null, 'k'), '', 'a remote viewer drag never moves');
  assert.equal(D.dropKind(['Files'], mine, ['a.txt'], 'k'), 'move', 'a native drag is its paths');
  assert.equal(D.dropKind(['Files'], null, ['a.txt'], 'k'), '', 'a native drag of no explorer root');
  assert.equal(D.dropKind(['Files'], mine, null, 'k'), 'upload', 'a stale DOM drag never turns an OS drop into a move');
  assert.equal(D.dropKind(['text/plain'], null, null, 'k'), '');
  assert.equal(D.dropKind(undefined, null, null, 'k'), '');
});

test('collectFiles walks dropped folders, keeps empty ones, and stops past the bounds', async () => {
  const D = loadDnd();
  const got = await new Promise(r => D.collectFiles({ items: [
    item(fileEntry('top.txt', 3)),
    item(dirEntry('pics', [fileEntry('a.png', 2), dirEntry('empty', []), dirEntry('deep', [fileEntry('b.png', 1)])])),
    { kind: 'string', getAsFile: () => null },
  ] }, r));
  assert.equal(got.error, '');
  assert.deepEqual(Array.from(got.files, f => f.path).sort(), ['pics/a.png', 'pics/deep/b.png', 'top.txt']);
  assert.deepEqual(Array.from(got.dirs), ['pics/empty']);
  assert.deepEqual(Array.from(D.fileNames({ items: [item(fileEntry('top.txt')), item(dirEntry('pics', []))] })), ['top.txt', '']);

  // A paste carries plain files.
  const pasted = await new Promise(r => D.collectFiles({ files: [Object.assign(new Blob(['x']), { name: 'clip.png' })] }, r));
  assert.deepEqual(Array.from(pasted.files, f => f.path), ['clip.png']);
  const many = Array.from({ length: D.UPLOAD_MAX_FILES + 1 }, (_, i) => fileEntry('f' + i));
  const over = await new Promise(r => D.collectFiles({ items: [item(dirEntry('big', many))] }, r));
  assert.equal(over.error, 'toomany');
  const broken = await new Promise(r => D.collectFiles({ items: [item({ name: 'x', isFile: true, file: (ok, fail) => fail(new Error('gone')) })] }, r));
  assert.equal(broken.error, 'read');
});

test('Ctrl/Cmd+X dims the cut entries; Escape and a new copy clear it', async () => {
  const h = await explorer({});
  const row = () => h.row('a.txt');
  row().fire('click', {});
  row().focus();
  // Dvorak's "q" on the physical X key is not a cut.
  assert.notEqual(press(h, row(), 'q', { code: 'KeyX' }).defaultPrevented, true);
  assert.equal(row().classList.contains('fcut'), false);
  const ev = press(h, row(), 'x', { code: 'KeyB' });
  assert.equal(ev.defaultPrevented, true);
  assert.equal(row().classList.contains('fcut'), true);
  assert.equal(h.toasts.at(-1), 'js.files.write.cut:1');
  assert.equal(h.posts.length, 0, 'a cut writes nothing');
  h.doc.fire('keydown', { key: 'Escape', target: row() });
  assert.equal(row().classList.contains('fcut'), false, 'Escape forgets the cut');

  // Escape also cleared the selection: select again.
  row().fire('click', {});
  row().focus();
  press(h, row(), 'x');
  assert.equal(row().classList.contains('fcut'), true);
  press(h, row(), 'c');
  assert.equal(row().classList.contains('fcut'), false, 'a copy replaces the cut');
  assert.equal(h.win.WsFilesDnd.getClip().op, 'copy');

  // A text field keeps its own cut.
  const q = h.container.querySelector('.fq');
  q.focus();
  assert.notEqual(press(h, q, 'x').defaultPrevented, true);
  h.instance.destroy();
  h.win.WsFilesDnd.clearClip();
});

test('paste copies a copy, moves a cut and clears it, into the one folder selected', async () => {
  const h = await explorer({ onPost: (route, body, cb) => cb(true, route === 'fs/clipboard-copy' ? undefined : { done: body.paths.length, renamed: route === 'fs/copy' ? 1 : 0 }) });
  const D = h.win.WsFilesDnd;
  D.clearClip();
  h.row('a.txt').fire('click', {});
  h.row('a.txt').focus();
  press(h, h.row('a.txt'), 'x');
  h.row('dir').fire('click', {});
  h.row('dir').focus();
  // Dvorak's "v" sits on the physical period key.
  const ev = press(h, h.row('dir'), 'v', { code: 'Period' });
  assert.notEqual(ev.defaultPrevented, true, 'the paste event that follows is left to come');
  await h.flushTimers();
  assert.deepEqual(h.posts.at(-1), { route: 'fs/move', body: { paths: ['a.txt'], dest: 'dir', root: '' } });
  assert.equal(h.toasts.at(-1), 'js.files.write.moved:1');
  assert.equal(D.getClip(), null, 'a pasted cut is gone');

  h.row('b.png').fire('click', {});
  h.row('b.png').focus();
  press(h, h.row('b.png'), 'c');
  press(h, h.row('b.png'), 'v');
  await h.flushTimers();
  assert.deepEqual(h.posts.at(-1), { route: 'fs/copy', body: { paths: ['b.png'], dest: '', root: '' } }, 'a file selected: the folder shown');
  assert.equal(h.toasts.at(-1), 'js.files.write.copied:1 · js.files.write.renamed:1');
  assert.notEqual(D.getClip(), null, 'a copy pastes again');

  // A cut folder pasted where it already is changes nothing.
  h.row('dir').fire('click', {});
  h.row('dir').focus();
  press(h, h.row('dir'), 'x');
  const before = h.posts.length;
  press(h, h.row('dir'), 'v');
  await h.flushTimers();
  assert.equal(h.posts.length, before);
  assert.equal(h.toasts.at(-1), 'js.files.write.same');
  h.instance.destroy();
  D.clearClip();
});

test('a paste event with the OS clipboard files uploads them; the explorer copy pastes internally', async () => {
  const h = await explorer({});
  const D = h.win.WsFilesDnd;
  D.clearClip();
  h.row('dir').fire('click', {});
  h.row('dir').focus();
  press(h, h.row('dir'), 'v');
  const pe = h.doc.fire('paste', { target: h.row('dir'), clipboardData: { items: [item(fileEntry('shot.png', 4))] } });
  assert.equal(pe.defaultPrevented, true);
  await settle();
  const req = h.nextReq('upload');
  assert.equal(req.url.searchParams.get('dest'), 'dir');
  assert.equal(req.options.method, 'POST');
  const fd = req.options.body;
  assert.deepEqual(JSON.parse(fd.get('manifest')), { files: [{ path: 'shot.png', size: 4 }], dirs: [] });
  assert.equal(fd.getAll('file').length, 1);
  req.resolve({ ok: true, status: 200, text: () => Promise.resolve('{"done":1,"renamed":0}') });
  await settle();
  assert.equal(h.toasts.at(-1), 'js.files.write.uploaded:1');
  await h.flushTimers();
  assert.equal(h.posts.filter(p => p.route.startsWith('fs/copy') || p.route.startsWith('fs/move')).length, 0, 'the paste event cancelled the internal paste');

  // The OS clipboard holding the explorer's own copy: the internal copy.
  h.row('a.txt').fire('click', {});
  h.row('a.txt').focus();
  press(h, h.row('a.txt'), 'c');
  press(h, h.row('a.txt'), 'v');
  h.doc.fire('paste', { target: h.row('a.txt'), clipboardData: { items: [item(fileEntry('a.txt'))] } });
  assert.deepEqual(h.posts.at(-1), { route: 'fs/copy', body: { paths: ['a.txt'], dest: '', root: '' } });
  assert.equal(h.requests.filter(r => r.url.pathname.endsWith('/fs/upload')).length, 1, 'no second upload');
  // A paste in the search box is the field's.
  const q = h.container.querySelector('.fq');
  q.focus();
  assert.notEqual(h.doc.fire('paste', { target: q, clipboardData: { items: [item(fileEntry('z.png'))] } }).defaultPrevented, true);
  // A refused upload says why.
  h.row('a.txt').focus();
  h.doc.fire('paste', { target: h.row('a.txt'), clipboardData: { items: [item(fileEntry('y.png'))] } });
  await settle();
  h.nextReq('upload').resolve({ ok: false, status: 400, text: () => Promise.resolve('upload: name ".git" is refused\n') });
  await settle();
  assert.equal(h.toasts.at(-1), 'js.files.write.failed:upload: name ".git" is refused');
  h.instance.destroy();
  D.clearClip();
});

function dragRow(h, name) {
  const dt = { data: {}, effectAllowed: '', setData(t, v) { this.data[t] = v; } };
  h.row(name).fire('dragstart', { dataTransfer: dt });
  return dt;
}

test('an explorer row dropped on a folder moves there; never into itself', async () => {
  const h = await explorer({ onPost: (route, body, cb) => cb(true, { done: 1, renamed: 1 }) });
  const area = h.container.querySelector('.fdirectory');
  const dt = dragRow(h, 'a.txt');
  assert.equal(dt.effectAllowed, 'copyMove');
  const over = area.fire('dragover', { target: h.row('dir'), dataTransfer: { types: [MIME, 'text/plain'], dropEffect: '' } });
  assert.equal(over.defaultPrevented, true);
  assert.equal(over.dataTransfer.dropEffect, 'move');
  assert.equal(h.row('dir').classList.contains('fdrop'), true, 'the folder is outlined');
  area.fire('drop', { target: h.row('dir'), dataTransfer: { types: [MIME, 'text/plain'] } });
  assert.equal(h.row('dir').classList.contains('fdrop'), false);
  assert.deepEqual(h.posts.at(-1), { route: 'fs/move', body: { paths: ['a.txt'], dest: 'dir', root: '' } });
  assert.equal(h.toasts.at(-1), 'js.files.write.moved:1 · js.files.write.renamed:1');
  // dragend forgets the drag: a later drop of the same type is no move.
  h.doc.fire('dragend', {});
  const stale = area.fire('dragover', { target: h.row('dir'), dataTransfer: { types: [MIME], dropEffect: '' } });
  assert.notEqual(stale.defaultPrevented, true);

  // A folder onto itself, or onto the folder it already is in, is refused.
  dragRow(h, 'dir');
  const self = area.fire('dragover', { target: h.row('dir'), dataTransfer: { types: [MIME], dropEffect: '' } });
  assert.notEqual(self.defaultPrevented, true);
  const posts = h.posts.length;
  area.fire('drop', { target: h.row('dir'), dataTransfer: { types: [MIME] } });
  assert.equal(h.posts.length, posts);
  assert.equal(h.toasts.at(-1), 'js.files.write.self');
  dragRow(h, 'a.txt');
  const same = area.fire('dragover', { target: h.row('b.png'), dataTransfer: { types: [MIME], dropEffect: '' } });
  assert.notEqual(same.defaultPrevented, true, 'a file row is its folder: already there');
  h.instance.destroy();
});

test('OS files dropped on a folder row or the background upload there; a remote viewer takes no drop', async () => {
  const h = await explorer({});
  const area = h.container.querySelector('.fdirectory');
  const types = ['Files'];
  const over = area.fire('dragover', { target: area, dataTransfer: { types, dropEffect: '' } });
  assert.equal(over.defaultPrevented, true);
  assert.equal(over.dataTransfer.dropEffect, 'copy');
  assert.equal(area.classList.contains('fdrop'), true);
  area.fire('dragleave', { relatedTarget: null });
  assert.equal(area.classList.contains('fdrop'), false);
  area.fire('drop', { target: h.row('dir'), dataTransfer: { types, items: [item(dirEntry('pics', [fileEntry('a.png', 2), dirEntry('empty', [])]))] } });
  await settle();
  const req = h.nextReq('upload');
  assert.equal(req.url.searchParams.get('dest'), 'dir');
  assert.deepEqual(JSON.parse(req.options.body.get('manifest')), { files: [{ path: 'pics/a.png', size: 2 }], dirs: ['pics/empty'] });
  req.resolve({ ok: true, status: 200, text: () => Promise.resolve('{"done":2,"renamed":1}') });
  await settle();
  assert.equal(h.toasts.at(-1), 'js.files.write.uploaded:2 · js.files.write.renamed:1');
  h.instance.destroy();

  const remote = await explorer({ localViewer: false });
  const rarea = remote.container.querySelector('.fdirectory');
  assert.notEqual(rarea.fire('dragover', { target: rarea, dataTransfer: { types, dropEffect: '' } }).defaultPrevented, true);
  dragRow(remote, 'a.txt');
  assert.notEqual(rarea.fire('dragover', { target: remote.row('dir'), dataTransfer: { types: [MIME], dropEffect: '' } }).defaultPrevented, true);
  remote.row('a.txt').fire('click', {});
  remote.row('a.txt').focus();
  assert.notEqual(press(remote, remote.row('a.txt'), 'x').defaultPrevented, true, 'a remote viewer never cuts');
  remote.instance.destroy();
});

test('a native explorer drag dropped on a folder moves its paths and releases them', async () => {
  const ticket = 'f'.repeat(32);
  const h = await explorer({ onPost: (route, body, cb) => cb(true, route === 'fs/drag-prepare' ? { ticket, count: 1 } : { done: 1 }) });
  h.win.wsDaemonNativeDrag = { start: () => new Promise(() => {}) };
  const D = h.win.WsFilesDnd;
  dragRow(h, 'b.png');
  assert.deepEqual(D.nativePaths(), ['b.png']);
  const area = h.container.querySelector('.fdirectory');
  const over = area.fire('dragover', { target: h.row('other'), dataTransfer: { types: ['Files'], dropEffect: '' } });
  assert.equal(over.defaultPrevented, true);
  assert.equal(over.dataTransfer.dropEffect, 'copy', 'the shell offers the page a copy only');
  area.fire('drop', { target: h.row('other'), dataTransfer: { types: ['Files'], items: [item(fileEntry('b.png'))] } });
  assert.deepEqual(h.posts.at(-1), { route: 'fs/move', body: { paths: ['b.png'], dest: 'other', root: '' } });
  assert.equal(D.nativePaths(), null, 'the drop consumed the paths');
  assert.equal(h.requests.filter(r => r.url.pathname.endsWith('/fs/upload')).length, 0, 'its files are not uploaded');
  h.instance.destroy();
});

test('the composer and the document keep their drops beside the explorer', () => {
  // The composer takes an explorer drag as @ references before anything
  // else; its element is no explorer's, so the explorer never sees it.
  const composer = fs.readFileSync(path.join(ASSETS, 'dashboard-composer-images.js'), 'utf8');
  assert.match(composer, /\/\/ EXPLORER-DROP-BEGIN/);
  const write = fs.readFileSync(path.join(ASSETS, 'files-write.js'), 'utf8');
  assert.match(write, /\[ui\.directory, ui\.tree\]\.forEach/, 'only the explorer listens');
  assert.doesNotMatch(write, /document\.addEventListener\("drop"/);
  // The document fallback refuses a held native drag only when no target
  // took it: the explorer's drop prevents the default first.
  const dnd = fs.readFileSync(path.join(ASSETS, 'files-dnd.js'), 'utf8');
  assert.match(dnd, /if \(!nativeDrag \|\| e\.defaultPrevented\) return;/);
});
