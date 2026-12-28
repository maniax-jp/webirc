package title

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/unicode"
)

var (
	headerCharset = regexp.MustCompile(`(?i)charset\s*=\s*["']?\s*([\w\-:]+)`)
	metaCharset   = regexp.MustCompile(`(?i)<meta\s[^>]*?charset\s*=\s*["']?\s*([\w\-:]+)`)
)

// decode は、ページの文字コードを見分けて、Go の文字列にする。
func decode(body []byte, contentType string) string {
	if bytes.Contains(body, []byte("\x1b$B")) || bytes.Contains(body, []byte("\x1b$@")) {
		return convert(japanese.ISO2022JP, body) // この切り替え記号は、ほかの文字コードには出てこない
	}
	declared := declaration(body, contentType)
	if declared != nil {
		text := convert(declared, body)
		// 宣言と中身が違うページがある。読めない文字が、タイトルになければ、宣言を信じる
		if !strings.ContainsRune(find(text), utf8.RuneError) {
			return text
		}
	}
	return convert(guess(body), body)
}

// declaration は、ページが示している文字コードを返す。示していなければ nil を返す。
func declaration(body []byte, contentType string) encoding.Encoding {
	switch {
	case bytes.HasPrefix(body, []byte("\xef\xbb\xbf")):
		return unicode.UTF8BOM
	case bytes.HasPrefix(body, []byte("\xff\xfe")), bytes.HasPrefix(body, []byte("\xfe\xff")):
		return unicode.UTF16(unicode.BigEndian, unicode.UseBOM)
	}
	lookup := func(m []string) encoding.Encoding {
		if m == nil {
			return nil
		}
		e, err := htmlindex.Get(m[1])
		if err != nil {
			return nil
		}
		return e
	}
	header := lookup(headerCharset.FindStringSubmatch(contentType))
	if header != nil && header != charmap.Windows1252 {
		return header
	}
	// 中身に関係なく、欧文の文字コードを名乗るサーバがある。ページの中に書いてあるほうを優先する
	var inside []string
	if m := metaCharset.FindSubmatch(body); m != nil {
		inside = []string{"", string(m[1])}
	}
	if e := lookup(inside); e != nil {
		return e
	}
	if header != nil && !valid(body) && strings.ContainsRune(convert(japanese.EUCJP, body), utf8.RuneError) {
		return header // 欧文のページ。EUC-JP として読み切れるなら、日本語のページとみなす
	}
	return nil
}

// guess は、中身から文字コードを推測する。
func guess(body []byte) encoding.Encoding {
	if valid(body) {
		return encoding.Nop
	}
	best, least := encoding.Encoding(encoding.Nop), strings.Count(strings.ToValidUTF8(string(body), "\ufffd"), "\ufffd")
	for _, e := range []encoding.Encoding{japanese.EUCJP, japanese.ShiftJIS} {
		if n := oddities(convert(e, body)); n < least || n == least && best == encoding.Encoding(encoding.Nop) {
			best, least = e, n
		}
	}
	return best
}

// oddities は、読み違えたときに現れる文字の数を返す。Shift_JIS として読み違えると、半角カナが並ぶ。
func oddities(text string) int {
	n := 0
	for _, r := range text {
		if r == utf8.RuneError || r >= '｡' && r <= 'ﾟ' {
			n++
		}
	}
	return n
}

// valid は、UTF-8 として正しいかを返す。途中までしか読んでいないので、末尾の切れかけた文字は除いて調べる。
func valid(body []byte) bool {
	for i := 0; i < utf8.UTFMax && i < len(body); i++ {
		if c := body[len(body)-1-i]; utf8.RuneStart(c) {
			if !utf8.FullRune(body[len(body)-1-i:]) {
				body = body[:len(body)-1-i]
			}
			break
		}
	}
	return utf8.Valid(body)
}

func convert(e encoding.Encoding, body []byte) string {
	text, _ := e.NewDecoder().Bytes(body)
	return strings.ToValidUTF8(string(text), "\ufffd")
}
