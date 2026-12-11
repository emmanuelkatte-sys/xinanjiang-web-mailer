package deliver

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	utls "github.com/refraction-networking/utls"
)

// ProfileLabels 是界面上“指纹档位”的取值。
var ProfileLabels = []string{
	"随机", "Chrome", "Firefox", "Safari", "Edge", "iOS", "Android_11_OkHttp", "Chrome_PQ", "Go",
}

func profileID(label string) utls.ClientHelloID {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "chrome":
		return utls.HelloChrome_Auto
	case "chrome_pq":
		return utls.HelloChrome_120_PQ
	case "firefox":
		return utls.HelloFirefox_Auto
	case "safari":
		return utls.HelloSafari_Auto
	case "edge":
		return utls.HelloEdge_Auto
	case "ios":
		return utls.HelloIOS_Auto
	case "android_11_okhttp", "android":
		return utls.HelloAndroid_11_OkHttp
	case "go", "golang":
		return utls.HelloGolang
	default: // 随机
		pool := []utls.ClientHelloID{
			utls.HelloChrome_Auto,
			utls.HelloFirefox_Auto,
			utls.HelloSafari_Auto,
			utls.HelloEdge_Auto,
			utls.HelloIOS_Auto,
		}
		return pool[randInt(len(pool))]
	}
}

// TLSConfig 是一次 TLS 握手的参数。
type TLSConfig struct {
	ServerName string        // SNI
	Profile    string        // ProfileLabels 之一
	Insecure   bool          // 跳过证书校验（直投 MX 时通常为 true）
	MinVersion uint16        // 0 时取 TLS1.2
	Timeout    time.Duration // 握手超时
}

// TLSSession 是握手结果与指纹。
type TLSSession struct {
	Conn       *utls.UConn
	Profile    string
	ClientID   string
	JA3        string
	Version    string
	CipherSuit string
}

// HandshakeConn 在既有的 net.Conn 上完成 uTLS 握手并导出 JA3。
//
// GREASE 由 uTLS 自动注入，所以同一档位每次的 JA3 可能不同——与真实浏览器一致。
func HandshakeConn(ctx context.Context, raw net.Conn, cfg TLSConfig) (*TLSSession, error) {
	label := cfg.Profile
	if strings.TrimSpace(label) == "" {
		label = "随机"
	}
	id := profileID(label)

	minV := cfg.MinVersion
	if minV == 0 {
		minV = utls.VersionTLS12
	}
	tcfg := &utls.Config{
		ServerName:         cfg.ServerName,
		InsecureSkipVerify: cfg.Insecure,
		MinVersion:         minV,
	}
	u := utls.UClient(raw, tcfg, id)
	if err := u.BuildHandshakeState(); err != nil {
		return nil, fmt.Errorf("构建 ClientHello 失败：%w", err)
	}
	ja3 := JA3FromClientHello(u.HandshakeState.Hello.Raw)

	if cfg.Timeout > 0 {
		_ = u.SetDeadline(time.Now().Add(cfg.Timeout))
	}
	hctx := ctx
	if cfg.Timeout > 0 {
		var cancel context.CancelFunc
		hctx, cancel = context.WithTimeout(ctx, cfg.Timeout)
		defer cancel()
	}
	if err := u.HandshakeContext(hctx); err != nil {
		return nil, fmt.Errorf("TLS 握手失败：%w", err)
	}
	st := u.ConnectionState()
	return &TLSSession{
		Conn:       u,
		Profile:    label,
		ClientID:   id.Str(),
		JA3:        ja3,
		Version:    TLSVersionName(st.Version),
		CipherSuit: tls.CipherSuiteName(st.CipherSuite),
	}, nil
}

// TLSVersionName 把版本号转成可读名。
func TLSVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLS1.3"
	case tls.VersionTLS12:
		return "TLS1.2"
	case tls.VersionTLS11:
		return "TLS1.1"
	case tls.VersionTLS10:
		return "TLS1.0"
	default:
		return "0x" + strconv.FormatUint(uint64(v), 16)
	}
}

// JA3FromClientHello 从序列化后的 ClientHello 计算 JA3 指纹（md5）。
//
// raw 为 TLS 握手层字节（含 4 字节握手头）。
func JA3FromClientHello(raw []byte) string {
	parts, ok := ja3Fields(raw)
	if !ok {
		return ""
	}
	sum := md5.Sum([]byte(strings.Join(parts, ",")))
	return hex.EncodeToString(sum[:])
}

// JA3Raw 返回未哈希的 JA3 原文，便于排查。
func JA3Raw(raw []byte) string {
	parts, ok := ja3Fields(raw)
	if !ok {
		return ""
	}
	return strings.Join(parts, ",")
}

// ja3Fields 解析 ClientHello 的五个 JA3 字段。
func ja3Fields(raw []byte) ([]string, bool) {
	if len(raw) < 4 {
		return nil, false
	}
	b := raw[4:] // 去掉 handshake header（type + 3 字节长度）
	if len(b) < 2+32+1 {
		return nil, false
	}
	legacy := binary.BigEndian.Uint16(b[0:2])
	p := 2 + 32

	sidLen := int(b[p])
	p += 1 + sidLen
	if p+2 > len(b) {
		return nil, false
	}
	csLen := int(binary.BigEndian.Uint16(b[p : p+2]))
	p += 2
	if p+csLen > len(b) {
		return nil, false
	}
	cs := b[p : p+csLen]
	p += csLen

	if p >= len(b) {
		return nil, false
	}
	compLen := int(b[p])
	p += 1 + compLen
	if p+2 > len(b) {
		return nil, false
	}
	extTotal := int(binary.BigEndian.Uint16(b[p : p+2]))
	p += 2
	if p+extTotal > len(b) {
		extTotal = len(b) - p
	}
	exts := b[p : p+extTotal]

	var extIDs, curves, points []string
	for i := 0; i+4 <= len(exts); {
		typ := binary.BigEndian.Uint16(exts[i : i+2])
		l := int(binary.BigEndian.Uint16(exts[i+2 : i+4]))
		i += 4
		if i+l > len(exts) {
			break
		}
		data := exts[i : i+l]
		i += l
		extIDs = append(extIDs, strconv.Itoa(int(typ)))

		switch typ {
		case 10: // supported_groups
			if len(data) >= 2 {
				n := int(binary.BigEndian.Uint16(data[0:2]))
				for j := 2; j+2 <= len(data) && j < 2+n; j += 2 {
					curves = append(curves, strconv.Itoa(int(binary.BigEndian.Uint16(data[j:j+2]))))
				}
			}
		case 11: // ec_point_formats
			if len(data) >= 1 {
				n := int(data[0])
				for j := 1; j <= n && j < len(data); j++ {
					points = append(points, strconv.Itoa(int(data[j])))
				}
			}
		}
	}

	var ciphers []string
	for i := 0; i+2 <= len(cs); i += 2 {
		ciphers = append(ciphers, strconv.Itoa(int(binary.BigEndian.Uint16(cs[i:i+2]))))
	}

	return []string{
		strconv.Itoa(int(legacy)),
		strings.Join(ciphers, "-"),
		strings.Join(extIDs, "-"),
		strings.Join(curves, "-"),
		strings.Join(points, "-"),
	}, true
}

// ── 运行时自签证书 ──

// CertSource 按需生成/复用自签证书。
//
// PerConn=true 时每次连接重新签发（对应界面的“每次连接重取证书”），
// 否则缓存同一张证书直到进程退出。
type CertSource struct {
	PerConn bool
	CN      string

	mu   sync.Mutex
	cert *tls.Certificate
}

// Get 返回证书。
func (s *CertSource) Get() (tls.Certificate, error) {
	cn := s.CN
	if cn == "" {
		cn = "localhost"
	}
	if s.PerConn {
		return GenerateSelfSigned(cn)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cert != nil {
		return *s.cert, nil
	}
	c, err := GenerateSelfSigned(cn)
	if err != nil {
		return tls.Certificate{}, err
	}
	s.cert = &c
	return c, nil
}

// GenerateSelfSigned 生成一张 ECDSA P-256 自签证书。
func GenerateSelfSigned(cn string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("生成私钥失败：%w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("生成序列号失败：%w", err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"Local SMTP Frontend"}},
		NotBefore:             now.Add(-24 * time.Hour),
		NotAfter:              now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{cn},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("签发证书失败：%w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: tmpl}, nil
}
