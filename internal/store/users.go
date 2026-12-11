package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// CreateUser 创建账号，返回 ID。
func (d *DB) CreateUser(ctx context.Context, email, displayName, password, role string) (int64, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || !strings.Contains(email, "@") {
		return 0, errors.New("邮箱格式不正确")
	}
	if len(password) < 8 {
		return 0, errors.New("密码至少 8 位")
	}
	if role == "" {
		role = "user"
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return 0, fmt.Errorf("密码哈希失败：%w", err)
	}
	res, err := d.sql.ExecContext(ctx,
		`INSERT INTO users(email, display_name, password_hash, role, disabled, created_at) VALUES(?,?,?,?,0,?)`,
		email, displayName, string(hash), role, d.Now().Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, errors.New("该邮箱已注册")
		}
		return 0, err
	}
	return res.LastInsertId()
}

// Authenticate 校验账号密码。
func (d *DB) Authenticate(ctx context.Context, email, password string) (User, error) {
	u, err := d.UserByEmail(ctx, email)
	if err != nil {
		return User{}, err
	}
	if u.Disabled {
		return User{}, errors.New("账号已禁用")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return User{}, errors.New("邮箱或密码不正确")
	}
	return u, nil
}

// UserByEmail 按邮箱取用户。
func (d *DB) UserByEmail(ctx context.Context, email string) (User, error) {
	row := d.sql.QueryRowContext(ctx,
		`SELECT id, email, display_name, role, disabled, created_at, password_hash FROM users WHERE email = ?`,
		strings.ToLower(strings.TrimSpace(email)))
	return scanUser(row)
}

// UserByID 按 ID 取用户。
func (d *DB) UserByID(ctx context.Context, id int64) (User, error) {
	row := d.sql.QueryRowContext(ctx,
		`SELECT id, email, display_name, role, disabled, created_at, password_hash FROM users WHERE id = ?`, id)
	return scanUser(row)
}

func scanUser(row *sql.Row) (User, error) {
	var u User
	var disabled int
	err := row.Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &disabled, &u.CreatedAt, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	u.Disabled = Bool(disabled)
	return u, nil
}

// ListUsers 返回全部账号。
func (d *DB) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := d.sql.QueryContext(ctx,
		`SELECT id, email, display_name, role, disabled, created_at FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]User, 0)
	for rows.Next() {
		var u User
		var disabled int
		if err := rows.Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &disabled, &u.CreatedAt); err != nil {
			return nil, err
		}
		u.Disabled = Bool(disabled)
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetUserPassword 重置密码。
func (d *DB) SetUserPassword(ctx context.Context, id int64, password string) error {
	if len(password) < 8 {
		return errors.New("密码至少 8 位")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = d.sql.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, string(hash), id)
	return err
}

// SetUserDisabled 启用/禁用。
func (d *DB) SetUserDisabled(ctx context.Context, id int64, disabled bool) error {
	_, err := d.sql.ExecContext(ctx, `UPDATE users SET disabled = ? WHERE id = ?`, Int(disabled), id)
	return err
}

// CountUsers 统计账号数（用于首启动引导）。
func (d *DB) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := d.sql.QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&n)
	return n, err
}

// ── 会话 ──

// SessionTTL 是会话有效期。
const SessionTTL = 7 * 24 * time.Hour

// CreateSession 生成会话 token（仅返回一次明文）。
func (d *DB) CreateSession(ctx context.Context, userID int64, ua, ip string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := d.Now()
	_, err := d.sql.ExecContext(ctx,
		`INSERT INTO sessions(token_hash, user_id, created_at, expires_at, user_agent, ip) VALUES(?,?,?,?,?,?)`,
		hashToken(token), userID, now.Unix(), now.Add(SessionTTL).Unix(), trimTo(ua, 256), ip)
	if err != nil {
		return "", err
	}
	return token, nil
}

// SessionUser 用 token 换取用户。
func (d *DB) SessionUser(ctx context.Context, token string) (User, error) {
	var userID int64
	var expires int64
	err := d.sql.QueryRowContext(ctx,
		`SELECT user_id, expires_at FROM sessions WHERE token_hash = ?`, hashToken(token)).Scan(&userID, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	if d.Now().Unix() > expires {
		_ = d.DeleteSession(ctx, token)
		return User{}, ErrNotFound
	}
	return d.UserByID(ctx, userID)
}

// DeleteSession 注销。
func (d *DB) DeleteSession(ctx context.Context, token string) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

// PurgeSessions 清理过期会话。
func (d *DB) PurgeSessions(ctx context.Context) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, d.Now().Unix())
	return err
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func trimTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
