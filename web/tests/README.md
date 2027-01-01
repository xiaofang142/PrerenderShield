# 控制台 E2E 测试

| 目录 | 是否参与 CI 门禁 | 说明 |
|------|-----------------|------|
| `tests/smoke.spec.ts` | ✅ 是 | 当前主链路冒烟：健康检查 / 首跑建号登录 / 建站 / WAF 观察模式与处罚策略 / 处罚封禁与解封 / API 审计 / 浏览器登录与页面可达性 |
| `tests/legacy/` | ❌ 否（`playwright.config.ts` 已 `testIgnore`） | 历史逐页 UI/API 用例：断言基于旧 UI 文案与旧密码策略（`123456`，现要求字母+数字），且含已下线页面，仅作历史参考保留 |

## 本地运行

```bash
# 1) 启动 Redis 与 API（9598）
docker run -d --name ps-test-redis -p 6379:6379 redis:7-alpine
go build -o /tmp/ps-api ./cmd/api && (cd /tmp && /tmp/ps-api &)

# 2) 运行冒烟 E2E（会自动启动 Vite dev server :5173 并代理 /api → :9598）
cd web && npx playwright test tests/smoke.spec.ts --project=chromium --reporter=list
```

## 环境要求

- 首次需安装浏览器：`npx playwright install chromium`
- 可用 `docker exec ps-test-redis redis-cli FLUSHALL` 重置管理员状态以重测首跑建号流程
- 后端密码策略：至少 6 位且同时包含字母与数字（冒烟用例使用 `Admin12345`）
