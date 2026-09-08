# 微软 Winget 云端聚合构建工具 (Ubuntu 极简部署指南)

## 快速上手三步曲

### 1. 上传文件到 Ubuntu 云主机
将 `release-cloud` 文件夹内的文件上传至服务器（例如通过 scp、FinalShell 或 WinSCP）：
```bash
scp -r release-cloud/* root@<你的云主机IP>:/root/winget-deploy/
```

### 2. 在 Ubuntu 上执行一键部署
```bash
cd /root/winget-deploy/
chmod +x deploy.sh
./deploy.sh
```
该脚本会自动：
- 识别服务器 CPU 架构（x86_64 或 aarch64）并安装到 `/opt/winget-builder/`；
- 自动设置每 2 小时执行一次的 Crontab 定时器；
- 输出全量聚合文件到 `/var/www/winget/winget.json.gz`。

### 3. Nginx 静态访问配置
编辑 `/etc/nginx/sites-available/default` 或您的 Nginx 配置文件，添加：
```nginx
server {
    listen 80;
    server_name _;

    location /winget.json.gz {
        alias /var/www/winget/winget.json.gz;
        add_header Access-Control-Allow-Origin *;
        add_header Cache-Control "public, max-age=3600";
    }

    location /winget-meta.json {
        alias /var/www/winget/winget-meta.json;
        add_header Access-Control-Allow-Origin *;
    }
}
```
保存后重载 Nginx：
```bash
sudo nginx -s reload
```

### 4. 客户端配置 (SoftWeb config.yaml)
在局域网内任意客户端的 `config.yaml` 中配置：
```yaml
sources:
  winget:
    enabled: true
    api_url: "http://<你的云主机IP>/winget.json.gz"
```
保存后，在客户端后台点击“抓取官方大盘元数据”，**全量 14,000+ 款微软官方软件将以 1 秒极速完成入库！**
