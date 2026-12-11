// UI 调试脚本：用 CDP 驱动 headless Chrome，登录并截取各页面。
//
// 用法：
//   node scripts/uidbg.mjs <baseUrl> <outDir> [chromePath]
//
// 输出：每页一张 PNG + 一份控制台错误清单（console.json）。
// 依赖：Node 22+（内置 fetch / WebSocket），无需 npm 安装。

import { writeFileSync, mkdirSync } from 'node:fs';
import { spawn } from 'node:child_process';
import { setTimeout as sleep } from 'node:timers/promises';

const base = process.argv[2] || 'http://127.0.0.1:18080';
const outDir = process.argv[3] || 'debug/shots';
const chromePath = process.argv[4] || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const email = process.env.XJ_ADMIN_EMAIL || 'admin@localhost';
const password = process.env.XJ_ADMIN_PASSWORD || 'Debug12345678';
const cdpPort = 9333;

mkdirSync(outDir, { recursive: true });

const chrome = spawn(chromePath, [
  '--headless=new',
  `--remote-debugging-port=${cdpPort}`,
  '--remote-allow-origins=*',
  '--no-first-run',
  '--no-default-browser-check',
  '--disable-gpu',
  '--hide-scrollbars',
  '--window-size=1440,1000',
  `--user-data-dir=${process.cwd()}/debug/chrome-profile`,
  'about:blank',
], { stdio: 'ignore' });

async function waitEndpoint() {
  for (let i = 0; i < 60; i++) {
    try {
      const r = await fetch(`http://127.0.0.1:${cdpPort}/json/version`);
      if (r.ok) return;
    } catch (_) { /* 还没起来 */ }
    await sleep(250);
  }
  throw new Error('CDP 端点未就绪');
}

class CDP {
  constructor(url) {
    this.ws = new WebSocket(url);
    this.id = 0;
    this.pending = new Map();
    this.events = [];
    this.ws.addEventListener('message', (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        msg.error ? reject(new Error(JSON.stringify(msg.error))) : resolve(msg.result);
        return;
      }
      this.events.push(msg);
    });
  }
  ready() {
    return new Promise((resolve, reject) => {
      this.ws.addEventListener('open', () => resolve());
      this.ws.addEventListener('error', (e) => reject(new Error('WS 连接失败：' + e.message)));
    });
  }
  send(method, params = {}) {
    const id = ++this.id;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
      setTimeout(() => {
        if (this.pending.has(id)) {
          this.pending.delete(id);
          reject(new Error(`CDP 超时：${method}`));
        }
      }, 20000);
    });
  }
  close() { try { this.ws.close(); } catch (_) {} }
}

async function main() {
  await waitEndpoint();
  const list = await (await fetch(`http://127.0.0.1:${cdpPort}/json/list`)).json();
  const target = list.find((t) => t.type === 'page');
  if (!target) throw new Error('没有可用的 page target');

  const cdp = new CDP(target.webSocketDebuggerUrl);
  await cdp.ready();
  await cdp.send('Page.enable');
  await cdp.send('Runtime.enable');
  await cdp.send('Log.enable');

  const problems = [];
  const report = () => {
    for (const e of cdp.events) {
      if (e.method === 'Runtime.exceptionThrown') {
        problems.push({ kind: 'exception', text: e.params.exceptionDetails?.exception?.description || e.params.exceptionDetails?.text });
      }
      if (e.method === 'Runtime.consoleAPICalled' && e.params.type === 'error') {
        problems.push({ kind: 'console.error', text: e.params.args.map((a) => a.value ?? a.description).join(' ') });
      }
      if (e.method === 'Log.entryAdded' && e.params.entry.level === 'error') {
        problems.push({ kind: 'log.error', text: `${e.params.entry.source}: ${e.params.entry.text}` });
      }
    }
    cdp.events.length = 0;
  };

  async function shoot(name) {
    const { data } = await cdp.send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: true });
    writeFileSync(`${outDir}/${name}.png`, Buffer.from(data, 'base64'));
    return `${outDir}/${name}.png`;
  }

  async function evalJS(expr) {
    const r = await cdp.send('Runtime.evaluate', {
      expression: expr, awaitPromise: true, returnByValue: true,
    });
    if (r.exceptionDetails) {
      throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
    }
    return r.result?.value;
  }

  const shots = [];

  // 1) 登录页
  await cdp.send('Page.navigate', { url: base + '/' });
  await sleep(1200);
  report();
  shots.push(await shoot('01-login'));

  // 2) 登录（直接调接口，等价于表单提交，避免依赖输入框时序）
  const loginOk = await evalJS(`
    (async () => {
      const r = await fetch('/api/login', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email: ${JSON.stringify(email)}, password: ${JSON.stringify(password)} })
      });
      return r.status;
    })()
  `);
  if (loginOk !== 200) throw new Error('登录接口返回 ' + loginOk);

  // 注意：hash 变化不会重新加载文档，SPA 的 boot() 不会重跑。
  // 这里换一个带查询串的 URL 触发真正的整页加载，让 boot() 读取新 cookie。
  await cdp.send('Page.navigate', { url: `${base}/?r=${Date.now()}#overview` });
  await sleep(1800);
  report();
  shots.push(await shoot('02-overview'));

  // 3) 关键页面
  for (const [route, file] of [
    ['tasks', '03-tasks'],
    ['lists', '04-lists'],
    ['templates', '05-templates'],
    ['smtp', '06-smtp'],
    ['settings', '07-settings'],
    ['proxies', '08-proxies'],
    ['dkim', '09-dkim'],
    ['headers', '10-headers'],
    ['helo', '11-helo'],
    ['probes', '12-probes'],
    ['audit', '13-audit'],
  ]) {
    await evalJS(`location.hash = '#${route}'`);
    await sleep(900);
    report();
    shots.push(await shoot(file));
  }

  // 4) 页面结构自检：导航项、关键元素
  const structure = await evalJS(`
    JSON.stringify({
      nav: [...document.querySelectorAll('#nav a')].map(a => a.textContent),
      hasLogin: !document.querySelector('#login').hidden,
      hasShell: !document.querySelector('#shell').hidden,
      who: document.querySelector('#who')?.textContent,
      metrics: [...document.querySelectorAll('.metric .k')].map(e => e.textContent),
      tables: document.querySelectorAll('table').length,
      activeRoute: location.hash
    })
  `);

  report();
  writeFileSync(`${outDir}/console.json`, JSON.stringify(problems, null, 2), 'utf8');
  writeFileSync(`${outDir}/structure.json`, structure, 'utf8');
  console.log(JSON.stringify({ shots, problems: problems.length, structure: JSON.parse(structure) }, null, 2));
  cdp.close();
}

main()
  .catch((e) => { console.error('UI 调试失败：', e.message); process.exitCode = 1; })
  .finally(async () => { await sleep(300); chrome.kill(); });
