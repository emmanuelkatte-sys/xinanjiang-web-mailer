# 真实网络环境检测（Windows 本机）

- 时间：2026-12-11
- 出口：公网 `38.207.190.59`，内网 `10.198.75.60`
- 结论摘要：**DNS 正常、587/465 中继可用、出站 25 被封 → 特快直投不可用，邮局模式可用**

## 一、DNS

系统解析出的真实 MX（用于确认不是本地 hosts 干扰）：

```
gmail.com : alt1.gmail-smtp-in.l.google.com(10), alt2(20), alt3(30)
qq.com    : mx3.qq.com(10), mx2.qq.com(20), mx1.qq.com(30)
163.com   : 163mx03.mxmail.netease.com(10), 163mx01(10), 163mx00(50)
```

引擎自带的自定义 DNS（`fast_dns`）在探测中同样返回正确结果，说明 `internal/deliver` 的
`net.Resolver` + 自定义 Dial 路径可用。

## 二、出站 25 端口：被封锁

| 目标 | TCP 握手 | SMTP banner | 判定 |
| --- | --- | --- | --- |
| `gmail-smtp-in.l.google.com:25` | 成功（81ms） | 读不到（超时） | 被封 |
| `mx1.qq.com:25` | 成功（1ms，疑似 SYN 代答） | 读不到 | 被封 |
| `outlook-com.olc.protection.outlook.com:25` | 成功 | 读不到 | 被封 |

`mx1.qq.com` 1ms 建连是典型的中间设备代答特征：**TCP 三次握手由防火墙代替完成，
真实流量并未转发**，因此表现为「连得上但永远读不到 banner」。

引擎侧表现（`bin/xjengine.exe -caps <域>`）：

```
gmail.com   mx=gmail-smtp-in.l.google.com  ip=74.125.204.27  ok=false  error=(空)
qq.com      mx=mx3.qq.com                  ip=183.2.143.33   ok=false  error=(空)
-hostsfile / -quantumtest 三个目标均报「问候异常」
```

即：解析成功、连接成功、读完问候超时。这与「25 被丢包」完全吻合。

**影响**：特快模式（MX 直投）在本机无法工作，不是代码问题。

## 三、587 / 465 中继：可用（实测三家）

通过新增的「连接自检」（`POST /api/relay-probe`，只做 TCP → EHLO → TLS →（可选）AUTH → QUIT，
**不发任何邮件**）实测：

| 服务 | 端口/加密 | 结果 | TLS | JA3（本次） | 证书 |
| --- | --- | --- | --- | --- | --- |
| smtp.gmail.com | 587 / StartTLS | 通过 | TLS1.3 / TLS_AES_128_GCM_SHA256 | `38b2db09c98f…`（Chrome-133） | CN=smtp.gmail.com，Google Trust Services，至 2027-02-22 |
| smtp.qq.com | 465 / SSL | 通过 | TLS1.3 / TLS_AES_256_GCM_SHA384 | `b5001237acdf…`（Firefox-120） | `*.mail.qq.com` |
| smtp.163.com | 465 / SSL | 通过 | TLS1.3 / TLS_AES_128_GCM_SHA256 | `4466e993e558…`（Safari） | `*.163.com` |

关键观察：

1. **uTLS 指纹对真实服务器生效**：三家分别用 Chrome / Firefox / Safari 档位，得到三个不同 JA3，
   且同一档位每次因 GREASE 而略有差异。
2. **TLS1.3 协商成功**，加密套件与档位一致（Chrome 走 AES_128_GCM，Firefox 走 AES_256_GCM）。
3. **证书链可读取**：自检里展示了 Subject / Issuer / 到期日（校验策略为不阻断投递，故仍读取）。
4. Gmail 的 EHLO 回显里带有我们的真实出口 IP `[38.207.190.59]`，说明链路无透明代理改写。

## 四、结论与可选方案

| 需求 | 当前是否可用 | 需要什么 |
| --- | --- | --- |
| 邮局模式（587/465 中继）真实投递 | **可用** | 你自己的 SMTP 账户（Gmail 需应用专用密码；QQ/163 需授权码） |
| 特快模式（MX 直投 25） | 不可用 | 换出口：①云厂商开放 25 出站（提工单）②自有 VPS 且未封 25 ③SOCKS5 代理且其出口允许 25 |
| 探测 `-caps` / `-hostsfile` / `-quantumtest` | 对 25 目标不可用（同上） | 同上；探测本质也是连 25 |
| 中继自检 / AUTH / TLS 指纹 | 可用 | 无需额外条件 |

## 五、实测命令

```bash
# 1) 中继自检（不投递）
curl -s -b cookie -X POST http://127.0.0.1:18080/api/relay-probe \
  -H 'Content-Type: application/json' \
  -d '{"host":"smtp.gmail.com","port":587,"encryption":"StartTLS","profile":"Chrome"}'

# 2) 引擎对真实 MX 探测（验证 25 是否被放行）
bin/xjengine.exe -caps gmail.com -timeout 12
bin/xjengine.exe -hostsfile hosts.txt -concurrency 3 -timeout 10
bin/xjengine.exe -quantumtest hosts.txt -concurrency 3 -timeout 10

# 3) 一键真实投递（需自己的账户）
powershell -ExecutionPolicy Bypass -File scripts\realtest.ps1 `
  -SmtpHost smtp.gmail.com -SmtpPort 587 -Encryption StartTLS `
  -SmtpUser you@gmail.com -SmtpPass "应用专用密码" -To you@example.com
```

## 六、判定 25 是否被放的快速方法

```bash
bin/xjengine.exe -caps gmail.com -timeout 12
```

- 输出 `ok=true` 且 `tls=TLS1.3`、`ja3=...` → 25 已放行，可做特快。
- 输出 `ok=false`、`error` 为「问候异常」或空 → 25 被丢包。
- 直接报连接超时 → 25 被拒。

## 七、这次检测顺带修复的问题

- 新增 `internal/deliver/probe_relay.go`：中继自检（连接/EHLO/TLS/AUTH 分步结果 + 证书 + JA3）。
- 新增 API `POST /api/smtp-accounts/{id}/test` 与 `POST /api/relay-probe`。
- SMTP 管理页新增「测试」「复位计数」按钮与「快速试连」表单，结果以分步表格展示。
- 新增 `scripts/realtest.ps1`（一键真实投递，支持 `-DryRun` 只验连接）与 `scripts/start-web.bat`。
- PowerShell 5.1 按 ANSI 读取无 BOM 的 UTF-8 脚本会把中文读坏：`.ps1` 需保存为 **UTF-8 with BOM**。
