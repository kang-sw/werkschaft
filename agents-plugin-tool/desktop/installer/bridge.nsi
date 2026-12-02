; Werkschaft Windows installer: the NSIS "bridge" that installs the Electron
; shell in place over a Tauri 0.54.x currentUser NSIS install, and over
; itself. It honours the tauri-plugin-updater 2.14.1 invocation that
; electron/update-install.cjs nsisParameters() reproduces:
;   /P        passive: progress only, no questions, closes when done
;   /S        silent (NSIS built-in)
;   /UPDATE   an update: skip the directory page, keep a removed desktop shortcut removed
;   /R        start the app after a passive or silent install
;   /ARGS ... everything after /ARGS is the restarted app's command line
;
; scripts/package-win.cjs (buildNsis) builds it with makensis and these defines:
;   /DSOURCE_DIR=<assembled win-unpacked dir>  /DOUTFILE=<setup.exe>
;   /DVERSION=<full app version>  /DVERSION_NUMERIC=<X.Y.Z.0>
;   /DUNINSTALL_LIST=<generated .nsh>  /DICON_FILE=<icon.ico>
;
; It never touches a running daemon (only werkschaft-desktop.exe processes are
; closed, never with a tree kill), the user data directory
; %LOCALAPPDATA%\dev.werkschaft.desktop (staged daemons, logs, settings), or
; anything outside $INSTDIR, its two shortcuts and its own registry keys.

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

!include "MUI2.nsh"
!include "FileFunc.nsh"
!include "LogicLib.nsh"

!define PRODUCTNAME "Werkschaft"
!define BUNDLEID "dev.werkschaft.desktop"
!define AUMID "${BUNDLEID}"
!define MAINBINARYNAME "werkschaft-desktop.exe"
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

!ifdef ICON_FILE
  !define MUI_ICON "${ICON_FILE}"
  !define MUI_UNICON "${ICON_FILE}"
!endif
!define MUI_ABORTWARNING
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassiveOrUpdate
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipIfPassive
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_FUNCTION LaunchApp
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

VIProductVersion "${VERSION_NUMERIC}"
VIAddVersionKey "ProductName" "${PRODUCTNAME}"
VIAddVersionKey "FileDescription" "${PRODUCTNAME} installer"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "CompanyName" "${MANUFACTURER}"
VIAddVersionKey "LegalCopyright" ""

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
; Anything still running is closed by image name, never with taskkill /T: the
; daemon may be a child of the shell and must survive the update.
!macro APP_PROCESS_FUNCTIONS UN
Function ${UN}AppRunning
  nsExec::ExecToStack '"$SYSDIR\cmd.exe" /C $SYSDIR\tasklist.exe /NH /FI "IMAGENAME eq ${MAINBINARYNAME}" | $SYSDIR\find.exe /I "${MAINBINARYNAME}"'
  Pop $R8
  Pop $R7
  ${If} $R8 == "0"
    StrCpy $R9 1
  ${Else}
    StrCpy $R9 0
  ${EndIf}
FunctionEnd

Function ${UN}CloseRunningApp
  Push $R6
  StrCpy $R6 0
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
  ${IfNot} ${Silent}
  ${AndIf} $PassiveMode <> 1
    MessageBox MB_OKCANCEL|MB_ICONEXCLAMATION "${PRODUCTNAME} is running. Choose OK to close it (the background sessions keep running) or Cancel to stop." /SD IDOK IDOK kill
    Abort "${PRODUCTNAME} is still running."
  ${EndIf}
  kill:
  StrCpy $R6 0
  ${Do}
    nsExec::Exec '"$SYSDIR\taskkill.exe" /F /IM ${MAINBINARYNAME}'
    Pop $R8
    Sleep 1000
    Call ${UN}AppRunning
    ${If} $R9 = 0
      Goto closed
    ${EndIf}
    IntOp $R6 $R6 + 1
  ${LoopUntil} $R6 >= 5
  Abort "Could not close ${PRODUCTNAME}. Close it and run the installer again."
  closed:
  Pop $R6
FunctionEnd
!macroend
!insertmacro APP_PROCESS_FUNCTIONS ""
!insertmacro APP_PROCESS_FUNCTIONS "un."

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

; --- install ----------------------------------------------------------------

Section "Install"
  SetShellVarContext current
  Call CloseRunningApp
  SetOutPath "$INSTDIR"
  ; Tauri's resource directory was $INSTDIR itself; its daemon\ is a leftover.
  RMDir /r "$INSTDIR\daemon"
  ; Electron's resources are replaced whole, so no file a newer release
  ; dropped survives (the app rejects unlisted daemon files). Running
  ; daemons use staged copies under the user data directory, never these.
  RMDir /r "$INSTDIR\resources"
  RMDir /r "$INSTDIR\locales"
  File /r "${SOURCE_DIR}\*"

  ; The bundle type electron/update-install.cjs detectBundleType() reads.
  CreateDirectory "$INSTDIR\resources"
  ClearErrors
  FileOpen $0 "$INSTDIR\resources\bundle-type" w
  ${If} ${Errors}
    Abort "Could not write $INSTDIR\resources\bundle-type"
  ${EndIf}
  FileWrite $0 "nsis"
  FileClose $0

  WriteUninstaller "$INSTDIR\uninstall.exe"

  ; Overwrite Tauri's uninstall entry under the same key.
  DeleteRegKey HKCU "${UNINSTKEY}"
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
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKCU "${UNINSTKEY}" "EstimatedSize" "$0"

  !insertmacro CreateAppShortcut "$SMPROGRAMS\${PRODUCTNAME}.lnk"
  ${If} $UpdateMode = 1
    ${If} ${FileExists} "$DESKTOP\${PRODUCTNAME}.lnk"
      !insertmacro CreateAppShortcut "$DESKTOP\${PRODUCTNAME}.lnk"
    ${EndIf}
  ${Else}
    !insertmacro CreateAppShortcut "$DESKTOP\${PRODUCTNAME}.lnk"
  ${EndIf}
SectionEnd

; --- uninstall --------------------------------------------------------------

Function un.onInit
  StrCpy $PassiveMode 0
  StrCpy $UpdateMode 0
FunctionEnd

; Removes only what the installer shipped (UNINSTALL_LIST is generated from
; the packaged tree), so a user-chosen $INSTDIR keeps its other files. The
; user data directory stays.
Section "Uninstall"
  SetShellVarContext current
  Call un.CloseRunningApp
  Delete "$SMPROGRAMS\${PRODUCTNAME}.lnk"
  Delete "$DESKTOP\${PRODUCTNAME}.lnk"
  !include "${UNINSTALL_LIST}"
  RMDir /r "$INSTDIR\daemon"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "${UNINSTKEY}"
  DeleteRegValue HKCU "${MANUPRODUCTKEY}" ""
  DeleteRegKey /ifempty HKCU "${MANUPRODUCTKEY}"
SectionEnd
