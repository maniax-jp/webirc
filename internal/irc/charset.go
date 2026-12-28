package irc

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/unicode/norm"
)

// Charset は、ネットワークの文字コード。
type Charset int

const (
	UTF8 Charset = iota
	JIS          // ISO-2022-JP
)

// ParseCharset は、設定ファイルの文字コード名(utf-8 か iso-2022-jp)を読む。
func ParseCharset(name string) Charset {
	if strings.EqualFold(name, "iso-2022-jp") {
		return JIS
	}
	return UTF8
}

// Decode は、受け取った行を UTF-8 に変換する。
//
// 設定と違う文字コードで届いた行も読む。1 行の中に混ざること(チャンネル名は UTF-8 で本文は JIS など)も
// あるので、JIS の切り替え記号で区切った部分ごとに見分ける。読めない部分だけを「�」にする。
func (c Charset) Decode(line []byte) string {
	if !bytes.Contains(line, []byte("\x1b$")) && !bytes.Contains(line, []byte("\x1b(")) {
		return c.decode8bit(line, true)
	}
	var out strings.Builder
	mode := modeASCII
	for len(line) > 0 {
		end := bytes.IndexByte(line, 0x1b)
		if end == 0 {
			if next, length := escapeSequence(line); length > 0 {
				mode, line = next, line[length:]
				continue
			}
			out.WriteByte(0x1b)
			line = line[1:]
			continue
		}
		if end < 0 {
			end = len(line)
		}
		segment := line[:end]
		line = line[end:]
		switch mode {
		case modeASCII:
			out.WriteString(c.decode8bit(segment, len(line) == 0))
		case modeRoman:
			// tiarra は、半角カナをこの状態のまま 8 ビットで送る
			out.WriteString(decodeShiftJIS(segment))
		case modeKana:
			for _, b := range segment {
				if b &= 0x7f; b >= 0x21 && b <= 0x5f {
					out.WriteRune(halfKana + rune(b-0x21))
				} else {
					out.WriteByte(b)
				}
			}
		default:
			out.WriteString(decodeKanji(segment, mode))
		}
	}
	return out.String()
}

// decode8bit は、JIS の切り替え記号を含まない部分を読む。
func (c Charset) decode8bit(b []byte, atEnd bool) string {
	if utf8.Valid(b) {
		return string(b)
	}
	if c == JIS && !(atEnd && isCutUTF8(b)) {
		return decodeShiftJIS(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

// isCutUTF8 は、行の長さの上限で最後の 1 文字だけが途中で切れた UTF-8 かを調べる。
func isCutUTF8(b []byte) bool {
	for n := 1; n < utf8.UTFMax && n < len(b); n++ {
		head, tail := b[:len(b)-n], b[len(b)-n:]
		if utf8.RuneStart(tail[0]) {
			return !utf8.FullRune(tail) && utf8.Valid(head) && !isASCII(head)
		}
	}
	return false
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

type jisMode int

const (
	modeASCII jisMode = iota
	modeRoman         // JIS X 0201 のローマ字
	modeKana          // JIS X 0201 のカナ
	modeKanji         // JIS X 0208
	modeExtra         // JIS X 0212(補助漢字)
)

// escapeSequence は、行の先頭にある JIS の切り替え記号と、その長さを返す。
func escapeSequence(line []byte) (jisMode, int) {
	for _, e := range []struct {
		seq  string
		mode jisMode
	}{
		{"\x1b$(D", modeExtra},
		{"\x1b$(B", modeKanji},
		{"\x1b$(@", modeKanji},
		{"\x1b$B", modeKanji},
		{"\x1b$@", modeKanji},
		{"\x1b(B", modeASCII},
		{"\x1b(J", modeRoman},
		{"\x1b(H", modeRoman}, // 古いソフトが (J の代わりに使う
		{"\x1b(I", modeKana},
	} {
		if bytes.HasPrefix(line, []byte(e.seq)) {
			return e.mode, len(e.seq)
		}
	}
	return modeASCII, 0
}

const halfKana = '｡' // U+FF61。JIS X 0201 のカナの先頭

// decodeKanji は、2 バイト文字の部分を読む。制御文字や空白が混ざっていれば、そのまま残す。
func decodeKanji(b []byte, mode jisMode) string {
	euc := make([]byte, 0, len(b)*2)
	for i := 0; i < len(b); {
		if b[i] < 0x21 || b[i] == 0x7f {
			euc = append(euc, b[i])
			i++
			continue
		}
		if mode == modeExtra {
			euc = append(euc, 0x8f)
		}
		euc = append(euc, b[i]|0x80)
		if i++; i < len(b) && b[i] >= 0x21 {
			euc = append(euc, b[i]|0x80)
			i++
		}
	}
	s, _ := japanese.EUCJP.NewDecoder().Bytes(euc) // 読めない文字は「�」になり、エラーにはならない
	return string(s)
}

// decodeShiftJIS は、Shift_JIS と 8 ビットの半角カナを読む。
func decodeShiftJIS(b []byte) string {
	s, _ := japanese.ShiftJIS.NewDecoder().Bytes(b)
	return string(s)
}

// 見た目は同じでも、そのままでは JIS にない文字の置き換え。
var jisReplacer = strings.NewReplacer("〜", "～", "−", "－", "—", "―", "‖", "∥", "¢", "￠", "£", "￡", "¬", "￢")

// Encode は、送る行をネットワークの文字コードに変換する。JIS にない文字は「〓」になる。
func (c Charset) Encode(text string) []byte {
	if c == UTF8 {
		return []byte(text)
	}
	b, err := encodeJIS(prepareJIS(text))
	if err != nil {
		var safe strings.Builder
		for cluster := range clusters(prepareJIS(text)) {
			if canEncodeJIS(cluster) {
				safe.WriteString(cluster)
			} else {
				safe.WriteString("〓")
			}
		}
		b, _ = encodeJIS(safe.String())
	}
	return b
}

// Unsendable は、このネットワークでは送れない文字を、重複を除いて返す。
func (c Charset) Unsendable(text string) []string {
	if c == UTF8 {
		return nil
	}
	var list []string
	seen := map[string]bool{}
	for cluster := range clusters(prepareJIS(text)) {
		if !seen[cluster] && !canEncodeJIS(cluster) {
			list = append(list, cluster)
			seen[cluster] = true
		}
	}
	return list
}

// ReplaceUnsendable は、送れない文字だけを「〓」に置き換えた文を返す。
func (c Charset) ReplaceUnsendable(text string) string {
	if c == UTF8 {
		return text
	}
	var b strings.Builder
	for cluster := range clusters(text) {
		if !canEncodeJIS(prepareJIS(cluster)) {
			cluster = "〓"
		}
		b.WriteString(cluster)
	}
	return b.String()
}

// JIS にない文字のうち、ページのタイトルでよく使われるものの代わり。
var similar = map[string]string{"–": "-", "‑": "-", "·": "・", "•": "・", "©": "(C)", "®": "(R)", "¥": "￥"}

// Approximate は、送れない文字を、意味の近い文字に、なければ「〓」に置き換えた文を返す。
// 確かめる人のいない、自動で投稿する文に使う。
func (c Charset) Approximate(text string) string {
	if c == UTF8 {
		return text
	}
	var b strings.Builder
	for cluster := range clusters(text) {
		if !canEncodeJIS(prepareJIS(cluster)) {
			near, ok := similar[cluster]
			if !ok { // 「é」は「e」、「™」は「TM」にする
				near = strings.Map(func(r rune) rune {
					if unicode.Is(unicode.Mn, r) {
						return -1
					}
					return r
				}, norm.NFKD.String(cluster))
			}
			if near == "" || !canEncodeJIS(near) {
				near = "〓"
			}
			cluster = near
		}
		b.WriteString(cluster)
	}
	return b.String()
}

// prepareJIS は、JIS で送れる形に寄せる。「か」と濁点に分かれた文字は 1 文字にまとめる。
func prepareJIS(text string) string {
	text = jisReplacer.Replace(text)
	if !strings.ContainsAny(text, "\u3099\u309a") {
		return text
	}
	var b strings.Builder
	for cluster := range clusters(text) {
		if strings.ContainsAny(cluster, "\u3099\u309a") {
			cluster = norm.NFC.String(cluster)
		}
		b.WriteString(cluster)
	}
	return b.String()
}

func encodeJIS(text string) ([]byte, error) {
	return japanese.ISO2022JP.NewEncoder().Bytes([]byte(text))
}

func canEncodeJIS(text string) bool {
	_, err := encodeJIS(text)
	return err == nil
}
