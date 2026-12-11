// Package deliver 是投递引擎的协议实现层：DNS、出口、uTLS 指纹、SMTP 会话与组包。
package deliver

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"mime"
	"mime/quotedprintable"
	"strings"
	"time"

	charsetpkg "github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/charset"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/dkim"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/header"
)

// Attachment 是一个待附加文件。
type Attachment struct {
	FileName string
	MIMEType string
	Data     []byte
}

// Message 是构造一封信所需的全部输入。
type Message struct {
	From        string // addr-spec
	FromName    string
	To          string
	ToName      string
	ReplyTo     string
	Subject     string
	Text        string
	HTML        string
	Charset     string // 默认 UTF-8
	Encoding    string // base64 | quoted-printable | 8bit
	Extra       []header.Header
	Attachments []Attachment
	Mask        int    // 头禁用位图
	Boundary    string // 非空则用于 multipart 边界（与模板变量 {boundary} 一致）
	Date        time.Time
	MessageID   string // 空则自动生成
	Perturb     bool   // HTML 指纹扰动
	HELO        string // 仅用于 Message-ID 域名兜底
}

// Build 组装完整 RFC 5322 消息（CRLF 行尾），并应用头禁用位图。
func (m *Message) Build() ([]byte, error) {
	if m.From == "" {
		return nil, fmt.Errorf("缺少发件人地址")
	}
	if m.To == "" {
		return nil, fmt.Errorf("缺少收件人地址")
	}
	charset := m.Charset
	if charset == "" {
		charset = "UTF-8"
	}
	// 规范化字符集名（对齐原版 编码服务.取编码）；不支持时回退 UTF-8。
	if e, err := charsetpkg.Lookup(charset); err == nil {
		charset = e.Canonical
	} else {
		charset = "UTF-8"
	}
	enc := strings.ToLower(m.Encoding)
	if enc == "" {
		enc = "base64"
	}
	now := m.Date
	if now.IsZero() {
		now = time.Now()
	}

	domain := domainOf(m.From)
	if d := domainOf(m.HELO); m.HELO != "" && d != "" {
		domain = d
	}
	msgID := m.MessageID
	if msgID == "" {
		msgID = NewMessageID(domain)
	}

	body, contentType, err := m.buildBodyWithAttachments(charset, enc)
	if err != nil {
		return nil, err
	}

	hs := make([]header.Header, 0, 16)
	hs = append(hs, header.H("From", formatAddress(m.FromName, m.From, charset)))
	if m.ReplyTo != "" {
		hs = append(hs, header.H("Reply-To", formatAddress("", m.ReplyTo, charset)))
	}
	hs = append(hs, header.H("To", formatAddress(m.ToName, m.To, charset)))
	hs = append(hs, header.H("Subject", encodeHeaderWord(m.Subject, charset)))
	hs = append(hs, header.H("Date", now.Format(time.RFC1123Z)))
	hs = append(hs, header.H("Message-ID", msgID))
	hs = append(hs, header.H("MIME-Version", "1.0"))
	hs = append(hs, header.H("Content-Type", contentType))
	if !strings.HasPrefix(strings.ToLower(contentType), "multipart/") {
		hs = append(hs, header.H("Content-Transfer-Encoding", transferName(enc)))
	}
	for _, h := range m.Extra {
		name := strings.TrimSpace(h.Name)
		if name == "" {
			continue
		}
		hs = append(hs, header.H(header.CanonicalName(name), h.Value))
	}

	// 原版行为：未禁用 X-Mailer 时写入随机客户端标识（头位图 bit0 可禁用）。
	if !header.Disabled(m.Mask, "x-mailer") && !header.Has(hs, "X-Mailer") {
		hs = append(hs, header.H("X-Mailer", RandomXMailer()))
	}

	// 头掩码：逐个决定是否写出。From 被禁用时仍保留（协议必需），仅在日志中提示。
	hs = header.ApplyMask(hs, m.Mask)
	if !header.Has(hs, "From") {
		hs = append([]header.Header{header.H("From", formatAddress(m.FromName, m.From, charset))}, hs...)
	}

	return []byte(dkim.Build(hs, body)), nil
}

// buildBody 生成正文与 Content-Type。
func (m *Message) buildBody(charset, enc string) (body, contentType string, err error) {
	text := m.Text
	html := m.HTML
	if m.Perturb && html != "" {
		html = PerturbHTML(html)
	}

	switch {
	case html != "" && text != "":
		boundary := m.nextBoundary()
		var b strings.Builder
		fmt.Fprintf(&b, "This is a multi-part message in MIME format.\r\n\r\n--%s\r\n", boundary)
		b.WriteString("Content-Type: text/plain; charset=" + charset + "\r\n")
		b.WriteString("Content-Transfer-Encoding: " + transferName(enc) + "\r\n\r\n")
		b.WriteString(encodeBody(text, enc, charset))
		fmt.Fprintf(&b, "\r\n--%s\r\n", boundary)
		b.WriteString("Content-Type: text/html; charset=" + charset + "\r\n")
		b.WriteString("Content-Transfer-Encoding: " + transferName(enc) + "\r\n\r\n")
		b.WriteString(encodeBody(html, enc, charset))
		fmt.Fprintf(&b, "\r\n--%s--\r\n", boundary)
		return b.String(), `multipart/alternative; boundary="` + boundary + `"`, nil

	case html != "":
		body = encodeBody(html, enc, charset) + "\r\n"
		return body, "text/html; charset=" + charset, nil

	default:
		body = encodeBody(text, enc, charset) + "\r\n"
		return body, "text/plain; charset=" + charset, nil
	}
}

// buildBodyWithAttachments 在正文之外附加 multipart/mixed 外壳。
func (m *Message) buildBodyWithAttachments(charset, enc string) (string, string, error) {
	if len(m.Attachments) == 0 {
		return m.buildBody(charset, enc)
	}
	innerBody, innerCT, err := m.buildBody(charset, enc)
	if err != nil {
		return "", "", err
	}
	boundary := m.nextBoundary()
	var b strings.Builder
	fmt.Fprintf(&b, "This is a multi-part message in MIME format.\r\n\r\n--%s\r\n", boundary)
	b.WriteString("Content-Type: " + innerCT + "\r\n")
	if !strings.HasPrefix(strings.ToLower(innerCT), "multipart/") {
		b.WriteString("Content-Transfer-Encoding: " + transferName(enc) + "\r\n")
	}
	b.WriteString("\r\n")
	b.WriteString(innerBody)
	for _, a := range m.Attachments {
		ct := a.MIMEType
		if ct == "" {
			ct = "application/octet-stream"
		}
		fmt.Fprintf(&b, "\r\n--%s\r\n", boundary)
		b.WriteString("Content-Type: " + ct + `; name="` + a.FileName + `"` + "\r\n")
		b.WriteString("Content-Transfer-Encoding: base64\r\n")
		b.WriteString(`Content-Disposition: attachment; filename="` + a.FileName + `"` + "\r\n\r\n")
		b.WriteString(base64Lines(a.Data))
	}
	fmt.Fprintf(&b, "\r\n--%s--\r\n", boundary)
	return b.String(), `multipart/mixed; boundary="` + boundary + `"`, nil
}

// ── 编码辅助 ──

func transferName(enc string) string {
	switch strings.ToLower(enc) {
	case "base64":
		return "base64"
	case "quoted-printable", "qp":
		return "quoted-printable"
	default:
		return "8bit"
	}
}

// encodeBody 按目标字符集转码后再做传输编码（对齐原版 取传输编码 + 构建邮件）。
func encodeBody(s, enc, csName string) string {
	raw, _, err := charsetpkg.Encode(s, csName)
	if err != nil {
		raw = []byte(s)
	}
	switch transferName(enc) {
	case "base64":
		return base64Lines(raw)
	case "quoted-printable":
		var buf bytes.Buffer
		w := quotedprintable.NewWriter(&buf)
		_, _ = w.Write(raw)
		_ = w.Close()
		return strings.ReplaceAll(buf.String(), "\n", "\r\n")
	default:
		return dkim.NormalizeCRLF(string(raw))
	}
}

// HTMLToText 把 HTML 粗略转成纯文本（对齐原版 SMTP服务.Html转纯文本）。
//
// 用于「正文按 HTML 发送」但报文仍需要 text/plain 分段的场合。
func HTMLToText(html string) string {
	replacer := strings.NewReplacer(
		"<br>", "\r\n", "<br/>", "\r\n", "<br />", "\r\n",
		"</p>", "\r\n", "</div>", "\r\n", "</tr>", "\r\n", "</li>", "\r\n",
	)
	s := replacer.Replace(html)
	// 去标签
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	out := htmlUnescape(b.String())
	out = strings.ReplaceAll(out, "\r\n\r\n\r\n", "\r\n\r\n")
	return strings.TrimSpace(out)
}

func htmlUnescape(s string) string {
	r := strings.NewReplacer(
		"&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">",
		"&quot;", "\"", "&#39;", "'", "&apos;", "'",
	)
	return r.Replace(s)
}

func base64Lines(data []byte) string {
	enc := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for i := 0; i < len(enc); i += 76 {
		end := i + 76
		if end > len(enc) {
			end = len(enc)
		}
		b.WriteString(enc[i:end])
		b.WriteString("\r\n")
	}
	return b.String()
}

// encodeHeaderWord 对非 ASCII 的头值做 RFC 2047 B 编码。
//
// 字符集来自模板配置（对齐原版 编码服务）；多字节字符集按 rune 分片，
// 避免切断字符；ISO-2022-JP 是有状态编码，整串编码不分片。
func encodeHeaderWord(s, csName string) string {
	if s == "" || isASCII(s) {
		return s
	}
	raw, canonical, err := charsetpkg.Encode(s, csName)
	if err != nil {
		raw, canonical = []byte(s), "UTF-8"
	}
	if canonical == "ISO-2022-JP" {
		return "=?" + canonical + "?B?" + base64.StdEncoding.EncodeToString(raw) + "?="
	}
	// 每片原始字节上限约 45，保证编码后 < 76 列；按 rune 分组编码避免切字符。
	const maxBytes = 45
	var parts []string
	var buf []rune
	flush := func() {
		if len(buf) == 0 {
			return
		}
		b, _, _ := charsetpkg.Encode(string(buf), canonical)
		if len(b) == 0 {
			b = []byte(string(buf))
		}
		parts = append(parts, "=?"+canonical+"?B?"+base64.StdEncoding.EncodeToString(b)+"?=")
		buf = buf[:0]
	}
	for _, r := range s {
		buf = append(buf, r)
		if b, _, _ := charsetpkg.Encode(string(buf), canonical); len(b) > maxBytes {
			// 回退最后一个 rune，先发已满的一片
			buf = buf[:len(buf)-1]
			flush()
			buf = append(buf, r)
		}
	}
	flush()
	return strings.Join(parts, " ")
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 126 || (s[i] < 32 && s[i] != '\t') {
			return false
		}
	}
	return true
}

// formatAddress 输出 "Name" <addr>；名称为空时只输出地址。
func formatAddress(name, addr, csName string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "<" + addr + ">"
	}
	return encodeHeaderWord(name, csName) + " <" + addr + ">"
}

func domainOf(addr string) string {
	addr = strings.TrimSpace(addr)
	if i := strings.LastIndex(addr, "@"); i >= 0 && i < len(addr)-1 {
		return strings.ToLower(strings.Trim(addr[i+1:], " >"))
	}
	return ""
}

func randomBoundary() string {
	return "----=_Part_" + randAlnum(20)
}

// nextBoundary 返回本封使用的 MIME 边界（外部指定优先）。
func (m *Message) nextBoundary() string {
	if m.Boundary != "" {
		return m.Boundary
	}
	return randomBoundary()
}

// NewBoundary 生成一个 MIME 边界，供调度器预先生成并注入变量 {boundary}。
func NewBoundary() string { return randomBoundary() }

// NewMessageID 按原版格式生成 Message-ID：<随机.hex@domain>。
func NewMessageID(domain string) string {
	if domain == "" {
		domain = "localhost"
	}
	return fmt.Sprintf("<%s.%x@%s>", randAlnum(16), time.Now().UnixNano(), domain)
}

const alnumChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func randAlnum(n int) string {
	b := make([]byte, n)
	for i := range b {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alnumChars))))
		if err != nil {
			b[i] = 'x'
			continue
		}
		b[i] = alnumChars[v.Int64()]
	}
	return string(b)
}

// GuessMIME 按扩展名猜 MIME，失败回退八位流。
func GuessMIME(fileName string) string {
	if ct := mime.TypeByExtension(extOf(fileName)); ct != "" {
		if i := strings.IndexByte(ct, ';'); i > 0 {
			return strings.TrimSpace(ct[:i])
		}
		return ct
	}
	return "application/octet-stream"
}

func extOf(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return strings.ToLower(name[i:])
	}
	return ""
}
