// Package engine 是投递引擎：本地 SMTP 前端 + 直投编排。
//
// 进程模型（与报告一致）：worker 为每个任务拉起一或多次引擎进程，
// 引擎以 -listen 127.0.0.1:0 启动，向 stdout 打印 "LISTEN <port>"，
// worker 读取端口后用普通 SMTP 客户端连接，引擎完成 MX 直投并回传对端状态码。
package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/header"
)

// DKIMKey 是一条 DKIM 密钥引用。
type DKIMKey struct {
	Domain     string `json:"domain"` // 空 = 通配兜底
	Selector   string `json:"selector"`
	PrivateKey string `json:"private_key"` // PEM 明文；文件仅在任务目录内，权限 0600
	Wildcard   bool   `json:"wildcard"`
}

// HELOCfg 是 HELO 生成配置。
type HELOCfg struct {
	Enabled bool     `json:"enabled"`
	Mode    string   `json:"mode"`
	Value   string   `json:"value"`
	Suffix  string   `json:"suffix"`
	Domains []string `json:"domains"`
}

// ProxyCfg 是出口代理池配置。
type ProxyCfg struct {
	Enabled     bool     `json:"enabled"`
	URLs        []string `json:"urls"`
	RotateEvery int      `json:"rotate_every"`
}

// HeaderCfg 是邮件头配置。
type HeaderCfg struct {
	DisableMask int             `json:"disable_mask"`
	Extra       []header.Header `json:"extra"`
}

// DKIMCfg 是签名配置。
type DKIMCfg struct {
	Enabled  bool      `json:"enabled"`
	Wildcard bool      `json:"wildcard"`
	Keys     []DKIMKey `json:"keys"`
	Headers  []string  `json:"headers"` // 空用默认 h= 列表
}

// TaskConfig 是单个任务的引擎配置（engine.json）。
type TaskConfig struct {
	TaskID      int64  `json:"task_id"`
	Mode        string `json:"mode"`
	DNS         string `json:"dns"`
	TLS         string `json:"tls"`
	Profile     string `json:"profile"`
	CertCN      string `json:"cert_cn"`
	CertPerConn bool   `json:"cert_per_conn"`
	TimeoutS    int    `json:"timeout_s"`

	HELO   HELOCfg   `json:"helo"`
	Proxy  ProxyCfg  `json:"proxy"`
	DKIM   DKIMCfg   `json:"dkim"`
	Header HeaderCfg `json:"header"`

	// 信封缺省（worker 实际会逐封给出 MAIL FROM / RCPT TO）
	FromFixed bool   `json:"from_fixed"`
	FromEmail string `json:"from_email"`
	FromName  string `json:"from_name"`

	// 本地前端允许的最大消息字节数
	MaxMessageBytes int `json:"max_message_bytes"`

	// 直投连接池（对齐原版 Core.特快连接池）
	PoolPerHost int `json:"pool_per_host"` // 每主机并发上限
	PoolQuota   int `json:"pool_quota"`    // 每连接可发封数（= 特快轮换间隔）

	// TestRelayAddr 仅用于自动化测试：非空时把投递目标强制指向该 SMTP 中继，
	// 从而在不依赖真实 MX 的前提下验证整条引擎通道。生产配置不填写。
	TestRelayAddr string `json:"test_relay_addr,omitempty"`
}

// Default 返回保守默认值。
func Default() TaskConfig {
	return TaskConfig{
		Mode:            config.ModeExpress,
		TLS:             config.TLSAuto,
		Profile:         "随机",
		TimeoutS:        20,
		CertCN:          "localhost",
		MaxMessageBytes: 25 << 20,
	}
}

// Load 读取 engine.json。
func Load(path string) (TaskConfig, error) {
	cfg := Default()
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("读取引擎配置失败：%w", err)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("解析引擎配置失败：%w", err)
	}
	cfg.normalize()
	return cfg, nil
}

func (c *TaskConfig) normalize() {
	if c.TimeoutS <= 0 {
		c.TimeoutS = 20
	}
	if c.MaxMessageBytes <= 0 {
		c.MaxMessageBytes = 25 << 20
	}
	if c.Profile == "" {
		c.Profile = "随机"
	}
	if c.TLS == "" {
		c.TLS = config.TLSAuto
	}
	if c.HELO.Mode == "" {
		c.HELO.Mode = config.HELORandomReal
	}
	if c.Proxy.RotateEvery <= 0 {
		c.Proxy.RotateEvery = 50
	}
	for i := range c.Header.Extra {
		c.Header.Extra[i].Name = strings.TrimSpace(c.Header.Extra[i].Name)
	}
}

// PickDKIM 选择签名密钥：先精确匹配域，再回退通配密钥。
func (c *TaskConfig) PickDKIM(domain string) (DKIMKey, bool) {
	if !c.DKIM.Enabled || len(c.DKIM.Keys) == 0 {
		return DKIMKey{}, false
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	for _, k := range c.DKIM.Keys {
		if !k.Wildcard && strings.ToLower(k.Domain) == domain {
			return k, true
		}
	}
	if c.DKIM.Wildcard {
		for _, k := range c.DKIM.Keys {
			if k.Wildcard {
				return k, true
			}
		}
	}
	return DKIMKey{}, false
}
