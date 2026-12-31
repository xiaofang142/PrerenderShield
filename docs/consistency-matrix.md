# 四方口径一致性矩阵（DOC-01）

> 对比对象：README ｜ 官网（prerender-offcial-website） ｜ CHANGELOG ｜ 代码实现
> 基线：v3.2.0（2026-12-31）

| 能力 | README | 官网 | CHANGELOG | 代码 | 一致性 |
|------|--------|------|-----------|------|--------|
| WAF 观察模式 / 命中动作 | ✅ 高级安全特性 | ✅ Features waf 模块 | ✅ v3.1.0 Added | `middleware/waf.go`、`models/waf.go` | ✅ 一致 |
| IP 处罚模型 | ✅ 高级安全特性 | ✅ Features waf 模块 | ✅ v3.2.0 Added | `firewall/punish/`、`middleware/waf.go` | ✅ 一致 |
| API 审计 | ✅ 高级安全特性 | ✅ Features waf 模块 | ✅ v3.2.0 Added | `controllers/api_audit.go`、`ApiAudit.tsx` | ✅ 一致 |
| 插件扩展点 | ✅ 高级安全特性 + 文档索引 | ✅ Features waf 模块 | ✅ v3.2.0 Added | `firewall/engine.go`、`examples/plugins/` | ✅ 一致 |
| 语义分析 | ⚠️ 如实标注"路线图/PoC" | ✅ 对比表标注"语义分析为路线图" | ✅ PoC 记录 | `firewall/semantic/`（PoC） | ✅ 一致（不夸大） |
| 缓存架构（Redis 单级 / @desktop 单桶） | ✅ 间接（CHANGELOG 详述） | ✅ 已修正 Features/对比页 | ✅ 3.0.0 Redis-only + 单桶变更 | `cache/manager.go`、`engine.go` | ✅ 一致 |
| 部署形态（仅反向代理） | ✅ DEPLOYMENT 边界章节 | ✅ Features 实现边界 | ✅ | `site-server/` | ✅ 一致 |
| 人机验证 | ✅ challenge 轻量 JS PoW | ✅ 边界页说明"非完整人机验证" | ✅ v3.1.0 Added | `middleware/challenge.go` | ✅ 一致 |
| 版本号 | v3.2.0 | v3.2.0（首页统计/更新日志） | v3.2.0 | tag v3.2.0 | ✅ 一致 |
