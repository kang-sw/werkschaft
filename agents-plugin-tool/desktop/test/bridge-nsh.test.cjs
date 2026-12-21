'use strict';
// Contract of installer/bridge.nsi, the NSIS installer that updates a Tauri
// 0.54.x currentUser install (and itself) in place. makensis does not run
// here; these assertions read the script's code lines (comments stripped).
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { nsisParameters } = require('../electron/update-install.cjs');

const SOURCE = fs.readFileSync(path.resolve(__dirname, '..', 'installer', 'bridge.nsi'), 'utf8');
const LINES = SOURCE.split(/\r?\n/).map(line => line.trim()).filter(line => line && !line.startsWith(';'));
const CODE = LINES.join('\n');

function section(start, end) {
  const from = LINES.findIndex(line => line.startsWith(start));
  assert.ok(from >= 0, `missing ${start}`);
  const to = LINES.findIndex((line, index) => index > from && line.startsWith(end));
  return LINES.slice(from, to < 0 ? undefined : to + 1);
}

const indexOf = (lines, pattern) => lines.findIndex(line => pattern.test(line));

test('identity: Werkschaft, werkschaft-desktop.exe, AUMID dev.werkschaft.desktop, user-level Unicode installer', () => {
  assert.ok(LINES.includes('Unicode true'));
  assert.ok(LINES.includes('RequestExecutionLevel user'));
  assert.ok(LINES.includes('!define PRODUCTNAME "Werkschaft"'));
  assert.ok(LINES.includes('!define MAINBINARYNAME "werkschaft-desktop.exe"'));
  assert.ok(LINES.includes('!define BUNDLEID "dev.werkschaft.desktop"'));
  assert.ok(LINES.includes('!define AUMID "${BUNDLEID}"'));
  assert.ok(LINES.includes('!define UNINSTKEY "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\${PRODUCTNAME}"'));
});

test('install directory: one TAURI_INSTDIR constant, marked to pin from v0.54.0', () => {
  const defines = LINES.filter(line => line.startsWith('!define TAURI_INSTDIR '));
  assert.deepEqual(defines, ['!define TAURI_INSTDIR "$LOCALAPPDATA\\${PRODUCTNAME}"']);
  const at = SOURCE.indexOf('!define TAURI_INSTDIR');
  assert.match(SOURCE.slice(Math.max(0, at - 400), at), /PIN FROM THE REAL v0\.54\.0 INSTALLER ONCE PUBLISHED/);
  assert.ok(LINES.includes('InstallDir "${TAURI_INSTDIR}"'));
  assert.equal(LINES.filter(line => line.startsWith('InstallDir ')).length, 1);
  assert.ok(LINES.includes('InstallDirRegKey HKCU "${MANUPRODUCTKEY}" ""'));
  assert.doesNotMatch(CODE, /\$LOCALAPPDATA\\Werkschaft|\$PROGRAMFILES/);
});

test('flags: /P /S /UPDATE /R are read only from the part before /ARGS', () => {
  const init = section('Function .onInit', 'FunctionEnd');
  const split = indexOf(init, /^Call SplitArguments$/);
  assert.ok(split > 0);
  for (const flag of ['/P', '/UPDATE', '/R']) {
    const at = indexOf(init, new RegExp(`^\\$\\{GetOptions\\} \\$OptHead "${flag}" `));
    assert.ok(at > split, `${flag} is parsed after the /ARGS split`);
  }
  assert.doesNotMatch(CODE, /\$\{GetOptions\} \$(0|CMDLINE) /);
  // /S is NSIS's own silent flag, tested through ${Silent}.
  assert.match(CODE, /\$\{If\} \$\{Silent\}/);
  const fn = section('Function SplitArguments', 'FunctionEnd');
  assert.ok(fn.includes('${If} $3 == " /ARGS"'));
  assert.ok(fn.includes('StrCpy $LaunchArgs $0 "" $3'));
  // Every flag the updater sends before /ARGS is one the script reads.
  const params = nsisParameters(['--hidden', 'a b']);
  const head = params.slice(0, params.indexOf(' /ARGS')).split(' ');
  assert.deepEqual(head, ['/P', '/UPDATE', '/R']);
  assert.match(nsisParameters([]), / \/ARGS$/);
  assert.ok(LINES.includes('SetAutoClose true'));
  assert.ok(section('Function SkipIfPassiveOrUpdate', 'FunctionEnd').includes('${OrIf} $UpdateMode = 1'));
});

test('/R relaunches after a passive or silent install with the /ARGS command line', () => {
  const launch = section('Function LaunchApp', 'FunctionEnd');
  assert.ok(launch.includes('Exec \'"$INSTDIR\\${MAINBINARYNAME}" $LaunchArgs\''));
  const success = section('Function .onInstSuccess', 'FunctionEnd');
  assert.ok(success.includes('${If} $RestartApp = 1'));
  assert.ok(success.includes('${If} ${Silent}'));
  assert.ok(success.includes('${OrIf} $PassiveMode = 1'));
  assert.ok(success.includes('Call LaunchApp'));
  assert.ok(LINES.includes('!define MUI_FINISHPAGE_RUN_FUNCTION LaunchApp'));
});

test('running app: waits, then closes only werkschaft-desktop.exe, never as a process tree', () => {
  assert.match(CODE, /tasklist\.exe \/NH \/FI "IMAGENAME eq \$\{MAINBINARYNAME\}"/);
  const kills = LINES.filter(line => /taskkill/i.test(line));
  assert.deepEqual(kills, ['nsExec::Exec \'"$SYSDIR\\taskkill.exe" /F /IM ${MAINBINARYNAME}\'']);
  assert.doesNotMatch(CODE, /taskkill[^\n]*\/T\b/i);
  assert.doesNotMatch(CODE, /ws-mcp|KillProcess|nsProcess/i);
  assert.ok(LINES.includes('Sleep 500'));
  const install = section('Section "Install"', 'SectionEnd');
  const uninstall = section('Section "Uninstall"', 'SectionEnd');
  assert.ok(indexOf(install, /^Call CloseRunningApp$/) < indexOf(install, /^File \/r /));
  assert.ok(uninstall.includes('Call un.CloseRunningApp'));
});

test('install: stages and validates the payload, then rename-asides owned entries and writes bundle-type nsis', () => {
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.some(line => line.startsWith('File /r "${SOURCE_DIR}')));
  assert.ok(install.includes('SetOutPath "$WSStageDir"'));
  // The old destructive pre-extraction overwrite is gone.
  assert.ok(!LINES.includes('RMDir /r "$INSTDIR\\daemon"'));
  assert.ok(!LINES.includes('RMDir /r "$INSTDIR\\resources"'));
  assert.ok(!LINES.includes('RMDir /r "$INSTDIR\\locales"'));
  assert.ok(!LINES.includes('WriteUninstaller "$INSTDIR\\uninstall.exe"'));
  // Staged bundle-type and uninstaller, validated with the owned list.
  assert.ok(install.includes('FileOpen $R0 "$WSStageDir\\resources\\bundle-type" w'));
  assert.equal(install[indexOf(install, /^FileWrite /)], 'FileWrite $R0 "nsis"');
  assert.ok(install.includes('WriteUninstaller "$WSStageDir\\uninstall.exe"'));
  assert.ok(install.includes('!insertmacro WS_OWNED_ENTRIES WS_VALIDATE_STAGED'));
  // Validation precedes any move of the existing installation, and the
  // output directory is reset to $INSTDIR before renaming begins.
  const validate = install.indexOf('!insertmacro WS_OWNED_ENTRIES WS_VALIDATE_STAGED');
  const backup = install.indexOf('!insertmacro WS_OWNED_ENTRIES WS_BACKUP_ONE');
  assert.ok(validate > 0 && backup > validate);
  assert.ok(install.indexOf('SetOutPath "$INSTDIR"') > 0);
  assert.ok(install.indexOf('SetOutPath "$INSTDIR"') < backup);
  assert.ok(install.findIndex(line => line.startsWith('File /r ')) < validate);
  // Separate backup and install passes, in that order.
  const installPass = install.indexOf('!insertmacro WS_OWNED_ENTRIES WS_INSTALL_ONE');
  assert.ok(installPass > backup);
});

test('never touches user data, staged daemons or anything outside the install and its shortcuts', () => {
  assert.doesNotMatch(CODE, /daemon-stages|dev\.werkschaft\.desktop\\|\$APPDATA|\$PROFILE|\$TEMP\\/i);
  const removals = LINES.filter(line => /^(RMDir|Delete)\b/.test(line));
  assert.ok(removals.length > 0);
  for (const line of removals) {
    // Scoped to $INSTDIR, a path derived from it ($WSPath, the sweep
    // candidate $R2 and its marker $R6), or a shortcut - never a glob.
    assert.match(line, /^(RMDir( \/r)?( \/REBOOTOK)?|Delete( \/REBOOTOK)?) "(\$INSTDIR|\$WSPath|\$WSStageDir|\$WSBackupDir|\$R2|\$R6|\$SMPROGRAMS\\\$\{PRODUCTNAME\}\.lnk|\$DESKTOP\\\$\{PRODUCTNAME\}\.lnk)"$/, line);
    assert.ok(!line.includes('*'), `no blind glob removal: ${line}`);
  }
  // Only a non-recursive RMDir of $INSTDIR itself (removed when empty),
  // and never a blind recursive removal of the root or the backup.
  assert.ok(!LINES.includes('RMDir /r "$INSTDIR"'));
  assert.ok(!LINES.includes('RMDir /r "$WSBackupDir"'));
  assert.equal((CODE.match(/!include "\$\{UNINSTALL_LIST\}"/g) || []).length, 1);
  assert.ok(LINES.indexOf('!include "${UNINSTALL_LIST}"') < LINES.indexOf('Section "Install"'));
  for (const line of LINES.filter(line => /Reg(Str|DWORD|Key|Value)\b/.test(line) && !line.startsWith('!'))) {
    assert.match(line, / HKCU "\$\{(UNINSTKEY|MANUPRODUCTKEY)\}"/, line);
  }
});

test('uninstall entry: overwrites the Tauri HKCU key with the Werkschaft values', () => {
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.includes('DeleteRegKey HKCU "${UNINSTKEY}"'));
  for (const [name, value] of [
    ['MainBinaryName', '"${MAINBINARYNAME}"'],
    ['DisplayName', '"${PRODUCTNAME}"'],
    ['DisplayVersion', '"${VERSION}"'],
    ['InstallLocation', '"$INSTDIR"'],
    ['UninstallString', '"$\\"$INSTDIR\\uninstall.exe$\\""'],
    ['Publisher', '"${MANUFACTURER}"'],
  ]) {
    assert.ok(install.includes(`WriteRegStr HKCU "\${UNINSTKEY}" "${name}" ${value}`), name);
  }
  assert.ok(install.includes('WriteRegDWORD HKCU "${UNINSTKEY}" "NoModify" 1'));
  assert.ok(install.includes('WriteRegDWORD HKCU "${UNINSTKEY}" "NoRepair" 1'));
  assert.match(SOURCE, /MANUFACTURER[^\n]*\n[^\n]*UNCERTAIN: pin from v0\.54\.0/);
});

test('shortcuts: Start Menu always, Desktop unless an update finds it removed, both with the AUMID', () => {
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.includes('!insertmacro CreateAppShortcut "$SMPROGRAMS\\${PRODUCTNAME}.lnk"'));
  assert.equal(install.filter(line => line === '!insertmacro CreateAppShortcut "$DESKTOP\\${PRODUCTNAME}.lnk"').length, 2);
  assert.ok(install.includes('${If} ${FileExists} "$DESKTOP\\${PRODUCTNAME}.lnk"'));
  const macro = section('!macro CreateAppShortcut', '!macroend');
  assert.ok(macro.includes('!insertmacro SetLnkAppUserModelId "${LINK}"'));
  assert.match(CODE, /!define WS_FMTID_AppUserModel "\{9F4C2855-9F79-4B39-A8D0-E1D42DE1D5F3\}"/);
  assert.match(CODE, /!define WS_PID_AppUserModel_ID 5/);
  assert.match(CODE, /!define WS_IID_IPropertyStore "\{886D8EEB-8CF2-4446-8D02-CDBA1DBDCF99\}"/);
  const aumid = section('!macro SetLnkAppUserModelId', '!macroend');
  assert.ok(aumid.some(line => line.includes('&w64 "${AUMID}"')));
  assert.ok(aumid.some(line => line.includes('&i2 31')), 'PROPVARIANT VT_LPWSTR');
  assert.ok(aumid.some(line => line.startsWith("System::Call '$3->7()")), 'IPropertyStore::Commit');
  assert.ok(aumid.some(line => line.startsWith("System::Call '$2->6(")), 'IPersistFile::Save');
});

test('build inputs: required defines and a single generated uninstall list', () => {
  for (const name of ['SOURCE_DIR', 'OUTFILE', 'VERSION', 'VERSION_NUMERIC', 'UNINSTALL_LIST']) {
    assert.ok(LINES.includes(`!insertmacro WS_REQUIRE ${name}`), name);
  }
  assert.ok(LINES.includes('VIProductVersion "${VERSION_NUMERIC}"'));
  assert.ok(LINES.includes('OutFile "${OUTFILE}"'));
  assert.equal((CODE.match(/!include "\$\{UNINSTALL_LIST\}"/g) || []).length, 1);
});
test('transaction lock: share-0 OPEN_ALWAYS, empty-only disposition, held across all mutation', () => {
  const acquire = section('!macro WS_LOCK_FUNCTIONS', '!macroend');
  assert.ok(acquire.some(line => line.includes('StrCpy $WSLockPath "$INSTDIR\\.werkschaft-install.lock"')));
  assert.ok(acquire.some(line => line.includes('kernel32::CreateFileW(w $WSLockPath, i -1073676288, i 0, p 0, i 3, i 128, p 0) p .r4')),
    'CreateFileW OPEN_ALWAYS (3) with share mode 0 also rejects a sweep-held lock');
  assert.ok(acquire.some(line => line.includes('kernel32::GetFileSizeEx(p $WSLockHandle, *l .r5)')), 'empty check before disposal');
  assert.ok(acquire.some(line => line.includes('kernel32::SetFileInformationByHandle(p $WSLockHandle, i 4, p r7, i 1)')), 'delete disposition by handle');
  assert.ok(acquire.includes('${While} $3 < 20'));
  assert.ok(acquire.includes('Sleep 250'));
  assert.ok(acquire.includes('IntOp $1 $0 & 1024'), 'reparse lock refused, never followed');
  assert.ok(acquire.includes('IntOp $2 $0 & 16'), 'directory lock refused');
  assert.ok(acquire.some(line => line.includes('kernel32::CloseHandle(p $WSLockHandle)')), 'release closes by handle');
  // Never truncated or unlinked by name, and no other lock open mode.
  assert.ok(!LINES.some(line => line.startsWith('Delete "$INSTDIR\\.werkschaft-install.lock"')));
  assert.ok(!LINES.some(line => line.includes('FileOpen') && line.includes('.werkschaft-install.lock')));
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.indexOf('Call WSAcquireLock') < install.indexOf('Call CloseRunningApp'));
  assert.ok(install.indexOf('Call WSAcquireLock') < install.indexOf('Call WSSweepCommittedBackups'));
  const success = install.slice(install.indexOf('ws_install_success:'));
  assert.ok(success.includes('Call WSReleaseLock'), 'released before .onInstSuccess relaunch');
  const uninstall = section('Section "Uninstall"', 'SectionEnd');
  assert.ok(uninstall.indexOf('Call un.WSAcquireLock') < uninstall.indexOf('Call un.CloseRunningApp'));
  assert.ok(uninstall.indexOf('Call un.WSReleaseLock') < uninstall.indexOf('RMDir "$INSTDIR"'), 'released before root RMDir');
});

test('backup reservation: .old-<pid>-<tick>-<counter> via exclusive CreateDirectoryW', () => {
  const reserve = section('Function WSReserveBackup', 'FunctionEnd');
  assert.ok(reserve.some(line => line.includes('kernel32::GetCurrentProcessId()')));
  assert.ok(reserve.some(line => line.includes('kernel32::GetTickCount()')));
  assert.ok(reserve.includes('StrCpy $WSBackupName ".old-$0-$1-$2"'));
  assert.ok(reserve.some(line => line.includes('kernel32::CreateDirectoryW(w $WSBackupDir, p 0)')));
  assert.ok(reserve.some(line => line.includes('kernel32::GetLastError()')));
  assert.ok(reserve.includes('${If} $4 != 183'), 'collision advances the counter, other errors stop');
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.indexOf('Call WSReserveBackup') < install.indexOf('CreateDirectory "$WSStageDir"'));
  assert.ok(install.includes('StrCpy $WSStageDir "$WSBackupDir\\.stage"'), 'staging lives inside the backup');
});

test('staging: owned JSON staged as resources/installer-owned.json, errors guarded, prior untouched on failure', () => {
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.includes('SetOutPath "$WSStageDir\\resources"'));
  assert.ok(install.includes('File "/oname=installer-owned.json" "${UNINSTALL_LIST}.json"'));
  assert.ok(install.filter(line => line === 'Goto ws_staged_fail').length >= 5);
  assert.ok(install.some(line => line.includes('Staged extraction or validation failed; the previous installation is untouched.')));
  assert.ok(install.some(line => line.includes('Incomplete staging retained at $WSBackupDir')));
  const validate = section('!macro WS_VALIDATE_STAGED', '!macroend');
  assert.ok(validate.includes('${If} "${SOURCE}" != "legacy"'), 'legacy entries ship nothing to stage');
  assert.ok(validate.some(line => line.includes('kernel32::GetFileAttributesW')));
  const installOne = section('!macro WS_INSTALL_ONE', '!macroend');
  assert.ok(installOne.includes('${If} "${SOURCE}" != "legacy"'));
});

test('rollback: separate passes, stacked install names moved back before restore, no blind backup deletion', () => {
  const installOne = section('!macro WS_INSTALL_ONE', '!macroend');
  assert.ok(installOne.includes('Push "${NAME}"'));
  assert.ok(installOne.some(line => line.includes('IntOp $WSInstalledCount $WSInstalledCount + 1')));
  const install = section('Section "Install"', 'SectionEnd');
  const rollback = install.slice(install.indexOf('ws_rollback:'));
  assert.ok(rollback.includes('Pop $WSRollbackName'));
  assert.ok(rollback.some(line => line.includes('Rename "$WSPath" "$WSStageDir\\$WSRollbackName"')));
  const cleanAt = rollback.indexOf('!insertmacro WS_OWNED_ENTRIES WS_CLEAN_CHILD');
  const restoreAt = rollback.indexOf('!insertmacro WS_OWNED_ENTRIES WS_RESTORE_ONE');
  assert.ok(cleanAt > 0 && restoreAt > cleanAt, 'partial new payload leaves the stage before old entries return');
  assert.ok(rollback.some(line => line.includes('recoverable backup is retained at $WSBackupDir')));
  assert.ok(!CODE.includes('RMDir /r "$WSBackupDir"'));
  const backupFail = install.slice(install.indexOf('ws_backup_fail:'), install.indexOf('ws_rollback:'));
  assert.ok(backupFail.includes('!insertmacro WS_OWNED_ENTRIES WS_RESTORE_ONE'));
  assert.ok(!backupFail.includes('WS_INSTALL_ONE'), 'backup-pass failure installs no new payload');
});

test('commit marker: exact basename flushed through a temporary, MoveFileExW write-through, stage absent', () => {
  const marker = section('Function WSWriteCommitMarker', 'FunctionEnd');
  assert.ok(marker.some(line => line.includes('StrCpy $WSMarkerTmp "$WSBackupDir\\.werkschaft-committed.tmp"')));
  assert.ok(marker.includes('FileWrite $R1 "$WSBackupName"'), 'exact ASCII basename, no newline');
  assert.ok(marker.some(line => line.includes('kernel32::FlushFileBuffers(p $2)')));
  assert.ok(marker.some(line => line.includes('kernel32::MoveFileExW(w $WSMarkerTmp, w $WSMarkerPath, i 8)')), 'WRITE_THROUGH publish');
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.indexOf('RMDir "$WSStageDir"') < install.indexOf('Call WSWriteCommitMarker'));
  assert.ok(install.indexOf('Call WSWriteCommitMarker') < install.indexOf('ws_staged_fail:'));
  assert.ok(install.lastIndexOf('Call WSSweepCommittedBackups') > install.indexOf('Call WSWriteCommitMarker'), 'post-commit sweep disposes it best-effort');
});

test('sweeps: committed-only, typed children, marker preserved on residual payload', () => {
  const sweep = section('!macro WS_SWEEP_FUNCTIONS', '!macroend');
  assert.ok(sweep.some(line => line.includes('FindFirst $R0 $R1 "$INSTDIR\\.old-*"')));
  assert.ok(sweep.includes('StrCpy $R4 $R1 5 0'));
  assert.ok(sweep.includes('${If} $R4 != ".old-"'));
  assert.ok(sweep.includes('${If} $R5 != 2'), 'exactly pid-tick-counter segments');
  assert.ok(sweep.some(line => line.includes('FileOpen $R7 "$R6" r')));
  assert.ok(sweep.includes('${If} $R8 != $R1'), 'marker content must equal the backup basename');
  assert.ok(sweep.includes('!insertmacro WS_OWNED_ENTRIES WS_CLEAN_CHILD'));
  const residualFind = sweep.findIndex(line => line.includes('FindFirst $R7 $R8'));
  const markerDelete = sweep.indexOf('Delete "$R6"');
  assert.ok(residualFind > 0 && markerDelete > residualFind, 'marker deleted only when nothing else remains');
  assert.ok(LINES.includes('!insertmacro WS_SWEEP_FUNCTIONS ""'));
  assert.ok(LINES.includes('!insertmacro WS_SWEEP_FUNCTIONS "un."'));
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.indexOf('Call WSSweepCommittedBackups') < install.indexOf('Call WSReserveBackup'), 'next-install sweep under the lock');
  const uninstall = section('Section "Uninstall"', 'SectionEnd');
  assert.ok(uninstall.indexOf('Call un.WSSweepCommittedBackups') < uninstall.indexOf('RMDir "$INSTDIR"'));
});

test('typed clean: reparse and mismatched children preserved, REBOOTOK only as a silent fallback', () => {
  const clean = section('!macro WS_CLEAN_CHILD', '!macroend');
  assert.ok(clean.some(line => line.includes('kernel32::GetFileAttributesW')));
  assert.ok(clean.includes('IntOp $R0 $WSAttrs & 1024'), 'reparse child never followed');
  for (const line of clean.filter(line => /^(RMDir|Delete)\b/.test(line))) {
    assert.ok(line.includes('"$WSPath"'), `typed path only: ${line}`);
  }
  const rmAt = clean.indexOf('RMDir /r "$WSPath"');
  assert.ok(clean.indexOf('Delete /REBOOTOK "$WSPath"') > rmAt);
  assert.ok(clean.indexOf('RMDir /r /REBOOTOK "$WSPath"') > rmAt);
  const backupOne = section('!macro WS_BACKUP_ONE', '!macroend');
  assert.ok(backupOne.some(line => line.includes('IntOp $R0 $WSAttrs & 1024')));
  assert.ok(backupOne.includes('Sleep 250'), 'bounded rename retry');
});

test('post-kill settle and dialog discipline: Sleep after close, no new MessageBox in updater modes', () => {
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.indexOf('Call CloseRunningApp') < install.indexOf('Sleep 1000'));
  assert.ok(install.indexOf('Sleep 1000') < install.indexOf('Call WSSweepCommittedBackups'));
  const uninstall = section('Section "Uninstall"', 'SectionEnd');
  assert.ok(uninstall.indexOf('Call un.CloseRunningApp') < uninstall.indexOf('Sleep 1000'));
  assert.equal(LINES.filter(line => line.startsWith('MessageBox')).length, 1, 'only the pre-existing running-app prompt');
});

test('uninstall: typed owned clean under the lock, release before the non-recursive root RMDir', () => {
  const uninstall = section('Section "Uninstall"', 'SectionEnd');
  assert.ok(uninstall.includes('StrCpy $WSCleanBase "$INSTDIR"'));
  assert.ok(uninstall.includes('!insertmacro WS_OWNED_ENTRIES WS_CLEAN_CHILD'));
  assert.ok(!uninstall.includes('RMDir /r "$INSTDIR\\daemon"'));
  assert.ok(!uninstall.includes('Delete "$INSTDIR\\uninstall.exe"'), 'uninstaller removed via its generated typed entry');
  assert.ok(uninstall.includes('RMDir "$INSTDIR"'));
  assert.ok(!uninstall.includes('RMDir /r "$INSTDIR"'));
});
