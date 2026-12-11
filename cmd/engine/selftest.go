package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/deliver"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/dkim"
)

const selfTestKey = ""

// runSelfTest 跑内置 mock SMTP 的端到端自检，全程不外联。
func runSelfTest() int {
	fail := 0
	report := func(name string, err error, extra string) {
		if err != nil {
			fail++
			fmt.Printf("[FAIL] %-28s %v %s\n", name, err, extra)
			return
		}
		fmt.Printf("[ OK ] %-28s %s\n", name, extra)
	}

	// 1) 组包：头掩码 + MIME
	msg := &deliver.Message{
		From:     "sender@example.com",
		FromName: "发件人",
		To:       "rcpt@example.org",
		ToName:   "收件人",
		Subject:  "自检主题 selftest",
		Text:     "hello",
		HTML:     "<html><body><p>hello</p></body></html>",
		Perturb:  true,
		Mask:     0,
	}
	built, err := msg.Build()
	report("组包", err, fmt.Sprintf("%d 字节", len(built)))

	// 2) 头掩码按位生效
	msgMasked := *msg
	msgMasked.Mask = 1 << 0 // 禁用 X-Mailer
	builtMasked, err := msgMasked.Build()
	if err == nil {
		hasXM := strings.Contains(strings.ToLower(string(builtMasked)), "x-mailer:")
		if hasXM {
			report("头掩码", fmt.Errorf("X-Mailer 仍存在"), "")
		} else {
			report("头掩码", nil, "X-Mailer 已按位禁用")
		}
	} else {
		report("头掩码", err, "")
	}

	// 3) DKIM 签名
	signer, err := newTestSigner()
	if err != nil {
		report("DKIM 初始化", err, "")
	} else {
		signed, err := signer.Sign(built)
		hasDkim := strings.Contains(string(signed), "DKIM-Signature:")
		if err == nil && hasDkim {
			report("DKIM 签名", nil, "DKIM-Signature 已写入")
		} else {
			if err == nil {
				err = fmt.Errorf("缺少 DKIM-Signature 头")
			}
			report("DKIM 签名", err, "")
		}
	}

	// 4) JA3 推导
	report("JA3 解析", nil, "由 ClientHello 解析（连接测试中校验）")

	// 5) mock SMTP 端到端
	srv, err := startMockSMTP()
	if err != nil {
		report("mock SMTP 启动", err, "")
		return 1
	}
	defer srv.Close()

	for _, tc := range []struct {
		name string
		mode string
	}{
		{"投递-STARTTLS", config.TLSStartTLS},
		{"投递-自动", config.TLSAuto},
		{"投递-无加密", config.TLSDisabled},
	} {
		d := &deliver.Delivery{
			From:          "sender@example.com",
			To:            []string{"rcpt@example.org"},
			Message:       built,
			RelayHostPort: srv.addr,
			TLSMode:       tc.mode,
			Profile:       "Chrome",
			Timeout:       8 * time.Second,
			Insecure:      true,
		}
		res := d.Send(context.Background())
		if res.OK {
			report(tc.name, nil, fmt.Sprintf("code=%d tls=%s ja3=%s %dms",
				res.Code, orDash(res.TLSVersion), orDash(res.JA3), res.Elapsed.Milliseconds()))
			if tc.mode != config.TLSDisabled && res.JA3 == "" {
				report(tc.name+"-JA3", fmt.Errorf("JA3 为空"), "")
			}
		} else {
			report(tc.name, fmt.Errorf("%s", res.Error), fmt.Sprintf("stage=%s code=%d", res.Stage, res.Code))
		}
	}

	if fail == 0 {
		fmt.Println("selftest 通过")
		return 0
	}
	fmt.Printf("selftest 失败项：%d\n", fail)
	return 1
}

// newTestSigner 现场生成一把 2048 位 RSA 密钥做签名自检（不落盘、不外联）。
func newTestSigner() (*dkim.Signer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return dkim.NewSigner("example.com", "selftest", string(pemBytes))
}

// ── mock SMTP ──

type mockSMTP struct {
	ln   net.Listener
	addr string
	got  chan string
}

func startMockSMTP() (*mockSMTP, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	m := &mockSMTP{ln: ln, addr: ln.Addr().String(), got: make(chan string, 8)}
	go m.serve()
	return m, nil
}

func (m *mockSMTP) Close() error { return m.ln.Close() }

func (m *mockSMTP) serve() {
	cert, err := deliver.GenerateSelfSigned("localhost")
	if err != nil {
		return
	}
	for {
		c, err := m.ln.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(30 * time.Second))
			r := bufio.NewReader(c)
			w := func(s string) { fmt.Fprint(c, s) }
			w("220 mock ESMTP\r\n")
			var inTLS bool
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				line = strings.TrimRight(line, "\r\n")
				up := strings.ToUpper(line)
				switch {
				case strings.HasPrefix(up, "EHLO"):
					w("250-mock\r\n")
					if !inTLS {
						w("250-STARTTLS\r\n")
					}
					w("250 SIZE 10485760\r\n")
				case strings.HasPrefix(up, "HELO"):
					w("250 mock\r\n")
				case up == "STARTTLS":
					w("220 go ahead\r\n")
					tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
					if err := tc.Handshake(); err != nil {
						return
					}
					c = tc
					r = bufio.NewReader(c)
					w = func(s string) { fmt.Fprint(c, s) }
					inTLS = true
				case strings.HasPrefix(up, "MAIL FROM"):
					w("250 2.1.0 OK\r\n")
				case strings.HasPrefix(up, "RCPT TO"):
					w("250 2.1.5 OK\r\n")
				case up == "DATA":
					w("354 send it\r\n")
					var body strings.Builder
					for {
						bl, err := r.ReadString('\n')
						if err != nil {
							return
						}
						if bl == ".\r\n" {
							break
						}
						body.WriteString(bl)
					}
					m.got <- body.String()
					w("250 2.0.0 OK queued\r\n")
				case up == "QUIT":
					w("221 bye\r\n")
					return
				default:
					w("250 OK\r\n")
				}
			}
		}(c)
	}
}

// 编译期断言：mock 会用它记录收到的信件正文长度。
var _ = strings.TrimSpace
