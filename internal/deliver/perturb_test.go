package deliver

import (
	"strings"
	"testing"
	"unicode/utf8"
)

const sampleHTML = `<html><head><style>p{color:red}</style></head>
<body><p>发自 测试 中文内容</p><p>日本語のテキスト</p><script>var a="x";</script></body></html>`

// TestPerturbKeepsValidUTF8 是回归测试：按 rune 插入零宽字符，绝不切裂多字节序列。
func TestPerturbKeepsValidUTF8(t *testing.T) {
	for i := 0; i < 300; i++ {
		out := PerturbHTML(sampleHTML)
		if !utf8.ValidString(out) {
			t.Fatalf("第 %d 次扰动产出了非法 UTF-8：%q", i, out)
		}
		if strings.ContainsRune(out, utf8.RuneError) {
			t.Fatalf("第 %d 次扰动含替换字符 U+FFFD：%q", i, out)
		}
		cleaned := stripZeroWidth(out)
		if !strings.Contains(cleaned, "发自 测试 中文内容") {
			t.Fatalf("扰动破坏了文本节点：%q", cleaned)
		}
		if !strings.Contains(cleaned, "日本語のテキスト") {
			t.Fatalf("扰动破坏了日文文本：%q", cleaned)
		}
	}
}

// TestPerturbChangesBytes 同一输入每次结果应不同（否则指纹不变，失去意义）。
func TestPerturbChangesBytes(t *testing.T) {
	a := PerturbHTML(sampleHTML)
	b := PerturbHTML(sampleHTML)
	c := PerturbHTML(sampleHTML)
	if a == b && b == c {
		t.Fatal("连续三次扰动结果完全一致，指纹扰動无效")
	}
}

// TestPerturbKeepsScriptBody 脚本与样式内容不应插入零宽字符。
func TestPerturbKeepsScriptBody(t *testing.T) {
	for i := 0; i < 50; i++ {
		out := PerturbHTML(sampleHTML)
		if !strings.Contains(out, `var a="x";`) {
			t.Fatalf("脚本内容被破坏：%q", out)
		}
		if !strings.Contains(out, "p{color:red}") {
			t.Fatalf("样式内容被破坏：%q", out)
		}
	}
}

// TestPerturbEmpty 空输入原样返回。
func TestPerturbEmpty(t *testing.T) {
	if PerturbHTML("") != "" {
		t.Fatal("空输入应原样返回")
	}
}

func stripZeroWidth(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\u200b', '\u200c', '\ufeff':
			return -1
		}
		return r
	}, s)
}
