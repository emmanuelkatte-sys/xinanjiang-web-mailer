package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
)

// ListLists 列出收件人列表。
func (d *DB) ListLists(ctx context.Context, userID int64) ([]List, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, name, source, count, created_at FROM lists WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]List, 0)
	for rows.Next() {
		var l List
		if err := rows.Scan(&l.ID, &l.UserID, &l.Name, &l.Source, &l.Count, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SaveList 新建或重命名列表。
func (d *DB) SaveList(ctx context.Context, l List) (int64, error) {
	if strings.TrimSpace(l.Name) == "" {
		return 0, errors.New("列表名称不能为空")
	}
	if l.Source == "" {
		l.Source = "text"
	}
	if l.ID == 0 {
		res, err := d.sql.ExecContext(ctx,
			`INSERT INTO lists(user_id, name, source, count, created_at) VALUES(?,?,?,0,?)`,
			l.UserID, l.Name, l.Source, d.Now().Unix())
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return 0, errors.New("同名列表已存在")
			}
			return 0, err
		}
		return res.LastInsertId()
	}
	_, err := d.sql.ExecContext(ctx, `UPDATE lists SET name = ? WHERE id = ? AND user_id = ?`, l.Name, l.ID, l.UserID)
	return l.ID, err
}

// DeleteList 删除列表（收件人级联）。
func (d *DB) DeleteList(ctx context.Context, userID, id int64) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM lists WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// ImportResult 是导入结果，字段与界面回显一一对应。
type ImportResult struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"`
	Invalid int `json:"invalid"`
	Message string `json:"message"`
}

// ImportRecipients 导入收件人文本。
//
// 支持的每行格式：
//
//	a@b.com
//	a@b.com,姓名
//	姓名 <a@b.com>
func (d *DB) ImportRecipients(ctx context.Context, listID int64, text string) (ImportResult, error) {
	res := ImportResult{}
	tx, err := d.sql.Begin()
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx,
		`INSERT OR IGNORE INTO recipients(list_id, email, norm_email, name, valid, status, created_at, vars_json)
		 VALUES(?,?,?,?,?,?,?,?)`)
	if err != nil {
		return res, err
	}
	defer stmt.Close()

	now := d.Now().Unix()
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		addr, name, vars := parseRecipient(line)
		if addr == "" {
			continue
		}
		valid := 1
		if _, perr := mail.ParseAddress(addr); perr != nil {
			valid = 0
			res.Invalid++
		}
		norm := config.NormalizeEmail(addr)
		r, ierr := stmt.ExecContext(ctx, listID, addr, norm, name, valid, config.StatePending, now, encodeVars(vars))
		if ierr != nil {
			return res, ierr
		}
		if n, _ := r.RowsAffected(); n == 0 {
			res.Skipped++
			continue
		}
		res.Added++
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE lists SET count = (SELECT COUNT(1) FROM recipients WHERE list_id = ?) WHERE id = ?`,
		listID, listID); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	res.Message = "导入完成：新增 " + itoa(res.Added) + " 个，跳过重复 " + itoa(res.Skipped) + " 个"
	if res.Invalid > 0 {
		res.Message += "，其中 " + itoa(res.Invalid) + " 个格式无效"
	}
	return res, nil
}

// parseRecipient 解析一行收件人。
//
// 支持：
//
//	a@b.com
//	a@b.com,姓名
//	a@b.com,姓名,key=value;key2=value2      ← 收件人级自定义变量（原版 收件人.变量）
//	姓名 <a@b.com>
func parseRecipient(line string) (addr, name string, vars map[string]string) {
	if i := strings.Index(line, "<"); i >= 0 {
		if j := strings.LastIndex(line, ">"); j > i {
			addr = strings.TrimSpace(line[i+1 : j])
			name = strings.Trim(strings.TrimSpace(line[:i]), `"`)
			return addr, name, nil
		}
	}
	sep := ","
	if !strings.Contains(line, ",") && strings.Contains(line, "|") {
		sep = "|"
	}
	if strings.Contains(line, sep) {
		f := strings.SplitN(line, sep, 3)
		addr = strings.TrimSpace(f[0])
		if len(f) > 1 {
			name = strings.TrimSpace(f[1])
		}
		if len(f) > 2 {
			vars = parseVarPairs(f[2])
		}
		return addr, name, vars
	}
	return strings.TrimSpace(line), "", nil
}

// parseVarPairs 解析 k=v;k2=v2 形式的变量对。
func parseVarPairs(s string) map[string]string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	out := map[string]string{}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '&' }) {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.TrimSpace(kv[0])
		if k == "" {
			continue
		}
		out[k] = strings.TrimSpace(kv[1])
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func encodeVars(v map[string]string) string {
	if len(v) == 0 {
		return "{}"
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func decodeVars(s string) map[string]string {
	s = strings.TrimSpace(s)
	if s == "" || s == "{}" || s == "null" {
		return nil
	}
	out := map[string]string{}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}

// ListRecipients 分页读取收件人。
func (d *DB) ListRecipients(ctx context.Context, listID int64, offset, limit int) ([]Recipient, int, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var total int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(1) FROM recipients WHERE list_id = ?`, listID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, list_id, email, norm_email, name, valid, status, created_at FROM recipients
		WHERE list_id = ? ORDER BY id LIMIT ? OFFSET ?`, listID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Recipient, 0)
	for rows.Next() {
		var r Recipient
		var valid int
		if err := rows.Scan(&r.ID, &r.ListID, &r.Email, &r.NormEmail, &r.Name, &valid, &r.Status, &r.CreatedAt); err != nil {
			return nil, 0, err
		}
		r.Valid = Bool(valid)
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// ResetListStatus 把列表内收件人状态复位为“待发”。
func (d *DB) ResetListStatus(ctx context.Context, listID int64) error {
	_, err := d.sql.ExecContext(ctx,
		`UPDATE recipients SET status = ? WHERE list_id = ?`, config.StatePending, listID)
	return err
}

// ListCount 返回列表人数。
func (d *DB) ListCount(ctx context.Context, listID int64) (int, error) {
	var n int
	err := d.sql.QueryRowContext(ctx, `SELECT COUNT(1) FROM recipients WHERE list_id = ?`, listID).Scan(&n)
	return n, err
}

// RecipientEntry 是建任务时需要的收件人最小信息（邮箱 + 姓名 + 自定义变量）。
type RecipientEntry struct {
	Email string
	Name  string
	Vars  map[string]string
}

// PendingRecipients 返回列表中语法有效的收件人（建任务用），携带姓名。
func (d *DB) PendingRecipients(ctx context.Context, listID int64) ([]RecipientEntry, error) {
	rows, err := d.sql.QueryContext(ctx,
		`SELECT email, name, vars_json FROM recipients WHERE list_id = ? AND valid = 1 ORDER BY id`, listID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RecipientEntry, 0)
	for rows.Next() {
		var e RecipientEntry
		var varsJSON string
		if err := rows.Scan(&e.Email, &e.Name, &varsJSON); err != nil {
			return nil, err
		}
		e.Vars = decodeVars(varsJSON)
		out = append(out, e)
	}
	return out, rows.Err()
}

// PendingRecipientEmails 返回列表中“待发”的邮箱（兼容旧调用）。
func (d *DB) PendingRecipientEmails(ctx context.Context, listID int64) ([]string, error) {
	entries, err := d.PendingRecipients(ctx, listID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Email)
	}
	return out, nil
}

var _ = sql.ErrNoRows
