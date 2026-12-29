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

test('SignPath export copies the compiler uninstaller and import embeds signed bytes with a local WriteUninstaller fallback', () => {
  const exported = section('!ifdef WS_EXPORT_UNINSTALLER', '!include "MUI2.nsh"').join('\n');
  assert.match(exported, /!uninstfinalize 'copy \/B "%1" "\$\{WS_EXPORT_UNINSTALLER\}"' = 0/);
  assert.match(exported, /!ifdef WS_SIGNED_UNINSTALLER\n!error/);
  assert.equal((exported.match(/!if \$\{NSIS_PACKEDVERSION\} < 0x03008000/g) || []).length, 2);
  // Find the install-time branch, rather than the earlier version guard.
  const at = LINES.findIndex(line => line.startsWith('File "/oname=$WSStageDir\\uninstall.exe"'));
  assert.ok(at > 0);
  assert.deepEqual(LINES.slice(at - 1, at + 4), [
    '!ifdef WS_SIGNED_UNINSTALLER',
    'File "/oname=$WSStageDir\\uninstall.exe" "${WS_SIGNED_UNINSTALLER}"',
    '!else', 'WriteUninstaller "$WSStageDir\\uninstall.exe"', '!endif',
  ]);
  assert.match(CODE, /!ifndef WS_SIGNED_UNINSTALLER\nFunction un\.onInit/);
  assert.match(CODE, /!ifndef WS_EXPORT_UNINSTALLER\nClearErrors\nFile \/r "\$\{SOURCE_DIR\}\\\*"/);
});

test('installer display metadata keeps the established registry manufacturer and publisher', () => {
  assert.ok(LINES.includes('VIAddVersionKey "CompanyName" "Werkschaft"'));
  assert.ok(LINES.includes('VIAddVersionKey "InternalName" "Werkschaft-setup"'));
  assert.ok(LINES.includes('VIAddVersionKey "OriginalFilename" "Werkschaft-win32-x64-setup.exe"'));
  assert.ok(LINES.includes('!define MANUFACTURER "werkschaft"'));
  assert.ok(LINES.includes('!define MANUPRODUCTKEY "Software\\${MANUFACTURER}\\${PRODUCTNAME}"'));
  assert.ok(LINES.includes('WriteRegStr HKCU "${UNINSTKEY}" "Publisher" "${MANUFACTURER}"'));
});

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
  assert.deepEqual(head, ['/P', '/UPDATE', '/R', '/LANGUAGE=1033']);
  assert.match(nsisParameters([]), / \/ARGS$/);
  assert.deepEqual(nsisParameters([], 'ko-KR').split(' ').slice(0, 5), ['/P', '/UPDATE', '/R', '/LANGUAGE=1042', '/ARGS']);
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

test('running app: guarded MAINBINARYNAME, CSV check, force-close by image name only, never as a tree', () => {
  const guardAt = LINES.indexOf('!ifndef MAINBINARYNAME');
  assert.ok(guardAt >= 0 && LINES[guardAt + 1] === '!define MAINBINARYNAME "werkschaft-desktop.exe"' && LINES[guardAt + 2] === '!endif',
    'production binary name is the guarded default, overridable only at compile time');
  const macro = section('!macro APP_PROCESS_FUNCTIONS UN', '!macroend');
  const checks = macro.filter(line => line.includes('tasklist.exe'));
  assert.equal(checks.length, 2, 'one known-absent reference check and one main check');
  assert.ok(checks[0].includes('__ws_no_such_image_7c41d9e2__.exe'), 'reference check uses a known-absent image');
  for (const line of checks) {
    assert.ok(line.startsWith('nsExec::ExecToStack /OEM /TIMEOUT=5000 '), 'bounded OEM check command: ' + line);
    assert.ok(line.includes('"$SYSDIR\\cmd.exe" /D /S /C ""$SYSDIR\\tasklist.exe"'), 'single cmd wrapper, no direct exec: ' + line);
    assert.ok(line.includes('/FO CSV /NH /FI "IMAGENAME eq '), 'CSV check (untruncated long image names): ' + line);
    assert.ok(!line.includes('|') && !line.includes('find.exe') && !line.includes('&&'), 'no shell pipeline: ' + line);
    assert.doesNotMatch(line, /[\u0000-\u001F\u007F]/, 'printable command only, no control chars: ' + line);
  }
  assert.ok(checks[1].includes('${MAINBINARYNAME}"'), 'main check filters on the app image');
  const kills = LINES.filter(line => /taskkill/i.test(line));
  assert.deepEqual(kills, ['nsExec::ExecToStack /OEM /TIMEOUT=10000 \'"$SYSDIR\\cmd.exe" /D /S /C ""$SYSDIR\\taskkill.exe" /F /IM ${MAINBINARYNAME}"\'' ]);
  assert.doesNotMatch(CODE, /taskkill[^\n]*\/T\b/i);
  assert.ok(!CODE.includes('INFO: No tasks') && !CODE.includes('No tasks are running'), 'no English no-match wording is assumed');
  // The daemon image name may appear only as the vetted helper
  // payload paths (staged on install, installed on uninstall) and
  // the typed installed path of the read-only share-lock probe;
  // there is never a taskkill/tasklist/wildcard process command for it.
  assert.doesNotMatch(CODE, /KillProcess|nsProcess/i);
  const daemonPathLines = LINES.filter(line => line.includes('ws-mcp'));
  assert.deepEqual(daemonPathLines, [
    'StrCpy $WSDaemonLockPath "$INSTDIR\\resources\\daemon\\ws-mcp.exe"',
    'StrCpy $WSRecoverBinary "$WSStageDir\\resources\\daemon\\ws-mcp.exe"',
    'StrCpy $WSRecoverBinary "$INSTDIR\\resources\\daemon\\ws-mcp.exe"',
  ], 'ws-mcp appears only as the lock-probe typed path and the staged/install helper payload paths');
  assert.ok(!LINES.some(line => /taskkill|tasklist/i.test(line) && line.includes('ws-mcp')),
    'no direct process command ever targets the daemon image');
  assert.ok(LINES.includes('Sleep 500'));
  const install = section('Section "Install"', 'SectionEnd');
  const uninstall = section('Section "Uninstall"', 'SectionEnd');
  assert.ok(indexOf(install, /^Call CloseRunningApp$/) < indexOf(install, /^File \/r /));
  assert.ok(uninstall.includes('Call un.CloseRunningApp'));
});

test('process command sites: exactly four stubbable lines carry the process literals', () => {
  // The native fixture harness stubs a variant by replacing these
  // four single command lines (pushing one fake combined output string
  // plus an exit token in their place; the recovery helper line is
  // stubbed in every variant, real-kill included, so test-mode builds
  // never execute a helper on the host); every other executable line -
  // diagnostic vars, dialog texts, log writes - must stay free of the
  // process literals so the stubbed variants pass the isolation guard
  // unchanged.
  const sites = LINES.filter(line => /nsExec::|taskkill|tasklist/.test(line));
  assert.equal(sites.length, 4);
  for (const line of sites) {
    assert.ok(line.startsWith('nsExec::ExecToStack /OEM /TIMEOUT='), line);
    assert.equal(line.split('cmd.exe').length - 1, 1, 'exactly one cmd wrapper: ' + line);
    assert.ok(!line.includes('|') && !line.includes('find.exe') && !line.includes('&&'), 'no shell pipeline: ' + line);
    assert.doesNotMatch(line, /[\u0000-\u001F\u007F]/, 'printable command only, no control chars: ' + line);
  }
  assert.deepEqual(sites, [
    'nsExec::ExecToStack /OEM /TIMEOUT=5000 \'"$SYSDIR\\cmd.exe" /D /S /C ""$SYSDIR\\tasklist.exe" /FO CSV /NH /FI "IMAGENAME eq __ws_no_such_image_7c41d9e2__.exe""\'',
    'nsExec::ExecToStack /OEM /TIMEOUT=5000 \'"$SYSDIR\\cmd.exe" /D /S /C ""$SYSDIR\\tasklist.exe" /FO CSV /NH /FI "IMAGENAME eq ${MAINBINARYNAME}""\'',
    'nsExec::ExecToStack /OEM /TIMEOUT=10000 \'"$SYSDIR\\cmd.exe" /D /S /C ""$SYSDIR\\taskkill.exe" /F /IM ${MAINBINARYNAME}"\'',
    'nsExec::ExecToStack /OEM /TIMEOUT=90000 \'"$SYSDIR\\cmd.exe" /D /S /C ""$WSRecoverBinary" daemon-recover --action=$WSRecoverAction"\''
  ], 'the four process commands verbatim, /OEM plus one cmd wrapper each');
  assert.ok(sites[0].includes('tasklist.exe') && sites[0].includes('__ws_no_such_image_7c41d9e2__.exe'), 'reference site first');
  assert.ok(sites[1].includes('tasklist.exe') && sites[1].includes('${MAINBINARYNAME}'), 'main check site second');
  assert.ok(sites[2].includes('taskkill.exe') && sites[2].includes('/F /IM ${MAINBINARYNAME}'), 'force-close site third, no tree flag');
  assert.ok(sites[3].includes('daemon-recover --action=$WSRecoverAction') && !sites[3].includes('taskkill') && !sites[3].includes('/IM '),
    'recovery site fourth: the vetted helper with one explicit action, never a wildcard kill');
  for (const line of sites) {
    assert.equal(LINES[LINES.indexOf(line) + 1], 'Call ${UN}WSReadExecFrame',
      'the shared frame reader runs immediately after every process command: ' + line);
  }
});

test('WSReadExecFrame: plugin errors preserved first, sentinel positions guarded, extra fields drained, stack balanced', () => {
  const frame = section('Function ${UN}WSReadExecFrame', 'FunctionEnd');
  const errCaptureAt = frame.indexOf('${If} ${Errors}');
  const firstClearAt = frame.indexOf('ClearErrors');
  assert.ok(errCaptureAt >= 0 && errCaptureAt < firstClearAt, 'plugin error flag is preserved before errors are cleared');
  assert.ok(frame.slice(errCaptureAt, firstClearAt).includes('StrCpy $WSFrameErr 1'));
  const pops = frame.map((line, i) => line === 'Pop $3' ? i : -1).filter(i => i >= 0);
  assert.equal(pops.length, 4, 'exit, output, sentinel and drain pops only');
  for (const at of pops) assert.equal(frame[at + 1], '${If} ${Errors}', 'every pop is underflow-checked before its value is trusted');
  assert.equal(frame.filter(line => line === '${If} $3 == "__WS_SENTINEL__"').length, 2,
    'the sentinel in place of the exit token or of the output is rejected');
  const extraAt = frame.indexOf('${If} $3 != "__WS_SENTINEL__"');
  assert.ok(extraAt > pops[2], 'a non-sentinel third field is an extra field, not the sentinel');
  assert.ok(frame.slice(extraAt).some(line => line.startsWith('StrCmp $3 "__WS_SENTINEL__"')), 'extra fields drain to the sentinel');
  const okAt = frame.indexOf('StrCpy $WSFrameOk 1');
  assert.ok(okAt > extraAt, 'frame acceptance is decided only after the sentinel is found in place');
  assert.deepEqual(frame.slice(okAt - 2, okAt), ['${If} $WSFrameErr = 0', '${AndIf} $WSFrameExit != ""'],
    'acceptance requires no plugin error and a real exit token');
  assert.deepEqual(frame.filter(line => /^(Push|Pop|Exch)\b/.test(line)), Array(4).fill('Pop $3'),
    'Call leaves the exit token on top, with no return address on the data stack');
  const macro = section('!macro APP_PROCESS_FUNCTIONS UN', '!macroend');
  for (const stale of ['Pop $WSChkExit', 'Pop $WSChkLine', 'Pop $WSKillExit', 'Pop $R7']) {
    assert.ok(!macro.some(line => line.startsWith(stale)), 'callers never pop frame fields directly: ' + stale);
  }
});

test('AppRunning fail-closed: $R9=0 only on a validated frame, exit 0, and exact reference equality', () => {
  const fn = section('Function ${UN}AppRunning', 'FunctionEnd');
  const refAt = fn.findIndex(line => line.includes('tasklist.exe') && line.includes('__ws_no_such_image'));
  const mainAt = fn.findIndex(line => line.includes('tasklist.exe') && line.includes('${MAINBINARYNAME}'));
  assert.ok(refAt >= 0 && mainAt > refAt, 'reference is learned before the main check');
  for (const at of [refAt, mainAt]) {
    assert.equal(fn[at + 1], 'Call ${UN}WSReadExecFrame', 'the frame reader consumes the command frame immediately');
    assert.equal(fn[at - 1], 'ClearErrors', 'errors cleared before the bounded command');
    assert.equal(fn[at - 2], 'Push "__WS_SENTINEL__"', 'sentinel pushed before the bounded command');
  }
  assert.equal(fn.filter(line => line === 'Push "__WS_SENTINEL__"').length, 2, 'both checks push a sentinel for the reader');
  assert.ok(!fn.some(line => line.startsWith('Pop $WS')), 'AppRunning never pops frame fields itself');
  const mainPushAt = fn.indexOf('Push "__WS_SENTINEL__"', refAt + 1);
  const refSetAt = fn.indexOf('StrCpy $WSChkRef $0');
  assert.ok(refSetAt > refAt && refSetAt < mainPushAt && fn[refSetAt + 1] === 'StrCpy $WSChkRefOk 1',
    'the reference is cached only inside the reference check');
  const refGateAt = fn.indexOf('${If} $WSFrameOk = 1', refAt);
  assert.ok(refGateAt >= 0 && refGateAt < refSetAt && fn[refGateAt + 1] === '${AndIf} $WSFrameExit == "0"',
    'reference learned only from a validated exit-0 frame');
  const refGates = fn.slice(refGateAt, refSetAt);
  assert.ok(refGates.includes('${If} $0 != ""'), 'empty post-trim output is never a reference');
  assert.ok(refGates.some(line => line.startsWith('StrCmp $5')), 'CSV-shaped output is never a reference');
  assert.ok(refGates.includes('${AndIf} $4 = 0'), 'the CSV flag blocks caching the reference');
  assert.ok(refGates.includes('${AndIf} $2 = 0'), 'multiline output is never a reference');
  assert.ok(refGates.includes('${AndIf} $3 = 1'), 'whitespace-only output is never a reference');
  assert.equal(fn.filter(line => line.startsWith('${While} $0 != ""')).length, 4,
    'leading and trailing CRLF are trimmed for both reference and main output');
  assert.ok(!fn.some(line => line.includes('INFO:') || line.includes('No tasks are running')), 'localized wording is never matched literally');
  assert.equal(fn.filter(line => line === 'StrCpy $R9 2').length, 1, 'unknown is the single default verdict');
  assert.equal(fn[1], 'StrCpy $R9 2', 'unknown is set before any check can prove running or absence');
  assert.equal(fn.filter(line => line === 'StrCpy $R9 0').length, 1, 'exactly one absence assignment');
  assert.equal(fn.filter(line => line === 'StrCpy $R9 1').length, 1, 'exactly one running assignment');
  const absentAt = fn.indexOf('StrCpy $R9 0');
  assert.deepEqual(fn.slice(absentAt - 2, absentAt), ['${If} $WSChkRefOk == "1"', 'StrCmpS $0 $WSChkRef 0 ws_chk_done'],
    'absence needs a valid cached reference and exact, case-sensitive equality with it');
  const runningAt = fn.indexOf('StrCpy $R9 1');
  assert.ok(fn.slice(mainAt, runningAt).some(line => line.startsWith('StrCmp $2') && line.includes('${MAINBINARYNAME}')),
    'a real quoted CSV image prefix is sufficient for running');
  const gateAt = fn.indexOf('${If} $WSFrameOk = 1', mainAt);
  assert.ok(gateAt > mainAt && gateAt < absentAt && gateAt < runningAt && fn[gateAt + 1] === '${AndIf} $WSFrameExit == "0"',
    'both verdicts sit behind the validated-frame and exit-0 gates');
});

test('CloseRunningApp: grace, one shared retry prompt, one extra batch, bounded capture, diagnostic log', () => {
  const fn = section('Function ${UN}CloseRunningApp', 'FunctionEnd');
  assert.ok(fn.includes('Sleep 500'), 'grace wait unchanged');
  assert.deepEqual(fn.filter(line => line.startsWith('MessageBox')), [
    'MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$WSFailMsg" /SD IDCANCEL IDRETRY ws_close_retry IDCANCEL ws_close_cancel',
  ], 'one shared retry prompt for consent and retry, defaulting to Cancel');
  const promptAt = fn.findIndex(line => line.startsWith('MessageBox'));
  const consentAt = fn.findIndex(line => line.includes('StrCpy $WSFailMsg $(WSLangRunning1)'));
  assert.ok(consentAt >= 0 && consentAt < promptAt, 'consent text is set before the first force close');
  const silentGateAt = fn.indexOf('${If} ${Silent}');
  assert.ok(silentGateAt >= 0 && fn[silentGateAt + 1] === '${OrIf} $PassiveMode = 1' && fn[silentGateAt + 2] === 'Goto ws_close_kill' && silentGateAt < consentAt,
    'silent/passive modes skip the prompt entirely');
  const cancelAt = fn.indexOf('ws_close_cancel:');
  assert.equal(fn[cancelAt + 1], 'Abort $(WSLangRunningAbort)', 'Cancel preserves the still-running abort');
  assert.equal(fn.filter(line => line === 'StrCpy $WSCloseBatch 1').length, 1, 'the retry flag is set exactly once: one extra batch maximum');
  assert.equal(fn.filter(line => line === 'Goto ws_close_prompt').length, 2, 'consent and retry share the single prompt instruction');
  assert.equal(fn.filter(line => line === 'ws_close_kill:').length, 1, 'both prompts enter the same kill batch');
  assert.deepEqual(fn.filter(line => line === '${LoopUntil} $R6 >= 20'), ['${LoopUntil} $R6 >= 20'], 'kill loop bounded at 20, not 5');
  assert.ok(!fn.some(line => line.includes('LoopUntil') && line.includes('>= 5')));
  const loopEndAt = fn.indexOf('${LoopUntil} $R6 >= 20');
  const retryTextAt = fn.findIndex(line => line.includes('StrCpy $WSFailMsg $(WSLangRunningRetry)'));
  assert.ok(retryTextAt > loopEndAt, 'retry text is offered only after a failed batch');
  const retryGateAt = fn.indexOf('${IfNot} ${Silent}', loopEndAt);
  assert.ok(retryGateAt > loopEndAt && retryGateAt < retryTextAt && fn[retryGateAt + 1] === '${AndIf} $PassiveMode <> 1',
    'retry prompt re-checks silent/passive mode');
  assert.ok(fn.indexOf('StrCpy $WSCloseBatch 1') > loopEndAt && fn.indexOf('StrCpy $WSCloseBatch 1') < retryTextAt);
  const killAt = fn.findIndex(line => line.includes('taskkill.exe'));
  assert.ok(killAt >= 0 && fn[killAt - 1] === 'ClearErrors' && fn[killAt - 2] === 'Push "__WS_SENTINEL__"', 'force close runs inside the sentinel frame');
  assert.equal(fn[killAt + 1], 'Call ${UN}WSReadExecFrame', 'the frame reader consumes the force-close frame immediately');
  const sleepAt = fn.indexOf('Sleep 1000', killAt);
  assert.ok(sleepAt > killAt && fn[sleepAt + 1] === 'Call ${UN}AppRunning', 'diagnostics saved before AppRunning runs');
  const closedGotos = fn.map((line, i) => line === 'Goto closed' ? i : -1).filter(i => i >= 0);
  assert.equal(closedGotos.length, 2, 'closed is reachable only from the two AppRunning checks');
  for (const at of closedGotos) assert.equal(fn[at - 1], '${If} $R9 = 0', 'closed is never taken except on confirmed absence');
  const logCalls = fn.map((line, i) => line === 'Call ${UN}WSWriteCloseLog' ? i : -1).filter(i => i >= 0);
  assert.equal(logCalls.length, 2, 'failure is logged before the retry offer and again on final failure');
  assert.ok(logCalls[0] > loopEndAt && logCalls[0] < retryTextAt && promptAt < logCalls[0],
    'a failed batch is logged before the retry prompt, so Cancel there still leaves diagnostics; the initial consent prompt writes none');
  assert.ok(logCalls[0] > retryGateAt && fn.indexOf('StrCpy $WSCloseBatch 1') > logCalls[0], 'the retry flag is set only after that diagnostic');
  assert.ok(logCalls[1] > logCalls[0] && logCalls[1] > loopEndAt, 'final failure logs again with cumulative state');
  assert.ok(fn.includes('IntOp $WSCloseAttempts $WSCloseAttempts + 1'), 'every failed kill attempt is counted');
  assert.equal(fn.filter(line => line === 'StrCpy $WSCloseAttempts 0').length, 1, 'cumulative attempts are initialised once and never reset per batch');
  const logFn = section('Function ${UN}WSWriteCloseLog', 'FunctionEnd');
  const diagAt = logFn.findIndex(line => line.startsWith('FileOpen $R0 "$TEMP'));
  assert.ok(diagAt >= 0, 'the diagnostic log opens the TEMP log file (its exact path is pinned by the blanket TEMP test)');
  assert.ok(logFn.includes('StrCpy $R2 $WSKillOut 1024') && logFn.includes('StrCpy $R2 $WSChkOut 1024'), 'diagnostic outputs truncated to 1024');
  for (const field of ['image=', 'mode=', 'grace=', 'kill_attempts=', 'retry_used=', 'kill_exit=', 'kill_output=', 'chk_exit=', 'chk_output=']) {
    assert.ok(logFn.some(line => line.startsWith('FileWrite $R0 "' + field)), 'diagnostic field ' + field);
  }
  assert.ok(logFn.some(line => line.startsWith('FileWrite $R0 "kill_attempts=$WSCloseAttempts')), 'the log reports cumulative kill attempts');
  assert.ok(logFn.indexOf('FileClose $R0') > diagAt);
  const detailAt = fn.indexOf('DetailPrint "$WSFailMsg"');
  assert.ok(detailAt > logCalls[1] && fn[detailAt + 1] === 'SetErrorLevel 2' && fn[detailAt + 2] === 'Quit', 'passive failure pin preserved after the diagnostic');
  assert.ok(fn.indexOf('Abort "$WSFailMsg"') > detailAt, 'interactive/silent failure still aborts with the failure text');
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
  assert.ok(install.includes('Call WSWriteStagedBundleType'));
  const bundle = section('Function WSWriteStagedBundleType', 'FunctionEnd');
  assert.ok(bundle.some(line => line.includes('FileOpen $R0 "$WSStageDir\\resources\\bundle-type" w')));
  assert.ok(bundle.includes('FileWrite $R0 "nsis"'));
  assert.ok(bundle.some(line => line.includes('StrCpy $WSEqB "nsis"')), 'exact read-back of the staged bundle-type');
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
  assert.doesNotMatch(CODE, /daemon-stages|dev\.werkschaft\.desktop\\|\$APPDATA|\$PROFILE/i);
  // The sole TEMP exception is the overwrite-mode close-failure diagnostic.
  assert.deepEqual(LINES.filter(line => line.includes('$TEMP')),
    ['FileOpen $R0 "$TEMP\\werkschaft-install-close.log" w']);
  const removals = LINES.filter(line => /^(RMDir|Delete)\b/.test(line));
  assert.ok(removals.length > 0);
  for (const line of removals) {
    // Scoped to $INSTDIR, a path derived from it ($WSPath, the sweep
    // candidate $R2 and its marker $R6), or a shortcut - never a glob.
    assert.match(line, /^(RMDir( \/r)?( \/REBOOTOK)?|Delete( \/REBOOTOK)?) "(\$INSTDIR|\$WSPath|\$WSStageDir|\$WSBackupDir|\$WSDeletePath|\$WSCheckPath|\$R2|\$R6|\$SMPROGRAMS\\\$\{PRODUCTNAME\}\.lnk|\$DESKTOP\\\$\{PRODUCTNAME\}\.lnk)"$/, line);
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
  for (const name of ['SOURCE_DIR', 'OUTFILE', 'VERSION', 'VERSION_NUMERIC', 'UNINSTALL_LIST', 'LEGAL_COPYRIGHT']) {
    assert.ok(LINES.includes(`!insertmacro WS_REQUIRE ${name}`), name);
  }
  assert.ok(LINES.includes('VIProductVersion "${VERSION_NUMERIC}"'));
  assert.ok(LINES.includes('VIAddVersionKey "LegalCopyright" "${LEGAL_COPYRIGHT}"'));
  assert.ok(LINES.includes('OutFile "${OUTFILE}"'));
  assert.equal((CODE.match(/!include "\$\{UNINSTALL_LIST\}"/g) || []).length, 1);
});
test('transaction lock: share-0 OPEN_ALWAYS, empty-only disposition, held across all mutation', () => {
  const acquire = section('!macro WS_LOCK_FUNCTIONS', '!macroend');
  assert.ok(acquire.some(line => line.includes('StrCpy $WSLockPath "$INSTDIR\\.werkschaft-install.lock"')));
  assert.ok(acquire.some(line => line.includes('kernel32::CreateFileW(w "$WSLockPath", i -1073676288, i 0, p 0, i 4, i 2097280, p 0) p .r4')),
    'CreateFileW OPEN_ALWAYS (4, not OPEN_EXISTING 3) with DELETE access, share mode 0 and FILE_FLAG_OPEN_REPARSE_POINT|FILE_ATTRIBUTE_NORMAL (0x00200080), with no FILE_FLAG_BACKUP_SEMANTICS, also rejects a sweep-held lock');
  assert.ok(!acquire.some(line => line.includes('CreateFileW') && line.includes('i 3, i 128, p 0')), 'no OPEN_EXISTING lock open');
  assert.ok(acquire.some(line => line.includes('kernel32::GetFileSizeEx(p $WSLockHandle, *l .r5)')), 'empty check before disposal');
  assert.ok(acquire.filter(line => line === '${If} $6 != 0').length >= 2,
    'GetFileSizeEx success is nonzero, and the delete-disposition result is validated before the lock is taken');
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
  assert.ok(reserve.includes('StrCpy $WSBackupName ".old-$WSPidFmt-$WSTickFmt-$2"'));
  assert.ok(reserve.some(line => line.includes('IntFmt $WSPidFmt "%u" $0')));
  assert.ok(reserve.some(line => line.includes('IntFmt $WSTickFmt "%u" $1')));
  assert.ok(!CODE.includes('4294967296'), 'no signed-wrap correction for pid/tick');
  assert.ok(reserve.some(line => line.includes('kernel32::CreateDirectoryW(w "$WSBackupDir", p 0) i .r3 ?e')));
  assert.ok(reserve.includes('Pop $4'), 'immediate ?e error popped, no separate GetLastError');
  assert.ok(!CODE.includes('GetLastError'));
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
  assert.ok(install.some(line => line.includes('StrCpy $WSFailMsg $(WSLangStagedFail)')));
  assert.ok(LINES.some(line => line.includes('LangString WSLangStagedFail ${LANG_ENGLISH} "Preparing the new version failed. Your previous version was not changed.')));
  const validate = section('!macro WS_VALIDATE_STAGED', '!macroend');
  assert.ok(validate.includes('${If} "${SOURCE}" != "legacy"'), 'legacy entries ship nothing to stage');
  assert.ok(validate.includes('Call WSCheckTyped'), 'typed check via the shared helper');
  const helpers = section('!macro WS_COMMON_HELPERS', '!macroend');
  assert.ok(helpers.some(line => line.includes('kernel32::GetFileAttributesW(w "$WSCheckPath")')));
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
  assert.ok(rollback.includes('Call WSRenameRetry'));
  assert.ok(rollback.some(line => line.includes('StrCpy $WSRenameDst "$WSStageDir\\$WSRollbackName"')));
  const helpers = section('!macro WS_COMMON_HELPERS', '!macroend');
  assert.equal(helpers.filter(line => line.startsWith('Rename ')).length, 0, 'no bare NSIS Rename remains in the shared helpers');
  assert.equal(helpers.filter(line => line.includes('kernel32::MoveFileW')).length, 1, 'single shared MoveFileW rename loop');
  assert.ok(helpers.includes('System::Call \'kernel32::MoveFileW(w "$WSRenameSrc", w "$WSRenameDst") i .r0 ?e\''));
  assert.ok(!helpers.some(line => line.includes('MOVEFILE_REPLACE_EXISTING') || /MoveFileExW/.test(line) && line.includes('$WSRename')),
    'the shared rename never gains replace-existing semantics');
  const cleanAt = rollback.indexOf('!insertmacro WS_OWNED_ENTRIES WS_CLEAN_CHILD');
  const restoreAt = rollback.indexOf('!insertmacro WS_OWNED_ENTRIES WS_RESTORE_ONE');
  assert.ok(cleanAt > 0 && restoreAt > cleanAt, 'partial new payload leaves the stage before old entries return');
  assert.ok(rollback.some(line => line.includes('StrCpy $WSFailMsg $(WSLangRollbackIncomplete)')), 'incomplete rollback selects the localized retention copy');
  assert.ok(LINES.some(line => line.includes('LangString WSLangRollbackIncomplete ${LANG_ENGLISH} "Installing the new version failed, and the previous version could not be fully restored. The backup copy was kept at $WSBackupDir"')));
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
  assert.ok(marker.some(line => line.includes('kernel32::MoveFileExW(w "$WSMarkerTmp", w "$WSMarkerPath", i 8)')), 'WRITE_THROUGH publish');
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.indexOf('RMDir "$WSStageDir"') < install.indexOf('Call WSWriteCommitMarker'));
  assert.ok(install.indexOf('Call WSWriteCommitMarker') < install.indexOf('ws_staged_fail:'));
  assert.ok(install.lastIndexOf('Call WSSweepCommittedBackups') > install.indexOf('Call WSWriteCommitMarker'), 'post-commit sweep disposes it best-effort');
});

test('sweeps: committed-only, typed children, marker preserved on residual payload', () => {
  const sweep = section('!macro WS_SWEEP_FUNCTIONS', '!macroend');
  assert.ok(sweep.some(line => line.includes('FindFirst $R0 $R1 "$INSTDIR\\.old-*"')));
  assert.ok(sweep.includes('StrCpy $R4 $R1 5 0'));
  assert.ok(sweep.some(line => line.includes('StrCpy $WSEqB ".old-"')));
  assert.ok(sweep.filter(line => line.includes('Call ${UN}WSExactEqual')).length >= 2,
    'prefix and marker both checked case-sensitively via WSExactEqual (native StrCmpS; plain StrCmp is case-insensitive)');
  assert.ok(sweep.includes('${If} $R5 != 2'), 'exactly pid-tick-counter segments');
  assert.ok(sweep.some(line => line.includes('FileOpen $R7 "$R6" r')));
  assert.ok(sweep.some(line => line.includes('StrCpy $WSEqB $R1')), 'marker content must equal the backup basename exactly');
  for (const kind of ['dir', 'any', 'file']) {
    const kindAt = sweep.indexOf(`StrCpy $WSCheckKind "${kind}"`);
    assert.ok(kindAt > 1 && sweep.slice(kindAt - 2, kindAt).includes('${If} $R9 = 1'),
      `${kind} typed check is guarded by grammar validity`);
  }
  assert.ok(!sweep.some(line => line.includes(' i .r8')), 'no .r8 attribute return inspected as $R8 (distinct registers)');
  assert.ok(!sweep.some(line => line.includes('System::Call')), 'sweep uses the typed helper, never an inline attribute read');
  assert.ok(sweep.includes('!insertmacro WS_OWNED_ENTRIES ${ACTION}'));
  assert.ok(sweep.includes('StrCpy $WSCleanRebootOk 1'), 'unique backup paths may register reboot deletion');
  const residualFind = sweep.findIndex(line => line.includes('FindFirst $R7 $R8'));
  const markerDelete = sweep.indexOf('Delete "$R6"');
  assert.ok(residualFind > 0 && markerDelete > residualFind, 'marker deleted only when nothing else remains');
  assert.ok(LINES.includes('!insertmacro WS_SWEEP_FUNCTIONS "" WS_CLEAN_CHILD'));
  assert.ok(LINES.includes('!insertmacro WS_SWEEP_FUNCTIONS "un." WS_CLEAN_CHILD_UN'));
  const install = section('Section "Install"', 'SectionEnd');
  assert.ok(install.indexOf('Call WSSweepCommittedBackups') < install.indexOf('Call WSReserveBackup'), 'next-install sweep under the lock');
  const uninstall = section('Section "Uninstall"', 'SectionEnd');
  assert.ok(uninstall.indexOf('Call un.WSSweepCommittedBackups') < uninstall.indexOf('RMDir "$INSTDIR"'));
});

test('typed clean: reparse and mismatched children preserved, REBOOTOK only for unique committed-backup paths', () => {
  const clean = section('!macro WS_CLEAN_CHILD_CORE', '!macroend');
  assert.ok(clean.includes('Call ${PFX}WSCheckTyped'));
  assert.ok(clean.includes('Call ${PFX}WSDeleteRetry'));
  for (const line of clean.filter(line => /^(RMDir|Delete)\b/.test(line))) {
    assert.ok(line.includes('"$WSCheckPath"'), `typed path only: ${line}`);
  }
  const rmAt = clean.indexOf('RMDir /r "$WSCheckPath"');
  assert.ok(clean.indexOf('Delete /REBOOTOK "$WSCheckPath"') > rmAt);
  assert.ok(clean.indexOf('RMDir /r /REBOOTOK "$WSCheckPath"') > rmAt);
  assert.ok(clean.includes('${If} $WSCleanRebootOk = 1'), 'reboot registration gated to unique backup paths, never live names');
  assert.ok(clean.some(line => line.includes('DetailPrint $(WSLangRetainedCheckPath)')));
  const helpers = section('!macro WS_COMMON_HELPERS', '!macroend');
  assert.ok(helpers.includes('IntOp $1 $0 & 1024'), 'reparse child never followed');
  assert.ok(helpers.includes('Sleep 250'), 'bounded rename retry');
  const backupOne = section('!macro WS_BACKUP_ONE', '!macroend');
  assert.ok(backupOne.includes('Call WSRenameRetry'));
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
  assert.ok(uninstall.includes('!insertmacro WS_OWNED_ENTRIES WS_CLEAN_CHILD_UN'));
  assert.ok(uninstall.includes('StrCpy $WSCleanRebootOk 0'), 'live $INSTDIR names never get /REBOOTOK');
  assert.ok(!uninstall.includes('RMDir /r "$INSTDIR\\daemon"'));
  assert.ok(!uninstall.includes('Delete "$INSTDIR\\uninstall.exe"'), 'uninstaller removed via its generated typed entry');
  assert.ok(uninstall.includes('RMDir "$INSTDIR"'));
  assert.ok(!uninstall.includes('RMDir /r "$INSTDIR"'));
});

test('grammar: no ${While} is immediately followed by ${AndIf} (invalid LogicLib), loops use nested ${Break}', () => {
  for (let i = 0; i + 1 < LINES.length; i += 1) {
    assert.ok(!(LINES[i].startsWith('${While}') && LINES[i + 1].startsWith('${AndIf}')),
      `While+AndIf adjacency at ${LINES[i]} / ${LINES[i + 1]}`);
  }
  for (const macro of ['WS_BACKUP_ONE', 'WS_VALIDATE_STAGED', 'WS_INSTALL_ONE', 'WS_RESTORE_ONE', 'WS_CLEAN_CHILD_CORE']) {
    const body = section(`!macro ${macro}`, '!macroend');
    assert.ok(!body.some(line => line.startsWith('${While}')), `${macro} carries no inline loop`);
    assert.ok(!body.some(line => line.includes('GetFileAttributesW')), `${macro} carries no inline typed check`);
  }
  assert.ok(!CODE.includes('WS_PUSH_REGS') && !CODE.includes('WS_POP_REGS'), '20-register save/restore macros are gone');
  const helpers = section('!macro WS_COMMON_HELPERS', '!macroend');
  assert.ok(helpers.filter(line => line.startsWith('${While}')).length >= 2);
  assert.ok(helpers.includes('${Break}'), 'bounded loops break through a nested guard');
});

test('shared helpers: one typed check, rename and delete loop, registers preserved, stack balanced by construction', () => {
  const helpers = section('!macro WS_COMMON_HELPERS', '!macroend');
  assert.equal(helpers.filter(line => line.startsWith('Rename ')).length, 0);
  assert.equal(helpers.filter(line => line.includes('kernel32::MoveFileW')).length, 1);
  assert.equal(helpers.filter(line => line.includes('kernel32::CreateFileW(w "$WSDaemonLockPath"')).length, 1,
    'one daemon share-lock probe in the shared helpers');
  assert.equal(helpers.filter(line => line.startsWith('Delete "$WSDeletePath"')).length, 1);
  assert.equal(helpers.filter(line => line.includes('kernel32::GetFileAttributesW')).length, 1);
  assert.ok(helpers.some(line => line.includes('?e')), 'typed check reads the immediate Win32 error');
  assert.ok(helpers.includes('Pop $WSCheckErr'));
  assert.ok(helpers.includes('StrCmpS $WSEqA $WSEqB ws_exact_equal_match'),
    'exact equality is native case-sensitive StrCmpS, never operands interpolated into System::Call');
  assert.ok(!helpers.some(line => line.includes('lstrcmpW')), 'no wide-string equality interpolation remains');
  const renameAt = helpers.indexOf('Function ${UN}WSRenameRetry');
  assert.ok(renameAt > 0 && helpers[renameAt - 1] === '!if "${UN}" == ""',
    'WSRenameRetry is installer-only');
  const probeAt = helpers.indexOf('Function ${UN}WSCheckDaemonLock');
  assert.ok(probeAt > renameAt, 'the daemon lock probe follows the rename retry inside the installer-only guard');
  const probeEnd = helpers.findIndex((line, index) => index > probeAt && line === 'FunctionEnd');
  assert.ok(probeEnd > probeAt && helpers[probeEnd + 1] === '!endif',
    'installer-only guard closes after WSCheckDaemonLock (no unused un.* definitions warning)');
  assert.ok(!CODE.includes('un.WSRenameRetry') && !CODE.includes('un.WSCheckDaemonLock') && !CODE.includes('Call ${UN}WSRenameRetry') && !CODE.includes('Call ${UN}WSCheckDaemonLock'),
    'no uninstaller rename-retry or daemon-lock definition or call');
  // Every helper function pushes exactly the registers it pops. LINES are
  // trimmed, so Push/Pop lines carry no leading indent. The typed check's
  // `?e` System::Call pushes a Win32 error that the following Pop consumes;
  // account for that pair separately from register save/restore.
  const fns = helpers.join('\n').split('\nFunction ').slice(1);
  for (const fn of fns) {
    const body = fn.split('\nFunctionEnd')[0];
    const fnLines = body.split('\n');
    const pushes = fnLines.filter(line => /^Push \S+$/.test(line)).map(line => line.slice(5));
    const popsAll = fnLines.filter(line => /^Pop \S+$/.test(line)).map(line => line.slice(4));
    const eAt = fnLines.findIndex(line => line.includes('?e'));
    let pops = popsAll;
    if (eAt >= 0) {
      assert.ok(fnLines[eAt].includes('System::Call'), '?e rides a System::Call line');
      const errPops = ['$WSCheckErr', '$WSRenameErr', '$WSDaemonLockErr'];
      assert.equal(errPops.filter(reg => popsAll.includes(reg)).length, 1,
        'exactly one ?e error pop per helper that reads a Win32 error');
      const errPop = errPops.find(reg => popsAll.includes(reg));
      assert.equal(fnLines[eAt + 1], 'Pop ' + errPop,
        '?e error value is consumed by the immediately following Pop');
      pops = [...popsAll];
      pops.splice(pops.indexOf(errPop), 1);
      assert.equal(popsAll.length, pops.length + 1, '?e+Pop accounted exactly once');
    }
    assert.deepEqual(pops.reverse(), pushes, `helper register save/restore balanced: ${fn.slice(0, 40)}`);
    assert.ok(pushes.length > 0, 'trimmed-line Push scan must actually match (no vacuous balance)');
  }
  const installOne = section('!macro WS_INSTALL_ONE', '!macroend');
  assert.ok(installOne.includes('Push "${NAME}"'), 'installed names still stack for rollback');
});

test('wide-string System::Call path arguments are quoted (paths may contain spaces)', () => {
  assert.doesNotMatch(CODE, /\(w \$\w|,\s*w \$\w/, 'no unquoted wide-string variable argument');
  assert.match(CODE, /GetFileAttributesW\(w "\$WSCheckPath"\)/);
  assert.match(CODE, /CreateDirectoryW\(w "\$WSBackupDir", p 0\)/);
  assert.match(CODE, /MoveFileExW\(w "\$WSMarkerTmp", w "\$WSMarkerPath", i 8\)/);
  assert.match(CODE, /MoveFileW\(w "\$WSRenameSrc", w "\$WSRenameDst"\)/);
  assert.match(CODE, /CreateFileW\(w "\$WSDaemonLockPath", i 1, i 0, p 0, i 3, i 2097280, p 0\)/);
  assert.doesNotMatch(CODE, /lstrcmpW/, 'exact equality never interpolates operands into a System::Call string');
  assert.match(CODE, /StrCmpS \$WSEqA \$WSEqB ws_exact_equal_match/);
});

test('restore: access denied is a failure, never mistaken for absence', () => {
  const restore = section('!macro WS_RESTORE_ONE', '!macroend');
  assert.ok(restore.includes('Call WSCheckTyped'));
  assert.ok(restore.includes('${If} $WSCheckErr != "2"'));
  assert.ok(restore.includes('${AndIf} $WSCheckErr != "3"'));
  assert.ok(restore.filter(line => line.includes('IntOp $WSRestoreFailures')).length >= 3,
    'occupied destination, rename failure and non-absence check errors all count');
  const backup = section('!macro WS_BACKUP_ONE', '!macroend');
  assert.ok(backup.includes('${If} $WSCheckErr != "2"'), 'backup shares the same absence distinction');
});

test('locked-install eligibility: explicit lock evidence only, any other backup failure never reaches the helper', () => {
  // Classification inside the backup macro: the final MoveFileW error
  // decides. Sharing/lock/user-mapped violations (32/33/1224) count
  // as lock failures; only the resources directory rename failing
  // with access-denied (5) counts as an access candidate for the
  // typed daemon-file proof; everything else is a non-lock failure.
  const backup = section('!macro WS_BACKUP_ONE', '!macroend');
  const lockIncr = 'IntOp $WSBackupLockFailures $WSBackupLockFailures + 1';
  const accessIncr = 'IntOp $WSBackupAccessFailures $WSBackupAccessFailures + 1';
  const nonLockIncr = 'IntOp $WSBackupNonLockFailures $WSBackupNonLockFailures + 1';
  assert.ok(backup.includes('${If} $WSRenameErr == "32"'));
  assert.ok(backup.includes('${OrIf} $WSRenameErr == "33"'));
  assert.ok(backup.includes('${OrIf} $WSRenameErr == "1224"'));
  assert.ok(backup.indexOf('${If} $WSRenameErr == "32"') < backup.indexOf(lockIncr),
    'the lock counter is incremented only under the 32/33/1224 chain');
  assert.ok(backup.includes('${If} $WSRenameErr == "5"'));
  assert.ok(backup.includes('${AndIf} "${KIND}" == "dir"'));
  assert.ok(backup.includes('${AndIf} "${NAME}" == "resources"'),
    'a directory-level 5 is a candidate only for the resources subtree root');
  assert.ok(backup.indexOf(lockIncr) < backup.indexOf('${If} $WSRenameErr == "5"')
    && backup.indexOf('${If} $WSRenameErr == "5"') < backup.indexOf(accessIncr)
    && backup.indexOf(accessIncr) < backup.indexOf(nonLockIncr),
    'lock, then resources-dir-5 candidate, then the non-lock remainder, in that order');
  assert.equal(backup.filter(line => line === lockIncr).length, 1);
  assert.equal(backup.filter(line => line === accessIncr).length, 1);
  assert.equal(backup.filter(line => line === nonLockIncr).length, 2,
    'the non-lock remainder and the typed-check branch are the only non-lock increments');
  assert.equal(LINES.filter(line => line.includes('IntOp $WSBackupLockFailures')).length, 1,
    'no other site can mint lock evidence');
  assert.equal(LINES.filter(line => line.includes('IntOp $WSBackupAccessFailures')).length, 1);
  assert.equal(LINES.filter(line => line.includes('IntOp $WSBackupNonLockFailures')).length, 2);
  // Typed-check failures (reparse point, type mismatch, ACL) sit in
  // the final Else branch: they count as backup failures and as
  // non-lock failures, and can never mint lock or access evidence.
  const typedBranch = backup.slice(backup.lastIndexOf('${Else}'));
  assert.ok(typedBranch.includes(nonLockIncr));
  assert.ok(!typedBranch.some(line => line.includes('WSBackupLockFailures') || line.includes('WSBackupAccessFailures')),
    'a typed-check failure is never lock evidence');
  // The probe behind the directory-5 path: typed non-reparse checks
  // on resources (dir), daemon (dir) and ws-mcp.exe (file), in that
  // order, before one share-mode-0 CreateFileW whose ?e error is
  // popped immediately. Proof is set exactly once, only under the
  // actual sharing/lock violations - never under error 5, which an
  // ACL produces identically - and a successful open is closed.
  const probe = section('Function ${UN}WSCheckDaemonLock', 'FunctionEnd');
  assert.deepEqual(probe.filter(line => line === 'Call WSCheckTyped'),
    ['Call WSCheckTyped', 'Call WSCheckTyped', 'Call WSCheckTyped'],
    'three typed checks gate the probe');
  const dirKinds = probe.map((line, index) => line === 'StrCpy $WSCheckKind "dir"' ? index : -1).filter(index => index >= 0);
  const fileKindAt = probe.indexOf('StrCpy $WSCheckKind "file"');
  assert.equal(dirKinds.length, 2);
  assert.ok(dirKinds[0] < dirKinds[1] && dirKinds[1] < fileKindAt,
    'resources dir, then daemon dir, then daemon file');
  assert.ok(probe.indexOf('StrCpy $WSCheckPath "$INSTDIR\\resources"') < dirKinds[1]
    && probe.indexOf('StrCpy $WSCheckPath "$INSTDIR\\resources\\daemon"') > dirKinds[0]
    && probe.indexOf('StrCpy $WSCheckPath $WSDaemonLockPath') < fileKindAt,
    'each typed check targets its own path');
  const probeCallAt = probe.findIndex(line => line.includes('kernel32::CreateFileW'));
  assert.ok(probeCallAt > fileKindAt, 'the CreateFileW probe runs only after every typed check');
  assert.equal(probe[probeCallAt],
    'System::Call \'kernel32::CreateFileW(w "$WSDaemonLockPath", i 1, i 0, p 0, i 3, i 2097280, p 0) p .r0 ?e\'');
  assert.equal(probe[probeCallAt + 1], 'Pop $WSDaemonLockErr');
  assert.equal(probe.filter(line => line === 'StrCpy $WSDaemonLockOk 1').length, 1);
  const proofAt = probe.indexOf('StrCpy $WSDaemonLockOk 1');
  assert.ok(probe.indexOf('${If} $WSDaemonLockErr == "32"') < proofAt
    && probe.indexOf('${OrIf} $WSDaemonLockErr == "33"') < proofAt
    && probe.indexOf('${OrIf} $WSDaemonLockErr == "1224"') < proofAt,
    'proof is granted only under an actual sharing/lock violation');
  assert.ok(!probe.some(line => line.includes('$WSDaemonLockErr == "5"')),
    'access-denied alone is never proof: an ACL denies the same way');
  assert.ok(probe.indexOf('System::Call \'kernel32::CloseHandle(p $WSDaemonLockHandle) i .r1\'') > proofAt,
    'a successful probe open is closed untouched');
  assert.ok(!probe.some(line => /^(Rename|Delete|RMDir)\b/.test(line) || line.includes('MoveFile') || line.includes('daemon-recover')),
    'the probe moves nothing, deletes nothing and executes nothing');
  // Install-section gating: counters reset before the backup pass,
  // direct lock evidence or the gated probe sets $WSLockEvidence,
  // and the helper runs only behind evidence plus a zero non-lock
  // veto. The sole remaining bare $WSBackupFailures check is the
  // pre-existing restore path after the gate.
  const install = section('Section "Install"', 'SectionEnd');
  const firstBackup = install.indexOf('!insertmacro WS_OWNED_ENTRIES WS_BACKUP_ONE');
  assert.ok(firstBackup > 0);
  const resetLines = [
    'StrCpy $WSBackupFailures 0',
    'StrCpy $WSBackupLockFailures 0',
    'StrCpy $WSBackupAccessFailures 0',
    'StrCpy $WSBackupNonLockFailures 0',
  ];
  let resetAt = -1;
  for (const line of resetLines) {
    const at = install.indexOf(line);
    assert.ok(at > resetAt && at < firstBackup, line + ' resets before the backup pass, in order');
    resetAt = at;
  }
  const daemonProbeAt = install.indexOf('Call WSCheckDaemonLock');
  assert.equal(install.filter(line => line === 'Call WSCheckDaemonLock').length, 1);
  assert.ok(daemonProbeAt > firstBackup, 'the probe runs only after a completed backup pass');
  assert.ok(install.slice(firstBackup, daemonProbeAt).includes('${If} $WSBackupLockFailures > 0'),
    'direct sharing/lock evidence is read before the probe fallback');
  assert.deepEqual(install.slice(daemonProbeAt - 3, daemonProbeAt), [
    '${If} $WSLockEvidence != 1',
    '${AndIf} $WSBackupAccessFailures > 0',
    '${AndIf} $WSBackupNonLockFailures = 0',
  ], 'the probe runs only for an access candidate with no non-lock veto');
  const actionAt = install.indexOf('StrCpy $WSRecoverAction "locked-install"');
  assert.equal(install.filter(line => line === 'StrCpy $WSRecoverAction "locked-install"').length, 1);
  assert.equal(LINES.filter(line => line.includes('"locked-install"')).length, 1,
    'locked-install is assigned at exactly one site');
  assert.ok(daemonProbeAt < actionAt);
  assert.deepEqual(install.slice(actionAt - 6, actionAt - 2), [
    '${If} $WSLockEvidence = 1',
    '${AndIf} $WSBackupNonLockFailures = 0',
    '${AndIf} $WSBackupFailures > 0',
    '${AndIf} $WSRecoverTried != 1',
  ], 'the helper is gated on evidence plus the non-lock veto, never on failure alone');
  assert.equal(install[actionAt - 1], 'StrCpy $WSRecoverBinary "$WSStageDir\\resources\\daemon\\ws-mcp.exe"',
    'only the vetted staged helper binary may run');
  assert.equal(install[actionAt + 1], 'Call WSDaemonRecover');
  assert.equal(install.filter(line => line === 'Call WSDaemonRecover').length, 1);
  const bareFailChecks = install.map((line, index) => line === '${If} $WSBackupFailures > 0' ? index : -1).filter(index => index >= 0);
  assert.deepEqual(bareFailChecks.length, 1);
  assert.ok(bareFailChecks[0] > actionAt && install[bareFailChecks[0] + 1] === 'Goto ws_backup_fail',
    'the only bare backup-failure check left is the pre-existing restore path');
  const secondBackup = install.indexOf('!insertmacro WS_OWNED_ENTRIES WS_BACKUP_ONE', firstBackup + 1);
  assert.ok(secondBackup > actionAt, 'the backup pass retries once after a successful helper');
  const retrySlice = install.slice(actionAt, secondBackup);
  for (const line of resetLines) {
    assert.ok(retrySlice.includes(line), line + ' resets again before the retry pass');
  }
  const backupFail = install.slice(install.indexOf('ws_backup_fail:'));
  assert.ok(backupFail.includes('!insertmacro WS_OWNED_ENTRIES WS_RESTORE_ONE'),
    'backup failure without lock evidence still restores through the prior bounded path');
});

test('passive /P: progress retained, staging silent with SetOverwrite try, explicit failures and engine abort quit with error level 2', () => {
  const init = section('Function .onInit', 'FunctionEnd');
  assert.ok(!init.some(line => line.startsWith('SetSilent')), 'no global silent in .onInit: /P keeps its progress UI');
  assert.ok(init.includes('SetAutoClose true'));
  const install = section('Section "Install"', 'SectionEnd');
  const silentAt = install.indexOf('SetSilent silent');
  const fileAt = install.findIndex(line => line.startsWith('File /r '));
  const normalAt = install.indexOf('SetSilent normal');
  const backupAt = install.indexOf('!insertmacro WS_OWNED_ENTRIES WS_BACKUP_ONE');
  assert.ok(silentAt >= 0 && silentAt < fileAt && fileAt < normalAt && normalAt < backupAt,
    'silent only covers staging, normal progress resumes before mutation');
  assert.ok(install.indexOf('SetOverwrite try') > 0 && install.indexOf('SetOverwrite try') < fileAt);
  assert.ok(install.includes('SetOverwrite on'));
  const fail = install.slice(install.indexOf('ws_fail_release:'));
  const passiveAt = fail.indexOf('${If} $PassiveMode = 1');
  assert.ok(passiveAt >= 0 && fail[passiveAt + 1] === 'DetailPrint "$WSFailMsg"' && fail[passiveAt + 2] === 'SetErrorLevel 2' && fail[passiveAt + 3] === 'Quit',
    'passive failure logs $WSFailMsg, sets error level 2 and quits instead of a waiting Abort');
  assert.ok(fail.includes('Abort "$WSFailMsg"'), 'interactive failure Abort retained');
  const close = section('!macro APP_PROCESS_FUNCTIONS', '!macroend');
  const closePassiveAt = close.indexOf('DetailPrint "$WSFailMsg"');
  assert.ok(closePassiveAt > 0 && close[closePassiveAt - 1] === '${If} $PassiveMode = 1' && close[closePassiveAt + 1] === 'SetErrorLevel 2' && close[closePassiveAt + 2] === 'Quit',
    'close-running-app passive failure logs $WSFailMsg before error level 2/Quit');
  assert.ok(close.some(line => line.includes('StrCpy $WSFailMsg $(WSLangCloseFail)')), 'close failure message recorded in $WSFailMsg');
  assert.ok(close.includes('Abort "$WSFailMsg"'), 'close-running-app interactive Abort retained');
  assert.ok(install.some(line => line.includes('StrCpy $WSFailMsg $(WSLangLockInstall)')), 'lock failure routes through the passive-safe release path');
  assert.ok(install.includes('Goto ws_fail_release'));
  assert.doesNotMatch(SOURCE, /never raise a Retry dialog or wait for a manual close/, 'staging comment must not claim a fatal File error cannot wait for manual close');
  // A fatal engine File error bypasses ws_fail_release entirely (abort
  // set, no following script runs), and the instfiles page will not
  // auto-close on abort - so the LEAVE hook is the only passive exit
  // on that path.
  const instfilesAt = LINES.indexOf('!insertmacro MUI_PAGE_INSTFILES');
  assert.ok(instfilesAt > 0 && LINES[instfilesAt - 1] === '!define MUI_PAGE_CUSTOMFUNCTION_LEAVE InstfilesLeaveOnPassiveAbort',
    'instfiles LEAVE hook registered directly before the instfiles page macro');
  assert.equal(LINES.filter(line => line.startsWith('!define MUI_PAGE_CUSTOMFUNCTION_LEAVE ')).length, 1,
    'exactly one instfiles LEAVE hook (uninstall instfiles page untouched)');
  assert.ok(LINES.includes('!define MUI_ABORTWARNING'), 'interactive abort warning retained');
  const leave = section('Function InstfilesLeaveOnPassiveAbort', 'FunctionEnd');
  const abortAt = leave.indexOf('IfAbort ws_instfiles_abort');
  assert.ok(abortAt >= 0 && leave[abortAt + 1] === 'Return' && leave[abortAt + 2] === 'ws_instfiles_abort:',
    'non-abort leave returns untouched (success and interactive paths preserved)');
  const leavePassiveAt = leave.indexOf('${If} $PassiveMode = 1');
  assert.ok(leavePassiveAt > abortAt, 'passive guard is inside the abort branch only: /S and interactive aborts are not quit here');
  assert.ok(leave[leavePassiveAt + 1] === 'DetailPrint $(WSLangInstfilesAbort)'
    && leave[leavePassiveAt + 2] === 'SetErrorLevel 2' && leave[leavePassiveAt + 3] === 'Quit',
    'engine abort in /P logs the failure path, sets error level 2 and quits instead of hanging on Cancel');
  assert.ok(!leave.some(line => line.includes('LaunchApp') || line.startsWith('Exec ')), 'no relaunch on engine-abort failure');
  assert.ok(!leave.some(line => line.includes('WSReleaseLock')), 'no lock release before Quit: delete-on-close by process exit');
});

test('staging guards: SetOutPath checked before File, bundle read-back, WriteUninstaller retries', () => {
  const install = section('Section "Install"', 'SectionEnd');
  for (const outPath of ['SetOutPath "$WSStageDir"', 'SetOutPath "$WSStageDir\\resources"']) {
    const at = install.indexOf(outPath);
    assert.ok(at > 0 && install[at + 1] === '${If} ${Errors}' && install[at + 2] === 'Goto ws_staged_fail', `${outPath} checked`);
  }
  assert.ok(install.filter(line => line === 'Goto ws_staged_fail').length >= 7);
  const bundle = section('Function WSWriteStagedBundleType', 'FunctionEnd');
  assert.ok(bundle.includes('FileRead $R0 $R1'));
  assert.ok(bundle.filter(line => line === '${If} ${Errors}').length >= 4, 'every bundle handle op checked');
  assert.ok(bundle.slice(bundle.indexOf('FileWrite $R0 "nsis"')).some(line => line.includes('Call WSExactEqual')));
  const uninstAt = install.indexOf('WriteUninstaller "$WSStageDir\\uninstall.exe"');
  const loopAt = install.indexOf('${While} $WSAttempt < 6');
  const loopEnd = install.indexOf('${EndWhile}', loopAt);
  const signedAt = install.indexOf('File "/oname=$WSStageDir\\uninstall.exe" "${WS_SIGNED_UNINSTALLER}"');
  assert.ok(loopAt > 0 && signedAt > loopAt && uninstAt > signedAt && uninstAt < loopEnd,
    'signed import and WriteUninstaller share the bounded retry loop');
  assert.deepEqual(install.slice(signedAt - 1, uninstAt + 2), [
    '!ifdef WS_SIGNED_UNINSTALLER',
    'File "/oname=$WSStageDir\\uninstall.exe" "${WS_SIGNED_UNINSTALLER}"',
    '!else', 'WriteUninstaller "$WSStageDir\\uninstall.exe"', '!endif',
  ]);
  assert.equal(install[signedAt - 2], 'ClearErrors');
  assert.deepEqual(install.slice(uninstAt + 2, loopEnd), [
    '${If} ${Errors}', 'Sleep 250', 'IntOp $WSAttempt $WSAttempt + 1',
    '${Else}', 'StrCpy $WSUninstOk 1', '${EndIf}',
  ]);
  assert.ok(install.includes('${If} $WSUninstOk != 1'));
});

test('commit point: marker published before HKCU/shortcuts, nothing after publishing rolls back', () => {
  const marker = section('Function WSWriteCommitMarker', 'FunctionEnd');
  const writeAt = marker.findIndex(line => line.startsWith('FileWrite '));
  assert.ok(marker.slice(writeAt, writeAt + 4).some(line => line === '${If} ${Errors}'), 'marker write checked');
  const readAt = marker.findIndex(line => line.includes('FileRead $R1 $R2'));
  const moveAt = marker.findIndex(line => line.includes('kernel32::MoveFileExW'));
  assert.ok(readAt > writeAt && moveAt > readAt, 'temp marker read back exact before publishing');
  assert.ok(marker.filter(line => line === '${If} ${Errors}').length >= 4, 'marker open/write/close/read all checked');
  assert.ok(marker.some(line => line.includes('kernel32::FlushFileBuffers(p $2)')));
  const install = section('Section "Install"', 'SectionEnd');
  const markerAt = install.indexOf('Call WSWriteCommitMarker');
  const regAt = install.indexOf('DeleteRegKey HKCU "${UNINSTKEY}"');
  const shortcutAt = install.indexOf('!insertmacro CreateAppShortcut "$SMPROGRAMS\\${PRODUCTNAME}.lnk"');
  const sweepAt = install.lastIndexOf('Call WSSweepCommittedBackups');
  assert.ok(markerAt > 0 && markerAt < regAt && regAt < shortcutAt && shortcutAt < sweepAt);
  const committedAt = install.indexOf('StrCpy $WSInstalledCount 0', markerAt);
  assert.ok(committedAt > markerAt, 'installed-name stack drained right after publishing');
  const committed = install.slice(committedAt, install.indexOf('ws_staged_fail:'));
  assert.ok(!committed.some(line => line.includes('Goto ws_rollback')), 'no rollback after the marker publishes');
  assert.ok(committed.includes('ClearErrors'), 'stale DeleteRegKey flag on a clean install is cleared, not a rollback trigger');
});

test('no live-name /REBOOTOK anywhere; residue reported with DetailPrint', () => {
  assert.doesNotMatch(CODE, /REBOOTOK "[^"]*\$INSTDIR/, 'live install names are never reboot-deleted');
  assert.doesNotMatch(CODE, /REBOOTOK "\$WSStageDir/, 'stage names are never reboot-deleted');
  for (const line of LINES.filter(l => l.includes('/REBOOTOK'))) {
    assert.ok(line.includes('"$WSCheckPath"'), `reboot registration only on typed paths: ${line}`);
  }
  const install = section('Section "Install"', 'SectionEnd');
  const rollback = install.slice(install.indexOf('ws_rollback:'));
  assert.ok(rollback.includes('StrCpy $WSCleanRebootOk 0'), 'rollback stage clean never registers reboot deletion');
});

test('sweep: .stage absence via typed check (only err 2/3), marker FileSeek length and read errors checked', () => {
  const sweep = section('!macro WS_SWEEP_FUNCTIONS', '!macroend');
  const stageAt = sweep.indexOf('StrCpy $WSCheckPath "$R2\\.stage"');
  assert.ok(stageAt > 0 && sweep[stageAt + 1] === 'StrCpy $WSCheckKind "any"' && sweep[stageAt + 2] === 'Call ${UN}WSCheckTyped',
    'interrupted staging is never disposable: .stage checked via the typed helper');
  assert.ok(!sweep.some(line => line.includes('${FileExists} "$R2\\.stage"')), 'no FileExists .stage check remains');
  assert.ok(sweep.includes('${If} $WSCheckOk = 1') && sweep.includes('${If} $WSCheckErr != "2"') && sweep.includes('${AndIf} $WSCheckErr != "3"'),
    '.stage present disqualifies; only absence errors 2/3 are allowed');
  assert.ok(sweep.filter(line => line === '${If} ${Errors}').length >= 5, 'marker open/FileSeek x2/read/close errors checked');
  const lenAt = sweep.indexOf('StrLen $R3 $R1');
  const seekEndAt = sweep.indexOf('FileSeek $R7 0 END $R4');
  const seekStartAt = sweep.indexOf('FileSeek $R7 0 SET $R4');
  assert.ok(!sweep.some(line => /^FileSeek \$R7 0 \d+ \$R4$/.test(line)), 'no numeric FileSeek origin remains (compiler accepts only SET|CUR|END)');
  const readAt = sweep.indexOf('FileRead $R7 $R8');
  const closeAt = sweep.indexOf('FileClose $R7', readAt);
  assert.ok(lenAt > 0 && seekEndAt > lenAt && seekStartAt > seekEndAt && readAt > seekStartAt && closeAt > readAt,
    'FileSeek length (to end, rewound) gates the single marker read, handle closed after');
  assert.ok(sweep.includes('${If} $R4 != $R3'), 'marker byte length must equal basename length (rejects trailing NUL and oversized content)');
  assert.ok(!sweep.includes('FileRead $R7 $R3'), 'no second-read whole-file trick remains');
  assert.ok(sweep.some(line => line.includes('DetailPrint $(WSLangRetainedR2)')));
  assert.ok(!sweep.some(line => line.includes('System::Call')), 'no inline attribute System::Call in sweep (.r8/$R8 trap gone)');
});

test('uninstall registry work stays inside the lock', () => {
  const uninstall = section('Section "Uninstall"', 'SectionEnd');
  const releaseAt = uninstall.indexOf('Call un.WSReleaseLock');
  for (const line of [
    'DeleteRegKey HKCU "${UNINSTKEY}"',
    'DeleteRegValue HKCU "${MANUPRODUCTKEY}" ""',
    'DeleteRegKey /ifempty HKCU "${MANUPRODUCTKEY}"',
  ]) {
    const at = uninstall.indexOf(line);
    assert.ok(at >= 0 && at < releaseAt, `${line} before lock release`);
  }
  assert.ok(releaseAt < uninstall.indexOf('RMDir "$INSTDIR"'));
});

test('i18n: every installer copy string is one canonical en/ko LangString ID; approved Retry/Cancel copy verbatim', () => {
  assert.deepEqual(LINES.filter(line => line.startsWith('!insertmacro MUI_LANGUAGE')), [
    '!insertmacro MUI_LANGUAGE "English"',
    '!insertmacro MUI_LANGUAGE "Korean"',
  ]);
  const arms = new Map();
  for (const line of LINES) {
    const m = /^LangString (\S+) \$\{(LANG_\w+)\} "(.*)"$/.exec(line);
    if (!m) continue;
    const [, id, lang, text] = m;
    assert.ok(!/_(EN|KO)$/.test(id), `no duplicated suffixed arm remains: ${id}`);
    assert.ok(['LANG_ENGLISH', 'LANG_KOREAN'].includes(lang), `canonical pair language only: ${id} ${lang}`);
    if (!arms.has(id)) arms.set(id, new Map());
    assert.ok(!arms.get(id).has(lang), `duplicate LangString ${id} ${lang}`);
    arms.get(id).set(lang, text);
  }
  const bases = ['WSLangRunning1', 'WSLangRunningRetry', 'WSLangCloseFail', 'WSLangRecoverUnconfirmed', 'WSLangRunningAbort',
    'WSLangInstfilesAbort', 'WSLangRetainedCheckPath', 'WSLangRetainedR2', 'WSLangLockInstall',
    'WSLangLockUninstall', 'WSLangReserveBackup', 'WSLangStagedFail', 'WSLangBackupFailIncomplete',
    'WSLangBackupFailRestored', 'WSLangRollbackIncomplete', 'WSLangRollbackRestoredStaging', 'WSLangRollbackRestored'];
  assert.equal(arms.size, bases.length, 'exactly the canonical LangString IDs, no _EN/_KO duplicate arms');
  const text = (id, lang) => arms.get(id)?.get(lang);
  for (const base of bases) {
    const byLang = arms.get(base);
    assert.ok(byLang, `${base} is defined`);
    // One ID defined once per language with that language's copy, so
    // $(ID) follows $LANGUAGE for stock and custom UI alike.
    assert.deepEqual([...byLang.keys()].sort(), ['LANG_ENGLISH', 'LANG_KOREAN'], `${base} is a canonical pair`);
    assert.ok(byLang.get('LANG_ENGLISH').length > 0 && byLang.get('LANG_KOREAN').length > 0, `${base} nonempty in both languages`);
    assert.ok(!byLang.get('LANG_ENGLISH').includes('&') && !byLang.get('LANG_KOREAN').includes('&'), `${base} has no Win32 '&' mnemonic`);
    assert.notEqual(byLang.get('LANG_ENGLISH'), byLang.get('LANG_KOREAN'), `${base} en/ko differ`);
    assert.ok(LINES.some(line => (line.startsWith('StrCpy $WSFailMsg $(') || /^Abort \$\(/.test(line) || /^DetailPrint \$\(/.test(line)) && line.includes(`$(${base})`)),
      `${base} is selected via normal $(ID) at a use site`);
  }
  const referenced = [...new Set([...CODE.matchAll(/\$\((WSLang\w+)\)/g)].map(m => m[1]))].sort();
  assert.deepEqual(referenced, [...bases].sort(), 'every $(ID) reference is a canonical LangString and each canonical ID is referenced');
  assert.ok(!CODE.includes('WSLanguageId'), 'no $WSLanguageId selector variable remains');
  assert.ok(!LINES.some(line => line.startsWith('!macro WSLang') || line.includes('!insertmacro WSLang')),
    'WSLang* selector macros are gone: $(ID) follows $LANGUAGE directly');
  // Approved copy, verbatim (including the $\r$\n line breaks).
  assert.equal(text('WSLangRunning1', 'LANG_ENGLISH'),
    'Werkschaft is currently running.$\\r$\\n$\\r$\\nChoose Retry to close the app window and continue setup (background sessions keep running), or Cancel to stop setup.');
  assert.equal(text('WSLangRunning1', 'LANG_KOREAN'),
    'Werkschaft가 실행 중입니다.$\\r$\\n$\\r$\\n[다시 시도]를 누르면 열려 있는 Werkschaft 창을 닫고 설치를 계속합니다(실행 중인 백그라운드 세션은 유지됩니다).$\\r$\\n설치를 중단하려면 [취소]를 누르세요.');
  assert.equal(text('WSLangRunningRetry', 'LANG_ENGLISH'),
    'Werkschaft is still running.$\\r$\\n$\\r$\\nChoose Retry to try closing it again, or Cancel to stop setup.');
  assert.equal(text('WSLangRunningRetry', 'LANG_KOREAN'),
    'Werkschaft를 아직 닫지 못했습니다.$\\r$\\n$\\r$\\n[다시 시도]를 눌러 다시 종료를 시도하거나, [취소]를 눌러 설치를 중단하세요.');
  assert.equal(text('WSLangCloseFail', 'LANG_ENGLISH'),
    'Could not close Werkschaft. Please close it manually and run the installer again.');
  assert.equal(text('WSLangCloseFail', 'LANG_KOREAN'),
    'Werkschaft를 종료할 수 없습니다. 열려 있는 창을 직접 닫은 뒤 설치 프로그램을 다시 실행해 주세요.');
  // No user-facing literal remains outside the LangString definitions: the
  // only quoted DetailPrint target is the already-selected $WSFailMsg.
  assert.deepEqual(LINES.filter(line => /^DetailPrint "/.test(line) && line !== 'DetailPrint "$WSFailMsg"'), []);
  assert.deepEqual(LINES.filter(line => /^Abort "/.test(line) && line !== 'Abort "$WSFailMsg"'), []);
  assert.deepEqual(LINES.filter(line => /^StrCpy \$WSFailMsg "/.test(line)), []);
});

test('i18n: /LANGUAGE= is a token-bounded head-only parser assigning $LANGUAGE for 1042/1033 only; OS default retained', () => {
  const init = section('Function .onInit', 'FunctionEnd');
  const splitAt = init.indexOf('Call SplitArguments');
  const scanAt = init.indexOf('StrCpy $3 $OptHead 10 $2');
  assert.ok(splitAt > 0 && scanAt > splitAt, 'the /ARGS split runs before the /LANGUAGE= scan of the head');
  assert.ok(init.some(line => line.includes('"/LANGUAGE="')), 'scans the pre-/ARGS head ($OptHead) for /LANGUAGE=');
  assert.ok(!init.some(line => line.includes('/LANGUAGE=') && line.includes('$LaunchArgs')), 'app arguments after /ARGS never carry the flag');
  // The only $LANGUAGE assignments in .onInit are the two parsed supported
  // locales; with no valid token the stock OS-selected $LANGUAGE stands.
  assert.deepEqual(init.filter(line => line.startsWith('StrCpy $LANGUAGE ')), [
    'StrCpy $LANGUAGE ${LANG_KOREAN}',
    'StrCpy $LANGUAGE ${LANG_ENGLISH}',
  ], 'only 1042/1033 assign $LANGUAGE; nothing else overwrites the OS selection');
  const koAt = init.findIndex(line => line.includes('"1042"'));
  assert.ok(koAt > 0 && init[koAt] === '${If} $3 == "1042"' && init[koAt + 1] === 'StrCpy $LANGUAGE ${LANG_KOREAN}',
    '1042 assigns Korean to $LANGUAGE in .onInit, governing stock MUI pages and $(ID) custom copy alike');
  const enAt = init.findIndex(line => line.includes('"1033"'));
  assert.ok(enAt > 0 && init[enAt] === '${If} $3 == "1033"' && init[enAt + 1] === 'StrCpy $LANGUAGE ${LANG_ENGLISH}',
    '1033 assigns English to $LANGUAGE in .onInit, governing stock MUI pages and $(ID) custom copy alike');
  // Left token boundary: head start or a preceding space, so an arbitrary
  // flag merely containing /LANGUAGE= (e.g. /X/LANGUAGE=1042) never counts.
  const probeAt = init.indexOf('${If} $3 == "/LANGUAGE="');
  assert.ok(probeAt > 0, 'the /LANGUAGE= probe is present');
  assert.deepEqual(init.slice(probeAt + 1, probeAt + 7), [
    'StrCpy $0 ""',
    '${If} $2 > 0',
    'IntOp $3 $2 - 1',
    'StrCpy $0 $OptHead 1 $3',
    '${EndIf}',
    '${If} $0 == ""',
  ], 'left boundary reads the char before the match (empty only at head start)');
  assert.equal(init.filter(line => line === '${OrIf} $0 == " "').length, 2, 'a space is accepted on both token boundaries');
  // Right token boundary: exactly the four value chars, then space or head
  // end, so /LANGUAGE=10421 never counts as a 1042 token.
  const valueAt = init.indexOf('StrCpy $3 $OptHead 4 $3');
  assert.ok(valueAt > 0 && init[valueAt - 1] === 'IntOp $3 $2 + 10'
    && init[valueAt + 1] === 'IntOp $0 $2 + 14' && init[valueAt + 2] === 'StrCpy $0 $OptHead 1 $0'
    && init[valueAt + 3] === '${If} $0 == ""',
    'right boundary reads the char after the four-digit value before any assignment');
  const breakAt = init.indexOf('${Break}');
  assert.equal(init.filter(line => line === '${Break}').length, 1, 'exactly one break out of the scan');
  assert.ok(breakAt > koAt && init[breakAt - 1] === '${EndIf}' && init[breakAt + 1] === '${EndIf}',
    'break sits inside both boundary checks, after the right-boundary ${EndIf}');
  const incrAt = init.indexOf('IntOp $2 $2 + 1', breakAt);
  assert.ok(incrAt > breakAt && init[incrAt - 1] === '${EndIf}',
    'a non-boundary substring falls through to the scan increment instead of breaking');
  assert.ok(!CODE.includes('WSLanguageId'), 'no $WSLanguageId selector variable remains');
  assert.ok(!LINES.some(line => line.startsWith('!macro WSLang') || line.includes('!insertmacro WSLang')),
    'no WSLang* selector macro remains to bypass $LANGUAGE');
  const unInit = section('Function un.onInit', 'FunctionEnd');
  assert.ok(!unInit.some(line => line.includes('$LANGUAGE') || line.includes('WSLanguageId')),
    'uninstaller makes no $LANGUAGE assignment: the stock OS selection governs its pages and LangStrings');
  assert.ok(section('Section "Uninstall"', 'SectionEnd').includes('Abort $(WSLangLockUninstall)'),
    'uninstaller lock copy follows $LANGUAGE via $(ID)');
  assert.ok(!LINES.some(line => line.includes('MUI_PAGE_LANGUAGE')), 'no language picker page: passive updates never block on one');
});

test('daemon recovery helper: staged locked-install fallback and uninstall action only', () => {
  const helper = section('Function ${UN}WSDaemonRecover', 'FunctionEnd');
  assert.ok(helper.includes('StrCpy $WSRecoverOk 0'), 'helper starts unconfirmed');
  assert.ok(helper.includes('${If} $WSRecoverBinary != ""'), 'empty helper path never executes');
  assert.ok(helper.includes('${AndIf} ${FileExists} "$WSRecoverBinary"'), 'absent helper binary never executes');
  const site = helper.find(line => line.includes('daemon-recover'));
  assert.ok(site && site.startsWith('nsExec::ExecToStack /OEM /TIMEOUT=90000 '), 'bounded helper command: ' + site);
  assert.ok(helper[helper.indexOf(site) + 1] === 'Call ${UN}WSReadExecFrame', 'helper output reads through the shared frame');
  assert.ok(helper.includes('${If} $WSFrameOk = 1') && helper.includes('${AndIf} $WSFrameExit == "0"'),
    'only a well-formed frame with exit 0 confirms the helper');
  assert.equal(LINES.filter(line => line.includes('daemon-recover')).length, 1,
    'exactly one helper command line in the script');
  assert.equal(LINES.filter(line => line.startsWith('Function ${UN}WSDaemonRecover')).length, 1,
    'one macro-generated helper serves both contexts');

  const install = section('Section "Install"', 'SectionEnd');
  const backupPass = install.indexOf('!insertmacro WS_OWNED_ENTRIES WS_BACKUP_ONE');
  const recoverBinary = install.indexOf('StrCpy $WSRecoverBinary "$WSStageDir\\resources\\daemon\\ws-mcp.exe"');
  const recoverAction = install.indexOf('StrCpy $WSRecoverAction "locked-install"');
  const recoverCall = install.indexOf('Call WSDaemonRecover');
  const backupRetry = install.indexOf('!insertmacro WS_OWNED_ENTRIES WS_BACKUP_ONE', recoverCall);
  const backupFail = install.indexOf('Goto ws_backup_fail');
  assert.ok(backupPass >= 0 && backupPass < recoverBinary, 'helper is reached only after the first bounded backup pass');
  assert.ok(recoverBinary < recoverAction && recoverAction < recoverCall, 'staged new helper path and locked-install action precede the call');
  assert.ok(install.includes('StrCpy $WSRecoverTried 1')
    && install.indexOf('${AndIf} $WSRecoverTried != 1') > backupPass
    && install.indexOf('${AndIf} $WSRecoverTried != 1') < recoverBinary,
    'locked-install fallback is one-shot');
  assert.ok(recoverCall < backupRetry && backupRetry < backupFail, 'successful helper retries the backup pass before any rollback');
  assert.ok(install.includes('${If} $WSRecoverOk = 1'), 'backup retry runs only on confirmed helper success');
  assert.equal(install.filter(line => line.includes('--action=')).length, 0, 'install section carries no inline helper argv');
  assert.equal(install.filter(line => line === 'Call WSDaemonRecover').length, 1, 'install calls the helper exactly once');
  assert.ok(!install.includes('StrCpy $WSRecoverBinary "$INSTDIR\\resources\\daemon\\ws-mcp.exe"'),
    'install never runs the old installed binary as the recovery helper');
  assert.ok(install.indexOf('Call CloseRunningApp') < backupPass, 'desktop close still precedes every filesystem pass');

  const uninstall = section('Section "Uninstall"', 'SectionEnd');
  const unRecoverBinary = uninstall.indexOf('StrCpy $WSRecoverBinary "$INSTDIR\\resources\\daemon\\ws-mcp.exe"');
  const unRecoverAction = uninstall.indexOf('StrCpy $WSRecoverAction "uninstall"');
  const unRecoverCall = uninstall.indexOf('Call un.WSDaemonRecover');
  const unClean = uninstall.findIndex(line => line.includes('WS_CLEAN_CHILD_UN'));
  assert.ok(uninstall.indexOf('Call un.CloseRunningApp') < unRecoverBinary, 'uninstall helper runs after the desktop close');
  assert.ok(unRecoverBinary < unRecoverAction && unRecoverAction < unRecoverCall, 'installed helper path and uninstall action precede the call');
  assert.ok(unRecoverCall < unClean, 'uninstall helper runs before any owned entry is deleted');
  assert.equal(uninstall.filter(line => line === 'Call un.WSDaemonRecover').length, 1, 'uninstall calls the helper exactly once');
  assert.ok(uninstall.includes('DetailPrint $(WSLangRecoverUnconfirmed)'),
    'a refusing or absent helper is reported, never silently ignored');
  assert.equal(LINES.filter(line => line === 'StrCpy $WSRecoverAction "locked-install"').length, 1,
    'locked-install is assigned at exactly one site');
  assert.equal(LINES.filter(line => line === 'StrCpy $WSRecoverAction "uninstall"').length, 1,
    'uninstall is assigned at exactly one site');
  assert.ok(CODE.includes('LangString WSLangRecoverUnconfirmed ${LANG_ENGLISH}')
    && CODE.includes('LangString WSLangRecoverUnconfirmed ${LANG_KOREAN}'),
    'the unconfirmed-cleanup message exists in both installer languages');
});
