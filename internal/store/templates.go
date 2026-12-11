package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ── 模板 ──

// ListTemplates 列出模板（含附件元信息）。
func (d *DB) ListTemplates(ctx context.Context, userID int64) ([]Template, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, user_id, name, subject, text_body, html_body, charset, transfer_encoding, html_as_body, headers_json, created_at, updated_at
		FROM templates WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Template, 0)
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		att, err := d.listAttachments(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Attachments = att
	}
	return out, nil
}

type templateScanner interface{ Scan(dest ...any) error }

func scanTemplate(r templateScanner) (Template, error) {
	var t Template
	var htmlAsBody int
	err := r.Scan(&t.ID, &t.UserID, &t.Name, &t.Subject, &t.TextBody, &t.HTMLBody,
		&t.Charset, &t.TransferEncoding, &htmlAsBody, &t.HeadersJSON, &t.CreatedAt, &t.UpdatedAt)
	t.HTMLAsBody = htmlAsBody != 0
	return t, err
}

// GetTemplate 取单个模板。
func (d *DB) GetTemplate(ctx context.Context, userID, id int64) (Template, error) {
	row := d.sql.QueryRowContext(ctx, `
		SELECT id, user_id, name, subject, text_body, html_body, charset, transfer_encoding, html_as_body, headers_json, created_at, updated_at
		FROM templates WHERE user_id = ? AND id = ?`, userID, id)
	t, err := scanTemplate(row)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	att, err := d.listAttachments(ctx, t.ID)
	if err != nil {
		return t, err
	}
	t.Attachments = att
	return t, nil
}

// SaveTemplate 新建或更新模板。
func (d *DB) SaveTemplate(ctx context.Context, t Template) (int64, error) {
	if strings.TrimSpace(t.Name) == "" {
		return 0, errors.New("模板名称不能为空")
	}
	if t.Charset == "" {
		t.Charset = "UTF-8"
	}
	if t.TransferEncoding == "" {
		t.TransferEncoding = "base64"
	}
	if t.HeadersJSON == "" {
		t.HeadersJSON = "[]"
	}
	now := d.Now().Unix()
	if t.ID == 0 {
		res, err := d.sql.ExecContext(ctx, `
			INSERT INTO templates(user_id, name, subject, text_body, html_body, charset, transfer_encoding, html_as_body, headers_json, created_at, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			t.UserID, t.Name, t.Subject, t.TextBody, t.HTMLBody, t.Charset, t.TransferEncoding, Int(t.HTMLAsBody), t.HeadersJSON, now, now)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return 0, errors.New("同名模板已存在")
			}
			return 0, err
		}
		return res.LastInsertId()
	}
	_, err := d.sql.ExecContext(ctx, `
		UPDATE templates SET name=?, subject=?, text_body=?, html_body=?, charset=?, transfer_encoding=?, html_as_body=?, headers_json=?, updated_at=?
		WHERE id=? AND user_id=?`,
		t.Name, t.Subject, t.TextBody, t.HTMLBody, t.Charset, t.TransferEncoding, Int(t.HTMLAsBody), t.HeadersJSON, now, t.ID, t.UserID)
	return t.ID, err
}

// DeleteTemplate 删除模板（附件级联）。
func (d *DB) DeleteTemplate(ctx context.Context, userID, id int64) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM templates WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

func (d *DB) listAttachments(ctx context.Context, templateID int64) ([]Attachment, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, template_id, file_name, mime_type, size_bytes, created_at FROM attachments
		WHERE template_id = ? ORDER BY id`, templateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Attachment, 0)
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.TemplateID, &a.FileName, &a.MIMEType, &a.SizeBytes, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AddAttachment 保存附件二进制。
func (d *DB) AddAttachment(ctx context.Context, templateID int64, fileName, mimeType string, data []byte) (int64, error) {
	res, err := d.sql.ExecContext(ctx, `
		INSERT INTO attachments(template_id, file_name, mime_type, size_bytes, blob, created_at)
		VALUES(?,?,?,?,?,?)`, templateID, fileName, mimeType, len(data), data, d.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// DeleteAttachment 删除附件。
func (d *DB) DeleteAttachment(ctx context.Context, templateID, id int64) error {
	_, err := d.sql.ExecContext(ctx, `DELETE FROM attachments WHERE id = ? AND template_id = ?`, id, templateID)
	return err
}

// LoadAttachments 读取模板全部附件（含二进制），投递时使用。
func (d *DB) LoadAttachments(ctx context.Context, templateID int64) ([]Attachment, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, template_id, file_name, mime_type, size_bytes, created_at, blob FROM attachments
		WHERE template_id = ? ORDER BY id`, templateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Attachment, 0)
	for rows.Next() {
		var a Attachment
		var blob []byte
		if err := rows.Scan(&a.ID, &a.TemplateID, &a.FileName, &a.MIMEType, &a.SizeBytes, &a.CreatedAt, &blob); err != nil {
			return nil, err
		}
		a.Data = blob
		out = append(out, a)
	}
	return out, rows.Err()
}
