# Changelog

All notable changes to Prerender Shield will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [3.3.0] - 2027-01-02

### Added（批次 A：WAF 检测与拦截核心）
- 语义分析检测器接入默认检测链；站点级开关与观察强度（`ext.semantic`，默认启用，low=仅观察）
- 规则包（`internal/firewall/rulepack`）：内置加强规则 15 条（Log4Shell/Spring4Shell/Struts OGNL/WebShell/CRLF 等）、版本化、HMAC-SHA256 签名；`GET/PUT/DELETE /api/v1/firewall/rulepack`、`POST /api/v1/firewall/rulepack/update`（在线拉取/离线导入）
- 自定义规则升级（SL-08/09）：多条件组 AND/OR、`prefix/exists` 算子、`url/method/cookie/ja4/asn/ip_group/country` 字段、动作 block/log/challenge/redirect、优先级排序、Redis 命中计数；`GET /firewall/rules/export`、`POST /firewall/rules/import`
- 检测强度档位（`ext.performance.strength`，low 仅 critical）
- 高级限频（SL-16）：路径/方法/UA/IP 组 + Session（cookie/header/query）维度、白名单组、仅封禁 URL、窗口 ≤1800s
- 等候室（SL-17）：并发超限返回 503 + Retry-After 自动刷新页 + 租约释放
- 高频错误限制（SL-18）：响应 4xx/5xx 窗口计数达阈值自动封禁
- 慢速攻击防护（SL-19）：站点 HTTP 服务 ReadHeaderTimeout/ReadTimeout 配置
- 人机验证增强（SL-20/22/29）：JS PoW / Cookie 挑战 / 数学验证码；条件挑战与反向豁免；挑战页标题/提示/主题自定义
- 请求防重放（SL-23）：时间戳 + nonce 一次性 + HMAC 签名
- JA4 指纹（SL-27/28）：解析器、ClientHello 推导、`X-JA4`、TLS 监听采集、恶意前缀黑名单
- 多维访问控制（SL-42/43/44/45）：IP/CIDR/URL/JA4/ASN/国家/IP 组；IP 组存储与内置搜索引擎组；`GET/PUT /firewall/ip-groups`；黑白名单日志 `GET /firewall/blacklist/logs`
- 上游健康检查与负载均衡（SL-60/61）：round_robin / least_conn / ip_hash + 主动探测摘除恢复
- 主从配置同步（SL-63）：`GET /system/sync/export`、`POST /system/sync/import`（版本校验）、`GET /system/sync/version`
- 可信代理与 PROXY protocol v1（SL-68）：可信代理校验中间件 + 监听包装
- SSL 合规（SL-78）：最低 TLS 版本与密码套件白名单
- 自定义拦截页渲染（SL-79）：配置 HTML 模板时渲染并转义占位符

### Added（批次 C：平台化与可运维）
- 流量维度统计（SL-70）与安全事件流（SL-72）：`GET /waf/screen/dimensions`、`GET /waf/screen/events`
- 防护报告 4 类 + HTML 导出（SL-73）：`GET /reports`、`GET /reports/types`
- 周报/月报（SL-74）：周期生成、Redis 去重、Webhook 推送、定时运行；`GET /reports/periodic`；YAML `reports`
- 站点分组/排序/图标字段（SL-75）
- Syslog 外推（SL-76）：RFC5424 + UDP/TCP；YAML `syslog`
- 多用户管理（SL-81）、RBAC 三角色（SL-82）、操作审计中间件（SL-83）、登录验证码（SL-84）
- 分级 API Token（read/ops/admin）与 OpenAPI 3.0.3 规范（SL-86）：`/system/api-tokens`、`/openapi.json`
- MCP JSON-RPC 服务（SL-87）：`POST /api/v1/mcp`
- 告警事件类型与频率分档（SL-89）：`event_types`、`frequency_min`、`EventThrottle`
- 出站代理配置（SL-91）：`GET/PUT /system/outbound-proxy`、YAML `app.outbound_proxy`
- 网页防篡改自动恢复（SL-93）：备份加自动回滚 + 告警 restored 标记
- 审计日志导出（SL-94）：`GET /system/audit-logs/export?format=csv|json`

## [3.2.0] - 2026-12-31

### Added
- **IP 处罚模型（WAF-05）**：窗口内命中次数达阈值自动限时封禁（`punish_ban_seconds`）或永久封禁（`punish_permanent`），到期惰性自动解封；控制台 WAF 设置可配策略、查看生效封禁并手动封禁/解封；新增 `GET/POST /api/v1/firewall/punishments`、`DELETE /api/v1/firewall/punishments/:ip`
- **API 资产与审计（WAF-06）**：`GET /api/v1/firewall/api-audit` 从访问日志聚合端点清单（UUID/数字/十六进制归一化、排除静态资源）、4xx/5xx/拦截/敏感数据命中与异常率；`GET /api/v1/firewall/trend` 返回近 24h 趋势；控制台新增「API 审计」页面（`/firewall/api-audit`）
- **WAF 插件扩展点（WAF-09）**：`Engine.RegisterCoreDetector` / `UnregisterCoreDetector` / `ListCoreDetectors`（线程安全、同名热替换）；示例插件 `examples/plugins/customdetector` 与 `docs/features/plugin-guide.md`
- **JSON 请求体检测**：`internal/firewall/jsonbody.go` 将 JSON body 展平写入 `req.Form`，覆盖 JSON API 的 SQLi/XSS/原型污染等攻击面
- **分号感知查询扫描**：修复 Go `url.Query()` 丢弃含分号参数导致的绕过（`id=1;WAITFOR DELAY ...`），新增 `rawQueryPairs` 逐值扫描；OWASP 检测器补充表单/JSON body 扫描
- **语义分析 PoC（WAF-12）**：`internal/firewall/semantic` 基于词法切分与 token 序列判断 6 类 SQL/命令注入特征（恒等条件、UNION、堆叠语句、时间盲注、文件读写、命令注入），实现 `CoreDetector` 可插件挂载；文档 `docs/SEMANTICS_POC.md`
- **IPv6 全链路（WAF-07）**：DDoS IP 追踪对 IPv6 按 /64 聚合；补充中间件 IPv6 黑白名单与追踪/前缀测试
- **WAF 流量监控与态势大屏（WAF-10）**：`internal/screen`、`/api/v1/waf/screen/{overview,bigscreen,realtime}` 与控制台 `/waf/screen/traffic`、`/waf/screen/bigscreen`
- **可复现 WAF 基准**：`scripts/waf-bench`（23 攻击 + 24 良性样本）→ `docs/benchmarks/waf-benchmark.md`
- 文档：`docs/features/ip-punishment-and-api-audit.md`、`docs/consistency-matrix.md`、`docs/DEPLOYMENT.md` 部署形态/HA 边界章节；`README` SEO 引擎 9 模块表与文档索引

### Changed
- CSRF 检测器仅对浏览器会话上下文（携带 Cookie，或表单提交且带 Origin/Referer）要求 token，无状态 JSON API 与 Authorization 请求不再误报
- XSS/OWASP 等检测器扫描请求头时仅匹配 high/critical 规则（修复 Accept/Referer 天然触发 xss-004 中等级别噪声）
- SQL 注入规则补充时间盲注特征（`WAITFOR DELAY` / `SLEEP(` / `pg_sleep(` / `BENCHMARK(`）
- 原型污染规则 `owasp-a04` 级别调整为 high

### Fixed
- `.gitignore` 误忽略 `internal/config/*.go`、`deploy/helm/**`、`.github/ISSUE_TEMPLATE/config.yml` 导致仓库不可构建 → 收窄规则并补交源码
- `release.yml` 校验和按平台独立产出并在发布 job 聚合/平铺；`ci.yml` 修复非法 `env`/`secrets` 语法并固定 E2E 运行器 ubuntu-24.04、lint 改为 `go vet`
- 共享 packages 内置到仓库，构建与发布自包含；修复 `data race`（geoip 防抖字段读取、preheat 任务快照并发写）
- 控制台 tsconfig 路径映射与 AlertConfig `Tabs items` 接线

## [3.1.0] - 2026-12-31

### Added
- WAF 运行模式 `observe`（观察，仅记录不拦截）与 `block`（阻断）双模式，控制台 WAF Settings 站点级配置、一键切换
- WAF 命中动作可配：`block`（403）/ `log`（放行）/ `challenge`（轻量 JS 工作量证明挑战，无状态 cookie 校验）/ `redirect`（可配目标 URL 与 301/302/307）；`PUT /sites/:id/waf` 新增 `mode` / `action` / `redirect_url` 字段并校验
- 新版本功能清单随 GitHub Release v3.1.0 发布，官网新增「更新日志」页面（/changelog）与 GitHub 入口
- 官网定位升级为「对标雷池的 WAF + SEO 预渲染 + AI 引擎优化」三元叙事，修正缓存架构描述（Redis 单级缓存 / @desktop 单桶）
- 爬虫响应条件请求（304）：200 响应携带弱 ETag（W/"sha256前16hex"）与 Last-Modified；命中 If-None-Match / If-Modified-Since 返回 304 无 body（Googlebot 原生支持，prerender.io/Rendertron 均未实现的爬虫带宽优化）
- 爬虫响应 gzip 压缩：渲染 HTML >1KB 且客户端 Accept-Encoding 含 gzip 时自动压缩（stdlib 实现，Vary: Accept-Encoding）
- 缓存 TTL 分级规则 `ttl_rules`：URL pattern（子串/`*` 通配）→ 站点 CacheTTL → 引擎默认 24h，首中生效；实时/预热/重渲三通道统一接线；控制台 Prerender 页可视编辑（最多 10 条，60..2592000 秒）
- per-URL 渲染预算报表：`GET /crawler/url-stats` + 控制台爬虫页新「渲染预算报表」Tab（请求数/实渲染次数/命中率/平均耗时/渲染耗时合计/末次状态）——定位"哪些 URL 在烧渲染算力"

### Changed
- 缓存设备分桶收敛为单桶：渲染器输出与 UA 无关，mobile/desktop 爬虫共用 @desktop 键（修复 mobile 爬虫永不命中预热缓存、双倍渲染的纯浪费）；存量 @mobile/无后缀旧键读取自动回退，随 TTL 自然过期（调研依据：Google 移动优先索引官方建议响应式站直发桌面 HTML）
- 爬虫日志 Status 如实记录实际响应状态码（304 时记 304）
- 缓存条目管理 API：`POST /preheat/invalidate`（单 URL 失效）、`POST /preheat/recache`（强制重渲替换）、`GET /preheat/entries`（条目列表）、`DELETE /preheat/entries`（单条删除）；修复 per-site clear-cache 实际全局误删的问题
- 缓存键设备分桶：UA 判定 desktop/mobile 进入缓存键（`@mobile`/`@desktop` 后缀），移动版爬虫命中移动版 HTML；desktop 读取对存量无后缀旧键一次性回退兼容
- 管理 API Token：系统设置页生成/吊销（sha256 哈希存储，原文仅展示一次），`Authorization: Bearer` 回退鉴权**仅限 `/api/v1/preheat/*`**，CI 发布钩子可自动化刷缓存
- IndexNow key file 自动托管：站点处理器在 WAF 之前拦截 `GET /{key}.txt` 应答验证内容，并同步写入静态根目录，搜索引擎所有权验证零配置
- 爬虫真实性验证（bot_verify，默认关闭）：Google 官方 rDNS 双向验证流程，结果（verified/unverified）写入爬虫日志 `verified` 字段，log-only 不拦截；singleflight 去重 + 磁盘 LRU 缓存（正 7d/负 1h，`PRERENDER_BOTVERIFY_CACHE` 可覆盖路径）
- 渲染策略设置 UI（Prerender 页）：cache_ttl / timeout / max_concurrency / include_patterns / exclude_patterns / stale_while_revalidate / category_policy 四分类策略表单
- 缓存条目 UI（Preheat 页）：条目表格（状态码/设备/新鲜度/TTL 剩余/大小）+ 单条失效/重渲操作 + URL 过滤
- 官网 Features 新增「技术选型边界」小节（动态渲染 vs SSR/SSG 场景对照表，诚实引用 Google 官方建议）与 AEO AI 引擎支持卡片（中英双语）
- 爬虫 UA 库新增 AI 引擎分类覆盖（gptbot/claudebot/perplexitybot/ccbot/applebot/bytespider/amazonbot 等此前已并入，本轮补全文档与官网叙事）

### Changed
- 渲染策略 PUT `/sites/:id/prerender` 为整段提交，控制台保存时合并未编辑字段避免清零
- 系统配置保存改为整段合并提交（`system:config` 为全量替换语义，修复只传表单字段会丢失其余键的隐患）

### Removed
- 删除零引用死代码包：`internal/prerender/streaming`、`internal/prerender/incremental`、`internal/prerender/optimizer`

### Fixed
- prerender 包测试在多二进制并发时的 Chromium 进程帽争抢 flaky（TestMain 放开 `PRERENDER_PROCESS_CAP`），连续 3 轮全绿

## [3.0.0] - 2026-06-10

### Added
- Redis-only architecture: removed MemoryCache, all data goes through Redis
- Config encryption: AES-256-GCM for sensitive fields (`internal/crypto/`)
- Audit logging: 14 operation types with Redis persistence (`internal/audit/`)
- Multi-channel alerting: DingTalk, WeChat Work, Slack, Feishu, Email (`internal/monitoring/alerting/channels.go`)
- Request coalescer: deduplicate concurrent render requests (`internal/prerender/request_coalescer.go`)
- Persistent task queue: Redis-backed render queue (`internal/prerender/persistent_queue.go`)
- Cache hit statistics: per-URL hit tracking with hourly aggregation (`internal/prerender/cache/stats.go`)
- Prometheus pre-aggregated metrics: cache hit rate, WAF block rate, render success rate
- Unified API error response format: `{code, message, data}` across all controllers
- RBAC permission system (4 roles, 16 permissions) (`internal/auth/rbac.go`)
- Nginx reverse proxy config (`deploy/nginx/prerender-shield.conf`)
- Kubernetes deployment manifests (`deploy/k8s/`)
- Environment variable documentation (`docs/ENV_VARS.md`)
- Frontend TypeScript API types (`web/src/types/api.ts`)
- World map data bundled for offline use (`web/public/maps/world.json`)

### Changed
- **Logging overhaul**: 97 instances of `fmt.Printf`/`log.Printf` → `logging.DefaultLogger`
- Telemetry coverage: 58.6% → 84.3% (43 new tests across all telemetry packages)
- SSL controller responses standardized to `{code, message, data}` format
- Firewall controller responses standardized to `{code, message, data}` format
- CORS security: `Access-Control-Allow-Origin: *` → echo origin with credentials
- CSP security: removed hardcoded dev URLs from Content-Security-Policy
- AuthContext: token expiry validation on page load
- BaseChart: ResizeObserver for responsive charts, fixed double setOption
- Frontend API routes: 8 dead routes fixed, `/logs` page implemented
- Navigation menu: added `/prerender` and `/logs` links
- Build scripts: multi-platform support (linux/windows/darwin × amd64/arm64)

### Fixed
- **CRITICAL**: `wire.go` `event.NewInMemoryBus` → `eventbus.NewInMemoryBus` (DI container broken)
- **CRITICAL**: `acme_client.go` dead code path (config created but never used)
- **CRITICAL**: `dns_challenge.go` `os.Setenv` race condition (added mutex)
- **CRITICAL**: `health_checker.go` JSON injection via string concatenation (switched to `json.Marshal`)
- **CRITICAL**: `ssl_controller.go` 8 responses missing `code` field
- **CRITICAL**: `firewall_controller.go` used `"success": true` instead of `"code": 200`
- **CRITICAL**: `overview_controller.go` 4 unsafe type assertions (no `ok` check, would panic)
- **CRITICAL**: `Crawler.tsx` and `Firewall.tsx` passed `site.name` instead of `site.id` to API
- **CRITICAL**: `Prerender.tsx` called deleted `prerenderApi.render()` and `preheat()` methods
- `http_challenge.go`: `log.Printf` → structured logging
- `auto_renew.go`: `sendWebhook` stub → actual HTTP POST implementation
- `Sites.tsx`: delete operation lacked confirmation dialog
- `Logs.tsx`: placeholder page → real access log viewer
- Overview: redundant `useState` for `accessStats` → plain constant

## [2.1.0] - 2026-03-18

### Added
- Complete test coverage for monitoring package (Task #22)
  - `internal/monitoring/metrics_test.go` - Metrics collector tests
  - `internal/monitoring/health_checker_test.go` - Health checker tests
  - Monitoring package coverage improved from 38.4% to 78.5%
- Schema validator tests for security module
  - `internal/security/ratelimit/schema_test.go`
  - Coverage: 92%
- Task queue tests
  - `internal/task/queue_test.go`
  - Coverage: 75%

### Changed
- Updated TEST_REPORT.md with latest coverage statistics
- Updated TESTING.md with best practices and examples
- Improved documentation structure

### Fixed
- Type assertion panic in health_checker.go ServeHTTP method
- Test assertions for IsHealthy with nil Redis client
- Bootstrap test port conflicts (changed hardcoded ports to dynamic port 0)
- Crawler/Overview tests (updated English selectors to Chinese UI language)

## [2.0.0] - 2026-03-08

### Added
- Full-link testing coverage (Task #21)
  - 148 Playwright E2E tests
  - 25+ new integration test scenarios
  - `web/tests/e2e-full-link.test.ts` - Complete workflow tests
  - `web/tests/integration-waf-crawler.test.ts` - WAF and crawler integration
- CI/CD pipeline setup
- Comprehensive test documentation

### Changed
- Monitoring package coverage improved to 38.4%
- Test infrastructure improvements

### Fixed
- E2E test failures in auth and sites modules
- CI/CD pipeline configuration issues

## [1.5.0] - 2026-03-01

### Added
- Rate limiting module with schema validation
- Real-time monitoring dashboard
- SSL certificate management with auto-renewal
- Push notification system

### Changed
- Improved WAF detection accuracy
- Enhanced crawler identification

## [1.0.0] - 2026-02-01

### Added
- Initial release
- OWASP Top 10 protection
- Intelligent prerendering
- Smart traffic routing
- Modern management UI
- Redis-based caching
- Headless Chromium rendering

---

## Version History Summary

| Version | Release Date | Key Highlights |
|---------|--------------|----------------|
| 3.0.0 | 2026-06-10 | Redis-only, audit logging, multi-channel alerts, 48+ fixes |
| 2.1.0 | 2026-03-18 | Test coverage improvements (78.5% monitoring) |
| 2.0.0 | 2026-03-08 | Full-link testing, CI/CD |
| 1.5.0 | 2026-03-01 | Rate limiting, SSL management |
| 1.0.0 | 2026-02-01 | Initial release |

## Testing Statistics

### Current Test Coverage (as of 2026-06-10)

| Module | Coverage | Status |
|--------|----------|--------|
| internal/monitoring | 78.5% | ✅ Good |
| internal/monitoring/alerting | 89.6% | ✅ Good |
| internal/monitoring/telemetry | **84.3%** | ✅ **Improved from 58.6%** |
| internal/monitoring/dashboard | 95.9% | ✅ Excellent |
| internal/security/ratelimit | 97.3% | ✅ Excellent |
| internal/security/waf/detectors | 100% | ✅ Excellent |
| internal/task | 84.9% | ✅ Good |
| internal/firewall/detectors | 95% | ✅ Excellent |
| internal/proxy | 92.9% | ✅ Good |
| internal/routing | 96.4% | ✅ Excellent |

### Test Files

**Go Backend:**
- 60+ packages tested
- Backend: all passing
- New packages tested: `audit`, `constants`

**Frontend (Playwright):**
- 13 test files
- 148 test cases
- All passing

### Packages Without Tests
- `internal/firewall/types` - type definitions only
- `internal/security/waf/types` - type definitions only
