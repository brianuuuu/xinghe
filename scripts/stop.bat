@echo off
setlocal
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0xinghe-ctl.ps1" stop %*
exit /b %ERRORLEVEL%
