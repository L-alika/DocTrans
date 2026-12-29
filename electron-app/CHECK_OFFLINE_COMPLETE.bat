@echo off
setlocal
cd /d "%~dp0"
node scripts\fetch-embedded.js --check
exit /b %errorlevel%
