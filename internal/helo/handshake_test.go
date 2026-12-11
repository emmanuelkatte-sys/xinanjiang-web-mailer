package helo

import (
	"strings"
	"testing"
)

func TestHandshakeDomain(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		d := HandshakeDomain()
		if d == "" || !strings.Contains(d, ".") {
			t.Fatalf("非法握手域：%q", d)
		}
		ok := false
		for _, x := range jpTLD {
			if strings.HasSuffix(d, "."+x) {
				ok = true
			}
		}
		if !ok {
			t.Fatalf("握手域顶级域不合法：%q", d)
		}
		seen[d] = true
	}
	if len(seen) < 20 {
		t.Fatalf("随机性不足，200 次只有 %d 个不同值", len(seen))
	}
}
