package deliver

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestJitteredDate 对齐原版 GetJitteredDate：时间向过去偏移 0~180 分钟并带秒抖动。
func TestJitteredDate(t *testing.T) {
	base := time.Date(2026, 12, 11, 18, 0, 0, 0, time.UTC)
	seen := map[time.Time]bool{}
	for i := 0; i < 200; i++ {
		got := JitteredDate(base)
		diff := base.Sub(got)
		if diff < 0 {
			t.Fatalf("抖动不能把时间推到未来：%v", diff)
		}
		if diff > 181*time.Minute {
			t.Fatalf("抖动超出 180 分钟：%v", diff)
		}
		seen[got] = true
	}
	if len(seen) < 50 {
		t.Fatalf("抖动缺乏随机性，%d 次只有 %d 个不同值", 200, len(seen))
	}
}

// TestRandomXMailer 每次应给出池内值。
func TestRandomXMailer(t *testing.T) {
	pool := map[string]bool{}
	for _, v := range xmailerPool {
		pool[v] = true
	}
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		v := RandomXMailer()
		if !pool[v] {
			t.Fatalf("X-Mailer 不在池内：%q", v)
		}
		seen[v] = true
	}
	if len(seen) < 3 {
		t.Fatalf("X-Mailer 随机性不足：%v", seen)
	}
}

// TestXMailerWrittenAndMaskable 未禁用时写入随机值，禁用后不出现。
func TestXMailerWrittenAndMaskable(t *testing.T) {
	m := &Message{From: "a@example.com", To: "b@example.org", Subject: "s", Text: "t"}
	built, err := m.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(strings.ToLower(string(built)), "x-mailer:") {
		t.Fatalf("默认应写入 X-Mailer：\n%s", built)
	}

	m2 := &Message{From: "a@example.com", To: "b@example.org", Subject: "s", Text: "t", Mask: 1 << 0}
	built2, _ := m2.Build()
	if strings.Contains(strings.ToLower(string(built2)), "x-mailer:") {
		t.Fatalf("位图禁用后不应出现 X-Mailer：\n%s", built2)
	}
}

// TestPerturbEntityVariants 实体变体：出现 &#xNN; 且去掉实体后文本不变。
func TestPerturbEntityVariants(t *testing.T) {
	src := `<html><body><p>Hello World 123</p></body></html>`
	entity := false
	for i := 0; i < 100; i++ {
		out := PerturbHTML(src)
		if regexp.MustCompile(`&#x[0-9A-F]+;`).MatchString(out) {
			entity = true
		}
		// 去掉零宽与实体后，可见文本应保持不变
		normalized := stripZeroWidth(out)
		normalized = regexp.MustCompile(`&#x([0-9A-F]+);`).ReplaceAllStringFunc(normalized, func(s string) string {
			var v int
			for _, c := range s[3 : len(s)-1] {
				v = v*16 + hexVal(c)
			}
			return string(rune(v))
		})
		if !strings.Contains(normalized, "Hello World 123") {
			t.Fatalf("实体变体破坏了文本：%q", normalized)
		}
	}
	if !entity {
		t.Fatal("100 次扰动未出现任何实体变体")
	}
}

func hexVal(c rune) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return 0
}
