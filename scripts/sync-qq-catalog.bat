@echo off
chcp 65001 >nul
title 仅更新腾讯软件中心大盘元数据
echo ===================================================================
echo   Scanning Tencent QQSoft metadata and updating catalog...
echo ===================================================================
echo.

cd /d "%~dp0\.."
.\soft-sync.exe -sync-catalog -source qq

echo.
echo QQSoft catalog update complete.
pause
