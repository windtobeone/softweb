@echo off
chcp 65001 >nul
title Sync Software Catalog

echo ===================================================================
echo   Scanning all platform metadata and updating catalog table...
echo ===================================================================
echo.

cd /d "%~dp0\.."
.\soft-sync.exe -sync-catalog

echo.
echo Catalog update complete.
pause
