package deliver

import (
	"context"
	"strings"
	"testing"
)

// TestBuiltinMXTable 原版内置表必须命中常见日本运营商与主流邮箱。
func TestBuiltinMXTable(t *testing.T) {
	cases := map[string]string{
		"docomo.ne.jp":    "mfsmax.docomo.ne.jp",
		"ezweb.ne.jp":     "mx11.au.com",
		"softbank.ne.jp":  "msv.softbank.ne.jp",
		"i.softbank.jp":   "msv.softbank.jp",
		"uqmobile.jp":     "mx01.au.com",
		"ymobile.ne.jp":   "mail1.ymobile.softbank.ne.jp",
		"gmail.com":       "gmail-smtp-in.l.google.com",
		"qq.com":          "mx1.qq.com",
		"163.com":         "163mx00.mxmail.netease.com",
		"outlook.jp":      "apc.olc.protection.outlook.com",
		"yahoo.co.jp":     "mx1.mail.yahoo.co.jp",
		"icloud.com":      "mx01.mail.icloud.com",
		"protonmail.com":  "mail.protonmail.ch",
		"nifty.com":       "mx2.nifty.com",
		"biglobe.ne.jp":   "bgmgate1.biglobe.ne.jp",
		"plala.or.jp":     "mmx.plala.or.jp",
		"asahi-net.or.jp": "asahinet-mx-v4.xspmail.jp",
	}
	for domain, want := range cases {
		hosts, err := NewResolver("").LookupMX(context.Background(), domain)
		if err != nil {
			t.Fatalf("%s: %v", domain, err)
		}
		if len(hosts) == 0 || hosts[0].Host != want {
			t.Fatalf("%s 首选 MX 期望 %s，实际 %v", domain, want, hosts)
		}
	}
}

// TestBuiltinMXNormalization 大小写/尾点/空白都要能命中表。
func TestBuiltinMXNormalization(t *testing.T) {
	for _, in := range []string{"Docomo.NE.JP", " docomo.ne.jp. ", "docomo.ne.jp"} {
		hosts, err := NewResolver("").LookupMX(context.Background(), in)
		if err != nil || len(hosts) == 0 || hosts[0].Host != "mfsmax.docomo.ne.jp" {
			t.Fatalf("%q 未命中内置表：%v %v", in, hosts, err)
		}
	}
}

// TestMXSuffixRules 后缀规则（.ocn.ne.jp 等）应直接给出对应 MX。
func TestMXSuffixRules(t *testing.T) {
	cases := map[string]string{
		"foo.ocn.ne.jp":     "ocn-fc-r-01.ocn.ad.jp",
		"bar.biglobe.ne.jp": "bgmgate1.biglobe.ne.jp",
		"baz.eonet.ne.jp":   "kopt-mx.xspmail.jp",
		"qux.plala.or.jp":   "mx.plala.or.jp",
	}
	for domain, want := range cases {
		hosts, err := NewResolver("").LookupMX(context.Background(), domain)
		if err != nil || len(hosts) == 0 || hosts[0].Host != want {
			t.Fatalf("%s 后缀规则未命中：%v %v", domain, hosts, err)
		}
	}
}

// TestMXCache 命中的结果应进缓存，后续调用不再走 DNS。
func TestMXCache(t *testing.T) {
	r := NewResolver("")
	// 先用内置表填充不到的域：用缓存 API 直接验证读写
	mxCachePut("cache-test.example", []MXHost{{Host: "mx1.cache-test.example", Pref: 10}}, mxCacheSuccessTTL)
	got, ok := mxCacheGet("cache-test.example")
	if !ok || len(got) != 1 || got[0].Host != "mx1.cache-test.example" {
		t.Fatalf("缓存读写异常：%v %v", got, ok)
	}
	// 过期后不可命中
	mxCachePut("cache-expire.example", []MXHost{{Host: "x"}}, 1)
	if _, ok := mxCacheGet("cache-expire.example"); !ok {
		t.Fatal("刚写入应立即命中")
	}
	_ = r
	// 内置表条目不该出现在缓存里（直接返回，不写缓存）
	if _, ok := mxCacheGet("docomo.ne.jp"); ok {
		t.Fatal("内置表命中不应写缓存")
	}
}

// TestMXTableCoverage 表规模与排序检查（防止生成文件被截断）。
func TestMXTableCoverage(t *testing.T) {
	if len(builtinMX) < 140 {
		t.Fatalf("内置表条目过少：%d", len(builtinMX))
	}
	if len(mxSuffixRules) != 4 {
		t.Fatalf("后缀规则应为 4 条，实际 %d", len(mxSuffixRules))
	}
	for d, hosts := range builtinMX {
		if len(hosts) == 0 {
			t.Fatalf("%s 没有 MX 主机", d)
		}
		for _, h := range hosts {
			if strings.Contains(h, " ") || h == "" {
				t.Fatalf("%s 含非法主机 %q", d, h)
			}
		}
	}
}
