// Package config 定义全局设置（对应报告表 11 的 33 项）与投递引擎的任务配置。
//
// 字段命名保持“一个中文设置项 ↔ 一个 Go 字段”，CHName() 返回界面上的中文原名，
// 便于和反编译报告逐项对照。
package config

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"strconv"
	"strings"
)

// 发件模式
const (
	ModePostOffice = "邮局"
	ModeExpress    = "特快"
)

// HELO 模式（报告四个取值）
const (
	HELOSpecified  = "指定域名"
	HELORandomReal = "随机真域名"
	HELORandomText = "随机文字域名"
	HELOFromFile   = "文件域名"
)

// TLS 策略
const (
	TLSDisabled = "无"
	TLSImplicit = "SSL"
	TLSStartTLS = "StartTLS"
	TLSAuto     = "自动"
)

// 收件人 / 任务状态
const (
	StatePending = "待发"
	StateSending = "发送中"
	StateOK      = "成功"
	StateFail    = "失败"
	StateNoSuch  = "不存在"

	TaskIdle    = "空闲"
	TaskRunning = "运行中"
	TaskPaused  = "已暂停"
	TaskStopped = "已停止"
	TaskDone    = "已完成"
	TaskFailed  = "失败"
)

// Settings 是完整设置集，字段与报告表 11 一一对应，末尾三项为 Web 化新增。
type Settings struct {
	// 并发与速率
	Concurrency           int `json:"concurrency"`
	PerAccountConcurrency int `json:"per_account_concurrency"`
	IntervalMS            int `json:"interval_ms"`

	// 容错
	Retries        int `json:"retries"`
	ConnectTimeout int `json:"connect_timeout_s"`
	FailThreshold  int `json:"fail_threshold"`

	// 发件人
	SenderName       string `json:"sender_name"`
	SenderUser       string `json:"sender_user"`
	SenderEmailFixed bool   `json:"sender_email_fixed"`
	SenderEmail      string `json:"sender_email"`

	// 回测
	BacktestEnabled bool   `json:"backtest_enabled"`
	BacktestEvery   int    `json:"backtest_every"`
	BacktestEmail   string `json:"backtest_email"`

	// 模式
	Mode string `json:"mode"`

	// 特快（代理改为引用 proxies 池，串仍保留为“单选”模式）
	FastProxyEnabled bool   `json:"fast_proxy_enabled"`
	FastProxy        string `json:"fast_proxy"`
	FastRotateEvery  int    `json:"fast_rotate_every"`
	FastDNS          string `json:"fast_dns"`

	// 特快 HELO
	FastHELO       bool   `json:"fast_helo"`
	FastHELOMode   string `json:"fast_helo_mode"`
	FastHELOValue  string `json:"fast_helo_value"`
	FastHELOFile   string `json:"fast_helo_file"`
	FastHELOSuffix string `json:"fast_helo_suffix"`

	// 特快加密
	FastTLS          string `json:"fast_tls"`
	FastDKIM         bool   `json:"fast_dkim"`
	FastDKIMWildcard bool   `json:"fast_dkim_wildcard"`

	// 邮件头开关位图，见 internal/header
	HeaderDisableMask int `json:"header_disable_mask"`

	// 新增（Web 化）
	HTMLPerturb bool   `json:"html_perturb"`
	UTLSProfile string `json:"utls_profile"`
	CertPerConn bool   `json:"cert_per_conn"`
}

// Default 返回合理初始值。报告明确默认值未固化在元数据中，此处按稳妥值设定。
func Default() Settings {
	return Settings{
		Concurrency:           20,
		PerAccountConcurrency: 3,
		IntervalMS:            200,
		Retries:               2,
		ConnectTimeout:        20,
		FailThreshold:         5,
		Mode:                  ModePostOffice,
		FastRotateEvery:       50,
		FastDNS:               "8.8.8.8:53",
		FastHELO:              true,
		FastHELOMode:          HELORandomReal,
		FastTLS:               TLSAuto,
		UTLSProfile:           "随机",
	}
}

// Validate 复刻原文启动校验，外加特快发件域与回测检查。
// 返回值按报告顺序排列，第一条即界面应弹出的提示。
// ApplyOriginalDefaults 强制对齐原版行为：这三项在原版里没有设置项，
// 属于实现细节，这里固定为原版语义，避免被旧数据或外部调用改坏。
//
//	HTML 指纹扰动：原版 HtmlFingerprintPerturber 无条件调用 → 恒开
//	指纹档位：原版无选择 → 随机
//	每次连接重取证书：原版 genSelfSigned 仅用于自检 → 不使用
func (s *Settings) ApplyOriginalDefaults() {
	s.HTMLPerturb = true
	s.UTLSProfile = "随机"
	s.CertPerConn = false
}

func (s Settings) Validate() error {
	if s.Concurrency <= 0 {
		return errors.New("请先填写并发线程数")
	}
	// 模式必须是两个合法枚举之一：否则投递通道无法确定（曾因脏值走到特快分支而空指针）。
	switch s.Mode {
	case ModePostOffice, ModeExpress:
	case "":
		return errors.New("发件模式为空，请在「设置」中选择 邮局 或 特快")
	default:
		return fmt.Errorf("发件模式取值非法：%q（应为 邮局 / 特快）", s.Mode)
	}
	if s.IntervalMS < 0 {
		return errors.New("间隔毫秒不能为负数")
	}
	if s.Retries < 0 {
		return errors.New("重试次数不能为负数")
	}
	if s.ConnectTimeout <= 0 {
		return errors.New("请先填写连接超时秒")
	}
	if s.Mode == ModeExpress {
		if err := s.validateExpressSender(); err != nil {
			return err
		}
	}
	if s.BacktestEnabled {
		if strings.TrimSpace(s.BacktestEmail) == "" {
			return errors.New("已开启回测，但未填写回测邮箱")
		}
		if _, err := mail.ParseAddress(s.BacktestEmail); err != nil {
			return fmt.Errorf("回测邮箱格式不正确：%s", s.BacktestEmail)
		}
		if s.BacktestEvery <= 0 {
			return errors.New("已开启回测，但未填写「每成功多少封回测」")
		}
	}
	return nil
}

// validateExpressSender 对应报告原文“特快模式需指定发件域”。
func (s Settings) validateExpressSender() error {
	if s.SenderEmailFixed && strings.TrimSpace(s.SenderEmail) != "" {
		if _, _, err := SplitEmail(s.SenderEmail); err != nil {
			return fmt.Errorf("固定发件邮箱格式不正确：%s", s.SenderEmail)
		}
		return nil
	}
	switch s.FastHELOMode {
	case HELOSpecified:
		if strings.TrimSpace(s.FastHELOValue) == "" {
			return errors.New("特快模式需指定发件域：HELO 模式为「指定域名」时必须填写自定义 HELO")
		}
	case HELORandomReal, HELORandomText:
		return nil
	case HELOFromFile:
		if strings.TrimSpace(s.FastHELOFile) == "" {
			return errors.New("特快模式需指定发件域：HELO 模式为「文件加载域名」时必须导入域名文件")
		}
	default:
		return fmt.Errorf("未知的 HELO 模式：%s", s.FastHELOMode)
	}
	return nil
}

// SplitEmail 拆分 email 为本地部分与域名，附带语法校验。
func SplitEmail(addr string) (local, domain string, err error) {
	addr = strings.TrimSpace(addr)
	at := strings.LastIndex(addr, "@")
	if at <= 0 || at == len(addr)-1 {
		return "", "", fmt.Errorf("邮箱格式不正确：%q", addr)
	}
	local, domain = addr[:at], addr[at+1:]
	if _, err := mail.ParseAddress(addr); err != nil {
		return "", "", fmt.Errorf("邮箱格式不正确：%q", addr)
	}
	return local, domain, nil
}

// NormalizeEmail 归一化用于去重：去空白、去尖括号、转小写。
func NormalizeEmail(addr string) string {
	addr = strings.TrimSpace(addr)
	addr = strings.Trim(addr, "<>")
	addr = strings.TrimSpace(addr)
	return strings.ToLower(addr)
}

// ParseProxy 解析 user:pass@host:port 或 host:port。
func ParseProxy(raw string) (user, pass, hostport string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", "", errors.New("代理为空")
	}
	if i := strings.LastIndex(raw, "@"); i >= 0 {
		cred, hp := raw[:i], raw[i+1:]
		j := strings.Index(cred, ":")
		if j < 0 {
			return "", "", "", fmt.Errorf("代理凭据格式应为 user:pass@host:port：%q", raw)
		}
		user, pass = cred[:j], cred[j+1:]
		hostport = hp
	} else {
		hostport = raw
	}
	if _, _, err := net.SplitHostPort(hostport); err != nil {
		return "", "", "", fmt.Errorf("代理地址缺少端口：%q", raw)
	}
	return user, pass, hostport, nil
}

// Str 便于日志与审计输出。
func (s Settings) Str(key string) string {
	switch key {
	case "mode":
		return s.Mode
	case "utls_profile":
		return s.UTLSProfile
	default:
		return ""
	}
}

// Int 返回数值型设置，未知键返回 0。
func (s Settings) Int(key string) int {
	m := map[string]int{
		"concurrency":             s.Concurrency,
		"per_account_concurrency": s.PerAccountConcurrency,
		"interval_ms":             s.IntervalMS,
		"retries":                 s.Retries,
		"connect_timeout_s":       s.ConnectTimeout,
		"fail_threshold":          s.FailThreshold,
		"backtest_every":          s.BacktestEvery,
		"fast_rotate_every":       s.FastRotateEvery,
		"header_disable_mask":     s.HeaderDisableMask,
	}
	return m[key]
}

// CHName 返回设置项的中文原名（与报告表 11 对照）。
func CHName(key string) string {
	m := map[string]string{
		"concurrency":             "并发线程数",
		"per_account_concurrency": "每邮局并发上限",
		"interval_ms":             "间隔毫秒",
		"retries":                 "重试次数",
		"connect_timeout_s":       "连接超时秒",
		"fail_threshold":          "连续失败停止",
		"sender_name":             "发件人显示名",
		"sender_user":             "发件人用户名",
		"sender_email_fixed":      "发件人邮箱固定",
		"sender_email":            "发件人邮箱",
		"backtest_enabled":        "回测启用",
		"backtest_every":          "回测间隔封数",
		"backtest_email":          "回测邮箱",
		"mode":                    "发件模式",
		"fast_proxy_enabled":      "特快启用代理",
		"fast_proxy":              "特快代理",
		"fast_rotate_every":       "特快轮换间隔",
		"fast_dns":                "特快DNS",
		"fast_helo":               "特快HELO",
		"fast_helo_mode":          "特快HELO模式",
		"fast_helo_value":         "特快HELO值",
		"fast_helo_file":          "特快HELO文件",
		"fast_helo_suffix":        "特快HELO后缀",
		"fast_tls":                "特快TLS",
		"fast_dkim":               "特快DKIM",
		"fast_dkim_wildcard":      "特快DKIM_Wildcard",
		"html_perturb":            "HTML 指纹扰动",
		"utls_profile":            "指纹档位",
		"cert_per_conn":           "每次连接重取证书",
	}
	if v, ok := m[key]; ok {
		return v
	}
	return "头禁用_" + key
}

// FormatHeaderMask 把位图展开成可读字符串，供审计与日志使用。
func FormatHeaderMask(mask int) string {
	names := []string{"XMailer", "MessageId", "To", "From", "Date", "Subject", "XPriority", "MimeVersion"}
	var off []string
	for i, n := range names {
		if mask&(1<<i) != 0 {
			off = append(off, n)
		}
	}
	if len(off) == 0 {
		return "全部启用"
	}
	return "禁用：" + strings.Join(off, ",")
}

// Itoa 便捷转换。
func Itoa(i int) string { return strconv.Itoa(i) }
