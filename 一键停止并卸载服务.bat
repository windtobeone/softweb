@echo off
chcp 65001 >nul
title SoftWeb - 停止并卸载系统服务

:: 检查是否具备管理员权限
net session >nul 2>&1
if %errorLevel% neq 0 (
    echo [提示] 正在申请管理员权限...
    powershell -Command "Start-Process '%~0' -Verb RunAs"
    exit /b
)

cd /d "%~dp0"

echo ==========================================================
echo   SoftWeb 局域网软件分发中心 - 服务卸载程序
echo ==========================================================
echo.

echo 正在停止并卸载 SoftWeb 服务...
softweb.exe service uninstall

echo.
echo ==========================================================
echo ✅ SoftWeb 系统服务已成功卸载并清除开机自启。
echo ==========================================================
echo.
pause