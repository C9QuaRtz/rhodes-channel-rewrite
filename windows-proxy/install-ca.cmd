@echo off
chcp 65001 >nul
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0install-ca.ps1"
set "RC=%ERRORLEVEL%"
echo.
if not "%RC%"=="0" echo [错误] 根证书安装失败，退出码 %RC%
pause
exit /b %RC%
