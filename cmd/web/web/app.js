/* 新安江 Web 发件 — 前端（无构建，原生 ES2020） */
'use strict';

/* ══ 状态 ══════════════════════════════════════════════════════════════ */
const state = {
  user: null,
  meta: null,
  tasks: [],
  currentTaskId: null,
  sse: null,
};

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

/* ══ 工具 ══════════════════════════════════════════════════════════════ */
function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, (c) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  }[c]));
}

function fmtTime(ts) {
  if (!ts) return '—';
  const d = new Date(ts * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

function fmtInt(n) {
  return (n ?? 0).toLocaleString('zh-CN');
}

/* ══ 图标（18px 线性） ═════════════════════════════════════════════════ */
const S = (d, extra = '') => `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">${d}${extra}</svg>`;

const I = {
  overview: S('<rect x="3" y="3" width="7" height="9" rx="1.5"/><rect x="14" y="3" width="7" height="5" rx="1.5"/><rect x="14" y="12" width="7" height="9" rx="1.5"/><rect x="3" y="16" width="7" height="5" rx="1.5"/>'),
  tasks: S('<path d="m22 2-7 20-4-9-9-4Z"/><path d="M22 2 11 13"/>'),
  lists: S('<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>'),
  templates: S('<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M8 13h8"/><path d="M8 17h5"/>'),
  smtp: S('<rect x="2" y="3" width="20" height="7" rx="2"/><rect x="2" y="14" width="20" height="7" rx="2"/><path d="M6 6.5h.01M6 17.5h.01"/>'),
  proxies: S('<path d="M16 3h5v5"/><path d="M4 20 21 3"/><path d="M21 16v5h-5"/><path d="m15 15 6 6"/><path d="M4 4l5 5"/>'),
  helo: S('<circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3a15 15 0 0 1 0 18 15 15 0 0 1 0-18Z"/>'),
  dkim: S('<circle cx="7.5" cy="15.5" r="4.5"/><path d="m10.5 12.5 8.5-8.5"/><path d="m16 7 2.5 2.5"/><path d="m18.5 4.5 2 2"/>'),
  headers: S('<path d="M8 6h13"/><path d="M8 12h13"/><path d="M8 18h13"/><path d="M3 6h.01M3 12h.01M3 18h.01"/>'),
  settings: S('<path d="M4 21v-7M4 10V3M12 21v-9M12 8V3M20 21v-5M20 12V3"/><path d="M1 14h6M9 8h6M17 16h6"/>'),
  probes: S('<path d="M12 2v4"/><circle cx="12" cy="12" r="3"/><path d="M4.9 4.9l2.9 2.9M19.1 4.9l-2.9 2.9M2 12h4M18 12h4M4.9 19.1l2.9-2.9M19.1 19.1l-2.9-2.9"/>'),
  audit: S('<path d="M3 3v16a2 2 0 0 0 2 2h16"/><path d="m7 14 3-4 3 3 3-5 3 2"/>'),
  users: S('<circle cx="12" cy="8" r="4"/><path d="M4 21v-1a6 6 0 0 1 6-6h4a6 6 0 0 1 6 6v1"/>'),
  plus: S('<path d="M12 5v14M5 12h14"/>'),
  upload: S('<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 9 5-5 5 5"/><path d="M12 4v12"/>'),
  trash: S('<path d="M3 6h18"/><path d="M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/>'),
  play: S('<path d="m7 4 12 8-12 8Z"/>'),
  pause: S('<rect x="7" y="4" width="3.5" height="16" rx="1"/><rect x="13.5" y="4" width="3.5" height="16" rx="1"/>'),
  stop: S('<rect x="6" y="6" width="12" height="12" rx="2"/>'),
  download: S('<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/><path d="M12 15V3"/>'),
  refresh: S('<path d="M3 12a9 9 0 0 1 15-6.7L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-15 6.7L3 16"/><path d="M3 21v-5h5"/>'),
  test: S('<path d="M12 22a8 8 0 1 0-8-8"/><path d="M12 22v-6"/><path d="m8 8 8 8"/><circle cx="12" cy="12" r="2"/>'),
  check: S('<path d="m20 6-11 11-5-5"/>'),
  alert: S('<path d="M12 8v5"/><path d="M12 17h.01"/><circle cx="12" cy="12" r="9"/>'),
  info: S('<circle cx="12" cy="12" r="9"/><path d="M12 11v5"/><path d="M12 8h.01"/>'),
  close: S('<path d="M18 6 6 18M6 6l12 12"/>'),
  inbox: S('<path d="M22 12h-6l-2 3h-4l-2-3H2"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11Z"/>'),
  mail: S('<rect x="2" y="4" width="20" height="16" rx="2"/><path d="m22 7-10 6L2 7"/>'),
  key: S('<circle cx="7.5" cy="15.5" r="4.5"/><path d="m10.5 12.5 8.5-8.5"/><path d="m16 7 2.5 2.5"/>'),
};

/* ══ 组件片段 ══════════════════════════════════════════════════════════ */
function pageHead(title, desc, actions = '') {
  return `<div class="page-head">
    <div class="page-head-main">
      <div class="page-title">${esc(title)}</div>
      ${desc ? `<div class="page-desc">${desc}</div>` : ''}
    </div>
    ${actions ? `<div class="page-actions">${actions}</div>` : ''}
  </div>`;
}

function card(title, sub, body, opts = {}) {
  const { foot = '', actions = '', tight = false, bodyClass = '' } = opts;
  const head = title || sub || actions
    ? `<div class="card-head">
         <div style="flex:1;min-width:0">
           ${title ? `<div class="card-title">${title}</div>` : ''}
           ${sub ? `<div class="card-sub">${sub}</div>` : ''}
         </div>
         ${actions ? `<div class="row">${actions}</div>` : ''}
       </div>` : '';
  return `<section class="card">${head}
    <div class="card-body${tight ? ' tight' : ''} ${bodyClass}">${body}</div>
    ${foot ? `<div class="card-foot">${foot}</div>` : ''}
  </section>`;
}

function empty(icon, title, desc, action = '') {
  return `<div class="empty">
    <div class="empty-icon">${I[icon] || I.inbox}</div>
    <div class="empty-title">${esc(title)}</div>
    ${desc ? `<div class="empty-desc">${desc}</div>` : ''}
    ${action}
  </div>`;
}

function pill(text, kind = '') {
  return `<span class="pill ${kind}">${esc(text)}</span>`;
}

function metric(label, value, opts = {}) {
  const { id = '', sub = '', accent = '', small = false } = opts;
  return `<div class="metric${accent ? ' metric-accent-' + accent : ''}">
    <div class="metric-label">${esc(label)}</div>
    <div class="metric-value${small ? ' sm' : ''}"${id ? ` id="${id}"` : ''}>${value}</div>
    ${sub ? `<div class="metric-sub">${sub}</div>` : ''}
  </div>`;
}

function table(headers, rows, opts = {}) {
  const { compact = false, emptyText = '暂无数据', colspan = headers.length } = opts;
  const body = rows.length
    ? rows.join('')
    : `<tr><td colspan="${colspan}"><div class="empty" style="padding:28px 16px">
         <div class="empty-desc">${esc(emptyText)}</div></div></td></tr>`;
  return `<div class="table-wrap"><table class="table${compact ? ' table-compact' : ''}">
    <thead><tr>${headers.map((h) => `<th>${h}</th>`).join('')}</tr></thead>
    <tbody>${body}</tbody>
  </table></div>`;
}

function statePill(s) {
  const map = {
    '运行中': 'pill-ok', '已完成': 'pill-info', '已暂停': 'pill-warn',
    '已停止': 'pill-muted', '失败': 'pill-err', '空闲': 'pill-muted',
    '成功': 'pill-ok', '不存在': 'pill-warn',
  };
  return `<span class="pill ${map[s] || ''}">${esc(s)}</span>`;
}

function toast(msg, kind) {
  const t = $('#toast');
  const k = kind === true ? 'bad' : (kind === 'ok' ? 'ok' : (kind === 'bad' ? 'bad' : ''));
  const icon = k === 'bad' ? I.alert : k === 'ok' ? I.check : I.info;
  t.className = 'toast ' + k;
  t.innerHTML = `${icon}<div>${esc(msg)}</div>`;
  t.hidden = false;
  clearTimeout(t._timer);
  t._timer = setTimeout(() => { t.hidden = true; }, 4200);
}

async function api(path, opts = {}) {
  const { method = 'GET', body, form } = opts;
  const init = { method, credentials: 'same-origin', headers: {} };
  if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  if (form) init.body = form;
  const res = await fetch('/api' + path, init);
  const ct = res.headers.get('Content-Type') || '';
  if (ct.includes('application/json')) {
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || `请求失败（${res.status}）`);
    return data;
  }
  if (!res.ok) throw new Error(`请求失败（${res.status}）`);
  return res;
}

function download(path, fallbackName) {
  const a = document.createElement('a');
  a.href = '/api' + path;
  a.download = fallbackName || '';
  document.body.appendChild(a);
  a.click();
  a.remove();
}

/* ══ 路由定义 ══════════════════════════════════════════════════════════ */
const ROUTES = [
  { key: 'overview',  label: '概览',      group: '发送', icon: 'overview',  desc: '任务进度与投递明细', view: viewOverview },
  { key: 'tasks',     label: '发送任务',  group: '发送', icon: 'tasks',     desc: '创建任务、控制与导出', view: viewTasks },
  { key: 'lists',     label: '收件人',    group: '发送', icon: 'lists',     desc: '名单管理与导入去重', view: viewLists },
  { key: 'templates', label: '模板管理',  group: '配置', icon: 'templates', desc: '主题、正文与附件', view: viewTemplates },
  { key: 'smtp',      label: 'SMTP 邮局', group: '配置', icon: 'smtp',      desc: '账户池与连接自检', view: viewSMTP },
  { key: 'proxies',   label: '代理池',    group: '配置', icon: 'proxies',   desc: 'SOCKS5 出口轮换', view: viewProxies },
  { key: 'helo',      label: 'HELO 域名', group: '配置', icon: 'helo',      desc: '四模式域名来源', view: viewHELO },
  { key: 'headers',   label: '邮件头',    group: '配置', icon: 'headers',   desc: '自定义头与禁用位图', view: viewHeaders },
  { key: 'settings',  label: '设置',      group: '系统', icon: 'settings',  desc: '与原桌面工具一致的运行参数', view: viewSettings },
  { key: 'probes',    label: '探测',      group: '系统', icon: 'probes',    desc: 'MX / STARTTLS / 量子 TLS', view: viewProbes },
  { key: 'audit',     label: '审计',      group: '系统', icon: 'audit',     desc: '操作留痕', view: viewAudit },
  { key: 'users',     label: '用户',      group: '系统', icon: 'users',     desc: '账号与权限', view: viewUsers, adminOnly: true },
];

/* ══ 登录 / 主题 ═══════════════════════════════════════════════════════ */
$('#login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const fd = new FormData(e.target);
  const btn = e.target.querySelector('button[type=submit]');
  btn.disabled = true;
  btn.textContent = '登录中…';
  try {
    const r = await api('/login', { method: 'POST', body: { email: fd.get('email'), password: fd.get('password') } });
    state.user = r.user;
    await boot();
  } catch (err) {
    $('#login-err').textContent = err.message;
  } finally {
    btn.disabled = false;
    btn.textContent = '登录控制台';
  }
});

$('#logout').addEventListener('click', async () => {
  try { await api('/logout', { method: 'POST' }); } catch (_) {}
  location.reload();
});

function applyTheme(theme) {
  document.documentElement.setAttribute('data-theme', theme);
  try { localStorage.setItem('xj-theme', theme); } catch (_) {}
}

$('#theme-toggle').addEventListener('click', () => {
  const cur = document.documentElement.getAttribute('data-theme') === 'light' ? 'dark' : 'light';
  applyTheme(cur);
});

/* ══ 启动 ══════════════════════════════════════════════════════════════ */
async function boot() {
  try { applyTheme(localStorage.getItem('xj-theme') || 'dark'); } catch (_) { applyTheme('dark'); }

  if (!state.user) {
    try {
      const me = await api('/me');
      state.user = me.user;
    } catch (_) {
      $('#login').hidden = false;
      $('#shell').hidden = true;
      return;
    }
  }
  $('#login').hidden = true;
  $('#shell').hidden = false;

  const name = state.user.display_name || state.user.email.split('@')[0];
  $('#who').textContent = name;
  $('#who-role').textContent = state.user.email;
  $('#avatar').textContent = (name || 'U').slice(0, 1).toUpperCase();

  state.meta = await api('/meta');
  renderNav();
  window.addEventListener('hashchange', route);
  await route();
}

function renderNav() {
  const groups = [];
  const seen = new Map();
  for (const r of ROUTES) {
    if (r.adminOnly && state.user.role !== 'admin') continue;
    if (!seen.has(r.group)) { seen.set(r.group, []); groups.push(r.group); }
    seen.get(r.group).push(r);
  }
  $('#nav').innerHTML = groups.map((g) => `
    <div class="nav-group-label">${esc(g)}</div>
    ${seen.get(g).map((r) => `<a class="nav-item" href="#${r.key}" data-route="${r.key}">
      ${I[r.icon] || ''}<span>${esc(r.label)}</span>
    </a>`).join('')}
  `).join('');
}

async function route() {
  closeSSE();
  const key = (location.hash || '#overview').slice(1);
  const found = ROUTES.find((r) => r.key === key && (!r.adminOnly || state.user.role === 'admin')) || ROUTES[0];
  $$('#nav .nav-item').forEach((a) => a.classList.toggle('active', a.dataset.route === found.key));
  $('#page-title').textContent = found.label;
  $('#page-crumb').textContent = found.desc || '';
  $('#view').innerHTML = '<div class="loading-block"><div class="skeleton" style="height:18px;width:180px"></div><div class="skeleton" style="height:120px"></div><div class="skeleton" style="height:200px"></div></div>';
  try {
    await found.view();
  } catch (err) {
    $('#view').innerHTML = pageHead(found.label, found.desc) + card('加载失败', '', `<div class="note note-err">${I.alert}<div>${esc(err.message)}</div></div>`);
  }
}

function closeSSE() {
  if (state.sse) { state.sse.close(); state.sse = null; }
  stopMonitor();
}

function stopMonitor() {
  if (state.monTimer) { clearInterval(state.monTimer); state.monTimer = null; }
}

// 启动进程指标轮询（对齐原版 性能监控：CPU% / 内存 MB）
function startMonitor() {
  stopMonitor();
  const tick = async () => {
    try {
      const m = await api('/monitor');
      setText('m-cpu', (m.cpu_percent ?? 0).toFixed(1) + '%');
      setText('m-mem', (m.mem_mb ?? 0).toFixed(0) + ' MB');
    } catch (_) { /* 忽略瞬时失败 */ }
  };
  tick();
  state.monTimer = setInterval(tick, 2000);
}

/* ══ 概览 ══════════════════════════════════════════════════════════════ */
async function viewOverview() {
  const { tasks } = await api('/tasks');
  state.tasks = tasks || [];
  if (!state.tasks.length) {
    $('#view').innerHTML = pageHead('概览', '任务进度与投递明细')
      + card('', '', empty('tasks', '还没有发送任务',
        '先在「收件人」导入名单，再到「发送任务」创建任务，然后回到这里点开始。',
        `<a class="btn btn-primary" href="#tasks">${I.plus}<span>去创建任务</span></a>`));
    return;
  }
  const id = state.currentTaskId && state.tasks.some((t) => t.id === state.currentTaskId)
    ? state.currentTaskId : state.tasks[0].id;
  state.currentTaskId = id;
  const sum = await api(`/tasks/${id}`);
  renderOverview(sum);
  openSSE(id);
}

function renderOverview(sum) {
  const c = sum.counters || {};
  const total = c.total || 0;
  const done = (c.ok || 0) + (c.fail || 0) + (c.no_such || 0);
  const pct = total ? Math.round((done * 100) / total) : 0;
  const t = sum.task;

  const picker = `<select class="select" id="task-pick" style="min-width:230px;max-width:320px">
    ${state.tasks.map((x) => `<option value="${x.id}" ${x.id === t.id ? 'selected' : ''}>#${x.id} · ${esc(x.name)}</option>`).join('')}
  </select>`;

  const controls = `<button class="btn btn-primary btn-sm" id="btn-start">${I.play}<span>开始</span></button>
    <button class="btn btn-ghost btn-sm" id="btn-pause">${I.pause}<span>暂停</span></button>
    <button class="btn btn-ghost btn-sm" id="btn-resume">${I.play}<span>继续</span></button>
    <button class="btn btn-danger btn-sm" id="btn-stop">${I.stop}<span>停止</span></button>`;

  const logs = (sum.recent || []).map(logRow).join('');

  $('#view').innerHTML = pageHead('概览', '实时进度、速率与投递明细', picker) + `
    <div class="stack">
      ${card('运行状态', `模式 ${esc(t.mode)} · 共 ${total} 封`, `
        <div class="row" style="margin-bottom:14px">
          <span id="state-pill">${statePill(t.state)}</span>
          <span class="faint">模式</span><span>${esc(t.mode)}</span>
          <span class="faint">总计</span><span class="num">${total}</span>
          <span class="faint">创建</span><span>${fmtTime(t.created_at)}</span>
          ${t.last_error ? `<span class="pill pill-err" style="margin-left:auto" title="${esc(t.last_error)}">${esc(t.last_error.slice(0, 60))}</span>` : ''}
        </div>
        <div class="progress"><i style="width:${pct}%"></i></div>
        <div class="progress-meta">
          <span id="progress-hint">总进度 ${pct}%（已处理 ${done}/${total}）</span>
          <span id="run-hint">${t.state === '运行中' ? '运行中' : ''}</span>
        </div>
      `, { actions: controls })}
      ${card('实时指标', '通过 SSE 推送，任务运行时逐封刷新', `
        <div class="metrics">
          ${metric('成功', fmtInt(c.ok), { id: 'm-ok', accent: 'ok' })}
          ${metric('失败', fmtInt(c.fail), { id: 'm-fail', accent: 'err' })}
          ${metric('不存在', fmtInt(c.no_such), { id: 'm-no_such', accent: 'warn' })}
          ${metric('待发', fmtInt(c.pending), { id: 'm-pending' })}
          ${metric('发送中', fmtInt(c.sending), { id: 'm-sending' })}
          ${metric('累计尝试', fmtInt(c.attempts), { id: 'm-attempts' })}
          ${metric('回测成功', fmtInt(c.backtest_ok), { id: 'm-backtest_ok' })}
          ${metric('速率 / 分', '—', { id: 'm-rate-min', small: true })}
          ${metric('速率 / 秒', '—', { id: 'm-rate-sec', small: true })}
          ${metric('活跃线程', '—', { id: 'm-threads', small: true })}
          ${metric('阶段耗时', '—', { id: 'm-stage', small: true })}
          ${metric('运行时长', '—', { id: 'm-run-sec', small: true })}
          ${metric('CPU', '—', { id: 'm-cpu', small: true })}
          ${metric('内存', '—', { id: 'm-mem', small: true })}
        </div>
      `)}
      ${card('最近投递明细', `${(sum.recent || []).length} 条`, logs
        ? table(['收件人', '状态', '码', '阶段', 'MX', 'TLS', '耗时', '错误'],
          (sum.recent || []).map(logRow), { compact: true })
        : empty('inbox', '还没有投递记录', '任务开始后，这里会逐封显示对端返回码与耗时。'),
        { actions: `<button class="btn btn-ghost btn-sm" id="btn-logs">${I.headers}<span>查看全部</span></button>` })}
    </div>`;

  $('#task-pick').addEventListener('change', async (e) => {
    state.currentTaskId = Number(e.target.value);
    closeSSE();
    renderOverview(await api(`/tasks/${state.currentTaskId}`));
    openSSE(state.currentTaskId);
  });
  const bind = (id, fn) => { const el = document.getElementById(id); if (el) el.addEventListener('click', fn); };
  bind('btn-start', () => taskAction(t.id, 'start'));
  bind('btn-pause', () => taskAction(t.id, 'pause'));
  bind('btn-resume', () => taskAction(t.id, 'resume'));
  bind('btn-stop', () => taskAction(t.id, 'stop'));
  bind('btn-logs', async () => {
    const { logs: all } = await api(`/tasks/${t.id}/logs?limit=300`);
    $('#view').insertAdjacentHTML('beforeend', card('全部明细', `${(all || []).length} 条`,
      (all || []).length ? table(['收件人', '状态', '码', '阶段', 'MX', 'TLS', '耗时', '错误'],
        (all || []).map(logRow), { compact: true })
        : empty('inbox', '暂无记录', '')));
  });
}

function logRow(l) {
  const kind = l.ok ? 'pill-ok' : (l.code === 550 ? 'pill-warn' : 'pill-err');
  const label = l.ok ? '成功' : (l.code === 550 ? '不存在' : '失败');
  return `<tr>
    <td>${esc(l.recipient)}</td>
    <td><span class="pill ${kind}">${label}</span></td>
    <td class="num">${l.code || '—'}</td>
    <td class="muted-cell">${esc(l.stage)}</td>
    <td class="mono">${esc(l.mx_host || '—')}</td>
    <td class="muted-cell">${esc(l.tls_profile || '—')}</td>
    <td class="num muted-cell">${l.elapsed_ms}ms</td>
    <td class="wrap muted-cell err-col">${esc(l.error || '')}</td>
  </tr>`;
}

function openSSE(taskId) {
  closeSSE();
  const es = new EventSource(`/api/tasks/${taskId}/events`);
  state.sse = es;
  es.addEventListener('progress', (ev) => { try { applyEvent(JSON.parse(ev.data)); } catch (_) {} });
  es.addEventListener('snapshot', (ev) => {
    try { applyCounters(JSON.parse(ev.data).counters || {}); } catch (_) {}
  });
}

function applyEvent(e) {
  applyCounters(e.counters || {});
  setText('m-rate-min', e.rate_per_minute ?? '—');
  setText('m-rate-sec', e.rate_per_second ?? '—');
  setText('m-threads', e.active_threads ?? '—');
  setText('m-run-sec', (e.run_seconds || 0) + 's');
  if (e.last_ms) setText('m-stage', e.last_ms + 'ms');
  if (e.state) {
    const p = document.getElementById('state-pill');
    if (p) p.outerHTML = `<span id="state-pill">${statePill(e.state)}</span>`;
    setText('run-hint', e.message || (e.state === '运行中' ? '运行中' : e.state));
  }
}

function applyCounters(c) {
  const total = c.total || 0;
  const done = (c.ok || 0) + (c.fail || 0) + (c.no_such || 0);
  const pct = total ? Math.round((done * 100) / total) : 0;
  const bar = $('#view .progress > i');
  if (bar) bar.style.width = pct + '%';
  const hint = document.getElementById('progress-hint');
  if (hint && total > 0) hint.textContent = `总进度 ${pct}%（已处理 ${done}/${total}）`;
  setText('m-ok', fmtInt(c.ok));
  setText('m-fail', fmtInt(c.fail));
  setText('m-no_such', fmtInt(c.no_such));
  setText('m-pending', fmtInt(c.pending));
  setText('m-sending', fmtInt(c.sending));
  setText('m-attempts', fmtInt(c.attempts));
  setText('m-backtest_ok', fmtInt(c.backtest_ok));
}

function setText(id, v) {
  const el = document.getElementById(id);
  if (el) el.textContent = v;
}

async function taskAction(id, action) {
  const label = { start: '开始', pause: '暂停', resume: '继续', stop: '停止' }[action];
  try {
    await api(`/tasks/${id}/${action}`, { method: 'POST' });
    toast(`已${label}`, 'ok');
    setTimeout(() => route(), 350);
  } catch (err) {
    toast(err.message, 'bad');
  }
}

/* ══ 发送任务 ══════════════════════════════════════════════════════════ */
async function viewTasks() {
  const [{ tasks }, { templates }, { lists }] = await Promise.all([
    api('/tasks'), api('/templates'), api('/lists'),
  ]);
  state.tasks = tasks || [];
  const tpls = templates || [];
  const ls = lists || [];

  const createBody = `
    <div class="form-grid">
      <label class="field"><span class="field-label">任务名</span>
        <input class="input" id="t-name" placeholder="留空自动命名"></label>
      <label class="field"><span class="field-label">邮件模板</span>
        <select class="select" id="t-tpl">${tpls.map((x) => `<option value="${x.id}">${esc(x.name)}</option>`).join('')}</select></label>
      <label class="field"><span class="field-label">收件人列表</span>
        <select class="select" id="t-list">${ls.map((x) => `<option value="${x.id}">${esc(x.name)}（${x.count} 人）</option>`).join('')}</select></label>
    </div>
    <div class="row" style="margin-top:14px">
      <button class="btn btn-primary" id="t-create">${I.plus}<span>创建任务</span></button>
      <span class="hint">创建前需已导入收件人、启用邮局（邮局模式）、填写并发</span>
    </div>`;

  const rows = state.tasks.map((t) => `<tr>
    <td class="num">#${t.id}</td>
    <td>${esc(t.name)}</td>
    <td class="muted-cell">${esc(t.mode)}</td>
    <td>${statePill(t.state)}</td>
    <td class="num">${t.total}</td>
    <td class="muted-cell">${fmtTime(t.created_at)}</td>
    <td class="actions">
      <button class="btn btn-ghost btn-sm" data-act="start" data-id="${t.id}">开始</button>
      <button class="btn btn-ghost btn-sm" data-act="pause" data-id="${t.id}">暂停</button>
      <button class="btn btn-ghost btn-sm" data-act="stop" data-id="${t.id}">停止</button>
      <details class="menu"><summary class="btn btn-ghost btn-sm">导出</summary>
        <div class="menu-items">
          <button data-export="ok" data-export-id="${t.id}">发送成功.txt</button>
          <button data-export="fail" data-export-id="${t.id}">发送失败.txt</button>
          <button data-export="nosuch" data-export-id="${t.id}">550不存在.txt</button>
          <button data-export="pending" data-export-id="${t.id}">未发送.txt</button>
          <button data-export="errors" data-export-id="${t.id}">错误日志.txt</button>
        </div>
      </details>
    </td>
  </tr>`);

  $('#view').innerHTML = pageHead('发送任务', '创建任务、控制运行、导出四类结果',
    `<a class="btn btn-ghost btn-sm" href="#lists">${I.lists}<span>管理收件人</span></a>`) + `
    <div class="stack">
      ${card('新建任务', '任务会快照当前设置；之后改设置不影响已建任务', createBody)}
      ${card('任务列表', `${state.tasks.length} 个`,
        table(['#', '名称', '模式', '状态', '总数', '创建时间', '操作'], rows,
          { tight: true, emptyText: '还没有任务' }))}
    </div>`;

  $('#t-create').addEventListener('click', async () => {
    const templateId = Number($('#t-tpl').value);
    const listId = Number($('#t-list').value);
    if (!templateId) return toast('请先在「模板管理」创建模板并选择', 'bad');
    if (!listId) return toast('请先在「收件人」创建列表并导入收件人', 'bad');
    try {
      const r = await api('/tasks', { method: 'POST', body: { name: $('#t-name').value.trim(), template_id: templateId, list_id: listId } });
      toast(`任务 #${r.task.id} 已创建，共 ${r.task.total} 封`, 'ok');
      state.currentTaskId = r.task.id;
      await route();
    } catch (err) { toast(err.message, 'bad'); }
  });

  $$('[data-act]').forEach((b) => b.addEventListener('click', () => taskAction(Number(b.dataset.id), b.dataset.act)));
  $$('[data-export]').forEach((b) => b.addEventListener('click', () => {
    const names = { ok: '发送成功.txt', fail: '发送失败.txt', nosuch: '550不存在.txt', pending: '未发送.txt', errors: '错误日志.txt' };
    download(`/tasks/${b.dataset.exportId}/export/${b.dataset.export}`, names[b.dataset.export]);
    const d = b.closest('details');
    if (d) d.open = false;
  }));
}

/* ══ 收件人 ════════════════════════════════════════════════════════════ */
async function viewLists() {
  const { lists } = await api('/lists');
  const ls = lists || [];
  const rows = ls.map((l) => `<tr>
    <td class="num">#${l.id}</td>
    <td>${esc(l.name)}</td>
    <td class="num">${l.count}</td>
    <td class="muted-cell">${esc(l.source)}</td>
    <td class="muted-cell">${fmtTime(l.created_at)}</td>
    <td class="actions">
      <button class="btn btn-primary btn-sm" data-import="${l.id}" data-name="${esc(l.name)}">${I.upload}<span>粘贴导入</span></button>
      <label class="btn btn-ghost btn-sm" style="cursor:pointer">${I.upload}<span>上传文件</span>
        <input type="file" data-upload="${l.id}" accept=".txt,.csv,text/plain" style="display:none"></label>
      <button class="btn btn-ghost btn-sm" data-view="${l.id}">查看</button>
      <button class="btn btn-ghost btn-sm" data-reset="${l.id}">复位</button>
      <button class="btn btn-danger btn-sm" data-del="${l.id}">删除</button>
    </td></tr>`);

  $('#view').innerHTML = pageHead('收件人', '每行一个地址，支持「邮箱,姓名」或「姓名 <邮箱>」，自动去重',
    `<div class="row"><input class="input" id="l-name" placeholder="新列表名称" style="width:180px">
     <button class="btn btn-primary btn-sm" id="l-add">${I.plus}<span>新建列表</span></button></div>`) + `
    <div class="stack">
      ${card('名单', `${ls.length} 个`,
        ls.length ? table(['#', '名称', '人数', '来源', '创建时间', '操作'], rows, { tight: true })
          : empty('lists', '还没有收件人列表', '先新建一个列表，再导入邮箱地址。',
            `<button class="btn btn-ghost btn-sm" id="l-add2">${I.plus}<span>新建列表</span></button>`), { tight: true })}
      <div id="list-detail"></div>
    </div>`;

  const add = async () => {
    const name = $('#l-name').value.trim();
    if (!name) return toast('请输入列表名称', 'bad');
    try { await api('/lists', { method: 'POST', body: { name } }); toast('列表已创建', 'ok'); route(); }
    catch (err) { toast(err.message, 'bad'); }
  };
  $('#l-add').addEventListener('click', add);
  const add2 = document.getElementById('l-add2');
  if (add2) add2.addEventListener('click', add);

  $$('[data-import]').forEach((b) => b.addEventListener('click', async () => {
    const text = prompt(`向「${b.dataset.name}」导入收件人（每行一个，支持 邮箱,姓名）：`);
    if (!text) return;
    try {
      const r = await api(`/lists/${b.dataset.import}/recipients`, { method: 'POST', body: { text } });
      toast(r.message, 'ok');
      route();
    } catch (err) { toast(err.message, 'bad'); }
  }));

  $$('[data-upload]').forEach((inp) => inp.addEventListener('change', async () => {
    const f = inp.files && inp.files[0];
    if (!f) return;
    const fd = new FormData();
    fd.append('file', f);
    try {
      const r = await api(`/lists/${inp.dataset.upload}/recipients/upload`, { method: 'POST', form: fd });
      toast(r.message, 'ok');
      route();
    } catch (err) { toast(err.message, 'bad'); }
  }));

  $$('[data-view]').forEach((b) => b.addEventListener('click', async () => {
    const { recipients, total } = await api(`/lists/${b.dataset.view}/recipients?limit=200`);
    const rs = recipients || [];
    $('#list-detail').innerHTML = card(`收件人明细`, `共 ${total} 人，显示前 ${rs.length} 条`,
      rs.length ? table(['#', '邮箱', '姓名', '有效', '状态'], rs.map((r) => `<tr>
        <td class="num">${r.id}</td><td>${esc(r.email)}</td><td class="muted-cell">${esc(r.name || '—')}</td>
        <td>${r.valid ? pill('有效', 'pill-ok') : pill('无效', 'pill-err')}</td>
        <td>${statePill(r.status)}</td></tr>`), { compact: true })
        : empty('inbox', '列表为空', ''));
  }));

  $$('[data-reset]').forEach((b) => b.addEventListener('click', async () => {
    await api(`/lists/${b.dataset.reset}/reset`, { method: 'POST' });
    toast('状态已复位为待发', 'ok');
  }));

  $$('[data-del]').forEach((b) => b.addEventListener('click', async () => {
    if (!confirm('删除该列表及其全部收件人？')) return;
    await api(`/lists/${b.dataset.del}`, { method: 'DELETE' });
    toast('已删除', 'ok');
    route();
  }));
}

/* ══ 模板 ══════════════════════════════════════════════════════════════ */
async function viewTemplates() {
  const { templates } = await api('/templates');
  const ts = templates || [];
  const rows = ts.map((t) => `<tr>
    <td class="num">#${t.id}</td>
    <td>${esc(t.name)}</td>
    <td class="muted-cell wrap">${esc(t.subject)}</td>
    <td class="muted-cell">${esc(t.charset)} / ${esc(t.transfer_encoding)}</td>
    <td class="num">${(t.attachments || []).length}</td>
    <td class="actions">
      <button class="btn btn-ghost btn-sm" data-edit="${t.id}">编辑</button>
      <button class="btn btn-danger btn-sm" data-del="${t.id}">删除</button>
    </td></tr>`);

  $('#view').innerHTML = pageHead('模板管理', '主题与正文支持 38 个变量，三套语法：{var} · ${var} · $var',
    `<button class="btn btn-primary btn-sm" id="tp-new">${I.plus}<span>新建模板</span></button>`) + `
    <div class="stack">
      ${card('模板', `${ts.length} 个`,
        ts.length ? table(['#', '名称', '主题', '编码', '附件', '操作'], rows, { tight: true })
          : empty('templates', '还没有模板', '新建一个模板，写上主题和正文，再用变量做批量差异化。'), { tight: true })}
      <div id="tpl-editor"></div>
    </div>`;

  $('#tp-new').addEventListener('click', () => renderTemplateEditor(null));
  $$('[data-edit]').forEach((b) => b.addEventListener('click', async () => {
    const { template } = await api(`/templates/${b.dataset.edit}`);
    renderTemplateEditor(template);
  }));
  $$('[data-del]').forEach((b) => b.addEventListener('click', async () => {
    if (!confirm('删除该模板？')) return;
    await api(`/templates/${b.dataset.del}`, { method: 'DELETE' });
    toast('已删除', 'ok');
    route();
  }));
}

function renderTemplateEditor(t) {
  const isNew = !t;
  t = t || { name: '', subject: '', text_body: '', html_body: '', charset: 'UTF-8', transfer_encoding: 'base64', attachments: [] };
  const vars = (state.meta.vars_help || []);
  const byFamily = new Map();
  for (const v of vars) {
    if (!byFamily.has(v.label)) byFamily.set(v.label, []);
    byFamily.get(v.label).push(v);
  }
  const varGroups = [...byFamily.entries()].map(([fam, list]) => `
    <div style="margin-bottom:9px">
      <div class="hint" style="margin-bottom:4px">${esc(fam)}</div>
      <div class="tag-list">${list.map((v) => `<button type="button" class="tag" data-var="${esc(v.key)}">{${esc(v.key)}}</button>`).join('')}</div>
    </div>`).join('');
  const atts = t.attachments || [];

  const body = `
    <div class="form-grid">
      <label class="field"><span class="field-label">名称</span><input class="input" id="tp-name" value="${esc(t.name)}" placeholder="留空自动命名，如：春季促销"></label>
      <label class="field"><span class="field-label">主题</span><input class="input" id="tp-subject" value="${esc(t.subject)}" placeholder="可先用变量占位，如：{subject_b64} 或 您好 {to_name}"></label>
      <label class="field"><span class="field-label">字符集</span>
        <select class="select" id="tp-charset">
          ${(state.meta.charsets || []).map((c) => `<option value="${esc(c.value)}" ${c.value.toUpperCase() === String(t.charset || 'UTF-8').toUpperCase() ? 'selected' : ''}>${esc(c.label)}</option>`).join('')}
        </select></label>
      <label class="field"><span class="field-label">传输编码</span>
        <select class="select" id="tp-enc">${(state.meta.transfer_encodings || ['base64', 'quoted-printable', '8bit']).map((e) => `<option ${e === t.transfer_encoding ? 'selected' : ''}>${e}</option>`).join('')}</select></label>
      <label class="check"><input type="checkbox" id="tp-htmlbody" ${t.html_as_body ? 'checked' : ''}> 正文按 HTML 发送</label>
    </div>
    <label class="field" style="margin-top:14px"><span class="field-label">正文（纯文本）</span>
      <textarea class="textarea" id="tp-text" rows="5">${esc(t.text_body)}</textarea></label>
    <label class="field" style="margin-top:14px"><span class="field-label">HTML 正文</span>
      <textarea class="textarea" id="tp-html" rows="7">${esc(t.html_body)}</textarea></label>
    <div class="field" style="margin-top:12px">
      <span class="field-label">可用变量（${vars.length} 个，点击插入到光标处）</span>
      <div class="card-body" style="padding:10px 12px;background:var(--panel-2);border-radius:10px;border:1px solid var(--line)">${varGroups}</div>
    </div>
    <div class="row" style="margin-top:16px">
      <button class="btn btn-primary" id="tp-save">${I.check}<span>保存模板</span></button>
      ${isNew ? '' : `<input class="input" id="tp-file" type="file" style="max-width:240px">
        <button class="btn btn-ghost" id="tp-upload">${I.upload}<span>上传附件</span></button>
        <button class="btn btn-danger" id="tp-clear">${I.trash}<span>清空正文与附件</span></button>`}
    </div>
    ${isNew ? '' : atts.length ? table(['附件', '大小', '操作'], atts.map((a) => `<tr>
        <td>${esc(a.file_name)}</td><td class="num muted-cell">${(a.size_bytes / 1024).toFixed(1)} KB</td>
        <td class="actions"><button class="btn btn-danger btn-sm" data-att-del="${a.id}">删除</button></td></tr>`), { compact: true })
      : '<p class="hint" style="margin-top:12px">（未添加附件，可选）</p>'}`;

  const el = $('#tpl-editor');
  el.innerHTML = card(isNew ? '新建模板' : `编辑模板 #${t.id}`, '', body);
  el.scrollIntoView({ behavior: 'smooth', block: 'start' });

  $('#tp-save').addEventListener('click', async () => {
    const rawName = $('#tp-name').value.trim();
    const payload = {
      // 名称留空时自动命名，避免列表里出现空白行
      name: rawName || `未命名模板 ${new Date().toLocaleTimeString('zh-CN', { hour12: false })}`,
      subject: $('#tp-subject').value,
      text_body: $('#tp-text').value, html_body: $('#tp-html').value,
      charset: $('#tp-charset').value || 'UTF-8',
      transfer_encoding: $('#tp-enc').value,
      html_as_body: $('#tp-htmlbody').checked,
      headers: [],
    };
    try {
      await api(isNew ? '/templates' : `/templates/${t.id}`, { method: isNew ? 'POST' : 'PUT', body: payload });
      toast('模板已保存', 'ok');
      route();
    } catch (err) { toast(err.message, 'bad'); }
  });

  $$('[data-var]').forEach((b) => b.addEventListener('click', () => {
    const ta = document.activeElement && document.activeElement.tagName === 'TEXTAREA' ? document.activeElement : $('#tp-text');
    const ins = `{${b.dataset.var}}`;
    const s = ta.selectionStart ?? ta.value.length;
    ta.value = ta.value.slice(0, s) + ins + ta.value.slice(ta.selectionEnd ?? s);
    ta.focus();
    ta.selectionStart = ta.selectionEnd = s + ins.length;
  }));

  const clearBtn = $('#tp-clear');
  if (clearBtn) clearBtn.addEventListener('click', async () => {
    // 对齐原版：清空 正文 和 附件（主题保留），不自动保存
    if (!confirm('将清空 正文 和 附件（主题保留），确定吗？')) return;
    const ta = $('#tp-text');
    const ha = $('#tp-html');
    if (ta) ta.value = '';
    if (ha) ha.value = '';
    for (const a of atts) {
      try { await api(`/templates/${t.id}/attachments/${a.id}`, { method: 'DELETE' }); } catch (_) {}
    }
    toast('正文与附件已清空，点「保存模板」生效', 'ok');
    route();
  });

  const up = $('#tp-upload');
  if (up) up.addEventListener('click', async () => {
    const f = $('#tp-file').files[0];
    if (!f) return toast('请选择文件', 'bad');
    const fd = new FormData();
    fd.append('file', f);
    try {
      await api(`/templates/${t.id}/attachments`, { method: 'POST', form: fd });
      toast('已添加附件', 'ok');
      route();
    } catch (err) { toast(err.message, 'bad'); }
  });

  $$('[data-att-del]').forEach((b) => b.addEventListener('click', async () => {
    await api(`/templates/${t.id}/attachments/${b.dataset.attDel}`, { method: 'DELETE' });
    toast('附件已删除', 'ok');
    route();
  }));
}

/* ══ SMTP ══════════════════════════════════════════════════════════════ */
function renderProbeResult(res) {
  const steps = res.steps || [];
  const stepHtml = steps.map((s) => `<div class="step">
      <div class="step-dot ${s.ok ? '' : 'bad'}">${s.ok ? '✓' : '!'}</div>
      <div class="step-name">${esc(s.name)}</div>
      <div class="step-detail">${esc(s.detail)}</div>
      <div class="step-ms">${s.ms ?? 0}ms</div>
    </div>`).join('');

  const metas = [
    ['服务器问候', res.banner], ['TLS', res.tls_version], ['加密套件', res.cipher],
    ['JA3', res.ja3], ['指纹档位', res.profile],
    ['证书主体', res.cert_subject], ['签发者', res.cert_issuer], ['到期', res.cert_not_after],
    ['总耗时', (res.elapsed_ms ?? 0) + 'ms'],
  ].filter(([, v]) => v);

  const body = `
    ${res.error ? `<div class="note note-err" style="margin-bottom:14px">${I.alert}<div>${esc(res.error)}</div></div>` : ''}
    <div class="step-list">${stepHtml}</div>
    ${metas.length ? `<div class="metrics" style="margin-top:14px">${metas.map(([k, v]) => metric(k, esc(v), { small: true })).join('')}</div>` : ''}
    ${(res.caps || []).length ? `<p class="hint" style="margin-top:12px">EHLO 能力：</p>
      <div class="tag-list" style="margin-top:6px">${res.caps.map((c) => `<span class="tag">${esc(c)}</span>`).join('')}</div>` : ''}`;

  return card(`连接自检 ${res.ok ? pill('可用', 'pill-ok') : pill('不可用', 'pill-err')}`,
    '只验证连接、TLS 与认证，不发送任何邮件', body);
}

async function viewSMTP() {
  const { accounts } = await api('/smtp-accounts');
  const as = accounts || [];

  const rows = as.map((a) => `<tr data-id="${a.id}" data-enabled="${a.enabled}">
    <td><input type="checkbox" class="s-pick" value="${a.id}"></td>
    <td class="num">#${a.id}</td>
    <td><input class="input" data-field="name" value="${esc(a.name)}" style="height:30px;min-width:110px"></td>
    <td><input class="input" data-field="host" value="${esc(a.host)}" style="height:30px;min-width:150px"></td>
    <td><input class="input num" data-field="port" type="number" value="${a.port}" style="height:30px;width:78px"></td>
    <td><select class="select" data-field="encryption" style="height:30px;min-width:96px">
      ${['SSL', 'StartTLS', '自动', '无'].map((x) => `<option ${x === a.encryption ? 'selected' : ''}>${x}</option>`).join('')}
    </select></td>
    <td><input class="input" data-field="username" value="${esc(a.username)}" style="height:30px;min-width:140px"></td>
    <td><input class="input" data-field="from_email" value="${esc(a.from_email)}" style="height:30px;min-width:150px"></td>
    <td><input class="input num" data-field="per_conn_limit" type="number" value="${a.per_conn_limit}" title="每连接上限（0=不限）" style="height:30px;width:70px"></td>
    <td><input class="input num" data-field="send_limit" type="number" value="${a.send_limit}" title="发送上限（0=不限）" style="height:30px;width:70px"></td>
    <td class="num">${a.sent_count}</td>
    <td class="num">${a.fail_count ? `<span class="text-err">${a.fail_count}</span>` : 0}</td>
    <td>${a.enabled ? pill('启用', 'pill-ok') : pill(`${a.fail_count} 次 · 已停用`, 'pill-warn')}</td>
    <td class="actions">
      <button class="btn btn-ghost btn-sm" data-test="${a.id}">${I.test}<span>测试</span></button>
      <button class="btn btn-ghost btn-sm" data-reset="${a.id}">复位</button>
    </td></tr>`).join('');

  $('#view').innerHTML = pageHead('SMTP 邮局', '表格内可直接编辑，失焦自动保存；同「主机+用户名」自动去重',
    `<div class="row">
      <input class="input" id="s-search" placeholder="搜索主机 / 用户名 / 发件邮箱" style="width:220px">
      <select class="select" id="s-enc" style="width:110px">${['SSL', 'StartTLS', '自动', '无'].map((x) => `<option>${x}</option>`).join('')}</select>
      <button class="btn btn-primary btn-sm" id="s-import">${I.upload}<span>导入邮局</span></button>
    </div>`) + `
    <div class="stack">
      ${card('账户池', `${as.length} 个`,
        as.length ? `<div class="table-wrap"><table class="table table-compact">
          <thead><tr>
            <th><input type="checkbox" id="s-all"></th><th>#</th><th>名称</th><th>主机</th><th>端口</th><th>加密</th>
            <th>用户名</th><th>发件邮箱</th><th>每连接</th><th>发送上限</th><th>已发</th><th>失败</th><th>状态</th><th>操作</th>
          </tr></thead><tbody id="s-body">${rows}</tbody></table></div>`
          : empty('smtp', '还没有邮局', '导入格式：host:port|用户名|密码|发件邮箱，同「主机+用户名」自动去重。'),
        { tight: true, actions: `
          <button class="btn btn-ghost btn-sm" id="s-select-all">全选</button>
          <button class="btn btn-ghost btn-sm" id="s-select-none">全不选</button>
          <button class="btn btn-ghost btn-sm" id="s-toggle">启用勾选</button>
          <button class="btn btn-ghost btn-sm" id="s-disable">停用勾选</button>
          <button class="btn btn-ghost btn-sm" id="s-rename">重排名称</button>
          <button class="btn btn-danger btn-sm" id="s-del">删除勾选</button>
          <button class="btn btn-danger btn-sm" id="s-clear">清空</button>` })}
      ${card('快速试连', '不保存、不发信：TCP → EHLO → STARTTLS/SSL →（有凭据时）AUTH → QUIT', `
        <div class="form-grid">
          <label class="field"><span class="field-label">主机</span><input class="input" id="p-host" placeholder="smtp.example.com"></label>
          <label class="field"><span class="field-label">端口</span><input class="input" id="p-port" type="number" value="587"></label>
          <label class="field"><span class="field-label">加密</span>
            <select class="select" id="p-enc">${['StartTLS', 'SSL', '自动', '无'].map((x) => `<option>${x}</option>`).join('')}</select></label>
          <label class="field"><span class="field-label">用户名（可留空）</span><input class="input" id="p-user" placeholder="可选，仅测连通"></label>
          <label class="field"><span class="field-label">密码（可留空）</span><input class="input" id="p-pass" type="password" placeholder="可选"></label>
        </div>
        <div class="row" style="margin-top:14px">
          <button class="btn btn-primary" id="p-run">${I.test}<span>开始试连</span></button>
          <span class="hint">Gmail 用应用专用密码，QQ/163 用授权码</span>
        </div>`)}
      <div id="smtp-test"></div>
    </div>`;

  // 搜索过滤
  const filter = () => {
    const q = ($('#s-search').value || '').trim().toLowerCase();
    $$('#s-body tr').forEach((tr) => {
      const text = tr.textContent.toLowerCase();
      tr.style.display = !q || text.includes(q) ? '' : 'none';
    });
  };
  $('#s-search').addEventListener('input', filter);

  // 全选 / 全不选
  const setAll = (v) => $$('.s-pick').forEach((c) => { c.checked = v; });
  const all = document.getElementById('s-all');
  if (all) all.addEventListener('change', (e) => setAll(e.target.checked));
  const sa = document.getElementById('s-select-all');
  if (sa) sa.addEventListener('click', () => setAll(true));
  const sn = document.getElementById('s-select-none');
  if (sn) sn.addEventListener('click', () => setAll(false));

  const picked = () => $$('.s-pick').filter((c) => c.checked).map((c) => Number(c.value));

  // 行内编辑：失焦保存
  const saveRow = async (tr) => {
    const id = tr.dataset.id;
    const val = (f) => {
      const el = tr.querySelector(`[data-field="${f}"]`);
      return el ? el.value.trim() : '';
    };
    const body = {
      name: val('name'), host: val('host'), port: Number(val('port')) || 465,
      encryption: val('encryption'), username: val('username'),
      from_email: val('from_email'),
      per_conn_limit: Number(val('per_conn_limit')) || 0,
      send_limit: Number(val('send_limit')) || 0,
      enabled: tr.dataset.enabled === 'true',
    };
    if (!body.host) return toast('主机不能为空', 'bad');
    try {
      await api(`/smtp-accounts/${id}`, { method: 'PUT', body });
      toast(`邮局 #${id} 已保存`, 'ok');
    } catch (err) { toast(err.message, 'bad'); }
  };
  $$('#s-body [data-field]').forEach((el) => {
    el.addEventListener('change', () => saveRow(el.closest('tr')));
  });

  $('#s-import').addEventListener('click', async () => {
    const text = prompt('粘贴邮局清单（每行：host:port|用户名|密码|发件邮箱）');
    if (!text) return;
    try {
      const r = await api('/smtp-accounts/import', { method: 'POST', body: { text, encryption: $('#s-enc').value } });
      toast(r.message, 'ok');
      route();
    } catch (err) { toast(err.message, 'bad'); }
  });
  $('#s-toggle').addEventListener('click', async () => {
    const ids = picked();
    if (!ids.length) return toast('请先勾选邮局', 'bad');
    await api('/smtp-accounts/toggle', { method: 'POST', body: { ids, enabled: true } });
    toast('已启用', 'ok'); route();
  });
  $('#s-disable').addEventListener('click', async () => {
    const ids = picked();
    if (!ids.length) return toast('请先勾选邮局', 'bad');
    await api('/smtp-accounts/toggle', { method: 'POST', body: { ids, enabled: false } });
    toast('已停用', 'ok'); route();
  });
  $('#s-rename').addEventListener('click', async () => {
    const trs = $$('#s-body tr').filter((tr) => tr.style.display !== 'none');
    let n = 0;
    for (const tr of trs) {
      const host = tr.querySelector('[data-field="host"]').value.trim();
      const nameEl = tr.querySelector('[data-field="name"]');
      if (nameEl && (!nameEl.value.trim() || nameEl.value.trim() === host)) {
        nameEl.value = `邮局 ${++n} · ${host}`;
        await saveRow(tr);
      }
    }
    toast(n ? `已重排 ${n} 个名称` : '没有需要重排的名称', 'ok');
    if (n) route();
  });
  $('#s-del').addEventListener('click', async () => {
    const ids = picked();
    if (!ids.length) return toast('请先勾选邮局', 'bad');
    if (!confirm(`删除勾选的 ${ids.length} 个邮局？`)) return;
    await api('/smtp-accounts/delete', { method: 'POST', body: { ids, confirm: true } });
    toast('已删除', 'ok'); route();
  });
  $('#s-clear').addEventListener('click', async () => {
    if (!confirm(`将清空全部 ${as.length} 个邮局，需重新导入。继续？`)) return;
    await api('/smtp-accounts/clear', { method: 'POST', body: { confirm: true } });
    toast('已清空', 'ok'); route();
  });

  $$('[data-test]').forEach((b) => b.addEventListener('click', async () => {
    const old = b.innerHTML;
    b.disabled = true; b.innerHTML = '测试中…';
    try {
      const res = await api(`/smtp-accounts/${b.dataset.test}/test`, { method: 'POST' });
      $('#smtp-test').innerHTML = renderProbeResult(res);
      toast(res.ok ? '连接自检通过' : `自检失败：${res.error || '见详情'}`, res.ok ? 'ok' : 'bad');
    } catch (err) { toast(err.message, 'bad'); }
    finally { b.disabled = false; b.innerHTML = old; }
  }));

  $$('[data-reset]').forEach((b) => b.addEventListener('click', async () => {
    await api('/smtp-accounts/reset', { method: 'POST', body: { ids: [Number(b.dataset.reset)] } });
    toast('失败计数清零并重新启用', 'ok'); route();
  }));

  $('#p-run').addEventListener('click', async () => {
    const host = $('#p-host').value.trim();
    if (!host) return toast('请填写主机', 'bad');
    const btn = $('#p-run');
    btn.disabled = true; btn.innerHTML = '试连中…';
    try {
      const res = await api('/relay-probe', {
        method: 'POST',
        body: {
          host, port: Number($('#p-port').value) || 587, encryption: $('#p-enc').value,
          username: $('#p-user').value.trim(), password: $('#p-pass').value,
        },
      });
      $('#smtp-test').innerHTML = renderProbeResult(res);
      toast(res.ok ? '试连通过' : `试连失败：${res.error || '见详情'}`, res.ok ? 'ok' : 'bad');
    } catch (err) { toast(err.message, 'bad'); }
    finally { btn.disabled = false; btn.innerHTML = `${I.test}<span>开始试连</span>`; }
  });
}

/* ══ 代理池 ════════════════════════════════════════════════════════════ */
async function viewProxies() {
  const { proxies } = await api('/proxies');
  const ps = proxies || [];
  const rows = ps.map((p) => `<tr>
    <td><input type="checkbox" class="p-pick" value="${p.id}"></td>
    <td class="mono">${esc(p.url)}</td>
    <td class="muted-cell">${esc(p.label || '—')}</td>
    <td class="num">${p.ok_count}</td>
    <td class="num">${p.fail_count}</td>
    <td>${p.enabled ? pill('启用', 'pill-ok') : pill('已停用', 'pill-warn')}</td></tr>`);

  $('#view').innerHTML = pageHead('代理池', '特快模式的 SOCKS5 出口，按「轮换间隔」自动切换',
    `<div class="row"><button class="btn btn-primary btn-sm" id="p-import">${I.upload}<span>导入代理</span></button>
     <button class="btn btn-ghost btn-sm" id="p-toggle">启用勾选</button>
     <button class="btn btn-danger btn-sm" id="p-del">删除勾选</button></div>`) + `
    <div class="stack">
      ${card('代理', `${ps.length} 条`,
        ps.length ? table(['', '地址', '备注', '成功', '失败', '状态'], rows, { tight: true })
          : empty('proxies', '还没有代理', '每行一条：user:pass@host:port 或 host:port，可加 #备注。'), { tight: true })}
    </div>`;

  $('#p-import').addEventListener('click', async () => {
    const text = prompt('粘贴代理清单：');
    if (!text) return;
    const r = await api('/proxies/import', { method: 'POST', body: { text } });
    toast(r.message, 'ok'); route();
  });
  const picked = () => $$('.p-pick').filter((c) => c.checked).map((c) => Number(c.value));
  $('#p-toggle').addEventListener('click', async () => {
    await api('/proxies/toggle', { method: 'POST', body: { ids: picked(), enabled: true } });
    toast('已启用', 'ok'); route();
  });
  $('#p-del').addEventListener('click', async () => {
    if (!confirm('删除勾选代理？')) return;
    await api('/proxies/delete', { method: 'POST', body: { ids: picked() } });
    toast('已删除', 'ok'); route();
  });
}

/* ══ HELO 域名 ═════════════════════════════════════════════════════════ */
async function viewHELO() {
  const { domains } = await api('/helo-domains');
  const ds = domains || [];
  const rows = ds.map((d) => `<tr>
    <td><input type="checkbox" class="h-pick" value="${d.id}"></td>
    <td class="mono">${esc(d.domain)}</td>
    <td>${d.is_real ? pill('真域名', 'pill-info') : pill('自定义', '')}</td>
    <td>${d.enabled ? pill('启用', 'pill-ok') : pill('停用', 'pill-warn')}</td></tr>`);

  $('#view').innerHTML = pageHead('HELO 域名', '「文件域名」模式从这里轮取；「随机真域名」优先用池内条目',
    `<div class="row"><button class="btn btn-primary btn-sm" id="h-import">${I.upload}<span>导入域名</span></button>
     <button class="btn btn-danger btn-sm" id="h-del">删除勾选</button></div>`) + `
    <div class="stack">
      ${card('域名池', `${ds.length} 条`,
        ds.length ? table(['', '域名', '类型', '状态'], rows, { tight: true })
          : empty('helo', '还没有域名', '每行一个域名，例如 mail.example.com。'), { tight: true })}
    </div>`;

  $('#h-import').addEventListener('click', async () => {
    const text = prompt('每行一个域名：');
    if (!text) return;
    const r = await api('/helo-domains/import', { method: 'POST', body: { text, is_real: true } });
    toast(`新增 ${r.added}，跳过 ${r.skipped}`, 'ok'); route();
  });
  $('#h-del').addEventListener('click', async () => {
    const ids = $$('.h-pick').filter((c) => c.checked).map((c) => Number(c.value));
    if (!ids.length) return toast('请先勾选域名', 'bad');
    await api('/helo-domains/delete', { method: 'POST', body: { ids } });
    toast('已删除', 'ok'); route();
  });
}

/* ══ DKIM ══════════════════════════════════════════════════════════════ */
async function viewDKIM() {
  const { keys } = await api('/dkim-keys');
  const ks = keys || [];
  const rows = ks.map((k) => `<tr>
    <td>${esc(k.domain || '(通配)')}</td>
    <td class="mono">${esc(k.selector)}</td>
    <td>${k.is_wildcard ? pill('通配', 'pill-warn') : pill('自有域', 'pill-info')}</td>
    <td>${k.active ? pill('启用', 'pill-ok') : pill('停用', '')}</td>
    <td class="wrap"><code class="k" style="display:block;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;max-width:420px">${esc(k.public_dns)}</code></td>
    <td class="actions"><button class="btn btn-danger btn-sm" data-del="${k.id}">删除</button></td></tr>`);

  const form = `
    <div class="form-grid">
      <label class="field"><span class="field-label">域名（留空 = 通配兜底）</span><input class="input" id="d-domain" placeholder="example.com"></label>
      <label class="field"><span class="field-label">选择器</span><input class="input" id="d-selector" value="mail"></label>
      <label class="check"><input type="checkbox" id="d-wild"> 通配密钥（对非自有域也签）</label>
      <label class="check"><input type="checkbox" id="d-active" checked> 启用</label>
    </div>
    <label class="field" style="margin-top:14px"><span class="field-label">RSA 私钥（PEM）</span>
      <textarea class="textarea" id="d-key" rows="6" placeholder="-----BEGIN RSA PRIVATE KEY-----"></textarea></label>
    <div class="row" style="margin-top:12px"><button class="btn btn-primary" id="d-save">${I.key}<span>保存密钥</span></button>
      <span class="hint">保存后会给出 DNS TXT 记录，需发布到域名解析才生效</span></div>`;

  $('#view').innerHTML = pageHead('DKIM 密钥', 'rsa-sha256 · relaxed/relaxed · h= 列表可裁剪') + `
    <div class="stack">
      ${card('新增密钥', '', form)}
      ${card('密钥', `${ks.length} 个`,
        ks.length ? table(['域名', '选择器', '类型', '状态', '公钥 DNS 记录', '操作'], rows, { tight: true })
          : empty('dkim', '还没有 DKIM 密钥', '粘贴一把 RSA 私钥即可开始签名；通配密钥用同一把签所有域。'), { tight: true })}
    </div>`;

  $('#d-save').addEventListener('click', async () => {
    try {
      const r = await api('/dkim-keys', {
        method: 'POST',
        body: {
          domain: $('#d-domain').value.trim(), selector: $('#d-selector').value.trim() || 'mail',
          is_wildcard: $('#d-wild').checked, active: $('#d-active').checked, private_key: $('#d-key').value,
        },
      });
      toast('已保存，DNS 记录已生成', 'ok');
      route();
    } catch (err) { toast(err.message, 'bad'); }
  });
  $$('[data-del]').forEach((b) => b.addEventListener('click', async () => {
    if (!confirm('删除该密钥？')) return;
    await api(`/dkim-keys/${b.dataset.del}`, { method: 'DELETE' });
    toast('已删除', 'ok'); route();
  }));
}

/* ══ 邮件头 ════════════════════════════════════════════════════════════ */
async function viewHeaders() {
  const { headers } = await api('/headers');
  const hs = headers || [];
  const rows = hs.map((h) => `<tr>
    <td class="mono">${esc(h.name)}</td>
    <td class="wrap muted-cell">${esc(h.value)}</td>
    <td>${h.enabled ? pill('启用', 'pill-ok') : pill('停用', '')}</td>
    <td class="actions"><button class="btn btn-danger btn-sm" data-del="${h.id}">删除</button></td></tr>`);

  $('#view').innerHTML = pageHead('邮件头', '自定义头会注入每封信；禁用位图在「设置」里控制 8 个标准头') + `
    <div class="stack">
      ${card('新增自定义头', '', `
        <div class="row">
          <input class="input" id="hd-name" placeholder="头名称，如 X-Campaign" style="width:220px">
          <input class="input" id="hd-value" placeholder="头值" style="flex:1;min-width:220px">
          <button class="btn btn-primary" id="hd-add">${I.plus}<span>添加</span></button>
        </div>`) }
      ${card('自定义头', `${hs.length} 条`,
        hs.length ? table(['名称', '值', '状态', '操作'], rows, { tight: true })
          : empty('headers', '还没有自定义头', '常用：X-Campaign、X-Mailer 覆盖、Reply-To 覆盖。'), { tight: true })}
    </div>`;

  $('#hd-add').addEventListener('click', async () => {
    try {
      await api('/headers', { method: 'POST', body: { name: $('#hd-name').value.trim(), value: $('#hd-value').value, enabled: true } });
      toast('已添加', 'ok'); route();
    } catch (err) { toast(err.message, 'bad'); }
  });
  $$('[data-del]').forEach((b) => b.addEventListener('click', async () => {
    await api(`/headers/${b.dataset.del}`, { method: 'DELETE' });
    toast('已删除', 'ok'); route();
  }));
}

/* ══ 设置 ══════════════════════════════════════════════════════════════ */
const SETTINGS_GROUPS = [
  { title: '并发与速率', fields: [
    { k: 'concurrency', label: '并发线程数', t: 'number' },
    { k: 'per_account_concurrency', label: '每邮局并发上限', t: 'number' },
    { k: 'interval_ms', label: '间隔毫秒', t: 'number' },
  ]},
  { title: '容错', fields: [
    { k: 'retries', label: '重试次数', t: 'number' },
    { k: 'connect_timeout_s', label: '连接超时秒', t: 'number' },
    { k: 'fail_threshold', label: '连续失败停止', t: 'number' },
  ]},
  { title: '发件人', fields: [
    { k: 'sender_name', label: '发件人显示名', t: 'text' },
    { k: 'sender_user', label: '发件人用户名（本地部分）', t: 'text' },
    { k: 'sender_email_fixed', label: '发件人邮箱固定', t: 'check' },
    { k: 'sender_email', label: '发件人邮箱', t: 'text' },
  ]},
  { title: '回测', fields: [
    { k: 'backtest_enabled', label: '回测启用', t: 'check' },
    { k: 'backtest_every', label: '回测间隔封数', t: 'number' },
    { k: 'backtest_email', label: '回测邮箱', t: 'text' },
  ]},
  { title: '模式', fields: [{ k: 'mode', label: '发件模式', t: 'select', opts: ['邮局', '特快'] }] },
  { title: '特快 · 出口', fields: [
    { k: 'fast_proxy_enabled', label: '特快启用代理（引用代理池）', t: 'check' },
    { k: 'fast_proxy', label: '特快代理（池为空时兜底）', t: 'text' },
    { k: 'fast_rotate_every', label: '轮换间隔（每 N 封换一条）', t: 'number' },
    { k: 'fast_dns', label: '特快 DNS', t: 'text' },
  ]},
  { title: '特快 · HELO', fields: [
    { k: 'fast_helo', label: '特快 HELO', t: 'check' },
    { k: 'fast_helo_mode', label: 'HELO 模式', t: 'select', opts: ['指定域名', '随机真域名', '随机文字域名', '文件域名'] },
    { k: 'fast_helo_value', label: '指定域名', t: 'text' },
    { k: 'fast_helo_file', label: '域名文件（引用域名池）', t: 'text' },
    { k: 'fast_helo_suffix', label: 'HELO 后缀', t: 'text' },
  ]},
  { title: '特快 · 加密', note: 'DKIM 与原版一致：只有一个开关。未配置域名密钥时按原版插入占位签名头（b= 为随机值，收件方校验不通过）；如需真实签名，用 /api/dkim-keys 配置域名、选择器与私钥。', fields: [
    // 原版只有「特快TLS」一个开关：开=允许 STARTTLS/SSL（有则升），关=明文
    { k: 'fast_tls', label: '特快 TLS（有则升级加密）', t: 'check' },
    { k: 'fast_dkim', label: 'DKIM 签名', t: 'check' },
    { k: 'fast_dkim_wildcard', label: '通配 DKIM（d= 用收件域）', t: 'check' },
  ]},
];

function fieldHTML(f, s) {
  const id = 'set-' + f.k;
  if (f.t === 'check') {
    // fast_tls 在配置里是策略字符串（自动/SSL/StartTLS/无），勾选表示「非无」
    const on = f.k === 'fast_tls'
      ? String(s[f.k] || '').trim() !== '' && String(s[f.k]).trim() !== '无'
      : !!s[f.k];
    return `<label class="check"><input type="checkbox" id="${id}" ${on ? 'checked' : ''}> ${esc(f.label)}</label>`;
  }
  if (f.t === 'select') {
    return `<label class="field"><span class="field-label">${esc(f.label)}</span>
      <select class="select" id="${id}">${f.opts.map((o) => `<option ${o === s[f.k] ? 'selected' : ''}>${esc(o)}</option>`).join('')}</select></label>`;
  }
  const type = f.t === 'number' ? 'number' : 'text';
  return `<label class="field"><span class="field-label">${esc(f.label)}</span>
    <input class="input" id="${id}" type="${type}" value="${esc(s[f.k] ?? '')}"></label>`;
}

async function viewSettings() {
  const { settings } = await api('/settings');
  const bits = state.meta.header_bits || [];

  const groups = SETTINGS_GROUPS.map((g) => `<div class="settings-group">
    <div class="settings-group-title">${esc(g.title)}</div>
    <div class="form-grid">${g.fields.map((f) => fieldHTML(f, settings)).join('')}</div>
    ${g.note ? `<p class="hint" style="margin-top:10px">${esc(g.note)}</p>` : ''}
  </div>`).join('');

  $('#view').innerHTML = pageHead('设置', '改动会影响新建任务：任务会快照创建时的设置',
    `<button class="btn btn-primary" id="st-save">${I.check}<span>保存设置</span></button>`) + `
    <div class="stack">
      ${card('运行参数', '与原桌面工具的设置项一一对应', groups)}
      ${card('邮件头开关', '勾选 = 该头不写出（用于规避固定头指纹）', `
        <div class="form-grid">
          ${bits.map((b) => `<label class="check"><input type="checkbox" data-bit="${b.bit}"
            ${(settings.header_disable_mask & (1 << b.bit)) ? 'checked' : ''}> 禁用 ${esc(b.label)}</label>`).join('')}
        </div>`)}
      <div class="row" style="justify-content:flex-end"><button class="btn btn-primary" id="st-save2">${I.check}<span>保存设置</span></button></div>
    </div>`;

  const save = async () => {
    const s = { ...settings };
    SETTINGS_GROUPS.forEach((g) => g.fields.forEach((f) => {
      const el = document.getElementById('set-' + f.k);
      if (!el) return;
      if (f.t === 'check') {
        // fast_tls 在原版是布尔开关（特快TLS），内部用策略字符串表达：
        // 勾选=自动升级（有则升），取消=明文
        s[f.k] = f.k === 'fast_tls' ? (el.checked ? '自动' : '无') : el.checked;
      }
      else if (f.t === 'number') s[f.k] = Number(el.value) || 0;
      else s[f.k] = el.value.trim();
    }));
    let mask = 0;
    $$('[data-bit]').forEach((c) => { if (c.checked) mask |= (1 << Number(c.dataset.bit)); });
    s.header_disable_mask = mask;
    try {
      const r = await api('/settings', { method: 'PUT', body: s });
      toast(r.message || '设置已保存', 'ok');
    } catch (err) { toast(err.message, 'bad'); }
  };
  $('#st-save').addEventListener('click', save);
  $('#st-save2').addEventListener('click', save);
}

/* ══ 探测 ══════════════════════════════════════════════════════════════ */
async function viewProbes() {
  const { runs } = await api('/probes');
  const rs = runs || [];
  const rows = rs.map((r) => `<tr>
    <td class="num">#${r.id}</td>
    <td class="mono">${esc(r.kind)}</td>
    <td>${statePill(r.state)}</td>
    <td class="num">${r.done}/${r.total}</td>
    <td class="muted-cell">${fmtTime(r.created_at)}</td>
    <td class="actions">
      <button class="btn btn-ghost btn-sm" data-view="${r.id}">结果</button>
      <button class="btn btn-ghost btn-sm" data-csv="${r.id}">${I.download}<span>CSV</span></button>
    </td></tr>`);

  $('#view').innerHTML = pageHead('探测', '对真实 MX 测 EHLO 能力、STARTTLS 与后量子密钥交换') + `
    <div class="stack">
      ${card('发起探测', '', `
        <div class="form-grid">
          <label class="field"><span class="field-label">类型</span>
            <select class="select" id="pr-kind">
              <option value="caps">-caps 单主机能力集</option>
              <option value="jpcheck">-jpcheck 日本域名 STARTTLS</option>
              <option value="hostsfile">-hostsfile 批量 STARTTLS</option>
              <option value="quantumtest">-quantumtest 量子 TLS</option>
            </select></label>
        </div>
        <label class="field" style="margin-top:12px"><span class="field-label">目标</span>
          <textarea class="textarea" id="pr-input" rows="5" placeholder="caps 填单个主机（可带端口）；批量模式每行一个 MX"></textarea></label>
        <div class="row" style="margin-top:12px"><button class="btn btn-primary" id="pr-run">${I.probes}<span>发起探测</span></button>
          <span class="hint">探测本质是连对端 25 端口；出口封 25 时会全部失败</span></div>`)}
      ${card('探测记录', `${rs.length} 条`,
        rs.length ? table(['#', '类型', '状态', '进度', '创建时间', '操作'], rows, { tight: true })
          : empty('probes', '还没有探测记录', '选一个类型填入目标，发起后可在下方查看逐行结果。'), { tight: true })}
      <div id="probe-detail"></div>
    </div>`;

  $('#pr-run').addEventListener('click', async () => {
    try {
      const r = await api('/probes', { method: 'POST', body: { kind: $('#pr-kind').value, input: $('#pr-input').value } });
      toast(`探测已启动，共 ${r.total} 个目标`, 'ok');
      setTimeout(() => route(), 1200);
    } catch (err) { toast(err.message, 'bad'); }
  });

  $$('[data-view]').forEach((b) => b.addEventListener('click', async () => {
    const { run, results } = await api(`/probes/${b.dataset.view}`);
    const list = results || [];
    $('#probe-detail').innerHTML = card(`结果 #${run.id} · ${esc(run.kind)}`,
      `${run.done}/${run.total} 完成`,
      list.length ? table(['主机', 'MX', 'IP', 'OK', '码', 'TLS', 'JA3', '量子', '耗时', '错误'],
        list.map((p) => `<tr>
          <td class="mono">${esc(p.host)}</td>
          <td class="mono muted-cell">${esc(p.mx)}</td>
          <td class="mono muted-cell">${esc(p.ip)}</td>
          <td>${p.ok ? pill('是', 'pill-ok') : pill('否', 'pill-err')}</td>
          <td class="num">${p.code}</td>
          <td class="muted-cell">${esc(p.tls_version || '—')}</td>
          <td class="mono muted-cell">${esc(p.ja3 || '—')}</td>
          <td>${p.quantum ? pill('是', 'pill-info') : '—'}</td>
          <td class="num muted-cell">${p.elapsed_ms}ms</td>
          <td class="wrap muted-cell">${esc(p.error || '')}</td></tr>`), { compact: true })
        : empty('probes', '没有结果', ''));
    document.getElementById('probe-detail').scrollIntoView({ behavior: 'smooth', block: 'start' });
  }));

  $$('[data-csv]').forEach((b) => b.addEventListener('click', () => {
    download(`/probes/${b.dataset.csv}/export`, `probe-${b.dataset.csv}.csv`);
  }));
}

/* ══ 审计 ══════════════════════════════════════════════════════════════ */
async function viewAudit() {
  const { logs } = await api('/audit');
  const ls = logs || [];
  const body = ls.length ? table(['时间', '用户', '动作', '对象', '载荷', 'IP'],
    ls.map((l) => `<tr>
      <td class="muted-cell">${fmtTime(l.at)}</td>
      <td class="num muted-cell">${l.user_id ?? '—'}</td>
      <td><code class="k">${esc(l.action)}</code></td>
      <td class="muted-cell">${esc(l.target || '—')}</td>
      <td class="wrap muted-cell">${esc(l.payload || '')}</td>
      <td class="mono muted-cell">${esc(l.ip || '—')}</td></tr>`), { compact: true })
    : empty('audit', '暂无审计记录', '登录、配置变更、任务控制与导出都会留痕。');

  $('#view').innerHTML = pageHead('审计', '操作留痕，按时间倒序') + card('操作日志', `${ls.length} 条`, body, { tight: true });
}

/* ══ 用户 ══════════════════════════════════════════════════════════════ */
async function viewUsers() {
  const { users } = await api('/users');
  const us = users || [];
  const rows = us.map((u) => `<tr>
    <td class="num">#${u.id}</td>
    <td>${esc(u.email)}</td>
    <td class="muted-cell">${esc(u.display_name || '—')}</td>
    <td>${u.role === 'admin' ? pill('管理员', 'pill-info') : pill('普通用户', '')}</td>
    <td>${u.disabled ? pill('禁用', 'pill-err') : pill('正常', 'pill-ok')}</td>
    <td class="muted-cell">${fmtTime(u.created_at)}</td>
    <td class="actions">
      <button class="btn btn-ghost btn-sm" data-pw="${u.id}">改密</button>
      <button class="btn btn-ghost btn-sm" data-dis="${u.id}" data-disabled="${u.disabled}">${u.disabled ? '启用' : '禁用'}</button>
    </td></tr>`);

  $('#view').innerHTML = pageHead('用户', '多用户与角色；管理员可管理账号') + `
    <div class="stack">
      ${card('新建用户', '', `
        <div class="form-grid">
          <label class="field"><span class="field-label">邮箱</span><input class="input" id="u-email"></label>
          <label class="field"><span class="field-label">显示名</span><input class="input" id="u-name"></label>
          <label class="field"><span class="field-label">初始密码（≥8 位）</span><input class="input" id="u-pass" type="password"></label>
          <label class="field"><span class="field-label">角色</span>
            <select class="select" id="u-role"><option>user</option><option>admin</option></select></label>
        </div>
        <div class="row" style="margin-top:14px"><button class="btn btn-primary" id="u-add">${I.plus}<span>创建用户</span></button></div>`)}
      ${card('账号', `${us.length} 个`,
        us.length ? table(['#', '邮箱', '显示名', '角色', '状态', '创建时间', '操作'], rows, { tight: true })
          : empty('users', '暂无用户', ''), { tight: true })}
    </div>`;

  $('#u-add').addEventListener('click', async () => {
    try {
      await api('/users', {
        method: 'POST',
        body: {
          email: $('#u-email').value.trim(), display_name: $('#u-name').value.trim(),
          password: $('#u-pass').value, role: $('#u-role').value,
        },
      });
      toast('用户已创建', 'ok'); route();
    } catch (err) { toast(err.message, 'bad'); }
  });
  $$('[data-pw]').forEach((b) => b.addEventListener('click', async () => {
    const pw = prompt('新密码（至少 8 位）：');
    if (!pw) return;
    try { await api(`/users/${b.dataset.pw}/password`, { method: 'POST', body: { password: pw } }); toast('密码已更新', 'ok'); }
    catch (err) { toast(err.message, 'bad'); }
  }));
  $$('[data-dis]').forEach((b) => b.addEventListener('click', async () => {
    try {
      await api(`/users/${b.dataset.dis}/disabled`, { method: 'POST', body: { disabled: b.dataset.disabled !== 'true' } });
      toast('已更新', 'ok'); route();
    } catch (err) { toast(err.message, 'bad'); }
  }));
}

/* ══ 启动 ══════════════════════════════════════════════════════════════ */
boot();
