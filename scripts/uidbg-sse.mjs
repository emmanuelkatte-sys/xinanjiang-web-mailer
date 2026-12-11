// UI 交互调试：在概览页点击「开始」，验证 SSE 实时进度（进度条 / 速率 / 活跃线程）。
//
// 用法：node scripts/uidbg-sse.mjs <baseUrl> <outDir> [chromePath]
// 前置：已有一个“空闲”状态的任务（脚本会选中最新的那个）。

import { writeFileSync, mkdirSync } from 'node:fs';
import { spawn } from 'node:child_process';
import { setTimeout as sleep } from 'node:timers/promises';

const base = process.argv[2] || 'http://127.0.0.1:18080';
const outDir = process.argv[3] || 'debug/shots';
const chromePath = process.argv[4] || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const email = process.env.XJ_ADMIN_EMAIL || 'admin@localhost';
const password = process.env.XJ_ADMIN_PASSWORD || 'Debug12345678';
const cdpPort = 9334;

mkdirSync(outDir, { recursive: true });

const chrome = spawn(chromePath, [
  '--headless=new', `--remote-debugging-port=${cdpPort}`, '--remote-allow-origins=*',
  '--no-first-run', '--no-default-browser-check', '--disable-gpu', '--hide-scrollbars',
  '--window-size=1440,900', `--user-data-dir=${process.cwd()}/debug/chrome-sse`, 'about:blank',
], { stdio: 'ignore' });

class CDP {
  constructor(url) {
    this.ws = new WebSocket(url); this.id = 0; this.pending = new Map(); this.events = [];
    this.ws.addEventListener('message', (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && this.pending.has(m.id)) {
        const { resolve, reject } = this.pending.get(m.id); this.pending.delete(m.id);
        m.error ? reject(new Error(JSON.stringify(m.error))) : resolve(m.result);
        return;
      }
      this.events.push(m);
    });
  }
  ready() {
    return new Promise((res, rej) => {
      this.ws.addEventListener('open', () => res());
      this.ws.addEventListener('error', (e) => rej(new Error('WS: ' + e.message)));
    });
  }
  send(method, params = {}) {
    const id = ++this.id;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
      setTimeout(() => { if (this.pending.delete(id)) reject(new Error('超时 ' + method)); }, 20000);
    });
  }
  close() { try { this.ws.close(); } catch (_) {} }
}

async function main() {
  for (let i = 0; i < 60; i++) {
    try { if ((await fetch(`http://127.0.0.1:${cdpPort}/json/version`)).ok) break; } catch (_) {}
    await sleep(250);
  }
  const list = await (await fetch(`http://127.0.0.1:${cdpPort}/json/list`)).json();
  const target = list.find((t) => t.type === 'page');
  const cdp = new CDP(target.webSocketDebuggerUrl);
  await cdp.ready();
  await cdp.send('Page.enable');
  await cdp.send('Runtime.enable');

  const evalJS = async (expr) => {
    const r = await cdp.send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
    return r.result?.value;
  };
  const shoot = async (name) => {
    const { data } = await cdp.send('Page.captureScreenshot', { format: 'png' });
    writeFileSync(`${outDir}/${name}.png`, Buffer.from(data, 'base64'));
  };
  const readMetrics = () => evalJS(`
    JSON.stringify({
      state: document.querySelector('#view .badge')?.textContent,
      bar: document.querySelector('#view .bar > i')?.style.width,
      progress: document.querySelector('#view .hint')?.textContent,
      metrics: Object.fromEntries([...document.querySelectorAll('.metric')].map(m =>
        [m.querySelector('.k').textContent, m.querySelector('.v').textContent.trim()]))
    })
  `);

  // 登录并整页加载
  await cdp.send('Page.navigate', { url: base + '/' });
  await sleep(1000);
  const status = await evalJS(`
    fetch('/api/login', {method:'POST', headers:{'Content-Type':'application/json'},
      body: JSON.stringify({email: ${JSON.stringify(email)}, password: ${JSON.stringify(password)}})})
      .then(r => r.status)
  `);
  if (status !== 200) throw new Error('登录失败 ' + status);

  await cdp.send('Page.navigate', { url: `${base}/?r=${Date.now()}#overview` });
  await sleep(1500);

  const before = JSON.parse(await readMetrics());
  await shoot('sse-1-before');

  // 真实点击「开始」
  const clicked = await evalJS(`
    (() => { const b = document.querySelector('#btn-start'); if (!b) return 'no-button'; b.click(); return 'clicked'; })()
  `);
  if (clicked !== 'clicked') throw new Error('未找到开始按钮：' + clicked);

  const samples = [];
  for (let i = 0; i < 4; i++) {
    await sleep(900);
    samples.push(JSON.parse(await readMetrics()));
    if (i === 1) await shoot('sse-2-running');
  }
  await sleep(2500);
  samples.push(JSON.parse(await readMetrics()));
  await shoot('sse-3-done');

  const out = { before, clicked, samples };
  writeFileSync(`${outDir}/sse-trace.json`, JSON.stringify(out, null, 2), 'utf8');
  console.log(JSON.stringify(out, null, 2));
  cdp.close();
}

main()
  .catch((e) => { console.error('SSE UI 调试失败：', e.message); process.exitCode = 1; })
  .finally(async () => { await sleep(300); chrome.kill(); });
