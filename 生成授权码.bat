@echo off
chcp 65001 >nul
setlocal
echo.
echo ========================================
echo   格式转换工具 - 授权码生成器
echo ========================================
echo.

REM 定位仓库根目录（脚本所在目录），切到授权码生成器源码目录
set "REPO_ROOT=%~dp0"
set "GEN_DIR=%REPO_ROOT%tools\license-generator"
if not exist "%GEN_DIR%\LicenseGenerator.java" (
    echo [错误] 未找到授权码生成器源码: %GEN_DIR%\LicenseGenerator.java
    echo 请确认本脚本位于仓库根目录，且 tools\license-generator 目录完整
    pause
    exit /b 1
)
cd /d "%GEN_DIR%"

REM 自动探测 JDK（需要 javac，版本 ^>= 11）
set "JAVA_BIN="

REM 1) JAVA_HOME
if defined JAVA_HOME call :try_jdk "%JAVA_HOME%\bin"

REM 2) PATH 中的 javac
if not defined JAVA_BIN (
    for /f "delims=" %%P in ('where javac 2^>nul') do (
        if not defined JAVA_BIN (
            for %%D in ("%%~dpP.") do call :try_jdk "%%~fD"
        )
    )
)

REM 3) 常见安装目录通配
if not defined JAVA_BIN (
    for %%R in (
        "C:\Program Files\PDFUtil"
        "C:\Program Files\Java"
        "C:\Program Files\Eclipse Adoptium"
        "C:\Program Files\Microsoft"
        "C:\Program Files\Amazon Corretto"
        "D:\Java"
        "D:\Program Files\Java"
        "D:\Program Files\Eclipse Adoptium"
    ) do (
        if not defined JAVA_BIN (
            for /d %%D in ("%%~R\jdk-*") do (
                if not defined JAVA_BIN call :try_jdk "%%D\bin"
            )
        )
    )
)

if not defined JAVA_BIN (
    echo [错误] 未找到可用的 JDK（需要 javac，版本 ^>= 11）
    echo 请安装 JDK 11 或更高版本，并满足以下任一条件后重试：
    echo   1. 设置环境变量 JAVA_HOME 指向 JDK 安装目录
    echo   2. 把 JDK 的 bin 目录加入 PATH
    echo   3. 安装到常见目录，如 C:\Program Files\Java\jdk-17
    echo 下载地址: https://adoptium.net/zh-CN/temurin/releases/?version=17
    pause
    exit /b 1
)

echo [信息] 使用 JDK: %JAVA_BIN%

REM 清理旧的编译文件（避免Java版本不兼容）
if exist "LicenseGenerator.class" (
    echo [信息] 检测到旧的编译文件，正在清理并重新编译...
    del "LicenseGenerator.class"
)

echo [信息] 正在编译授权码生成器...
"%JAVA_BIN%\javac" -encoding UTF-8 LicenseGenerator.java
if errorlevel 1 (
    echo [错误] 编译失败
    pause
    exit /b 1
)
echo [成功] 编译完成
echo.

REM 运行授权码生成器
echo 正在启动授权码生成器...
echo.
"%JAVA_BIN%\java" LicenseGenerator

echo.
pause
exit /b 0

REM ---- 子程序：校验候选 bin 目录是否为 JDK ^>= 11，是则设置 JAVA_BIN ----
:try_jdk
if defined JAVA_BIN goto :eof
if not exist "%~1\javac.exe" goto :eof
if not exist "%~1\java.exe" goto :eof
set "JDK_VER="
for /f "tokens=3" %%V in ('"%~1\java.exe" -version 2^>^&1 ^| findstr /i "version"') do (
    if not defined JDK_VER set "JDK_VER=%%~V"
)
if not defined JDK_VER goto :eof
REM 解析主版本号：17.0.x 取 17；旧式 1.8.0 取 8
set "JDK_MAJOR="
set "JDK_MINOR="
for /f "tokens=1,2 delims=." %%A in ("%JDK_VER%") do (
    set "JDK_MAJOR=%%A"
    set "JDK_MINOR=%%B"
)
if "%JDK_MAJOR%"=="1" set "JDK_MAJOR=%JDK_MINOR%"
REM 主版本号须为纯数字且 ^>= 11
set /a "JDK_MAJOR_NUM=%JDK_MAJOR%" 2>nul
if not "%JDK_MAJOR_NUM%"=="%JDK_MAJOR%" goto :eof
if %JDK_MAJOR_NUM% LSS 11 goto :eof
set "JAVA_BIN=%~1"
goto :eof
