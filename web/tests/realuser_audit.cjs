/* eslint-disable */
// 真人化全页面遍历巡检: 登录 → 逐页进入 → 深交互 → 捕获 控制台错误/JS异常/网络失败/4xx/5xx
const { chromium } = require('playwright');
const fs = require('fs');

const BASE = process.env.AUDIT_BASE || 'http://127.0.0.1:5173';
const API = process.env.AUDIT_API || 'http://127.0.0.1:9598';
const USER = process.env.AUDIT_USER || 'admin';
const PASS = process.env.AUDIT_PASS || 'Admin@123456';

const ROUTES = [
  ['/', 'overview'],
  ['/sites', 'sites'],
  ['/firewall', 'firewall'],
  ['/firewall/rules', 'firewall-rules'],
  ['/dashboard', 'dashboard'],
  ['/prerender', 'prerender'],
  ['/prerender/preheat', 'preheat'],
  ['/prerender/push', 'push'],
  ['/monitoring', 'monitoring'],
  ['/monitoring/alerts', 'alerts'],
  ['/logs', 'logs'],
  ['/crawler', 'crawler'],
  ['/system', 'system'],
  ['/ssl', 'ssl'],
  ['/settings', 'settings'],
];

const report = { start: new Date().toISOString(), base: BASE, user: USER, pages: [], issues: [] };

function rec(issues, kind, url, detail) {
  issues.push({ kind, url, detail: String(detail).slice(0, 500), ts: Date.now() });
}

(async () => {
  const browser = await chromium.launch();
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await ctx.newPage();

  const issues = [];
  const apiFailures = [];
  const netFailures = [];

  const IGNORE = /React Router Future Flag|react-router|\/@vite\/client/i;
  page.on('console', (m) => {
    if (m.type() === 'error' && !IGNORE.test(m.text())) rec(issues, 'console', page.url(), m.text());
    else if (m.type() === 'warning' && /React|Warning/i.test(m.text()) && !IGNORE.test(m.text())) {
      rec(issues, 'console-warn', page.url(), m.text().slice(0, 200));
    }
  });
  page.on('pageerror', (e) => rec(issues, 'pageerror', page.url(), e.stack || e.message));
  page.on('requestfailed', (r) => rec(netFailures, 'request-failed', r.url(), (r.failure() && r.failure().errorText) || ''));
  page.on('response', (r) => {
    const u = r.url();
    if (u.includes('/api/v1/') && r.status() >= 400) {
      rec(apiFailures, `api-${r.status()}`, u, '');
    }
  });

  const pageRec = {};
  function setPage(name, data) { pageRec[name] = data; }

  try {
    // ── 1. 登录 (真实表单操作) ──
    await page.goto(BASE + '/login', { waitUntil: 'domcontentloaded', timeout: 30000 });
    await page.waitForTimeout(2500);
    // 处理可能出现的初始化向导
    const wizard = page.locator('text=系统初始化向导').first();
    if (await wizard.count().then(n => n > 0)) {
      await page.locator('input[type="checkbox"]').first().click().catch(() => {});
      await page.locator('button:has-text("下一步")').first().click();
      await page.waitForTimeout(800);
      const fills = { 'Username': USER, 'Password': PASS, 'Confirm Password': PASS, 'Email': 'admin@example.com', 'Company': 'Test' };
      for (const [ph, val] of Object.entries(fills)) {
        await page.locator(`input[placeholder="${ph}"]`).first().fill(val).catch(() => {});
      }
      await page.locator('button:has-text("下一步")').first().click();
      await page.waitForTimeout(800);
      await page.locator('button:has-text("完成")').first().click().catch(() => {});
      await page.waitForTimeout(1500);
    }
    await page.fill('input[placeholder="Username"]', USER);
    await page.fill('input[placeholder="Password"]', PASS);
    await page.locator('button[type="submit"], button:has-text("登录"), button:has-text("Login")').first().click();
    await page.waitForTimeout(4000);
    setPage('login', { url: page.url(), bodyLen: await page.evaluate(() => document.body ? document.body.innerText.length : 0), issues: issues.splice(0) });
  } catch (e) {
    rec(issues, 'login-fail', page.url(), e.message);
  }

  // ── 2. 逐页遍历 + 深交互 ──
  const menuNames = ['站点','Sites','防火墙','Firewall','仪表盘','Dashboard','预渲染','Prerender','监控','Monitoring','日志','Logs','爬虫','Crawler','系统','System','SSL','设置','Settings','概览','Overview'];

  for (const [route, name] of ROUTES) {
    const before = issues.length + apiFailures.length + netFailures.length;
    let pageState = { route, name, status: 'ok', notes: [] };
    try {
      await page.goto(BASE + route, { waitUntil: 'domcontentloaded', timeout: 30000 });
      await page.waitForTimeout(2500);
      // 若被踢到登录页 (未登录/权限)
      if (page.url().includes('/login')) {
        pageState.status = 'redirect-to-login';
        pageState.notes.push('Unauthenticated route redirect, auth guard works OR token invalid');
        const tokenInStorage = await page.evaluate(() => localStorage.getItem('token'));
        pageState.notes.push('token-present=' + !!tokenInStorage);
      } else {
        const rootLen = await page.evaluate(() => document.getElementById('root') ? document.getElementById('root').innerHTML.length : 0);
        pageState.rootLen = rootLen;
        if (rootLen < 150) pageState.notes.push('POSSIBLE EMPTY ROOT len=' + rootLen);
        // 收集页面按钮/输入/标签文本, 辅助定位深交互
        const ui = await page.evaluate(() => {
          const text = (els) => Array.from(new Set(Array.from(els).map(e => (e.textContent || e.getAttribute('placeholder') || e.getAttribute('aria-label') || '').trim()).filter(Boolean))).slice(0, 40);
          return {
            buttons: text(document.querySelectorAll('button')),
            inputs: text(document.querySelectorAll('input')),
            tabs: text(document.querySelectorAll('.ant-tabs-tab')),
            headings: text(document.querySelectorAll('h1,h2,h3')),
          };
        });
        pageState.ui = ui;
        // 尝试安全交互: 点击每个 tab
        for (const t of ui.tabs) {
          try {
            await page.locator('.ant-tabs-tab', { hasText: t }).first().click();
            await page.waitForTimeout(600);
          } catch (_) {}
        }
      }
    } catch (e) {
      pageState.status = 'nav-error';
      pageState.notes.push('error: ' + e.message.slice(0, 200));
    }
    pageState.issues = issues.length + apiFailures.length + netFailures.length - before;
    setPage(name, pageState);
  }

  // 退出登录
  try {
    await page.locator('.anticon-logout').first().click();
    await page.waitForTimeout(1500);
    setPage('logout', { url: page.url() });
  } catch (e) {
    setPage('logout', { url: page.url(), note: e.message.slice(0, 100) });
  }

  await browser.close();
  report.pages = pageRec;
  report.issues = issues;
  report.apiFailures = apiFailures;
  report.netFailures = netFailures;
  fs.writeFileSync('/tmp/realuser_report.json', JSON.stringify(report, null, 2));
  console.log('==== ADDRESSES CHECKED: ' + ROUTES.length);
  console.log('JS/Console errors: ' + issues.length);
  console.log('API 4xx/5xx: ' + apiFailures.length);
  console.log('Network failures: ' + netFailures.length);
  issues.slice(0, 40).forEach(i => console.log('  [CONSOLE/JS] ' + i.url + ' :: ' + i.detail));
  apiFailures.slice(0, 40).forEach(i => console.log('  [API] ' + i.kind + ' ' + i.url));
  netFailures.slice(0, 40).forEach(i => console.log('  [NET] ' + i.url + ' :: ' + i.detail));
  console.log('Report: /tmp/realuser_report.json');
})();
