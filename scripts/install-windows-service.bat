@echo off
chcp 65001 >nul
title 安装 SoftSync 为 Windows 守护服务

echo ===================================================================
echo     SoftSync 自动化同步引擎 Windows 系统后台服务注册工具
echo ===================================================================
echo.

cd /d "%~dp0\.."

set SERVICE_NAME=SoftSyncService
set BIN_PATH=%~dp0..\soft-sync.exe

echo 正在检查管理员运行权限...
net session >nul 2>&1
if %errorlevel% neq 0 (
    echo [错误] 请右键点击本脚本，选择【以管理员身份运行】！
    pause
    exit /b 1
)

echo 正在注册 Windows 服务 [%SERVICE_NAME%]...
sc create %SERVICE_NAME% binPath= "\"%BIN_PATH%\"" start= auto displayname= "SoftSync Software Sync Engine"

if %errorlevel% equ 0 (
    echo.
    echo 服务注册成功！正在配置服务自动故障重启...
    sc failure %SERVICE_NAME% reset= 86400 actions= restart/5000/restart/10000/restart/60000
    echo 正在启动服务...
    sc start %SERVICE_NAME%
    echo.
    echo ===================================================================
    echo  SoftSync 守护服务已成功启动并设置为开机自启！
    echo ===================================================================
) else (
    echo.
    echo [提示] 如果 sc create 启动服务遇到限制，建议使用 NSSM (Non-Sucking Service Manager) 进行托管：
    echo   nssm install SoftSync "%BIN_PATH%"
    echo   nssm start SoftSync
)

pause
