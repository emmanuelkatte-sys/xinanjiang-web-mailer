// Command devmocksmtp 是本地调试用的极简 SMTP 中继。
//
// 用途：在没有真实邮局的情况下，验证「Web → 调度 → 投递 → 落盘」整条链路。
// 它不是生产组件；收到的每封信会写到 -out 目录（默认 mails/），便于人工检查头与正文。
//
// 用法：
//
//	go run ./cmd/devmocksmtp -addr 127.0.0.1:2525 -out mails
//	go run ./cmd/devmocksmtp -addr 127.0.0.1:2525 -reject 550   // 模拟地址不存在
package main

import (
	"bufio"
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/deliver"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:2525", "监听地址")
	out := flag.String("out", "mails", "收到的邮件落盘目录")
	reject := flag.Int("reject", 0, "对所有 RCPT 返回该 5xx 码（0=正常接收）")
	tlsOn := flag.Bool("starttls", true, "是否声明并支持 STARTTLS（自签证书）")
	flag.Parse()

	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatalf("创建输出目录失败: %v", err)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("监听失败: %v", err)
	}
	log.Printf("mock SMTP 已启动 %s，邮件写入 %s，reject=%d，starttls=%v", ln.Addr(), *out, *reject, *tlsOn)
	fmt.Printf("MOCK LISTEN %s\n", ln.Addr())

	var seq atomic.Int64
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go handle(c, *out, *reject, *tlsOn, &seq)
	}
}

func handle(c net.Conn, outDir string, reject int, tlsOn bool, seq *atomic.Int64) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(120 * time.Second))

	var cert tls.Certificate
	if tlsOn {
		var err error
		cert, err = deliver.GenerateSelfSigned("localhost")
		if err != nil {
			return
		}
	}

	r := bufio.NewReader(c)
	write := func(s string) { _, _ = c.Write([]byte(s)) }
	write("220 devmocksmtp ESMTP\r\n")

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
			write("250-devmocksmtp\r\n")
			if tlsOn && !inTLS {
				write("250-STARTTLS\r\n")
			}
			write("250-SIZE 26214400\r\n250-8BITMIME\r\n250 AUTH PLAIN LOGIN\r\n")
		case strings.HasPrefix(up, "HELO"):
			write("250 devmocksmtp\r\n")
		case up == "STARTTLS" && tlsOn && !inTLS:
			write("220 2.0.0 Ready to start TLS\r\n")
			tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
			if err := tc.Handshake(); err != nil {
				log.Printf("STARTTLS 握手失败: %v", err)
				return
			}
			c = tc
			r = bufio.NewReader(c)
			write = func(s string) { _, _ = c.Write([]byte(s)) }
			inTLS = true
		case strings.HasPrefix(up, "AUTH"):
			write("235 2.7.0 Authentication successful\r\n")
		case strings.HasPrefix(up, "MAIL FROM"):
			write("250 2.1.0 Ok\r\n")
		case strings.HasPrefix(up, "RCPT TO"):
			if reject >= 500 {
				write(fmt.Sprintf("%d 5.1.1 No such user here\r\n", reject))
				continue
			}
			write("250 2.1.5 Ok\r\n")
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
			n := seq.Add(1)
			name := filepath.Join(outDir, fmt.Sprintf("%03d-%s.eml", n, time.Now().Format("150405")))
			if err := os.WriteFile(name, []byte(body.String()), 0o644); err != nil {
				log.Printf("写入失败: %v", err)
				write("451 4.3.0 Local error\r\n")
				continue
			}
			log.Printf("收到第 %d 封（%d 字节）→ %s", n, body.Len(), name)
			write("250 2.0.0 Ok: queued as " + strconv.FormatInt(n, 10) + "\r\n")
		case up == "RSET" || up == "NOOP":
			write("250 2.0.0 Ok\r\n")
		case up == "QUIT":
			write("221 2.0.0 Bye\r\n")
			return
		default:
			write("250 2.0.0 Ok\r\n")
		}
	}
}
