# SoftWeb & Soft-Sync 一键全栈启动脚本 (PowerShell 原生版)
Write-Host "===================================================================" -ForegroundColor Cyan
Write-Host "  SoftWeb 软件门户与自动化同步引擎 (一键全栈启动)" -ForegroundColor Green
Write-Host "===================================================================" -ForegroundColor Cyan

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RootDir = Split-Path -Parent $ScriptDir
Set-Location $RootDir

Write-Host "`n[1/2] 正在启动 SoftWeb 门户主服务 (http://127.0.0.1:8080)..." -ForegroundColor Yellow
Start-Process -FilePath ".\softweb.exe" -WindowStyle Normal

Start-Sleep -Seconds 2

Write-Host "[2/2] 正在启动 soft-sync 自动化常驻同步守护进程..." -ForegroundColor Yellow
Start-Process -FilePath ".\soft-sync.exe" -WindowStyle Normal

Write-Host "`n===================================================================" -ForegroundColor Cyan
Write-Host "  全栈服务已成功启动！" -ForegroundColor Green
Write-Host "  - SoftWeb 门户地址: http://127.0.0.1:8080" -ForegroundColor White
Write-Host "  - 管理后台地址:     http://127.0.0.1:8080/admin.html (admin / 111111)" -ForegroundColor White
Write-Host "  - 自动化同步引擎:   常驻后台自动定时调度" -ForegroundColor White
Write-Host "===================================================================" -ForegroundColor Cyan
