package chat

import (
	"strconv"
	"strings"

	"github.com/maniax-jp/webirc/internal/irc"
)

// features は、サーバによって違う決まり。サーバが 005 で知らせてくる。
type features struct {
	prefixModes   string // 権限のモード。強い順(例: ov)
	prefixSymbols string // それに対応する、nick の前の記号(例: @+)
	chanTypes     string // チャンネル名の最初の記号
	listModes     string // 常に値を伴い、一覧になるモード(禁止など)
	argModes      string // 常に値を伴うモード(キーなど)
	setArgModes   string // 付けるときだけ値を伴うモード(人数など)
	foldBrackets  bool   // []\ と {}| を同じ文字とみなすか
	foldTilde     bool   // ~ と ^ を同じ文字とみなすか
	maxModes      int    // 1 行で変えられるモードの数
}

// 知らせてこないサーバでは、昔からの決まり(RFC 1459)に従っているとみなす。
func defaultFeatures() features {
	return features{
		prefixModes: "ov", prefixSymbols: "@+", chanTypes: "#&",
		listModes: "beI", argModes: "k", setArgModes: "l",
		foldBrackets: true, foldTilde: true, maxModes: 3,
	}
}

func (f *features) update(m irc.Message) {
	for name, value := range irc.ParseISupport(m) {
		switch name {
		case "PREFIX":
			// (ov)@+ の形
			if modes, symbols, ok := strings.Cut(strings.TrimPrefix(value, "("), ")"); ok && len(modes) == len(symbols) {
				f.prefixModes, f.prefixSymbols = modes, symbols
			}
		case "CHANTYPES":
			if value != "" {
				f.chanTypes = value
			}
		case "CHANMODES":
			if groups := strings.Split(value, ","); len(groups) >= 3 {
				f.listModes, f.argModes, f.setArgModes = groups[0], groups[1], groups[2]
			}
		case "CASEMAPPING":
			switch strings.ToLower(value) {
			case "ascii":
				f.foldBrackets, f.foldTilde = false, false
			case "strict-rfc1459":
				f.foldBrackets, f.foldTilde = true, false
			default:
				f.foldBrackets, f.foldTilde = true, true
			}
		case "MODES":
			if n, err := strconv.Atoi(value); err == nil && n > 0 {
				f.maxModes = n
			}
		}
	}
}

// fold は、チャンネル名や nick を、同じものかどうか比べられる形にする。
func (f *features) fold(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		case f.foldBrackets && r >= '[' && r <= ']': // [ \ ] を { | } に
			return r + '{' - '['
		case f.foldTilde && r == '^':
			return '~'
		}
		return r
	}, name)
}

func (f *features) same(a, b string) bool { return f.fold(a) == f.fold(b) }

func (f *features) isChannel(name string) bool {
	return name != "" && strings.Contains(f.chanTypes, name[:1])
}

// splitSymbols は、「@+nick」を権限の記号と nick に分ける。
func (f *features) splitSymbols(name string) (symbols, nick string) {
	n := 0
	for n < len(name) && strings.IndexByte(f.prefixSymbols, name[n]) >= 0 {
		n++
	}
	return name[:n], name[n:]
}

// withoutStatus は、「@#a」(#a で権限を持つ人だけへの発言)を「#a」にする。ほかの宛先は変えない。
func (f *features) withoutStatus(target string) string {
	if symbols, rest := f.splitSymbols(target); symbols != "" && f.isChannel(rest) {
		return rest
	}
	return target
}

// sortSymbols は、記号を強い順に並べ、add を足して remove を除く。
func (f *features) sortSymbols(symbols string, add, remove byte) string {
	var b strings.Builder
	for i := range len(f.prefixSymbols) {
		c := f.prefixSymbols[i]
		if c != remove && (c == add || strings.IndexByte(symbols, c) >= 0) {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// symbolOf は、権限のモードに対応する記号を返す。権限のモードでなければ 0 を返す。
func (f *features) symbolOf(mode byte) byte {
	if i := strings.IndexByte(f.prefixModes, mode); i >= 0 {
		return f.prefixSymbols[i]
	}
	return 0
}

// modeChange は、1 つのモードの変更。
type modeChange struct {
	add  bool
	mode byte
	arg  string
}

// parseModes は、「+ov-l kuro hazuki」を 1 つずつの変更に分ける。
func (f *features) parseModes(params []string) []modeChange {
	if len(params) == 0 {
		return nil
	}
	var changes []modeChange
	args, add := params[1:], true
	for i := range len(params[0]) {
		c := params[0][i]
		switch c {
		case '+', '-':
			add = c == '+'
			continue
		}
		change := modeChange{add: add, mode: c}
		always := strings.IndexByte(f.prefixModes+f.listModes+f.argModes, c) >= 0
		if (always || add && strings.IndexByte(f.setArgModes, c) >= 0) && len(args) > 0 {
			change.arg, args = args[0], args[1:]
		}
		changes = append(changes, change)
	}
	return changes
}
