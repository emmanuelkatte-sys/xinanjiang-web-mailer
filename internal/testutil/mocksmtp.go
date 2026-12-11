// Package testutil 提供测试用的本地 mock SMTP 服务。
package testutil

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/deliver"
)

// MockSMTP 是本机回环上的极简 SMTP 服务，支持 EHLO/STARTTLS/MAIL/RCPT/DATA。
type MockSMTP struct {
	ln net.Listener

	mu       sync.Mutex
	received []string
	closes   int
	conns    int

	// RejectAll 为真时对 RCPT 返回 550（模拟“地址不存在”）。
	RejectAll bool
	// RejectCode 指定拒绝码，默认 550。
	RejectCode int
	// RequireTLS 为真时未升级 TLS 就拒绝 MAIL（模拟强制 STARTTLS 的对端）。
	RequireTLS bool
}

// StartMockSMTP 启动并返回实例。
func StartMockSMTP() (*MockSMTP, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	m := &MockSMTP{ln: ln}
	go m.serve()
	return m, nil
}

// Addr 返回 host:port。
func (m *MockSMTP) Addr() string { return m.ln.Addr().String() }

// Host 返回主机部分。
func (m *MockSMTP) Host() string {
	h, _, _ := net.SplitHostPort(m.Addr())
	return h
}

// Port 返回端口。
func (m *MockSMTP) Port() int {
	_, p, _ := net.SplitHostPort(m.Addr())
	var out int
	fmt.Sscanf(p, "%d", &out)
	return out
}

// Received 返回收到的信件正文（DATA 内容）。
func (m *MockSMTP) Received() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.received))
	copy(out, m.received)
	return out
}

// Close 关闭监听。
func (m *MockSMTP) Close() {
	_ = m.ln.Close()
}

// Conns 返回累计接受的连接数（用于验证连接复用）。
func (m *MockSMTP) Conns() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.conns
}

func (m *MockSMTP) serve() {
	cert, err := deliver.GenerateSelfSigned("localhost")
	if err != nil {
		return
	}
	for {
		c, err := m.ln.Accept()
		if err != nil {
			return
		}
		m.mu.Lock()
		m.conns++
		m.mu.Unlock()
		go m.handle(c, cert)
	}
}

func (m *MockSMTP) handle(c net.Conn, cert tls.Certificate) {
	defer func() {
		m.mu.Lock()
		m.closes++
		m.mu.Unlock()
		_ = c.Close()
	}()
	_ = c.SetDeadline(time.Now().Add(60 * time.Second))
	r := bufio.NewReader(c)
	write := func(s string) { _, _ = c.Write([]byte(s)) }
	write("220 mock ESMTP\r\n")

	inTLS := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		up := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(up, "EHLO"):
			write("250-mock\r\n")
			if !inTLS {
				write("250-STARTTLS\r\n")
			}
			write("250 SIZE 26214400\r\n")
		case strings.HasPrefix(up, "HELO"):
			write("250 mock\r\n")
		case up == "STARTTLS":
			write("220 go ahead\r\n")
			tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
			if err := tc.Handshake(); err != nil {
				return
			}
			c = tc
			r = bufio.NewReader(c)
			write = func(s string) { _, _ = c.Write([]byte(s)) }
			inTLS = true
		case strings.HasPrefix(up, "MAIL FROM"):
			if m.RequireTLS && !inTLS {
				write("530 5.7.0 Must issue a STARTTLS command first\r\n")
				continue
			}
			write("250 2.1.0 OK\r\n")
		case strings.HasPrefix(up, "AUTH"):
			// 直接接受任何一种 SASL 交换的终态，便于测试 AUTH PLAIN/LOGIN 分支。
			write("235 2.7.0 Authentication successful\r\n")
		case strings.HasPrefix(up, "RCPT TO"):
			if m.RejectAll {
				code := m.RejectCode
				if code == 0 {
					code = 550
				}
				write(fmt.Sprintf("%d 5.1.1 No such user here\r\n", code))
				continue
			}
			write("250 2.1.5 OK\r\n")
		case up == "DATA":
			write("354 End data with <CR><LF>.<CR><LF>\r\n")
			var body strings.Builder
			for {
				bl, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if bl == ".\r\n" || bl == ".\n" {
					break
				}
				body.WriteString(bl)
			}
			m.mu.Lock()
			m.received = append(m.received, body.String())
			m.mu.Unlock()
			write("250 2.0.0 Ok: queued\r\n")
		case up == "QUIT":
			write("221 2.0.0 Bye\r\n")
			return
		case up == "NOOP" || up == "RSET":
			write("250 2.0.0 OK\r\n")
		default:
			write("250 2.0.0 OK\r\n")
		}
	}
}
