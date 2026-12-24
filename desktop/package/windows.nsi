; The Windows installer, for one person, without administrator rights. windows.sh makes it.
; DIST holds <Name>.exe (the window) and <name>-node.exe (the program itself). The name
; comes from ../main.go.
Unicode true
!include "MUI2.nsh"
!include "LogicLib.nsh"
!ifndef VERSION
  !define VERSION "0.0.0"
!endif
!searchparse /file "..\main.go" `appName = "` APP `"`
!searchparse /file "..\main.go" `appID   = "` APPID `"`
!searchparse /file "..\main.go" `scheme  = "` SLUG `://"`
!define KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP}"

Name "${APP}"
OutFile "${DIST}\${APP}-Setup.exe"
RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\${APP}"
SetCompressor /SOLID lzma
BrandingText " "
!ifdef SIGNER
  !uninstfinalize '"${SIGNER}" "%1"' = 0
!endif
!define MUI_ICON "..\build\app.ico"
!define MUI_UNICON "..\build\app.ico"
!define MUI_FINISHPAGE_RUN "$INSTDIR\${APP}.exe"
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

; Ends a running one. The window closes its other half, which takes the drive down.
!macro StopApp
  nsExec::Exec 'taskkill /IM ${APP}.exe'
  Pop $0
  Sleep 1500
  nsExec::Exec 'taskkill /F /IM ${APP}.exe'
  Pop $0
  ; without its window the program ends by itself, once waiting changes are sent
  StrCpy $1 0
  ${Do}
    nsExec::ExecToStack 'cmd /c tasklist /FI "IMAGENAME eq ${SLUG}-node.exe" | find "${SLUG}-node"'
    Pop $0
    Pop $2
    ${If} $0 != 0
      ${Break}
    ${EndIf}
    Sleep 500
    IntOp $1 $1 + 1
  ${LoopUntil} $1 > 30
  nsExec::Exec 'taskkill /F /IM ${SLUG}-node.exe'
  Pop $0
!macroend

Section
  !insertmacro StopApp
  SetOutPath "$INSTDIR"
  File "${DIST}\${APP}.exe"
  File "${DIST}\${SLUG}-node.exe"
  File /nonfatal "${DIST}\${SLUG}-tether.exe"
  File "..\build\app.ico"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\${APP}.lnk" "$INSTDIR\${APP}.exe" "" "$INSTDIR\app.ico"
  WriteRegStr HKCU "Software\Classes\${SLUG}" "" "URL:${APP}"
  WriteRegStr HKCU "Software\Classes\${SLUG}" "URL Protocol" ""
  WriteRegStr HKCU "Software\Classes\${SLUG}\DefaultIcon" "" "$INSTDIR\app.ico"
  WriteRegStr HKCU "Software\Classes\${SLUG}\shell\open\command" "" '"$INSTDIR\${APP}.exe" "%1"'
  WriteRegStr HKCU "${KEY}" "DisplayName" "${APP}"
  WriteRegStr HKCU "${KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${KEY}" "DisplayIcon" "$INSTDIR\app.ico"
  WriteRegStr HKCU "${KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${KEY}" "NoRepair" 1
SectionEnd

; Removes the program and the drive. The person's files, shared folders and the
; account's keys (in %LocalAppData%\<Name>) stay.
Section "Uninstall"
  !insertmacro StopApp
  nsExec::Exec '"$INSTDIR\${SLUG}-node.exe" app --remove-drive'
  Pop $0
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "${APPID}"
  DeleteRegKey HKCU "Software\Classes\${SLUG}"
  DeleteRegKey HKCU "${KEY}"
  Delete "$SMPROGRAMS\${APP}.lnk"
  Delete "$INSTDIR\${APP}.exe"
  Delete "$INSTDIR\${SLUG}-node.exe"
  Delete "$INSTDIR\${SLUG}-tether.exe"
  Delete "$INSTDIR\app.ico"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
