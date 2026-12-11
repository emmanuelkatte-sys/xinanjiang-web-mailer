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
	hs = append(hs, header.H("From", formatAddress(m.FromName, m.From)))
	if m.ReplyTo != "" {
		hs = append(hs, header.H("Reply-To", formatAddress("", m.ReplyTo)))
	}
	hs = append(hs, header.H("To", formatAddress(m.ToName, m.To)))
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
		hs = append([]header.Header{header.H("From", formatAddress(m.FromName, m.From))}, hs...)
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

func encodeBody(s, enc, charset string) string {
	switch transferName(enc) {
	case "base64":
		return base64Lines([]byte(s))
	case "quoted-printable":
		var buf bytes.Buffer
		w := quotedprintable.NewWriter(&buf)
		_, _ = w.Write([]byte(s))
		_ = w.Close()
		return strings.ReplaceAll(buf.String(), "\n", "\r\n")
	default:
		return dkim.NormalizeCRLF(s)
	}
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

// encodeHeaderWord 对非 ASCII 的头值做 RFC 2047 B 编码（按折行宽度分片）。
func encodeHeaderWord(s, charset string) string {
	if s == "" || isASCII(s) {
		return s
	}
	if strings.EqualFold(charset, "UTF-8") || charset == "" {
		charset = "UTF-8"
	}
	// 每片原始字节上限约 45，保证编码后 < 76。
	const chunk = 45
	raw := []byte(s)
	var parts []string
	for len(raw) > 0 {
		n := chunk
		if n > len(raw) {
			n = len(raw)
		}
		// 不切断 UTF-8 序列。
		for n < len(raw) && raw[n]&0xC0 == 0x80 {
			n--
		}
		if n <= 0 {
			n = len(raw)
		}
		parts = append(parts, "=?"+charset+"?B?"+base64.StdEncoding.EncodeToString(raw[:n])+"?=")
		raw = raw[n:]
	}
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
func formatAddress(name, addr string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "<" + addr + ">"
	}
	return encodeHeaderWord(name, "UTF-8") + " <" + addr + ">"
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
