# Prerender Shield - 部署指南

## 系统要求

### 最低配置
- **CPU**: 2 核心
- **内存**: 2GB RAM
- **磁盘**: 10GB 可用空间
- **操作系统**: Linux (Ubuntu 20.04+, CentOS 8+), macOS

### 推荐配置
- **CPU**: 4 核心
- **内存**: 4GB RAM
- **磁盘**: 20GB 可用空间
- **操作系统**: Ubuntu 22.04 LTS

## 依赖服务

### Redis
```bash
# Ubuntu/Debian
sudo apt-get update
sudo apt-get install -y redis-server
sudo systemctl enable redis-server
sudo systemctl start redis-server

# macOS
brew install redis
brew services start redis

# Docker
docker run -d -p 6379:6379 --name redis redis:7-alpine
```

### Node.js (仅源码构建管理界面时需要)
```bash
# 使用 nvm 安装
curl -o- https://raw.githubusercontent.com/nvm-sh/nvm/v0.39.0/install.sh | bash
nvm install 20
nvm use 20
```

## 安装步骤

### 1. 获取安装脚本

install.sh 随源码仓库分发（Release 产物为 `prerender-shield_{os}_{arch}.tar.gz` 二进制包）：

```bash
git clone https://github.com/xiaofang142/PrerenderShield.git
cd PrerenderShield
```

### 2. 执行安装
```bash
./install.sh
```

安装脚本将自动（按环境选择 Docker / 源码 / 二进制三种模式之一）：
- 创建必要的目录结构
- 下载或构建最新版本的二进制文件
- 创建配置文件
- 配置系统服务（Linux systemd；macOS 使用 nohup）
- 启动服务

### 3. 验证安装
```bash
# 检查服务状态
systemctl status prerender-shield

# 检查 API 健康状态
curl http://localhost:9598/api/v1/health

# 检查管理界面
curl http://localhost:9597/api/v1/health
```

## 配置说明

### 配置文件位置
`/etc/prerender-shield/config.yml`

### 主要配置项

#### 服务器配置
```yaml
server:
  address: 0.0.0.0
  api_port: 9598        # API 服务端口
  console_port: 9597    # 管理界面端口
```

#### Redis 配置
```yaml
cache:
  type: redis
  redis_url: localhost:6379
```

#### 站点配置
```yaml
sites:
  - id: site1
    name: 我的站点
    domains:
      - example.com
    port: 8080
    mode: static  # static, proxy, redirect
    prerender:
      enabled: true
      pool_size: 5
      timeout: 60
```

### 修改配置后重启服务
```bash
sudo systemctl restart prerender-shield
```

## 升级

### 自动升级
```bash
git clone https://github.com/xiaofang142/PrerenderShield.git
cd PrerenderShield
./install.sh
```

> install.sh 不支持 `--upgrade` 等参数，重复执行即为升级（Docker 模式重新 `docker compose up -d`，二进制模式覆盖本地二进制并重启服务）。

### 手动升级
1. 备份当前配置和数据
2. 下载新版本
3. 停止服务
4. 替换二进制文件
5. 重启服务

## 卸载

install.sh 默认安装目录为 `~/prerender-shield`（二进制 `~/prerender-shield/api`，配置另存于 `/etc/prerender-shield/config.yml`）：

```bash
# 停止服务
sudo systemctl stop prerender-shield

# 移除服务
sudo systemctl disable prerender-shield

# 删除安装目录
rm -rf ~/prerender-shield

# 删除配置文件
sudo rm -rf /etc/prerender-shield

# 删除系统服务
sudo rm /etc/systemd/system/prerender-shield.service
sudo systemctl daemon-reload
```

## Docker 部署

仓库根目录附带开箱即用的编排文件（app + redis 双服务，详见 [DOCKER.md](DOCKER.md)）：

```bash
docker compose up -d --build
```

要点：
- 端口映射：`9597`（管理控制台）、`9598`（REST API）
- 卷：`./data`、`./configs`（只读）、`./static` 挂载进容器；Redis 数据存于命名卷 `prerender-shield-redis-data`
- Redis 连接用 `CACHE_REDIS_URL=redis://redis:6379/0` 环境变量覆盖（程序不读取 `REDIS_URL`）

## 故障排查

### 查看日志
```bash
# 系统服务日志（Linux systemd 安装）
journalctl -u prerender-shield -f

# 脚本/前台启动日志（start.sh、install.sh macOS 模式）
tail -f data/prerender-shield.log
```

### 常见问题

#### Redis 连接失败
```bash
# 检查 Redis 是否运行
systemctl status redis

# 测试 Redis 连接
redis-cli ping
```

#### 端口被占用
```bash
# 查看端口占用
lsof -i :9598
lsof -i :9597

# 修改配置文件中的端口
sudo vim /etc/prerender-shield/config.yml
```

#### 渲染超时
```bash
# 增加渲染超时时间
prerender:
  timeout: 120  # 增加到 120 秒
```

## 性能优化

### 调整渲染池大小
```yaml
prerender:
  pool_size: 10       # 根据服务器配置调整
  max_pool_size: 20   # 最大池大小
  min_pool_size: 5    # 最小池大小
```

### 启用动态扩展
```yaml
prerender:
  dynamic_scaling: true
  scaling_factor: 0.5
```

### 优化缓存
```yaml
cache:
  type: redis
  redis_url: localhost:6379
  memory_size: 5000   # 内存缓存条目数
```

---

## 部署形态与高可用边界（WAF-08 / WAF-11）

Prerender Shield 当前**只支持反向代理接入模式**（站点服务器监听独立端口，反向代理上游站点）。

| 形态 | 是否支持 | 说明 |
|------|---------|------|
| 反向代理（反代站点） | ✅ | 默认且唯一支持的生产形态；控制台站点管理配置端口、域名与上游 |
| 路由模式 / 透明模式 / 镜像模式 | ❌ 路线图 | 未实现（源码级网络拦截/TPROXY/镜像网卡不在当前范围）；请在前端 L4/L7 负载均衡后接入 |
| 主备 HA（VRRP 等） | ❌ 路线图 | 当前为单节点进程 + 外部 Redis；多实例需自行通过负载均衡 + 共享 Redis 部署，并接受配置/缓存为共享态 |
| 多活/集群 | ❌ 路线图 | 未提供节点间会话与配置同步协议 |
| 水平扩展（共享 Redis） | ⚠️ 部分 | 缓存/日志/处罚记录走 Redis，可被多实例共享；但站点端口与配置热加载按实例独立，需自行保持一致 |

选型建议：单机部署优先（Go 单二进制 + systemd/Docker）；对可用性有要求时，在前置 LB 做健康检查与故障摘除，
并将 Redis 独立部署/持久化；不要向用户承诺未实现的透明/镜像/VRRP 能力（官网「实现边界」已如实声明）。


---

## 多实例（共享 Redis）与网络接入（SL-53 / SL-68 / SL-76 / SL-91）

### 共享 Redis 多实例部署（SL-53 / SL-65）

- 反代模式保持单机进程；需水平扩展时，多实例共享同一 Redis（缓存、日志、处罚、IP 组、Token、审计）即可。
- 站点端口按实例独立，配置一致性用配置同步接口保持：
  - `GET /api/v1/system/sync/export` 导出带 SHA256 版本的配置快照；
  - `POST /api/v1/system/sync/import` 在从节点导入（版本不匹配默认拒绝，可用 `skip_version_check` 强制）；
  - `GET /api/v1/system/sync/version` 比对版本。
- 透明/镜像/路由模式与 VRRP HA 仍不在范围内（见上一节边界）。

### 可信代理与 PROXY protocol（SL-68）

```yaml
server:
  trusted_proxies: ["10.0.0.0/8", "127.0.0.1"]  # 仅信任这些来源的 X-Forwarded-For/X-Real-IP
  proxy_protocol: true                          # 监听侧解析 HAProxy PROXY protocol v1
```

- 配置 `trusted_proxies` 后，不可信来源的转发头会被清除，防止伪造客户端 IP 绕过黑白名单/限频/处罚。
- `proxy_protocol: true` 仅应在前置负载均衡开启 PROXY protocol 时启用。

### Syslog 外推（SL-76）

```yaml
syslog:
  enabled: true
  network: udp      # udp | tcp
  addr: 127.0.0.1:514
  facility: 16      # local0
  tag: prerender-shield
```

WAF 访问日志（拦截/挑战/重定向/观察）会格式化为 RFC5424 `waf` 消息外推。

### 出站代理（SL-91）

```yaml
app:
  outbound_proxy: "http://127.0.0.1:7890"   # 支持 http/https/socks5；空=直连
```

也可在控制台 API `PUT /api/v1/system/outbound-proxy` 热更新（持久化于 Redis）。威胁情报拉取、规则包订阅使用该代理。

### 周报 / 月报（SL-74）

```yaml
reports:
  enabled: true
  weekly: true
  monthly: true
  webhook_url: "https://hooks.example.com/waf-report"   # 可选
```

定时检查每小时执行一次，按自然周/月窗口生成并推送；也可通过 `GET /api/v1/reports/periodic?period=weekly&format=html` 手动导出。
