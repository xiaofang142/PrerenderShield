import { test, expect, type APIRequestContext } from '@playwright/test';

/**
 * 主链路冒烟 E2E（CI 门禁）
 *
 * 覆盖：健康检查 → 首跑建号/登录 → 建站/WAF 配置/处罚 CRUD/API 审计 → 浏览器登录与页面可达性。
 * 旧版逐页 UI/API 用例已移入 tests/legacy/（历史断言与当前 UI/密码策略脱节，不参与门禁）。
 * 测试使用强密码 Admin12345（后端要求字母+数字）。
 */

test.describe.configure({ mode: 'serial' });

const ADMIN = { username: 'admin', password: 'Admin12345' };
let token = '';
let siteId = '';

async function loginApi(request: APIRequestContext): Promise<string> {
  if (token) return token;
  const res = await request.post('/api/v1/auth/login', { data: ADMIN });
  expect(res.ok(), `login http status ${res.status()}`).toBeTruthy();
  const body = await res.json();
  expect(body.code, JSON.stringify(body)).toBe(200);
  expect(body.data?.token, 'login must return token').toBeTruthy();
  token = body.data.token;
  return token;
}

function authHeaders(t: string) {
  return { Authorization: `Bearer ${t}`, 'Content-Type': 'application/json' };
}

test('API 健康检查与版本接口可用', async ({ request }) => {
  const health = await request.get('/api/v1/health');
  expect(health.ok()).toBeTruthy();
  const hj = await health.json();
  expect(hj.code).toBe(200);
  expect(hj.data?.status).toBe('running');

  const ver = await request.get('/api/v1/version');
  expect(ver.ok()).toBeTruthy();
  expect((await ver.json()).code).toBe(200);
});

test('首跑创建管理员并登录，后续 /auth/first-run 变为 false', async ({ request }) => {
  const t = await loginApi(request);
  expect(t.length).toBeGreaterThan(10);

  const fr = await request.get('/api/v1/auth/first-run');
  expect(fr.ok()).toBeTruthy();
  const fj = await fr.json();
  expect(fj.data?.isFirstRun).toBe(false);
});

test('建站 → WAF 观察模式/处罚策略 → 处罚封禁与解封 → API 审计 → 删站', async ({ request }) => {
  const t = await loginApi(request);
  const headers = authHeaders(t);

  // 1. 建站
  const create = await request.post('/api/v1/sites', {
    headers,
    data: { name: 'E2E Site', domains: ['e2e.example'], port: 19081, mode: 'static' },
  });
  expect(create.ok(), await create.text()).toBeTruthy();
  const cj = await create.json();
  expect(cj.code).toBe(200);
  siteId = cj.data?.id;
  expect(siteId).toBeTruthy();

  // 2. WAF 配置：观察模式 + 处罚策略
  const put = await request.put(`/api/v1/sites/${siteId}/waf`, {
    headers,
    data: {
      enabled: true,
      mode: 'observe',
      action: 'block',
      punish_enabled: true,
      punish_threshold: 2,
      punish_window_sec: 60,
      punish_ban_seconds: 60,
    },
  });
  expect(put.ok(), await put.text()).toBeTruthy();
  const pj = await put.json();
  expect(pj.code).toBe(200);
  expect(pj.data?.mode).toBe('observe');
  expect(pj.data?.punish_enabled).toBe(true);
  expect(pj.data?.punish_threshold).toBe(2);

  const getWaf = await request.get(`/api/v1/sites/${siteId}/waf`, { headers });
  const gj = await getWaf.json();
  expect(gj.data?.mode).toBe('observe');

  // 3. 手动封禁 / 列表 / 解封
  const ban = await request.post('/api/v1/firewall/punishments', {
    headers,
    data: { site_id: siteId, ip: '203.0.113.7', permanent: false, seconds: 120, reason: 'e2e' },
  });
  expect(ban.ok(), await ban.text()).toBeTruthy();

  const banPerm = await request.post('/api/v1/firewall/punishments', {
    headers,
    data: { site_id: siteId, ip: '203.0.113.8', permanent: true, reason: 'e2e-perm' },
  });
  expect(banPerm.ok()).toBeTruthy();

  const list = await request.get(`/api/v1/firewall/punishments?site_id=${siteId}`, { headers });
  expect(list.ok()).toBeTruthy();
  const lj = await list.json();
  expect(lj.data?.total).toBe(2);
  const perm = (lj.data.items as Array<Record<string, unknown>>).find((i) => i.ip === '203.0.113.8');
  expect(perm?.permanent).toBe(true);
  expect(perm?.remaining_seconds).toBe(-1);

  // 非法封禁参数被拒绝
  const bad = await request.post('/api/v1/firewall/punishments', {
    headers,
    data: { site_id: siteId, ip: '203.0.113.9', permanent: false, seconds: 0 },
  });
  expect(bad.status()).toBe(400);

  const unban = await request.delete(`/api/v1/firewall/punishments/203.0.113.7?site_id=${siteId}`, { headers });
  expect(unban.ok()).toBeTruthy();
  const list2 = await (await request.get(`/api/v1/firewall/punishments?site_id=${siteId}`, { headers })).json();
  expect(list2.data?.total).toBe(1);

  // 4. API 审计与趋势
  const audit = await request.get(`/api/v1/firewall/api-audit?site_id=${siteId}`, { headers });
  expect(audit.ok()).toBeTruthy();
  const aj = await audit.json();
  expect(aj.code).toBe(200);
  expect(Array.isArray(aj.data?.items)).toBe(true);
  expect(aj.data?.summary?.endpoints).toBeGreaterThanOrEqual(0);

  const trend = await request.get(`/api/v1/firewall/trend?site_id=${siteId}`, { headers });
  expect(trend.ok()).toBeTruthy();
  expect(Array.isArray((await trend.json()).data?.points)).toBe(true);

  // 5. 站点出现在列表
  const sites = await request.get('/api/v1/sites', { headers });
  expect(sites.ok()).toBeTruthy();
  const sj = await sites.json();
  const arr = Array.isArray(sj.data) ? sj.data : sj.data?.sites || [];
  expect(arr.some((s: { id: string }) => s.id === siteId)).toBe(true);

  // 6. 清理站点
  const del = await request.delete(`/api/v1/sites/${siteId}`, { headers });
  expect(del.ok()).toBeTruthy();
  siteId = '';
});

test('浏览器登录后进入控制台，并可打开 API 审计与 WAF 大屏页面', async ({ page }) => {
  await page.goto('/login');
  await page.waitForLoadState('domcontentloaded');

  // 登录表单（Ant Design 输入框无 name，按表单内顺序定位）
  const inputs = page.locator('form input');
  await expect(inputs.nth(0)).toBeVisible({ timeout: 15000 });
  await inputs.nth(0).fill(ADMIN.username);
  await inputs.nth(1).fill(ADMIN.password);
  await page.locator('button[type="submit"]').click();

  await page.waitForURL('/', { timeout: 20000 });
  await expect(page.locator('h1.page-title')).toBeVisible({ timeout: 15000 });

  // API 审计页面
  await page.goto('/firewall/api-audit');
  await expect(page.getByText(/API (审计|Audit)/).first()).toBeVisible({ timeout: 15000 });

  // 流量监控大屏页面
  await page.goto('/waf/screen/traffic');
  await expect(page.locator('body')).not.toContainText('Login', { timeout: 10000 });
});
