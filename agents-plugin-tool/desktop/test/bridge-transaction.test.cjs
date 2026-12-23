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
    // The lock-evidence Win32 lines survive every transform exactly
    // once (the transform itself asserts them on the source); they
    // are System::Call file operations, never process commands, so
    // the helper-stub isolation above is unchanged.
    assert.equal(lines.filter(line => line === harness.RENAME_MOVEFILE_COMMAND).length, 1,
      variant + ' carries the one MoveFileW rename line');
    assert.equal(lines.filter(line => line === harness.DAEMON_LOCK_PROBE_COMMAND).length, 1,
      variant + ' carries the one daemon lock-probe line');
    assert.ok(!lines.some(line => line.startsWith('Rename ')), variant + ' carries no bare NSIS Rename');
    // Process commands: only the real-kill variant keeps the three real
    // process lines (all matched against the shared exact allowlist);
    // every other variant stubs just those command lines with the
    // fixture Push pair and carries no process-command text at all.
    // The daemon-recovery helper line is stubbed in every variant
    // (refusing Push "1" pair included in real-kill), so test-mode
    // builds never execute a helper on the host.
    const processRe = variant === 'real-kill'
      ? [/\$LOCALAPPDATA/, /InstallDirRegKey/, /\bWriteReg(?:Str|DWORD)\b/, /\bDeleteReg(?:Key|Value)\b/, /\/REBOOTOK/, /^Exec\s/m]
      : [/\$LOCALAPPDATA/, /InstallDirRegKey/, /\bWriteReg(?:Str|DWORD)\b/, /\bDeleteReg(?:Key|Value)\b/, /nsExec::/, /taskkill/, /tasklist/, /cmd\.exe/, /\/REBOOTOK/, /^Exec\s/m];
    for (const re of processRe) {
      assert.ok(!re.test(code), variant + ' must not contain ' + re);
    }
    if (variant === 'real-kill') {
      harness.assertRealKillCommands(lines);
      assert.equal(src.split('fixture-no-match').length - 1, 1,
        'real-kill carries only the always-stubbed helper fixture pair');
      assert.ok(src.includes('Push "fixture-no-match"\n    Push "1"'),
        'real-kill helper stub pushes the refusing 1 exit token');
      assert.ok(!src.includes(harness.RECOVER_COMMAND), 'real-kill never carries the live helper command');
      assert.ok(!code.includes('!define MAINBINARYNAME "werkschaft-desktop.exe"'),
        'real-kill drops the production image default');
      assert.ok(code.includes('!if "${MAINBINARYNAME}" != "' + h.realKillImage + '"'),
        'real-kill compile-time guard pins pid-unique image ' + h.realKillImage);
      assert.match(h.realKillImage, /^werkschaft-close-test-\d+\.exe$/, 'pid-unique test image');
      assert.notEqual(h.realKillImage, 'werkschaft-desktop.exe');
      assert.match(h.realKillDaemonImage, /^werkschaft-close-daemon-\d+\.exe$/, 'pid-unique daemon image');
    } else {
      const stubAt = lines.map((line, index) => line === 'Push "fixture-no-match"' ? index : -1).filter(index => index >= 0);
      assert.equal(stubAt.length, 4, variant + ' stubs exactly four command lines');
      for (const at of stubAt.slice(0, 3)) assert.equal(lines[at + 1], 'Push "0"', variant + ' stub pushes 0 exit after fixture output');
      assert.equal(lines[stubAt[3] + 1], 'Push "1"', variant + ' helper stub pushes the refusing 1 exit token');
      assert.ok(!src.includes(harness.RECOVER_COMMAND), variant + ' never carries the live helper command');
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
  // Real-kill override must be pid-unique shaped: the production image
  // (or any other name) is rejected at transform time, and an explicit
  // valid pid name lands verbatim in the compile-time guard.
  assert.throws(() => harness.transformBridgeSource(PROD,
    { installRoot: 'C:\\Fixture\\Werkschaft', variant: 'real-kill', mainBinaryName: 'werkschaft-desktop.exe' }), /pid-unique/);
  assert.throws(() => harness.transformBridgeSource(PROD,
    { installRoot: 'C:\\Fixture\\Werkschaft', variant: 'real-kill', mainBinaryName: 'other.exe' }), /pid-unique/);
  const explicit = harness.transformBridgeSource(PROD,
    { installRoot: 'C:\\Fixture\\Werkschaft', variant: 'real-kill', mainBinaryName: 'werkschaft-close-test-99999.exe' });
  assert.ok(codeOf(explicit).includes('!if "${MAINBINARYNAME}" != "werkschaft-close-test-99999.exe"'),
    'explicit pid-unique image pinned in guard');
  const derived = harness.transformBridgeSource(PROD,
    { installRoot: 'C:\\Fixture\\Werkschaft', variant: 'real-kill' });
  assert.ok(codeOf(derived).includes('!if "${MAINBINARYNAME}" != "' + harness.realKillImageName(process.pid) + '"'),
    'derived pid-unique image pinned in guard');
  // Lock-evidence drift fails the transform before any substitution:
  // a bare NSIS Rename (no Win32 error to classify) or a missing /
  // duplicated daemon lock probe must never silently reach a variant.
  const noMoveFile = PROD.replace(harness.RENAME_MOVEFILE_COMMAND, 'Rename "$WSRenameSrc" "$WSRenameDst"');
  assert.notEqual(noMoveFile, PROD);
  assert.throws(() => harness.transformBridgeSource(noMoveFile,
    { installRoot: 'C:\\Fixture\\Werkschaft', variant: 'base' }), /transform lock-evidence drift/);
  const noProbe = PROD.replace(harness.DAEMON_LOCK_PROBE_COMMAND, 'StrCpy $WSDaemonLockErr 5');
  assert.notEqual(noProbe, PROD);
  assert.throws(() => harness.transformBridgeSource(noProbe,
    { installRoot: 'C:\\Fixture\\Werkschaft', variant: 'base' }), /transform lock-evidence drift/);
});

test('catalog: every native control and fault exists exactly once, bounded by suiteBudgetMs', () => {
  const names = harness.SCENARIOS.map(scenario => scenario.name);
  assert.deepEqual(names, [
    'fresh-install', 'mixed-legacy-upgrade', 'obstacle-passive', 'obstacle-silent',
    'engine-abort-passive', 'engine-abort-silent', 'rollback-partial-move',
    'failed-restore-retention', 'lock-nonempty', 'lock-held', 'lock-held-uninstall',
    'committed-sweep-next-install', 'committed-sweep-uninstall',
    'committed-locked-next-install', 'committed-locked-uninstall', 'real-kill',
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
  assert.equal(byName['real-kill'].variant, 'real-kill');
  assert.equal(byName['real-kill'].mode, 'passive');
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
    ['reset backup lock counters', 'StrCpy $WSBackupLockFailures 0'],
    ['backup pass', '!insertmacro WS_OWNED_ENTRIES WS_BACKUP_ONE'],
    ['daemon lock probe fallback', 'Call WSCheckDaemonLock'],
    ['locked-install helper action', 'StrCpy $WSRecoverAction "locked-install"'],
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
  assert.ok(staged.some(line => line.includes('StrCpy $WSFailMsg $(WSLangStagedFail)')), 'staged failure message selects the canonical LangString by $(ID)');
  assert.ok(CODE.some(line => line.includes('LangString WSLangStagedFail ${LANG_ENGLISH} "Preparing the new version failed. Your previous version was not changed. The incomplete new files were kept at $WSBackupDir"')), 'staged English copy keeps the previous version unchanged and retains staging');
  assert.ok(!staged.some(line => /WS_CLEAN_CHILD|WS_RESTORE_ONE/.test(line)), 'no restore or delete on staged failure');
  const backupFail = slice(install, 'ws_backup_fail:', 'ws_rollback:');
  chain(backupFail, [
    ['restore after backup failure', '!insertmacro WS_OWNED_ENTRIES WS_RESTORE_ONE'],
    ['incomplete restore retention message', /StrCpy \$WSFailMsg \$\(WSLangBackupFailIncomplete\)/],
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
  // The one approved filesystem exception: the close-failure diagnostic
  // overwrite-mode write, exactly this line and no other $TEMP use.
  const TEMP_LOG_OPEN = 'FileOpen $R0 "$TEMP\\werkschaft-install-close.log" w';
  for (const line of CODE) {
    if (!MUTATION.test(line)) continue;
    const shortcut = /PRODUCTNAME\}\.lnk"$/.test(line) && /\$(SMPROGRAMS|DESKTOP)\\/.test(line);
    assert.ok(ALLOWED.test(line) || shortcut || line === TEMP_LOG_OPEN, 'mutation outside owned roots: ' + line);
  }
  assert.deepEqual(CODE.filter(line => line.includes('$TEMP')), [TEMP_LOG_OPEN],
    'only the exact diagnostic-log overwrite open may touch $TEMP');
  // The allowed variable roots are themselves assigned only from owned roots.
  for (const expected of [
    'StrCpy $R2 "$INSTDIR\\$R1"',
    'StrCpy $R6 "$R2\\.werkschaft-committed"',
    'StrCpy $WSPath "$INSTDIR\\${NAME}"',
    'StrCpy $WSBackupDir "$INSTDIR\\$WSBackupName"',
    'StrCpy $WSDaemonLockPath "$INSTDIR\\resources\\daemon\\ws-mcp.exe"',
  ]) {
    assert.ok(CODE.includes(expected), 'root assignment ' + expected);
  }
  assert.deepEqual(CODE.filter(line => line.includes('kernel32::MoveFileW')), [harness.RENAME_MOVEFILE_COMMAND],
    'the only MoveFileW is the shared bounded rename over the typed roots');
  assert.deepEqual(CODE.filter(line => line.includes('kernel32::CreateFileW(w "$WSDaemonLockPath"')), [harness.DAEMON_LOCK_PROBE_COMMAND],
    'the only daemon-file CreateFileW is the read-only share-lock probe');
  assert.ok(CODE.some(line => line.includes('CreateDirectoryW(w "$WSBackupDir"')), 'backup reserved under installdir');
  const typed = section(CODE, 'Function ${UN}WSCheckTyped', 'FunctionEnd');
  assert.ok(typed.some(line => line.includes('GetFileAttributesW')), 'typed check reads attributes');
  assert.ok(typed.some(line => line.includes('& 1024')), 'typed check rejects reparse points');
  const CODE_TEXT = CODE.join('\n');
  assert.doesNotMatch(CODE_TEXT, /\$APPDATA|\$PROFILE|daemon-stages/);
  assert.doesNotMatch(CODE_TEXT, /\$TEMP(?!\\werkschaft-install-close\.log)/, 'no $TEMP use beyond the diagnostic log path');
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
  // manual timer wrapper remains anywhere in the harness. The real-kill
  // parent also spawns IPC, but sends grandchild identities as an object
  // message, so the holders' exact 'ready' count stays 2.
  assert.equal(src.split("process.send('ready')").length - 1, 2, 'both holders signal IPC ready');
  assert.equal(src.split("'ipc'").length - 1, 3, 'both holders and the real-kill parent spawn an IPC channel');
  assert.ok(src.includes("await waitForMessage(holder, 'lock holder')"), 'lock holder IPC ready wait');
  assert.ok(src.includes("await waitForMessage(child, 'locked backup exe')"), 'locked backup IPC ready wait');
  assert.ok(!src.includes('process.stdout.write('), 'lock holder has no stdout ready line');
  assert.ok(!src.includes('bounded('), 'no bounded() timer wrapper remains');
  assert.ok(!/setTimeout\s*\(/.test(src), 'no manual timer in native harness');
  assert.ok(!src.includes('clearTimeout'), 'no manual timer cleanup in native harness');
  assert.equal(src.split('timeout: PROCESS_TIMEOUT_MS').length - 1, 5, 'runProcess, uninstall, both holders and the real-kill parent carry the suite-budget spawn timeout');
  // stopChild: skip a child that already signalled exit, and attach the
  // 'close' listener BEFORE kill so a racing exit cannot be missed.
  assert.match(src, /if \(child\.exitCode !== null \|\| child\.signalCode !== null\)/, 'stopChild skips already-signalled exit');
  assert.match(src, /const closed = once\(child, 'close'\);\s*child\.kill\(\);\s*await closed;/, 'stopChild attaches close listener before kill');
  // Real-kill tree: copied-node parent spawns a same-image child via its
  // own process.execPath plus a differently named daemon sibling, all
  // causal-ready on the harness-held socket (waitUntil, no parent pipe
  // liveness), with socket-sever cleanup in finally (never a raw-pid
  // kill) and daemon survival asserted after parent+child socket close.
  assert.ok(src.includes('spawnRealKillTree'), 'real-kill tree spawner');
  assert.ok(src.includes('cleanupRealKillTree'), 'real-kill deterministic cleanup');
  assert.ok(src.includes("spawnRole(process.execPath,'child')"), 'same-image child via parent process.execPath');
  assert.ok(src.includes("spawnRole(process.env.WS_BRIDGE_KILL_DAEMON_EXE,'daemon')"), 'daemon sibling from copied daemon exe');
  // Windows job-object trap: libuv binds non-detached spawns to a
  // KILL_ON_JOB_CLOSE job, so parent death would kill grandchildren
  // too. Both grandchildren must share the single spawnRole helper
  // with detached:true + ignored stdio (still in the parent tree for
  // taskkill /T, but surviving parent death); the fixture parent
  // spawn itself must stay non-detached (exactly one detached spawn).
  assert.ok(src.includes("{stdio:'ignore',env:env,windowsHide:true,detached:true}"), 'spawnRole: both grandchildren detached with ignored stdio');
  assert.equal(src.split('function spawnRole(file,role){').length - 1, 1, 'single spawnRole helper shared by both grandchildren');
  assert.equal(src.split('detached:true').length - 1, 1, 'only spawnRole spawns detached');
  assert.match(src, /parent = spawn\(testExe, \['-e', REALKILL_PARENT_SCRIPT\], \{\s*stdio: \['ignore', 'pipe', 'pipe', 'ipc'\],\s*timeout: PROCESS_TIMEOUT_MS,\s*env, windowsHide: true,\s*\}\);/, 'fixture parent spawn stays non-detached');
  assert.ok(src.includes('net.createServer'), 'harness-held local socket server');
  assert.ok(src.includes('waitUntil'), 'waitUntil causal waits');
  // Cleanup never terminates by raw pid: child and parent scripts exit
  // themselves on harness socket close/error, grandchild identities
  // arrive via the trusted parent IPC channel, the spawned parent is
  // stopped only through its handle, and the sole process.kill callsite
  // left in the harness is the signal-0 liveness probe.
  assert.equal(src.split("sock.on('close',function(){process.exit(0);})").length - 1, 2, 'child and parent exit on socket close');
  assert.equal(src.split("sock.on('error',function(){process.exit(0);})").length - 1, 2, 'child and parent exit on socket error');
  assert.ok(src.includes('process.send({childPid:child.pid,daemonPid:daemon.pid})'), 'grandchild identities via trusted parent IPC');
  assert.equal(src.split('process.kill(').length - 1, 1, 'exactly one raw-pid callsite remains in the harness');
  assert.ok(src.includes('process.kill(pid, 0)'), 'raw pid use is liveness-only signal 0');
  assert.ok(!src.includes("'SIGTERM'") && !src.includes("'SIGKILL'"), 'no raw-pid termination signal anywhere in the harness');
  assert.match(src, /if \(tree\.parentSpawned && tree\.parent\) \{\s*await stopChild\(tree\.parent\);/, 'cleanup stops only a spawned parent handle');
  assert.ok(src.includes("'real-kill cleanup: fixture processes exited'"), 'cleanup awaits termination via waitUntil');
  assert.ok(!src.includes('cleanup is best-effort'), 'cleanup timeouts are not swallowed');
  assert.ok(src.includes("installTree.daemonAlive()"), 'daemon survival after install close');
  assert.ok(src.includes("uninstallTree.daemonAlive()"), 'daemon survival after uninstall close');
  assert.ok(src.includes("ctx.install('real-kill', ['/P'])"), 'real-kill /P install phase');
  assert.ok(src.includes("assertNoLeakedOutput(r, 'real-kill install')"), 'real-kill install asserts no leaked installer output');
  assert.ok(src.includes("assertNoLeakedOutput(r, 'real-kill uninstall')"), 'real-kill uninstall asserts no leaked installer output');
  assert.ok(src.includes("const STDIO_CAPTURE = ['ignore', 'pipe', 'pipe'];"), 'installer stdio stays captured, never ignored to hide a leak');
  assert.ok(!src.includes("taskkill.exe\" /T"), 'no tree-kill flag anywhere in the harness');
  // Installer/uninstaller (and makensis) run with TMP/TEMP isolated in
  // the fixture temp dir, so a diagnostic-log failure can never
  // overwrite the user log; the close log name is pinned in one place.
  assert.ok(src.includes('TMP: h.fixtureTemp'), 'isolated TMP');
  assert.ok(src.includes('TEMP: h.fixtureTemp'), 'isolated TEMP');
  assert.ok(src.includes("'werkschaft-install-close.log'"), 'diagnostic log name pinned');
  // Makensis safety + zero-warning gate live in the exported helpers.
  assert.ok(src.includes("'/DMAINBINARYNAME=' + h.realKillImage"), 'pid-unique define built from harness image');
  assert.ok(src.includes('findMakensisWarning'), 'warning rejection helper');
  assert.ok(src.includes('r.stdout'), 'warnings captured from stdout too');
});

test('real-kill compile: pid-unique /D immediately before script; makensis warnings rejected from stdout', (t) => {
  const base = tmp(t);
  const h = harness.buildHarness(base);
  const outFile = path.join(base, 'real-kill-setup.exe');
  const args = harness.buildMakensisArgs(h, 'real-kill', outFile);
  assert.equal(args[args.length - 2], '/DMAINBINARYNAME=' + h.realKillImage,
    'define immediately before the script');
  assert.equal(args[args.length - 1], h.scripts['real-kill'], 'script path last');
  assert.equal(args.filter(arg => arg.indexOf('/DMAINBINARYNAME=') === 0).length, 1, 'exactly one define');
  assert.notEqual(h.realKillImage, 'werkschaft-desktop.exe', 'never the production image');
  for (const variant of harness.VARIANTS) {
    if (variant === 'real-kill') continue;
    const other = harness.buildMakensisArgs(h, variant, outFile);
    assert.ok(!other.some(arg => arg.indexOf('/DMAINBINARYNAME=') === 0), variant + ' carries no override');
    assert.equal(other[other.length - 1], h.scripts[variant], variant + ' script last');
  }
  // Warnings on either stream fail; clean makensis chatter passes.
  assert.ok(harness.findMakensisWarning('Processing script ...\nWarning: command line '), 'stdout warning detected');
  assert.ok(harness.findMakensisWarning('error text\nwarning #4210: unused'), 'stderr-style warning detected');
  assert.equal(harness.findMakensisWarning('Processing script...\nOutput: "setup.exe"\n'), null, 'clean output passes');
  assert.equal(harness.findMakensisWarning(''), null, 'empty output passes');
  assert.ok(harness.fixtureEnv(h).TMP === h.fixtureTemp && harness.fixtureEnv(h).TEMP === h.fixtureTemp,
    'fixture env isolates both TMP and TEMP');
});

test('real-kill guard regression: injected extra process command rejected; cleanup never kills by pid', () => {
  // The shared guard accepts exactly the three allowed commands...
  assert.doesNotThrow(() => harness.assertRealKillCommands([...harness.REAL_KILL_COMMANDS]));
  // Every allowed command is the /OEM form behind exactly one cmd
  // wrapper, with no pipeline or find.exe stage.
  for (const cmd of harness.REAL_KILL_COMMANDS) {
    assert.ok(cmd.startsWith('nsExec::ExecToStack /OEM /TIMEOUT='), 'OEM bounded command: ' + cmd);
    assert.equal(cmd.split('cmd.exe').length - 1, 1, 'exactly one cmd wrapper: ' + cmd);
    assert.ok(!cmd.includes('|') && !cmd.includes('find.exe') && !cmd.includes('&&'), 'no shell pipeline: ' + cmd);
  }
  // The no-leak check itself: clean streams pass, either leaked stream
  // fails with the leaked text in the message.
  assert.doesNotThrow(() => harness.assertNoLeakedOutput({ stdout: '', stderr: '' }, 'fixture'));
  assert.throws(() => harness.assertNoLeakedOutput({ stdout: 'leaked-out', stderr: '' }, 'fixture'),
    /fixture: installer leaked stdout: leaked-out/);
  assert.throws(() => harness.assertNoLeakedOutput({ stdout: '', stderr: 'leaked-err' }, 'fixture'),
    /fixture: installer leaked stderr: leaked-err/);
  // ...and rejects every injected variant, including commands that are
  // NOT ExecToStack lines (the old filter only matched those lines).
  for (const extra of [
    'nsExec::Exec taskkill.exe /F /IM evil.exe',
    'Exec tasklist.exe /FO CSV',
    'nsExec::ExecToStack /TIMEOUT=5000 evil',
    'Exec "$SYSDIR\\cmd.exe" /D /C evil.exe',
    harness.RECOVER_COMMAND,
  ]) {
    assert.throws(() => harness.assertRealKillCommands([...harness.REAL_KILL_COMMANDS, extra]),
      /only the three exact process commands/, 'injected command rejected: ' + extra);
  }
  // End to end through the native transform guard: an extra nsExec
  // process command appended to the real source (not an ExecToStack
  // line, so only the all-lines guard matches it) fails the transform.
  assert.throws(() => harness.transformBridgeSource(
    PROD + '\nnsExec::Exec taskkill.exe /F /IM evil.exe\n',
    { installRoot: 'C:\\Fixture\\Werkschaft', variant: 'real-kill', mainBinaryName: 'werkschaft-close-test-99999.exe' }),
    /only the three exact process commands/);
  // Cleanup contract: termination happens only via harness socket
  // sever plus spawn handles, never by a raw pid with a signal.
  const src = fs.readFileSync(path.join(__dirname, 'bridge-native.cjs'), 'utf8');
  assert.ok(!/process\.kill\([^)]*,\s*['"]/.test(src), 'no process.kill with a signal argument');
  assert.ok(src.includes('tree.server.close'), 'cleanup closes the listening server');
  assert.ok(src.includes('sock.destroy()'), 'cleanup destroys harness-owned sockets');
});
