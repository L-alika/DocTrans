; DocTrans (Go edition) NSIS installer — stage 10.
;
; Build (Windows, NSIS 3.x):
;   makensis /DAPP_VERSION=1.4.0 /DPAYLOAD_DIR=..\out\payload DocTrans.nsi
; or use build-installer.ps1 in this directory, which stages the
; payload, optionally code-signs, and prints SHA256.
;
; Payload layout (see README.md for the full manifest):
;   payload\DocTrans.exe          main program (required)
;   payload\ocr\...               OCR scripts/runtime/models (optional)
;   payload\libreoffice\...       portable LibreOffice (optional)
;   payload\README.md             user readme (optional)
;
; Per-user install (no admin): default %LOCALAPPDATA%\Programs\DocTrans,
; user may choose any writable directory. User data lives in
; <install>\DocTrans-Go-Data and is kept on uninstall unless the user
; explicitly confirms deletion; silent uninstall always keeps data.

Unicode true
ManifestDPIAware true
RequestExecutionLevel user
SetCompressor /FINAL lzma
SetCompressorDictSize 32
CRCCheck force
ShowInstDetails show
ShowUninstDetails show

!ifndef APP_VERSION
  !define APP_VERSION "1.4.0"
!endif
!ifndef PAYLOAD_DIR
  !define PAYLOAD_DIR "..\out\payload"
!endif
!ifndef ICON_FILE
  !define ICON_FILE "..\..\electron-app\assets\icon.ico"
!endif

!define APP_NAME "档通 DocTrans"
!define APP_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\DocTrans-Go"
!define DATA_DIR_NAME "DocTrans-Go-Data"

Name "${APP_NAME}"
OutFile "DocTrans-Setup-${APP_VERSION}.exe"
InstallDir "$LOCALAPPDATA\Programs\DocTrans"
InstallDirRegKey HKCU "${APP_KEY}" "InstallLocation"
Icon "${ICON_FILE}"
UninstallIcon "${ICON_FILE}"
VIProductVersion "${APP_VERSION}.0"
VIAddVersionKey "ProductName" "${APP_NAME}"
VIAddVersionKey "FileVersion" "${APP_VERSION}"
VIAddVersionKey "ProductVersion" "${APP_VERSION}"
VIAddVersionKey "CompanyName" "Alika"
VIAddVersionKey "FileDescription" "${APP_NAME} 安装程序"

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "x64.nsh"

!define MUI_ABORTWARNING
!define MUI_ICON "${ICON_FILE}"
!define MUI_UNICON "${ICON_FILE}"
!define MUI_FINISHPAGE_RUN "$INSTDIR\DocTrans.exe"
!define MUI_FINISHPAGE_RUN_TEXT "立即运行 ${APP_NAME}"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH
!insertmacro MUI_LANGUAGE "SimpChinese"

Function .onInit
  SetShellVarContext current
  SetRegView 64
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "需要 64 位 Windows。" /SD IDOK
    Abort
  ${EndIf}
FunctionEnd

Section "主程序（必需）" SecMain
  SectionIn RO
  SetOutPath "$INSTDIR"
  SetOverwrite on
  File "${PAYLOAD_DIR}\DocTrans.exe"
  ; Optional payload components are included when staged; the
  ; /nonfatal flag keeps a program-only package buildable.
  File /nonfatal "${PAYLOAD_DIR}\README.md"
  SetOutPath "$INSTDIR\ocr"
  File /nonfatal /r "${PAYLOAD_DIR}\ocr\*.*"
  SetOutPath "$INSTDIR\libreoffice"
  File /nonfatal /r "${PAYLOAD_DIR}\libreoffice\*.*"
  SetOutPath "$INSTDIR"

  ; Start menu shortcuts (always) — uninstall entry included.
  CreateDirectory "$SMPROGRAMS\${APP_NAME}"
  CreateShortcut "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk" "$INSTDIR\DocTrans.exe"
  CreateShortcut "$SMPROGRAMS\${APP_NAME}\卸载 ${APP_NAME}.lnk" "$INSTDIR\Uninstall.exe"

  ; Uninstall registration: visible in Windows "已安装的应用".
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "${APP_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKCU "${APP_KEY}" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKCU "${APP_KEY}" "Publisher" "Alika"
  WriteRegStr HKCU "${APP_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${APP_KEY}" "DisplayIcon" '"$INSTDIR\DocTrans.exe",0'
  WriteRegStr HKCU "${APP_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${APP_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${APP_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${APP_KEY}" "NoRepair" 1
  SectionGetSize ${SecMain} $0
  WriteRegDWORD HKCU "${APP_KEY}" "EstimatedSize" $0
SectionEnd

Section "桌面快捷方式" SecDesktop
  CreateShortcut "$DESKTOP\${APP_NAME}.lnk" "$INSTDIR\DocTrans.exe"
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecMain} "档通主程序及随包 OCR / LibreOffice 组件（按打包内容）"
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} "在桌面创建快捷方式"
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Section "Uninstall"
  SetShellVarContext current
  SetRegView 64
  ; Refuse to delete from a directory that is not the registered
  ; install location (protects against a copied Uninstall.exe).
  ReadRegStr $0 HKCU "${APP_KEY}" "InstallLocation"
  ${If} $0 != $INSTDIR
    Abort "安装目录与卸载记录不一致，未删除任何文件。"
  ${EndIf}
  SetOutPath "$TEMP"
  ; If the program is still running this delete fails and we stop,
  ; keeping the uninstall entry so the user can retry after exit.
  ClearErrors
  Delete "$INSTDIR\DocTrans.exe"
  IfErrors 0 +2
  Abort "请退出档通后重新卸载。"

  Delete "$INSTDIR\README.md"
  RMDir /r "$INSTDIR\ocr"
  RMDir /r "$INSTDIR\libreoffice"
  Delete "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\卸载 ${APP_NAME}.lnk"
  RMDir "$SMPROGRAMS\${APP_NAME}"
  Delete "$DESKTOP\${APP_NAME}.lnk"

  ; User data: kept by default and always kept on silent uninstall.
  ; Deletion needs an explicit Yes (default button is No).
  IfSilent keepData
  IfFileExists "$INSTDIR\${DATA_DIR_NAME}\*.*" 0 keepData
  MessageBox MB_YESNO|MB_ICONEXCLAMATION|MB_DEFBUTTON2 \
    "是否同时删除用户数据（授权、模板、著录、任务记录、全文索引）？$\r$\n数据位置：$INSTDIR\${DATA_DIR_NAME}$\r$\n选「否」保留数据，重新安装到同一目录可继续使用。自选的外部输出目录不受影响。" \
    IDYES deleteData IDNO keepData
  deleteData:
    RMDir /r "$INSTDIR\${DATA_DIR_NAME}"
  keepData:

  DeleteRegKey HKCU "${APP_KEY}"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
