@echo off
setlocal EnableExtensions DisableDelayedExpansion
chcp 65001 >nul
echo DocTrans - License Generator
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

echo No license keys found.
echo If you have issued licenses before, press N and restore your original keys.
choice /C YN /M "First use only - create a new key pair?"
if not "%ERRORLEVEL%"=="1" goto cancel
"%JAVA_BIN%\java.exe" -Dfile.encoding=UTF-8 -cp "%JAVA_BIN%" LicenseGenerator.java keygen
if errorlevel 1 goto keyerror
if not exist "license-private.txt" goto keyerror
if not exist "license-public.txt" goto keyerror
echo Keep license-private.txt private and back it up securely.
echo Configure DocTrans with the public key from license-public.txt.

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
echo Public key found. Restore the matching license-private.txt in this folder:
echo "%CD%"
set "RESULT=1"
goto done

:cancel
echo Cancelled. No keys created.
set "RESULT=1"
goto done

:keyerror
echo Key setup failed. Check the files and folder permissions.
set "RESULT=1"
goto done

:missing
echo Missing tools\license-generator\LicenseGenerator.java
set "RESULT=1"
goto done

:nojava
echo Java 11 or newer with compiler support is required.
set "RESULT=1"

:done
popd
pause
exit /b %RESULT%
