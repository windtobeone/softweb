# 触发一轮全自动软件同步 (PowerShell 原生版)
Write-Host "===================================================================" -ForegroundColor Cyan
Write-Host "  正在执行一轮全自动软件同步 (拉取 -> 解析 -> 下载 -> 校验 -> 入库)" -ForegroundColor Green
Write-Host "===================================================================" -ForegroundColor Cyan

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RootDir = Split-Path -Parent $ScriptDir
Set-Location $RootDir

& .\soft-sync.exe -run-once

Write-Host "`n本轮同步执行完成！" -ForegroundColor Green
