/* 新安江 Web 发件 — 前端（无构建，原生 ES2020） */
'use strict';

const state = {
  user: null,
  meta: null,
  tasks: [],
  currentTaskId: null,
  sse: null,
};

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, (c) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  }[c]));
}

function fmtTime(ts) {
  if (!ts) return '—';
  const d = new Date(ts * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

function toast(msg, bad) {
  const t = $('#toast');
  t.textContent = msg;
  t.className = 'toast' + (bad ? ' bad' : '');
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

// ── 登录 ──

$('#login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const fd = new FormData(e.target);
  try {
    const r = await api('/login', { method: 'POST', body: { email: fd.get('email'), password: fd.get('password') } });
    state.user = r.user;
    await boot();
  } catch (err) {
    $('#login-err').textContent = err.message;
  }
});

$('#logout').addEventListener('click', async () => {
  try { await api('/logout', { method: 'POST' }); } catch (_) {}
  location.reload();
});

// ── 初始化 ──

const ROUTES = [
  ['overview', '概览', viewOverview],
  ['tasks', '发送任务', viewTasks],
  ['lists', '收件人', viewLists],
  ['templates', '模板管理', viewTemplates],
  ['smtp', 'SMTP 管理', viewSMTP],
  ['proxies', '代理池', viewProxies],
  ['helo', 'HELO 域名', viewHELO],
  ['dkim', 'DKIM 密钥', viewDKIM],
  ['headers', '邮件头', viewHeaders],
  ['settings', '设置', viewSettings],
  ['probes', '探测', viewProbes],
  ['audit', '审计', viewAudit],
  ['users', '用户', viewUsers],
];

async function boot() {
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
  $('#who').textContent = `${state.user.display_name || state.user.email}（${state.user.role}）`;
  state.meta = await api('/meta');
  const nav = $('#nav');
  nav.innerHTML = ROUTES.filter(([k]) => k !== 'users' || state.user.role === 'admin')
    .map(([key, label]) => `<a href="#${key}" data-route="${key}">${label}</a>`).join('');
  window.addEventListener('hashchange', route);
  await route();
}

async function route() {
  closeSSE();
  const key = (location.hash || '#overview').slice(1);
  const found = ROUTES.find(([k]) => k === key) || ROUTES[0];
  $$('#nav a').forEach((a) => a.classList.toggle('active', a.dataset.route === found[0]));
  $('#view').innerHTML = '<p class="muted">加载中…</p>';
  try {
    await found[2]();
  } catch (err) {
    $('#view').innerHTML = `<div class="card"><p class="err">${esc(err.message)}</p></div>`;
  }
}

function closeSSE() {
  if (state.sse) {
    state.sse.close();
    state.sse = null;
  }
}

// ── 概览 ──

async function viewOverview() {
  const { tasks } = await api('/tasks');
  state.tasks = tasks;
  if (!tasks.length) {
    $('#view').innerHTML = `<div class="card"><h2>概览</h2>
      <p class="muted">还没有任务。到「发送任务」建一个：导入收件人 → 选模板 → 开始。</p></div>`;
    return;
  }
  const id = state.currentTaskId && tasks.some((t) => t.id === state.currentTaskId) ? state.currentTaskId : tasks[0].id;
  state.currentTaskId = id;
  const sum = await api(`/tasks/${id}`);
  renderOverview(sum, tasks);
  openSSE(id);
}

function renderOverview(sum, tasks) {
  const c = sum.counters || {};
  const total = c.total || 0;
  const done = (c.ok || 0) + (c.fail || 0) + (c.no_such || 0);
  const pct = total ? Math.round((done * 100) / total) : 0;
  const t = sum.task;
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head">
      <div class="row">
        <h2 style="margin:0">概览</h2>
        <select id="task-pick">${(tasks || []).map((x) => `<option value="${x.id}" ${x.id === t.id ? 'selected' : ''}>#${x.id} ${esc(x.name)}</option>`).join('')}</select>
      </div>
      <div class="row">
        <button id="btn-start" class="small">▶ 开始</button>
        <button id="btn-pause" class="small ghost">⏸ 暂停</button>
        <button id="btn-resume" class="small ghost">▶ 继续</button>
        <button id="btn-stop" class="small danger">■ 停止</button>
      </div>
    </div>
    <div class="row" style="margin-bottom:8px">
      <span class="badge ${t.state === '运行中' ? 'ok' : t.state === '失败' ? 'err' : ''}">${esc(t.state)}</span>
      <span class="muted">模式：${esc(t.mode)}</span>
      <span class="muted">总计：${total}</span>
      ${t.last_error ? `<span class="err">${esc(t.last_error)}</span>` : ''}
    </div>
    <div class="bar"><i style="width:${pct}%"></i></div>
    <div class="hint" id="progress-hint">总进度 ${pct}%（已处理 ${done}/${total}）</div>
    <div class="metrics" style="margin-top:14px">
      ${metric('成功', c.ok || 0, 'ok')}
      ${metric('失败', c.fail || 0, 'fail')}
      ${metric('不存在', c.no_such || 0, 'no_such')}
      ${metric('待发', c.pending || 0, 'pending')}
      ${metric('发送中', c.sending || 0, 'sending')}
      ${metric('累计尝试', c.attempts || 0, 'attempts')}
      ${metric('回测成功', c.backtest_ok || 0, 'backtest_ok')}
      ${metric('速率/分', '—', 'rate-min')}
      ${metric('速率/秒', '—', 'rate-sec')}
      ${metric('活跃线程', '—', 'threads')}
      ${metric('运行时长', '—', 'run-sec')}
    </div>
  </div>
  <div class="card">
    <div class="card-head"><h3 style="margin:0">最近投递明细</h3>
      <button class="ghost small" id="btn-logs">查看全部</button></div>
    <div class="table-wrap"><table>
      <thead><tr><th>收件人</th><th>状态</th><th>码</th><th>阶段</th><th>MX</th><th>TLS</th><th>耗时</th><th class="wrap">错误</th></tr></thead>
      <tbody>${(sum.recent || []).map(logRow).join('') || '<tr><td colspan="8" class="muted">暂无记录</td></tr>'}</tbody>
    </table></div>
  </div>`;

  $('#task-pick').addEventListener('change', async (e) => {
    state.currentTaskId = Number(e.target.value);
    closeSSE();
    renderOverview(await api(`/tasks/${state.currentTaskId}`), state.tasks);
    openSSE(state.currentTaskId);
  });
  bind('btn-start', () => taskAction(t.id, 'start'));
  bind('btn-pause', () => taskAction(t.id, 'pause'));
  bind('btn-resume', () => taskAction(t.id, 'resume'));
  bind('btn-stop', () => taskAction(t.id, 'stop'));
  bind('btn-logs', async () => {
    const { logs } = await api(`/tasks/${t.id}/logs?limit=300`);
    const html = (logs || []).map(logRow).join('') || '<tr><td colspan="8" class="muted">暂无记录</td></tr>';
    $('#view').insertAdjacentHTML('beforeend', `<div class="card"><h3>全部明细</h3>
      <div class="table-wrap"><table>
      <thead><tr><th>收件人</th><th>状态</th><th>码</th><th>阶段</th><th>MX</th><th>TLS</th><th>耗时</th><th class="wrap">错误</th></tr></thead>
      <tbody>${html}</tbody></table></div></div>`);
  });
}

function metric(k, v, id) {
  return `<div class="metric"><div class="k">${k}</div><div class="v" ${id ? `id="m-${id}"` : ''}>${v}</div></div>`;
}

function logRow(l) {
  const cls = l.ok ? 'ok' : (l.code >= 500 ? 'err' : 'warn');
  return `<tr><td>${esc(l.recipient)}</td>
    <td><span class="badge ${cls}">${l.ok ? '成功' : l.code === 550 ? '不存在' : '失败'}</span></td>
    <td>${l.code || '—'}</td><td>${esc(l.stage)}</td><td>${esc(l.mx_host)}</td>
    <td>${esc(l.tls_profile || '—')}</td><td>${l.elapsed_ms}ms</td>
    <td class="wrap">${esc(l.error)}</td></tr>`;
}

function bind(id, fn) {
  const el = document.getElementById(id);
  if (el) el.addEventListener('click', fn);
}

async function taskAction(id, action) {
  try {
    await api(`/tasks/${id}/${action}`, { method: 'POST' });
    toast(`已${({ start: '开始', pause: '暂停', resume: '继续', stop: '停止' })[action]}`);
    setTimeout(() => route(), 400);
  } catch (err) {
    toast(err.message, true);
  }
}

function openSSE(taskId) {
  closeSSE();
  const es = new EventSource(`/api/tasks/${taskId}/events`);
  state.sse = es;
  es.addEventListener('progress', (ev) => {
    try { applyEvent(JSON.parse(ev.data)); } catch (_) {}
  });
  es.addEventListener('snapshot', (ev) => {
    try {
      const sum = JSON.parse(ev.data);
      applyCounters(sum.counters || {});
    } catch (_) {}
  });
  es.onerror = () => { /* EventSource 会自动重连 */ };
}

function applyEvent(e) {
  applyCounters(e.counters || {});
  setText('m-rate-min', e.rate_per_minute ?? '—');
  setText('m-rate-sec', e.rate_per_second ?? '—');
  setText('m-threads', e.active_threads ?? '—');
  setText('m-run-sec', (e.run_seconds || 0) + 's');
  if (e.state) {
    const badge = $('#view .badge');
    if (badge && e.type === 'state') badge.textContent = e.state;
  }
}

function applyCounters(c) {
  const total = c.total || 0;
  const done = (c.ok || 0) + (c.fail || 0) + (c.no_such || 0);
  const pct = total ? Math.round((done * 100) / total) : 0;
  const bar = $('#view .bar > i');
  if (bar) bar.style.width = pct + '%';
  const hint = document.getElementById('progress-hint');
  if (hint && total > 0) hint.textContent = `总进度 ${pct}%（已处理 ${done}/${total}）`;
  setText('m-ok', c.ok || 0);
  setText('m-fail', c.fail || 0);
  setText('m-no_such', c.no_such || 0);
  setText('m-pending', c.pending || 0);
  setText('m-sending', c.sending || 0);
  setText('m-attempts', c.attempts || 0);
  setText('m-backtest_ok', c.backtest_ok || 0);
}

function setText(id, v) {
  const el = document.getElementById(id);
  if (el) el.textContent = v;
}

// ── 发送任务 ──

async function viewTasks() {
  const [{ tasks }, { templates }, { lists }] = await Promise.all([
    api('/tasks'), api('/templates'), api('/lists'),
  ]);
  state.tasks = tasks;
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">新建任务</h2></div>
    <div class="grid">
      <label class="field">任务名<input id="t-name" placeholder="可留空自动命名"></label>
      <label class="field">模板<select id="t-tpl">${(templates || []).map((x) => `<option value="${x.id}">${esc(x.name)}</option>`).join('')}</select></label>
      <label class="field">收件人列表<select id="t-list">${(lists || []).map((x) => `<option value="${x.id}">${esc(x.name)}（${x.count} 人）</option>`).join('')}</select></label>
    </div>
    <div class="row" style="margin-top:12px">
      <button id="t-create">创建任务</button>
      <span class="hint">创建前需已导入收件人、启用邮局（邮局模式）、填写并发</span>
    </div>
  </div>
  <div class="card">
    <div class="card-head"><h3 style="margin:0">任务列表</h3><button class="ghost small" id="t-refresh">刷新</button></div>
    <div class="table-wrap"><table>
      <thead><tr><th>#</th><th>名称</th><th>模式</th><th>状态</th><th>总数</th><th>创建时间</th><th>操作</th></tr></thead>
      <tbody>${(tasks || []).map(taskRow).join('') || '<tr><td colspan="7" class="muted">暂无任务</td></tr>'}</tbody>
    </table></div>
  </div>`;

  $('#t-create').addEventListener('click', async () => {
    const templateId = Number($('#t-tpl').value);
    const listId = Number($('#t-list').value);
    // 空下拉时 value 为 ""，Number("") === 0，必须提前拦，否则会提交 null 建出空任务
    if (!templateId) return toast('请先在「模板管理」创建模板并选择', true);
    if (!listId) return toast('请先在「收件人」创建列表并导入收件人', true);
    const body = {
      name: $('#t-name').value.trim(),
      template_id: templateId,
      list_id: listId,
    };
    try {
      const r = await api('/tasks', { method: 'POST', body });
      toast(`任务 #${r.task.id} 已创建，共 ${r.task.total} 封`);
      state.currentTaskId = r.task.id;
      await route();
    } catch (err) {
      toast(err.message, true);
    }
  });
  $('#t-refresh').addEventListener('click', () => route());
  $$('[data-act]').forEach((btn) => btn.addEventListener('click', async () => {
    const id = Number(btn.dataset.id);
    const act = btn.dataset.act;
    if (act === 'export') return;
    await taskAction(id, act);
  }));
  $$('[data-export]').forEach((btn) => btn.addEventListener('click', () => {
    const id = btn.dataset.exportId;
    download(`/tasks/${id}/export/${btn.dataset.export}`, btn.dataset.name);
  }));
}

function taskRow(t) {
  return `<tr>
    <td>${t.id}</td><td>${esc(t.name)}</td><td>${esc(t.mode)}</td>
    <td><span class="badge ${t.state === '运行中' ? 'ok' : t.state === '失败' ? 'err' : ''}">${esc(t.state)}</span></td>
    <td>${t.total}</td><td>${fmtTime(t.created_at)}</td>
    <td class="row">
      <button class="small" data-act="start" data-id="${t.id}">开始</button>
      <button class="small ghost" data-act="pause" data-id="${t.id}">暂停</button>
      <button class="small ghost" data-act="stop" data-id="${t.id}">停止</button>
      <button class="small ghost" data-export="ok" data-export-id="${t.id}" data-name="发送成功.txt">导出成功</button>
      <button class="small ghost" data-export="fail" data-export-id="${t.id}" data-name="发送失败.txt">导出失败</button>
      <button class="small ghost" data-export="nosuch" data-export-id="${t.id}" data-name="550不存在.txt">550</button>
      <button class="small ghost" data-export="pending" data-export-id="${t.id}" data-name="未发送.txt">未发送</button>
      <button class="small ghost" data-export="errors" data-export-id="${t.id}" data-name="错误日志.txt">错误日志</button>
    </td></tr>`;
}

// ── 收件人 ──

async function viewLists() {
  const { lists } = await api('/lists');
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">收件人列表</h2></div>
    <div class="row">
      <input id="l-name" placeholder="新列表名称" style="width:220px">
      <button id="l-add">新建列表</button>
    </div>
  </div>
  <div class="card">
    <div class="table-wrap"><table>
      <thead><tr><th>#</th><th>名称</th><th>人数</th><th>来源</th><th>创建时间</th><th>操作</th></tr></thead>
      <tbody>${(lists || []).map((l) => `<tr>
        <td>${l.id}</td><td>${esc(l.name)}</td><td>${l.count}</td><td>${esc(l.source)}</td><td>${fmtTime(l.created_at)}</td>
        <td class="row">
          <button class="small ghost" data-import="${l.id}" data-name="${esc(l.name)}">导入</button>
          <button class="small ghost" data-view="${l.id}">查看</button>
          <button class="small ghost" data-reset="${l.id}">状态复位</button>
          <button class="small danger" data-del="${l.id}">删除</button>
        </td></tr>`).join('') || '<tr><td colspan="6" class="muted">暂无列表</td></tr>'}
      </tbody></table></div>
  </div>
  <div id="list-detail"></div>`;

  $('#l-add').addEventListener('click', async () => {
    const name = $('#l-name').value.trim();
    if (!name) return toast('请输入列表名称', true);
    try {
      await api('/lists', { method: 'POST', body: { name } });
      toast('列表已创建');
      route();
    } catch (err) { toast(err.message, true); }
  });

  $$('[data-import]').forEach((b) => b.addEventListener('click', async () => {
    const id = b.dataset.import;
    const text = prompt(`向「${b.dataset.name}」导入收件人（每行一个，支持 邮箱,姓名）：`);
    if (!text) return;
    try {
      const r = await api(`/lists/${id}/recipients`, { method: 'POST', body: { text } });
      toast(r.message);
      route();
    } catch (err) { toast(err.message, true); }
  }));
  $$('[data-view]').forEach((b) => b.addEventListener('click', async () => {
    const { recipients, total } = await api(`/lists/${b.dataset.view}/recipients?limit=200`);
    $('#list-detail').innerHTML = `<div class="card"><h3>收件人（${total}）</h3>
      <div class="table-wrap"><table><thead><tr><th>#</th><th>邮箱</th><th>姓名</th><th>有效</th><th>状态</th></tr></thead>
      <tbody>${(recipients || []).map((r) => `<tr><td>${r.id}</td><td>${esc(r.email)}</td><td>${esc(r.name)}</td>
        <td>${r.valid ? '是' : '<span class="err">否</span>'}</td><td>${esc(r.status)}</td></tr>`).join('')}</tbody>
      </table></div></div>`;
  }));
  $$('[data-reset]').forEach((b) => b.addEventListener('click', async () => {
    await api(`/lists/${b.dataset.reset}/reset`, { method: 'POST' });
    toast('状态已复位');
  }));
  $$('[data-del]').forEach((b) => b.addEventListener('click', async () => {
    if (!confirm('删除该列表及其全部收件人？')) return;
    await api(`/lists/${b.dataset.del}`, { method: 'DELETE' });
    toast('已删除');
    route();
  }));
}

// ── 模板 ──

async function viewTemplates() {
  const { templates } = await api('/templates');
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">模板管理</h2><button class="small" id="tp-new">新建模板</button></div>
    <div class="table-wrap"><table>
      <thead><tr><th>#</th><th>名称</th><th>主题</th><th>编码</th><th>附件</th><th>操作</th></tr></thead>
      <tbody>${(templates || []).map((t) => `<tr>
        <td>${t.id}</td><td>${esc(t.name)}</td><td>${esc(t.subject)}</td>
        <td>${esc(t.charset)}/${esc(t.transfer_encoding)}</td>
        <td>${(t.attachments || []).length}</td>
        <td class="row"><button class="small ghost" data-edit="${t.id}">编辑</button>
        <button class="small danger" data-del="${t.id}">删除</button></td></tr>`).join('') || '<tr><td colspan="6" class="muted">暂无模板</td></tr>'}
      </tbody></table></div>
  </div>
  <div id="tpl-editor"></div>`;

  $('#tp-new').addEventListener('click', () => renderTemplateEditor(null));
  $$('[data-edit]').forEach((b) => b.addEventListener('click', async () => {
    const { template } = await api(`/templates/${b.dataset.edit}`);
    renderTemplateEditor(template);
  }));
  $$('[data-del]').forEach((b) => b.addEventListener('click', async () => {
    if (!confirm('删除该模板？')) return;
    await api(`/templates/${b.dataset.del}`, { method: 'DELETE' });
    toast('已删除');
    route();
  }));
}

function renderTemplateEditor(t) {
  const isNew = !t;
  t = t || { name: '', subject: '', text_body: '', html_body: '', charset: 'UTF-8', transfer_encoding: 'base64', attachments: [] };
  const vars = (state.meta.vars_help || []).map((v) => `<code>{${esc(v.key)}}</code> ${esc(v.label)}`).join(' · ');
  $('#tpl-editor').innerHTML = `
  <div class="card">
    <div class="card-head"><h3 style="margin:0">${isNew ? '新建模板' : '编辑模板 #' + t.id}</h3></div>
    <div class="grid">
      <label class="field">名称<input id="tp-name" value="${esc(t.name)}"></label>
      <label class="field">主题<input id="tp-subject" value="${esc(t.subject)}"></label>
      <label class="field">字符集<input id="tp-charset" value="${esc(t.charset)}"></label>
      <label class="field">传输编码<select id="tp-enc">
        ${['base64', 'quoted-printable', '8bit'].map((e) => `<option ${e === t.transfer_encoding ? 'selected' : ''}>${e}</option>`).join('')}
      </select></label>
    </div>
    <label class="field" style="margin-top:12px">正文（纯文本）<textarea id="tp-text" rows="6">${esc(t.text_body)}</textarea></label>
    <label class="field" style="margin-top:12px">HTML 正文<textarea id="tp-html" rows="8">${esc(t.html_body)}</textarea></label>
    <p class="hint" style="margin-top:8px">可用变量：${vars}</p>
    <div class="row" style="margin-top:12px">
      <button id="tp-save">保存模板</button>
      ${isNew ? '' : `<input id="tp-file" type="file" style="max-width:260px"><button class="ghost" id="tp-upload">上传附件</button>`}
    </div>
    ${isNew ? '' : `<div class="table-wrap" style="margin-top:12px"><table><thead><tr><th>附件</th><th>大小</th><th>操作</th></tr></thead>
      <tbody>${(t.attachments || []).map((a) => `<tr><td>${esc(a.file_name)}</td><td>${a.size_bytes}</td>
      <td><button class="small danger" data-att-del="${a.id}" data-tpl="${t.id}">删除</button></td></tr>`).join('') || '<tr><td colspan="3" class="muted">（未添加附件，可选）</td></tr>'}</tbody></table></div>`}
  </div>`;

  $('#tp-save').addEventListener('click', async () => {
    const body = {
      name: $('#tp-name').value.trim(),
      subject: $('#tp-subject').value,
      text_body: $('#tp-text').value,
      html_body: $('#tp-html').value,
      charset: $('#tp-charset').value.trim() || 'UTF-8',
      transfer_encoding: $('#tp-enc').value,
      headers: [],
    };
    try {
      const path = isNew ? '/templates' : `/templates/${t.id}`;
      const method = isNew ? 'POST' : 'PUT';
      await api(path, { method, body });
      toast('模板已保存');
      route();
    } catch (err) { toast(err.message, true); }
  });

  const uploadBtn = $('#tp-upload');
  if (uploadBtn) {
    uploadBtn.addEventListener('click', async () => {
      const f = $('#tp-file').files[0];
      if (!f) return toast('请选择文件', true);
      const fd = new FormData();
      fd.append('file', f);
      try {
        await api(`/templates/${t.id}/attachments`, { method: 'POST', form: fd });
        toast('已添加附件');
        route();
      } catch (err) { toast(err.message, true); }
    });
  }
  $$('[data-att-del]').forEach((b) => b.addEventListener('click', async () => {
    await api(`/templates/${b.dataset.tpl}/attachments/${b.dataset.attDel}`, { method: 'DELETE' });
    toast('附件已删除');
    route();
  }));
}

// ── SMTP 管理 ──

function renderProbeResult(res) {
  const badge = res.ok ? '<span class="badge ok">可用</span>' : '<span class="badge err">不可用</span>';
  const steps = (res.steps || []).map((s) => `<tr>
      <td>${esc(s.name)}</td>
      <td>${s.ok ? '<span class="ok">OK</span>' : '<span class="err">失败</span>'}</td>
      <td>${s.ms ?? 0}ms</td>
      <td class="wrap">${esc(s.detail)}</td></tr>`).join('');
  const meta = [
    ['服务器问候', res.banner],
    ['TLS', res.tls_version],
    ['加密套件', res.cipher],
    ['JA3', res.ja3],
    ['指纹档位', res.profile],
    ['证书主体', res.cert_subject],
    ['证书签发者', res.cert_issuer],
    ['证书到期', res.cert_not_after],
    ['总耗时', (res.elapsed_ms ?? 0) + 'ms'],
  ].filter(([, v]) => v).map(([k, v]) => `<div class="metric"><div class="k">${esc(k)}</div><div class="v" style="font-size:13px;word-break:break-all">${esc(v)}</div></div>`).join('');

  return `<div class="card">
    <div class="card-head"><h3 style="margin:0">连接自检 ${badge}</h3>
      <span class="muted">只验证连接与认证，不发送任何邮件</span></div>
    ${res.error ? `<p class="err">${esc(res.error)}</p>` : ''}
    <div class="table-wrap"><table>
      <thead><tr><th>步骤</th><th>结果</th><th>耗时</th><th class="wrap">详情</th></tr></thead>
      <tbody>${steps}</tbody></table></div>
    ${meta ? `<div class="metrics" style="margin-top:12px">${meta}</div>` : ''}
    ${(res.caps || []).length ? `<p class="hint" style="margin-top:10px">EHLO 能力：${res.caps.map(esc).join(' · ')}</p>` : ''}
  </div>`;
}

async function viewSMTP() {
  const { accounts } = await api('/smtp-accounts');
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">SMTP 邮局</h2>
      <div class="row">
        <select id="s-enc">${['SSL', 'StartTLS', '自动', '无'].map((x) => `<option>${x}</option>`).join('')}</select>
        <button class="small" id="s-import">导入邮局</button>
        <button class="small ghost" id="s-toggle">启用/停用勾选</button>
        <button class="small danger" id="s-del">删除勾选</button>
        <button class="small danger" id="s-clear">清空全部</button>
      </div></div>
    <p class="hint">导入格式（每行）：host:port|用户名|密码|发件邮箱；或 用户名:密码@host:port；同「主机+用户名」自动去重。</p>
    <div class="table-wrap"><table>
      <thead><tr><th><input type="checkbox" id="s-all"></th><th>#</th><th>名称</th><th>主机</th><th>端口</th><th>加密</th><th>用户名</th><th>发件邮箱</th><th>已发</th><th>失败</th><th>状态</th><th>操作</th></tr></thead>
      <tbody>${(accounts || []).map((a) => `<tr>
        <td><input type="checkbox" class="s-pick" value="${a.id}"></td>
        <td>${a.id}</td><td>${esc(a.name)}</td><td>${esc(a.host)}</td><td>${a.port}</td><td>${esc(a.encryption)}</td>
        <td>${esc(a.username)}</td><td>${esc(a.from_email)}</td><td>${a.sent_count}</td><td>${a.fail_count}</td>
        <td><span class="badge ${a.enabled ? 'ok' : 'warn'}">${a.enabled ? '启用' : a.fail_count + ' 次·已停用'}</span></td>
        <td class="row"><button class="small ghost" data-test="${a.id}">测试</button>
        <button class="small ghost" data-reset="${a.id}">复位计数</button></td>
      </tr>`).join('') || '<tr><td colspan="12" class="muted">暂无邮局</td></tr>'}
      </tbody></table></div>
  </div>

  <div class="card">
    <div class="card-head"><h3 style="margin:0">快速试连（不保存、不发信）</h3></div>
    <div class="grid">
      <label class="field">主机<input id="p-host" placeholder="smtp.example.com"></label>
      <label class="field">端口<input id="p-port" type="number" value="587"></label>
      <label class="field">加密<select id="p-enc">
        ${['StartTLS', 'SSL', '自动', '无'].map((x) => `<option>${x}</option>`).join('')}</select></label>
      <label class="field">用户名（可留空，仅测连通）<input id="p-user" placeholder="可选"></label>
      <label class="field">密码（可留空）<input id="p-pass" type="password" placeholder="可选"></label>
    </div>
    <div class="row" style="margin-top:12px"><button id="p-run">开始试连</button>
      <span class="hint">只执行 TCP → EHLO → STARTTLS →（有凭据时）AUTH → QUIT</span></div>
  </div>
  <div id="smtp-test"></div>`;

  $('#s-all').addEventListener('change', (e) => {
    $$('.s-pick').forEach((c) => { c.checked = e.target.checked; });
  });
  const picked = () => $$('.s-pick').filter((c) => c.checked).map((c) => Number(c.value));
  $('#s-import').addEventListener('click', async () => {
    const text = prompt('粘贴邮局清单：');
    if (!text) return;
    try {
      const r = await api('/smtp-accounts/import', { method: 'POST', body: { text, encryption: $('#s-enc').value } });
      toast(r.message);
      route();
    } catch (err) { toast(err.message, true); }
  });
  $('#s-toggle').addEventListener('click', async () => {
    const ids = picked();
    if (!ids.length) return toast('请先勾选邮局', true);
    await api('/smtp-accounts/toggle', { method: 'POST', body: { ids, enabled: true } });
    toast('已启用勾选邮局');
    route();
  });
  $('#s-del').addEventListener('click', async () => {
    const ids = picked();
    if (!ids.length) return toast('请先勾选要删除的邮局', true);
    if (!confirm(`要删除勾选的这 ${ids.length} 个邮局吗？`)) return;
    try {
      await api('/smtp-accounts/delete', { method: 'POST', body: { ids, confirm: true } });
      toast('已删除');
      route();
    } catch (err) { toast(err.message, true); }
  });
  $('#s-clear').addEventListener('click', async () => {
    if (!confirm(`将清空全部 ${accounts.length} 个邮局，清空后需要重新导入。要继续吗？`)) return;
    try {
      await api('/smtp-accounts/clear', { method: 'POST', body: { confirm: true } });
      toast('已清空');
      route();
    } catch (err) { toast(err.message, true); }
  });

  $$('[data-test]').forEach((b) => b.addEventListener('click', async () => {
    const id = b.dataset.test;
    b.disabled = true;
    b.textContent = '测试中…';
    try {
      const res = await api(`/smtp-accounts/${id}/test`, { method: 'POST' });
      $('#smtp-test').innerHTML = renderProbeResult(res);
      toast(res.ok ? '连接自检通过' : '连接自检失败：' + (res.error || '见详情'), !res.ok);
    } catch (err) {
      toast(err.message, true);
    } finally {
      b.disabled = false;
      b.textContent = '测试';
    }
  }));

  $$('[data-reset]').forEach((b) => b.addEventListener('click', async () => {
    await api('/smtp-accounts/reset', { method: 'POST', body: { ids: [Number(b.dataset.reset)] } });
    toast('失败计数已清零并重新启用');
    route();
  }));

  $('#p-run').addEventListener('click', async () => {
    const host = $('#p-host').value.trim();
    if (!host) return toast('请填写主机', true);
    const btn = $('#p-run');
    btn.disabled = true; btn.textContent = '试连中…';
    try {
      const res = await api('/relay-probe', {
        method: 'POST',
        body: {
          host, port: Number($('#p-port').value) || 587, encryption: $('#p-enc').value,
          username: $('#p-user').value.trim(), password: $('#p-pass').value,
        },
      });
      $('#smtp-test').innerHTML = renderProbeResult(res);
      toast(res.ok ? '试连通过' : '试连失败：' + (res.error || '见详情'), !res.ok);
    } catch (err) {
      toast(err.message, true);
    } finally {
      btn.disabled = false; btn.textContent = '开始试连';
    }
  });
}

// ── 代理池 ──

async function viewProxies() {
  const { proxies } = await api('/proxies');
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">SOCKS5 代理池</h2>
      <div class="row">
        <button class="small" id="p-import">导入代理</button>
        <button class="small ghost" id="p-toggle">启用勾选</button>
        <button class="small danger" id="p-del">删除勾选</button>
      </div></div>
    <p class="hint">每行一条：user:pass@host:port 或 host:port，可加 #备注。</p>
    <div class="table-wrap"><table>
      <thead><tr><th></th><th>#</th><th>地址</th><th>备注</th><th>成功</th><th>失败</th><th>状态</th></tr></thead>
      <tbody>${(proxies || []).map((p) => `<tr>
        <td><input type="checkbox" class="p-pick" value="${p.id}"></td>
        <td>${p.id}</td><td>${esc(p.url)}</td><td>${esc(p.label)}</td>
        <td>${p.ok_count}</td><td>${p.fail_count}</td>
        <td><span class="badge ${p.enabled ? 'ok' : 'warn'}">${p.enabled ? '启用' : '已停用'}</span></td>
      </tr>`).join('') || '<tr><td colspan="7" class="muted">暂无代理</td></tr>'}
      </tbody></table></div>
  </div>`;
  $('#p-import').addEventListener('click', async () => {
    const text = prompt('粘贴代理清单：');
    if (!text) return;
    const r = await api('/proxies/import', { method: 'POST', body: { text } });
    toast(r.message);
    route();
  });
  const picked = () => $$('.p-pick').filter((c) => c.checked).map((c) => Number(c.value));
  $('#p-toggle').addEventListener('click', async () => {
    await api('/proxies/toggle', { method: 'POST', body: { ids: picked(), enabled: true } });
    toast('已启用');
    route();
  });
  $('#p-del').addEventListener('click', async () => {
    if (!confirm('删除勾选代理？')) return;
    await api('/proxies/delete', { method: 'POST', body: { ids: picked() } });
    toast('已删除');
    route();
  });
}

// ── HELO 域名 ──

async function viewHELO() {
  const { domains } = await api('/helo-domains');
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">HELO 域名池</h2>
      <div class="row"><button class="small" id="h-import">导入域名</button>
      <button class="small danger" id="h-del">删除勾选</button></div></div>
    <p class="hint">「文件域名」模式从此池轮取；「随机真域名」模式也会优先使用池内条目。</p>
    <div class="table-wrap"><table>
      <thead><tr><th></th><th>#</th><th>域名</th><th>真域名</th><th>状态</th></tr></thead>
      <tbody>${(domains || []).map((d) => `<tr>
        <td><input type="checkbox" class="h-pick" value="${d.id}"></td>
        <td>${d.id}</td><td>${esc(d.domain)}</td><td>${d.is_real ? '是' : '否'}</td>
        <td><span class="badge ${d.enabled ? 'ok' : 'warn'}">${d.enabled ? '启用' : '停用'}</span></td>
      </tr>`).join('') || '<tr><td colspan="5" class="muted">暂无域名</td></tr>'}
      </tbody></table></div>
  </div>`;
  $('#h-import').addEventListener('click', async () => {
    const text = prompt('每行一个域名：');
    if (!text) return;
    const r = await api('/helo-domains/import', { method: 'POST', body: { text, is_real: true } });
    toast(`新增 ${r.added}，跳过 ${r.skipped}`);
    route();
  });
  $('#h-del').addEventListener('click', async () => {
    const ids = $$('.h-pick').filter((c) => c.checked).map((c) => Number(c.value));
    if (!ids.length) return toast('请先勾选域名', true);
    await api('/helo-domains/delete', { method: 'POST', body: { ids } });
    toast('已删除');
    route();
  });
}

// ── DKIM ──

async function viewDKIM() {
  const { keys } = await api('/dkim-keys');
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">DKIM 密钥</h2></div>
    <div class="grid">
      <label class="field">域名（留空=通配兜底）<input id="d-domain" placeholder="example.com"></label>
      <label class="field">选择器<input id="d-selector" value="mail"></label>
      <label class="check"><input type="checkbox" id="d-wild"> 通配密钥（对非自有域也签）</label>
      <label class="check"><input type="checkbox" id="d-active" checked> 启用</label>
    </div>
    <label class="field" style="margin-top:12px">RSA 私钥（PEM）<textarea id="d-key" rows="6" placeholder="-----BEGIN RSA PRIVATE KEY-----"></textarea></label>
    <div class="row" style="margin-top:12px"><button id="d-save">保存密钥</button></div>
  </div>
  <div class="card">
    <div class="table-wrap"><table>
      <thead><tr><th>#</th><th>域名</th><th>选择器</th><th>通配</th><th>状态</th><th class="wrap">公钥 DNS 记录</th><th>操作</th></tr></thead>
      <tbody>${(keys || []).map((k) => `<tr>
        <td>${k.id}</td><td>${esc(k.domain || '(通配)')}</td><td>${esc(k.selector)}</td>
        <td>${k.is_wildcard ? '是' : '否'}</td><td>${k.active ? '启用' : '停用'}</td>
        <td class="wrap"><code>${esc(k.public_dns)}</code></td>
        <td><button class="small danger" data-del="${k.id}">删除</button></td></tr>`).join('') || '<tr><td colspan="7" class="muted">暂无密钥</td></tr>'}
      </tbody></table></div>
  </div>`;
  $('#d-save').addEventListener('click', async () => {
    try {
      const r = await api('/dkim-keys', {
        method: 'POST',
        body: {
          domain: $('#d-domain').value.trim(),
          selector: $('#d-selector').value.trim() || 'mail',
          is_wildcard: $('#d-wild').checked,
          active: $('#d-active').checked,
          private_key: $('#d-key').value,
        },
      });
      toast('已保存，DNS 记录：' + r.public_dns, false);
      route();
    } catch (err) { toast(err.message, true); }
  });
  $$('[data-del]').forEach((b) => b.addEventListener('click', async () => {
    if (!confirm('删除该密钥？')) return;
    await api(`/dkim-keys/${b.dataset.del}`, { method: 'DELETE' });
    toast('已删除');
    route();
  }));
}

// ── 邮件头 ──

async function viewHeaders() {
  const { headers } = await api('/headers');
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">自定义邮件头</h2></div>
    <div class="row">
      <input id="hd-name" placeholder="头名称，如 X-Custom" style="width:200px">
      <input id="hd-value" placeholder="头值" style="width:280px">
      <button id="hd-add">添加</button>
    </div>
  </div>
  <div class="card">
    <div class="table-wrap"><table>
      <thead><tr><th>#</th><th>名称</th><th class="wrap">值</th><th>状态</th><th>操作</th></tr></thead>
      <tbody>${(headers || []).map((h) => `<tr>
        <td>${h.id}</td><td>${esc(h.name)}</td><td class="wrap">${esc(h.value)}</td>
        <td><span class="badge ${h.enabled ? 'ok' : 'warn'}">${h.enabled ? '启用' : '停用'}</span></td>
        <td><button class="small danger" data-del="${h.id}">删除</button></td></tr>`).join('') || '<tr><td colspan="5" class="muted">暂无自定义头</td></tr>'}
      </tbody></table></div>
  </div>`;
  $('#hd-add').addEventListener('click', async () => {
    try {
      await api('/headers', {
        method: 'POST',
        body: { name: $('#hd-name').value.trim(), value: $('#hd-value').value, enabled: true },
      });
      toast('已添加');
      route();
    } catch (err) { toast(err.message, true); }
  });
  $$('[data-del]').forEach((b) => b.addEventListener('click', async () => {
    await api(`/headers/${b.dataset.del}`, { method: 'DELETE' });
    toast('已删除');
    route();
  }));
}

// ── 设置 ──

const SETTINGS_GROUPS = [
  {
    title: '并发与速率',
    fields: [
      { k: 'concurrency', label: '并发线程数', t: 'number' },
      { k: 'per_account_concurrency', label: '每邮局并发上限', t: 'number' },
      { k: 'interval_ms', label: '间隔毫秒', t: 'number' },
    ],
  },
  {
    title: '容错',
    fields: [
      { k: 'retries', label: '重试次数', t: 'number' },
      { k: 'connect_timeout_s', label: '连接超时秒', t: 'number' },
      { k: 'fail_threshold', label: '连续失败停止', t: 'number' },
    ],
  },
  {
    title: '发件人',
    fields: [
      { k: 'sender_name', label: '发件人显示名', t: 'text' },
      { k: 'sender_user', label: '发件人用户名（本地部分）', t: 'text' },
      { k: 'sender_email_fixed', label: '发件人邮箱固定', t: 'check' },
      { k: 'sender_email', label: '发件人邮箱', t: 'text' },
    ],
  },
  {
    title: '回测',
    fields: [
      { k: 'backtest_enabled', label: '回测启用', t: 'check' },
      { k: 'backtest_every', label: '回测间隔封数（每成功 N 封发一封）', t: 'number' },
      { k: 'backtest_email', label: '回测邮箱', t: 'text' },
    ],
  },
  {
    title: '模式',
    fields: [{ k: 'mode', label: '发件模式', t: 'select', opts: ['邮局', '特快'] }],
  },
  {
    title: '特快 · 出口',
    fields: [
      { k: 'fast_proxy_enabled', label: '特快启用代理（引用代理池）', t: 'check' },
      { k: 'fast_proxy', label: '特快代理（池为空时的兜底）', t: 'text' },
      { k: 'fast_rotate_every', label: '特快轮换间隔（每 N 封换一条）', t: 'number' },
      { k: 'fast_dns', label: '特快DNS', t: 'text' },
    ],
  },
  {
    title: '特快 · HELO',
    fields: [
      { k: 'fast_helo', label: '特快HELO', t: 'check' },
      { k: 'fast_helo_mode', label: '特快HELO模式', t: 'select', opts: ['指定域名', '随机真域名', '随机文字域名', '文件域名'] },
      { k: 'fast_helo_value', label: '指定域名', t: 'text' },
      { k: 'fast_helo_file', label: '域名文件（引用 HELO 域名池）', t: 'text' },
      { k: 'fast_helo_suffix', label: '特快HELO后缀', t: 'text' },
    ],
  },
  {
    title: '特快 · 加密',
    fields: [
      { k: 'fast_tls', label: '特快TLS', t: 'select', opts: ['无', 'SSL', 'StartTLS', '自动'] },
      { k: 'fast_dkim', label: '特快DKIM', t: 'check' },
      { k: 'fast_dkim_wildcard', label: '特快DKIM_Wildcard', t: 'check' },
    ],
  },
  {
    title: '规避增强（Web 化新增）',
    fields: [
      { k: 'html_perturb', label: 'HTML 指纹扰动', t: 'check' },
      { k: 'utls_profile', label: '指纹档位', t: 'select', opts: ['随机', 'Chrome', 'Firefox', 'Safari', 'Edge', 'iOS', 'Android_11_OkHttp', 'Chrome_PQ', 'Go'] },
      { k: 'cert_per_conn', label: '每次连接重取证书', t: 'check' },
    ],
  },
];

async function viewSettings() {
  const { settings } = await api('/settings');
  const bits = state.meta.header_bits || [];
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">设置</h2><button class="small" id="st-save">保存设置</button></div>
    ${SETTINGS_GROUPS.map((g) => `
      <h3 style="margin-top:16px">${esc(g.title)}</h3>
      <div class="grid">${g.fields.map((f) => fieldHTML(f, settings)).join('')}</div>`).join('')}
    <h3 style="margin-top:16px">邮件头开关（勾选=禁用该头）</h3>
    <div class="grid">
      ${bits.map((b) => `<label class="check"><input type="checkbox" data-bit="${b.bit}"
        ${(settings.header_disable_mask & (1 << b.bit)) ? 'checked' : ''}> 禁用 ${esc(b.label)}</label>`).join('')}
    </div>
    <div class="row" style="margin-top:16px"><button id="st-save2">保存设置</button></div>
  </div>`;

  const save = async () => {
    const s = { ...settings };
    SETTINGS_GROUPS.forEach((g) => g.fields.forEach((f) => {
      const el = document.getElementById('set-' + f.k);
      if (!el) return;
      if (f.t === 'check') s[f.k] = el.checked;
      else if (f.t === 'number') s[f.k] = Number(el.value) || 0;
      else s[f.k] = el.value.trim();
    }));
    let mask = 0;
    $$('[data-bit]').forEach((c) => { if (c.checked) mask |= (1 << Number(c.dataset.bit)); });
    s.header_disable_mask = mask;
    try {
      const r = await api('/settings', { method: 'PUT', body: s });
      toast(r.message || '设置已保存');
    } catch (err) { toast(err.message, true); }
  };
  $('#st-save').addEventListener('click', save);
  $('#st-save2').addEventListener('click', save);
}

function fieldHTML(f, s) {
  const id = 'set-' + f.k;
  if (f.t === 'check') {
    return `<label class="check"><input type="checkbox" id="${id}" ${s[f.k] ? 'checked' : ''}> ${esc(f.label)}</label>`;
  }
  if (f.t === 'select') {
    return `<label class="field">${esc(f.label)}<select id="${id}">
      ${f.opts.map((o) => `<option ${o === s[f.k] ? 'selected' : ''}>${esc(o)}</option>`).join('')}
    </select></label>`;
  }
  const type = f.t === 'number' ? 'number' : 'text';
  return `<label class="field">${esc(f.label)}<input id="${id}" type="${type}" value="${esc(s[f.k] ?? '')}"></label>`;
}

// ── 探测 ──

async function viewProbes() {
  const { runs } = await api('/probes');
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">探测</h2></div>
    <div class="row">
      <select id="pr-kind">
        <option value="caps">-caps 单主机能力集</option>
        <option value="jpcheck">-jpcheck 日本域名 STARTTLS</option>
        <option value="hostsfile">-hostsfile 批量 STARTTLS</option>
        <option value="quantumtest">-quantumtest 量子 TLS</option>
      </select>
      <button id="pr-run">发起探测</button>
    </div>
    <label class="field" style="margin-top:12px">输入（caps 填单个主机；批量模式每行一个 MX）</label>
    <textarea id="pr-input" rows="6" placeholder="mx.example.com"></textarea>
  </div>
  <div class="card">
    <div class="table-wrap"><table>
      <thead><tr><th>#</th><th>类型</th><th>状态</th><th>进度</th><th>创建时间</th><th>操作</th></tr></thead>
      <tbody>${(runs || []).map((r) => `<tr>
        <td>${r.id}</td><td>${esc(r.kind)}</td><td>${esc(r.state)}</td><td>${r.done}/${r.total}</td>
        <td>${fmtTime(r.created_at)}</td>
        <td class="row"><button class="small ghost" data-view="${r.id}">结果</button>
        <button class="small ghost" data-csv="${r.id}">导出 CSV</button></td></tr>`).join('') || '<tr><td colspan="6" class="muted">暂无探测</td></tr>'}
      </tbody></table></div>
  </div>
  <div id="probe-detail"></div>`;

  $('#pr-run').addEventListener('click', async () => {
    try {
      const r = await api('/probes', {
        method: 'POST',
        body: { kind: $('#pr-kind').value, input: $('#pr-input').value },
      });
      toast(`探测已启动，共 ${r.total} 个目标`);
      setTimeout(() => route(), 1200);
    } catch (err) { toast(err.message, true); }
  });
  $$('[data-view]').forEach((b) => b.addEventListener('click', async () => {
    const { run, results } = await api(`/probes/${b.dataset.view}`);
    $('#probe-detail').innerHTML = `<div class="card"><h3>结果 #${run.id}（${esc(run.kind)}）</h3>
      <div class="table-wrap"><table>
      <thead><tr><th>主机</th><th>MX</th><th>IP</th><th>OK</th><th>码</th><th>TLS</th><th>JA3</th><th>量子</th><th>耗时</th><th class="wrap">错误</th></tr></thead>
      <tbody>${(results || []).map((p) => `<tr>
        <td>${esc(p.host)}</td><td>${esc(p.mx)}</td><td>${esc(p.ip)}</td>
        <td>${p.ok ? '<span class="ok">是</span>' : '否'}</td><td>${p.code}</td>
        <td>${esc(p.tls_version)}</td><td>${esc(p.ja3)}</td><td>${p.quantum ? '是' : '否'}</td>
        <td>${p.elapsed_ms}ms</td><td class="wrap">${esc(p.error)}</td></tr>`).join('')}</tbody>
      </table></div></div>`;
  }));
  $$('[data-csv]').forEach((b) => b.addEventListener('click', () => {
    download(`/probes/${b.dataset.csv}/export`, `probe-${b.dataset.csv}.csv`);
  }));
}

// ── 审计 / 用户 ──

async function viewAudit() {
  const { logs } = await api('/audit');
  $('#view').innerHTML = `<div class="card"><h2>审计日志</h2>
    <div class="table-wrap"><table>
    <thead><tr><th>时间</th><th>用户</th><th>动作</th><th>对象</th><th class="wrap">载荷</th><th>IP</th></tr></thead>
    <tbody>${(logs || []).map((l) => `<tr><td>${fmtTime(l.at)}</td><td>${l.user_id ?? '—'}</td>
      <td>${esc(l.action)}</td><td>${esc(l.target)}</td><td class="wrap">${esc(l.payload)}</td><td>${esc(l.ip)}</td></tr>`).join('')
      || '<tr><td colspan="6" class="muted">暂无日志</td></tr>'}</tbody></table></div></div>`;
}

async function viewUsers() {
  const { users } = await api('/users');
  $('#view').innerHTML = `
  <div class="card">
    <div class="card-head"><h2 style="margin:0">用户</h2></div>
    <div class="grid">
      <label class="field">邮箱<input id="u-email"></label>
      <label class="field">显示名<input id="u-name"></label>
      <label class="field">初始密码<input id="u-pass" type="password"></label>
      <label class="field">角色<select id="u-role"><option>user</option><option>admin</option></select></label>
    </div>
    <div class="row" style="margin-top:12px"><button id="u-add">创建用户</button></div>
  </div>
  <div class="card"><div class="table-wrap"><table>
    <thead><tr><th>#</th><th>邮箱</th><th>显示名</th><th>角色</th><th>状态</th><th>创建时间</th><th>操作</th></tr></thead>
    <tbody>${(users || []).map((u) => `<tr><td>${u.id}</td><td>${esc(u.email)}</td><td>${esc(u.display_name)}</td>
      <td>${esc(u.role)}</td><td>${u.disabled ? '<span class="err">禁用</span>' : '正常'}</td>
      <td>${fmtTime(u.created_at)}</td>
      <td class="row"><button class="small ghost" data-pw="${u.id}">改密</button>
      <button class="small ghost" data-dis="${u.id}" data-disabled="${u.disabled}">${u.disabled ? '启用' : '禁用'}</button></td>
    </tr>`).join('')}</tbody></table></div></div>`;
  $('#u-add').addEventListener('click', async () => {
    try {
      await api('/users', {
        method: 'POST',
        body: {
          email: $('#u-email').value.trim(),
          display_name: $('#u-name').value.trim(),
          password: $('#u-pass').value,
          role: $('#u-role').value,
        },
      });
      toast('用户已创建');
      route();
    } catch (err) { toast(err.message, true); }
  });
  $$('[data-pw]').forEach((b) => b.addEventListener('click', async () => {
    const pw = prompt('新密码（至少 8 位）：');
    if (!pw) return;
    try {
      await api(`/users/${b.dataset.pw}/password`, { method: 'POST', body: { password: pw } });
      toast('密码已更新');
    } catch (err) { toast(err.message, true); }
  }));
  $$('[data-dis]').forEach((b) => b.addEventListener('click', async () => {
    try {
      await api(`/users/${b.dataset.dis}/disabled`, {
        method: 'POST',
        body: { disabled: b.dataset.disabled !== 'true' },
      });
      toast('已更新');
      route();
    } catch (err) { toast(err.message, true); }
  }));
}

// 启动
boot();
