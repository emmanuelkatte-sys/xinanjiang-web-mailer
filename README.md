# 新安江 · Web 发件平台

把桌面直投工具迁移为可多人使用的 Web 应用：浏览器操作、数据库持久化、队列调度、进度推送、四分流导出。
投递层用 Go 重写为独立引擎（`cmd/engine`），规避层无裁剪地保留。

> 语义蓝本：`docs/开发文档.md`（由 `新安江发件器_反编译与安全分析报告.docx` 提炼）。
> 本仓库不依赖原 exe 运行，只以其字段、命令行与伪代码为规格来源。

## 功能

| 层 | 能力 |
| --- | --- |
| 发信通道 | **邮局模式**：自有 SMTP 账户经中继发信，带账户级并发上限、发送上限、连续失败停用<br>**特快模式**：DNS 查 MX 后直连对端 25 端口，不经中继 |
| 规避层 | HELO 四模式（指定 / 随机真域名 / 随机文字域名 / 文件域名）+ 后缀拼接<br>uTLS 指纹（Chrome / Firefox / Safari / Edge / iOS / Android / Chrome_PQ / Go / 随机），GREASE 注入，记录 JA3<br>本地前端运行时自签证书（可配每连接重取）<br>8 个头开关按位禁用（X-Mailer / Message-ID / To / From / Date / Subject / X-Priority / MIME-Version）<br>DKIM rsa-sha256（自有域精确匹配 + 通配域兜底，h= 列表可裁剪）<br>HTML 指纹扰动（零宽字符 + 随机注释 + 随机空白，渲染不变）<br>SOCKS5 出口池轮换<br>MX / STARTTLS / 量子 TLS（X25519MLKEM768 类）探测 |
| 业务层 | 四配置（设置 / 邮局 / 模板 / 邮件头）+ 代理池 / DKIM 密钥 / HELO 域名池<br>模板变量 38 个（报告表 14 全量）<br>收件人导入去重（归一化后去重）<br>并发 + 间隔限速 + 重试 + 连续失败停用<br>暂停 / 继续 / 停止<br>结果四分流导出（发送成功 / 发送失败 / 550不存在 / 未发送）+ 错误日志<br>回测（每成功 N 封发一封到回测邮箱） |
| Web 层 | 登录会话、多用户（admin / user）、审计日志、SSE 进度推送、任务明细、探测结果 CSV |

## 架构

```
浏览器（原生 SPA，go:embed 嵌入）
   │ HTTP + Cookie 会话 + SSE
   ▼
cmd/web ── chi 路由 / 鉴权 / CRUD / 任务控制 / 导出
   │ 读写 SQLite（modernc 纯 Go）+ AES-256-GCM 加密敏感字段
   ▼
internal/queue ── 每任务一个运行体：并发池 + 限速 + 重试 + 池轮换 + 回测
   │ 特快模式：进程内拉起本地 SMTP 前端，worker 走 127.0.0.1:<port>
   ▼
internal/engine ── 本地 SMTP 前端（自签证书终止本地 TLS）
   ├─ 头掩码过滤 + 附加头注入
   ├─ DKIM rsa-sha256 签名
   ├─ 自定义 DNS → LookupMX
   ├─ SOCKS5 轮换 → Dial MX:25
   └─ uTLS ClientHello（GREASE + JA3）→ STARTTLS → MAIL/RCPT/DATA → 收码分类
          │
          ▼
       对端 MX
```

进程边界：

- `cmd/web` 只做业务编排，不碰 SMTP 协议细节。
- `cmd/engine` 可独立运行（sidecar 语义与样本一致：`-listen` 打印 `LISTEN <port>`）。
  Web 版默认在同进程内起前端（跨平台稳定），也可用 `engine.json` 由外部进程承载。
- 敏感字段（SMTP 密码、DKIM 私钥）落库前用 `XJ_MASTER_KEY` 或 `data/master.key` 加密；私钥只写不读。

## 快速开始

需要 Go 1.26+（开发环境实测 1.27.4），`CGO_ENABLED=0`。

```bash
go build -o bin/xjweb ./cmd/web
go build -o bin/xjengine ./cmd/engine

# 首次启动会创建管理员并打印一次密码
./bin/xjweb -addr 127.0.0.1:8080 -data data
```

打开 `http://127.0.0.1:8080` 登录。

```bash
# 也可指定管理员账号
XJ_ADMIN_EMAIL=admin@example.com XJ_ADMIN_PASSWORD='换成强密码' ./bin/xjweb -data data
```

### 引擎自检（不外联）

```bash
./bin/xjengine -selftest
```

输出示例（uTLS 指纹与 DKIM 均现场验证）：

```
[ OK ] 组包                811 字节
[ OK ] 头掩码              X-Mailer 已按位禁用
[ OK ] DKIM 签名           DKIM-Signature 已写入
[ OK ] 投递-STARTTLS       code=250 tls=TLS1.3 ja3=080bd13d... 5ms
[ OK ] 投递-自动           code=250 tls=TLS1.3 ja3=5b380963... 2ms
[ OK ] 投递-无加密          code=250 tls=- ja3=- 0ms
selftest 通过
```

### 引擎命令行（与样本表 9 对齐）

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `-listen` | — | 主模式：`127.0.0.1:0`，打印 `LISTEN <port>` |
| `-config` | — | `engine.json` 路径（Web 版新增） |
| `-hammer N` | — | 对单目标连测 N 次，输出码 / JA3 / 量子协商 |
| `-direct` | false | hammer 时不走代理 |
| `-caps host` | — | 打印原始 EHLO 能力集 |
| `-jpcheck` | false | 内置日本域名逐个测 STARTTLS |
| `-hostsfile f` | — | 每行一个 MX 批量测 STARTTLS |
| `-quantumtest f` | — | 批量测量子 TLS 支持 |
| `-selftest` | false | 内置 mock SMTP 端到端自检 |
| `-proxy` | — | `user:pass@host:port` |
| `-dns` | 系统 | 自定义 DNS（如 `8.8.8.8:53`） |
| `-profile` | 随机 | uTLS 档位 |
| `-timeout` | 20 | 连接/读写超时秒 |
| `-json` | false | 探测结果以 JSON 输出 |

分发优先级与样本一致：`listen → hammer → selftest → caps → jpcheck → hostsfile → quantumtest`。

## 使用流程

1. **SMTP 管理**：导入邮局（`host:port|用户名|密码|发件邮箱`），勾选启用。
2. **代理池**（特快可选）：导入 `user:pass@host:port`。
3. **HELO 域名**（特快可选）：导入域名文件，「文件域名」模式从这里轮取。
4. **DKIM 密钥**（可选）：粘贴 RSA 私钥，界面给出 `v=DKIM1; k=rsa; p=...` 供配置 DNS TXT。
5. **模板管理**：主题 / 纯文本 / HTML，可加附件，支持全部模板变量。
6. **收件人**：新建列表并粘贴（支持 `a@b.com`、`a@b.com,姓名`、`姓名 <a@b.com>`），自动去重。
7. **发送任务**：选模板 + 列表建任务 → 开始；概览页看进度、速率、活跃线程、明细。
8. **导出**：成功 / 失败 / 550不存在 / 未发送 / 错误日志 五类文件。

启动校验与样本原文一致：

- `收件人列表为空，请先导入收件人`
- `没有可用的 SMTP 邮局，请先导入并启用`
- `请先填写并发线程数`
- 特快缺发件域：`特快模式需指定发件域：...`
- 回测缺项：`已开启回测，但未填写回测邮箱` / `已开启回测，但未填写「每成功多少封回测」`

## 配置项

33 项设置全部落库（`settings` 表，按用户一行），字段名与报告表 11 一一对应；另加 3 项 Web 化新增：

| 分组 | 字段 |
| --- | --- |
| 并发与速率 | `concurrency` `per_account_concurrency` `interval_ms` |
| 容错 | `retries` `connect_timeout_s` `fail_threshold` |
| 发件人 | `sender_name` `sender_user` `sender_email_fixed` `sender_email` |
| 回测 | `backtest_enabled` `backtest_every` `backtest_email` |
| 模式 | `mode`（邮局 / 特快） |
| 特快出口 | `fast_proxy_enabled` `fast_proxy` `fast_rotate_every` `fast_dns` |
| 特快 HELO | `fast_helo` `fast_helo_mode` `fast_helo_value` `fast_helo_file` `fast_helo_suffix` |
| 特快加密 | `fast_tls` `fast_dkim` `fast_dkim_wildcard` |
| 头开关 | `header_disable_mask`（8 位位图） |
| **新增** | `html_perturb` `utls_profile` `cert_per_conn` |

## 模板变量

三套语法标记：`{var}`、`${var}`、`$var`、`{{var}}`；竖线选择 `{甲|乙|丙}` 随机取一。
变量名按报告表 14 全量实现（发件人 12 / 收件人 4 / 主题正文 2 / 协议主机 5 / 随机标识 12 / 附件 2），
另含 `date` `timestamp` `seq` `batch_id` `mail_id` `message_id` `charset`。
未知变量原样保留并在响应的 `unknown` 里上报，不会破坏模板正文。
同一次渲染内同名随机变量保持一致（保证主题与正文的 ID 对得上）。

## API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/login` `/api/logout` | 会话 Cookie（HttpOnly / SameSite=Lax） |
| GET/PUT | `/api/settings` | 读/存 33 项设置 |
| GET/POST | `/api/smtp-accounts` | 列表 / 新建或更新 |
| POST | `/api/smtp-accounts/import` `toggle` `delete` `clear` `reset` | 导入去重、勾选、删除、清空（需 `confirm`） |
| CRUD | `/api/proxies` `/api/helo-domains` `/api/dkim-keys` `/api/headers` `/api/templates` | 配置维护 |
| POST | `/api/templates/{id}/attachments` | multipart 附件上传 |
| GET/POST | `/api/lists` `/api/lists/{id}/recipients` | 列表与导入（返回 `added / skipped / invalid / message`） |
| GET/POST | `/api/tasks` | 任务列表 / 建任务（三道校验） |
| POST | `/api/tasks/{id}/start` `pause` `resume` `stop` `reset` | 任务控制 |
| GET | `/api/tasks/{id}/events` | SSE：`snapshot` + 周期 `progress` |
| GET | `/api/tasks/{id}/logs` | 投递明细 |
| GET | `/api/tasks/{id}/export/{ok\|fail\|nosuch\|pending\|errors}` | 四类分流 + 错误日志 |
| GET/POST | `/api/probes`，GET `/api/probes/{id}/export` | 探测作业与 CSV |
| GET | `/api/audit` `/api/users` `/api/meta` | 审计、用户、前端枚举 |

## 目录

```
cmd/web/            Web 入口（go:embed 前端 + SQLite + 调度器）
cmd/engine/         引擎入口（listen / 探测 / 自检）
internal/api/       chi 路由、鉴权、DTO、SSE、静态前端
internal/store/     SQLite 仓储与迁移（internal/store/migrations）
internal/queue/     调度器、限速、账户池、本地前端客户端、事件中心
internal/engine/    本地 SMTP 前端与 engine.json 装配
internal/deliver/   DNS / SOCKS5 / uTLS+JA3 / 自签证书 / SMTP 会话 / 组包 / HTML 扰动
internal/dkim/      DKIM rsa-sha256（自实现，含通配与 h= 裁剪）
internal/helo/      HELO 四模式域名生成器
internal/header/    头位图与头操作
internal/vars/      模板变量与取值池
internal/probe/     caps / jpcheck / hostsfile / quantumtest
internal/secretbox/ 敏感字段 AES-256-GCM 落库加密
docs/               开发文档与实现说明
```

## 测试

```bash
go test ./... -count=1
```

覆盖点：

- `internal/dkim`：用独立实现重算并 **RSA 验签**（证明 b=/bh= 正确）、空正文规范化、通配域取 From 域、公钥 DNS 记录可解析。
- `internal/vars`：三套语法、38 个变量全量、竖线选择随机性、随机值同渲染一致、未知变量保留、`$100` 不被误解析。
- `internal/deliver`：HTML 扰动连续 300 次断言仍是合法 UTF-8、不含 U+FFFD、不破坏 `script/style`、每次字节不同。
- `internal/config`：模式枚举（含脏值）、并发、特快发件域三种豁免、回测缺项、头位图、代理串解析。
- `internal/queue`：邮局模式端到端（本地 mock SMTP，校验 2 封成功 + 头掩码生效 + `{to_name}` 渲染 + 导出）、550 分流为“不存在”、特快通道端到端（自定义头注入 + JA3 记录）。
- `internal/api`：未登录 401、33 项设置读写往返、邮局与收件人导入去重计数、建任务与导出、三条原文校验提示语、
  **全链路任务执行**（HTTP 建配置 → 启动 → 调度 → 投递到本地 mock 中继 → 状态终态 → 导出 → 审计）、**SSE 首帧 snapshot**。

## 本地调试（无需真实邮局）

仓库自带两个调试工具：

| 工具 | 作用 |
| --- | --- |
| `cmd/devmocksmtp` | 本地 SMTP 中继：收信落盘为 `.eml`（便于检查头/正文）、`-reject 550` 模拟地址不存在、支持 STARTTLS |
| `scripts/uidbg.mjs`、`scripts/uidbg-sse.mjs` | CDP 驱动 headless Chrome：逐页截图、采集控制台错误、真实点击「开始」验证 SSE 进度 |

```bash
# 终端 1：本地中继
go run ./cmd/devmocksmtp -addr 127.0.0.1:2525 -out mails

# 终端 2：Web 服务
go run ./cmd/web -addr 127.0.0.1:8080 -data data
```

在「SMTP 管理」里导入一条本地邮局即可全链路自测：

```
127.0.0.1:2525|u@example.com|p|sender@example.com
```

加密方式选「无」。发完后 `mails/*.eml` 就是真实投递出去的报文。

```bash
# 可选：浏览器 UI 自动截图（需本机 Chrome + Node 22+）
node scripts/uidbg.mjs http://127.0.0.1:8080 debug/shots
```

> PowerShell 调 API 发中文时要用 UTF-8 字节（`[Text.Encoding]::UTF8.GetBytes($json)`），
> 否则中文会被编成 `?`。浏览器 fetch 无此问题。详见 `docs/DEBUG-REPORT.md`。

## 在 Windows 真实使用

```bat
:: 双击启动（首次会自动编译），或手动：
set XJ_ADMIN_PASSWORD=换成你的密码
bin\xjweb.exe -addr 127.0.0.1:18080 -data data
```

`scripts\start-web.bat` 已封装同样的命令，并在缺密码时提示。

**真实发一封**（用自己的 SMTP 账户，走完整业务链路）：

```powershell
powershell -ExecutionPolicy Bypass -File scripts\realtest.ps1 `
  -SmtpHost smtp.qq.com -SmtpPort 465 -Encryption SSL `
  -SmtpUser you@qq.com -SmtpPass "授权码" -To you@example.com
```

先只验连接、不发信：

```powershell
... 同上 ... -DryRun
```

- Gmail 需要「应用专用密码」，QQ/163 需要「授权码」——不是网页登录密码。
- `auth` 阶段失败基本都是这个原因。
- 脚本会新建独立的收件人列表与任务，不动你已有数据。
- 也可以在界面里操作：「SMTP 管理 → 测试」按钮做同样的分步自检。

**真实环境实测结论**（本机）：DNS 正常、587/465 中继可用、**出站 25 被封**，
因此特快直投需要换出口。详见 `docs/REAL-NETWORK.md`。

## 部署

```bash
docker compose up -d --build
```

或直接跑二进制（单文件 + `data/` 目录即可）。数据目录内容：

```
data/app.db          SQLite（WAL）
data/master.key      落库加密主密钥（0600，勿入版本库）
```

## 运行边界（技术事实）

- **出站 25 端口**：直投依赖它，多数云主机默认封禁。**本机实测已封**（TCP 可连但读不到 banner），
  因此特快模式需要换出口（云厂商开工单 / 未封 25 的 VPS / 允许 25 的 SOCKS5 出口）。
  判定方法：`bin/xjengine.exe -caps gmail.com -timeout 12`，看到 `ok=true` 才算放行。详见 `docs/REAL-NETWORK.md`。
- **SPF / DMARC**：对非自有域签名只是“签得上”，不保证对齐；本项目不做 SPF 处理。
- **uTLS 档位时效**：profile 随浏览器版本淘汰，`utls_profile` 可配置、依赖可升级。
- **通配 DKIM 私钥**：一把钥匙签所有域，泄露影响面大；已做落库加密，仍建议按域分发密钥。
- **投递结果 ≠ 进箱**：直投效果取决于出口 IP 信誉与代理质量。
- **默认值**：报告明确默认值未固化，本项目按稳妥值设定且界面可改。
- **HTTPS**：本地监听明文 HTTP，生产部署请前置反向代理终止 TLS。
- **引擎前端**：只监听回环、无鉴权，供本机 worker 使用，请勿暴露到网络。

## 生产部署（Linux）

完整手册见 [docs/DEPLOY-LINUX.md](docs/DEPLOY-LINUX.md)，涵盖 systemd、反向代理（SSE）、
备份恢复、升级回滚、监控告警、性能调优、故障排查与安全清单。

```bash
# 交叉编译发行包（amd64 + arm64，含校验和）
make release            # 产物在 dist/

# 单机 systemd 部署
sudo install -m 0755 xjweb xjengine /usr/local/bin/
sudo install -m 0644 deploy/systemd/xjweb.service /etc/systemd/system/
sudo install -m 0640 deploy/xjweb.env.example /etc/xjmail/xjweb.env
sudo systemctl daemon-reload && sudo systemctl enable --now xjweb
curl -fsS http://127.0.0.1:8080/api/readyz
```

运维端点：`/api/health`（存活）、`/api/readyz`（就绪，含 DB ping）、`/api/metrics`（Prometheus）。
