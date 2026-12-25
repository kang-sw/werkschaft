'use strict';
// macOS packaging: plist handling, the rebranded Info.plist, helper renames,
// the codesign/tar invocations, hand assembly over a fake Electron.app (no
// Electron binary, no Apple tools), and the updater archive verifier.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zlib = require('node:zlib');
const plist = require('../scripts/plist.cjs');
const mac = require('../scripts/package-mac.cjs');
const { verifyMacArchive, MAX_ARCHIVE_BYTES } = require('../scripts/verify-mac-archive.cjs');
const daemonStage = require('../scripts/daemon-stage.cjs');
const { detectBundleType, validateMacApp } = require('../electron/update-install.cjs');
const { extractTarGz } = require('../electron/tar-reader.cjs');
const { tar } = require('./update-fixtures.cjs');

const desktop = path.resolve(__dirname, '..');
const tmp = (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-package-mac-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
};

test('DMG builds from signed app, verifies mounted bundle and always detaches on verification failure', t => {
  const work = tmp(t), bundle = path.join(work, 'Werkschaft.app');
  const volume = path.join(work, 'volume');
  fs.mkdirSync(bundle); fs.mkdirSync(volume);
  fs.mkdirSync(path.join(volume, 'Werkschaft.app'));
  fs.writeFileSync(path.join(volume, 'Applications'), 'fixture link');
  t.mock.method(fs, 'symlinkSync', (target, link) => {
    assert.equal(target, '/Applications');
    fs.writeFileSync(link, 'fixture link');
  });
  t.mock.method(fs, 'readlinkSync', link => {
    assert.equal(link, path.join(volume, 'Applications'));
    return '/Applications';
  });
  const calls = [], output = path.join(work, 'Werkschaft-darwin-arm64.dmg');
  const run = (exe, args) => {
    calls.push([exe, ...args]);
    if (exe === 'hdiutil' && args[0] === 'create') fs.writeFileSync(output, 'fixture DMG');
    if (exe === 'hdiutil' && args[0] === 'attach') return plist.serialize({ 'system-entities': [{ 'mount-point': volume }] });
  };
  assert.throws(() => mac.packMacDmg(bundle, output, { work, run, verify: mounted => {
    assert.equal(mounted, path.join(volume, 'Werkschaft.app'));
    throw new Error('mounted validation failed');
  } }), /mounted validation failed/);
  assert.ok(calls.some(c => c[0] === 'hdiutil' && c[1] === 'create' && c.includes('UDZO')));
  assert.deepEqual(calls.at(-1), ['hdiutil', 'detach', volume]);
  assert.equal(fs.existsSync(path.join(work, 'dmg-source')), false);
});

test('verifyDmg: retries transient EAGAIN / Resource temporarily unavailable and fails fast on non-retryable errors', () => {
  const dmg = '/tmp/Werkschaft-darwin-arm64.dmg';

  // Retries transient stderr string, Buffer stderr, EAGAIN code, and EAGAIN message, then succeeds on attempt 5.
  const transientErrors = [
    Object.assign(new Error('Command failed: hdiutil verify'), {
      stderr: 'hdiutil: verify: unable to recognize "Werkschaft.dmg" as a disk image. (Resource temporarily unavailable)\n',
    }),
    Object.assign(new Error('Command failed: hdiutil verify'), {
      stderr: Buffer.from('hdiutil: verify failed - Resource temporarily unavailable\n'),
    }),
    Object.assign(new Error('spawn hdiutil failed'), { code: 'EAGAIN' }),
    new Error('hdiutil verify returned EAGAIN'),
  ];
  let attempts = 0;
  const sleeps = [];
  const seenOptions = [];
  mac.verifyDmg(dmg, {
    attempts: 5,
    delayMs: 100,
    sleep: ms => { sleeps.push(ms); },
    run: (exe, args, opts) => {
      assert.equal(exe, 'hdiutil');
      assert.deepEqual(args, ['verify', dmg]);
      seenOptions.push(opts);
      const err = transientErrors[attempts];
      attempts += 1;
      if (err) throw err;
      return '';
    },
  });
  assert.equal(attempts, 5);
  assert.deepEqual(sleeps, [100, 200, 300, 400]);
  assert.equal(seenOptions[0].encoding, 'utf8');
  assert.deepEqual(seenOptions[0].stdio, ['ignore', 'pipe', 'pipe']);

  // Exhausts bounded attempts on persistent Resource temporarily unavailable and rethrows.
  let exhaustedAttempts = 0;
  const exhaustedSleeps = [];
  assert.throws(() => mac.verifyDmg(dmg, {
    attempts: 5,
    delayMs: 0,
    sleep: ms => { exhaustedSleeps.push(ms); },
    run: () => {
      exhaustedAttempts += 1;
      throw Object.assign(new Error('Command failed'), {
        stderr: 'hdiutil: verify failed - Resource temporarily unavailable',
      });
    },
  }), /Command failed/);
  assert.equal(exhaustedAttempts, 5);
  assert.deepEqual(exhaustedSleeps, [0, 0, 0, 0]);

  // Non-retryable error fails fast on attempt 1 with zero sleeps.
  let nonRetryAttempts = 0;
  assert.throws(() => mac.verifyDmg(dmg, {
    attempts: 5,
    delayMs: 0,
    sleep: () => { throw new Error('must not sleep on non-retryable error'); },
    run: () => {
      nonRetryAttempts += 1;
      throw Object.assign(new Error('Command failed'), {
        stderr: 'hdiutil: verify failed - image data corrupted',
      });
    },
  }), /Command failed/);
  assert.equal(nonRetryAttempts, 1);

  // withMountedDmg recovers from transient verify EAGAIN and proceeds to attach + detach.
  const calls = [];
  let verifyCount = 0;
  let visited = null;
  const mountPoint = '/Volumes/Werkschaft';
  const result = mac.withMountedDmg(dmg, (bundle, volume) => {
    visited = { bundle, volume };
    return 'ok';
  }, (exe, args) => {
    calls.push([exe, ...args]);
    if (exe === 'hdiutil' && args[0] === 'verify') {
      verifyCount += 1;
      if (verifyCount < 3) {
        throw Object.assign(new Error('Command failed'), {
          stderr: 'hdiutil: verify failed - Resource temporarily unavailable',
        });
      }
      return '';
    }
    if (exe === 'hdiutil' && args[0] === 'attach') {
      return plist.serialize({ 'system-entities': [{ 'mount-point': mountPoint }] });
    }
  }, { delayMs: 0, sleep: () => {} });
  assert.equal(result, 'ok');
  assert.deepEqual(visited, { bundle: path.join(mountPoint, 'Werkschaft.app'), volume: mountPoint });
  assert.equal(verifyCount, 3);
  assert.deepEqual(calls.at(-1), ['hdiutil', 'detach', mountPoint]);
});

test('plist: parses Apple XML plists and round-trips through serialize', () => {
  const source = fs.readFileSync(path.join(desktop, 'Info.plist'));
  const info = plist.parse(source);
  assert.equal(typeof info.NSMicrophoneUsageDescription, 'string');
  assert.equal(typeof info.NSSpeechRecognitionUsageDescription, 'string');
  const value = { s: 'a & <b> "c"', n: 42, t: true, f: false, arr: ['x', 1, { k: [] }], d: Buffer.from('hi'), empty: {} };
  const text = plist.serialize(value);
  assert.match(text, /^<\?xml version="1.0" encoding="UTF-8"\?>\n<!DOCTYPE plist/);
  assert.deepEqual(plist.parse(text), value);
  assert.deepEqual(plist.parse(plist.serialize(info)), info);
  assert.equal(plist.parse(fs.readFileSync(path.join(desktop, 'entitlements.plist')))['com.apple.security.device.audio-input'], true);
  assert.throws(() => plist.parse(Buffer.from('bplist00....')), /binary/i);
  assert.throws(() => plist.parse('<plist><dict><key>a</key></dict></plist>'));
});

test('Info.plist: Werkschaft identity, the voice usage strings, no quarantine or asar keys', () => {
  const base = { CFBundleIdentifier: 'com.github.Electron', CFBundleExecutable: 'Electron', CFBundleName: 'Electron',
    CFBundleDisplayName: 'Electron', CFBundleIconFile: 'electron.icns', CFBundleVersion: '45.3.2',
    LSFileQuarantineEnabled: true, ElectronAsarIntegrity: { 'Resources/default_app.asar': {} }, NSHighResolutionCapable: true };
  const extra = plist.parse(fs.readFileSync(path.join(desktop, 'Info.plist')));
  const info = mac.macInfoPlist(base, { version: '0.55.0-canary.1', extra });
  assert.equal(info.CFBundleIdentifier, 'dev.werkschaft.desktop');
  assert.equal(info.CFBundleExecutable, 'Werkschaft');
  assert.equal(info.CFBundleName, 'Werkschaft');
  assert.equal(info.CFBundleDisplayName, 'Werkschaft');
  assert.equal(info.CFBundleIconFile, 'Werkschaft.icns');
  assert.equal(info.CFBundleShortVersionString, '0.55.0-canary.1');
  assert.equal(info.CFBundleVersion, '0.55.0-canary.1');
  assert.equal(info.NSMicrophoneUsageDescription, extra.NSMicrophoneUsageDescription);
  assert.equal(info.NSSpeechRecognitionUsageDescription, extra.NSSpeechRecognitionUsageDescription);
  assert.equal(info.NSHighResolutionCapable, true);
  assert.ok(!('LSFileQuarantineEnabled' in info));
  assert.ok(!('ElectronAsarIntegrity' in info));
});

test('helpers: renamed bundles, executables and identifiers', () => {
  assert.deepEqual(mac.helperNames(''), { name: 'Werkschaft Helper', bundle: 'Werkschaft Helper.app', id: 'dev.werkschaft.desktop.helper' });
  assert.deepEqual(mac.helperNames(' (GPU)'),
    { name: 'Werkschaft Helper (GPU)', bundle: 'Werkschaft Helper (GPU).app', id: 'dev.werkschaft.desktop.helper.GPU' });
  for (const name of ['Electron Helper.app', 'Electron Helper (Renderer).app', 'Electron Helper (Plugin).app']) assert.match(name, mac.HELPER);
  assert.doesNotMatch('Electron Framework.framework', mac.HELPER);
  const info = mac.helperInfoPlist({ CFBundleExecutable: 'Electron Helper (GPU)', ElectronAsarIntegrity: {} }, ' (GPU)', { version: '1.2.3' });
  assert.equal(info.CFBundleExecutable, 'Werkschaft Helper (GPU)');
  assert.equal(info.CFBundleIdentifier, 'dev.werkschaft.desktop.helper.GPU');
  assert.equal(info.CFBundleVersion, '1.2.3');
  assert.ok(!('ElectronAsarIntegrity' in info));
});

test('codesign: deep ad-hoc by default, hardened runtime and allow-jit only with a real identity', () => {
  const ent = { 'com.apple.security.device.audio-input': true };
  assert.deepEqual(mac.macEntitlements(ent), ent);
  assert.deepEqual(mac.macEntitlements(ent, { hardened: true }), { ...ent, 'com.apple.security.cs.allow-jit': true });
  assert.deepEqual(mac.codesignArgs({ entitlements: 'e.plist', target: 'W.app' }),
    ['--force', '--deep', '--sign', '-', '--entitlements', 'e.plist', 'W.app']);
  assert.deepEqual(mac.codesignArgs({ identity: 'Developer ID Application: X', entitlements: 'e.plist', target: 'W.app' }),
    ['--force', '--deep', '--sign', 'Developer ID Application: X', '--entitlements', 'e.plist', '--options', 'runtime', '--timestamp', 'W.app']);
  assert.deepEqual(mac.tarArgs('/out/a.tar.gz', '/work'),
    ['--no-xattrs', '--no-mac-metadata', '--no-acls', '-czf', '/out/a.tar.gz', '-C', '/work', 'Werkschaft.app']);
});

// A minimal Electron.app with the real layout and Electron's plist keys.
function fakeElectronDist(root) {
  const app = path.join(root, 'Electron.app', 'Contents');
  const write = (rel, data, mode = 0o644) => {
    fs.mkdirSync(path.dirname(path.join(app, rel)), { recursive: true });
    fs.writeFileSync(path.join(app, rel), data, { mode });
  };
  const machO = Buffer.alloc(64);
  machO.writeUInt32LE(0xfeedfacf, 0);
  machO.writeUInt32LE(0x0100000c, 4);
  write('Info.plist', plist.serialize({ CFBundleExecutable: 'Electron', CFBundleIdentifier: 'com.github.Electron',
    CFBundleName: 'Electron', CFBundleIconFile: 'electron.icns', LSFileQuarantineEnabled: true }));
  write('MacOS/Electron', machO, 0o755);
  write('Resources/default_app.asar', 'asar');
  write('Resources/electron.icns', 'icns');
  for (const suffix of ['', ' (GPU)', ' (Renderer)']) {
    write(`Frameworks/Electron Helper${suffix}.app/Contents/Info.plist`,
      plist.serialize({ CFBundleExecutable: `Electron Helper${suffix}`, CFBundleIdentifier: 'com.github.Electron.helper' }));
    write(`Frameworks/Electron Helper${suffix}.app/Contents/MacOS/Electron Helper${suffix}`, machO, 0o755);
  }
  write('Frameworks/Electron Framework.framework/Electron Framework', 'framework');
  fs.writeFileSync(path.join(root, 'LICENSE'), 'electron license');
  fs.writeFileSync(path.join(root, 'LICENSES.chromium.html'), 'chromium licenses');
  return root;
}

// Stands in for ditto, sips, iconutil, codesign and tar.
function fakeRun(calls) {
  return (cmd, args) => {
    calls.push([cmd, ...args]);
    if (cmd === 'ditto') fs.cpSync(args[args.length - 2], args[args.length - 1], { recursive: true });
    else if (cmd === 'sips') fs.writeFileSync(args[args.length - 1], 'png');
    else if (cmd === 'iconutil') fs.writeFileSync(args[args.length - 1], 'icns');
    return Buffer.alloc(0);
  };
}

function fakeDaemon(t) {
  t.mock.method(daemonStage, 'copyPackage', (input, target) => {
    fs.cpSync(input, target, { recursive: true });
    return { root: target };
  });
}

test('assembleMacApp: rebrands Electron.app into Werkschaft.app with app, daemon, addon and bundle-type', { skip: process.platform === 'win32' && 'requires POSIX execute bits and unprivileged bundle symlinks' }, (t) => {
  const root = tmp(t);
  const dist = fakeElectronDist(path.join(root, 'dist'));
  const work = path.join(root, 'work');
  const daemon = path.join(root, 'daemon');
  fs.mkdirSync(work);
  fs.mkdirSync(path.join(daemon, 'bin'), { recursive: true });
  fs.writeFileSync(path.join(daemon, 'bin', 'ws-mcp'), 'daemon', { mode: 0o755 });
  const addon = path.join(root, 'speech.node');
  fs.writeFileSync(addon, 'addon');
  fakeDaemon(t);
  const calls = [];
  const bundle = mac.assembleMacApp({ dist, work, daemon, version: '0.55.0', pubkey: 'PUB', evaluation: false,
    speechAddon: addon, run: fakeRun(calls) });
  assert.equal(bundle, path.join(work, 'Werkschaft.app'));
  const contents = path.join(bundle, 'Contents');
  const info = plist.parse(fs.readFileSync(path.join(contents, 'Info.plist')));
  assert.equal(info.CFBundleExecutable, 'Werkschaft');
  assert.ok(!('LSFileQuarantineEnabled' in info));
  assert.ok(fs.statSync(path.join(contents, 'MacOS', 'Werkschaft')).mode & 0o111);
  assert.ok(!fs.existsSync(path.join(contents, 'MacOS', 'Electron')));
  const frameworks = fs.readdirSync(path.join(contents, 'Frameworks')).sort();
  assert.deepEqual(frameworks, ['Electron Framework.framework', 'Werkschaft Helper (GPU).app', 'Werkschaft Helper (Renderer).app', 'Werkschaft Helper.app']);
  assert.ok(fs.existsSync(path.join(contents, 'Frameworks', 'Werkschaft Helper (GPU).app', 'Contents', 'MacOS', 'Werkschaft Helper (GPU)')));
  const resources = path.join(contents, 'Resources');
  assert.ok(!fs.existsSync(path.join(resources, 'default_app.asar')));
  assert.ok(!fs.existsSync(path.join(resources, 'electron.icns')));
  assert.ok(fs.existsSync(path.join(resources, 'Werkschaft.icns')));
  assert.equal(fs.readFileSync(path.join(resources, 'bundle-type'), 'utf8'), 'app');
  for (const name of ['LICENSE', 'THIRD_PARTY_NOTICES.md']) {
    assert.deepEqual(fs.readFileSync(path.join(resources, name)), fs.readFileSync(path.join(desktop, '..', '..', name)), name);
  }
  assert.equal(fs.readFileSync(path.join(resources, 'LICENSE.electron'), 'utf8'), 'electron license');
  assert.equal(fs.readFileSync(path.join(resources, 'LICENSES.chromium.html'), 'utf8'), 'chromium licenses');
  assert.equal(plist.parse(fs.readFileSync(path.join(contents, 'Info.plist'))).NSHumanReadableCopyright,
    require('../scripts/package-app.cjs').LEGAL_COPYRIGHT);
  assert.equal(fs.readFileSync(path.join(resources, 'native', 'werkschaft-speech.node'), 'utf8'), 'addon');
  assert.equal(fs.readFileSync(path.join(resources, 'daemon', 'bin', 'ws-mcp'), 'utf8'), 'daemon');
  const manifest = JSON.parse(fs.readFileSync(path.join(resources, 'app', 'package.json'), 'utf8'));
  assert.deepEqual(manifest.werkschaft, { updatePubkey: 'PUB', evaluation: false,
    shellRevision: require('../scripts/shell-revision.cjs').shellRevision() });
  assert.equal(manifest.version, '0.55.0');
  assert.ok(fs.existsSync(path.join(resources, 'app', 'electron', 'main.cjs')));
  assert.ok(fs.existsSync(path.join(resources, 'app', 'scripts', 'release-signature.cjs')));
  assert.deepEqual(calls[0].slice(0, 4), ['ditto', '--norsrc', '--noextattr', '--noacl']);
  assert.ok(calls.some(call => call[0] === 'iconutil'));
  // electron/update-install.cjs reads the marker the way the shipped app will.
  assert.equal(detectBundleType({ platform: 'darwin', execPath: path.join(contents, 'MacOS', 'Werkschaft') }), 'app');
  assert.throws(() => mac.assembleMacApp({ dist, work, daemon, version: '0.55.0', run: fakeRun([]) }), /Remove the previous app/);
  fs.rmSync(path.join(dist, 'LICENSES.chromium.html'));
  fs.mkdirSync(path.join(root, 'work2'));
  assert.throws(() => mac.assembleMacApp({ dist, work: path.join(root, 'work2'), daemon, version: '0.55.0', run: fakeRun([]) }), /Electron dist has no LICENSES\.chromium\.html/);
  // The Electron LICENSE guard runs first, so removing it fails ahead of the chromium file.
  fs.rmSync(path.join(dist, 'LICENSE'));
  fs.mkdirSync(path.join(root, 'work3'));
  assert.throws(() => mac.assembleMacApp({ dist, work: path.join(root, 'work3'), daemon, version: '0.55.0', run: fakeRun([]) }), /Electron dist has no LICENSE:/);

  calls.length = 0;
  mac.signMacApp(bundle, { work, run: fakeRun(calls) });
  assert.deepEqual(calls.map(call => call.slice(0, 5)), [
    ['codesign', '--force', '--deep', '--sign', '-'],
    ['codesign', '--verify', '--deep', '--strict', bundle],
  ]);
  const entitlements = plist.parse(fs.readFileSync(path.join(work, 'entitlements.plist')));
  assert.deepEqual(entitlements, plist.parse(fs.readFileSync(path.join(desktop, 'entitlements.plist'))));
});

// --- the updater archive verifier ---

const INFO = (overrides = {}) => plist.serialize({
  CFBundleExecutable: 'Werkschaft', CFBundleIdentifier: 'dev.werkschaft.desktop', CFBundleName: 'Werkschaft',
  CFBundleDisplayName: 'Werkschaft', CFBundleShortVersionString: '0.55.0', CFBundleVersion: '0.55.0',
  NSMicrophoneUsageDescription: 'mic', NSSpeechRecognitionUsageDescription: 'speech', ...overrides,
});
const MANIFEST = (meta = { updatePubkey: 'PUB', evaluation: false }, version = '0.55.0') =>
  JSON.stringify({ name: 'werkschaft-desktop', version, main: 'electron/main.cjs', werkschaft: meta });

function archiveEntries({ info = INFO(), marker = 'app', manifest = MANIFEST(), extra = [], exeMode = 0o755 } = {}) {
  const r = 'Werkschaft.app/Contents/Resources';
  return [
    { name: 'Werkschaft.app/', type: 'dir' },
    { name: 'Werkschaft.app/Contents/', type: 'dir' },
    { name: 'Werkschaft.app/Contents/Info.plist', data: info },
    { name: 'Werkschaft.app/Contents/MacOS/Werkschaft', data: 'exe', mode: exeMode },
    { name: 'Werkschaft.app/Contents/Frameworks/Lib.framework/Versions/Current', type: 'symlink', linkname: 'A' },
    { name: `${r}/bundle-type`, data: marker },
    { name: `${r}/app/package.json`, data: manifest },
    { name: `${r}/app/electron/main.cjs`, data: '' },
    { name: `${r}/daemon/ws-mcp`, data: 'daemon', mode: 0o755 },
    ...extra,
  ];
}

function writeArchive(dir, name, entries) {
  const file = path.join(dir, name);
  fs.writeFileSync(file, zlib.gzipSync(tar(entries)));
  return file;
}

test('verifyMacArchive: accepts one Werkschaft.app with the right plist, marker, manifest and daemon', async (t) => {
  const dir = tmp(t);
  const good = writeArchive(dir, 'good.tar.gz', archiveEntries());
  const result = await verifyMacArchive(good, { version: '0.55.0', pubkey: 'PUB', evaluation: false });
  assert.equal(result.version, '0.55.0');
  assert.equal(result.evaluation, false);
  assert.equal(MAX_ARCHIVE_BYTES, 256 * 1024 * 1024);
  // Header/plist verification above runs on every host; extraction needs POSIX modes.
  await t.test('the updater extracts and validates the same archive', { skip: process.platform === 'win32' && 'requires POSIX execute bits and unprivileged bundle symlinks' }, async () => {
    const out = path.join(dir, 'x');
    fs.mkdirSync(out);
    await extractTarGz(fs.readFileSync(good), out, { topLevel: 'Werkschaft.app' });
    await validateMacApp(path.join(out, 'Werkschaft.app'));
  });
});

test('verifyMacArchive: rejects an extra top-level entry, a wrong executable, an oversized archive, a wrong marker', async (t) => {
  const dir = tmp(t);
  const extra = writeArchive(dir, 'extra.tar.gz', archiveEntries({ extra: [{ name: 'README.txt', data: 'x' }] }));
  await assert.rejects(verifyMacArchive(extra), /only top-level entry must be Werkschaft\.app\/ \(found: Werkschaft\.app, README\.txt\)/);
  const wrongExe = writeArchive(dir, 'exe.tar.gz', archiveEntries({ info: INFO({ CFBundleExecutable: 'Electron' }) }));
  await assert.rejects(verifyMacArchive(wrongExe), /names executable Electron, not Werkschaft/);
  const good = writeArchive(dir, 'good.tar.gz', archiveEntries());
  const size = fs.statSync(good).size;
  await assert.rejects(verifyMacArchive(good, { maxBytes: size - 1 }), /above the \d+-byte updater limit/);
  await verifyMacArchive(good, { maxBytes: size });
  const marker = writeArchive(dir, 'marker.tar.gz', archiveEntries({ marker: 'nsis' }));
  await assert.rejects(verifyMacArchive(marker), /bundle-type is "nsis", not "app"/);
});

test('packMacArchive: the host bsdtar writes no AppleDouble or xattr records and the verifier accepts it',
  { skip: process.platform !== 'darwin' && 'needs macOS bsdtar' }, async (t) => {
    const dir = tmp(t);
    const work = path.join(dir, 'work');
    for (const entry of archiveEntries()) {
      const target = path.join(work, entry.name);
      if (entry.type === 'dir') { fs.mkdirSync(target, { recursive: true }); continue; }
      fs.mkdirSync(path.dirname(target), { recursive: true });
      if (entry.type === 'symlink') fs.symlinkSync(entry.linkname, target);
      else fs.writeFileSync(target, entry.data, { mode: entry.mode ?? 0o644 });
    }
    const exe = path.join(work, 'Werkschaft.app', 'Contents', 'MacOS', 'Werkschaft');
    require('node:child_process').execFileSync('xattr', ['-w', 'com.apple.quarantine', '0081;00000000;test;', exe]);
    const archive = path.join(dir, 'Werkschaft-darwin-arm64.app.tar.gz');
    mac.packMacArchive(path.join(work, 'Werkschaft.app'), archive);
    const result = await verifyMacArchive(archive, { version: '0.55.0', pubkey: 'PUB', evaluation: false });
    assert.ok(result.entries >= 8);
    const listing = require('node:child_process').execFileSync('tar', ['-tvzf', archive], { encoding: 'utf8' });
    assert.doesNotMatch(listing, /\/\._|LIBARCHIVE\.xattr|quarantine/);
    assert.throws(() => mac.packMacArchive(path.join(work, 'Werkschaft.app'), archive), /already exists/);
  });

test('verifyMacArchive: rejects quarantine, missing voice strings, non-executable binaries and mismatched settings', async (t) => {
  const dir = tmp(t);
  const cases = [
    [{ info: INFO({ LSFileQuarantineEnabled: true }) }, {}, /LSFileQuarantineEnabled/],
    [{ info: INFO({ NSSpeechRecognitionUsageDescription: ' ' }) }, {}, /NSSpeechRecognitionUsageDescription/],
    [{ info: INFO({ CFBundleVersion: '0.54.0' }) }, {}, /versions are missing or differ/],
    [{ exeMode: 0o644 }, {}, /no executable Contents\/MacOS\/Werkschaft/],
    [{}, { version: '0.56.0' }, /version 0\.55\.0 is not 0\.56\.0/],
    [{}, { pubkey: 'OTHER' }, /another updater public key/],
    [{}, { evaluation: true }, /evaluation is false, expected true/],
    [{ manifest: MANIFEST({ updatePubkey: 'PUB' }) }, {}, /boolean werkschaft\.evaluation/],
    [{ manifest: MANIFEST(undefined, '0.54.0') }, {}, /differs from Info\.plist/],
    [{ extra: [{ name: 'Werkschaft.app/Contents/._Info.plist', data: 'x' }] }, {}, /AppleDouble/],
  ];
  for (const [index, [entries, expect, error]] of cases.entries()) {
    const file = writeArchive(dir, `case-${index}.tar.gz`, archiveEntries(entries));
    await assert.rejects(verifyMacArchive(file, expect), error, `case ${index}`);
  }
  const noDaemon = archiveEntries().filter(entry => !entry.name.includes('/daemon/'));
  const file = writeArchive(dir, 'no-daemon.tar.gz', noDaemon);
  await assert.rejects(verifyMacArchive(file), /no daemon resources/);
  await verifyMacArchive(file, { requireDaemon: false });
});
