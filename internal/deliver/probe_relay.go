package deliver

import (
	"context"
	"crypto/x509"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
)

// RelayStep 是自检的一步结果。
type RelayStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	MS     int64  `json:"ms"`
}

// RelayProbe 描述一次“只验连接、不投递”的中继自检。
type RelayProbe struct {
	HostPort string
	TLSMode  string // 无 | SSL | StartTLS | 自动
	Auth     *Auth  // 为 nil 时跳过 AUTH 步骤
	Profile  string
	Proxy    string
	Timeout  time.Duration
}

// RelayProbeResult 是自检汇总。
type RelayProbeResult struct {
	OK           bool        `json:"ok"`
	Steps        []RelayStep `json:"steps"`
	Banner       string      `json:"banner"`
	Caps         []string    `json:"caps"`
	TLSVersion   string      `json:"tls_version"`
	Cipher       string      `json:"cipher"`
	JA3          string      `json:"ja3"`
	Profile      string      `json:"profile"`
	CertSubject  string      `json:"cert_subject"`
	CertIssuer   string      `json:"cert_issuer"`
	CertNotAfter string      `json:"cert_not_after"`
	Error        string      `json:"error"`
	ElapsedMS    int64       `json:"elapsed_ms"`
}

// ProbeRelay 执行连接 → 问候 → EHLO → STARTTLS/SSL →（可选）AUTH → QUIT。
//
// 全程不发送 MAIL/RCPT/DATA，因此不会产生任何投递，也不会向对端暴露发件人。
// 用于“这个邮局账户到底能不能用”的一键验证。
func ProbeRelay(ctx context.Context, p RelayProbe) RelayProbeResult {
	start := time.Now()
	res := RelayProbeResult{Profile: p.Profile}
	add := func(name string, ok bool, detail string, t0 time.Time) {
		res.Steps = append(res.Steps, RelayStep{Name: name, OK: ok, Detail: detail, MS: time.Since(t0).Milliseconds()})
	}
	finish := func() RelayProbeResult {
		res.ElapsedMS = time.Since(start).Milliseconds()
		if res.Error != "" {
			res.OK = false
		} else {
			res.OK = true
			for _, s := range res.Steps {
				if !s.OK {
					res.OK = false
					break
				}
			}
		}
		return res
	}

	if p.Timeout <= 0 {
		p.Timeout = 20 * time.Second
	}
	target := strings.TrimSpace(p.HostPort)
	if target == "" {
		res.Error = "缺少主机:端口"
		return finish()
	}
	if _, _, err := net.SplitHostPort(target); err != nil {
		res.Error = "主机:端口格式不正确（应形如 smtp.example.com:587）"
		return finish()
	}

	// 1) TCP（可经 SOCKS5）
	t0 := time.Now()
	dialer := Dialer{ProxyURL: p.Proxy, Timeout: p.Timeout}
	raw, err := dialer.Dial(ctx, target)
	if err != nil {
		res.Error = err.Error()
		add("TCP 连接", false, err.Error(), t0)
		return finish()
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(p.Timeout))
	local := ""
	if la := raw.LocalAddr(); la != nil {
		local = la.String()
	}
	peer := ""
	if ra := raw.RemoteAddr(); ra != nil {
		peer = ra.String()
	}
	add("TCP 连接", true, fmt.Sprintf("本地 %s → 远端 %s", local, peer), t0)

	tlsMode := normalizeTLSMode(p.TLSMode)
	host, _, _ := net.SplitHostPort(target)

	var rw net.Conn = raw
	// 2) 隐式 TLS（465）
	if tlsMode == config.TLSImplicit {
		t0 = time.Now()
		sess, terr := HandshakeConn(ctx, raw, TLSConfig{
			ServerName: host, Profile: p.Profile, Insecure: true, Timeout: p.Timeout,
			SessionCache: true, CacheScope: host,
		})
		if terr != nil {
			res.Error = terr.Error()
			add("TLS 握手", false, terr.Error(), t0)
			return finish()
		}
		applyTLS(&res, sess, t0, &res.Steps, &rw)
	}

	s := &smtpSession{conn: rw, timeout: p.Timeout}

	// 3) 问候
	t0 = time.Now()
	code, msg, err := s.readReply()
	if err != nil {
		res.Error = "读取问候失败：" + err.Error()
		add("服务器问候", false, res.Error, t0)
		return finish()
	}
	res.Banner = msg
	if code != 220 {
		res.Error = fmt.Sprintf("问候异常：%d %s", code, msg)
		add("服务器问候", false, res.Error, t0)
		return finish()
	}
	add("服务器问候", true, msg, t0)

	// 4) EHLO
	t0 = time.Now()
	code, msg, err = s.cmd("EHLO " + localEhloName())
	if err != nil {
		res.Error = "EHLO 失败：" + err.Error()
		add("EHLO", false, res.Error, t0)
		return finish()
	}
	if code != 250 {
		res.Error = fmt.Sprintf("EHLO 被拒绝：%d %s", code, msg)
		add("EHLO", false, res.Error, t0)
		return finish()
	}
	res.Caps = splitCaps(msg)
	caps := parseCaps(msg)
	add("EHLO", true, "能力："+strings.Join(res.Caps, " | "), t0)

	// 5) STARTTLS
	if tlsMode == config.TLSStartTLS || tlsMode == config.TLSAuto {
		t0 = time.Now()
		if !caps["starttls"] {
			detail := "对端未提供 STARTTLS"
			if tlsMode == config.TLSStartTLS {
				res.Error = detail
				add("STARTTLS", false, detail, t0)
				return finish()
			}
			add("STARTTLS", true, detail+"（自动策略下继续明文）", t0)
		} else {
			code, msg, err = s.cmd("STARTTLS")
			if err != nil || code != 220 {
				res.Error = fmt.Sprintf("STARTTLS 被拒绝：%d %s", code, msg)
				add("STARTTLS", false, res.Error, t0)
				return finish()
			}
			sess, terr := HandshakeConn(ctx, rw, TLSConfig{
				ServerName: host, Profile: p.Profile, Insecure: true, Timeout: p.Timeout,
				SessionCache: true, CacheScope: host,
			})
			if terr != nil {
				res.Error = terr.Error()
				add("TLS 握手", false, terr.Error(), t0)
				return finish()
			}
			applyTLS(&res, sess, t0, &res.Steps, &rw)
			s = &smtpSession{conn: rw, timeout: p.Timeout}
			// 升级后重新 EHLO
			code, msg, err = s.cmd("EHLO " + localEhloName())
			if err != nil || code != 250 {
				res.Error = "TLS 升级后 EHLO 失败"
				add("EHLO（TLS 后）", false, res.Error, t0)
				return finish()
			}
			res.Caps = splitCaps(msg)
		}
	}

	// 6) AUTH
	if p.Auth != nil && p.Auth.Username != "" {
		t0 = time.Now()
		if err := s.auth(p.Auth); err != nil {
			res.Error = err.Error()
			add("AUTH 认证", false, err.Error(), t0)
			return finish()
		}
		add("AUTH 认证", true, "认证成功", t0)
	} else {
		res.Steps = append(res.Steps, RelayStep{Name: "AUTH 认证", OK: true, Detail: "未提供凭据，已跳过"})
	}

	// 7) QUIT
	t0 = time.Now()
	_, _, _ = s.cmd("QUIT")
	add("QUIT", true, "正常断开", t0)
	return finish()
}

func applyTLS(res *RelayProbeResult, sess *TLSSession, t0 time.Time, steps *[]RelayStep, rw *net.Conn) {
	res.TLSVersion = sess.Version
	res.Cipher = sess.CipherSuit
	res.JA3 = sess.JA3
	res.Profile = sess.ClientID
	*rw = sess.Conn
	st := sess.Conn.ConnectionState()
	if len(st.PeerCertificates) > 0 {
		leaf := st.PeerCertificates[0]
		res.CertSubject = leaf.Subject.String()
		res.CertIssuer = leaf.Issuer.String()
		res.CertNotAfter = leaf.NotAfter.Format("2006-01-02")
		if leaf.NotAfter.Before(time.Now()) {
			res.Error = "对端证书已过期"
		}
	}
	detail := fmt.Sprintf("%s / %s / JA3 %s", sess.Version, sess.CipherSuit, shortJA3(sess.JA3))
	if res.CertSubject != "" {
		detail += " / 证书 " + trimCN(res.CertSubject)
	}
	*steps = append(*steps, RelayStep{Name: "TLS 握手", OK: res.Error == "", Detail: detail, MS: time.Since(t0).Milliseconds()})
}

func shortJA3(ja3 string) string {
	if len(ja3) > 12 {
		return ja3[:12] + "…"
	}
	return ja3
}

func trimCN(s string) string {
	if i := strings.Index(s, "CN="); i >= 0 {
		rest := s[i+3:]
		if j := strings.IndexByte(rest, ','); j >= 0 {
			return rest[:j]
		}
		return rest
	}
	return s
}

func splitCaps(msg string) []string {
	var out []string
	for _, line := range strings.Split(msg, "\n") {
		if l := strings.TrimSpace(line); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// localEhloName 用于自检的 HELO 名：固定为 localhost，避免自检阶段触发域名相关逻辑。
func localEhloName() string { return "localhost" }

// ParseCertInfo 供外部把 PEM/证书信息转成可读文本（保留扩展位）。
func ParseCertInfo(der []byte) string {
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return ""
	}
	return c.Subject.String() + " 有效期至 " + c.NotAfter.Format("2006-01-02") + "（" + strconv.Itoa(len(c.DNSNames)) + " 个 SAN）"
}
