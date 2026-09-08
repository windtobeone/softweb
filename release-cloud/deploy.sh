#!/bin/bash
set -e

echo "=================================================================="
echo " 🚀 微软 Winget 一体化优雅守护服务 - 一键安装助手 (Ubuntu/Debian)"
echo "=================================================================="

# 1. 检查并自动安装 git 依赖
if ! command -v git &> /dev/null; then
    echo "📦 正在自动安装系统 git 依赖..."
    apt-get update -qq && apt-get install -y -qq git
    echo "✅ git 安装完成！"
fi

ARCH=$(uname -m)
INSTALL_DIR="/opt/winget-builder"
WEB_DIR="/var/www/winget"

mkdir -p $INSTALL_DIR
mkdir -p $WEB_DIR

# 2. 根据 CPU 架构复制对应二进制程序
if [ "$ARCH" = "x86_64" ]; then
    echo "⚙️ 检测到 CPU 架构: x86_64 (AMD64)"
    cp -f winget-builder-linux-amd64 $INSTALL_DIR/winget-builder
elif [ "$ARCH" = "aarch64" ] || [ "$ARCH" = "arm64" ]; then
    echo "⚙️ 检测到 CPU 架构: aarch64 (ARM64)"
    cp -f winget-builder-linux-arm64 $INSTALL_DIR/winget-builder
else
    echo "❌ 未知系统架构: $ARCH"
    exit 1
fi

chmod +x $INSTALL_DIR/winget-builder

# 3. 安装并配置 Systemd 系统守护服务
echo "⚙️ 正在注册 Linux Systemd 守护服务..."
cp -f winget-builder.service /etc/systemd/system/winget-builder.service
systemctl daemon-reload
systemctl enable winget-builder
systemctl restart winget-builder

# 4. 获取本机外部 IP
PUBLIC_IP=$(curl -s -m 3 ifconfig.me 2>/dev/null || hostname -I | awk '{print $1}')

echo ""
echo "=================================================================="
echo " 🎉 微软 Winget 一体化优雅守护服务已成功启动！"
echo "=================================================================="
echo "🌐 网页控制台 / 状态: http://${PUBLIC_IP}:8080/"
echo "📥 静态聚合下载链接: http://${PUBLIC_IP}:8080/winget.json.gz"
echo "🔍 纯 JSON 状态数据: http://${PUBLIC_IP}:8080/status"
echo ""
echo "🛠️ 常用管理指令 (极其优雅)："
echo "   ▶ 查看运行状态: sudo systemctl status winget-builder"
echo "   ▶ 查看实时流水: sudo journalctl -u winget-builder -f"
echo "   ▶ 重启守护服务: sudo systemctl restart winget-builder"
echo "   ▶ 停止守护服务: sudo systemctl stop winget-builder"
echo "=================================================================="
