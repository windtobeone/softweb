@echo off
title SoftWeb - 注册开机自启服务

:: 检查是否具备管理员权限，若无则自动申请提权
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
    echo [提示] 服务可能已注册，正在尝试直接启动...
)

echo.
echo [2/2] 正在启动 SoftWeb 服务...
softweb.exe service start

echo.
echo ==========================================================
echo 恭喜！SoftWeb 服务现已在后台静默运行并设置开机自启。
echo 局域网访问地址: http://127.0.0.1:8080
echo 后台管理页面:   http://127.0.0.1:8080/admin.html
echo 默认管理员账号: admin / admin123
echo ==========================================================
echo.
pause