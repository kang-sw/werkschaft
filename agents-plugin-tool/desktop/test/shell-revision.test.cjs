'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { shellRevision, shellSourceFiles } = require('../scripts/shell-revision.cjs');

function fixture(t) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'shell-revision-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const write = (name, value) => {
    fs.mkdirSync(path.dirname(path.join(root, name)), { recursive: true });
    fs.writeFileSync(path.join(root, name), typeof value === 'string' ? value : JSON.stringify(value));
  };
  write('package.json', { version: '0.54.1', devDependencies: { electron: '45.3.2' } });
  write('package-lock.json', { version: '0.54.1', packages: {
    '': { version: '0.54.1', devDependencies: { electron: '45.3.2' } },
    'node_modules/electron': { version: '45.3.2', integrity: 'sha512-pinned' },
  } });
  write('electron/main.cjs', 'shell');
  write('ui/index.html', 'ui');
  write('native/speech/src/lib.rs', 'speech');
  return { root, write };
}

test('revision is deterministic 16 lowercase hex over sorted source paths and bytes', t => {
  const { root, write } = fixture(t);
  const before = shellRevision(root);
  assert.match(before, /^[0-9a-f]{16}$/);
  assert.equal(shellRevision(root), before);
  const files = shellSourceFiles(root);
  assert.deepEqual(files, [...files].sort());
  const old = fs.statSync(path.join(root, 'electron/main.cjs'));
  write('electron/main.cjs', 'SHELL');
  fs.utimesSync(path.join(root, 'electron/main.cjs'), old.atime, old.mtime);
  assert.notEqual(shellRevision(root), before, 'same-size same-mtime content change');
  const changed = shellRevision(root);
  fs.renameSync(path.join(root, 'electron/main.cjs'), path.join(root, 'electron/renamed.cjs'));
  assert.notEqual(shellRevision(root), changed, 'names are inputs');
});

test('tag-only package and lock stamping does not refresh the shell', t => {
  const { root, write } = fixture(t);
  const before = shellRevision(root);
  const pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json')));
  const lock = JSON.parse(fs.readFileSync(path.join(root, 'package-lock.json')));
  pkg.version = lock.version = lock.packages[''].version = '0.55.2-canary.9';
  write('package.json', pkg);
  write('package-lock.json', lock);
  assert.equal(shellRevision(root), before);
});

test('shell, Electron dependency/lock, native speech and explicit salt changes refresh the shell', t => {
  for (const file of ['electron/main.cjs', 'ui/index.html', 'native/speech/src/lib.rs', 'shell-revision.salt',
    'installer/setup.nsi', 'scripts/package-app.cjs']) {
    const { root, write } = fixture(t);
    const before = shellRevision(root);
    write(file, 'changed');
    assert.notEqual(shellRevision(root), before, file);
  }
  for (const file of ['package.json', 'package-lock.json']) {
    const { root, write } = fixture(t);
    const before = shellRevision(root);
    const value = JSON.parse(fs.readFileSync(path.join(root, file)));
    if (file === 'package.json') value.devDependencies.electron = '46.0.0';
    else value.packages['node_modules/electron'].version = '46.0.0';
    write(file, value);
    assert.notEqual(shellRevision(root), before, file);
  }
});

test('daemon/runtime staging, generated output, dependencies and test edits never refresh the shell', t => {
  const { root, write } = fixture(t);
  const before = shellRevision(root);
  for (const file of ['daemon/ws-mcp', 'runtime/ws-mcp', 'target/stage/ws-mcp', 'build/app/package.json',
    'node_modules/electron/dist/electron', 'native/speech/target/release/speech.node',
    'native/speech/build/generated.rs', 'electron/generated/output.cjs', 'gen/manifest.json',
    'test/updater.test.cjs', 'scripts/runtime-manifest.cjs', 'scripts/runtime-archive.cjs',
    'scripts/package.test.cjs', 'scripts/test-release.cjs', 'scripts/evaluation-feed.py',
    'native/speech/src/tests.rs', 'native/speech/src/tests_controller.rs']) write(file, 'new runtime/build/test bytes');
  assert.equal(shellRevision(root), before);
});
