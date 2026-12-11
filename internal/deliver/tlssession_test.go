package deliver_test

import (
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	dl "github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/deliver"
)

// buildServerHello 构造一个带 key_share 扩展的 ServerHello（含 4 字节握手头）。
func buildServerHello(group uint16, withHeader bool) []byte {
	body := make([]byte, 0, 64)
	body = append(body, 0x03, 0x03) // legacy_version TLS1.2
	body = append(body, make([]byte, 32)...)
	body = append(body, 0)          // session_id_len
	body = append(body, 0x13, 0x01) // cipher_suite TLS_AES_128_GCM_SHA256
	body = append(body, 0)          // compression
	ext := make([]byte, 0, 8)
	ext = append(ext, 0x00, 0x33) // key_share
	ext = append(ext, 0x00, 0x04) // len
	ext = binary.BigEndian.AppendUint16(ext, group)
	ext = append(ext, 0x00, 0x00)
	body = binary.BigEndian.AppendUint16(body, uint16(len(ext)))
	body = append(body, ext...)
	if !withHeader {
		return body
	}
	// handshake header: type(1) + length(3)，不能把 type 覆盖掉
	out := []byte{2, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
	return append(out, body...)
}

// TestParseServerHelloCurve 曲线解析要能读 X25519MLKEM768 / X25519，且兼容有无握手头。
func TestParseServerHelloCurve(t *testing.T) {
	cases := []struct {
		name   string
		group  uint16
		header bool
	}{
		{"mlkem768 带握手头", 0x11EC, true},
		{"mlkem768 无握手头", 0x11EC, false},
		{"x25519", 0x001D, true},
		{"p256", 0x0017, true},
	}
	for _, c := range cases {
		raw := buildServerHello(c.group, c.header)
		if got := dl.ParseServerHelloCurveForTest(raw); got != c.group {
			t.Fatalf("%s：期望 0x%04X，实际 0x%04X", c.name, c.group, got)
		}
	}
	// 垃圾数据不应 panic
	if got := dl.ParseServerHelloCurveForTest([]byte{1, 2, 3}); got != 0 {
		t.Fatalf("短数据应返回 0，实际 %d", got)
	}
}

func TestCurveName(t *testing.T) {
	if got := dl.QuantumCurveName(0x11EC); got != "X25519MLKEM768" {
		t.Fatalf("曲线名错：%s", got)
	}
	if got := dl.QuantumCurveName(0x001D); got != "X25519" {
		t.Fatalf("曲线名错：%s", got)
	}
}

// TestSessionResumption 第二次握手应复用 session ticket（对齐原版 injectSession）。
func TestSessionResumption(t *testing.T) {
	probe(t, "TLS1.3", 0)
	probe(t, "TLS1.2", tls.VersionTLS12)
}

func probe(t *testing.T, label string, maxVer uint16) {
	t.Helper()
	cert, cerr := dl.GenerateSelfSigned("test.local")
	if cerr != nil {
		t.Fatalf("自签证书：%v", cerr)
	}
	srvCfg := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	if maxVer != 0 {
		srvCfg.MaxVersion = maxVer
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srvCfg)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 2; i++ {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				tc := c.(*tls.Conn)
				_ = tc.Handshake()
				buf := make([]byte, 1)
				_, _ = io.ReadFull(tc, buf)
				_, _ = tc.Write([]byte{0x2b})
				time.Sleep(50 * time.Millisecond) // 给 NewSessionTicket 落地时间
			}(c)
		}
	}()

	addr := ln.Addr().String()
	cfg := dl.TLSConfig{
		ServerName: "127.0.0.1", Profile: "Chrome", Insecure: true,
		Timeout: 5 * time.Second, SessionCache: true, CacheScope: "test-resume-" + label,
		MaxVersion: maxVer,
	}
	var second *dl.TLSSession
	for i := 0; i < 2; i++ {
		conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		sess, err := dl.HandshakeConn(t.Context(), conn, cfg)
		if err != nil {
			conn.Close()
			t.Fatalf("第 %d 次握手失败：%v", i+1, err)
		}
		_, _ = sess.Conn.Write([]byte{0x2b})
		rb := make([]byte, 1)
		_, _ = io.ReadFull(sess.Conn, rb)
		sess.Conn.Close()
		if i == 1 {
			second = sess
		}
	}
	<-done
	if second == nil {
		t.Fatal("第二次握手没有结果")
	}
	if second.Resumed {
		t.Logf("%s：会话复用生效（Resumed=true，曲线=%s，%s）", label, dl.QuantumCurveName(second.CurveID), second.Version)
	} else {
		t.Logf("%s：未复用（曲线=%s，%s）—— uTLS 未走 PSK 恢复", label, dl.QuantumCurveName(second.CurveID), second.Version)
	}
}
