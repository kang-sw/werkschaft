'use strict';
// Portable ownership and preflight over real temporary trees. Each test builds
// its own install; refusals must leave that tree as it was.
const test = require('node:test');
const assert = require('node:assert/strict');
const nodeFs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { OWNED, PortableError } = require('../electron/portable-contract.cjs');
const { parseOwnership, preflightPortable, checkStaged, checkIncoming } = require('../electron/portable-ownership.cjs');

const EXE = 'werkschaft-desktop.exe', MARKER = 'resources/bundle-type';
const BASE = [EXE, MARKER, OWNED, 'locales/en-US.pak', 'resources/app/main.cjs'];
const manifest = files => JSON.stringify({ version: 1, files });
const at = (root, rel) => path.join(root, ...rel.split('/'));
const refusal = reason => error => {
  assert.ok(error instanceof PortableError, error.stack);
  assert.equal(error.reason, reason, JSON.stringify(error.details));
  return true;
};

function put(root, rel, data = rel) {
  nodeFs.mkdirSync(path.dirname(at(root, rel)), { recursive: true });
  nodeFs.writeFileSync(at(root, rel), data);
}

function build(root, files) {
  for (const file of files) put(root, file, file === OWNED ? manifest(files) : file === MARKER ? 'portable' : file);
  return root;
}

function snapshot(root) {
  return nodeFs.readdirSync(root, { recursive: true, withFileTypes: true }).map(entry => {
    const file = path.join(entry.parentPath, entry.name);
    return `${path.relative(root, file)}:${entry.isFile() ? nodeFs.readFileSync(file, 'utf8') : ''}`;
  }).sort();
}

function install(t, files = BASE) {
  const root = nodeFs.realpathSync.native(nodeFs.mkdtempSync(path.join(os.tmpdir(), 'ws-owned-')));
  t.after(() => nodeFs.rmSync(root, { recursive: true, force: true }));
  const target = build(path.join(root, 'app [1]'), files);
  const userData = path.join(root, 'user');
  nodeFs.mkdirSync(userData);
  const execPath = path.join(target, EXE);
  return { root, target, userData, execPath,
    preflight: (extra = {}) => preflightPortable({ execPath, userData, ...extra }),
    // Runs both checks as the updater does, with `next` as the shipped files.
    incoming: async (next, extra = {}) => checkIncoming({ ...await preflightPortable({ execPath, userData, ...extra }),
      staged: build(path.join(root, 'staged', 'Werkschaft'), next) }) };
}

// Junctions need no privilege on Windows; file symlinks may.
function link(t, to, from, type) {
  try { nodeFs.symlinkSync(to, from, type); return true; } catch (error) {
    if (process.platform !== 'win32' || error.code !== 'EPERM') throw error;
    t.skip('symlink creation requires privileges on this platform');
    return false;
  }
}

const withPromises = overrides => ({ ...nodeFs, promises: { ...nodeFs.promises, ...overrides } });
const denied = async () => { throw Object.assign(new Error('denied'), { code: 'EACCES' }); };

test('parseOwnership accepts the exact schema and returns the listed names', () => {
  const files = [...BASE, 'resources/daemon/.mcp.json', 'resources/daemon/a [b].txt', 'console.log'];
  assert.deepEqual(parseOwnership(manifest(files)), files);
});

test('parseOwnership refuses malformed manifests', () => {
  for (const text of ['', '{', 'null', '[]', '{}', JSON.stringify({ version: 2, files: BASE }),
    JSON.stringify({ version: 1, files: BASE, extra: 1 }), JSON.stringify({ version: 1, files: {} }), manifest([])]) {
    assert.throws(() => parseOwnership(text), refusal('ownership'), text);
  }
  for (const required of [EXE, MARKER, OWNED]) {
    assert.throws(() => parseOwnership(manifest(BASE.filter(file => file !== required))), refusal('ownership'), required);
  }
});

test('parseOwnership refuses unsafe, aliased and conflicting names', () => {
  const bad = [1, null, '', '/', 'a/', '/a', 'a//b', '.', '../a', 'a/../b', 'a\\b', 'C:a', 'a:stream', 'a\nb', 'a*',
    'trailing.', 'dir /x', 'CON', 'x/nul.txt', 'COM1.log', 'LPT9', 'WERKSC~1.EXE', 'resources/APP~1/x', 'a'.repeat(256),
    'uninstall.exe', 'Uninstall.EXE', 'portable-data/x', 'Portable-Data', EXE, EXE.toUpperCase(),
    'Resources/other.txt', 'resources', 'locales/en-US.pak/x'];
  for (const name of bad) assert.throws(() => parseOwnership(manifest([...BASE, name])), refusal('ownership'), String(name));
});

test('preflight returns the canonical target, owned files and data roots, and leaves no trace', async t => {
  const app = install(t);
  put(app.target, 'notes.txt');
  put(app.target, 'resources/mine/todo.txt');
  const before = snapshot(app.root);
  const cache = path.join(app.target, 'cache', 'not', 'yet');
  assert.deepEqual(await app.preflight({ selectedData: [cache, null, path.join(app.root, 'elsewhere')] }),
    { target: app.target, oldFiles: BASE, retain: ['portable-data', 'cache/not/yet'] });
  assert.deepEqual(snapshot(app.root), before);
});

test('preflight resolves a linked install directory and data reached through it', async t => {
  const app = install(t);
  const alias = path.join(app.root, 'alias');
  if (!link(t, app.target, alias, 'junction')) return;
  const result = await preflightPortable({ execPath: path.join(alias, EXE), userData: path.join(alias, 'portable-data', 'userData'),
    selectedData: [path.join(alias, 'cache')] });
  assert.equal(result.target, app.target);
  assert.deepEqual(result.retain, ['portable-data', 'portable-data/userData', 'cache']);
});

test('preflight refuses a drive root', async () => {
  const root = path.parse(os.tmpdir()).root;
  await assert.rejects(preflightPortable({ execPath: path.join(root, EXE), userData: os.tmpdir() }), refusal('root'));
});

test('preflight refuses a folder shared with an installer', async t => {
  const app = install(t);
  put(app.target, 'uninstall.exe');
  // The folder reason wins over an ownership problem in the same folder.
  nodeFs.rmSync(at(app.target, OWNED));
  await assert.rejects(app.preflight(), refusal('mixed'));
});

test('preflight refuses missing or invalid installed ownership', async t => {
  const app = install(t);
  put(app.target, OWNED, '{"version":1}');
  await assert.rejects(app.preflight(), refusal('ownership'));
  nodeFs.rmSync(at(app.target, OWNED));
  await assert.rejects(app.preflight(), refusal('ownership'));
  nodeFs.mkdirSync(at(app.target, OWNED));
  await assert.rejects(app.preflight(), refusal('ownership'));
});

test('preflight refuses an install that differs from its ownership', async t => {
  const app = install(t);
  put(app.target, MARKER, 'nsis');
  await assert.rejects(app.preflight(), refusal('ownership'));
  put(app.target, MARKER, 'portable');
  nodeFs.rmSync(at(app.target, 'locales/en-US.pak'));
  await assert.rejects(app.preflight(), refusal('ownership'));
  nodeFs.mkdirSync(at(app.target, 'locales/en-US.pak'));
  await assert.rejects(app.preflight(), refusal('ownership'));
});

test('preflight refuses an owned directory behind a link', async t => {
  const app = install(t);
  const outside = path.join(app.root, 'outside');
  nodeFs.renameSync(at(app.target, 'resources/app'), outside);
  if (!link(t, outside, at(app.target, 'resources/app'), 'junction')) return;
  await assert.rejects(app.preflight(), refusal('ownership'));
});

test('preflight refuses an owned file that is a link', async t => {
  const app = install(t);
  const outside = path.join(app.root, 'outside.pak');
  nodeFs.renameSync(at(app.target, 'locales/en-US.pak'), outside);
  if (!link(t, outside, at(app.target, 'locales/en-US.pak'), 'file')) return;
  await assert.rejects(app.preflight(), refusal('ownership'));
});

test('preflight refuses data that overlaps the application', async t => {
  const app = install(t);
  for (const data of [app.target, at(app.target, 'resources'), at(app.target, 'resources/app/main.cjs/cache')]) {
    await assert.rejects(app.preflight({ selectedData: [data] }), refusal('data'), data);
  }
  await assert.rejects(app.preflight({ userData: at(app.target, 'locales') }), refusal('data'));
});

test('preflight refuses when files cannot move out of the install', async t => {
  const app = install(t);
  const before = snapshot(app.root);
  for (const operation of ['mkdir', 'writeFile', 'rename']) {
    await assert.rejects(app.preflight({ fs: withPromises({ [operation]: denied }) }), refusal('writable'), operation);
    assert.deepEqual(snapshot(app.root), before, operation);
  }
});

test('checkIncoming returns the new files and tolerates unrelated user files', async t => {
  const app = install(t);
  for (const file of ['notes.txt', 'daemon/mine.txt', 'resources/mine.txt', 'locales/mine/x.pak']) put(app.target, file);
  const before = snapshot(app.target);
  const next = [...BASE.filter(file => !file.startsWith('locales/')), 'daemon/new.dll', 'resources/app/lib/new.cjs'];
  assert.deepEqual(await app.incoming(next), next);
  assert.deepEqual(snapshot(app.target), before);
});

test('checkIncoming refuses to land on unlisted files, whatever their case', async t => {
  for (const [mine, shipped] of [['notes.txt', 'notes.txt'], ['Notes.TXT', 'notes.txt'], ['resources/App/Mine.cjs', 'resources/app/mine.cjs'],
    ['extra', 'extra/new.dll'], ['extra/mine.txt', 'extra']]) {
    const app = install(t, [...BASE.filter(file => !file.startsWith('resources/app/')), 'resources/kept.txt']);
    put(app.target, mine);
    await assert.rejects(app.incoming([...BASE.filter(file => !file.startsWith('resources/app/')), shipped]), refusal('collision'), mine);
  }
});

test('checkIncoming refuses to write through an unlisted link', async t => {
  const app = install(t);
  const outside = path.join(app.root, 'outside');
  nodeFs.mkdirSync(outside);
  if (!link(t, outside, at(app.target, 'plugins'), 'junction')) return;
  await assert.rejects(app.incoming([...BASE, 'plugins/new.dll']), refusal('collision'));
});

test('checkIncoming lets owned files and directories trade places only when nothing else is there', async t => {
  const next = [...BASE, 'tool', 'data/x.bin'];
  const clean = install(t, [...BASE, 'tool/a.dll', 'tool/deep/b.dll', 'data']);
  assert.deepEqual(await clean.incoming(next), next);
  const used = install(t, [...BASE, 'tool/a.dll', 'tool/deep/b.dll', 'data']);
  put(used.target, 'tool/deep/mine.txt');
  await assert.rejects(used.incoming(next), refusal('collision'));
});

test('checkIncoming refuses new files inside retained data', async t => {
  const app = install(t);
  await assert.rejects(app.incoming([...BASE, 'cache/new.bin'], { selectedData: [path.join(app.target, 'Cache')] }), refusal('data'));
});

test('checkStaged refuses anything other than exactly the listed files', async t => {
  const app = install(t);
  const staged = path.join(app.root, 'staged', 'Werkschaft');
  build(staged, BASE);
  assert.deepEqual(await checkStaged({ staged }), BASE);
  put(staged, 'resources/surprise.dll');
  await assert.rejects(checkStaged({ staged }), refusal('ownership'));
  nodeFs.rmSync(at(staged, 'resources/surprise.dll'));
  nodeFs.mkdirSync(at(staged, 'empty'));
  await assert.rejects(checkStaged({ staged }), refusal('ownership'));
  nodeFs.rmdirSync(at(staged, 'empty'));
  nodeFs.rmSync(at(staged, 'locales/en-US.pak'));
  await assert.rejects(checkStaged({ staged }), refusal('ownership'));
  nodeFs.rmSync(at(staged, OWNED));
  await assert.rejects(checkStaged({ staged }), refusal('ownership'));
});

test('checkStaged refuses a linked directory', async t => {
  const app = install(t);
  const staged = build(path.join(app.root, 'staged', 'Werkschaft'), BASE);
  const outside = path.join(app.root, 'outside');
  nodeFs.renameSync(at(staged, 'resources/app'), outside);
  if (!link(t, outside, at(staged, 'resources/app'), 'junction')) return;
  await assert.rejects(checkStaged({ staged }), refusal('ownership'));
});
