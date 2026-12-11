package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
)

// ── 代理池 ──

// ListProxies 列出代理。
func (d *DB) ListProxies(ctx context.Context, userID int64) ([]Proxy, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, url, label, enabled, fail_count, ok_count, created_at
		FROM proxies WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Proxy, 0)
	for rows.Next() {
		var p Proxy
		var enabled int
		if err := rows.Scan(&p.ID, &p.UserID, &p.URL, &p.Label, &enabled, &p.FailCount, &p.OKCount, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.Enabled = Bool(enabled)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ImportProxies 批量导入代理，URL 去重。
func (d *DB) ImportProxies(ctx context.Context, userID int64, text string) (added, skipped int, err error) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		label := ""
		if i := strings.Index(line, "#"); i > 0 {
			label = strings.TrimSpace(line[i+1:])
			line = strings.TrimSpace(line[:i])
		}
		if _, _, _, perr := config.ParseProxy(line); perr != nil {
			skipped++
			continue
		}
		res, ierr := d.sql.ExecContext(ctx,
			`INSERT OR IGNORE INTO proxies(user_id, url, label, enabled, fail_count, ok_count, created_at)
			 VALUES(?,?,?,1,0,0,?)`, userID, line, label, d.Now().Unix())
		if ierr != nil {
			return added, skipped, ierr
		}
		if n, _ := res.RowsAffected(); n == 0 {
			skipped++
			continue
		}
		added++
	}
	return added, skipped, nil
}

// SetProxyEnabled 启用/停用。
func (d *DB) SetProxyEnabled(ctx context.Context, userID int64, ids []int64, enabled bool) error {
	if len(ids) == 0 {
		return errors.New("请先勾选代理")
	}
	q, args := inClause(ids)
	args = append([]any{Int(enabled), userID}, args...)
	_, err := d.sql.ExecContext(ctx,
		`UPDATE proxies SET enabled = ? WHERE user_id = ? AND id IN (`+q+`)`, args...)
	return err
}

// DeleteProxies 删除。
func (d *DB) DeleteProxies(ctx context.Context, userID int64, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("请先勾选代理")
	}
	q, args := inClause(ids)
	args = append([]any{userID}, args...)
	res, err := d.sql.ExecContext(ctx, `DELETE FROM proxies WHERE user_id = ? AND id IN (`+q+`)`, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// MarkProxyResult 记录代理成败，达阈值停用。
func (d *DB) MarkProxyResult(ctx context.Context, id int64, ok bool, threshold int) error {
	if threshold <= 0 {
		threshold = 5
	}
	if ok {
		_, err := d.sql.ExecContext(ctx, `UPDATE proxies SET ok_count = ok_count + 1, fail_count = 0 WHERE id = ?`, id)
		return err
	}
	_, err := d.sql.ExecContext(ctx, `
		UPDATE proxies SET fail_count = fail_count + 1,
			enabled = CASE WHEN fail_count + 1 >= ? THEN 0 ELSE enabled END
		WHERE id = ?`, threshold, id)
	return err
}

// ── HELO 域名池 ──

// ListHELODomains 列出 HELO 域名。
func (d *DB) ListHELODomains(ctx context.Context, userID int64) ([]HELODomain, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, domain, is_real, enabled, created_at FROM helo_domains
		WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]HELODomain, 0)
	for rows.Next() {
		var h HELODomain
		var isReal, enabled int
		if err := rows.Scan(&h.ID, &h.UserID, &h.Domain, &isReal, &enabled, &h.CreatedAt); err != nil {
			return nil, err
		}
		h.IsReal = Bool(isReal)
		h.Enabled = Bool(enabled)
		out = append(out, h)
	}
	return out, rows.Err()
}

// EnabledHELODomains 返回启用的域名列表（引擎用）。
func (d *DB) EnabledHELODomains(ctx context.Context, userID int64) ([]string, error) {
	all, err := d.ListHELODomains(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(all))
	for _, h := range all {
		if h.Enabled {
			out = append(out, h.Domain)
		}
	}
	return out, nil
}

// ImportHELODomains 导入域名文件内容（每行一个域名）。
func (d *DB) ImportHELODomains(ctx context.Context, userID int64, text string, isReal bool) (added, skipped int, err error) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		dom := strings.ToLower(strings.Trim(line, " ."))
		if !strings.Contains(dom, ".") || strings.ContainsAny(dom, " /\\") {
			skipped++
			continue
		}
		res, ierr := d.sql.ExecContext(ctx,
			`INSERT OR IGNORE INTO helo_domains(user_id, domain, is_real, enabled, created_at) VALUES(?,?,?,1,?)`,
			userID, dom, Int(isReal), d.Now().Unix())
		if ierr != nil {
			return added, skipped, ierr
		}
		if n, _ := res.RowsAffected(); n == 0 {
			skipped++
			continue
		}
		added++
	}
	return added, skipped, nil
}

// DeleteHELODomains 删除勾选域名。
func (d *DB) DeleteHELODomains(ctx context.Context, userID int64, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("请先勾选域名")
	}
	q, args := inClause(ids)
	args = append([]any{userID}, args...)
	res, err := d.sql.ExecContext(ctx, `DELETE FROM helo_domains WHERE user_id = ? AND id IN (`+q+`)`, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ── DKIM 密钥 ──

// ListDKIMKeys 列出密钥（不含私钥）。
func (d *DB) ListDKIMKeys(ctx context.Context, userID int64) ([]DKIMKey, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, domain, selector, is_wildcard, public_dns, active, created_at
		FROM dkim_keys WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DKIMKey, 0)
	for rows.Next() {
		var k DKIMKey
		var wild, active int
		if err := rows.Scan(&k.ID, &k.UserID, &k.Domain, &k.Selector, &wild, &k.PublicDNS, &active, &k.CreatedAt); err != nil {
			return nil, err
		}
		k.IsWildcard = Bool(wild)
		k.Active = Bool(active)
		out = append(out, k)
	}
	return out, rows.Err()
}

// ActiveDKIMKeys 返回启用的密钥（含解密后的私钥），供引擎写入 engine.json。
func (d *DB) ActiveDKIMKeys(ctx context.Context, userID int64) ([]DKIMKey, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, domain, selector, is_wildcard, public_dns, active, created_at, private_key_enc
		FROM dkim_keys WHERE user_id = ? AND active = 1 ORDER BY is_wildcard ASC, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DKIMKey, 0)
	for rows.Next() {
		var k DKIMKey
		var wild, active int
		var enc string
		if err := rows.Scan(&k.ID, &k.UserID, &k.Domain, &k.Selector, &wild, &k.PublicDNS, &active, &k.CreatedAt, &enc); err != nil {
			return nil, err
		}
		k.IsWildcard = Bool(wild)
		k.Active = Bool(active)
		plain, derr := d.Box.Open(enc)
		if derr != nil {
			continue
		}
		k.PrivateKey = plain
		out = append(out, k)
	}
	return out, rows.Err()
}

// SaveDKIMKey 保存密钥。publicDNS 由调用方用 internal/dkim 计算。
func (d *DB) SaveDKIMKey(ctx context.Context, k DKIMKey) (int64, error) {
	sealed, err := d.Box.Seal(k.PrivateKey)
	if err != nil {
		return 0, err
	}
	if k.ID == 0 {
		res, err := d.sql.ExecContext(ctx, `
			INSERT INTO dkim_keys(user_id, domain, selector, is_wildcard, private_key_enc, public_dns, active, created_at)
			VALUES(?,?,?,?,?,?,?,?)`,
			k.UserID, strings.ToLower(k.Domain), k.Selector, Int(k.IsWildcard), sealed, k.PublicDNS, Int(k.Active), d.Now().Unix())
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	_, err = d.sql.ExecContext(ctx, `
		UPDATE dkim_keys SET domain=?, selector=?, is_wildcard=?, private_key_enc=?, public_dns=?, active=?
		WHERE id=? AND user_id=?`,
		strings.ToLower(k.Domain), k.Selector, Int(k.IsWildcard), sealed, k.PublicDNS, Int(k.Active), k.ID, k.UserID)
	return k.ID, err
}

// DeleteDKIMKey 删除。
func (d *DB) DeleteDKIMKey(ctx context.Context, userID, id int64) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM dkim_keys WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// ── 邮件头条目 ──

// ListHeaderItems 列出。
func (d *DB) ListHeaderItems(ctx context.Context, userID int64) ([]HeaderItem, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, name, value, enabled, created_at FROM header_items
		WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]HeaderItem, 0)
	for rows.Next() {
		var h HeaderItem
		var enabled int
		if err := rows.Scan(&h.ID, &h.UserID, &h.Name, &h.Value, &enabled, &h.CreatedAt); err != nil {
			return nil, err
		}
		h.Enabled = Bool(enabled)
		out = append(out, h)
	}
	return out, rows.Err()
}

// SaveHeaderItem 新建或更新。
func (d *DB) SaveHeaderItem(ctx context.Context, h HeaderItem) (int64, error) {
	if strings.TrimSpace(h.Name) == "" {
		return 0, errors.New("头名称不能为空")
	}
	if strings.ContainsAny(h.Name, ":\r\n") {
		return 0, errors.New("头名称不能包含冒号或换行")
	}
	if strings.ContainsAny(h.Value, "\r\n") {
		return 0, errors.New("头值不能包含换行")
	}
	if h.ID == 0 {
		res, err := d.sql.ExecContext(ctx,
			`INSERT INTO header_items(user_id, name, value, enabled, created_at) VALUES(?,?,?,?,?)`,
			h.UserID, h.Name, h.Value, Int(h.Enabled), d.Now().Unix())
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	_, err := d.sql.ExecContext(ctx,
		`UPDATE header_items SET name=?, value=?, enabled=? WHERE id=? AND user_id=?`,
		h.Name, h.Value, Int(h.Enabled), h.ID, h.UserID)
	return h.ID, err
}

// DeleteHeaderItem 删除。
func (d *DB) DeleteHeaderItem(ctx context.Context, userID, id int64) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM header_items WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// SetHeaderItemEnabled 启用/停用。
func (d *DB) SetHeaderItemEnabled(ctx context.Context, userID, id int64, enabled bool) error {
	_, err := d.sql.ExecContext(ctx,
		`UPDATE header_items SET enabled = ? WHERE id = ? AND user_id = ?`, Int(enabled), id, userID)
	return err
}

var _ = sql.ErrNoRows
