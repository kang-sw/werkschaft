'use strict';
// Exercise the real stage continuations with inert PE files. Only NSIS/WiX
// compilation and the external Authenticode service are simulated.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const crypto = require('node:crypto');
const { execFileSync, spawnSync } = require('node:child_process');
const { NtExecutable, NtExecutableResource, Resource } = require('resedit');
const app = require('../scripts/package-app.cjs');
const win = require('../scripts/package-win.cjs');
const packaging = require('../scripts/package.cjs');
const signing = require('../scripts/package-win-signing.cjs');
const versionInfo = require('../scripts/windows-version-info.cjs');
const { assemble } = require('../scripts/assemble-daemon-input.cjs');
const { validateDaemonRoot } = require('../scripts/daemon-selection.cjs');
const archive = require('../scripts/runtime-archive.cjs');
const { extractZip, zipEntries } = require('../electron/zip-reader.cjs');
const ownership = require('../electron/portable-ownership.cjs');
const minisign = require('../scripts/minisign.cjs');
const release = require('../scripts/release.cjs');
const { layouts, checkReturned } = require('../../scripts/signpath-artifacts.cjs');
const desktop = path.resolve(__dirname, '..');
const tool = path.resolve(desktop, '..');
const repo = path.resolve(tool, '..');
const python = process.env.PYTHON || (process.platform === 'win32' ? 'python' : 'python3');
const sha = bytes => crypto.createHash('sha256').update(bytes).digest('hex');
const pe = () => Buffer.from(NtExecutable.createEmpty(false).generate());
const read = file => fs.readFileSync(file);
function write(file, bytes) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, bytes);
}
function temp(t) {
  const root = fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(), 'sp ')));
  t.after(() => fs.rmSync(root, { recursive: true, force: true, maxRetries: 5 }));
  return root;
}
function childEnv(root) {
  const env = {};
  for (const key of ['PATH', 'SystemRoot', 'SYSTEMROOT', 'COMSPEC', 'PATHEXT', 'PYTHON'])
    if (process.env[key]) env[key] = process.env[key];
  for (const key of ['HOME', 'XDG_CONFIG_HOME', 'XDG_CACHE_HOME', 'XDG_DATA_HOME', 'TMPDIR', 'TMP', 'TEMP']) env[key] = root;
  return env;
}
function pair() {
  return minisign.encodeSecretKey({ seed: crypto.randomBytes(32), id: crypto.randomBytes(8), encrypt: false });
}
function options(phase, f) {
  return { release: true, signpathStage: phase, bundles: [],
    ...(phase === 'prepare' ? { speechAddon: f.addon, electronDist: f.dist } : {}) };
}
function returnSigned(round, root) {
  const returned = path.join(root, `${round}-signed`);
  fs.cpSync(path.join(root, round), returned, { recursive: true });
  for (const name of layouts[round]) fs.appendFileSync(path.join(returned, name), `fixture signed ${round}`);
  checkReturned(round, returned);
  return returned;
}
function fixture(t) {
  const root = temp(t), keys = pair();
  const contract = JSON.parse(read(path.join(repo, 'agents-plugin-wsflow/runtime.json')));
  const version = contract.plugin_version;
  const binary = path.join(root, 'runtime.exe');
  const env = childEnv(root);
  const inventory = execFileSync(python, [path.join(tool, 'scripts/generate-package-assets.py'), '--inventory'], { env });
  // The architecture and embedded inventory are consumed by the real packager.
  write(binary, Buffer.concat([pe(), inventory]));
  versionInfo.stamp(binary, version, 'daemon');
  const stamped = read(binary);
  assert.ok(stamped.includes(inventory));
  fs.appendFileSync(binary, 'fixture runtime Authenticode');
  const signedDaemon = read(binary);
  assert.notDeepEqual(signedDaemon, stamped);
  app.checkArchitecture(binary, 'win32');
  versionInfo.verify(signedDaemon, version, 'daemon');
  execFileSync(python, [path.join(tool, 'scripts/write-runtime-metadata.py'), binary,
    '--version', version, '--source-commit', 'fixture'], { env });
  const daemon = path.join(root, 'daemon');
  const selected = assemble({ binary, out: daemon, platform: 'win32', python });
  assert.equal(selected.metadata.binary_sha256, sha(signedDaemon));
  const addon = path.join(root, 'speech.node');
  const exe = NtExecutable.createEmpty(false), res = NtExecutableResource.from(exe);
  Resource.VersionInfo.create({ lang: 1033, fixedInfo: { fileType: 2 }, strings: [] }).outputToResourceEntries(res.entries);
  res.outputResource(exe);
  write(addon, Buffer.from(exe.generate()));
  const dist = path.join(root, 'electron');
  write(path.join(dist, 'electron.exe'), pe());
  write(path.join(dist, 'version'), app.expectedElectronVersion());
  write(path.join(dist, 'upstream.dll'), 'third-party bytes');
  write(path.join(dist, 'locales/en-US.pak'), 'locale');
  fs.mkdirSync(path.join(root, 'artifacts'));
  Object.assign(env, { WERKSCHAFT_SIGNPATH_DIR: path.join(root, 'stages'),
    WERKSCHAFT_DAEMON_INPUT: daemon, WERKSCHAFT_RELEASE_OUTPUT: path.join(root, 'artifacts/tauri-win32-x64'),
    WERKSCHAFT_EXPECTED_VERSION: version, WERKSCHAFT_UPDATER_PUBLIC_KEY: keys.publicKey,
    WERKSCHAFT_MAKENSIS: 'fixture-makensis' });
  const calls = [], snapshots = {};
  const run = (command, args) => {
    calls.push({ command, args });
    const define = name => args.find(arg => arg.startsWith(`/D${name}=`))?.slice(name.length + 3);
    if (command === 'fixture-makensis') {
      const exported = define('WS_EXPORT_UNINSTALLER'), imported = define('WS_SIGNED_UNINSTALLER');
      assert.ok(!(exported && imported));
      if (exported) {
        snapshots.exported = pe();
        write(exported, snapshots.exported);
      } else {
        assert.ok(imported, 'the second compiler pass must import the signed uninstaller');
        snapshots.uninstaller = read(imported);
        snapshots.nsisExe = read(path.join(define('SOURCE_DIR'), win.EXE));
        snapshots.nsisAddon = read(path.join(define('SOURCE_DIR'), 'resources/native', app.SPEECH_ADDON_FILE));
        snapshots.nsisDaemon = read(path.join(define('SOURCE_DIR'), 'resources/daemon/ws-mcp.exe'));
        const owned = define('UNINSTALL_LIST');
        snapshots.owned = JSON.parse(read(owned + '.json'));
        assert.deepEqual(snapshots.owned, win.ownedEntries(define('SOURCE_DIR')));
      }
      write(define('OUTFILE'), Buffer.concat([pe(), ...(imported ? [snapshots.uninstaller, snapshots.nsisExe, snapshots.nsisAddon] : [])]));
    } else if (command === 'candle') {
      const fragment = fs.readFileSync(args.at(-1), 'utf8');
      const sources = [...fragment.matchAll(/<File\b[^>]*\bSource="([^"]+)"/g)]
        .map(match => match[1].replace(/&quot;/g, '"').replace(/&amp;/g, '&'));
      for (const [key, name] of [['msiExe', win.EXE], ['msiAddon', app.SPEECH_ADDON_FILE], ['msiDaemon', 'ws-mcp.exe']]) {
        const source = sources.find(file => path.basename(file) === name);
        assert.ok(source, `${name} must be in the generated MSI File inventory`);
        snapshots[key] = read(source);
      }
      assert.equal(read(sources.find(file => path.basename(file) === 'bundle-type')).toString(), 'msi');
    } else {
      assert.equal(command, 'light');
      assert.ok(args.includes('-spdb'));
      write(args[args.indexOf('-out') + 1], Buffer.concat([Buffer.from('d0cf11e0a1b11ae1', 'hex'), snapshots.msiExe, snapshots.msiAddon]));
    }
  };
  const f = { root, keys, version, contract, binary, daemon, signedDaemon, addon, dist, env, calls, snapshots };
  f.invoke = (phase, overrides = {}) => signing.buildSignpathStage(options(phase, f),
    { env, platform: 'win32', arch: 'x64', run, ...overrides });
  return f;
}

for (const round of Object.keys(layouts)) {
  test(`${round} SignPath returns require the exact flat, nonempty inventory via API and CLI`, t => {
    const root = temp(t), dir = path.join(root, 'returned');
    const reset = () => {
      fs.rmSync(dir, { recursive: true, force: true });
      for (const name of layouts[round]) write(path.join(dir, name), 'signed');
    };
    const cli = () => spawnSync(process.execPath, [path.join(tool, 'scripts/signpath-artifacts.cjs'), round, dir],
      { env: childEnv(root), encoding: 'utf8' });
    reset();
    assert.deepEqual(checkReturned(round, dir), layouts[round]);
    assert.equal(cli().status, 0);
    for (const defect of ['missing', 'extra', 'empty', 'directory', 'case', 'nested']) {
      reset();
      const first = path.join(dir, layouts[round][0]);
      if (defect === 'missing') fs.rmSync(first);
      if (defect === 'extra') write(path.join(dir, 'extra.exe'), 'extra');
      if (defect === 'empty') write(first, '');
      if (defect === 'directory') { fs.rmSync(first); fs.mkdirSync(first); }
      if (defect === 'case') { const bytes = read(first); fs.rmSync(first); write(path.join(dir, layouts[round][0].toUpperCase()), bytes); }
      if (defect === 'nested') { fs.rmSync(first); write(path.join(dir, 'nested', layouts[round][0]), 'nested'); }
      assert.throws(() => checkReturned(round, dir), /Expected exactly/, defect);
      assert.notEqual(cli().status, 0, defect);
    }
  });
}

test('stage options and production guards refuse invalid invocations before creating a workspace', async t => {
  const root = temp(t), keys = pair();
  const valid = { release: true, signpathStage: 'prepare', speechAddon: path.join(root, 'speech.node') };
  for (const change of [{ release: false }, { signpathStage: 'unknown' }, { bundles: ['nsis'] }, { speechAddon: undefined }])
    assert.throws(() => signing.validateStageOptions({ ...valid, ...change }));
  for (const phase of ['package', 'finish']) for (const name of ['speechAddon', 'electronDist'])
    assert.throws(() => signing.validateStageOptions({ release: true, signpathStage: phase, [name]: 'input' }));
  const env = { WERKSCHAFT_SIGNPATH_DIR: path.join(root, 'stages'), WERKSCHAFT_DAEMON_INPUT: path.join(root, 'daemon'),
    WERKSCHAFT_RELEASE_OUTPUT: path.join(root, 'output'), WERKSCHAFT_EXPECTED_VERSION: '1.2.3',
    WERKSCHAFT_UPDATER_PUBLIC_KEY: keys.publicKey };
  const invoke = overrides => signing.buildSignpathStage(valid, { env, platform: 'win32', arch: 'x64', ...overrides });
  await assert.rejects(invoke({ platform: 'darwin' }), /win32-x64/);
  await assert.rejects(invoke({ arch: 'arm64' }), /win32-x64/);
  for (const name of ['WERKSCHAFT_SIGNPATH_DIR', 'WERKSCHAFT_DAEMON_INPUT', 'WERKSCHAFT_RELEASE_OUTPUT']) {
    for (const value of ['', 'relative']) await assert.rejects(invoke({ env: { ...env, [name]: value } }), /absolute directory/);
  }
  for (const change of [{ WERKSCHAFT_EXPECTED_VERSION: '1.2.3-canary.1' }, { WERKSCHAFT_EVALUATION: '1' },
    { WERKSCHAFT_UPDATER_PUBLIC_KEY: '' }, { TAURI_SIGNING_PRIVATE_KEY: keys.secret }, { TAURI_SIGNING_PRIVATE_KEY_PASSWORD: 'p' }])
    await assert.rejects(invoke({ env: { ...env, ...change } }));
  assert.equal(fs.existsSync(env.WERKSCHAFT_SIGNPATH_DIR), false);
});

test('signed runtime PE survives real selection, assembly, archive extraction and bundled staging', async t => {
  const f = fixture(t);
  const selected = validateDaemonRoot(f.daemon, 'bundled', 'win32');
  assert.deepEqual(read(selected.binary), f.signedDaemon);
  const packed = path.join(f.root, 'runtime.zip');
  archive.packArchive(f.daemon, packed, { platform: 'windows-amd64' });
  await archive.inspectArchive(packed, { platform: 'windows-amd64', version: f.version, mcpProtocol: f.contract.mcp_protocol });
  const extracted = path.join(f.root, 'extracted');
  execFileSync(python, ['-c', 'import sys, zipfile; zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])', packed, extracted],
    { env: childEnv(f.root) });
  assert.deepEqual(read(validateDaemonRoot(extracted, 'bundled', 'win32').binary), f.signedDaemon);
  const staged = packaging.stageDaemonPackage({ input: extracted, platform: 'win32', arch: 'x64' });
  try { assert.deepEqual(read(staged.selected.binary), f.signedDaemon); }
  finally { fs.rmSync(staged.stage, { recursive: true, force: true, maxRetries: 5 }); }
  const originalMetadata = read(f.binary + '.metadata.json');
  const identity = JSON.parse(originalMetadata);
  identity.binary_sha256 = sha(Buffer.from('pre-signing bytes'));
  write(f.binary + '.metadata.json', JSON.stringify(identity));
  assert.throws(() => assemble({ binary: f.binary, out: path.join(f.root, 'stale'), platform: 'win32', python }), /hash mismatch/);
  assert.equal(fs.existsSync(path.join(f.root, 'stale')), false);
  write(f.binary + '.metadata.json', originalMetadata);
  fs.rmSync(f.binary + '.metadata.json');
  assert.throws(() => assemble({ binary: f.binary, out: path.join(f.root, 'missing'), platform: 'win32', python }), /ENOENT/);
  assert.equal(fs.existsSync(path.join(f.root, 'missing')), false);
});

for (const defect of ['addon-type', 'addon-version', 'addon-architecture', 'uninstaller']) {
  test(`package rejects a changed inner ${defect} mismatch before installer compilation`, async t => {
    const f = fixture(t), stages = f.env.WERKSCHAFT_SIGNPATH_DIR;
    await f.invoke('prepare');
    const returned = returnSigned('inner', stages);
    const file = path.join(returned, defect === 'uninstaller' ? 'uninstall.exe' : app.SPEECH_ADDON_FILE);
    if (defect === 'uninstaller') write(file, 'not a PE');
    else if (defect === 'addon-architecture') {
      const bytes = read(file);
      bytes.writeUInt16LE(0xaa64, bytes.readUInt32LE(0x3c) + 4);
      write(file, bytes);
    } else if (defect === 'addon-version') versionInfo.stamp(file, '9.8.7', 'speech');
    else {
      const { exe, res } = versionInfo.resources(read(file));
      const info = Resource.VersionInfo.fromEntries(res.entries)[0];
      info.fixedInfo.fileType = 1;
      info.outputToResourceEntries(res.entries);
      res.outputResource(exe);
      write(file, Buffer.from(exe.generate()));
    }
    const calls = f.calls.length;
    await assert.rejects(f.invoke('package'), {
      'addon-type': /file type/,
      'addon-version': /version differs/,
      'addon-architecture': /win32-x64 PE/,
      uninstaller: /Not a Windows executable/,
    }[defect]);
    assert.equal(f.calls.length, calls);
    assert.equal(fs.existsSync(path.join(stages, 'outer')), false);
    assert.equal(JSON.parse(read(path.join(stages, 'state.json'))).phase, 'prepared');
    assert.deepEqual(read(path.join(f.daemon, 'ws-mcp.exe')), f.signedDaemon);
  });
}

test('prepare cleans its owned workspace when the compiler omits the extracted uninstaller', async t => {
  const f = fixture(t);
  const run = (command, args) => {
    assert.equal(command, 'fixture-makensis');
    const out = args.find(arg => arg.startsWith('/DOUTFILE=')).slice('/DOUTFILE='.length);
    write(out, pe());
  };
  await assert.rejects(f.invoke('prepare', { run }), /ENOENT/);
  assert.equal(fs.existsSync(f.env.WERKSCHAFT_SIGNPATH_DIR), false);
  assert.equal(fs.existsSync(f.env.WERKSCHAFT_RELEASE_OUTPUT), false);
  assert.deepEqual(read(path.join(f.daemon, 'ws-mcp.exe')), f.signedDaemon);
});

test('prepare/package/finish preserve signed inner bytes through both installers, portable ownership and final Minisign release', async t => {
  const f = fixture(t), stages = f.env.WERKSCHAFT_SIGNPATH_DIR;
  await assert.rejects(f.invoke('package'), /ENOENT/);
  const addonBefore = read(f.addon), upstream = read(path.join(f.dist, 'upstream.dll'));
  const prepared = await f.invoke('prepare');
  assert.equal(JSON.parse(read(path.join(stages, 'state.json'))).phase, 'prepared');
  assert.deepEqual(checkReturned('inner', prepared.inner), layouts.inner);
  assert.deepEqual(read(path.join(prepared.inner, 'uninstall.exe')), f.snapshots.exported);
  assert.equal(fs.existsSync(path.join(stages, 'work/uninstaller-generator.exe')), false);
  assert.deepEqual(read(f.addon), addonBefore);
  const treeAddon = path.join(prepared.tree, 'resources/native', app.SPEECH_ADDON_FILE);
  versionInfo.verify(read(treeAddon), f.version, 'speech');
  assert.equal(Resource.VersionInfo.fromEntries(versionInfo.resources(read(treeAddon)).res.entries)[0].fixedInfo.fileType, 2);
  await assert.rejects(f.invoke('prepare'), /EEXIST/);
  for (const change of [{ WERKSCHAFT_EXPECTED_VERSION: '9.8.7' },
    { WERKSCHAFT_DAEMON_INPUT: path.join(f.root, 'other-daemon') },
    { WERKSCHAFT_RELEASE_OUTPUT: path.join(f.root, 'other-output') },
    { WERKSCHAFT_UPDATER_PUBLIC_KEY: pair().publicKey }])
    await assert.rejects(f.invoke('package', { env: { ...f.env, ...change } }), /workspace/);
  await assert.rejects(f.invoke('finish'), /workspace/);
  const inner = returnSigned('inner', stages);
  // Invalid returns fail before the prepared tree or compiler is touched.
  for (const defect of ['missing', 'extra', 'unchanged']) {
    const file = path.join(inner, layouts.inner[1]), bytes = read(file), calls = f.calls.length;
    if (defect === 'missing') fs.rmSync(file);
    if (defect === 'extra') write(path.join(inner, 'ws-mcp.exe'), f.signedDaemon);
    if (defect === 'unchanged') write(file, read(path.join(prepared.inner, layouts.inner[1])));
    await assert.rejects(f.invoke('package'), defect === 'unchanged' ? /unchanged artifact/ : /Expected exactly/);
    assert.equal(f.calls.length, calls);
    write(file, bytes);
    fs.rmSync(path.join(inner, 'ws-mcp.exe'), { force: true });
  }
  // Do not accept a version-correct but different original daemon after prepare.
  fs.appendFileSync(path.join(f.daemon, 'ws-mcp.exe'), 'changed original');
  await assert.rejects(f.invoke('package'), /Packaged daemon differs/);
  write(path.join(f.daemon, 'ws-mcp.exe'), f.signedDaemon);
  const packaged = await f.invoke('package');
  assert.equal(JSON.parse(read(path.join(stages, 'state.json'))).phase, 'packaged');
  checkReturned('outer', packaged.outer);
  for (const [name, snapshots] of [[win.EXE, ['nsisExe', 'msiExe']], [app.SPEECH_ADDON_FILE, ['nsisAddon', 'msiAddon']]])
    for (const snapshot of snapshots) {
      const signed = read(path.join(inner, name));
      assert.deepEqual(f.snapshots[snapshot], signed);
      const installer = path.join(packaged.outer, layouts.outer[snapshot.startsWith('nsis') ? 0 : 1]);
      assert.ok(read(installer).includes(signed), `${snapshot} in compiler output`);
    }
  assert.deepEqual(f.snapshots.uninstaller, read(path.join(inner, 'uninstall.exe')));
  for (const snapshot of ['nsisDaemon', 'msiDaemon']) assert.deepEqual(f.snapshots[snapshot], f.signedDaemon);
  assert.deepEqual(read(path.join(prepared.tree, 'upstream.dll')), upstream);
  assert.deepEqual(read(path.join(prepared.tree, 'resources/daemon/ws-mcp.exe')), f.signedDaemon);
  assert.equal(f.calls.filter(call => call.command === 'fixture-makensis').length, 2);
  assert.equal(f.calls.filter(call => call.command === 'candle').length, 1);
  assert.equal(f.calls.filter(call => call.command === 'light').length, 1);
  const portableBytes = read(packaged.portable), extracted = path.join(f.root, 'portable-extracted');
  fs.mkdirSync(extracted);
  const entries = zipEntries(portableBytes);
  assert.ok(entries.every(entry => entry.parts[0] === 'Werkschaft'));
  await extractZip(portableBytes, extracted, { topLevel: 'Werkschaft' });
  const portable = path.join(extracted, 'Werkschaft');
  for (const [relative, expected] of [[win.EXE, read(path.join(inner, win.EXE))],
    ['resources/native/' + app.SPEECH_ADDON_FILE, read(path.join(inner, app.SPEECH_ADDON_FILE))],
    ['resources/daemon/ws-mcp.exe', f.signedDaemon]]) assert.deepEqual(read(path.join(portable, relative)), expected);
  const files = ownership.parseOwnership(read(path.join(portable, 'resources/portable-owned.json')).toString());
  assert.deepEqual(files, archive.walk(portable).filter(item => !item.dir).map(item => item.rel).sort());
  assert.ok(files.every(file => !file.includes('\\')));
  assert.equal(files.includes('uninstall.exe'), false);
  assert.equal(fs.existsSync(path.join(portable, 'portable-data')), false);
  for (const name of ['bundle-type', 'portable-owned.json']) assert.equal(fs.existsSync(path.join(prepared.tree, 'resources', name)), false);
  const staged = path.join(f.root, 'incoming');
  fs.cpSync(portable, staged, { recursive: true });
  const plan = await ownership.preflightPortable({ execPath: path.join(portable, win.EXE), userData: path.join(f.root, 'user') });
  assert.deepEqual(await ownership.checkIncoming({ ...plan, staged }), files);

  f.env.TAURI_SIGNING_PRIVATE_KEY = f.keys.secret;
  await assert.rejects(f.invoke('package'), /Only SignPath finish/);
  const outer = returnSigned('outer', stages);
  for (const defect of ['missing', 'extra', 'unchanged']) {
    const file = path.join(outer, layouts.outer[1]), bytes = read(file);
    if (defect === 'missing') fs.rmSync(file);
    if (defect === 'extra') write(path.join(outer, 'unexpected.exe'), 'extra');
    if (defect === 'unchanged') write(file, read(path.join(packaged.outer, layouts.outer[1])));
    await assert.rejects(f.invoke('finish'), defect === 'unchanged' ? /unchanged artifact/ : /Expected exactly/);
    assert.equal(fs.existsSync(f.env.WERKSCHAFT_RELEASE_OUTPUT), false);
    write(file, bytes);
    fs.rmSync(path.join(outer, 'unexpected.exe'), { force: true });
  }
  const finished = await f.invoke('finish');
  assert.equal(JSON.parse(read(path.join(stages, 'state.json'))).phase, 'finished');
  const names = release.payloadNames('win32');
  assert.deepEqual(fs.readdirSync(finished.output).sort(), [...names, ...names.map(name => name + '.sig'), 'platform.json'].sort());
  for (const name of layouts.outer) assert.deepEqual(read(path.join(finished.output, name)), read(path.join(outer, name)));
  assert.deepEqual(read(path.join(finished.output, path.basename(packaged.portable))), portableBytes);
  await assert.rejects(f.invoke('finish'), /workspace/);

  // Other platforms supply inert payloads to the actual cross-platform combiner.
  const input = path.dirname(finished.output), keys = packaging.releaseKeys(f.env);
  for (const platform of ['darwin', 'linux']) {
    const dir = path.join(input, `tauri-${platform}-${release.PLATFORMS[platform].arch}`);
    for (const name of release.payloadNames(platform)) write(path.join(dir, name), `fixture ${name}`);
    await packaging.signRelease(dir, platform, f.version, keys);
  }
  const combined = path.join(f.root, 'combined');
  const cli = args => spawnSync(process.execPath, [path.join(desktop, 'scripts/release.cjs'), ...args,
    '--version', f.version], { env: f.env, encoding: 'utf8' });
  const combine = cli(['--input', input, '--output', combined]);
  assert.equal(combine.status, 0, combine.stderr);
  const verify = () => cli(['--verify', '--input', combined]);
  assert.equal(verify().status, 0);
  const sums = Object.fromEntries(read(path.join(combined, release.CHECKSUMS)).toString().trim().split('\n')
    .map(line => { const [digest, name] = line.split('  '); return [name, digest]; }));
  assert.deepEqual(Object.keys(sums).sort(), fs.readdirSync(combined).filter(name => name !== release.CHECKSUMS).sort());
  assert.ok(Object.keys(sums).includes('werkschaft-tauri-update.json'));
  assert.ok(names.every(name => Object.hasOwn(sums, name + '.sig')));
  for (const [name, digest] of Object.entries(sums)) assert.equal(sha(read(path.join(combined, name))), digest);
  for (const name of [...names, names[0] + '.sig', 'werkschaft-tauri-update.json']) {
    const file = path.join(combined, name), original = read(file);
    fs.appendFileSync(file, 'post-Minisign mutation');
    assert.notEqual(verify().status, 0, name);
    write(file, original);
  }
  assert.equal(verify().status, 0);
});
