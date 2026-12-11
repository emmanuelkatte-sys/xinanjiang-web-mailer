package config

import (
	"strings"
	"testing"
)

func validSettings() Settings {
	s := Default()
	s.Concurrency = 10
	s.Mode = ModePostOffice
	s.FastHELOMode = HELORandomReal
	return s
}

// TestValidateModes 覆盖模式枚举：脏值必须被拦住（曾导致空指针崩进程）。
func TestValidateModes(t *testing.T) {
	cases := []struct {
		name    string
		mode    string
		wantErr string
	}{
		{"邮局", ModePostOffice, ""},
		{"特快", ModeExpress, ""},
		{"空值", "", "发件模式为空"},
		{"脏值", "??", "发件模式取值非法"},
		{"旧文案", "SMTP", "发件模式取值非法"},
	}
	for _, tc := range cases {
		s := validSettings()
		s.Mode = tc.mode
		err := s.Validate()
		if tc.wantErr == "" {
			if err != nil {
				t.Fatalf("%s: 不应报错，实际 %v", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("%s: 期望错误含 %q，实际 %v", tc.name, tc.wantErr, err)
		}
	}
}

// TestValidateConcurrency 并发为 0 时必须提示原文。
func TestValidateConcurrency(t *testing.T) {
	s := validSettings()
	s.Concurrency = 0
	if err := s.Validate(); err == nil || err.Error() != "请先填写并发线程数" {
		t.Fatalf("并发校验不符：%v", err)
	}
}

// TestValidateExpressSender 特快发件域校验（报告原文）。
func TestValidateExpressSender(t *testing.T) {
	s := validSettings()
	s.Mode = ModeExpress
	s.FastHELOMode = HELOSpecified
	s.FastHELOValue = ""
	s.SenderEmailFixed = false
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "特快模式需指定发件域") {
		t.Fatalf("指定域名为空应报错：%v", err)
	}

	s.FastHELOValue = "mail.example.com"
	if err := s.Validate(); err != nil {
		t.Fatalf("填写域名后应通过：%v", err)
	}

	// 固定发件邮箱可豁免 HELO 校验
	s2 := validSettings()
	s2.Mode = ModeExpress
	s2.FastHELOMode = HELOSpecified
	s2.FastHELOValue = ""
	s2.SenderEmailFixed = true
	s2.SenderEmail = "boss@example.com"
	if err := s2.Validate(); err != nil {
		t.Fatalf("固定发件邮箱应豁免：%v", err)
	}

	// 文件域名模式需要域名文件
	s3 := validSettings()
	s3.Mode = ModeExpress
	s3.FastHELOMode = HELOFromFile
	s3.FastHELOFile = ""
	if err := s3.Validate(); err == nil || !strings.Contains(err.Error(), "必须导入域名文件") {
		t.Fatalf("文件域名模式缺文件应报错：%v", err)
	}
}

// TestValidateBacktest 回测缺项提示（报告原文）。
func TestValidateBacktest(t *testing.T) {
	s := validSettings()
	s.BacktestEnabled = true
	s.BacktestEmail = ""
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "未填写回测邮箱") {
		t.Fatalf("回测邮箱校验不符：%v", err)
	}

	s.BacktestEmail = "bt@example.com"
	s.BacktestEvery = 0
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "每成功多少封回测") {
		t.Fatalf("回测间隔校验不符：%v", err)
	}

	s.BacktestEvery = 10
	if err := s.Validate(); err != nil {
		t.Fatalf("回测填写完整后应通过：%v", err)
	}
}

// TestHeaderMaskFormat 位图展开可读字符串。
func TestHeaderMaskFormat(t *testing.T) {
	if got := FormatHeaderMask(0); got != "全部启用" {
		t.Fatalf("空位图格式化不符：%s", got)
	}
	got := FormatHeaderMask(1<<0 | 1<<4)
	if !strings.Contains(got, "XMailer") || !strings.Contains(got, "Date") {
		t.Fatalf("位图展开缺少项：%s", got)
	}
}

// TestSplitEmail 邮箱拆分与校验。
func TestSplitEmail(t *testing.T) {
	local, domain, err := SplitEmail("sender@example.com")
	if err != nil || local != "sender" || domain != "example.com" {
		t.Fatalf("拆分失败：%s %s %v", local, domain, err)
	}
	if _, _, err := SplitEmail("bad"); err == nil {
		t.Fatal("非法邮箱应报错")
	}
}

// TestParseProxy 代理串解析。
func TestParseProxy(t *testing.T) {
	u, p, hp, err := ParseProxy("user:pass@127.0.0.1:1080")
	if err != nil || u != "user" || p != "pass" || hp != "127.0.0.1:1080" {
		t.Fatalf("凭据代理解析失败：%v %v %v %v", u, p, hp, err)
	}
	u, p, hp, err = ParseProxy("127.0.0.1:1080")
	if err != nil || u != "" || p != "" || hp != "127.0.0.1:1080" {
		t.Fatalf("无凭据代理解析失败：%v %v %v %v", u, p, hp, err)
	}
	if _, _, _, err := ParseProxy("no-port"); err == nil {
		t.Fatal("缺端口应报错")
	}
}

// TestNormalizeEmail 去重归一化。
func TestNormalizeEmail(t *testing.T) {
	if NormalizeEmail(" Alice@Example.COM ") != "alice@example.com" {
		t.Fatalf("归一化不符：%q", NormalizeEmail(" Alice@Example.COM "))
	}
	if NormalizeEmail("<bob@x.y>") != "bob@x.y" {
		t.Fatalf("尖括号未处理：%q", NormalizeEmail("<bob@x.y>"))
	}
}
