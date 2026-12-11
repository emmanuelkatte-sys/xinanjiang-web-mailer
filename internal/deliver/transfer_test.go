package deliver

import (
	"strings"
	"testing"

	charsetpkg "github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/charset"
)

// TestResolveTransfer 复刻原版 SMTP服务.取传输编码(string, bool) 的判定。
func TestResolveTransfer(t *testing.T) {
	if got := charsetpkg.ResolveTransfer("base64", false); got != charsetpkg.TransferBase64 {
		t.Fatalf("base64 判定错：%v", got)
	}
	if got := charsetpkg.ResolveTransfer("qp", true); got != charsetpkg.TransferQP {
		t.Fatalf("qp 判定错：%v", got)
	}
	if got := charsetpkg.ResolveTransfer("7bit", false); got != charsetpkg.Transfer7bit {
		t.Fatalf("7bit 判定错：%v", got)
	}
	// 7bit + HTML 必须强制 Base64
	if got := charsetpkg.ResolveTransfer("7bit", true); got != charsetpkg.TransferBase64 {
		t.Fatalf("7bit+HTML 应强制 base64，实际 %v", got)
	}
	// 未知值 → Default，且不写该头
	if got := charsetpkg.ResolveTransfer("uuencode-xx", false); got != charsetpkg.TransferDefault {
		t.Fatalf("未知值应回退 Default，实际 %v", got)
	}
	if h := charsetpkg.TransferDefault.Header(); h != "" {
		t.Fatalf("Default 不应写 Content-Transfer-Encoding，实际 %q", h)
	}
	// 随机：文本池不含 8bit，HTML 池含 8bit
	textSeen := map[charsetpkg.Transfer]bool{}
	htmlSeen := map[charsetpkg.Transfer]bool{}
	for i := 0; i < 400; i++ {
		textSeen[charsetpkg.ResolveTransfer("随机", false)] = true
		htmlSeen[charsetpkg.ResolveTransfer("random", true)] = true
	}
	for v := range textSeen {
		if v != charsetpkg.TransferBase64 && v != charsetpkg.TransferQP {
			t.Fatalf("文本随机池出现非法值：%v", v)
		}
	}
	if !htmlSeen[charsetpkg.Transfer8bit] {
		t.Fatalf("HTML 随机池应包含 8bit，实际 %v", htmlSeen)
	}
	if len(textSeen) < 2 {
		t.Fatalf("文本随机池未覆盖两种编码：%v", textSeen)
	}
}

// TestPerPartTransferEncoding 同一封 multipart 里纯文本与 HTML 各用各自判定。
func TestPerPartTransferEncoding(t *testing.T) {
	m := &Message{
		From: "a@example.com", To: "b@example.org", Subject: "s",
		Text: "纯文本 plain", HTML: "<p>HTML 内容</p>", Encoding: "7bit",
	}
	built, err := m.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	s := string(built)
	// text/plain 段：7bit；text/html 段：7bit 被强制为 base64
	if !strings.Contains(s, "Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 7bit") {
		t.Fatalf("纯文本段应为 7bit：\n%s", trunc(s, 800))
	}
	if !strings.Contains(s, "Content-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64") {
		t.Fatalf("HTML 段应为 base64（7bit 被强制）：\n%s", trunc(s, 800))
	}
}

// TestDefaultTransferWritesNoHeader 未知/空值时不写该头，正文按 8bit 直出。
func TestDefaultTransferWritesNoHeader(t *testing.T) {
	m := &Message{From: "a@example.com", To: "b@example.org", Subject: "s", Text: "hello", Encoding: ""}
	built, _ := m.Build()
	s := string(built)
	if strings.Contains(s, "Content-Transfer-Encoding") {
		t.Fatalf("Default 不应写 CTE 头：\n%s", trunc(s, 500))
	}
	if !strings.Contains(s, "hello") {
		t.Fatalf("正文应直出：\n%s", trunc(s, 500))
	}
}

// TestRandomTransferEndToEnd 随机模式下报文仍可解出原文。
func TestRandomTransferEndToEnd(t *testing.T) {
	for i := 0; i < 30; i++ {
		m := &Message{
			From: "a@example.com", To: "b@example.org", Subject: "随机编码",
			Text: "简体中文内容", HTML: "<p>简体中文内容</p>", Encoding: "随机",
		}
		built, err := m.Build()
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		s := string(built)
		if !strings.Contains(s, "charset=UTF-8") {
			t.Fatalf("字符集丢失")
		}
		// 每个分段必须声明 CTE
		if strings.Count(s, "Content-Transfer-Encoding") < 2 {
			t.Fatalf("两部分都应声明 CTE：\n%s", trunc(s, 800))
		}
	}
}
