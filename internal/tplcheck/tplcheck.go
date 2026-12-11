// Package tplcheck 实现原版 Services.模板服务.校验 的规则与文案。
//
// 原版在保存模板与开始任务前都会校验，文案固定：
//
//	邮件主题为空 / 邮件正文为空 / 不支持的字符集：xxx / 附件不存在：xxx
package tplcheck

import (
	"fmt"
	"strings"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/charset"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
)

// Validate 校验模板，返回第一条错误文案；通过时返回空串。
func Validate(t store.Template, attachments []store.Attachment) string {
	if strings.TrimSpace(t.Subject) == "" {
		return "邮件主题为空"
	}
	if strings.TrimSpace(t.TextBody) == "" && strings.TrimSpace(t.HTMLBody) == "" {
		return "邮件正文为空"
	}
	if !charset.IsSupported(t.Charset) {
		cs := strings.TrimSpace(t.Charset)
		if cs == "" {
			cs = "(空)"
		}
		return fmt.Sprintf("不支持的字符集：%s", cs)
	}
	switch strings.ToLower(strings.TrimSpace(t.TransferEncoding)) {
	case "", "base64", "quoted-printable", "qp", "8bit", "7bit", "binary":
	default:
		return fmt.Sprintf("不支持的传输编码：%s", t.TransferEncoding)
	}
	for _, a := range attachments {
		if strings.TrimSpace(a.FileName) == "" || a.SizeBytes <= 0 {
			name := a.FileName
			if name == "" {
				name = fmt.Sprintf("#%d", a.ID)
			}
			return fmt.Sprintf("附件不存在：%s", name)
		}
	}
	return ""
}
