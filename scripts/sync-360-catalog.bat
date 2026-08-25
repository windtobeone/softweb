@echo off
chcp 65001 >nul
title 仅更新 360 软件宝库大盘元数据
echo ===================================================================
echo   Scanning 360 Software Baoku metadata and updating catalog...
echo ===================================================================
echo.

cd /d "%~dp0\.."
.\soft-sync.exe -sync-catalog -source 360

echo.
echo 360 catalog update complete.
pause
