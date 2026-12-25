'use strict';
// Platform-neutral pieces of the Electron packaging: which desktop sources
// ship as the app, the packaged package.json (version and the build-time
// updater settings electron/main.cjs packageUpdater() reads), the bundle-type
// marker electron/update-install.cjs detectBundleType() reads, and where the
// Electron runtime comes from.
const fs = require('node:fs');
const path = require('node:path');
const { shellRevision, validShellRevision } = require('./shell-revision.cjs');

const desktop = path.resolve(__dirname, '..');
const repoRoot = path.resolve(desktop, '..', '..');

// Single source for Windows VERSIONINFO and the NSIS installer (passed as /DLEGAL_COPYRIGHT).
// Two literal copies are pinned equal to this string: Info.plist (package-mac.test.cjs)
// and the About panel copy in electron/about.cjs:7 (about.test.cjs).
const LEGAL_COPYRIGHT = "Copyright (c) 2026 Seungwoo Kang (GitHub: kang-sw). Licensed under the Apache License, Version 2.0.";
// License files staged beside every packaged app (<resources>/ on every OS).
const NOTICE_FILES = ['LICENSE', 'THIRD_PARTY_NOTICES.md'];

// Whole directories that ship as-is; the require closure of electron/ adds
// the scripts it loads (release-signature, daemon-stage, daemon-selection).
const APP_DIRS = ['electron', 'ui', 'icons'];

// Bundle markers shared with detectBundleType and format-specific updaters.
const BUNDLE_TYPES = Object.freeze({ app: 'app', nsis: 'nsis', msi: 'msi', portable: 'portable', appimage: 'appimage' });
const BUNDLE_TYPE_FILE = 'bundle-type';
const SPEECH_ADDON_FILE = 'werkschaft-speech.node';

function walkFiles(root, rel = '') {
  const out = [];
  for (const entry of fs.readdirSync(path.join(root, rel), { withFileTypes: true })) {
    if (entry.name === '.DS_Store') continue;
    const name = rel ? `${rel}/${entry.name}` : entry.name;
    if (entry.isDirectory()) out.push(...walkFiles(root, name));
    else if (entry.isFile()) out.push(name);
    else throw new Error(`App sources may hold only files and directories: ${name}`);
  }
  return out;
}

const REQUIRE = /require\(\s*(['"])(\.{1,2}\/[^'"]+)\1\s*\)/g;

// Relative require() targets of `files` (posix paths under `root`), followed
// transitively. A target outside `root` or missing is an error.
function requireClosure(root, files) {
  const seen = new Set(files);
  const queue = [...files];
  while (queue.length) {
    const file = queue.shift();
    if (!/\.c?js$/.test(file)) continue;
    const source = fs.readFileSync(path.join(root, file), 'utf8');
    for (const match of source.matchAll(REQUIRE)) {
      let target = path.posix.normalize(path.posix.join(path.posix.dirname(file), match[2]));
      if (!/\.(c?js|json)$/.test(target)) {
        const found = ['.cjs', '.js', '.json'].find(ext => fs.existsSync(path.join(root, target + ext)));
        if (found) target += found;
      }
      if (target.startsWith('../') || path.posix.isAbsolute(target)) throw new Error(`${file} requires outside the app: ${match[2]}`);
      if (!fs.existsSync(path.join(root, target))) throw new Error(`${file} requires a missing file: ${match[2]}`);
      if (!seen.has(target)) { seen.add(target); queue.push(target); }
    }
  }
  return [...seen].sort();
}

// Every file of the packaged app (posix paths relative to the desktop
// directory), excluding package.json, which packagedManifest() writes.
function appSourceFiles(root = desktop) {
  const base = APP_DIRS.flatMap(dir => walkFiles(root, dir));
  return requireClosure(root, base).filter(name => name !== 'package.json');
}

function releaseVersionOk(version) {
  return typeof version === 'string' && /^\d+\.\d+\.\d+(?:-canary\.\d+)?$/.test(version);
}

// The package.json the packaged app reads: app.getVersion() takes `version`;
// packageUpdater() takes werkschaft.updatePubkey and werkschaft.evaluation.
function packagedManifest(source, { version, pubkey = '', evaluation = false, shellRevision: revision = shellRevision() }) {
  if (!releaseVersionOk(version) && version !== source.version) throw new Error(`Invalid app version: ${version}`);
  if (typeof pubkey !== 'string') throw new Error('updatePubkey must be a string');
  if (!validShellRevision(revision)) throw new Error('Invalid shellRevision');
  return {
    name: source.name,
    productName: source.productName,
    version,
    private: true,
    main: source.main,
    werkschaft: { updatePubkey: pubkey, evaluation: evaluation === true, shellRevision: revision },
  };
}

function copyFile(from, to) {
  fs.mkdirSync(path.dirname(to), { recursive: true });
  fs.copyFileSync(from, to);
  fs.chmodSync(to, fs.statSync(from).mode & 0o777);
}

// Writes the app directory (`<resources>/app`): sources plus package.json.
function stageApp(destination, options, root = desktop) {
  if (fs.existsSync(destination)) throw new Error(`App destination already exists: ${destination}`);
  const source = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'));
  const files = appSourceFiles(root);
  for (const name of files) copyFile(path.join(root, ...name.split('/')), path.join(destination, ...name.split('/')));
  const manifest = packagedManifest(source, { shellRevision: shellRevision(root), ...options });
  fs.writeFileSync(path.join(destination, 'package.json'), JSON.stringify(manifest, null, 2) + '\n');
  return { files: [...files, 'package.json'].sort(), manifest };
}

function writeBundleType(resources, type) {
  if (!Object.values(BUNDLE_TYPES).includes(type)) throw new Error(`Unknown bundle type: ${type}`);
  fs.mkdirSync(resources, { recursive: true });
  fs.writeFileSync(path.join(resources, BUNDLE_TYPE_FILE), type);
}

// Copies the optional native speech addon to `<resources>/native/`
// (electron/speech-loader.cjs candidates()). Absent -> the shell runs without it.
function stageSpeechAddon(resources, addon) {
  if (!addon) return null;
  if (!path.isAbsolute(addon) || !fs.statSync(addon).isFile()) throw new Error(`Speech addon must be an absolute file: ${addon}`);
  const target = path.join(resources, 'native', SPEECH_ADDON_FILE);
  copyFile(addon, target);
  return target;
}

// Copies the repository LICENSE and THIRD_PARTY_NOTICES.md to `<resources>/`
// (the Electron process.resourcesPath). A missing source is a packaging error.
function stageNotices(resources, { repoRoot: root = repoRoot } = {}) {
  for (const name of NOTICE_FILES) {
    const source = path.join(root, name);
    if (!fs.existsSync(source) || !fs.statSync(source).isFile()) throw new Error(`Missing notice file: ${source}`);
    copyFile(source, path.join(resources, name));
  }
  return NOTICE_FILES.map(name => path.join(resources, name));
}

// Native release architectures: arm64 Mach-O, x64 PE32+, x64 ELF64.
function checkArchitecture(binary, platform) {
  const bytes = fs.readFileSync(binary);
  if (platform === 'darwin') {
    // 64-bit little-endian Mach-O, arm64 (the supported macOS package).
    if (bytes.length < 8 || bytes.readUInt32LE(0) !== 0xfeedfacf || bytes.readUInt32LE(4) !== 0x0100000c)
      throw new Error(`Expected a darwin-arm64 Mach-O binary: ${binary}`);
  } else if (platform === 'linux') {
    if (bytes.length < 64 || bytes.toString('hex', 0, 4) !== '7f454c46' ||
        bytes[4] !== 2 || bytes[5] !== 1 || bytes.readUInt16LE(18) !== 62)
      throw new Error(`Expected a linux-x64 ELF64 binary: ${binary}`);
  } else if (platform === 'win32') {
    const offset = bytes.length >= 64 ? bytes.readUInt32LE(0x3c) : bytes.length;
    if (bytes.length < offset + 26 || bytes.toString('ascii', 0, 2) !== 'MZ' ||
        bytes.readUInt32LE(offset) !== 0x4550 || bytes.readUInt16LE(offset + 4) !== 0x8664 || bytes.readUInt16LE(offset + 24) !== 0x20b)
      throw new Error(`Expected a win32-x64 PE binary: ${binary}`);
  }
  if (!['darwin', 'win32', 'linux'].includes(platform)) throw new Error(`Unsupported platform: ${platform}`);
  return bytes;
}

// Daemon resources keep their file modes; directories become world-readable
// so a shared install (/Applications, Program Files) works for every user.
function openDirectories(root) {
  fs.chmodSync(root, 0o755);
  for (const entry of fs.readdirSync(root, { withFileTypes: true })) {
    if (entry.isDirectory()) openDirectories(path.join(root, entry.name));
  }
}

function expectedElectronVersion(root = desktop) {
  const pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'));
  const version = pkg.devDependencies && pkg.devDependencies.electron;
  if (!/^\d+\.\d+\.\d+$/.test(version || '')) throw new Error('package.json must pin an exact electron devDependency');
  return version;
}

// The Electron runtime directory: an explicit `--electron-dist`, then
// WERKSCHAFT_ELECTRON_DIST, then the installed `electron` package's dist/.
// Its `version` file must match the pinned devDependency.
function electronDist({ explicit, env = process.env, root = desktop, resolve = require.resolve } = {}) {
  let dist = explicit || env.WERKSCHAFT_ELECTRON_DIST;
  const installed = !dist;
  if (!dist) {
    let pkg;
    try { pkg = resolve('electron/package.json', { paths: [root] }); } catch {
      throw new Error('No Electron runtime: run `npm ci` in the desktop directory or pass --electron-dist <dir>');
    }
    dist = path.join(path.dirname(pkg), 'dist');
  }
  if (!path.isAbsolute(dist)) dist = path.resolve(dist);
  let version;
  try { version = fs.readFileSync(path.join(dist, 'version'), 'utf8').trim().replace(/^v/, ''); } catch {
    // The electron package (45+) has no install script: `npm ci` leaves dist/
    // empty until its installer downloads the binary.
    const hint = installed ? '; download it with `node node_modules/electron/install.js`' : '';
    throw new Error(`Electron dist has no version file: ${dist}${hint}`);
  }
  const expected = expectedElectronVersion(root);
  if (version !== expected) throw new Error(`Electron dist ${version} differs from the pinned electron ${expected}: ${dist}`);
  return { dist, version };
}

module.exports = {
  desktop, repoRoot, LEGAL_COPYRIGHT, NOTICE_FILES, stageNotices, APP_DIRS, BUNDLE_TYPES, BUNDLE_TYPE_FILE, SPEECH_ADDON_FILE,
  walkFiles, requireClosure, appSourceFiles, packagedManifest, stageApp, writeBundleType, stageSpeechAddon,
  expectedElectronVersion, electronDist, copyFile, checkArchitecture, openDirectories,
};
