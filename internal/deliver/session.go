package deliver

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
)

// 失败阶段标记，对应报告中的三类典型失败点。
const (
	StageDNS      = "dns"
	StageConnect  = "connect"
	StageTLS      = "tls"
	StageEHLO     = "ehlo"
	StageStartTLS = "starttls"
	StageAuth     = "auth"
	StageMail     = "mail"
	StageRcpt     = "rcpt"
	StageData     = "data"
	StageDone     = "done"
)

// Result 是一次投递的结果。
type Result struct {
	OK         bool
	Code       int
	Enhanced   string // 增强状态码，如 5.1.1
	Stage      string
	Reply      string
	Error      string
	Retryable  bool
	NoSuchUser bool

	MXHost     string
	MXTried    []string
	SMTPIP     string
	HELO       string
	TLSVersion string
	Profile    string
	JA3        string
	Curve      string // 协商到的密钥交换曲线
	Quantum    bool   // 是否后量子混合组
	Resumed    bool   // 是否由 session ticket 恢复
	Elapsed    time.Duration
}

// Auth 是中继鉴权信息。
type Auth struct {
	Username string
	Password string
	// Method: plain | login | auto
	Method string
}

// Delivery 描述一次投递。
type Delivery struct {
	From    string
	To      []string
	Message []byte

	// 直投（特快）参数
	Direct   bool
	MXDomain string // 收件域（空则从 To[0] 推导）
	DNS      string // 自定义 DNS
	HELO     string
	TLSMode  string // 无|SSL|StartTLS|自动
	Profile  string
	Proxy    string
	Timeout  time.Duration

	// 中继（邮局）参数
	RelayHostPort string
	RelayAuth     *Auth

	Insecure bool   // TLS 跳过校验证书
	SNI      string // 握手域（TLS SNI）；空则用 MX 主机名

	// Pool 非空且 Direct 为真时，直投走连接池（对齐原版 特快连接池）。
	Pool *FastPool
}

// sendTo 对单个已解析目标执行一次投递。
func (d *Delivery) sendTo(ctx context.Context, t mxTarget) Result {
	start := time.Now()
	res := Result{HELO: d.HELO, Profile: d.Profile}
	finish := func() Result {
		res.Elapsed = time.Since(start)
		return res
	}

	if d.Timeout <= 0 {
		d.Timeout = 20 * time.Second
	}
	if d.From == "" || len(d.To) == 0 {
		res.Stage, res.Error = StageMail, "缺少发件人或收件人"
		return finish()
	}

	// 1) 目标（已由 Send 解析，含多 MX 逐个回退）
	target, mxHost, mxDomain := t.Addr, t.Host, t.Domain
	res.MXHost = mxHost

	// 2) 连接
	dialer := Dialer{ProxyURL: d.Proxy, Timeout: d.Timeout}
	raw, err := dialer.Dial(ctx, target)
	if err != nil {
		res.Stage, res.Error = StageConnect, err.Error()
		res.Retryable = true
		return finish()
	}
	defer raw.Close()
	if ra := raw.RemoteAddr(); ra != nil {
		res.SMTPIP = hostOnly(ra.String())
	}
	_ = raw.SetDeadline(time.Now().Add(d.Timeout))

	// 3) 传输层
	var rw net.Conn = raw
	tlsMode := normalizeTLSMode(d.TLSMode)
	if tlsMode == config.TLSImplicit {
		sess, err := HandshakeConn(ctx, raw, TLSConfig{
			ServerName:   d.sniName(mxHost),
			Profile:      d.Profile,
			Insecure:     true,
			Timeout:      d.Timeout,
			SessionCache: true, CacheScope: d.sniName(mxHost),
		})
		if err != nil {
			res.Stage, res.Error = StageTLS, err.Error()
			res.Retryable = true
			return finish()
		}
		res.TLSVersion, res.JA3, res.Profile = sess.Version, sess.JA3, sess.ClientID
		res.Curve, res.Quantum, res.Resumed = QuantumCurveName(sess.CurveID), sess.Quantum, sess.Resumed
		rw = sess.Conn
	}

	sess := &smtpSession{conn: rw, timeout: d.Timeout}
	// 4) 问候语
	if code, msg, err := sess.readReply(); err != nil {
		res.Stage, res.Error = StageConnect, err.Error()
		res.Retryable = true
		return finish()
	} else if code != 220 {
		res.Stage, res.Code, res.Reply = StageConnect, code, msg
		res.Error = fmt.Sprintf("服务端问候异常：%d %s", code, msg)
		res.Retryable = code >= 400 && code < 500
		return finish()
	}

	// 5) EHLO
	ehloName := d.HELO
	if ehloName == "" {
		ehloName = mxDomain
	}
	code, msg, err := sess.cmd("EHLO " + ehloName)
	if err != nil {
		res.Stage, res.Error = StageEHLO, err.Error()
		res.Retryable = true
		return finish()
	}
	if code != 250 {
		// 退回 HELO
		code, msg, err = sess.cmd("HELO " + ehloName)
		if err != nil || code != 250 {
			res.Stage, res.Code, res.Reply = StageEHLO, code, msg
			if err != nil {
				res.Error = err.Error()
			} else {
				res.Error = fmt.Sprintf("EHLO/HELO 被拒绝：%d %s", code, msg)
			}
			res.Retryable = code >= 400 && code < 500
			return finish()
		}
	}
	caps := parseCaps(msg)
	extensions := parseExtensions(msg)

	// 6) STARTTLS
	if tlsMode == config.TLSStartTLS || tlsMode == config.TLSAuto {
		if !caps["starttls"] {
			if tlsMode == config.TLSStartTLS {
				res.Stage = StageStartTLS
				res.Error = "对端未提供 STARTTLS，按策略要求升级"
				return finish()
			}
		} else {
			code, msg, err := sess.cmd("STARTTLS")
			if err != nil {
				res.Stage, res.Error = StageStartTLS, err.Error()
				res.Retryable = true
				return finish()
			}
			if code != 220 {
				res.Stage, res.Code, res.Reply = StageStartTLS, code, msg
				res.Error = fmt.Sprintf("STARTTLS 被拒绝：%d %s", code, msg)
				if tlsMode == config.TLSStartTLS {
					return finish()
				}
			} else {
				tlsSess, err := HandshakeConn(ctx, rw, TLSConfig{
					ServerName:   d.sniName(mxHost),
					Profile:      d.Profile,
					Insecure:     true,
					Timeout:      d.Timeout,
					SessionCache: true, CacheScope: d.sniName(mxHost),
				})
				if err != nil {
					res.Stage, res.Error = StageStartTLS, err.Error()
					res.Retryable = true
					return finish()
				}
				res.TLSVersion, res.JA3, res.Profile = tlsSess.Version, tlsSess.JA3, tlsSess.ClientID
				res.Curve, res.Quantum, res.Resumed = QuantumCurveName(tlsSess.CurveID), tlsSess.Quantum, tlsSess.Resumed
				rw = tlsSess.Conn
				sess = &smtpSession{conn: rw, timeout: d.Timeout}
				// 升级后必须重新 EHLO
				if code, msg, err = sess.cmd("EHLO " + ehloName); err != nil || code != 250 {
					res.Stage, res.Code, res.Reply = StageEHLO, code, msg
					if err != nil {
						res.Error = err.Error()
					} else {
						res.Error = fmt.Sprintf("TLS 升级后 EHLO 失败：%d %s", code, msg)
					}
					res.Retryable = true
					return finish()
				}
				extensions = parseExtensions(msg)
			}
		}
	}

	// 7) AUTH
	if d.RelayAuth != nil && d.RelayAuth.Username != "" {
		if err := sess.auth(d.RelayAuth); err != nil {
			res.Stage, res.Error = StageAuth, err.Error()
			res.Retryable = true
			return finish()
		}
	}

	// 8) MAIL FROM / RCPT TO
	code, msg, err = sess.cmd("MAIL FROM:<" + d.From + ">")
	if err != nil {
		res.Stage, res.Error = StageMail, err.Error()
		res.Retryable = true
		return finish()
	}
	if code != 250 {
		res.Stage, res.Code, res.Reply = StageMail, code, msg
		res.Error = fmt.Sprintf("MAIL FROM 被拒绝：%d %s", code, msg)
		classify(&res)
		return finish()
	}
	if ext, ok := extensions["size"]; ok {
		if max, err := strconv.Atoi(ext); err == nil && max > 0 && len(d.Message) > max {
			res.Stage, res.Error = StageMail, fmt.Sprintf("信件超过对端 SIZE 上限（%d > %d）", len(d.Message), max)
			return finish()
		}
	}
	for _, rcpt := range d.To {
		code, msg, err = sess.cmd("RCPT TO:<" + rcpt + ">")
		if err != nil {
			res.Stage, res.Error = StageRcpt, err.Error()
			res.Retryable = true
			return finish()
		}
		if code != 250 && code != 251 {
			res.Stage, res.Code, res.Reply = StageRcpt, code, msg
			res.Error = fmt.Sprintf("RCPT TO 被拒绝：%d %s", code, msg)
			classify(&res)
			return finish()
		}
	}

	// 9) DATA
	code, msg, err = sess.cmd("DATA")
	if err != nil {
		res.Stage, res.Error = StageData, err.Error()
		res.Retryable = true
		return finish()
	}
	if code != 354 {
		res.Stage, res.Code, res.Reply = StageData, code, msg
		res.Error = fmt.Sprintf("DATA 被拒绝：%d %s", code, msg)
		classify(&res)
		return finish()
	}
	if err := sess.writeData(d.Message); err != nil {
		res.Stage, res.Error = StageData, err.Error()
		res.Retryable = true
		return finish()
	}
	code, msg, err = sess.readReply()
	if err != nil {
		res.Stage, res.Error = StageData, err.Error()
		res.Retryable = true
		return finish()
	}
	res.Stage, res.Code, res.Reply = StageDone, code, msg
	if code == 250 || code == 251 {
		res.OK = true
	} else {
		res.Error = fmt.Sprintf("信件未被接收：%d %s", code, msg)
		classify(&res)
	}
	_ = sess.quit()
	return finish()
}

// classify 依据 4xx/5xx 与增强码判定重试与“不存在”。
func classify(res *Result) {
	res.Enhanced = enhancedCode(res.Reply)
	switch {
	case res.Code >= 500:
		res.Retryable = false
		// 550 / 551 / 553 且增强码 5.1.1 或 5.1.x 视为地址不存在
		if res.Code == 550 || res.Code == 551 || res.Code == 553 {
			res.NoSuchUser = true
		}
		if strings.HasPrefix(res.Enhanced, "5.1.") {
			res.NoSuchUser = true
		}
	case res.Code >= 400:
		res.Retryable = true
	}
}

// enhancedCode 提取 "5.1.1" 形式的增强码。
func enhancedCode(reply string) string {
	for _, f := range strings.Fields(reply) {
		if len(f) >= 5 && f[0] >= '2' && f[0] <= '5' && f[1] == '.' {
			return f
		}
	}
	return ""
}

// mxTarget 是一条可尝试的投递目标。
type mxTarget struct {
	Addr   string
	Host   string
	Domain string
}

// sendPooled 通过直投连接池投递一封（复用连接，配额到顶后自动换新）。
func (d *Delivery) sendPooled(ctx context.Context, t mxTarget) Result {
	helo := d.HELO
	if helo == "" {
		helo = "localhost"
	}
	ch, err := d.Pool.Borrow(ctx, t.Host, helo, d.SNI)
	if err != nil {
		return Result{
			Stage: StageConnect, Error: err.Error(), Retryable: true,
			MXHost: t.Host, HELO: helo, MXTried: []string{t.Host},
		}
	}
	res := ch.Deliver(d.From, d.To, d.Message)
	res.MXHost, res.HELO = ch.MXHost, ch.HELO
	res.TLSVersion, res.Profile, res.JA3 = ch.TLSVersion, ch.Profile, ch.JA3
	res.Curve, res.Quantum, res.Resumed = ch.Curve, ch.Quantum, ch.Resumed
	if res.SMTPIP == "" {
		res.SMTPIP = ch.SMTPIP
	}
	d.Pool.Return(t.Host, helo, ch, res.OK)
	return res
}

// resolveTargets 解析出全部可尝试目标（按 MX 优先级排序）。
//
// 原版会逐个尝试 MX，全部失败才报「全部 MX 连接失败」；这里保持同一语义。
func (d *Delivery) resolveTargets(ctx context.Context) ([]mxTarget, error) {
	if d.RelayHostPort != "" {
		return []mxTarget{{Addr: d.RelayHostPort, Host: d.RelayHostPort}}, nil
	}
	domain := d.MXDomain
	if domain == "" && len(d.To) > 0 {
		domain = domainOf(d.To[0])
	}
	if domain == "" {
		return nil, errors.New("无法确定收件域")
	}
	// 用封装后的解析器：无 MX 记录时按 RFC 5321 回退到域本身（隐式 MX）。
	res := NewResolver(d.DNS)
	mxs, err := res.LookupMX(ctx, domain)
	if err != nil {
		return nil, err
	}
	if len(mxs) == 0 {
		return nil, errors.New("全部 MX 连接失败：无 MX 记录")
	}
	out := make([]mxTarget, 0, len(mxs))
	for _, m := range mxs {
		h := strings.TrimSuffix(m.Host, ".")
		if h == "" {
			continue
		}
		out = append(out, mxTarget{Addr: net.JoinHostPort(h, "25"), Host: h, Domain: domain})
	}
	if len(out) == 0 {
		return nil, errors.New("全部 MX 连接失败：无可用主机")
	}
	return out, nil
}

// Send 执行投递：按优先级逐个尝试 MX，连接/握手失败换下一条。
func (d *Delivery) Send(ctx context.Context) Result {
	targets, err := d.resolveTargets(ctx)
	if err != nil {
		return Result{Stage: StageDNS, Error: err.Error(), Retryable: true}
	}
	var last Result
	for i, t := range targets {
		var r Result
		if d.Pool != nil && d.Direct {
			r = d.sendPooled(ctx, t)
		} else {
			r = d.sendTo(ctx, t)
		}
		r.MXTried = append(r.MXTried, t.Host)
		if r.OK {
			return r
		}
		switch r.Stage {
		case StageConnect, StageTLS:
			last = r
			if i < len(targets)-1 {
				continue
			}
		default:
			return r
		}
	}
	if len(targets) > 1 {
		last.Error = fmt.Sprintf("全部 MX 连接失败（已试 %d 条：%s）", len(targets), strings.Join(last.MXTried, ", "))
		last.Stage = StageConnect
		last.Retryable = true
	}
	if last.Error == "" {
		last.Error = "全部 MX 连接失败"
		last.Stage, last.Retryable = StageConnect, true
	}
	return last
}

func (d *Delivery) sniName(fallback string) string {
	// 原版直投 SNI 用「握手域」（随机日本域名，按特快轮换间隔固定），
	// 未配置时回退收件域，再回退目标主机。
	if s := strings.TrimSpace(d.SNI); s != "" {
		return s
	}
	if d.MXDomain != "" {
		return d.MXDomain
	}
	if fallback != "" {
		if h, _, err := net.SplitHostPort(fallback); err == nil {
			return h
		}
		return strings.TrimSuffix(fallback, ".")
	}
	return ""
}

func normalizeTLSMode(m string) string {
	switch strings.TrimSpace(m) {
	case config.TLSImplicit, "ssl/tls", "smtps":
		return config.TLSImplicit
	case config.TLSStartTLS, "stls":
		return config.TLSStartTLS
	case config.TLSAuto:
		return config.TLSAuto
	default:
		return config.TLSDisabled
	}
}

func hostOnly(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// ── SMTP 会话 ──

type smtpSession struct {
	conn    net.Conn
	r       *bufio.Reader
	timeout time.Duration
}

func (s *smtpSession) reader() *bufio.Reader {
	if s.r == nil {
		s.r = bufio.NewReaderSize(s.conn, 4096)
	}
	return s.r
}

// readReply 读一条（可能多行的）SMTP 响应。
func (s *smtpSession) readReply() (int, string, error) {
	if s.timeout > 0 {
		_ = s.conn.SetReadDeadline(time.Now().Add(s.timeout))
	}
	r := s.reader()
	var lines []string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && line == "" {
				return 0, "", errors.New("对端提前关闭连接")
			}
			if line == "" {
				return 0, "", err
			}
		}
		line = strings.TrimRight(line, "\r\n")
		lines = append(lines, line)
		if len(line) < 4 {
			break
		}
		if line[3] == ' ' {
			break
		}
		if line[3] != '-' {
			break
		}
		if err != nil {
			break
		}
	}
	last := lines[len(lines)-1]
	if len(last) < 3 {
		return 0, strings.Join(lines, "\n"), fmt.Errorf("无法解析的 SMTP 响应：%q", last)
	}
	code, cerr := strconv.Atoi(last[:3])
	if cerr != nil {
		return 0, strings.Join(lines, "\n"), fmt.Errorf("无法解析的 SMTP 状态码：%q", last)
	}
	text := last
	if len(last) > 4 {
		text = last[4:]
	}
	if len(lines) > 1 {
		var b strings.Builder
		for _, l := range lines {
			if len(l) > 4 {
				b.WriteString(l[4:])
			} else if len(l) > 3 {
				b.WriteString(l[3:])
			}
			b.WriteString("\n")
		}
		text = strings.TrimRight(b.String(), "\n")
	}
	return code, text, nil
}

func (s *smtpSession) send(line string) error {
	if s.timeout > 0 {
		_ = s.conn.SetWriteDeadline(time.Now().Add(s.timeout))
	}
	_, err := io.WriteString(s.conn, line+"\r\n")
	return err
}

func (s *smtpSession) cmd(line string) (int, string, error) {
	if err := s.send(line); err != nil {
		return 0, "", err
	}
	return s.readReply()
}

// writeData 以点填充方式发送正文并追加结束符。
func (s *smtpSession) writeData(msg []byte) error {
	if s.timeout > 0 {
		_ = s.conn.SetWriteDeadline(time.Now().Add(s.timeout))
	}
	w := bufio.NewWriterSize(s.conn, 32*1024)
	body := string(msg)
	body = strings.ReplaceAll(body, "\r\n", "\n")
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, ".") {
			if _, err := w.WriteString("." + line + "\r\n"); err != nil {
				return err
			}
			continue
		}
		if _, err := w.WriteString(line + "\r\n"); err != nil {
			return err
		}
	}
	if _, err := w.WriteString(".\r\n"); err != nil {
		return err
	}
	return w.Flush()
}

func (s *smtpSession) auth(a *Auth) error {
	code, msg, err := s.cmd("AUTH LOGIN")
	if err != nil {
		return err
	}
	if code == 334 {
		code, msg, err = s.cmd(base64.StdEncoding.EncodeToString([]byte(a.Username)))
		if err != nil {
			return err
		}
		if code != 334 {
			return fmt.Errorf("AUTH LOGIN 用户名被拒绝：%d %s", code, msg)
		}
		code, msg, err = s.cmd(base64.StdEncoding.EncodeToString([]byte(a.Password)))
		if err != nil {
			return err
		}
		if code != 235 {
			return fmt.Errorf("AUTH LOGIN 失败：%d %s", code, msg)
		}
		return nil
	}
	// 退回 AUTH PLAIN
	plain := "\x00" + a.Username + "\x00" + a.Password
	code, msg, err = s.cmd("AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte(plain)))
	if err != nil {
		return err
	}
	if code != 235 {
		return fmt.Errorf("AUTH PLAIN 失败：%d %s", code, msg)
	}
	return nil
}

func (s *smtpSession) quit() error {
	_, _, err := s.cmd("QUIT")
	return err
}

// parseCaps 解析 EHLO 能力名（小写）。
func parseCaps(msg string) map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(msg, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) == 0 {
			continue
		}
		out[strings.ToLower(f[0])] = true
	}
	return out
}

// parseExtensions 解析 EHLO 的带值扩展（如 SIZE 102400）。
func parseExtensions(msg string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(msg, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) < 2 {
			continue
		}
		out[strings.ToLower(f[0])] = strings.Join(f[1:], " ")
	}
	return out
}

// PlainTLSConn 用于探测：把 net.Conn 包成 tls.Conn（标准库）。
func PlainTLSConn(c net.Conn, sni string, insecure bool) *tls.Conn {
	return tls.Client(c, &tls.Config{ServerName: sni, InsecureSkipVerify: insecure, MinVersion: tls.VersionTLS12})
}
