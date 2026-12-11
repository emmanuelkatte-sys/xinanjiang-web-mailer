// Package header 定义邮件头禁用位图。
//
// 报告表 11 的 8 个“头禁用_*”开关落为一个位图。位为 1 表示该头不写出，
// 用于规避基于固定头组合的指纹识别。
package header

import (
	"net/textproto"
	"strings"
)

// 位图定义，顺序与报告表 11 一致。
const (
	DisableXMailer = 1 << iota
	DisableMessageID
	DisableTo
	DisableFrom
	DisableDate
	DisableSubject
	DisableXPriority
	DisableMimeVersion
)

// Known 是位图覆盖的头名（小写），供界面与审计展示。
var Known = []struct {
	Bit  int
	Name string
}{
	{DisableXMailer, "x-mailer"},
	{DisableMessageID, "message-id"},
	{DisableTo, "to"},
	{DisableFrom, "from"},
	{DisableDate, "date"},
	{DisableSubject, "subject"},
	{DisableXPriority, "x-priority"},
	{DisableMimeVersion, "mime-version"},
}

var bitByName = func() map[string]int {
	m := make(map[string]int, len(Known))
	for _, k := range Known {
		m[k.Name] = k.Bit
	}
	return m
}()

// Disabled 判断某个头（忽略大小写）是否被位图禁用。
func Disabled(mask int, name string) bool {
	bit, ok := bitByName[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return false
	}
	return mask&bit != 0
}

// Header 是一条保留原始折叠的邮件头。
type Header struct {
	Name  string // 原始大小写
	Value string // 已去掉名称与首个冒号，保留内部折叠与尾部空白
}

// H 构造头。
func H(name, value string) Header {
	return Header{Name: name, Value: value}
}

// CanonicalName 返回 RFC 5322 规范大小写的常见头名。
func CanonicalName(name string) string {
	switch strings.ToLower(name) {
	case "from":
		return "From"
	case "to":
		return "To"
	case "cc":
		return "Cc"
	case "bcc":
		return "Bcc"
	case "subject":
		return "Subject"
	case "date":
		return "Date"
	case "message-id":
		return "Message-ID"
	case "reply-to":
		return "Reply-To"
	case "mime-version":
		return "MIME-Version"
	case "content-type":
		return "Content-Type"
	case "content-transfer-encoding":
		return "Content-Transfer-Encoding"
	case "x-mailer":
		return "X-Mailer"
	case "x-priority":
		return "X-Priority"
	case "dkim-signature":
		return "DKIM-Signature"
	default:
		return textproto.CanonicalMIMEHeaderKey(name)
	}
}

// Has 判断头列表中是否已存在某头（忽略大小写）。
func Has(hs []Header, name string) bool {
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			return true
		}
	}
	return false
}

// Get 返回首个匹配头的值。
func Get(hs []Header, name string) (string, bool) {
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			return h.Value, true
		}
	}
	return "", false
}

// Set 覆盖或追加头。
func Set(hs []Header, name, value string) []Header {
	for i := range hs {
		if strings.EqualFold(hs[i].Name, name) {
			hs[i].Value = value
			return hs
		}
	}
	return append(hs, H(CanonicalName(name), value))
}

// Delete 删除所有同名头。
func Delete(hs []Header, name string) []Header {
	out := hs[:0]
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			continue
		}
		out = append(out, h)
	}
	return out
}

// ApplyMask 按位图删除被禁用的头，返回新切片。
func ApplyMask(hs []Header, mask int) []Header {
	if mask == 0 {
		return hs
	}
	out := make([]Header, 0, len(hs))
	for _, h := range hs {
		if Disabled(mask, h.Name) {
			continue
		}
		out = append(out, h)
	}
	return out
}
