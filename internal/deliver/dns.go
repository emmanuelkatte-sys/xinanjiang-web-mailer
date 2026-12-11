package deliver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"
)

// MXHost 是一条 MX 记录。
type MXHost struct {
	Host string
	Pref uint16
}

// Resolver 封装自定义 DNS。
//
// 报告中的“特快DNS”即此处的上游服务器；为空时退回系统解析器。
type Resolver struct {
	r    *net.Resolver
	addr string
}

// NewResolver 构造解析器。server 形如 8.8.8.8:53，缺端口时补 :53。
func NewResolver(server string) *Resolver {
	server = strings.TrimSpace(server)
	if server == "" {
		return &Resolver{r: net.DefaultResolver}
	}
	if _, _, err := net.SplitHostPort(server); err != nil {
		server = net.JoinHostPort(server, "53")
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	res := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			// 统一走 udp，避免部分上游不支持 tcp 的路径差异。
			return dialer.DialContext(ctx, "udp", server)
		},
	}
	return &Resolver{r: res, addr: server}
}

// Addr 返回上游地址（空表示系统）。
func (r *Resolver) Addr() string { return r.addr }

// LookupMX 查询域的 MX 主机，按优先级升序返回。
//
// 无 MX 记录时按 RFC 5321 隐式 MX 语义回退到域本身。
func (r *Resolver) LookupMX(ctx context.Context, domain string) ([]MXHost, error) {
	domain = strings.TrimSuffix(strings.TrimSpace(strings.ToLower(domain)), ".")
	if domain == "" {
		return nil, errors.New("MX 查询域为空")
	}
	mxs, err := r.r.LookupMX(ctx, domain)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && (dnsErr.IsNotFound || dnsErr.Err == "no such host") {
			// 隐式 MX
			return []MXHost{{Host: domain, Pref: 0}}, nil
		}
		// 注明实际上游：Go resolver 的错误文本里带的服务器可能与自建 dial 目标不一致，
		// 排查时容易误判，这里显式补上。
		upstream := r.addr
		if upstream == "" {
			upstream = "系统 DNS"
		}
		return nil, fmt.Errorf("无法解析 MX（上游 %s）：%w", upstream, err)
	}
	if len(mxs) == 0 {
		return []MXHost{{Host: domain, Pref: 0}}, nil
	}
	out := make([]MXHost, 0, len(mxs))
	for _, m := range mxs {
		h := strings.TrimSuffix(strings.TrimSpace(m.Host), ".")
		if h == "" {
			continue
		}
		out = append(out, MXHost{Host: h, Pref: m.Pref})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Pref < out[j].Pref })
	return out, nil
}

// LookupIP 解析 A/AAAA，返回首个可用地址。
func (r *Resolver) LookupIP(ctx context.Context, host string) (string, error) {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	addrs, err := r.r.LookupHost(ctx, host)
	if err != nil {
		return "", fmt.Errorf("解析主机失败：%w", err)
	}
	if len(addrs) == 0 {
		return "", errors.New("主机无地址记录")
	}
	return addrs[0], nil
}
