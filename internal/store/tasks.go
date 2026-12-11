package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/header"
)

// CreateTaskInput 是建任务的入参。
type CreateTaskInput struct {
	UserID     int64
	Name       string
	Mode       string
	TemplateID int64
	ListID     int64
	Settings   config.Settings
}

// CreateTask 建任务并铺开 task_items（逐个收件人一行）。
func (d *DB) CreateTask(ctx context.Context, in CreateTaskInput) (Task, error) {
	var t Task
	if in.Name == "" {
		in.Name = "任务 " + d.Now().Format("2006-01-02 15:04")
	}
	if in.Mode == "" {
		in.Mode = in.Settings.Mode
	}
	emails, err := d.PendingRecipients(ctx, in.ListID)
	if err != nil {
		return t, err
	}
	if len(emails) == 0 {
		return t, errors.New("收件人列表为空，请先导入收件人")
	}
	settingsJSON, _ := json.Marshal(in.Settings)
	counters := Counters{Total: len(emails), Pending: len(emails)}
	countersJSON, _ := json.Marshal(counters)

	tx, err := d.sql.Begin()
	if err != nil {
		return t, err
	}
	defer func() { _ = tx.Rollback() }()

	now := d.Now().Unix()
	res, err := tx.ExecContext(ctx, `
		INSERT INTO tasks(user_id, name, mode, state, template_id, list_id, settings_json, counters_json, total, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		in.UserID, in.Name, in.Mode, config.TaskIdle, in.TemplateID, in.ListID, string(settingsJSON), string(countersJSON), len(emails), now)
	if err != nil {
		return t, err
	}
	taskID, err := res.LastInsertId()
	if err != nil {
		return t, err
	}
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO task_items(task_id, seq, recipient, rcpt_name, vars_json, state, attempts, last_code, last_error, updated_at)
		 VALUES(?,?,?,?,?,?,0,0,'',?)`)
	if err != nil {
		return t, err
	}
	defer stmt.Close()
	for i, e := range emails {
		if _, err := stmt.ExecContext(ctx, taskID, i+1, e.Email, e.Name, encodeVars(e.Vars), config.StatePending, now); err != nil {
			return t, err
		}
	}
	if err := tx.Commit(); err != nil {
		return t, err
	}
	return d.GetTask(ctx, in.UserID, taskID)
}

// GetTask 取任务。
func (d *DB) GetTask(ctx context.Context, userID, id int64) (Task, error) {
	row := d.sql.QueryRowContext(ctx, `
		SELECT id, user_id, name, mode, state, template_id, list_id, settings_json, counters_json, total,
		       created_at, started_at, ended_at, last_error
		FROM tasks WHERE id = ? AND user_id = ?`, id, userID)
	return scanTask(row)
}

type taskScanner interface{ Scan(dest ...any) error }

func scanTask(r taskScanner) (Task, error) {
	var t Task
	var tmpl, list sql.NullInt64
	var started, ended sql.NullInt64
	err := r.Scan(&t.ID, &t.UserID, &t.Name, &t.Mode, &t.State, &tmpl, &list, &t.SettingsJSON, &t.CountersJSON,
		&t.Total, &t.CreatedAt, &started, &ended, &t.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	if tmpl.Valid {
		v := tmpl.Int64
		t.TemplateID = &v
	}
	if list.Valid {
		v := list.Int64
		t.ListID = &v
	}
	t.StartedAt = nullInt(started)
	t.EndedAt = nullInt(ended)
	return t, nil
}

// TaskByID 按 ID 取任务（不校验归属，供调度器内部使用）。
func (d *DB) TaskByID(ctx context.Context, id int64) (Task, error) {
	row := d.sql.QueryRowContext(ctx, `
		SELECT id, user_id, name, mode, state, template_id, list_id, settings_json, counters_json, total,
		       created_at, started_at, ended_at, last_error
		FROM tasks WHERE id = ?`, id)
	return scanTask(row)
}

// ListTasks 列出任务。
func (d *DB) ListTasks(ctx context.Context, userID int64, limit int) ([]Task, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, name, mode, state, template_id, list_id, settings_json, counters_json, total,
		       created_at, started_at, ended_at, last_error
		FROM tasks WHERE user_id = ? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Task, 0)
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TaskSettings 解析任务的设置快照。
func (t Task) TaskSettings() (config.Settings, error) {
	def := config.Default()
	if strings.TrimSpace(t.SettingsJSON) == "" {
		return def, nil
	}
	var s config.Settings
	if err := json.Unmarshal([]byte(t.SettingsJSON), &s); err != nil {
		return def, err
	}
	return s, nil
}

// TaskCounters 解析计数快照。
func (t Task) TaskCounters() Counters {
	var c Counters
	_ = json.Unmarshal([]byte(t.CountersJSON), &c)
	if c.Total == 0 {
		c.Total = t.Total
	}
	return c
}

// SetTaskState 改任务状态并维护时间戳。
func (d *DB) SetTaskState(ctx context.Context, taskID int64, state string) error {
	now := d.Now().Unix()
	switch state {
	case config.TaskRunning:
		_, err := d.sql.ExecContext(ctx,
			`UPDATE tasks SET state = ?, started_at = COALESCE(started_at, ?), ended_at = NULL WHERE id = ?`,
			state, now, taskID)
		return err
	case config.TaskDone, config.TaskStopped, config.TaskFailed:
		_, err := d.sql.ExecContext(ctx, `UPDATE tasks SET state = ?, ended_at = ? WHERE id = ?`, state, now, taskID)
		return err
	default:
		_, err := d.sql.ExecContext(ctx, `UPDATE tasks SET state = ? WHERE id = ?`, state, taskID)
		return err
	}
}

// UpdateTaskCounters 写入计数快照。
func (d *DB) UpdateTaskCounters(ctx context.Context, taskID int64, c Counters) error {
	raw, _ := json.Marshal(c)
	_, err := d.sql.ExecContext(ctx, `UPDATE tasks SET counters_json = ? WHERE id = ?`, string(raw), taskID)
	return err
}

// SetTaskError 记录任务级错误。
func (d *DB) SetTaskError(ctx context.Context, taskID int64, msg string) error {
	_, err := d.sql.ExecContext(ctx, `UPDATE tasks SET last_error = ? WHERE id = ?`, trimTo(msg, 2000), taskID)
	return err
}

// ClaimItems 原子地取一批“待发”项并置为“发送中”。
func (d *DB) ClaimItems(ctx context.Context, taskID int64, limit int) ([]TaskItem, error) {
	if limit <= 0 {
		limit = 20
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx,
		`SELECT id FROM task_items WHERE task_id = ? AND state = ? ORDER BY seq LIMIT ?`,
		taskID, config.StatePending, limit)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) == 0 {
		return nil, nil
	}
	q, args := inClause(ids)
	args = append([]any{config.StateSending, d.Now().Unix()}, args...)
	if _, err := tx.ExecContext(ctx,
		`UPDATE task_items SET state = ?, updated_at = ? WHERE id IN (`+q+`)`, args...); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.itemsByIDs(ctx, ids)
}

func (d *DB) itemsByIDs(ctx context.Context, ids []int64) ([]TaskItem, error) {
	q, args := inClause(ids)
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, task_id, seq, recipient, rcpt_name, vars_json, state, attempts, last_code, last_error, account_id, message_id, updated_at
		FROM task_items WHERE id IN (`+q+`) ORDER BY seq`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TaskItem, 0)
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func scanItem(r rowScanner) (TaskItem, error) {
	var it TaskItem
	var acc sql.NullInt64
	var varsJSON string
	err := r.Scan(&it.ID, &it.TaskID, &it.Seq, &it.Recipient, &it.RcptName, &varsJSON, &it.State, &it.Attempts,
		&it.LastCode, &it.LastError, &acc, &it.MessageID, &it.UpdatedAt)
	if err != nil {
		return it, err
	}
	it.AccountID = nullInt(acc)
	it.Vars = decodeVars(varsJSON)
	return it, nil
}

// FinishItem 写入单封终态。
func (d *DB) FinishItem(ctx context.Context, itemID int64, state string, code int, errMsg, messageID string, accountID *int64) error {
	var acc any
	if accountID != nil {
		acc = *accountID
	}
	_, err := d.sql.ExecContext(ctx, `
		UPDATE task_items SET state = ?, attempts = attempts + 1, last_code = ?, last_error = ?,
			message_id = ?, account_id = ?, updated_at = ?
		WHERE id = ?`,
		state, code, trimTo(errMsg, 1000), messageID, acc, d.Now().Unix(), itemID)
	return err
}

// RequeueItem 把项放回待发（重试用）。
func (d *DB) RequeueItem(ctx context.Context, itemID int64, errMsg string) error {
	_, err := d.sql.ExecContext(ctx, `
		UPDATE task_items SET state = ?, attempts = attempts + 1, last_error = ?, updated_at = ? WHERE id = ?`,
		config.StatePending, trimTo(errMsg, 1000), d.Now().Unix(), itemID)
	return err
}

// ResetTaskItems 把“发送中/失败/不存在”复位为待发（重跑用）。
func (d *DB) ResetTaskItems(ctx context.Context, taskID int64) error {
	_, err := d.sql.ExecContext(ctx, `
		UPDATE task_items SET state = ?, attempts = 0, last_code = 0, last_error = ''
		WHERE task_id = ? AND state <> ?`, config.StatePending, taskID, config.StateOK)
	return err
}

// RecomputeCounters 按 DB 实际状态重算计数。
func (d *DB) RecomputeCounters(ctx context.Context, taskID int64) (Counters, error) {
	var c Counters
	rows, err := d.sql.QueryContext(ctx, `SELECT state, COUNT(1) FROM task_items WHERE task_id = ? GROUP BY state`, taskID)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return c, err
		}
		switch state {
		case config.StatePending:
			c.Pending = n
		case config.StateSending:
			c.Sending = n
		case config.StateOK:
			c.OK = n
		case config.StateFail:
			c.Fail = n
		case config.StateNoSuch:
			c.NoSuch = n
		}
		c.Total += n
	}
	if err := rows.Err(); err != nil {
		return c, err
	}
	var attempts int
	_ = d.sql.QueryRowContext(ctx, `SELECT COALESCE(SUM(attempts),0) FROM task_items WHERE task_id = ?`, taskID).Scan(&attempts)
	c.Attempts = attempts
	_ = d.sql.QueryRowContext(ctx, `SELECT COUNT(1) FROM backtest_logs WHERE task_id = ? AND ok = 1`, taskID).Scan(&c.BacktestOK)
	_ = d.sql.QueryRowContext(ctx, `SELECT COUNT(1) FROM backtest_logs WHERE task_id = ? AND ok = 0`, taskID).Scan(&c.BacktestNg)
	return c, nil
}

// InsertSendLog 写投递明细。
func (d *DB) InsertSendLog(ctx context.Context, l SendLog) error {
	_, err := d.sql.ExecContext(ctx, `
		INSERT INTO send_logs(task_id, item_id, recipient, account, mx_host, smtp_ip, helo, tls_profile, ja3, stage, code, ok, elapsed_ms, error, at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		l.TaskID, l.ItemID, l.Recipient, l.Account, l.MXHost, l.SMTPIP, l.HELO, l.TLSProfile, l.JA3,
		l.Stage, l.Code, Int(l.OK), l.ElapsedMS, trimTo(l.Error, 1000), d.Now().Unix())
	return err
}

// InsertBacktestLog 写回测记录。
func (d *DB) InsertBacktestLog(ctx context.Context, l BacktestLog) error {
	_, err := d.sql.ExecContext(ctx, `
		INSERT INTO backtest_logs(task_id, item_seq, recipient, ok, code, error, at) VALUES(?,?,?,?,?,?,?)`,
		l.TaskID, l.ItemSeq, l.Recipient, Int(l.OK), l.Code, trimTo(l.Error, 1000), d.Now().Unix())
	return err
}

// ListSendLogs 读取明细。
func (d *DB) ListSendLogs(ctx context.Context, taskID int64, limit int) ([]SendLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, task_id, item_id, recipient, account, mx_host, smtp_ip, helo, tls_profile, ja3, stage, code, ok, elapsed_ms, error, at
		FROM send_logs WHERE task_id = ? ORDER BY id DESC LIMIT ?`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SendLog, 0)
	for rows.Next() {
		var l SendLog
		var ok int
		if err := rows.Scan(&l.ID, &l.TaskID, &l.ItemID, &l.Recipient, &l.Account, &l.MXHost, &l.SMTPIP,
			&l.HELO, &l.TLSProfile, &l.JA3, &l.Stage, &l.Code, &ok, &l.ElapsedMS, &l.Error, &l.At); err != nil {
			return nil, err
		}
		l.OK = Bool(ok)
		out = append(out, l)
	}
	return out, rows.Err()
}

// ExportKind 是四类导出 + 未发送。
type ExportKind string

// 导出种类（文件名与报告一致）。
const (
	ExportOK      ExportKind = "ok"      // 发送成功.txt
	ExportFail    ExportKind = "fail"    // 发送失败.txt
	ExportNoSuch  ExportKind = "nosuch"  // 550不存在.txt
	ExportPending ExportKind = "pending" // 未发送.txt
	ExportErrors  ExportKind = "errors"  // 错误日志.txt
)

// ExportFile 返回文件名与内容。
func (d *DB) ExportFile(ctx context.Context, taskID int64, kind ExportKind) (string, []byte, error) {
	switch kind {
	case ExportOK, ExportFail, ExportNoSuch, ExportPending:
		state := map[ExportKind]string{
			ExportOK:      config.StateOK,
			ExportFail:    config.StateFail,
			ExportNoSuch:  config.StateNoSuch,
			ExportPending: config.StatePending,
		}[kind]
		rows, err := d.sql.QueryContext(ctx,
			`SELECT recipient FROM task_items WHERE task_id = ? AND state = ? ORDER BY seq`, taskID, state)
		if err != nil {
			return "", nil, err
		}
		defer rows.Close()
		var b strings.Builder
		n := 0
		for rows.Next() {
			var e string
			if err := rows.Scan(&e); err != nil {
				return "", nil, err
			}
			b.WriteString(e)
			b.WriteString("\r\n")
			n++
		}
		names := map[ExportKind]string{
			ExportOK:      "发送成功.txt",
			ExportFail:    "发送失败.txt",
			ExportNoSuch:  "550不存在.txt",
			ExportPending: "未发送.txt",
		}
		return names[kind], []byte(b.String()), rows.Err()

	case ExportErrors:
		rows, err := d.sql.QueryContext(ctx, `
			SELECT recipient, stage, code, error FROM send_logs
			WHERE task_id = ? AND ok = 0 ORDER BY id`, taskID)
		if err != nil {
			return "", nil, err
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var rcpt, stage, msg string
			var code int
			if err := rows.Scan(&rcpt, &stage, &code, &msg); err != nil {
				return "", nil, err
			}
			fmt.Fprintf(&b, "%s\t%d\t%s\t%s\r\n", rcpt, code, stage, msg)
		}
		return "错误日志.txt", []byte(b.String()), rows.Err()
	}
	return "", nil, errors.New("未知导出类型")
}

// TaskSummary 是概览页需要的聚合。
type TaskSummary struct {
	Task     Task     `json:"task"`
	Counters Counters `json:"counters"`
	Recent   []SendLog `json:"recent"`
}

// Summary 组装任务摘要。
func (d *DB) Summary(ctx context.Context, userID, taskID int64) (TaskSummary, error) {
	t, err := d.GetTask(ctx, userID, taskID)
	if err != nil {
		return TaskSummary{}, err
	}
	c, err := d.RecomputeCounters(ctx, taskID)
	if err != nil {
		return TaskSummary{}, err
	}
	logs, err := d.ListSendLogs(ctx, taskID, 30)
	if err != nil {
		return TaskSummary{}, err
	}
	return TaskSummary{Task: t, Counters: c, Recent: logs}, nil
}

// ExtraHeaders 把 header_items 转成引擎配置里的附加头。
func (d *DB) ExtraHeaders(ctx context.Context, userID int64) ([]header.Header, error) {
	items, err := d.ListHeaderItems(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]header.Header, 0, len(items))
	for _, it := range items {
		if it.Enabled {
			out = append(out, header.H(it.Name, it.Value))
		}
	}
	return out, nil
}
