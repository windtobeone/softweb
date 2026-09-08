# 微软 Winget 一体化优雅守护服务 (Ubuntu 极简部署指南)

无需安装 Nginx，无需配置 Crontab，单个 Go 原生二进制完成：
- **内置定时任务**：每 2 小时自动增量同步微软最新提交；
- **内置 Web 服务器**：直接对外提供 `GET /winget.json.gz` 高速分发；
- **可视化控制台**：浏览器直接打开 `http://<云主机IP>:8080/` 即可查看收录数量、耗时、状态，并支持一键手动同步；
- **原生 Systemd 服务**：支持 `systemctl status/restart` 与 `journalctl -f` 实时日志。

---

## 快速上手（仅需 2 步）

### 1. 上传文件到 Ubuntu 云主机
将 `release-cloud` 文件夹内的文件上传至服务器（例如通过 scp、FinalShell 或 WinSCP）：
```bash
scp -r release-cloud/* root@<你的云主机IP>:/root/winget-deploy/
```

### 2. 在 Ubuntu 上执行一键部署
```bash
cd /root/winget-deploy/
chmod +x deploy.sh
sudo ./deploy.sh
```
该脚本会自动：
- 检查并安装缺失的 `git` 工具；
- 识别 CPU 架构并安装到 `/opt/winget-builder/`；
- 注册并立即启动 `winget-builder` 系统守护服务；
- 自动开始首次全量数据构建并在 `:8080` 端口对外服务。

---

## 常用服务管理指令

```bash
# 查看服务状态与当前进程
sudo systemctl status winget-builder

# 查看实时彩色运行流水日志
sudo journalctl -u winget-builder -f

# 重启 / 停止服务
sudo systemctl restart winget-builder
sudo systemctl stop winget-builder
```

---

## 客户端配置 (SoftWeb `config.yaml`)

在局域网内任意客户端电脑的 `config.yaml` 中配置：
```yaml
sources:
  winget:
    enabled: true
    api_url: "http://<你的云主机IP>:8080/winget.json.gz"
```
保存后，在客户端后台点击“抓取官方大盘元数据”，**全量 14,000+ 款微软官方软件将以 1 秒极速完成入库！**
