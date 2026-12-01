'use strict';
// downloads.rs tests ported to electron/downloads.cjs, plus the Electron
// will-download wiring (refusal, save path, completion notice).
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { EventEmitter } = require('node:events');
const {
  NAME_MAX, HOLD_MS, accepts, sanitize, pickName, uniquePath, Reservations, installDownloads,
} = require('../electron/downloads.cjs');

const P = path.posix;
const bytes = (text) => Buffer.byteLength(text, 'utf8');
const PIN = 'http://127.0.0.1:39417/';

function tmp(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-dl-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

test('only the pinned dashboard origin may download', () => {
  assert.ok(accepts('http://127.0.0.1:39417/s/abc/board.zip', PIN));
  for (const raw of [
    'http://127.0.0.1:39418/s/abc/board.zip',
    'https://127.0.0.1:39417/s/abc/board.zip',
    'http://localhost:39417/board.zip',
    'https://example.com/board.zip',
    'http://user@127.0.0.1:39417/board.zip',
    'blob:http://127.0.0.1:39417/1234',
    'data:text/plain,hi',
    'file:///etc/passwd',
    'tauri://localhost/index.html',
    'http://tauri.localhost/index.html',
  ]) {
    assert.ok(!accepts(raw, PIN), raw);
  }
  assert.ok(!accepts('http://127.0.0.1:39417/board.zip', null));
});

test('a suggested name becomes one safe path component', () => {
  for (const [raw, want] of [
    ['board.zip', 'board.zip'],
    ['../../etc/passwd', 'passwd'],
    ['..\\..\\Windows\\evil.dll', 'evil.dll'],
    ['/abs/path/report.pdf', 'report.pdf'],
    ['a:b*c?.txt', 'abc.txt'],
    ['  spaced name .txt', 'spaced name .txt'],
    ['.bashrc', 'bashrc'],
    ['trailing. . ', 'trailing'],
    ['tab\tnew\nline.md', 'tabnewline.md'],
    ['한글 보드.zip', '한글 보드.zip'],
    ['CON', '_CON'],
    ['nul.txt', '_nul.txt'],
    ['com1.log', '_com1.log'],
    ['com10.log', 'com10.log'],
    ['nul.tar.gz', '_nul.tar.gz'],
    ['con.report.final.txt', '_con.report.final.txt'],
    ['Aux.v1.2.zip', '_Aux.v1.2.zip'],
    ['lpt1 .a.b', '_lpt1 .a.b'],
    ['console.a.b', 'console.a.b'],
    ['a.con.txt', 'a.con.txt'],
  ]) {
    assert.equal(sanitize(raw), want, JSON.stringify(raw));
  }
  for (const raw of ['', '.', '..', '/', '\\', '...', ' ', '<>:"|?*', 'dir/', null, 5]) {
    assert.equal(sanitize(raw), null, JSON.stringify(raw));
  }
});

test('a long name is cut in its stem and keeps the extension', () => {
  let name = sanitize(`${'名'.repeat(200)}.zip`);
  assert.ok(bytes(name) <= NAME_MAX);
  assert.ok(name.endsWith('.zip'));
  name = sanitize(`${'a'.repeat(400)}.tar.gz`);
  assert.equal(bytes(name), NAME_MAX);
  assert.ok(name.endsWith('.tar.gz'));
});

test('clipping cannot uncover trailing Windows dots, spaces or a device name', () => {
  for (const ch of ['.', ' ']) {
    // The long suffix is not treated as a short extension.
    assert.equal(sanitize('a'.repeat(NAME_MAX - 1) + ch + 'b'.repeat(30)), 'a'.repeat(NAME_MAX - 1));
  }
  assert.equal(sanitize('CON' + ' '.repeat(NAME_MAX) + 'x'), '_CON');
  const emptyAfterClip = ' ' + '.'.repeat(NAME_MAX) + 'x'.repeat(30);
  assert.equal(sanitize(emptyAfterClip), null);
  assert.equal(pickName(emptyAfterClip, 'https://x.test/'), 'download');
  assert.equal(pickName(emptyAfterClip, 'https://x.test/report.zip'), 'report.zip');
});

test('the name falls back to the URL, then to "download"', () => {
  const page = 'https://x.test/s/abc/board%20one.zip?x=1';
  assert.equal(pickName('given.zip', page), 'given.zip');
  assert.equal(pickName(null, page), 'board one.zip');
  assert.equal(pickName('', page), 'board one.zip');
  assert.equal(pickName('../', page), 'board one.zip');
  assert.equal(pickName(null, 'https://x.test/'), 'download');
  assert.equal(pickName(null, 'https://x.test/a/%2e%2e'), 'download');
  assert.equal(pickName(null, 'https://x.test/a/%2F%2Fb.txt'), 'b.txt');
  assert.equal(pickName(null, 'https://x.test/a/%zz.txt'), '%zz.txt');
  assert.equal(pickName(null, 'not a url'), 'download');
});

test('a taken name gets a browser-style number', () => {
  const folder = '/dl';
  const taken = (names) => (candidate) => names.some((name) => candidate === P.join(folder, name));
  assert.equal(uniquePath(folder, 'a.zip', () => false, P), '/dl/a.zip');
  assert.equal(uniquePath(folder, 'a.zip', taken(['a.zip']), P), '/dl/a (1).zip');
  assert.equal(uniquePath(folder, 'a.zip', taken(['a.zip', 'a (1).zip', 'a (2).zip']), P), '/dl/a (3).zip');
  assert.equal(uniquePath(folder, 'a.tar.gz', taken(['a.tar.gz']), P), '/dl/a (1).tar.gz');
  assert.equal(uniquePath(folder, 'README', taken(['README']), P), '/dl/README (1)');
  assert.equal(uniquePath(folder, 'a.zip', taken(['a.zip', 'a (2).zip']), P), '/dl/a (1).zip');
  assert.equal(uniquePath(folder, 'a.zip', () => true, P), null);
});

test('an existing file is never chosen', (t) => {
  const dir = tmp(t);
  fs.writeFileSync(path.join(dir, 'board.zip'), 'mine');
  fs.writeFileSync(path.join(dir, 'board (1).zip'), 'mine');
  assert.equal(uniquePath(dir, 'board.zip', (candidate) => fs.existsSync(candidate)), path.join(dir, 'board (2).zip'));
  assert.equal(fs.readFileSync(path.join(dir, 'board.zip'), 'utf8'), 'mine');
});

test('a long taken name still gets its number and extension', () => {
  const long = sanitize(`${'a'.repeat(400)}.zip`);
  assert.equal(bytes(long), NAME_MAX);
  let name = P.basename(uniquePath('/dl', long, (c) => c === P.join('/dl', long), P));
  assert.notEqual(name, long);
  assert.ok(name.endsWith(' (1).zip'), name);
  assert.ok(bytes(name) <= NAME_MAX);
  const wide = sanitize(`${'名'.repeat(100)}.tar.gz`);
  name = P.basename(uniquePath('/dl', wide, (c) => c === P.join('/dl', wide), P));
  assert.ok(name.endsWith(' (1).tar.gz') && bytes(name) <= NAME_MAX, name);
  assert.ok(!/�/.test(name), 'never a split code point');
});

test('the number search is short', () => {
  let probes = 0;
  assert.equal(uniquePath('/dl', 'a.zip', () => { probes++; return true; }, P), null);
  assert.ok(probes <= 101, String(probes));
});

test('each download reserves its own name and releases exactly that one', () => {
  let now = 0;
  const active = new Reservations(() => now);
  const none = () => false;
  assert.equal(active.begin(1, '/dl', 'board.zip', none, P), '/dl/board.zip');
  assert.equal(active.begin(2, '/dl', 'board.zip', none, P), '/dl/board (1).zip');
  assert.equal(active.finish(1), '/dl/board.zip');
  // Finishing the first never frees the running second's name.
  assert.equal(active.begin(3, '/dl', 'board.zip', none, P), '/dl/board.zip');
  assert.equal(active.begin(4, '/dl', 'board.zip', none, P), '/dl/board (2).zip');
  assert.equal(active.finish(2), '/dl/board (1).zip');
  assert.equal(active.finish(2), null, 'a second finish takes nothing');
  assert.equal(active.finish(99), null, 'an unknown completion takes nothing');
});

test('a reservation expires after ten minutes', () => {
  let now = 0;
  const active = new Reservations(() => now);
  assert.equal(active.begin(1, '/dl', 'board.zip', () => false, P), '/dl/board.zip');
  now = HOLD_MS - 1;
  assert.equal(active.begin(2, '/dl', 'board.zip', () => false, P), '/dl/board (1).zip');
  now = HOLD_MS;
  assert.equal(active.begin(3, '/dl', 'board.zip', () => false, P), '/dl/board.zip');
  now = 2 * HOLD_MS;
  assert.equal(active.finish(1), null, 'expired');
});

test('a full name space refuses without reserving', () => {
  const active = new Reservations(() => 0);
  assert.equal(active.begin(1, '/dl', 'a.zip', () => true, P), null);
  assert.equal(active.held.size, 0);
  assert.equal(active.finish(1), null);
});

class FakeItem extends EventEmitter {
  constructor(url, filename) {
    super();
    this.url = url;
    this.filename = filename;
    this.savePath = null;
  }
  getURL() { return this.url; }
  getFilename() { return this.filename; }
  setSavePath(p) { this.savePath = p; }
}

function wire(t, overrides = {}) {
  const dir = tmp(t);
  const session = new EventEmitter();
  const shown = [];
  const notifier = { show: async (title, body, opts) => { shown.push({ title, body, opts }); return true; } };
  const revealed = [];
  const shell = { showItemInFolder: (file) => revealed.push(file) };
  const app = { getPath: (name) => { assert.equal(name, 'downloads'); return dir; } };
  const downloads = installDownloads({ session, getPinnedUrl: () => PIN, app, shell, notifier, ...overrides });
  const event = () => ({ prevented: false, preventDefault() { this.prevented = true; } });
  return { dir, session, shown, revealed, downloads, event };
}

test('will-download refuses another origin and saves the dashboard\'s', async (t) => {
  const w = wire(t);
  assert.equal(w.session.listenerCount('will-download'), 1);
  const foreign = w.event();
  w.session.emit('will-download', foreign, new FakeItem('https://example.com/a.zip', 'a.zip'));
  assert.ok(foreign.prevented);
  fs.writeFileSync(path.join(w.dir, 'board.zip'), 'mine');
  const ok = w.event();
  const item = new FakeItem(PIN + 's/abc/board.zip', '../board.zip');
  w.session.emit('will-download', ok, item);
  assert.ok(!ok.prevented);
  assert.equal(item.savePath, path.join(w.dir, 'board (1).zip'));
  item.emit('done', {}, 'completed');
  await new Promise((r) => setImmediate(r));
  assert.equal(w.shown.length, 1);
  assert.deepEqual([w.shown[0].title, w.shown[0].body], ['Download complete', 'board (1).zip']);
  w.shown[0].opts.onClick();
  assert.deepEqual(w.revealed, [item.savePath]);
  assert.equal(w.downloads.reservations.held.size, 0);
  w.downloads.dispose();
  assert.equal(w.session.listenerCount('will-download'), 0);
});

test('a failed download is announced without a reveal; no Downloads folder refuses', async (t) => {
  const w = wire(t);
  const item = new FakeItem(PIN + 'x.txt', '');
  w.downloads.onWillDownload(w.event(), item);
  assert.equal(path.basename(item.savePath), 'x.txt');
  item.emit('done', {}, 'interrupted');
  await new Promise((r) => setImmediate(r));
  assert.equal(w.shown[0].title, 'Download failed');
  assert.equal(w.shown[0].opts.onClick, undefined);

  const v = wire(t, { app: { getPath: () => { throw new Error('none'); } } });
  const refused = v.event();
  const lost = new FakeItem(PIN + 'y.txt', 'y.txt');
  v.downloads.onWillDownload(refused, lost);
  assert.ok(refused.prevented);
  assert.equal(lost.savePath, null);
  await new Promise((r) => setImmediate(r));
  assert.deepEqual([v.shown[0].title, v.shown[0].body], ['Download failed', 'The Downloads folder is unavailable']);
  const unpinned = wire(t, { getPinnedUrl: () => null });
  const nopin = unpinned.event();
  unpinned.downloads.onWillDownload(nopin, new FakeItem(PIN + 'z', 'z'));
  assert.ok(nopin.prevented);
});
