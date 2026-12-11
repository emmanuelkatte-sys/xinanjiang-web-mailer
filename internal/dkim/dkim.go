// Package dkim 实现 DKIM（RFC 6376）rsa-sha256 签名。
//
// 自行实现而非引入第三方库的原因：需要
//  1. 精确控制 h= 头列表（规避层要能裁剪被签的头）；
//  2. 支持“通配域”签名（用同一把密钥 + 非自有域 d=）；
//  3. 与 internal/header 的位图过滤器共享同一套头解析结果。
//
// 规范化固定 relaxed/relaxed。
package dkim

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	mrand "math/rand"
	"strings"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/header"
)

// DefaultSignedHeaders 是默认 h= 列表（只签实际存在的头，From 强制）。
var DefaultSignedHeaders = []string{
	"from", "to", "subject", "date", "message-id", "mime-version",
	"content-type", "content-transfer-encoding", "reply-to",
}

// Signer 是对一把域密钥的封装。
type Signer struct {
	Domain   string
	Selector string
	Key      *rsa.PrivateKey
	Headers  []string // h= 列表；空用 DefaultSignedHeaders
	Expire   time.Duration
	// Identity 写入 i= 标签，空则不写。
	Identity string
	// RandomSubset 为真时，从候选头里随机挑约 80% 参与签名
	// （对应原版 DKIM签名.随机头子集）。From 始终参与。
	RandomSubset bool
}

// NewSigner 从 PEM 私钥构造签名器。PEM 可为 PKCS#1 或 PKCS#8。
func NewSigner(domain, selector, pemText string) (*Signer, error) {
	domain = strings.TrimSpace(strings.ToLower(domain))
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return nil, errors.New("dkim: selector 为空")
	}
	key, err := ParsePrivateKey([]byte(pemText))
	if err != nil {
		return nil, err
	}
	return &Signer{Domain: domain, Selector: selector, Key: key}, nil
}

// ParsePrivateKey 解析 RSA 私钥 PEM。
func ParsePrivateKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("dkim: 私钥不是合法 PEM")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	any, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("dkim: 解析私钥失败: %w", err)
	}
	key, ok := any.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("dkim: 私钥不是 RSA")
	}
	return key, nil
}

// PublicDNSRecord 生成 DKIM 公钥 DNS 记录（TXT 值）。
func PublicDNSRecord(domain, selector string, key *rsa.PrivateKey) string {
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("v=DKIM1; k=rsa; p=%s", base64.StdEncoding.EncodeToString(der))
}

// PublicDNSFor 便于上层用 PEM 直接取记录。
func PublicDNSFor(pemText string) (string, error) {
	key, err := ParsePrivateKey([]byte(pemText))
	if err != nil {
		return "", err
	}
	return PublicDNSRecord("", "", key), nil
}

// Sign 给完整邮件（已含全部头）加上 DKIM-Signature。
//
// 输入 msg 必须是 CRLF 或 LF 分隔的完整消息；输出为 CRLF 规范化的消息。
// headers 为消息头列表（与 msg 一致），body 为规范化前的正文。
func (s *Signer) Sign(msg []byte) ([]byte, error) {
	src := NormalizeCRLF(string(msg))
	rawHeaders, body, err := SplitMessage(src)
	if err != nil {
		return nil, err
	}
	if len(rawHeaders) == 0 {
		return nil, errors.New("dkim: 消息没有头部")
	}
	fromVal, ok := header.Get(rawHeaders, "From")
	if !ok {
		return nil, errors.New("dkim: 缺少 From 头（DKIM 必需）")
	}
	if s.Domain == "" {
		// 通配场景：d= 取 From 域
		if _, domain, e := splitAddr(fromVal); e == nil {
			s.Domain = strings.ToLower(domain)
		}
	}
	if s.Domain == "" {
		return nil, errors.New("dkim: 无法确定签名域 d=")
	}

	signed := s.selectHeaders(rawHeaders)
	bodyHash := hashBody(body)

	now := time.Now()
	// 按 h= 顺序取头值（同名多次出现时自下而上）。
	picked := pickHeaders(rawHeaders, signed)

	var b strings.Builder
	for _, h := range picked {
		b.WriteString(relaxedHeader(h.Name, h.Value))
	}
	// 待签的 DKIM-Signature 头（b= 为空）也要参与签名，且末尾不带 CRLF。
	unsignedDkim := s.buildHeader(signed, bodyHash, now, "")
	b.WriteString(relaxedHeader("DKIM-Signature", unsignedDkim))

	sum := sha256.Sum256([]byte(b.String()))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.Key, crypto.SHA256, sum[:])
	if err != nil {
		return nil, fmt.Errorf("dkim: 签名失败: %w", err)
	}
	bVal := base64.StdEncoding.EncodeToString(sig)

	finalDkim := s.buildHeader(signed, bodyHash, now, bVal)

	var out strings.Builder
	out.WriteString("DKIM-Signature: ")
	out.WriteString(foldValue(finalDkim))
	out.WriteString("\r\n")
	for _, h := range rawHeaders {
		out.WriteString(h.Name)
		out.WriteString(":")
		out.WriteString(h.Value)
		out.WriteString("\r\n")
	}
	out.WriteString("\r\n")
	out.WriteString(body)
	return []byte(out.String()), nil
}

// selectHeaders 计算 h= 列表：保留实际存在的头（From 必须）。
func (s *Signer) selectHeaders(hs []header.Header) []string {
	cand := s.Headers
	if len(cand) == 0 {
		cand = DefaultSignedHeaders
	}
	out := make([]string, 0, len(cand)+1)
	seen := map[string]bool{}
	// From 必须在最前，且不允许缺失。
	out = append(out, "from")
	seen["from"] = true
	picked := make([]string, 0, len(cand))
	for _, name := range cand {
		n := strings.ToLower(strings.TrimSpace(name))
		if n == "" || seen[n] {
			continue
		}
		if header.Has(hs, n) {
			picked = append(picked, n)
			seen[n] = true
		}
	}
	// 随机头子集：打乱后保留约 80%，让每封信的签名头集合不一致。
	if s.RandomSubset && len(picked) > 3 {
		mrand.Shuffle(len(picked), func(i, j int) { picked[i], picked[j] = picked[j], picked[i] })
		keep := len(picked) * 4 / 5
		if keep < 3 {
			keep = 3
		}
		picked = picked[:keep]
	}
	out = append(out, picked...)
	return out
}

func (s *Signer) buildHeader(signed []string, bodyHash string, now time.Time, bVal string) string {
	var b strings.Builder
	b.WriteString("v=1; a=rsa-sha256; c=relaxed/relaxed; d=")
	b.WriteString(s.Domain)
	b.WriteString("; s=")
	b.WriteString(s.Selector)
	fmt.Fprintf(&b, "; t=%d", now.Unix())
	if s.Expire > 0 {
		fmt.Fprintf(&b, "; x=%d", now.Add(s.Expire).Unix())
	}
	if s.Identity != "" {
		b.WriteString("; i=")
		b.WriteString(s.Identity)
	}
	b.WriteString("; h=")
	b.WriteString(strings.Join(signed, ":"))
	b.WriteString("; bh=")
	b.WriteString(bodyHash)
	b.WriteString("; b=")
	b.WriteString(bVal)
	return b.String()
}

// SplitMessage 拆消息为头列表与正文（CRLF 规范化后调用）。
func SplitMessage(src string) ([]header.Header, string, error) {
	sep := strings.Index(src, "\r\n\r\n")
	if sep < 0 {
		return nil, "", errors.New("dkim: 消息缺少头部与正文的分隔空行")
	}
	headBlock := src[:sep]
	body := src[sep+4:]
	return ParseHeaders(headBlock), body, nil
}

// ParseHeaders 解析头块，保留原始折叠与重复。
func ParseHeaders(headBlock string) []header.Header {
	lines := strings.Split(headBlock, "\r\n")
	out := make([]header.Header, 0, len(lines))
	var cur *header.Header
	flush := func() {
		if cur != nil {
			cur.Value = strings.TrimRight(cur.Value, "\r\n")
			out = append(out, *cur)
			cur = nil
		}
	}
	for _, ln := range lines {
		if ln == "" {
			continue
		}
		if ln[0] == ' ' || ln[0] == '\t' {
			if cur != nil {
				cur.Value += "\r\n" + ln
			}
			continue
		}
		i := strings.IndexByte(ln, ':')
		if i <= 0 {
			continue
		}
		flush()
		cur = &header.Header{Name: ln[:i], Value: ln[i+1:]}
	}
	flush()
	return out
}

// Build 组装消息（头 + 空行 + 正文），头值做折行处理。
func Build(hs []header.Header, body string) string {
	var b strings.Builder
	for _, h := range hs {
		b.WriteString(h.Name)
		b.WriteString(":")
		b.WriteString(foldValue(strings.TrimSpace(strings.ReplaceAll(h.Value, "\r\n", " "))))
		b.WriteString("\r\n")
	}
	b.WriteString("\r\n")
	b.WriteString(body)
	return b.String()
}

// NormalizeCRLF 把 LF 统一为 CRLF，并消除裸 CR。
func NormalizeCRLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

// ── 规范化 ──

// relaxedHeader 实现 RFC 6376 §3.4.2 relaxed 头规范化。
func relaxedHeader(name, value string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	v := relaxWhitespace(value)
	return n + ":" + v + "\r\n"
}

// relaxWhitespace 折叠空白并去首尾空白。
func relaxWhitespace(v string) string {
	v = strings.ReplaceAll(v, "\r\n", " ")
	var b strings.Builder
	prevSpace := false
	started := false
	for _, r := range v {
		switch r {
		case ' ', '\t':
			if started {
				prevSpace = true
			}
		default:
			if prevSpace {
				b.WriteByte(' ')
				prevSpace = false
			}
			b.WriteRune(r)
			started = true
		}
	}
	return b.String()
}

// hashBody 计算 relaxed 正文的 SHA-256 base64。
func hashBody(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	lines := strings.Split(body, "\n")
	// 去掉每行尾随空白。
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	// 去掉末尾空行，保留恰好一个 CRLF（空正文时为 CRLF）。
	joined := strings.Join(lines, "\r\n")
	joined = strings.TrimRight(joined, "\r\n")
	if joined != "" {
		joined += "\r\n"
	} else {
		joined = "\r\n"
	}
	sum := sha256.Sum256([]byte(joined))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// pickHeaders 按 h= 顺序取头；同名多次出现时自下而上取。
func pickHeaders(hs []header.Header, names []string) []header.Header {
	used := make([]bool, len(hs))
	out := make([]header.Header, 0, len(names))
	for _, n := range names {
		for i := len(hs) - 1; i >= 0; i-- {
			if used[i] {
				continue
			}
			if strings.EqualFold(hs[i].Name, n) {
				used[i] = true
				out = append(out, hs[i])
				break
			}
		}
	}
	return out
}

// foldValue 在分号处折行，避免超长头行。
func foldValue(v string) string {
	const width = 76
	if len(v) <= width {
		return " " + v
	}
	var b strings.Builder
	line := 0
	for i, part := range strings.SplitAfter(v, "; ") {
		if line+len(part) > width && line > 0 {
			b.WriteString("\r\n\t")
			line = 0
		}
		b.WriteString(part)
		line += len(part)
		_ = i
	}
	return " " + b.String()
}

func splitAddr(v string) (local, domain string, err error) {
	v = strings.TrimSpace(v)
	if i := strings.LastIndex(v, "<"); i >= 0 {
		if j := strings.Index(v[i:], ">"); j > 0 {
			v = v[i+1 : i+j]
		}
	}
	at := strings.LastIndex(v, "@")
	if at <= 0 || at == len(v)-1 {
		return "", "", errors.New("dkim: From 头不含可解析地址")
	}
	return v[:at], strings.TrimSpace(v[at+1:]), nil
}
