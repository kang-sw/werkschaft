'use strict';
// Windows-only native harness for installer/bridge.nsi, runnable only as
// the standalone `node test/bridge-native.cjs` on Windows (makensis via
// scripts/package-win.cjs findMakensis; suiteBudgetMs bounds every child).
// It is deliberately not invoked by test/bridge-transaction.test.cjs or
// `npm test`, which need no native tools on other hosts.
// It generates each variant from the REAL bridge.nsi with narrow asserted
// substitutions and the REAL generated owned-entry list (package-win.cjs
// over a fixture payload shaped like the packaged tree), compiles it with
// the production nsisArgs, and runs passive/silent installs plus a
// synchronous uninstall against one fixture install root under mkdtemp.
// Isolation: InstallDir is the fixture root (InstallDirRegKey dropped, no
// /D ever passed), HKCU writes and shortcut creation/deletion are dropped
// or stubbed, AppRunning/taskkill and LaunchApp are stubbed, the fixture
// root is forced into $INSTDIR at the start of both sections, and
// /REBOOTOK instructions are stripped, so nothing touches the real user
// registry, shortcuts, shell or processes and no privileged (pending
// reboot) registration can happen; the installer runs unelevated
// (RequestExecutionLevel user, unchanged). Faults are injected only by
// asserted substitutions: a file squatting on the staged resources
// directory (real File write failure), an Abort before File (true NSIS
// engine-abort control flow), and per-entry faults in the install and
// restore macros. Limits: only the compile-plus-filesystem/exit-code
// behaviour is exercised natively; production registry/shortcut and
// /REBOOTOK paths are covered statically by bridge-transaction.test.cjs
// and bridge-nsh.test.cjs, not here. Committed-backup lock contention is
// exercised natively by running a copy of node.exe as the backup's
// werkschaft-desktop.exe (image-locked) for next-install and uninstall
// sweeps, plus a handle-held install lock during uninstall. On
// non-Windows hosts requiring this module only exposes
// construction/catalog helpers and runs nothing.
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const win = require('../scripts/package-win.cjs');
const { suiteBudgetMs } = require('../../internal/wstestutil/js/testwait.cjs');

const DESKTOP = path.resolve(__dirname, '..');
const BRIDGE = path.join(DESKTOP, 'installer', 'bridge.nsi');
const VERSION = '0.56.0-canary.3';
const PROCESS_TIMEOUT_MS = suiteBudgetMs();
const VARIANTS = ['base', 'obstacle', 'engine-abort', 'rollback', 'restore-fault'];
const LOCK_NAME = '.werkschaft-install.lock';
const COMMIT_NAME = '.werkschaft-committed';

function codeLines(src) {
  return src.split(/\r?\n/).map(line => line.trim()).filter(line => line && !line.startsWith(';'));
}

function mustReplaceRe(src, re, to, label) {
  const found = src.match(new RegExp(re.source, 'g'));
  assert.equal(found ? found.length : 0, 1, 'transform ' + label + ': expected exactly 1 match');
  return src.replace(re, () => to);
}

function mustDropLines(src, re, label, expected) {
  const lines = src.split(/\r?\n/);
  const kept = lines.filter(line => !re.test(line));
  assert.equal(lines.length - kept.length, expected, 'transform ' + label + ': expected to drop ' + expected + ' line(s)');
  return kept.join('\n');
}

function transformBridgeSource(source, opts) {
  const variant = opts.variant;
  const installRoot = opts.installRoot;
  assert.ok(VARIANTS.indexOf(variant) >= 0, 'unknown variant ' + variant);
  assert.ok(typeof installRoot === 'string' && installRoot.length > 0 && !/["\r\n$]/.test(installRoot),
    'fixture install root must be a plain path without quotes, line breaks or $ (NSIS interpolation)');
  // Normalize CRLF/CR sources up front so every asserted substitution
  // below sees LF text regardless of the checked-out line endings.
  let s = source.replace(/\r\n?/g, '\n');
  s = mustReplaceRe(s, /!define TAURI_INSTDIR "\$LOCALAPPDATA\\\$\{PRODUCTNAME\}"/,
    '!define TAURI_INSTDIR "' + installRoot + '"', 'fixture InstallDir');
  // Force the exact baked root as the first statement of both sections:
  // InstallDir alone is not enough once NSIS derives $INSTDIR from the
  // uninstaller location or the `_?=` argument at runtime.
  const forcedRoot = '  StrCpy $INSTDIR "' + installRoot + '"';
  s = mustReplaceRe(s, /Section "Install"\n/, 'Section "Install"\n' + forcedRoot + '\n',
    'force fixture root in Install section');
  s = mustReplaceRe(s, /Section "Uninstall"\n/, 'Section "Uninstall"\n' + forcedRoot + '\n',
    'force fixture root in Uninstall section');
  s = mustDropLines(s, /^\s*InstallDirRegKey\s/, 'drop InstallDirRegKey', 1);
  s = mustDropLines(s, /^\s*WriteReg(Str|DWORD)\s/, 'drop registry writes', 12);
  s = mustDropLines(s, /^\s*DeleteReg(Key|Value)\s/, 'drop registry deletes', 4);
  s = mustReplaceRe(s, /!macro CreateAppShortcut LINK\n  CreateShortcut[^\n]*\n  !insertmacro SetLnkAppUserModelId "\$\{LINK\}"\n!macroend/,
    '!macro CreateAppShortcut LINK\n  ; fixture harness: shortcut creation suppressed\n!macroend', 'stub CreateAppShortcut');
  s = mustDropLines(s, /^\s*Delete "\$SMPROGRAMS\\\$\{PRODUCTNAME\}\.lnk"/, 'drop start-menu shortcut delete', 1);
  s = mustDropLines(s, /^\s*Delete "\$DESKTOP\\\$\{PRODUCTNAME\}\.lnk"/, 'drop desktop shortcut delete', 1);
  s = mustReplaceRe(s, /\$\{If\} \$\{FileExists\} "\$DESKTOP\\\$\{PRODUCTNAME\}\.lnk"/,
    '${If} ${FileExists} "$INSTDIR\\${PRODUCTNAME}.lnk"', 'fixture shortcut existence check');
  s = mustReplaceRe(s, /  Exec '"\$INSTDIR\\\$\{MAINBINARYNAME\}" \$LaunchArgs'/,
    '  DetailPrint "Werkschaft fixture: relaunch suppressed"', 'suppress app relaunch');
  s = mustReplaceRe(s, /  nsExec::ExecToStack[^\n]*\n  Pop \$R8\n  Pop \$R7\n  \$\{If\} \$R8 == "0"\n    StrCpy \$R9 1\n  \$\{Else\}\n    StrCpy \$R9 0\n  \$\{EndIf\}/,
    '  StrCpy $R9 0', 'stub AppRunning');
  s = mustReplaceRe(s, /    nsExec::Exec[^\n]*\n    Pop \$R8/, '    StrCpy $R8 0', 'stub taskkill');
  s = mustReplaceRe(s, /      Delete \/REBOOTOK "\$WSCheckPath"/, '      Delete "$WSCheckPath"', 'strip Delete /REBOOTOK');
  s = mustReplaceRe(s, /          RMDir \/r \/REBOOTOK "\$WSCheckPath"/, '          RMDir /r "$WSCheckPath"', 'strip RMDir /REBOOTOK');
  const stagingRe = /  ClearErrors\n  File \/r "\$\{SOURCE_DIR\}\\\*"/;
  const stagingTail = '\n  File /r "${SOURCE_DIR}\\*"';
  if (variant === 'obstacle') {
    const insert = '  ClearErrors\n' +
      '  ; fixture obstacle: squat on the staged resources directory so File /r cannot write it\n' +
      '  FileOpen $R9 "$WSStageDir\\resources" w\n' +
      '  ${IfNot} ${Errors}\n' +
      '    FileClose $R9\n' +
      '  ${EndIf}\n' +
      '  ClearErrors';
    s = mustReplaceRe(s, stagingRe, insert + stagingTail, 'extraction obstacle');
  } else if (variant === 'engine-abort') {
    s = mustReplaceRe(s, stagingRe,
      '  ClearErrors\n  Abort "fixture engine abort during staging"' + stagingTail, 'engine abort');
  }
  if (variant === 'rollback' || variant === 'restore-fault') {
    s = mustReplaceRe(s, /!macro WS_INSTALL_ONE NAME KIND SOURCE\n  StrCpy \$WSActionFlag 0/,
      '!macro WS_INSTALL_ONE NAME KIND SOURCE\n  StrCpy $WSActionFlag 0\n' +
      '  ; fixture rollback: staged resources vanish after earlier entries moved in\n' +
      '  ${If} "${NAME}" == "resources"\n' +
      '    RMDir /r "$WSStageDir\\${NAME}"\n' +
      '  ${EndIf}', 'install fault');
  }
  if (variant === 'restore-fault') {
    s = mustReplaceRe(s, /!macro WS_RESTORE_ONE NAME KIND SOURCE\n  StrCpy \$WSCheckPath "\$WSBackupDir\\\$\{NAME\}"/,
      '!macro WS_RESTORE_ONE NAME KIND SOURCE\n' +
      '  ; fixture restore obstacle: squat on the restore destination\n' +
      '  ${If} "${NAME}" == "resources"\n' +
      '    FileOpen $R9 "$INSTDIR\\${NAME}" w\n' +
      '    ${IfNot} ${Errors}\n' +
      '      FileClose $R9\n' +
      '    ${EndIf}\n' +
      '    ClearErrors\n' +
      '  ${EndIf}\n' +
      '  StrCpy $WSCheckPath "$WSBackupDir\\${NAME}"', 'restore fault');
  }
  const code = codeLines(s).join('\n');
  const forbidden = [/\$LOCALAPPDATA/, /InstallDirRegKey/, /\bWriteReg(?:Str|DWORD)\b/,
    /\bDeleteReg(?:Key|Value)\b/, /nsExec::/, /taskkill/, /tasklist/, /\/REBOOTOK/, /^Exec\s/m];
  for (const re of forbidden) assert.ok(!re.test(code), 'transformed source still contains ' + re);
  assert.ok(code.indexOf('RequestExecutionLevel user') >= 0, 'installer must stay unelevated');
  assert.deepEqual(codeLines(s).filter(line => line.indexOf('!define TAURI_INSTDIR ') === 0),
    ['!define TAURI_INSTDIR "' + installRoot + '"'], 'exactly one fixture InstallDir define');
  assert.deepEqual(codeLines(s).filter(line => line.indexOf('InstallDir "') === 0),
    ['InstallDir "${TAURI_INSTDIR}"'], 'InstallDir uses the fixture define');
  assert.equal(codeLines(s).filter(line => line === forcedRoot.trim()).length, 2,
    'both sections force the exact baked root');
  const macroAt = s.indexOf('!macro CreateAppShortcut LINK');
  assert.ok(macroAt >= 0 && !/CreateShortcut/.test(s.slice(macroAt, s.indexOf('!macroend', macroAt))),
    'CreateAppShortcut macro must be stubbed');
  return s;
}

function write(root, rel, data) {
  const target = path.join(root, ...rel.split('/'));
  fs.mkdirSync(path.dirname(target), { recursive: true });
  fs.writeFileSync(target, data);
  return target;
}

// Fixture payload shaped like the packaged win-unpacked tree: the current
// entries package-win would ship, deliberately without bundle-type (the
// installer writes it) and without a top-level daemon directory (so the
// generated owned list carries daemon as a legacy entry).
function makePayload(dir) {
  write(dir, 'werkschaft-desktop.exe', 'NEW-EXE\n');
  write(dir, 'ffmpeg.dll', 'NEW-DLL\n');
  write(dir, 'version', 'NEW-VERSION\n');
  write(dir, 'locales/en-US.pak', 'NEW-PAK\n');
  write(dir, 'resources/app/main.txt', 'NEW-APP\n');
  const icon = path.join(DESKTOP, 'icons', 'icon.ico');
  write(dir, 'resources/app/icons/icon.ico',
    fs.existsSync(icon) ? fs.readFileSync(icon) : 'ICON\n');
  write(dir, 'resources/daemon/ws-mcp.exe', 'NEW-DAEMON\n');
}

function seedOldInstall(root) {
  write(root, 'werkschaft-desktop.exe', 'OLD-EXE\n');
  write(root, 'ffmpeg.dll', 'OLD-DLL\n');
  write(root, 'version', 'OLD-VERSION\n');
  write(root, 'locales/en-US.pak', 'OLD-PAK\n');
  write(root, 'resources/app/main.txt', 'OLD-APP\n');
  write(root, 'resources/bundle-type', 'OLD-MARKER\n');
  write(root, 'resources/daemon/ws-mcp.exe', 'OLD-DAEMON\n');
  write(root, 'resources/old-only.txt', 'OLD-ONLY\n');
  write(root, 'daemon/legacy.txt', 'LEGACY-DAEMON\n');
  write(root, 'uninstall.exe', 'OLD-UNINSTALLER\n');
  write(root, 'user-notes.txt', 'KEEP-ME\n');
  write(root, 'custom-data/keep.bin', 'KEEP-BIN\n');
}

function seedBackup(root, name, opts) {
  const o = opts || {};
  write(root, name + '/ffmpeg.dll', 'STALE-DLL\n');
  write(root, name + '/resources/app/stale.txt', 'STALE\n');
  if (o.marker !== false) write(root, name + '/' + COMMIT_NAME, o.markerContent || name);
  if (o.unknown) write(root, name + '/user-keep.txt', 'KEEP-IN-BACKUP\n');
}

function buildHarness(base) {
  assert.ok(typeof base === 'string' && base.length > 0, 'base directory required');
  const sourceDir = path.join(base, 'payload');
  makePayload(sourceDir);
  const entries = win.ownedEntries(sourceDir);
  const nshPath = path.join(base, 'uninstall-list.nsh');
  fs.writeFileSync(nshPath, win.uninstallListNsh(sourceDir), 'utf8');
  fs.writeFileSync(nshPath + '.json', win.uninstallListJson(sourceDir), 'utf8');
  const installRoot = path.join(base, 'install', 'Werkschaft');
  const prod = fs.readFileSync(BRIDGE, 'utf8');
  const scripts = {};
  for (const variant of VARIANTS) {
    const scriptPath = path.join(base, 'bridge-' + variant + '.nsi');
    fs.writeFileSync(scriptPath, transformBridgeSource(prod, { installRoot, variant }), 'utf8');
    scripts[variant] = scriptPath;
  }
  return { base, sourceDir, entries, nshPath, jsonPath: nshPath + '.json', installRoot, scripts };
}

function spawnCollect(file, args, spawnOpts) {
  return new Promise((resolve, reject) => {
    const child = spawn(file, args, spawnOpts);
    let stdout = '';
    let stderr = '';
    child.stdout.on('data', chunk => { stdout += chunk; });
    child.stderr.on('data', chunk => { stderr += chunk; });
    child.on('error', reject);
    child.on('close', (code, signal) => resolve({ code, signal, stdout, stderr }));
  });
}

const STDIO_CAPTURE = ['ignore', 'pipe', 'pipe'];

// makensis and the generated setup exes use Node's default quoting, so
// paths with spaces (Program Files (x86), icon, source, fixture root)
// survive verbatim in argv0 and every argument.
function runProcess(exe, args) {
  return spawnCollect(exe, args, { timeout: PROCESS_TIMEOUT_MS, stdio: STDIO_CAPTURE });
}

// Uninstall only: NSIS `_?=` must remain the final raw, unquoted
// remainder of the command line (it consumes everything after it,
// spaces included), so this copy runs with windowsVerbatimArguments and
// a manually quoted argv0 for its own possibly-spaced path.
function runUninstallProcess(exe, args) {
  return spawnCollect('"' + exe + '"', args,
    { windowsVerbatimArguments: true, timeout: PROCESS_TIMEOUT_MS, stdio: STDIO_CAPTURE });
}

async function bounded(promise, label) {
  let timer = null;
  const killer = new Promise((unused, reject) => {
    timer = setTimeout(() => reject(new Error(label + ': exceeded the suiteBudgetMs process bound')), PROCESS_TIMEOUT_MS);
  });
  try { return await Promise.race([promise, killer]); } finally { clearTimeout(timer); }
}

// Bounded cleanup for every fixture holder process, on success and on
// assertion failure alike (callers invoke this from `finally`).
async function stopChild(child, label) {
  if (child.exitCode === null && child.signalCode === null) {
    child.kill();
    await bounded(once(child, 'close'), label);
  }
}

// Causal IPC ready wait: resolves only on the child's actual message and
// rejects promptly if the child errors or exits first.
function waitForMessage(child, label) {
  return new Promise((resolve, reject) => {
    const cleanup = () => {
      child.off('message', onMessage);
      child.off('exit', onExit);
      child.off('error', onError);
    };
    const onMessage = (message) => { cleanup(); resolve(message); };
    const onExit = (code, signal) => {
      cleanup();
      reject(new Error(label + ': child exited before ready (code ' + code + ', signal ' + signal + ')'));
    };
    const onError = (err) => { cleanup(); reject(err); };
    child.on('message', onMessage);
    child.on('exit', onExit);
    child.on('error', onError);
  });
}

// Handle-held install lock: an empty lock file kept open by a live child
// whose stdout 'ready' line is the causal barrier before the installer runs.
async function spawnLockHolder(lockPath) {
  fs.writeFileSync(lockPath, '');
  const script = "const fs=require('fs'); fs.openSync(process.env.WS_BRIDGE_FIXTURE_LOCK,'r+');" +
    "process.stdout.write('ready\\n'); process.stdin.resume();";
  const holder = spawn(process.execPath, ['-e', script], {
    stdio: ['pipe', 'pipe', 'pipe'],
    env: { ...process.env, WS_BRIDGE_FIXTURE_LOCK: lockPath },
  });
  try {
    await bounded(once(holder.stdout, 'data'), 'lock holder ready');
  } catch (err) {
    await stopChild(holder, 'lock holder cleanup').catch(() => {});
    throw err;
  }
  return holder;
}

// Image-locked owned file inside a committed backup: a temporary COPY of
// node.exe named werkschaft-desktop.exe, run with an IPC 'ready' message
// as the causal barrier, so NSIS Delete of that path must fail while it
// runs. Returns the child plus the retained-file identity to assert on.
async function spawnLockedBackupExe(ctx, backupName) {
  seedBackup(ctx.root, backupName, {});
  const exePath = path.join(ctx.root, backupName, 'werkschaft-desktop.exe');
  const size = fs.statSync(process.execPath).size;
  fs.copyFileSync(process.execPath, exePath);
  const child = spawn(exePath, ['-e', "process.send('ready');process.stdin.resume();"], {
    stdio: ['pipe', 'pipe', 'pipe', 'ipc'],
  });
  try {
    const message = await bounded(waitForMessage(child, 'locked backup exe'), 'locked backup exe ready');
    assert.equal(message, 'ready');
  } catch (err) {
    await stopChild(child, 'locked backup exe cleanup').catch(() => {});
    throw err;
  }
  return { child, exePath, size, dir: path.join(ctx.root, backupName) };
}

async function compileVariant(h, variant, outFile) {
  const args = win.nsisArgs({
    source: h.sourceDir, outFile, version: VERSION, uninstallList: h.nshPath,
    icon: path.join(DESKTOP, 'icons', 'icon.ico'), script: h.scripts[variant],
  });
  const r = await runProcess(win.findMakensis(), args);
  assert.equal(r.code, 0, 'makensis failed for ' + variant + ': ' + r.stdout + r.stderr);
  win.verifyInstaller(outFile, 'nsis');
}

function text(root, rel) { return fs.readFileSync(path.join(root, ...rel.split('/')), 'utf8'); }
function expectText(root, rel, expected) { assert.equal(text(root, rel), expected, rel); }
function backupDirs(root) {
  if (!fs.existsSync(root)) return [];
  return fs.readdirSync(root).filter(name => /^\.old-\d+-\d+-\d+$/.test(name)).sort();
}
function expectNoLock(root) {
  assert.ok(!fs.existsSync(path.join(root, LOCK_NAME)), 'lock file must be released');
}
function expectOldIntact(root) {
  expectText(root, 'werkschaft-desktop.exe', 'OLD-EXE\n');
  expectText(root, 'ffmpeg.dll', 'OLD-DLL\n');
  expectText(root, 'version', 'OLD-VERSION\n');
  expectText(root, 'locales/en-US.pak', 'OLD-PAK\n');
  expectText(root, 'resources/app/main.txt', 'OLD-APP\n');
  expectText(root, 'resources/bundle-type', 'OLD-MARKER\n');
  expectText(root, 'daemon/legacy.txt', 'LEGACY-DAEMON\n');
  expectText(root, 'uninstall.exe', 'OLD-UNINSTALLER\n');
  expectText(root, 'user-notes.txt', 'KEEP-ME\n');
  expectText(root, 'custom-data/keep.bin', 'KEEP-BIN\n');
}
function expectNewInstall(root, entries) {
  expectText(root, 'werkschaft-desktop.exe', 'NEW-EXE\n');
  expectText(root, 'ffmpeg.dll', 'NEW-DLL\n');
  expectText(root, 'version', 'NEW-VERSION\n');
  expectText(root, 'locales/en-US.pak', 'NEW-PAK\n');
  expectText(root, 'resources/app/main.txt', 'NEW-APP\n');
  expectText(root, 'resources/daemon/ws-mcp.exe', 'NEW-DAEMON\n');
  expectText(root, 'resources/bundle-type', 'nsis');
  assert.deepEqual(JSON.parse(text(root, 'resources/installer-owned.json')), entries);
  const head = fs.readFileSync(path.join(root, 'uninstall.exe'));
  assert.equal(head.subarray(0, 2).toString('latin1'), 'MZ', 'generated uninstaller');
}
function expectStageRetained(root) {
  const dirs = backupDirs(root);
  assert.equal(dirs.length, 1, 'one retained backup directory');
  assert.ok(fs.existsSync(path.join(root, dirs[0], '.stage')), 'incomplete staging retained');
  assert.ok(!fs.existsSync(path.join(root, dirs[0], COMMIT_NAME)), 'no commit marker');
  return dirs[0];
}
function expectStagedFailure(ctx, r, passive) {
  if (passive) assert.equal(r.code, 2, 'passive failure exit code');
  else assert.ok(r.code !== null && r.code !== 0, 'silent failure exit code (got ' + r.code + ')');
  expectOldIntact(ctx.root);
  expectStageRetained(ctx.root);
  expectNoLock(ctx.root);
}
function expectOwnedUninstalled(root) {
  for (const rel of ['werkschaft-desktop.exe', 'ffmpeg.dll', 'version', 'uninstall.exe', 'resources', 'locales']) {
    assert.ok(!fs.existsSync(path.join(root, rel)), rel + ' removed by uninstall');
  }
}
// The image-locked exe and its commit marker survive the sweep (the
// stripped /REBOOTOK registration is the failed-registration
// approximation), while every unlocked owned sibling is actually gone.
function expectLockedBackupRetained(locked, backupName) {
  assert.ok(fs.existsSync(locked.exePath), 'locked owned exe retained');
  assert.equal(fs.statSync(locked.exePath).size, locked.size, 'actual locked exe retained intact');
  expectText(locked.dir, COMMIT_NAME, backupName);
  assert.ok(!fs.existsSync(path.join(locked.dir, 'ffmpeg.dll')), 'unlocked owned dll swept from committed backup');
  assert.ok(!fs.existsSync(path.join(locked.dir, 'resources')), 'unlocked owned resources swept from committed backup');
}

const SCENARIOS = [
  { name: 'fresh-install', variant: 'base', mode: 'passive' },
  { name: 'mixed-legacy-upgrade', variant: 'base', mode: 'passive' },
  { name: 'obstacle-passive', variant: 'obstacle', mode: 'passive' },
  { name: 'obstacle-silent', variant: 'obstacle', mode: 'silent' },
  { name: 'engine-abort-passive', variant: 'engine-abort', mode: 'passive' },
  { name: 'engine-abort-silent', variant: 'engine-abort', mode: 'silent' },
  { name: 'rollback-partial-move', variant: 'rollback', mode: 'passive' },
  { name: 'failed-restore-retention', variant: 'restore-fault', mode: 'passive' },
  { name: 'lock-nonempty', variant: 'base', mode: 'passive' },
  { name: 'lock-held', variant: 'base', mode: 'passive' },
  { name: 'lock-held-uninstall', variant: 'base', mode: 'silent' },
  { name: 'committed-sweep-next-install', variant: 'base', mode: 'passive' },
  { name: 'committed-sweep-uninstall', variant: 'base', mode: 'silent' },
  { name: 'committed-locked-next-install', variant: 'base', mode: 'passive' },
  { name: 'committed-locked-uninstall', variant: 'base', mode: 'silent' },
];

const runners = {
  'fresh-install': async (ctx) => {
    ctx.reset();
    const r = await ctx.install('base', ['/P']);
    assert.equal(r.code, 0, 'fresh install exit');
    expectNewInstall(ctx.root, ctx.h.entries);
    assert.deepEqual(backupDirs(ctx.root), []);
    expectNoLock(ctx.root);
    assert.ok(!fs.existsSync(path.join(ctx.root, 'daemon')), 'no legacy daemon created');
  },
  'mixed-legacy-upgrade': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    const r = await ctx.install('base', ['/P', '/UPDATE', '/R']);
    assert.equal(r.code, 0, 'mixed upgrade exit');
    expectNewInstall(ctx.root, ctx.h.entries);
    assert.ok(!fs.existsSync(path.join(ctx.root, 'daemon')), 'legacy daemon retired');
    expectText(ctx.root, 'user-notes.txt', 'KEEP-ME\n');
    expectText(ctx.root, 'custom-data/keep.bin', 'KEEP-BIN\n');
    assert.deepEqual(backupDirs(ctx.root), []);
    expectNoLock(ctx.root);
  },
  'obstacle-passive': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    expectStagedFailure(ctx, await ctx.install('obstacle', ['/P']), true);
  },
  'obstacle-silent': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    expectStagedFailure(ctx, await ctx.install('obstacle', ['/S']), false);
  },
  'engine-abort-passive': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    expectStagedFailure(ctx, await ctx.install('engine-abort', ['/P']), true);
  },
  'engine-abort-silent': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    expectStagedFailure(ctx, await ctx.install('engine-abort', ['/S']), false);
  },
  'rollback-partial-move': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    const r = await ctx.install('rollback', ['/P']);
    assert.equal(r.code, 2, 'rollback exit');
    expectOldIntact(ctx.root);
    assert.deepEqual(backupDirs(ctx.root), [], 'backup consumed by successful restore');
    expectNoLock(ctx.root);
  },
  'failed-restore-retention': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    const r = await ctx.install('restore-fault', ['/P']);
    assert.equal(r.code, 2, 'failed restore exit');
    const dirs = backupDirs(ctx.root);
    assert.equal(dirs.length, 1, 'recoverable backup retained');
    expectText(path.join(ctx.root, dirs[0]), 'resources/app/main.txt', 'OLD-APP\n');
    // Only resources failed to restore: daemon was moved back to the live
    // root, so it must be absent from the retained backup.
    assert.ok(!fs.existsSync(path.join(ctx.root, dirs[0], 'daemon')),
      'daemon restored to live root, not retained in backup');
    assert.ok(!fs.existsSync(path.join(ctx.root, dirs[0], COMMIT_NAME)), 'no commit marker');
    expectText(ctx.root, 'werkschaft-desktop.exe', 'OLD-EXE\n');
    expectText(ctx.root, 'ffmpeg.dll', 'OLD-DLL\n');
    expectText(ctx.root, 'locales/en-US.pak', 'OLD-PAK\n');
    expectText(ctx.root, 'daemon/legacy.txt', 'LEGACY-DAEMON\n');
    const squat = path.join(ctx.root, 'resources');
    assert.ok(fs.statSync(squat).isFile() && fs.statSync(squat).size === 0,
      'fixture restore obstacle is the retained partial state');
    expectText(ctx.root, 'user-notes.txt', 'KEEP-ME\n');
    expectNoLock(ctx.root);
  },
  'lock-nonempty': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    write(ctx.root, LOCK_NAME, 'held-by-fixture\n');
    const r = await ctx.install('base', ['/P']);
    assert.equal(r.code, 2, 'nonempty lock exit');
    expectText(ctx.root, LOCK_NAME, 'held-by-fixture\n');
    expectOldIntact(ctx.root);
    assert.deepEqual(backupDirs(ctx.root), []);
  },
  'lock-held': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    const lockPath = path.join(ctx.root, LOCK_NAME);
    const holder = await spawnLockHolder(lockPath);
    try {
      const r = await ctx.install('base', ['/P']);
      assert.equal(r.code, 2, 'handle-held lock exit');
      expectOldIntact(ctx.root);
      assert.deepEqual(backupDirs(ctx.root), []);
    } finally {
      await stopChild(holder, 'lock holder exit');
    }
    assert.ok(fs.existsSync(lockPath), 'held lock file preserved');
  },
  'lock-held-uninstall': async (ctx) => {
    ctx.reset();
    const installed = await ctx.install('base', ['/S']);
    assert.equal(installed.code, 0, 'setup install exit');
    write(ctx.root, 'user-notes.txt', 'KEEP-ME\n');
    seedBackup(ctx.root, '.old-111-222-0', {});
    const lockPath = path.join(ctx.root, LOCK_NAME);
    const holder = await spawnLockHolder(lockPath);
    try {
      const r = await ctx.uninstall();
      assert.ok(r.code !== null && r.code !== 0, 'handle-held lock uninstall exit (got ' + r.code + ')');
      expectText(ctx.root, 'werkschaft-desktop.exe', 'NEW-EXE\n');
      expectText(ctx.root, 'ffmpeg.dll', 'NEW-DLL\n');
      expectText(ctx.root, '.old-111-222-0/ffmpeg.dll', 'STALE-DLL\n');
      expectText(ctx.root, '.old-111-222-0/' + COMMIT_NAME, '.old-111-222-0');
      expectText(ctx.root, 'user-notes.txt', 'KEEP-ME\n');
      expectText(ctx.root, LOCK_NAME, '');
    } finally {
      await stopChild(holder, 'lock holder exit');
    }
    assert.ok(fs.existsSync(lockPath), 'held lock file preserved');
  },
  'committed-sweep-next-install': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    seedBackup(ctx.root, '.old-111-222-0', {});
    seedBackup(ctx.root, '.old-333-444-1', { unknown: true });
    seedBackup(ctx.root, '.old-555-666-0', { marker: false });
    seedBackup(ctx.root, '.old-777-888-0', { markerContent: 'wrong\n' });
    write(ctx.root, '.old-garbage/keep.txt', 'GARBAGE\n');
    const r = await ctx.install('base', ['/P']);
    assert.equal(r.code, 0, 'next install exit');
    expectNewInstall(ctx.root, ctx.h.entries);
    assert.ok(!fs.existsSync(path.join(ctx.root, '.old-111-222-0')), 'committed-only backup swept');
    const kept = path.join(ctx.root, '.old-333-444-1');
    assert.ok(!fs.existsSync(path.join(kept, 'ffmpeg.dll')), 'committed owned children swept');
    expectText(kept, 'user-keep.txt', 'KEEP-IN-BACKUP\n');
    expectText(kept, COMMIT_NAME, '.old-333-444-1');
    expectText(ctx.root, '.old-555-666-0/ffmpeg.dll', 'STALE-DLL\n');
    expectText(ctx.root, '.old-777-888-0/ffmpeg.dll', 'STALE-DLL\n');
    expectText(ctx.root, '.old-777-888-0/' + COMMIT_NAME, 'wrong\n');
    expectText(ctx.root, '.old-garbage/keep.txt', 'GARBAGE\n');
    expectNoLock(ctx.root);
  },
  'committed-sweep-uninstall': async (ctx) => {
    ctx.reset();
    const installed = await ctx.install('base', ['/S']);
    assert.equal(installed.code, 0, 'setup install exit');
    write(ctx.root, 'user-notes.txt', 'KEEP-ME\n');
    seedBackup(ctx.root, '.old-111-222-0', {});
    seedBackup(ctx.root, '.old-555-666-0', { marker: false });
    const r = await ctx.uninstall();
    assert.equal(r.code, 0, 'uninstall exit');
    expectOwnedUninstalled(ctx.root);
    assert.ok(!fs.existsSync(path.join(ctx.root, '.old-111-222-0')), 'committed backup swept');
    expectText(ctx.root, '.old-555-666-0/ffmpeg.dll', 'STALE-DLL\n');
    expectText(ctx.root, 'user-notes.txt', 'KEEP-ME\n');
    assert.ok(fs.existsSync(ctx.root), 'root kept for unknown content');
    expectNoLock(ctx.root);
  },
  'committed-locked-next-install': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    const locked = await spawnLockedBackupExe(ctx, '.old-222-333-0');
    try {
      const r = await ctx.install('base', ['/P']);
      assert.equal(r.code, 0, 'next install with locked committed backup exit');
      expectNewInstall(ctx.root, ctx.h.entries);
      expectLockedBackupRetained(locked, '.old-222-333-0');
      expectNoLock(ctx.root);
    } finally {
      await stopChild(locked.child, 'locked backup exe exit');
    }
  },
  'committed-locked-uninstall': async (ctx) => {
    ctx.reset();
    const installed = await ctx.install('base', ['/S']);
    assert.equal(installed.code, 0, 'setup install exit');
    write(ctx.root, 'user-notes.txt', 'KEEP-ME\n');
    const locked = await spawnLockedBackupExe(ctx, '.old-222-333-0');
    try {
      const r = await ctx.uninstall();
      assert.equal(r.code, 0, 'uninstall with locked committed backup exit');
      expectOwnedUninstalled(ctx.root);
      expectLockedBackupRetained(locked, '.old-222-333-0');
      expectText(ctx.root, 'user-notes.txt', 'KEEP-ME\n');
      assert.ok(fs.existsSync(ctx.root), 'root kept for unknown content');
      expectNoLock(ctx.root);
    } finally {
      await stopChild(locked.child, 'locked backup exe exit');
    }
  },
};

async function runNative() {
  if (process.platform !== 'win32') return { skipped: true, failures: [], results: [] };
  // Spaces in the fixture base are supported end to end: makensis/setup
  // use Node default quoting, the baked root is a quoted NSIS string,
  // and `_?=` (uninstall only) is the final raw remainder. Only quotes,
  // line breaks and `$` are rejected, by transformBridgeSource. The
  // harness base itself therefore carries spaces, so every native
  // compile/install/uninstall below runs with spaced paths.
  const base = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-bridge-native-'));
  const fixtureBase = path.join(base, 'fixture base with spaces');
  fs.mkdirSync(fixtureBase, { recursive: true });
  const failures = [];
  const results = [];
  try {
    const h = buildHarness(fixtureBase);
    const outDir = path.join(fixtureBase, 'installers');
    fs.mkdirSync(outDir, { recursive: true });
    const exes = {};
    for (const variant of VARIANTS) {
      exes[variant] = path.join(outDir, variant + '-setup.exe');
      await compileVariant(h, variant, exes[variant]);
    }
    const ctx = {
      h, root: h.installRoot, exes,
      reset() {
        fs.rmSync(h.installRoot, { recursive: true, force: true });
        fs.mkdirSync(path.dirname(h.installRoot), { recursive: true });
      },
      install(variant, args) { return runProcess(exes[variant], args); },
      uninstall() {
        // Copy the generated uninstaller OUTSIDE the install root and run
        // the copy: an uninstaller running in place cannot delete itself.
        // `_?=<root>` stays the final raw argument, so a root with spaces
        // is consumed whole by NSIS.
        const generated = path.join(h.installRoot, 'uninstall.exe');
        assert.ok(fs.existsSync(generated), 'uninstaller present');
        const copy = path.join(h.base, 'uninstall-under-test.exe');
        fs.copyFileSync(generated, copy);
        return runUninstallProcess(copy, ['/S', '_?=' + h.installRoot]);
      },
    };
    for (const scenario of SCENARIOS) {
      try {
        await runners[scenario.name](ctx);
        results.push({ name: scenario.name, status: 'pass' });
        console.log('PASS ' + scenario.name);
      } catch (err) {
        failures.push({ name: scenario.name, error: String(err && err.stack ? err.stack : err) });
        console.log('FAIL ' + scenario.name + ': ' + String(err && err.message ? err.message : err));
      }
    }
  } finally {
    fs.rmSync(base, { recursive: true, force: true });
  }
  return { skipped: false, failures, results };
}

module.exports = {
  VARIANTS, SCENARIOS, PROCESS_TIMEOUT_MS, VERSION,
  transformBridgeSource, buildHarness, makePayload, seedOldInstall, seedBackup, runNative,
};

if (require.main === module) {
  runNative().then((result) => {
    if (result.skipped) {
      console.log('bridge-native: Windows-only harness; run `node test/bridge-native.cjs` on Windows with makensis available. ' +
        'Construction and static contracts are covered on every host by test/bridge-transaction.test.cjs.');
      return;
    }
    console.log('bridge-native: ' + result.results.length + ' passed, ' + result.failures.length + ' failed');
    if (result.failures.length > 0) process.exitCode = 1;
  }).catch((err) => {
    console.error(err && err.stack ? err.stack : err);
    process.exitCode = 1;
  });
}
