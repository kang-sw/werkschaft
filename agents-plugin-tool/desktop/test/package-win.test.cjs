'use strict';
// Windows packaging without Windows: the assembled tree over a fake Electron
// dist, the generated uninstall list and WiX fragment, the makensis / candle
// / light invocations (stubbed), and the MSI source's update contract.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const crypto = require('node:crypto');
const win = require('../scripts/package-win.cjs');
const daemonStage = require('../scripts/daemon-stage.cjs');
const { msiParameters, detectBundleType } = require('../electron/update-install.cjs');

const desktop = path.resolve(__dirname, '..');
const WXS = fs.readFileSync(path.join(desktop, 'installer', 'werkschaft.wxs'), 'utf8');
// The source without XML comments: assertions read only what WiX compiles.
const WXS_CODE = WXS.replace(/<!--[\s\S]*?-->/g, '');
const tmp = (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-package-win-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
};

function pe() {
  return Buffer.from(require('resedit').NtExecutable.createEmpty(false).generate());
}

function fakeDist(root) {
  const write = (rel, data) => {
    fs.mkdirSync(path.dirname(path.join(root, rel)), { recursive: true });
    fs.writeFileSync(path.join(root, rel), data);
  };
  write('electron.exe', pe());
  write('ffmpeg.dll', 'dll');
  write('resources.pak', 'pak');
  write('locales/en-US.pak', 'pak');
  write('resources/default_app.asar', 'asar');
  write('version', '45.3.2');
  return root;
}

function assemble(t) {
  const root = tmp(t);
  const daemon = path.join(root, 'daemon');
  fs.mkdirSync(daemon);
  fs.writeFileSync(path.join(daemon, 'ws-mcp.exe'), 'daemon');
  t.mock.method(daemonStage, 'copyPackage', (input, target) => { fs.cpSync(input, target, { recursive: true }); return { root: target }; });
  const work = path.join(root, 'work');
  fs.mkdirSync(work);
  const tree = win.assembleWinApp({ dist: fakeDist(path.join(root, 'dist')), work, daemon, version: '0.55.0-canary.3',
    pubkey: 'PUB', evaluation: true });
  return { root, work, tree };
}

test('versions: WiX takes the numeric core, NSIS VIProductVersion adds .0', () => {
  assert.equal(win.wixVersion('0.55.0-canary.3'), '0.55.0');
  assert.equal(win.wixVersion('1.2.3'), '1.2.3');
  assert.equal(win.nsisVersion('0.55.0-canary.3'), '0.55.0.0');
  assert.throws(() => win.wixVersion('0.55'), /Invalid app version/);
  assert.throws(() => win.wixVersion('0.55.0-beta.1'), /Invalid app version/);
});

test('assembleWinApp: werkschaft-desktop.exe with resources\\app and resources\\daemon, no bundle-type in the shared tree', (t) => {
  const { tree } = assemble(t);
  assert.ok(fs.existsSync(path.join(tree, 'werkschaft-desktop.exe')));
  assert.ok(!fs.existsSync(path.join(tree, 'electron.exe')));
  const { resources } = require('../scripts/windows-version-info.cjs');
  const entries = resources(fs.readFileSync(path.join(tree, win.EXE))).res.entries;
  const ico = fs.readFileSync(path.join(desktop, 'icons', 'icon.ico'));
  const groups = require('resedit').Resource.IconGroupEntry.fromEntries(entries);
  assert.equal(groups.length, 1);
  assert.equal(groups[0].icons.length, ico.readUInt16LE(4));
  groups[0].icons.forEach((frame, i) => {
    const p = 6 + i * 16, offset = ico.readUInt32LE(p + 12), size = ico.readUInt32LE(p + 8);
    const icon = entries.find(e => e.type === 3 && e.id === frame.iconID && e.lang === groups[0].lang);
    assert.deepEqual(Buffer.from(icon.bin), ico.subarray(offset, offset + size));
  });
  assert.ok(!fs.existsSync(path.join(tree, 'resources', 'default_app.asar')));
  assert.ok(!fs.existsSync(path.join(tree, 'resources', 'bundle-type')));
  for (const name of ['LICENSE', 'THIRD_PARTY_NOTICES.md']) {
    assert.deepEqual(fs.readFileSync(path.join(tree, 'resources', name)), fs.readFileSync(path.join(desktop, '..', '..', name)), name);
  }
  assert.equal(fs.readFileSync(path.join(tree, 'resources', 'daemon', 'ws-mcp.exe'), 'utf8'), 'daemon');
  const manifest = JSON.parse(fs.readFileSync(path.join(tree, 'resources', 'app', 'package.json'), 'utf8'));
  assert.deepEqual(manifest.werkschaft, { updatePubkey: 'PUB', evaluation: true,
    shellRevision: require('../scripts/shell-revision.cjs').shellRevision() });
  assert.equal(manifest.version, '0.55.0-canary.3');
  assert.ok(fs.existsSync(path.join(tree, 'resources', 'app', 'icons', 'icon.ico')));
});

test('assembleWinApp: refuses a non-x64 runtime', (t) => {
  const root = tmp(t);
  const dist = fakeDist(path.join(root, 'dist'));
  fs.writeFileSync(path.join(dist, 'electron.exe'), 'not a PE');
  assert.throws(() => win.assembleWinApp({ dist, work: root, daemon: root, version: '1.0.0' }), /win32-x64 PE/);
});

test('portable ZIP round-trips through updater reader and keeps shared installer tree markerless', async t => {
  const { tree, work } = assemble(t);
  const outFile = path.join(work, 'Werkschaft-win32-x64-portable.zip');
  await win.buildPortable({ source: tree, work, outFile });
  assert.equal(fs.existsSync(path.join(tree, 'resources', 'bundle-type')), false);
  const entries = require('../electron/zip-reader.cjs').zipEntries(fs.readFileSync(outFile));
  assert.ok(entries.some(entry => !entry.directory));
  for (const entry of entries) assert.equal(entry.method, entry.directory ? 0 : 8, entry.parts.join("/"));
  const extracted = path.join(work, 'extract'); fs.mkdirSync(extracted);
  await require('../electron/zip-reader.cjs').extractZip(fs.readFileSync(outFile), extracted, { topLevel: 'Werkschaft' });
  assert.deepEqual(fs.readdirSync(extracted), ['Werkschaft']);
  const unpacked = path.join(extracted, 'Werkschaft');
  assert.equal(fs.readFileSync(path.join(unpacked, 'resources', 'bundle-type'), 'utf8'), 'portable');
  assert.equal(fs.existsSync(path.join(unpacked, 'portable-data')), false);
  require('../scripts/windows-version-info.cjs').verify(fs.readFileSync(path.join(unpacked, win.EXE)), '0.55.0-canary.3', 'desktop');
});

test('portable ZIP lists every shipped file recursively, itself included, and no installer entries', async t => {
  const { root, tree, work } = assemble(t);
  const outFile = path.join(work, 'portable.zip');
  await win.buildPortable({ source: tree, work, outFile });
  const extract = async name => {
    const dir = path.join(root, name); fs.mkdirSync(dir);
    await require('../electron/zip-reader.cjs').extractZip(fs.readFileSync(outFile), dir, { topLevel: 'Werkschaft' });
    return fs.realpathSync.native(path.join(dir, 'Werkschaft'));
  };
  const installed = await extract('installed'), staged = await extract('staged');
  const { files } = JSON.parse(fs.readFileSync(path.join(installed, 'resources', 'portable-owned.json'), 'utf8'));
  const shipped = fs.readdirSync(installed, { recursive: true, withFileTypes: true }).filter(entry => entry.isFile())
    .map(entry => path.relative(installed, path.join(entry.parentPath, entry.name)).split(path.sep).join('/'));
  assert.deepEqual(files, shipped.sort());
  for (const name of [win.EXE, 'locales/en-US.pak', 'resources/daemon/ws-mcp.exe', 'resources/bundle-type', 'resources/portable-owned.json'])
    assert.ok(files.includes(name), name);
  assert.ok(!files.includes('uninstall.exe'));
  // The shipped tree is a valid install and a valid update of itself.
  const { preflightPortable, checkIncoming } = require('../electron/portable-ownership.cjs');
  const plan = await preflightPortable({ execPath: path.join(installed, win.EXE), userData: path.join(root, 'user') });
  assert.deepEqual(await checkIncoming({ ...plan, staged }), files);
  // Installers built from the shared tree carry no portable ownership.
  assert.equal(fs.existsSync(path.join(tree, 'resources', 'portable-owned.json')), false);
});

test('portable packaging refuses files an update could not own', async t => {
  for (const name of ['uninstall.exe', path.join('resources', 'portable-owned.json')]) {
    const { tree, work } = assemble(t);
    t.mock.restoreAll();
    fs.writeFileSync(path.join(tree, name), 'x');
    const outFile = path.join(work, 'portable.zip');
    await assert.rejects(win.buildPortable({ source: tree, work, outFile }));
    assert.equal(fs.existsSync(outFile), false);
  }
});

// The one owned set both generated artifacts must describe for the tree
// assemble() ships: current entries, the absent legacy daemon dir
// (resources/locales ship currently), and the generated uninstaller.
const OWNED_ENTRIES = [
  { name: 'daemon', kind: 'dir', source: 'legacy' },
  { name: 'ffmpeg.dll', kind: 'file', source: 'current' },
  { name: 'locales', kind: 'dir', source: 'current' },
  { name: 'resources', kind: 'dir', source: 'current' },
  { name: 'resources.pak', kind: 'file', source: 'current' },
  { name: 'uninstall.exe', kind: 'file', source: 'generated' },
  { name: 'version', kind: 'file', source: 'current' },
  { name: 'werkschaft-desktop.exe', kind: 'file', source: 'current' },
];

test('uninstall list: declarative WS_OWNED_ENTRIES macro over every top-level entry plus legacy and generated', (t) => {
  const { tree } = assemble(t);
  const lines = win.uninstallListNsh(tree).split('\r\n').filter(line => line && !line.startsWith(';'));
  assert.deepEqual(lines, [
    '!macro WS_OWNED_ENTRIES ACTION',
    '  !insertmacro ${ACTION} "daemon" "dir" "legacy"',
    '  !insertmacro ${ACTION} "ffmpeg.dll" "file" "current"',
    '  !insertmacro ${ACTION} "locales" "dir" "current"',
    '  !insertmacro ${ACTION} "resources" "dir" "current"',
    '  !insertmacro ${ACTION} "resources.pak" "file" "current"',
    '  !insertmacro ${ACTION} "uninstall.exe" "file" "generated"',
    '  !insertmacro ${ACTION} "version" "file" "current"',
    '  !insertmacro ${ACTION} "werkschaft-desktop.exe" "file" "current"',
    '!macroend',
  ]);
});

test('uninstall list JSON: same owned set as the NSIS macro, {name,kind,source} in order', (t) => {
  const { tree } = assemble(t);
  assert.deepEqual(win.ownedEntries(tree), OWNED_ENTRIES);
  const parsed = JSON.parse(win.uninstallListJson(tree));
  assert.deepEqual(parsed, OWNED_ENTRIES);
  for (const entry of parsed) assert.deepEqual(Object.keys(entry), ['name', 'kind', 'source']);
  const inserts = [...win.uninstallListNsh(tree).matchAll(/!insertmacro \$\{ACTION\} "([^"]+)" "([^"]+)" "([^"]+)"/g)]
    .map(([, name, kind, source]) => ({ name, kind, source }));
  assert.deepEqual(inserts, OWNED_ENTRIES);
});

test('owned entries resolution: legacy dirs only when absent, generated uninstaller, deterministic order', () => {
  const current = [
    { name: 'werkschaft-desktop.exe', kind: 'file' },
    { name: 'resources', kind: 'dir' },
    { name: 'locales', kind: 'dir' },
  ];
  const expected = [
    { name: 'daemon', kind: 'dir', source: 'legacy' },
    { name: 'locales', kind: 'dir', source: 'current' },
    { name: 'resources', kind: 'dir', source: 'current' },
    { name: 'uninstall.exe', kind: 'file', source: 'generated' },
    { name: 'werkschaft-desktop.exe', kind: 'file', source: 'current' },
  ];
  assert.deepEqual(win.resolveOwnedEntries(current), expected);
  assert.deepEqual(win.resolveOwnedEntries([...current].reverse()), expected);
  assert.deepEqual(win.resolveOwnedEntries([]), [
    { name: 'daemon', kind: 'dir', source: 'legacy' },
    { name: 'locales', kind: 'dir', source: 'legacy' },
    { name: 'resources', kind: 'dir', source: 'legacy' },
    { name: 'uninstall.exe', kind: 'file', source: 'generated' },
  ]);
  // Device-looking but ordinary names stay valid.
  assert.ok(win.resolveOwnedEntries([{ name: 'console.log', kind: 'file' }]).some(e => e.name === 'console.log'));
});

test('owned entries resolution: rejects unsafe, colliding, conflicting, symlink and reserved inputs', () => {
  const bad = (entries, pattern) => assert.throws(() => win.resolveOwnedEntries(entries), pattern);
  for (const name of ['', '.hidden', '..', 'a/b', 'a\\b', 'a"b', '$evil', 'evil\nname', 'trailing ', 'trailing.', 'CON', 'nul.txt', 'com3']) {
    bad([{ name, kind: 'file' }], /Unsafe installer-owned entry name/);
  }
  // Case/alias collisions, including across kinds.
  bad([{ name: 'Foo.dll', kind: 'file' }, { name: 'foo.dll', kind: 'file' }], /collide case-insensitively/);
  bad([{ name: 'Foo', kind: 'file' }, { name: 'foo', kind: 'dir' }], /Conflicting installer-owned entries/);
  // Legacy names are directories: a current file of that name conflicts.
  for (const name of ['daemon', 'resources', 'locales']) {
    bad([{ name, kind: 'file' }], /Conflicting types for installer-owned entry/);
  }
  bad([{ name: 'link.dll', kind: 'symlink' }], /symbolic link/);
  bad([{ name: 'link.dll', kind: 'other' }], /Unsupported installer-owned entry kind/);
  for (const name of ['uninstall.exe', 'Uninstall.EXE', 'UNINSTALL.EXE']) {
    bad([{ name, kind: 'file' }], /Reserved installer-owned entry name/);
  }
});

test('uninstall list: refuses unsafe names and symlinks in the shipped tree', (t) => {
  const unsafe = tmp(t);
  fs.writeFileSync(path.join(unsafe, '$evil.dll'), 'x');
  assert.throws(() => win.uninstallListNsh(unsafe), /Unsafe installer-owned entry name/);
  const linked = tmp(t);
  fs.writeFileSync(path.join(linked, 'real.dll'), 'x');
  try {
    fs.symlinkSync(path.join(linked, 'real.dll'), path.join(linked, 'link.dll'));
  } catch {
    // Windows symlink creation needs privilege; the pure resolver symlink
    // case above still pins the rejection where creation is impossible.
    if (t.skip) t.skip('symlink creation requires privileges on this platform');
    return;
  }
  assert.throws(() => win.uninstallListNsh(linked), /symbolic link/);
  assert.throws(() => win.uninstallListJson(linked), /symbolic link/);
});

test('WiX fragment: one component per file, the exe as File Id "Path", bundle-type msi, stable ids', (t) => {
  const { tree, work } = assemble(t);
  const marker = path.join(work, 'bundle-type');
  fs.writeFileSync(marker, 'msi');
  const xml = win.wixFragment({ root: tree, bundleTypeFile: marker });
  assert.equal(xml, win.wixFragment({ root: tree, bundleTypeFile: marker }));
  assert.match(xml, /<DirectoryRef Id="INSTALLDIR">/);
  assert.match(xml, /<ComponentGroup Id="AppFiles">/);
  const exe = /<File Id="Path" Name="werkschaft-desktop\.exe" Source="([^"]+)" KeyPath="yes" \/>/.exec(xml);
  assert.ok(exe);
  assert.equal(exe[1], path.join(tree, 'werkschaft-desktop.exe'));
  assert.match(xml, /<Directory Id="d[0-9a-f]{30}" Name="resources">[\s\S]*<File Id="BundleType" Name="bundle-type" Source="[^"]+bundle-type" KeyPath="yes" \/>[\s\S]*?<\/Directory>/);
  const files = (xml.match(/<File /g) || []).length;
  const refs = (xml.match(/<ComponentRef /g) || []).length;
  const count = (dir) => fs.readdirSync(dir, { withFileTypes: true })
    .reduce((n, e) => n + (e.isDirectory() ? count(path.join(dir, e.name)) : 1), 0);
  assert.equal(files, count(tree) + 1);
  assert.equal(refs, files);
  const ids = [...xml.matchAll(/<(?:Directory|Component|File) Id="([^"]+)"/g)].map(m => m[1]);
  assert.equal(new Set(ids).size, ids.length, 'ids are unique');
  assert.ok(ids.every(id => id.length <= 72 && /^[A-Za-z_][A-Za-z0-9_.]*$/.test(id)));
  // The shared tree must not carry a marker of its own.
  fs.writeFileSync(path.join(tree, 'resources', 'bundle-type'), 'nsis');
  assert.throws(() => win.wixFragment({ root: tree, bundleTypeFile: marker }), /must not carry bundle-type/);
});

test('tool discovery and invocations', () => {
  assert.equal(win.findMakensis({ WERKSCHAFT_MAKENSIS: 'X:\\nsis\\makensis.exe' }), 'X:\\nsis\\makensis.exe');
  assert.equal(win.findMakensis({}, () => true), 'C:\\Program Files (x86)\\NSIS\\makensis.exe');
  assert.equal(win.findMakensis({}, () => false), 'makensis');
  assert.deepEqual(win.findWix({ WIX: 'C:\\WiX\\' }), { candle: 'C:\\WiX\\bin\\candle.exe', light: 'C:\\WiX\\bin\\light.exe' });
  assert.deepEqual(win.findWix({ WERKSCHAFT_WIX_BIN: 'D:\\w' }), { candle: 'D:\\w\\candle.exe', light: 'D:\\w\\light.exe' });
  assert.deepEqual(win.findWix({}), { candle: 'candle', light: 'light' });
  assert.deepEqual(win.nsisArgs({ source: 'S', outFile: 'O.exe', version: '0.55.0-canary.3', uninstallList: 'U.nsh', icon: 'I.ico', script: 'b.nsi' }),
    ['/V3', '/INPUTCHARSET', 'UTF8', '/DSOURCE_DIR=S', '/DOUTFILE=O.exe', '/DVERSION=0.55.0-canary.3',
      '/DVERSION_NUMERIC=0.55.0.0', '/DUNINSTALL_LIST=U.nsh', '/DICON_FILE=I.ico',
      `/DLEGAL_COPYRIGHT=${require('../scripts/package-app.cjs').LEGAL_COPYRIGHT}`, 'b.nsi']);
  const candle = win.candleArgs({ version: '0.55.0-canary.3', icon: 'I.ico', objDir: path.join('o', 'msi'), sources: ['a.wxs', 'b.wxs'] });
  assert.deepEqual(candle, ['-nologo', '-arch', 'x64', '-dVersion=0.55.0', '-dFullVersion=0.55.0-canary.3', '-dIconFile=I.ico',
    '-out', path.join('o', 'msi') + path.sep, 'a.wxs', 'b.wxs']);
  assert.deepEqual(win.lightArgs({ outFile: 'W.msi', objects: ['a.wixobj'] }), ['-nologo', '-spdb', '-out', 'W.msi', 'a.wixobj']);
});

test('buildNsis and buildMsi drive the tools and check the produced installers', (t) => {
  const { tree, work } = assemble(t);
  const outDir = path.join(work, 'out');
  fs.mkdirSync(outDir);
  const calls = [];
  let sidecarsAtRun;
  const run = (cmd, args) => {
    calls.push([cmd, ...args]);
    if (args.includes('/V3')) {
      const list = args.find(a => a.startsWith('/DUNINSTALL_LIST=')).slice('/DUNINSTALL_LIST='.length);
      sidecarsAtRun = { nsh: fs.readFileSync(list, 'utf8'), json: fs.readFileSync(`${list}.json`, 'utf8') };
      fs.writeFileSync(args.find(a => a.startsWith('/DOUTFILE=')).slice(10), Buffer.from('MZ....'));
    }
    if (cmd === 'light') {
      const msiOut = args[args.indexOf('-out') + 1];
      fs.writeFileSync(msiOut, Buffer.from('d0cf11e0a1b11ae1', 'hex'));
      if (!args.includes('-spdb')) {
        fs.writeFileSync(msiOut.replace(/\.msi$/i, '.wixpdb'), 'wixpdb');
      }
    }
    return Buffer.alloc(0);
  };
  const setup = path.join(outDir, 'Werkschaft-win32-x64-setup.exe');
  win.buildNsis({ source: tree, work, outFile: setup, version: '0.55.0', env: { WERKSCHAFT_MAKENSIS: 'makensis' }, run });
  assert.equal(calls[0][0], 'makensis');
  assert.equal(calls[0].at(-1), path.join(desktop, 'installer', 'bridge.nsi'));
  assert.match(sidecarsAtRun.nsh, /!macro WS_OWNED_ENTRIES ACTION/);
  assert.match(sidecarsAtRun.nsh, /!insertmacro \$\{ACTION\} "werkschaft-desktop\.exe" "file" "current"/);
  assert.deepEqual(JSON.parse(sidecarsAtRun.json), OWNED_ENTRIES);
  assert.equal(fs.readFileSync(path.join(work, 'uninstall-list.nsh'), 'utf8'), win.uninstallListNsh(tree));
  assert.deepEqual(JSON.parse(fs.readFileSync(path.join(work, 'uninstall-list.nsh.json'), 'utf8')), OWNED_ENTRIES);
  const msi = path.join(outDir, 'Werkschaft-win32-x64.msi');
  win.buildMsi({ source: tree, work, outFile: msi, version: '0.55.0', env: {}, run });
  assert.deepEqual(calls.slice(1).map(call => call[0]), ['candle', 'light']);
  assert.ok(calls[2].includes('-spdb'), 'light must receive -spdb so no .wixpdb leaks into release output');
  assert.deepEqual(fs.readdirSync(outDir).sort(), ['Werkschaft-win32-x64-setup.exe', 'Werkschaft-win32-x64.msi'].sort());
  assert.equal(fs.readFileSync(path.join(work, 'msi', 'bundle-type'), 'utf8'), 'msi');
  assert.ok(calls[1].includes(path.join(desktop, 'installer', 'werkschaft.wxs')));
  assert.ok(calls[1].includes(path.join(work, 'msi', 'files.wxs')));
  // Wrong output kinds are refused.
  fs.writeFileSync(msi, 'MZ not an msi');
  assert.throws(() => win.verifyInstaller(msi, 'msi'), /Not an MSI/);
  fs.writeFileSync(setup, 'PK');
  assert.throws(() => win.verifyInstaller(setup, 'nsis'), /Not a Windows executable/);
});

// RFC 4122 UUIDv5 (tauri-utils WixConfig default upgrade code).
function uuidv5(namespace, name) {
  const ns = Buffer.from(namespace.replace(/-/g, ''), 'hex');
  const hash = crypto.createHash('sha1').update(Buffer.concat([ns, Buffer.from(name)])).digest().subarray(0, 16);
  hash[6] = (hash[6] & 0x0f) | 0x50;
  hash[8] = (hash[8] & 0x3f) | 0x80;
  const hex = hash.toString('hex');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`.toUpperCase();
}

test('MSI: one TAURI_MSI_UPGRADE_CODE, derived like tauri-bundler, used as the UpgradeCode', () => {
  const DNS = '6ba7b810-9dad-11d1-80b4-00c04fd430c8';
  assert.equal(uuidv5(DNS, 'www.example.com'), '2ED6657D-E927-568B-95E1-2665A8AEA6A2');
  const defines = [...WXS_CODE.matchAll(/<\?define TAURI_MSI_UPGRADE_CODE = "([0-9A-F-]{36})" \?>/g)];
  assert.equal(defines.length, 1);
  assert.equal(defines[0][1], uuidv5(DNS, 'Werkschaft.exe.app.x64'));
  assert.match(WXS, /PIN FROM THE REAL v0\.54\.0 MSI/);
  assert.match(WXS_CODE, /UpgradeCode="\$\(var\.TAURI_MSI_UPGRADE_CODE\)"/);
  assert.equal((WXS_CODE.match(/UpgradeCode=/g) || []).length, 1);
});

test('MSI: downgrades allowed, per-machine x64, AUTOLAUNCHAPP launches the exe with LAUNCHAPPARGS', () => {
  assert.match(WXS_CODE, /<MajorUpgrade Schedule="afterInstallInitialize" AllowDowngrades="yes" \/>/);
  assert.match(WXS_CODE, /InstallScope="perMachine" Platform="x64"/);
  assert.match(WXS_CODE, /<Directory Id="ProgramFiles64Folder">\s*<Directory Id="INSTALLDIR" Name="\$\(var\.ProductName\)" \/>/);
  assert.match(WXS_CODE, /<\?define ProductName = "Werkschaft" \?>/);
  assert.match(WXS_CODE, /<Property Id="AUTOLAUNCHAPP" Secure="yes" \/>/);
  assert.match(WXS_CODE, /<Property Id="LAUNCHAPPARGS" Secure="yes" \/>/);
  assert.match(WXS_CODE, /<CustomAction Id="LaunchApplication" Impersonate="yes" FileKey="Path"\s+ExeCommand="\[LAUNCHAPPARGS\]" Return="asyncNoWait" \/>/);
  assert.match(WXS_CODE, /<Custom Action="LaunchApplication" After="InstallFinalize">AUTOLAUNCHAPP AND NOT Installed<\/Custom>/);
  assert.match(WXS_CODE, /<ComponentGroupRef Id="AppFiles" \/>/);
  assert.equal((WXS_CODE.match(/<ShortcutProperty Key="System\.AppUserModel\.ID" Value="\$\(var\.BundleId\)" \/>/g) || []).length, 2);
  assert.match(WXS_CODE, /<\?define BundleId = "dev\.werkschaft\.desktop" \?>/);
  assert.match(WXS_CODE, /InstallerVersion="500"/);
  assert.match(WXS_CODE, /Version="\$\(var\.Version\)"/);
  // The updater's invocation sets exactly the properties the source declares.
  const params = msiParameters('C:\\t\\W.msi', ['--flag', 'a b']);
  assert.match(params, /^\/i "C:\\t\\W\.msi" \/passive \/promptrestart AUTOLAUNCHAPP=True LAUNCHAPPARGS=".*"$/);
  // Tags balance (a cheap well-formedness check without an XML parser).
  const opens = (WXS_CODE.match(/<[A-Za-z][^>]*[^/]>/g) || []).length;
  const closes = (WXS_CODE.match(/<\/[A-Za-z]+>/g) || []).length;
  assert.equal(opens, closes);
});

test('MSI and NSIS markers land where detectBundleType reads them', () => {
  const files = { 'C:\\Program Files\\Werkschaft\\resources\\bundle-type': 'msi',
    'C:\\Users\\u\\AppData\\Local\\Werkschaft\\resources\\bundle-type': 'nsis' };
  const fake = { readFileSync: (file) => { if (file in files) return files[file]; throw new Error('ENOENT'); }, existsSync: () => false };
  assert.equal(detectBundleType({ platform: 'win32', execPath: 'C:\\Program Files\\Werkschaft\\werkschaft-desktop.exe', fs: fake }), 'msi');
  assert.equal(detectBundleType({ platform: 'win32', execPath: 'C:\\Users\\u\\AppData\\Local\\Werkschaft\\werkschaft-desktop.exe', fs: fake }), 'nsis');
  assert.equal(win.EXE, 'werkschaft-desktop.exe');
});

test('MSI: legacy directory lookup falls back to NSIS and prefers the named MSI value', () => {
  const property = /<Property Id="INSTALLDIR">([\s\S]*?)<\/Property>/.exec(WXS_CODE)[1];
  const searches = [...property.matchAll(/<RegistrySearch\b([^>]+)\/>/g)].map(([, attributes]) =>
    Object.fromEntries([...attributes.matchAll(/(\w+)="([^"]*)"/g)].map(([, key, value]) => [key, value])));
  assert.equal(searches.length, 2);
  assert.deepEqual(searches.map(search => search.Name || ''), ['', 'InstallDir']);
  for (const search of searches) {
    assert.equal(search.Root, 'HKCU');
    assert.equal(search.Key, 'Software\\$(var.Manufacturer)\\$(var.ProductName)');
    assert.equal(search.Type, 'raw');
  }
  // Model AppSearch's last-successful-match behavior using the source order.
  const resolve = (registry) => searches.reduce((dir, search) =>
    registry[search.Name || ''] || dir, 'C:\\Program Files\\Werkschaft');
  assert.equal(resolve({}), 'C:\\Program Files\\Werkschaft');
  assert.equal(resolve({ '': 'D:\\NSIS' }), 'D:\\NSIS');
  assert.equal(resolve({ InstallDir: 'E:\\MSI' }), 'E:\\MSI');
  assert.equal(resolve({ '': 'D:\\NSIS', InstallDir: 'E:\\MSI' }), 'E:\\MSI');
});

test('MSI: legacy product Start Menu folder owns its shortcut and uninstall cleanup', () => {
  assert.match(WXS_CODE, /<Directory Id="ProgramMenuFolder">\s*<Directory Id="ApplicationProgramsFolder" Name="\$\(var\.ProductName\)" \/>\s*<\/Directory>/);
  const folder = /<DirectoryRef Id="ApplicationProgramsFolder">([\s\S]*?)<\/DirectoryRef>/.exec(WXS_CODE)[1];
  assert.match(folder, /<Component Id="ApplicationShortcut"/);
  assert.match(folder, /<Shortcut Id="ApplicationStartMenuShortcut"/);
  assert.match(folder, /<RemoveFolder Id="ApplicationProgramsFolder" On="uninstall" \/>/);
  assert.doesNotMatch(WXS_CODE, /<DirectoryRef Id="ProgramMenuFolder">/);
  assert.equal((WXS_CODE.match(/<RemoveFolder /g) || []).length, 1);
});
