// Package charset 提供邮件字符集与传输编码支持，对应原版 Services.编码服务。
//
// 原版通过 .NET Encoding.GetEncoding 取编码，非法名称抛「不支持的字符集：xxx」；
// 传输编码只用 base64 / quoted-printable（#US 中仅出现这两个词）。
//
// 这里用 golang.org/x/text 提供同一批常见字符集，并把名称规范化为
// RFC 2046 / IANA 的写法（用于 Content-Type 与 RFC 2047 编码字）。
package charset

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// Entry 是一个受支持的字符集。
type Entry struct {
	Canonical string   // 规范化名称（写入 Content-Type）
	Aliases   []string // 可识别别名（小写）
	Label     string   // 界面展示
	enc       encoding.Encoding
}

var entries = []Entry{
	{Canonical: "UTF-8", Aliases: []string{"utf-8", "utf8"}, Label: "UTF-8", enc: unicode.UTF8},
	{Canonical: "US-ASCII", Aliases: []string{"us-ascii", "ascii"}, Label: "ASCII", enc: charmap.ISO8859_1},
	{Canonical: "GBK", Aliases: []string{"gbk", "cp936", "ms936"}, Label: "GBK（简体中文）", enc: simplifiedchinese.GBK},
	{Canonical: "GB18030", Aliases: []string{"gb18030"}, Label: "GB18030（简体中文超集）", enc: simplifiedchinese.GB18030},
	{Canonical: "GB2312", Aliases: []string{"gb2312"}, Label: "GB2312（简体中文）", enc: simplifiedchinese.GBK},
	{Canonical: "Big5", Aliases: []string{"big5", "cp950"}, Label: "Big5（繁体中文）", enc: traditionalchinese.Big5},
	{Canonical: "Shift_JIS", Aliases: []string{"shift_jis", "shift-jis", "sjis", "cp932", "ms932", "windows-31j"}, Label: "Shift_JIS（日文）", enc: japanese.ShiftJIS},
	{Canonical: "EUC-JP", Aliases: []string{"euc-jp", "eucjp"}, Label: "EUC-JP（日文）", enc: japanese.EUCJP},
	{Canonical: "ISO-2022-JP", Aliases: []string{"iso-2022-jp", "iso2022jp"}, Label: "ISO-2022-JP（日文）", enc: japanese.ISO2022JP},
	{Canonical: "ISO-8859-1", Aliases: []string{"iso-8859-1", "latin1", "latin-1"}, Label: "ISO-8859-1（西欧）", enc: charmap.ISO8859_1},
	{Canonical: "Windows-1252", Aliases: []string{"windows-1252", "cp1252"}, Label: "Windows-1252（西欧）", enc: charmap.Windows1252},
	{Canonical: "UTF-16LE", Aliases: []string{"utf-16le", "utf-16"}, Label: "UTF-16LE", enc: unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)},
}

var byAlias = func() map[string]*Entry {
	m := map[string]*Entry{}
	for i := range entries {
		e := &entries[i]
		m[strings.ToLower(e.Canonical)] = e
		for _, a := range e.Aliases {
			m[strings.ToLower(a)] = e
		}
	}
	return m
}()

// ErrUnsupported 对应原版「不支持的字符集：xxx」。
func ErrUnsupported(name string) error {
	return fmt.Errorf("不支持的字符集：%s", name)
}

// Lookup 按名称（大小写不敏感、允许别名）查找字符集；空名按 UTF-8 处理。
func Lookup(name string) (*Entry, error) {
	n := strings.TrimSpace(name)
	if n == "" {
		return byAlias["utf-8"], nil
	}
	if e, ok := byAlias[strings.ToLower(n)]; ok {
		return e, nil
	}
	return nil, ErrUnsupported(n)
}

// Supported 返回全部字符集的规范化名称（供界面下拉）。
func Supported() []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Canonical)
	}
	return out
}

// SupportedDetailed 返回名称与展示标签。
func SupportedDetailed() []map[string]string {
	out := make([]map[string]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, map[string]string{"value": e.Canonical, "label": e.Label})
	}
	return out
}

// IsSupported 判断名称是否受支持（空名视为支持，按 UTF-8）。
func IsSupported(name string) bool {
	_, err := Lookup(name)
	return err == nil
}

// Encode 把 UTF-8 字符串编码为目标字符集字节。
//
// 目标字符集无法表示的字符替换为 '?'（与原版 .NET EncoderFallback 默认行为一致），
// 字符集声明保持不变——不会因为个别字符不可表示就改成 UTF-8。
func Encode(s, name string) ([]byte, string, error) {
	e, err := Lookup(name)
	if err != nil {
		return nil, "", err
	}
	if e.Canonical == "UTF-8" {
		return []byte(s), e.Canonical, nil
	}
	out := make([]byte, 0, len(s))
	var buf []rune
	flush := func() {
		if len(buf) == 0 {
			return
		}
		if b, _, terr := transform.Bytes(e.enc.NewEncoder(), []byte(string(buf))); terr == nil {
			out = append(out, b...)
			buf = buf[:0]
			return
		}
		// 整段失败则逐字符重试，不可表示的用 '?'
		for _, r := range buf {
			if b, _, e2 := transform.Bytes(e.enc.NewEncoder(), []byte(string(r))); e2 == nil {
				out = append(out, b...)
			} else {
				out = append(out, '?')
			}
		}
		buf = buf[:0]
	}
	for _, r := range s {
		buf = append(buf, r)
		if len(buf) >= 32 {
			flush()
		}
	}
	flush()
	return out, e.Canonical, nil
}

// Decode 把目标字符集字节解码为 UTF-8 字符串（导入文本时探测用）。
func Decode(b []byte, name string) (string, error) {
	e, err := Lookup(name)
	if err != nil {
		return "", err
	}
	if e.Canonical == "UTF-8" {
		if !utf8.Valid(b) {
			return "", fmt.Errorf("不是合法的 UTF-8")
		}
		return string(b), nil
	}
	out, _, terr := transform.Bytes(e.enc.NewDecoder(), b)
	if terr != nil {
		return "", fmt.Errorf("%s 解码失败：%w", e.Canonical, terr)
	}
	if !utf8.Valid(out) {
		return "", fmt.Errorf("%s 解码结果不是合法 UTF-8", e.Canonical)
	}
	return string(out), nil
}

// Detect 猜测文本编码（对齐原版 文件服务.探测编码）：
// BOM 优先，其次 UTF-8 合法性，最后回退 GBK（简体中文最常见的导入编码）。
func Detect(b []byte) string {
	switch {
	case len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF:
		return "UTF-8"
	case len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE:
		return "UTF-16LE"
	case len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF:
		return "UTF-16LE" // 大端不支持，按 LE 近似处理
	case utf8.Valid(b):
		return "UTF-8"
	default:
		if _, err := Decode(b, "GBK"); err == nil {
			return "GBK"
		}
		return "UTF-8"
	}
}

// DecodeAuto 探测并解码。
func DecodeAuto(b []byte) (string, string, error) {
	name := Detect(b)
	// 去掉 UTF-8 BOM
	b = bytesTrimBOM(b)
	s, err := Decode(b, name)
	if err != nil {
		return "", name, err
	}
	return s, name, nil
}

func bytesTrimBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	if len(b) >= 2 && ((b[0] == 0xFF && b[1] == 0xFE) || (b[0] == 0xFE && b[1] == 0xFF)) {
		return b[2:]
	}
	return b
}

// ── 传输编码（对齐原版 SMTP服务.取传输编码(string, bool)）──

// Transfer 对应 MimeKit.ContentEncoding 的取值。
type Transfer int

const (
	TransferDefault  Transfer = 0 // 不写 Content-Transfer-Encoding
	Transfer7bit     Transfer = 1
	Transfer8bit     Transfer = 2
	TransferBinary   Transfer = 3
	TransferBase64   Transfer = 4
	TransferQP       Transfer = 5
	TransferUUEncode Transfer = 6
)

// 原版随机池：文本 4 个元素、HTML 3 个元素（PE 内 FieldRVA 常量表）。
// 这里按等价分布配置——文本 base64/quoted-printable 各半，HTML 多一档 8bit。
var (
	textTransferPool = []Transfer{TransferBase64, TransferQP}
	htmlTransferPool = []Transfer{TransferBase64, TransferQP, Transfer8bit}
)

// ResolveTransfer 复刻原版判定：
//
//	"随机"/"random"        → 按 isHTML 从不同候选池随机取
//	"quoted-printable"/"qp" → QuotedPrintable
//	"base64"                → Base64
//	"7bit"                  → SevenBit
//	"8bit"                  → EightBit
//	其他/空                 → Default（不写该头）
//
// 收尾规则：结果为 SevenBit 且 isHTML 时强制改为 Base64（HTML 可能含非 ASCII）。
func ResolveTransfer(value string, isHTML bool) Transfer {
	v := strings.ToLower(strings.TrimSpace(value))
	var t Transfer
	switch {
	case v == "随机" || v == "random":
		pool := textTransferPool
		if isHTML {
			pool = htmlTransferPool
		}
		t = pool[randIntn(len(pool))]
	case v == "quoted-printable" || v == "qp":
		t = TransferQP
	case v == "base64":
		t = TransferBase64
	case v == "7bit":
		t = Transfer7bit
	case v == "8bit":
		t = Transfer8bit
	case v == "binary":
		t = TransferBinary
	default:
		t = TransferDefault
	}
	if t == Transfer7bit && isHTML {
		t = TransferBase64
	}
	return t
}

// Header 返回 Content-Transfer-Encoding 头的值；Default 返回空串（不写头）。
func (t Transfer) Header() string {
	switch t {
	case Transfer7bit:
		return "7bit"
	case Transfer8bit:
		return "8bit"
	case TransferBinary:
		return "binary"
	case TransferBase64:
		return "base64"
	case TransferQP:
		return "quoted-printable"
	case TransferUUEncode:
		return "x-uuencode"
	default:
		return ""
	}
}

// Label 返回界面展示名。
func (t Transfer) Label() string {
	if t == TransferDefault {
		return "不指定（Default）"
	}
	return t.Header()
}

// IsSupportedTransfer 判断模板里的传输编码取值是否合法（含"随机"）。
func IsSupportedTransfer(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "随机", "random", "base64", "quoted-printable", "qp", "7bit", "8bit", "binary":
		return true
	}
	return false
}

// TransferEncodings 返回界面可选的传输编码（与模板字段取值一致）。
func TransferEncodings() []string {
	return []string{"base64", "quoted-printable", "随机", "7bit", "8bit"}
}

func randIntn(n int) int {
	if n <= 0 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}
