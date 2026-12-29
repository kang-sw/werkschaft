'use strict';
// Werkschaft Electron packages and signed release bundles.
//
//   node scripts/package.cjs [--electron-dist DIR] [--speech-addon FILE] [--bundles nsis,msi,portable]
//     Local package for this host under target/electron-<platform>-<arch>/.
//   node scripts/package.cjs --release [--electron-dist DIR] [--speech-addon FILE]
//     Signed updater assets plus platform.json in WERKSCHAFT_RELEASE_OUTPUT,
//     the layout scripts/release.cjs combines (see RELEASE.md).
//   node scripts/package.cjs --release --signpath-stage prepare|package|finish
//     Stable Windows releases pause for external inner and outer signing in
//     WERKSCHAFT_SIGNPATH_DIR; only prepare takes --speech-addon, only finish
//     receives the private updater key. The workflow verifies Authenticode.
//
// The updater contract is the Tauri one, kept permanently so 0.54.x installs
// update into this shell: feed werkschaft-tauri-update.json, platform keys
// darwin-aarch64 / windows-x86_64-nsis / windows-x86_64-msi, the asset names
// in release.cjs PLATFORMS, and Minisign signatures from
// TAURI_SIGNING_PRIVATE_KEY (+ TAURI_SIGNING_PRIVATE_KEY_PASSWORD).
const fs = require('node:fs');
const path = require('node:path');
const { parseArgs } = require('node:util');
const { execFileSync } = require('node:child_process');
const { copyPackage } = require('./daemon-stage.cjs');
const { PLATFORMS, payloadNames, releaseVersion, writePlatformManifest } = require('./release.cjs');
const { publicKey } = require('./release-signature.cjs');
const app = require('./package-app.cjs');
const plist = require('./plist.cjs');
const minisign = require('./minisign.cjs');

const desktop = app.desktop;
const repo = path.resolve(desktop, '../..');
const { checkArchitecture } = app;

function checkBinary(binary, platform) {
  const bytes = checkArchitecture(binary, platform);
  const python = process.env.PYTHON || (process.platform === 'win32' ? 'python' : 'python3');
  const inventory = execFileSync(python, [path.join(repo, 'agents-plugin-tool/scripts/generate-package-assets.py'), '--inventory']);
  if (!bytes.includes(inventory)) throw new Error('Daemon lacks this checkout’s embedded package inventory');
}

function resourceMap(root) {
  const map = {};
  function walk(dir, rel = '') {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const name = path.join(rel, entry.name), source = path.join(root, name);
      if (entry.isDirectory()) walk(source, name);
      else if (entry.isFile()) map[source] = `daemon/${name.split(path.sep).join('/')}`;
      else throw new Error(`Unexpected daemon package entry: ${source}`);
    }
  }
  walk(root);
  return map;
}

function comparePackage(source, target, platform) {
  const expected = resourceMap(source), actual = resourceMap(target);
  const sourceNames = Object.values(expected).sort(), targetNames = Object.values(actual).sort();
  if (JSON.stringify(sourceNames) !== JSON.stringify(targetNames)) throw new Error('Packaged daemon file list differs from input');
  for (const [file, name] of Object.entries(expected)) {
    const destination = path.join(target, ...name.slice('daemon/'.length).split('/'));
    if (!fs.readFileSync(file).equals(fs.readFileSync(destination))) throw new Error(`Packaged daemon differs: ${name}`);
  }
  require('./daemon-selection.cjs').validateDaemonRoot(target, 'bundled', platform);
}

function stageDaemonPackage({ input = process.env.WERKSCHAFT_DAEMON_INPUT, platform = process.platform, arch = process.arch } = {}) {
  if (!['darwin', 'win32', 'linux'].includes(platform)) throw new Error('Packaging requires macOS, Windows or Linux');
  if (!input || !path.isAbsolute(input)) throw new Error('WERKSCHAFT_DAEMON_INPUT must name an absolute assembled package');
  if ((platform === 'darwin' && arch !== 'arm64') || (platform !== 'darwin' && arch !== 'x64'))
    throw new Error('Packaging requires darwin-arm64, win32-x64 or linux-x64');
  // The runner's TEMP and checkout can be on different Windows drives.
  const target = path.join(desktop, 'target');
  fs.mkdirSync(target, { recursive: true });
  const stage = fs.mkdtempSync(path.join(target, 'p-'));
  try {
    const daemon = path.join(stage, 'daemon');
    const selected = copyPackage(input, daemon, 'bundled', platform);
    checkBinary(selected.binary, platform);
    return { stage, selected, platform };
  } catch (error) {
    fs.rmSync(stage, { recursive: true, force: true });
    throw error;
  }
}

function readMacPlist(filePath) {
  return plist.parse(fs.readFileSync(filePath));
}

function verifyMacVoicePlist(info) {
  if (!info || typeof info.NSMicrophoneUsageDescription !== 'string' || !info.NSMicrophoneUsageDescription.trim()) {
    throw new Error('macOS bundle Info.plist is missing a non-empty NSMicrophoneUsageDescription');
  }
  if (typeof info.NSSpeechRecognitionUsageDescription !== 'string' || !info.NSSpeechRecognitionUsageDescription.trim()) {
    throw new Error('macOS bundle Info.plist is missing a non-empty NSSpeechRecognitionUsageDescription');
  }
}

function verifyMacVoiceEntitlements(entitlements) {
  if (!entitlements || entitlements['com.apple.security.device.audio-input'] !== true) {
    throw new Error('macOS entitlements must enable com.apple.security.device.audio-input');
  }
}

// The assembled (or extracted) Werkschaft.app against the release.
function verifyMacBundle(bundle, daemon, version) {
  const contents = path.join(bundle, 'Contents');
  const info = readMacPlist(path.join(contents, 'Info.plist'));
  if (info.CFBundleExecutable !== 'Werkschaft' || info.CFBundleIdentifier !== 'dev.werkschaft.desktop' ||
      info.CFBundleShortVersionString !== version || info.CFBundleVersion !== version) {
    throw new Error('macOS bundle Info.plist identity differs from the release');
  }
  if ('LSFileQuarantineEnabled' in info) throw new Error('macOS bundle Info.plist must not set LSFileQuarantineEnabled');
  verifyMacVoicePlist(info);
  verifyMacVoiceEntitlements(readMacPlist(path.join(desktop, 'entitlements.plist')));
  const binary = path.join(contents, 'MacOS', 'Werkschaft');
  fs.accessSync(binary, fs.constants.X_OK);
  checkArchitecture(binary, 'darwin');
  const marker = fs.readFileSync(path.join(contents, 'Resources', app.BUNDLE_TYPE_FILE), 'utf8');
  if (marker !== app.BUNDLE_TYPES.app) throw new Error(`macOS bundle-type is ${JSON.stringify(marker)}`);
  comparePackage(daemon, path.join(contents, 'Resources', 'daemon'), 'darwin');
}

function verifyWinTree(tree, daemon, version) {
  checkArchitecture(path.join(tree, 'werkschaft-desktop.exe'), 'win32');
  const { verify } = require('./windows-version-info.cjs');
  verify(fs.readFileSync(path.join(tree, 'werkschaft-desktop.exe')), version, 'desktop');
  verify(fs.readFileSync(path.join(tree, 'resources', 'daemon', 'ws-mcp.exe')), version, 'daemon');
  const addon = path.join(tree, 'resources', 'native', app.SPEECH_ADDON_FILE);
  if (fs.existsSync(addon)) {
    checkArchitecture(addon, 'win32');
    verify(fs.readFileSync(addon), version, 'speech');
  }
  const manifest = JSON.parse(fs.readFileSync(path.join(tree, 'resources', 'app', 'package.json'), 'utf8'));
  if (manifest.version !== version) throw new Error(`Windows app version ${manifest.version} is not ${version}`);
  comparePackage(daemon, path.join(tree, 'resources', 'daemon'), 'win32');
}

// --- per-platform builds ------------------------------------------------

// options: { dist, work, daemon, version, pubkey, evaluation, speechAddon, identity }
async function buildMac(options, { archive, dmg, run = execFileSync } = {}) {
  const mac = require('./package-mac.cjs');
  const bundle = mac.assembleMacApp({ ...options, run });
  verifyMacBundle(bundle, options.daemon, options.version);
  mac.signMacApp(bundle, { identity: options.identity || '-', work: options.work, run });
  if (dmg) mac.packMacDmg(bundle, dmg, { work: options.work, run,
    verify: mounted => verifyMacBundle(mounted, options.daemon, options.version) });
  if (!archive) return { bundle, dmg };
  mac.packMacArchive(bundle, archive, run);
  const { verifyMacArchive } = require('./verify-mac-archive.cjs');
  await verifyMacArchive(archive, { version: options.version, pubkey: options.pubkey, evaluation: options.evaluation });
  // Round-trip through the updater's own extractor and checks.
  const extracted = path.join(options.work, 'mac-updater');
  fs.mkdirSync(extracted);
  await require('../electron/tar-reader.cjs').extractTarGz(fs.readFileSync(archive), extracted, { topLevel: mac.IDENTITY.bundle });
  const unpacked = path.join(extracted, mac.IDENTITY.bundle);
  await require('../electron/update-install.cjs').validateMacApp(unpacked);
  verifyMacBundle(unpacked, options.daemon, options.version);
  run('codesign', ['--verify', '--deep', '--strict', unpacked], { stdio: 'inherit' });
  return { bundle, archive, dmg };
}

// installers: { nsis?: <setup.exe path>, msi?: <.msi path> }
async function buildWin(options, installers = {}, { run = execFileSync, env = process.env } = {}) {
  const win = require('./package-win.cjs');
  const tree = win.assembleWinApp(options);
  return packageWinTree(tree, options, installers, { run, env });
}

// Both ordinary builds and the external-signing continuation consume this tree.
async function packageWinTree(tree, options, installers = {}, { run = execFileSync, env = process.env, signedUninstaller } = {}) {
  const win = require('./package-win.cjs');
  verifyWinTree(tree, options.daemon, options.version);
  const common = { source: tree, work: options.work, version: options.version, env, run, root: options.root };
  if (installers.nsis) win.buildNsis({ ...common, outFile: installers.nsis, signedUninstaller });
  if (installers.msi) win.buildMsi({ ...common, outFile: installers.msi });
  if (installers.portable) await win.buildPortable({ ...common, outFile: installers.portable });
  return { tree, ...installers };
}

function buildLinux(options, output) {
  const linux = require('./package-linux.cjs');
  const tree = linux.assembleLinuxApp(options);
  linux.verifyLinuxTree(tree, options.daemon, options.version);
  const image = linux.buildAppImage(tree, output);
  return { tree, image };
}

function devVersion(metadata) {
  try { return releaseVersion(metadata.version).version; } catch {
    return JSON.parse(fs.readFileSync(path.join(desktop, 'package.json'), 'utf8')).version;
  }
}

function parseCli(argv) {
  const { values, positionals } = parseArgs({ args: argv, allowPositionals: true, options: {
    release: { type: 'boolean', default: false },
    'signpath-stage': { type: 'string' },
    'electron-dist': { type: 'string' },
    'speech-addon': { type: 'string' },
    bundles: { type: 'string' },
  } });
  if (positionals.length) throw new Error(`Unexpected argument: ${positionals[0]}`);
  const bundles = values.bundles === undefined ? null : values.bundles.split(',').map(name => name.trim()).filter(Boolean);
  if (bundles && bundles.some(name => !['nsis', 'msi', 'portable'].includes(name))) throw new Error('--bundles takes nsis, msi and/or portable');
  if (values.release && bundles) throw new Error('--release always builds all platform formats');
  const speechAddon = values['speech-addon'] ? path.resolve(values['speech-addon']) : undefined;
  const options = { release: values.release, electronDist: values['electron-dist'], speechAddon, bundles: bundles || [] };
  if (values['signpath-stage'] !== undefined) {
    options.signpathStage = values['signpath-stage'];
    require('./package-win-signing.cjs').validateStageOptions(options);
  }
  return options;
}

// A local package, unsigned for updates (empty updatePubkey disables them).
async function build(options = {}) {
  const { stage, selected, platform } = stageDaemonPackage(options);
  try {
    const arch = platform === 'darwin' ? 'arm64' : 'x64';
    const output = path.join(desktop, 'target', `electron-${platform}-${arch}`);
    if (fs.existsSync(output)) throw new Error(`Remove the previous package before rebuilding: ${output}`);
    const { dist } = app.electronDist({ explicit: options.electronDist });
    fs.mkdirSync(output);
    const common = { dist, work: output, daemon: selected.root, version: devVersion(selected.metadata), pubkey: '',
      evaluation: process.env.WERKSCHAFT_EVALUATION === '1', speechAddon: options.speechAddon };
    if (platform === 'darwin') {
      const result = await buildMac({ ...common, identity: process.env.WERKSCHAFT_MAC_SIGN_IDENTITY },
        { archive: path.join(output, PLATFORMS.darwin.assets['darwin-aarch64']),
          dmg: path.join(output, PLATFORMS.darwin.downloads[0]) });
      console.log(`Packaged app: ${result.bundle}\nUpdater archive: ${result.archive}`);
    } else if (platform === 'linux') {
      const result = buildLinux(common, path.join(output, PLATFORMS.linux.assets['linux-x86_64-appimage']));
      console.log(`AppImage: ${result.image}`);
    } else {
      const names = PLATFORMS.win32.assets;
      const installers = {};
      for (const kind of options.bundles || []) installers[kind] = path.join(output, names[`windows-x86_64-${kind}`]);
      const result = await buildWin(common, installers);
      console.log(`Windows app: ${result.tree}${Object.values(installers).map(file => `\nInstaller: ${file}`).join('')}`);
    }
  } finally { fs.rmSync(stage, { recursive: true, force: true, maxRetries: 5 }); }
}

// The signing inputs, checked before anything is built.
function releaseKeys(env = process.env) {
  const pubkey = (env.WERKSCHAFT_UPDATER_PUBLIC_KEY || '').trim();
  if (!pubkey) throw new Error('WERKSCHAFT_UPDATER_PUBLIC_KEY is required for a signed release');
  const key = publicKey(pubkey);
  if (!env.TAURI_SIGNING_PRIVATE_KEY?.trim()) throw new Error('TAURI_SIGNING_PRIVATE_KEY is required for a signed release');
  const secret = minisign.secretKey(env.TAURI_SIGNING_PRIVATE_KEY, env.TAURI_SIGNING_PRIVATE_KEY_PASSWORD ?? '');
  minisign.assertKeyPair(secret, key);
  return { pubkey, key, secret };
}

async function signRelease(output, platform, version, keys) {
  for (const name of payloadNames(platform)) {
    await minisign.signFile(path.join(output, name), keys.secret, { version });
  }
  await writePlatformManifest(output, platform, version, keys.key);
}

async function buildRelease(options = {}) {
  if (options.signpathStage !== undefined) return require('./package-win-signing.cjs').buildSignpathStage(options);
  const env = process.env;
  const keys = releaseKeys(env);
  const evaluation = env.WERKSCHAFT_EVALUATION === '1';
  const output = env.WERKSCHAFT_RELEASE_OUTPUT;
  if (!output || !path.isAbsolute(output)) throw new Error('WERKSCHAFT_RELEASE_OUTPUT must name an absolute fresh directory');
  const { dist } = app.electronDist({ explicit: options.electronDist });
  const { stage, selected, platform } = stageDaemonPackage();
  try {
    if (selected.contract.plugin !== 'wsflow') throw new Error('Release packaging requires an assembled wsflow package');
    const version = releaseVersion(selected.metadata.version).version;
    if (env.WERKSCHAFT_EXPECTED_VERSION && version !== env.WERKSCHAFT_EXPECTED_VERSION) {
      throw new Error(`Daemon metadata version ${version} differs from expected version ${env.WERKSCHAFT_EXPECTED_VERSION}`);
    }
    fs.mkdirSync(output);
    try {
      const common = { dist, work: stage, daemon: selected.root, version, pubkey: keys.pubkey, evaluation,
        speechAddon: options.speechAddon };
      const names = PLATFORMS[platform].assets;
      if (platform === 'darwin') {
        await buildMac({ ...common, identity: env.WERKSCHAFT_MAC_SIGN_IDENTITY }, { archive: path.join(output, names['darwin-aarch64']),
          dmg: path.join(output, PLATFORMS.darwin.downloads[0]) });
      } else if (platform === 'linux') {
        buildLinux(common, path.join(output, names['linux-x86_64-appimage']));
      } else {
        await buildWin(common, { nsis: path.join(output, names['windows-x86_64-nsis']),
          msi: path.join(output, names['windows-x86_64-msi']), portable: path.join(output, names['windows-x86_64-portable']) });
      }
      await signRelease(output, platform, version, keys);
    } catch (error) {
      fs.rmSync(output, { recursive: true, force: true });
      throw error;
    }
    console.log(`Verified signed ${platform} assets for ${version}${evaluation ? ' (evaluation)' : ''}: ${output}`);
  } finally { fs.rmSync(stage, { recursive: true, force: true, maxRetries: 5 }); }
}

if (require.main === module) {
  Promise.resolve().then(() => {
    const options = parseCli(process.argv.slice(2));
    return options.release ? buildRelease(options) : build(options);
  }).catch(error => { console.error(error.message); process.exitCode = 1; });
}
module.exports = {
  build,
  buildRelease,
  buildMac,
  buildWin,
  packageWinTree,
  buildLinux,
  parseCli,
  releaseKeys,
  signRelease,
  stageDaemonPackage,
  checkBinary,
  checkArchitecture,
  resourceMap,
  comparePackage,
  readMacPlist,
  verifyMacVoicePlist,
  verifyMacVoiceEntitlements,
  verifyMacBundle,
  verifyWinTree,
};
