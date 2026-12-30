; Werkschaft Windows installer: the NSIS "bridge" that installs the Electron
; shell in place over a Tauri 0.54.x currentUser NSIS install, and over
; itself. It honours the tauri-plugin-updater 2.14.1 invocation that
; electron/update-install.cjs nsisParameters() reproduces:
;   /P        passive: progress only, no questions, closes when done
;   /S        silent (NSIS built-in)
;   /UPDATE   an update: skip the directory page, keep a removed desktop shortcut removed
;   /R        start the app after a passive or silent install
;   /LANGUAGE=<lcid> 1033 (English) or 1042 (Korean), before /ARGS, sent by
;             update-install.cjs nsisParameters(); .onInit re-reads a
;             well-formed token from the head and assigns $LANGUAGE, so
;             app arguments after /ARGS can never spoof it and both
;             stock MUI pages and the LangStrings below follow it
;   /ARGS ... everything after /ARGS is the restarted app's command line
;
; scripts/package-win.cjs (buildNsis) builds it with makensis and these defines:
;   /DSOURCE_DIR=<assembled win-unpacked dir>  /DOUTFILE=<setup.exe>
;   /DVERSION=<full app version>  /DVERSION_NUMERIC=<X.Y.Z.0>
;   /DUNINSTALL_LIST=<generated .nsh>  /DICON_FILE=<icon.ico>
;   /DLEGAL_COPYRIGHT=<package-app.cjs LEGAL_COPYRIGHT, the VIAddVersionKey text>
;   /DWS_EXPORT_UNINSTALLER=<copy-out path> or /DWS_SIGNED_UNINSTALLER=<signed file>
;
; It closes werkschaft-desktop.exe processes (never with a tree kill
; and never by wildcard image name) and never touches a running daemon
; preemptively. The single daemon exception is the vetted bundled
; recovery helper (resources\daemon\ws-mcp.exe, the NEW staged payload
; on install and the installed payload on uninstall) invoked with an
; explicit action: locked-install only on explicit lock evidence
; from the bounded backup rename (ERROR_SHARING_VIOLATION,
; ERROR_LOCK_VIOLATION or ERROR_USER_MAPPED_FILE, or a directory
; ERROR_ACCESS_DENIED backed by typed share-lock proof on the
; installed daemon helper), never on any backup failure alone;
; uninstall only from the
; uninstall section. The Go helper itself performs the name+owner+PID
; checked same-user tree stop; this script never enumerates or kills
; processes by itself. The user data directory
; %LOCALAPPDATA%\dev.werkschaft.desktop (staged daemons, logs, settings), or
; anything outside $INSTDIR, its two shortcuts and its own registry keys,
; is never touched.

Unicode true
ManifestDPIAware true
SetCompressor /SOLID lzma
RequestExecutionLevel user

!macro WS_REQUIRE NAME
  !ifndef ${NAME}
    !error "Define ${NAME} (see scripts/package-win.cjs nsisArgs)"
  !endif
!macroend
!insertmacro WS_REQUIRE SOURCE_DIR
!insertmacro WS_REQUIRE OUTFILE
!insertmacro WS_REQUIRE VERSION
!insertmacro WS_REQUIRE VERSION_NUMERIC
!insertmacro WS_REQUIRE UNINSTALL_LIST
!insertmacro WS_REQUIRE LEGAL_COPYRIGHT

; External signing requires NSIS 3.08 or newer. This compiler hook only
; copies bytes; no signing tool or generated installer is executed here.
!ifdef WS_EXPORT_UNINSTALLER
  !ifdef WS_SIGNED_UNINSTALLER
    !error "Uninstaller export and import are mutually exclusive"
  !endif
  !if ${NSIS_PACKEDVERSION} < 0x03008000
    !error "External uninstaller signing requires NSIS 3.08 or newer"
  !endif
  !uninstfinalize 'copy /B "%1" "${WS_EXPORT_UNINSTALLER}"' = 0
!endif
!ifdef WS_SIGNED_UNINSTALLER
  !if ${NSIS_PACKEDVERSION} < 0x03008000
    !error "External uninstaller signing requires NSIS 3.08 or newer"
  !endif
!endif

!include "MUI2.nsh"
!include "FileFunc.nsh"
!include "LogicLib.nsh"

; Generated owned-entry set (see scripts/package-win.cjs): defines
; WS_OWNED_ENTRIES ACTION, which calls ACTION "<name>" "file|dir"
; "current|legacy|generated" per entry. Included once, at top level, so
; the install and uninstall contexts both expand it.
!include "${UNINSTALL_LIST}"

!define PRODUCTNAME "Werkschaft"
!define BUNDLEID "dev.werkschaft.desktop"
!define AUMID "${BUNDLEID}"
!ifndef MAINBINARYNAME
  !define MAINBINARYNAME "werkschaft-desktop.exe"
!endif
; tauri-bundler's NSIS template names. MANUFACTURER is Tauri's default
; publisher, the identifier's second segment (UNCERTAIN: pin from v0.54.0).
!define MANUFACTURER "werkschaft"
!define UNINSTKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCTNAME}"
!define MANUPRODUCTKEY "Software\${MANUFACTURER}\${PRODUCTNAME}"

; ===========================================================================
; PIN FROM THE REAL v0.54.0 INSTALLER ONCE PUBLISHED.
; Tauri's currentUser NSIS default install directory. The bridge must land
; exactly where 0.54.0 installed, or an update leaves the old app beside the
; new one. A user-chosen directory is still found through InstallDirRegKey.
!define TAURI_INSTDIR "$LOCALAPPDATA\${PRODUCTNAME}"
; ===========================================================================

Name "${PRODUCTNAME}"
OutFile "${OUTFILE}"
InstallDir "${TAURI_INSTDIR}"
InstallDirRegKey HKCU "${MANUPRODUCTKEY}" ""
BrandingText "${PRODUCTNAME} ${VERSION}"

Var PassiveMode
Var UpdateMode
Var RestartApp
Var OptHead
Var LaunchArgs

; Rename-aside transaction state (see the helpers above the Install
; section). One backup directory per install, reserved under $INSTDIR.
Var WSLockPath
Var WSLockHandle
Var WSLockOk
Var WSBackupName
Var WSBackupDir
Var WSStageDir
Var WSReserveOk
Var WSPath
Var WSAttempt
Var WSActionFlag
Var WSBackupFailures
Var WSBackupLockFailures
Var WSBackupAccessFailures
Var WSBackupNonLockFailures
Var WSLockEvidence
Var WSInstallFailures
Var WSRestoreFailures
Var WSValidateFailures
Var WSInstalledCount
Var WSCleanBase
Var WSFailMsg
Var WSMarkerOk
Var WSMarkerTmp
Var WSMarkerPath
Var WSStageSizeFmt
Var WSRollbackFailures
Var WSRollbackName
Var WSCheckPath
Var WSCheckKind
Var WSCheckOk
Var WSCheckErr
Var WSEqA
Var WSEqB
Var WSEqOk
Var WSRenameSrc
Var WSRenameDst
Var WSRenameMax
Var WSRenameOk
Var WSRenameErr
Var WSDeletePath
Var WSDeleteMax
Var WSDeleteOk
Var WSBundleOk
Var WSUninstOk
Var WSCleanRebootOk
Var WSPidFmt
Var WSTickFmt
; Close-running-app diagnostics: last force-close exit/output and last
; process-check exit/output, saved before any clobbering check call so a
; close failure can report them. The check reference caches the one
; localized no-match line learned from a known-absent image filter.
Var WSKillExit
Var WSKillOut
Var WSChkExit
Var WSChkOut
Var WSChkRef
Var WSChkRefOk
Var WSFrameExit
Var WSFrameOut
Var WSFrameOk
Var WSFrameErr
Var WSCloseBatch
Var WSCloseAttempts
Var WSGraceCount
; Daemon recovery helper state: $WSRecoverBinary/$WSRecoverAction in,
; $WSRecoverOk/$WSRecoverExit/$WSRecoverOut out, and the one-shot guard
; for the install locked-file fallback. The helper inherits this
; process's environment, so the wsstate cache resolution (WS_CACHE_HOME
; and friends) matches the invoking updater/installer exactly.
Var WSRecoverBinary
Var WSRecoverAction
Var WSRecoverOk
Var WSRecoverExit
Var WSRecoverOut
Var WSRecoverTried
Var WSDaemonLockOk
Var WSDaemonLockErr
Var WSDaemonLockPath
Var WSDaemonLockHandle

!ifdef ICON_FILE
  !define MUI_ICON "${ICON_FILE}"
  !define MUI_UNICON "${ICON_FILE}"
!endif
!define MUI_ABORTWARNING
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassiveOrUpdate
!insertmacro MUI_PAGE_DIRECTORY
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE InstfilesLeaveOnPassiveAbort
!insertmacro MUI_PAGE_INSTFILES
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassive
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_FUNCTION LaunchApp
!insertmacro MUI_PAGE_FINISH
!ifndef WS_SIGNED_UNINSTALLER
  !insertmacro MUI_UNPAGE_CONFIRM
  !insertmacro MUI_UNPAGE_INSTFILES
!endif
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "Korean"

; --- installer copy (en/ko) -------------------------------------------------
; Every user-facing installer string is one LangString ID defined for both
; languages, so $(ID) follows $LANGUAGE. .onInit leaves $LANGUAGE at the
; stock OS selection unless a well-formed /LANGUAGE=1042|1033 token in the
; pre-/ARGS head overrides it; assigning $LANGUAGE there makes NSIS rerun
; language selection for stock MUI pages and these strings alike, with no
; language picker. Approved Retry/Cancel copy is verbatim; other copy uses
; only Werkschaft / background service / sessions vocabulary. $ variables
; inside a LangString expand at the use site, exactly where they are assigned.
LangString WSLangRunning1 ${LANG_ENGLISH} "Werkschaft is currently running.$\r$\n$\r$\nChoose Retry to close the app window and continue setup (background sessions keep running), or Cancel to stop setup."
LangString WSLangRunning1 ${LANG_KOREAN} "Werkschaft가 실행 중입니다.$\r$\n$\r$\n[다시 시도]를 누르면 열려 있는 Werkschaft 창을 닫고 설치를 계속합니다(실행 중인 백그라운드 세션은 유지됩니다).$\r$\n설치를 중단하려면 [취소]를 누르세요."
LangString WSLangRunningRetry ${LANG_ENGLISH} "Werkschaft is still running.$\r$\n$\r$\nChoose Retry to try closing it again, or Cancel to stop setup."
LangString WSLangRunningRetry ${LANG_KOREAN} "Werkschaft를 아직 닫지 못했습니다.$\r$\n$\r$\n[다시 시도]를 눌러 다시 종료를 시도하거나, [취소]를 눌러 설치를 중단하세요."
LangString WSLangCloseFail ${LANG_ENGLISH} "Could not close Werkschaft. Please close it manually and run the installer again."
LangString WSLangCloseFail ${LANG_KOREAN} "Werkschaft를 종료할 수 없습니다. 열려 있는 창을 직접 닫은 뒤 설치 프로그램을 다시 실행해 주세요."
LangString WSLangRecoverUnconfirmed ${LANG_ENGLISH} "Werkschaft could not confirm that the background service stopped. Locked files are kept and reported."
LangString WSLangRecoverUnconfirmed ${LANG_KOREAN} "백그라운드 서비스가 종료된 것을 확인하지 못했습니다. 잠긴 파일은 유지되고 보고됩니다."
LangString WSLangRunningAbort ${LANG_ENGLISH} "Werkschaft is still running."
LangString WSLangRunningAbort ${LANG_KOREAN} "Werkschaft가 아직 실행 중입니다."
LangString WSLangInstfilesAbort ${LANG_ENGLISH} "Werkschaft: installation failed. The backup copy and the incomplete new files were kept at $WSBackupDir"
LangString WSLangInstfilesAbort ${LANG_KOREAN} "Werkschaft: 설치에 실패했습니다. 백업 복사본과 완료되지 않은 새 파일은 $WSBackupDir에 남겨 두었습니다."
LangString WSLangRetainedCheckPath ${LANG_ENGLISH} "Werkschaft: a locked file could not be removed and was kept at $WSCheckPath"
LangString WSLangRetainedCheckPath ${LANG_KOREAN} "Werkschaft: 잠긴 파일을 제거하지 못해 $WSCheckPath에 남겨 두었습니다."
LangString WSLangRetainedR2 ${LANG_ENGLISH} "Werkschaft: a locked file could not be removed and was kept at $R2"
LangString WSLangRetainedR2 ${LANG_KOREAN} "Werkschaft: 잠긴 파일을 제거하지 못해 $R2에 남겨 두었습니다."
LangString WSLangLockInstall ${LANG_ENGLISH} "Another installer or cleanup is using $INSTDIR\.werkschaft-install.lock, or it is not an empty file. Close the other app and try again. The lock file was kept at $INSTDIR\.werkschaft-install.lock, and your previous version was not changed."
LangString WSLangLockInstall ${LANG_KOREAN} "다른 설치 프로그램이나 정리가 $INSTDIR\.werkschaft-install.lock을(를) 사용 중이거나, 그 파일이 비어 있지 않습니다. 다른 앱을 닫고 다시 시도해 주세요. 잠금 파일은 $INSTDIR\.werkschaft-install.lock에 그대로 두었고, 이전 버전은 변경되지 않았습니다."
LangString WSLangLockUninstall ${LANG_ENGLISH} "Another installer or cleanup is using $INSTDIR\.werkschaft-install.lock, or it is not an empty file. Close the other app and try again. The lock file was kept at $INSTDIR\.werkschaft-install.lock, and Werkschaft was not changed."
LangString WSLangLockUninstall ${LANG_KOREAN} "다른 설치 프로그램이나 정리가 $INSTDIR\.werkschaft-install.lock을(를) 사용 중이거나, 그 파일이 비어 있지 않습니다. 다른 앱을 닫고 다시 시도해 주세요. 잠금 파일은 $INSTDIR\.werkschaft-install.lock에 그대로 두었고, Werkschaft는 변경되지 않았습니다."
LangString WSLangReserveBackup ${LANG_ENGLISH} "Could not create a Werkschaft backup folder under $INSTDIR. Your previous version was not changed."
LangString WSLangReserveBackup ${LANG_KOREAN} "$INSTDIR 아래에 Werkschaft 백업 폴더를 만들 수 없습니다. 이전 버전은 변경되지 않았습니다."
LangString WSLangStagedFail ${LANG_ENGLISH} "Preparing the new version failed. Your previous version was not changed. The incomplete new files were kept at $WSBackupDir"
LangString WSLangStagedFail ${LANG_KOREAN} "새 버전을 준비하는 데 실패했습니다. 이전 버전은 변경되지 않았습니다. 완료되지 않은 새 파일은 $WSBackupDir에 남겨 두었습니다."
LangString WSLangBackupFailIncomplete ${LANG_ENGLISH} "Saving a backup of the previous version failed, and the previous version could not be fully restored. The backup copy was kept at $WSBackupDir"
LangString WSLangBackupFailIncomplete ${LANG_KOREAN} "이전 버전의 백업을 저장하지 못했고, 이전 버전을 완전히 복원하지 못했습니다. 백업 복사본은 $WSBackupDir에 남겨 두었습니다."
LangString WSLangBackupFailRestored ${LANG_ENGLISH} "Saving a backup of the previous version failed. The previous version was restored. The incomplete new files were kept at $WSBackupDir"
LangString WSLangBackupFailRestored ${LANG_KOREAN} "이전 버전의 백업을 저장하지 못했습니다. 이전 버전은 복원되었습니다. 완료되지 않은 새 파일은 $WSBackupDir에 남겨 두었습니다."
LangString WSLangRollbackIncomplete ${LANG_ENGLISH} "Installing the new version failed, and the previous version could not be fully restored. The backup copy was kept at $WSBackupDir"
LangString WSLangRollbackIncomplete ${LANG_KOREAN} "새 버전을 설치하는 데 실패했고, 이전 버전을 완전히 복원하지 못했습니다. 백업 복사본은 $WSBackupDir에 남겨 두었습니다."
LangString WSLangRollbackRestoredStaging ${LANG_ENGLISH} "Installing the new version failed. The previous version was restored. The incomplete new files were kept at $WSBackupDir"
LangString WSLangRollbackRestoredStaging ${LANG_KOREAN} "새 버전을 설치하는 데 실패했습니다. 이전 버전은 복원되었습니다. 완료되지 않은 새 파일은 $WSBackupDir에 남겨 두었습니다."
LangString WSLangRollbackRestored ${LANG_ENGLISH} "Installing the new version failed. The previous version was restored."
LangString WSLangRollbackRestored ${LANG_KOREAN} "새 버전을 설치하는 데 실패했습니다. 이전 버전은 복원되었습니다."

VIProductVersion "${VERSION_NUMERIC}"
VIAddVersionKey "ProductName" "${PRODUCTNAME}"
VIAddVersionKey "FileDescription" "${PRODUCTNAME} installer"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "CompanyName" "Werkschaft"
VIAddVersionKey "InternalName" "Werkschaft-setup"
VIAddVersionKey "OriginalFilename" "Werkschaft-win32-x64-setup.exe"
VIAddVersionKey "LegalCopyright" "${LEGAL_COPYRIGHT}"

; --- command line -----------------------------------------------------------

; Stack in: " <parameters>". Sets $OptHead (the flags before /ARGS) and
; $LaunchArgs (everything after "/ARGS ", verbatim, already argv-quoted by
; the updater), so an app argument can never read as an installer flag.
Function SplitArguments
  Exch $0
  Push $1
  Push $2
  Push $3
  StrCpy $OptHead $0
  StrCpy $LaunchArgs ""
  StrLen $1 $0
  StrCpy $2 0
  ${While} $2 < $1
    StrCpy $3 $0 6 $2
    ${If} $3 == " /ARGS"
      IntOp $3 $2 + 6
      StrCpy $3 $0 1 $3
      ${If} $3 == ""
      ${OrIf} $3 == " "
        StrCpy $OptHead $0 $2
        IntOp $3 $2 + 7
        StrCpy $LaunchArgs $0 "" $3
        ${Break}
      ${EndIf}
    ${EndIf}
    IntOp $2 $2 + 1
  ${EndWhile}
  Pop $3
  Pop $2
  Pop $1
  Pop $0
FunctionEnd

Function .onInit
  StrCpy $PassiveMode 0
  StrCpy $UpdateMode 0
  StrCpy $RestartApp 0
  ${GetParameters} $0
  Push " $0"
  Call SplitArguments
  ClearErrors
  ${GetOptions} $OptHead "/P" $1
  ${IfNot} ${Errors}
    StrCpy $PassiveMode 1
  ${EndIf}
  ClearErrors
  ${GetOptions} $OptHead "/UPDATE" $1
  ${IfNot} ${Errors}
    StrCpy $UpdateMode 1
  ${EndIf}
  ClearErrors
  ${GetOptions} $OptHead "/R" $1
  ${IfNot} ${Errors}
    StrCpy $RestartApp 1
  ${EndIf}
  ; Installer language: leave $LANGUAGE at the stock OS selection unless
  ; a well-formed /LANGUAGE=<lcid> token in the head ($OptHead, before
  ; /ARGS) overrides it. A token is well-formed only when it starts at the
  ; head start or after a space AND its four-digit value ends at a space
  ; or the head end, so an arbitrary flag merely containing /LANGUAGE=
  ; (e.g. /X/LANGUAGE=1042 or /LANGUAGE=10421) never counts. Only 1042
  ; (Korean) and 1033 (English) are accepted; anything else leaves the OS
  ; selection untouched. Assigning $LANGUAGE here makes NSIS rerun
  ; language selection, so stock MUI pages follow it as well as the
  ; LangStrings below; a passive /P run needs no picker because the
  ; updater always sends one.
  StrLen $1 $OptHead
  StrCpy $2 0
  ${While} $2 < $1
    StrCpy $3 $OptHead 10 $2
    ${If} $3 == "/LANGUAGE="
      StrCpy $0 ""
      ${If} $2 > 0
        IntOp $3 $2 - 1
        StrCpy $0 $OptHead 1 $3
      ${EndIf}
      ${If} $0 == ""
      ${OrIf} $0 == " "
        IntOp $3 $2 + 10
        StrCpy $3 $OptHead 4 $3
        IntOp $0 $2 + 14
        StrCpy $0 $OptHead 1 $0
        ${If} $0 == ""
        ${OrIf} $0 == " "
          ${If} $3 == "1042"
            StrCpy $LANGUAGE ${LANG_KOREAN}
          ${Else}
            ${If} $3 == "1033"
              StrCpy $LANGUAGE ${LANG_ENGLISH}
            ${EndIf}
          ${EndIf}
        ${EndIf}
        ${Break}
      ${EndIf}
    ${EndIf}
    IntOp $2 $2 + 1
  ${EndWhile}
  ${If} $PassiveMode = 1
    SetAutoClose true
  ${EndIf}
FunctionEnd

Function SkipIfPassive
  ${If} $PassiveMode = 1
    Abort
  ${EndIf}
FunctionEnd

Function SkipIfPassiveOrUpdate
  ${If} $PassiveMode = 1
  ${OrIf} $UpdateMode = 1
    Abort
  ${EndIf}
FunctionEnd

; A fatal engine error (a File/decompression failure) aborts the section
; without running the script that follows it, so ws_fail_release never
; runs. On abort the instfiles page does not auto-close - passive mode
; would sit on its Cancel button - so this LEAVE hook reports and quits
; instead, but only when the abort flag is set in passive mode. Success
; and interactive aborts return untouched, and silent /S installs have
; no instfiles page to call it. Quit exits the process: the lock
; handle's delete disposition (set when the lock was acquired) then
; deletes the lock file on close, so no release call precedes the Quit -
; and no relaunch can follow a failure (.onInstSuccess runs only on
; success).
Function InstfilesLeaveOnPassiveAbort
  IfAbort ws_instfiles_abort
  Return
  ws_instfiles_abort:
  ${If} $PassiveMode = 1
    DetailPrint $(WSLangInstfilesAbort)
    SetErrorLevel 2
    Quit
  ${EndIf}
FunctionEnd

; Runs unelevated (RequestExecutionLevel user), so the app starts as the user.
Function LaunchApp
  Exec '"$INSTDIR\${MAINBINARYNAME}" $LaunchArgs'
FunctionEnd

; /R restarts only after a passive or silent install; the GUI finish page has
; its own run checkbox (tauri-bundler's behaviour).
Function .onInstSuccess
  ${If} $RestartApp = 1
    ${If} ${Silent}
    ${OrIf} $PassiveMode = 1
      Call LaunchApp
    ${EndIf}
  ${EndIf}
FunctionEnd

; --- running app ------------------------------------------------------------

; The updater starts this installer and then quits, so first wait for that.
; Anything still running is closed by image name only, never as a tree:
; the daemon may be a child of the shell and must survive the update.
; A bounded process command pushes one combined output string and then
; its exit token above the caller's sentinel. WSReadExecFrame is called
; immediately after such a command and is the only reader of that frame:
; it preserves the plugin error flag before clearing errors, accepts
; only exit-token/output/sentinel in that exact shape, drains any extra
; fields to the sentinel, and restores a balanced stack. A missing exit
; token, a missing output, extra fields, stack underflow, or a plugin
; error leaves WSFrameOk = 0, so a malformed frame can never be read as
; a successful command result.
; AppRunning returns $R9 = 0 only on confirmed absence, 1 when running
; and 2 when unknown (any command, spawn, timeout or malformed-output
; failure), so detection can never fail open into live-app mutation.
; Absence is proven against a cached reference: the single localized
; no-match line learned, on first use, from a separately checked query
; for a known-absent image name, so no locale wording is assumed. The
; reference is the CRLF-trimmed known-absent output only when it is one
; non-empty, non-CSV line containing real text.
; All process commands below run through one non-pipeline
; "$SYSDIR\cmd.exe" /D /S /C wrapper under nsExec /OEM. When Node/libuv
; launches this installer (the in-app updater), nsExec's GetStartupInfo
; retains lpReserved2, so a directly exec'd tasklist/taskkill inherits
; the CRT descriptor table: its stdout/stderr leak to the parent's
; inherited descriptors and ExecToStack stays empty, /OEM alone
; notwithstanding. cmd.exe gives its child fresh pipe handles and
; returns the child's real exit code, so captured output (Korean
; no-match text included, in the console codepage /OEM selects) and
; the exit token both land on the ExecToStack frame.
!macro APP_PROCESS_FUNCTIONS UN
Function ${UN}WSReadExecFrame
  ${If} ${Errors}
    StrCpy $WSFrameErr 1
  ${Else}
    StrCpy $WSFrameErr 0
  ${EndIf}
  ; The exit token is already on top of the NSIS data stack at entry.
  StrCpy $WSFrameOk 0
  StrCpy $WSFrameExit ""
  StrCpy $WSFrameOut ""
  ClearErrors
  Pop $3
  ${If} ${Errors}
    Goto ws_frame_ret
  ${EndIf}
  ${If} $3 == "__WS_SENTINEL__"
    Goto ws_frame_ret
  ${EndIf}
  StrCpy $WSFrameExit $3
  ClearErrors
  Pop $3
  ${If} ${Errors}
    Goto ws_frame_ret
  ${EndIf}
  ${If} $3 == "__WS_SENTINEL__"
    Goto ws_frame_ret
  ${EndIf}
  StrCpy $WSFrameOut $3
  ClearErrors
  Pop $3
  ${If} ${Errors}
    Goto ws_frame_ret
  ${EndIf}
  ${If} $3 != "__WS_SENTINEL__"
    ws_frame_drain:
    ClearErrors
    Pop $3
    ${If} ${Errors}
      Goto ws_frame_ret
    ${EndIf}
    StrCmp $3 "__WS_SENTINEL__" ws_frame_ret
    Goto ws_frame_drain
  ${EndIf}
  ${If} $WSFrameErr = 0
  ${AndIf} $WSFrameExit != ""
    StrCpy $WSFrameOk 1
  ${EndIf}
  ws_frame_ret:
FunctionEnd

Function ${UN}AppRunning
  StrCpy $R9 2
  StrCpy $WSChkExit ""
  StrCpy $WSChkOut ""
  ${If} $WSChkRefOk != "1"
    StrCpy $WSChkRefOk 0
    Push "__WS_SENTINEL__"
    ClearErrors
    nsExec::ExecToStack /OEM /TIMEOUT=5000 '"$SYSDIR\cmd.exe" /D /S /C ""$SYSDIR\tasklist.exe" /FO CSV /NH /FI "IMAGENAME eq __ws_no_such_image_7c41d9e2__.exe""'
    Call ${UN}WSReadExecFrame
    StrCpy $WSChkExit $WSFrameExit
    StrCpy $WSChkOut $WSFrameOut
    ${If} $WSFrameOk = 1
    ${AndIf} $WSFrameExit == "0"
      StrCpy $0 $WSFrameOut
      ${While} $0 != ""
        StrCpy $1 $0 1
        ${If} $1 == "$\r"
        ${OrIf} $1 == "$\n"
          StrLen $2 $0
          IntOp $2 $2 - 1
          StrCpy $0 $0 $2 1
        ${Else}
          ${Break}
        ${EndIf}
      ${EndWhile}
      ${While} $0 != ""
        StrLen $2 $0
        IntOp $2 $2 - 1
        StrCpy $1 $0 1 $2
        ${If} $1 == "$\r"
        ${OrIf} $1 == "$\n"
          StrCpy $0 $0 $2
        ${Else}
          ${Break}
        ${EndIf}
      ${EndWhile}
      StrCpy $1 0
      StrCpy $2 0
      StrCpy $3 0
      StrLen $4 $0
      ${While} $1 < $4
        StrCpy $5 $0 1 $1
        ${If} $5 == "$\r"
        ${OrIf} $5 == "$\n"
          StrCpy $2 1
        ${EndIf}
        ${If} $5 != " "
        ${AndIf} $5 != "$\t"
        ${AndIf} $5 != "$\r"
        ${AndIf} $5 != "$\n"
          StrCpy $3 1
        ${EndIf}
        IntOp $1 $1 + 1
      ${EndWhile}
      StrCpy $5 $0 1
      StrCpy $4 0
      StrCmp $5 '"' ws_chk_ref_csv
      Goto ws_chk_ref_gate
      ws_chk_ref_csv:
      StrCpy $4 1
      ws_chk_ref_gate:
      ${If} $0 != ""
      ${AndIf} $4 = 0
      ${AndIf} $2 = 0
      ${AndIf} $3 = 1
        StrCpy $WSChkRef $0
        StrCpy $WSChkRefOk 1
      ${EndIf}
    ${EndIf}
  ${EndIf}
  Push "__WS_SENTINEL__"
  ClearErrors
  nsExec::ExecToStack /OEM /TIMEOUT=5000 '"$SYSDIR\cmd.exe" /D /S /C ""$SYSDIR\tasklist.exe" /FO CSV /NH /FI "IMAGENAME eq ${MAINBINARYNAME}""'
  Call ${UN}WSReadExecFrame
  StrCpy $WSChkExit $WSFrameExit
  StrCpy $WSChkOut $WSFrameOut
  ${If} $WSFrameOk = 1
  ${AndIf} $WSFrameExit == "0"
    StrCpy $0 $WSFrameOut
    ${While} $0 != ""
      StrCpy $1 $0 1
      ${If} $1 == "$\r"
      ${OrIf} $1 == "$\n"
        StrLen $2 $0
        IntOp $2 $2 - 1
        StrCpy $0 $0 $2 1
      ${Else}
        ${Break}
      ${EndIf}
    ${EndWhile}
    ${While} $0 != ""
      StrLen $2 $0
      IntOp $2 $2 - 1
      StrCpy $1 $0 1 $2
      ${If} $1 == "$\r"
      ${OrIf} $1 == "$\n"
        StrCpy $0 $0 $2
      ${Else}
        ${Break}
      ${EndIf}
    ${EndWhile}
    StrLen $1 '"${MAINBINARYNAME}","'
    StrCpy $2 $0 $1
    StrCmp $2 '"${MAINBINARYNAME}","' ws_chk_running
    ${If} $WSChkRefOk == "1"
      StrCmpS $0 $WSChkRef 0 ws_chk_done
      StrCpy $R9 0
    ${EndIf}
    Goto ws_chk_done
    ws_chk_running:
    StrCpy $R9 1
    ws_chk_done:
  ${EndIf}
FunctionEnd

Function ${UN}WSWriteCloseLog
  ${If} ${Silent}
    StrCpy $R1 "silent"
  ${Else}
    ${If} $PassiveMode = 1
      StrCpy $R1 "passive"
    ${Else}
      StrCpy $R1 "interactive"
    ${EndIf}
  ${EndIf}
  ClearErrors
  FileOpen $R0 "$TEMP\werkschaft-install-close.log" w
  ${IfNot} ${Errors}
    StrCpy $R2 $WSKillOut 1024
    FileWrite $R0 "image=${MAINBINARYNAME}$\r$\n"
    FileWrite $R0 "mode=$R1$\r$\n"
    FileWrite $R0 "grace=$WSGraceCount$\r$\n"
    FileWrite $R0 "kill_attempts=$WSCloseAttempts$\r$\n"
    FileWrite $R0 "retry_used=$WSCloseBatch$\r$\n"
    FileWrite $R0 "kill_exit=$WSKillExit$\r$\n"
    FileWrite $R0 "kill_output=$R2$\r$\n"
    StrCpy $R2 $WSChkOut 1024
    FileWrite $R0 "chk_exit=$WSChkExit$\r$\n"
    FileWrite $R0 "chk_output=$R2$\r$\n"
    FileClose $R0
  ${EndIf}
  ClearErrors
FunctionEnd

Function ${UN}CloseRunningApp
  StrCpy $R6 0
  StrCpy $WSGraceCount 0
  StrCpy $WSCloseBatch 0
  StrCpy $WSCloseAttempts 0
  StrCpy $WSKillExit ""
  StrCpy $WSKillOut ""
  StrCpy $WSChkExit ""
  StrCpy $WSChkOut ""
  ${Do}
    Call ${UN}AppRunning
    ${If} $R9 = 0
      Goto closed
    ${EndIf}
    ${If} $R6 >= 20
      ${Break}
    ${EndIf}
    Sleep 500
    IntOp $R6 $R6 + 1
  ${Loop}
  StrCpy $WSGraceCount $R6
  ${If} ${Silent}
  ${OrIf} $PassiveMode = 1
    Goto ws_close_kill
  ${EndIf}
  StrCpy $WSFailMsg $(WSLangRunning1)
  Goto ws_close_prompt
  ws_close_prompt:
  MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$WSFailMsg" /SD IDCANCEL IDRETRY ws_close_retry IDCANCEL ws_close_cancel
  ws_close_cancel:
  Abort $(WSLangRunningAbort)
  ws_close_retry:
  ws_close_kill:
  StrCpy $R6 0
  ${Do}
    Push "__WS_SENTINEL__"
    ClearErrors
    nsExec::ExecToStack /OEM /TIMEOUT=10000 '"$SYSDIR\cmd.exe" /D /S /C ""$SYSDIR\taskkill.exe" /F /IM ${MAINBINARYNAME}"'
    Call ${UN}WSReadExecFrame
    StrCpy $WSKillExit $WSFrameExit
    StrCpy $WSKillOut $WSFrameOut
    Sleep 1000
    Call ${UN}AppRunning
    ${If} $R9 = 0
      Goto closed
    ${EndIf}
    IntOp $R6 $R6 + 1
    IntOp $WSCloseAttempts $WSCloseAttempts + 1
  ${LoopUntil} $R6 >= 20
  ${If} $WSCloseBatch = 0
    ${IfNot} ${Silent}
    ${AndIf} $PassiveMode <> 1
      Call ${UN}WSWriteCloseLog
      StrCpy $WSCloseBatch 1
      StrCpy $WSFailMsg $(WSLangRunningRetry)
      Goto ws_close_prompt
    ${EndIf}
  ${EndIf}
  Call ${UN}WSWriteCloseLog
  StrCpy $WSFailMsg $(WSLangCloseFail)
  ${If} $PassiveMode = 1
    DetailPrint "$WSFailMsg"
    SetErrorLevel 2
    Quit
  ${EndIf}
  Abort "$WSFailMsg"
  closed:
FunctionEnd

; The vetted bundled recovery helper (resources\daemon\ws-mcp.exe):
; run it with exactly one explicit --action and read its one JSON
; stdout line through the same exec frame as the checks above.
; $WSRecoverBinary/$WSRecoverAction in; $WSRecoverOk = 1 only on a
; well-formed frame whose exit token is "0". An absent binary, a spawn
; or timeout failure, or a nonzero helper exit (which reports refused
; survivors in its JSON) all leave $WSRecoverOk = 0, and the caller
; keeps its previous fail-safe path. This script never enumerates,
; checks or kills daemon processes itself: name+owner+PID tree
; decisions belong to the Go helper alone.
Function ${UN}WSDaemonRecover
  StrCpy $WSRecoverOk 0
  StrCpy $WSRecoverExit ""
  StrCpy $WSRecoverOut ""
  ${If} $WSRecoverBinary != ""
  ${AndIf} ${FileExists} "$WSRecoverBinary"
    Push "__WS_SENTINEL__"
    ClearErrors
    nsExec::ExecToStack /OEM /TIMEOUT=90000 '"$SYSDIR\cmd.exe" /D /S /C ""$WSRecoverBinary" daemon-recover --action=$WSRecoverAction"'
    Call ${UN}WSReadExecFrame
    StrCpy $WSRecoverExit $WSFrameExit
    StrCpy $WSRecoverOut $WSFrameOut
    ${If} $WSFrameOk = 1
    ${AndIf} $WSFrameExit == "0"
      StrCpy $WSRecoverOk 1
    ${EndIf}
  ${EndIf}
FunctionEnd
!macroend
!insertmacro APP_PROCESS_FUNCTIONS ""
!ifndef WS_SIGNED_UNINSTALLER
  !insertmacro APP_PROCESS_FUNCTIONS "un."
!endif

; --- shortcuts --------------------------------------------------------------

; System.AppUserModel.ID on a .lnk through IShellLinkW / IPersistFile /
; IPropertyStore (32-bit installer: PROPVARIANT is 16 bytes, VT_LPWSTR = 31).
!define WS_CLSID_ShellLink "{00021401-0000-0000-C000-000000000046}"
!define WS_IID_IShellLinkW "{000214F9-0000-0000-C000-000000000046}"
!define WS_IID_IPersistFile "{0000010b-0000-0000-C000-000000000046}"
!define WS_IID_IPropertyStore "{886D8EEB-8CF2-4446-8D02-CDBA1DBDCF99}"
!define WS_FMTID_AppUserModel "{9F4C2855-9F79-4B39-A8D0-E1D42DE1D5F3}"
!define WS_PID_AppUserModel_ID 5

!macro SetLnkAppUserModelId SHORTCUT
  Push $0
  Push $1
  Push $2
  Push $3
  Push $4
  Push $5
  Push $6
  System::Call 'ole32::CoCreateInstance(g "${WS_CLSID_ShellLink}", p 0, i 1, g "${WS_IID_IShellLinkW}", *p .r1) i .r0'
  ${If} $0 = 0
    System::Call '$1->0(g "${WS_IID_IPersistFile}", *p .r2) i .r0'
    ${If} $0 = 0
      System::Call '$2->5(w "${SHORTCUT}", i 2) i .r0'
      ${If} $0 = 0
        System::Call '$1->0(g "${WS_IID_IPropertyStore}", *p .r3) i .r0'
        ${If} $0 = 0
          System::Call '*(&g16 "${WS_FMTID_AppUserModel}", i ${WS_PID_AppUserModel_ID}) p .r4'
          System::Call '*(&w64 "${AUMID}") p .r5'
          System::Call '*(&i2 31, &i2 0, &i2 0, &i2 0, p r5, p 0) p .r6'
          System::Call '$3->6(p r4, p r6) i .r0'
          ${If} $0 = 0
            System::Call '$3->7() i .r0'
          ${EndIf}
          System::Free $6
          System::Free $5
          System::Free $4
          System::Call '$3->2()'
          System::Call '$2->6(w "${SHORTCUT}", i 1) i .r0'
        ${EndIf}
      ${EndIf}
      System::Call '$2->2()'
    ${EndIf}
    System::Call '$1->2()'
  ${EndIf}
  Pop $6
  Pop $5
  Pop $4
  Pop $3
  Pop $2
  Pop $1
  Pop $0
!macroend

!macro CreateAppShortcut LINK
  CreateShortcut "${LINK}" "$INSTDIR\${MAINBINARYNAME}" "" "$INSTDIR\resources\app\icons\icon.ico" 0
  !insertmacro SetLnkAppUserModelId "${LINK}"
!macroend

; --- rename-aside transaction --------------------------------------------
;
; Layout inside $INSTDIR (nothing is ever touched outside it):
;   .werkschaft-install.lock       exclusion lock, held across mutation
;   .old-<pid>-<tick>-<counter>\   one reserved backup per transaction
;     .stage\                      staged new payload, absent at commit
;     .werkschaft-committed        commit marker, written last (see below)
;     <moved-aside owned entries>  the only recoverable prior payload
;
; Only entries from WS_OWNED_ENTRIES are moved, installed, restored or
; cleaned. A top-level entry that is a reparse point, or whose type does
; not match the generated kind, is never followed or mutated. Unknown
; children of $INSTDIR and of a backup directory are always preserved.
; The action macros below take wrapper parameters (NAME KIND SOURCE)
; and report through the WS* failure counters. Typed checks, renames
; and deletes go through the shared helpers above (one definition per
; context, except the installer-only rename retry and daemon-lock
; probe: the uninstaller
; never renames, and an unused un.WSRenameRetry would warn), which
; preserve the registers they use, so the thin
; wrappers need no register save/restore of their own. Bounded loops
; open with a nested ${Break} guard: ${While} followed by ${AndIf} is
; invalid in LogicLib.

!macro WS_COMMON_HELPERS UN
Function ${UN}WSCheckTyped
  Push $0
  Push $1
  StrCpy $WSCheckOk 0
  StrCpy $WSCheckErr 0
  System::Call 'kernel32::GetFileAttributesW(w "$WSCheckPath") i .r0 ?e'
  Pop $WSCheckErr
  ${If} $0 != "-1"
    StrCpy $WSCheckErr 0
    IntOp $1 $0 & 1024
    ${If} $1 = 0
      IntOp $1 $0 & 16
      ${If} $WSCheckKind == "dir"
        ${If} $1 != 0
          StrCpy $WSCheckOk 1
        ${EndIf}
      ${Else}
        ${If} $WSCheckKind == "file"
          ${If} $1 = 0
            StrCpy $WSCheckOk 1
          ${EndIf}
        ${Else}
          StrCpy $WSCheckOk 1
        ${EndIf}
      ${EndIf}
    ${EndIf}
  ${EndIf}
  Pop $1
  Pop $0
FunctionEnd

; Case-sensitive exact equality ($WSEqA/$WSEqB in, $WSEqOk out) via
; the native StrCmpS instruction (plain StrCmp is case-insensitive).
; The operands are compared as runtime strings, so arbitrary file
; bytes are never interpolated into a System::Call argument string.
Function ${UN}WSExactEqual
  Push $0
  StrCpy $WSEqOk 0
  StrCmpS $WSEqA $WSEqB ws_exact_equal_match
  Goto ws_exact_equal_done
  ws_exact_equal_match:
  StrCpy $WSEqOk 1
  ws_exact_equal_done:
  Pop $0
FunctionEnd

; Bounded rename retry: $WSRenameSrc/$WSRenameDst/$WSRenameMax in,
; $WSRenameOk and the last attempt's Win32 error $WSRenameErr out.
; MoveFileW without REPLACE_EXISTING preserves the no-overwrite
; semantics the typed callers rely on (a present destination always
; fails), and the ?e error is popped immediately so callers can
; classify the failure instead of guessing. Installer-only: the
; uninstaller never renames.
!if "${UN}" == ""
Function ${UN}WSRenameRetry
  Push $0
  Push $1
  StrCpy $WSRenameOk 0
  StrCpy $WSRenameErr 0
  StrCpy $1 0
  ${While} $1 < $WSRenameMax
    ${If} $WSRenameOk = 1
      ${Break}
    ${EndIf}
    ClearErrors
    System::Call 'kernel32::MoveFileW(w "$WSRenameSrc", w "$WSRenameDst") i .r0 ?e'
    Pop $WSRenameErr
    ${If} $0 != 0
      StrCpy $WSRenameOk 1
      StrCpy $WSRenameErr 0
    ${Else}
      Sleep 250
      IntOp $1 $1 + 1
    ${EndIf}
  ${EndWhile}
  Pop $1
  Pop $0
FunctionEnd

; Explicit share-lock proof on the installed daemon helper, for the
; one ambiguous backup outcome: renaming the resources directory
; fails with ERROR_ACCESS_DENIED (5) while a running ws-mcp.exe in
; that subtree blocks the directory rename. A directory-level 5 is
; never lock evidence by itself (an ACL denies exactly the same
; way), so the caller may act on it only when this probe proves a
; real lock on the typed installed file: resources, daemon and
; ws-mcp.exe must each pass the typed non-reparse check (any
; failure, absence or unknown denies proof), and a share-mode-0
; CreateFileW OPEN_EXISTING probe must fail with an actual sharing
; or lock violation (32/33/1224). A successful probe is closed
; untouched and proves no lock; any other probe error (including
; access denied from an ACL) denies proof. Read-only: nothing is
; created, truncated or moved. Installer-only.
Function ${UN}WSCheckDaemonLock
  Push $0
  Push $1
  StrCpy $WSDaemonLockOk 0
  StrCpy $WSDaemonLockErr 0
  StrCpy $WSDaemonLockHandle ""
  StrCpy $WSDaemonLockPath "$INSTDIR\resources\daemon\ws-mcp.exe"
  StrCpy $WSCheckPath "$INSTDIR\resources"
  StrCpy $WSCheckKind "dir"
  Call WSCheckTyped
  ${If} $WSCheckOk = 1
    StrCpy $WSCheckPath "$INSTDIR\resources\daemon"
    StrCpy $WSCheckKind "dir"
    Call WSCheckTyped
    ${If} $WSCheckOk = 1
      StrCpy $WSCheckPath $WSDaemonLockPath
      StrCpy $WSCheckKind "file"
      Call WSCheckTyped
      ${If} $WSCheckOk = 1
        ; FILE_READ_DATA (1), share mode 0, OPEN_EXISTING (3),
        ; FILE_FLAG_OPEN_REPARSE_POINT|FILE_ATTRIBUTE_NORMAL
        ; (0x00200080): a share-locked running image refuses the
        ; share-mode-0 open with 32 while an unlocked file opens
        ; and is closed again below.
        ClearErrors
        System::Call 'kernel32::CreateFileW(w "$WSDaemonLockPath", i 1, i 0, p 0, i 3, i 2097280, p 0) p .r0 ?e'
        Pop $WSDaemonLockErr
        ${If} $0 == "-1"
        ${OrIf} $0 == "4294967295"
        ${OrIf} $0 == "0"
          ${If} $WSDaemonLockErr == "32"
          ${OrIf} $WSDaemonLockErr == "33"
          ${OrIf} $WSDaemonLockErr == "1224"
            StrCpy $WSDaemonLockOk 1
          ${EndIf}
        ${Else}
          StrCpy $WSDaemonLockHandle $0
          System::Call 'kernel32::CloseHandle(p $WSDaemonLockHandle) i .r1'
          StrCpy $WSDaemonLockHandle ""
        ${EndIf}
      ${EndIf}
    ${EndIf}
  ${EndIf}
  Pop $1
  Pop $0
FunctionEnd
!endif

; Bounded file delete retry: $WSDeletePath/$WSDeleteMax in, $WSDeleteOk out.
Function ${UN}WSDeleteRetry
  Push $1
  StrCpy $WSDeleteOk 0
  StrCpy $1 0
  ${While} $1 < $WSDeleteMax
    ${If} $WSDeleteOk = 1
      ${Break}
    ${EndIf}
    ClearErrors
    Delete "$WSDeletePath"
    ${IfNot} ${Errors}
      StrCpy $WSDeleteOk 1
    ${Else}
      Sleep 100
      IntOp $1 $1 + 1
    ${EndIf}
  ${EndWhile}
  Pop $1
FunctionEnd
!macroend
!insertmacro WS_COMMON_HELPERS ""
!ifndef WS_SIGNED_UNINSTALLER
  !insertmacro WS_COMMON_HELPERS "un."
!endif

; Write the staged bundle-type marker "nsis" with bounded retry and an
; exact read-back (FileOpen/FileWrite/FileRead/FileClose errors checked).
; $WSBundleOk out. Installer context only.
Function WSWriteStagedBundleType
  Push $R0
  Push $R1
  Push $R9
  StrCpy $WSBundleOk 0
  StrCpy $WSAttempt 0
  ${While} $WSAttempt < 6
    ${If} $WSBundleOk = 1
      ${Break}
    ${EndIf}
    StrCpy $R9 1
    ClearErrors
    FileOpen $R0 "$WSStageDir\resources\bundle-type" w
    ${If} ${Errors}
      StrCpy $R9 0
    ${EndIf}
    ${If} $R9 = 1
      ClearErrors
      FileWrite $R0 "nsis"
      ${If} ${Errors}
        StrCpy $R9 0
      ${EndIf}
      ClearErrors
      FileClose $R0
      ${If} ${Errors}
        StrCpy $R9 0
      ${EndIf}
    ${EndIf}
    ${If} $R9 = 1
      ClearErrors
      FileOpen $R0 "$WSStageDir\resources\bundle-type" r
      ${If} ${Errors}
        StrCpy $R9 0
      ${Else}
        ClearErrors
        FileRead $R0 $R1
        ${If} ${Errors}
          StrCpy $R9 0
        ${EndIf}
        FileClose $R0
        ${If} $R9 = 1
          StrCpy $WSEqA $R1
          StrCpy $WSEqB "nsis"
          Call WSExactEqual
          ${If} $WSEqOk != 1
            StrCpy $R9 0
          ${EndIf}
        ${EndIf}
      ${EndIf}
    ${EndIf}
    ${If} $R9 = 1
      StrCpy $WSBundleOk 1
    ${Else}
      Sleep 250
      IntOp $WSAttempt $WSAttempt + 1
    ${EndIf}
  ${EndWhile}
  Pop $R9
  Pop $R1
  Pop $R0
FunctionEnd

; Backup pass: move one existing owned entry aside into $WSBackupDir.
; Absent (err 2/3) is a no-op. Every other failure also increments
; $WSBackupNonLockFailures unless the bounded rename itself proved
; a lock: its final MoveFileW error is a sharing/lock violation
; (32/33/1224, counted in $WSBackupLockFailures), or - only for the
; resources directory, whose rename a running daemon in its subtree
; blocks with ERROR_ACCESS_DENIED (5) - a candidate counted in
; $WSBackupAccessFailures for the typed daemon-file proof in the
; Install section. A typed-check failure (reparse point, type
; mismatch, ACL) is never lock evidence.
!macro WS_BACKUP_ONE NAME KIND SOURCE
  StrCpy $WSCheckPath "$INSTDIR\${NAME}"
  StrCpy $WSCheckKind "${KIND}"
  Call WSCheckTyped
  ${If} $WSCheckOk = 1
    StrCpy $WSRenameSrc $WSCheckPath
    StrCpy $WSRenameDst "$WSBackupDir\${NAME}"
    StrCpy $WSRenameMax 12
    Call WSRenameRetry
    ${If} $WSRenameOk != 1
      IntOp $WSBackupFailures $WSBackupFailures + 1
      ${If} $WSRenameErr == "32"
      ${OrIf} $WSRenameErr == "33"
      ${OrIf} $WSRenameErr == "1224"
        IntOp $WSBackupLockFailures $WSBackupLockFailures + 1
      ${Else}
        ${If} $WSRenameErr == "5"
        ${AndIf} "${KIND}" == "dir"
        ${AndIf} "${NAME}" == "resources"
          IntOp $WSBackupAccessFailures $WSBackupAccessFailures + 1
        ${Else}
          IntOp $WSBackupNonLockFailures $WSBackupNonLockFailures + 1
        ${EndIf}
      ${EndIf}
    ${EndIf}
  ${Else}
    ${If} $WSCheckErr != "2"
    ${AndIf} $WSCheckErr != "3"
      IntOp $WSBackupFailures $WSBackupFailures + 1
      IntOp $WSBackupNonLockFailures $WSBackupNonLockFailures + 1
    ${EndIf}
  ${EndIf}
!macroend

; Staging validation: the staged copy must exist with the generated
; type and must not be a reparse point. Legacy entries ship nothing.
!macro WS_VALIDATE_STAGED NAME KIND SOURCE
  ${If} "${SOURCE}" != "legacy"
    StrCpy $WSCheckPath "$WSStageDir\${NAME}"
    StrCpy $WSCheckKind "${KIND}"
    Call WSCheckTyped
    ${If} $WSCheckOk != 1
      IntOp $WSValidateFailures $WSValidateFailures + 1
    ${EndIf}
  ${EndIf}
!macroend

; Install pass: move one validated staged entry into $INSTDIR. Every
; successful move pushes the entry name on the stack (and bumps
; $WSInstalledCount) so rollback moves exactly those names back.
!macro WS_INSTALL_ONE NAME KIND SOURCE
  StrCpy $WSActionFlag 0
  ${If} "${SOURCE}" != "legacy"
    StrCpy $WSCheckPath "$WSStageDir\${NAME}"
    StrCpy $WSCheckKind "${KIND}"
    Call WSCheckTyped
    ${If} $WSCheckOk = 1
      StrCpy $WSPath "$INSTDIR\${NAME}"
      ${If} ${FileExists} "$WSPath"
      ${Else}
        StrCpy $WSRenameSrc $WSCheckPath
        StrCpy $WSRenameDst "$WSPath"
        StrCpy $WSRenameMax 12
        Call WSRenameRetry
        ${If} $WSRenameOk = 1
          StrCpy $WSActionFlag 1
        ${EndIf}
      ${EndIf}
    ${EndIf}
  ${EndIf}
  ${If} $WSActionFlag = 1
    Push "${NAME}"
    IntOp $WSInstalledCount $WSInstalledCount + 1
  ${Else}
    ${If} "${SOURCE}" != "legacy"
      IntOp $WSInstallFailures $WSInstallFailures + 1
    ${EndIf}
  ${EndIf}
!macroend

; Restore pass: move one backed-up entry back into $INSTDIR. Only runs
; when the destination is absent, so it can never overwrite payload
; already in place. An absent backup entry (err 2/3) is a no-op, but
; access denied, a reparse point or a type mismatch is a restore
; failure - never mistaken for absence.
!macro WS_RESTORE_ONE NAME KIND SOURCE
  StrCpy $WSCheckPath "$WSBackupDir\${NAME}"
  StrCpy $WSCheckKind "${KIND}"
  Call WSCheckTyped
  ${If} $WSCheckOk = 1
    StrCpy $WSPath "$INSTDIR\${NAME}"
    ${If} ${FileExists} "$WSPath"
      IntOp $WSRestoreFailures $WSRestoreFailures + 1
    ${Else}
      StrCpy $WSRenameSrc $WSCheckPath
      StrCpy $WSRenameDst "$WSPath"
      StrCpy $WSRenameMax 12
      Call WSRenameRetry
      ${If} $WSRenameOk != 1
        IntOp $WSRestoreFailures $WSRestoreFailures + 1
      ${EndIf}
    ${EndIf}
  ${Else}
    ${If} $WSCheckErr != "2"
    ${AndIf} $WSCheckErr != "3"
      IntOp $WSRestoreFailures $WSRestoreFailures + 1
    ${EndIf}
  ${EndIf}
!macroend

; Typed clean of one child of $WSCleanBase. Only the generated
; name/kind is touched; a reparse or type-mismatched child is
; preserved. /REBOOTOK registration runs only when
; $WSCleanRebootOk = 1, which the committed-backup sweep sets for its
; unique .old-* paths - never for a live $INSTDIR or stage name,
; where a reboot deletion could erase a reinstalled app. Retained
; locked residue is reported with DetailPrint either way.
!macro WS_CLEAN_CHILD_CORE NAME KIND SOURCE PFX
  StrCpy $WSCheckPath "$WSCleanBase\${NAME}"
  StrCpy $WSCheckKind "${KIND}"
  Call ${PFX}WSCheckTyped
  ${If} $WSCheckOk = 1
    ${If} "${KIND}" == "file"
      StrCpy $WSDeletePath $WSCheckPath
      StrCpy $WSDeleteMax 3
      Call ${PFX}WSDeleteRetry
    ${Else}
      ClearErrors
      RMDir /r "$WSCheckPath"
    ${EndIf}
    ${If} ${FileExists} "$WSCheckPath"
      ${If} $WSCleanRebootOk = 1
        ${If} "${KIND}" == "file"
          Delete /REBOOTOK "$WSCheckPath"
        ${Else}
          RMDir /r /REBOOTOK "$WSCheckPath"
        ${EndIf}
      ${EndIf}
      DetailPrint $(WSLangRetainedCheckPath)
    ${EndIf}
  ${EndIf}
!macroend

!macro WS_CLEAN_CHILD NAME KIND SOURCE
  !insertmacro WS_CLEAN_CHILD_CORE "${NAME}" "${KIND}" "${SOURCE}" ""
!macroend

!macro WS_CLEAN_CHILD_UN NAME KIND SOURCE
  !insertmacro WS_CLEAN_CHILD_CORE "${NAME}" "${KIND}" "${SOURCE}" "un."
!macroend

; Per-install-directory exclusion lock at
; $INSTDIR\.werkschaft-install.lock. CreateFileW with OPEN_ALWAYS and
; share mode 0 also rejects a handle held by the app-startup sweep
; (which creates the file with 'wx' and unlinks it before closing), so
; install, uninstall and sweep mutations serialize on the same file.
; Bounded retry covers a peer that is just releasing. The lock is never
; truncated and a reparse or directory at the path is preserved and
; refused. Only an empty regular file - our own new file, or one
; abandoned empty by a crashed holder - gets a delete disposition by
; handle, so releasing the lock unlinks exactly that file; a nonempty
; pre-existing file is closed untouched and acquisition fails.
!macro WS_LOCK_FUNCTIONS UN
Function ${UN}WSAcquireLock
  StrCpy $WSLockOk 0
  StrCpy $WSLockHandle ""
  CreateDirectory "$INSTDIR"
  StrCpy $WSLockPath "$INSTDIR\.werkschaft-install.lock"
  ${If} ${FileExists} "$WSLockPath"
    System::Call 'kernel32::GetFileAttributesW(w "$WSLockPath") i .r0'
    IntOp $1 $0 & 1024
    IntOp $2 $0 & 16
    ${If} $1 != 0
    ${OrIf} $2 != 0
      Goto ws_lock_done
    ${EndIf}
  ${EndIf}
  StrCpy $3 0
  ${While} $3 < 20
    ${If} $WSLockOk = 1
      ${Break}
    ${EndIf}
    ; GENERIC_READ|GENERIC_WRITE|DELETE (0xC0010000 as signed -1073676288,
    ; so the delete disposition below is permitted), share mode 0,
    ; OPEN_ALWAYS (4; 3 would be OPEN_EXISTING and could not create the
    ; lock), FILE_FLAG_OPEN_REPARSE_POINT|FILE_ATTRIBUTE_NORMAL (0x00200080): a
    ; reparse lock opens as the link itself and is refused below, never
    ; followed to its target.
    System::Call 'kernel32::CreateFileW(w "$WSLockPath", i -1073676288, i 0, p 0, i 4, i 2097280, p 0) p .r4'
    ${If} $4 == "-1"
    ${OrIf} $4 == "4294967295"
    ${OrIf} $4 == "0"
      Sleep 250
      IntOp $3 $3 + 1
    ${Else}
      StrCpy $WSLockHandle $4
      System::Call 'kernel32::GetFileSizeEx(p $WSLockHandle, *l .r5) i .r6'
      ; GetFileSizeEx returns NONZERO on success; only an empty file goes
      ; on to the delete-disposition step.
      ${If} $6 != 0
      ${AndIf} $5 == "0"
        System::Call 'kernel32::GetFileAttributesW(w "$WSLockPath") i .r0'
        IntOp $1 $0 & 1024
        IntOp $2 $0 & 16
        ${If} $1 = 0
        ${AndIf} $2 = 0
          System::Call '*(&i1 1) p .r7'
          System::Call 'kernel32::SetFileInformationByHandle(p $WSLockHandle, i 4, p r7, i 1) i .r6'
          System::Free $7
          ${If} $6 != 0
            StrCpy $WSLockOk 1
          ${EndIf}
        ${EndIf}
      ${EndIf}
      ${If} $WSLockOk != 1
        System::Call 'kernel32::CloseHandle(p $WSLockHandle) i .r6'
        StrCpy $WSLockHandle ""
        Goto ws_lock_done
      ${EndIf}
    ${EndIf}
  ${EndWhile}
  ws_lock_done:
FunctionEnd

; Closing the handle deletes the lock file only when the delete
; disposition was set, and never by name - there is no unlink race.
Function ${UN}WSReleaseLock
  ${If} $WSLockHandle != ""
    System::Call 'kernel32::CloseHandle(p $WSLockHandle) i .r0'
    StrCpy $WSLockHandle ""
  ${EndIf}
FunctionEnd
!macroend
!insertmacro WS_LOCK_FUNCTIONS ""
!ifndef WS_SIGNED_UNINSTALLER
  !insertmacro WS_LOCK_FUNCTIONS "un."
!endif

; Reserve .old-<pid>-<tick>-<counter> with an exclusive CreateDirectoryW:
; ERROR_ALREADY_EXISTS (183) advances the counter, any other failure
; stops. Runs under the lock, so the reserved name cannot be swept or
; raced by a peer installer.
Function WSReserveBackup
  Push $0
  Push $1
  Push $2
  Push $3
  Push $4
  StrCpy $WSReserveOk 0
  StrCpy $WSBackupName ""
  StrCpy $WSBackupDir ""
  System::Call 'kernel32::GetCurrentProcessId() i .r0'
  System::Call 'kernel32::GetTickCount() i .r1'
  ; DWORD pid/tick are unsigned: IntFmt %u renders them without the
  ; signed wrap an IntOp +4294967296 correction would introduce.
  IntFmt $WSPidFmt "%u" $0
  IntFmt $WSTickFmt "%u" $1
  StrCpy $2 0
  ${While} $2 < 100
    ${If} $WSReserveOk = 1
      ${Break}
    ${EndIf}
    StrCpy $WSBackupName ".old-$WSPidFmt-$WSTickFmt-$2"
    StrCpy $WSBackupDir "$INSTDIR\$WSBackupName"
    System::Call 'kernel32::CreateDirectoryW(w "$WSBackupDir", p 0) i .r3 ?e'
    Pop $4
    ${If} $3 != 0
      StrCpy $WSReserveOk 1
    ${Else}
      ${If} $4 != 183
        StrCpy $2 100
      ${Else}
        IntOp $2 $2 + 1
      ${EndIf}
    ${EndIf}
  ${EndWhile}
  Pop $4
  Pop $3
  Pop $2
  Pop $1
  Pop $0
FunctionEnd

; Publish the commit marker only after the whole install succeeded and
; the stage is gone: write the exact backup basename (ASCII, no newline)
; to a temporary sibling, flush it, then MoveFileExW it onto
; .werkschaft-committed with write-through. A backup without this marker
; is active, interrupted or uncertain and is never cleaned by a sweep.
Function WSWriteCommitMarker
  Push $0
  Push $9
  Push $R1
  Push $R2
  Push $R3
  StrCpy $WSMarkerOk 0
  StrCpy $WSMarkerTmp "$WSBackupDir\.werkschaft-committed.tmp"
  StrCpy $WSMarkerPath "$WSBackupDir\.werkschaft-committed"
  StrCpy $0 0
  ${While} $0 < 6
    ${If} $WSMarkerOk = 1
      ${Break}
    ${EndIf}
    StrCpy $9 1
    ClearErrors
    FileOpen $R1 "$WSMarkerTmp" w
    ${If} ${Errors}
      StrCpy $9 0
    ${EndIf}
    ${If} $9 = 1
      ClearErrors
      FileWrite $R1 "$WSBackupName"
      ${If} ${Errors}
        StrCpy $9 0
      ${EndIf}
      ClearErrors
      FileClose $R1
      ${If} ${Errors}
        StrCpy $9 0
      ${EndIf}
    ${EndIf}
    ${If} $9 = 1
      ClearErrors
      FileOpen $R1 "$WSMarkerTmp" r
      ${If} ${Errors}
        StrCpy $9 0
      ${Else}
        ClearErrors
        FileRead $R1 $R2
        ${If} ${Errors}
          StrCpy $9 0
        ${EndIf}
        FileClose $R1
        ${If} $9 = 1
          StrCpy $WSEqA $R2
          StrCpy $WSEqB "$WSBackupName"
          Call WSExactEqual
          ${If} $WSEqOk != 1
            StrCpy $9 0
          ${EndIf}
        ${EndIf}
      ${EndIf}
    ${EndIf}
    ${If} $9 = 1
      System::Call 'kernel32::CreateFileW(w "$WSMarkerTmp", i 1073741824, i 3, p 0, i 3, i 128, p 0) p .r2'
      ${If} $2 == "-1"
      ${OrIf} $2 == "4294967295"
      ${OrIf} $2 == "0"
        StrCpy $9 0
      ${EndIf}
    ${EndIf}
    ${If} $9 = 1
      System::Call 'kernel32::FlushFileBuffers(p $2) i .r3'
      ${If} $3 = 0
        StrCpy $9 0
      ${EndIf}
      System::Call 'kernel32::CloseHandle(p $2) i .r3'
      ${If} $3 = 0
        StrCpy $9 0
      ${EndIf}
    ${EndIf}
    ${If} $9 = 1
      System::Call 'kernel32::MoveFileExW(w "$WSMarkerTmp", w "$WSMarkerPath", i 8) i .r3'
      ${If} $3 != 0
        StrCpy $WSMarkerOk 1
      ${EndIf}
    ${EndIf}
    ${If} $WSMarkerOk != 1
      Sleep 250
      IntOp $0 $0 + 1
    ${EndIf}
  ${EndWhile}
  Pop $R3
  Pop $R2
  Pop $R1
  Pop $9
  Pop $0
FunctionEnd

; Sweep committed backups under $INSTDIR. A candidate must match
; .old-<digits>-<digits>-<digits>, be a non-reparse directory (typed
; check), have no .stage entry (typed check: only absence errors
; 2/3 allowed), and carry a regular .werkschaft-committed marker
; (typed check) whose byte length (FileSeek to end) and content are
; exactly its basename; anything else (active, interrupted,
; failed-restore or uncertain transactions, files, reparse dirs) is
; preserved. A valid
; candidate loses only its typed owned children; the marker is deleted
; only when nothing else remains, so locked residue keeps its marker
; for the next sweep. Runs under the install lock in both contexts.
!macro WS_SWEEP_FUNCTIONS UN ACTION
Function ${UN}WSSweepCommittedBackups
  Push $R0
  Push $R1
  Push $R2
  Push $R3
  Push $R4
  Push $R5
  Push $R6
  Push $R7
  Push $R8
  Push $R9
  FindFirst $R0 $R1 "$INSTDIR\.old-*"
  ${While} $R1 != ""
    StrCpy $R2 "$INSTDIR\$R1"
    StrLen $R7 $R1
    StrCpy $R9 1
    ${If} $R7 < 10
      StrCpy $R9 0
    ${EndIf}
    ${If} $R9 = 1
      StrCpy $R4 $R1 5 0
      StrCpy $WSEqA $R4
      StrCpy $WSEqB ".old-"
      Call ${UN}WSExactEqual
      ${If} $WSEqOk != 1
        StrCpy $R9 0
      ${EndIf}
    ${EndIf}
    ${If} $R9 = 1
      StrCpy $R3 5
      StrCpy $R5 0
      StrCpy $R6 0
      ${While} $R3 < $R7
        ${If} $R9 != 1
          ${Break}
        ${EndIf}
        StrCpy $R4 $R1 1 $R3
        ${If} $R4 == "-"
          ${If} $R6 = 0
            StrCpy $R9 0
          ${Else}
            IntOp $R5 $R5 + 1
            StrCpy $R6 0
          ${EndIf}
        ${Else}
          ${If} $R4 != "0"
          ${AndIf} $R4 != "1"
          ${AndIf} $R4 != "2"
          ${AndIf} $R4 != "3"
          ${AndIf} $R4 != "4"
          ${AndIf} $R4 != "5"
          ${AndIf} $R4 != "6"
          ${AndIf} $R4 != "7"
          ${AndIf} $R4 != "8"
          ${AndIf} $R4 != "9"
            StrCpy $R9 0
          ${Else}
            IntOp $R6 $R6 + 1
          ${EndIf}
        ${EndIf}
        IntOp $R3 $R3 + 1
      ${EndWhile}
      ${If} $R5 != 2
      ${OrIf} $R6 = 0
        StrCpy $R9 0
      ${EndIf}
    ${EndIf}
    ${If} $R9 = 1
      StrCpy $WSCheckPath $R2
      StrCpy $WSCheckKind "dir"
      Call ${UN}WSCheckTyped
      ${If} $WSCheckOk != 1
        StrCpy $R9 0
      ${EndIf}
    ${EndIf}
    ${If} $R9 = 1
      StrCpy $WSCheckPath "$R2\.stage"
      StrCpy $WSCheckKind "any"
      Call ${UN}WSCheckTyped
      ${If} $WSCheckOk = 1
        StrCpy $R9 0
      ${Else}
        ${If} $WSCheckErr != "2"
        ${AndIf} $WSCheckErr != "3"
          StrCpy $R9 0
        ${EndIf}
      ${EndIf}
    ${EndIf}
    StrCpy $R6 "$R2\.werkschaft-committed"
    ${If} $R9 = 1
      StrCpy $WSCheckPath $R6
      StrCpy $WSCheckKind "file"
      Call ${UN}WSCheckTyped
      ${If} $WSCheckOk != 1
        StrCpy $R9 0
      ${EndIf}
    ${EndIf}
    ${If} $R9 = 1
      StrLen $R3 $R1
      ClearErrors
      FileOpen $R7 "$R6" r
      ${If} ${Errors}
        StrCpy $R9 0
      ${Else}
        ClearErrors
        FileSeek $R7 0 END $R4
        ${If} ${Errors}
          StrCpy $R9 0
        ${EndIf}
        ${If} $R9 = 1
          ${If} $R4 != $R3
            StrCpy $R9 0
          ${EndIf}
        ${EndIf}
        ${If} $R9 = 1
          ClearErrors
          FileSeek $R7 0 SET $R4
          ${If} ${Errors}
            StrCpy $R9 0
          ${EndIf}
        ${EndIf}
        ${If} $R9 = 1
          StrCpy $R8 ""
          ClearErrors
          FileRead $R7 $R8
          ${If} ${Errors}
            StrCpy $R9 0
          ${EndIf}
        ${EndIf}
        ${If} $R9 = 1
          StrCpy $WSEqA $R8
          StrCpy $WSEqB $R1
          Call ${UN}WSExactEqual
          ${If} $WSEqOk != 1
            StrCpy $R9 0
          ${EndIf}
        ${EndIf}
        ClearErrors
        FileClose $R7
        ${If} ${Errors}
          StrCpy $R9 0
        ${EndIf}
      ${EndIf}
    ${EndIf}
    ${If} $R9 = 1
      StrCpy $WSCleanBase $R2
      StrCpy $WSCleanRebootOk 1
      !insertmacro WS_OWNED_ENTRIES ${ACTION}
      StrCpy $R9 0
      FindFirst $R7 $R8 "$R2\*"
      ${While} $R8 != ""
        ${If} $R8 != "."
        ${AndIf} $R8 != ".."
        ${AndIf} $R8 != ".werkschaft-committed"
          StrCpy $R9 1
        ${EndIf}
        FindNext $R7 $R8
      ${EndWhile}
      ${If} $R7 != ""
        FindClose $R7
      ${EndIf}
      ${If} $R9 = 0
        Delete "$R6"
        RMDir "$R2"
        ${If} ${FileExists} "$R2"
          DetailPrint $(WSLangRetainedR2)
        ${EndIf}
      ${EndIf}
    ${EndIf}
    FindNext $R0 $R1
  ${EndWhile}
  ${If} $R0 != ""
    FindClose $R0
  ${EndIf}
  Pop $R9
  Pop $R8
  Pop $R7
  Pop $R6
  Pop $R5
  Pop $R4
  Pop $R3
  Pop $R2
  Pop $R1
  Pop $R0
FunctionEnd
!macroend
!insertmacro WS_SWEEP_FUNCTIONS "" WS_CLEAN_CHILD
!ifndef WS_SIGNED_UNINSTALLER
  !insertmacro WS_SWEEP_FUNCTIONS "un." WS_CLEAN_CHILD_UN
!endif

; --- install ----------------------------------------------------------------

Section "Install"
  SetShellVarContext current
  StrCpy $WSLockHandle ""
  StrCpy $WSBackupDir ""
  StrCpy $WSBackupName ""
  StrCpy $WSInstalledCount 0
  StrCpy $WSRecoverTried 0
  Call WSAcquireLock
  ${If} $WSLockOk != 1
    StrCpy $WSFailMsg $(WSLangLockInstall)
    Goto ws_fail_release
  ${EndIf}
  Call CloseRunningApp
  ; Brief settle so AV handle scans from the kill release their locks
  ; before any filesystem mutation; renames below also retry bounded.
  Sleep 1000
  Call WSSweepCommittedBackups
  Call WSReserveBackup
  ${If} $WSReserveOk != 1
    StrCpy $WSFailMsg $(WSLangReserveBackup)
    Goto ws_fail_release
  ${EndIf}
  StrCpy $WSStageDir "$WSBackupDir\.stage"
  ClearErrors
  CreateDirectory "$WSStageDir"
  ${If} ${Errors}
    Goto ws_staged_fail
  ${EndIf}
  ; Stage and validate the whole new payload before anything in
  ; $INSTDIR is touched: a failed or fatal extraction leaves the prior
  ; installation untouched and the staging retained as uncertain. The
  ; error flag is checked after every step, passive/silent included.
  ClearErrors
  ; Passive (/P) keeps its progress UI, but staging runs silent and
  ; with SetOverwrite try, so a File write error sets the error flag
  ; for the explicit checks below instead of raising a Retry dialog.
  ; A fatal engine File error is different: it bypasses the script
  ; that follows entirely, with abort set, so the instfiles LEAVE
  ; hook (InstfilesLeaveOnPassiveAbort) is what reports and quits.
  SetOverwrite try
  ${If} $PassiveMode = 1
    SetSilent silent
  ${EndIf}
  ClearErrors
  SetOutPath "$WSStageDir"
  ${If} ${Errors}
    Goto ws_staged_fail
  ${EndIf}
  ; Export compiles the identical uninstaller without compressing the app twice.
  !ifndef WS_EXPORT_UNINSTALLER
  ClearErrors
  File /r "${SOURCE_DIR}\*"
  ${If} ${Errors}
    Goto ws_staged_fail
  ${EndIf}
  !endif
  ClearErrors
  SetOutPath "$WSStageDir\resources"
  ${If} ${Errors}
    Goto ws_staged_fail
  ${EndIf}
  ClearErrors
  File "/oname=installer-owned.json" "${UNINSTALL_LIST}.json"
  ${If} ${Errors}
    Goto ws_staged_fail
  ${EndIf}
  Call WSWriteStagedBundleType
  ${If} $WSBundleOk != 1
    Goto ws_staged_fail
  ${EndIf}
  StrCpy $WSUninstOk 0
  StrCpy $WSAttempt 0
  ${While} $WSAttempt < 6
    ${If} $WSUninstOk = 1
      ${Break}
    ${EndIf}
    ClearErrors
    !ifdef WS_SIGNED_UNINSTALLER
      File "/oname=$WSStageDir\uninstall.exe" "${WS_SIGNED_UNINSTALLER}"
    !else
      WriteUninstaller "$WSStageDir\uninstall.exe"
    !endif
    ${If} ${Errors}
      Sleep 250
      IntOp $WSAttempt $WSAttempt + 1
    ${Else}
      StrCpy $WSUninstOk 1
    ${EndIf}
  ${EndWhile}
  ${If} $WSUninstOk != 1
    Goto ws_staged_fail
  ${EndIf}
  StrCpy $WSValidateFailures 0
  !insertmacro WS_OWNED_ENTRIES WS_VALIDATE_STAGED
  ${If} $WSValidateFailures > 0
    Goto ws_staged_fail
  ${EndIf}
  ${IfNot} ${FileExists} "$WSStageDir\resources\installer-owned.json"
    Goto ws_staged_fail
  ${EndIf}
  ${GetSize} "$WSStageDir" "/S=0K" $WSStageSizeFmt $0 $1
  IntFmt $WSStageSizeFmt "0x%08X" $WSStageSizeFmt
  ${If} $PassiveMode = 1
    SetSilent normal
  ${EndIf}
  SetOverwrite on
  ; Reset the output directory before any rename, and keep it there.
  SetOutPath "$INSTDIR"
  ; Backup pass (no new payload in place yet): move every existing
  ; owned entry aside. A failure here restores from the backup only.
  StrCpy $WSBackupFailures 0
  StrCpy $WSBackupLockFailures 0
  StrCpy $WSBackupAccessFailures 0
  StrCpy $WSBackupNonLockFailures 0
  !insertmacro WS_OWNED_ENTRIES WS_BACKUP_ONE
  ; Explicit lock evidence, never failure alone: a sharing/lock/
  ; user-mapped rename error (32/33/1224) is proof by itself, while
  ; a resources-directory access-denied (5) becomes proof only when
  ; WSCheckDaemonLock proves a real share lock on the typed
  ; installed resources\daemon\ws-mcp.exe. Any non-lock failure
  ; (reparse, type mismatch, ACL, other rename errors) vetoes the
  ; cleanup below, so unlocked same-minor workers are never killed
  ; for an unrelated backup problem.
  StrCpy $WSLockEvidence 0
  ${If} $WSBackupLockFailures > 0
    StrCpy $WSLockEvidence 1
  ${EndIf}
  ${If} $WSLockEvidence != 1
  ${AndIf} $WSBackupAccessFailures > 0
  ${AndIf} $WSBackupNonLockFailures = 0
    Call WSCheckDaemonLock
    ${If} $WSDaemonLockOk = 1
      StrCpy $WSLockEvidence 1
    ${EndIf}
  ${EndIf}
  ${If} $WSLockEvidence = 1
  ${AndIf} $WSBackupNonLockFailures = 0
  ${AndIf} $WSBackupFailures > 0
  ${AndIf} $WSRecoverTried != 1
    ; Locked-file fallback, once only, and only on the explicit
    ; lock evidence above after the bounded backup rename retries
    ; have already failed: a running daemon can lock
    ; resources\daemon\ws-mcp.exe against the rename-aside. Run the
    ; NEW staged helper (never the old $INSTDIR copy, which may be the
    ; locked or pre-fix binary) with --action=locked-install, then
    ; retry the backup pass, whose absent-entry no-ops make the retry
    ; idempotent for entries already moved aside. An absent or
    ; refusing helper leaves $WSBackupFailures untouched, so the
    ; existing restore/rollback path below runs unchanged. The staged
    ; helper exits before its file is renamed into place, and no other
    ; action is ever taken from this section.
    StrCpy $WSRecoverTried 1
    StrCpy $WSRecoverBinary "$WSStageDir\resources\daemon\ws-mcp.exe"
    StrCpy $WSRecoverAction "locked-install"
    Call WSDaemonRecover
    ${If} $WSRecoverOk = 1
      Sleep 1000
      StrCpy $WSBackupFailures 0
      StrCpy $WSBackupLockFailures 0
      StrCpy $WSBackupAccessFailures 0
      StrCpy $WSBackupNonLockFailures 0
      !insertmacro WS_OWNED_ENTRIES WS_BACKUP_ONE
    ${EndIf}
  ${EndIf}
  ${If} $WSBackupFailures > 0
    Goto ws_backup_fail
  ${EndIf}
  ; Install pass: move the validated staged entries in, recording each
  ; successful name on the stack for a possible rollback.
  StrCpy $WSInstallFailures 0
  !insertmacro WS_OWNED_ENTRIES WS_INSTALL_ONE
  ${If} $WSInstallFailures > 0
    Goto ws_rollback
  ${EndIf}

  ; The stage must be absent at commit, and the marker is published
  ; only now that every install step above has succeeded. Publishing
  ; the marker is the commit point: nothing after it rolls back, and
  ; a marker error before publishing never publishes malformed state.
  RMDir "$WSStageDir"
  ${If} ${FileExists} "$WSStageDir"
    Goto ws_rollback
  ${EndIf}
  Call WSWriteCommitMarker
  ${If} $WSMarkerOk != 1
    Goto ws_rollback
  ${EndIf}
  StrCpy $R0 $WSInstalledCount
  ${While} $R0 > 0
    Pop $R1
    IntOp $R0 $R0 - 1
  ${EndWhile}
  StrCpy $WSInstalledCount 0
  ; Best-effort legacy HKCU/shortcut behaviour, after commit. The
  ; registry and links must never reference a rolled-back payload,
  ; and the stale error flag DeleteRegKey sets on a clean install
  ; (key absent) must never trigger rollback, so errors here are
  ; cleared rather than acted on.
  ClearErrors
  DeleteRegKey HKCU "${UNINSTKEY}"
  ClearErrors
  WriteRegStr HKCU "${MANUPRODUCTKEY}" "" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTKEY}" "MainBinaryName" "${MAINBINARYNAME}"
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayName" "${PRODUCTNAME}"
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayIcon" "$\"$INSTDIR\resources\app\icons\icon.ico$\""
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTKEY}" "Publisher" "${MANUFACTURER}"
  WriteRegStr HKCU "${UNINSTKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTKEY}" "UninstallString" "$\"$INSTDIR\uninstall.exe$\""
  WriteRegStr HKCU "${UNINSTKEY}" "QuietUninstallString" "$\"$INSTDIR\uninstall.exe$\" /S"
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoRepair" 1
  WriteRegDWORD HKCU "${UNINSTKEY}" "EstimatedSize" "$WSStageSizeFmt"
  ClearErrors
  !insertmacro CreateAppShortcut "$SMPROGRAMS\${PRODUCTNAME}.lnk"
  ${If} $UpdateMode = 1
    ${If} ${FileExists} "$DESKTOP\${PRODUCTNAME}.lnk"
      !insertmacro CreateAppShortcut "$DESKTOP\${PRODUCTNAME}.lnk"
    ${EndIf}
  ${Else}
    !insertmacro CreateAppShortcut "$DESKTOP\${PRODUCTNAME}.lnk"
  ${EndIf}
  ClearErrors
  ; Best-effort disposal of the just-committed backup (and any stale
  ; committed ones); locked residue keeps its marker for a later sweep.
  Call WSSweepCommittedBackups
  Goto ws_install_success

  ws_staged_fail:
    StrCpy $WSFailMsg $(WSLangStagedFail)
    Goto ws_fail_release

  ws_backup_fail:
    StrCpy $WSRestoreFailures 0
    !insertmacro WS_OWNED_ENTRIES WS_RESTORE_ONE
    ${If} $WSRestoreFailures > 0
      StrCpy $WSFailMsg $(WSLangBackupFailIncomplete)
    ${Else}
      StrCpy $WSFailMsg $(WSLangBackupFailRestored)
    ${EndIf}
    Goto ws_fail_release

  ws_rollback:
    CreateDirectory "$WSStageDir"
    StrCpy $WSRollbackFailures 0
    StrCpy $R0 $WSInstalledCount
    ${While} $R0 > 0
      Pop $WSRollbackName
      IntOp $R0 $R0 - 1
      StrCpy $WSCheckPath "$INSTDIR\$WSRollbackName"
      StrCpy $WSCheckKind "any"
      Call WSCheckTyped
      StrCpy $WSActionFlag 0
      ${If} $WSCheckOk = 1
        StrCpy $WSRenameSrc $WSCheckPath
        StrCpy $WSRenameDst "$WSStageDir\$WSRollbackName"
        StrCpy $WSRenameMax 12
        Call WSRenameRetry
        ${If} $WSRenameOk = 1
          StrCpy $WSActionFlag 1
        ${EndIf}
      ${EndIf}
      ${If} $WSActionFlag = 0
        IntOp $WSRollbackFailures $WSRollbackFailures + 1
      ${EndIf}
    ${EndWhile}
    StrCpy $WSInstalledCount 0
    ; Remove only the partial new payload (now back in the stage), then
    ; restore the prior entries. No blind deletion anywhere: the backup
    ; directory survives unless it is left completely empty.
    StrCpy $WSCleanBase "$WSStageDir"
    StrCpy $WSCleanRebootOk 0
    !insertmacro WS_OWNED_ENTRIES WS_CLEAN_CHILD
    StrCpy $WSRestoreFailures 0
    !insertmacro WS_OWNED_ENTRIES WS_RESTORE_ONE
    RMDir "$WSStageDir"
    RMDir "$WSBackupDir"
    ${If} $WSRollbackFailures > 0
    ${OrIf} $WSRestoreFailures > 0
      StrCpy $WSFailMsg $(WSLangRollbackIncomplete)
    ${Else}
      ${If} ${FileExists} "$WSBackupDir"
        StrCpy $WSFailMsg $(WSLangRollbackRestoredStaging)
      ${Else}
        StrCpy $WSFailMsg $(WSLangRollbackRestored)
      ${EndIf}
    ${EndIf}
    Goto ws_fail_release

  ws_install_success:
    Call WSReleaseLock
    Goto ws_install_done

  ws_fail_release:
    Call WSReleaseLock
    ${If} $PassiveMode = 1
      DetailPrint "$WSFailMsg"
      SetErrorLevel 2
      Quit
    ${EndIf}
    Abort "$WSFailMsg"

  ws_install_done:
SectionEnd

; --- uninstall --------------------------------------------------------------

!ifndef WS_SIGNED_UNINSTALLER
Function un.onInit
  StrCpy $PassiveMode 0
  StrCpy $UpdateMode 0
  ; No $LANGUAGE assignment here: the uninstaller keeps the stock
  ; OS-selected language for its pages and LangStrings alike.
FunctionEnd

; Removes only the generated owned entries (current, legacy and the
; generated uninstaller) plus committed backups, so a user-chosen
; $INSTDIR keeps its other files and the non-recursive root RMDir leaves
; it in place. The user data directory stays.
Section "Uninstall"
  SetShellVarContext current
  StrCpy $WSLockHandle ""
  Call un.WSAcquireLock
  ${If} $WSLockOk != 1
    Abort $(WSLangLockUninstall)
  ${EndIf}
  Call un.CloseRunningApp
  ; User-confirmed uninstall cleanup: stop the daemon trees through
  ; the installed bundled helper (this uninstaller only exists
  ; alongside that same-version payload) before any owned entry is
  ; deleted. A helper that is absent or refuses survivors leaves
  ; $WSRecoverOk = 0: the clean below then retains and reports the
  ; locked files instead of deleting around them.
  StrCpy $WSRecoverBinary "$INSTDIR\resources\daemon\ws-mcp.exe"
  StrCpy $WSRecoverAction "uninstall"
  Call un.WSDaemonRecover
  ${If} $WSRecoverOk != 1
    DetailPrint $(WSLangRecoverUnconfirmed)
  ${EndIf}
  Sleep 1000
  Call un.WSSweepCommittedBackups
  Delete "$SMPROGRAMS\${PRODUCTNAME}.lnk"
  Delete "$DESKTOP\${PRODUCTNAME}.lnk"
  StrCpy $WSCleanBase "$INSTDIR"
  StrCpy $WSCleanRebootOk 0
  !insertmacro WS_OWNED_ENTRIES WS_CLEAN_CHILD_UN
  ; Registry removal stays inside the lock: releasing first would let
  ; a concurrent install rewrite the keys this uninstall then deletes.
  DeleteRegKey HKCU "${UNINSTKEY}"
  DeleteRegValue HKCU "${MANUPRODUCTKEY}" ""
  DeleteRegKey /ifempty HKCU "${MANUPRODUCTKEY}"
  ; Release the lock (deleting the empty lock file by handle) before
  ; the root RMDir, so an otherwise empty $INSTDIR can be removed.
  Call un.WSReleaseLock
  RMDir "$INSTDIR"
SectionEnd
!endif
