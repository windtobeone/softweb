@echo off
chcp 65001 >nul
title Trigger Software Sync Once

echo ===================================================================
echo   Running single-pass sync for subscribed targets...
echo ===================================================================
echo.

cd /d "%~dp0\.."
.\soft-sync.exe -run-once

echo.
echo Sync round complete.
pause
