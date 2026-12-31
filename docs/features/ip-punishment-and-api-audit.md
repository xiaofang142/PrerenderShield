# IP 处罚模型与 API 审计（WAF-05 / WAF-06）

> 适用版本：v3.2.0+ ｜ 代码位置：`internal/firewall/punish/`、`internal/middleware/waf.go`、`internal/api/controllers/{firewall_controller,api_audit}.go`

## 1. IP 处罚模型（WAF-05）

### 1.1 策略配置

站点级配置（控制台「站点 → WAF 设置 → IP 处罚策略」或 `PUT /api/v1/sites/:id/waf`）：

| 字段 | 类型 | 默认 | 说明 |
|------|------|------|------|
| `punish_enabled` | bool | false | 是否启用自动处罚 |
| `punish_threshold` | int | 5 | 窗口内命中次数阈值（1..10000） |
| `punish_window_sec` | int | 60 | 命中计数窗口（秒，1..86400） |
| `punish_ban_seconds` | int | 600 | 限时封禁时长（秒，1..2592000） |
| `punish_permanent` | bool | false | 达到阈值直接永久封禁（忽略限时） |

YAML 等价配置（保留内存配置回退）：

```yaml
firewall:
  punishment:
    enabled: true
    threshold: 5
    window_sec: 60
    ban_seconds: 600
    permanent: false
```

### 1.2 触发与解除语义

- 仅当命中动作是 `block` / `redirect` 时累计计数；`observe` / `log` 模式不累计、不封禁
- 达到阈值后写入处罚记录（`waf:punish:{siteID}` HASH，field=IP，value=JSON）
- 处罚中的 IP 在 WAF 中间件最前段（白名单之后）被阻断，规则 ID 记为 `ip_punish`
- 限时记录到期后**惰性自动解封**（读取时按 `ExpiresAt` 判定并清理）；解封时清空命中计数
- 白名单 IP 不受处罚影响

### 1.3 管理 API 与控制台

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/v1/firewall/punishments?site_id=` | 列出生效处罚（含 `remaining_seconds`，永久为 -1） |
| POST | `/api/v1/firewall/punishments` | 手动封禁：`{site_id, ip, permanent, seconds?, reason?}` |
| DELETE | `/api/v1/firewall/punishments/:ip?site_id=` | 解除封禁并清空计数 |

控制台 WAF 设置页底部「生效中的封禁」面板支持手动封禁/解封。

## 2. API 资产与审计（WAF-06）

### 2.1 端点

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/v1/firewall/api-audit?site_id=&limit=` | 从访问日志聚合 API 端点清单与异常统计 |
| GET | `/api/v1/firewall/trend?site_id=` | 近 24 小时按小时聚合：请求 / 拦截 / 错误 / 敏感命中 |

聚合口径（`AggregateAPIAudit`）：

- 路径归一化：UUID→`{uuid}`、纯数字→`{id}`、≥16 位十六进制→`{hex}`，去除 query/fragment
- 排除静态资源（js/css/图片/字体/svg/txt/xml/html 等）
- 每端点输出：`requests`、`blocked`、`errors_4xx`、`errors_5xx`、`sensitive_hits`、`error_rate`、`methods`、`last_seen`
- `error_rate = (4xx + 5xx + blocked) / requests`（blocked 即 403 拦截）

控制台「防火墙 → API 审计」（`/firewall/api-audit`）展示汇总卡片、端点表与趋势表。

## 3. 测试

- `internal/firewall/punish/punish_test.go`：默认策略、限时/永久封禁、到期自动解封、阈值触发、解除清零
- `internal/middleware/waf_punish_test.go`：自动处罚阈值、永久策略、观察模式不处罚、过期自动解封、白名单旁路
- `internal/api/controllers/waf_audit_test.go`：处罚 CRUD/校验、配置字段持久化与越界校验、路径归一化、聚合逻辑、端点与趋势接口
