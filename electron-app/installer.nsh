Unicode true
RequestExecutionLevel user
Name "档通 DocTrans"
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
!define MUI_DIRECTORYPAGE_TEXT_TOP "请选择非 C 盘上的专用文件夹。程序、运行库和默认输出都保存在这里。请勿选择盘符根目录。"
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE ValidateLocation
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\DocTrans.exe"
!insertmacro MUI_PAGE_FINISH
!define MUI_UNCONFIRMPAGE_TEXT_TOP "请先退出档通。卸载只删除随程序安装的文件，保留 data 文件夹中的授权、设置、记录和转换结果。"
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH
!insertmacro MUI_LANGUAGE "SimpChinese"

Var DataDir
Var Migrated
Var RuntimeDir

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
  GetFullPathName $INSTDIR "$INSTDIR"
  ${GetRoot} "$INSTDIR" $0
  StrCmp $0 "" invalid
  StrCmp $0 "C:" invalid
  StrLen $1 $0
  StrCmp $1 2 0 invalid
  StrCmp $INSTDIR "$0\" invalid
  StrCmp $INSTDIR "$0" invalid
  System::Call 'kernel32::GetDriveTypeW(w "$0\") i .r1'
  StrCmp $1 3 +2
  StrCmp $1 2 0 invalid
  ReadRegStr $1 HKCU "${APPKEY}" "InstallLocation"
  ${If} $1 != ""
  ${AndIf} $1 != $INSTDIR
    MessageBox MB_ICONSTOP "已安装到 $1。更换位置前请先卸载，原数据会保留。" /SD IDOK
    Abort
  ${EndIf}
  ; 首次安装只接受空目录或卸载后留下的专用数据目录。
  ${If} $1 == ""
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
      MessageBox MB_ICONSTOP "请选择一个空的专用目录，例如 D:\DocTrans。" /SD IDOK
      Abort
    done:
      FindClose $2
  ${EndIf}
  ClearErrors
  CreateDirectory "$INSTDIR"
  IfErrors invalid
  GetTempFileName $2 "$INSTDIR"
  IfErrors invalid
  Delete "$2"
  SetErrorLevel 0
  Return
  invalid:
    MessageBox MB_ICONSTOP "请选择非 C 盘上可写的文件夹，例如 D:\DocTrans 或 E:\DocTrans。" /SD IDOK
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
      Push "  [迁移] $R2 -> $R3"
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
    Push "$DataDir\data"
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
    ; 授权与本地存储：后端按 user.home\.pdfutil 查找，main.js 已把 user.home 指向 data 目录。
    Push "$PROFILE\.pdfutil\license"
    Push "$DataDir\.pdfutil\license"
    Call DocTransCopyLegacyDir
    Push "$PROFILE\.pdfutil\storage"
    Push "$DataDir\.pdfutil\storage"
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
      Push "  [提示] 旧 $APPDATA\pdfutil\paths.ini 不再使用，新路径配置在 $DataDir\paths.ini"
      Call DocTransLog
    migrateDone:
  FunctionEnd

  Function DocTransWritePathsIni
    Push "写入数据目录与路径配置..."
    Call DocTransLog
    CreateDirectory "$DataDir\data"
    CreateDirectory "$DataDir\upload"
    CreateDirectory "$DataDir\output"
    CreateDirectory "$DataDir\logs"
    CreateDirectory "$DataDir\temp"
    CreateDirectory "$DataDir\config"
    CreateDirectory "$DataDir\electron"
    FileOpen $0 "$DataDir\paths.ini" w
    FileWrite $0 "[Paths]$\r$\n"
    FileWrite $0 "InstallDir=$INSTDIR$\r$\n"
    FileWrite $0 "RuntimeDir=$RuntimeDir$\r$\n"
    FileWrite $0 "DataDir=$DataDir$\r$\n"
    FileWrite $0 "DataPath=$DataDir\data$\r$\n"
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
  WriteRegStr HKCU "${APPKEY}" "DisplayName" "档通 DocTrans"
  WriteRegStr HKCU "${APPKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${APPKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${APPKEY}" "DisplayIcon" "$INSTDIR\DocTrans.exe"
  WriteRegStr HKCU "${APPKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  IfErrors 0 +2
  Abort "写入卸载信息失败"
  CreateShortcut "$DESKTOP\档通 DocTrans.lnk" "$INSTDIR\DocTrans.exe"
  CreateShortcut "$SMPROGRAMS\档通 DocTrans.lnk" "$INSTDIR\DocTrans.exe"
SectionEnd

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
  Delete "$DESKTOP\档通 DocTrans.lnk"
  Delete "$SMPROGRAMS\档通 DocTrans.lnk"
  Delete "$INSTDIR\install-deps.log"
  DeleteRegKey HKCU "${APPKEY}"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
