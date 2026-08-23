@echo off
chcp 65001 >nul
title SoftWeb and SoftSync Startup

echo ===================================================================
echo   SoftWeb Software Portal and Sync Engine Stack
echo ===================================================================
echo.

cd /d "%~dp0\.."

echo [1/2] Starting SoftWeb Portal Server at http://127.0.0.1:8080 ...
start "SoftWeb Web Server" .\softweb.exe

timeout /t 2 /nobreak >nul

echo [2/2] Starting SoftSync Sync Engine Daemon ...
start "SoftSync Engine Daemon" .\soft-sync.exe

echo.
echo ===================================================================
echo   Stack services started successfully!
echo   - Web Portal:   http://127.0.0.1:8080
echo   - Admin Panel:  http://127.0.0.1:8080/admin.html (admin / 111111)
echo   - Sync Engine:  Running daemon in background
echo ===================================================================
echo.
pause
