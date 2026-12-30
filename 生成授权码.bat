@echo off
setlocal EnableExtensions DisableDelayedExpansion
chcp 65001 >nul
echo DocTrans - 授权码生成器
set "ROOT=%~dp0"
pushd "%ROOT%tools\license-generator" || exit /b 1
if not exist "LicenseGenerator.java" goto missing

set "JAVA_BIN="
call :probe "%ROOT%electron-app\dist\win-unpacked\runtime\jdk\bin"
if not defined JAVA_BIN if defined JAVA_HOME call :probe "%JAVA_HOME%\bin"
if not defined JAVA_BIN for /f "delims=" %%P in ('where.exe javac.exe 2^>nul') do if not defined JAVA_BIN call :probe "%%~dpP."
if not defined JAVA_BIN for /f "delims=" %%P in ('where.exe java.exe 2^>nul') do if not defined JAVA_BIN call :probe "%%~dpP."
if not defined JAVA_BIN for %%R in ("%ProgramFiles%\Java" "%ProgramFiles%\Eclipse Adoptium" "%ProgramFiles%\Zulu" "%ProgramFiles%\Microsoft" "%ProgramFiles%\Amazon Corretto" "D:\Java" "D:\Program Files\Java" "D:\Program Files\Eclipse Adoptium") do (
    for /d %%D in ("%%~R\jdk*" "%%~R\zulu*") do if not defined JAVA_BIN call :probe "%%~fD\bin"
)
if not defined JAVA_BIN goto nojava

echo [JDK] "%JAVA_BIN%\java.exe"
if exist "license-private.txt" goto issue
if exist "license-public.txt" goto restore
if defined PDFUTIL_LICENSE_PUBLIC_KEY goto restore

echo [首次使用] 当前目录没有授权密钥。
echo 如果以前发过授权码，请按 N 并找回原密钥。新密钥签发的授权码需要客户端使用对应的新公钥。
choice /C YN /N /M "首次使用，创建新的授权密钥？[Y/N] "
if not "%ERRORLEVEL%"=="1" goto cancel
"%JAVA_BIN%\java.exe" -Dfile.encoding=UTF-8 -cp "%JAVA_BIN%" LicenseGenerator.java keygen
if errorlevel 1 goto keyerror
if not exist "license-private.txt" goto keyerror
if not exist "license-public.txt" goto keyerror
echo [重要] 请安全备份 license-private.txt，不要把私钥发给客户或放进安装包。
echo [提示] 客户端必须配置 license-public.txt 中的公钥才能验证授权码。

:issue
"%JAVA_BIN%\java.exe" -Dfile.encoding=UTF-8 -cp "%JAVA_BIN%" LicenseGenerator.java
set "RESULT=%ERRORLEVEL%"
goto done

:probe
if not exist "%~1\java.exe" exit /b 0
rem Java 11 introduced source-file mode. Verify both that option and the compiler module.
"%~1\java.exe" --source 11 --describe-module jdk.compiler >nul 2>&1
if not errorlevel 1 set "JAVA_BIN=%~f1"
exit /b 0

:restore
echo [停止] 已有公钥但缺少私钥，请将配套的 license-private.txt 恢复到以下目录。
echo "%CD%"
set "RESULT=1"
goto done

:cancel
echo 已取消，未创建密钥。
set "RESULT=1"
goto done

:keyerror
echo [错误] 密钥初始化未完成，请检查当前目录的文件和写入权限。
set "RESULT=1"
goto done

:missing
echo [错误] 找不到 tools\license-generator\LicenseGenerator.java
set "RESULT=1"
goto done

:nojava
echo [错误] 未找到支持源码运行的 Java 11 或更高版本。请检查项目内的 runtime\jdk 或本机 JDK。
set "RESULT=1"

:done
popd
pause
exit /b %RESULT%
