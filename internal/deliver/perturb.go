package deliver

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
)

// PerturbHTML 对应报告中的 HtmlFingerprintPerturber。
//
// 目标：同一份 HTML 在每封信里产生不同的字节指纹，而浏览器渲染结果保持一致。
// 手法（全部对渲染透明）：
//  1. 标签之间插入随机数量的空白与空注释；
//  2. 文本节点内随机插入零宽字符（U+200B / U+200C / U+FEFF）；
//  3. 在 </body> 前插入一条随机注释。
//
// 不做属性重排：属性顺序变化可能影响某些客户端渲染，收益低于风险。
//
// 实现按 rune 遍历而不是 byte：中文是多字节序列，按字节插入零宽字符会切裂
// UTF-8 编码，产生 U+FFFD 乱码（调试期实测出现过“发�自”）。
func PerturbHTML(html string) string {
	if html == "" {
		return html
	}
	var b strings.Builder
	b.Grow(len(html) + len(html)/8)

	inTag := false
	inScript := false
	var tag strings.Builder

	for _, r := range html {
		if !inTag {
			if r == '<' {
				inTag = true
				tag.Reset()
				tag.WriteRune(r)
				continue
			}
			// 文本节点：小概率插入零宽字符（插在 rune 边界，永不切裂字符）。
			// script / style 内部必须原样保留，否则会改变脚本语义与样式值。
			if !inScript {
				// 原版 HtmlFingerprintPerturber 的「实体变体」：把可见 ASCII 字符
				// 换写成数字实体（&#x41;），渲染不变但字节指纹变化。
				if r > 32 && r < 127 && randInt(28) == 0 {
					b.WriteString(fmt.Sprintf("&#x%X;", r))
					continue
				}
				if randInt(40) == 0 {
					b.WriteString(zeroWidth())
				}
			}
			b.WriteRune(r)
			continue
		}

		tag.WriteRune(r)
		if r == '>' {
			inTag = false
			t := tag.String()
			lt := strings.ToLower(t)
			if !inScript && (strings.HasPrefix(lt, "<script") || strings.HasPrefix(lt, "<style")) {
				inScript = true
			}
			if strings.HasPrefix(lt, "</script") || strings.HasPrefix(lt, "</style") {
				inScript = false
			}
			b.WriteString(t)
			// 标签后插入随机空白或空注释。
			if !inScript {
				switch {
				case randInt(3) == 0:
					b.WriteString("<!--" + randAlnum(6) + "-->")
				case randInt(2) == 0:
					b.WriteString(strings.Repeat(" ", 1+randInt(3)))
				}
			}
			continue
		}
	}
	out := b.String()

	// </body> 前插入随机注释（无 </body> 则追加到末尾）。
	if i := strings.LastIndex(strings.ToLower(out), "</body>"); i >= 0 {
		out = out[:i] + "<!--" + randAlnum(12) + "-->" + out[i:]
	} else if randInt(2) == 0 {
		out += "<!--" + randAlnum(12) + "-->"
	}
	return out
}

func zeroWidth() string {
	switch randInt(3) {
	case 0:
		return "\u200b"
	case 1:
		return "\u200c"
	default:
		return "\ufeff"
	}
}

func randInt(n int) int {
	if n <= 0 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}
