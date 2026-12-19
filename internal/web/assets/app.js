'use strict';
const $ = id => document.getElementById(id);
const token = location.hash.slice(1) || sessionStorage.getItem('token') || '';
sessionStorage.setItem('token', token);
history.replaceState(null, '', location.pathname);
let sessions = [], selected = new Set(), limit = 60, focused = '', busy = false, previewVersion = 0;
let scanWarnings = [];
let projects = new Map(), activeProject = null, sessionScope = null, currentPage = 'sessions';
const emptyPreview = $('preview').firstElementChild.cloneNode(true);
const keptTheme = localStorage.getItem('theme');
if (keptTheme) document.documentElement.dataset.theme = keptTheme;

async function api(path, body) {
  const response = await fetch('/api/' + path, {
    headers: { Authorization: 'Bearer ' + token, ...(body ? { 'Content-Type': 'application/json' } : {}) },
    ...(body ? { method: 'POST', body: JSON.stringify(body) } : {})
  });
  const data = await response.json();
  if (!response.ok) throw Error(data.error || response.statusText);
  return data;
}
function el(tag, text, cls) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (cls) node.className = cls;
  return node;
}
let noticeTimer;
function dismissNotice() {
  clearTimeout(noticeTimer);
  $('status').hidden = true;
}
function notice(text, kind = 'error') {
  clearTimeout(noticeTimer);
  const box = $('status');
  box.dataset.kind = kind;
  $('notice-icon').textContent = { success: '✓', error: '!', progress: '…', info: 'i' }[kind];
  $('notice-text').textContent = text;
  $('notice-close').hidden = kind === 'progress';
  box.hidden = false;
  if (kind === 'success') noticeTimer = setTimeout(dismissNotice, 3500);
  else if (kind === 'error' && !text.includes('\n')) noticeTimer = setTimeout(dismissNotice, 9000);
}
function renderScanWarnings() {
  $('scan-warnings').hidden = !scanWarnings.length || currentPage === 'accounts';
  $('scan-warning-summary').textContent = `扫描提示（${scanWarnings.length}）：部分文件暂未识别，点击查看`;
  $('scan-warning-details').textContent = scanWarnings.slice(0, 100).join('\n')
    + (scanWarnings.length > 100 ? `\n另有 ${scanWarnings.length - 100} 条提示未展开。` : '');
}
function projectInfo(cwd) {
  let path = (cwd || '').trim().replace(/\\/g, '/');
  if (!path) return { key: '', name: '未记录项目', path: '' };
  path = path.replace(/^\/\/\?\/UNC\//i, '//').replace(/^\/\/\?\/(?=[a-z]:\/)/i, '');
  const windows = /^[a-z]:\//i.test(path) || path.startsWith('//');
  const prefix = path.startsWith('//') ? '//' : '';
  path = prefix + path.slice(prefix.length).replace(/\/+/g, '/');
  path = path.replace(/\/+$/, '') || '/';
  if (windows && /^[a-z]:$/i.test(path)) path += '/';
  return {
    key: windows ? path.toLowerCase() : path,
    name: path.split('/').filter(Boolean).pop() || path,
    path
  };
}
function indexProjects() {
  projects = new Map();
  for (const session of sessions) {
    const info = projectInfo(session.cwd);
    if (!projects.has(info.key)) projects.set(info.key, { ...info, sessions: [], last: session.last });
    const project = projects.get(info.key);
    project.sessions.push(session);
    if (new Date(session.last) > new Date(project.last)) project.last = session.last;
  }
  $('nav-project-count').textContent = projects.size;
}
function scopeSessions() {
  return sessionScope === null ? sessions : projects.get(sessionScope)?.sessions || [];
}
function resetPreview() {
  $('resume-actions').hidden = true;
  focused = '';
  previewVersion++;
  $('preview').replaceChildren(emptyPreview.cloneNode(true));
}
function setSessionScope(key) {
  if (sessionScope === key) return;
  sessionScope = key;
  selected.clear();
  limit = 60;
  for (const id of ['search', 'provider', 'archive']) $(id).value = '';
  resetPreview();
}
function renderProjects() {
  const query = $('project-search').value.trim().replace(/\\/g, '/').toLowerCase();
  const rows = [...projects.values()].filter(p => [p.name, p.path].join(' ').toLowerCase().includes(query));
  const sort = $('project-sort').value;
  rows.sort((a, b) => {
    if (!a.path || !b.path) return Number(!a.path) - Number(!b.path);
    const difference = sort === 'recent' ? new Date(b.last) - new Date(a.last)
      : sort === 'count' ? b.sessions.length - a.sessions.length : 0;
    return difference || a.name.localeCompare(b.name, 'zh-CN', { numeric: true }) || a.path.localeCompare(b.path);
  });
  $('project-count').textContent = query ? `${rows.length} / ${projects.size} 个项目` : `${projects.size} 个项目`;
  $('project-list').replaceChildren();
  for (const project of rows) {
    const row = el('button', undefined, 'cs-project-row');
    row.dataset.projectKey = project.key;
    row.setAttribute('aria-label', `${project.name} · ${project.path || '未记录工作目录'} · ${project.sessions.length} 条会话`);
    const identity = el('span', undefined, 'cs-project-identity');
    const words = el('span', undefined, 'cs-project-words');
    const path = el('span', project.path || '这些会话没有记录工作目录', 'cs-project-directory');
    path.title = project.path;
    words.append(el('strong', project.name), path);
    identity.append($('tab-projects').querySelector('svg').cloneNode(true), words);
    const count = el('span', undefined, 'cs-project-total');
    count.append(el('strong', project.sessions.length + ' 条'));
    const archived = project.sessions.filter(s => s.archived).length;
    if (archived) count.append(el('small', archived + ' 条已归档'));
    const activity = el('span', undefined, 'cs-project-activity');
    activity.append(el('span', relativeDate(project.last)), el('small', new Date(project.last).toLocaleDateString()));
    activity.title = new Date(project.last).toLocaleString();
    const arrow = el('span', '›', 'cs-project-arrow');
    arrow.setAttribute('aria-hidden', 'true');
    row.append(identity, count, activity, arrow);
    row.onclick = () => {
      activeProject = project.key;
      showTab('projects');
      $('project-back').focus({ preventScroll: true });
    };
    $('project-list').append(row);
  }
  if (!rows.length) {
    const empty = el('div', undefined, 'empty');
    empty.append(el('h2', projects.size ? '没有匹配的项目' : '还没有找到项目'),
      el('p', projects.size ? '试试项目名称或工作目录中的关键词。' : '读取到会话后，会自动按工作目录分组。'));
    $('project-list').append(empty);
  }
}
function browseProjects() {
  const previous = activeProject;
  activeProject = null;
  selected.clear();
  resetPreview();
  showTab('projects');
  if (previous !== null) [...$('project-list').children].find(row => row.dataset.projectKey === previous)?.focus({ preventScroll: true });
}
function filtered() {
  const query = $('search').value.trim().toLowerCase();
  return scopeSessions().filter(s => (!$('provider').value || s.provider === $('provider').value)
    && (!$('archive').value || s.archived === ($('archive').value === 'archived'))
    && (!query || [s.title, s.cwd, s.id].join(' ').toLowerCase().includes(query)));
}
function sync() {
  $('selected').textContent = `已选 ${selected.size} 条`;
  $('convert').disabled = busy || !selected.size;
  $('refresh').disabled = busy;
  $('target').disabled = busy;
}
function relativeDate(value) {
  const date = new Date(value), age = Math.max(0, Date.now() - date.getTime());
  if (age < 3600000) return Math.max(1, Math.floor(age / 60000)) + ' 分钟前';
  if (age < 86400000) return Math.floor(age / 3600000) + ' 小时前';
  if (age < 604800000) return Math.floor(age / 86400000) + ' 天前';
  return date.toLocaleDateString();
}
function render() {
  const rows = filtered();
  $('count').textContent = `${rows.length} / ${scopeSessions().length} 条`;
  $('nav-count').textContent = sessions.length;
  $('list').replaceChildren();
  for (const s of rows.slice(0, limit)) {
    const row = el('div', undefined, 'row cs-row' + (focused === s.id ? ' focused' : '') + (selected.has(s.id) ? ' selected' : ''));
    const check = el('input');
    check.type = 'checkbox'; check.checked = selected.has(s.id); check.disabled = busy;
    check.setAttribute('aria-label', '选择 ' + s.title);
    check.onchange = () => { check.checked ? selected.add(s.id) : selected.delete(s.id); row.classList.toggle('selected', check.checked); sync(); };
    const button = el('button', undefined, 'session');
    const sub = el('span', undefined, 'cs-session-sub');
    const cwd = s.cwd.replace(/\\/g, '/');
    const folder = cwd.split('/').filter(Boolean).pop() || s.id;
    sub.append(el('span', s.provider, 'cs-provider'), el('span', folder, 'cs-path'));
    button.append(el('span', s.title, 'title'), sub);
    button.title = s.title + '\n' + s.cwd;
    button.onclick = () => preview(s.id);
    const time = el('span', undefined, 'cs-time');
    time.append(el('span', relativeDate(s.last)));
    time.title = new Date(s.last).toLocaleString();
    if (s.conflict || s.active || s.archived) time.append(el('span', s.conflict ? '归属冲突' : s.active ? '最近写入' : '已归档', 'cs-state'));
    row.append(check, button, time); $('list').append(row);
  }
  if (!rows.length) {
    const empty = el('div', undefined, 'empty');
    empty.append(el('h2', sessions.length ? '没有匹配的会话' : '还没有找到会话'), el('p', sessions.length ? '试试其他关键词，或清除筛选条件。' : '请确认 Codex 会话目录，或使用 --home 指定目录。'));
    $('list').append(empty);
  }
  $('more').hidden = limit >= rows.length;
  sync();
}
async function load() {
  try {
    const data = await api('sessions');
    sessions = data.sessions;
    indexProjects();
    if (activeProject !== null && !projects.has(activeProject)) {
      activeProject = null;
      setSessionScope(null);
    }
    const available = new Set(scopeSessions().map(s => s.id));
    selected = new Set([...selected].filter(id => available.has(id)));
    if (focused && !available.has(focused)) resetPreview();
    $('nav-count').textContent = sessions.length;
    $('home').textContent = data.home + '  ·  当前配置 ' + data.current_provider;
    $('home').title = data.home;
    const previous = $('provider').value;
    const previousTarget = $('target').value;
    $('provider').replaceChildren(new Option('全部 provider', ''));
    $('target').replaceChildren();
    for (const p of data.providers) { $('provider').add(new Option(p, p)); $('target').add(new Option(p, p)); }
    $('target').value = data.providers.includes(previousTarget) ? previousTarget : 'custom';
    $('provider').value = previous;
    scanWarnings = data.warnings;
    showTab(currentPage);
  } catch (error) { notice(error.message); }
}
async function preview(id) {
  $('resume-actions').hidden = true;
  focused = id; render();
  const version = ++previewVersion;
  $('preview').textContent = '正在读取预览…';
  try {
    const data = await api('preview?id=' + encodeURIComponent(id));
    if (version !== previewVersion) return;
    const head = el('div', undefined, 'preview-head');
    head.append(el('h2', data.session.title), el('p', data.session.id), el('p', data.session.cwd));
    $('preview').replaceChildren(head);
    if (/^[a-zA-Z0-9][a-zA-Z0-9_-]*$/.test(id)) {
      const copy = $('resume-copy'), open = $('resume-open');
      const independent = $('resume-no-daemon');
      const command = () => 'codex resume ' + (independent.checked ? '--no-daemon ' : '') + id;
      const label = copy.querySelector('span');
      independent.onchange = () => {
        copy.title = command();
        label.textContent = '复制';
      };
      independent.onchange();
      copy.onclick = async () => {
        const text = command();
        try {
          await navigator.clipboard.writeText(text);
          if (version === previewVersion && text === command()) label.textContent = '已复制';
        } catch {
          notice('剪贴板不可用，请手动复制：\n' + text);
        }
      };
      open.disabled = !data.session.cwd;
      open.title = open.disabled ? '未记录工作目录' : '在 PowerShell 7 中恢复会话：' + data.session.cwd;
      open.onclick = async () => {
        open.disabled = true;
        try { await api('resume', independent.checked ? { id, noDaemon: true } : { id }); }
        catch (error) { notice(error.message); }
        finally { if (version === previewVersion) open.disabled = false; }
      };
      $('resume-actions').hidden = false;
    }
    for (const m of data.messages) {
      const message = el('article', undefined, 'message');
      message.append(el('strong', m.role === 'user' ? '你' : 'Codex'), el('pre', m.text));
      $('preview').append(message);
    }
    if (!data.messages.length) $('preview').append(el('p', '此会话没有可显示的用户或助手消息。', 'muted'));
    if (data.truncated) $('preview').append(el('p', '仅显示部分内容，原始会话文件保持完整。', 'muted'));
  } catch (error) { if (version === previewVersion) $('preview').textContent = error.message; }
}
function showTab(page) {
  currentPage = page;
  const isAccounts = page === 'accounts', isProjects = page === 'projects';
  const project = isProjects && activeProject !== null ? projects.get(activeProject) : null;
  const isOverview = isProjects && !project;
  if (project) setSessionScope(project.key);
  else if (page === 'sessions') setSessionScope(null);
  document.body.dataset.page = page;
  $('session-location').hidden = isAccounts || !!project;
  $('project-context').hidden = !project;
  $('projects-workspace').hidden = !isOverview;
  $('session-workspace').hidden = isAccounts || isOverview;
  $('accounts-workspace').hidden = !isAccounts;
  $('conversion-bar').hidden = isAccounts || isOverview;
  document.body.classList.toggle('has-conversion-bar', !isAccounts && !isOverview);
  $('tab-preview').classList.toggle('active', page === 'sessions');
  $('tab-projects').classList.toggle('active', isProjects);
  $('tab-accounts').classList.toggle('active', isAccounts);
  $('page-name').textContent = $('heading').textContent = isAccounts ? '账号' : isProjects ? '项目' : '会话';
  $('page-description').textContent = isAccounts ? '5 小时与周额度 · 多账号切换' : isProjects ? '按工作目录查看会话' : '选择、预览与转换会话';
  $('refresh').title = isAccounts ? '刷新全部账号额度' : isProjects ? '刷新项目与会话' : '刷新会话';
  $('refresh').setAttribute('aria-label', $('refresh').title);
  $('search').placeholder = project ? '搜索此项目会话…' : '搜索会话…';
  $('search').setAttribute('aria-label', project ? '搜索此项目会话' : '搜索会话');
  if (project) {
    $('project-name').textContent = project.name;
    $('project-name').title = project.name;
    $('project-path').textContent = project.path || '未记录工作目录';
    $('project-path').title = project.path;
  }
  for (const button of document.querySelectorAll('.cs-nav button')) {
    if (button.classList.contains('active')) button.setAttribute('aria-current', 'page');
    else button.removeAttribute('aria-current');
  }
  renderScanWarnings();
  if (isOverview) renderProjects();
  else if (!isAccounts) render();
  sync();
}
async function run(path, body) {
  if (busy) return;
  busy = true; render();
  try {
    const job = await api(path, body);
    for (;;) {
      const state = await api('job?id=' + encodeURIComponent(job.id));
      const counts = { success: 0, skipped: 0, failed: 0 };
      for (const result of state.results) counts[result.status] = (counts[result.status] || 0) + 1;
      notice(`${state.done ? '已完成' : '处理中'} ${state.results.length} / ${state.total}\n成功 ${counts.success} · 跳过 ${counts.skipped} · 失败 ${counts.failed}`
        + state.results.filter(r => r.error).map(r => '\n' + r.id + ': ' + r.error).join(''),
        !state.done ? 'progress' : counts.failed || counts.skipped ? 'info' : 'success');
      if (state.done) { for (const result of state.results) if (result.status === 'success') selected.delete(result.id); break; }
      await new Promise(resolve => setTimeout(resolve, 400));
    }
  } catch (error) { notice(error.message); }
  finally { busy = false; await load(); sync(); }
}
$('refresh').onclick = async () => {
  if (!$('accounts-workspace').hidden) { await loadAccounts(false); refreshAllAccounts(); }
  else await load();
};
for (const id of ['search', 'provider', 'archive']) $(id).addEventListener(id === 'search' ? 'input' : 'change', () => { limit = 60; render(); });
for (const button of document.querySelectorAll('[data-recent]')) button.onclick = () => {
  if (busy) return;
  selected = new Set(filtered().slice(0, Number(button.dataset.recent)).map(s => s.id)); render();
};
$('clear').onclick = () => { if (!busy) { selected.clear(); render(); } };
$('more').onclick = () => { limit += 60; render(); };
$('tab-preview').onclick = () => showTab('sessions');
$('tab-projects').onclick = browseProjects;
$('project-back').onclick = browseProjects;
$('project-search').oninput = renderProjects;
$('project-sort').onchange = renderProjects;
$('theme').onclick = () => {
  const dark = document.documentElement.dataset.theme ? document.documentElement.dataset.theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches;
  const theme = dark ? 'light' : 'dark';
  document.documentElement.dataset.theme = theme; localStorage.setItem('theme', theme);
};
$('notice-close').onclick = dismissNotice;
$('convert').onclick = () => {
  const to = $('target').value.trim();
  if (!/^[0-9A-Za-z_.-]{1,64}$/.test(to)) { notice('请选择目标 provider。'); return; }
  $('confirm-text').textContent = `将所选 ${selected.size} 条会话转换为 ${to}。已经属于此 provider 的会话会跳过。`;
  $('confirm').showModal();
};
$('cancel').onclick = () => $('confirm').close();
$('proceed').onclick = () => { $('confirm').close(); run('convert', { ids: [...selected], to: $('target').value.trim() }); };
load();
