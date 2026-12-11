package deliver

import (
	"strings"
	"testing"
)

// TestSNIPriority 握手域优先，其次收件域，最后目标主机。
func TestSNIPriority(t *testing.T) {
	d := &Delivery{SNI: "rakuten.ne.jp", MXDomain: "docomo.ne.jp"}
	if got := d.sniName("mx1.example.com:25"); got != "rakuten.ne.jp" {
		t.Fatalf("应优先握手域，实际 %s", got)
	}
	d2 := &Delivery{MXDomain: "docomo.ne.jp"}
	if got := d2.sniName("mx1.example.com:25"); got != "docomo.ne.jp" {
		t.Fatalf("无握手域应回退收件域，实际 %s", got)
	}
	d3 := &Delivery{}
	if got := d3.sniName("mx1.example.com:25"); got != "mx1.example.com" {
		t.Fatalf("应回退主机名，实际 %s", got)
	}
}

// TestSNIOf 池化路径的 SNI 解析。
func TestSNIOf(t *testing.T) {
	if got := sniOf("yahoo.co.jp", "mx1.qq.com:25"); got != "yahoo.co.jp" {
		t.Fatalf("应使用握手域，实际 %s", got)
	}
	if got := sniOf("", "mx1.qq.com:25"); got != "mx1.qq.com" {
		t.Fatalf("应回退主机，实际 %s", got)
	}
	if strings.TrimSpace(sniOf("  ", "a:25")) != "a" {
		t.Fatal("空白握手域应回退主机")
	}
}
