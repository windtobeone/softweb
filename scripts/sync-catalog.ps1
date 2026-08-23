# 扫描全平台软件元数据并更新大盘表 (PowerShell 原生版)
Write-Host "===================================================================" -ForegroundColor Cyan
Write-Host "  正在扫描 Windows/macOS/国内源全量软件元数据并更新至大盘表..." -ForegroundColor Green
Write-Host "===================================================================" -ForegroundColor Cyan

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RootDir = Split-Path -Parent $ScriptDir
Set-Location $RootDir

& .\soft-sync.exe -sync-catalog

Write-Host "`n扫描更新完毕！请在 SoftWeb 管理后台 [自动化同步大盘] 刷新查看。" -ForegroundColor Green
