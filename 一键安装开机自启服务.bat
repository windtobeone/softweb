@echo off
chcp 65001 >nul
title SoftWeb - 安装并启动系统自启服务

:: 检查是否具备管理员权限
net session >nul 2>&1
if %errorLevel% neq 0 (
    echo [提示] 正在申请管理员权限...
    powershell -Command "Start-Process '%~0' -Verb RunAs"
    exit /b
)

cd /d "%~dp0"

echo ==========================================================
echo   SoftWeb 局域网软件分发中心 - 服务自动安装程序
echo ==========================================================
echo.

echo [1/2] 正在注册为 Windows 系统自启服务...
softweb.exe service install
if %errorLevel% neq 0 (
    echo.
    echo [错误] 服务注册失败，请检查上方错误提示。
    pause
    exit /b
)

echo.
echo [2/2] 正在立即启动 SoftWeb 服务...
softweb.exe service start
if %errorLevel% neq 0 (
    echo [提示] 服务可能已在运行中。
)

echo.
echo ==========================================================
echo 🎉 安装完成！SoftWeb 服务现已在后台静默运行并设置开机自启。
echo 🌐 访问地址: http://127.0.0.1:8080
echo ⚙️ 管理后台: http://127.0.0.1:8080/admin.html
echo ==========================================================
echo.
pause