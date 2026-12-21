# SoftWeb 局域网本地软件分发中心 (LAN Software Hub)

专为企业内网、办公局域网和团队内部打造的轻量级软件分发与版本管理站。

---

## 🌟 核心特性

- **100% 零外网依赖前台**：所有软件包、页面样式、前端脚本均离线内置，局域网终端访问门户零外网请求。
- **Go + modernc.org/sqlite 纯 Go 架构**：`CGO_ENABLED=0` 无需 CGO 编译器，支持跨平台单二进制编译。
- **`//go:embed` 单文件分发**：前端静态资源严格按白名单打包进单可执行文件。
- **局域网高速流式传输**：大文件下载基于 `http.ServeContent`，内存零暴涨，原生支持 `Accept-Ranges: bytes` 断点续传与 SHA256 `ETag` 协商缓存。
- **物理文件自动落盘与 SHA256 校验**：
  - 上传自动按目录分级归档，严格限制路径边界并防止符号链接与目录穿越。
  - 流式上传同时自动计算 SHA256 哈希值，前台支持一键复制与校验。
- **全量物理文件健康体检**：后台一键触发本地磁盘完整性检测，核验所有安装包存在性与哈希一致性。
- **纵深安全防护**：
  - 默认限制仅 RFC 1918 私有内网网段访问，支持配置 `trusted_proxy_cidrs` 防止 `X-Forwarded-For` 伪造。
  - 管理员密码采用 PBKDF2-HMAC-SHA256 盐值哈希存储、登录失败频率限制、纯 `HttpOnly` HMAC 会话 Cookie、防 SSRF 出口校验及响应安全头。

---

## 📁 目录结构

```text
softweb/
├── cmd/
│   └── server/
│       └── main.go              # 主服务入口 (Web 门户 + 内置自动化同步引擎)
├── config.example.yaml          # 无密钥系统配置模板 (首次部署复制为 config.yaml)
├── Dockerfile                   # 多架构(amd64/arm64) 摘要锁定非 root 容器镜像构建
├── docker-compose.yml           # 生产编排 (直接拉取 GHCR 镜像，read_only + cap_drop ALL)
├── docker-compose.build.yml     # 开发者本地源码构建覆盖配置
├── .github/workflows/           # GitHub Actions 自动测试与 GHCR 多架构镜像发布流水线
├── go.mod                       # Go 模块定义
├── internal/
│   ├── bus/                     # 事件总线
│   ├── config/                  # 配置加载、安全落盘与路径边界校验
│   ├── coordinator/             # 同步任务协调器
│   ├── database/                # SQLite 初始化、迁移与 FTS5 索引
│   ├── downloader/              # 断点续传下载器与进度追踪
│   ├── fetcher/                 # 多源获取器 (winget / brew_cask / qq_soft / soft360)
│   ├── handler/                 # HTTP 接口控制器 (/api/v1)
│   ├── ingester_client/         # 同进程入库客户端
│   ├── logger/                  # 事件日志记录器
│   ├── middleware/              # IP 白名单、PBKDF2 密码与会话鉴权、安全响应头
│   ├── model/                   # 核心数据表模型与 DDL 定义
│   ├── netutil/                 # 出站 HTTP 防 SSRF 与日志脱敏工具
│   ├── notify/                  # 企业微信 / 钉钉 / SMTP 告警通知
│   ├── parser/                  # 清单解析与 SemVer 版本过滤
│   ├── scheduler/               # Cron 定时调度器
│   ├── service/                 # 业务逻辑层 (软件、版本包、图标缓存、存储、日志)
│   ├── storage/                 # 物理文件归档
│   └── watchdog/                # 启动自愈看门狗
└── web/                         # 前端纯离线静态文件 (go:embed 白名单内嵌)
```

---

## 🐳 Linux Docker 容器化部署 (推荐 · 直接拉取 GHCR 镜像)

> 📘 **完整生产部署、首次初始化密码、Nginx HTTPS 反向代理、备份迁移与排障指南，请查阅 [DEPLOY.md](DEPLOY.md)**。  
> 说明：`winget-builder` 已独立解耦；`SoftWeb` 可通过 `config.yaml` 中的 `sources.winget.api_url`（可选外部 Gzip JSON 聚合源，留空则回退本地 Git）对接。  
> 镜像支持 **`linux/amd64`** 与 **`linux/arm64`** 多架构（x86 服务器、群晖/飞牛 NAS、ARM 服务器通用）。

### 1. 生产环境极简部署（无需拉取代码库）

在目标服务器上新建一个目录（如 `/opt/softweb`），仅需下载或保存 [docker-compose.yml](docker-compose.yml)：

```bash
mkdir -p /opt/softweb/data/{config,storage}
cd /opt/softweb
curl -fsSL https://raw.githubusercontent.com/windtobeone/softweb/main/docker-compose.yml -o docker-compose.yml

# 赋权给容器非 root 用户 (UID/GID 1000)
chown -R 1000:1000 data/

# 拉取预构建镜像并后台启动
docker compose pull
docker compose up -d
```

- **首次启动初始化**：首次启动会自动从镜像内置模板生成 `0600` 权限的 `data/config/config.yaml` 及随机 256-bit `session_secret` / `internal_secret`。建议通过环境变量 `SOFTWEB_ADMIN_PASS` 指定初始管理员密码，或在首次登录后立即在后台右上角修改为 10 位以上强密码。
- **宿主机访问地址**：`http://<内网IP>:18081`
- **管理控制台**：`http://<内网IP>:18081/admin.html`（容器以非 root 用户 `UID 1000` + 只读根文件系统运行）
- **健康探针**：`GET http://127.0.0.1:18081/api/v1/health`
- **持久化目录**：
  - `./data/config` -> `/app/config`
  - `./data/storage` -> `/app/storage`（包含 SQLite 数据库、安装包归档、临时目录、图标与缓存）

### 2. 日常升级与版本回滚

```bash
# 升级至最新镜像（零数据丢失）
docker compose pull && docker compose up -d

# 生产建议锁定具体版本号（如 ghcr.io/windtobeone/softweb:v1.0.0），回滚只需改回旧标签再执行 docker compose up -d
```

> 若 GitHub 仓库或 GHCR Package 设为私有，拉取前先执行 `echo <GITHUB_PAT> | docker login ghcr.io -u <你的用户名> --password-stdin`；若希望内网免登录拉取，在 GitHub 仓库右侧 **Packages → softweb → Package settings** 将可见性设为 **Public** 即可。

### 3. 本地源码构建（开发者使用）

```bash
docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build
```

---

## 🚀 本地源码运行与编译

```bash
cp config.example.yaml config.yaml
# 编辑 config.yaml 设置强管理员密码（至少 10 位）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o softweb ./cmd/server
./softweb -config config.yaml
```

---

## ⚙️ 主要 API 接口

| 接口 | 方法 | 权限 | 说明 |
| :--- | :--- | :--- | :--- |
| `/api/v1/health` | GET | 公开 | 容器与服务健康检查探针（别名 `/healthz`） |
| `/api/v1/portal/config` | GET | 公开 | 前台可见平台与版本展示上限配置 |
| `/api/v1/software/list` | GET | 公开 | 前台软件列表 |
| `/api/v1/software/detail` | GET | 公开 | 软件详情及正常可用版本包 |
| `/api/v1/package/local-download` | GET | 公开 | 本地软件包流式下载 (支持 Range 断点续传与 ETag) |
| `/api/v1/notice/list` | GET | 公开 | 前台公告列表 |
| `/api/v1/category/list` | GET | 公开 | 前台分类列表 |
| `/api/v1/auth/login` | POST | 公开 | 管理员登录 (签发 HttpOnly Cookie) |
| `/api/v1/auth/logout` | POST | 公开 | 管理员登出并吊销会话 |
| `/api/v1/package/upload` | POST | 管理员 | 上传软件包 (最大 4GB，流式落盘，自动计算 SHA256) |
| `/api/v1/package/check-file` | POST | 管理员 | 本地文件完整性健康检测 |
| `/api/v1/software` | GET/POST/PUT/DELETE | 管理员 | 软件 CRUD |
| `/api/v1/package` | GET/PUT/DELETE | 管理员 | 版本包更新与物理删除 |
| `/api/v1/category` | GET/POST/PUT/DELETE | 管理员 | 分类管理 |
| `/api/v1/notice` | GET/POST/PUT/DELETE | 管理员 | 公告管理 |
| `/api/v1/admin/config` | GET/PUT | 管理员 | 系统可视化配置（脱敏返回密钥） |
| `/api/v1/admin/stats` | GET | 管理员 | 运行统计概览 |
