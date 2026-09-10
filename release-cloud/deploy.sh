#!/bin/bash
set -e

echo "=================================================================="
echo " 🚀 微软 Winget 一体化优雅守护服务 - 一键安装助手 (Ubuntu/Debian)"
echo "=================================================================="

# 0. 检查 root 权限
if [ "$(id -u)" -ne 0 ]; then
    echo "❌ 权限不足，请使用 root 或 sudo 运行此脚本: sudo ./deploy.sh"
    exit 1
fi

# 1. 检查并自动安装 git 依赖
if ! command -v git &> /dev/null; then
    echo "📦 正在自动安装系统 git 依赖..."
    apt-get update -qq && apt-get install -y -qq git
    echo "✅ git 安装完成！"
fi

# 2. 交互式或参数化获取服务运行端口 (方式 B)
DEFAULT_PORT=8080
CLI_PORT=""

if [ -n "$1" ]; then
    if [ "$1" = "--port" ] && [ -n "$2" ]; then
        CLI_PORT="$2"
    elif [[ "$1" =~ ^--port=(.*)$ ]]; then
        CLI_PORT="${BASH_REMATCH[1]}"
    elif [[ "$1" =~ ^[0-9]+$ ]]; then
        CLI_PORT="$1"
    fi
fi

# 端口冲突检测函数
check_port_in_use() {
    local p="$1"
    # 如果是已有的 winget-builder 自身占用，视为正常升级重启
    if systemctl is-active --quiet winget-builder 2>/dev/null; then
        if command -v ss &>/dev/null; then
            if ss -tulpn 2>/dev/null | grep -E ":${p}\b" | grep -q "winget-builder"; then
                return 1
            fi
        fi
    fi

    if command -v ss &>/dev/null; then
        ss -tuln 2>/dev/null | grep -E -q ":${p}\b" && return 0 || return 1
    elif command -v netstat &>/dev/null; then
        netstat -tuln 2>/dev/null | grep -E -q ":${p}\b" && return 0 || return 1
    elif command -v lsof &>/dev/null; then
        lsof -i :"$p" &>/dev/null && return 0 || return 1
    fi
    return 1
}

if [ -n "$CLI_PORT" ]; then
    PORT="$CLI_PORT"
    if ! [[ "$PORT" =~ ^[0-9]+$ ]] || [ "$PORT" -lt 1 ] || [ "$PORT" -gt 65535 ]; then
        echo "❌ 错误: 传入的端口 [$PORT] 不合法 (有效范围: 1-65535)"
        exit 1
    fi
    if check_port_in_use "$PORT"; then
        echo "⚠️ 警告: 检测到端口 ${PORT} 当前已被其他系统进程占用！请确认是否会冲突。"
    fi
else
    while true; do
        read -r -p "👉 请输入服务运行端口 [默认: ${DEFAULT_PORT}]: " USER_PORT
        PORT="${USER_PORT:-$DEFAULT_PORT}"

        if ! [[ "$PORT" =~ ^[0-9]+$ ]] || [ "$PORT" -lt 1 ] || [ "$PORT" -gt 65535 ]; then
            echo "❌ 端口号必须是 1 到 65535 之间的有效整数，请重新输入！"
            continue
        fi

        if check_port_in_use "$PORT"; then
            echo "⚠️ 警告: 检测到端口 ${PORT} 当前已被系统其他进程占用！"
            read -r -p "❓ 是否强行使用该端口 (输入 y 继续，或直接敲回车换其他端口): " FORCE_USE
            if [ "$FORCE_USE" = "y" ] || [ "$FORCE_USE" = "Y" ]; then
                break
            else
                continue
            fi
        fi
        break
    done
fi

echo "✅ 服务将监听在端口: ${PORT}"

ARCH=$(uname -m)
INSTALL_DIR="/opt/winget-builder"
WEB_DIR="/var/www/winget"

mkdir -p $INSTALL_DIR
mkdir -p $WEB_DIR

# 3. 根据 CPU 架构复制对应二进制程序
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

# 4. 动态安装并配置 Systemd 系统守护服务 (使用指定端口 ${PORT})
echo "⚙️ 正在配置并注册 Linux Systemd 守护服务 (监听端口 :${PORT})..."
cat <<EOF > /etc/systemd/system/winget-builder.service
[Unit]
Description=Microsoft Winget Cloud Aggregator Daemon Service
Documentation=https://github.com/microsoft/winget-pkgs
After=network.target network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
WorkingDirectory=/opt/winget-builder
Environment="TZ=Asia/Shanghai"
ExecStart=/opt/winget-builder/winget-builder -listen :${PORT} -interval 2h -repo /opt/winget-repo -output /var/www/winget/winget.json.gz
Restart=always
RestartSec=10
LimitNOFILE=65535
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable winget-builder
systemctl restart winget-builder

# 5. 获取本机外部 IP
PUBLIC_IP=$(curl -s -m 3 ifconfig.me 2>/dev/null || hostname -I | awk '{print $1}')

echo ""
echo "=================================================================="
echo " 🎉 微软 Winget 一体化优雅守护服务已成功启动！"
echo "=================================================================="
echo "🌐 网页控制台 / 状态: http://${PUBLIC_IP}:${PORT}/"
echo "📥 静态聚合下载链接: http://${PUBLIC_IP}:${PORT}/winget.json.gz"
echo "🔍 纯 JSON 状态数据: http://${PUBLIC_IP}:${PORT}/status"
echo ""
echo "💡 防火墙/安全组提醒: 若外网无法访问，请确保云服务商控制台已放行 TCP ${PORT} 端口"
echo ""
echo "🛠️ 常用管理指令 (极其优雅)："
echo "   ▶ 查看运行状态: sudo systemctl status winget-builder"
echo "   ▶ 查看实时流水: sudo journalctl -u winget-builder -f"
echo "   ▶ 重启守护服务: sudo systemctl restart winget-builder"
echo "   ▶ 停止守护服务: sudo systemctl stop winget-builder"
echo "=================================================================="
