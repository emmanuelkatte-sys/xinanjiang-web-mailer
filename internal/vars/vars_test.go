package vars

import (
	"strings"
	"testing"
	"time"
)

func ctx() *Context {
	return &Context{
		SenderName:   "新安江",
		SenderEmail:  "sender@example.com",
		SenderLocal:  "sender",
		SenderDomain: "example.com",
		ToEmail:      "rcpt@example.org",
		ToName:       "收件人",
		ToDomain:     "example.org",
		Subject:      "主题",
		Seq:          7,
		BatchID:      "T1",
		MailID:       "T1-7",
		Charset:      "UTF-8",
		Now:          time.Date(2026, 12, 11, 10, 30, 0, 0, time.UTC),
	}
}

func TestThreeSyntaxes(t *testing.T) {
	r := New()
	got := r.Render("A={to_email} B=${to_email} C=$to_email D={{to_email}}", ctx()).Text
	want := "A=rcpt@example.org B=rcpt@example.org C=rcpt@example.org D=rcpt@example.org"
	if got != want {
		t.Fatalf("三套语法解析不符：\n got %q\nwant %q", got, want)
	}
}

func TestSenderVariables(t *testing.T) {
	r := New()
	c := ctx()
	for expr, want := range map[string]string{
		"{sender}":           "sender@example.com",
		"{sender_name}":      "新安江",
		"{from_domain}":      "example.com",
		"{sender_localpart}": "sender",
		"{to_domain}":        "example.org",
		"{reply_to}":         "sender@example.com",
		"{date}":             "2026-12-11",
		"{timestamp}":        "1796985000",
		"{seq}":              "7",
		"{batch_id}":         "T1",
	} {
		if got := r.Render(expr, c).Text; got != want {
			t.Fatalf("%s 期望 %q，实际 %q", expr, want, got)
		}
	}
}

func TestBase64Variables(t *testing.T) {
	r := New()
	c := ctx()
	got := r.Render("{sender_name_b64}", c).Text
	if got == "" || strings.Contains(got, "{") {
		t.Fatalf("base64 变量未解析：%q", got)
	}
	sub := r.Render("{subject_b64}", c).Text
	if sub == "" {
		t.Fatal("subject_b64 为空")
	}
}

func TestPipeSelection(t *testing.T) {
	r := New()
	seen := map[string]bool{}
	for i := 0; i < 60; i++ {
		got := r.Render("{甲|乙|丙}", ctx()).Text
		seen[got] = true
		if got == "" {
			t.Fatal("选择池输出了空串")
		}
	}
	if len(seen) < 2 {
		t.Fatalf("竖线选择未产生随机性：%v", seen)
	}
}

func TestRandomCachedWithinRender(t *testing.T) {
	r := New()
	out := r.Render("{random_number}|{random_number}", ctx()).Text
	parts := strings.Split(out, "|")
	if len(parts) != 2 {
		t.Fatalf("输出异常：%q", out)
	}
	if parts[0] != parts[1] {
		t.Fatalf("同一次渲染内同名随机变量应一致：%q vs %q", parts[0], parts[1])
	}
	if len(parts[0]) != 6 {
		t.Fatalf("random_number 默认长度应为 6，实际 %q", parts[0])
	}
}

func TestUnknownKeptAndReported(t *testing.T) {
	r := New()
	res := r.Render("前缀 {nope} 后缀", ctx())
	if !strings.Contains(res.Text, "{nope}") {
		t.Fatalf("未知变量应原样保留：%q", res.Text)
	}
	if len(res.Unknown) != 1 || res.Unknown[0] != "nope" {
		t.Fatalf("未知变量未上报：%v", res.Unknown)
	}
}

func TestDollarDoesNotEatPlainText(t *testing.T) {
	r := New()
	got := r.Render("价格 $100 和 $ 符号", ctx()).Text
	if got != "价格 $100 和 $ 符号" {
		t.Fatalf("裸美元符被误解析：%q", got)
	}
}

func TestUUIDAndHexShapes(t *testing.T) {
	r := New()
	u := r.Render("{random_uuid}", ctx()).Text
	if len(u) != 36 || strings.Count(u, "-") != 4 {
		t.Fatalf("UUID 形状不符：%q", u)
	}
	h := r.Render("{random_hex}", ctx()).Text
	if len(h) != 16 {
		t.Fatalf("random_hex 长度应为 16，实际 %q", h)
	}
	up := r.Render("{random_upper}", ctx()).Text
	if up != strings.ToUpper(up) {
		t.Fatalf("random_upper 应全大写：%q", up)
	}
}

func TestAllTemplateVariablesDefined(t *testing.T) {
	// 报告表 14 的变量名必须全部可解析
	names := []string{
		"sender", "sender_name", "sender_name_b64", "from_name", "from_name_b64",
		"sender_email", "from_email", "sender_domain", "from_domain",
		"sender_localpart", "sender_user", "random_username",
		"to_email", "to_name", "to_domain", "reply_to",
		"subject", "subject_b64",
		"helo", "ehlo", "mx_domain", "mx_host", "smtp_ip",
		"random", "random_id", "random_uuid", "random_token", "random_hex",
		"random_number", "random_text", "random_alnum", "random_upper",
		"random_upper_alnum", "random_lower", "random_lower_alnum",
		"attachment", "attachment_name",
	}
	r := New()
	c := ctx()
	c.HELO = "helo.example.com"
	c.MXHost = "mx.example.com"
	c.MXDomain = "example.com"
	c.SMTPIP = "192.0.2.1"
	c.Attachment = "a.pdf"
	for _, n := range names {
		res := r.Render("{"+n+"}", c)
		if len(res.Unknown) > 0 {
			t.Fatalf("变量 %q 未实现", n)
		}
	}
}
