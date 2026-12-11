# Linux 生产部署手册

面向 systemd 主机与容器两种形态。目标是**一条流水线可复现、可回滚、可观测**。

---

## 1. 系统要求

| 项 | 要求 | 说明 |
| --- | --- | --- |
| 架构 | x86_64 / arm64 | 静态编译，无 glibc 依赖 |
| 内核 | ≥ 4.9（建议 5.x+） | 需要 `epoll`、`SO_REUSEPORT` |
| 句柄上限 | ≥ 8192/进程 | 发件是 IO 密集，见 §9 |
| 时区 | `Asia/Shanghai` 或目标市场时区 | 影响日志与邮件 `Date` 头 |
| 出站 | **必须允许 25/tcp**（特快直投）或 465/587（邮局模式） | 见 §5 |
| 磁盘 | ≥ 10 GB | `app.db` 会随发送记录增长，见 §6 |
| 内存 | ≥ 1 GB（并发 50 时建议 2 GB） | |

`CGO_ENABLED=0` 构建，依赖库极少（SQLite 为纯 Go 实现）。

---

## 2. 安装（systemd）

```bash
# 2.1 专用用户与目录
sudo useradd -r -s /usr/sbin/nologin -d /var/lib/xjmail xjmail
sudo install -d -o xjmail -g xjmail -m 0700 /var/lib/xjmail
sudo install -d -o root -g xjmail -m 0750 /etc/xjmail

# 2.2 二进制
sudo install -m 0755 xjweb xjengine /usr/local/bin/

# 2.3 环境文件（含管理员初始密码、主密钥）
sudo install -m 0640 -o root -g xjmail xjweb.env.example /etc/xjmail/xjweb.env
sudo editor /etc/xjmail/xjweb.env

# 2.4 systemd
sudo install -m 0644 xjweb.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now xjweb

# 2.5 验证
systemctl status xjweb --no-pager
curl -fsS http://127.0.0.1:8080/api/health   # 存活
curl -fsS http://127.0.0.1:8080/api/readyz   # 就绪（含 DB ping）
journalctl -u xjweb -n 50 --no-pager
```

首次启动日志里会打印管理员邮箱；若 `XJ_ADMIN_PASSWORD` 未设置，会打印**一次性随机密码**——请立即保存，随后登录改密并从 env 文件删除该行。

---

## 3. 目录布局

```
/usr/local/bin/xjweb          主程序
/usr/local/bin/xjengine       独立引擎（探测/自检用）
/etc/xjmail/xjweb.env         环境变量（权限 0640）
/etc/systemd/system/xjweb.service
/var/lib/xjmail/              唯一可写目录（0700，属主 xjmail）
├── app.db                    SQLite（WAL 模式）
├── app.db-wal / app.db-shm
├── master.key                AES-256-GCM 主密钥（加密 SMTP 密码与 DKIM 私钥）
└── xjweb.lock                单实例锁（flock，进程退出自动释放）
```

> **`master.key` 丢失 = 已保存的 SMTP 密码与 DKIM 私钥全部不可用**，必须随 `app.db` 一起备份。
> 也可以通过 `XJ_MASTER_KEY` 显式提供，此时不要把密钥写进备份脚本。

---

## 4. 反向代理（TLS）

用法见 `nginx.conf.example`。三个必须点：

1. **SSE 必须关缓冲**：`/api/tasks/{id}/events` 若被缓冲，界面进度不刷新
2. `client_max_body_size` 放大到 32m（附件、名单导入）
3. `/api/metrics` 限定内网网段

Caddy 等价配置：

```
mailer.example.com {
    reverse_proxy 127.0.0.1:8080 {
        flush_interval -1          # 等价于关闭缓冲，SSE 需要
    }
    request_body { max_size 32MB }
}
```

---

## 5. 出站端口（最容易踩的坑）

| 模式 | 需要的出站 | 说明 |
| --- | --- | --- |
| 特快（MX 直投） | **25/tcp** | 绝大多数云厂商默认封禁 25，需开工单解封 |
| 邮局（SMTP 中继） | 465 / 587 | 一般放行 |

自检命令（部署后先跑这一条）：

```bash
xjengine -caps gmail.com -timeout 12      # 看是否拿到 220 问候
xjengine -jpcheck mx1.qq.com -timeout 12
```

输出里 `ok=true` 才说明该方向可用。若 25 不通，只能用邮局模式。

---

## 6. 数据与备份

```bash
# 冷备（推荐）：停服 → 拷贝 → 起服
sudo systemctl stop xjweb
sudo tar -C /var/lib -czf /backup/xjmail-$(date +%F).tar.gz xjmail
sudo systemctl start xjweb

# 热备：SQLite 在线备份（WAL 模式安全）
sqlite3 /var/lib/xjmail/app.db ".backup '/backup/app-$(date +%F).db'"
```

保留策略建议：日备 7 份、周备 4 份、月备 6 份。备份要**异地**，且定期做恢复演练。

`app.db` 增长主要来自 `send_logs` 与 `task_items`。清理历史任务会级联删除明细：

```sql
-- 保留最近 30 天
DELETE FROM tasks WHERE created_at < strftime('%s','now','-30 day');
VACUUM;
```

---

## 7. 升级与回滚

```bash
# 升级
sudo systemctl stop xjweb
sudo cp /usr/local/bin/xjweb /usr/local/bin/xjweb.bak-$(date +%F)
sudo install -m 0755 xjweb-新版本 /usr/local/bin/xjweb
sudo systemctl start xjweb
curl -fsS http://127.0.0.1:8080/api/readyz

# 回滚
sudo systemctl stop xjweb
sudo install -m 0755 /usr/local/bin/xjweb.bak-YYYY-MM-DD /usr/local/bin/xjweb
sudo systemctl start xjweb
```

数据库迁移是**前向**的（启动时自动执行）。回滚二进制前请先恢复对应版本的 `app.db` 备份，否则新迁移的列在旧代码下会被忽略（不致命，但状态可能不一致）。

---

## 8. 监控

| 端点 | 用途 | 鉴权 |
| --- | --- | --- |
| `GET /api/health` | 存活探针 | 无 |
| `GET /api/readyz` | 就绪探针（含 DB ping），503 表示不可服务 | 无 |
| `GET /api/metrics` | Prometheus 文本格式 | 无（务必网络层限制） |
| `GET /api/monitor` | 前端用 CPU/内存采样 | 需登录 |

关键指标：

```
xj_uptime_seconds            进程存活时长
xj_cpu_percent / xj_mem_mb   资源占用
xj_tasks{state="运行中"}      当前在跑的任务数
xj_task_items{state="待发"}   队列深度
xj_smtp_accounts{state="enabled"}  可用邮局数
```

告警建议阈值：

- `xj_task_items{state="待发"}` 持续 10 分钟不降 → 调度卡住
- `xj_smtp_accounts{state="enabled"} == 0` → 全部邮局被停用（连续失败）
- `xj_mem_mb` 接近 `GOMEMLIMIT` → 调大或降低并发

日志走 stdout，由 systemd/journald 收集：

```bash
journalctl -u xjweb -f
journalctl -u xjweb --since "1 hour ago" | grep -i error
```

如需文件日志，交给 journald 或 `rsyslog` 落盘，不要用应用内轮转。

---

## 9. 性能调优

| 参数 | 位置 | 建议 |
| --- | --- | --- |
| `并发线程数` | 界面 → 设置 | 50–200，取决于出口带宽与目标 MX 限流 |
| `每邮局并发上限` | 界面 → 设置 | 3–5，太高容易被中继判为滥发 |
| `特快每连接封数` | 界面 → 设置 | 默认 50，MX 反滥发严格时降到 10–20 |
| `GOMEMLIMIT` | systemd/env | 内存的 70%，如 `1536MiB` |
| `LimitNOFILE` | systemd | 65535 |
| 内核参数 | `/etc/sysctl.d/` | 见下 |

```ini
# /etc/sysctl.d/99-xjmail.conf
net.ipv4.ip_local_port_range = 10000 65000
net.ipv4.tcp_fin_timeout = 15
net.ipv4.tcp_tw_reuse = 1
net.core.somaxconn = 4096
fs.file-max = 200000
```

`sysctl --system` 生效。

---

## 10. 故障排查

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| 启动即退出，日志「数据目录已被另一个实例占用」 | 已有进程持有 `xjweb.lock` | 停掉旧进程；确认不是 systemd 与手工各起了一个 |
| 启动后任务全变「已停止」 | 上次进程被强杀，启动纠偏所致 | 正常行为，界面点「继续」 |
| 进度条不动 | 反代缓冲了 SSE | 按 §4 关闭 `proxy_buffering` |
| 特快模式全是 `451 全部 MX 连接失败 [dns]` | 无 MX 记录且回退失败，或出站 25 被封 | 先 `xjengine -caps` 自检 |
| 特快模式 `SOCKS5 ... general SOCKS server failure` | 代理不让连 25 | 换允许 25 的出口 |
| 邮局模式全部失败 | 授权码/端口/加密方式错 | 界面点「测试」看具体阶段 |
| 界面「所有邮局均不可用」 | 并发占满或连接建立失败 | 看 `xj_smtp_accounts{state="enabled"}` |
| 内存持续上涨 | 任务明细长期堆积 | 清理历史任务并 `VACUUM` |
| 中文姓名变问号 | 名单编码不是 UTF-8 | 用「上传文件」导入，会自动探测 GBK |

---

## 11. 安全清单

- [ ] 已改掉默认管理员密码，并从 env 文件删除 `XJ_ADMIN_PASSWORD`
- [ ] `master.key` 已纳入加密备份，且未提交到代码仓库
- [ ] 对外只暴露反代端口，`8080` 只监听 `127.0.0.1` 或内网
- [ ] `/api/metrics` 在网络层限制为监控网段
- [ ] 已启用 HTTPS，并在反代层加 HSTS
- [ ] systemd 加固项未被注释掉（`ProtectSystem=strict`、`NoNewPrivileges` 等）
- [ ] 数据目录权限 `0700`、env 文件 `0640`
- [ ] 已配置日志留存与告警（失败率、队列深度）
- [ ] 已做一次恢复演练（用备份在干净机器上起服务并登录）
- [ ] 出站 25 仅在确实需要直投时申请解封，并限定出口 IP

---

## 12. 容器部署

```bash
docker compose up -d --build
docker compose logs -f web
curl -fsS http://127.0.0.1:8080/api/readyz
```

注意：

- 容器**不以 root 运行**（`USER app`，uid 10001），`/data` 需要可写
- 单实例锁在 `/data/xjweb.lock`，因此**不要对同一 volume 起多个副本**
- 健康检查用 `/api/readyz`（含 DB ping），比 `/api/health` 更严格
- 需要 25 出站时，容器网络不能走 NAT 屏蔽；必要时配 `network_mode: host`
