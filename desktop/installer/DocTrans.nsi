!error "Release blocked pending Windows ownership, upgrade recovery and offline acceptance"
; DocTrans Go/Wails Windows x64. Use build-installer.ps1 (offline release inputs required).
Unicode true
ManifestDPIAware true
RequestExecutionLevel user
SetCompressor /FINAL lzma
SetCompressorDictSize 32
CRCCheck force
AllowSkipFiles off
ShowInstDetails show
ShowUninstDetails show

!ifndef APP_VERSION
  !error "Use build-installer.ps1 with an explicit version"
!endif
!ifndef PAYLOAD_DIR
  !error "Verified offline payload is required"
!endif
!ifndef APP_VERSION_QUAD
  !error "Numeric Windows version is required"
!endif
!ifndef SETUP_OUT
  !error "Unique output path is required"
!endif
!ifndef ICON_FILE
  !define ICON_FILE "..\..\electron-app\assets\icon.ico"
!endif

!define APP_NAME "档通 DocTrans"
!define APP_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\DocTrans-Go"
!define DATA_DIR_NAME "DocTrans-Go-Data"

Name "${APP_NAME}"
OutFile "${SETUP_OUT}"
InstallDir "$LOCALAPPDATA\Programs\DocTrans"
InstallDirRegKey HKCU "${APP_KEY}" "InstallLocation"
Icon "${ICON_FILE}"
UninstallIcon "${ICON_FILE}"
VIProductVersion "${APP_VERSION_QUAD}"
VIAddVersionKey "ProductName" "${APP_NAME}"
VIAddVersionKey "FileVersion" "${APP_VERSION}"
VIAddVersionKey "ProductVersion" "${APP_VERSION}"
VIAddVersionKey "CompanyName" "Alika"
VIAddVersionKey "LegalCopyright" "Copyright (c) 2018 Alika"
VIAddVersionKey "FileDescription" "${APP_NAME} 安装程序"

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "x64.nsh"
!include "FileFunc.nsh"
!include "${PAYLOAD_DIR}\components.nsh"
; Never install or remove through a reparse point in a package-managed path.
!macro RejectReparse NAME
  StrCpy $8 "${NAME}"
  System::Call /NOUNLOAD 'kernel32::GetFileAttributesW(w r8) i.r7'
  ${If} $7 != -1
    IntOp $7 $7 & 0x400
    ${If} $7 != 0
      Abort "安装路径含链接或重解析点，未继续：${NAME}"
    ${EndIf}
  ${EndIf}
!macroend

!macro RemoveOwned NAME
  ${If} ${FileExists} "${NAME}"
    Delete "${NAME}"
    ${If} ${FileExists} "${NAME}"
      Abort "文件正在使用或无法删除：${NAME}。请关闭相关程序，再次卸载。"
    ${EndIf}
  ${EndIf}
!macroend

!macro InvalidFolder WHY
  MessageBox MB_ICONSTOP|MB_OK "${WHY}" /SD IDOK
  Abort "${WHY}"
!macroend

!macro GuardDirectories
  StrCpy $6 "$INSTDIR"
  ${Do}
    !insertmacro RejectReparse "$6"
    ${GetParent} "$6" $7
    ${If} $7 == ""
    ${OrIf} $7 == $6
      ${ExitDo}
    ${EndIf}
    StrCpy $6 "$7"
  ${Loop}
  !insertmacro RejectReparse "$INSTDIR\DocTrans.exe"
  !insertmacro RejectReparse "$INSTDIR\Uninstall.exe"
  !insertmacro RejectReparse "$INSTDIR\README.md"
  !insertmacro RejectReparse "$INSTDIR\LICENSE.txt"
  !insertmacro RejectReparse "$INSTDIR\${DATA_DIR_NAME}"
  !insertmacro ScanPayloadPaths
!macroend

!define MUI_ABORTWARNING
!define MUI_ICON "${ICON_FILE}"
!define MUI_UNICON "${ICON_FILE}"
!define MUI_FINISHPAGE_RUN "$INSTDIR\DocTrans.exe"
!define MUI_FINISHPAGE_RUN_TEXT "立即运行 ${APP_NAME}"

!insertmacro MUI_PAGE_WELCOME
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE CheckDestination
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

Function CheckDestination
  StrCpy $0 "$INSTDIR" 2
  ${GetRoot} "$INSTDIR" $1
  System::Call 'kernel32::GetDriveTypeW(w "$1\") i.r3'
  ${If} $3 == 4
  ${OrIf} $0 == "\\"
  ${OrIf} $1 == "$INSTDIR"
  ${OrIf} "$1\" == "$INSTDIR"
    !insertmacro InvalidFolder "请选择本机可写的专用文件夹，不要使用盘符根目录或网络共享。"
  ${EndIf}
  ReadRegStr $0 HKCU "${APP_KEY}" "InstallLocation"
  ${If} $0 != ""
    ${If} $0 != $INSTDIR
      !insertmacro InvalidFolder "旧版已安装到其他位置。请先卸载保留数据，再选择新位置。"
    ${EndIf}
    Return
  ${EndIf}
  ; First install: permit only an empty destination or retained user data.
  FindFirst $1 $2 "$INSTDIR\*"
  ${DoWhile} $2 != ""
    ${If} $2 != "."
    ${AndIf} $2 != ".."
    ${AndIf} $2 != "${DATA_DIR_NAME}"
      FindClose $1
      !insertmacro InvalidFolder "所选目录内已有其他文件。请创建一个用于档通的空文件夹。"
    ${EndIf}
    FindNext $1 $2
  ${Loop}
  FindClose $1
FunctionEnd

Section "主程序（必需）" SecMain
  SectionIn RO
  Call CheckDestination
  !insertmacro GuardDirectories
  SetOutPath "$INSTDIR"
  SetOverwrite on
  File "${PAYLOAD_DIR}\DocTrans.exe"
  File "${PAYLOAD_DIR}\README.md"
  File "${PAYLOAD_DIR}\LICENSE.txt"
  !insertmacro InstallPayload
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
  !insertmacro MUI_DESCRIPTION_TEXT ${SecMain} "档通主程序、OCR、Office 转换、离线界面组件及许可说明"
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
  !insertmacro GuardDirectories
  SetOutPath "$TEMP"
  ; A locked file keeps the uninstall registration for a retry.
  ; Files successfully removed by a previous attempt are not errors.
  !insertmacro RemoveOwned "$INSTDIR\DocTrans.exe"
  !insertmacro RemoveOwned "$INSTDIR\README.md"
  !insertmacro RemoveOwned "$INSTDIR\LICENSE.txt"
  !insertmacro RemovePayload
  Delete "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\卸载 ${APP_NAME}.lnk"
  RMDir "$SMPROGRAMS\${APP_NAME}"
  Delete "$DESKTOP\${APP_NAME}.lnk"

  ; Preserve DocTrans-Go-Data, personal documents and unrecognised files in
  ; both interactive and silent mode. The user may remove them separately.
  DeleteRegKey HKCU "${APP_KEY}"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
