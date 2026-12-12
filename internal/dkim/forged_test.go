package dkim

import (
	"strings"
	"testing"
)

// TestForgedSignatureShape 占位头必须符合原版形状：随机 selector、随机 bh/b、From 在 h= 首位。
func TestForgedSignatureShape(t *testing.T) {
	msg := []byte("From: a@example.com\r\nTo: b@example.org\r\nSubject: s\r\nDate: x\r\n\r\nhello\r\n")
	out, err := ForgedSignature(msg, "example.com", "docomo.ne.jp", false, DefaultSignedHeaders)
	if err != nil {
		t.Fatalf("ForgedSignature: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "DKIM-Signature: v=1; a=rsa-sha256; c=relaxed/relaxed;") {
		t.Fatalf("缺少签名头：\n%s", s)
	}
	if !strings.Contains(s, "d=example.com; s=s") {
		t.Fatalf("d=/s= 不符：\n%s", s)
	}
	if !strings.Contains(s, "bh=") || !strings.Contains(s, "b=") {
		t.Fatalf("缺少 bh=/b=：\n%s", s)
	}
	// h= 必须以 from 开头
	idx := strings.Index(s, "h=")
	seg := s[idx:]
	end := strings.Index(seg, ";")
	if !strings.HasPrefix(seg[2:end], "from") {
		t.Fatalf("h= 应以 from 开头：%s", seg[:end])
	}
	// 正文未被破坏
	if !strings.HasSuffix(strings.TrimSpace(s), "hello") {
		t.Fatalf("正文被破坏：\n%s", s)
	}
}

// TestForgedSignatureWildcard 通配时 d= 用收件域。
func TestForgedSignatureWildcard(t *testing.T) {
	msg := []byte("From: a@example.com\r\nTo: b@docomo.ne.jp\r\nSubject: s\r\n\r\nx\r\n")
	out, _ := ForgedSignature(msg, "example.com", "docomo.ne.jp", true, DefaultSignedHeaders)
	if !strings.Contains(string(out), "d=docomo.ne.jp;") {
		t.Fatalf("通配应使用收件域：\n%s", string(out))
	}
	// 收件域为空时退回发件域
	out2, _ := ForgedSignature(msg, "example.com", "", true, DefaultSignedHeaders)
	if !strings.Contains(string(out2), "d=example.com;") {
		t.Fatalf("收件域为空应退回发件域：\n%s", string(out2))
	}
}

// TestForgedSignatureRandomized 每封 selector/b/bh 都应不同。
func TestForgedSignatureRandomized(t *testing.T) {
	msg := []byte("From: a@example.com\r\nTo: b@example.org\r\nSubject: s\r\n\r\nx\r\n")
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		out, err := ForgedSignature(msg, "example.com", "", false, DefaultSignedHeaders)
		if err != nil {
			t.Fatal(err)
		}
		s := string(out)
		i2 := strings.Index(s, "s=s")
		sel := s[i2 : i2+16]
		if seen[sel] {
			t.Fatalf("selector 重复：%s", sel)
		}
		seen[sel] = true
	}
}
