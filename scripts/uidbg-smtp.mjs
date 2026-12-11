// 在 SMTP 管理页真实点击「测试」，截取自检结果面板。
// 用法：node scripts/uidbg-smtp.mjs <baseUrl> <outDir> [chromePath] [accountId]

import { writeFileSync, mkdirSync } from 'node:fs';
import { spawn } from 'node:child_process';
import { setTimeout as sleep } from 'node:timers/promises';

const base = process.argv[2] || 'http://127.0.0.1:18080';
const outDir = process.argv[3] || 'debug/shots';
const chromePath = process.argv[4] || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const accountId = process.argv[5] || '';
const email = process.env.XJ_ADMIN_EMAIL || 'admin@localhost';
const password = process.env.XJ_ADMIN_PASSWORD || 'Debug12345678';
const cdpPort = 9335;

mkdirSync(outDir, { recursive: true });

const chrome = spawn(chromePath, [
  '--headless=new', `--remote-debugging-port=${cdpPort}`, '--remote-allow-origins=*',
  '--no-first-run', '--no-default-browser-check', '--disable-gpu', '--hide-scrollbars',
  '--window-size=1440,1100', `--user-data-dir=${process.cwd()}/debug/chrome-smtp`, 'about:blank',
], { stdio: 'ignore' });

class CDP {
  constructor(url) {
    this.ws = new WebSocket(url); this.id = 0; this.pending = new Map();
    this.ws.addEventListener('message', (ev) => {
      const m = JSON.parse(ev.data);
      if (m.id && this.pending.has(m.id)) {
        const { resolve, reject } = this.pending.get(m.id); this.pending.delete(m.id);
        m.error ? reject(new Error(JSON.stringify(m.error))) : resolve(m.result);
      }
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
      setTimeout(() => { if (this.pending.delete(id)) reject(new Error('超时 ' + method)); }, 30000);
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
  const shoot = async (name, full = true) => {
    const { data } = await cdp.send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: full });
    writeFileSync(`${outDir}/${name}.png`, Buffer.from(data, 'base64'));
  };

  await cdp.send('Page.navigate', { url: base + '/' });
  await sleep(900);
  const st = await evalJS(`fetch('/api/login',{method:'POST',headers:{'Content-Type':'application/json'},
    body:JSON.stringify({email:${JSON.stringify(email)},password:${JSON.stringify(password)}})}).then(r=>r.status)`);
  if (st !== 200) throw new Error('登录失败 ' + st);

  await cdp.send('Page.navigate', { url: `${base}/?r=${Date.now()}#smtp` });
  await sleep(1600);
  await shoot('14-smtp-page');

  // 选择要测试的账户：优先用参数，否则用第一行
  const sel = await evalJS(`
    (() => {
      const btns = [...document.querySelectorAll('[data-test]')];
      if (!btns.length) return 'none';
      const pick = ${accountId ? `btns.find(b => b.dataset.test === ${JSON.stringify(accountId)}) || btns[0]` : 'btns[0]'};
      const id = pick.dataset.test;
      pick.click();
      return id;
    })()
  `);
  console.log('测试按钮账户 id =', sel);
  await sleep(7000); // 等自检完成（真实网络约 2~4 秒）
  const panel = await evalJS(`
    (() => {
      const t = document.querySelector('#smtp-test table');
      if (!t) return 'no-panel';
      return [...t.querySelectorAll('tbody tr')].map(tr =>
        [...tr.children].map(td => td.textContent.trim()).join(' | ')).join('\\n');
    })()
  `);
  await shoot('15-smtp-selftest');
  console.log(panel);
  cdp.close();
}

main()
  .catch((e) => { console.error('失败：', e.message); process.exitCode = 1; })
  .finally(async () => { await sleep(300); chrome.kill(); });
