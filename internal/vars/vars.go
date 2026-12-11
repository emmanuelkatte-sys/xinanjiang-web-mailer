// Package vars 实现原版模板变量体系（110 个变量名，来自样本 #US）。
//
// 语法标记（与原版一致）：竖线选择、花括号、美元号。
//
//	{var}    ${var}   $var    {{var}}          取值
//	{a|b|c}  {{a|b|c}}                          从候选中随机取一个
//
// 变量名清单见 docs/FEATURE-MATRIX.md 附录（从 1365 条 #US 中提取）。
// 未知变量原样保留并上报，避免破坏模板正文。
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
// 字段对应原版 Services.变量上下文 的 13 个成员，并按其语义补充。
type Context struct {
	// 原版成员：人 / 账户 / 覆盖 / 序号 / 批次 / 邮件 / 消息 / 编码 / HTML / 主题 / 正文 / 附件名
	SenderName   string // 发件名覆盖
	SenderEmail  string // 发件邮箱覆盖
	SenderLocal  string
	SenderDomain string
	ReplyTo      string
	ReturnPath   string

	ToEmail  string
	ToName   string
	ToDomain string

	Subject          string
	TextBody         string
	HTMLBody         string
	Charset          string
	TransferEncoding string
	IsHTML           bool

	HELO     string
	MXDomain string
	MXHost   string
	SMTPIP   string
	LocalIP  string
	Hostname string
	Boundary string

	Seq       int
	BatchID   string
	MailID    string
	MessageID string
	TaskID    int64

	Attachment     string
	AttachmentName string

	ThreatScore int

	Now   time.Time
	Extra map[string]string // 收件人级自定义变量
}

// Renderer 是无状态渲染器（随机源为 crypto/rand）。
type Renderer struct{}

// New 返回渲染器。
func New() *Renderer { return &Renderer{} }

// Result 是一次渲染的结果。
type Result struct {
	Text    string
	Unknown []string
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
	return Result{Text: renderSegment(tpl, ctx, cache, note), Unknown: unknown}
}

// RenderAll 一次性渲染主题 / 正文 / HTML。
func (r *Renderer) RenderAll(subject, text, html string, ctx *Context) (rs, rt, rh Result) {
	rs = r.Render(subject, ctx)
	rt = r.Render(text, ctx)
	rh = r.Render(html, ctx)
	return
}

// ── 语法解析 ──

func renderSegment(s string, ctx *Context, cache map[string]string, note func(string)) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "{{") {
			if end := strings.Index(s[i+2:], "}}"); end >= 0 {
				b.WriteString(resolveExpr(s[i+2:i+2+end], ctx, cache, note))
				i += 2 + end + 2
				continue
			}
		}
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

func isExpr(inner string) bool {
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return false
	}
	for _, part := range strings.Split(inner, "|") {
		if strings.TrimSpace(part) == "" {
			return false
		}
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

func isNameChar(c byte) bool { return isNameStart(c) || (c >= '0' && c <= '9') }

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

// ── 变量实现（110 个）──

func compute(name string, ctx *Context) (string, bool) {
	// 收件人级自定义变量优先
	if ctx.Extra != nil {
		if v, ok := ctx.Extra[name]; ok {
			return v, true
		}
	}

	switch name {
	// ── 发件人 ──
	case "sender", "sender_email", "from_email", "mail_from", "envelope_from", "return_path":
		return firstNonEmpty(ctx.ReturnPath, ctx.SenderEmail), true
	case "sender_name", "from_name":
		return ctx.SenderName, true
	case "sender_name_b64", "from_name_b64":
		return b64(ctx.SenderName), true
	case "sender_domain", "from_domain":
		return ctx.SenderDomain, true
	case "sender_localpart", "sender_user":
		return firstNonEmpty(ctx.SenderLocal, ctx.SenderEmail), true

	// ── 收件人 / 信封 ──
	case "to_email", "recipient_email", "envelope_to", "rcpt_to":
		return ctx.ToEmail, true
	case "to_name", "recipient_name":
		return ctx.ToName, true
	case "to_domain", "recipient_domain":
		return ctx.ToDomain, true
	case "recipient_user", "recipient_localpart":
		return localOf(ctx.ToEmail), true
	case "reply_to":
		return firstNonEmpty(ctx.ReplyTo, ctx.SenderEmail), true

	// ── 主题与正文 ──
	case "subject":
		return ctx.Subject, true
	case "subject_b64":
		return b64(ctx.Subject), true
	case "body", "text", "content":
		if ctx.IsHTML && ctx.HTMLBody != "" {
			return ctx.HTMLBody, true
		}
		return ctx.TextBody, true
	case "html":
		return ctx.HTMLBody, true
	case "content_type":
		if ctx.IsHTML {
			return "text/html; charset=" + ctx.Charset, true
		}
		return "text/plain; charset=" + ctx.Charset, true
	case "content_transfer_encoding", "encoding":
		return firstNonEmpty(ctx.TransferEncoding, "base64"), true
	case "charset":
		return ctx.Charset, true
	case "boundary", "mime_boundary":
		return ctx.Boundary, true

	// ── 协议与主机 ──
	case "helo", "ehlo", "hostname", "fqdn", "server_hostname":
		return firstNonEmpty(ctx.HELO, ctx.Hostname), true
	case "mx_domain":
		return ctx.MXDomain, true
	case "mx_host":
		return ctx.MXHost, true
	case "smtp_ip", "server_ip", "remote_ip":
		return ctx.SMTPIP, true
	case "local_ip", "ip":
		return ctx.LocalIP, true

	// ── 标识 ──
	case "message_id", "msgid":
		return ctx.MessageID, true
	case "uuid", "guid":
		return uuid4(), true
	case "random_uuid":
		return uuid4(), true
	case "session_id", "request_id", "trace_id", "queue_id":
		return randHex(16), true
	case "task_id":
		return strconv.FormatInt(ctx.TaskID, 10), true
	case "id", "index", "sequence", "counter", "seq":
		return strconv.Itoa(ctx.Seq), true
	case "batch_id":
		return ctx.BatchID, true
	case "mail_id":
		return ctx.MailID, true

	// ── 随机值 ──
	case "random":
		return randAlnum(8), true
	case "random_id":
		return randAlnum(12), true
	case "random_token":
		return randHex(24), true
	case "random_hex":
		return randHex(16), true
	case "random_number", "number_random":
		return randDigits(6), true
	case "random_text":
		return randAlpha(10), true
	case "random_alnum":
		return randAlnum(10), true
	case "random_upper":
		return strings.ToUpper(randAlpha(8)), true
	case "random_upper_alnum":
		return strings.ToUpper(randAlnum(8)), true
	case "random_lower":
		return strings.ToLower(randAlpha(8)), true
	case "random_lower_alnum":
		return strings.ToLower(randAlnum(8)), true
	case "random_username", "username", "username_random":
		return strings.ToLower(pick(evidenceFirstMale)) + padDigits(3), true

	// ── 人名池 ──
	case "person_name", "random_fullname":
		return title(pick(evidenceFirstMale)) + " " + title(pick(evidenceLastEn)), true
	case "random_name":
		return pick(evidenceFirstMale), true
	case "first_name":
		return pick(evidenceFirstMale), true
	case "last_name":
		return pick(evidenceLastEn), true

	// ── 时间 ──
	case "date", "current_date", "today":
		return ctx.Now.Format("2006-01-02"), true
	case "time":
		return ctx.Now.Format("15:04:05"), true
	case "datetime":
		return ctx.Now.Format("2006-01-02 15:04:05"), true
	case "timestamp", "unix_timestamp":
		return strconv.FormatInt(ctx.Now.Unix(), 10), true
	case "rfc_date", "rfc2822_date", "mail_date":
		return ctx.Now.Format(time.RFC1123Z), true
	case "year", "yyyy":
		return ctx.Now.Format("2006"), true
	case "month", "mm":
		return ctx.Now.Format("01"), true
	case "day", "dd":
		return ctx.Now.Format("02"), true
	case "hour":
		return ctx.Now.Format("15"), true
	case "minute":
		return ctx.Now.Format("04"), true
	case "second", "ss":
		return ctx.Now.Format("05"), true
	case "weekday":
		return ctx.Now.Format("Monday"), true
	case "timezone":
		return ctx.Now.Format("-0700"), true

	// ── 附件 ──
	case "attachment":
		return ctx.Attachment, true
	case "attachment_name", "filename":
		return firstNonEmpty(ctx.AttachmentName, ctx.Attachment), true

	// ── 评分与画像（原版界面字段）──
	case "threatscore", "threat_score":
		return strconv.Itoa(ctx.ThreatScore), true
	case "city":
		return pick(cities), true
	case "country":
		return pick(countries), true
	case "company":
		return pick(companies), true
	case "address":
		return randDigits(3) + "-" + randDigits(2) + "-" + randDigits(2) + " " + pick(cities), true
	case "phone":
		return "0" + pick([]string{"90", "80", "70"}) + "-" + randDigits(4) + "-" + randDigits(4), true
	}
	return "", false
}

// PoolNames 返回取值池名称，供界面提示。
func PoolNames() []string {
	return []string{"数字池", "小写池", "大写池", "字母池", "字母数字池", "十六进制池", "名字池", "姓氏池", "日名池", "日姓池"}
}

// ── 取值池 ──

// 原版 #US 中未出现具体取值，此处给中性样本（与样本池同一形态）。
var (
	cities    = []string{"Tokyo", "Osaka", "Nagoya", "Fukuoka", "Sapporo", "Kobe", "Kyoto", "Sendai"}
	countries = []string{"JP", "Japan"}
	companies = []string{"Sakura Trading", "Nihon Systems", "Asahi Works", "Kanto Logistics", "Mirai Media"}
)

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
func padDigits(n int) string  { return randDigits(n) }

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

func title(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func localOf(addr string) string {
	if i := strings.LastIndex(addr, "@"); i > 0 {
		return addr[:i]
	}
	return addr
}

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
