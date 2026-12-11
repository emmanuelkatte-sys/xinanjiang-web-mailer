package queue

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// LocalFrontend 是 worker 侧对引擎本地 SMTP 前端的客户端。
//
// 它只做四件事：连回环端口、EHLO、MAIL/RCPT、DATA，然后读回对端状态码。
// 规避层（HELO 轮换、TLS 指纹、DKIM、头掩码）全部发生在引擎内部。
type LocalFrontend struct {
	port    int
	timeout time.Duration
}

// NewLocalFrontend 指向本地端口。
func NewLocalFrontend(port int, timeout time.Duration) *LocalFrontend {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &LocalFrontend{port: port, timeout: timeout}
}

// LocalResult 是前端返回的结果。
type LocalResult struct {
	Code  int
	Reply string
}

// Send 把完整邮件交给本地前端。
func (f *LocalFrontend) Send(from string, rcpts []string, body []byte) (LocalResult, error) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(f.port))
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return LocalResult{}, fmt.Errorf("连接本地引擎失败：%w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(f.timeout))

	s := &localSession{conn: conn, r: bufio.NewReaderSize(conn, 8192)}
	if code, _, err := s.read(); err != nil || code != 220 {
		return LocalResult{}, fmt.Errorf("本地引擎问候异常（%d）：%v", code, err)
	}
	if code, reply, err := s.cmd("EHLO worker.local"); err != nil || code != 250 {
		return LocalResult{}, fmt.Errorf("本地引擎 EHLO 失败（%d %s）：%v", code, reply, err)
	}
	if code, reply, err := s.cmd("MAIL FROM:<" + from + ">"); err != nil || code != 250 {
		return LocalResult{Code: code, Reply: reply}, nil
	}
	for _, rcpt := range rcpts {
		code, reply, err := s.cmd("RCPT TO:<" + rcpt + ">")
		if err != nil {
			return LocalResult{}, err
		}
		if code != 250 && code != 251 {
			return LocalResult{Code: code, Reply: reply}, nil
		}
	}
	code, reply, err := s.cmd("DATA")
	if err != nil {
		return LocalResult{}, err
	}
	if code != 354 {
		return LocalResult{Code: code, Reply: reply}, nil
	}
	if err := writeData(conn, body); err != nil {
		return LocalResult{}, err
	}
	code, reply, err = s.read()
	if err != nil {
		return LocalResult{}, err
	}
	_, _, _ = s.cmd("QUIT")
	return LocalResult{Code: code, Reply: reply}, nil
}

type localSession struct {
	conn net.Conn
	r    *bufio.Reader
}

func (s *localSession) read() (int, string, error) {
	var lines []string
	for {
		line, err := s.r.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && len(lines) == 0 {
				return 0, "", err
			}
			if len(lines) == 0 {
				return 0, "", err
			}
			break
		}
		line = strings.TrimRight(line, "\r\n")
		lines = append(lines, line)
		if len(line) < 4 || line[3] != '-' {
			break
		}
	}
	last := lines[len(lines)-1]
	if len(last) < 3 {
		return 0, strings.Join(lines, "\n"), fmt.Errorf("响应不可解析")
	}
	code, _ := strconv.Atoi(last[:3])
	text := ""
	if len(last) > 4 {
		text = last[4:]
	}
	if len(lines) > 1 {
		var b strings.Builder
		for _, l := range lines {
			if len(l) > 4 {
				b.WriteString(l[4:])
			}
			b.WriteString("\n")
		}
		text = strings.TrimRight(b.String(), "\n")
	}
	return code, text, nil
}

func (s *localSession) cmd(line string) (int, string, error) {
	if _, err := io.WriteString(s.conn, line+"\r\n"); err != nil {
		return 0, "", err
	}
	return s.read()
}

func writeData(w io.Writer, msg []byte) error {
	body := strings.ReplaceAll(string(msg), "\r\n", "\n")
	var b strings.Builder
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, ".") {
			b.WriteString(".")
		}
		b.WriteString(line)
		b.WriteString("\r\n")
	}
	b.WriteString(".\r\n")
	_, err := io.WriteString(w, b.String())
	return err
}
