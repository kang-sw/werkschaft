'use strict';
// macOS arm64 packaging: Werkschaft.app assembled by hand from Electron's
// prebuilt Electron.app (no electron-builder), following Electron's
// "rebranding with prebuilt binaries" recipe: rename the main executable and
// the helper apps, rewrite their Info.plists, place the app sources under
// Contents/Resources/app (a plain directory, no asar), add the daemon
// resources and the bundle-type marker, ad-hoc codesign, and pack the
// updater archive with one top-level Werkschaft.app/.
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const plist = require('./plist.cjs');
const app = require('./package-app.cjs');

const IDENTITY = Object.freeze({
  bundleId: 'dev.werkschaft.desktop',
  name: 'Werkschaft',
  bundle: 'Werkschaft.app',
  executable: 'Werkschaft',
  icon: 'Werkschaft.icns',
});
const ELECTRON_BUNDLE = 'Electron.app';
const ELECTRON_EXECUTABLE = 'Electron';
// Electron Helper.app, Electron Helper (GPU).app, (Renderer), (Plugin), ...
const HELPER = /^Electron Helper( \([^)]+\))?\.app$/;
// Keys the packaged plist must not carry: no quarantine opt-in (Tauri's
// bundle had none) and no asar integrity table (the app is not an asar).
const DROPPED_KEYS = ['LSFileQuarantineEnabled', 'ElectronAsarIntegrity'];

// The main Info.plist: Electron's, rebranded, plus every key of
// desktop/Info.plist (the microphone and speech usage strings).
function macInfoPlist(base, { version, extra = {} }) {
  const result = { ...base, ...extra };
  for (const key of DROPPED_KEYS) delete result[key];
  Object.assign(result, {
    CFBundleIdentifier: IDENTITY.bundleId,
    CFBundleExecutable: IDENTITY.executable,
    CFBundleName: IDENTITY.name,
    CFBundleDisplayName: IDENTITY.name,
    CFBundleIconFile: IDENTITY.icon,
    // Tauri wrote the full app version to both keys.
    CFBundleShortVersionString: version,
    CFBundleVersion: version,
  });
  return result;
}

// `suffix` is '' or ' (GPU)' etc. as in the helper's bundle name.
function helperNames(suffix) {
  const name = `${IDENTITY.name} Helper${suffix}`;
  const tag = suffix.replace(/[ ()]/g, '');
  return { name, bundle: `${name}.app`, id: `${IDENTITY.bundleId}.helper${tag ? `.${tag}` : ''}` };
}

function helperInfoPlist(base, suffix, { version }) {
  const names = helperNames(suffix);
  const result = { ...base };
  for (const key of DROPPED_KEYS) delete result[key];
  return Object.assign(result, {
    CFBundleIdentifier: names.id,
    CFBundleExecutable: names.name,
    CFBundleName: names.name,
    CFBundleDisplayName: names.name,
    CFBundleShortVersionString: version,
    CFBundleVersion: version,
  });
}

// Ad-hoc signing keeps desktop/entitlements.plist as is. A real identity
// signs with the hardened runtime, which V8's JIT needs allow-jit under.
function macEntitlements(base, { hardened = false } = {}) {
  return hardened ? { ...base, 'com.apple.security.cs.allow-jit': true } : { ...base };
}

function codesignArgs({ identity = '-', entitlements, target }) {
  const args = ['--force', '--deep', '--sign', identity, '--entitlements', entitlements];
  if (identity !== '-') args.push('--options', 'runtime', '--timestamp');
  args.push(target);
  return args;
}

// bsdtar without AppleDouble, xattr (quarantine) or ACL records.
function tarArgs(archive, parent) {
  return ['--no-xattrs', '--no-mac-metadata', '--no-acls', '-czf', archive, '-C', parent, IDENTITY.bundle];
}

const ICONSET = [[16, 1], [16, 2], [32, 1], [32, 2], [128, 1], [128, 2], [256, 1], [256, 2], [512, 1]];

function makeIcns(png, out, work, run = execFileSync) {
  const set = path.join(work, 'Werkschaft.iconset');
  fs.mkdirSync(set);
  for (const [size, scale] of ICONSET) {
    const px = String(size * scale);
    const name = `icon_${size}x${size}${scale === 2 ? '@2x' : ''}.png`;
    run('sips', ['-z', px, px, png, '--out', path.join(set, name)], { stdio: 'ignore' });
  }
  run('iconutil', ['-c', 'icns', set, '-o', out], { stdio: 'inherit' });
  fs.rmSync(set, { recursive: true, force: true });
}

function readPlist(file) {
  return plist.parse(fs.readFileSync(file));
}

function writePlist(file, value) {
  fs.writeFileSync(file, plist.serialize(value));
}

function renameHelpers(frameworks, version) {
  const helpers = fs.readdirSync(frameworks).filter(name => HELPER.test(name));
  if (!helpers.includes('Electron Helper.app')) throw new Error('Electron.app has no Electron Helper.app');
  for (const bundle of helpers) {
    const suffix = HELPER.exec(bundle)[1] || '';
    const names = helperNames(suffix);
    const from = path.join(frameworks, bundle), to = path.join(frameworks, names.bundle);
    fs.renameSync(from, to);
    const macos = path.join(to, 'Contents', 'MacOS');
    fs.renameSync(path.join(macos, `Electron Helper${suffix}`), path.join(macos, names.name));
    const info = path.join(to, 'Contents', 'Info.plist');
    writePlist(info, helperInfoPlist(readPlist(info), suffix, { version }));
  }
  return helpers.length;
}

// Builds `<work>/Werkschaft.app` from the Electron dist. Returns its path.
function assembleMacApp({ dist, work, daemon, version, pubkey, evaluation, speechAddon, run = execFileSync,
  root = app.desktop, repoRoot = app.repoRoot }) {
  const source = path.join(dist, ELECTRON_BUNDLE);
  if (!fs.existsSync(path.join(source, 'Contents', 'Info.plist'))) throw new Error(`No Electron.app in ${dist}`);
  const target = path.join(work, IDENTITY.bundle);
  if (fs.existsSync(target)) throw new Error(`Remove the previous app first: ${target}`);
  run('ditto', ['--norsrc', '--noextattr', '--noacl', source, target], { stdio: 'inherit' });
  const contents = path.join(target, 'Contents');
  const resources = path.join(contents, 'Resources');
  fs.renameSync(path.join(contents, 'MacOS', ELECTRON_EXECUTABLE), path.join(contents, 'MacOS', IDENTITY.executable));
  renameHelpers(path.join(contents, 'Frameworks'), version);
  const info = path.join(contents, 'Info.plist');
  const base = readPlist(info);
  writePlist(info, macInfoPlist(base, { version, extra: readPlist(path.join(root, 'Info.plist')) }));
  fs.rmSync(path.join(resources, 'default_app.asar'), { force: true });
  if (typeof base.CFBundleIconFile === 'string' && base.CFBundleIconFile !== IDENTITY.icon) {
    fs.rmSync(path.join(resources, path.basename(base.CFBundleIconFile)), { force: true });
  }
  makeIcns(path.join(root, 'icons', 'icon.png'), path.join(resources, IDENTITY.icon), work, run);
  app.stageApp(path.join(resources, 'app'), { version, pubkey, evaluation }, root);
  require('./daemon-stage.cjs').copyPackage(daemon, path.join(resources, 'daemon'), 'bundled', 'darwin');
  app.openDirectories(path.join(resources, 'daemon'));
  app.stageSpeechAddon(resources, speechAddon);
  app.stageNotices(resources, { repoRoot });
  // The whole-dist copy keeps these on Windows/Linux; only Electron.app lacks them.
  for (const name of ['LICENSE', 'LICENSES.chromium.html']) {
    const license = path.join(dist, name);
    if (!fs.existsSync(license)) throw new Error(`Electron dist has no ${name}: ${license}`);
    fs.copyFileSync(license, path.join(resources, name === 'LICENSE' ? 'LICENSE.electron' : name));
  }
  app.writeBundleType(resources, app.BUNDLE_TYPES.app);
  return target;
}

function signMacApp(target, { identity = '-', work, run = execFileSync, root = app.desktop }) {
  const entitlements = path.join(work, 'entitlements.plist');
  writePlist(entitlements, macEntitlements(readPlist(path.join(root, 'entitlements.plist')), { hardened: identity !== '-' }));
  run('codesign', codesignArgs({ identity, entitlements, target }), { stdio: 'inherit' });
  run('codesign', ['--verify', '--deep', '--strict', target], { stdio: 'inherit' });
}

function packMacArchive(target, archive, run = execFileSync) {
  if (fs.existsSync(archive)) throw new Error(`Archive already exists: ${archive}`);
  run('tar', tarArgs(archive, path.dirname(target)), { stdio: 'inherit', env: { ...process.env, COPYFILE_DISABLE: '1' } });
  return archive;
}

const HDIUTIL_VERIFY_ATTEMPTS = 5;
const HDIUTIL_VERIFY_DELAY_MS = 500;

function sleepSync(ms) {
  if (ms > 0) Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms);
}

function isTransientHdiutilVerifyError(error) {
  if (!error) return false;
  if (error.code === 'EAGAIN') return true;
  const text = [error.stderr, error.stdout, error.message]
    .filter(Boolean)
    .map(part => (Buffer.isBuffer(part) ? part.toString('utf8') : String(part)))
    .join('\n');
  return /Resource temporarily unavailable|\bEAGAIN\b/i.test(text);
}

// macOS runners intermittently return EAGAIN ("Resource temporarily unavailable")
// when `hdiutil verify` runs immediately after `hdiutil create`. Pipe stderr so
// the error text is inspectable, retry boundedly on EAGAIN, and fail fast otherwise.
function verifyDmg(file, {
  run = execFileSync,
  attempts = HDIUTIL_VERIFY_ATTEMPTS,
  delayMs = HDIUTIL_VERIFY_DELAY_MS,
  sleep = sleepSync,
} = {}) {
  const maxAttempts = Math.max(1, attempts);
  for (let attempt = 1; attempt <= maxAttempts; attempt += 1) {
    try {
      const out = run('hdiutil', ['verify', file], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
      if (out && out.length) process.stdout.write(out);
      return;
    } catch (error) {
      if (attempt < maxAttempts && isTransientHdiutilVerifyError(error)) {
        sleep(delayMs * attempt);
        continue;
      }
      throw error;
    }
  }
}

function withMountedDmg(file, visit, run = execFileSync, verifyOptions = {}) {
  verifyDmg(file, { ...verifyOptions, run });
  const mounted = plist.parse(run('hdiutil', ['attach', '-readonly', '-nobrowse', '-plist', file], { encoding: 'utf8' }));
  const volumes = (mounted['system-entities'] || []).filter(item => item['mount-point']);
  if (volumes.length !== 1) throw new Error('DMG must mount exactly one volume');
  const volume = volumes[0]['mount-point'];
  try { return visit(path.join(volume, IDENTITY.bundle), volume); }
  finally { run('hdiutil', ['detach', volume], { stdio: 'inherit' }); }
}

function packMacDmg(target, output, { work, verify, run = execFileSync }) {
  if (fs.existsSync(output)) throw new Error(`Archive already exists: ${output}`);
  const source = path.join(work, 'dmg-source');
  fs.mkdirSync(source);
  try {
    run('ditto', ['--norsrc', '--noextattr', '--noacl', target, path.join(source, IDENTITY.bundle)], { stdio: 'inherit' });
    fs.symlinkSync('/Applications', path.join(source, 'Applications'));
    run('hdiutil', ['create', '-volname', IDENTITY.name, '-srcfolder', source, '-format', 'UDZO', output], { stdio: 'inherit' });
    withMountedDmg(output, (bundle, volume) => {
      if (JSON.stringify(fs.readdirSync(volume).filter(name => !name.startsWith('.')).sort()) !==
          JSON.stringify(['Applications', IDENTITY.bundle])) throw new Error('Unexpected DMG contents');
      if (fs.readlinkSync(path.join(volume, 'Applications')) !== '/Applications') throw new Error('DMG Applications link differs');
      run('codesign', ['--verify', '--deep', '--strict', bundle], { stdio: 'inherit' });
      verify(bundle);
    }, run);
  } finally { fs.rmSync(source, { recursive: true, force: true }); }
  return output;
}

module.exports = {
  IDENTITY, HELPER, DROPPED_KEYS, HDIUTIL_VERIFY_ATTEMPTS, HDIUTIL_VERIFY_DELAY_MS,
  macInfoPlist, helperNames, helperInfoPlist, macEntitlements, codesignArgs, tarArgs,
  makeIcns, renameHelpers, assembleMacApp, signMacApp, packMacArchive,
  isTransientHdiutilVerifyError, verifyDmg, withMountedDmg, packMacDmg,
};
