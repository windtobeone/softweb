#!/bin/bash
set -e

echo "===================================================="
echo " 🚀 微软 Winget 云端聚合源一键部署助手 (Ubuntu/Debian)"
echo "===================================================="

ARCH=$(uname -m)
INSTALL_DIR="/opt/winget-builder"
WEB_DIR="/var/www/winget"

mkdir -p $INSTALL_DIR
mkdir -p $WEB_DIR

if [ "$ARCH" = "x86_64" ]; then
    cp winget-builder-linux-amd64 $INSTALL_DIR/winget-builder
elif [ "$ARCH" = "aarch64" ]; then
    cp winget-builder-linux-arm64 $INSTALL_DIR/winget-builder
else
    echo "❌ 未知架构: $ARCH，请确认当前机器架构"
    exit 1
fi

chmod +x $INSTALL_DIR/winget-builder

echo "📁 安装目录已就绪: $INSTALL_DIR"
echo "🌐 静态输出目录: $WEB_DIR"

# 创建初次构建并设置定时任务 (每 2 小时自动构建一次)
CRON_JOB="0 */2 * * * cd $INSTALL_DIR ; ./winget-builder -repo /opt/winget-repo -output $WEB_DIR/winget.json.gz -git-update > /var/log/winget-builder.log 2>&1"

(crontab -l 2>/dev/null | grep -v "winget-builder" ; echo "$CRON_JOB") | crontab -

echo "✅ Crontab 定时任务已自动注入 (每 2 小时更新一次微软源)！"
echo ""
echo "💡 首次立即执行测试构建："
echo "   cd $INSTALL_DIR && ./winget-builder -repo /opt/winget-repo -output $WEB_DIR/winget.json.gz -git-update"
echo ""
echo "🎉 部署完成！"
