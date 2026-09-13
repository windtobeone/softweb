# Microsoft Winget-Builder Docker Compose 生产部署与运维手册

> **版本**：v1.0 (生产落地版)  
> **适用系统**：Ubuntu 20.04 / 22.04 / 24.04、Debian 11 / 12 (支持 AMD64 与 ARM64 双架构)  
> **硬件建议**：内存 $\ge 4\text{GB}$（构建时并发解析 14,000+ 微软清单瞬时峰值约 2.6G ~ 2.9GB）  
> **架构模型**：Docker 容器（内敛至 `127.0.0.1:8089`）+ Nginx 网关（443 SSL 终结 + 动静分离 + 漏桶限流 + Basic Auth 门禁）

---

## 目录
- [一、 整体架构与安全设计](#一-整体架构与安全设计)
- [二、 前置依赖与基础环境准备](#二-前置依赖与基础环境准备)
- [三、 宿主机持久化数据卷初始化](#三-宿主机持久化数据卷初始化)
- [四、 Docker 镜像构建与编排定义](#四-docker-镜像构建与编排定义)
- [五、 Nginx 动静分离与安全网关配置](#五-nginx-动静分离与安全网关配置)
- [六、 一键拉起服务与状态验收](#六-一键拉起服务与状态验收)
- [七、 客户端对接规范 (SoftWeb)](#七-客户端对接规范-softweb)
- [八、 日常运维指令速查](#八-日常运维指令速查)

---

## 一、 整体架构与安全设计

```
[ 外部请求 (浏览器 / 恶意爬虫 / SoftWeb 客户端) ]
                           │
                           ▼ (通过副网卡 161.153.100.87:443 接入)
┌─────────────────────────────────────────────────────────────────────────────┐
│                   Nginx 统一安全网关 (winget.kimwingo.kdns.fr)               │
│                                                                             │
│  ┌─────────────────────────────────┐   ┌─────────────────────────────────┐  │
│  │     公开数据通道 (免密 + 限流)    │   │      管理控制通道 (账号密码门禁)   │  │
│  │                                 │   │                                 │  │
│  │ • 目标: /winget.json.gz         │   │ • 目标: /, /status, /logs, /sync│  │
│  │ • 认证: auth_basic off (免密)    │   │ • 认证: auth_basic (弹出登录密码)│  │
│  │ • 防御: limit_req (防刷带宽)    │   │ • 效果: 陌生人进不去，无法看日志│  │
│  └────────────────┬────────────────┘   └────────────────┬────────────────┘  │
└───────────────────┼─────────────────────────────────────┼───────────────────┘
                    │                                     │
                    └──────────────────┬──────────────────┘
                                       │ (已清洗的内部安全流量)
                                       ▼ (通过本地回环 127.0.0.1:8089)
┌─────────────────────────────────────────────────────────────────────────────┐
│                       winget-builder 独立 Docker 容器                       │
│                                                                             │
│  • 容器网络隔离：仅绑定 127.0.0.1:8089，公网绝对无法绕过 Nginx 直接偷跑；   │
│  • 资产挂载：复用宿主机 /opt/winget-repo (3.8GB) 与 /var/www/winget；       │
│  • 兜底防护：注入 -token 随机密钥，防内网二次绕过；                         │
│  • 纯粹业务：专心执行微软 Git 增量拉取与高并发 Gzip 压缩聚合。              │
└─────────────────────────────────────────────────────────────────────────────┘
```

---

## 二、 前置依赖与基础环境准备

在全新 Linux 服务器上安装必要的基础套件：

```bash
# 1. 更新软件源并安装基础工具
sudo apt-get update -y
sudo apt-get install -y curl git nginx tzdata openssl

# 2. 安装 Docker 与 Docker Compose 插件 (官方脚本)
curl -fsSL https://get.docker.com | bash
sudo systemctl enable --now docker
```

---

## 三、 宿主机持久化数据卷初始化

为了避免容器初次启动耗费几十分钟重新全量克隆微软官方 3.8GB 仓库，在宿主机预先初始化目录并浅克隆：

```bash
# 1. 创建产物分发目录与仓库目录
sudo mkdir -p /var/www/winget
sudo mkdir -p /opt/winget-repo

# 2. 浅克隆微软官方 winget-pkgs 清单仓库 (depth=1 节省流量与磁盘)
sudo git clone --depth=1 https://github.com/microsoft/winget-pkgs.git /opt/winget-repo

# 3. 设置合适的文件归属
sudo chown -R root:root /opt/winget-repo /var/www/winget
```

---

## 四、 Docker 镜像构建与编排定义

在项目工作目录（如 `/root/softweb`）下放置以下配置文件：

### 4.1 编写 `Dockerfile.winget-builder`
采用多阶段构建，镜像极简（约 50MB）且原生支持 ARM64 / AMD64：

```dockerfile
# ==============================================================================
# 阶段 1: 纯 Go 原生静态编译环境 (零 CGO，纯静态可执行文件)
# ==============================================================================
FROM golang:1.23-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /bin/winget-builder ./cmd/winget-builder

# ==============================================================================
# 阶段 2: 生产环境纯净极简运行镜像 (包含 git 与 ca-certificates 信任链)
# ==============================================================================
FROM alpine:latest
WORKDIR /app

RUN apk add --no-cache git ca-certificates tzdata curl
ENV TZ=Asia/Shanghai

COPY --from=builder /bin/winget-builder /app/winget-builder

EXPOSE 8089
ENTRYPOINT ["/app/winget-builder"]
```

### 4.2 编写 `docker-compose.winget.yml`
```yaml
services:
  winget-builder:
    build:
      context: .
      dockerfile: Dockerfile.winget-builder
    container_name: winget-builder
    restart: unless-stopped
    ports:
      # ⚠️ 核心安全红线：严格绑定宿主机本地回环 127.0.0.1，严禁暴露 0.0.0.0！
      - "127.0.0.1:8089:8089"
    environment:
      - TZ=Asia/Shanghai
    volumes:
      # 挂载已有 3.8GB 微软仓库，保留增量历史
      - /opt/winget-repo:/data/repo
      # 挂载输出产物目录，宿主机或 Nginx 直接读取
      - /var/www/winget:/data/output
    command:
      - "-listen"
      - ":8089"
      - "-interval"
      - "2h"
      - "-repo"
      - "/data/repo"
      - "-output"
      - "/data/output/winget.json.gz"
      - "-workers"
      - "32"
      - "-token"
      - "winget-secure-token-2026"  # 自定义防内网未授权触发构建的密钥
```

---

## 五、 Nginx 动静分离与安全网关配置

### 5.1 创建多层级限流防刷与防爆破策略
创建 `/etc/nginx/conf.d/winget_limits.conf`：
```nginx
# 1. 公开数据下载限流区：单 IP 每秒最多 1 次，防带宽被恶意刷爆
limit_req_zone $binary_remote_addr zone=winget_download:10m rate=1r/s;

# 2. 管理控制台防爆破与防刷限流区：单 IP 每秒最多 5 次 (既满足仪表盘 1-3s 正常轮询，又阻断高速密码爆破)
limit_req_zone $binary_remote_addr zone=winget_admin:10m rate=5r/s;

# 3. 手动全量构建触发限流区：单 IP 每分钟最多触发 1 次，彻底防范恶意耗尽 CPU 与内存算力
limit_req_zone $binary_remote_addr zone=winget_sync:10m rate=1r/m;

# 全局限流超额响应状态码 (统一为 HTTP 429 Too Many Requests)
limit_req_status 429;
```

### 5.2 创建 HTTP Basic Auth 访问凭证 (高强度防爆破)
严禁使用 `111111`、`123456` 或 `admin` 等弱密码。推荐使用以下命令生成 18~20 位高强度随机密码并加密：

```bash
# 1. 交互式安全生成并保存账号密码 (不记录于 Bash 历史)：
read -r -p "👉 请输入管理员用户名 (如 admin): " NEW_USER
read -r -s -p "👉 请输入高强度密码: " NEW_PASS && echo ""
echo "${NEW_USER}:$(openssl passwd -apr1 "$NEW_PASS")" > /etc/nginx/.winget_htpasswd

# 2. 授权 www-data 可读，禁止其他非特权用户查看
chown root:www-data /etc/nginx/.winget_htpasswd
chmod 640 /etc/nginx/.winget_htpasswd
```

### 5.3 编写站点虚拟主机配置
创建 `/etc/nginx/sites-available/winget-builder`：

```nginx
# HTTP 80 自动重定向至 HTTPS
server {
    listen 80;
    server_name winget.kimwingo.kdns.fr;
    return 301 https://$host$request_uri;
}

# HTTPS 443 统一反向代理网关
server {
    listen 443 ssl http2;
    server_name winget.kimwingo.kdns.fr;

    # SSL 泛域名证书配置
    ssl_certificate /root/cert/kimwingo.kdns.fr/fullchain.pem;
    ssl_certificate_key /root/cert/kimwingo.kdns.fr/privkey.pem;

    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_ciphers HIGH:!aNULL:!MD5;

    # 1. 公开数据通道：SoftWeb 客户端极速下载 (免密 + 漏桶限流防刷)
    location ~* ^/(winget\.json\.gz|winget\.json|winget-meta\.json)$ {
        limit_req zone=winget_download burst=3 nodelay;
        auth_basic off;

        proxy_pass http://127.0.0.1:8089;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        proxy_buffering on;
        proxy_buffers 8 64k;
    }

    # 2. 手动构建触发通道：严防算力与内存被高频刷爆 (Basic Auth + 单 IP 1r/m 限流)
    location = /sync {
        limit_req zone=winget_sync burst=1 nodelay;
        auth_basic "Winget Aggregator Admin Console";
        auth_basic_user_file /etc/nginx/.winget_htpasswd;

        proxy_pass http://127.0.0.1:8089;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }

    # 3. 私有管理通道：仪表盘、实时日志流与状态探针 (Basic Auth + 防爆破防刷限流)
    location / {
        limit_req zone=winget_admin burst=10 nodelay;
        auth_basic "Winget Aggregator Admin Console";
        auth_basic_user_file /etc/nginx/.winget_htpasswd;

        proxy_pass http://127.0.0.1:8089;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # 实时终端流优化 (禁用缓冲，长连接稳定回显)
        proxy_buffering off;
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }
}
```

启用配置：
```bash
ln -sf /etc/nginx/sites-available/winget-builder /etc/nginx/sites-enabled/
nginx -t && systemctl reload nginx
```

---

## 六、 一键拉起服务与状态验收

### 6.1 启动服务
```bash
cd /root/softweb
docker compose -f docker-compose.winget.yml up -d --build
```

### 6.2 状态核验测试
| 验证项 | 测试命令 | 预期正确结果 |
| :--- | :--- | :--- |
| **容器运行状态** | `docker compose -f docker-compose.winget.yml ps` | 状态为 `Up`，端口为 `127.0.0.1:8089->8089/tcp` |
| **公网端口隔离** | `curl -m 2 http://<公网IP>:8089/` | `Connection refused` (彻底阻断直接暴露) |
| **未授权控制台** | `curl -sI https://winget.kimwingo.kdns.fr/` | **`HTTP/2 401 Unauthorized`** |
| **授权控制台** | `curl -sI -u "admin:111111" https://winget.kimwingo.kdns.fr/` | **`HTTP/2 200 OK`** |
| **客户端免密下载** | `curl -sI https://winget.kimwingo.kdns.fr/winget.json.gz` | **`HTTP/2 200 OK`** (返回 5MB+ Gzip) |
| **漏桶限流生效** | 连续极速 `curl` 5 次下载接口 | 前 4 次为 `200`，第 5 次触发 **`429 Too Many Requests`** |

---

## 七、 客户端对接规范 (SoftWeb)

在企业内网 `SoftWeb` 服务的配置文件 [`config.yaml`](file:///root/softweb/config.yaml) 中，将 Winget 数据源地址配置为云端分发直链：

```yaml
sources:
  winget:
    enabled: true
    # 云端 HTTPS 极速分发源 (免密，1 秒流式反序列化 14,000+ 款大盘)
    api_url: "https://winget.kimwingo.kdns.fr/winget.json.gz"
    # 本地兜底 Git 浅克隆配置
    repo_url: "https://github.com/microsoft/winget-pkgs.git"
    cache_dir: "./storage/cache/winget-pkgs"
```

---

## 八、 日常运维指令速查

```bash
# 1. 查看构建器容器状态
docker compose -f /root/softweb/docker-compose.winget.yml ps

# 2. 查看容器实时构建日志流水
docker compose -f /root/softweb/docker-compose.winget.yml logs -f

# 3. 重启构建器容器
docker compose -f /root/softweb/docker-compose.winget.yml restart

# 4. 停止并销毁构建器容器
docker compose -f /root/softweb/docker-compose.winget.yml down

# 5. 修改控制台管理员密码
echo "admin:$(openssl passwd -apr1 新密码)" > /etc/nginx/.winget_htpasswd
systemctl reload nginx
```
