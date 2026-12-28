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

	"github.com/maniax-jp/webirc/internal/charset"
)

var (
	headerCharset = regexp.MustCompile(`(?i)charset\s*=\s*["']?\s*([\w\-:]+)`)
	metaCharset   = regexp.MustCompile(`(?i)<meta\s[^>]*?charset\s*=\s*["']?\s*([\w\-:]+)`)
)

// decode は、ページの文字コードを見分けて、Go の文字列にする。
func decode(body []byte, contentType string) string {
	if declared := declaration(body, contentType); declared != nil && !charset.IsJIS(body) {
		text := charset.Decode(declared, body)
		// 宣言と中身が違うページがある。タイトルに読めない文字がなければ、宣言を信じる
		if !strings.ContainsRune(find(text), utf8.RuneError) {
			return text
		}
	}
	return charset.Decode(charset.Guess(body), body)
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
	if header != nil && !charset.IsUTF8(body) && strings.ContainsRune(charset.Decode(japanese.EUCJP, body), utf8.RuneError) {
		return header // 欧文のページ。EUC-JP として読み切れるなら、日本語のページとみなす
	}
	return nil
}
