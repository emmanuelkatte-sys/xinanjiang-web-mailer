// Package helo 实现报告中的 HELO 四模式域名生成器。
//
// 模式取值（界面原文）：指定域名 / 随机真域名 / 随机文字域名 / 文件域名。
// 可叠加“特快HELO后缀”统一追加后缀。
package helo

import (
	"crypto/rand"
	"errors"
	"math/big"
	"strings"
	"sync"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
)

var textTLD = []string{"com", "net", "jp", "co.jp", "ne.jp", "or.jp", "io", "info", "biz"}

// Generator 生成 HELO 域名。
type Generator struct {
	mode   string
	fixed  string
	suffix string
	pool   []string // 文件域名模式或真域名扩充池

	mu   sync.Mutex
	next int // 文件域名轮询位置
}

// New 构造生成器。mode 非法时按“随机真域名”处理，保证投递不因配置抖动中断。
func New(mode, fixed, suffix string, pool []string) *Generator {
	mode = strings.TrimSpace(mode)
	switch mode {
	case config.HELOSpecified, config.HELORandomReal, config.HELORandomText, config.HELOFromFile:
	default:
		mode = config.HELORandomReal
	}
	clean := make([]string, 0, len(pool))
	for _, d := range pool {
		if d = strings.TrimSpace(strings.ToLower(d)); d != "" {
			clean = append(clean, d)
		}
	}
	return &Generator{mode: mode, fixed: strings.TrimSpace(fixed), suffix: strings.TrimSpace(suffix), pool: clean}
}

// Mode 返回当前模式。
func (g *Generator) Mode() string { return g.mode }

// Next 返回下一个 HELO 域名。
func (g *Generator) Next() (string, error) {
	var base string
	switch g.mode {
	case config.HELOSpecified:
		base = g.fixed
		if base == "" {
			return "", errors.New("HELO 指定域名为空")
		}
	case config.HELORandomText:
		base = randomLabel(8) + "." + textTLD[randInt(len(textTLD))]
	case config.HELOFromFile:
		if len(g.pool) == 0 {
			return "", errors.New("HELO 域名文件为空")
		}
		g.mu.Lock()
		base = g.pool[g.next%len(g.pool)]
		g.next++
		g.mu.Unlock()
	default: // 随机真域名
		all := make([]string, 0, len(evidenceDomains)+len(g.pool))
		all = append(all, g.pool...)
		all = append(all, evidenceDomains...)
		base = all[randInt(len(all))]
	}
	base = strings.Trim(base, " .")
	if g.suffix != "" && !strings.HasSuffix(strings.ToLower(base), "."+strings.ToLower(g.suffix)) {
		base = base + "." + strings.Trim(g.suffix, " .")
	}
	return base, nil
}

// Count 返回文件域名池大小。
func (g *Generator) Count() int { return len(g.pool) }

const labelChars = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomLabel(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = labelChars[randInt(len(labelChars))]
	}
	// 域名标签不能以数字开头（宽松处理：置为首字母）
	if b[0] >= '0' && b[0] <= '9' {
		b[0] = 'a'
	}
	return string(b)
}

func randInt(n int) int {
	if n <= 0 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}

// RealDomains 返回内置真域名种子副本，供界面展示与导入。
func RealDomains() []string {
	out := make([]string, len(evidenceDomains))
	copy(out, evidenceDomains)
	return out
}

// KnownMXHosts 返回样本内嵌的 MX 主机清单。
func KnownMXHosts() []string {
	out := make([]string, len(evidenceMXHosts))
	copy(out, evidenceMXHosts)
	return out
}

// DomainPoolSize 返回真域名池大小（界面展示用）。
func DomainPoolSize() int { return len(evidenceDomains) }

// ── 握手域（TLS SNI）──
//
// 原版 HELO生成.随机JP握手 = 造域名主体(随机) + "." + _顶级域[随机]，
// 结果作为直投的 TLS SNI（握手域），与 SMTP 的 EHLO 是两个独立值。
// 每「特快轮换间隔」轮换一次（任务管理器.取线程握手域）。

// jpBrandPool 对应原版 _品牌主体（60 个日本品牌）。
var jpBrandPool = []string{
	"rakuten", "yahoo", "amazon", "sony", "toyota", "nintendo", "softbank", "kddi",
	"docomo", "ntt", "nikkei", "asahi", "yomiuri", "livedoor", "ameblo", "cookpad",
	"kakaku", "tabelog", "gnavi", "mixi", "dmm", "pixiv", "mercari", "zozo",
	"honda", "nissan", "mazda", "subaru", "suzuki", "yamaha", "panasonic", "sharp",
	"canon", "nikon", "fujitsu", "hitachi", "toshiba", "casio", "seiko", "citizen",
	"aeon", "muji", "uniqlo", "rohto", "kao", "shiseido", "suntory", "kirin",
	"meiji", "glico", "calbee", "nissin", "lawson", "seven", "familymart", "jr-east",
	"ana", "jal", "rakuraku", "biccamera",
}

// jpTLD 对应原版 _顶级域。
var jpTLD = []string{"jp", "co.jp", "ne.jp", "or.jp"}

// HandshakeDomain 生成一个日本风格的握手域，用于 TLS SNI（对齐 随机JP握手）。
func HandshakeDomain() string {
	sub := ""
	if n := randInt(len(jpBrandPool)); n >= 0 && n < len(jpBrandPool) {
		sub = jpBrandPool[n]
	}
	tld := jpTLD[0]
	if n := randInt(len(jpTLD)); n >= 0 && n < len(jpTLD) {
		tld = jpTLD[n]
	}
	if sub == "" {
		return "example." + tld
	}
	return sub + "." + tld
}

// BrandPoolSize 返回品牌主体池大小（界面展示用）。
func BrandPoolSize() int { return len(jpBrandPool) }
