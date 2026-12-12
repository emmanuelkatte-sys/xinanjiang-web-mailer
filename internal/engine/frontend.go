package engine

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/deliver"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/dkim"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/header"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/helo"
)

// Frontend 是本地 SMTP 前端：接受 worker 连接，把信件直投到收件域的 MX。
//
// 语义与报告中的 japroxy sidecar 等价：监听回环、打印 LISTEN 端口、
// 由 worker 用普通 SMTP 客户端投喂，最终把对端的收码原样返回。
type Frontend struct {
	cfg    TaskConfig
	helo   *helo.Generator
	signer map[string]*dkim.Signer // selector|domain -> signer
	mu     sync.Mutex
	seq    atomic.Int64
	certs  *deliver.CertSource
	pool   *deliver.FastPool // 直投连接池（特快模式）

	// HELO 周期（对齐原版 任务管理器.取线程HELO）：
	// 每「特快轮换间隔」封才换一次 HELO，与连接配额同周期，
	// 连接池 key=(MX主机, HELO) 才能在周期内稳定复用。
	heloMu    sync.Mutex
	heloVal   string
	heloCount int64

	// 握手域周期（对齐原版 任务管理器.取线程握手域）：
	// 与 HELO 同周期，作为直投的 TLS SNI。
	hsMu    sync.Mutex
	hsVal   string
	hsCount int64
}

// nextHandshakeDomain 返回本封使用的握手域（TLS SNI）。
//
// 原版：特快HELO模式 为默认值时用 HELO生成.随机JP握手()，
// 并且每「特快轮换间隔」封换一次。
func (f *Frontend) nextHandshakeDomain() string {
	period := f.cfg.PoolQuota
	if period <= 0 {
		period = 1
	}
	f.hsMu.Lock()
	defer f.hsMu.Unlock()
	if f.hsVal == "" || f.hsCount%int64(period) == 0 {
		f.hsVal = helo.HandshakeDomain()
	}
	f.hsCount++
	return f.hsVal
}

// nextHELO 返回本封使用的 HELO。
//
// 对齐原版：计数从 0 开始，count % 轮换 == 0 时重新生成，
// 因此第 1..N 封用同一 HELO，第 N+1 封起换新的（N = 特快轮换间隔）。
func (f *Frontend) nextHELO() string {
	period := f.cfg.PoolQuota
	if period <= 0 {
		period = 1
	}
	f.heloMu.Lock()
	defer f.heloMu.Unlock()
	if f.heloVal == "" || f.heloCount%int64(period) == 0 {
		if v, err := f.helo.Next(); err == nil && v != "" {
			f.heloVal = v
		}
	}
	f.heloCount++
	if f.heloVal == "" {
		return "localhost"
	}
	return f.heloVal
}

// handshakeDomainFor 按原版分支决定 TLS SNI。
func (f *Frontend) handshakeDomainFor(heloName, rcptDomain string) string {
	switch f.cfg.HELO.Mode {
	case config.HELORandomReal:
		// 默认模式：随机日本握手域（每特快轮换间隔换一次）
		return f.nextHandshakeDomain()
	case config.HELOSpecified:
		if v := strings.TrimSpace(f.cfg.HELO.Value); v != "" {
			return v
		}
	}
	if heloName == "" || strings.EqualFold(heloName, "localhost") {
		return rcptDomain
	}
	return heloName
}

// HELOStats 返回当前 HELO 与已用封数，便于观测周期是否按预期轮换。
func (f *Frontend) HELOStats() (string, int64) {
	f.heloMu.Lock()
	defer f.heloMu.Unlock()
	return f.heloVal, f.heloCount
}

// NewFrontend 构造前端。
func NewFrontend(cfg TaskConfig) *Frontend {
	cfg.normalize()
	f := &Frontend{
		cfg:  cfg,
		helo: helo.New(cfg.HELO.Mode, cfg.HELO.Value, cfg.HELO.Suffix, cfg.HELO.Domains),
	}
	// 直投连接池：按 (MX 主机, HELO) 复用连接，配额到顶换新
	f.pool = deliver.NewFastPool(deliver.FastPoolOptions{
		PerHost: cfg.PoolPerHost,
		Quota:   cfg.PoolQuota,
		Timeout: time.Duration(cfg.TimeoutS) * time.Second,
		Profile: cfg.Profile,
		TLSMode: cfg.TLS,
		Rotator: f.pickProxy,
	})
	return f
}

// Close 关闭前端持有的直投连接池（任务结束时调用）。
func (f *Frontend) Close() {
	if f.pool != nil {
		f.pool.Close()
	}
}

// PoolStats 返回连接池规模，便于日志观察复用效果。
func (f *Frontend) PoolStats() (hosts, conns int) {
	if f.pool == nil {
		return 0, 0
	}
	return f.pool.Stats()
}

// Listen 启动监听并阻塞服务。onReady 在拿到端口后调用一次。
//
// 返回错误时表示监听失败。
func (f *Frontend) Listen(ctx context.Context, addr string, onReady func(port int)) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("本地监听失败：%w", err)
	}
	defer ln.Close()

	port := ln.Addr().(*net.TCPAddr).Port
	if onReady != nil {
		onReady(port)
	}
	// 标准输出即协议的握手面：worker 依赖这一行。
	fmt.Printf("LISTEN %d\n", port)

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	var wg sync.WaitGroup
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			break
		}
		wg.Add(1)
		go func(c net.Conn) {
			defer wg.Done()
			defer c.Close()
			f.serve(c)
		}(conn)
	}
	wg.Wait()
	return nil
}

// serve 处理一个前端会话。
func (f *Frontend) serve(c net.Conn) {
	timeout := time.Duration(f.cfg.TimeoutS) * time.Second
	s := &serverSession{
		fe:      f,
		conn:    c,
		r:       bufio.NewReaderSize(c, 8192),
		w:       bufio.NewWriterSize(c, 8192),
		timeout: timeout,
	}
	s.greet()
	for {
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Minute))
		line, err := s.r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb, arg := splitVerb(line)
		switch verb {
		case "HELO":
			s.reply(250, "localhost")
		case "EHLO":
			s.ehlo()
		case "STARTTLS":
			if !s.ehloActive {
				s.reply(503, "需要先 EHLO")
				continue
			}
			s.startTLS()
		case "AUTH":
			// 前端只服务本机 worker，不校验身份。
			s.reply(235, "2.7.0 Authentication successful")
		case "MAIL":
			s.mailFrom(arg)
		case "RCPT":
			s.rcptTo(arg)
		case "DATA":
			s.data()
		case "RSET":
			s.from, s.rcpts, s.msg = "", nil, nil
			s.reply(250, "2.0.0 OK")
		case "NOOP":
			s.reply(250, "2.0.0 OK")
		case "QUIT":
			s.reply(221, "2.0.0 Bye")
			return
		default:
			s.reply(502, "5.5.2 未实现的命令")
		}
	}
}

type serverSession struct {
	fe      *Frontend
	conn    net.Conn
	r       *bufio.Reader
	w       *bufio.Writer
	timeout time.Duration

	from       string
	rcpts      []string
	msg        []byte
	ehloActive bool
	tlsActive  bool
}

func (s *serverSession) greet() {
	s.reply(220, "localhost ESMTP xinanjiang-engine")
}

func (s *serverSession) reply(code int, text string) {
	_ = s.conn.SetWriteDeadline(time.Now().Add(s.timeout))
	fmt.Fprintf(s.w, "%d %s\r\n", code, text)
	_ = s.w.Flush()
}

func (s *serverSession) ehlo() {
	s.ehloActive = true
	_ = s.conn.SetWriteDeadline(time.Now().Add(s.timeout))
	fmt.Fprint(s.w, "250-localhost\r\n")
	fmt.Fprint(s.w, "250-SIZE "+strconv.Itoa(s.fe.cfg.MaxMessageBytes)+"\r\n")
	fmt.Fprint(s.w, "250-8BITMIME\r\n")
	if !s.tlsActive {
		fmt.Fprint(s.w, "250-STARTTLS\r\n")
	}
	fmt.Fprint(s.w, "250 PIPELINING\r\n")
	_ = s.w.Flush()
}

// startTLS 用运行时自签证书终止本地 TLS 段（worker 侧跳过校验）。
func (s *serverSession) startTLS() {
	if s.tlsActive {
		s.reply(503, "5.5.1 已在 TLS 中")
		return
	}
	cert, err := s.fe.certs.Get()
	if err != nil {
		s.reply(454, "4.7.0 TLS 不可用: "+err.Error())
		return
	}
	s.reply(220, "2.0.0 开始 TLS")
	tc := tls.Server(s.conn, &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})
	if err := tc.Handshake(); err != nil {
		return
	}
	s.conn = tc
	s.r = bufio.NewReaderSize(tc, 8192)
	s.w = bufio.NewWriterSize(tc, 8192)
	s.tlsActive = true
	s.ehloActive = false
}

func (s *serverSession) mailFrom(arg string) {
	addr := extractAddr(arg, "FROM:")
	if addr == "" {
		s.reply(501, "5.5.4 MAIL FROM 语法错误")
		return
	}
	s.from = addr
	s.rcpts = nil
	s.reply(250, "2.1.0 OK")
}

func (s *serverSession) rcptTo(arg string) {
	if s.from == "" {
		s.reply(503, "5.5.1 需要先 MAIL FROM")
		return
	}
	addr := extractAddr(arg, "TO:")
	if addr == "" {
		s.reply(501, "5.5.4 RCPT TO 语法错误")
		return
	}
	s.rcpts = append(s.rcpts, addr)
	s.reply(250, "2.1.5 OK")
}

func (s *serverSession) data() {
	if s.from == "" || len(s.rcpts) == 0 {
		s.reply(503, "5.5.1 缺少信封")
		return
	}
	s.reply(354, "End data with <CR><LF>.<CR><LF>")
	_ = s.conn.SetReadDeadline(time.Now().Add(10 * time.Minute))

	var buf strings.Builder
	limit := s.fe.cfg.MaxMessageBytes
	for {
		line, err := s.r.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return
		}
		if line == ".\r\n" || line == ".\n" {
			break
		}
		// 去点填充
		if strings.HasPrefix(line, "..") {
			line = line[1:]
		}
		if buf.Len()+len(line) > limit {
			s.reply(552, "5.3.4 信件超过大小上限")
			return
		}
		buf.WriteString(line)
	}
	s.msg = []byte(buf.String())

	code, text := s.fe.deliverMessage(s.from, s.rcpts, s.msg)
	s.reply(code, text)
	s.from, s.rcpts, s.msg = "", nil, nil
}

// deliverMessage 是真正的直投：头手术 → DKIM → MX → 会话。
func (f *Frontend) deliverMessage(from string, rcpts []string, msg []byte) (int, string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(f.cfg.TimeoutS)*time.Second*2)
	defer cancel()

	domain := domainOf(rcpts[0])
	if domain == "" {
		return 550, "5.1.3 收件人域无法解析"
	}

	// 头掩码 + 附加头
	processed, err := f.rewriteHeaders(msg)
	if err != nil {
		return 554, "5.6.0 组包失败: " + err.Error()
	}

	// DKIM：有密钥走真实 RSA 签名；未配密钥但开关打开时，
	// 按原版 DKIM签名.签名 插入占位头（b=/bh= 为随机值，不参与私钥运算）。
	if key, ok := f.cfg.PickDKIM(domain); ok {
		signer, err := f.signerFor(key)
		if err == nil {
			if signed, serr := signer.Sign(processed); serr == nil {
				processed = signed
			}
		}
	} else if f.cfg.DKIM.Enabled {
		fromDomain := domainOf(from)
		if forged, ferr := dkim.ForgedSignature(processed, fromDomain, domain,
			f.cfg.DKIM.Wildcard, dkim.DefaultSignedHeaders); ferr == nil {
			processed = forged
		}
	}

	// HELO 按「特快轮换间隔」周期轮换（原版 取线程HELO），
	// 保证直投连接池的 (MX主机, HELO) 键在周期内稳定。
	heloName := f.nextHELO()

	proxy := f.pickProxy()

	d := &deliver.Delivery{
		From:     from,
		To:       rcpts,
		Message:  processed,
		Direct:   true,
		MXDomain: domain,
		DNS:      f.cfg.DNS,
		HELO:     heloName,
		TLSMode:  f.cfg.TLS,
		Profile:  f.cfg.Profile,
		Proxy:    proxy,
		Timeout:  time.Duration(f.cfg.TimeoutS) * time.Second,
		Insecure: true,
	}
	if f.cfg.TestRelayAddr != "" {
		// 测试注入点：绕过 MX 解析，直接投到本地 mock 中继。
		d.RelayHostPort = f.cfg.TestRelayAddr
		d.Direct = false
	} else if d.Direct && f.pool != nil {
		// 特快：走连接池复用（对齐原版 特快连接池）
		d.Pool = f.pool
	}
	res := d.Send(ctx)
	if res.OK {
		return 250, fmt.Sprintf("2.0.0 OK MX=%s IP=%s TLS=%s JA3=%s", orDash(res.MXHost), orDash(res.SMTPIP), orDash(res.TLSVersion), orDash(res.JA3))
	}
	code := res.Code
	if code == 0 {
		code = 451
	}
	return code, fmt.Sprintf("%s %s [%s] mx=%s", itoa(code), orDash(res.Error), res.Stage, orDash(res.MXHost))
}

// rewriteHeaders 应用头禁用位图并注入附加头。
func (f *Frontend) rewriteHeaders(msg []byte) ([]byte, error) {
	norm := dkim.NormalizeCRLF(string(msg))
	hs, body, err := dkim.SplitMessage(norm)
	if err != nil {
		// 没有正文分隔空行：当作正文为空处理
		hs = dkim.ParseHeaders(norm)
		body = ""
		if len(hs) == 0 {
			return nil, errors.New("消息头为空")
		}
	}
	hs = header.ApplyMask(hs, f.cfg.Header.DisableMask)
	for _, extra := range f.cfg.Header.Extra {
		if strings.TrimSpace(extra.Name) == "" {
			continue
		}
		if header.Has(hs, extra.Name) {
			hs = header.Delete(hs, extra.Name)
		}
		hs = append(hs, header.H(extra.Name, extra.Value))
	}
	return []byte(dkim.Build(hs, body)), nil
}

func (f *Frontend) signerFor(key DKIMKey) (*dkim.Signer, error) {
	id := key.Selector + "|" + key.Domain
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.signer == nil {
		f.signer = map[string]*dkim.Signer{}
	}
	if s, ok := f.signer[id]; ok {
		return s, nil
	}
	s, err := dkim.NewSigner(key.Domain, key.Selector, key.PrivateKey)
	if err != nil {
		return nil, err
	}
	if len(f.cfg.DKIM.Headers) > 0 {
		s.Headers = f.cfg.DKIM.Headers
	}
	// 对齐原版：每次签名从候选头里随机挑子集。
	s.RandomSubset = true
	f.signer[id] = s
	return s, nil
}

// pickProxy 按“特快轮换间隔”在池内轮换。
func (f *Frontend) pickProxy() string {
	if !f.cfg.Proxy.Enabled || len(f.cfg.Proxy.URLs) == 0 {
		return ""
	}
	n := f.seq.Add(1) - 1
	every := f.cfg.Proxy.RotateEvery
	if every <= 0 {
		every = 1
	}
	idx := int(n / int64(every))
	return f.cfg.Proxy.URLs[idx%len(f.cfg.Proxy.URLs)]
}

func splitVerb(line string) (string, string) {
	i := strings.IndexByte(line, ' ')
	if i < 0 {
		return strings.ToUpper(strings.TrimSpace(line)), ""
	}
	return strings.ToUpper(strings.TrimSpace(line[:i])), strings.TrimSpace(line[i+1:])
}

// extractAddr 从 "FROM:<a@b>" / "TO:<a@b> SIZE=123" 里取地址。
func extractAddr(arg, prefix string) string {
	up := strings.ToUpper(arg)
	i := strings.Index(up, prefix)
	if i < 0 {
		return ""
	}
	rest := arg[i+len(prefix):]
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "<") {
		if j := strings.IndexByte(rest, '>'); j > 0 {
			return strings.TrimSpace(rest[1:j])
		}
	}
	f := strings.Fields(rest)
	if len(f) == 0 {
		return ""
	}
	return strings.Trim(f[0], "<>")
}

func domainOf(addr string) string {
	addr = strings.TrimSpace(addr)
	if i := strings.LastIndex(addr, "@"); i >= 0 && i < len(addr)-1 {
		return strings.ToLower(strings.Trim(addr[i+1:], "> "))
	}
	return ""
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func itoa(i int) string { return strconv.Itoa(i) }

// FrontendMode 让 mode 常量在本包可见。
func FrontendMode() string { return config.ModeExpress }
