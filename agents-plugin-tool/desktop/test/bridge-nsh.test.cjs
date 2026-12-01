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

test('install: drops the Tauri daemon leftover, replaces resources, writes bundle-type nsis', () => {
  const install = section('Section "Install"', 'SectionEnd');
  const file = indexOf(install, /^File \/r "\$\{SOURCE_DIR\}\\\*"$/);
  assert.ok(file > 0);
  const daemon = indexOf(install, /^RMDir \/r "\$INSTDIR\\daemon"$/);
  assert.ok(daemon >= 0 && daemon < file);
  assert.ok(indexOf(install, /^RMDir \/r "\$INSTDIR\\resources"$/) < file);
  const open = indexOf(install, /^FileOpen \$0 "\$INSTDIR\\resources\\bundle-type" w$/);
  assert.ok(open > file);
  assert.equal(install[indexOf(install, /^FileWrite /)], 'FileWrite $0 "nsis"');
  assert.ok(indexOf(install, /^WriteUninstaller "\$INSTDIR\\uninstall\.exe"$/) > file);
});

test('never touches user data, staged daemons or anything outside the install and its shortcuts', () => {
  assert.doesNotMatch(CODE, /daemon-stages|dev\.werkschaft\.desktop\\|\$APPDATA|\$PROFILE|\$TEMP\\/i);
  const removals = LINES.filter(line => /^(RMDir|Delete|RMDir \/r)\b/.test(line));
  assert.ok(removals.length > 0);
  for (const line of removals) {
    assert.match(line, /^(RMDir( \/r)?|Delete) "(\$INSTDIR(\\[^"]+)?|\$SMPROGRAMS\\\$\{PRODUCTNAME\}\.lnk|\$DESKTOP\\\$\{PRODUCTNAME\}\.lnk)"$/, line);
  }
  // Only a non-recursive RMDir of $INSTDIR itself (removed when empty).
  assert.ok(!LINES.includes('RMDir /r "$INSTDIR"'));
  assert.ok(section('Section "Uninstall"', 'SectionEnd').includes('!include "${UNINSTALL_LIST}"'));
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
