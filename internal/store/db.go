// Package store 提供 SQLite 仓储。使用 modernc.org/sqlite（纯 Go，CGO_ENABLED=0）。
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/secretbox"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// DB 是仓储根。
type DB struct {
	sql *sql.DB
	// Box 负责敏感字段的静态加密（SMTP 密码、DKIM 私钥）。
	Box *secretbox.Box
	// Now 可在测试中替换。
	Now func() time.Time
}

// Open 打开（并在需要时创建）数据库，随后执行迁移。
func Open(dsn string, box *secretbox.Box) (*DB, error) {
	if dsn == "" {
		dsn = "data/app.db"
	}
	if !strings.Contains(dsn, "?") {
		dsn += "?_pragma=busy_timeout(8000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	}
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败：%w", err)
	}
	// SQLite 写并发有限，连接数保持保守。
	conn.SetMaxOpenConns(8)
	conn.SetMaxIdleConns(4)
	conn.SetConnMaxLifetime(time.Hour)
	if err := conn.PingContext(context.Background()); err != nil {
		return nil, fmt.Errorf("数据库不可用：%w", err)
	}
	db := &DB{sql: conn, Box: box, Now: time.Now}
	if err := db.migrate(); err != nil {
		return nil, err
	}
	return db, nil
}

// Close 关闭。
func (d *DB) Close() error { return d.sql.Close() }

// SQL 暴露底层句柄（供需要事务的调用方使用）。
func (d *DB) SQL() *sql.DB { return d.sql }

// migrate 按文件名顺序执行 migrations/*.sql，已执行的记录在 schema_migrations。
func (d *DB) migrate() error {
	if _, err := d.sql.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at INTEGER NOT NULL
	)`); err != nil {
		return fmt.Errorf("初始化迁移表失败：%w", err)
	}
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("读取迁移目录失败：%w", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		var exists int
		err := d.sql.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, name).Scan(&exists)
		if err != nil {
			return fmt.Errorf("查询迁移状态失败：%w", err)
		}
		if exists > 0 {
			continue
		}
		raw, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := d.sql.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(raw)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("执行迁移 %s 失败：%w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, name, d.Now().Unix()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// MigrateDown 用于测试：删除全部表（危险，仅开发期用）。
func (d *DB) MigrateDown() error {
	rows, err := d.sql.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return err
		}
		names = append(names, n)
	}
	for _, n := range names {
		if _, err := d.sql.Exec(`DROP TABLE IF EXISTS "` + n + `"`); err != nil {
			return err
		}
	}
	return nil
}

// ErrNotFound 是统一的“记录不存在”。
var ErrNotFound = errors.New("记录不存在")

// Bool 把 SQLite 的 0/1 转 bool。
func Bool(i int) bool { return i != 0 }

// Int 把 bool 转 0/1。
func Int(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nullInt 返回可为空的 int64。
func nullInt(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}
