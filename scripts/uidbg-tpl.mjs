// 界面级验证：新建模板 → 填写 → 保存 → 列表刷新
import { writeFileSync, mkdirSync } from 'node:fs';
import { spawn } from 'node:child_process';
import { setTimeout as sleep } from 'node:timers/promises';

const base = process.argv[2] || 'http://127.0.0.1:18080';
const outDir = process.argv[3] || 'debug/shots-tpl';
const chromePath = process.argv[4] || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const email = process.env.XJ_ADMIN_EMAIL || 'admin@localhost';
const password = process.env.XJ_ADMIN_PASSWORD || 'XjTest2026!';
const port = 9339;
mkdirSync(outDir, { recursive: true });

const chrome = spawn(chromePath, ['--headless=new', `--remote-debugging-port=${port}`,
  '--remote-allow-origins=*', '--no-first-run', '--disable-gpu', '--hide-scrollbars',
  '--window-size=1440,1000', `--user-data-dir=${process.cwd()}/debug/chrome-tpl`, 'about:blank'], { stdio: 'ignore' });

class CDP {
  constructor(u) { this.ws = new WebSocket(u); this.id = 0; this.p = new Map();
    this.ws.addEventListener('message', (e) => { const m = JSON.parse(e.data);
      if (m.id && this.p.has(m.id)) { const { res, rej } = this.p.get(m.id); this.p.delete(m.id);
        m.error ? rej(new Error(JSON.stringify(m.error))) : res(m.result); } }); }
  ready() { return new Promise((r, j) => { this.ws.addEventListener('open', r); this.ws.addEventListener('error', () => j(new Error('ws'))); }); }
  send(method, params = {}) { const id = ++this.id;
    return new Promise((res, rej) => { this.p.set(id, { res, rej });
      this.ws.send(JSON.stringify({ id, method, params }));
      setTimeout(() => { if (this.p.delete(id)) rej(new Error('timeout ' + method)); }, 20000); }); }
}
const ev = async (cdp, expr) => (await cdp.send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true })).result?.value;

async function main() {
  for (let i = 0; i < 60; i++) { try { if ((await fetch(`http://127.0.0.1:${port}/json/version`)).ok) break; } catch (_) {} await sleep(250); }
  const list = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  const t = list.find((x) => x.type === 'page');
  const cdp = new CDP(t.webSocketDebuggerUrl);
  await cdp.ready();
  await cdp.send('Page.enable'); await cdp.send('Runtime.enable');

  await cdp.send('Page.navigate', { url: base + '/' });
  await sleep(900);
  await ev(cdp, `fetch('/api/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({email:${JSON.stringify(email)},password:${JSON.stringify(password)}})})`);
  await cdp.send('Page.navigate', { url: `${base}/?r=${Date.now()}#templates` });
  await sleep(1800);

  const before = await ev(cdp, `document.querySelectorAll('#view table tbody tr').length`);
  await ev(cdp, `document.getElementById('tp-new').click()`);
  await sleep(700);
  writeFileSync(`${outDir}/01-editor-open.png`, Buffer.from((await cdp.send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: true })).data, 'base64'));

  // 只填名称与正文，主题故意留空 —— 这是最容易失败的一条路径
  await ev(cdp, `(() => {
    document.getElementById('tp-name').value = '界面新建验证';
    document.getElementById('tp-text').value = '这是一封测试邮件，收件人 {to_email}，随机号 {random_number}';
    return true;
  })()`);
  await ev(cdp, `document.getElementById('tp-save').click()`);
  await sleep(1800);
  writeFileSync(`${outDir}/02-after-save.png`, Buffer.from((await cdp.send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: true })).data, 'base64'));

  const after = await ev(cdp, `document.querySelectorAll('#view table tbody tr').length`);
  const toastText = await ev(cdp, `(document.querySelector('.toast')||{}).textContent || ''`);
  const names = await ev(cdp, `[...document.querySelectorAll('#view table tbody tr')].map(tr=>tr.textContent.trim().slice(0,40))`);
  console.log(JSON.stringify({ before, after, toast: toastText, names: (names || []).slice(-3) }, null, 2));
  cdp.ws.close();
}
main().catch((e) => { console.error('失败', e.message); process.exitCode = 1; })
  .finally(async () => { await sleep(300); chrome.kill(); });
