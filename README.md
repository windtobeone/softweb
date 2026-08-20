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
D:/dev/
├── cmd/
│   └── server/
│       └── main.go              # 程序主入口与服务启动
├── config.yaml                  # 系统配置文件
├── go.mod                       # Go 模块定义
├── internal/
│   ├── config/                  # 配置加载与环境变量解析
│   ├── database/                # SQLite 数据库初始化与自动迁移、初始数据填充
│   ├── handler/                 # HTTP 接口控制器 (RESTful /api/v1)
│   ├── middleware/              # IP 白名单拦截、管理员鉴权、请求日志
│   ├── model/                   # 4张核心数据表模型与 DDL 定义
│   └── service/                 # 业务逻辑层 (文件流、SHA256、健康检测等)
├── storage/                     # 本地磁盘文件存储区 (运行后自动创建)
│   ├── db/                      # SQLite 数据文件 (soft.db)
│   ├── icons/                   # 自定义软件图标
│   └── local-software-files/    # 分级软件安装包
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

## 🚀 快速启动与编译

### 1. 本地运行 (需 Go 1.21+)

```bash
# 下载依赖
go mod tidy

# 启动服务 (默认端口 8080)
go run cmd/server/main.go
```

### 2. 编译单二进制可执行文件

```bash
# 编译 Windows 单文件 (.exe)
go build -ldflags="-s -w" -o softweb.exe ./cmd/server

# 无 CGO 交叉编译 Linux 64位单文件
SET CGO_ENABLED=0
SET GOOS=linux
SET GOARCH=amd64
go build -ldflags="-s -w" -o softweb-linux ./cmd/server
```

---

## ⚙️ 默认账户与接口说明

- **前台门户**：`http://localhost:8080`
- **管理控制台**：`http://localhost:8080/admin.html`
- **默认管理员账号**：`admin`
- **默认管理员密码**：`admin123`

### 主要 API 接口

| 接口 | 方法 | 权限 | 说明 |
| :--- | :--- | :--- | :--- |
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
