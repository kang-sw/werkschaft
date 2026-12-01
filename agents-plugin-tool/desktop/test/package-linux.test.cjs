'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { fixture, sha } = require('../scripts/daemon-fixture.cjs');
const linux = require('../scripts/package-linux.cjs');
const { checkArchitecture } = require('../scripts/package-app.cjs');

function elf(image = false) {
  const bytes = Buffer.alloc(64);
  bytes.write('7f454c46', 0, 'hex'); bytes[4] = 2; bytes[5] = 1; bytes[6] = 1;
  bytes.writeUInt16LE(3, 16); bytes.writeUInt16LE(62, 18);
  if (image) bytes.write('414902', 8, 'hex');
  return bytes;
}

function assembled(t) {
  const f = fixture(t, 'linux');
  fs.writeFileSync(f.bundled.binary, elf());
  f.bundled.metadata.binary_sha256 = sha(elf());
  f.bundled.save(f.bundled.binary + '.metadata.json', f.bundled.metadata);
  const dist = path.join(f.base, 'dist'), work = path.join(f.base, 'work');
  fs.mkdirSync(work); fs.mkdirSync(path.join(dist, 'resources'), { recursive: true });
  for (const name of ['electron', 'chrome_crashpad_handler', 'chrome-sandbox']) fs.writeFileSync(path.join(dist, name), elf(), { mode: 0o644 });
  fs.writeFileSync(path.join(dist, 'resources', 'default_app.asar'), 'remove me');
  const tree = linux.assembleLinuxApp({ dist, work, daemon: f.bundled.root, version: '0.50.1', pubkey: '' });
  return { ...f, tree, work };
}

test('Linux AppDir embeds shell/daemon and restores executable permissions, with appimage marker', t => {
  const { tree, bundled } = assembled(t);
  linux.verifyLinuxTree(tree, bundled.root, '0.50.1');
  assert.equal(fs.existsSync(path.join(tree, 'electron')), false);
  assert.equal(fs.existsSync(path.join(tree, 'resources', 'default_app.asar')), false);
  assert.equal(fs.existsSync(path.join(tree, 'resources', 'native')), false);
  assert.match(fs.readFileSync(path.join(tree, 'AppRun'), 'utf8'), /exec "\$appdir\/werkschaft-desktop" --disable-setuid-sandbox "\$@"/);
  const exe = path.join(tree, linux.EXE);
  const bytes = elf(); bytes.writeUInt16LE(183, 18); fs.writeFileSync(exe, bytes);
  assert.throws(() => checkArchitecture(exe, 'linux'), /linux-x64 ELF64/);
});

test('AppImage tool uses explicit runtime and validates extracted package before publishing', t => {
  const { tree, work } = assembled(t);
  const output = path.join(work, 'Werkschaft-linux-x64.AppImage'), runtime = path.join(work, 'runtime');
  fs.writeFileSync(runtime, elf(true));
  const calls = [];
  const run = (exe, args, options) => {
    calls.push({ exe, args, options });
    if (exe === 'tool') fs.writeFileSync(output, elf(true));
    else fs.cpSync(tree, path.join(options.cwd, 'squashfs-root'), { recursive: true });
  };
  assert.equal(linux.buildAppImage(tree, output, { run, env: { WERKSCHAFT_APPIMAGETOOL: 'tool', WERKSCHAFT_APPIMAGE_RUNTIME: runtime } }), output);
  assert.deepEqual(calls[0].args, ['--no-appstream', '--runtime-file', runtime, tree, output]);
  assert.equal(calls[0].options.env.ARCH, 'x86_64');
  assert.deepEqual(calls[1].args, ['--appimage-extract']);
  assert.throws(() => linux.buildAppImage(tree, output, { run }), /already exists/);
  fs.unlinkSync(output); fs.writeFileSync(runtime, elf());
  assert.throws(() => linux.buildAppImage(tree, output, { run, env: { WERKSCHAFT_APPIMAGE_RUNTIME: runtime } }), /type-2 AppImage/);
});
