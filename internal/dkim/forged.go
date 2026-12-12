package dkim

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

// ForgedSignature 按原版 Services.DKIM签名.签名 的逻辑插入一条「占位」DKIM-Signature。
//
// 原版 IL 还原：
//
//	selector = "s" + hex(8)                     每封随机
//	bh       = base64(43 字节随机) + "="         不是正文哈希
//	b        = wrap(base64(343 字节随机) + "=")  不是 RSA 签名
//	d        = wildcard && 收件域非空 ? 收件域 : 发件域
//	a=rsa-sha256, c=relaxed/relaxed, h=随机头子集
//
// 整条头不参与任何私钥运算，因此收件方校验必然失败；
// 它的作用与样本一致——让报文「带有」DKIM 头。
//
// 参数：
//
//	raw        原始报文（返回时把头插在头部末尾）
//	fromDomain 发件域（d= 的默认值）
//	rcptDomain 收件域（wildcard 且非空时替换 d=）
//	wildcard   是否使用收件域
//	headers    候选签名头（按原版随机子集挑选，From 必留）
func ForgedSignature(raw []byte, fromDomain, rcptDomain string, wildcard bool, headers []string) ([]byte, error) {
	domain := normalizeDomain(fromDomain)
	if wildcard {
		if d := normalizeDomain(rcptDomain); d != "" {
			domain = d
		}
	}
	if domain == "" {
		return nil, fmt.Errorf("DKIM 域为空")
	}

	selector := "s" + hexN(8)
	bh := randBase64(43) + "="
	b := wrap(randBase64(343)+"=", 76)
	h := randomHeaderSubset(headers)

	var sb strings.Builder
	sb.WriteString("DKIM-Signature: v=1; a=rsa-sha256; c=relaxed/relaxed;\r\n")
	fmt.Fprintf(&sb, "\td=%s; s=%s;\r\n", domain, selector)
	fmt.Fprintf(&sb, "\tt=%d; h=%s;\r\n", time.Now().Unix(), h)
	fmt.Fprintf(&sb, "\tbh=%s;\r\n", bh)
	fmt.Fprintf(&sb, "\tb=%s\r\n", b)

	return insertHeaderBeforeBody(raw, sb.String())
}

// randomHeaderSubset 从候选头里随机挑约 80%，From 必留（对齐 DKIM签名.随机头子集）。
func randomHeaderSubset(headers []string) string {
	cand := make([]string, 0, len(headers))
	seen := map[string]bool{"from": true}
	cand = append(cand, "from")
	for _, h := range headers {
		n := strings.ToLower(strings.TrimSpace(h))
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		cand = append(cand, n)
	}
	if len(cand) > 3 {
		// 洗牌后保留 80%
		for i := len(cand) - 1; i > 0; i-- {
			j := randInt(i + 1)
			cand[i], cand[j] = cand[j], cand[i]
		}
		// From 必须排在最前
		for i, h := range cand {
			if h == "from" && i > 0 {
				cand[0], cand[i] = cand[i], cand[0]
				break
			}
		}
		keep := len(cand) * 4 / 5
		if keep < 3 {
			keep = 3
		}
		cand = cand[:keep]
		// 再次确保 From 在首位
		for i, h := range cand {
			if h == "from" && i > 0 {
				cand[0], cand[i] = cand[i], cand[0]
				break
			}
		}
	}
	return strings.Join(cand, ":")
}

func normalizeDomain(d string) string {
	return strings.TrimSuffix(strings.TrimSpace(strings.ToLower(d)), ".")
}

func hexN(n int) string {
	const hexChars = "0123456789abcdef"
	b := make([]byte, n)
	for i := range b {
		b[i] = hexChars[randInt(len(hexChars))]
	}
	return string(b)
}

func randBase64(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// wrap 按宽度折行（原版 折行(string, i4)）。
func wrap(s string, width int) string {
	if width <= 0 {
		return s
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && i%width == 0 {
			b.WriteString("\r\n\t")
		}
		b.WriteRune(r)
	}
	return b.String()
}

func randInt(n int) int {
	if n <= 0 {
		return 0
	}
	b := make([]byte, 1)
	_, _ = rand.Read(b)
	return int(b[0]) % n
}

// insertHeaderBeforeBody 把一条头插到报文头部末尾（空行之前）。
func insertHeaderBeforeBody(raw []byte, header string) ([]byte, error) {
	s := string(raw)
	idx := strings.Index(s, "\r\n\r\n")
	if idx < 0 {
		idx = strings.Index(s, "\n\n")
		if idx < 0 {
			return nil, fmt.Errorf("报文缺少头/体分隔")
		}
		return []byte(s[:idx] + "\r\n" + header + s[idx:]), nil
	}
	return []byte(s[:idx] + "\r\n" + header + s[idx:]), nil
}
