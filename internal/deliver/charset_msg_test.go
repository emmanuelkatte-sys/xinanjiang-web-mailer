package deliver

import (
	"encoding/base64"
	charsetpkg "github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/charset"
	"strings"
	"testing"
)

func decodeTransfer(t *testing.T, body, enc string) []byte {
	t.Helper()
	lines := strings.Split(body, "\r\n")
	var b strings.Builder
	for _, l := range lines {
		if l == "" || strings.HasPrefix(l, "--") || strings.Contains(l, ":") {
			continue
		}
		b.WriteString(strings.TrimSpace(l))
	}
	raw, err := base64.StdEncoding.DecodeString(b.String())
	if err != nil {
		t.Fatalf("base64 解码失败：%v", err)
	}
	return raw
}

func TestMessageCharset(t *testing.T) {
	cases := []struct{ cs, text, wantHeader string }{
		{"UTF-8", "你好世界", "=?UTF-8?B?"},
		{"GBK", "你好世界", "=?GBK?B?"},
		{"Shift_JIS", "こんにちは", "=?Shift_JIS?B?"},
		{"ISO-8859-1", "Grüße", "=?ISO-8859-1?B?"},
	}
	for _, c := range cases {
		m := &Message{
			From: "a@example.com", FromName: "测试发件人", To: "b@example.org",
			Subject: "主题 " + c.text, Text: c.text, Charset: c.cs,
		}
		built, err := m.Build()
		if err != nil {
			t.Fatalf("%s Build: %v", c.cs, err)
		}
		s := string(built)
		if !strings.Contains(s, "charset="+c.cs) {
			t.Fatalf("%s 未写入 Content-Type charset：\n%s", c.cs, trunc(s, 400))
		}
		if !strings.Contains(s, c.wantHeader) {
			t.Fatalf("%s 主题未按字符集做 RFC2047：\n%s", c.cs, trunc(s, 600))
		}
		// 正文应能按该字符集解回原文
		idx := strings.Index(s, "\r\n\r\n")
		body := s[idx+4:]
		raw := decodeTransfer(t, body, "base64")
		back, err := decodeBytes(raw, c.cs)
		if err != nil || back != c.text {
			t.Fatalf("%s 正文解码不一致：%q vs %q (%v)", c.cs, back, c.text, err)
		}
	}
}

func TestHTMLToText(t *testing.T) {
	in := `<html><body><p>你好&nbsp;世界</p><br><div>第二行 &amp; 更多</div></body></html>`
	out := HTMLToText(in)
	if strings.Contains(out, "<") || strings.Contains(out, "&nbsp;") {
		t.Fatalf("HTML 未清理干净：%q", out)
	}
	for _, want := range []string{"你好", "世界", "第二行", "&"} {
		if !strings.Contains(out, want) {
			t.Fatalf("转纯文本缺 %q：%q", want, out)
		}
	}
}

func decodeBytes(raw []byte, cs string) (string, error) { return charsetpkg.Decode(raw, cs) }

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
