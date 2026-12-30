Unicode true
ManifestDPIAware true
!include "nsDialogs.nsh"
RequestExecutionLevel user
Name "档通 DocTrans"
!ifndef OUTPUT_NAME
  !define OUTPUT_NAME "DocTrans-Setup-${VERSION}.exe"
!endif
OutFile "dist\${OUTPUT_NAME}"
!ifdef FAST
  SetCompressor /FINAL zlib
!else
  SetCompressor /FINAL lzma
  SetCompressorDictSize 32
!endif
Icon "assets\icon.ico"
UninstallIcon "assets\icon.ico"
CRCCheck force
ShowInstDetails show
ShowUninstDetails show
!include "MUI2.nsh"
!include "FileFunc.nsh"
!include "LogicLib.nsh"
!include "x64.nsh"
!define APPKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\DocTrans"
!define MUI_ABORTWARNING
Page custom ShowLocation LeaveLocation
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\DocTrans.exe"
!insertmacro MUI_PAGE_FINISH
UninstPage custom un.ShowOptions un.ConfirmOptions
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH
!insertmacro MUI_LANGUAGE "SimpChinese"

Var DataDir
Var Migrated
Var RuntimeDir

Var LocationEdit
Var SpaceLabel

Function ShowLocation
  !insertmacro MUI_HEADER_TEXT "选择安装位置" "可以使用非 C 盘的任意可写子目录。"
  nsDialogs::Create 1018
  Pop $0
  StrCmp $0 error 0 +2
    Abort
  ${NSD_CreateLabel} 0 4u 100% 14u "安装目录"
  Pop $0
  ${NSD_CreateDirRequest} 0 20u 73% 15u "$INSTDIR"
  Pop $LocationEdit
  ${NSD_CreateBrowseButton} 75% 19u 25% 17u "选择文件夹…"
  Pop $0
  ${NSD_OnClick} $0 BrowseLocation
  ${NSD_CreateLabel} 0 44u 100% 29u "可直接输入完整路径，例如 D:\Tools\DocTrans。$\r$\n浏览时选中 D:\Tools 即可，安装程序会创建 DocTrans 子目录。"
  Pop $0
  ${NSD_CreateLabel} 0 84u 100% 17u ""
  Pop $SpaceLabel
  ${NSD_CreateLabel} 0 105u 100% 24u "请选择空目录。程序、运行库和默认输出将保存在此处。"
  Pop $0
  ${NSD_OnChange} $LocationEdit UpdateSpace
  Push $LocationEdit
  Call UpdateSpace
  nsDialogs::Show
FunctionEnd

Function UpdateSpace
  Pop $0
  ${NSD_GetText} $LocationEdit $1
  ${GetRoot} "$1" $2
  SectionGetSize 0 $3
  IntOp $3 $3 / 1024
  IntOp $3 $3 + 1
  StrCpy $4 "所需空间约 $3 MB"
  StrLen $0 $2
  ${If} $0 == 2
    StrCpy $2 "$2\"
    System::Call 'kernel32::GetDiskFreeSpaceExW(w r2, *l .r5, p 0, p 0)i.r0'
    ${If} $0 != 0
      System::Int64Op $5 / 1048576
      Pop $5
      StrCpy $4 "$4     可用空间 $5 MB"
    ${EndIf}
  ${EndIf}
  ${NSD_SetText} $SpaceLabel "$4"
FunctionEnd

Function BrowseLocation
  Pop $0
  ; IFileOpenDialog with FOS_PICKFOLDERS | FOS_FORCEFILESYSTEM.
  System::Call 'ole32::CoCreateInstance(g "{DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7}", p 0, i 1, g "{D57C7288-D4AD-4768-BE02-9D969532D960}", *p .r0)i.r1'
  StrCmp $1 0 0 unavailable
  System::Call '$0->10(*i .r1)i.r2'
  StrCmp $2 0 0 failed
  IntOp $1 $1 | 0x60
  System::Call '$0->9(i r1)i.r2'
  StrCmp $2 0 0 failed
  System::Call '$0->17(w "选择安装位置 · 将自动添加 DocTrans 子目录")i'
  System::Call '$0->18(w "选择文件夹")i'
  System::Call '$0->3(p $HWNDPARENT)i.r1'
  StrCmp $1 0 0 close
  System::Call '$0->20(*p .r2)i.r1'
  StrCmp $1 0 0 failed
  ; IShellItem::GetDisplayName(SIGDN_FILESYSPATH)
  System::Call '$2->5(i 0x80058000, *p .r3)i.r1'
  System::Call '$2->2()'
  StrCmp $1 0 0 failed
  System::Call 'kernel32::lstrlenW(p r3)i.r4'
  System::Call '*$3(&w${NSIS_MAX_STRLEN} .r1)'
  System::Call 'ole32::CoTaskMemFree(p r3)'
  IntCmp $4 250 failed 0 failed
  ${GetFileName} "$1" $2
  ${If} $2 != "DocTrans"
    StrCpy $2 $1 1 -1
    StrCmp $2 "\" +2
      StrCpy $1 "$1\"
    StrCpy $1 "$1DocTrans"
  ${EndIf}
  System::Call '$0->2()'
  ${NSD_SetText} $LocationEdit "$1"
  Return
  close:
    System::Call '$0->2()'
    Return
  failed:
    System::Call '$0->2()'
  unavailable:
    MessageBox MB_ICONEXCLAMATION "无法选择此目录，请直接输入较短的完整安装路径。"
FunctionEnd

Function LeaveLocation
  ${NSD_GetText} $LocationEdit $INSTDIR
  Call ValidateLocation
FunctionEnd

Function .onInit
  SetShellVarContext current
  SetRegView 64
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "需要 64 位 Windows。" /SD IDOK
    Abort
  ${EndIf}
  ; /D= 指定的安装目录优先，绝不回退到用户 AppData。
  ${If} $INSTDIR == ""
    ReadRegStr $0 HKCU "${APPKEY}" "InstallLocation"
    ${If} $0 != ""
      StrCpy $INSTDIR "$0"
    ${Else}
      System::Call 'kernel32::GetDriveTypeW(w "D:\") i .r0'
      ${If} $0 == 3
        StrCpy $INSTDIR "D:\DocTrans"
      ${EndIf}
    ${EndIf}
  ${EndIf}
FunctionEnd

Function ValidateLocation
  StrCmp $INSTDIR "" invalid
  ; Resolve paths before creation without requiring the final component to exist.
  StrCpy $1 $INSTDIR 2 1
  StrCmp $1 ":\" 0 invalid
  StrCpy $1 $INSTDIR
  System::Call 'kernel32::GetFullPathNameW(w r1, i ${NSIS_MAX_STRLEN}, w .r2, p 0)i.r3'
  StrCmp $3 0 invalid
  IntCmp $3 260 invalid 0 invalid
  StrCpy $INSTDIR $2
  StrCpy $1 $INSTDIR 1 -1
  StrCmp $1 "\" 0 +2
    StrCpy $INSTDIR $INSTDIR -1
  ${GetRoot} "$INSTDIR" $0
  StrCmp $0 "" invalid
  StrCmp $0 "C:" systemdrive
  StrLen $1 $0
  StrCmp $1 2 0 invalid
  StrCmp $INSTDIR "$0\" invalid
  StrCmp $INSTDIR "$0" invalid
  StrCpy $2 "$0\"
  System::Call 'kernel32::GetDriveTypeW(w r2)i.r1'
  StrCmp $1 3 driveok
  StrCmp $1 2 0 invalid
  driveok:
  ReadRegStr $1 HKCU "${APPKEY}" "InstallLocation"
  ${If} $1 != ""
  ${AndIf} $1 != $INSTDIR
    MessageBox MB_ICONSTOP "已安装到 $1。更换位置前请先卸载，原数据会保留。" /SD IDOK
    Abort
  ${EndIf}
  ; 首次安装只接受空目录或卸载后留下的专用数据目录。
  ${If} $1 == ""
    IfFileExists "$INSTDIR\*.*" 0 empty
    FindFirst $2 $3 "$INSTDIR\*"
    loop:
      StrCmp $3 "" done
      StrCmp $3 "." next
      StrCmp $3 ".." next
      StrCmp $3 "data" 0 occupied
      IfFileExists "$INSTDIR\data\paths.ini" next occupied
    next:
      FindNext $2 $3
      Goto loop
    occupied:
      FindClose $2
      MessageBox MB_ICONSTOP "请选择一个空的专用目录，例如 D:\Tools\DocTrans。" /SD IDOK
      Abort
    done:
      FindClose $2
    empty:
  ${EndIf}
  ClearErrors
  CreateDirectory "$INSTDIR"
  IfErrors denied
  ClearErrors
  GetTempFileName $2 "$INSTDIR"
  IfErrors denied
  Delete "$2"
  SetErrorLevel 0
  Return
  systemdrive:
    MessageBox MB_ICONSTOP "请选择 C 盘以外的位置，例如 D:\Tools\DocTrans。" /SD IDOK
    Goto reject
  denied:
    MessageBox MB_ICONSTOP "无法创建目录或写入文件，请检查权限和磁盘空间。$\r$\n$INSTDIR" /SD IDOK
    Goto reject
  invalid:
    MessageBox MB_ICONSTOP "请输入本地磁盘上的完整子目录路径，例如 D:\Tools\DocTrans。" /SD IDOK
  reject:
    SetErrorLevel 2
    Abort
FunctionEnd
  ; 安装日志：同时输出到安装详情页和 $INSTDIR\install-deps.log
  Function DocTransLog
    Exch $R0
    DetailPrint $R0
    ClearErrors
    FileOpen $R1 "$INSTDIR\install-deps.log" a
    ${IfNot} ${Errors}
      FileSeek $R1 0 END
      FileWrite $R1 "$R0$\r$\n"
      FileClose $R1
    ${EndIf}
    Pop $R0
  FunctionEnd

  ; 旧版数据迁移：仅首次安装新版（data\paths.ini 不存在）时执行，升级/重装不覆盖现有数据。
  ; 依次 Push：源目录、目标目录。源不存在则跳过。
  Function DocTransCopyLegacyDir
    Pop $R3
    Pop $R2
    IfFileExists "$R2\*.*" 0 copyLegacyDone
      CreateDirectory "$R3"
      CopyFiles /SILENT "$R2\*.*" "$R3"
      Push "  [迁移] 已将旧版资料迁移到 $R3"
      Call DocTransLog
      StrCpy $Migrated "1"
    copyLegacyDone:
  FunctionEnd

  Function DocTransMigrateLegacy
    IfFileExists "$DataDir\paths.ini" 0 migrateStart
      Push "检测到已有 data\paths.ini，跳过旧版数据迁移（升级/重装保留现有数据）"
      Call DocTransLog
      Return
    migrateStart:
    Push "检查旧版数据并迁移到 $DataDir ..."
    Call DocTransLog
    ; 旧版后端数据在 %USERPROFILE%\.pdfutil 下（不是 %APPDATA%）
    Push "$PROFILE\.pdfutil\data"
    Push "$DataDir\database"
    Call DocTransCopyLegacyDir
    Push "$PROFILE\.pdfutil\upload"
    Push "$DataDir\upload"
    Call DocTransCopyLegacyDir
    Push "$PROFILE\.pdfutil\output"
    Push "$DataDir\output"
    Call DocTransCopyLegacyDir
    Push "$PROFILE\.pdfutil\logs"
    Push "$DataDir\logs"
    Call DocTransCopyLegacyDir
    ; 授权与本地存储：统一放入安装目录下的独立子目录。
    Push "$PROFILE\.pdfutil\license"
    Push "$DataDir\license"
    Call DocTransCopyLegacyDir
    Push "$PROFILE\.pdfutil\storage"
    Push "$DataDir\storage"
    Call DocTransCopyLegacyDir
    ; 旧版 Electron 配置（登录口令哈希等）：先旧后新，新版目录优先
    Push "$APPDATA\pdfutil-desktop\config"
    Push "$DataDir\config"
    Call DocTransCopyLegacyDir
    Push "$APPDATA\PDF-APP\config"
    Push "$DataDir\config"
    Call DocTransCopyLegacyDir
    ; 旧 %APPDATA%\pdfutil 只有 paths.ini，不迁移，在 data\paths.ini 重新生成
    IfFileExists "$APPDATA\pdfutil\paths.ini" 0 migrateDone
      Push "  [提示] 旧路径配置不再使用，新路径配置在 $DataDir\paths.ini"
      Call DocTransLog
    migrateDone:
  FunctionEnd

  Function DocTransWritePathsIni
    Push "写入数据目录与路径配置..."
    Call DocTransLog
    CreateDirectory "$DataDir\database"
    CreateDirectory "$DataDir\upload"
    CreateDirectory "$DataDir\output"
    CreateDirectory "$DataDir\logs"
    CreateDirectory "$DataDir\temp"
    CreateDirectory "$DataDir\config"
    CreateDirectory "$DataDir\cache\electron"
    FileOpen $0 "$DataDir\paths.ini" w
    FileWrite $0 "[Paths]$\r$\n"
    FileWrite $0 "InstallDir=$INSTDIR$\r$\n"
    FileWrite $0 "RuntimeDir=$RuntimeDir$\r$\n"
    FileWrite $0 "DataDir=$DataDir$\r$\n"
    FileWrite $0 "DataPath=$DataDir\database$\r$\n"
    FileWrite $0 "UploadDir=$DataDir\upload$\r$\n"
    FileWrite $0 "OutputDir=$DataDir\output$\r$\n"
    FileWrite $0 "LogsDir=$DataDir\logs$\r$\n"
    FileWrite $0 "ModelsDir=$INSTDIR\resources\models$\r$\n"
    FileWrite $0 "ScriptsDir=$INSTDIR\resources\scripts$\r$\n"
    FileWrite $0 "JarPath=$INSTDIR\resources\doctrans-admin.jar$\r$\n"
    FileWrite $0 "JavaExe=$RuntimeDir\jdk\bin\java.exe$\r$\n"
    FileWrite $0 "PythonExe=$RuntimeDir\python\python.exe$\r$\n"
    FileWrite $0 "PopplerBin=$RuntimeDir\poppler\Library\bin$\r$\n"
    FileWrite $0 "GhostscriptExe=$RuntimeDir\ghostscript\bin\gswin64c.exe$\r$\n"
    FileWrite $0 "LibreOfficeExe=$RuntimeDir\libreoffice\program\soffice.exe$\r$\n"
    FileClose $0
  FunctionEnd
Section "安装"
  Call ValidateLocation
  SetOutPath "$INSTDIR"
  SetOverwrite on
  ClearErrors
  File /r "dist\win-unpacked\*"
  IfErrors 0 +2
  Abort "程序文件未完整写入，请检查权限和磁盘空间。"
  StrCpy $DataDir "$INSTDIR\data"
  StrCpy $RuntimeDir "$INSTDIR\runtime"
  CreateDirectory "$DataDir"
  Call DocTransMigrateLegacy
  Call DocTransWritePathsIni
  SetRegView 64
  ClearErrors
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  IfErrors registrationFailed
  IfFileExists "$INSTDIR\Uninstall.exe" 0 registrationFailed
  WriteRegStr HKCU "${APPKEY}" "DisplayName" "DocTrans 档通"
  WriteRegStr HKCU "${APPKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${APPKEY}" "Publisher" "Alika"
  WriteRegStr HKCU "${APPKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${APPKEY}" "DisplayIcon" '"$INSTDIR\DocTrans.exe",0'
  WriteRegStr HKCU "${APPKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${APPKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${APPKEY}" "NoRepair" 1
  SectionGetSize 0 $0
  WriteRegDWORD HKCU "${APPKEY}" "EstimatedSize" $0
  IfErrors registrationFailed
  ReadRegStr $0 HKCU "${APPKEY}" "InstallLocation"
  StrCmp $0 "$INSTDIR" 0 registrationFailed
  ReadRegStr $0 HKCU "${APPKEY}" "UninstallString"
  StrCmp $0 '"$INSTDIR\Uninstall.exe"' 0 registrationFailed
  ReadRegStr $0 HKCU "${APPKEY}" "DisplayName"
  StrCmp $0 "DocTrans 档通" 0 registrationFailed
  CreateShortcut "$SMPROGRAMS\卸载 DocTrans 档通.lnk" "$INSTDIR\Uninstall.exe"
  CreateShortcut "$DESKTOP\档通 DocTrans.lnk" "$INSTDIR\DocTrans.exe"
  CreateShortcut "$SMPROGRAMS\档通 DocTrans.lnk" "$INSTDIR\DocTrans.exe"
  Goto registered
  registrationFailed:
    MessageBox MB_ICONSTOP "无法为当前用户登记卸载信息。请检查安装目录和当前用户权限后重试。$\r$\n$INSTDIR" /SD IDOK
    SetErrorLevel 3
    Abort
  registered:
SectionEnd

Var RemoveData
Var DataCheck

Function un.ShowOptions
  !insertmacro MUI_HEADER_TEXT "卸载档通" "请先退出程序。默认保留全部用户数据。"
  nsDialogs::Create 1018
  Pop $0
  ${If} $0 == error
    Abort
  ${EndIf}
  ${NSD_CreateLabel} 0 4u 100% 38u "将卸载 $INSTDIR 中的档通程序。保留数据后，重新安装到相同目录可继续使用。"
  Pop $0
  ${NSD_CreateCheckbox} 0 52u 100% 24u "同时删除授权、设置、历史记录、上传文件和默认转换结果"
  Pop $DataCheck
  ${NSD_CreateLabel} 0 84u 100% 40u "数据位置：$INSTDIR\data$\r$\n自选的外部输出目录不受影响。"
  Pop $0
  nsDialogs::Show
FunctionEnd

Function un.ConfirmOptions
  ${NSD_GetState} $DataCheck $RemoveData
  ${If} $RemoveData == ${BST_CHECKED}
    MessageBox MB_YESNO|MB_ICONEXCLAMATION|MB_DEFBUTTON2 "将永久删除 $INSTDIR\data 中的档通数据，包括默认输出文件。确认已经备份并继续？" IDYES +2
    Abort
  ${EndIf}
FunctionEnd

; Each call consumes one path. Never follow reparse points or truncate long paths.
Function un.RemoveOwned
  Exch $0
  Push $1
  Push $2
  Push $3
  System::Call 'kernel32::GetFileAttributesW(w r0)i.r3'
  IntOp $1 $3 & 0x400
  StrCmp $1 0 0 done
  IntOp $1 $3 & 0x10
  StrCmp $1 0 0 folder
  Delete "$0"
  Goto done
folder:
  StrLen $3 $0
  IntCmp $3 740 done 0 done
  FindFirst $1 $2 "$0\*"
loop:
  StrCmp $2 "" close
  StrCmp $2 "." next
  StrCmp $2 ".." next
  Push "$0\$2"
  Call un.RemoveOwned
next:
  FindNext $1 $2
  Goto loop
close:
  FindClose $1
  RMDir "$0"
done:
  Pop $3
  Pop $2
  Pop $1
  Pop $0
FunctionEnd

Function un.ClearData
  IfSilent done
  StrCmp $RemoveData 1 0 done
  IfFileExists "$INSTDIR\data\paths.ini" 0 done
  System::Call 'kernel32::GetFileAttributesW(w "$INSTDIR\data")i.r0'
  IntOp $0 $0 & 0x400
  StrCmp $0 0 0 done
  !macro removeOwned name
    Push "$INSTDIR\data\${name}"
    Call un.RemoveOwned
  !macroend
  !insertmacro removeOwned "license"
  !insertmacro removeOwned "config"
  !insertmacro removeOwned "database"
  !insertmacro removeOwned "storage"
  !insertmacro removeOwned "cache"
  !insertmacro removeOwned "logs"
  !insertmacro removeOwned "temp"
  !insertmacro removeOwned "upload"
  !insertmacro removeOwned "output"
  !insertmacro removeOwned "data"
  !insertmacro removeOwned "electron"
  !insertmacro removeOwned "appdata"
  !insertmacro removeOwned ".pdfutil"
  Delete "$INSTDIR\data\paths.ini"
  RMDir "$INSTDIR\data"
  IfFileExists "$INSTDIR\data\*.*" 0 done
  MessageBox MB_OK "有文件未删除，请检查 $INSTDIR\data。"
done:
FunctionEnd

Section "Uninstall"
  SetRegView 64
  SetShellVarContext current
  ReadRegStr $0 HKCU "${APPKEY}" "InstallLocation"
  ${If} $0 != $INSTDIR
    Abort "安装目录与卸载记录不一致，未删除任何文件。"
  ${EndIf}
  SetOutPath "$TEMP"
  ; 不按进程名强杀。程序仍在运行时保留卸载入口，允许退出后重试。
  ClearErrors
  Delete "$INSTDIR\DocTrans.exe"
  IfErrors 0 +2
  Abort "请退出档通后重新卸载。"
  !include "dist\remove-files.nsh"
  Delete "$SMPROGRAMS\卸载 DocTrans 档通.lnk"
  Delete "$DESKTOP\档通 DocTrans.lnk"
  Delete "$SMPROGRAMS\档通 DocTrans.lnk"
  Delete "$INSTDIR\install-deps.log"
  Call un.ClearData
  DeleteRegKey HKCU "${APPKEY}"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
