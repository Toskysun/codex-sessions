const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');
const { chromium } = require('playwright');

test('project browsing groups full paths and scopes previews, filters, selection and conversion', { timeout: 90000 }, async () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'codex-projects-ui-'));
  const home = path.join(root, 'home');
  for (const directory of ['sessions', 'archived_sessions']) fs.mkdirSync(path.join(home, directory), { recursive: true });
  const files = new Map(), index = [];
  function addSession(id, cwd, archived = false, age = 120000 + index.length * 1000) {
    const file = path.join(home, archived ? 'archived_sessions' : 'sessions', id + '.jsonl');
    fs.writeFileSync(file, JSON.stringify({ type: 'session_meta', payload: { id, cwd, model_provider: 'openai' } }) + '\n'
      + JSON.stringify({ type: 'response_item', payload: { type: 'message', role: 'user', content: [{ text: '会话内容 · ' + id }] } }) + '\n');
    const modified = new Date(Date.now() - age);
    fs.utimesSync(file, modified, modified);
    files.set(id, file);
    index.push({ id, thread_name: ['优化会话列表与预览', '处理 provider 切换', '完善账号额度展示'][index.length % 3] + ' · ' + id });
  }
  const cwdVariants = ['D:/Workspace/codex-sessions', 'd:\\workspace\\codex-sessions\\', '\\\\?\\D:\\Workspace\\codex-sessions'];
  for (let i = 0; i < 65; i++) addSession('project-a-' + i, cwdVariants[i % 3], i >= 62);
  addSession('project-b-0', 'E:/Client/codex-sessions');
  addSession('project-b-1', 'E:/Client/codex-sessions');
  addSession('nested', 'D:/Workspace/codex-sessions/docs');
  addSession('linux-upper', '/work/Tool');
  addSession('linux-lower', '/work/tool');
  addSession('network-0', '\\\\server\\share\\magpie');
  addSession('network-1', '\\\\?\\UNC\\SERVER\\share\\magpie\\');
  addSession('no-project-0', '');
  addSession('no-project-1', undefined);
  addSession('long-path', 'D:/Workspace/客户项目与内部工具/一个需要完整区分且不能挤压内容区域的长项目名称');
  addSession('unix-root', '/');
  addSession('drive-root', 'C:/');
  const writeIndex = () => fs.writeFileSync(path.join(home, 'session_index.jsonl'), index.map(row => JSON.stringify(row)).join('\n') + '\n');
  writeIndex();
  const child = spawn(path.resolve('dist/codex-sessions.exe'), ['--home', home, '--data', path.join(root, 'data'), '--no-browser'], { windowsHide: true });
  let browser;
  try {
    const url = await new Promise((resolve, reject) => {
      let output = '';
      const timer = setTimeout(() => reject(Error('startup timeout')), 15000);
      child.stdout.on('data', chunk => {
        output += chunk;
        const match = output.match(/http:\/\/127\.0\.0\.1:\d+\/#\w+/);
        if (match) { clearTimeout(timer); resolve(match[0]); }
      });
      child.on('error', error => { clearTimeout(timer); reject(error); });
    });
    browser = await chromium.launch({ channel: 'msedge', headless: true });
    const page = await browser.newPage({ viewport: { width: 1180, height: 760 }, colorScheme: 'light' });
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.goto(url);
    await page.waitForFunction(() => document.querySelector('#nav-count').textContent === '77');
    await page.locator('[data-recent="5"]').click();
    await page.locator('#tab-projects').click();
    assert.equal(await page.locator('#heading').textContent(), '项目');
    assert.equal(await page.locator('#tab-projects').getAttribute('aria-current'), 'page');
    assert.equal(await page.locator('#project-count').textContent(), '10 个项目');
    assert.equal(await page.locator('#conversion-bar').isVisible(), false);
    const primary = page.locator('.cs-project-row[data-project-key="d:/workspace/codex-sessions"]');
    const other = page.locator('.cs-project-row[data-project-key="e:/client/codex-sessions"]');
    assert.equal(await primary.locator('.cs-project-total strong').textContent(), '65 条');
    assert.equal(await other.locator('.cs-project-total strong').textContent(), '2 条');
    assert.equal(await page.locator('.cs-project-row[data-project-key="/work/Tool"]').count(), 1);
    assert.equal(await page.locator('.cs-project-row[data-project-key="/work/tool"]').count(), 1);
    assert.equal(await page.locator('.cs-project-row[data-project-key="//server/share/magpie"] .cs-project-total strong').textContent(), '2 条');
    assert.equal(await page.locator('.cs-project-row[data-project-key=""]').count(), 1);
    await page.locator('#project-search').fill('\\\\SERVER\\share\\magpie');
    assert.equal(await page.locator('.cs-project-row').count(), 1);
    await page.locator('#project-search').fill('codex-sessions');
    assert.equal(await page.locator('.cs-project-row').count(), 3, 'same names and nested folders remain separate projects');
    await page.locator('#project-search').fill('does-not-exist');
    assert.equal(await page.locator('#project-list .empty h2').textContent(), '没有匹配的项目');
    await page.locator('#project-search').fill('');
    await page.locator('#project-sort').selectOption('count');
    assert.equal(await page.locator('.cs-project-row').first().getAttribute('data-project-key'), 'd:/workspace/codex-sessions');
    await page.locator('#project-sort').selectOption('recent');
    await page.screenshot({ path: 'dist/projects-preview.png' });

    await primary.focus();
    await page.keyboard.press('Enter');
    assert.equal(await page.locator('#selected').textContent(), '已选 0 条', 'global selections cannot leak into a project');
    assert.equal(await page.locator('#count').textContent(), '65 / 65 条');
    assert.equal(await page.locator('#list .row').count(), 60);
    assert.equal(await page.locator('#project-path').textContent(), 'D:/Workspace/codex-sessions');
    const detail = await page.locator('.detail').boundingBox(), library = await page.locator('.library').boundingBox();
    assert.ok(detail.width > library.width, 'project navigation must preserve the wide conversation preview');
    assert.ok((await page.locator('#project-context').boundingBox()).height <= 36);
    await page.locator('#more').click();
    assert.equal(await page.locator('#list .row').count(), 65);
    await page.locator('#list .session').first().click();
    await page.getByText('会话内容 · project-a-0', { exact: true }).waitFor();
    assert.equal(await page.locator('body').getAttribute('data-page'), 'projects', 'preview stays inside its project');
    await page.locator('#archive').selectOption('archived');
    assert.equal(await page.locator('#count').textContent(), '3 / 65 条');
    await page.locator('[data-recent="20"]').click();
    assert.equal(await page.locator('#selected').textContent(), '已选 3 条');
    const request = page.waitForRequest(request => request.url().endsWith('/api/convert') && request.method() === 'POST');
    await page.locator('#target').selectOption('custom');
    await page.locator('#convert').click();
    await page.locator('#proceed').click();
    assert.deepEqual((await request).postDataJSON().ids.sort(), ['project-a-62', 'project-a-63', 'project-a-64']);
    await page.waitForFunction(() => document.querySelector('#status').textContent.includes('已完成') && !document.querySelector('#refresh').disabled);
    const provider = id => JSON.parse(fs.readFileSync(files.get(id), 'utf8').split('\n')[0]).payload.model_provider;
    assert.equal(provider('project-a-62'), 'custom');
    assert.equal(provider('project-b-0'), 'openai');
    assert.equal(provider('project-a-0'), 'openai');
    await page.locator('#archive').selectOption('');
    await page.locator('#search').fill('project-a-64');
    await page.locator('#provider').selectOption('openai');
    assert.equal(await page.locator('#list .session').count(), 0);
    await page.locator('#provider').selectOption('custom');
    assert.equal(await page.locator('#count').textContent(), '1 / 65 条');
    await page.locator('[data-recent="5"]').click();
    await page.locator('#project-back').click();
    await other.click();
    assert.equal(await page.locator('#selected').textContent(), '已选 0 条', 'changing projects clears the previous selection');
    assert.equal(await page.locator('#count').textContent(), '2 / 2 条');
    assert.equal(await page.locator('#search').inputValue(), '');
    assert.equal(await page.locator('#preview .empty h2').textContent(), '打开一段对话');
    await page.locator('#project-back').click();
    await page.locator('.cs-project-row[data-project-key=""]').click();
    assert.equal(await page.locator('#count').textContent(), '2 / 2 条', 'sessions without a working directory remain accessible');
    await page.locator('#project-back').click();
    await primary.click();

    addSession('project-a-later', 'D:/Workspace/codex-sessions', false, 90000);
    writeIndex();
    await page.locator('#search').fill('project-a-later');
    await page.locator('#refresh').click();
    await page.waitForFunction(() => document.querySelector('#count').textContent === '1 / 66 条');
    assert.equal(await page.locator('body').getAttribute('data-page'), 'projects');
    assert.equal(await page.locator('#search').inputValue(), 'project-a-later');
    await page.locator('#search').fill('');
    await page.locator('#list .session').first().click();
    await page.getByText('会话内容 · project-a-later', { exact: true }).waitFor();
    if (await page.locator('#status').isVisible()) await page.locator('#notice-close').click();
    await page.screenshot({ path: 'dist/project-sessions-preview.png' });
    for (const width of [960, 800, 390]) {
      await page.setViewportSize({ width, height: 844 });
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, 'project detail overflow at ' + width);
      assert.equal(await page.locator('#project-back').isVisible(), true);
      assert.equal(await page.locator('#convert').isVisible(), true);
    }
    await page.locator('#project-back').click();
    for (const width of [1440, 960, 800, 390]) {
      await page.setViewportSize({ width, height: 844 });
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, 'project list overflow at ' + width);
      assert.equal(await page.locator('#tab-projects').isVisible(), true);
    }
    await page.screenshot({ path: 'dist/projects-mobile.png', fullPage: true });
    await page.setViewportSize({ width: 1180, height: 760 });
    await page.locator('#theme').click();
    await page.screenshot({ path: 'dist/projects-dark.png', animations: 'disabled' });
    await other.click();
    await page.locator('[data-recent="5"]').click();
    for (const id of ['project-b-0', 'project-b-1']) fs.unlinkSync(files.get(id));
    await page.locator('#refresh').click();
    await page.waitForFunction(() => !document.querySelector('#projects-workspace').hidden);
    assert.equal(await page.locator('#project-count').textContent(), '9 个项目', 'refresh reconciles a removed project');
    assert.equal(await page.locator('#selected').textContent(), '已选 0 条');
    await page.locator('#tab-preview').click();
    assert.equal(await page.locator('#count').textContent(), '76 / 76 条', 'all-session browsing keeps its full scope');
    assert.deepEqual(errors, []);
  } finally {
    if (browser) await browser.close();
    child.kill();
  }
});
