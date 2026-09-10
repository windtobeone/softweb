Write-Host "====================================================" -ForegroundColor Cyan
Write-Host " 🚀 正在交叉编译 winget-builder 纯静态 Linux 二进制" -ForegroundColor Cyan
Write-Host "====================================================" -ForegroundColor Cyan

$releaseDir = "D:\dev\release-cloud"
if (-not (Test-Path $releaseDir)) {
    New-Item -ItemType Directory -Force -Path $releaseDir | Out-Null
}

# 1. 编译 Linux AMD64 (x86_64)
Write-Host "⏳ [1/2] 正在编译 Linux AMD64 (x86_64)..." -ForegroundColor Yellow
$env:CGO_ENABLED="0"
$env:GOOS="linux"
$env:GOARCH="amd64"
go build -ldflags="-s -w" -o "$releaseDir/winget-builder-linux-amd64" ./cmd/winget-builder
if ($LASTEXITCODE -eq 0) {
    Write-Host "✅ Linux AMD64 编译成功: $releaseDir/winget-builder-linux-amd64" -ForegroundColor Green
} else {
    Write-Host "❌ Linux AMD64 编译失败" -ForegroundColor Red
}

# 2. 编译 Linux ARM64 (aarch64)
Write-Host "⏳ [2/2] 正在编译 Linux ARM64 (aarch64)..." -ForegroundColor Yellow
$env:CGO_ENABLED="0"
$env:GOOS="linux"
$env:GOARCH="arm64"
go build -ldflags="-s -w" -o "$releaseDir/winget-builder-linux-arm64" ./cmd/winget-builder
if ($LASTEXITCODE -eq 0) {
    Write-Host "✅ Linux ARM64 编译成功: $releaseDir/winget-builder-linux-arm64" -ForegroundColor Green
}

# 恢复环境变量
$env:GOOS="windows"
$env:GOARCH="amd64"

# 3. 自动打包生成发布 Zip 压缩包
$zipFile = "D:\dev\SoftWeb-Winget-Cloud-Builder.zip"
Write-Host "⏳ [3/3] 正在生成发布压缩包: $zipFile ..." -ForegroundColor Yellow
if (Test-Path $zipFile) {
    Remove-Item -Force $zipFile
}
Compress-Archive -Path "$releaseDir\*" -DestinationPath $zipFile -Force
Write-Host "✅ 成功打包: $zipFile" -ForegroundColor Green

Write-Host "====================================================" -ForegroundColor Cyan
Write-Host " 🎉 云端发布套件与安装包已准备就绪: $zipFile" -ForegroundColor Green
Write-Host "====================================================" -ForegroundColor Cyan
