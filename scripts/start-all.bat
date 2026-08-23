@echo off
chcp 65001 >nul
title SoftWeb & Soft-Sync 一键全栈启动脚本

echo ===================================================================
echo     SoftWeb 全平台软件门户与自动化同步引擎 (一键全栈启动)
echo ===================================================================
echo.

cd /d "%~dp0\.."

echo [1/2] 正在启动 SoftWeb 门户主服务 (http://127.0.0.1:8080)...
start "SoftWeb Web Server" .\softweb.exe

timeout /t 2 /nobreak >nul

echo [2/2] 正在启动 soft-sync 自动化常驻同步守护进程...
start "SoftSync Sync Engine Daemon" .\soft-sync.exe

echo.
echo ===================================================================
echo  全栈服务已成功启动！
echo  - SoftWeb 门户地址: http://127.0.0.1:8080
echo  - 管理后台地址:     http://127.0.0.1:8080/admin.html (admin / 111111)
echo  - 自动化同步引擎:   常驻后台自动定时调度 (Cron: 0 0 3 * * ?)
echo ===================================================================
pause
