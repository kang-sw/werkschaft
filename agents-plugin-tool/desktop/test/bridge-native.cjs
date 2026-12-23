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
// /D ever passed except the real-kill MAINBINARYNAME define below), HKCU
// writes and shortcut creation/deletion are dropped or stubbed, the
// fixture root is forced into $INSTDIR at the start of both sections,
// TMP/TEMP point at a fixture temp dir, and /REBOOTOK instructions are
// stripped, so nothing touches the real user registry, shortcuts, shell
// or processes and no privileged (pending reboot) registration can happen;
// the installer runs unelevated (RequestExecutionLevel user, unchanged).
// The one approved filesystem exception is the close-failure diagnostic
// overwrite-mode write to $TEMP\werkschaft-install-close.log (mode w);
// with TMP/TEMP isolated that file lands in the fixture temp dir, never
// the user's real temp profile. In every non-real variant the three
// nsExec::ExecToStack command lines are stubbed (Push "fixture-no-match"
// then Push "0", so WSReadExecFrame, the sentinel drain and every
// variable still run); the real-kill variant instead keeps all three
// commands real against a pid-unique copied-node image
// (werkschaft-close-test-<pid>.exe) whose compile-time guard rejects any
// other MAINBINARYNAME, and the installer kills only that fixture tree.
// The fourth process command, the daemon-recovery helper invocation, is
// stubbed in EVERY variant (Push "fixture-no-match" then Push "1", a
// refusing helper) so test-mode builds never execute a helper binary
// on the host; its real behavior is covered by the Go daemon-recover
// suites and the static contracts, never by a fixture dummy. The
// daemon share-lock probe behind locked-install eligibility is a
// read-only CreateFileW open/close on the typed fixture file (no
// process command), so it runs for real in fixture variants where
// the directory access-denied path is reached and closes untouched
// when the fixture helper is unlocked.
// The harness itself never terminates a process by a raw pid: cleanup
// severs its own sockets (grandchildren exit on socket close/error),
// stops the spawned parent through its handle, and uses reported pids
// only for signal-0 liveness. Faults are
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
const net = require('node:net');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const win = require('../scripts/package-win.cjs');
const { suiteBudgetMs, waitUntil } = require('../../internal/wstestutil/js/testwait.cjs');

const DESKTOP = path.resolve(__dirname, '..');
const BRIDGE = path.join(DESKTOP, 'installer', 'bridge.nsi');
const VERSION = '0.56.0-canary.3';
const PROCESS_TIMEOUT_MS = suiteBudgetMs();
const VARIANTS = ['base', 'obstacle', 'engine-abort', 'rollback', 'restore-fault', 'real-kill'];
const LOCK_NAME = '.werkschaft-install.lock';
const COMMIT_NAME = '.werkschaft-committed';
const CLOSE_LOG_NAME = 'werkschaft-install-close.log';
const FIXTURE_NO_MATCH = 'fixture-no-match';
const REAL_KILL_IMAGE_RE = /^werkschaft-close-test-\d+\.exe$/;
const REAL_KILL_DAEMON_IMAGE_RE = /^werkschaft-close-daemon-\d+\.exe$/;

function realKillImageName(pid) {
  return 'werkschaft-close-test-' + pid + '.exe';
}

function realKillDaemonImageName(pid) {
  return 'werkschaft-close-daemon-' + pid + '.exe';
}

// The only process commands the real-kill variant may carry, verbatim:
// two tasklist probes and one taskkill, all ExecToStack. Shared by the
// transform guard below and bridge-transaction.test.cjs so the exact
// strings live in exactly one place.
const REAL_KILL_COMMANDS = [
  'nsExec::ExecToStack /OEM /TIMEOUT=5000 \'"$SYSDIR\\cmd.exe" /D /S /C ""$SYSDIR\\tasklist.exe" /FO CSV /NH /FI "IMAGENAME eq __ws_no_such_image_7c41d9e2__.exe""\'',
  'nsExec::ExecToStack /OEM /TIMEOUT=5000 \'"$SYSDIR\\cmd.exe" /D /S /C ""$SYSDIR\\tasklist.exe" /FO CSV /NH /FI "IMAGENAME eq ${MAINBINARYNAME}""\'',
  'nsExec::ExecToStack /OEM /TIMEOUT=10000 \'"$SYSDIR\\cmd.exe" /D /S /C ""$SYSDIR\\taskkill.exe" /F /IM ${MAINBINARYNAME}"\''
];

// The daemon-recovery helper command, verbatim. Unlike the three
// commands above it is stubbed in every variant (see the header), so
// it is deliberately absent from REAL_KILL_COMMANDS: real-kill builds
// carry it only as the fixture Push pair with a "1" exit token.
const RECOVER_COMMAND =
  'nsExec::ExecToStack /OEM /TIMEOUT=90000 \'"$SYSDIR\\cmd.exe" /D /S /C ""$WSRecoverBinary" daemon-recover --action=$WSRecoverAction"\'';

// The two Win32 lines behind the locked-install eligibility gate,
// verbatim: the shared bounded rename is MoveFileW with its ?e error
// popped immediately, and the directory access-denied path is proven
// by a share-mode-0 CreateFileW probe on the typed installed daemon
// helper, likewise with its ?e error popped immediately. Neither
// line executes a process: the helper command above stays stubbed in
// every variant, and the probe only opens/closes the fixture file.
const RENAME_MOVEFILE_COMMAND =
  'System::Call \'kernel32::MoveFileW(w "$WSRenameSrc", w "$WSRenameDst") i .r0 ?e\'';
const DAEMON_LOCK_PROBE_COMMAND =
  'System::Call \'kernel32::CreateFileW(w "$WSDaemonLockPath", i 1, i 0, p 0, i 3, i 2097280, p 0) p .r0 ?e\'';

function escapeRegExp(text) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

// Build the stub/presence regex for one allowed command from the single
// REAL_KILL_COMMANDS literal above, so the transform cannot drift from
// the allowlist by carrying a second copy of each command line.
function realKillLineRe(command, indent) {
  return new RegExp(indent + escapeRegExp(command));
}

// Match EVERY process-command line (any nsExec/taskkill/tasklist text,
// not just ExecToStack lines, so an injected Exec/nsExec variant is
// caught too) against the three allowed commands.
function assertRealKillCommands(lines) {
  const found = lines.filter(line => /nsExec::|taskkill|tasklist|cmd\.exe/i.test(line));
  assert.deepEqual(found, REAL_KILL_COMMANDS,
    'real-kill may carry only the three exact process commands');
}

// A Node/libuv-launched installer inherits this harness's descriptors;
// if a process command bypasses nsExec's pipes its output leaks onto
// the installer's own stdout/stderr instead of staying captured.
// The spawn stdio stays pipe-captured (never ignored) so such a leak
// is observable here; on success both streams must be empty. Callers
// assert the exit code first with the streams in the message, so a
// failing run keeps its full diagnostics.
function assertNoLeakedOutput(r, label) {
  assert.equal(r.stdout, '', label + ': installer leaked stdout: ' + r.stdout);
  assert.equal(r.stderr, '', label + ': installer leaked stderr: ' + r.stderr);
}

function fixtureEnv(h) {
  assert.ok(h && typeof h.fixtureTemp === 'string' && h.fixtureTemp.length > 0,
    'fixture harness requires fixtureTemp for TMP/TEMP isolation');
  return { ...process.env, TMP: h.fixtureTemp, TEMP: h.fixtureTemp };
}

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
  // The real-kill image is pid-unique and never the production image:
  // an explicit override must match the same shape, otherwise the
  // harness derives it from this process, so a transformed real-kill
  // source compiled by hand outside this process cannot silently fall
  // back to werkschaft-desktop.exe (see the compile-time guard below).
  let realKillImage = null;
  if (variant === 'real-kill') {
    if (opts.mainBinaryName !== undefined) {
      assert.ok(REAL_KILL_IMAGE_RE.test(opts.mainBinaryName),
        'real-kill image must be a pid-unique werkschaft-close-test-<pid>.exe, got ' + opts.mainBinaryName);
      realKillImage = opts.mainBinaryName;
    } else {
      realKillImage = realKillImageName(process.pid);
    }
    assert.notEqual(realKillImage, 'werkschaft-desktop.exe', 'real-kill must never target the production image');
  }
  assert.ok(typeof installRoot === 'string' && installRoot.length > 0 && !/["\r\n$]/.test(installRoot),
    'fixture install root must be a plain path without quotes, line breaks or $ (NSIS interpolation)');
  // Normalize CRLF/CR sources up front so every asserted substitution
  // below sees LF text regardless of the checked-out line endings.
  let s = source.replace(/\r\n?/g, '\n');
  // Locked-install eligibility stays explicit in every variant: the
  // shared rename is the one MoveFileW line with its error popped
  // immediately (never the bare NSIS Rename, whose failure carries
  // no Win32 code), and the daemon share-lock probe is present
  // exactly once, likewise popped immediately. Drift here must fail
  // the transform loudly instead of silently changing which backup
  // failures may reach the (stubbed) helper.
  {
    const srcLines = codeLines(s);
    const renameAt = srcLines.indexOf(RENAME_MOVEFILE_COMMAND);
    assert.ok(renameAt >= 0 && srcLines.indexOf(RENAME_MOVEFILE_COMMAND, renameAt + 1) < 0,
      'transform lock-evidence drift: exactly one MoveFileW rename line');
    assert.equal(srcLines[renameAt + 1], 'Pop $WSRenameErr',
      'transform lock-evidence drift: MoveFileW ?e popped immediately');
    assert.ok(!srcLines.some(line => line.startsWith('Rename ')),
      'transform lock-evidence drift: no bare NSIS Rename line remains');
    const probeAt = srcLines.indexOf(DAEMON_LOCK_PROBE_COMMAND);
    assert.ok(probeAt >= 0 && srcLines.indexOf(DAEMON_LOCK_PROBE_COMMAND, probeAt + 1) < 0,
      'transform lock-evidence drift: exactly one daemon lock-probe line');
    assert.equal(srcLines[probeAt + 1], 'Pop $WSDaemonLockErr',
      'transform lock-evidence drift: lock-probe ?e popped immediately');
  }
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
  // Process-command handling. Non-real variants stub the three
  // nsExec::ExecToStack command lines: Push the fixture output first,
  // then the "0" exit token, so WSReadExecFrame still pops exit/output/
  // sentinel in order and every caller variable is preserved. Both
  // tasklist sites push the identical nonempty fixture string, so the
  // known-absent reference learned in AppRunning matches the real-image
  // query and confirms absence; the taskkill site pushes the same
  // success shape. The real-kill variant keeps all three command lines
  // byte-exact and instead arms the compile-time MAINBINARYNAME guard.
  // The recovery helper line is stubbed in every variant with a "1"
  // exit token (a refusing helper): test-mode builds must never execute
  // a helper on the host, and a refusal keeps every caller on its
  // pre-existing fail-safe path.
  const tasklistKnownAbsentRe = realKillLineRe(REAL_KILL_COMMANDS[0], '    ');
  const tasklistImageRe = realKillLineRe(REAL_KILL_COMMANDS[1], '  ');
  const taskkillRe = realKillLineRe(REAL_KILL_COMMANDS[2], '    ');
  const recoverRe = realKillLineRe(RECOVER_COMMAND, '    ');
  s = mustReplaceRe(s, recoverRe,
    '    Push "' + FIXTURE_NO_MATCH + '"\n    Push "1"', 'stub daemon-recover helper (every variant)');
  if (variant === 'real-kill') {
    for (const [re, label] of [[tasklistKnownAbsentRe, 'real tasklist known-absent'], [tasklistImageRe, 'real tasklist image'], [taskkillRe, 'real taskkill']]) {
      const found = s.match(new RegExp(re.source, 'g'));
      assert.equal(found ? found.length : 0, 1, 'transform ' + label + ': expected exactly 1 match');
    }
    assert.equal(s.split(FIXTURE_NO_MATCH).length - 1, 1,
      'transform real-kill: only the always-stubbed helper line carries the fixture stub');
    assert.ok(s.includes('Push "' + FIXTURE_NO_MATCH + '"\n    Push "1"'),
      'transform real-kill: the sole fixture stub is the refusing helper pair');
    const guard = '!ifndef MAINBINARYNAME\n' +
      '  !error "real-kill fixture requires /DMAINBINARYNAME=' + realKillImage + ' immediately before the script"\n' +
      '!endif\n' +
      '!if "${MAINBINARYNAME}" != "' + realKillImage + '"\n' +
      '  !error "real-kill fixture requires /DMAINBINARYNAME=' + realKillImage + ' immediately before the script"\n' +
      '!endif';
    s = mustReplaceRe(s, /!ifndef MAINBINARYNAME\n  !define MAINBINARYNAME "werkschaft-desktop\.exe"\n!endif/,
      guard, 'real-kill MAINBINARYNAME compile-time guard');
  } else {
    s = mustReplaceRe(s, tasklistKnownAbsentRe,
      '    Push "' + FIXTURE_NO_MATCH + '"\n    Push "0"', 'stub tasklist known-absent');
    s = mustReplaceRe(s, tasklistImageRe,
      '  Push "' + FIXTURE_NO_MATCH + '"\n  Push "0"', 'stub tasklist image');
    s = mustReplaceRe(s, taskkillRe,
      '    Push "' + FIXTURE_NO_MATCH + '"\n    Push "0"', 'stub taskkill');
  }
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
  // Every variant stays registry/shortcut/reboot isolated. Only the
  // real-kill variant may carry real process commands, and then only
  // the three exact allowed lines among ALL process-command lines
  // (assertRealKillCommands; the helper line is stubbed above in this
  // variant too); every other variant must have no
  // nsExec/taskkill/tasklist text at all.
  const forbidden = [/\$LOCALAPPDATA/, /InstallDirRegKey/, /\bWriteReg(?:Str|DWORD)\b/,
    /\bDeleteReg(?:Key|Value)\b/, /\/REBOOTOK/, /^Exec\s/m];
  if (variant !== 'real-kill') forbidden.push(/nsExec::/, /taskkill/, /tasklist/, /cmd\.exe/);
  for (const re of forbidden) assert.ok(!re.test(code), 'transformed source still contains ' + re);
  if (variant === 'real-kill') {
    assertRealKillCommands(codeLines(s));
    assert.ok(!code.includes('!define MAINBINARYNAME "werkschaft-desktop.exe"'),
      'real-kill must not carry the production image default');
    assert.ok(code.includes('!if "${MAINBINARYNAME}" != "' + realKillImage + '"'),
      'real-kill compile-time guard pins the pid-unique image');
    assert.equal(codeLines(s).filter(line => line.includes('!error "real-kill fixture requires /DMAINBINARYNAME=' + realKillImage)).length, 2,
      'real-kill guard errors on missing or wrong override');
  } else {
    const lines = codeLines(s);
    const stubAt = lines.map((line, index) => line === 'Push "' + FIXTURE_NO_MATCH + '"' ? index : -1).filter(index => index >= 0);
    assert.equal(stubAt.length, 4, 'exactly four fixture Push stubs in ' + variant);
    for (const at of stubAt.slice(0, 3)) assert.equal(lines[at + 1], 'Push "0"', 'each process stub pushes the 0 exit token next');
    assert.equal(lines[stubAt[3] + 1], 'Push "1"', 'the helper stub (last, in source order) pushes the refusing 1 exit token');
  }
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
  const fixtureTemp = path.join(base, 'fixture-temp');
  fs.mkdirSync(fixtureTemp, { recursive: true });
  const realKillImage = realKillImageName(process.pid);
  const realKillDaemonImage = realKillDaemonImageName(process.pid);
  assert.ok(REAL_KILL_IMAGE_RE.test(realKillImage), 'real-kill image shape');
  assert.ok(REAL_KILL_DAEMON_IMAGE_RE.test(realKillDaemonImage), 'real-kill daemon image shape');
  assert.notEqual(realKillImage, 'werkschaft-desktop.exe', 'real-kill never targets production');
  const prod = fs.readFileSync(BRIDGE, 'utf8');
  const scripts = {};
  for (const variant of VARIANTS) {
    const scriptPath = path.join(base, 'bridge-' + variant + '.nsi');
    const opts = { installRoot, variant };
    if (variant === 'real-kill') opts.mainBinaryName = realKillImage;
    fs.writeFileSync(scriptPath, transformBridgeSource(prod, opts), 'utf8');
    scripts[variant] = scriptPath;
  }
  return { base, sourceDir, entries, nshPath, jsonPath: nshPath + '.json', installRoot, fixtureTemp, realKillImage, realKillDaemonImage, scripts };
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
function runProcess(exe, args, opts) {
  const o = opts || {};
  const spawnOpts = { timeout: PROCESS_TIMEOUT_MS, stdio: STDIO_CAPTURE };
  if (o.env) spawnOpts.env = o.env;
  return spawnCollect(exe, args, spawnOpts);
}

// Uninstall only: NSIS `_?=` must remain the final raw, unquoted
// remainder of the command line (it consumes everything after it,
// spaces included), so this copy runs with windowsVerbatimArguments and
// a manually quoted argv0 for its own possibly-spaced path. The spawn
// file itself stays unquoted: a quoted filename passed to spawn is
// looked up literally by libuv and fails ENOENT on Windows, so only
// argv0 carries the quotes and `args` stay raw (final `_?=` intact).
function runUninstallProcess(exe, args, opts) {
  const o = opts || {};
  return spawnCollect(exe, args, {
    argv0: '"' + exe + '"', windowsVerbatimArguments: true,
    timeout: PROCESS_TIMEOUT_MS, stdio: STDIO_CAPTURE,
    ...(o.env ? { env: o.env } : {}),
  });
}

// Cleanup for every fixture holder process, on success and on
// assertion failure alike (callers invoke this from `finally`). The
// 'close' listener is attached before kill so an exit racing the kill
// cannot be missed, and a child that already signalled exit
// (exitCode/signalCode set) is not waited on.
async function stopChild(child) {
  if (child.exitCode !== null || child.signalCode !== null) {
    return;
  }
  const closed = once(child, 'close');
  child.kill();
  await closed;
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
// whose IPC 'ready' message is the causal barrier before the installer runs.
async function spawnLockHolder(lockPath) {
  fs.writeFileSync(lockPath, '');
  const script = "const fs=require('fs'); fs.openSync(process.env.WS_BRIDGE_FIXTURE_LOCK,'r+');" +
    "process.send('ready'); process.stdin.resume();";
  const holder = spawn(process.execPath, ['-e', script], {
    stdio: ['pipe', 'pipe', 'pipe', 'ipc'],
    timeout: PROCESS_TIMEOUT_MS,
    env: { ...process.env, WS_BRIDGE_FIXTURE_LOCK: lockPath },
  });
  try {
    const message = await waitForMessage(holder, 'lock holder');
    assert.equal(message, 'ready');
  } catch (err) {
    await stopChild(holder);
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
    timeout: PROCESS_TIMEOUT_MS,
  });
  try {
    const message = await waitForMessage(child, 'locked backup exe');
    assert.equal(message, 'ready');
  } catch (err) {
    await stopChild(child);
    throw err;
  }
  return { child, exePath, size, dir: path.join(ctx.root, backupName) };
}

function pidAlive(pid) {
  if (typeof pid !== 'number' || !(pid > 0)) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (err) {
    return Boolean(err && err.code === 'EPERM');
  }
}

// Real-kill grandchildren keep themselves alive on a socket held by this
// harness process, never on a parent-owned pipe: parent death closes no
// pipe of theirs, so the daemon sibling staying connected after the
// parent dies proves the installer used no tree kill. The same socket
// gives causal ready (one ready line per role) and causal death (the
// server-side close) for every process in the tree. Cleanup severs the
// harness-owned sockets and every fixture process then exits itself on
// socket close/error; identities come from the trusted spawn handle
// (parent) and the parent's IPC channel (grandchildren) and are used
// only for signal-0 liveness, never to terminate a raw pid.
const REALKILL_CHILD_SCRIPT = "const net=require('net');" +
  "const sock=net.connect(Number(process.env.WS_BRIDGE_KILL_PORT),'127.0.0.1',function(){" +
  "sock.write('ready:'+process.env.WS_BRIDGE_KILL_ROLE+'\\n');});" +
  "sock.on('close',function(){process.exit(0);});" +
  "sock.on('error',function(){process.exit(0);});";

// Windows trap: libuv assigns a JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE job
// to non-detached spawns, so killing the parent by image name would
// also kill its non-detached grandchildren and fake the daemon-
// survival proof. spawnRole therefore spawns BOTH grandchildren
// detached (stdio already ignored): detached on Windows still keeps
// them in the parent's process tree (taskkill /T can reach them) but
// not bound to the parent's job, so they survive parent death
// independently. The fixture parent spawn itself stays non-detached.
const REALKILL_PARENT_SCRIPT = "const net=require('net');const{spawn}=require('child_process');" +
  "function spawnRole(file,role){const env=Object.assign({},process.env,{WS_BRIDGE_KILL_ROLE:role});" +
  "const c=spawn(file,['-e',process.env.WS_BRIDGE_KILL_CHILD_SCRIPT],{stdio:'ignore',env:env,windowsHide:true,detached:true});" +
  "c.on('error',function(){});return c;}" +
  "const child=spawnRole(process.execPath,'child');" +
  "const daemon=spawnRole(process.env.WS_BRIDGE_KILL_DAEMON_EXE,'daemon');" +
  "process.send({childPid:child.pid,daemonPid:daemon.pid});" +
  "const sock=net.connect(Number(process.env.WS_BRIDGE_KILL_PORT),'127.0.0.1',function(){" +
  "sock.write('ready:parent\\n');});" +
  "sock.on('close',function(){process.exit(0);});" +
  "sock.on('error',function(){process.exit(0);});";

async function cleanupRealKillTree(tree) {
  if (!tree) return;
  // Sever harness-owned sockets first: every fixture process exits
  // itself on its socket close/error (grandchildren included), so
  // nothing is ever terminated by a raw pid reported over a socket.
  if (tree.sockets) {
    for (const sock of [...tree.sockets]) sock.destroy();
  }
  if (tree.server) {
    await new Promise((resolve) => {
      try { tree.server.close(() => resolve()); } catch (err) { resolve(); }
    });
  }
  // Stop the parent only through its spawn handle, and only when it
  // actually spawned: stopChild on a never-spawned handle waits for a
  // 'close' that may never come and hangs cleanup.
  if (tree.parentSpawned && tree.parent) {
    await stopChild(tree.parent);
  }
  // Await real termination; a timeout here is a failure, not swallowed.
  await waitUntil('real-kill cleanup: fixture processes exited', () => {
    const livePids = [tree.parentPid, tree.childPid, tree.daemonPid].filter(pid => pid && pidAlive(pid));
    const openRoles = ['parent', 'child', 'daemon'].filter(role => tree.ready[role] && !tree.closed[role]);
    return livePids.length === 0 && openRoles.length === 0
      ? { ok: true }
      : { ok: false, detail: JSON.stringify({ livePids, openRoles }) };
  });
}

// Spawn the three-process fixture tree: a copied node.exe named with the
// pid-unique test image (the taskkill target), its same-image child
// (spawned from its own process.execPath, so both share the test image
// name), and a differently named daemon sibling. All three connect to
// the harness-held loopback server while the parent reports grandchild
// identities over its IPC channel; waitUntil resolves only when every
// role has causally reported ready, is still open and alive (signal-0),
// and no role has closed or died before ready.
async function spawnRealKillTree(h) {
  assert.ok(REAL_KILL_IMAGE_RE.test(h.realKillImage), 'test image shape');
  assert.ok(REAL_KILL_DAEMON_IMAGE_RE.test(h.realKillDaemonImage), 'daemon image shape');
  const dir = path.join(h.base, 'real-kill-tree');
  fs.mkdirSync(dir, { recursive: true });
  const testExe = path.join(dir, h.realKillImage);
  const daemonExe = path.join(dir, h.realKillDaemonImage);
  if (!fs.existsSync(testExe)) fs.copyFileSync(process.execPath, testExe);
  if (!fs.existsSync(daemonExe)) fs.copyFileSync(process.execPath, daemonExe);
  const tree = {
    ready: {}, closed: {}, sockets: new Set(), sockRole: new Map(),
    spawnError: null, server: null, parent: null, parentSpawned: false,
    parentPid: 0, childPid: 0, daemonPid: 0,
  };
  const onLine = (line, sock) => {
    if (line.startsWith('error:')) { tree.spawnError = line; return; }
    const parts = line.split(':');
    if (parts[0] !== 'ready') return;
    const role = parts[1];
    tree.ready[role] = true;
    tree.sockRole.set(sock, role);
  };
  const server = net.createServer((sock) => {
    tree.sockets.add(sock);
    let buf = '';
    sock.on('data', (chunk) => {
      buf += chunk.toString();
      let at = buf.indexOf('\n');
      while (at >= 0) {
        onLine(buf.slice(0, at).trim(), sock);
        buf = buf.slice(at + 1);
        at = buf.indexOf('\n');
      }
    });
    sock.on('close', () => {
      tree.sockets.delete(sock);
      const role = tree.sockRole.get(sock);
      if (role) tree.closed[role] = true;
    });
    sock.on('error', () => {});
  });
  tree.server = server;
  try {
    await new Promise((resolve, reject) => {
      const onError = (err) => reject(err);
      server.once('error', onError);
      server.listen(0, '127.0.0.1', () => { server.off('error', onError); resolve(); });
    });
  } catch (err) {
    await cleanupRealKillTree(tree);
    throw err;
  }
  const port = server.address().port;
  const env = {
    ...process.env,
    WS_BRIDGE_KILL_PORT: String(port),
    WS_BRIDGE_KILL_CHILD_SCRIPT: REALKILL_CHILD_SCRIPT,
    WS_BRIDGE_KILL_DAEMON_EXE: daemonExe,
  };
  let parent;
  try {
    parent = spawn(testExe, ['-e', REALKILL_PARENT_SCRIPT], {
      stdio: ['ignore', 'pipe', 'pipe', 'ipc'],
      timeout: PROCESS_TIMEOUT_MS,
      env, windowsHide: true,
    });
  } catch (err) {
    await cleanupRealKillTree(tree);
    throw err;
  }
  tree.parent = parent;
  let parentStderr = '';
  parent.stdout.on('data', () => {});
  parent.stderr.on('data', (chunk) => { parentStderr = (parentStderr + chunk).slice(-512); });
  // 'spawn' is the causal proof the OS process started; cleanup stops
  // the parent through this handle only once it fired, so a failed
  // spawn can never hang stopChild waiting for 'close'.
  parent.once('spawn', () => {
    tree.parentSpawned = true;
    tree.parentPid = parent.pid;
  });
  // Grandchild identities arrive only over the parent's IPC channel
  // (trusted: only the spawned parent handle can send on it), never
  // from socket reports, and are used solely for signal-0 liveness.
  parent.on('message', (msg) => {
    if (msg && msg.childPid > 0) tree.childPid = msg.childPid;
    if (msg && msg.daemonPid > 0) tree.daemonPid = msg.daemonPid;
    if (!tree.childPid || !tree.daemonPid) tree.spawnError = 'parent IPC missing grandchild pid';
  });
  parent.on('error', () => { if (!tree.spawnError) tree.spawnError = 'parent spawn error'; });
  // Fail fast (instead of burning the whole wait budget) when the parent
  // dies before every role reported ready; after ready, parent death is
  // the installer's own doing and is observed via the socket closes.
  parent.on('exit', (code, signal) => {
    if (!tree.spawnError && !(tree.ready.parent && tree.ready.child && tree.ready.daemon)) {
      tree.spawnError = 'parent exited before ready (code ' + code + ', signal ' + signal + ')' +
        (parentStderr ? ': ' + parentStderr.trim() : '');
    }
  });
  try {
    await waitUntil('real-kill tree ready (parent, same-image child, daemon sibling)', () => {
      if (tree.spawnError) throw new Error('real-kill spawn error: ' + tree.spawnError);
      const pids = { parent: tree.parentPid, child: tree.childPid, daemon: tree.daemonPid };
      const closedRole = Object.keys(pids).find(role => tree.closed[role]);
      if (closedRole) throw new Error('real-kill role closed before ready: ' + closedRole);
      const deadRole = Object.keys(pids).find(role => pids[role] > 0 && !pidAlive(pids[role]));
      if (deadRole) throw new Error('real-kill role died before ready: ' + deadRole);
      const ok = tree.parentSpawned && tree.ready.parent && tree.ready.child && tree.ready.daemon &&
        tree.parentPid > 0 && tree.childPid > 0 && tree.daemonPid > 0;
      return ok ? { ok: true } : { ok: false, detail: JSON.stringify({ ready: tree.ready, closed: tree.closed, parentSpawned: tree.parentSpawned, parentPid: tree.parentPid, childPid: tree.childPid, daemonPid: tree.daemonPid }) };
    });
    assert.equal(tree.parentPid, parent.pid, 'parent ready pid matches the spawned child');
    assert.ok(tree.childPid !== tree.parentPid && tree.daemonPid !== tree.parentPid && tree.childPid !== tree.daemonPid,
      'parent, child and daemon are three distinct processes');
  } catch (err) {
    await cleanupRealKillTree(tree);
    throw err;
  }
  tree.waitClosed = (roles) => waitUntil('real-kill processes terminated: ' + roles.join(','), () =>
    roles.every(role => tree.closed[role])
      ? { ok: true }
      : { ok: false, detail: JSON.stringify({ closed: tree.closed, ready: tree.ready }) });
  tree.daemonAlive = () => !tree.closed.daemon && pidAlive(tree.daemonPid);
  return tree;
}

// Makensis prints warnings to stdout as well as stderr; either stream
// carrying a warning line fails the compile (zero-warning gate).
function findMakensisWarning(text) {
  const match = String(text || '').match(/[^\n]*\bwarning\b[^\n]*/i);
  return match ? match[0] : null;
}

// Command safety for makensis, asserted before any compile runs: only
// the real-kill variant carries a MAINBINARYNAME define, it is the
// pid-unique fixture image (never the production name), and it sits
// immediately before the script path so nothing can shadow it.
function buildMakensisArgs(h, variant, outFile) {
  assert.ok(VARIANTS.indexOf(variant) >= 0, 'unknown variant ' + variant);
  const args = win.nsisArgs({
    source: h.sourceDir, outFile, version: VERSION, uninstallList: h.nshPath,
    icon: path.join(DESKTOP, 'icons', 'icon.ico'), script: h.scripts[variant],
  });
  if (variant === 'real-kill') {
    assert.ok(REAL_KILL_IMAGE_RE.test(h.realKillImage), 'real-kill image must be pid-unique');
    assert.notEqual(h.realKillImage, 'werkschaft-desktop.exe', 'real-kill must never target production');
    const define = '/DMAINBINARYNAME=' + h.realKillImage;
    args.splice(args.length - 1, 0, define);
    assert.equal(args[args.length - 2], define, 'real-kill define immediately before the script');
    assert.equal(args[args.length - 1], h.scripts[variant], 'script path stays last');
    assert.equal(args.filter(arg => arg.indexOf('/DMAINBINARYNAME=') === 0).length, 1,
      'exactly one MAINBINARYNAME define');
  } else {
    assert.ok(!args.some(arg => arg.indexOf('/DMAINBINARYNAME=') === 0),
      variant + ' must not override MAINBINARYNAME');
  }
  return args;
}

async function compileVariant(h, variant, outFile) {
  const args = buildMakensisArgs(h, variant, outFile);
  const r = await runProcess(win.findMakensis(), args, { env: fixtureEnv(h) });
  const warning = findMakensisWarning((r.stdout || '') + '\n' + (r.stderr || ''));
  assert.ok(!warning, 'makensis warning for ' + variant + ': ' + warning + '\n' + r.stdout + r.stderr);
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
  { name: 'real-kill', variant: 'real-kill', mode: 'passive' },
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
      await stopChild(holder);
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
      await stopChild(holder);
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
      await stopChild(locked.child);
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
      await stopChild(locked.child);
    }
  },
  // Real unstubbed close path, exercised twice: /P install over a live
  // pid-unique tree, then a fresh tree against the generated real-kill
  // uninstaller under /S. In both phases the copied-node parent and its
  // same-image child must die by image name while the differently named
  // daemon sibling (also a descendant of the parent) stays alive on its
  // harness socket, which no parent pipe can take down with the parent.
  'real-kill': async (ctx) => {
    ctx.reset();
    seedOldInstall(ctx.root);
    let installTree = null;
    try {
      installTree = await spawnRealKillTree(ctx.h);
      const r = await ctx.install('real-kill', ['/P']);
      assert.equal(r.code, 0, 'real-kill install exit: ' + r.stdout + r.stderr);
      assertNoLeakedOutput(r, 'real-kill install');
      expectNewInstall(ctx.root, ctx.h.entries);
      await installTree.waitClosed(['parent', 'child']);
      await waitUntil('real-kill same-image child pid exited', () => !pidAlive(installTree.childPid));
      assert.ok(!pidAlive(installTree.parentPid), 'test-image parent terminated');
      assert.ok(installTree.daemonAlive(),
        'different-image daemon sibling survived parent death (no tree kill)');
      assert.ok(!fs.existsSync(path.join(ctx.h.fixtureTemp, CLOSE_LOG_NAME)),
        'no close diagnostic log in fixture temp on success');
      expectNoLock(ctx.root);
    } finally {
      await cleanupRealKillTree(installTree);
    }
    let uninstallTree = null;
    try {
      uninstallTree = await spawnRealKillTree(ctx.h);
      const r = await ctx.uninstall();
      assert.equal(r.code, 0, 'real-kill uninstall exit: ' + r.stdout + r.stderr);
      assertNoLeakedOutput(r, 'real-kill uninstall');
      expectOwnedUninstalled(ctx.root);
      await uninstallTree.waitClosed(['parent', 'child']);
      await waitUntil('real-kill uninstall same-image child pid exited', () => !pidAlive(uninstallTree.childPid));
      assert.ok(!pidAlive(uninstallTree.parentPid), 'test-image parent terminated by uninstall close');
      assert.ok(uninstallTree.daemonAlive(),
        'different-image daemon sibling survived uninstall close');
      expectNoLock(ctx.root);
    } finally {
      await cleanupRealKillTree(uninstallTree);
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
      install(variant, args) { return runProcess(exes[variant], args, { env: fixtureEnv(h) }); },
      uninstall() {
        // Copy the generated uninstaller OUTSIDE the install root and run
        // the copy: an uninstaller running in place cannot delete itself.
        // `_?=<root>` stays the final raw argument, so a root with spaces
        // is consumed whole by NSIS.
        const generated = path.join(h.installRoot, 'uninstall.exe');
        assert.ok(fs.existsSync(generated), 'uninstaller present');
        const copy = path.join(h.base, 'uninstall-under-test.exe');
        fs.copyFileSync(generated, copy);
        return runUninstallProcess(copy, ['/S', '_?=' + h.installRoot], { env: fixtureEnv(h) });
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
  buildMakensisArgs, findMakensisWarning, fixtureEnv,
  realKillImageName, realKillDaemonImageName, spawnRealKillTree, cleanupRealKillTree,
  REAL_KILL_COMMANDS, RECOVER_COMMAND, RENAME_MOVEFILE_COMMAND, DAEMON_LOCK_PROBE_COMMAND,
  assertRealKillCommands, assertNoLeakedOutput,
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
