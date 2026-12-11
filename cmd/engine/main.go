// Command engine 是投递引擎。
//
// 参数语义与反编译报告表 9 完全对齐（名称、默认值、行为）。
// 进程内不做任何业务编排：配置由 engine.json 传入，结果通过 SMTP 收码回传。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/deliver"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/engine"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/probe"
)

func main() {
	listen := flag.String("listen", "", "本地监听（:0=系统选端口，打印 LISTEN <port>）")
	configPath := flag.String("config", "", "引擎配置 engine.json 路径（本 Web 版新增）")
	hammer := flag.Int("hammer", 0, "连续连 N 次真 MX 看码/JA3/量子")
	direct := flag.Bool("direct", false, "hammer 时不走代理，直连（隔离测 sidecar 自身耗时）")
	caps := flag.String("caps", "", "经代理连 MX，打印原始 EHLO 能力（看有没有 STARTTLS）")
	jpcheck := flag.Bool("jpcheck", false, "逐个日本域名经代理测 STARTTLS 支持")
	hostsfile := flag.String("hostsfile", "", "批量测文件里每行一个 MX 主机的 STARTTLS（并发）")
	quantumtest := flag.String("quantumtest", "", "批量测文件里每行一个 MX 主机的量子TLS支持（并发）")
	selftest := flag.Bool("selftest", false, "内置 mock SMTP 端到端自测")
	proxy := flag.String("proxy", "", "测试用 SOCKS5 代理 (user:pass@host:port)")
	dns := flag.String("dns", "", "自定义 DNS 服务器（如 8.8.8.8:53）")
	profileFlag := flag.String("profile", "随机", "uTLS 指纹档位：随机/Chrome/Firefox/Safari/Edge/iOS/Android_11_OkHttp/Chrome_PQ/Go")
	conc := flag.Int("concurrency", 32, "探测并发上限")
	timeoutS := flag.Int("timeout", 20, "连接/读写超时秒")
	jsonOut := flag.Bool("json", false, "探测结果以 JSON 输出")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	opt := probe.Options{
		DNS:     *dns,
		Proxy:   *proxy,
		Profile: *profileFlag,
		Timeout: time.Duration(*timeoutS) * time.Second,
	}

	switch {
	case *listen != "":
		runListen(ctx, *listen, *configPath)
	case *hammer > 0:
		target := *caps
		if target == "" {
			target = *dns
		}
		runHammer(ctx, *hammer, target, *proxy, *direct, opt)
	case *selftest:
		os.Exit(runSelfTest())
	case *caps != "":
		it := probe.Caps(ctx, *caps, opt)
		printItems([]probe.Item{it}, *jsonOut)
	case *jpcheck:
		printItems(probe.JPCheck(ctx, opt), *jsonOut)
	case *hostsfile != "":
		hosts := readLines(*hostsfile)
		items := probe.RunBatch(ctx, hosts, *conc, func(c context.Context, h string) probe.Item {
			return probe.StartTLS(c, h, opt)
		})
		printItems(items, *jsonOut)
	case *quantumtest != "":
		hosts := readLines(*quantumtest)
		items := probe.RunBatch(ctx, hosts, *conc, func(c context.Context, h string) probe.Item {
			return probe.QuantumTest(c, h, opt)
		})
		printItems(items, *jsonOut)
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `用法（参数与样本一致）：
  engine -listen 127.0.0.1:0 [-config engine.json]
  engine -hammer 10 [-proxy user:pass@host:port] [-direct]
  engine -selftest
  engine -caps mx.example.com [-proxy ...] [-dns 8.8.8.8:53]
  engine -jpcheck [-proxy ...]
  engine -hostsfile hosts.txt [-concurrency 32]
  engine -quantumtest hosts.txt [-concurrency 32]
附加：-profile <档位> -timeout <秒> -json
`)
}

// runListen 是 sidecar 主模式。
func runListen(ctx context.Context, addr, configPath string) {
	cfg := engine.Default()
	if configPath != "" {
		loaded, err := engine.Load(configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取配置失败: %v\n", err)
			os.Exit(2)
		}
		cfg = loaded
	}
	fe := engine.NewFrontend(cfg)
	if err := fe.Listen(ctx, addr, nil); err != nil {
		fmt.Fprintf(os.Stderr, "监听失败: %v\n", err)
		os.Exit(1)
	}
}

// runHammer 对单目标连测 N 次，输出状态码 / JA3 / 量子协商。
func runHammer(ctx context.Context, n int, target, proxyStr string, directMode bool, opt probe.Options) {
	if target == "" {
		fmt.Fprintf(os.Stderr, "hammer 需要目标：用 -caps <host> 指定\n")
		os.Exit(2)
	}
	if directMode {
		opt.Proxy = ""
		proxyStr = ""
	}
	fmt.Printf("hammer %s x%d proxy=%q dns=%q profile=%s\n", target, n, proxyStr, opt.DNS, opt.Profile)
	ok, fail := 0, 0
	for i := 0; i < n; i++ {
		it := probe.StartTLS(ctx, target, opt)
		status := "FAIL"
		if it.OK {
			status = "OK"
			ok++
		} else {
			fail++
		}
		fmt.Printf("#%02d %s code=%d tls=%s ja3=%s quantum=%v elapsed=%dms err=%s\n",
			i+1, status, it.Code, orDash(it.TLSVersion), orDash(it.JA3), it.Quantum, it.ElapsedMS, it.Error)
	}
	fmt.Printf("汇总：成功 %d / 失败 %d\n", ok, fail)
}

func readLines(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "打开文件失败: %v\n", err)
		os.Exit(2)
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out
}

func printJSON(items []probe.Item) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(items)
}

func printItems(items []probe.Item, asJSON bool) {
	if asJSON {
		printJSON(items)
		return
	}
	fmt.Printf("%-34s %-30s %-16s %-4s %-4s %-8s %-34s %-6s %s\n",
		"host", "mx", "ip", "ok", "code", "tls", "ja3", "quantum", "error")
	for _, it := range items {
		fmt.Printf("%-34s %-30s %-16s %-4v %-4d %-8s %-34s %-6v %s\n",
			trunc(it.Host, 34), trunc(it.MX, 30), trunc(it.IP, 16), it.OK, it.Code,
			orDash(it.TLSVersion), trunc(it.JA3, 34), it.Quantum, it.Error)
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

// 保证 config 包在本文件被引用（模式常量供 future 使用）。
var _ = config.ModeExpress
var _ = deliver.StageDone
