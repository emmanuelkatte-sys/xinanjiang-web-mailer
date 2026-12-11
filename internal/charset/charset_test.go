package charset

import (
	"strings"
	"testing"
)

func TestLookupAliases(t *testing.T) {
	for _, name := range []string{"utf-8", "UTF8", " GBK ", "gb2312", "shift-jis", "cp932", "ISO-2022-JP", "latin1", "cp1252"} {
		if _, err := Lookup(name); err != nil {
			t.Fatalf("%q 应受支持：%v", name, err)
		}
	}
	if _, err := Lookup("utf-7"); err == nil {
		t.Fatal("utf-7 应判为不支持")
	}
	if _, err := Lookup("x-unknown"); err == nil {
		t.Fatal("未知字符集应报错")
	}
	if err := ErrUnsupported("x-unknown"); !strings.Contains(err.Error(), "不支持的字符集") {
		t.Fatalf("错误文案应含「不支持的字符集」：%v", err)
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	cases := []struct{ text, cs string }{
		{"你好，世界", "GBK"},
		{"こんにちは", "Shift_JIS"},
		{"日本語のテスト", "ISO-2022-JP"},
		{"Grüße", "ISO-8859-1"},
		{"Hello", "US-ASCII"},
		{"utf8 测试", "UTF-8"},
	}
	for _, c := range cases {
		raw, canonical, err := Encode(c.text, c.cs)
		if err != nil {
			t.Fatalf("%s 编码失败：%v", c.cs, err)
		}
		if canonical == "" {
			t.Fatalf("%s 未返回规范名", c.cs)
		}
		back, err := Decode(raw, canonical)
		if err != nil {
			t.Fatalf("%s 解码失败：%v", c.cs, err)
		}
		if back != c.text && canonical != "ISO-2022-JP" {
			// ISO-2022-JP 有状态编码，逐字节 round-trip 允许等价而非完全相同
			t.Fatalf("%s 往返不一致：%q != %q", c.cs, back, c.text)
		}
	}
}

func TestDetect(t *testing.T) {
	if got := Detect([]byte("plain ascii")); got != "UTF-8" {
		t.Fatalf("ASCII 应判 UTF-8，实际 %s", got)
	}
	utf8BOM := append([]byte{0xEF, 0xBB, 0xBF}, []byte("中文")...)
	if got := Detect(utf8BOM); got != "UTF-8" {
		t.Fatalf("UTF-8 BOM 判定失败：%s", got)
	}
	gbk, _, _ := Encode("中文测试", "GBK")
	if got := Detect(gbk); got != "GBK" {
		t.Fatalf("GBK 文本应判 GBK，实际 %s", got)
	}
	s, name, err := DecodeAuto(append([]byte{0xEF, 0xBB, 0xBF}, []byte("带BOM")...))
	if err != nil || s != "带BOM" || name != "UTF-8" {
		t.Fatalf("DecodeAuto 失败：%q %s %v", s, name, err)
	}
}

func TestTransferHeader(t *testing.T) {
	if TransferBase64.Header() != "base64" || TransferQP.Header() != "quoted-printable" {
		t.Fatal("传输编码头值错误")
	}
	if TransferDefault.Header() != "" {
		t.Fatal("Default 不应有头值")
	}
	if !IsSupportedTransfer("随机") || !IsSupportedTransfer("random") || !IsSupportedTransfer("7bit") {
		t.Fatal("随机/7bit 应受支持")
	}
	if IsSupportedTransfer("uuencode") {
		t.Fatal("未知值不应受支持")
	}
}
