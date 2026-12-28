package irc

import (
	"strings"
)

// 文字を飾る制御文字。
const (
	bold          = '\x02'
	color         = '\x03'
	hexColor      = '\x04'
	reset         = '\x0f'
	monospace     = '\x11'
	reverse       = '\x16'
	italic        = '\x1d'
	strikethrough = '\x1e'
	underline     = '\x1f'
)

// StripFormat は、太字や色などの飾りを取り除く。
func StripFormat(s string) string {
	if !strings.ContainsAny(s, "\x02\x03\x04\x0f\x11\x16\x1d\x1e\x1f") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		switch s[i] {
		case bold, reset, monospace, reverse, italic, strikethrough, underline:
			i++
		case color: // \x03 の後に「文字の色」か「文字の色,背景の色」が、それぞれ 2 桁まで続く
			i++
			if n := digits(s[i:], 2, isDecimal); n > 0 {
				i += n
				if strings.HasPrefix(s[i:], ",") {
					if n := digits(s[i+1:], 2, isDecimal); n > 0 {
						i += 1 + n
					}
				}
			}
		case hexColor:
			i++
			if digits(s[i:], 6, isHex) == 6 {
				i += 6
				if strings.HasPrefix(s[i:], ",") && digits(s[i+1:], 6, isHex) == 6 {
					i += 7
				}
			}
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

// digits は、先頭に続く数字の数を、limit までの範囲で返す。
func digits(s string, limit int, ok func(byte) bool) int {
	n := 0
	for n < len(s) && n < limit && ok(s[n]) {
		n++
	}
	return n
}

func isDecimal(c byte) bool { return c >= '0' && c <= '9' }

func isHex(c byte) bool {
	return isDecimal(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
