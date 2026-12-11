-- 0001_init.sql — 初始结构
-- 目标：SQLite（modernc 纯 Go 驱动）；语法保持贴近标准 SQL，便于后续迁移 PostgreSQL。
-- 约定：时间戳统一 INTEGER（Unix 秒，UTC）；布尔用 INTEGER 0/1；枚举用 TEXT 中文原值。

CREATE TABLE IF NOT EXISTS users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    email         TEXT    NOT NULL UNIQUE,
    display_name  TEXT    NOT NULL DEFAULT '',
    password_hash TEXT    NOT NULL,
    role          TEXT    NOT NULL DEFAULT 'user',   -- user | admin
    disabled      INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
    token_hash TEXT    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    user_agent TEXT    NOT NULL DEFAULT '',
    ip         TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_exp  ON sessions(expires_at);

-- 33 项设置 + 3 项新增，按用户一行。字段名对齐报告表 11。
CREATE TABLE IF NOT EXISTS settings (
    user_id                  INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    concurrency              INTEGER NOT NULL DEFAULT 20,
    per_account_concurrency  INTEGER NOT NULL DEFAULT 3,
    interval_ms              INTEGER NOT NULL DEFAULT 200,
    retries                  INTEGER NOT NULL DEFAULT 2,
    connect_timeout_s        INTEGER NOT NULL DEFAULT 20,
    fail_threshold           INTEGER NOT NULL DEFAULT 5,
    sender_name              TEXT    NOT NULL DEFAULT '',
    sender_user              TEXT    NOT NULL DEFAULT '',
    sender_email_fixed       INTEGER NOT NULL DEFAULT 0,
    sender_email             TEXT    NOT NULL DEFAULT '',
    backtest_enabled         INTEGER NOT NULL DEFAULT 0,
    backtest_every           INTEGER NOT NULL DEFAULT 0,
    backtest_email           TEXT    NOT NULL DEFAULT '',
    mode                     TEXT    NOT NULL DEFAULT '邮局',  -- 邮局 | 特快
    fast_proxy_enabled       INTEGER NOT NULL DEFAULT 0,
    fast_proxy               TEXT    NOT NULL DEFAULT '',
    fast_rotate_every        INTEGER NOT NULL DEFAULT 50,
    fast_dns                 TEXT    NOT NULL DEFAULT '8.8.8.8:53',
    fast_helo                INTEGER NOT NULL DEFAULT 1,
    fast_helo_mode           TEXT    NOT NULL DEFAULT '随机真域名', -- 指定域名|随机真域名|随机文字域名|文件域名
    fast_helo_value          TEXT    NOT NULL DEFAULT '',
    fast_helo_file           TEXT    NOT NULL DEFAULT '',
    fast_helo_suffix         TEXT    NOT NULL DEFAULT '',
    fast_tls                 TEXT    NOT NULL DEFAULT '自动',   -- 无|SSL|StartTLS|自动
    fast_dkim                INTEGER NOT NULL DEFAULT 0,
    fast_dkim_wildcard       INTEGER NOT NULL DEFAULT 0,
    header_disable_mask      INTEGER NOT NULL DEFAULT 0,
    -- 新增（Web 化）
    html_perturb             INTEGER NOT NULL DEFAULT 0,
    utls_profile             TEXT    NOT NULL DEFAULT '随机',
    cert_per_conn            INTEGER NOT NULL DEFAULT 0,
    updated_at               INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS smtp_accounts (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name           TEXT    NOT NULL DEFAULT '',
    host           TEXT    NOT NULL,
    port           INTEGER NOT NULL DEFAULT 465,
    encryption     TEXT    NOT NULL DEFAULT 'SSL',  -- 无|SSL|StartTLS|自动
    username       TEXT    NOT NULL DEFAULT '',
    password_enc   TEXT    NOT NULL DEFAULT '',
    from_email     TEXT    NOT NULL DEFAULT '',
    from_name      TEXT    NOT NULL DEFAULT '',
    per_conn_limit INTEGER NOT NULL DEFAULT 0,
    send_limit     INTEGER NOT NULL DEFAULT 0,
    sent_count     INTEGER NOT NULL DEFAULT 0,
    fail_count     INTEGER NOT NULL DEFAULT 0,
    enabled        INTEGER NOT NULL DEFAULT 1,
    created_at     INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_smtp_dedup ON smtp_accounts(user_id, host, username);
CREATE INDEX IF NOT EXISTS idx_smtp_enabled ON smtp_accounts(user_id, enabled);

CREATE TABLE IF NOT EXISTS proxies (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    url        TEXT    NOT NULL,            -- user:pass@host:port 或 host:port
    label      TEXT    NOT NULL DEFAULT '',
    enabled    INTEGER NOT NULL DEFAULT 1,
    fail_count INTEGER NOT NULL DEFAULT 0,
    ok_count   INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_proxy_dedup ON proxies(user_id, url);

CREATE TABLE IF NOT EXISTS helo_domains (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    domain     TEXT    NOT NULL,
    is_real    INTEGER NOT NULL DEFAULT 0,
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_helo_dedup ON helo_domains(user_id, domain);

CREATE TABLE IF NOT EXISTS dkim_keys (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id         INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    domain          TEXT    NOT NULL DEFAULT '',   -- 空 = 通配兜底
    selector        TEXT    NOT NULL DEFAULT 'mail',
    is_wildcard     INTEGER NOT NULL DEFAULT 0,
    private_key_enc TEXT    NOT NULL,
    public_dns      TEXT    NOT NULL DEFAULT '',   -- 供界面复制的 p= 记录
    active          INTEGER NOT NULL DEFAULT 1,
    created_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_dkim_domain ON dkim_keys(user_id, domain, active);

CREATE TABLE IF NOT EXISTS templates (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id           INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name              TEXT    NOT NULL,
    subject           TEXT    NOT NULL DEFAULT '',
    text_body         TEXT    NOT NULL DEFAULT '',
    html_body         TEXT    NOT NULL DEFAULT '',
    charset           TEXT    NOT NULL DEFAULT 'UTF-8',
    transfer_encoding TEXT    NOT NULL DEFAULT 'base64',
    headers_json      TEXT    NOT NULL DEFAULT '[]',  -- 附加头（[{name,value}]）
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_template_name ON templates(user_id, name);

CREATE TABLE IF NOT EXISTS attachments (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    template_id INTEGER NOT NULL REFERENCES templates(id) ON DELETE CASCADE,
    file_name   TEXT    NOT NULL,
    mime_type   TEXT    NOT NULL DEFAULT 'application/octet-stream',
    size_bytes  INTEGER NOT NULL DEFAULT 0,
    blob        BLOB,
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_attach_tpl ON attachments(template_id);

CREATE TABLE IF NOT EXISTS header_items (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT    NOT NULL,
    value      TEXT    NOT NULL DEFAULT '',
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_header_user ON header_items(user_id);

CREATE TABLE IF NOT EXISTS lists (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT    NOT NULL,
    source     TEXT    NOT NULL DEFAULT 'text', -- text | sql | csv
    count      INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_list_name ON lists(user_id, name);

CREATE TABLE IF NOT EXISTS recipients (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    list_id    INTEGER NOT NULL REFERENCES lists(id) ON DELETE CASCADE,
    email      TEXT    NOT NULL,
    norm_email TEXT    NOT NULL,             -- 去重用：小写 + 去空格
    name       TEXT    NOT NULL DEFAULT '',
    valid      INTEGER NOT NULL DEFAULT 1,   -- 语法是否合法
    status     TEXT    NOT NULL DEFAULT '待发',
    created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_rcpt_dedup ON recipients(list_id, norm_email);
CREATE INDEX IF NOT EXISTS idx_rcpt_list ON recipients(list_id, id);

CREATE TABLE IF NOT EXISTS tasks (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name           TEXT    NOT NULL DEFAULT '',
    mode           TEXT    NOT NULL DEFAULT '邮局',
    state          TEXT    NOT NULL DEFAULT '空闲',  -- 空闲|运行中|已暂停|已停止|已完成|失败
    template_id    INTEGER REFERENCES templates(id) ON DELETE SET NULL,
    list_id        INTEGER REFERENCES lists(id) ON DELETE SET NULL,
    settings_json  TEXT    NOT NULL DEFAULT '{}',    -- 建任务时的设置快照
    counters_json  TEXT    NOT NULL DEFAULT '{}',
    total          INTEGER NOT NULL DEFAULT 0,
    created_at     INTEGER NOT NULL,
    started_at     INTEGER,
    ended_at       INTEGER,
    last_error     TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_task_user ON tasks(user_id, id DESC);

CREATE TABLE IF NOT EXISTS task_items (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id      INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    seq          INTEGER NOT NULL,
    recipient    TEXT    NOT NULL,
    state        TEXT    NOT NULL DEFAULT '待发',  -- 待发|发送中|成功|失败|不存在
    attempts     INTEGER NOT NULL DEFAULT 0,
    last_code    INTEGER NOT NULL DEFAULT 0,
    last_error   TEXT    NOT NULL DEFAULT '',
    account_id   INTEGER,
    message_id   TEXT    NOT NULL DEFAULT '',
    updated_at   INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_item_seq ON task_items(task_id, seq);
CREATE INDEX IF NOT EXISTS idx_item_state ON task_items(task_id, state);

CREATE TABLE IF NOT EXISTS send_logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id     INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    item_id     INTEGER NOT NULL,
    recipient   TEXT    NOT NULL DEFAULT '',
    account     TEXT    NOT NULL DEFAULT '',
    mx_host     TEXT    NOT NULL DEFAULT '',
    smtp_ip     TEXT    NOT NULL DEFAULT '',
    helo        TEXT    NOT NULL DEFAULT '',
    tls_profile TEXT    NOT NULL DEFAULT '',
    ja3         TEXT    NOT NULL DEFAULT '',
    stage       TEXT    NOT NULL DEFAULT '',
    code        INTEGER NOT NULL DEFAULT 0,
    ok          INTEGER NOT NULL DEFAULT 0,
    elapsed_ms  INTEGER NOT NULL DEFAULT 0,
    error       TEXT    NOT NULL DEFAULT '',
    at          INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_slog_task ON send_logs(task_id, id);

CREATE TABLE IF NOT EXISTS backtest_logs (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id   INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    item_seq  INTEGER NOT NULL DEFAULT 0,
    recipient TEXT    NOT NULL DEFAULT '',
    ok        INTEGER NOT NULL DEFAULT 0,
    code      INTEGER NOT NULL DEFAULT 0,
    error     TEXT    NOT NULL DEFAULT '',
    at        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bt_task ON backtest_logs(task_id, id);

CREATE TABLE IF NOT EXISTS probe_runs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       TEXT    NOT NULL,             -- caps|jpcheck|hostsfile|quantumtest
    input      TEXT    NOT NULL DEFAULT '',
    state      TEXT    NOT NULL DEFAULT '运行中',
    total      INTEGER NOT NULL DEFAULT 0,
    done       INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    ended_at   INTEGER
);

CREATE TABLE IF NOT EXISTS probe_results (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id      INTEGER NOT NULL REFERENCES probe_runs(id) ON DELETE CASCADE,
    host        TEXT    NOT NULL DEFAULT '',
    mx          TEXT    NOT NULL DEFAULT '',
    ip          TEXT    NOT NULL DEFAULT '',
    proxy       TEXT    NOT NULL DEFAULT '',
    ok          INTEGER NOT NULL DEFAULT 0,
    code        INTEGER NOT NULL DEFAULT 0,
    tls_version TEXT    NOT NULL DEFAULT '',
    ja3         TEXT    NOT NULL DEFAULT '',
    quantum     INTEGER NOT NULL DEFAULT 0,
    elapsed_ms  INTEGER NOT NULL DEFAULT 0,
    error       TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_pres_run ON probe_results(run_id, id);

CREATE TABLE IF NOT EXISTS audit_logs (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER,
    action  TEXT    NOT NULL,
    target  TEXT    NOT NULL DEFAULT '',
    payload TEXT    NOT NULL DEFAULT '',
    ip      TEXT    NOT NULL DEFAULT '',
    at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_at ON audit_logs(at DESC);
