// Package probe 实现报告第 9 张表列出的四种探测模式。
package probe

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/deliver"
)

// Item 是统一的探测结果结构（报告原文的字段集合）。
type Item struct {
	Host       string   `json:"host"`
	MX         string   `json:"mx"`
	IP         string   `json:"ip"`
	Proxy      string   `json:"proxy"`
	OK         bool     `json:"ok"`
	Code       int      `json:"code"`
	Caps       []string `json:"caps,omitempty"`
	TLSVersion string   `json:"tls_version"`
	JA3        string   `json:"ja3"`
	Quantum    bool     `json:"quantum"`
	ElapsedMS  int64    `json:"elapsed_ms"`
	Error      string   `json:"error"`
}

// Options 是所有探测共享的参数。
type Options struct {
	DNS      string
	Proxy    string
	Profile  string
	Timeout  time.Duration
	StartTLS bool // 是否尝试 STARTTLS
	Quantum  bool // 是否用后量子 profile 握手
}

func (o Options) timeout() time.Duration {
	if o.Timeout <= 0 {
		return 20 * time.Second
	}
	return o.Timeout
}

// Caps 经代理连接目标 MX，返回原始 EHLO 能力集。
func Caps(ctx context.Context, target string, opt Options) Item {
	start := time.Now()
	it := Item{Host: target, Proxy: opt.Proxy}
	hostport, host, err := resolve(ctx, target, opt)
	if err != nil {
		it.Error = err.Error()
		it.ElapsedMS = time.Since(start).Milliseconds()
		return it
	}
	it.MX = host
	d := deliver.Dialer{ProxyURL: opt.Proxy, Timeout: opt.timeout()}
	conn, err := d.Dial(ctx, hostport)
	if err != nil {
		it.Error = err.Error()
		it.ElapsedMS = time.Since(start).Milliseconds()
		return it
	}
	defer conn.Close()
	if ra := conn.RemoteAddr(); ra != nil {
		it.IP = hostOnly(ra.String())
	}
	_ = conn.SetDeadline(time.Now().Add(opt.timeout()))
	s := &rawSession{conn: conn, r: bufio.NewReader(conn)}
	it.Code, _, _ = s.read()
	if _, msg, err := s.cmd("EHLO " + host); err == nil {
		it.Caps = parseCaps(msg)
		it.OK = true
		it.TLSVersion = tlsCap(msg)
	}
	it.ElapsedMS = time.Since(start).Milliseconds()
	return it
}

// JPRealDomains 是 -jpcheck 的内置日本域名清单（报告描述为“逐个日本域名”）。
func JPRealDomains() []string {
	return []string{
		"docomo.ne.jp", "ezweb.ne.jp", "softbank.ne.jp", "i.softbank.jp",
		"au.com", "nifty.com", "biglobe.ne.jp", "so-net.ne.jp", "ocn.ne.jp",
		"plala.or.jp", "yahoo.co.jp", "excite.co.jp", "infoseek.jp", "goo.ne.jp",
	}
}

// JPCheck 对内置日本域逐个测 STARTTLS 支持。
func JPCheck(ctx context.Context, opt Options) []Item {
	opt.StartTLS = true
	domains := JPRealDomains()
	out := make([]Item, len(domains))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, dom := range domains {
		wg.Add(1)
		go func(i int, dom string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = StartTLS(ctx, dom, opt)
		}(i, dom)
	}
	wg.Wait()
	return out
}

// StartTLS 连接目标的 MX:25 并测试 STARTTLS 能否升级成功。
func StartTLS(ctx context.Context, target string, opt Options) Item {
	start := time.Now()
	it := Item{Host: target, Proxy: opt.Proxy}
	hostport, host, err := resolve(ctx, target, opt)
	if err != nil {
		it.Error = err.Error()
		it.ElapsedMS = time.Since(start).Milliseconds()
		return it
	}
	it.MX = host
	d := deliver.Dialer{ProxyURL: opt.Proxy, Timeout: opt.timeout()}
	conn, err := d.Dial(ctx, hostport)
	if err != nil {
		it.Error = err.Error()
		it.ElapsedMS = time.Since(start).Milliseconds()
		return it
	}
	defer conn.Close()
	if ra := conn.RemoteAddr(); ra != nil {
		it.IP = hostOnly(ra.String())
	}
	_ = conn.SetDeadline(time.Now().Add(opt.timeout()))
	s := &rawSession{conn: conn, r: bufio.NewReader(conn)}
	if code, _, _ := s.read(); code != 220 {
		it.Error = "问候异常"
		it.ElapsedMS = time.Since(start).Milliseconds()
		return it
	}
	code, msg, err := s.cmd("EHLO " + host)
	if err != nil {
		it.Error = err.Error()
		it.ElapsedMS = time.Since(start).Milliseconds()
		return it
	}
	it.Caps = parseCaps(msg)
	if code != 250 {
		it.Error = fmt.Sprintf("EHLO 被拒绝：%d", code)
		it.ElapsedMS = time.Since(start).Milliseconds()
		return it
	}
	if !hasCap(msg, "STARTTLS") {
		it.Error = "不支持 STARTTLS"
		it.ElapsedMS = time.Since(start).Milliseconds()
		return it
	}
	if code, msg, err = s.cmd("STARTTLS"); err != nil || code != 220 {
		it.Error = fmt.Sprintf("STARTTLS 被拒绝：%d %s", code, msg)
		it.ElapsedMS = time.Since(start).Milliseconds()
		return it
	}
	sess, err := deliver.HandshakeConn(ctx, conn, deliver.TLSConfig{
		ServerName:   host,
		Profile:      opt.Profile,
		Insecure:     true,
		Timeout:      opt.timeout(),
		SessionCache: true, CacheScope: host,
	})
	if err != nil {
		it.Error = err.Error()
		it.ElapsedMS = time.Since(start).Milliseconds()
		return it
	}
	it.OK = true
	it.TLSVersion = sess.Version
	it.JA3 = sess.JA3
	it.Code = 220
	it.ElapsedMS = time.Since(start).Milliseconds()
	return it
}

// QuantumTest 用后量子 profile 握手，判断对端是否接受 X25519MLKEM768 类密钥交换。
func QuantumTest(ctx context.Context, target string, opt Options) Item {
	o := opt
	o.Profile = "Chrome_PQ"
	it := StartTLS(ctx, target, o)
	it.Quantum = it.OK
	if !it.OK && it.Error == "" {
		it.Error = "后量子握手失败"
	}
	return it
}

// RunBatch 对主机清单并发执行 fn，保持输入顺序。
func RunBatch(ctx context.Context, hosts []string, concurrency int, fn func(context.Context, string) Item) []Item {
	if concurrency <= 0 {
		concurrency = 32
	}
	out := make([]Item, len(hosts))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, h := range hosts {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		wg.Add(1)
		go func(i int, h string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = fn(ctx, h)
		}(i, h)
	}
	wg.Wait()
	// 过滤空行占位
	res := make([]Item, 0, len(out))
	for _, it := range out {
		if it.Host == "" && it.Error == "" {
			continue
		}
		res = append(res, it)
	}
	return res
}

// ── 内部工具 ──

func resolve(ctx context.Context, target string, opt Options) (hostport, host string, err error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", "", fmt.Errorf("目标为空")
	}
	// 已是 host:port
	if h, p, e := net.SplitHostPort(target); e == nil {
		return net.JoinHostPort(h, p), h, nil
	}
	if isIP(target) {
		return net.JoinHostPort(target, "25"), target, nil
	}
	// 域 → MX
	res := deliver.NewResolver(opt.DNS)
	mxs, err := res.LookupMX(ctx, target)
	if err != nil {
		return "", "", err
	}
	host = strings.TrimSuffix(mxs[0].Host, ".")
	return net.JoinHostPort(host, "25"), host, nil
}

func isIP(s string) bool {
	return net.ParseIP(s) != nil
}

func hostOnly(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

type rawSession struct {
	conn net.Conn
	r    *bufio.Reader
}

func (s *rawSession) read() (int, string, error) {
	var lines []string
	for {
		line, err := s.r.ReadString('\n')
		if err != nil {
			return 0, strings.Join(lines, "\n"), err
		}
		line = strings.TrimRight(line, "\r\n")
		lines = append(lines, line)
		if len(line) < 4 || line[3] != '-' {
			break
		}
	}
	last := lines[len(lines)-1]
	if len(last) < 3 {
		return 0, last, io.ErrUnexpectedEOF
	}
	code, _ := strconv.Atoi(last[:3])
	text := ""
	if len(last) > 4 {
		text = last[4:]
	}
	if len(lines) > 1 {
		var b strings.Builder
		for _, l := range lines {
			if len(l) > 4 {
				b.WriteString(l[4:])
			}
			b.WriteString("\n")
		}
		text = strings.TrimRight(b.String(), "\n")
	}
	return code, text, nil
}

func (s *rawSession) cmd(line string) (int, string, error) {
	if _, err := io.WriteString(s.conn, line+"\r\n"); err != nil {
		return 0, "", err
	}
	return s.read()
}

func parseCaps(msg string) []string {
	var out []string
	for _, line := range strings.Split(msg, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}

func hasCap(msg, name string) bool {
	up := strings.ToUpper(msg)
	return strings.Contains(up, strings.ToUpper(name))
}

func tlsCap(msg string) string {
	return ""
}
