package deliver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
)

// Channel 是一条可复用的中继连接，对应原版 Services.发件通道 / Core.通道池。
//
// 原版为每个 SMTP 账户维持一条长连接，发若干封后按「每连接上限」主动重连；
// 这里实现同样的语义：建立一次（TCP → 问候 → EHLO → STARTTLS/SSL → AUTH），
// 之后每封只做 MAIL/RCPT/DATA。
type Channel struct {
	account string // 日志用标签
	conn    net.Conn
	sess    *smtpSession
	lim     int // 每连接上限（0 = 不限）
	sent    int
	broken  bool

	// 最近一次成功投递时的链路信息，便于写日志
	MXHost     string
	SMTPIP     string
	HELO       string
	TLSVersion string
	Curve      string
	Quantum    bool
	Resumed    bool
	Profile    string
	JA3        string
}

// ChannelOptions 建立通道所需参数。
type ChannelOptions struct {
	HostPort string
	Auth     *Auth
	TLSMode  string
	Profile  string
	Proxy    string
	Timeout  time.Duration
	Hello    string
	PerConn  int
	Label    string
}

// OpenChannel 建立一条可复用通道。
func OpenChannel(ctx context.Context, opt ChannelOptions) (*Channel, Result) {
	start := time.Now()
	res := Result{HELO: opt.Hello}
	fail := func(stage, msg string) (*Channel, Result) {
		res.Stage, res.Error, res.Elapsed = stage, msg, time.Since(start)
		return nil, res
	}
	if opt.Timeout <= 0 {
		opt.Timeout = 20 * time.Second
	}
	if opt.HostPort == "" {
		return fail(StageConnect, "缺少中继地址")
	}

	dialer := Dialer{ProxyURL: opt.Proxy, Timeout: opt.Timeout}
	raw, err := dialer.Dial(ctx, opt.HostPort)
	if err != nil {
		res.Retryable = true
		return fail(StageConnect, err.Error())
	}
	if ra := raw.RemoteAddr(); ra != nil {
		res.SMTPIP = hostOnly(ra.String())
	}
	_ = raw.SetDeadline(time.Now().Add(opt.Timeout))

	var rw net.Conn = raw
	if normalizeTLSMode(opt.TLSMode) == config.TLSImplicit {
		sess, terr := HandshakeConn(ctx, raw, TLSConfig{
			ServerName: hostOf(opt.HostPort), Profile: opt.Profile, Insecure: true, Timeout: opt.Timeout,
			SessionCache: true, CacheScope: hostOf(opt.HostPort),
		})
		if terr != nil {
			_ = raw.Close()
			res.Retryable = true
			return fail(StageTLS, terr.Error())
		}
		rw = sess.Conn
		res.TLSVersion, res.JA3, res.Profile = sess.Version, sess.JA3, sess.ClientID
		res.Curve, res.Quantum, res.Resumed = QuantumCurveName(sess.CurveID), sess.Quantum, sess.Resumed
	}

	s := &smtpSession{conn: rw, timeout: opt.Timeout}
	code, msg, err := s.readReply()
	if err != nil {
		_ = rw.Close()
		res.Retryable = true
		return fail(StageConnect, "读取问候失败："+err.Error())
	}
	if code != 220 {
		_ = rw.Close()
		res.Retryable = code >= 400 && code < 500
		return fail(StageConnect, fmt.Sprintf("问候异常：%d %s", code, msg))
	}
	helo := opt.Hello
	if helo == "" {
		helo = "localhost"
	}
	code, msg, err = s.cmd("EHLO " + helo)
	if err != nil || code != 250 {
		if _, _, herr := s.cmd("HELO " + helo); herr != nil {
			_ = rw.Close()
			res.Retryable = true
			return fail(StageEHLO, "EHLO/HELO 失败")
		}
	}
	caps := parseCaps(msg)
	tlsMode := normalizeTLSMode(opt.TLSMode)
	if tlsMode == config.TLSStartTLS || tlsMode == config.TLSAuto {
		if caps["starttls"] {
			code, msg, err = s.cmd("STARTTLS")
			if err != nil || code != 220 {
				if tlsMode == config.TLSStartTLS {
					_ = rw.Close()
					res.Retryable = true
					return fail(StageStartTLS, fmt.Sprintf("STARTTLS 被拒绝：%d %s", code, msg))
				}
			} else {
				sess, terr := HandshakeConn(ctx, rw, TLSConfig{
					ServerName: hostOf(opt.HostPort), Profile: opt.Profile, Insecure: true, Timeout: opt.Timeout,
					SessionCache: true, CacheScope: hostOf(opt.HostPort),
				})
				if terr != nil {
					_ = rw.Close()
					res.Retryable = true
					return fail(StageStartTLS, terr.Error())
				}
				rw = sess.Conn
				res.TLSVersion, res.JA3, res.Profile = sess.Version, sess.JA3, sess.ClientID
				res.Curve, res.Quantum, res.Resumed = QuantumCurveName(sess.CurveID), sess.Quantum, sess.Resumed
				s = &smtpSession{conn: rw, timeout: opt.Timeout}
				if code, msg, err = s.cmd("EHLO " + helo); err != nil || code != 250 {
					_ = rw.Close()
					res.Retryable = true
					return fail(StageEHLO, "TLS 升级后 EHLO 失败")
				}
			}
		} else if tlsMode == config.TLSStartTLS {
			_ = rw.Close()
			return fail(StageStartTLS, "对端未提供 STARTTLS")
		}
	}
	if opt.Auth != nil && opt.Auth.Username != "" {
		if aerr := s.auth(opt.Auth); aerr != nil {
			_ = rw.Close()
			res.Retryable = true
			return fail(StageAuth, aerr.Error())
		}
	}

	res.OK = true
	res.Stage = StageDone
	res.Elapsed = time.Since(start)
	ch := &Channel{
		account: opt.Label, conn: rw, sess: s, lim: opt.PerConn,
		MXHost: opt.HostPort, SMTPIP: res.SMTPIP,
		HELO: helo, TLSVersion: res.TLSVersion, Profile: res.Profile, JA3: res.JA3,
		Curve: res.Curve, Quantum: res.Quantum, Resumed: res.Resumed,
	}
	return ch, res
}

// Deliver 在通道上投递一封。返回的结果里 Stage/Code/Reply 与独立投递一致。
func (c *Channel) Deliver(from string, rcpts []string, msg []byte) Result {
	start := time.Now()
	res := Result{
		MXHost: c.MXHost, SMTPIP: c.SMTPIP, HELO: c.HELO,
		TLSVersion: c.TLSVersion, Profile: c.Profile, JA3: c.JA3,
		Curve: c.Curve, Quantum: c.Quantum, Resumed: c.Resumed,
	}
	finish := func() Result {
		res.Elapsed = time.Since(start)
		if !res.OK {
			c.broken = true
		}
		return res
	}
	if c.broken || c.sess == nil {
		res.Stage, res.Error, res.Retryable = StageConnect, "连接已失效", true
		return finish()
	}

	code, text, err := c.sess.cmd("MAIL FROM:<" + from + ">")
	if err != nil {
		res.Stage, res.Error, res.Retryable = StageMail, err.Error(), true
		return finish()
	}
	if code != 250 {
		res.Stage, res.Code, res.Reply = StageMail, code, text
		res.Error = fmt.Sprintf("MAIL FROM 被拒绝：%d %s", code, text)
		classify(&res)
		return finish()
	}
	for _, rcpt := range rcpts {
		code, text, err = c.sess.cmd("RCPT TO:<" + rcpt + ">")
		if err != nil {
			res.Stage, res.Error, res.Retryable = StageRcpt, err.Error(), true
			return finish()
		}
		if code != 250 && code != 251 {
			res.Stage, res.Code, res.Reply = StageRcpt, code, text
			res.Error = fmt.Sprintf("RCPT TO 被拒绝：%d %s", code, text)
			classify(&res)
			return finish()
		}
	}
	code, text, err = c.sess.cmd("DATA")
	if err != nil {
		res.Stage, res.Error, res.Retryable = StageData, err.Error(), true
		return finish()
	}
	if code != 354 {
		res.Stage, res.Code, res.Reply = StageData, code, text
		res.Error = fmt.Sprintf("DATA 被拒绝：%d %s", code, text)
		classify(&res)
		return finish()
	}
	if err := c.sess.writeData(msg); err != nil {
		res.Stage, res.Error, res.Retryable = StageData, err.Error(), true
		return finish()
	}
	code, text, err = c.sess.readReply()
	if err != nil {
		res.Stage, res.Error, res.Retryable = StageData, err.Error(), true
		return finish()
	}
	res.Stage, res.Code, res.Reply = StageDone, code, text
	if code == 250 || code == 251 {
		res.OK = true
		c.sent++
	} else {
		res.Error = fmt.Sprintf("信件未被接收：%d %s", code, text)
		classify(&res)
	}
	return finish()
}

// Sent 返回该通道已成功投递的封数。
func (c *Channel) Sent() int { return c.sent }

// Usable 判断是否还能复用（未失效且未达每连接上限）。
func (c *Channel) Usable() bool {
	if c.broken || c.sess == nil {
		return false
	}
	if c.lim > 0 && c.sent >= c.lim {
		return false
	}
	return true
}

// Close 关闭通道（发送 QUIT，失败忽略）。
func (c *Channel) Close() {
	if c.sess != nil {
		_ = c.sess.quit()
	}
	if c.conn != nil {
		_ = c.conn.Close()
	}
	c.sess = nil
	c.broken = true
}

// Reset 在复用前清理上封留下的会话状态。
func (c *Channel) Reset() error {
	if c.broken || c.sess == nil {
		return errors.New("通道已失效")
	}
	code, text, err := c.sess.cmd("RSET")
	if err != nil {
		c.broken = true
		return err
	}
	if code != 250 {
		c.broken = true
		return fmt.Errorf("RSET 失败：%d %s", code, text)
	}
	return nil
}

func hostOf(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.TrimSuffix(hostport, ".")
}
