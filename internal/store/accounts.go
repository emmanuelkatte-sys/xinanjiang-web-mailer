package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
)

// ListAccounts 列出邮局账户。
func (d *DB) ListAccounts(ctx context.Context, userID int64) ([]SMTPAccount, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, name, host, port, encryption, username, password_enc, from_email, from_name,
		       per_conn_limit, send_limit, sent_count, fail_count, enabled, created_at
		FROM smtp_accounts WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SMTPAccount, 0)
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// EnabledAccounts 返回启用且未超发送上限的账户。
func (d *DB) EnabledAccounts(ctx context.Context, userID int64) ([]SMTPAccount, error) {
	all, err := d.ListAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]SMTPAccount, 0, len(all))
	for _, a := range all {
		if !a.Enabled {
			continue
		}
		if a.SendLimit > 0 && a.SentCount >= a.SendLimit {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAccount(rows rowScanner) (SMTPAccount, error) {
	var a SMTPAccount
	var enc string
	var enabled int
	if err := rows.Scan(&a.ID, &a.UserID, &a.Name, &a.Host, &a.Port, &a.Encryption, &a.Username, &enc,
		&a.FromEmail, &a.FromName, &a.PerConnLimit, &a.SendLimit, &a.SentCount, &a.FailCount, &enabled, &a.CreatedAt); err != nil {
		return a, err
	}
	a.Enabled = Bool(enabled)
	a.HasPassword = enc != ""
	return a, nil
}

// SaveAccount 新建或更新账户（ID 为 0 时新建）。
func (d *DB) SaveAccount(ctx context.Context, a SMTPAccount) (int64, error) {
	if strings.TrimSpace(a.Host) == "" {
		return 0, errors.New("主机不能为空")
	}
	if a.Port <= 0 {
		a.Port = 465
	}
	if a.Encryption == "" {
		a.Encryption = config.TLSImplicit
	}
	var sealed string
	if a.Password != "" {
		s, err := d.Box.Seal(a.Password)
		if err != nil {
			return 0, err
		}
		sealed = s
	}
	if a.ID == 0 {
		res, err := d.sql.ExecContext(ctx, `
			INSERT INTO smtp_accounts(user_id, name, host, port, encryption, username, password_enc,
				from_email, from_name, per_conn_limit, send_limit, sent_count, fail_count, enabled, created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,0,0,?,?)`,
			a.UserID, a.Name, a.Host, a.Port, a.Encryption, a.Username, sealed,
			a.FromEmail, a.FromName, a.PerConnLimit, a.SendLimit, Int(a.Enabled), d.Now().Unix())
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return 0, errors.New("已存在相同「主机 + 用户名」的邮局")
			}
			return 0, err
		}
		return res.LastInsertId()
	}
	// 更新：password 为空则保留原密文
	if sealed == "" {
		_, err := d.sql.ExecContext(ctx, `
			UPDATE smtp_accounts SET name=?, host=?, port=?, encryption=?, username=?, from_email=?, from_name=?,
				per_conn_limit=?, send_limit=?, enabled=? WHERE id=? AND user_id=?`,
			a.Name, a.Host, a.Port, a.Encryption, a.Username, a.FromEmail, a.FromName,
			a.PerConnLimit, a.SendLimit, Int(a.Enabled), a.ID, a.UserID)
		return a.ID, err
	}
	_, err := d.sql.ExecContext(ctx, `
		UPDATE smtp_accounts SET name=?, host=?, port=?, encryption=?, username=?, password_enc=?, from_email=?, from_name=?,
			per_conn_limit=?, send_limit=?, enabled=? WHERE id=? AND user_id=?`,
		a.Name, a.Host, a.Port, a.Encryption, a.Username, sealed, a.FromEmail, a.FromName,
		a.PerConnLimit, a.SendLimit, Int(a.Enabled), a.ID, a.UserID)
	return a.ID, err
}

// AccountSecret 取出解密后的密码。
func (d *DB) AccountSecret(ctx context.Context, id int64) (string, error) {
	var sealed string
	err := d.sql.QueryRowContext(ctx, `SELECT password_enc FROM smtp_accounts WHERE id = ?`, id).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return d.Box.Open(sealed)
}

// SetAccountEnabled 勾选/取消。
func (d *DB) SetAccountEnabled(ctx context.Context, userID int64, ids []int64, enabled bool) error {
	if len(ids) == 0 {
		return errors.New("请先勾选邮局")
	}
	q, args := inClause(ids)
	args = append([]any{Int(enabled), userID}, args...)
	_, err := d.sql.ExecContext(ctx,
		`UPDATE smtp_accounts SET enabled = ? WHERE user_id = ? AND id IN (`+q+`)`, args...)
	return err
}

// DeleteAccounts 删除勾选账户。
func (d *DB) DeleteAccounts(ctx context.Context, userID int64, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("请先勾选要删除的邮局")
	}
	q, args := inClause(ids)
	args = append([]any{userID}, args...)
	res, err := d.sql.ExecContext(ctx,
		`DELETE FROM smtp_accounts WHERE user_id = ? AND id IN (`+q+`)`, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ClearAccounts 清空全部账户（二次确认由 API 层保证）。
func (d *DB) ClearAccounts(ctx context.Context, userID int64) (int64, error) {
	res, err := d.sql.ExecContext(ctx, `DELETE FROM smtp_accounts WHERE user_id = ?`, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// MarkAccountResult 更新账户成功/失败计数，达阈值在本轮停用。
//
// 对齐原版 SMTP账户：连续失败达阈值只做「本轮停用」（round_disabled=1），
// 下一轮（新任务）由 ResetRound 恢复，不因历史失败永久拖累账户。
func (d *DB) MarkAccountResult(ctx context.Context, id int64, ok bool, failThreshold int) error {
	if ok {
		_, err := d.sql.ExecContext(ctx,
			`UPDATE smtp_accounts SET sent_count = sent_count + 1, round_sent = round_sent + 1, fail_count = 0 WHERE id = ?`, id)
		return err
	}
	if failThreshold <= 0 {
		failThreshold = 5
	}
	_, err := d.sql.ExecContext(ctx, `
		UPDATE smtp_accounts
		SET fail_count = fail_count + 1,
		    enabled = CASE WHEN fail_count + 1 >= ? THEN 0 ELSE enabled END,
		    round_disabled = CASE WHEN fail_count + 1 >= ? THEN 1 ELSE round_disabled END
		WHERE id = ?`, failThreshold, failThreshold, id)
	return err
}

// ResetRound 在每个任务开始时重置「本轮」状态。
//
// 只恢复由本轮失败停用的账户（round_disabled=1），手动停用的不受影响。
func (d *DB) ResetRound(ctx context.Context, userID int64) error {
	_, err := d.sql.ExecContext(ctx, `
		UPDATE smtp_accounts
		SET enabled = CASE WHEN round_disabled = 1 THEN 1 ELSE enabled END,
		    round_disabled = 0,
		    round_sent = 0,
		    fail_count = 0
		WHERE user_id = ?`, userID)
	return err
}

// ImportAccounts 批量导入邮局文本，按「主机 + 用户名」去重。
//
// 支持行格式：
//
//	host:port|username|password|from_email
//	name,host,port,encryption,username,password,from_email
//	username:password@host:port
//	host:port
func (d *DB) ImportAccounts(ctx context.Context, userID int64, text string, defaultEnc string) (added, skipped int, err error) {
	if defaultEnc == "" {
		defaultEnc = config.TLSImplicit
	}
	lines := strings.Split(text, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		a, perr := parseAccountLine(line, defaultEnc)
		if perr != nil {
			skipped++
			continue
		}
		a.UserID = userID
		a.Enabled = true
		if _, ierr := d.SaveAccount(ctx, a); ierr != nil {
			if strings.Contains(ierr.Error(), "已存在") {
				skipped++
				continue
			}
			return added, skipped, ierr
		}
		added++
	}
	return added, skipped, nil
}

func parseAccountLine(line, defaultEnc string) (SMTPAccount, error) {
	a := SMTPAccount{Encryption: defaultEnc, Port: 465}
	switch {
	case strings.Contains(line, "|"):
		f := splitN(line, "|", 4)
		if len(f) < 2 {
			return a, errors.New("格式错误")
		}
		host, port, err := splitHostPort(f[0], 465)
		if err != nil {
			return a, err
		}
		a.Host, a.Port = host, port
		a.Username = f[1]
		if len(f) > 2 {
			a.Password = f[2]
		}
		if len(f) > 3 {
			a.FromEmail = f[3]
		}
	case strings.Contains(line, ","):
		f := splitN(line, ",", 7)
		a.Name = strings.TrimSpace(f[0])
		if len(f) < 7 {
			return a, errors.New("CSV 字段不足")
		}
		a.Host = strings.TrimSpace(f[1])
		p, _ := strconv.Atoi(strings.TrimSpace(f[2]))
		if p > 0 {
			a.Port = p
		}
		if e := strings.TrimSpace(f[3]); e != "" {
			a.Encryption = e
		}
		a.Username = strings.TrimSpace(f[4])
		a.Password = strings.TrimSpace(f[5])
		a.FromEmail = strings.TrimSpace(f[6])
	case strings.Contains(line, "@"):
		// user:pass@host:port
		at := strings.LastIndex(line, "@")
		cred, hp := line[:at], line[at+1:]
		if i := strings.Index(cred, ":"); i > 0 {
			a.Username, a.Password = cred[:i], cred[i+1:]
		} else {
			a.Username = cred
		}
		host, port, err := splitHostPort(hp, 465)
		if err != nil {
			return a, err
		}
		a.Host, a.Port = host, port
	default:
		host, port, err := splitHostPort(line, 465)
		if err != nil {
			return a, err
		}
		a.Host, a.Port = host, port
	}
	if a.Host == "" {
		return a, errors.New("主机为空")
	}
	if a.Name == "" {
		a.Name = a.Host
	}
	if a.FromEmail == "" && a.Username != "" && strings.Contains(a.Username, "@") {
		a.FromEmail = a.Username
	}
	return a, nil
}

func splitHostPort(s string, defPort int) (string, int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", 0, errors.New("主机为空")
	}
	if i := strings.LastIndex(s, ":"); i > 0 && !strings.Contains(s[i+1:], "]") {
		if p, err := strconv.Atoi(s[i+1:]); err == nil {
			return strings.TrimSpace(s[:i]), p, nil
		}
	}
	return s, defPort, nil
}

func splitN(s, sep string, n int) []string {
	parts := strings.SplitN(s, sep, n)
	out := make([]string, len(parts))
	for i := range parts {
		out[i] = strings.TrimSpace(parts[i])
	}
	return out
}

func inClause(ids []int64) (string, []any) {
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	return strings.Join(ph, ","), args
}

// AccountByID 取单个账户。
func (d *DB) AccountByID(ctx context.Context, userID, id int64) (SMTPAccount, error) {
	row := d.sql.QueryRowContext(ctx, `
		SELECT id, user_id, name, host, port, encryption, username, password_enc, from_email, from_name,
		       per_conn_limit, send_limit, sent_count, fail_count, enabled, created_at
		FROM smtp_accounts WHERE user_id = ? AND id = ?`, userID, id)
	a, err := scanAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// ResetAccountCounters 清零失败计数并重新启用。
func (d *DB) ResetAccountCounters(ctx context.Context, userID int64, ids []int64) error {
	if len(ids) == 0 {
		return fmt.Errorf("请先勾选邮局")
	}
	q, args := inClause(ids)
	args = append([]any{userID}, args...)
	_, err := d.sql.ExecContext(ctx,
		`UPDATE smtp_accounts SET fail_count = 0, enabled = 1 WHERE user_id = ? AND id IN (`+q+`)`, args...)
	return err
}
