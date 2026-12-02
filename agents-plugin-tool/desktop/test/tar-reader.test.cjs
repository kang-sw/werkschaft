'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zlib = require('node:zlib');
const { spawnSync } = require('node:child_process');
const test = require('node:test');
const { extractTarGz, SafeExtractor } = require('../electron/tar-reader.cjs');
const { tar, targz, appEntries } = require('./update-fixtures.cjs');

function tmp(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'tar-reader-test-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

const extract = (bytes, root) => extractTarGz(bytes, root, { topLevel: 'Werkschaft.app' });

test('link graph rejects chained escapes and cycles, including forward references, without disk reads', async () => {
  async function graph(entries) {
    let reads = 0;
    const extractor = new SafeExtractor(path.resolve('extract-root'), 'Werkschaft.app', { promises: {
      lstat: async () => { reads++; throw Object.assign(new Error('missing'), { code: 'ENOENT' }); },
      mkdir: async () => {}, symlink: async () => {}, chmod: async () => {},
    } });
    for (const [name, linkname] of entries) {
      await extractor.entry({ name: 'Werkschaft.app/' + name, type: '2', linkname });
    }
    const before = reads;
    try { await extractor.finish(); } finally { assert.equal(reads, before, 'graph validation adds zero disk reads'); }
  }
  const escape = [['up', '.'], ['escape', 'up/up/../..']];
  for (const entries of [escape, [...escape].reverse()]) {
    await assert.rejects(graph(entries), /escapes the bundle/);
  }
  // Each target is textually contained: dir/up/../.. normalizes to the bundle,
  // but up resolves to the bundle before the two parent traversals.
  const intermediate = [['dir/up', '..'], ['escape', 'dir/up/../..']];
  for (const entries of [intermediate, [...intermediate].reverse()]) {
    await assert.rejects(graph(entries), /escapes the bundle/);
  }
  if (['darwin', 'win32'].includes(process.platform)) {
    await assert.rejects(graph([['dir/up', '..'], ['escape', 'DIR/UP/../..']]), /escapes the bundle/);
  }
  await assert.rejects(graph([['a', 'b'], ['b', 'a']]), /cycle/);
  await graph([['Lib', 'Versions/Current/Lib'], ['Versions/Current', 'A']]);
  await graph([['dir/up', '..'], ['ok', 'dir/up/Contents/../Resources']]);
});

test('extracts a bundle layout with modes and in-bundle symlinks', { skip: process.platform === 'win32' && 'requires POSIX execute bits and unprivileged bundle symlinks' }, async (t) => {
  const root = tmp(t);
  const result = await extract(targz(appEntries()), root);
  assert.equal(result.entries, 8);
  const exe = path.join(root, 'Werkschaft.app/Contents/MacOS/Werkschaft');
  assert.equal(fs.statSync(exe).mode & 0o777, 0o755);
  assert.equal(fs.statSync(path.join(root, 'Werkschaft.app/Contents/Info.plist')).mode & 0o777, 0o644);
  assert.equal(fs.readlinkSync(path.join(root, 'Werkschaft.app/Contents/Frameworks/Lib.framework/Lib')), 'Versions/Current/Lib');
  assert.equal(fs.readFileSync(path.join(root, 'Werkschaft.app/Contents/Frameworks/Lib.framework/Lib'), 'utf8'), 'lib');
  assert.deepEqual(fs.readdirSync(root), ['Werkschaft.app']);
});

test('refuses escaping, absolute, foreign top-level, special and through-link entries', async (t) => {
  const cases = {
    'dot-dot': [{ name: 'Werkschaft.app/../evil', data: 'x' }],
    'leading dot-dot': [{ name: '../evil', data: 'x' }],
    absolute: [{ name: '/tmp/evil', data: 'x' }],
    'extra top-level': [{ name: 'Werkschaft.app/x', data: 'x' }, { name: 'Other.app/x', data: 'x' }],
    'extra top-level file': [{ name: 'README', data: 'x' }],
    'symlink escape': [{ name: 'Werkschaft.app/', type: 'dir' }, { name: 'Werkschaft.app/link', type: 'symlink', linkname: '../../etc' }],
    'symlink to bundle sibling': [{ name: 'Werkschaft.app/Contents/link', type: 'symlink', linkname: '../../Other.app' }],
    'absolute symlink': [{ name: 'Werkschaft.app/link', type: 'symlink', linkname: '/etc/passwd' }],
    'write through link': [{ name: 'Werkschaft.app/dir', type: 'symlink', linkname: 'Contents' },
      { name: 'Werkschaft.app/dir/file', data: 'x' }],
    'replace a link': [{ name: 'Werkschaft.app/l', type: 'symlink', linkname: 'Contents' }, { name: 'Werkschaft.app/l', data: 'x' }],
    fifo: [{ name: 'Werkschaft.app/pipe', type: 'fifo' }],
    'hardlink outside': [{ name: 'Werkschaft.app/h', type: 'hardlink', linkname: '../etc/passwd' }],
    backslash: [{ name: 'Werkschaft.app\\..\\evil', data: 'x' }],
    'backslash symlink target': [{ name: 'Werkschaft.app/link', type: 'symlink', linkname: 'Contents\\..\\..\\evil' }],
    empty: [],
  };
  for (const [label, entries] of Object.entries(cases)) {
    await t.test(label, { skip: process.platform === 'win32' && ['write through link', 'replace a link'].includes(label) &&
      'requires unprivileged POSIX symlinks; link traversal and replacement also have portable fake coverage' }, async () => {
      const root = tmp(t);
      await assert.rejects(extract(targz(entries), root), (error) => error.code === 'EBADARCHIVE' || error.code === 'EEXIST', label);
      assert.equal(fs.existsSync(path.join(path.dirname(root), 'evil')), false, label);
    });
  }
});

test('pax long paths, hard links inside the bundle, and the archive root entry', async (t) => {
  const root = tmp(t);
  const long = `Werkschaft.app/${'d'.repeat(120)}/file`;
  await extract(targz([{ name: './', type: 'dir' }, { name: 'ignored', pax: { path: long }, data: 'long' },
    { name: 'Werkschaft.app/h', type: 'hardlink', pax: { linkpath: long } }]), root);
  assert.equal(fs.readFileSync(path.join(root, long), 'utf8'), 'long');
  assert.equal(fs.readFileSync(path.join(root, 'Werkschaft.app/h'), 'utf8'), 'long');
  const escape = tmp(t);
  await assert.rejects(extract(targz([{ name: 'Werkschaft.app/x', pax: { path: '../x' }, data: 'x' }]), escape), /leaves the bundle/);
});

test('truncated, corrupt and non-gzip archives fail', async (t) => {
  const whole = tar(appEntries());
  await assert.rejects(extract(zlib.gzipSync(whole.subarray(0, 1536 + 100)), tmp(t)), /truncated/);
  const corrupt = Buffer.from(whole);
  corrupt[10] ^= 1;
  await assert.rejects(extract(zlib.gzipSync(corrupt), tmp(t)), /checksum/);
  await assert.rejects(extract(whole, tmp(t)));
});

test('reads an archive made by the system tar', { skip: process.platform !== 'darwin' && 'bsdtar layout check runs on macOS' }, async (t) => {
  const source = tmp(t);
  const app = path.join(source, 'Werkschaft.app/Contents/MacOS');
  fs.mkdirSync(app, { recursive: true });
  fs.writeFileSync(path.join(app, 'Werkschaft'), 'bin', { mode: 0o755 });
  fs.symlinkSync('MacOS/Werkschaft', path.join(source, 'Werkschaft.app/Contents/alias'));
  const archive = path.join(tmp(t), 'app.tar.gz');
  const made = spawnSync('tar', ['-czf', archive, '-C', source, 'Werkschaft.app'], { env: { ...process.env, COPYFILE_DISABLE: '1' } });
  assert.equal(made.status, 0, String(made.stderr));
  const root = tmp(t);
  await extract(fs.readFileSync(archive), root);
  assert.equal(fs.statSync(path.join(root, 'Werkschaft.app/Contents/MacOS/Werkschaft')).mode & 0o777, 0o755);
  assert.equal(fs.readlinkSync(path.join(root, 'Werkschaft.app/Contents/alias')), 'MacOS/Werkschaft');
});

// Emulate Windows allowing open('wx') over a dangling symlink. No symlink
// privilege or POSIX mode support is needed to exercise the safety decision.
test('link traversal and replacement are refused before opening a file on every host', async () => {
  const names = ['Werkschaft.app/link', 'Werkschaft.app/link/file'];
  if (process.platform === 'win32') names.push('Werkschaft.app/LINK');
  for (const name of names) {
    const nodes = new Map();
    let opens = 0;
    const fsp = {
      lstat: async file => {
        if (!nodes.has(file)) throw Object.assign(new Error('missing'), { code: 'ENOENT' });
        return { isDirectory: () => nodes.get(file) === 'dir' };
      },
      mkdir: async file => nodes.set(file, 'dir'),
      symlink: async (link, file) => nodes.set(file, 'link'),
      open: async () => { opens++; return { writeFile() {}, close() {} }; },
    };
    const extractor = new SafeExtractor(path.resolve('extract-root'), 'Werkschaft.app', { promises: fsp });
    await extractor.entry({ name: 'Werkschaft.app/link', type: '2', linkname: 'missing' });
    await assert.rejects(extractor.entry({ name, type: '0', size: 1, mode: 0o644 }), /link/);
    assert.equal(opens, 0, name);
  }
});
