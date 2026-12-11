# 实现说明（对照开发文档）

本文记录 `docs/开发文档.md` → 代码的落地情况、关键决策与偏差，供后续维护与验收使用。

## 一、里程碑对照

| 阶段 | 文档要求 | 实现状态 | 位置 / 验证 |
| --- | --- | --- | --- |
| M0 | 仓库骨架、迁移、33 项设置、四配置表、鉴权 | 完成 | `internal/store/migrations/0001_init.sql`、`internal/store/settings.go`、`internal/api/handlers_auth.go`；`TestSettingsRoundTrip` 校验 30 个 JSON 字段往返一致 |
| M1 | 引擎：MX 直投、uTLS、自签证书、HELO 四模式、头掩码、DKIM | 完成 | `internal/deliver`、`internal/engine`、`internal/dkim`、`internal/helo`；`xjengine -selftest` 全链路通过；`TestSignAndVerify` 独立 RSA 验签 |
| M2 | 队列与池：限速、重试、失败停用、代理轮换、回测 | 完成 | `internal/queue`；`TestPostOfficeEndToEnd`、`TestNoSuchUserClassification`、`TestExpressChannelEndToEnd` |
| M3 | 探测：caps / jpcheck / hostsfile / quantumtest | 完成 | `internal/probe` + `cmd/engine` 四种模式 + Web 探测页 + CSV 导出 |
| M4 | Web 端：模板变量、导入去重、任务控制、SSE、四分流导出 | 完成 | `internal/api`、`cmd/web/web`；`TestConfigCRUD`、`TestValidationMessages` |
| M5 | 部署：Dockerfile、compose、运行手册 | 完成 | `Dockerfile`、`docker-compose.yml`、本文件与 README |

## 二、关键决策

### 1. 数据库：SQLite（modernc，纯 Go）而非 PostgreSQL

文档默认 PostgreSQL 16 + pgx。实测取舍：

- 目标部署形态是单机单二进制 + 一个数据目录，SQLite（WAL）足够支撑数百并发发送；
- `CGO_ENABLED=0` 下 `modernc.org/sqlite` 可静态编译，Windows/Linux 行为一致，无需外部服务；
- SQL 全部写成标准形式（`INSERT ... ON CONFLICT`、显式列名、无方言函数），迁移到 PostgreSQL 只需替换驱动与连接串；
- JSON 统计弱的问题由 `task_items` 行级状态 + `GROUP BY state` 聚合规避，不依赖 JSON 函数。

### 2. 队列：进程内调度器而非 Redis + Asynq

文档写 Redis + Asynq。实现改为 DB 持久化 + 内存运行体：

- 任务状态与每封状态都在 `tasks` / `task_items`，进程重启后可从“待发”继续；
- `ClaimItems` 用事务把一批 `待发` 原子置为 `发送中`，等价于队列的可见性超时；
- 少一个 Redis 依赖，符合“单机一键起”的验收目标。

若将来需要横向扩容，`ClaimItems` 就是替换点。

### 3. 引擎进程模型：默认同进程内前端，保留独立 sidecar

文档要求“每任务拉起一个引擎实例，写 engine.json，读 `LISTEN <port>`”。

实现同时支持两种形态：

- **默认（Web 版）**：`engine.NewFrontend(cfg).Listen(ctx, "127.0.0.1:0", …)` 在调度器进程内起前端，worker 通过本地 SOCKS-free SMTP 客户端连回环端口。语义完全一致（仍然是“本地 SMTP 前端 + 打印端口 + worker 投喂”），但没有子进程管理的平台差异与僵尸进程风险。
- **独立进程**：`xjengine -listen 127.0.0.1:0 -config engine.json` 与样本命令行等价，可用于隔离排查。

`engine.json` 结构见 `scripts/engine.json.example`。

### 4. DKIM：自实现而非 go-msgauth

需要三件第三方库不直接提供的事：

1. `h=` 列表可裁剪（头掩码禁用某头后，签出的集合要跟着变）；
2. 通配域签名（`d=` 取 From 域，`s=` 用同一把密钥）；
3. 与 `internal/header` 共用同一份头解析结果，避免两次解析产生规范化差异。

实现为 relaxed/relaxed + rsa-sha256，测试用独立代码重算 canonicalization 并 `rsa.VerifyPKCS1v15` 验签，确认不是“自签自验”。

### 5. JA3：解析实际发送的 ClientHello

uTLS 只暴露 `ClientHelloID`，不直接给 JA3。做法是：

1. `BuildHandshakeState()` 生成真实 ClientHello；
2. 读取 `HandshakeState.Hello.Raw`（含 GREASE 注入后的完整字节）；
3. 按 TLS 结构解析 legacy_version / cipher_suites / extensions / supported_groups / ec_point_formats；
4. 拼 `v,c,e,ec,pf` 后取 md5。

因此同一档位每次连接的 JA3 可能不同（GREASE 随机），与真实浏览器行为一致。selftest 中可见每次 JA3 不同。

### 6. 邮件头掩码

8 个开关合为 `header_disable_mask` 位图（`internal/header`）。执行顺序：

1. 组包阶段按位图丢弃被禁用的头；
2. `From` 是协议必需，被禁用时仍保留并在页面提示；
3. 引擎侧收到 DATA 后再过滤一次（防止 worker 侧漏配），然后注入 `header_items`；
4. 最后签名，保证 `h=` 只包含实际写出的头。

### 7. 敏感数据

- SMTP 密码、DKIM 私钥：AES-256-GCM（`internal/secretbox`），主密钥来自 `XJ_MASTER_KEY` 或 `data/master.key`（首次自动生成，0600）；
- 会话：随机 32 字节 token，库里只存 SHA-256；
- 用户密码：bcrypt（cost 默认）；
- 私钥字段不出现在任何 API 响应里（`json:"-"`）。

### 8. HTML 指纹扰动

对渲染透明的三种手法：文本节点插入零宽字符（U+200B/200C/FEFF）、标签间随机空白或空注释、`</body>` 前插随机注释。不改属性顺序（部分客户端渲染会受影响）。

## 三、与文档的偏差

| 文档 | 实现 | 原因 |
| --- | --- | --- |
| PostgreSQL + pgx | SQLite + modernc | 单机部署成本；SQL 保持可迁移 |
| Redis + Asynq | DB 持久化 + 内存调度 | 去掉外部依赖；`ClaimItems` 为替换点 |
| `wneessen/go-mail`（邮局模式） | 自写 SMTP 客户端（`internal/deliver`） | 需要与 uTLS、SOCKS5、超时策略共用一条连接路径；中继与直投走同一套会话代码 |
| React 19 + Vite | 原生 SPA（go:embed） | 零构建链，`go build` 即得单二进制；接口层已完全解耦，替换前端不影响后端 |
| 每任务一个引擎子进程 | 同进程前端（可切换） | 跨平台稳定性；独立进程模式仍保留 |
| `web/` 目录 | `cmd/web/web/` | `go:embed` 只能嵌入包目录内的文件 |

## 四、数据流

```
POST /api/tasks
  └─ 三道校验（收件人 → 并发 → 邮局）+ 特快发件域 + 回测
     └─ store.CreateTask：settings 快照 → tasks + task_items(逐个收件人)

POST /api/tasks/{id}/start
  └─ Dispatcher.Start
     ├─ 特快：buildEngineConfig → engine.Frontend.Listen(127.0.0.1:0) → 拿到端口
     ├─ 邮局：EnabledAccounts → accountPool
     └─ 循环：ClaimItems(batch) → 并发 goroutine → runner.process
        ├─ vars.Render（主题/正文/HTML，逐收件人上下文）
        ├─ deliver.Message.Build（MIME + 头位图）
        ├─ 邮局：deliver.Delivery{RelayHostPort, AUTH} / 特快：LocalFrontend.Send
        ├─ 终态：成功 / 不存在 / 失败；4xx 且未超重试 → RequeueItem
        ├─ send_logs 明细 + backtest_logs（每成功 N 封）
        └─ Hub.Publish → SSE
```

## 五、状态机

```
任务：空闲 → 运行中 → (已暂停 ⇄ 运行中) → 已完成 / 已停止 / 失败
单封：待发 → 发送中 → 成功 | 不存在 | 失败
                     ↘ 4xx 且 attempts < retries → 待发（重试）
```

`不存在` 与 `失败` 严格分开：550/551/553 或增强码 `5.1.x` 记“不存在”，不参与重试；其余 5xx 记“失败”。

## 六、测试策略

- 纯函数（DKIM / 变量 / 头位图）：表驱动单测，关键路径用独立实现交叉验证；
- 通道（邮局 / 特快）：`internal/testutil` 起本地 mock SMTP，跑真实 goroutine 调度，校验计数与落库副作用；
- 接口：`httptest` + cookie jar，校验鉴权、往返一致、去重计数、原文提示语；
- 引擎：`xjengine -selftest` 覆盖组包 / 头掩码 / DKIM / STARTTLS 三档 TLS 策略，不外联。

## 七、后续可做

1. PostgreSQL 后端（store 接口化 + 方言适配）。
2. 收件人 bounce webhook 与退订闭环（文档“非目标”，可作增量）。
3. 探测结果的定时巡检与趋势图。
4. uTLS 档位热更新（profile 随浏览器版本迭代）。
5. 账户级发送窗口（按小时/天配额），当前是总量 `send_limit`。
