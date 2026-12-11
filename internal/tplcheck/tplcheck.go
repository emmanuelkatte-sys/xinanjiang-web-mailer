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

// ValidateForSave 是「保存模板」时允许的校验范围。
//
// 只拦截会导致数据损坏的硬错误（字符集 / 传输编码不支持）；
// 主题、正文、附件留空是正常的编辑中间态，放到任务启动时再拦。
func ValidateForSave(t store.Template) string {
	if !charset.IsSupported(t.Charset) {
		cs := strings.TrimSpace(t.Charset)
		if cs == "" {
			cs = "(空)"
		}
		return fmt.Sprintf("不支持的字符集：%s", cs)
	}
	if !charset.IsSupportedTransfer(t.TransferEncoding) {
		return fmt.Sprintf("不支持的传输编码：%s", t.TransferEncoding)
	}
	return ""
}

// Validate 是「开始任务前」的完整校验（对齐原版 模板服务.校验 的实际拦截点）。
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
	// 允许空、base64、quoted-printable、随机、7bit、8bit、binary
	if !charset.IsSupportedTransfer(t.TransferEncoding) {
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
