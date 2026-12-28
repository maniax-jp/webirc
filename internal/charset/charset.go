// Package charset は、日本語の文の文字コードを、中身から見分ける。Web ページと、昔のログを読むときに使う。
package charset

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
)

// IsJIS は、JIS(ISO-2022-JP)の切り替え記号があるかを返す。この記号は、ほかの文字コードには出てこない。
func IsJIS(b []byte) bool {
	return bytes.Contains(b, []byte("\x1b$B")) || bytes.Contains(b, []byte("\x1b$@"))
}

// IsUTF8 は、UTF-8 として正しいかを返す。末尾の、切れかけた 1 文字は問わない。
func IsUTF8(b []byte) bool {
	for i := 0; i < utf8.UTFMax && i < len(b); i++ {
		if rest := b[len(b)-1-i:]; utf8.RuneStart(rest[0]) {
			if !utf8.FullRune(rest) {
				b = b[:len(b)-1-i]
			}
			break
		}
	}
	return utf8.Valid(b)
}

// Guess は、文字コードを推測する。
func Guess(b []byte) encoding.Encoding {
	switch {
	case IsJIS(b):
		return japanese.ISO2022JP
	case IsUTF8(b):
		return encoding.Nop
	}
	best, least := encoding.Encoding(japanese.EUCJP), oddities(Decode(japanese.EUCJP, b))
	if n := oddities(Decode(japanese.ShiftJIS, b)); n < least {
		best, least = japanese.ShiftJIS, n
	}
	if strings.Count(Decode(encoding.Nop, b), "\ufffd") < least { // 一部だけが壊れた UTF-8
		best = encoding.Nop
	}
	return best
}

// oddities は、読み違えたときに現れる文字の数を返す。EUC-JP を Shift_JIS として読むと、半角カナが並ぶ。
func oddities(text string) int {
	n := 0
	for _, r := range text {
		if r == utf8.RuneError || r >= '｡' && r <= 'ﾟ' {
			n++
		}
	}
	return n
}

// Decode は、e の文を Go の文字列にする。読めないところは「�」にする。
func Decode(e encoding.Encoding, b []byte) string {
	text, _ := e.NewDecoder().Bytes(b)
	return strings.ToValidUTF8(string(text), "\ufffd")
}
