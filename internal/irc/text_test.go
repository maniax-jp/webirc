package irc

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParse(t *testing.T) {
	for line, want := range map[string]Message{
		":hazuki!~h@host.example PRIVMSG #雑談 :こんばんは : です\r\n": {Nick: "hazuki", User: "~h", Host: "host.example", Command: "PRIVMSG", Params: []string{"#雑談", "こんばんは : です"}},
		":irc.example.com 001 Taro :Welcome":                  {Nick: "irc.example.com", Command: "001", Params: []string{"Taro", "Welcome"}},
		"ping :irc.example.com":                               {Command: "PING", Params: []string{"irc.example.com"}},
		"@time=2026-12-28T00:00:00Z :a!b@c JOIN #x":           {Nick: "a", User: "b", Host: "c", Command: "JOIN", Params: []string{"#x"}},
		":a!b@c  PART   #x  :":                                {Nick: "a", User: "b", Host: "c", Command: "PART", Params: []string{"#x", ""}},
		":a!b@c TOPIC #x :  前後に空白  ":                          {Nick: "a", User: "b", Host: "c", Command: "TOPIC", Params: []string{"#x", "  前後に空白  "}},
		":a!b@c MODE #x +k-l key":                             {Nick: "a", User: "b", Host: "c", Command: "MODE", Params: []string{"#x", "+k-l", "key"}},
	} {
		got, ok := Parse(line)
		if !ok || got.Prefix() != want.Prefix() || got.Command != want.Command || !slices.Equal(got.Params, want.Params) {
			t.Errorf("Parse(%q)\n got %+v\nwant %+v", line, got, want)
		}
	}
	for _, line := range []string{"", "\r\n", " ", ":prefix", ":prefix ", "@tag"} {
		if m, ok := Parse(line); ok {
			t.Errorf("命令のない行を受け付けた: %q → %+v", line, m)
		}
	}
}

func TestLine(t *testing.T) {
	for want, params := range map[string][]string{
		"PRIVMSG #a こんばんは":       {"PRIVMSG", "#a", "こんばんは"},
		"PRIVMSG #a :空白 あり":      {"PRIVMSG", "#a", "空白 あり"},
		"PRIVMSG #a ::)":         {"PRIVMSG", "#a", ":)"},
		"TOPIC #a :":             {"TOPIC", "#a", ""},
		"PART #a":                {"PART", "#a"},
		"NOTICE #a :x  QUIT :y":  {"NOTICE", "#a", "x\r\n\nQUIT :y"}, // 改行で別の命令にならない
		"MODE #aQUIT +o :x JOIN": {"MODE", "#a\r\nQUIT", "+o", "x\nJOIN"},
	} {
		if got := Line(params[0], params[1:]...); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// T18: 本物の tiarra が JIS のネットワークに送ったバイト列を読む。半角カナは 8 ビット、「髙」は生の Shift_JIS で届く。
func TestDecodeTiarra(t *testing.T) {
	line := []byte("PRIVMSG #\x1b$BM=Hw\x1b(B :\x1b$BAw$l$kJ8;z\x1b(B \x1b(J\xb1\xb2\xb3\x1b(B \x1b$B-!\x1b(B \xfb\xfc")
	if got, want := JIS.Decode(line), "PRIVMSG #予備 :送れる文字 ｱｲｳ ① 髙"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// UTF-8 としても読めてしまう並びの半角カナ
	if got, want := JIS.Decode([]byte("\x1b(J\xc3\xbd\xc4\x1b(B")), "ﾃｽﾄ"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// T19: 設定と違う文字コードで届いた行も読む。
func TestDecodeMixed(t *testing.T) {
	jis := func(s string) string { return string(JIS.Encode(s)) }
	for name, c := range map[string]struct {
		charset Charset
		line    string
		want    string
	}{
		"JIS に JIS":           {JIS, "PRIVMSG " + jis("#雑談") + " :" + jis("こんばんは abc"), "PRIVMSG #雑談 :こんばんは abc"},
		"JIS に UTF-8":         {JIS, "PRIVMSG #雑談 :こんばんは♥", "PRIVMSG #雑談 :こんばんは♥"},
		"UTF-8 に JIS":         {UTF8, "PRIVMSG #雑談 :" + jis("こんばんは"), "PRIVMSG #雑談 :こんばんは"},
		"JIS に両方":             {JIS, "PRIVMSG #雑談 :" + jis("こんばんは"), "PRIVMSG #雑談 :こんばんは"},
		"JIS に途中で切れた UTF-8":   {JIS, "PRIVMSG #雑談 :こんばんは"[:len("PRIVMSG #雑談 :こんばんは")-1], "PRIVMSG #雑談 :こんばん�"},
		"7 ビットの半角カナ":          {JIS, "\x1b(I123\x1b(B", "ｱｲｳ"},
		"補助漢字":                {JIS, "\x1b$(D0!\x1b(B", "丂"},
		"JIS の途中で切れた行":        {JIS, "\x1b$B$3$s$", "こん�"},
		"ASCII に戻さずに終わる CTCP": {JIS, "\x01ACTION \x1b$B<j\x01", "\x01ACTION 手\x01"},
		"ESC だけの行":            {UTF8, "a\x1b[1mb", "a\x1b[1mb"},
	} {
		if got := c.charset.Decode([]byte(c.line)); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// T20 の一部: 壊れた部分だけが「�」になる。
func TestDecodeBroken(t *testing.T) {
	if got, want := UTF8.Decode([]byte("PRIVMSG #雑談 :前\xff\xfe後")), "PRIVMSG #雑談 :前�後"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// どんなバイト列でも、正しい UTF-8 になり、落ちない
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		b := make([]byte, r.IntN(40))
		for i := range b {
			b[i] = byte(r.UintN(256))
			if r.IntN(6) == 0 {
				b[i] = "\x1b$(BJIDH@"[r.IntN(9)]
			}
		}
		for _, c := range []Charset{UTF8, JIS} {
			if s := c.Decode(b); !utf8.ValidString(s) {
				t.Fatalf("Decode(%q) = %q は UTF-8 ではない", b, s)
			}
		}
	}
}

// T21: 名前もトピックも JIS の行を分解できる。JIS の 2 バイト目には「:」「,」「#」などと同じ値が現れる。
func TestParseJIS(t *testing.T) {
	for _, name := range []string{"#雑談", "#予備の部屋", "#ＡＢＣ", "#〇〇、（仮）"} {
		raw := append([]byte(":hazuki!h@example TOPIC "), JIS.Encode(name)...)
		raw = append(append(raw, " :"...), JIS.Encode("新しい、トピック：その 2")...)
		m, ok := Parse(JIS.Decode(raw))
		if !ok || m.Param(0) != name || m.Param(1) != "新しい、トピック：その 2" {
			t.Errorf("%s: %+v", name, m)
		}
	}
}

// T22: 同じ形の送れる文字に置き換え、行の終わりで ASCII に戻る。
func TestEncodeJIS(t *testing.T) {
	for in, want := range map[string]string{
		"10〜20時、−5度、—":      "10～20時、－5度、―",
		"①ⅡⅢ㈱髙﨑":            "①ⅡⅢ㈱髙﨑",
		"ｱｲｳ":               "ｱｲｳ",
		"\x02太字\x0f\x0304赤": "\x02太字\x0f\x0304赤",
		"か\u3099く\u3099":    "がぐ", // Mac が分けて書く濁点
		"最後が英字 abc":         "最後が英字 abc",
		"送れない♥と👨‍👩‍👧と❤️":    "送れない〓と〓と〓",
	} {
		b := JIS.Encode(in)
		if got := JIS.Decode(b); got != want {
			t.Errorf("Encode(%q) → %q, want %q", in, got, want)
		}
		if !isASCII(b) {
			t.Errorf("Encode(%q) に 8 ビットの文字がある: %q", in, b)
		}
		if i := strings.LastIndexByte(string(b), 0x1b); i >= 0 && string(b[i:i+3]) != "\x1b(B" {
			t.Errorf("Encode(%q) が ASCII に戻っていない: %q", in, b)
		}
	}
}

func TestUnsendable(t *testing.T) {
	if got, want := JIS.Unsendable("おめでとう♥♥🎉 👍🏽 10〜20 ①髙"), []string{"♥", "🎉", "👍🏽"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := JIS.ReplaceUnsendable("10〜20時 ♥👍🏽です"), "10〜20時 〓〓です"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := UTF8.Unsendable("おめでとう♥🎉"); got != nil {
		t.Errorf("UTF-8 ではすべて送れる: %q", got)
	}
}

func TestApproximate(t *testing.T) {
	in := "Café – 料金 ¥100 · ①髙10〜20 ♥👍🏽 ™"
	if got, want := JIS.Approximate(in), "Cafe - 料金 ￥100 ・ ①髙10〜20 〓〓 TM"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := UTF8.Approximate(in); got != in {
		t.Errorf("UTF-8 ではすべて送れる: %q", got)
	}
}

// T15: 分けた行は上限に収まり、つなげると元に戻り、文字の途中で切れない。
func TestSplit(t *testing.T) {
	texts := []string{
		strings.Repeat("今日は天気がいいので、散歩に出かけました。", 15),
		strings.Repeat("あ", 300),
		strings.Repeat("ｱａA亜", 100),
		strings.Repeat("👨‍👩‍👧‍👦🇯🇵が", 60),
		strings.Repeat("word ", 200),
		"短い",
	}
	alphabet := []string{"あ", "漢", "ｶﾞ", "a", " ", "。", "、", "http://example.com/", "が", "é", "👍🏽", "♥", "\x02", "①"}
	r := rand.New(rand.NewPCG(3, 4))
	for range 300 {
		var b strings.Builder
		for range r.IntN(400) {
			b.WriteString(alphabet[r.IntN(len(alphabet))])
		}
		texts = append(texts, b.String())
	}
	for _, c := range []Charset{UTF8, JIS} {
		for _, text := range texts {
			for _, limit := range []int{40, 200, 430} {
				lines := c.Split(text, limit)
				if got := strings.Join(lines, ""); got != text {
					t.Fatalf("つなげても元に戻らない\n got %q\nwant %q", got, text)
				}
				boundaries := map[int]bool{0: true}
				at := 0
				for cluster := range clusters(text) {
					at += len(cluster)
					boundaries[at] = true
				}
				at = 0
				for i, line := range lines {
					if n := len(c.Encode(line)); n > limit {
						t.Fatalf("%d バイトの行がある(上限 %d): %q", n, limit, line)
					}
					if at += len(line); !boundaries[at] {
						t.Fatalf("%d 行目が文字の途中で切れている: %q", i, line)
					}
				}
			}
		}
	}
}

func TestSplitPlace(t *testing.T) {
	// 句読点の後で切る
	lines := UTF8.Split("ひとつめの文です。ふたつめの文です。", 45)
	if want := []string{"ひとつめの文です。", "ふたつめの文です。"}; !slices.Equal(lines, want) {
		t.Errorf("got %q, want %q", lines, want)
	}
	// URL の途中では切らない
	lines = UTF8.Split("これが例のページのアドレスです→http://example.com/abc/def", 70)
	if want := []string{"これが例のページのアドレスです→", "http://example.com/abc/def"}; !slices.Equal(lines, want) {
		t.Errorf("got %q, want %q", lines, want)
	}
}
