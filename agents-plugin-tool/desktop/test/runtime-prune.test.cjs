'use strict';
// runtime-prune.cjs: which runtime-updates entries go, and the removal loop.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const crypto = require('node:crypto');
const { plan, prune, STALE_MS, PROTECTED } = require('../electron/runtime-prune.cjs');

const NOW = Date.UTC(2026, 10, 30);
const sha = text => crypto.createHash('sha256').update(text).digest('hex');

function root(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'runtime-prune-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

// A `ws-mcp runtime fetch` directory: marker plus binary metadata.
function runtime(dir, version, { binary = `bytes ${version}`, marker = true, salt = '', mtime = NOW - 1000, platform = 'darwin' } = {}) {
  const archive = sha(`archive ${version}${salt}`);
  const name = `${version}-${archive.slice(0, 16)}`;
  const full = path.join(dir, name);
  fs.mkdirSync(full);
  const bin = platform === 'win32' ? 'ws-mcp.exe' : 'ws-mcp';
  fs.writeFileSync(path.join(full, `${bin}.metadata.json`), JSON.stringify({ schema_version: 1, version, binary_sha256: sha(binary) }));
  if (marker) {
    fs.writeFileSync(path.join(full, 'runtime-update.json'), JSON.stringify(marker === 'v2' ? { schema_version: 2, version } : {
      schema_version: 1, version, channel: 'stable', archive_sha256: archive, min_shell_api: 1, mcp_protocol: '2025-03-26' }));
  }
  fs.utimesSync(full, mtime / 1000, mtime / 1000);
  return { name, full, binarySha256: sha(binary) };
}

function leftover(dir, name, { file = false, age = 0 } = {}) {
  const full = path.join(dir, name);
  if (file) fs.writeFileSync(full, 'x'); else fs.mkdirSync(full);
  fs.utimesSync(full, (NOW - age) / 1000, (NOW - age) / 1000);
  return name;
}

const sorted = list => [...list].sort();

test('keeps the newest two usable runtimes and removes the superseded ones', (t) => {
  const dir = root(t);
  const old = runtime(dir, '0.50.0'), mid = runtime(dir, '0.51.0'), newer = runtime(dir, '0.52.0'), newest = runtime(dir, '0.53.0');
  const result = plan({ runtimeUpdates: dir, now: NOW, platform: 'darwin' });
  assert.deepEqual(result.keep, [newest.name, newer.name]);
  assert.deepEqual(sorted(result.remove), sorted([old.name, mid.name]));
});

test('named dirs and digests of the running daemon or an LKG stage are kept', (t) => {
  const dir = root(t);
  const origin = runtime(dir, '0.48.0'), lkgSource = runtime(dir, '0.49.0', { binary: 'lkg binary' });
  const pending = runtime(dir, '0.50.0'), gone = runtime(dir, '0.51.0');
  runtime(dir, '0.52.0'); runtime(dir, '0.53.0');
  const elsewhere = path.join(os.tmpdir(), gone.name);
  const result = plan({ runtimeUpdates: dir, now: NOW, platform: 'darwin',
    keepDirs: [origin.full, pending.name, elsewhere, null], keepSha: [lkgSource.binarySha256.toUpperCase(), null] });
  assert.deepEqual(result.remove, [gone.name]);
  assert.deepEqual(sorted(result.keep), sorted(fs.readdirSync(dir).filter(name => name !== gone.name)));
});

test('quarantined runtimes are not usable, but the newest dir of all stays', (t) => {
  const dir = root(t);
  const a = runtime(dir, '0.50.0'), b = runtime(dir, '0.51.0'), c = runtime(dir, '0.52.0'), d = runtime(dir, '0.53.0');
  const quarantine = [{ dir: b.name }, { dir: d.name }];
  const result = plan({ runtimeUpdates: dir, now: NOW, platform: 'darwin', quarantine });
  // d: newest of all (the feed would re-download it); c, a: newest usable.
  assert.deepEqual(result.keep, [d.name, c.name, a.name]);
  assert.deepEqual(result.remove, [b.name]);
});

test('an unreadable marker ranks by its directory name; unknown names are left alone', (t) => {
  const dir = root(t);
  const future = runtime(dir, '0.60.0', { marker: 'v2' }), broken = runtime(dir, '0.40.0', { marker: false });
  const a = runtime(dir, '0.50.0'), b = runtime(dir, '0.51.0'), c = runtime(dir, '0.49.0');
  for (const name of ['notes', 'bogus-0123456789abcdef', '0.50.0-short']) fs.mkdirSync(path.join(dir, name));
  fs.writeFileSync(path.join(dir, '0.30.0-0123456789abcdef'), 'a file, not a runtime');
  const result = plan({ runtimeUpdates: dir, now: NOW, platform: 'darwin' });
  assert.deepEqual(result.keep, [future.name, b.name, a.name]);
  assert.deepEqual(sorted(result.remove), sorted([broken.name, c.name]));
});

test('a republished version keeps the most recently fetched dir', (t) => {
  const dir = root(t);
  const first = runtime(dir, '0.50.0', { mtime: NOW - 5000 }), second = runtime(dir, '0.50.0', { salt: 'b', mtime: NOW - 10 });
  const third = runtime(dir, '0.50.0', { salt: 'c', mtime: NOW - 9000 });
  assert.deepEqual(plan({ runtimeUpdates: dir, now: NOW, platform: 'darwin' }), { keep: [second.name, first.name], remove: [third.name] });
});

test('runtimes rank by SemVer precedence: a release above its canaries, canary.10 above canary.9', (t) => {
  const dir = root(t);
  // mtimes run opposite to precedence, so only the version can order them.
  const release = runtime(dir, '0.55.1', { mtime: NOW - 9000 }), ten = runtime(dir, '0.55.1-canary.10', { mtime: NOW - 5000 });
  const nine = runtime(dir, '0.55.1-canary.9', { mtime: NOW - 100 }), alpha = runtime(dir, '0.55.1-alpha', { mtime: NOW - 10 });
  const result = plan({ runtimeUpdates: dir, now: NOW, platform: 'darwin' });
  assert.deepEqual(result.keep, [release.name, ten.name]);
  assert.deepEqual(sorted(result.remove), sorted([nine.name, alpha.name]));
});

test('stale fetch leftovers go; fresh ones, the lock and quarantine.json stay', (t) => {
  const dir = root(t);
  const stalePartial = leftover(dir, '0.52.0-0123456789abcdef.partial', { age: STALE_MS });
  const staleDownload = leftover(dir, '.download-123456.tmp', { file: true, age: STALE_MS + 1 });
  leftover(dir, '0.53.0-0123456789abcdef.partial', { age: STALE_MS - 1 });
  leftover(dir, '.download-999.tmp', { file: true, age: 10 });
  for (const name of PROTECTED) leftover(dir, name, { file: true, age: 10 * STALE_MS });
  leftover(dir, '.download-dir.tmp', { age: 10 * STALE_MS });
  leftover(dir, 'other.partial', { age: 10 * STALE_MS });
  const result = plan({ runtimeUpdates: dir, now: NOW, platform: 'darwin' });
  assert.deepEqual(sorted(result.remove), sorted([stalePartial, staleDownload]));
  assert.deepEqual(result.keep, []);
});

test('symlinks are never followed or removed', (t) => {
  const dir = root(t), outside = root(t);
  const target = runtime(outside, '0.10.0');
  runtime(dir, '0.50.0'); runtime(dir, '0.51.0');
  try { fs.symlinkSync(target.full, path.join(dir, target.name), 'dir'); } catch { t.skip('symlinks unavailable'); return; }
  assert.deepEqual(plan({ runtimeUpdates: dir, now: NOW, platform: 'darwin' }).remove, []);
});

test('windows reads ws-mcp.exe metadata for digest matches', (t) => {
  const dir = root(t);
  const kept = runtime(dir, '0.40.0', { platform: 'win32', binary: 'running' });
  runtime(dir, '0.50.0', { platform: 'win32' }); runtime(dir, '0.51.0', { platform: 'win32' });
  assert.deepEqual(plan({ runtimeUpdates: dir, now: NOW, platform: 'win32', keepSha: [kept.binarySha256] }).remove, []);
  assert.deepEqual(plan({ runtimeUpdates: dir, now: NOW, platform: 'darwin', keepSha: [kept.binarySha256] }).remove, [kept.name]);
});

test('prune removes the plan, reports failures and stops when busy', async (t) => {
  const dir = root(t);
  assert.deepEqual(await prune({ runtimeUpdates: path.join(dir, 'missing'), now: NOW }), { removed: [], failed: [], stopped: false });
  const a = runtime(dir, '0.47.0'), b = runtime(dir, '0.48.0'), c = runtime(dir, '0.49.0');
  runtime(dir, '0.50.0'); runtime(dir, '0.51.0');
  const options = { runtimeUpdates: dir, now: NOW, platform: 'darwin' };
  let calls = 0;
  const stopped = await prune(options, { busy: () => calls > 0, rm: async (...args) => { calls++; return fs.promises.rm(...args); } });
  assert.equal(stopped.stopped, true);
  assert.equal(stopped.removed.length, 1);
  const failing = await prune(options, { rm: async (target) => { if (target.endsWith(b.name)) throw new Error('EBUSY'); return fs.promises.rm(target, { recursive: true, force: true }); } });
  assert.deepEqual(failing.failed, [{ name: b.name, error: 'EBUSY' }]);
  const done = await prune(options);
  assert.deepEqual(done, { removed: [b.name], failed: [], stopped: false });
  for (const gone of [a, b, c]) assert.equal(fs.existsSync(gone.full), false);
  assert.equal(fs.readdirSync(dir).length, 2);
});
