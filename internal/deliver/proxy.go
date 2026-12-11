package deliver

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	xproxy "golang.org/x/net/proxy"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
)

// Dialer 按出口配置建立到目标 host:port 的 TCP 连接。
type Dialer struct {
	ProxyURL string // 空 = 直连
	Timeout  time.Duration
}

// Dial 建立连接。ProxyURL 支持 user:pass@host:port 与 host:port（SOCKS5）。
func (d Dialer) Dial(ctx context.Context, hostport string) (net.Conn, error) {
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	if strings.TrimSpace(d.ProxyURL) == "" {
		nd := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
		return nd.DialContext(ctx, "tcp", hostport)
	}
	user, pass, hp, err := config.ParseProxy(d.ProxyURL)
	if err != nil {
		return nil, err
	}
	var auth *xproxy.Auth
	if user != "" {
		auth = &xproxy.Auth{User: user, Password: pass}
	}
	pd, err := xproxy.SOCKS5("tcp", hp, auth, &net.Dialer{Timeout: timeout})
	if err != nil {
		return nil, fmt.Errorf("SOCKS5 初始化失败：%w", err)
	}
	cd, ok := pd.(xproxy.ContextDialer)
	if !ok {
		// 退化为无上下文拨号。
		return pd.Dial("tcp", hostport)
	}
	conn, err := cd.DialContext(ctx, "tcp", hostport)
	if err != nil {
		return nil, fmt.Errorf("SOCKS5 出口 %s 连接 %s 失败：%w", hp, hostport, err)
	}
	return conn, nil
}

// ProbeTCP 仅建立 TCP 连接用于探测，返回本地/远端地址。
func ProbeTCP(ctx context.Context, d Dialer, hostport string) (net.Conn, error) {
	return d.Dial(ctx, hostport)
}
