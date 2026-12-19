const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');
const { chromium } = require('playwright');

function fixtureAuth(email, account, revision = '') {
  const claims = Buffer.from(JSON.stringify({ email, sub: email, 'https://api.openai.com/auth': { chatgpt_plan_type: 'plus' } })).toString('base64url');
  return Buffer.from(JSON.stringify({ tokens: { id_token: 'h.' + claims + '.s', account_id: account, access_token: 'TEST_ONLY_' + account + revision } }));
}

function waitForAddress(child) {
  return new Promise((resolve, reject) => {
    let output = '';
    const timer = setTimeout(() => reject(Error('startup timeout')), 15000);
    child.stdout.on('data', chunk => {
      output += chunk;
      const match = output.match(/http:\/\/127\.0\.0\.1:\d+\/#\w+/);
      if (match) { clearTimeout(timer); resolve(match[0]); }
    });
    child.on('error', error => { clearTimeout(timer); reject(error); });
  });
}

test('account quota windows, startup refresh, opt-in ten-minute polling, failures and responsive layout', async () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'codex-quota-ui-'));
  const home = path.join(root, 'home'); fs.mkdirSync(path.join(home, 'sessions'), { recursive: true });
  const session = path.join(home, 'sessions', 'preview.jsonl');
  fs.writeFileSync(session, JSON.stringify({ type: 'session_meta', payload: { id: 'quota-preview', cwd: 'D:/Projects/Workspace', model_provider: 'openai' } }) + '\n');
  const old = new Date(Date.now() - 300000); fs.utimesSync(session, old, old);
  const child = spawn(path.resolve('dist/codex-sessions.exe'), ['--home', home, '--data', path.join(root, 'data'), '--no-browser'], { windowsHide: true });
  let browser;
  try {
    const url = await waitForAddress(child);
    browser = await chromium.launch({ channel: 'msedge', headless: true });
    const page = await browser.newPage({ viewport: { width: 1180, height: 760 } });
    await page.clock.install();
    const errors = [], consoleErrors = [], calls = [], cache = new Map(), modes = new Map();
    page.on('pageerror', error => errors.push(error.message));
    page.on('console', message => { if (message.type() === 'error') consoleErrors.push(message.text()); });
    // Mirror persisted usage snapshots while keeping refresh traffic local.
    await page.route('**/api/accounts', async route => {
      const response = await route.fetch();
      const list = await response.json();
      for (const account of list.accounts) if (cache.has(account.id)) account.usage = cache.get(account.id);
      await route.fulfill({ response, json: list });
    });
    let releaseSlow, slowStarted;
    await page.route('**/api/accounts/refresh', async route => {
      // Query only the local account metadata; no fixture token reaches OpenAI.
      const id = route.request().postDataJSON().id;
      const response = await page.request.get(new URL('/api/accounts', route.request().url()).href, { headers: { Authorization: route.request().headers().authorization } });
      const account = (await response.json()).accounts.find(a => a.id === id);
      calls.push(account.name);
      const mode = modes.get(account.name);
      if (mode === 'slow') { slowStarted?.(); await new Promise(resolve => { releaseSlow = resolve; }); }
      const now = await page.evaluate(() => Date.now());
      let usage;
      if (mode === 'error' || mode === 'cooldown') {
        usage = { ...cache.get(id), status: 'error', checked_at: new Date(now).toISOString(), error: mode === 'error' ? '无法连接用量服务，请检查网络或代理后重试' : '查询过于频繁，请稍后重试', ...(mode === 'cooldown' ? { retry_at: new Date(now + 120000).toISOString() } : {}) };
      } else {
        const five = { kind: 'five_hour', label: '5 小时额度', used_percent: mode === 'updated' ? 41 : 28, limit_seconds: 18000, resets_at: new Date(now + 7200000).toISOString() };
        const weekly = { kind: 'weekly', label: '周额度', used_percent: account.name === '工作账号' ? 94 : 45, limit_seconds: 604800, resets_at: new Date(now + 172800000).toISOString() };
        if (account.name === '备用账号') { five.used_percent = 100; five.resets_at = new Date(now - 60000).toISOString(); }
        usage = { status: 'ready', plan: account.name === '工作账号' ? 'free' : 'plus', allowed: account.name !== '备用账号', checked_at: new Date(now).toISOString(), fetched_at: new Date(now).toISOString(), windows: account.name === '工作账号' ? [weekly] : [five, weekly] };
        cache.set(id, usage);
      }
      await route.fulfill({ json: { ...account, usage, token_expires_at: new Date(now + 3600000).toISOString(), token_refreshed_at: new Date(now - 3600000).toISOString(), subscription_until: new Date(now + 30 * 86400000).toISOString() } });
    });
    await page.goto(url);
    await page.locator('.cs-row').waitFor();
    const area = await page.locator('#session-workspace').boundingBox();
    const preview = await page.locator('.detail').boundingBox();
    assert.ok(area.y < 110, 'session content must start near the toolbar');
    assert.ok(preview.width > 600, 'the main preview needs the majority of the available width');
    await page.setViewportSize({ width: 960, height: 620 });
    assert.ok((await page.locator('.detail').boundingBox()).width > 490, 'preview remains wide at the old default window size');
    await page.locator('#tab-accounts').click();
    assert.equal(await page.locator('#account-auto-refresh').isChecked(), false, 'periodic refresh defaults to off');
    assert.match(await page.locator('.cs-auto-refresh').textContent(), /每 10 分钟刷新/);
    await page.locator('#account-files').setInputFiles([
      { name: '个人账号.json', mimeType: 'application/json', buffer: fixtureAuth('personal@example.test', 'personal') },
      { name: '工作账号.json', mimeType: 'application/json', buffer: fixtureAuth('work@example.test', 'work') },
      { name: '备用账号.json', mimeType: 'application/json', buffer: fixtureAuth('backup@example.test', 'backup') },
      { name: 'API Key.json', mimeType: 'application/json', buffer: Buffer.from('{"OPENAI_API_KEY":"TEST_ONLY_KEY"}') }
    ]);
    await page.waitForFunction(() => document.querySelectorAll('.cs-account-row').length === 4 && !document.querySelector('#account-import').disabled && document.querySelector('#account-refresh-all').textContent === '全部刷新');
    assert.deepEqual([...calls].sort(), ['个人账号', '备用账号', '工作账号'].sort(), 'import refreshes each new ChatGPT account once even with periodic polling disabled');
    const beforeUpdatedImport = calls.length;
    await page.locator('#account-files').setInputFiles([
      { name: '个人账号.json', mimeType: 'application/json', buffer: fixtureAuth('personal@example.test', 'personal', '_UPDATED') },
      { name: '工作账号.json', mimeType: 'application/json', buffer: fixtureAuth('work@example.test', 'work') },
      { name: 'invalid.json', mimeType: 'application/json', buffer: Buffer.from('{"invalid":true}') }
    ]);
    await page.waitForFunction(() => document.querySelector('#status').textContent.includes('新增 0 · 更新 1 · 重复 1 · 失败 1') && !document.querySelector('#account-import').disabled && document.querySelector('#account-refresh-all').textContent === '全部刷新');
    assert.deepEqual(calls.slice(beforeUpdatedImport), ['个人账号'], 'reimport refreshes only updated credentials, skipping duplicate and failed files');
    const beforeStartup = calls.length;
    await page.reload();
    await page.waitForFunction(() => document.querySelectorAll('.cs-account-row').length === 4 && document.querySelector('#account-refresh-all').textContent === '全部刷新');
    assert.equal(await page.locator('#session-workspace').isVisible(), true);
    assert.equal(await page.locator('#account-auto-refresh').isChecked(), false);
    assert.deepEqual(calls.slice(beforeStartup).sort(), ['个人账号', '备用账号', '工作账号'].sort(), 'startup refreshes each saved ChatGPT account once even with fresh cached data and the account page hidden');
    await page.locator('#tab-accounts').click();
    const card = name => page.locator('.cs-account-row').filter({ has: page.locator('.cs-account-title strong').getByText(name, { exact: true }) });
    const personal = card('个人账号'), work = card('工作账号'), spare = card('备用账号'), key = card('API Key');
    assert.equal(await personal.locator('[data-window="five_hour"] .cs-quota-value strong').textContent(), '72%');
    assert.equal(await personal.locator('[data-window="weekly"] .cs-quota-value strong').textContent(), '55%');
    assert.equal(await work.locator('[data-window="five_hour"] .cs-quota-value strong').textContent(), '—');
    assert.match(await work.textContent(), /接口未提供此额度/);
    assert.equal(await work.locator('[data-window="weekly"] .cs-quota-value strong').textContent(), '6%');
    assert.equal(await key.getByRole('button', { name: '刷新额度', exact: true }).isDisabled(), true);
    assert.match(await key.textContent(), /API Key 不提供订阅额度/);
    assert.match(await spare.textContent(), /已到重置时间 · 待刷新/);
    assert.equal(await spare.locator('[data-window="five_hour"] .cs-quota-value strong').textContent(), '0%', 'passing the reset timestamp must not invent replenished quota');
    await personal.getByRole('button', { name: '时间节点', exact: true }).click();
    for (const label of ['导入时间', '凭据更新', '令牌续期', '登录有效期', '订阅到期', '额度更新', '5 小时额度重置', '周额度重置']) assert.equal(await personal.getByText(label, { exact: true }).isVisible(), true);
    assert.equal(await personal.locator('.cs-account-timeline').isVisible(), true);
    const countBefore = calls.length;
    modes.set('个人账号', 'updated');
    await personal.getByRole('button', { name: '刷新额度', exact: true }).click();
    await page.waitForFunction(() => [...document.querySelectorAll('.cs-account-row')].some(row => row.textContent.includes('个人账号') && row.querySelector('.cs-quota-value strong').textContent === '59%'));
    assert.deepEqual(calls.slice(countBefore), ['个人账号'], 'a card refresh must query only that account');
    assert.equal(await personal.locator('.cs-account-timeline').isVisible(), true, 'refresh keeps expanded timestamps open');
    assert.equal(await work.locator('[data-window="weekly"] .cs-quota-value strong').textContent(), '6%');
    await personal.getByRole('button', { name: '时间节点', exact: true }).click();
    modes.set('个人账号', 'error');
    await personal.getByRole('button', { name: '刷新额度', exact: true }).click();
    await personal.getByText('刷新失败 · 显示上次数据', { exact: true }).waitFor();
    assert.equal(await personal.locator('[data-window="five_hour"] .cs-quota-value strong').textContent(), '59%');
    assert.match(await personal.textContent(), /无法连接用量服务/);
    assert.equal(await personal.getByRole('button', { name: '刷新额度', exact: true }).isEnabled(), true);
    modes.set('个人账号', 'updated');
    const beforeAll = calls.length;
    await page.locator('#account-refresh-all').click();
    await page.waitForFunction(() => document.querySelector('#account-refresh-all').textContent === '全部刷新' && !document.querySelector('.cs-quota-error'));
    assert.deepEqual(calls.slice(beforeAll).sort(), ['个人账号', '备用账号', '工作账号'].sort(), 'refresh all includes every ChatGPT account');
    modes.set('备用账号', 'slow');
    const started = new Promise(resolve => { slowStarted = resolve; });
    await spare.getByRole('button', { name: '刷新额度', exact: true }).click();
    await started;
    assert.equal(await spare.getByRole('button', { name: '刷新额度', exact: true }).isDisabled(), true);
    assert.equal(await personal.getByRole('button', { name: '刷新额度', exact: true }).isEnabled(), true, 'one slow account must not block another');
    releaseSlow();
    await page.waitForFunction(() => document.querySelector('#account-refresh-all').textContent === '全部刷新');
    modes.set('个人账号', 'cooldown');
    await personal.getByRole('button', { name: '刷新额度', exact: true }).click();
    await personal.getByText('稍后重试', { exact: true }).waitFor();
    assert.equal(await personal.getByRole('button', { name: '刷新额度', exact: true }).isDisabled(), true);
    await page.locator('#account-search').fill('work@example.test');
    assert.equal(await page.locator('.cs-account-row').count(), 1);
    await page.locator('#account-search').fill('');
    await page.locator('#account-filter').selectOption('API Key');
    assert.equal(await page.locator('.cs-account-row').count(), 1);
    await page.locator('#account-filter').selectOption('');
    assert.equal(await page.locator('#account-auto-refresh').isChecked(), false);
    if (await page.locator('#status').isVisible()) await page.locator('#notice-close').click();
    await page.setViewportSize({ width: 1180, height: 760 });
    assert.equal(await page.locator('#account-import').isEnabled(), true);
    await page.screenshot({ path: 'dist/accounts-quota-preview.png', fullPage: true, animations: 'disabled' });
    await page.locator('#theme').click();
    await page.screenshot({ path: 'dist/accounts-quota-dark.png', fullPage: true, animations: 'disabled' });
    for (const width of [1440, 960, 800, 390]) {
      await page.setViewportSize({ width, height: 844 });
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, 'no page overflow at ' + width);
      assert.equal(await page.locator('#tab-preview').isVisible(), true);
      assert.equal(await page.locator('#tab-accounts').isVisible(), true);
      assert.equal(await page.locator('#tab-projects').isVisible(), true);
    }
    await page.screenshot({ path: 'dist/accounts-quota-mobile.png', fullPage: true });
    await page.locator('#tab-projects').click();
    assert.equal(await page.locator('#projects-workspace').isVisible(), true);
    await page.locator('#tab-accounts').click();
    assert.equal(await page.locator('#account-auto-refresh').isChecked(), false);
    modes.clear();
    const beforeDisabled = calls.length;
    await page.clock.fastForward(11 * 60000);
    await page.locator('#tab-projects').click();
    await page.locator('#tab-accounts').click();
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
    assert.equal(await page.locator('#account-refresh-all').textContent(), '全部刷新');
    assert.equal(calls.length, beforeDisabled, 'disabled polling stays quiet across elapsed time, tab changes and visibility changes');
    await page.locator('#account-auto-refresh').check();
    await page.waitForFunction(() => document.querySelector('#account-refresh-all').textContent === '全部刷新' && !document.querySelector('.cs-quota-error'));
    assert.deepEqual(calls.slice(beforeDisabled).sort(), ['个人账号', '备用账号', '工作账号'].sort(), 'enabling polling updates overdue quotas');
    assert.equal(await page.evaluate(() => localStorage.getItem('account-auto-refresh')), 'on');
    const beforeAuto = calls.length;
    await page.clock.fastForward(5 * 60000);
    assert.equal(await page.locator('#account-refresh-all').textContent(), '全部刷新');
    assert.equal(calls.length, beforeAuto, 'five minutes must not trigger the ten-minute timer');
    await page.clock.fastForward(4 * 60000 + 58000);
    assert.equal(await page.locator('#account-refresh-all').textContent(), '全部刷新');
    assert.equal(calls.length, beforeAuto, 'no periodic quota request before ten minutes');
    await page.clock.fastForward(32000);
    await page.waitForFunction(() => document.querySelector('#account-refresh-all').textContent === '全部刷新');
    assert.deepEqual(calls.slice(beforeAuto).sort(), ['个人账号', '备用账号', '工作账号'].sort(), 'visible account page refreshes after ten minutes');
    await page.locator('#account-auto-refresh').uncheck();
    assert.equal(await page.evaluate(() => localStorage.getItem('account-auto-refresh')), 'off');
    const afterDisabled = calls.length;
    await page.clock.fastForward(20 * 60000);
    assert.equal(await page.locator('#account-refresh-all').textContent(), '全部刷新');
    assert.equal(calls.length, afterDisabled, 'unchecking polling stops later automatic requests');
    assert.deepEqual(errors, []);
    assert.deepEqual(consoleErrors, []);
  } finally { if (browser) await browser.close(); child.kill(); }
});
