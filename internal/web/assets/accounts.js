'use strict';
let accountState = null, accountBusy = false, renamingAccount = '', accountLoadVersion = 0;
const accountRefreshing = new Set(), accountQueue = new Set(), accountDetails = new Set();
const quotaInterval = 10 * 60 * 1000;
let accountWorkers = 0, accountStartupPending = true;
const shortAccountTime = new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false });
const fullAccountTime = new Intl.DateTimeFormat('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });

function accountDate(value) {
  const date = value ? new Date(value) : null;
  return date && Number.isFinite(date.getTime()) && date.getFullYear() >= 1970 ? date : null;
}
function accountTime(value, full = false) {
  const date = accountDate(value);
  return date ? (full ? fullAccountTime : shortAccountTime).format(date) : '未提供';
}
function quotaAge(value) {
  const date = accountDate(value);
  if (!date) return '尚未查询';
  const minutes = Math.max(0, Math.floor((Date.now() - date.getTime()) / 60000));
  if (minutes < 1) return '刚刚更新';
  if (minutes < 60) return minutes + ' 分钟前更新';
  if (minutes < 1440) return Math.floor(minutes / 60) + ' 小时前更新';
  return Math.floor(minutes / 1440) + ' 天前更新';
}
function quotaCountdown(value) {
  const date = accountDate(value);
  if (!date) return '重置时间未提供';
  const minutes = Math.ceil((date.getTime() - Date.now()) / 60000);
  if (minutes <= 0) return '已到重置时间 · 待刷新';
  if (minutes < 60) return minutes + ' 分钟后重置';
  if (minutes < 1440) return Math.floor(minutes / 60) + ' 小时 ' + (minutes % 60) + ' 分钟后重置';
  return Math.floor(minutes / 1440) + ' 天 ' + Math.floor(minutes % 1440 / 60) + ' 小时后重置';
}
function quotaPercent(value) {
  return Number(value.toFixed(1)).toLocaleString('zh-CN', { maximumFractionDigits: 1 }) + '%';
}
function planLabel(account) {
  const plan = account.usage?.plan || account.plan;
  return ({ plus: 'Plus', pro: 'Pro', free: 'Free', team: 'Team', business: 'Business', enterprise: 'Enterprise', go: 'Go' })[plan] || plan || account.kind;
}
function refreshIcon() {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox', '0 0 20 20'); svg.setAttribute('aria-hidden', 'true');
  const path = document.createElementNS(svg.namespaceURI, 'path');
  path.setAttribute('d', 'M16 9a6 6 0 1 0-1.5 5M16 3v6h-6');
  svg.append(path); return svg;
}
function coolingDown(account) {
  const at = accountDate(account.usage?.retry_at);
  return at && at.getTime() > Date.now();
}
function needsQuotaRefresh(account) {
  if (account.kind !== 'ChatGPT' || coolingDown(account)) return false;
  const checked = accountDate(account.usage?.checked_at)?.getTime() || 0;
  return !checked || Date.now() - checked >= quotaInterval;
}
function refreshDueAccounts() {
  if (!$('account-auto-refresh').checked || accountBusy || document.hidden || $('accounts-workspace').hidden) return;
  enqueueAccountRefresh((accountState?.accounts || []).filter(needsQuotaRefresh).map(a => a.id));
}
function accountControls() {
  $('stop-codex').disabled = accountBusy;
  const pending = accountRefreshing.size + accountQueue.size;
  $('account-import').disabled = $('account-files').disabled = accountBusy;
  $('account-save-current').disabled = accountBusy || !accountState?.current;
  $('account-undo').disabled = accountBusy || !accountState?.backups || pending > 0;
  $('account-refresh-all').disabled = accountBusy || pending > 0 || !accountState?.accounts.some(a => a.kind === 'ChatGPT' && !coolingDown(a));
  $('account-refresh-all').textContent = pending ? '刷新中 (' + pending + ')' : '全部刷新';
  const failures = accountState?.accounts.filter(a => a.usage?.status === 'error').length || 0;
  $('account-refresh-state').textContent = pending ? pending + ' 个账号待完成' : failures ? failures + ' 个账号刷新失败' : '额度独立查询';
  for (const button of $('accounts-list').querySelectorAll('button[data-action]')) {
    const account = accountState?.accounts.find(a => a.id === button.dataset.account);
    if (!account) continue;
    const action = button.dataset.action, refreshing = accountRefreshing.has(account.id), queued = accountQueue.has(account.id);
    if (action === 'times') continue;
    button.disabled = accountBusy || ((action === 'switch' || action === 'delete') && (refreshing || queued));
    if (action === 'switch' && account.current) button.disabled = true;
    if (action === 'refresh') {
      button.disabled = accountBusy || refreshing || queued || account.kind !== 'ChatGPT' || !!coolingDown(account);
      button.classList.toggle('is-loading', refreshing);
      button.querySelector('span').textContent = refreshing ? '刷新中' : queued ? '排队中' : coolingDown(account) ? '稍后重试' : '刷新额度';
    }
  }
}
function accountButton(account, action, label, cls) {
  const button = el('button', label, cls);
  button.type = 'button'; button.dataset.account = account.id; button.dataset.action = action;
  return button;
}
function quotaWindow(account, kind, label) {
  const usage = account.usage;
  const window = usage?.windows?.find(w => w.kind === kind);
  const known = typeof window?.used_percent === 'number' && Number.isFinite(window.used_percent);
  const used = known ? Math.min(100, Math.max(0, window.used_percent)) : null;
  const box = el('div', undefined, 'cs-quota-window' + (!known ? ' unknown' : used >= 100 ? ' exhausted' : used >= 80 ? ' warning' : ''));
  box.dataset.window = kind;
  box.append(el('div', label, 'cs-quota-label'));
  const value = el('div', undefined, 'cs-quota-value');
  value.append(el('strong', known ? quotaPercent(100 - used) : '—'), el('span', known ? '剩余' : account.kind === 'API Key' ? '不适用' : '暂无数据'));
  const bar = el(known ? 'progress' : 'div', undefined, 'cs-quota-bar');
  if (known) { bar.max = 100; bar.value = 100 - used; bar.setAttribute('aria-label', label + '剩余 ' + quotaPercent(100 - used)); }
  else bar.setAttribute('aria-hidden', 'true');
  const previous = usage?.status === 'error' && usage.fetched_at;
  const explanation = known ? '已用 ' + quotaPercent(used) + (previous ? ' · 上次数据' : '') : account.kind === 'API Key' ? '按量计费' : usage?.status === 'ready' ? '接口未提供此额度' : '等待额度查询';
  box.append(value, bar, el('span', explanation, 'cs-quota-used'));
  const reset = el('div', undefined, 'cs-quota-reset');
  const countdown = el('span', quotaCountdown(window?.resets_at));
  if (accountDate(window?.resets_at)) {
    countdown.dataset.reset = window.resets_at;
    const at = el('time', accountTime(window.resets_at), 'cs-reset-time');
    at.dateTime = window.resets_at; at.title = accountTime(window.resets_at, true);
    reset.append(countdown, at);
  } else reset.append(el('span', account.kind === 'API Key' ? '无固定重置周期' : '重置时间未提供', 'cs-reset-time'));
  box.append(reset);
  return box;
}
function accountTimeline(account) {
  const timeline = el('dl', undefined, 'cs-account-timeline');
  timeline.id = 'account-times-' + account.id; timeline.hidden = !accountDetails.has(account.id);
  const rows = [
    ['导入时间', accountTime(account.added, true)],
    ['凭据更新', accountTime(account.updated, true)],
    ['令牌续期', accountTime(account.token_refreshed_at, true)],
    ['登录有效期', account.kind === 'API Key' ? '不适用' : accountTime(account.token_expires_at, true) + (accountDate(account.token_expires_at)?.getTime() <= Date.now() ? ' · 已过期' : '')],
    ['订阅到期', account.kind === 'API Key' ? '不适用' : accountTime(account.subscription_until, true)],
    ['额度更新', accountTime(account.usage?.fetched_at, true)],
    ['最近查询', accountTime(account.usage?.checked_at, true)]
  ];
  if (account.usage?.retry_at) rows.push(['下次可重试', accountTime(account.usage.retry_at, true)]);
  for (const w of account.usage?.windows || []) rows.push([w.label + '重置', accountTime(w.resets_at, true)]);
  for (const [label, value] of rows) timeline.append(el('dt', label), el('dd', value));
  for (const w of account.usage?.windows || []) {
    if (w.kind === 'five_hour' || w.kind === 'weekly') continue;
    const text = w.label + '：' + (typeof w.used_percent === 'number' ? '已用 ' + quotaPercent(w.used_percent) : '用量未提供');
    timeline.append(el('div', text, 'cs-extra-window'));
  }
  return timeline;
}
function accountRow(account) {
  const row = el('article', undefined, 'cs-account-row' + (account.current ? ' current' : ''));
  row.dataset.account = account.id;
  row.setAttribute('aria-label', account.name);
  const head = el('div', undefined, 'cs-account-head');
  const avatar = el('span', account.kind === 'ChatGPT' ? 'C' : 'K', 'cs-account-avatar');
  avatar.setAttribute('aria-hidden', 'true');
  const words = el('div', undefined, 'cs-account-words'), title = el('div', undefined, 'cs-account-title');
  const name = el('strong', account.name); name.title = account.name;
  title.append(name, el('span', planLabel(account), 'cs-account-plan'));
  const email = el('p', account.email || account.kind); email.title = email.textContent;
  words.append(title, email); head.append(avatar, words);
  if (account.current) head.append(el('span', '当前使用', 'cs-account-current-badge'));
  const quotas = el('div', undefined, 'cs-quota-grid');
  quotas.append(quotaWindow(account, 'five_hour', '5 小时额度'), quotaWindow(account, 'weekly', '周额度'));
  row.append(head, quotas);
  const usage = account.usage, state = el('div', undefined, 'cs-quota-status');
  let statusText = quotaAge(usage?.fetched_at), statusClass = '';
  if (account.kind === 'API Key') statusText = 'API Key 不提供订阅额度';
  else if (usage?.status === 'error') { statusText = usage.fetched_at ? '刷新失败 · 显示上次数据' : '刷新失败'; statusClass = 'has-error'; }
  else if (usage?.allowed === false) { statusText = '套餐额度已用尽 · ' + statusText; statusClass = 'is-limited'; }
  const status = el('span', statusText, statusClass);
  if (usage?.fetched_at) status.title = '上次成功查询：' + accountTime(usage.fetched_at, true);
  if (usage?.status === 'ready' && usage.allowed !== false) status.dataset.refreshed = usage.fetched_at;
  const refresh = accountButton(account, 'refresh', undefined, 'cs-quota-refresh');
  refresh.setAttribute('aria-label', '刷新额度'); refresh.title = '仅刷新此账号的额度';
  refresh.append(refreshIcon(), el('span', '刷新额度'));
  refresh.onclick = () => enqueueAccountRefresh([account.id]);
  state.append(status, refresh); row.append(state);
  if (usage?.error) row.append(el('p', usage.error, 'cs-quota-error'));
  if (usage?.unlimited_credits || usage?.credits) row.append(el('p', usage.unlimited_credits ? '额外积分：不限量' : '额外积分：' + usage.credits, 'cs-quota-note'));
  const footer = el('div', undefined, 'cs-account-footer'), timeline = accountTimeline(account);
  const times = accountButton(account, 'times', '时间节点');
  times.setAttribute('aria-expanded', String(!timeline.hidden)); times.setAttribute('aria-controls', timeline.id);
  times.onclick = () => {
    timeline.hidden = !timeline.hidden;
    timeline.hidden ? accountDetails.delete(account.id) : accountDetails.add(account.id);
    times.setAttribute('aria-expanded', String(!timeline.hidden));
  };
  const actions = el('div', undefined, 'cs-account-actions');
  const rename = accountButton(account, 'rename', '重命名');
  rename.onclick = () => {
    renamingAccount = account.id; $('account-name').value = account.name;
    $('account-rename-dialog').showModal(); $('account-name').focus(); $('account-name').select();
  };
  const remove = accountButton(account, 'delete', '删除', 'cs-account-delete');
  remove.onclick = () => {
    if (confirm('从账号库删除“' + account.name + '”？\n只删除保存的副本，不修改当前 auth.json 或切换备份。')) accountAction('delete', { id: account.id });
  };
  const activate = accountButton(account, 'switch', account.current ? '正在使用' : '切换到此账号', account.current ? '' : 'primary');
  activate.onclick = () => {
    if (confirm('切换到“' + account.name + '”？\n当前 auth.json 会先保存并备份。请关闭正在运行的 Codex，切换后重新打开。')) accountAction('switch', { id: account.id });
  };
  actions.append(rename, remove, activate); footer.append(times, actions); row.append(footer, timeline);
  return row;
}
function drawAccounts() {
  if (!accountState) return;
  $('account-current').textContent = accountState.current ? accountState.current.name + (accountState.current.id ? '' : ' · 尚未保存到账号库') : '没有可识别的账号';
  $('account-path').textContent = accountState.auth_path; $('account-path').title = accountState.auth_path;
  $('nav-account-count').textContent = accountState.accounts.length;
  $('account-warning').hidden = !accountState.warning; $('account-warning').textContent = accountState.warning || '';
  const query = $('account-search').value.trim().toLowerCase(), kind = $('account-filter').value;
  const accounts = accountState.accounts.filter(a => (!kind || a.kind === kind) && (!query || [a.name, a.email, a.plan, a.usage?.plan, a.kind].filter(Boolean).join(' ').toLowerCase().includes(query)));
  $('accounts-count').textContent = accounts.length === accountState.accounts.length ? accounts.length + ' 个账号' : accounts.length + ' / ' + accountState.accounts.length + ' 个账号';
  const focused = document.activeElement;
  const fragment = document.createDocumentFragment();
  if (!accounts.length) {
    const empty = el('div', undefined, 'empty');
    empty.append(el('h2', accountState.accounts.length ? '没有匹配的账号' : '把账号放在一起'), el('p', accountState.accounts.length ? '试试其他名称、邮箱或账号类型。' : '批量导入 auth.json，或先保存当前账号。\n导入后自动查询各账号的 5 小时与周额度。'));
    fragment.append(empty);
  }
  for (const account of accounts) fragment.append(accountRow(account));
  $('accounts-list').replaceChildren(fragment);
  accountControls();
  if (focused?.dataset.action) {
    const button = [...$('accounts-list').querySelectorAll('button[data-action]')].find(b => b.dataset.account === focused.dataset.account && b.dataset.action === focused.dataset.action);
    button?.focus({ preventScroll: true });
  }
}
async function loadAccounts(show = true) {
  if (show) showTab('accounts');
  const version = ++accountLoadVersion;
  try {
    const next = await api('accounts');
    if (version !== accountLoadVersion) return;
    // A list request can finish after an independently refreshed card.
    for (const account of next.accounts) {
      const kept = accountState?.accounts.find(a => a.id === account.id);
      if (kept?.usage && (accountDate(kept.usage.checked_at)?.getTime() || 0) > (accountDate(account.usage?.checked_at)?.getTime() || 0)) account.usage = kept.usage;
    }
    accountState = next; drawAccounts();
    // Whichever initial list request wins performs the one startup refresh.
    if (accountStartupPending) { accountStartupPending = false; refreshAllAccounts(); }
  } catch (error) { notice(error.message); }
}
async function refreshAccount(id) {
  accountRefreshing.add(id); drawAccounts();
  try {
    const result = await api('accounts/refresh', { id });
    const account = accountState?.accounts.find(a => a.id === id);
    if (account) {
      account.usage = result.usage;
      for (const field of ['token_expires_at', 'token_refreshed_at', 'subscription_until']) account[field] = result[field];
      if ((accountDate(result.updated)?.getTime() || 0) > (accountDate(account.updated)?.getTime() || 0)) account.updated = result.updated;
    }
  } catch (error) {
    const account = accountState?.accounts.find(a => a.id === id);
    if (account) account.usage = { ...account.usage, status: 'error', checked_at: new Date().toISOString(), error: error.message, windows: account.usage?.windows || [] };
  } finally { accountRefreshing.delete(id); drawAccounts(); }
}
function drainAccountRefresh() {
  while (!accountBusy && accountWorkers < 3 && accountQueue.size) {
    const id = accountQueue.values().next().value; accountQueue.delete(id);
    if (!accountState?.accounts.some(a => a.id === id)) continue;
    accountWorkers++;
    refreshAccount(id).finally(() => { accountWorkers--; drainAccountRefresh(); accountControls(); });
  }
  accountControls();
}
function enqueueAccountRefresh(ids) {
  for (const id of ids) {
    const account = accountState?.accounts.find(a => a.id === id);
    if (account?.kind === 'ChatGPT' && !accountRefreshing.has(id) && !coolingDown(account)) accountQueue.add(id);
  }
  drainAccountRefresh();
}
function refreshAllAccounts() {
  enqueueAccountRefresh((accountState?.accounts || []).filter(a => a.kind === 'ChatGPT').map(a => a.id));
}
async function accountAction(action, body = {}) {
  if (accountBusy) return;
  accountBusy = true; accountControls();
  try {
    await api('accounts/' + action, body);
    const messages = { switch: '账号已切换。请重新打开 Codex 以读取新账号。', undo: '已恢复切换前的 auth.json。请重新打开 Codex。', 'save-current': '当前账号已保存。', rename: '账号已重命名。', delete: '已从账号库移除保存的副本。' };
    notice(messages[action], 'success'); await loadAccounts(false);
    if (action === 'save-current' && accountState?.current?.id) enqueueAccountRefresh([accountState.current.id]);
  } catch (error) { notice(error.message); }
  finally { accountBusy = false; drawAccounts(); drainAccountRefresh(); }
}
$('tab-accounts').onclick = () => loadAccounts();
$('account-import').onclick = () => $('account-files').click();
$('stop-codex').onclick = () => $('stop-dialog').showModal();
$('stop-cancel').onclick = () => $('stop-dialog').close();
$('stop-confirm').onclick = async () => {
  $('stop-dialog').close();
  if (accountBusy) return;
  accountBusy = true;
  accountControls();
  $('stop-codex').textContent = '正在结束…';
  try {
    const result = await api('codex/stop', { confirm: true });
    const summary = `已结束 ${result.stopped} 个进程，保留 ${result.protected} 个独立进程。`;
    if (result.failed) notice(summary + `另有 ${result.failed} 个进程无法检查或结束，请查看任务管理器。`);
    else notice(result.stopped || result.protected ? summary : '没有需要结束的 Codex 进程。', 'success');
  } catch (error) { notice(error.message); }
  finally {
    $('stop-codex').textContent = '结束 Codex 进程';
    accountBusy = false;
    accountControls();
    drainAccountRefresh();
  }
};
$('account-save-current').onclick = () => accountAction('save-current');
$('account-refresh-all').onclick = refreshAllAccounts;
$('account-search').oninput = drawAccounts;
$('account-filter').onchange = drawAccounts;
$('account-auto-refresh').checked = localStorage.getItem('account-auto-refresh') === 'on';
$('account-auto-refresh').onchange = () => {
  localStorage.setItem('account-auto-refresh', $('account-auto-refresh').checked ? 'on' : 'off');
  refreshDueAccounts();
};
const zone = new Intl.DateTimeFormat('zh-CN', { timeZoneName: 'shortOffset' }).formatToParts(new Date()).find(p => p.type === 'timeZoneName')?.value || '';
$('account-timezone').textContent = '本地时间 ' + zone;
$('account-undo').onclick = () => {
  if (confirm('恢复上次切换前的 auth.json？\n当前账号也会先备份。请先关闭 Codex，完成后重新打开。')) accountAction('undo');
};
$('account-files').onchange = async () => {
  const files = [...$('account-files').files]; $('account-files').value = '';
  if (!files.length || accountBusy) return;
  if (files.length > 200) { notice('每批最多导入 200 个文件。'); return; }
  if (files.reduce((n, f) => n + f.size, 0) > 30 * 1024 * 1024) { notice('每批文件总大小最多 30 MiB。'); return; }
  accountBusy = true; accountControls();
  try {
    const form = new FormData(); for (const file of files) form.append('files', file, file.name);
    const response = await fetch('/api/accounts/import', { method: 'POST', headers: { Authorization: 'Bearer ' + token }, body: form });
    const data = await response.json(); if (!response.ok) throw Error(data.error || '导入失败');
    const counts = { imported: 0, updated: 0, skipped: 0, failed: 0 };
    for (const result of data.results) counts[result.status]++;
    notice('导入完成：新增 ' + counts.imported + ' · 更新 ' + counts.updated + ' · 重复 ' + counts.skipped + ' · 失败 ' + counts.failed + data.results.filter(r => r.error).map(r => '\n' + r.name + ': ' + r.error).join(''), counts.failed ? 'info' : 'success');
    await loadAccounts(false);
    enqueueAccountRefresh(data.results.filter(r => r.status === 'imported' || r.status === 'updated').map(r => r.id));
  } catch (error) { notice(error.message); }
  finally { accountBusy = false; drawAccounts(); drainAccountRefresh(); }
};
$('account-rename-cancel').onclick = () => $('account-rename-dialog').close();
$('account-rename-save').onclick = () => {
  const name = $('account-name').value.trim(); if (!name) { $('account-name').focus(); return; }
  $('account-rename-dialog').close(); accountAction('rename', { id: renamingAccount, name });
};
$('account-name').onkeydown = event => { if (event.key === 'Enter') { event.preventDefault(); $('account-rename-save').click(); } };
setInterval(() => {
  if ($('accounts-workspace').hidden || document.hidden) return;
  for (const node of $('accounts-list').querySelectorAll('[data-reset]')) node.textContent = quotaCountdown(node.dataset.reset);
  for (const node of $('accounts-list').querySelectorAll('[data-refreshed]')) node.textContent = quotaAge(node.dataset.refreshed);
  accountControls();
  refreshDueAccounts();
}, 30000);
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && !$('accounts-workspace').hidden && $('account-auto-refresh').checked && !accountBusy) loadAccounts(false).then(refreshDueAccounts);
});
loadAccounts(false);
