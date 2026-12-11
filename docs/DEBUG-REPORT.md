# Windows 本机调试验证报告

- 日期：2026-12-11
- 环境：Windows / Go 1.27.4 / `CGO_ENABLED=0` / Chrome（headless 驱动）
- 形态：`bin/xjweb.exe`（Web 服务）+ `bin/devmocksmtp.exe`（本地 SMTP 中继）
- 目标：在无真实邮局、不触外网的前提下，把「配置 → 导入 → 建任务 → 投递 → 导出 → 审计」整条链路跑通，并检查浏览器 UI。

## 一、验证矩阵

| # | 场景 | 方法 | 结果 |
| --- | --- | --- | --- |
| 1 | 服务启动 / 首启建管理员 | `xjweb -addr 127.0.0.1:18080 -data debug\data` | 通过，密码一次性打印 |
| 2 | 登录会话 | `POST /api/login` → `GET /api/me` | 通过，Cookie 会话生效 |
| 3 | 33 项设置读写 | `GET/PUT /api/settings` | 通过，中文枚举往返一致 |
| 4 | 邮局导入去重 | `POST /api/smtp-accounts/import` | 通过（同主机+用户名只留一条） |
| 5 | 收件人导入去重 + 姓名 | `POST /api/lists/{id}/recipients` | 通过（重复 1、无效 1 均计数） |
| 6 | 模板 + 变量渲染 | 3 个收件人各发一封，解码 `base64` 正文 | 通过（`{to_name}`/`{seq}`/`{batch_id}`/`{random_id}` 全部替换） |
| 7 | 头掩码（bit0 + bit4） | 检查落盘 `.eml` | 通过（`X-Mailer`、`Date` 消失，`Subject`/`Message-ID` 保留） |
| 8 | HTML 指纹扰动 | 解码 HTML 部分 | 通过（随机注释 + 零宽字符，中文无乱码） |
| 9 | 投递结果 | 本地 mock 中继回 250 | 通过（3/3，明细含 MX/耗时） |
| 10 | SSE 实时进度 | 浏览器点「开始」，采样 5 帧 | 通过（0%→25%→50%→100%，速率与成功数实时跳变） |
| 11 | 任务复位重跑 | `POST /api/tasks/{id}/reset` | 通过（崩溃遗留的“发送中”正确回到“待发”） |
| 12 | 探测 `-caps` | 指向本地中继 `127.0.0.1:2525` | 通过（220 + 能力集，1ms） |
| 13 | 特快失败分类 | DNS 指向不存在的 `127.0.0.1:59999` | 通过（stage=dns、451、记失败、进程存活） |
| 14 | 非法模式防御 | `mode="??"` 建任务 | 通过（400「发件模式取值非法」） |
| 15 | 前端 13 个页面 | headless Chrome 逐页截图 + 控制台采集 | 通过（仅首次未登录 401 一条预期噪音） |

## 二、发现并修复的问题

### 1. 非法 `mode` 导致空指针崩进程（严重）

- 现象：邮局模式任务启动后进程直接退出，`Set-Cookie`/导航全断。
- 复现：设置里 `mode` 为脏值（调试脚本按非 UTF-8 发送中文，落库成 `??`）。
- 根因：`run()` 只在 `mode == 特快` 时创建本地前端，`process()` 却按「非邮局即特快」走 `r.local.Send`，`local` 为 nil。
- 修复：
  - `config.Settings.Validate()` 增加模式枚举校验（空值/脏值直接拒绝，提示原文风格）；
  - `process()` 增加 `local == nil` 兜底，记失败而不是解引用；
  - worker goroutine 包 `recover`，单封异常不再带崩进程。

### 2. HTML 扰动切裂 UTF-8 中文（乱码）

- 现象：正文出现 `发�自`。
- 根因：`PerturbHTML` 按字节遍历，在中文多字节序列中间插入了零宽字符。
- 修复：改为按 rune 遍历，插入点永远在字符边界。
- 回归测试：`internal/deliver/perturb_test.go` 连续 300 次断言 `utf8.ValidString` 且不含 U+FFFD。

### 3. HTML 扰动污染 `<script>` / `<style>`

- 现象：脚本里出现 `v\ufeffar a="x"`，会破坏 JS 语义；样式值同理。
- 根因：文本节点分支没有判断是否处于 `script/style` 内部。
- 修复：`script/style` 内不插入任何字符；测试断言脚本与样式原文完整。

### 4. `{to_name}` 恒为空

- 现象：模板里写 `{to_name}` 渲染为空，尽管导入时填了姓名。
- 根因：`task_items` 只快照了邮箱，姓名没有进入任务。
- 修复：迁移 `0002_task_item_recipient_name.sql` 增加 `rcpt_name`；建任务时从 `recipients` 取姓名并快照；变量上下文注入 `ToName`。
- 验证：`张三 / 李四 / 王五` 三封信正文均正确。

### 5. 登录页与主界面同时显示（CSS）

- 现象：登录后页面上下各有一块界面。
- 根因：`.login-wrap { display: flex }` 覆盖了 `[hidden]` 的 UA 级 `display: none`。
- 修复：`[hidden] { display: none !important; }`。

### 6. 进度文字不随 SSE 更新

- 现象：进度条 100%，文字仍停在「总进度 25%（已处理 1/4）」。
- 根因：`applyCounters` 只更新了进度条宽度与指标卡，没更新提示文本。
- 修复：给提示行加 `id="progress-hint"`，随每次事件重写。

### 7. 「活跃线程」把排队也算进去

- 现象：并发设为 1，界面显示活跃线程 2。
- 根因：计数加在 goroutine 入口，包含等待限速的封。
- 修复：计数移到限速通过之后，只统计真正在建连投递中的封。

### 8. 探活期 `401` 噪音（预期，不修）

- 首次打开页面 `boot()` 会请求 `/api/me`，未登录返回 401，浏览器控制台记一条 network error。
- 属于正常的登录态探测，功能无影响；如要消除需改为“先探测健康检查接口”，得不偿失。

## 三、附带改进

- 新增 `cmd/devmocksmtp`：本地 SMTP 中继，落盘 `.eml`、可 `-reject 550` 模拟地址不存在、支持 STARTTLS。
- 新增 `scripts/uidbg.mjs`、`scripts/uidbg-sse.mjs`：CDP 驱动 headless Chrome，逐页截图 + 控制台错误采集 + 真实点击验证。
- DNS 解析失败的错误文本补上「上游 <server>」，避免与 Go resolver 自带文本混淆。
- 新增单测：`internal/config/config_test.go`（模式/并发/特快发件域/回测/位图/代理解析）、`internal/deliver/perturb_test.go`。

## 四、调试期环境注意事项

1. **PowerShell 发中文要用字节**：`Invoke-RestMethod -Body $str` 默认按 ISO-8859-1 编码，中文会变 `?`。
   正确写法：`[System.Text.Encoding]::UTF8.GetBytes($json)` + `ContentType "application/json; charset=utf-8"`。
   浏览器（fetch）不受影响，这是脚本侧坑。
2. **任务使用创建时的设置快照**：改了设置后旧任务不会跟着变，需要新建任务。这是刻意设计（便于复现与审计）。
3. **单页应用 hash 路由**：改 `location.hash` 不会重新加载文档，`boot()` 只在整页加载时跑。调试脚本需要换 URL（带查询串）才能触发重新登录态加载。

## 五、尚需真实环境验证的项

> 已在 2026-12-11 追加一轮**真实网络**检测，结论见 `docs/REAL-NETWORK.md`：
> 本机 DNS 正常、587/465 中继可用（Gmail/QQ/163 三家中继自检全绿）、**出站 25 被封**（特快直投不可用）。

| 项 | 状态 |
| --- | --- |
| 真实 MX 直投（25 端口） | **已实测：本机 25 被封锁**（TCP 可连、读不到 banner）。需换出口后复测 |
| 中继 TLS 与 JA3（587/465） | **已实测通过**：Gmail 587 / QQ 465 / 163 465，TLS1.3 + 各自 JA3 + 证书信息 |
| 中继 AUTH | 待填真实凭据（Gmail 应用专用密码 / QQ·163 授权码）后用 `scripts\realtest.ps1` 验证 |
| DKIM 在真实收件方的验签 | 需要把 `p=` 记录发布到真实 DNS 后用外部邮箱收信验证；本地已验证签名可被独立 RSA 验证 |
| 出站代理池轮换 | 需真实 SOCKS5 出口；本地仅验证配置装载与 dial 失败分类 |
| 大附件（>10MB）与多收件人并发 | 逻辑上受 `max_message_bytes` 与并发池约束，建议上线前压测 |
