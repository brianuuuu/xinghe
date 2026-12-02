@echo off
setlocal
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0xinghe-ctl.ps1" start %*
exit /b %ERRORLEVEL%
