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

// realDomains 是“随机真域名”模式的种子池。
//
// 取自报告第 6 章描述的日本运营商与主流邮箱域的 MX 域族（公开 DNS 信息），
// 用于 HELO 时呈现一个语法与解析都成立的域名。池可通过 helo_domains 表扩充。
var realDomains = []string{
	"docomo.ne.jp", "ezweb.ne.jp", "softbank.ne.jp", "i.softbank.jp",
	"au.com", "kddi.com", "nifty.com", "biglobe.ne.jp", "so-net.ne.jp",
	"ocn.ne.jp", "plala.or.jp", "yahoo.co.jp", "msn.com", "live.jp",
	"excite.co.jp", "infoseek.jp", "goo.ne.jp", "mail.goo.ne.jp",
	"rakuten.jp", "hotmail.co.jp", "outlook.jp", "icloud.com",
}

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
		all := make([]string, 0, len(realDomains)+len(g.pool))
		all = append(all, g.pool...)
		all = append(all, realDomains...)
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
	out := make([]string, len(realDomains))
	copy(out, realDomains)
	return out
}
