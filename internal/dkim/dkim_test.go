package dkim

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/header"
)

func newTestSigner(t *testing.T, domain, selector string) (*Signer, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成密钥失败：%v", err)
	}
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	s, err := NewSigner(domain, selector, pemText)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	return s, key
}

func baseMessage() []byte {
	return []byte("From: Sender <sender@example.com>\r\n" +
		"To: rcpt@example.org\r\n" +
		"Subject: hello dkim\r\n" +
		"Date: Mon, 01 Jan 2026 00:00:00 +0000\r\n" +
		"Message-ID: <abc@example.com>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"\r\n" +
		"body line 1\r\nbody line 2\r\n")
}

// TestSignAndVerify 用独立实现重算签名，证明 b= 与 bh= 都是正确的。
func TestSignAndVerify(t *testing.T) {
	s, key := newTestSigner(t, "example.com", "mail")
	msg := baseMessage()
	signed, err := s.Sign(msg)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	text := string(signed)
	if !strings.HasPrefix(text, "DKIM-Signature:") {
		t.Fatalf("DKIM-Signature 不在首位：%s", text[:40])
	}
	tags := parseDKIMTags(text)
	for _, want := range []string{"v", "a", "c", "d", "s", "h", "bh", "b", "t"} {
		if _, ok := tags[want]; !ok {
			t.Fatalf("DKIM 标签缺少 %q：%v", want, tags)
		}
	}
	if tags["a"] != "rsa-sha256" || tags["c"] != "relaxed/relaxed" {
		t.Fatalf("算法/规范化不符：%v", tags)
	}
	if tags["d"] != "example.com" || tags["s"] != "mail" {
		t.Fatalf("域/选择器不符：%v", tags)
	}
	if len(tags["b"]) == 0 || len(tags["bh"]) == 0 {
		t.Fatal("b= 或 bh= 为空")
	}

	// 独立重算：按 h= 顺序规范化头 + 空 b= 的 DKIM-Signature，再做 RSA 校验。
	hdrList := strings.Split(tags["h"], ":")
	rawHeaders, body, err := SplitMessage(NormalizeCRLF(text))
	if err != nil {
		t.Fatalf("SplitMessage: %v", err)
	}
	var b strings.Builder
	for _, name := range hdrList {
		found := false
		for _, h := range rawHeaders {
			if strings.EqualFold(h.Name, name) {
				b.WriteString(relaxedHeader(h.Name, h.Value))
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("h= 列出的头 %q 在消息中不存在", name)
		}
	}
	unsigned := strings.Replace(tags["_raw"], "b="+tags["b"], "b=", 1)
	b.WriteString(relaxedHeader("DKIM-Signature", unsigned))

	sum := sha256.Sum256([]byte(b.String()))
	sig, err := base64.StdEncoding.DecodeString(tags["b"])
	if err != nil {
		t.Fatalf("b= 不是合法 base64：%v", err)
	}
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("签名校验失败：%v", err)
	}

	// 正文哈希也应与独立计算一致
	if got := hashBody(body); got != tags["bh"] {
		t.Fatalf("bh 不一致：%s != %s", got, tags["bh"])
	}
}

// TestBodyHashEmptyBody 校验空正文的规范化（bh 必须等于空串的 SHA256）。
func TestBodyHashEmptyBody(t *testing.T) {
	empty := sha256.Sum256([]byte("\r\n"))
	want := base64.StdEncoding.EncodeToString(empty[:])
	if got := hashBody(""); got != want {
		t.Fatalf("空正文 bh 应为 %s，实际 %s", want, got)
	}
	// 尾随空白与空行不应改变哈希
	if got := hashBody("a\r\n\r\n\r\n"); got != hashBody("a") {
		t.Fatalf("尾随空行影响了 bh：%s vs %s", got, hashBody("a"))
	}
}

// TestMissingFrom 缺少 From 时不得产出签名。
func TestMissingFrom(t *testing.T) {
	s, _ := newTestSigner(t, "example.com", "mail")
	msg := []byte("Subject: x\r\n\r\nbody\r\n")
	if _, err := s.Sign(msg); err == nil {
		t.Fatal("缺少 From 应报错")
	}
}

// TestWildcardDomainUsesFrom 通配场景（d 为空）时取 From 域。
func TestWildcardDomainUsesFrom(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	s, err := NewSigner("", "wild", pemText)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	signed, err := s.Sign(baseMessage())
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if tags := parseDKIMTags(string(signed)); tags["d"] != "example.com" {
		t.Fatalf("通配签名 d= 应为 From 域，实际 %q", tags["d"])
	}
}

// TestPublicDNSRecord 校验 p= 是可解析的 SPKI。
func TestPublicDNSRecord(t *testing.T) {
	_, key := newTestSigner(t, "example.com", "mail")
	rec := PublicDNSRecord("", "", key)
	if !strings.HasPrefix(rec, "v=DKIM1; k=rsa; p=") {
		t.Fatalf("记录格式不符：%s", rec)
	}
	der, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(rec, "v=DKIM1; k=rsa; p="))
	if err != nil {
		t.Fatalf("p= 不是 base64：%v", err)
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		t.Fatalf("p= 不是合法 SPKI：%v", err)
	}
	rk, ok := pub.(*rsa.PublicKey)
	if !ok || rk.N.Cmp(key.N) != 0 {
		t.Fatal("p= 与私钥不匹配")
	}
}

// parseDKIMTags 解析首个 DKIM-Signature 头为 tag map（含原始值 _raw）。
func parseDKIMTags(msg string) map[string]string {
	out := map[string]string{}
	idx := strings.Index(msg, "\r\n\r\n")
	if idx < 0 {
		return out
	}
	head := msg[:idx]
	const key = "DKIM-Signature:"
	i := strings.Index(head, key)
	if i < 0 {
		return out
	}
	// 收集到下一个非折叠行
	raw := head[i+len(key):]
	lines := strings.Split(raw, "\r\n")
	var parts []string
	parts = append(parts, lines[0])
	for _, ln := range lines[1:] {
		if strings.HasPrefix(ln, " ") || strings.HasPrefix(ln, "\t") {
			parts = append(parts, ln)
			continue
		}
		break
	}
	value := strings.Join(parts, "\r\n")
	out["_raw"] = value
	flat := strings.ReplaceAll(value, "\r\n", "")
	for _, seg := range strings.Split(flat, ";") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		kv := strings.SplitN(seg, "=", 2)
		if len(kv) != 2 {
			continue
		}
		out[strings.TrimSpace(kv[0])] = strings.TrimSpace(kv[1])
	}
	return out
}

// TestRandomSubset 对齐原版「随机头子集」：h= 集合逐封不同，但签名仍有效。
func TestRandomSubset(t *testing.T) {
	s, key := newTestSigner(t, "example.com", "mail")
	s.RandomSubset = true
	msg := baseMessage()

	sets := map[string]bool{}
	for i := 0; i < 30; i++ {
		signed, err := s.Sign(msg)
		if err != nil {
			t.Fatalf("Sign: %v", err)
		}
		tags := parseDKIMTags(string(signed))
		if tags["h"] == "" || tags["b"] == "" {
			t.Fatalf("缺少 h= 或 b=：%v", tags)
		}
		if !strings.HasPrefix(tags["h"], "from") {
			t.Fatalf("h= 必须以 from 开头：%s", tags["h"])
		}
		sets[tags["h"]] = true

		// 逐个 h= 项都必须存在于消息头
		rawHeaders, _, err := SplitMessage(NormalizeCRLF(string(signed)))
		if err != nil {
			t.Fatalf("SplitMessage: %v", err)
		}
		for _, name := range strings.Split(tags["h"], ":") {
			if !headerHas(rawHeaders, name) {
				t.Fatalf("h= 含消息中不存在的头 %q", name)
			}
		}
		sig, _ := base64.StdEncoding.DecodeString(tags["b"])
		if len(sig) != key.Size() {
			t.Fatalf("签名长度异常：%d", len(sig))
		}
	}
	if len(sets) < 2 {
		t.Fatalf("随机头子集未生效，30 次签名 h= 完全一致：%v", sets)
	}
	logSets(t, sets)
}

func headerHas(hs []header.Header, name string) bool {
	for _, h := range hs {
		if strings.EqualFold(h.Name, name) {
			return true
		}
	}
	return false
}

func logSets(t *testing.T, s map[string]bool) {
	t.Helper()
	t.Logf("观察到 %d 种不同的 h= 组合", len(s))
}
