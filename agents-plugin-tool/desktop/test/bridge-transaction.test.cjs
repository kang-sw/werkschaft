'use strict';
// Deterministic cross-platform contract tests for the bridge.nsi
// rename-aside transaction and its native harness (bridge-native.cjs).
// On every host these run the REAL package-win owned-entry generation,
// build every harness variant from the REAL bridge.nsi, and pin the
// production mutation boundaries and step ordering statically. Actual
// installer execution is Windows-only (makensis + NSIS runtime) and is
// deliberately NOT invoked here: run `node test/bridge-native.cjs` as a
// standalone Windows-only harness, so ordinary `npm test` on every host
// needs no makensis or other native tools.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const win = require('../scripts/package-win.cjs');
const harness = require('./bridge-native.cjs');
const { suiteBudgetMs } = require('../../internal/wstestutil/js/testwait.cjs');

const DESKTOP = path.resolve(__dirname, '..');
const PROD = fs.readFileSync(path.join(DESKTOP, 'installer', 'bridge.nsi'), 'utf8');
const CODE = PROD.split(/\r?\n/).map(line => line.trim()).filter(line => line && !line.startsWith(';'));

function codeOf(src) {
  return src.split(/\r?\n/).map(line => line.trim()).filter(line => line && !line.startsWith(';'));
}

function section(lines, start, end) {
  const from = lines.findIndex(line => line.startsWith(start));
  assert.ok(from >= 0, 'missing section start ' + start);
  const to = lines.findIndex((line, index) => index > from && line.startsWith(end));
  return lines.slice(from, to < 0 ? lines.length : to + 1);
}

function slice(lines, startLine, endLine) {
  const from = lines.indexOf(startLine);
  assert.ok(from >= 0, 'missing line ' + startLine);
  const to = lines.indexOf(endLine, from + 1);
  assert.ok(to > from, 'missing line ' + endLine);
  return lines.slice(from, to + 1);
}

// Assert each step exists and the steps appear in the given order.
function chain(lines, steps) {
  let from = 0;
  for (const step of steps) {
    const label = step[0];
    const pred = typeof step[1] === 'string' ? (line => line === step[1]) : (line => step[1].test(line));
    const at = lines.findIndex((line, index) => index >= from && pred(line));
    assert.ok(at >= from, label + ' missing or out of order');
    from = at + 1;
  }
}

function tmp(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-bridge-txn-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  return dir;
}

function entryOf(entries, name) {
  const found = entries.find(entry => entry.name === name);
  assert.ok(found, 'owned entry ' + name);
  return found;
}

test('construction: real package list shapes the payload, nsh, json sidecar and every variant', (t) => {
  // Fixture base (and therefore the baked install root) carries spaces.
  const base = path.join(tmp(t), 'fixture base with spaces');
  fs.mkdirSync(base, { recursive: true });
  const h = harness.buildHarness(base);
  assert.ok(h.installRoot.includes(' '), 'fixture install root carries spaces');
  // Real generated owned set over the fixture payload (same code makensis
  // packaging uses), including the legacy daemon directory.
  assert.deepEqual(entryOf(h.entries, 'werkschaft-desktop.exe'), { name: 'werkschaft-desktop.exe', kind: 'file', source: 'current' });
  assert.deepEqual(entryOf(h.entries, 'resources'), { name: 'resources', kind: 'dir', source: 'current' });
  assert.deepEqual(entryOf(h.entries, 'locales'), { name: 'locales', kind: 'dir', source: 'current' });
  assert.deepEqual(entryOf(h.entries, 'daemon'), { name: 'daemon', kind: 'dir', source: 'legacy' });
  assert.deepEqual(entryOf(h.entries, 'uninstall.exe'), { name: 'uninstall.exe', kind: 'file', source: 'generated' });
  assert.equal(fs.readFileSync(h.nshPath, 'utf8'), win.uninstallListNsh(h.sourceDir));
  assert.deepEqual(JSON.parse(fs.readFileSync(h.jsonPath, 'utf8')), h.entries);
  // Packaged-tree shape: no bundle-type in the source; the app icon is real.
  assert.ok(!fs.existsSync(path.join(h.sourceDir, 'resources', 'bundle-type')));
  assert.ok(fs.existsSync(path.join(h.sourceDir, 'resources', 'daemon', 'ws-mcp.exe')));
  assert.ok(fs.statSync(path.join(h.sourceDir, 'resources', 'app', 'icons', 'icon.ico')).size > 0);
  // Every variant is fixture-isolated by asserted substitution.
  for (const variant of harness.VARIANTS) {
    const src = fs.readFileSync(h.scripts[variant], 'utf8');
    const lines = codeOf(src);
    const code = lines.join('\n');
    assert.ok(lines.includes('!define TAURI_INSTDIR "' + h.installRoot + '"'), variant + ' InstallDir');
    assert.ok(lines.includes('InstallDir "${TAURI_INSTDIR}"'), variant + ' InstallDir line');
    const forced = 'StrCpy $INSTDIR "' + h.installRoot + '"';
    assert.equal(section(lines, 'Section "Install"', 'SectionEnd')[1], forced,
      variant + ' Install section forces exact baked root first');
    assert.equal(section(lines, 'Section "Uninstall"', 'SectionEnd')[1], forced,
      variant + ' Uninstall section forces exact baked root first');
    assert.ok(code.includes('RequestExecutionLevel user'), variant + ' stays unelevated');
    for (const re of [/\$LOCALAPPDATA/, /InstallDirRegKey/, /\bWriteReg(?:Str|DWORD)\b/,
      /\bDeleteReg(?:Key|Value)\b/, /nsExec::/, /taskkill/, /tasklist/, /\/REBOOTOK/, /^Exec\s/m]) {
      assert.ok(!re.test(code), variant + ' must not contain ' + re);
    }
    const macroAt = src.indexOf('!macro CreateAppShortcut LINK');
    assert.ok(macroAt >= 0 && !/CreateShortcut\s/.test(src.slice(macroAt, src.indexOf('!macroend', macroAt))),
      variant + ' shortcut macro stubbed');
    // Fault markers live only in their own variant.
    assert.equal(src.includes('fixture obstacle'), variant === 'obstacle', variant + ' obstacle marker');
    assert.equal(src.includes('fixture engine abort during staging'), variant === 'engine-abort', variant + ' abort marker');
    assert.equal(src.includes('fixture rollback'), variant === 'rollback' || variant === 'restore-fault', variant + ' rollback marker');
    assert.equal(src.includes('fixture restore obstacle'), variant === 'restore-fault', variant + ' restore marker');
  }
  // Windows-shaped roots with spaces: the quoted define and both forced
  // $INSTDIR assignments carry them, and CRLF source transforms
  // identically to LF source.
  const fakeRoot = 'C:\\Program Files (x86)\\Fixture Werkschaft';
  const fake = harness.transformBridgeSource(PROD, { installRoot: fakeRoot, variant: 'base' });
  assert.ok(codeOf(fake).includes('!define TAURI_INSTDIR "' + fakeRoot + '"'));
  assert.equal(codeOf(fake).filter(line => line === 'StrCpy $INSTDIR "' + fakeRoot + '"').length, 2);
  const crlfSource = PROD.replace(/\n/g, '\r\n');
  assert.equal(harness.transformBridgeSource(crlfSource, { installRoot: fakeRoot, variant: 'base' }), fake,
    'CRLF source transforms identically to LF source');
});

test('construction: asserted substitutions fail loud on drift, unknown variant or unsafe root', () => {
  assert.throws(() => harness.transformBridgeSource('Section "Install"\nSectionEnd\n',
    { installRoot: 'C:\\Fixture\\Werkschaft', variant: 'base' }), /transform/);
  assert.throws(() => harness.transformBridgeSource(PROD,
    { installRoot: 'C:\\Fixture\\Werkschaft', variant: 'nope' }), /unknown variant/);
  assert.throws(() => harness.transformBridgeSource(PROD,
    { installRoot: 'C:\\Bad"Root', variant: 'base' }), /fixture install root/);
  // `$` would be NSIS-interpolated inside the quoted baked root.
  assert.throws(() => harness.transformBridgeSource(PROD,
    { installRoot: 'C:\\Fixture\\$INSTDIR', variant: 'base' }), /fixture install root/);
});

test('catalog: every native control and fault exists exactly once, bounded by suiteBudgetMs', () => {
  const names = harness.SCENARIOS.map(scenario => scenario.name);
  assert.deepEqual(names, [
    'fresh-install', 'mixed-legacy-upgrade', 'obstacle-passive', 'obstacle-silent',
    'engine-abort-passive', 'engine-abort-silent', 'rollback-partial-move',
    'failed-restore-retention', 'lock-nonempty', 'lock-held', 'lock-held-uninstall',
    'committed-sweep-next-install', 'committed-sweep-uninstall',
    'committed-locked-next-install', 'committed-locked-uninstall',
  ]);
  for (const scenario of harness.SCENARIOS) {
    assert.ok(harness.VARIANTS.includes(scenario.variant), scenario.name + ' variant');
    assert.ok(['passive', 'silent'].includes(scenario.mode), scenario.name + ' mode');
  }
  const byName = Object.fromEntries(harness.SCENARIOS.map(scenario => [scenario.name, scenario]));
  assert.equal(byName['obstacle-passive'].mode, 'passive');
  assert.equal(byName['obstacle-silent'].mode, 'silent');
  assert.equal(byName['engine-abort-passive'].variant, 'engine-abort');
  assert.equal(byName['rollback-partial-move'].variant, 'rollback');
  assert.equal(byName['failed-restore-retention'].variant, 'restore-fault');
  assert.equal(byName['lock-held-uninstall'].variant, 'base');
  assert.equal(byName['lock-held-uninstall'].mode, 'silent');
  assert.equal(byName['committed-locked-next-install'].variant, 'base');
  assert.equal(byName['committed-locked-next-install'].mode, 'passive');
  assert.equal(byName['committed-locked-uninstall'].variant, 'base');
  assert.equal(byName['committed-locked-uninstall'].mode, 'silent');
  // Process bounds come from the shared testwait suite budget, never literals.
  assert.equal(harness.PROCESS_TIMEOUT_MS, suiteBudgetMs());
});

test('ordering: install runs lock, close, settle, sweep, stage, validate, backup, install, commit, release', () => {
  const install = section(CODE, 'Section "Install"', 'SectionEnd');
  chain(install, [
    ['acquire lock', 'Call WSAcquireLock'],
    ['close running app', 'Call CloseRunningApp'],
    ['post-kill settle', 'Sleep 1000'],
    ['pre-sweep committed backups', 'Call WSSweepCommittedBackups'],
    ['reserve backup', 'Call WSReserveBackup'],
    ['create stage', 'CreateDirectory "$WSStageDir"'],
    ['stage outpath', 'SetOutPath "$WSStageDir"'],
    ['extract payload', /^File \/r /],
    ['stage owned json', /File "\/oname=installer-owned\.json"/],
    ['write staged bundle-type', 'Call WSWriteStagedBundleType'],
    ['stage uninstaller', 'WriteUninstaller "$WSStageDir\\uninstall.exe"'],
    ['validate staged', '!insertmacro WS_OWNED_ENTRIES WS_VALIDATE_STAGED'],
    ['reset outpath to installdir', 'SetOutPath "$INSTDIR"'],
    ['backup pass', '!insertmacro WS_OWNED_ENTRIES WS_BACKUP_ONE'],
    ['install pass', '!insertmacro WS_OWNED_ENTRIES WS_INSTALL_ONE'],
    ['stage absent before commit', 'RMDir "$WSStageDir"'],
    ['commit marker', 'Call WSWriteCommitMarker'],
    ['post-commit sweep', 'Call WSSweepCommittedBackups'],
    ['release lock', 'Call WSReleaseLock'],
  ]);
});

test('ordering: staged failure touches nothing, backup failure restores, rollback cleans stage then restores', () => {
  const install = section(CODE, 'Section "Install"', 'SectionEnd');
  const staged = slice(install, 'ws_staged_fail:', 'ws_backup_fail:');
  assert.ok(staged.some(line => line.includes('previous installation is untouched')), 'staged failure message');
  assert.ok(staged.some(line => line.includes('Incomplete staging retained at $WSBackupDir')), 'staging retained message');
  assert.ok(!staged.some(line => /WS_CLEAN_CHILD|WS_RESTORE_ONE/.test(line)), 'no restore or delete on staged failure');
  const backupFail = slice(install, 'ws_backup_fail:', 'ws_rollback:');
  chain(backupFail, [
    ['restore after backup failure', '!insertmacro WS_OWNED_ENTRIES WS_RESTORE_ONE'],
    ['incomplete restore retention message', /restoration is incomplete; the recoverable backup is retained at/],
  ]);
  const rollback = slice(install, 'ws_rollback:', 'ws_fail_release:');
  chain(rollback, [
    ['recreate stage', 'CreateDirectory "$WSStageDir"'],
    ['move partial payload back', 'Pop $WSRollbackName'],
    ['clean partial stage payload', '!insertmacro WS_OWNED_ENTRIES WS_CLEAN_CHILD'],
    ['restore prior payload', '!insertmacro WS_OWNED_ENTRIES WS_RESTORE_ONE'],
    ['remove stage', 'RMDir "$WSStageDir"'],
    ['remove empty backup', 'RMDir "$WSBackupDir"'],
  ]);
});

test('ordering: commit marker is flushed then published last; sweep proves eligibility before cleaning', () => {
  const commit = section(CODE, 'Function WSWriteCommitMarker', 'FunctionEnd');
  chain(commit, [
    ['write marker temp', /^FileOpen .*\$WSMarkerTmp.* w$/],
    ['write backup name', 'FileWrite $R1 "$WSBackupName"'],
    ['flush', /FlushFileBuffers/],
    ['publish marker', /MoveFileExW\(w "\$WSMarkerTmp", w "\$WSMarkerPath"/],
  ]);
  const sweep = section(CODE, 'Function ${UN}WSSweepCommittedBackups', 'FunctionEnd');
  chain(sweep, [
    ['stage absence check', /StrCpy \$WSCheckPath "\$R2\\\.stage"/],
    ['marker path build', 'StrCpy $R6 "$R2\\.werkschaft-committed"'],
    ['marker exact size check', /FileSeek \$R7 0 END/],
    ['marker exact content check', /Call \$\{UN\}WSExactEqual/],
    ['clean owned children', '!insertmacro WS_OWNED_ENTRIES ${ACTION}'],
    ['remaining-children scan', /FindFirst \$R7 \$R8 "\$R2\\\*"/],
    ['delete marker only when empty', 'Delete "$R6"'],
    ['remove candidate dir', 'RMDir "$R2"'],
  ]);
});

test('boundaries: production mutations stay inside owned roots, typed checks reject reparse points', () => {
  const MUTATION = /^(Delete|RMDir|Rename|CreateDirectory|FileOpen|WriteUninstaller|SetOutPath|CreateShortcut)\b/;
  const ALLOWED = /\$(INSTDIR|WSStageDir|WSBackupDir|WSCheckPath|WSRenameSrc|WSRenameDst|WSDeletePath|WSMarkerTmp|WSMarkerPath|WSPath|WSCleanBase|R2|R6)\b/;
  for (const line of CODE) {
    if (!MUTATION.test(line)) continue;
    const shortcut = /PRODUCTNAME\}\.lnk"$/.test(line) && /\$(SMPROGRAMS|DESKTOP)\\/.test(line);
    assert.ok(ALLOWED.test(line) || shortcut, 'mutation outside owned roots: ' + line);
  }
  // The allowed variable roots are themselves assigned only from owned roots.
  for (const expected of [
    'StrCpy $R2 "$INSTDIR\\$R1"',
    'StrCpy $R6 "$R2\\.werkschaft-committed"',
    'StrCpy $WSPath "$INSTDIR\\${NAME}"',
    'StrCpy $WSBackupDir "$INSTDIR\\$WSBackupName"',
  ]) {
    assert.ok(CODE.includes(expected), 'root assignment ' + expected);
  }
  assert.ok(CODE.some(line => line.includes('CreateDirectoryW(w "$WSBackupDir"')), 'backup reserved under installdir');
  const typed = section(CODE, 'Function ${UN}WSCheckTyped', 'FunctionEnd');
  assert.ok(typed.some(line => line.includes('GetFileAttributesW')), 'typed check reads attributes');
  assert.ok(typed.some(line => line.includes('& 1024')), 'typed check rejects reparse points');
  const CODE_TEXT = CODE.join('\n');
  assert.doesNotMatch(CODE_TEXT, /\$TEMP|\$APPDATA|\$PROFILE|daemon-stages/);
  // Registry surface stays HKCU uninstall/manufacturer keys only.
  const regLines = CODE.filter(line => /\b(WriteReg|DeleteReg)/.test(line));
  assert.ok(regLines.length > 0);
  for (const line of regLines) {
    assert.ok(line.includes('HKCU'), line);
    assert.ok(line.includes('${UNINSTKEY}') || line.includes('${MANUPRODUCTKEY}'), line);
  }
});

test('ordering: uninstall holds the lock across sweep, owned clean and registry removal, releasing last', () => {
  const uninstall = section(CODE, 'Section "Uninstall"', 'SectionEnd');
  chain(uninstall, [
    ['acquire lock', 'Call un.WSAcquireLock'],
    ['close running app', 'Call un.CloseRunningApp'],
    ['settle', 'Sleep 1000'],
    ['sweep committed backups', 'Call un.WSSweepCommittedBackups'],
    ['clean owned entries', '!insertmacro WS_OWNED_ENTRIES WS_CLEAN_CHILD_UN'],
    ['remove registry keys inside lock', 'DeleteRegKey HKCU "${UNINSTKEY}"'],
    ['release lock', 'Call un.WSReleaseLock'],
    ['root RMDir last', 'RMDir "$INSTDIR"'],
  ]);
  const last = uninstall[uninstall.length - 2];
  assert.equal(last, 'RMDir "$INSTDIR"');
});

// Native execution stays a standalone Windows-only harness
// (`node test/bridge-native.cjs`); ordinary `npm test` must stay free of
// makensis/native requirements, so this file never invokes it. These
// cheap source pins cover the constraints only native runs can prove.
test('native harness: external uninstall copy, raw _?=, quoting split and locked fixtures', () => {
  const src = fs.readFileSync(path.join(__dirname, 'bridge-native.cjs'), 'utf8');
  assert.ok(src.includes('require.main === module'), 'standalone entry point only');
  // Verbatim arguments exactly once (uninstall); makensis/setup use
  // Node default quoting. For the uninstall copy the spawn FILE stays
  // unquoted (a quoted filename is looked up literally and fails ENOENT
  // on Windows) and only argv0 is manually quoted, with `/S` and the
  // raw `_?=` argument passed through verbatim.
  assert.equal(src.split('windowsVerbatimArguments: true').length - 1, 1);
  assert.match(src, /spawnCollect\(exe, args, \{\s*argv0: '"' \+ exe \+ '"', windowsVerbatimArguments: true/, 'uninstall: unquoted spawn file, quoted argv0 only');
  assert.ok(!/spawnCollect\('"/.test(src), 'regression: spawn filename never quoted');
  assert.ok(src.includes("path.join(h.base, 'uninstall-under-test.exe')"), 'uninstaller copy outside install root');
  assert.ok(src.includes("'_?=' + h.installRoot"), 'final raw _?= root argument');
  assert.ok(!src.includes('must have no spaces'), 'no space-free fixture assumption');
  assert.ok(src.includes("path.join(base, 'fixture base with spaces')"), 'native fixture base carries spaces');
  // Failed restore: daemon back in the live root, absent from the backup.
  assert.ok(src.includes("!fs.existsSync(path.join(ctx.root, dirs[0], 'daemon'))"),
    'failed-restore daemon expectation corrected');
  // Locked committed-backup fixtures: image-locked node.exe copy over IPC,
  // retained marker/file assertions, and handle-held lock holders.
  assert.ok(src.includes('fs.copyFileSync(process.execPath, exePath)'), 'temporary node.exe copy');
  assert.ok(src.includes("process.send('ready')"), 'IPC causal ready');
  assert.ok(src.includes("'ipc'"), 'IPC channel spawned');
  assert.ok(src.includes('expectLockedBackupRetained'), 'locked backup retention assertions');
  assert.ok(src.includes('spawnLockHolder'), 'handle-held lock fixture reused');
  // Both holders share the same causal IPC ready wait (exit/error cleanup
  // inside waitForMessage) and carry the suite-budget spawn timeout; no
  // manual timer wrapper remains anywhere in the harness.
  assert.equal(src.split("process.send('ready')").length - 1, 2, 'both holders signal IPC ready');
  assert.equal(src.split("'ipc'").length - 1, 2, 'both holders spawn an IPC channel');
  assert.ok(src.includes("await waitForMessage(holder, 'lock holder')"), 'lock holder IPC ready wait');
  assert.ok(src.includes("await waitForMessage(child, 'locked backup exe')"), 'locked backup IPC ready wait');
  assert.ok(!src.includes('process.stdout.write('), 'lock holder has no stdout ready line');
  assert.ok(!src.includes('bounded('), 'no bounded() timer wrapper remains');
  assert.ok(!/setTimeout\s*\(/.test(src), 'no manual timer in native harness');
  assert.ok(!src.includes('clearTimeout'), 'no manual timer cleanup in native harness');
  assert.equal(src.split('timeout: PROCESS_TIMEOUT_MS').length - 1, 4, 'runProcess, uninstall and both holders carry the suite-budget spawn timeout');
  // stopChild: skip a child that already signalled exit, and attach the
  // 'close' listener BEFORE kill so a racing exit cannot be missed.
  assert.match(src, /if \(child\.exitCode !== null \|\| child\.signalCode !== null\)/, 'stopChild skips already-signalled exit');
  assert.match(src, /const closed = once\(child, 'close'\);\s*child\.kill\(\);\s*await closed;/, 'stopChild attaches close listener before kill');
});
