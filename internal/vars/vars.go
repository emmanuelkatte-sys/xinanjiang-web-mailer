// Package vars 实现报告第 7 节的模板变量体系。
//
// 三套语法标记（沿用样本）：竖线选择、花括号、美元号。
//
//	{var}    ${var}   $var    {{var}}          取值
//	{a|b|c}  {{a|b|c}}                          从候选中随机取一个
//
// 变量名按报告表 14 全量实现；未知变量原样保留并上报，避免破坏模板正文。
// 取值池：数字 / 小写 / 大写 / 字母 / 字母数字 / 十六进制 / 名字 / 姓氏 / 日名 / 日姓。
package vars

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// Context 是一次渲染的变量上下文：按收件人逐条构建。
type Context struct {
	// 发件人
	SenderName   string
	SenderEmail  string
	SenderLocal  string
	SenderDomain string
	ReplyTo      string

	// 收件人
	ToEmail  string
	ToName   string
	ToDomain string

	// 主题与正文
	Subject  string
	TextBody string
	HTMLBody string

	// 协议与主机
	HELO     string
	MXDomain string
	MXHost   string
	SMTPIP   string

	// 标识
	Seq       int
	BatchID   string
	MailID    string
	MessageID string
	Charset   string
	IsHTML    bool

	// 附件
	Attachment     string
	AttachmentName string

	// 展示字段（不参与投递逻辑，报告中的“威胁评分”）
	ThreatScore int

	Now   time.Time
	Extra map[string]string
}

// Renderer 是无状态渲染器（随机源为 crypto/rand）。
type Renderer struct{}

// New 返回渲染器。
func New() *Renderer { return &Renderer{} }

// Result 是一次渲染的结果。
type Result struct {
	Text    string
	Unknown []string // 出现但未定义的变量名（去重，保持出现顺序）
}

// Render 渲染模板。
func (r *Renderer) Render(tpl string, ctx *Context) Result {
	if ctx == nil {
		ctx = &Context{}
	}
	if ctx.Now.IsZero() {
		ctx.Now = time.Now()
	}
	if ctx.Charset == "" {
		ctx.Charset = "UTF-8"
	}
	cache := make(map[string]string)
	seen := make(map[string]bool)
	var unknown []string

	note := func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		unknown = append(unknown, name)
	}

	out := renderSegment(tpl, ctx, cache, note)
	return Result{Text: out, Unknown: unknown}
}

// RenderAll 一次性渲染主题 / 正文 / HTML。
func (r *Renderer) RenderAll(subject, text, html string, ctx *Context) (rs, rt, rh Result) {
	rs = r.Render(subject, ctx)
	rt = r.Render(text, ctx)
	rh = r.Render(html, ctx)
	return
}

// renderSegment 处理三层语法。
func renderSegment(s string, ctx *Context, cache map[string]string, note func(string)) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		// {{ ... }}
		if strings.HasPrefix(s[i:], "{{") {
			if end := strings.Index(s[i+2:], "}}"); end >= 0 {
				inner := s[i+2 : i+2+end]
				b.WriteString(resolveExpr(inner, ctx, cache, note))
				i += 2 + end + 2
				continue
			}
		}
		// { ... } 或 {a|b}
		if s[i] == '{' {
			if end := strings.IndexByte(s[i+1:], '}'); end >= 0 {
				inner := s[i+1 : i+1+end]
				if isExpr(inner) {
					b.WriteString(resolveExpr(inner, ctx, cache, note))
					i += 1 + end + 1
					continue
				}
			}
		}
		// $name 或 ${name}
		if s[i] == '$' && i+1 < len(s) {
			if s[i+1] == '{' {
				if end := strings.IndexByte(s[i+2:], '}'); end >= 0 {
					inner := s[i+2 : i+2+end]
					if isExpr(inner) {
						b.WriteString(resolveExpr(inner, ctx, cache, note))
						i += 2 + end + 1
						continue
					}
				}
			} else if isNameStart(s[i+1]) {
				j := i + 1
				for j < len(s) && isNameChar(s[j]) {
					j++
				}
				name := s[i+1 : j]
				if v, ok := lookup(name, ctx, cache); ok {
					b.WriteString(v)
					i = j
					continue
				}
				note(name)
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// isExpr 判断花括号内是否为表达式（变量名或竖线选择池）。
func isExpr(inner string) bool {
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return false
	}
	for _, part := range strings.Split(inner, "|") {
		part = strings.TrimSpace(part)
		if part == "" {
			return false
		}
		// 允许纯文本候选，但整体必须像“标识符”或“含空白文本”的选择池。
	}
	return true
}

func resolveExpr(inner string, ctx *Context, cache map[string]string, note func(string)) string {
	inner = strings.TrimSpace(inner)
	parts := strings.Split(inner, "|")
	if len(parts) > 1 {
		idx, err := randInt(len(parts))
		if err != nil {
			return parts[0]
		}
		pick := strings.TrimSpace(parts[idx])
		// 候选本身可以是变量
		if v, ok := lookup(pick, ctx, cache); ok {
			return v
		}
		return pick
	}
	if v, ok := lookup(inner, ctx, cache); ok {
		return v
	}
	note(inner)
	return "{" + inner + "}"
}

func isNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isNameChar(c byte) bool {
	return isNameStart(c) || (c >= '0' && c <= '9')
}

// lookup 查询变量；随机类变量在同一次渲染内保持一致（缓存）。
func lookup(name string, ctx *Context, cache map[string]string) (string, bool) {
	if v, ok := cache[name]; ok {
		return v, true
	}
	v, ok := compute(name, ctx)
	if !ok {
		return "", false
	}
	cache[name] = v
	return v, true
}

func compute(name string, ctx *Context) (string, bool) {
	switch name {
	// ── 发件人 ──
	case "sender":
		return ctx.SenderEmail, ctx.SenderEmail != ""
	case "sender_name":
		return ctx.SenderName, true
	case "sender_name_b64":
		return b64(ctx.SenderName), true
	case "from_name":
		return ctx.SenderName, true
	case "from_name_b64":
		return b64(ctx.SenderName), true
	case "sender_email":
		return ctx.SenderEmail, true
	case "from_email":
		return ctx.SenderEmail, true
	case "sender_domain":
		return ctx.SenderDomain, true
	case "from_domain":
		return ctx.SenderDomain, true
	case "sender_localpart":
		return ctx.SenderLocal, true
	case "sender_user":
		return firstNonEmpty(ctx.SenderLocal, ctx.SenderEmail), true
	case "random_username":
		return strings.ToLower(pick(firstNames)) + padDigits(3), true

	// ── 收件人 ──
	case "to_email":
		return ctx.ToEmail, true
	case "to_name":
		return ctx.ToName, true
	case "to_domain":
		return ctx.ToDomain, true
	case "reply_to":
		return firstNonEmpty(ctx.ReplyTo, ctx.SenderEmail), true

	// ── 主题与正文 ──
	case "subject":
		return ctx.Subject, true
	case "subject_b64":
		return b64(ctx.Subject), true
	case "date", "current_date", "today":
		return ctx.Now.Format("2006-01-02"), true
	case "datetime":
		return ctx.Now.Format("2006-01-02 15:04:05"), true
	case "timestamp":
		return strconv.FormatInt(ctx.Now.Unix(), 10), true
	case "time":
		return ctx.Now.Format("15:04:05"), true

	// ── 协议与主机 ──
	case "helo", "ehlo":
		return ctx.HELO, true
	case "mx_domain":
		return ctx.MXDomain, true
	case "mx_host":
		return ctx.MXHost, true
	case "smtp_ip":
		return ctx.SMTPIP, true

	// ── 随机与标识 ──
	case "random":
		return randAlnum(8), true
	case "random_id":
		return randAlnum(12), true
	case "random_uuid":
		return uuid4(), true
	case "random_token":
		return randHex(24), true
	case "random_hex":
		return randHex(16), true
	case "random_number":
		return randDigits(6), true
	case "random_text":
		return randAlpha(10), true
	case "random_alnum":
		return randAlnum(10), true
	case "random_alpha":
		return randAlpha(8), true
	case "random_upper":
		return strings.ToUpper(randAlpha(8)), true
	case "random_upper_alnum":
		return strings.ToUpper(randAlnum(8)), true
	case "random_lower":
		return strings.ToLower(randAlpha(8)), true
	case "random_lower_alnum":
		return strings.ToLower(randAlnum(8)), true
	case "random_name":
		return pick(firstNames), true
	case "random_fullname":
		return pick(lastNames) + pick(firstNames), true

	// ── 附件 ──
	case "attachment":
		return ctx.Attachment, true
	case "attachment_name":
		return firstNonEmpty(ctx.AttachmentName, ctx.Attachment), true

	// ── 序号与批次 ──
	case "seq", "index":
		return strconv.Itoa(ctx.Seq), true
	case "batch_id":
		return ctx.BatchID, true
	case "mail_id":
		return ctx.MailID, true
	case "message_id":
		return ctx.MessageID, true
	case "charset":
		return ctx.Charset, true
	case "threat_score":
		return strconv.Itoa(ctx.ThreatScore), true
	}
	if ctx.Extra != nil {
		if v, ok := ctx.Extra[name]; ok {
			return v, true
		}
	}
	return "", false
}

// ── 取值池 ──

var (
	firstNames = []string{
		"haruto", "yuto", "sota", "ren", "riku", "yui", "sakura", "aoi", "hinata", "mei",
		"takumi", "daiki", "kaito", "shota", "naoki", "emi", "kaori", "misaki", "yuki", "nana",
	}
	lastNames = []string{
		"sato", "suzuki", "takahashi", "tanaka", "watanabe", "ito", "yamamoto", "nakamura",
		"kobayashi", "kato", "yoshida", "yamada", "sasaki", "yamaguchi", "matsumoto", "inoue",
	}
	jpFirstNames = []string{
		"はると", "ゆうと", "そうた", "れん", "りく", "ゆい", "さくら", "あおい", "ひなた", "めい",
	}
	jpLastNames = []string{
		"佐藤", "鈴木", "高橋", "田中", "渡辺", "伊藤", "山本", "中村", "小林", "加藤",
	}
)

// PoolNames 返回取值池名称，供界面提示。
func PoolNames() []string {
	return []string{"数字池", "小写池", "大写池", "字母池", "字母数字池", "十六进制池", "名字池", "姓氏池", "日名池", "日姓池"}
}

const (
	charsDigits = "0123456789"
	charsLower  = "abcdefghijklmnopqrstuvwxyz"
	charsUpper  = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	charsAlpha  = charsLower + charsUpper
	charsAlnum  = charsAlpha + charsDigits
	charsHex    = "0123456789abcdef"
)

func randString(alphabet string, n int) string {
	if n <= 0 || alphabet == "" {
		return ""
	}
	b := make([]byte, n)
	for i := range b {
		v, err := randInt(len(alphabet))
		if err != nil {
			b[i] = alphabet[0]
			continue
		}
		b[i] = alphabet[v]
	}
	return string(b)
}

func randDigits(n int) string { return randString(charsDigits, n) }
func randAlpha(n int) string  { return randString(charsAlpha, n) }
func randAlnum(n int) string  { return randString(charsAlnum, n) }
func randHex(n int) string    { return randString(charsHex, n) }

func padDigits(n int) string {
	s := randDigits(n)
	return s
}

func pick(pool []string) string {
	if len(pool) == 0 {
		return ""
	}
	i, err := randInt(len(pool))
	if err != nil {
		return pool[0]
	}
	return pool[i]
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func uuid4() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func randInt(n int) (int, error) {
	if n <= 0 {
		return 0, fmt.Errorf("空区间")
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, err
	}
	return int(v.Int64()), nil
}
