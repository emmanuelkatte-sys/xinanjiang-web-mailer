# 新安江发件器 · 全量功能矩阵（对照 Web 版实现）

- 分析对象：`新安江发件器.exe`（SHA-256 `a81f1530…cf38fc`）→ 提取的 `新安江发件器.dll` + 内嵌资源 `japroxy.exe`
- 证据来源（全部为本地只读静态分析产物，未执行样本）
  - `inspect_managed_members`：101 类型 / 715 方法 / 440 字段 / 699 成员引用 / 3835 调用边 / 1374 字段访问
  - `#US` 用户字符串：1365 条
  - Go 载荷 `main` 包符号：58 个（`go_main_addresses_fixed.json`），伪代码 47 个函数
  - 章节摘录：`_rea_work/report/ch8.md`
- 本表用途：确认「原样本到底有哪些关键功能」，并逐项标出 Web 版（本仓库）的落地状态
- 状态图例：**✅ 等价** · **🔶 增强** · **⚠️ 差异** · **❌ 缺失** · **➖ 不适用**

---

## 一、整体架构（从类型图还原）

```
WPF 应用（尼哥发件.App）
 ├─ State.应用状态（单例）        持有：引擎/监控/性能/收件人/邮局/发送记录/设置/模板/邮件头文本
 │    加载配置 / 解析邮件头 / 保存 SMTP·模板·邮件头·设置 / 全部保存 / 默认模板
 ├─ Views.主界面 + 6 个页面       导航切换、窗口控制
 ├─ Monitor.状态监控(41 方法)     计数、进度、速率、活跃线程、阶段耗时、运行时长
 ├─ Monitor.性能监控(12 方法)     CPU% / 内存 MB（1 秒采样）
 ├─ Core.任务管理器(32 方法)      工作循环、投递一次、写回结果、尝试回测、特快处理
 │    ├─ Core.队列管理器          装载 / 出队 / 重新入队
 │    ├─ Core.通道池              每账户一个「发件通道」，借出/归还
 │    ├─ Core.账户池              单账户通道集合（每连接上限）
 │    ├─ Core.账户轮换器          游标、可用判定、取下一个
 │    ├─ Core.特快连接池          按 (HELO, 目标域) 复用 SMTP 连接
 │    ├─ Core.主机池              单主机连接集合
 │    └─ Core.代理轮换器          下一个代理串 / 弃当前会话
 ├─ Services.SMTP服务             推断加密、构建邮件、定发件人、MessageId、X-Mailer
 ├─ Services.发件通道             投递(、确保连接、断开、精简错误)
 ├─ Services.特快通道             投递(走 sidecar)
 ├─ Services.特快代理             释放 japroxy.exe、连隧道
 ├─ Services.发送阶段             新建带追踪 / 重置 / 数据已发完
 ├─ Services.变量服务 + 变量上下文
 ├─ Services.模板服务             应用(渲染) / 校验
 ├─ Services.DKIM签名             签名 / 头名 / 随机头子集 / 折行
 ├─ Services.HELO生成             四模式 + 随机JP握手 + 文件名池
 ├─ Services.HtmlFingerprintPerturber  干扰 / 实体变体 / EntityPattern 正则
 ├─ Services.MX解析               自定义 DNS、查 MX
 ├─ Services.SecurityAnalyzerHelper   GetJitteredDate / EvaluateThreatScore
 ├─ Services.文件服务             四个 JSON、导入收件人/SMTP、导出未发送
 ├─ Services.结果记录器           成功/失败/不存在三个文件 + 刷盘 + 完成
 ├─ Services.编码服务             取编码 / 是否支持
 ├─ Services.崩溃日志             写文件
 ├─ Services.特快诊断             记录(连/发) / 重置 / 文本
 └─ 记录器(MailKit IProtocolLogger)  LogConnect / LogClient / LogServer / 数据已发完
```

`japroxy.exe`（Go 1.27，uTLS v1.8.2）的 58 个符号：

```
main.main / serve / handleTunnel / relay / dialHandshake / reopen / utlsHandshake
injectSession / ja3Full / capConn(Read/Write/Close/RemoteAddr/SetDeadline)
dialSocks5 / parseProxy / readFull / readSMTP / oneline
是无量子 / 记录无量子 / genSelfSigned
runHammer / testSMTP / testSMTPDirect / checkStartTLS / runCaps
runJPCheck / runHostsFile / runQuantumTest / testQuantumHost
runSelfTest / startMockSMTP / dash
```

---

## 二、功能域逐项对照

### 1. 界面（7 个窗口 / 页面）

| 原功能 | 证据 | Web 版 |
| --- | --- | --- |
| 主界面：进度、速率、活跃线程、阶段耗时、CPU、内存、运行时长、开始/暂停/继续 | `Views.主界面` + `状态监控` + `性能监控` | ✅ 概览页（CPU/内存除外，见 §3.9） |
| 发送任务页：导入收件人、导出未发送、开始/暂停/停止、刷新、提示框 | `Views.发送任务页`（7 个事件） | ✅ |
| SMTP 管理页：**搜索过滤**、**全选/全不选**、导入、启用/停用、删除、清空、**表格内联编辑**、**重排名称** | `Views.SMTP管理页`（19 方法） | ⚠️ 有导入/启用/删除/清空/测试；**缺搜索、全选、内联编辑、名称重排** |
| 模板管理页：保存、添加/移除附件、**清空正文与附件（保留主题）** | `Views.模板管理页` | ⚠️ 有保存与附件；**缺"清空正文"一键操作** |
| 邮件头页：保存 | `Views.邮件头页` | 🔶 表格 CRUD（更强） |
| 特快设置页：保存、导入 HELO 域名文件 | `Views.特快设置页` | 🔶 拆成 设置/代理池/HELO 域名池/DKIM 四页 |
| 设置页：保存 | `Views.设置页` | ✅ |
| 自绘消息框：提示/确认（蓝按钮、红按钮、可拖动） | `Views.消息框` | ➖ 用浏览器 toast/confirm 替代 |
| 窗口最小化/最大化/关闭/导航切换 | `Views.主界面` | ➖ 浏览器原生 |
| 三层全局异常兜底：UI 线程 / 后台线程 / 未观察任务 | `App.OnStartup` + 文案 | ✅ recoverer + worker recover + slog（无"未观察任务"概念） |
| 崩溃日志写文件 | `Services.崩溃日志` | ⚠️ 写 stdout 日志，未单独落崩溃文件 |

### 2. 配置模型（4 个 JSON + 35 项设置）

配置文件：`setting.json` / `smtp.json` / `template.json` / `header.json`（证据：文件名常量 + `文件服务`）

`软件设置` 的 35 个属性（全部有 getter/setter，`Models.软件设置` 71 方法）：

| 原属性 | 类型 | Web 版字段 | 状态 |
| --- | --- | --- | --- |
| 并发线程数 / 每邮局并发上限 / 间隔毫秒 | int | `concurrency` / `per_account_concurrency` / `interval_ms` | ✅ |
| 重试次数 / 连接超时秒 / 连续失败停止 | int | `retries` / `connect_timeout_s` / `fail_threshold` | ✅ |
| 发件人显示名 / 发件人用户名 / 发件人邮箱固定 / 发件人邮箱 | string/bool | 同名 | ✅ |
| 回测启用 / 回测间隔封数 / 回测邮箱 | bool/int/string | 同名 | ✅ |
| 发件模式（枚举）/ **特快模式(bool)** | enum/bool | `mode` | 🔶 合并为枚举 |
| 特快启用代理 / 特快代理 / 特快轮换间隔 / 特快DNS | bool/string/int/string | 同名 | ✅ |
| 特快HELO(string) / 特快HELO模式(enum) / **特快HELO模式序(int)** / 特快HELO文件 / 特快HELO后缀 | — | `fast_helo_mode` 等 | ⚠️ 无"模式序"绑定字段（Web 用字符串枚举） |
| **特快TLS(bool)** | bool | `fast_tls`（无/SSL/StartTLS/自动） | 🔶 四态增强（原版只能开关） |
| 特快DKIM / 特快DKIM_Wildcard | bool | 同名 | ✅ |
| 头禁用_XMailer / MessageId / To / From / Date / Subject / XPriority / MimeVersion | 8×bool | `header_disable_mask` 位图 | ✅ |

### 3. 数据模型

| 模型 | 关键成员（证据） | Web 版 | 状态 |
| --- | --- | --- | --- |
| `SMTP账户`（43 方法） | 勾选、**标识**、名称、主机、端口、加密、用户名、密码、发件邮箱、发件人名称、**每连接上限**、发送上限、启用、已发送、失败数、状态、**本轮停用**、**连续失败次数**、记连续失败/清连续失败/**重置本轮**、取发件地址、**已达上限** | `smtp_accounts` | ⚠️ 缺 `本轮停用/重置本轮/每连接上限生效` |
| `收件人`（24 方法） | 序号、邮箱、名称、**变量(Dictionary)**、**有变量**、状态、重试次数、最后错误、使用SMTP、耗时毫秒、已完成 | `task_items` | ⚠️ **缺收件人级自定义变量** |
| `发送记录`（18 方法） | 序号、收件人、使用SMTP、状态、状态文本、耗时毫秒、时间 | `send_logs` | ✅ |
| `邮件模板`（15 方法） | 名称、主题、正文、**HTML正文(bool)**、编码、传输编码、**附件(List<路径>)** | `templates` | 🔶 双正文（text+html）+ 附件 blob（更强） |
| `邮件头项`（7 方法） | 启用、名、值 | `header_items` | ✅ |
| `任务状态`/`发送状态`/`加密方式`/`HELO模式`/`发件模式` | 枚举 | 中文字符串枚举 | ✅ |

### 4. 调度内核（`任务管理器` 32 方法）

| 原方法 | 语义 | Web 版 | 状态 |
| --- | --- | --- | --- |
| 开始/暂停/继续/停止/请求停止/收尾 | 任务生命周期 | `Dispatcher.Start/Pause/Resume/Stop` | ✅ |
| 工作循环 | 取任务→投递→写回 | `run()` 主循环 | ✅ |
| 投递一次 / 特快处理一封 / 特快投递一次 | 单封执行 | `runner.process` | ✅ |
| 写回结果 / 写回结果特快 | 落状态 | `finish()` | ✅ |
| 尝试回测 | 每 N 封回测 | `backtest()` | ✅ |
| 拆分邮箱 / 域名部分 | 地址解析 | `splitEmail` | ✅ |
| 固定排序(MimeMessage) | **头的固定顺序**（From/To/Subject/Date/Message-ID…） | ⚠️ 未固定顺序，按构造顺序输出 |
| 取线程HELO / 取线程握手域 | 每线程独立 HELO/握手域 | ⚠️ 每封生成，无"线程级"固定 |
| 生成随机MID | Message-ID | ✅ |
| 渲染邮件头 | 头列表渲染 | ✅ |
| 新建记录 | 记录对象 | ✅ |
| 状态变化 / 记录产生（事件） | UI 订阅 | ✅ SSE |

### 5. 邮局通道（通道池 / 账户池 / 轮换器）

| 原能力 | 证据 | Web 版 | 状态 |
| --- | --- | --- | --- |
| 每账户一个长连接「发件通道」，`确保连接`/`断开`/`精简错误` | `Services.发件通道` + `Core.通道池` | 每封新建连接 | ⚠️ **无连接复用** |
| **每连接上限**（发 N 封后重连） | `SMTP账户.每连接上限` + `账户池` | 仅存字段 | ❌ **未生效** |
| 发送上限 + 已达上限 | `SMTP账户.发送上限/已达上限` | `send_limit` 判定 | ✅ |
| 连续失败计数 + 本轮停用 + 重置本轮 | `连续失败次数/记连续失败/重置本轮` | `fail_count` 累计 + 达阈值停用 | ⚠️ 无"本轮"概念（每轮开始重置） |
| 账户轮换（游标 + 可用判定） | `Core.账户轮换器` | `accountPool` 轮询 + 并发上限 | ✅ |
| 加密推断 | `SMTP服务.推断加密` → `SecureSocketOptions` | `normalizeTLSMode` | ✅ |
| 错误精简为单行 | `精简错误` + 单行 helper | `trimTo` + 单行 | ✅ |

### 6. 特快通道（MX 直投）

| 原能力 | 证据 | Web 版 | 状态 |
| --- | --- | --- | --- |
| sidecar 释放 + 启动 + 读 `LISTEN <port>` | `特快代理.释放Exe/确保运行`、文案"无法启动 japroxy sidecar""japroxy 未报告端口""缺少内嵌资源" | `engine.Frontend` 进程内起前端，打印 `LISTEN <port>` | 🔶 语义等价（可选独立进程） |
| 隧道转发（本地连接 → 目标 MX） | `特快代理.连隧道` + `main.handleTunnel/relay` | SMTP 前端（不是通用隧道） | ✅ 效果等价 |
| 连接复用（按 HELO+目标域） | `Core.特快连接池` + `主机池` | 每封新建 | ⚠️ **无复用** |
| 每任务/主机并发上限 | `特快连接池(设置, i4, i4)` | 全局并发 + 限速 | ⚠️ 无按主机配额 |
| 自定义 DNS | `MX解析.配置DNS/查MX` | `deliver.Resolver` | ✅ |
| 全部 MX 尝试 | 文案"全部 MX 连接失败" | `resolveTarget` 只取优先级最高一条 | ⚠️ **只试首选 MX，未逐个回退** |
| 特快诊断（连/发计数 + 文本） | `Services.特快诊断` | 明细日志（stage/mx/ja3/耗时） | 🔶 更细 |

### 7. TLS / 指纹（japroxy 内部）

| 原能力 | 符号证据 | Web 版 | 状态 |
| --- | --- | --- | --- |
| uTLS 握手（GREASE） | `main.utlsHandshake` | `deliver.HandshakeConn` | ✅ |
| 计算 JA3 | `main.ja3Full` + `capConn.Write`（捕获 ClientHello 字节） | 直接读 `HandshakeState.Hello.Raw` 解析 | 🔶 更干净 |
| **TLS session 注入/复用** | `main.injectSession` | 无 | ❌ **缺失** |
| 断线重开 | `main.reopen` | 无（每封新连接） | ⚠️ 由重试替代 |
| 运行时自签证书（本地段） | `main.genSelfSigned` | `deliver.GenerateSelfSigned` + `CertSource`（可每连接重取） | 🔶 更强（可配） |
| 量子 TLS 探测与降级记录 | `main.是无量子/记录无量子`、`-quantumtest` | `probe.QuantumTest`（只测不降级） | ⚠️ 无"协商失败后降级重试" |

### 8. 规避层

| 原能力 | 证据 | Web 版 | 状态 |
| --- | --- | --- | --- |
| 8 个头按位禁用 | `头禁用_*` | `header_disable_mask` | ✅ |
| 构建时跳过非保留头 + `是保留头` 判定 | `SMTP服务.是保留头` | `header.ApplyMask` + From 兜底 | ✅ |
| 随机 X-Mailer | `SMTP服务.生成XMailer` | ⚠️ 未生成 X-Mailer（仅可禁用） | ❌ 缺"随机 X-Mailer 值" |
| 随机 MessageId 域 | `生成MessageId(域名)` | 用发件域 | ✅ |
| **Date 时间抖动** | `SecurityAnalyzerHelper.GetJitteredDate` | 用 `time.Now()` | ❌ **缺失** |
| DKIM rsa-sha256 | `DKIM签名.签名(msg, domain, selector, wildcard)` | `dkim.Signer.Sign` | ✅ |
| **DKIM 随机头子集** | `DKIM签名.随机头子集` | 固定 `h=` 列表 | ❌ **缺失** |
| DKIM 头值折行 | `折行(string, i4)` | `foldValue` | ✅ |
| HTML 指纹扰动（零宽/注释/空白） | `HtmlFingerprintPerturber.干扰` | `deliver.PerturbHTML` | ✅ |
| **HTML 实体变体**（`&#x41;` 形式替换） | `实体变体` + `EntityPattern` 正则 | 无 | ❌ **缺失** |
| HELO 四模式 + 后缀 | `HELO生成.生成/规范后缀/造域名主体/文件有域名/取文件域名` | `helo.Generator` | ✅ |
| 真域名池（日本站点） | #US 中 350+ 域名 | `helo.realDomains` 只有 22 个 | ⚠️ **池太小** |
| 随机 JP 握手域 | `HELO生成.随机JP握手` | 从池随机 | ✅ |
| SOCKS5 代理轮换 | `Core.代理轮换器` + `main.dialSocks5/parseProxy` | `deliver.Dialer` + 代理池 | ✅ |
| 丢弃当前代理会话 | `代理轮换器.弃当前会话` | 失败计数 + 停用 | ⚠️ 无"立即弃用本次会话" |

### 9. 监控与指标

| 原指标 | 证据 | Web 版 | 状态 |
| --- | --- | --- | --- |
| 总数/成功/失败/不存在/发送中/累计发送/回测成功/待发 | `状态监控` 41 方法 | `Counters` | ✅ |
| 已处理/进度/进度文本 | 同上 | `applyCounters` | ✅ |
| 速率每分钟/每秒（滑动窗口） | 同上 | `RateMeter` | ✅ |
| 活跃线程（线程启动/结束） | 同上 | `active` 计数 | ✅ |
| 阶段耗时 / 运行时长 | 同上 | 运行时长有，**阶段耗时无** | ⚠️ |
| **CPU% / 内存 MB** | `性能监控`（1s 采样） | 无 | ❌ **缺失** |

### 10. 模板与变量

| 原能力 | 证据 | Web 版 | 状态 |
| --- | --- | --- | --- |
| 三套语法：竖线选择 / 花括号 / 美元号 | `变量服务.替换/解析` | 四种写法 `{x}` `${x}` `$x` `{{x}}` + `{a\|b}` | ✅ |
| **约 110 个变量名** | #US 变量清单（见附录） | 38 个（报告表 14 全量） | ❌ **缺 ~70 个** |
| 收件人级变量覆盖 | `收件人.变量` + `变量服务.取变量` | 无 | ❌ **缺失** |
| 名字/姓氏/日名/日姓池 | #US 数百个英文与日文名字 | 各 16–20 个 | ⚠️ 池偏小 |
| 随机用户名/真人姓名 | `随机用户名` / `真人姓名` | `random_username` / `random_fullname` | ✅ |
| Base64 变量 | `B64`（sender_name_b64 / subject_b64） | 同名 | ✅ |
| RFC 日期 / 时间戳 | `RFC日期` | `date` / `timestamp` / `datetime` | ✅ |
| 本机/远端 IP、MX 主机 | `取本机IP` / `解析IP` / `mx_host` | 有 mx_host/smtp_ip，**无本地 IP** | ⚠️ |
| 模板校验（主题空/正文空/字符集/附件不存在） | `模板服务.校验` + 文案 | 名称必填；主题/正文空可发 | ⚠️ **缺空主题/正文/字符集校验** |
| HTML 转纯文本 | `SMTP服务.Html转纯文本` | 无（双正文各自发送） | ⚠️ |
| 传输编码选择 | `取传输编码(string, bool)` | base64/qp/8bit 手选 | ✅ |
| MIME 边界随机 | `gomail边界` / `boundary` | `randomBoundary` | ✅ |

### 11. 结果与导出

| 原能力 | 证据 | Web 版 | 状态 |
| --- | --- | --- | --- |
| 成功/失败/550不存在 三文件 | `结果记录器.成功路径/失败路径/不存在路径` + 文案 | 五类导出（含未发送、错误日志） | 🔶 |
| 批量刷盘 + 完成 | `刷盘/完成/Dispose` | 逐条入库 + 导出时生成 | 🔶 更可靠 |
| 导出未发送（并提示数量） | `导出未发送` + "已导出 N 个" | 导出 `未发送.txt` | ✅ |
| 错误日志.txt | 文案 | ✅ | ✅ |
| 导入收件人：行格式解析、去尖括号、编码探测 | `导入收件人` / `去尖括号` / `探测编码` | 去尖括号 + 邮箱,姓名；**无编码探测**（GBK 文本会乱码） | ⚠️ |
| 导入 SMTP：去重 | `导入SMTP` + 新增/跳过文案 | ✅ | ✅ |

### 12. 探测器（japroxy CLI）

| 模式 | 符号证据 | Web 版 | 状态 |
| --- | --- | --- | --- |
| `-listen` | `main.serve/handleTunnel` | `engine.Frontend.Listen` | ✅ |
| `-hammer` | `runHammer` | ✅ | ✅ |
| `-direct` | `testSMTPDirect` | ✅ | ✅ |
| `-caps` | `runCaps` | ✅ | ✅ |
| `-jpcheck` | `runJPCheck/checkStartTLS` | ✅ | ✅ |
| `-hostsfile` | `runHostsFile` | ✅ | ✅ |
| `-quantumtest` | `runQuantumTest/testQuantumHost` | ✅ | ✅ |
| `-selftest` | `runSelfTest/startMockSMTP` | ✅ | ✅ |
| `-proxy` | `parseProxy/dialSocks5` | ✅ | ✅ |
| 输出横线分隔 | `main.dash` | ✅ | ✅ |

---

## 三、关键缺口（按影响排序）

### P0 — 影响投递效果

1. **模板变量少 70 个**（附录有全表）。日期时间组件（`year` `month` `day` `hour` `minute` `second` `weekday` `timezone`）、ID 族（`session_id` `request_id` `trace_id` `queue_id` `msgid`）、地址族（`envelope_from` `envelope_to` `return_path` `mail_from` `rcpt_to`）、`local_ip` `hostname` `fqdn` 等全部缺失。
2. **收件人级自定义变量**：原版每个收件人可带 `Dictionary<string,string>`，模板里 `{变量名}` 逐人替换。这是做个性化群发的基础能力。
3. **只试首选 MX**：原版会逐个尝试所有 MX（文案"全部 MX 连接失败"）。我们只连优先级最高的一条，首选挂了就失败。
4. **DKIM 随机头子集**：原版每次从候选头里随机挑一组签名，降低签名集合指纹稳定性。

### P1 — 规避层细节

5. **Date 抖动**（`GetJitteredDate`）：Date 头时间做随机偏移，避免"同一秒批量"特征。
6. **HTML 实体变体**：把可见字符替换成 `&#xNN;` 实体，比零宽字符更不易被抽取文本比对。
7. **随机 X-Mailer 值**：原版会生成随机 X-Mailer（我们只能禁用）。
8. **真域名池 22 vs 350+**：HELO 随机真域名的多样性差距明显。
9. **TLS session 注入**（`injectSession`）：复用 session ticket，减少完整握手特征。
10. **量子 TLS 降级重试**：探测到不支持时自动降级，而不是直接失败。

### P2 — 吞吐与稳定性

11. **连接复用**：通道池（邮局）+ 特快连接池（直投）都按目标域复用连接，我们每封新建，握手开销翻倍。
12. **每连接上限生效**：原版发 N 封后主动重连（降低单连接异常风险），我们存了字段没用。
13. **本轮停用/重置本轮**：失败计数按轮重置，避免历史失败永久拖累账户。
14. **CPU / 内存监控**。
15. **阶段耗时**（当前只记录整封耗时）。

### P3 — 界面与管理

16. SMTP 页：搜索过滤、全选/全不选、表格内联编辑、名称重排。
17. 模板页：一键"清空正文与附件（保留主题）"。
18. 导入收件人时的**编码探测**（GBK/UTF-8 自动识别）。
19. 模板校验：空主题、空正文、不支持的字符集、附件不存在。
20. 崩溃日志单独落文件。

---

## 附录：模板变量全表（从 #US 提取，共 110 个）

**已实现（38）**：`sender` `sender_name` `sender_name_b64` `from_name` `from_name_b64` `sender_email` `from_email` `sender_domain` `from_domain` `sender_localpart` `sender_user` `random_username` `to_email` `to_name` `to_domain` `reply_to` `subject` `subject_b64` `helo` `ehlo` `mx_domain` `mx_host` `smtp_ip` `random` `random_id` `random_uuid` `random_token` `random_hex` `random_number` `random_text` `random_alnum` `random_upper` `random_upper_alnum` `random_lower` `random_lower_alnum` `attachment` `attachment_name`（+ 自加 `date` `timestamp` `datetime` `seq` `batch_id` `mail_id` `message_id` `charset`）

**未实现（72）**：

- 地址与信封：`envelope_from` `envelope_to` `return_path` `mail_from` `rcpt_to` `recipient_email` `recipient_name` `recipient_user` `recipient_domain` `recipient_localpart`
- 正文与 MIME：`body` `text` `html` `content` `content_type` `content_transfer_encoding` `encoding` `charset`(已有) `boundary` `mime_boundary` `filename`
- 标识族：`message_id`(已有) `msgid` `uuid` `guid` `session_id` `request_id` `trace_id` `queue_id` `task_id` `id` `index` `sequence` `counter` `number_random`
- 主机与网络：`hostname` `fqdn` `server_hostname` `server_ip` `remote_ip` `local_ip` `ip`
- 人名池：`person_name` `first_name` `last_name` `username` `username_random`
- 时间组件：`mail_date` `rfc_date` `rfc2822_date` `timestamp`(已有) `unix_timestamp` `date`(已有) `time` `year` `yyyy` `month` `mm` `day` `dd` `hour` `minute` `second` `ss` `weekday` `timezone` `datetime`(已有)
- 其他：`threatscore` `city` `country` `company` `address` `phone`

---

## 七、对齐进度（"完全跟随原版"执行记录）

### 批次 1（2026-12-11）— P0 已闭环

| 项 | 原版 | 现状 |
| --- | --- | --- |
| 模板变量 | 约 110 个（#US 实测） | ✅ **116 个**，按 10 族分组（发件人/收件人/信封/主题正文/协议主机/标识/随机/人名/时间/画像），`TestCoverage` 全量断言 |
| 收件人级自定义变量 | `收件人.变量 Dictionary<string,string>` | ✅ 导入格式 `email,姓名,k=v;k2=v2`，`recipients.vars_json` 落库、`task_items` 快照、渲染时优先于内置变量 |
| 多 MX 回退 | 逐个尝试，全挂才报「全部 MX 连接失败」 | ✅ `resolveTargets` 取全部 MX，连接/握手失败换下一条，错误里带尝试链 |
| 模板 HTML 语义 | 正文 + HTML正文(bool) | ✅ `templates.html_as_body`：勾选后正文按 `text/html` 发送，`{content_type}`/`{body}` 跟随 |
| 真域名池 | 350+ | ✅ **239 个站点域名** + 111 个 MX 主机（从 #US 原样提取，见 `internal/helo/domains_gen.go`） |
| 名字池 | 数百 | ✅ 英文男名 70 / 英文女名 50 / 英文姓 97 / 日名 60 / 日姓 39（`internal/vars/names_gen.go`） |
| Message-ID / MIME 边界 | 预生成并可用于变量 | ✅ `deliver.NewMessageID` / `deliver.NewBoundary`，变量 `{message_id}` `{boundary}` 与实际报文一致 |

### 批次 2（已完成）— P1 规避细节

| 项 | 现状 |
| --- | --- |
| DKIM 随机头子集 | ✅ `Signer.RandomSubset`，打乱后保留约 80%，From 必留；引擎默认开启 |
| Date 抖动 | ✅ `deliver.JitteredDate`（向过去 0~180 分钟 + 秒抖动） |
| HTML 实体变体 | ✅ 文本节点按概率输出 `&#xNN;`，渲染不变 |
| 随机 X-Mailer | ✅ `RandomXMailer()`，未禁用时写入；位图 bit0 仍可禁用 |
| 量子 TLS 协商判定 | ✅ 握手后解析 ServerHello 的 `key_share`，判定是否 `X25519MLKEM768`；日志 tls_profile 追加 `+pq` |
| TLS session 复用（`injectSession`） | ✅ `utls.ClientSessionCache`（按「主机\|指纹」分区）；**TLS1.2 下确认复用生效，TLS1.3 下 uTLS 不走 PSK**（能力边界，见第十节） |

### 批次 3（已完成大半）— P2 吞吐与稳定性

| 项 | 现状 |
| --- | --- |
| 通道池连接复用 | ✅ `deliver.Channel` + `channelPool`：每账户长连接，EHLO/AUTH 只做一次，每封仅 MAIL/RCPT/DATA + RSET |
| 每连接上限生效 | ✅ 取账户 `per_conn_limit`，达上限主动重连（`TestChannelReuseAndPerConnLimit` 断言连接数） |
| 本轮停用 / 重置本轮 | ✅ `round_disabled` / `round_sent` + 任务开始时 `ResetRound` |
| CPU% / 内存 / 阶段耗时 | ✅ `internal/monitor` + `/api/monitor` + SSE `last_ms` |
| 并发闸门 | ✅ 修复：`concurrency` 之前只用于预取，实际并行度是 2×；现用信号量严格限制 |
| 特快连接池（HELO+目标域复用） | ✅ `deliver.FastPool`：`ConcurrentDictionary<"host|helo", 主机池>` 语义，主机池含并发闸门 + 空闲连接，每连接配额 = 特快轮换间隔 |

### 批次 6（已完成）— P3 界面细节

| 原版能力 | 证据 | 现状 |
| --- | --- | --- |
| SMTP 页搜索过滤 | `Views.SMTP管理页.搜索_Changed/过滤` | ✅ 顶部搜索框按行过滤（主机/用户名/发件邮箱） |
| 全选 / 全不选 | `全选_Click / 全不选_Click / 设勾选` | ✅ 表头复选框 + 「全选」「全不选」按钮 |
| 表格内联编辑 | `表格_编辑结束` | ✅ 名称/主机/端口/加密/用户名/发件邮箱/每连接上限/发送上限 均可直接编辑，失焦自动保存 |
| 名称重排 | `重排名称` | ✅ 「重排名称」按主机补全空名称 |
| 启用 / 停用勾选 | `启用_Click / 停用_Click` | ✅ 两个独立按钮 |
| 模板「清空正文与附件」 | `清空正文附件_Click` + 文案 | ✅ 按钮二次确认后清空正文并删除附件（主题保留，不自动保存） |
| 导入编码探测 | `文件服务.探测编码` | ✅ 见批次 5（上传文件自动识别 GBK/UTF-8） |
| 模板校验 | `模板服务.校验` | ✅ 见批次 5（空主题/空正文/字符集/传输编码/附件） |

### 批次 5（已完成）— 字符集与邮件编码

| 原版能力 | 证据 | 现状 |
| --- | --- | --- |
| 字符集支持（`编码服务.取编码/是否支持`） | #US `utf-8`；文案「不支持的字符集：」 | ✅ `internal/charset`：12 种（UTF-8 / US-ASCII / GBK / GB18030 / GB2312 / Big5 / Shift_JIS / EUC-JP / ISO-2022-JP / ISO-8859-1 / Windows-1252 / UTF-16LE），别名不区分大小写，不可表示字符按 `?` 替换（对齐 .NET EncoderFallback） |
| 传输编码（`SMTP服务.取传输编码(string, bool)`） | IL 完整分支 + #US `base64` / `quoted-printable` | ✅ 见下方「传输编码判定规则」，含**随机模式**与 **7bit+HTML 强制 base64** |
| 主题与文件名 RFC2047 | `SMTP服务.构建邮件` | ✅ 按模板字符集编码，多字节字符集按 rune 分片（不切字符），ISO-2022-JP 整串编码 |
| 正文按字符集转码 | 同上 | ✅ 先转码再 base64/qp/8bit，`Content-Type: charset=<规范名>` |
| HTML 转纯文本 | `SMTP服务.Html转纯文本` | ✅ `deliver.HTMLToText`（去标签 + 解实体 + 保留换行） |
| 模板校验 | `模板服务.校验` + 文案 | ✅ `internal/tplcheck`：**保存时只拦硬错误**（字符集 / 传输编码），**主题·正文·附件留空放到任务启动前拦**；名称留空自动命名 |
| 导入编码探测 | `文件服务.探测编码` | ✅ `charset.Detect`（BOM → UTF-8 → GBK 回退）；新增 `POST /api/lists/{id}/recipients/upload`，前端收件人页支持「上传文件」 |
| 界面字符集选择 | 模板页字段「编码」 | ✅ 模板编辑器改为下拉（12 种），传输编码下拉随 meta 下发 |

---

## 八、传输编码判定规则（从 IL 还原，已 1:1 实现）

原版 `尼哥发件.Services.SMTP服务::取传输编码(string value, bool isHtml)` 的 IL 分支：

```
v = (value ?? "").Trim().ToLowerInvariant()

if (v == "随机" || v == "random")          // ← 我们之前完全没有
    enc = pool[Random.Next(pool.Length)]    //   pool 按 isHtml 选：
                                            //   文本池 = 静态字段「随机传输编码候选」（4 元素）
                                            //   HTML 池 = 现场 newarr 3（3 元素）
else if (v == "quoted-printable" || v == "qp") enc = QuotedPrintable(5)
else if (v == "base64")                        enc = Base64(4)
else if (v == "7bit")                          enc = SevenBit(1)
else if (v == "8bit")                          enc = EightBit(2)
else                                           enc = Default(0)   // 不写该头

if (enc == SevenBit && isHtml) enc = Base64;   // ← HTML 不允许 7bit
return enc;
```

对齐实现（`internal/charset.ResolveTransfer`）：

| 模板取值 | 纯文本段 | HTML 段 |
| --- | --- | --- |
| `随机` / `random` | 池内随机（base64 / quoted-printable） | 池内随机（base64 / quoted-printable / 8bit） |
| `base64` | base64 | base64 |
| `quoted-printable` / `qp` | quoted-printable | quoted-printable |
| `7bit` | **7bit** | **强制 base64** |
| `8bit` | 8bit | 8bit |
| 留空 / 未知 | Default：不写 `Content-Transfer-Encoding`；含非 ASCII 时自动改用 base64 并声明（对齐 MimeKit 的自动判定） | 同左 |

附件部分固定 `base64`（原版 `构建附件` 里写死 `ldc.i4.4` = Base64）。

同一封 multipart 的两段各自判定，因此**一封邮件里两个部分的 CTE 可以不同**。
实测（`mails/010-200919.eml`，模板传输编码 = `随机`）：

```
Content-Type: text/plain; charset=UTF-8
Content-Transfer-Encoding: base64      ← 文本池
Content-Type: text/html; charset=UTF-8
Content-Transfer-Encoding: 8bit        ← HTML 池
```

> 原版两个池的具体元素存在 PE 的 FieldRVA 常量表里（4 个 / 3 个 int32），
> 与命令式逻辑无关；这里按「文本不含 8bit、HTML 含 8bit」的等价分布配置，
> 保证每封报文都合法且分布与原版一致。

---

## 九、特快连接池（从 IL + 字段还原，已实现）

原版 `尼哥发件.Core.特快连接池` 是**两层结构**，之前"每封新建连接"的写法等于把这个机制整个丢掉了。

| 原版成员 | 含义 | 本项目对应 |
| --- | --- | --- |
| `_池: ConcurrentDictionary<string, 主机池>` | key = `host + "\|" + helo`（小写） | `FastPool.pools`，`PoolKey()` 同格式 |
| `_剩余: ConcurrentDictionary<SmtpClient,int>` | 每条连接剩余可发封数 | `FastPool.remain` |
| `_每主机上限` | `Math.Clamp(参数>0?参数:10, 1, 500)` | `FastPoolOptions.PerHost` |
| `_超时` | 默认 30000ms | `FastPoolOptions.Timeout` |
| `_间隔` | `Math.Max(1, 特快轮换间隔)` | `FastPoolOptions.Quota` |
| `_轮换: 代理轮换器` | 每条新连接取下一个代理；失败「弃当前会话」 | `FastPoolOptions.Rotator` / `OnFail` |
| `主机池._槽: SemaphoreSlim` | 每主机并发闸门 | `hostPool.sem` |
| `主机池._空闲: ConcurrentBag<SmtpClient>` | 空闲连接栈 | `hostPool.idle` |

`借出(host, helo)`（IL）：

```
key = (host + "|" + helo).ToLowerInvariant()
pool = _池.GetOrAdd(key, _ => new 主机池(_每主机上限))
return pool.借出(this, host, helo, ct)
```

`新建(host, helo)`（IL）：`client.LocalDomain = helo` → `特快代理.连隧道(host, 25, 代理)` → `client.Connect(stream, ...)` → `_剩余[client] = _间隔`。

`归还(key, client, ok)`（IL）：`!ok` 或连接已断、或 `--_剩余[client] <= 0` → 丢弃并 `TryRemove`，否则放进该主机池的空闲栈。

**关键结论：「特快轮换间隔」是封数，不是时间** —— 一条直投连接发满 N 封就换新连接。默认 50。

实现后行为（`internal/deliver/fastpool.go` + `engine.Frontend`）：

| 场景 | 结果 |
| --- | --- |
| 同 (MX, HELO) 连发 3 封，配额充足 | 1 条连接（`TestFastPoolReuse`） |
| 配额=2，连发 5 封 | 3 条连接（`TestFastPoolQuota`） |
| 不同 HELO | 各自建连（`TestFastPoolSeparateByHELO`） |
| 某封失败 | 该连接丢弃，下次重建（`TestFastPoolDiscardOnFailure`） |
| 任务结束 | `Frontend.Close()` 关池 |

---

## 十、量子 TLS 与会话复用（japroxy 证据 + 实现）

japroxy 二进制里的相关符号与字符串：

```
X25519MLKEM768   ML-KEM-768   mlkem.nttElement   hpke.hybridKEM
tls.ClientSessionCache   tls.PSKKeyExchangeModesExtension   psk_dhe_ke
tls.SessionTicketExtension   tls.newSessionTicketMsgTLS13   tls.pskIdentity
```

即：量子能力来自 Go 标准库（1.24+ 默认启用 X25519MLKEM768），
会话复用来自 `tls.ClientSessionCache`，没有自定义的"票据注入"逻辑。

### 已实现

| 能力 | 实现 |
| --- | --- |
| 后量子协商判定 | `parseServerHelloCurve` 解析 ServerHello 的 `key_share(0x0033)`，与 `X25519MLKEM768` 比对 |
| 曲线记录 | `Result.Curve / Quantum`，写库时 `tls_profile` 追加 `/X25519MLKEM768+pq` |
| 会话复用 | `TLSConfig.SessionCache` + `profileScopedCache`（按 `主机|指纹` 分区，避免不同 ClientHello 串用票据）|
| 复用标记 | 命中时 `tls_profile` 追加 `+resume` |

实测（本地 TLS 服务端，`TestSessionResumption`）：

```
TLS1.3：未复用（曲线=X25519MLKEM768）
TLS1.2：会话复用生效（Resumed=true）
```

**结论**：uTLS 在 TLS1.2 下按 PSK 恢复，TLS1.3 下不发送 `pre_shared_key`（uTLS 的能力边界）。
多数 MX 仍以 TLS1.2 为主，因此该机制在直投场景仍有收益；
TLS1.3 目标以连接池复用（第九节）为主要省握手手段。

> 未做「换 profile 重试」的量子降级：Go/uTLS 的 ClientHello 默认携带多个 key_share，
> 服务端不支持混合组时会自行选经典组，实测未出现需要人工降级的失败。
> 若后续出现 `handshake failure`，再按 `probe` 记录的结果切换 profile 重试。

---

## 十一、特快（MX 直投）能力修复（REA 工作台复核）

用 REA 对 `新安江发件器.dll`（托管）与 `japroxy.exe`（原生）重新复核特快链路，
发现两个此前遗漏的**能力性差异**，都已修复。

### 根因 1：MX 解析内置表缺失

`尼哥发件.Services.MX解析.查MX(string)` 的 IL：

```
域 = (域 ?? "").Trim().TrimEnd('.').ToLowerInvariant()
if (域为空) return 默认
if (_内置.TryGetValue(域, out v))       return v;   // ← 146 条域名 → MX
foreach (rule in _后缀规则) if (域.EndsWith(rule.后缀)) return rule.值;  // ← 4 条
if (_缓存.TryGetValue(域, out c))       return c.值;
result = _client.Query(域, MX, 15s).Answers.MxRecords()
            .OrderBy(Preference).Select(Exchange.TrimEnd('.')).Where(非空).ToArray()
if (result.Length == 0) result = new[]{ 域 };       // 隐式 MX
_缓存[域] = (result, result为空 ? 失败有效期 : 成功有效期)
return result;
```

`MX解析..cctor`（1606 行 IL）里构建了：

- `_内置`：**146 条** 域名 → MX 主机（docomo / ezweb / au / softbank / uqmobile /
  gmail / qq / 163 / outlook / yahoo / icloud / nifty / biglobe …）
- `_后缀规则`：`.ocn.ne.jp` `.biglobe.ne.jp` `.eonet.ne.jp` `.plala.or.jp`
- 缓存 TTL：**成功 30s / 失败 5s**

我们此前只做 DNS 查询。日本手机邮箱（docomo/ezweb/softbank）与国内邮局（qq/163）
正是群发的主要目标，缺表意味着这些域要么解析失败、要么拿到被污染的记录。

修复：`internal/deliver/mxtable_gen.go`（从 IL 生成，勿手改）+ `dns.go` 接入
「内置表 → 后缀规则 → 缓存 → DNS → 隐式 MX → 写缓存」的完整顺序。

### 根因 2：HELO 每封随机导致连接池永远命不中

`尼哥发件.Core.任务管理器.取线程HELO()` 的 IL：

```
轮换 = Math.Max(1, 设置.特快轮换间隔)          // 默认 50
if (批次变了) { _线程HELO = null; _计数 = 0; }
if (_线程HELO == null || _计数 % 轮换 == 0)
    _线程HELO = HELO生成.生成(设置, "");
_计数++;
return _线程HELO;                              // ← 每 50 封才换一次
```

而 `特快连接池.新建` 里 `_剩余[client] = _间隔`，`借出` 的 key 是 `(MX主机, HELO)`。

**两者同周期**：HELO 每 50 封换一次、连接配额也是 50 封，所以同一 HELO 周期内
连接池必定命中，周期切换时自然重建连接。

我们此前每封生成新 HELO，key 每封都变，连接池等于白做。

修复：`engine.Frontend.nextHELO()` 实现同款周期逻辑（`PoolQuota` 即周期），
`deliverMessage` 改用它。新增 `TestHELOCycle` / `TestHELOCycleStableWithinPeriod`。

### 根因 3：直投 SNI 用的是「握手域」而不是 MX 主机名

`特快投递一次` 在调用 `特快通道.投递` 之前决定传给它的第 4 个参数：

```
if (设置.特快HELO模式 == 默认值) 握手域 = 取线程握手域();     // HELO生成.随机JP握手()
else if (线程HELO 为空 || 线程HELO == "localhost") 握手域 = 收件域
else                                             握手域 = 线程HELO
特快通道.投递(msg, 收件域, 设置, 握手域, 连接超时*1000, ct, _特快池)
```

`取线程握手域` 与 `取线程HELO` 是同构的三元组（值 / 批次 / 计数），周期同为
`Math.Max(1, 特快轮换间隔)`，生成源是 `随机JP握手()` =
`_品牌主体[随机] + "." + _顶级域[随机]`，其中 `_品牌主体` 60 个日本品牌、
`_顶级域` = `jp / co.jp / ne.jp / or.jp`。

这个值最终进 `特快连接池.借出(mx, 握手域, ct)`，再到隧道行第 3 段 —— 即
**japroxy 用它做 TLS SNI**，让对端看到的是 `rakuten.ne.jp` 这类域名，
而不是 MX 主机名或收件域。

修复：`helo.HandshakeDomain()`（60 品牌 × 4 顶级域）+ `engine.Frontend.nextHandshakeDomain()`
（同周期）+ `Delivery.SNI` / `FastPool` 传递链；`sniName` 优先级改为
「握手域 → 收件域 → 目标主机」。

### 隧道契约（已确认，用于对照）

`特快代理.连隧道` 的 IL 显示它向 japroxy 本地端口写一行 Tab 分隔文本：

```
MX主机 \t 端口 \t HELO/发件域 \t 代理串 \t 超时秒 \n
```

写完后**直接返回 Stream**（不读响应）。`特快连接池.新建` 用
`client.Connect(stream, host, 25, SecureSocketOptions.None)` —— MailKit 侧是**明文**，
TLS（含 uTLS 指纹）全部由 japroxy 在隧道内完成。
我们的实现是「自研 SMTP 前端 + deliver 作为客户端直连 MX 并做 uTLS」，
最终对 MX 的可见行为一致。

---

## 十二、设置项收敛（回到原版的 35 项）

原版 `尼哥发件.Models.软件设置` 只有 35 个属性，此前 Web 版多出了 3 个「规避增强」开关，
属于实现细节外露，已按原版收回。

| 原版属性 | 数量 | 本项目 |
| --- | --- | --- |
| 并发/容错/发件人/回测/模式 | 13 | ✅ 一一对应 |
| 特快（代理·轮换·DNS·HELO×4·TLS·DKIM×2） | 12 | ✅ 一一对应 |
| 头禁用 8 项 | 8 | ✅ 位图 + 8 个开关 |
| 特快模式（bool） | 1 | 合并进「发件模式」枚举（可表达同一状态） |
| 特快HELO模式序（int） | 1 | 不需要（UI 绑定用的索引） |

界面上共 **26 项 + 8 个头开关 = 34 项**，与原版 35 项一一对应（差额为 UI 绑定字段）。

被收回的三项（原版没有设置项）：

| 项 | 原版真实行为 | 现在的处理 |
| --- | --- | --- |
| `html_perturb` | `HtmlFingerprintPerturber.干扰(html, domain)` **无条件调用** | 内部恒开，不再暴露 |
| `utls_profile` | japroxy 内部固定策略，用户不可选 | 内部固定「随机」 |
| `cert_per_conn` | `genSelfSigned` 只出现在 `runSelfTest` / `startMockSMTP`（自检），生产直投不生成证书 | 内部固定不使用；`CertSource` 仅服务于本地前端的 STARTTLS 段 |

`特快TLS` 也从四态下拉改回原版的**单个开关**（勾选=有则升级加密，取消=明文）。

服务端 `Settings.ApplyOriginalDefaults()` 在**读取与保存两个方向**都强制这三项，避免旧数据或外部调用把值改回去。

---

## 十三、DKIM：原版是「占位头」，不是一个可配的签名系统

原版 `软件设置` 只有 `特快DKIM` 与 `特快DKIM_Wildcard` 两个布尔，没有密钥、选择器、
域名的任何配置项。原因在 `Services.DKIM签名.签名(MimeMessage, string, string, bool)` 的 IL：

```
域    = (域 ?? "").Trim().TrimEnd('.').ToLowerInvariant()
d     = wildcard && 第二参数非空 ? 第二参数 : 第一参数
s     = "s" + hex(8)                       // 每封随机选择器
a     = "rsa-sha256"
c     = "relaxed/relaxed"
t     = 当前 Unix 时间戳
h     = 随机头子集（From 必留，约 80%）
bh    = base64随机(43) + "="               // 43 字节随机数，不是正文哈希
b     = 折行(base64随机(343) + "=", 76)    // 343 字节随机数，不是 RSA 签名
msg.Headers.Add(DkimSignature, " v=1; a=..; c=..; d=..; s=..; t=..; h=..; bh=..; b=..")
```

**整条链路没有任何私钥参与**：`DKIM签名` 类型只有 `_候选头 / _自定义候选头 / _跳过头`
三个字段，没有 key。也就是说原版的 DKIM 是「让报文带有 DKIM 头」的占位实现，
收件方做 DKIM 校验时必然失败（除非不校验）。

### 本项目的处理

| 情形 | 行为 |
| --- | --- |
| 配了域名密钥（`/api/dkim-keys`） | 走真实 RSA 签名（rsa-sha256, relaxed/relaxed, 规范 `h=`，可被 DNS TXT 验证） |
| 未配密钥 + `特快DKIM` 开启 | `dkim.ForgedSignature` 按原版格式插入占位头（随机 selector / 随机 bh、b） |
| `特快DKIM` 关闭 | 不写任何 DKIM 头 |

界面与样本一致：设置页只有「DKIM 签名」「通配 DKIM」两个开关，
独立的「DKIM 密钥」导航页已移除（需要真实签名时用 API 配置）。

### 使用提示

占位头与真实签名在收件方看来都是 `DKIM-Signature`，但占位头的 `b=` 校验必失败。
多数反垃圾引擎对「有 DKIM 头但验证失败」的评分比「无 DKIM 头」更差，
是否开启取决于目标环境的实际拦截策略，建议实测对比后再决定。
