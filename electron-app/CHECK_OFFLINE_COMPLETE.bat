@echo off
chcp 65001 >nul
setlocal EnableDelayedExpansion
echo ========================================
echo    档通 DocTrans 离线依赖完整性检查
echo ========================================
echo.
echo 清单与 scripts\fetch-embedded.js / installer.nsh 保持一致。
echo 缺包时先运行: npm run fetch-embedded
echo.

set "EMBEDDED_DIR=%~dp0embedded"
set "DEPS_DIR=%~dp0deploy-package"
set "MISSING_COUNT=0"
set "WARN_COUNT=0"

echo [1/3] 检查便携运行时离线包（embedded）...
echo.

call :check_file "01_jdk-11.0.30.7-hotspot.zip" "Temurin JDK 11 便携 zip"
call :check_file "02_python-3.10.9-embed-amd64.zip" "Python 3.10.9 嵌入版 zip"
call :check_file "04_Release-25.12.0-0.zip" "Poppler 25.12.0 便携 zip"
call :check_file "06_VC_redist.x64.exe" "Visual C++ Runtime（唯一系统级组件）"
call :check_file "07_get-pip.py" "get-pip.py（嵌入版 Python 离线装 pip）"

:: Ghostscript 为构建机预解压的便携目录树（官方安装器禁用静默安装）
if exist "%EMBEDDED_DIR%\ghostscript-portable\bin\gswin64c.exe" (
    echo [OK] Ghostscript 便携目录树 ghostscript-portable\bin\gswin64c.exe
) else (
    echo [MISSING] Ghostscript 便携目录树 ghostscript-portable\bin\gswin64c.exe
    set /a MISSING_COUNT+=1
)

:: LibreOffice 为可选组件，缺失只警告
if exist "%EMBEDDED_DIR%\05_LibreOffice_26.2.1_Win_x86-64.msi" (
    echo [OK] LibreOffice 26.2.1 MSI（可选组件）
) else (
    echo [WARN] LibreOffice MSI 缺失（可选组件，Office 转 PDF 将不可用）
    set /a WARN_COUNT+=1
)

echo.
echo [2/3] 检查 Python 离线 whl（deploy-package）...
echo.

if exist "%DEPS_DIR%" (
    set "WHEEL_COUNT=0"
    for %%F in ("%DEPS_DIR%\*.whl") do set /a WHEEL_COUNT+=1
    if !WHEEL_COUNT! GEQ 1 (
        echo [OK] Python 依赖包（!WHEEL_COUNT! 个 wheel 文件）
    ) else (
        echo [MISSING] deploy-package 中没有任何 whl
        set /a MISSING_COUNT+=1
    )
    call :check_wheel "PyMuPDF-"
    call :check_wheel "rapidocr_onnxruntime-"
    call :check_wheel "pdf2image-"
    call :check_wheel "numpy-"
    call :check_wheel "onnxruntime-"
    call :check_wheel "opencv_python-"
    call :check_wheel "pillow-"
) else (
    echo [MISSING] deploy-package 目录不存在
    set /a MISSING_COUNT+=1
)

echo.
echo [3/3] 检查后端 JAR...
echo.
if exist "%~dp0..\doctrans-admin\target\doctrans-admin.jar" (
    echo [OK] doctrans-admin\target\doctrans-admin.jar
) else (
    echo [MISSING] doctrans-admin\target\doctrans-admin.jar（请先在仓库根目录执行 mvn package）
    set /a MISSING_COUNT+=1
)

echo.
echo ========================================
echo    检查结果
echo ========================================
echo.

if %MISSING_COUNT% EQU 0 (
    echo [SUCCESS] 必需离线依赖完整（可选组件警告 %WARN_COUNT% 项）。
    echo.
    echo 构建安装程序（构建前会自动再跑一遍 --check，缺包直接失败）:
    echo   cd electron-app ^&^& npm run build:win
    echo 产物: electron-app\dist\DocTrans-Setup-^<version^>.exe
) else (
    echo [FAIL] 发现 %MISSING_COUNT% 个必需文件缺失，不能构建（避免打出残包）。
    echo.
    echo 补齐方法（仅构建机需要联网）:
    echo   cd electron-app ^&^& npm run fetch-embedded
    echo Ghostscript 解压需要构建机装有 7-Zip；详见 scripts\fetch-embedded.js 头部说明。
)

echo.
pause
exit /b %MISSING_COUNT%

:check_file
if exist "%EMBEDDED_DIR%\%~1" (
    echo [OK] %~2（%~1）
) else (
    echo [MISSING] %~2（%~1）
    set /a MISSING_COUNT+=1
)
goto :eof

:check_wheel
if exist "%DEPS_DIR%\%~1*.whl" (
    echo [OK] %~1*.whl
) else (
    echo [MISSING] %~1*.whl
    set /a MISSING_COUNT+=1
)
goto :eof
