package irc

import (
	"iter"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Split は、発言を、変換後の長さが limit バイトに収まるように分ける。つなげると元の文に戻る。
//
// 文字の途中では切らない。できるだけ句読点や空白の後で切り、URL や英単語も途中で切らないようにする。
func (c Charset) Split(text string, limit int) []string {
	var lines []string
	chars := slices.Collect(clusters(text))
	for len(chars) > 0 {
		n := c.fit(chars, limit)
		if n < len(chars) {
			n = breakPoint(chars, n)
		}
		lines = append(lines, strings.Join(chars[:n], ""))
		chars = chars[n:]
	}
	return lines
}

// fit は、先頭から何文字までが limit バイトに収まるかを返す。少なくとも 1 文字は進める。
func (c Charset) fit(chars []string, limit int) int {
	// 1 文字は 1 バイト以上なので、limit 文字より先は調べなくてよい
	n := sort.Search(min(len(chars), limit), func(i int) bool {
		return len(c.Encode(strings.Join(chars[:i+1], ""))) > limit
	})
	return max(n, 1)
}

// breakPoint は、n 文字目までの中で、切るのによい場所を返す。行が短くなりすぎないように、
// 句読点は後ろ半分からだけ探す。なければ、URL や英単語の途中を避ける。
func breakPoint(chars []string, n int) int {
	for i := n; i > n/2; i-- {
		if strings.Contains("。、．，・！？!?,;)）」』】〉》 　", chars[i-1]) {
			return i
		}
	}
	for i := n; i > 0; i-- {
		if !isWord(chars[i-1]) || !isWord(chars[i]) {
			return i
		}
	}
	return n
}

// isWord は、URL や英単語に使われる文字かを調べる。
func isWord(char string) bool {
	return len(char) == 1 && char[0] > ' ' && char[0] < 0x7f
}

// clusters は、文字列を、見た目の 1 文字ずつに分ける。結合文字や絵文字の組み合わせは 1 文字として扱う。
func clusters(s string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for len(s) > 0 {
			n := clusterLen(s)
			if !yield(s[:n]) {
				return
			}
			s = s[n:]
		}
	}
}

const zeroWidthJoiner = '\u200d'

func clusterLen(s string) int {
	first, n := utf8.DecodeRuneInString(s)
	if isRegional(first) { // 国旗は 2 文字で 1 つ
		if second, size := utf8.DecodeRuneInString(s[n:]); isRegional(second) {
			n += size
		}
	}
	if first < ' ' {
		return n
	}
	for n < len(s) {
		r, size := utf8.DecodeRuneInString(s[n:])
		switch {
		case r == zeroWidthJoiner:
			n += size
			if n < len(s) {
				_, size = utf8.DecodeRuneInString(s[n:])
				n += size
			}
		case isExtender(r):
			n += size
		default:
			return n
		}
	}
	return n
}

func isRegional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

// isExtender は、前の文字にくっつく文字(結合文字、異体字、肌の色、半角の濁点など)かを調べる。
func isExtender(r rune) bool {
	return unicode.Is(unicode.M, r) ||
		r >= 0x1f3fb && r <= 0x1f3ff ||
		r >= 0xe0020 && r <= 0xe007f ||
		r == 'ﾞ' || r == 'ﾟ'
}
