'use strict';
// scripts/package.cjs: daemon resource staging and comparison, input checks
// before anything is built, the CLI, and the macOS bundle verification.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {
  build,
  buildRelease,
  parseCli,
  checkBinary,
  resourceMap,
  comparePackage,
  readMacPlist,
  verifyMacVoicePlist,
  verifyMacVoiceEntitlements,
  verifyMacBundle,
} = require('./package.cjs');
const plist = require('./plist.cjs');

const desktopDir = path.resolve(__dirname, '..');

test('maps dotfiles and nested files to their exact daemon resource paths', () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'werkschaft-map-test-'));
  const other = fs.mkdtempSync(path.join(os.tmpdir(), 'werkschaft-map-test-'));
  try {
    fs.mkdirSync(path.join(root, '.claude-plugin'));
    fs.writeFileSync(path.join(root, '.claude-plugin', 'plugin.json'), '{}');
    fs.writeFileSync(path.join(root, 'ws-mcp'), 'binary');
    const map = resourceMap(root);
    assert.equal(map[path.join(root, '.claude-plugin', 'plugin.json')], 'daemon/.claude-plugin/plugin.json');
    assert.equal(map[path.join(root, 'ws-mcp')], 'daemon/ws-mcp');
    assert.throws(() => comparePackage(root, other, 'darwin'), /file list differs/);
    fs.mkdirSync(path.join(other, '.claude-plugin'));
    fs.writeFileSync(path.join(other, '.claude-plugin', 'plugin.json'), '{}');
    fs.writeFileSync(path.join(other, 'ws-mcp'), 'changed');
    assert.throws(() => comparePackage(root, other, 'darwin'), /Packaged daemon differs: daemon\/ws-mcp/);
  } finally { fs.rmSync(root, { recursive: true, force: true }); fs.rmSync(other, { recursive: true, force: true }); }
});

test('rejects missing input and wrong architecture before building', async () => {
  await assert.rejects(build({ input: 'relative', platform: 'darwin' }), /absolute assembled package/);
  await assert.rejects(build({ input: '/abs', platform: 'freebsd' }), /macOS, Windows or Linux/);
  await assert.rejects(build({ input: '/abs', platform: 'darwin', arch: 'x64' }), /darwin-arm64, win32-x64 or linux-x64/);
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'werkschaft-binary-test-'));
  try {
    const file = path.join(root, 'binary');
    fs.writeFileSync(file, 'not a binary');
    assert.throws(() => checkBinary(file, 'darwin'), /darwin-arm64/);
    assert.throws(() => checkBinary(file, 'win32'), /win32-x64/);
  } finally { fs.rmSync(root, { recursive: true, force: true }); }
});

test('release refuses to start without the updater key pair', async () => {
  const saved = { ...process.env };
  try {
    delete process.env.WERKSCHAFT_UPDATER_PUBLIC_KEY;
    await assert.rejects(buildRelease(), /WERKSCHAFT_UPDATER_PUBLIC_KEY is required/);
  } finally {
    for (const key of Object.keys(process.env)) if (!(key in saved)) delete process.env[key];
    Object.assign(process.env, saved);
  }
});

test('CLI: dev builds take --bundles, releases always build every installer', () => {
  assert.deepEqual(parseCli([]), { release: false, electronDist: undefined, speechAddon: undefined, bundles: [] });
  assert.deepEqual(parseCli(['--release', '--electron-dist', '/e']), { release: true, electronDist: '/e', speechAddon: undefined, bundles: [] });
  assert.deepEqual(parseCli(['--bundles', 'nsis, msi']).bundles, ['nsis', 'msi']);
  assert.equal(parseCli(['--speech-addon', 'x.node']).speechAddon, path.resolve('x.node'));
  assert.throws(() => parseCli(['--bundles', 'dmg']), /nsis, msi and\/or portable/);
  assert.throws(() => parseCli(['--release', '--bundles', 'nsis']), /always builds all/);
  assert.throws(() => parseCli(['extra']), /Unexpected argument/);
  assert.throws(() => parseCli(['--unknown']));
});

test('macOS voice bundle verification requires microphone and speech usage descriptions and audio-input entitlement', () => {
  verifyMacVoicePlist({
    NSMicrophoneUsageDescription: 'Push-to-talk voice typing',
    NSSpeechRecognitionUsageDescription: 'Native voice typing',
  });
  assert.throws(() => verifyMacVoicePlist({}), /NSMicrophoneUsageDescription/);
  assert.throws(() => verifyMacVoicePlist({ NSMicrophoneUsageDescription: '   ', NSSpeechRecognitionUsageDescription: 'ok' }), /NSMicrophoneUsageDescription/);
  assert.throws(() => verifyMacVoicePlist({ NSMicrophoneUsageDescription: 'ok' }), /NSSpeechRecognitionUsageDescription/);
  assert.throws(() => verifyMacVoicePlist({ NSMicrophoneUsageDescription: 'ok', NSSpeechRecognitionUsageDescription: '   ' }), /NSSpeechRecognitionUsageDescription/);

  verifyMacVoiceEntitlements({ 'com.apple.security.device.audio-input': true });
  assert.throws(() => verifyMacVoiceEntitlements({}), /com\.apple\.security\.device\.audio-input/);
  assert.throws(
    () => verifyMacVoiceEntitlements({ 'com.apple.security.device.audio-input': false }),
    /com\.apple\.security\.device\.audio-input/,
  );
  // The Electron packaging reuses these plists unchanged, read without plutil.
  verifyMacVoicePlist(readMacPlist(path.join(desktopDir, 'Info.plist')));
  verifyMacVoiceEntitlements(readMacPlist(path.join(desktopDir, 'entitlements.plist')));
});

test('verifyMacBundle checks identity, version, quarantine, binary, marker and daemon', () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'werkschaft-bundle-test-'));
  try {
    const daemon = path.join(root, 'daemon-in');
    fs.mkdirSync(daemon);
    const contents = path.join(root, 'Werkschaft.app', 'Contents');
    fs.mkdirSync(path.join(contents, 'MacOS'), { recursive: true });
    fs.mkdirSync(path.join(contents, 'Resources', 'daemon'), { recursive: true });
    const info = { CFBundleExecutable: 'Werkschaft', CFBundleIdentifier: 'dev.werkschaft.desktop', CFBundleShortVersionString: '0.55.0',
      CFBundleVersion: '0.55.0', NSMicrophoneUsageDescription: 'm', NSSpeechRecognitionUsageDescription: 's' };
    const writeInfo = (value) => fs.writeFileSync(path.join(contents, 'Info.plist'), plist.serialize(value));
    writeInfo(info);
    const machO = Buffer.alloc(16);
    machO.writeUInt32LE(0xfeedfacf, 0);
    machO.writeUInt32LE(0x0100000c, 4);
    fs.writeFileSync(path.join(contents, 'MacOS', 'Werkschaft'), machO, { mode: 0o755 });
    fs.writeFileSync(path.join(contents, 'Resources', 'bundle-type'), 'app');
    const bundle = path.dirname(contents);
    // An empty daemon root is not a valid bundled daemon: everything before that check passed.
    assert.throws(() => verifyMacBundle(bundle, daemon, '0.55.0'), error => !/Info\.plist|bundle-type|Mach-O/.test(error.message));
    assert.throws(() => verifyMacBundle(bundle, daemon, '0.56.0'), /identity differs/);
    writeInfo({ ...info, LSFileQuarantineEnabled: true });
    assert.throws(() => verifyMacBundle(bundle, daemon, '0.55.0'), /LSFileQuarantineEnabled/);
    writeInfo(info);
    fs.writeFileSync(path.join(contents, 'Resources', 'bundle-type'), 'nsis');
    assert.throws(() => verifyMacBundle(bundle, daemon, '0.55.0'), /bundle-type is "nsis"/);
  } finally { fs.rmSync(root, { recursive: true, force: true }); }
});

test('package.json scripts point at the Electron packaging', () => {
  const pkg = JSON.parse(fs.readFileSync(path.join(desktopDir, 'package.json'), 'utf8'));
  assert.equal(pkg.scripts['build:package'], 'node scripts/package.cjs');
  assert.equal(pkg.scripts['build:release'], 'node scripts/package.cjs --release');
  assert.ok(!fs.existsSync(path.join(desktopDir, 'installer-hooks.nsh')), 'the Tauri hook is folded into installer/bridge.nsi');
  assert.ok(!Object.keys(pkg.devDependencies).some(name => name.startsWith('@tauri-apps/')));
});
