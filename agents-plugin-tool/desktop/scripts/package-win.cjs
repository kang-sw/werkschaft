'use strict';
// Windows x64 packaging: the Electron runtime renamed to
// werkschaft-desktop.exe (the name Tauri shipped, which detectBundleType()
// and both installers' upgrade paths rely on) with the app under
// resources\app and the daemon under resources\daemon, then two installers
// built from that one tree:
//   NSIS  installer/bridge.nsi   -> Werkschaft-win32-x64-setup.exe (bundle-type nsis)
//   MSI   installer/werkschaft.wxs -> Werkschaft-win32-x64.msi     (bundle-type msi)
// makensis (NSIS 3) and WiX 3 candle/light come from the runner. The pinned
// build-only resedit dependency updates VERSIONINFO before packaging.
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { execFileSync } = require('node:child_process');
const app = require('./package-app.cjs');
const { OWNED } = require('../electron/portable-contract.cjs');

const EXE = 'werkschaft-desktop.exe';
const ELECTRON_EXE = 'electron.exe';
const INSTALLER = path.join(app.desktop, 'installer');
const NSIS_SCRIPT = path.join(INSTALLER, 'bridge.nsi');
const WIX_SOURCE = path.join(INSTALLER, 'werkschaft.wxs');
const MSI_MAGIC = Buffer.from('d0cf11e0a1b11ae1', 'hex');
// Names the generated NSIS and WiX sources may carry verbatim.
const SAFE_NAME = /^[A-Za-z0-9_][A-Za-z0-9_ .()+@-]*$/;

function numericCore(version) {
  const match = /^(\d+)\.(\d+)\.(\d+)(?:-canary\.\d+)?$/.exec(version || '');
  if (!match) throw new Error(`Invalid app version: ${version}`);
  return match.slice(1, 4).map(Number);
}

// WiX ProductVersion: numeric X.Y.Z (Tauri's wix.version). A canary and its
// stable share it; MajorUpgrade AllowDowngrades still replaces the product.
function wixVersion(version) {
  return numericCore(version).join('.');
}

// NSIS VIProductVersion: X.Y.Z.0.
function nsisVersion(version) {
  return `${wixVersion(version)}.0`;
}

// Builds `<work>/win-unpacked` from the Electron dist. Returns its path.
// The bundle-type marker is not part of this shared tree: each installer
// writes its own (bridge.nsi at install, the MSI as a generated component).
function assembleWinApp({ dist, work, daemon, version, pubkey, evaluation, speechAddon, root = app.desktop, repoRoot = app.repoRoot }) {
  if (!fs.existsSync(path.join(dist, ELECTRON_EXE))) throw new Error(`No ${ELECTRON_EXE} in ${dist}`);
  const target = path.join(work, 'win-unpacked');
  if (fs.existsSync(target)) throw new Error(`Remove the previous app first: ${target}`);
  fs.cpSync(dist, target, { recursive: true, errorOnExist: true, force: false });
  fs.renameSync(path.join(target, ELECTRON_EXE), path.join(target, EXE));
  app.checkArchitecture(path.join(target, EXE), 'win32');
  require('./windows-version-info.cjs').stamp(path.join(target, EXE), version, 'desktop', { iconPath: path.join(root, 'icons', 'icon.ico') });
  const resources = path.join(target, 'resources');
  fs.rmSync(path.join(resources, 'default_app.asar'), { force: true });
  fs.rmSync(path.join(resources, app.BUNDLE_TYPE_FILE), { force: true });
  app.stageApp(path.join(resources, 'app'), { version, pubkey, evaluation }, root);
  require('./daemon-stage.cjs').copyPackage(daemon, path.join(resources, 'daemon'), 'bundled', 'win32');
  const addon = app.stageSpeechAddon(resources, speechAddon);
  if (addon) require('./windows-version-info.cjs').stamp(addon, version, 'speech');
  app.stageNotices(resources, { repoRoot });
  for (const name of fs.readdirSync(target)) {
    if (!SAFE_NAME.test(name)) throw new Error(`Unexpected top-level name in the Windows app: ${name}`);
  }
  return target;
}

const UNINSTALLER = 'uninstall.exe';
// Top-level directories older installers shipped that the current tree may
// not carry (daemon lives under resources\daemon now). They stay owned for
// rename-aside / cleanup only when the current tree does not ship them.
const LEGACY_DIRS = ['daemon', 'resources', 'locales'];
// Windows device names alias to hardware, never to files in $INSTDIR.
const WINDOWS_DEVICE_NAME = /^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\..*)?$/i;

function assertSafeOwnedName(name) {
  if (typeof name !== 'string' || !name || name.length > 255 || !SAFE_NAME.test(name)
      || name.endsWith('.') || name.endsWith(' ')) {
    throw new Error(`Unsafe installer-owned entry name: ${name}`);
  }
  if (WINDOWS_DEVICE_NAME.test(name)) {
    throw new Error(`Unsafe installer-owned entry name (reserved Windows device): ${name}`);
  }
}

// The single installer-owned set behind both generated artifacts: every
// current top-level entry, the legacy directories the current tree lacks,
// and the generated uninstaller. Pure over {name, kind} current entries so
// validation is testable without a filesystem that permits every name.
// Windows names are case-insensitive and strip trailing dots/spaces, so
// collisions and aliases are judged on the lowercased name; the installer's
// own uninstall.exe is reserved for WriteUninstaller output.
function resolveOwnedEntries(currentEntries) {
  if (!Array.isArray(currentEntries)) throw new Error('Installer-owned current entries must be an array');
  const byKey = new Map();
  for (const entry of currentEntries) {
    const { name, kind } = entry || {};
    assertSafeOwnedName(name);
    const key = name.toLowerCase();
    if (key === UNINSTALLER) {
      throw new Error(`Reserved installer-owned entry name: ${name} (${UNINSTALLER} is generated by the installer)`);
    }
    if (kind === 'symlink') throw new Error(`Refusing symbolic link as installer-owned entry: ${name}`);
    if (kind !== 'file' && kind !== 'dir') throw new Error(`Unsupported installer-owned entry kind for ${name}: ${kind}`);
    const existing = byKey.get(key);
    if (existing) {
      throw new Error(`Conflicting installer-owned entries "${existing.name}" and "${name}": names collide case-insensitively on Windows`);
    }
    byKey.set(key, { name, kind, source: 'current' });
  }
  for (const name of LEGACY_DIRS) {
    const existing = byKey.get(name);
    if (!existing) byKey.set(name, { name, kind: 'dir', source: 'legacy' });
    else if (existing.kind !== 'dir') {
      throw new Error(`Conflicting types for installer-owned entry "${name}": legacy dir vs current ${existing.kind} "${existing.name}"`);
    }
  }
  if (byKey.has(UNINSTALLER)) {
    throw new Error(`Reserved installer-owned entry name: ${UNINSTALLER} (${UNINSTALLER} is generated by the installer)`);
  }
  byKey.set(UNINSTALLER, { name: UNINSTALLER, kind: 'file', source: 'generated' });
  return [...byKey.values()].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

// Every top-level entry of the shipped tree, classified for resolution.
function ownedEntries(root) {
  const current = fs.readdirSync(root, { withFileTypes: true }).map((entry) => {
    if (entry.isSymbolicLink()) throw new Error(`Refusing symbolic link as installer-owned entry: ${entry.name}`);
    if (entry.isDirectory()) return { name: entry.name, kind: 'dir' };
    if (entry.isFile()) return { name: entry.name, kind: 'file' };
    throw new Error(`Unsupported installer-owned entry: ${entry.name}`);
  });
  return resolveOwnedEntries(current);
}

// Declarative body for the UNINSTALL_LIST include: bridge.nsi invokes
// WS_OWNED_ENTRIES with the action macro each consumer site needs, so the
// same owned set drives rename-aside, rollback and uninstall cleanup.
function ownedEntriesNsh(entries) {
  const lines = ['; Generated by scripts/package-win.cjs from the packaged tree.', '!macro WS_OWNED_ENTRIES ACTION'];
  for (const entry of entries) {
    lines.push(`  !insertmacro ${'$'}{ACTION} "${entry.name}" "${entry.kind}" "${entry.source}"`);
  }
  lines.push('!macroend');
  return lines.join('\r\n') + '\r\n';
}

function uninstallListNsh(root) {
  return ownedEntriesNsh(ownedEntries(root));
}

function ownedEntriesJson(entries) {
  return JSON.stringify(entries, null, 2) + '\n';
}

function uninstallListJson(root) {
  return ownedEntriesJson(ownedEntries(root));
}

function xmlAttr(value) {
  return String(value).replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

function wixId(prefix, rel) {
  return prefix + crypto.createHash('sha1').update(rel).digest('hex').slice(0, 30);
}

// A WiX 3 fragment for every file under `root`, installed beneath
// INSTALLDIR, in component group AppFiles. The main executable's File Id is
// "Path" (Tauri's, which the LaunchApplication custom action and the
// shortcuts target). `bundleTypeFile` (a file holding `msi`) installs as
// resources\bundle-type. Ids derive from paths, so rebuilds are stable.
function wixFragment({ root, bundleTypeFile }) {
  const components = [];
  const lines = [];
  function walk(dir, rel, depth) {
    const pad = '  '.repeat(depth);
    const entries = fs.readdirSync(dir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name));
    for (const entry of entries) {
      const name = rel ? `${rel}/${entry.name}` : entry.name;
      const source = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        lines.push(`${pad}<Directory Id="${wixId('d', name)}" Name="${xmlAttr(entry.name)}">`);
        walk(source, name, depth + 1);
        if (name === 'resources' && bundleTypeFile) {
          const id = 'BundleTypeComponent';
          components.push(id);
          lines.push(`${pad}  <Component Id="${id}" Guid="*" Win64="yes">`,
            `${pad}    <File Id="BundleType" Name="${app.BUNDLE_TYPE_FILE}" Source="${xmlAttr(bundleTypeFile)}" KeyPath="yes" />`,
            `${pad}  </Component>`);
        }
        lines.push(`${pad}</Directory>`);
      } else if (entry.isFile()) {
        if (name === `resources/${app.BUNDLE_TYPE_FILE}`) throw new Error('The shared Windows tree must not carry bundle-type');
        const id = wixId('c', name);
        const fileId = name === EXE ? 'Path' : wixId('f', name);
        components.push(id);
        lines.push(`${pad}<Component Id="${id}" Guid="*" Win64="yes">`,
          `${pad}  <File Id="${fileId}" Name="${xmlAttr(entry.name)}" Source="${xmlAttr(source)}" KeyPath="yes" />`,
          `${pad}</Component>`);
      } else {
        throw new Error(`Unexpected entry in the Windows app: ${name}`);
      }
    }
  }
  walk(root, '', 3);
  if (!fs.existsSync(path.join(root, EXE))) throw new Error(`The Windows app has no ${EXE}`);
  if (bundleTypeFile && !components.includes('BundleTypeComponent')) throw new Error('The Windows app has no resources directory');
  return [
    '<?xml version="1.0" encoding="utf-8"?>',
    '<!-- Generated by scripts/package-win.cjs from the packaged tree. -->',
    '<Wix xmlns="http://schemas.microsoft.com/wix/2006/wi">',
    '  <Fragment>',
    '    <DirectoryRef Id="INSTALLDIR">',
    ...lines,
    '    </DirectoryRef>',
    '  </Fragment>',
    '  <Fragment>',
    '    <ComponentGroup Id="AppFiles">',
    ...components.map(id => `      <ComponentRef Id="${id}" />`),
    '    </ComponentGroup>',
    '  </Fragment>',
    '</Wix>',
    '',
  ].join('\r\n');
}

function firstExisting(candidates, exists = fs.existsSync) {
  return candidates.find(candidate => candidate && exists(candidate));
}

// WERKSCHAFT_MAKENSIS, then the NSIS default install, then `makensis` on PATH.
function findMakensis(env = process.env, exists = fs.existsSync) {
  if (env.WERKSCHAFT_MAKENSIS) return env.WERKSCHAFT_MAKENSIS;
  const programFiles = env['ProgramFiles(x86)'] || 'C:\\Program Files (x86)';
  return firstExisting([path.win32.join(programFiles, 'NSIS', 'makensis.exe')], exists) || 'makensis';
}

// WERKSCHAFT_WIX_BIN, then %WIX%bin (the WiX 3 installer's variable), then PATH.
function findWix(env = process.env) {
  const dir = env.WERKSCHAFT_WIX_BIN || (env.WIX ? path.win32.join(env.WIX, 'bin') : '');
  return { candle: dir ? path.win32.join(dir, 'candle.exe') : 'candle', light: dir ? path.win32.join(dir, 'light.exe') : 'light' };
}

function nsisArgs({ source, outFile, version, uninstallList, icon, script = NSIS_SCRIPT, exportUninstaller, signedUninstaller }) {
  if (exportUninstaller && signedUninstaller) throw new Error('NSIS cannot export and import an uninstaller together');
  return ['/V3', '/INPUTCHARSET', 'UTF8',
    `/DSOURCE_DIR=${source}`, `/DOUTFILE=${outFile}`, `/DVERSION=${version}`,
    `/DVERSION_NUMERIC=${nsisVersion(version)}`, `/DUNINSTALL_LIST=${uninstallList}`, `/DICON_FILE=${icon}`, `/DLEGAL_COPYRIGHT=${app.LEGAL_COPYRIGHT}`,
    ...(exportUninstaller ? [`/DWS_EXPORT_UNINSTALLER=${exportUninstaller}`] : []),
    ...(signedUninstaller ? [`/DWS_SIGNED_UNINSTALLER=${signedUninstaller}`] : []), script];
}

function candleArgs({ version, icon, objDir, sources }) {
  return ['-nologo', '-arch', 'x64', `-dVersion=${wixVersion(version)}`, `-dFullVersion=${version}`,
    `-dIconFile=${icon}`, '-out', objDir.endsWith(path.sep) ? objDir : objDir + path.sep, ...sources];
}

function lightArgs({ outFile, objects }) {
  return ['-nologo', '-spdb', '-out', outFile, ...objects];
}

function verifyInstaller(file, kind) {
  const head = Buffer.alloc(8);
  const fd = fs.openSync(file, 'r');
  try { fs.readSync(fd, head, 0, 8, 0); } finally { fs.closeSync(fd); }
  if (kind === 'nsis' && head.toString('latin1', 0, 2) !== 'MZ') throw new Error(`Not a Windows executable: ${file}`);
  if (kind === 'msi' && !head.equals(MSI_MAGIC)) throw new Error(`Not an MSI (OLE compound file): ${file}`);
  if (fs.statSync(file).size > 256 * 1024 * 1024) throw new Error(`${file} exceeds the updater's 256 MiB limit`);
}

function buildNsis({ source, work, outFile, version, root = app.desktop, env = process.env, run = execFileSync,
  exportUninstaller, signedUninstaller }) {
  if (signedUninstaller) verifyInstaller(signedUninstaller, 'nsis');
  const uninstallList = path.join(work, 'uninstall-list.nsh');
  // One resolved owned set feeds both artifacts, written before makensis
  // runs: bridge.nsi includes the .nsh and stages the JSON sidecar into
  // resources\installer-owned.json for the Electron startup sweep.
  const entries = ownedEntries(source);
  fs.writeFileSync(uninstallList, ownedEntriesNsh(entries), 'utf8');
  fs.writeFileSync(`${uninstallList}.json`, ownedEntriesJson(entries), 'utf8');
  const icon = path.join(root, 'icons', 'icon.ico');
  run(findMakensis(env), nsisArgs({ source, outFile, version, uninstallList, icon, exportUninstaller, signedUninstaller,
    script: path.join(root, 'installer', 'bridge.nsi') }),
    { stdio: 'inherit' });
  verifyInstaller(outFile, 'nsis');
  return outFile;
}

// The export-only compiler pass omits the full app payload. Its installer is
// never run; !uninstfinalize copies the complete uninstaller at compile time.
function extractUninstaller(options) {
  const outFile = path.join(options.work, 'uninstaller-generator.exe');
  try {
    buildNsis({ ...options, outFile });
    verifyInstaller(options.exportUninstaller, 'nsis');
    return options.exportUninstaller;
  } finally { fs.rmSync(outFile, { force: true }); }
}

function buildMsi({ source, work, outFile, version, root = app.desktop, env = process.env, run = execFileSync }) {
  const msiWork = path.join(work, 'msi');
  fs.mkdirSync(msiWork);
  const bundleTypeFile = path.join(msiWork, app.BUNDLE_TYPE_FILE);
  fs.writeFileSync(bundleTypeFile, app.BUNDLE_TYPES.msi);
  const fragment = path.join(msiWork, 'files.wxs');
  fs.writeFileSync(fragment, wixFragment({ root: source, bundleTypeFile }));
  const { candle, light } = findWix(env);
  const icon = path.join(root, 'icons', 'icon.ico');
  run(candle, candleArgs({ version, icon, objDir: msiWork, sources: [path.join(root, 'installer', 'werkschaft.wxs'), fragment] }),
    { stdio: 'inherit' });
  run(light, lightArgs({ outFile, objects: [path.join(msiWork, 'werkschaft.wixobj'), path.join(msiWork, 'files.wixobj')] }),
    { stdio: 'inherit' });
  verifyInstaller(outFile, 'msi');
  return outFile;
}

// A separate copy keeps the installer source markerless. The updater reads
// this ZIP with its own ordinary stored/deflate, non-ZIP64 reader. The copy
// also lists every shipped file, itself included, so an update moves only
// those. The NSIS owned set is unsuitable: it names whole directories.
async function buildPortable({ source, work, outFile }) {
  const parent = path.join(work, 'portable');
  const tree = path.join(parent, 'Werkschaft');
  fs.mkdirSync(parent);
  fs.cpSync(source, tree, { recursive: true, errorOnExist: true, force: false });
  if (fs.existsSync(path.join(tree, 'portable-data'))) throw new Error('Portable release must not contain portable-data');
  app.writeBundleType(path.join(tree, 'resources'), app.BUNDLE_TYPES.portable);
  const { walk, packZip } = require('./runtime-archive.cjs');
  const ownership = require('../electron/portable-ownership.cjs');
  const files = [...walk(tree).filter(item => !item.dir).map(item => item.rel), OWNED].sort();
  const manifest = JSON.stringify({ version: 1, files }, null, 2) + '\n';
  ownership.parseOwnership(manifest);
  fs.writeFileSync(path.join(tree, ...OWNED.split('/')), manifest, { flag: 'wx' });
  const items = [{ rel: 'Werkschaft', dir: true }, ...walk(tree).map(item => ({ ...item, rel: `Werkschaft/${item.rel}` }))];
  const bytes = packZip(items);
  const extracted = path.join(work, 'portable-check');
  fs.mkdirSync(extracted);
  try {
    await require('../electron/zip-reader.cjs').extractZip(bytes, extracted, { topLevel: 'Werkschaft' });
    const unpacked = path.join(extracted, 'Werkschaft');
    require('../electron/update-portable.cjs').validatePortableExe(fs.readFileSync(path.join(unpacked, EXE)));
    if (fs.readFileSync(path.join(unpacked, 'resources', 'bundle-type'), 'utf8') !== 'portable')
      throw new Error('Portable ZIP has no portable marker');
    await ownership.checkStaged({ staged: unpacked });
    // Validate the round trip rather than trusting the ZIP writer.
    for (const item of walk(tree).filter(item => !item.dir))
      if (!fs.readFileSync(item.file).equals(fs.readFileSync(path.join(unpacked, item.rel))))
        throw new Error(`Portable ZIP differs: ${item.rel}`);
    fs.writeFileSync(outFile, bytes, { flag: 'wx' });
  } finally { fs.rmSync(extracted, { recursive: true, force: true }); }
  return outFile;
}

module.exports = {
  EXE, NSIS_SCRIPT, WIX_SOURCE, numericCore, wixVersion, nsisVersion, assembleWinApp, uninstallListNsh, uninstallListJson,
  ownedEntries, resolveOwnedEntries, wixFragment,
  findMakensis, findWix, nsisArgs, candleArgs, lightArgs, verifyInstaller, buildNsis, extractUninstaller, buildMsi, buildPortable,
};
