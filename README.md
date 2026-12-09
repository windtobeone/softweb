# SoftWeb 局域网本地软件分发中心 (LAN Software Hub)

专为企业内网、办公局域网和团队内部打造的轻量级软件分发与版本管理站。

---

## 🌟 核心特性

- **100% 零外网依赖**：所有软件包、页面样式、前端库（TailwindCSS、Vanilla JS）均离线内置，完全阻断公网请求。
- **Go + modernc.org/sqlite 纯 Go 架构**：`CGO_ENABLED=0` 无需 CGO 编译器，一键交叉编译 Windows / Linux 单二进制程序。
- **`//go:embed` 单文件分发**：前端静态资源完全打包进单可执行文件，部署时只需一个二进制文件即可运行。
- **局域网高速流式传输**：大文件下载基于 `http.ServeContent`，内存零暴涨，原生支持 `Accept-Ranges: bytes` 断点续传与多线程加速。
- **物理文件自动落盘与 SHA256 校验**：
  - 上传自动按目录分级归档：`/local-software-files/soft_{id}/{os}/{version}_{arch}_{timestamp}.ext`
  - 流式上传同时自动计算 SHA256 哈希值，前台支持一键复制与校验。
- **全量物理文件健康体检**：后台一键扫描本地磁盘，自动校对所有安装包的存在性与哈希一致性，标记缺失/损坏状态。
- **安全与访问控制**：
  - 默认限制仅 RFC 1918 私有内网网段访问（可配置代理头开关与自定义 CIDR）。
  - 后台管理员 Session Cookie (HttpOnly) + 可选 `X-Admin-Token` 脚本调用。

---

## 📁 目录结构

```text
softweb/
├── cmd/
│   ├── server/
│   │   └── main.go              # 主服务入口 (Web 门户 + 内置自动化同步引擎)
│   └── soft-sync/
│       └── main.go              # 独立 CLI 同步工具 (支持 --run-once / --sync-catalog)
├── config.yaml                  # 默认系统配置模板
├── Dockerfile                   # 多阶段纯静态 Linux 容器镜像构建
├── docker-compose.yml           # Linux 容器化编排 (18081 -> 8080, 纯内网直连)
├── go.mod                       # Go 模块定义
├── internal/
│   ├── bus/                     # 事件总线
│   ├── config/                  # 配置加载与环境变量覆盖
│   ├── coordinator/             # 同步任务协调器
│   ├── database/                # SQLite 初始化、迁移与 FTS5 索引
│   ├── downloader/              # 断点续传下载器与进度追踪
│   ├── fetcher/                 # 多源获取器 (winget / brew_cask / qq_soft / soft360)
│   ├── handler/                 # HTTP 接口控制器 (/api/v1)
│   ├── middleware/              # IP 白名单拦截、管理员鉴权、请求日志
│   ├── model/                   # 核心数据表模型与 DDL 定义
│   ├── parser/                  # 清单解析与 SemVer 版本过滤
│   ├── scheduler/               # Cron 定时调度器
│   ├── service/                 # 业务逻辑层 (文件流、SHA256、健康检测等)
│   └── storage/                 # 物理文件归档与版本保留清理
└── web/                         # 前端纯离线静态文件 (go:embed 内嵌)
    ├── embed.go
    ├── index.html               # 前台首页 (卡片展示、分类检索、公告)
    ├── detail.html              # 软件详情页 (多系统架构下载、SHA256复制、日志)
    ├── login.html               # 管理员登录
    ├── admin.html               # 综合管理控制台
    └── static/
        ├── css/tailwind.min.css # 离线 CSS 框架
        └── js/app.js            # 客户端核心交互库
```

---

## 🐳 Linux Docker 容器化部署 (推荐)

> 说明：`winget-builder` 已彻底解耦为独立项目；`SoftWeb` 仅通过 `config.yaml` 中的 `sources.winget.api_url`（可选外部 HTTP Gzip JSON 聚合源，留空则回退本地 Git）与之对接。

### 1. 一键构建并启动

```bash
docker compose up -d --build
```

- **宿主机访问地址**：`http://<内网IP>:18081`
- **管理控制台**：`http://<内网IP>:18081/admin.html`（默认账号 `admin` / 密码 `111111`，请登录后尽快修改）
- **健康探针**：`GET http://127.0.0.1:18081/api/v1/health`
- **持久化目录**：
  - `./data/config` -> `/app/config`（首次启动自动初始化 `config.yaml`，后台改密/改配置持久保存）
  - `./data/storage` -> `/app/storage`（包含 SQLite 数据库、安装包归档、临时目录、图标与缓存）

---

## 🚀 本地源码运行与编译

### 1. 本地运行 (需 Go 1.23+)

```bash
go mod tidy
go run ./cmd/server -config config.yaml
```

### 2. 编译单二进制可执行文件

```bash
# 无 CGO 编译 Linux 64 位单文件
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o softweb ./cmd/server
```

---

## ⚙️ 默认账户与接口说明

- **前台门户**：`http://localhost:8080`
- **管理控制台**：`http://localhost:8080/admin.html`
- **默认管理员账号**：`admin`
- **默认管理员密码**：`111111`（对应 `config.yaml` 默认值，请登录后在后台修改）

### 主要 API 接口

| 接口 | 方法 | 权限 | 说明 |
| :--- | :--- | :--- | :--- |
| `/api/v1/health` | GET | 公开 | 容器与服务健康检查探针（别名 `/healthz`） |
| `/api/v1/software/list` | GET | 公开 | 前台软件列表 (支持搜索与分类筛选) |
| `/api/v1/software/detail` | GET | 公开 | 软件详情及正常可用版本包 |
| `/api/v1/package/local-download` | GET | 公开 | 本地软件包流式下载 (支持 Range 断点续传) |
| `/api/v1/notice/list` | GET | 公开 | 前台公告列表 |
| `/api/v1/category/list` | GET | 公开 | 前台分类列表 |
| `/api/v1/auth/login` | POST | 公开 | 管理员登录 |
| `/api/v1/package/upload` | POST | 管理员 | 上传软件包 (最大 4GB，流式落盘，自动生成 SHA256) |
| `/api/v1/package/check-file` | GET | 管理员 | 本地文件完整性健康检测 |
| `/api/v1/software` | POST/PUT/DELETE | 管理员 | 软件 CRUD |
| `/api/v1/package` | PUT/DELETE | 管理员 | 版本包更新与物理删除 |
| `/api/v1/category` | POST/PUT/DELETE | 管理员 | 分类管理 |
| `/api/v1/notice` | POST/PUT/DELETE | 管理员 | 公告管理 |
| `/api/v1/admin/stats` | GET | 管理员 | 仪表盘统计数据 |
