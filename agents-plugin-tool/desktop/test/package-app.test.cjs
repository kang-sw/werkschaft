'use strict';
// Platform-neutral packaging: which sources ship, the packaged package.json
// electron/main.cjs reads, the bundle-type marker, the speech addon, and
// where the Electron runtime comes from.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const app = require('../scripts/package-app.cjs');

const desktop = path.resolve(__dirname, '..');
const tmp = (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-package-app-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
};

test('stageNotices copies LICENSE and THIRD_PARTY_NOTICES.md into <resources>/ and fails loudly when missing', (t) => {
  const root = tmp(t), repo = path.join(root, 'repo'), resources = path.join(root, 'res');
  fs.mkdirSync(repo);
  fs.writeFileSync(path.join(repo, 'LICENSE'), 'apache');
  assert.throws(() => app.stageNotices(resources, { repoRoot: repo }), /Missing notice file.*THIRD_PARTY_NOTICES\.md/);
  fs.writeFileSync(path.join(repo, 'THIRD_PARTY_NOTICES.md'), 'notices');
  app.stageNotices(resources, { repoRoot: repo });
  assert.equal(fs.readFileSync(path.join(resources, 'LICENSE'), 'utf8'), 'apache');
  assert.equal(fs.readFileSync(path.join(resources, 'THIRD_PARTY_NOTICES.md'), 'utf8'), 'notices');
  assert.ok(app.stageNotices(path.join(root, 'real')).length === 2, 'default repo root has both real files');
  assert.doesNotMatch(app.LEGAL_COPYRIGHT, /@/);
});

test('app sources: electron/, ui/, icons/ and the scripts electron/ requires, nothing else', () => {
  const files = app.appSourceFiles();
  for (const name of ['electron/main.cjs', 'electron/preload.cjs', 'electron/update-install.cjs', 'icons/icon.png', 'icons/icon.ico',
    'scripts/release-signature.cjs', 'scripts/daemon-stage.cjs', 'scripts/daemon-selection.cjs']) {
    assert.ok(files.includes(name), name);
  }
  assert.ok(!files.includes('package.json'));
  assert.ok(files.every(name => /^(electron|ui|icons|scripts)\//.test(name)), 'only app directories');
  assert.ok(!files.some(name => /^(test|installer|target|node_modules)\//.test(name) || name.endsWith('.DS_Store')));
  assert.ok(!files.some(name => /^scripts\/(package|release|minisign|plist|verify-mac-archive)/.test(name) && name !== 'scripts/release-signature.cjs'),
    'packaging tools do not ship');
  assert.deepEqual(files, [...files].sort());
});

test('requireClosure follows relative requires and refuses escapes and missing files', (t) => {
  const root = tmp(t);
  fs.mkdirSync(path.join(root, 'a'));
  fs.mkdirSync(path.join(root, 'lib'));
  fs.writeFileSync(path.join(root, 'a', 'main.cjs'), "require('../lib/x'); require('node:fs'); require(\"./y.cjs\");");
  fs.writeFileSync(path.join(root, 'a', 'y.cjs'), "require('../lib/data.json')");
  fs.writeFileSync(path.join(root, 'lib', 'x.cjs'), '');
  fs.writeFileSync(path.join(root, 'lib', 'data.json'), '{}');
  assert.deepEqual(app.requireClosure(root, ['a/main.cjs']), ['a/main.cjs', 'a/y.cjs', 'lib/data.json', 'lib/x.cjs']);
  fs.writeFileSync(path.join(root, 'a', 'bad.cjs'), "require('../../outside.cjs')");
  assert.throws(() => app.requireClosure(root, ['a/bad.cjs']), /requires outside the app/);
  fs.writeFileSync(path.join(root, 'a', 'missing.cjs'), "require('./nope.cjs')");
  assert.throws(() => app.requireClosure(root, ['a/missing.cjs']), /requires a missing file/);
});

test('packaged package.json: version, main, werkschaft.updatePubkey and boolean werkschaft.evaluation', () => {
  const source = JSON.parse(fs.readFileSync(path.join(desktop, 'package.json'), 'utf8'));
  const revision = require('../scripts/shell-revision.cjs').shellRevision();
  const manifest = app.packagedManifest(source, { version: '0.55.0-canary.4', pubkey: 'PUB', evaluation: true });
  assert.deepEqual(manifest, { name: 'werkschaft-desktop', productName: 'Werkschaft', version: '0.55.0-canary.4', private: true,
    main: 'electron/main.cjs', werkschaft: { updatePubkey: 'PUB', evaluation: true, shellRevision: revision } });
  assert.deepEqual(app.packagedManifest(source, { version: '1.0.0' }).werkschaft, { updatePubkey: '', evaluation: false, shellRevision: revision });
  assert.equal(app.packagedManifest(source, { version: '1.0.0', evaluation: 'yes' }).werkschaft.evaluation, false);
  assert.ok(!('devDependencies' in manifest) && !('scripts' in manifest));
  assert.throws(() => app.packagedManifest(source, { version: '1.0' }), /Invalid app version/);
  assert.throws(() => app.packagedManifest(source, { version: '1.0.0', pubkey: 7 }), /must be a string/);
});

test('stageApp writes the app directory the way electron/main.cjs reads it', (t) => {
  const dest = path.join(tmp(t), 'app');
  const { files, manifest } = app.stageApp(dest, { version: '0.55.0', pubkey: 'PUB', evaluation: false });
  assert.ok(files.includes('package.json') && files.includes('electron/main.cjs'));
  // packageUpdater() reads <app>/electron/../package.json.
  const read = JSON.parse(fs.readFileSync(path.join(dest, 'electron', '..', 'package.json'), 'utf8'));
  assert.deepEqual(read, manifest);
  assert.match(read.werkschaft.shellRevision, /^[0-9a-f]{16}$/);
  assert.equal(read.werkschaft.shellRevision, require('../scripts/shell-revision.cjs').shellRevision());
  assert.equal('shellVersion' in read.werkschaft, false);
  assert.equal(read.main, 'electron/main.cjs');
  assert.ok(fs.existsSync(path.join(dest, read.main)));
  assert.match(fs.readFileSync(path.join(desktop, 'electron', 'main.cjs'), 'utf8'),
    /nodePath\.join\(__dirname, '\.\.', 'package\.json'\)[\s\S]{0,200}updatePubkey[\s\S]{0,120}evaluation === true/);
  assert.throws(() => app.stageApp(dest, { version: '0.55.0' }), /already exists/);
});

test('bundle-type marker and speech addon', (t) => {
  const resources = path.join(tmp(t), 'resources');
  for (const type of ['app', 'nsis', 'msi']) {
    app.writeBundleType(resources, type);
    assert.equal(fs.readFileSync(path.join(resources, 'bundle-type'), 'utf8'), type);
  }
  assert.throws(() => app.writeBundleType(resources, 'deb'), /Unknown bundle type/);
  assert.equal(app.stageSpeechAddon(resources, undefined), null);
  assert.throws(() => app.stageSpeechAddon(resources, 'relative.node'), /absolute file/);
  const addon = path.join(path.dirname(resources), 'x.node');
  fs.writeFileSync(addon, 'addon');
  assert.equal(app.stageSpeechAddon(resources, addon), path.join(resources, 'native', 'werkschaft-speech.node'));
});

test('electronDist: explicit, then WERKSCHAFT_ELECTRON_DIST, then node_modules/electron/dist, pinned version only', (t) => {
  const root = tmp(t);
  const pinned = app.expectedElectronVersion();
  assert.match(pinned, /^\d+\.\d+\.\d+$/);
  const dist = (name, version) => {
    const dir = path.join(root, name);
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(dir, 'version'), version);
    return dir;
  };
  const explicit = dist('explicit', pinned);
  assert.deepEqual(app.electronDist({ explicit, env: {} }), { dist: explicit, version: pinned });
  const fromEnv = dist('env', `v${pinned}\n`);
  assert.equal(app.electronDist({ env: { WERKSCHAFT_ELECTRON_DIST: fromEnv } }).dist, fromEnv);
  const modules = dist(path.join('node_modules', 'electron', 'dist'), pinned);
  const resolve = () => path.join(root, 'node_modules', 'electron', 'package.json');
  assert.equal(app.electronDist({ env: {}, resolve }).dist, modules);
  assert.throws(() => app.electronDist({ env: {}, resolve: () => { throw new Error('nope'); } }), /npm ci.*--electron-dist/);
  assert.throws(() => app.electronDist({ explicit: dist('old', '44.0.0'), env: {} }), /differs from the pinned electron/);
  assert.throws(() => app.electronDist({ explicit: path.join(root, 'none'), env: {} }), (error) =>
    /no version file/.test(error.message) && !/install\.js/.test(error.message));
  // `npm ci` alone: the package resolves but its binary was never downloaded.
  const bare = () => path.join(root, 'bare', 'node_modules', 'electron', 'package.json');
  assert.throws(() => app.electronDist({ env: {}, resolve: bare }), /no version file.*node_modules\/electron\/install\.js/);
});

test('checkArchitecture accepts only darwin-arm64 Mach-O and win32-x64 PE images', (t) => {
  const dir = tmp(t);
  const machO = Buffer.alloc(16);
  machO.writeUInt32LE(0xfeedfacf, 0);
  machO.writeUInt32LE(0x0100000c, 4);
  fs.writeFileSync(path.join(dir, 'mac'), machO);
  app.checkArchitecture(path.join(dir, 'mac'), 'darwin');
  machO.writeUInt32LE(0x01000007, 4);
  fs.writeFileSync(path.join(dir, 'x86'), machO);
  assert.throws(() => app.checkArchitecture(path.join(dir, 'x86'), 'darwin'), /darwin-arm64/);
  assert.throws(() => app.checkArchitecture(path.join(dir, 'mac'), 'win32'), /win32-x64/);
});
