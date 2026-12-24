; The Windows installer. For one person, without administrator rights:
;   makensis -DVERSION=1.0.0 -DDIST=..\..\dist\windows windows.nsi
; DIST holds Burrow.exe (the window) and burrow-node.exe (Burrow itself).
Unicode true
!include "MUI2.nsh"
!include "LogicLib.nsh"
!ifndef VERSION
  !define VERSION "0.0.0"
!endif
!define KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Burrow"

Name "Burrow"
OutFile "${DIST}\Burrow-Setup.exe"
RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\Burrow"
SetCompressor /SOLID lzma
BrandingText " "
!define MUI_ICON "..\build\burrow.ico"
!define MUI_UNICON "..\build\burrow.ico"
!define MUI_FINISHPAGE_RUN "$INSTDIR\Burrow.exe"
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

; Ends a running Burrow. The window closes its other half, which takes the drive down.
!macro StopBurrow
  nsExec::Exec 'taskkill /IM Burrow.exe'
  Pop $0
  Sleep 1500
  nsExec::Exec 'taskkill /F /IM Burrow.exe'
  Pop $0
  ; without its window Burrow ends by itself, once waiting changes are sent
  StrCpy $1 0
  ${Do}
    nsExec::ExecToStack 'cmd /c tasklist /FI "IMAGENAME eq burrow-node.exe" | find "burrow-node"'
    Pop $0
    Pop $2
    ${If} $0 != 0
      ${Break}
    ${EndIf}
    Sleep 500
    IntOp $1 $1 + 1
  ${LoopUntil} $1 > 30
  nsExec::Exec 'taskkill /F /IM burrow-node.exe'
  Pop $0
!macroend

Section
  !insertmacro StopBurrow
  SetOutPath "$INSTDIR"
  File "${DIST}\Burrow.exe"
  File "${DIST}\burrow-node.exe"
  File /nonfatal "${DIST}\burrow-tether.exe"
  File "..\build\burrow.ico"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Burrow.lnk" "$INSTDIR\Burrow.exe" "" "$INSTDIR\burrow.ico"
  WriteRegStr HKCU "Software\Classes\burrow" "" "URL:Burrow"
  WriteRegStr HKCU "Software\Classes\burrow" "URL Protocol" ""
  WriteRegStr HKCU "Software\Classes\burrow\DefaultIcon" "" "$INSTDIR\burrow.ico"
  WriteRegStr HKCU "Software\Classes\burrow\shell\open\command" "" '"$INSTDIR\Burrow.exe" "%1"'
  WriteRegStr HKCU "${KEY}" "DisplayName" "Burrow"
  WriteRegStr HKCU "${KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${KEY}" "DisplayIcon" "$INSTDIR\burrow.ico"
  WriteRegStr HKCU "${KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${KEY}" "NoRepair" 1
SectionEnd

; Removes the program and the drive. The person's files, shared folders and the
; account's keys (in %LocalAppData%\Burrow) stay.
Section "Uninstall"
  !insertmacro StopBurrow
  nsExec::Exec '"$INSTDIR\burrow-node.exe" app --remove-drive'
  Pop $0
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "app.burrow.desktop"
  DeleteRegKey HKCU "Software\Classes\burrow"
  DeleteRegKey HKCU "${KEY}"
  Delete "$SMPROGRAMS\Burrow.lnk"
  Delete "$INSTDIR\Burrow.exe"
  Delete "$INSTDIR\burrow-node.exe"
  Delete "$INSTDIR\burrow-tether.exe"
  Delete "$INSTDIR\burrow.ico"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
