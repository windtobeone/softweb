# SoftWeb 局域网软件分发中心 · 生产部署手册

> 仓库地址：https://github.com/windtobeone/softweb  
> 容器镜像：`ghcr.io/windtobeone/softweb`（支持 `linux/amd64` 与 `linux/arm64` 多架构）

---

## 一、环境与资源要求

- **操作系统**：Linux（`linux/amd64` / `linux/arm64`，兼容 x86 服务器、群晖/飞牛 NAS、ARM 服务器）
- **软件依赖**：Docker Engine `>= 20.10` + Docker Compose v2（`docker compose`）
- **硬件建议**：
  - CPU / 内存：2 核 / 2 GB 及以上（默认容器内存上限 `2g`）
  - 磁盘空间：视收录软件数量而定，建议为 `./data/storage` 挂载独立大容量数据盘（推荐 `>= 50 GB`）
- **网络要求**：
  - 仅**宿主机/容器出口**需访问外网（用于同步 360 / 腾讯 / Winget / Homebrew 软件源及图标缓存）；
  - 局域网员工终端访问前台与下载安装包 **100% 零外网依赖**。

---

## 二、快速生产部署（推荐 · 直接拉取 GHCR 镜像）

无需拉取代码库，无需安装 Go 或 Git，仅需下载单份编排文件即可启动：

```bash
# 1. 创建部署目录与持久化数据目录
mkdir -p /opt/softweb/data/{config,storage}
cd /opt/softweb

# 2. 下载官方生产编排文件
curl -fsSL https://raw.githubusercontent.com/windtobeone/softweb/main/docker-compose.yml -o docker-compose.yml

# 3. 赋权给容器非 root 运行用户 (UID/GID 1000)
chown -R 1000:1000 /opt/softweb/data

# 4. 拉取镜像并后台启动
docker compose pull
docker compose up -d

# 5. 检查容器健康状态
docker ps --filter name=softweb
curl -fsS http://127.0.0.1:18081/api/v1/health
```

> **说明**：
> - 首次启动会自动从镜像内置模板生成 `0600` 权限的 `/opt/softweb/data/config/config.yaml`，并自动生成 256-bit 随机 `session_secret` 与 `internal_secret`。
> - 容器默认以**非 root（`UID 1000`）+ 只读根文件系统（`read_only: true`）+ `cap_drop: ALL`** 安全加固模式运行。

---

## 三、首次初始化管理员密码（必做）

为杜绝默认弱密码风险，全新部署时 `admin_pass` 默认为空（拒绝登录），按以下 3 步完成初始化：

1. 编辑配置文件 `/opt/softweb/data/config/config.yaml`，填入初始强密码（建议 10 位以上）：
   ```yaml
   auth:
     admin_user: "admin"
     admin_pass: "请替换为你自己的10位以上强密码"
   ```
2. 重启容器使配置生效：
   ```bash
   cd /opt/softweb && docker compose restart
   ```
3. 浏览器访问 `http://<服务器内网IP>:18081/login.html`，使用 `admin` 登录。
   - **首次登录成功后，系统会自动将配置文件中的明文密码加密替换为 PBKDF2-HMAC-SHA256 哈希存盘**；后续改密码直接在后台界面右上角操作即可。

---

## 四、访问地址与后台初始化配置

### 1. 默认访问入口（端口 `18081`）

| 入口 | 访问地址 | 说明 |
| :--- | :--- | :--- |
| **前台软件商店（员工用）** | `http://<服务器IP>:18081/` | 自动识别 Windows / macOS，支持拼音检索与高速直传 |
| **管理后台登录** | `http://<服务器IP>:18081/login.html` | 纯 `HttpOnly` Cookie 会话 + 登录防爆破限流 |
| **管理控制台** | `http://<服务器IP>:18081/admin.html` | 软件/版本包/同步大盘/审计日志/系统配置 |
| **健康检查探针** | `http://<服务器IP>:18081/api/v1/health` | 返回 `200 OK` JSON（别名 `/healthz`） |

*(若希望免输端口访问，可将 `docker-compose.yml` 中的 `"18081:8080"` 改为 `"80:8080"`，或使用下方反向代理方案。)*

### 2. 宿主机防火墙放行

```bash
# Ubuntu / Debian (UFW)
ufw allow 18081/tcp

# CentOS / Rocky / RHEL (firewalld)
firewall-cmd --add-port=18081/tcp --permanent && firewall-cmd --reload
```

### 3. 后台推荐初始化步骤

1. **系统配置中心 → 同步与调度**：设置自动检查更新频率（如每天 `02:00`）、下载并发数（建议 `3`）、默认保留历史版本数（如 `3`）；如拉取海外源需代理可填写 `proxy`。
2. **系统配置中心 → 官方数据源**：开启需要的官方源（360 / 腾讯 / Winget / Homebrew Cask），保存后点击 **「抓取官方大盘元数据」** 构建软件索引。
3. **系统配置中心 → 前台展示策略**：勾选开放的平台（Windows / macOS / Linux）和详情页展示的最新版本数。
4. **自动化同步大盘**：搜索常用办公/开发软件，勾选后点击 **「批量订阅更新」** 和 **「批量下载上架」**。
5. **版本包上传与管理**：自研或内部软件支持网页单文件上传（最大 4GB），或拷贝至 `/opt/softweb/data/storage/incoming/` 后在后台点 **「扫盘导入」**。

---

## 五、反向代理与 HTTPS 配置（可选 · 推荐企业内网域名场景）

若前端使用 Nginx 提供内网域名与 HTTPS 访问，**务必关闭请求/响应缓冲并放宽 4GB 上传上限**，同时开启可信代理以记录员工真实 IP：

### 1. 修改 `docker-compose.yml` 环境变量

```yaml
environment:
  - SOFTWEB_TRUST_PROXY=true
  - SOFTWEB_TRUSTED_PROXIES=127.0.0.1/32,172.16.0.0/12
```

*(将 `SOFTWEB_TRUSTED_PROXIES` 改为你实际 Nginx 所在的 IP 或 Docker 网桥段。)*

### 2. Nginx 站点配置参考

```nginx
server {
    listen 443 ssl http2;
    server_name soft.company.local;

    ssl_certificate     /etc/nginx/certs/soft.crt;
    ssl_certificate_key /etc/nginx/certs/soft.key;

    # 允许后台上传最大 4GB 安装包，并关闭缓冲防内存暴涨/超时
    client_max_body_size 4G;
    proxy_request_buffering off;
    proxy_buffering off;

    location / {
        proxy_pass http://127.0.0.1:18081;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 600s;
        proxy_send_timeout 600s;
    }
}
```

---

## 六、常用环境变量速查

所有参数均可在 `docker-compose.yml` 的 `environment` 中覆盖（优先级高于 `config.yaml`）：

| 环境变量 | 说明 | 默认值 |
| :--- | :--- | :--- |
| `SOFTWEB_ALLOWED_CIDRS` | 允许访问的客户端 IP/CIDR 白名单（逗号分隔） | 私有内网段 (`127/8, 10/8, 172.16/12, 192.168/16`) |
| `SOFTWEB_TRUST_PROXY` | 是否信任反代透传的 `X-Forwarded-For` / `X-Forwarded-Proto` | `false` |
| `SOFTWEB_TRUSTED_PROXIES` | 可信反向代理 IP/CIDR 列表（开启 `TRUST_PROXY` 时生效） | 空 |
| `SOFTWEB_ADMIN_USER` | 管理员用户名 | `admin` |
| `SOFTWEB_ADMIN_PASS` | 管理员密码（建议仅初始化用，日常交由 `config.yaml` 管理） | 空（需手动初始化） |
| `SOFTWEB_SYNC_PROXY` | 抓取外部源/下载安装包时使用的 HTTP/SOCKS5 代理 | 空（直连） |
| `SOFTWEB_WINGET_API_URL` | 可选外部 Winget 预聚合 `winget.json.gz` 接口地址 | 空（回退 Git 浅克隆） |
| `SOFTWEB_DISPLAY_VERSIONS_LIMIT` | 前台详情页展示的最新版本数（`0` 表示全部） | `3` |

---

## 七、日常运维：升级、回滚、备份与迁移

### 1. 无损升级（原有数据 100% 保留）

```bash
cd /opt/softweb
# 升级前顺手备份配置与数据库
cp data/config/config.yaml data/config/config.yaml.bak
cp data/storage/db/soft.db data/storage/db/soft.db.bak

# 拉取最新镜像并平滑重建容器
docker compose pull && docker compose up -d
```

### 2. 版本锁定与快速回滚

- 生产环境可将 `docker-compose.yml` 中的镜像锁定为具体版本或 Commit 快照，例如：
  - `image: ghcr.io/windtobeone/softweb:1.0.0`（推送 `v1.0.0` Tag 发布后）
  - `image: ghcr.io/windtobeone/softweb:sha-337f26d`
- 如需回滚，改回旧镜像标签后执行 `docker compose up -d` 即可秒级恢复。

### 3. 定时备份与整机迁移

- **日常轻量化备份**（仅需定时备份 2 个小文件，安装包可随时重同步）：
  - `/opt/softweb/data/config/config.yaml`
  - `/opt/softweb/data/storage/db/soft.db`
- **完整数据迁移**：停止旧容器后打包整个 `/opt/softweb/data/` 拷贝至新服务器 `/opt/softweb/data/`，执行 `chown -R 1000:1000 /opt/softweb/data` 后 `docker compose up -d` 即可无缝接管全部软件与记录。

---

## 八、开发者本地源码构建（可选）

若需修改源码并在本地自行构建镜像：

```bash
git clone https://github.com/windtobeone/softweb.git
cd softweb
docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build
```

---

## 九、常见问题排查

| 现象 | 原因与解决方法 |
| :--- | :--- |
| 访问页面返回 **`403 Forbidden`** | 客户端 IP 不在默认内网白名单内；在 `docker-compose.yml` 添加 `SOFTWEB_ALLOWED_CIDRS` 放行对应办公/VPN 网段后重建容器。 |
| 容器反复重启，日志提示 **`permission denied`** | 宿主机 `data/` 目录属主不是 `1000:1000`；执行 `chown -R 1000:1000 /opt/softweb/data` 后重启。 |
| 登录提示 **「管理员密码尚未初始化」** | 首次全新部署未配置密码；按第三节在 `data/config/config.yaml` 填入 `auth.admin_pass` 并 `docker compose restart`。 |
| 经 Nginx 上传大安装包报错 **`413`** 或超时 | Nginx 未放开限制；补齐 `client_max_body_size 4G;`、`proxy_request_buffering off;`、`proxy_buffering off;` 与 `proxy_read_timeout 600s;`。 |
| 查看实时运行日志 | 执行 `docker logs -f --tail=100 softweb`。 |
