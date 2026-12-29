; 档通 DocTrans NSIS 安装器自定义逻辑（electron-builder include）
;
; 便携化布局（装哪就在哪，不往 C 盘系统目录写依赖与数据）：
;   $INSTDIR\DocTrans.exe                主程序
;   $INSTDIR\resources\                  jar / models / scripts，以及待解压的离线包
;                                        embedded\ + deploy-package\（装完即删，回收体积）
;   $INSTDIR\runtime\jdk\                Temurin JDK 11 便携 zip 解压
;   $INSTDIR\runtime\python\             Python 3.10 嵌入版 + Lib\site-packages 离线 whl
;   $INSTDIR\runtime\poppler\            Poppler 便携 zip 解压（Library\bin\pdftoppm.exe）
;   $INSTDIR\runtime\ghostscript\        Ghostscript 便携目录树（bin\gswin64c.exe）
;   $INSTDIR\runtime\libreoffice\        LibreOffice 可选组件（MSI 管理映像解压，program\soffice.exe）
;   $INSTDIR\data\{data,upload,output,logs,temp,config,electron}
;                                        全部用户数据；paths.ini 也放在 data\ 下
;
; 约束：
; - perMachine=false（见 package.json）：默认装到当前用户目录且可改选任意盘符，
;   数据写在安装目录下必须保证当前用户可写，故不能用 Program Files 的系统级安装。
; - 本安装器不读、不改 JAVA_HOME 与系统 PATH；运行时由 main.js 只拼子进程 PATH。
; - 唯一系统级动作是 Visual C++ 运行库：它是 Windows 系统组件、无法便携，
;   检测到缺失才静默安装（会弹 UAC，用户拒绝则记为缺失，不中断安装）。
; - Ghostscript 官方安装器自 10.01 起禁用静默安装且无便携 zip，故构建机用
;   scripts/fetch-embedded.js 预先解压为 embedded\ghostscript-portable\ 目录树，
;   这里只拷贝目录，不运行其安装器、不写注册表。
; - LibreOffice 体积大（MSI 约 350MB、解压约 1.5GB），作为可选组件：
;   交互安装时询问，静默安装默认装；不装则 Office 转 PDF 不可用，其余功能正常。
; - 单项依赖失败只记日志并在结束时汇总提示，不中断整体安装；
;   但构建期已由 fetch-embedded.js --check 保证离线包齐全，正常不会缺包。

!macro customHeader
  !include "LogicLib.nsh"
!ifndef BUILD_UNINSTALLER

  Var EmbeddedDir
  Var DeployDir
  Var RuntimeDir
  Var DataDir
  Var DepsMissing
  Var Migrated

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

  ; 记录一项缺失/失败的依赖（不中断安装，结束时汇总）
  Function DocTransMarkMissing
    Exch $R0
    Push "  [警告] $R0 未就绪，相关功能可能不可用"
    Call DocTransLog
    StrCpy $DepsMissing "$DepsMissing$R0；"
    Pop $R0
  FunctionEnd

  ; 用 PowerShell Expand-Archive 解压 zip（隐藏窗口，输出进安装日志，不弹黑框）
  ; 依次 Push：zip 路径、目标目录；退出码留在 $0
  Function DocTransExpandZip
    Pop $R3
    Pop $R2
    Push "  正在解压 $R2 ..."
    Call DocTransLog
    CreateDirectory "$R3"
    nsExec::ExecToLog `"$WINDIR\System32\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -Command "Expand-Archive -LiteralPath '$R2' -DestinationPath '$R3' -Force"`
    Pop $0
    Push "  解压退出码 $0"
    Call DocTransLog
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
    ; 授权与本地存储：后端按 user.home\.pdfutil 查找，main.js 已把 user.home 指向 data\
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

  Function DocTransInstallVCRuntime
    Push "[依赖 1/8] 检查 Visual C++ Runtime（唯一系统级组件）..."
    Call DocTransLog
    ReadRegDWORD $0 HKLM "SOFTWARE\Microsoft\VisualStudio\14.0\VC\Runtimes\x64" "Installed"
    ${If} $0 == 1
      Push "  [OK] Visual C++ Runtime 已安装"
      Call DocTransLog
      Delete "$EmbeddedDir\06_VC_redist.x64.exe"
      Return
    ${EndIf}
    IfFileExists "$EmbeddedDir\06_VC_redist.x64.exe" 0 vcMissing
      Push "  正在静默安装 Visual C++ Runtime（系统组件，可能弹 UAC）..."
      Call DocTransLog
      ExecWait '"$EmbeddedDir\06_VC_redist.x64.exe" /install /quiet /norestart' $0
      ${If} $0 == 0
      ${OrIf} $0 == 3010
      ${OrIf} $0 == 1638
        Push "  [OK] Visual C++ Runtime 安装完成（退出码 $0）"
        Call DocTransLog
        Delete "$EmbeddedDir\06_VC_redist.x64.exe"
      ${Else}
        Push "Visual C++ Runtime（安装退出码 $0，可能拒绝了 UAC）"
        Call DocTransMarkMissing
      ${EndIf}
      Return
    vcMissing:
    Push "Visual C++ Runtime（离线包缺失）"
    Call DocTransMarkMissing
  FunctionEnd

  Function DocTransInstallJava
    Push "[依赖 2/8] 安装便携 JDK 11 到 runtime\jdk ..."
    Call DocTransLog
    IfFileExists "$EmbeddedDir\01_jdk-11.0.30.7-hotspot.zip" javaExtract
      IfFileExists "$RuntimeDir\jdk\bin\java.exe" 0 javaMissing
        Push "  [OK] 离线包缺失但已有 runtime\jdk，保留现有版本"
        Call DocTransLog
        Return
      javaMissing:
      Push "Java 11（离线包缺失）"
      Call DocTransMarkMissing
      Return
    javaExtract:
    RMDir /r "$RuntimeDir\jdk"
    RMDir /r "$RuntimeDir\_extract-jdk"
    Push "$EmbeddedDir\01_jdk-11.0.30.7-hotspot.zip"
    Push "$RuntimeDir\_extract-jdk"
    Call DocTransExpandZip
    ; zip 内是 jdk-11.0.30+7\ 一层目录，展平为 runtime\jdk
    FindFirst $R0 $R1 "$RuntimeDir\_extract-jdk\jdk-*"
    ${If} $R1 != ""
      Rename "$RuntimeDir\_extract-jdk\$R1" "$RuntimeDir\jdk"
    ${EndIf}
    FindClose $R0
    RMDir /r "$RuntimeDir\_extract-jdk"
    IfFileExists "$RuntimeDir\jdk\bin\java.exe" 0 javaFailed
      Push "  [OK] JDK 已就绪：$RuntimeDir\jdk\bin\java.exe"
      Call DocTransLog
      Delete "$EmbeddedDir\01_jdk-11.0.30.7-hotspot.zip"
      Return
    javaFailed:
    Push "Java 11（解压后未找到 bin\java.exe）"
    Call DocTransMarkMissing
  FunctionEnd

  Function DocTransInstallPython
    Push "[依赖 3/8] 安装 Python 3.10 嵌入版到 runtime\python ..."
    Call DocTransLog
    IfFileExists "$EmbeddedDir\02_python-3.10.9-embed-amd64.zip" pythonExtract
      IfFileExists "$RuntimeDir\python\python.exe" 0 pythonMissing
        Push "  [OK] 离线包缺失但已有 runtime\python，保留现有版本"
        Call DocTransLog
        Return
      pythonMissing:
      Push "Python 3.10 嵌入版（离线包缺失）"
      Call DocTransMarkMissing
      Return
    pythonExtract:
    RMDir /r "$RuntimeDir\python"
    Push "$EmbeddedDir\02_python-3.10.9-embed-amd64.zip"
    Push "$RuntimeDir\python"
    Call DocTransExpandZip
    IfFileExists "$RuntimeDir\python\python.exe" 0 pythonFailed
    ; 嵌入版默认 ._pth 里 import site 被注释、且不含 site-packages，必须重写，
    ; 否则 pip 装到 Lib\site-packages 的包 import 不到。相对路径以 python.exe 目录为基准。
    CreateDirectory "$RuntimeDir\python\Lib\site-packages"
    FileOpen $0 "$RuntimeDir\python\python310._pth" w
    FileWrite $0 "python310.zip$\r$\n"
    FileWrite $0 ".$\r$\n"
    FileWrite $0 "Lib\site-packages$\r$\n"
    FileWrite $0 "import site$\r$\n"
    FileClose $0
    IfFileExists "$EmbeddedDir\07_get-pip.py" 0 pipMissing
      Push "  正在为嵌入版 Python 离线安装 pip..."
      Call DocTransLog
      nsExec::ExecToLog '"$RuntimeDir\python\python.exe" "$EmbeddedDir\07_get-pip.py" --no-index --find-links "$EmbeddedDir\bootstrap" --disable-pip-version-check'
      Pop $0
      Push "  get-pip 退出码 $0"
      Call DocTransLog
      nsExec::ExecToLog '"$RuntimeDir\python\python.exe" -m pip --version'
      Pop $0
      ${If} $0 == 0
        Push "  [OK] Python 嵌入版与 pip 已就绪：$RuntimeDir\python\python.exe"
        Call DocTransLog
        Delete "$EmbeddedDir\02_python-3.10.9-embed-amd64.zip"
        Delete "$EmbeddedDir\07_get-pip.py"
        RMDir /r "$EmbeddedDir\bootstrap"
        Return
      ${EndIf}
      Push "Python pip（get-pip 后 pip 不可用）"
      Call DocTransMarkMissing
      Return
    pipMissing:
    Push "Python pip（07_get-pip.py 离线包缺失）"
    Call DocTransMarkMissing
    Return
    pythonFailed:
    Push "Python 3.10 嵌入版（解压后未找到 python.exe）"
    Call DocTransMarkMissing
  FunctionEnd

  Function DocTransInstallGhostscript
    Push "[依赖 4/8] 安装 Ghostscript 便携目录到 runtime\ghostscript ..."
    Call DocTransLog
    IfFileExists "$EmbeddedDir\ghostscript-portable\bin\gswin64c.exe" gsCopy
      IfFileExists "$RuntimeDir\ghostscript\bin\gswin64c.exe" 0 gsMissing
        Push "  [OK] 离线包缺失但已有 runtime\ghostscript，保留现有版本"
        Call DocTransLog
        Return
      gsMissing:
      Push "Ghostscript（便携目录树缺失）"
      Call DocTransMarkMissing
      Return
    gsCopy:
    RMDir /r "$RuntimeDir\ghostscript"
    CreateDirectory "$RuntimeDir\ghostscript"
    CopyFiles /SILENT "$EmbeddedDir\ghostscript-portable\*.*" "$RuntimeDir\ghostscript"
    IfFileExists "$RuntimeDir\ghostscript\bin\gswin64c.exe" 0 gsFailed
      Push "  [OK] Ghostscript 已就绪：$RuntimeDir\ghostscript\bin\gswin64c.exe"
      Call DocTransLog
      RMDir /r "$EmbeddedDir\ghostscript-portable"
      Return
    gsFailed:
    Push "Ghostscript（拷贝后未找到 bin\gswin64c.exe）"
    Call DocTransMarkMissing
  FunctionEnd

  Function DocTransInstallPoppler
    Push "[依赖 5/8] 安装 Poppler 便携包到 runtime\poppler ..."
    Call DocTransLog
    IfFileExists "$EmbeddedDir\04_Release-25.12.0-0.zip" popplerExtract
      IfFileExists "$RuntimeDir\poppler\Library\bin\pdftoppm.exe" 0 popplerMissing
        Push "  [OK] 离线包缺失但已有 runtime\poppler，保留现有版本"
        Call DocTransLog
        Return
      popplerMissing:
      Push "Poppler（离线包缺失）"
      Call DocTransMarkMissing
      Return
    popplerExtract:
    RMDir /r "$RuntimeDir\poppler"
    RMDir /r "$RuntimeDir\_extract-poppler"
    Push "$EmbeddedDir\04_Release-25.12.0-0.zip"
    Push "$RuntimeDir\_extract-poppler"
    Call DocTransExpandZip
    ; zip 内是 poppler-25.12.0\ 一层目录，展平为 runtime\poppler
    FindFirst $R0 $R1 "$RuntimeDir\_extract-poppler\poppler-*"
    ${If} $R1 != ""
      Rename "$RuntimeDir\_extract-poppler\$R1" "$RuntimeDir\poppler"
    ${EndIf}
    FindClose $R0
    RMDir /r "$RuntimeDir\_extract-poppler"
    IfFileExists "$RuntimeDir\poppler\Library\bin\pdftoppm.exe" 0 popplerFailed
      Push "  [OK] Poppler 已就绪：$RuntimeDir\poppler\Library\bin\pdftoppm.exe"
      Call DocTransLog
      Delete "$EmbeddedDir\04_Release-25.12.0-0.zip"
      Return
    popplerFailed:
    Push "Poppler（解压后未找到 Library\bin\pdftoppm.exe）"
    Call DocTransMarkMissing
  FunctionEnd

  Function DocTransInstallLibreOffice
    Push "[依赖 6/8] LibreOffice 可选组件（Office 转 PDF 需要）..."
    Call DocTransLog
    IfFileExists "$EmbeddedDir\05_LibreOffice_26.2.1_Win_x86-64.msi" loPrompt
      IfFileExists "$RuntimeDir\libreoffice\program\soffice.exe" 0 loAbsent
        Push "  [OK] 离线包缺失但已有 runtime\libreoffice，保留现有版本"
        Call DocTransLog
        Return
      loAbsent:
      Push "  [提示] 安装包未含 LibreOffice（可选组件），Office 转 PDF 将不可用"
      Call DocTransLog
      Return
    loPrompt:
    ${IfNot} ${Silent}
      MessageBox MB_YESNO|MB_ICONQUESTION "是否安装 LibreOffice 便携组件？$\r$\n$\r$\n它用于 Office 文档转 PDF，解压后约占用 1.5GB 磁盘，全部放在安装目录的 runtime\libreoffice 下，不写系统目录。$\r$\n$\r$\n选择“否”将跳过（其余功能正常，之后重装可补装）。" IDYES loInstall
      Push "  [跳过] 用户选择不安装 LibreOffice，Office 转 PDF 将不可用"
      Call DocTransLog
      Delete "$EmbeddedDir\05_LibreOffice_26.2.1_Win_x86-64.msi"
      Return
    ${EndIf}
    loInstall:
    Push "  正在把 LibreOffice MSI 解压为便携目录 runtime\libreoffice（耗时较长）..."
    Call DocTransLog
    RMDir /r "$RuntimeDir\libreoffice"
    CreateDirectory "$RuntimeDir"
    ; msiexec /a 是管理映像解压：只释放文件到 TARGETDIR，不注册、不写系统目录
    nsExec::ExecToLog '"$SYSDIR\msiexec.exe" /a "$EmbeddedDir\05_LibreOffice_26.2.1_Win_x86-64.msi" TARGETDIR="$RuntimeDir\libreoffice" /qn /norestart'
    Pop $0
    Push "  LibreOffice 解压退出码 $0"
    Call DocTransLog
    IfFileExists "$RuntimeDir\libreoffice\program\soffice.exe" 0 loFailed
      Push "  [OK] LibreOffice 已就绪：$RuntimeDir\libreoffice\program\soffice.exe"
      Call DocTransLog
      Delete "$RuntimeDir\libreoffice\*.msi"
      Delete "$EmbeddedDir\05_LibreOffice_26.2.1_Win_x86-64.msi"
      Return
    loFailed:
    Push "LibreOffice（解压后未找到 program\soffice.exe）"
    Call DocTransMarkMissing
  FunctionEnd

  Function DocTransInstallPythonDeps
    Push "[依赖 7/8] 离线安装 Python 依赖到 runtime\python\Lib\site-packages ..."
    Call DocTransLog
    IfFileExists "$RuntimeDir\python\python.exe" 0 depsNoPython
    IfFileExists "$DeployDir\*.whl" depsInstall
      ; 无 whl 时若现有 runtime 已能 import，视为保留成功（升级容错）
      nsExec::ExecToLog '"$RuntimeDir\python\python.exe" -c "import rapidocr_onnxruntime"'
      Pop $0
      ${If} $0 == 0
        Push "  [OK] whl 缺失但现有 Python 依赖可用，保留"
        Call DocTransLog
        Return
      ${EndIf}
      Push "Python 依赖（deploy-package 离线 whl 缺失）"
      Call DocTransMarkMissing
      Return
    depsNoPython:
    Push "Python 依赖（无可用嵌入版 Python）"
    Call DocTransMarkMissing
    Return
    depsInstall:
    ; 全部离线：--no-index + --find-links 指向随包 whl，--target 装进便携 Python，
    ; 不碰系统 Python、不联网。分三批与旧版一致，降低离线解析冲突面。
    nsExec::ExecToLog '"$RuntimeDir\python\python.exe" -m pip install --no-index --find-links="$DeployDir" --target="$RuntimeDir\python\Lib\site-packages" --upgrade --disable-pip-version-check --no-warn-script-location --quiet numpy Pillow opencv-python onnxruntime'
    Pop $0
    Push "  基础依赖安装退出码 $0"
    Call DocTransLog
    nsExec::ExecToLog '"$RuntimeDir\python\python.exe" -m pip install --no-index --find-links="$DeployDir" --target="$RuntimeDir\python\Lib\site-packages" --upgrade --disable-pip-version-check --no-warn-script-location rapidocr-onnxruntime'
    Pop $0
    Push "  RapidOCR 安装退出码 $0"
    Call DocTransLog
    nsExec::ExecToLog '"$RuntimeDir\python\python.exe" -m pip install --no-index --find-links="$DeployDir" --target="$RuntimeDir\python\Lib\site-packages" --upgrade --disable-pip-version-check --no-warn-script-location --quiet pdf2image pymupdf shapely pyclipper PyYAML tqdm'
    Pop $0
    Push "  PDF 依赖安装退出码 $0"
    Call DocTransLog
    nsExec::ExecToLog '"$RuntimeDir\python\python.exe" -c "import rapidocr_onnxruntime, fitz, pdf2image, cv2, onnxruntime, PIL, yaml, shapely, pyclipper, tqdm; print(1)"'
    Pop $0
    ${If} $0 == 0
      Push "  [OK] Python 依赖安装完成并通过 import 验证"
      Call DocTransLog
    ${Else}
      Push "Python 依赖（关键包 import 验证失败）"
      Call DocTransMarkMissing
    ${EndIf}
  FunctionEnd

  Function DocTransWritePathsIni
    Push "[依赖 8/8] 写入数据目录与路径配置..."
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
!endif
!macroend

!macro customInstall
  StrCpy $EmbeddedDir "$INSTDIR\resources\embedded"
  StrCpy $DeployDir "$INSTDIR\resources\deploy-package"
  StrCpy $RuntimeDir "$INSTDIR\runtime"
  StrCpy $DataDir "$INSTDIR\data"
  StrCpy $DepsMissing ""
  StrCpy $Migrated ""

  CreateDirectory "$RuntimeDir"
  CreateDirectory "$DataDir"

  ; 数据在安装目录下，目录必须可写（选到 Program Files 等受保护目录时提前警告）
  ClearErrors
  FileOpen $0 "$DataDir\.write-test" w
  ${If} ${Errors}
    Push "[警告] $DataDir 不可写，应用数据将无法保存；建议改装到当前用户可写的目录（如 D 盘）"
    Call DocTransLog
    ${IfNot} ${Silent}
      MessageBox MB_ICONEXCLAMATION "安装目录 $INSTDIR 对当前用户不可写，档通 DocTrans 的数据（在 data 子目录）将无法保存。$\r$\n$\r$\n建议卸载后改装到可写目录，例如 D:\DocTrans。"
    ${EndIf}
  ${Else}
    FileClose $0
    Delete "$DataDir\.write-test"
  ${EndIf}

  Push "开始便携化安装：依赖解压到 $RuntimeDir，数据目录 $DataDir，日志 $INSTDIR\install-deps.log"
  Call DocTransLog

  Call DocTransMigrateLegacy
  Call DocTransInstallVCRuntime
  Call DocTransInstallJava
  Call DocTransInstallPython
  Call DocTransInstallGhostscript
  Call DocTransInstallPoppler
  Call DocTransInstallLibreOffice
  Call DocTransInstallPythonDeps
  Call DocTransWritePathsIni

  ${If} $DepsMissing == ""
    ; 全部就绪后删掉离线源包，安装目录只留解压后的 runtime，避免双份占用
    RMDir /r "$EmbeddedDir"
    RMDir /r "$DeployDir"
    Push "全部依赖就绪，离线源包已清理。"
    Call DocTransLog
    ${If} $Migrated == "1"
      ${IfNot} ${Silent}
        MessageBox MB_ICONINFORMATION "档通 DocTrans 已安装到 $INSTDIR。$\r$\n$\r$\n已把旧版数据迁移到 $DataDir；旧目录未删除，确认无误后可手动清理 %USERPROFILE%\.pdfutil 与 %APPDATA%\PDF-APP。"
      ${EndIf}
    ${EndIf}
  ${Else}
    Push "依赖检查完成，以下未就绪：$DepsMissing（离线源包保留在 resources 下以便排查）"
    Call DocTransLog
    ${IfNot} ${Silent}
      MessageBox MB_ICONEXCLAMATION "应用已安装，但以下依赖未就绪，相关功能可能不可用：$\r$\n$\r$\n$DepsMissing$\r$\n$\r$\n请查看日志 $INSTDIR\install-deps.log，或重新运行安装程序修复。"
    ${EndIf}
  ${EndIf}
!macroend

!macro customUnInstall
  ; 只停止本应用进程；Java 只停命令行含 doctrans-admin.jar 的后端，不动其他 Java 程序。
  ; 全部经 nsExec 静默执行（PowerShell 隐藏窗口），卸载过程不弹黑框。
  DetailPrint "正在停止档通 DocTrans 进程..."
  nsExec::ExecToLog '"$SYSDIR\taskkill.exe" /IM "DocTrans.exe" /F'
  Pop $0
  nsExec::ExecToLog '"$SYSDIR\taskkill.exe" /IM "PDF-APP.exe" /F'
  Pop $0
  nsExec::ExecToLog `"$WINDIR\System32\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -Command "Get-CimInstance Win32_Process | Where-Object { $$_.Name -eq 'java.exe' -and $$_.CommandLine -like '*doctrans-admin.jar*' } | ForEach-Object { Stop-Process -Id $$_.ProcessId -Force -ErrorAction SilentlyContinue }"`
  Pop $0

  ; 清理旧版遗留快捷方式（本版快捷方式由 electron-builder 删除）
  Delete "$DESKTOP\PDFUtil.lnk"
  Delete "$DESKTOP\格式转换工具.lnk"
  Delete "$SMPROGRAMS\格式转换工具.lnk"
  RMDir /r "$SMPROGRAMS\PDFUtil"

  ; 本版从未读/改 JAVA_HOME 与系统 PATH，卸载也不触碰它们；
  ; JDK/Python/Poppler/Ghostscript/LibreOffice 都在 $INSTDIR\runtime 内，随下面一并删除。
  ; Visual C++ 运行库是系统共享组件，保留不卸载（可在 Windows 设置中移除）。
  ${IfNot} ${isUpdated}
    DetailPrint "正在删除便携运行时 runtime 与离线源包..."
    RMDir /r "$INSTDIR\runtime"
    RMDir /r "$INSTDIR\resources\embedded"
    RMDir /r "$INSTDIR\resources\deploy-package"
    Delete "$INSTDIR\install-deps.log"
    DetailPrint "Visual C++ 运行库为系统共享组件，未被卸载。"

    ; 询问是否保留用户数据；静默卸载默认保留。升级（isUpdated）不走这里，数据与 runtime 保留。
    ${IfNot} ${Silent}
      MessageBox MB_YESNO|MB_ICONQUESTION "是否保留档通 DocTrans 的应用数据（转换记录、输出文件、配置与授权）？$\r$\n$\r$\n数据位于 $INSTDIR\data。选择“否”将删除该目录，以及旧版遗留的 %APPDATA%\pdfutil、%APPDATA%\PDF-APP、%APPDATA%\pdfutil-desktop。" IDYES docTransKeepData
      RMDir /r "$INSTDIR\data"
      RMDir /r "$APPDATA\pdfutil"
      RMDir /r "$APPDATA\PDF-APP"
      RMDir /r "$APPDATA\pdfutil-desktop"
      docTransKeepData:
    ${EndIf}
  ${EndIf}
!macroend
