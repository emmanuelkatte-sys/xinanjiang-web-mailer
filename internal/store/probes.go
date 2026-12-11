package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/probe"
)

// CreateProbeRun 建探测作业。
func (d *DB) CreateProbeRun(ctx context.Context, userID int64, kind, input string, total int) (int64, error) {
	res, err := d.sql.ExecContext(ctx, `
		INSERT INTO probe_runs(user_id, kind, input, state, total, done, created_at)
		VALUES(?,?,?,'运行中',?,0,?)`, userID, kind, trimTo(input, 4000), total, d.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// AddProbeResults 批量写入结果，并推进 done。
func (d *DB) AddProbeResults(ctx context.Context, runID int64, items []probe.Item) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO probe_results(run_id, host, mx, ip, proxy, ok, code, tls_version, ja3, quantum, elapsed_ms, error)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, it := range items {
		if _, err := stmt.ExecContext(ctx, runID, it.Host, it.MX, it.IP, it.Proxy, Int(it.OK), it.Code,
			it.TLSVersion, it.JA3, Int(it.Quantum), it.ElapsedMS, trimTo(it.Error, 500)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE probe_runs SET done = (SELECT COUNT(1) FROM probe_results WHERE run_id = ?) WHERE id = ?`,
		runID, runID); err != nil {
		return err
	}
	return tx.Commit()
}

// FinishProbeRun 结束作业。
func (d *DB) FinishProbeRun(ctx context.Context, runID int64, state string) error {
	_, err := d.sql.ExecContext(ctx,
		`UPDATE probe_runs SET state = ?, ended_at = ? WHERE id = ?`, state, d.Now().Unix(), runID)
	return err
}

// ListProbeRuns 列出探测作业。
func (d *DB) ListProbeRuns(ctx context.Context, userID int64, limit int) ([]ProbeRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, kind, input, state, total, done, created_at, ended_at
		FROM probe_runs WHERE user_id = ? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ProbeRun, 0)
	for rows.Next() {
		var r ProbeRun
		var ended sql.NullInt64
		if err := rows.Scan(&r.ID, &r.UserID, &r.Kind, &r.Input, &r.State, &r.Total, &r.Done, &r.CreatedAt, &ended); err != nil {
			return nil, err
		}
		r.EndedAt = nullInt(ended)
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetProbeRun 取单个作业。
func (d *DB) GetProbeRun(ctx context.Context, userID, id int64) (ProbeRun, error) {
	var r ProbeRun
	var ended sql.NullInt64
	err := d.sql.QueryRowContext(ctx, `
		SELECT id, user_id, kind, input, state, total, done, created_at, ended_at
		FROM probe_runs WHERE id = ? AND user_id = ?`, id, userID).
		Scan(&r.ID, &r.UserID, &r.Kind, &r.Input, &r.State, &r.Total, &r.Done, &r.CreatedAt, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.EndedAt = nullInt(ended)
	return r, err
}

// ListProbeResults 读结果。
func (d *DB) ListProbeResults(ctx context.Context, runID int64, limit int) ([]ProbeResult, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, run_id, host, mx, ip, proxy, ok, code, tls_version, ja3, quantum, elapsed_ms, error
		FROM probe_results WHERE run_id = ? ORDER BY id LIMIT ?`, runID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ProbeResult, 0)
	for rows.Next() {
		var p ProbeResult
		var ok, quantum int
		if err := rows.Scan(&p.ID, &p.RunID, &p.Host, &p.MX, &p.IP, &p.Proxy, &ok, &p.Code,
			&p.TLSVersion, &p.JA3, &quantum, &p.ElapsedMS, &p.Error); err != nil {
			return nil, err
		}
		p.OK = Bool(ok)
		p.Quantum = Bool(quantum)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ExportProbeCSV 生成 CSV 文本。
func (d *DB) ExportProbeCSV(ctx context.Context, runID int64) (string, error) {
	items, err := d.ListProbeResults(ctx, runID, 2000)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("host,mx,ip,proxy,ok,code,tls_version,ja3,quantum,elapsed_ms,error\r\n")
	for _, p := range items {
		fmt.Fprintf(&b, "%s,%s,%s,%s,%t,%d,%s,%s,%t,%d,%s\r\n",
			csvEscape(p.Host), csvEscape(p.MX), csvEscape(p.IP), csvEscape(p.Proxy),
			p.OK, p.Code, csvEscape(p.TLSVersion), csvEscape(p.JA3), p.Quantum, p.ElapsedMS, csvEscape(p.Error))
	}
	return b.String(), nil
}

func csvEscape(s string) string {
	if strings.ContainsAny(s, ",\"\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// ── 审计 ──

// AddAudit 写审计。
func (d *DB) AddAudit(ctx context.Context, userID *int64, action, target, payload, ip string) error {
	_, err := d.sql.ExecContext(ctx, `
		INSERT INTO audit_logs(user_id, action, target, payload, ip, at) VALUES(?,?,?,?,?,?)`,
		userID, action, trimTo(target, 256), trimTo(payload, 2000), trimTo(ip, 64), d.Now().Unix())
	if err != nil {
		return err
	}
	return nil
}

// ListAudit 读审计。
func (d *DB) ListAudit(ctx context.Context, limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, action, target, payload, ip, at FROM audit_logs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuditLog, 0)
	for rows.Next() {
		var a AuditLog
		var uid sql.NullInt64
		if err := rows.Scan(&a.ID, &uid, &a.Action, &a.Target, &a.Payload, &a.IP, &a.At); err != nil {
			return nil, err
		}
		a.UserID = nullInt(uid)
		out = append(out, a)
	}
	return out, rows.Err()
}
