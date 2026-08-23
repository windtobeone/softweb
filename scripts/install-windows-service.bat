@echo off
chcp 65001 >nul
title Install SoftSync Windows Service

echo ===================================================================
echo   SoftSync Windows Service Registration Tool
echo ===================================================================
echo.

cd /d "%~dp0\.."

set SERVICE_NAME=SoftSyncService
set BIN_PATH=%~dp0..\soft-sync.exe

net session >nul 2>&1
if %errorlevel% neq 0 (
    echo [ERROR] Please right-click this script and select Run as Administrator.
    pause
    exit /b 1
)

echo Registering Windows Service: %SERVICE_NAME% ...
sc create %SERVICE_NAME% binPath= "\"%BIN_PATH%\"" start= auto displayname= "SoftSync Software Sync Engine"

if %errorlevel% equ 0 (
    sc failure %SERVICE_NAME% reset= 86400 actions= restart/5000/restart/10000/restart/60000
    echo Starting service...
    sc start %SERVICE_NAME%
    echo.
    echo Service installed and started successfully.
) else (
    echo Failed to create service with sc.exe. You can also use NSSM:
    echo   nssm install SoftSync "%BIN_PATH%"
    echo   nssm start SoftSync
)

pause
