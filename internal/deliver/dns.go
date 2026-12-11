package deliver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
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
// 顺序对齐原版 Services.MX解析.查MX：
//  1. 规范化（去空白、去尾点、转小写）
//  2. 内置域名表命中 → 直接返回
//  3. 后缀规则命中 → 直接返回
//  4. 进程内缓存命中且未过期 → 直接返回
//  5. DNS 查询 → 按 Preference 排序；无记录按 RFC 5321 隐式 MX 回退到域本身
//  6. 结果进缓存（成功 30s / 失败 5s）
func (r *Resolver) LookupMX(ctx context.Context, domain string) ([]MXHost, error) {
	domain = strings.TrimSuffix(strings.TrimSpace(strings.ToLower(domain)), ".")
	if domain == "" {
		return nil, errors.New("MX 查询域为空")
	}
	if hosts, ok := lookupBuiltinMX(domain); ok {
		return hosts, nil
	}
	if hosts, ok := mxCacheGet(domain); ok {
		return hosts, nil
	}
	mxs, err := r.r.LookupMX(ctx, domain)
	if err != nil {
		mxCachePut(domain, nil, time.Duration(mxCacheFailTTL))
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
	mxCachePut(domain, out, time.Duration(mxCacheSuccessTTL))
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

// ── 内置 MX 表与结果缓存（对齐原版 MX解析 的 _内置 / _后缀规则 / _缓存）──

// lookupBuiltinMX 先查精确域名表，再按后缀规则匹配。
func lookupBuiltinMX(domain string) ([]MXHost, bool) {
	if hosts, ok := builtinMX[domain]; ok {
		return hostsToMX(hosts), true
	}
	for _, rule := range mxSuffixRules {
		if strings.HasSuffix(domain, rule.Suffix) {
			return hostsToMX(rule.Hosts), true
		}
	}
	return nil, false
}

// hostsToMX 把主机名列表转成带优先级的 MXHost（顺序即优先级）。
func hostsToMX(hosts []string) []MXHost {
	out := make([]MXHost, 0, len(hosts))
	for i, h := range hosts {
		h = strings.TrimSuffix(strings.TrimSpace(h), ".")
		if h == "" {
			continue
		}
		out = append(out, MXHost{Host: h, Pref: uint16(i)})
	}
	return out
}

type mxCacheEntry struct {
	hosts  []MXHost
	expire time.Time
}

var mxCache = struct {
	mu sync.RWMutex
	m  map[string]mxCacheEntry
}{m: map[string]mxCacheEntry{}}

func mxCacheGet(domain string) ([]MXHost, bool) {
	mxCache.mu.RLock()
	e, ok := mxCache.m[domain]
	mxCache.mu.RUnlock()
	if !ok || time.Now().After(e.expire) {
		return nil, false
	}
	if len(e.hosts) == 0 {
		// 失败的缓存命中：仍然视为失败，交给上层重试逻辑
		return nil, false
	}
	out := make([]MXHost, len(e.hosts))
	copy(out, e.hosts)
	return out, true
}

func mxCachePut(domain string, hosts []MXHost, ttl time.Duration) {
	if domain == "" || ttl <= 0 {
		return
	}
	cp := make([]MXHost, len(hosts))
	copy(cp, hosts)
	mxCache.mu.Lock()
	mxCache.m[domain] = mxCacheEntry{hosts: cp, expire: time.Now().Add(ttl)}
	mxCache.mu.Unlock()
}
