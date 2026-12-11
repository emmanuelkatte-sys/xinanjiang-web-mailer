package deliver

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"
)

// FastPool 对齐原版 Core.特快连接池：直投连接按 (MX 主机, HELO) 两层池化复用。
//
// 原版结构（字段与 IL 均已确认）：
//
//	_池     ConcurrentDictionary<"host|helo", 主机池>
//	_剩余   ConcurrentDictionary<SmtpClient, int>   每条连接剩余可发封数
//	_每主机上限  Math.Clamp(参数>0?参数:10, 1, 500)
//	_超时   默认 30000ms
//	_轮换   代理轮换器（新建连接时取下一个代理，失败弃当前会话）
//
//	主机池: _槽 SemaphoreSlim（每主机并发）+ _空闲 ConcurrentBag<SmtpClient>
//
// 「特快轮换间隔」的真实含义就是每连接配额：一条直投连接发满该封数后换新连接。
type FastPool struct {
	mu      sync.Mutex
	pools   map[string]*hostPool
	remain  map[*Channel]int
	perHost int
	quota   int
	timeout time.Duration

	// 直投参数
	profile   string
	tlsMode   string
	rotator   ProxyRotator
	onFail    func(proxy string)
	useSuffix []string
}

// ProxyRotator 返回一条代理串；空串表示直连。
type ProxyRotator func() string

// FastPoolOptions 构造池的参数。
type FastPoolOptions struct {
	PerHost int           // 每主机并发上限（<=0 用 10，夹在 [1,500]）
	Quota   int           // 每连接可发封数（= 特快轮换间隔，<=0 用 1）
	Timeout time.Duration // 单连接超时（<=0 用 30s）
	Profile string        // uTLS 指纹
	TLSMode string        // SSL / StartTLS / 自动 / 无
	Rotator ProxyRotator  // 代理轮换（可为空）
	OnFail  func(string)  // 代理失败回调（对应原版 弃当前会话）
}

// NewFastPool 创建直投连接池。
func NewFastPool(opt FastPoolOptions) *FastPool {
	perHost := opt.PerHost
	if perHost <= 0 {
		perHost = 10
	}
	if perHost > 500 {
		perHost = 500
	}
	quota := opt.Quota
	if quota <= 0 {
		quota = 1
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &FastPool{
		pools:   map[string]*hostPool{},
		remain:  map[*Channel]int{},
		perHost: perHost,
		quota:   quota,
		timeout: timeout,
		profile: opt.Profile,
		tlsMode: opt.TLSMode,
		rotator: opt.Rotator,
		onFail:  opt.OnFail,
	}
}

// hostPool 对应原版嵌套类型 主机池。
type hostPool struct {
	sem  chan struct{}
	mu   sync.Mutex
	idle []*Channel
}

// PoolKey 拼出原版同样的键：host|helo（小写）。
func PoolKey(mxHost, helo string) string {
	return strings.ToLower(strings.TrimSpace(mxHost) + "|" + strings.TrimSpace(helo))
}

// Borrow 借出一条到 mxHost 的直投连接（复用空闲连接，必要时新建）。
//
// 与原版一致：每主机并发受 _每主机上限 约束，超出会阻塞等待。
func (p *FastPool) Borrow(ctx context.Context, mxHost, helo, sni string) (*Channel, error) {
	key := PoolKey(mxHost, helo)
	hp := p.hostPool(key)

	// 每主机并发闸门
	select {
	case hp.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	release := func() { <-hp.sem }

	// 先取空闲连接
	for {
		hp.mu.Lock()
		n := len(hp.idle)
		var ch *Channel
		if n > 0 {
			ch = hp.idle[n-1]
			hp.idle = hp.idle[:n-1]
		}
		hp.mu.Unlock()
		if ch == nil {
			break
		}
		if ch.Healthy() {
			return ch, nil
		}
		ch.Close()
	}

	// 新建
	proxy := ""
	if p.rotator != nil {
		proxy = p.rotator()
	}
	ch, err := OpenDirectChannel(ctx, DirectOptions{
		Host:    normalizeHostPort(mxHost),
		HELO:    helo,
		TLSMode: p.tlsMode,
		Profile: p.profile,
		Proxy:   proxy,
		Timeout: p.timeout,
		Quota:   p.quota,
		SNI:     sni,
	})
	if err != nil {
		if p.onFail != nil {
			p.onFail(proxy)
		}
		release()
		return nil, err
	}
	p.mu.Lock()
	p.remain[ch] = p.quota
	p.mu.Unlock()
	return ch, nil
}

// Return 归还连接：可复用则回空闲，否则关闭。
//
// 与 IL 一致：!ok 或连接已断，或配额耗尽 → 丢弃；丢弃时清理 _剩余。
func (p *FastPool) Return(mxHost, helo string, ch *Channel, ok bool) {
	if ch == nil {
		return
	}
	key := PoolKey(mxHost, helo)
	hp := p.hostPool(key)
	defer func() { <-hp.sem }()

	discard := !ok || !ch.Healthy()
	if !discard {
		// 配额递减；到 0 则本轮结束，换新连接
		p.mu.Lock()
		left, has := p.remain[ch]
		if has {
			left--
			p.remain[ch] = left
		}
		p.mu.Unlock()
		if !has || left <= 0 {
			discard = true
		}
	}
	if discard {
		p.mu.Lock()
		delete(p.remain, ch)
		p.mu.Unlock()
		ch.Close()
		return
	}
	// 复用前清会话状态
	if err := ch.Reset(); err != nil {
		p.mu.Lock()
		delete(p.remain, ch)
		p.mu.Unlock()
		ch.Close()
		return
	}
	hp.mu.Lock()
	hp.idle = append(hp.idle, ch)
	hp.mu.Unlock()
}

// hostPool 取或建主机池。
func (p *FastPool) hostPool(key string) *hostPool {
	p.mu.Lock()
	defer p.mu.Unlock()
	hp := p.pools[key]
	if hp == nil {
		hp = &hostPool{sem: make(chan struct{}, p.perHost)}
		p.pools[key] = hp
	}
	return hp
}

// Close 关闭全部连接（任务结束时调用）。
func (p *FastPool) Close() {
	p.mu.Lock()
	pools := p.pools
	chans := make([]*Channel, 0, len(p.remain))
	for ch := range p.remain {
		chans = append(chans, ch)
	}
	p.pools = map[string]*hostPool{}
	p.remain = map[*Channel]int{}
	p.mu.Unlock()

	for _, ch := range chans {
		ch.Close()
	}
	for _, hp := range pools {
		hp.mu.Lock()
		hp.idle = nil
		hp.mu.Unlock()
	}
}

// Stats 返回当前池规模（调试/日志用）。
func (p *FastPool) Stats() (hosts, conns int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.pools), len(p.remain)
}

// DirectOptions 建立一条直投连接（到 MX:25）的参数。
type DirectOptions struct {
	Host    string
	HELO    string
	TLSMode string
	Profile string
	Proxy   string
	Timeout time.Duration
	Quota   int
	SNI     string // 握手域；空则用目标主机名
}

// OpenDirectChannel 建立到目标 MX 的直投通道，完成 问候 → EHLO → (STARTTLS/SSL)。
//
// 对齐原版 特快连接池.新建：LocalDomain = HELO，之后由 特快通道 在连接上发信。
func OpenDirectChannel(ctx context.Context, opt DirectOptions) (*Channel, error) {
	start := time.Now()
	if opt.Timeout <= 0 {
		opt.Timeout = 30 * time.Second
	}
	host := normalizeHostPort(opt.Host)

	dialer := Dialer{ProxyURL: opt.Proxy, Timeout: opt.Timeout}
	raw, err := dialer.Dial(ctx, host)
	if err != nil {
		return nil, err
	}
	_ = raw.SetDeadline(time.Now().Add(opt.Timeout))

	rw := net.Conn(raw)
	var tlsVer, ja3, profile, curveName string
	var quantum, resumed bool
	implicitTLS := strings.EqualFold(opt.TLSMode, "SSL") || strings.EqualFold(opt.TLSMode, "SMTPS")
	if implicitTLS {
		sess, terr := HandshakeConn(ctx, raw, TLSConfig{
			ServerName: sniOf(opt.SNI, host), Profile: opt.Profile, Insecure: true, Timeout: opt.Timeout,
			SessionCache: true, CacheScope: hostOnly(host),
		})
		if terr != nil {
			_ = raw.Close()
			return nil, terr
		}
		rw = sess.Conn
		tlsVer, ja3, profile = sess.Version, sess.JA3, sess.ClientID
		curveName, quantum, resumed = QuantumCurveName(sess.CurveID), sess.Quantum, sess.Resumed
	}

	s := &smtpSession{conn: rw, timeout: opt.Timeout}
	code, text, err := s.readReply()
	if err != nil {
		_ = rw.Close()
		return nil, err
	}
	if code != 220 {
		_ = rw.Close()
		return nil, &smtpError{stage: StageConnect, code: code, text: text}
	}
	helo := opt.HELO
	if helo == "" {
		helo = "localhost"
	}
	code, text, err = s.cmd("EHLO " + helo)
	if err != nil || code != 250 {
		if _, _, herr := s.cmd("HELO " + helo); herr != nil {
			_ = rw.Close()
			return nil, &smtpError{stage: StageEHLO, code: code, text: text}
		}
	}
	caps := parseCaps(text)

	// STARTTLS：自动模式有则升，强制模式没有则失败
	mode := strings.ToLower(strings.TrimSpace(opt.TLSMode))
	wantStartTLS := mode == "starttls" || mode == "自动" || mode == "auto"
	if wantStartTLS && caps["starttls"] {
		code, text, err = s.cmd("STARTTLS")
		if err != nil || code != 220 {
			_ = rw.Close()
			return nil, &smtpError{stage: StageStartTLS, code: code, text: text}
		}
		sess, terr := HandshakeConn(ctx, rw, TLSConfig{
			ServerName: sniOf(opt.SNI, host), Profile: opt.Profile, Insecure: true, Timeout: opt.Timeout,
			SessionCache: true, CacheScope: hostOnly(host),
		})
		if terr != nil {
			_ = rw.Close()
			return nil, terr
		}
		rw = sess.Conn
		tlsVer, ja3, profile = sess.Version, sess.JA3, sess.ClientID
		curveName, quantum, resumed = QuantumCurveName(sess.CurveID), sess.Quantum, sess.Resumed
		s = &smtpSession{conn: rw, timeout: opt.Timeout}
		if code, text, err = s.cmd("EHLO " + helo); err != nil || code != 250 {
			_ = rw.Close()
			return nil, &smtpError{stage: StageEHLO, code: code, text: text}
		}
	} else if mode == "starttls" && !caps["starttls"] {
		_ = rw.Close()
		return nil, &smtpError{stage: StageStartTLS, code: 0, text: "对端未提供 STARTTLS"}
	}

	ch := &Channel{
		account: host, conn: rw, sess: s, lim: opt.Quota,
		MXHost: host, SMTPIP: hostOnly(host),
		HELO: helo, TLSVersion: tlsVer, Profile: profile, JA3: ja3,
		Curve: curveName, Quantum: quantum, Resumed: resumed,
	}
	_ = start
	return ch, nil
}

// Healthy 判断连接是否可用（未失效、未超配额、未断开）。
func (c *Channel) Healthy() bool {
	if c == nil || c.broken || c.sess == nil || c.conn == nil {
		return false
	}
	if c.lim > 0 && c.sent >= c.lim {
		return false
	}
	return true
}

// sniOf 返回握手域；空则回退目标主机名。
func sniOf(sni, host string) string {
	if s := strings.TrimSpace(sni); s != "" {
		return s
	}
	return hostOnly(host)
}

func normalizeHostPort(host string) string {
	h := strings.TrimSpace(host)
	if h == "" {
		return h
	}
	if _, _, err := net.SplitHostPort(h); err == nil {
		return h
	}
	return net.JoinHostPort(strings.TrimSuffix(h, "."), "25")
}

// smtpError 供池化路径复用错误阶段信息。
type smtpError struct {
	stage string
	code  int
	text  string
}

func (e *smtpError) Error() string {
	if e.code > 0 {
		return e.stage + " 失败：" + itoaSm(e.code) + " " + e.text
	}
	return e.stage + " 失败：" + e.text
}

func itoaSm(i int) string {
	if i == 0 {
		return "0"
	}
	var b [8]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}
