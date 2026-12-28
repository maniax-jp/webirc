package chat

import (
	"slices"
	"testing"

	"github.com/maniax-jp/webirc/internal/irc"
)

func supports(t *testing.T, line string) features {
	t.Helper()
	m, ok := irc.Parse(line)
	if !ok {
		t.Fatal(line)
	}
	f := defaultFeatures()
	f.update(m)
	return f
}

func TestFold(t *testing.T) {
	old := defaultFeatures()
	ascii := supports(t, ":s 005 me CASEMAPPING=ascii :are supported")
	strict := supports(t, ":s 005 me CASEMAPPING=strict-rfc1459 :are supported")
	for _, c := range []struct {
		a, b               string
		old, ascii, strict bool
	}{
		{"#Abc", "#aBC", true, true, true},
		{"nick[a]\\", "NICK{A}|", true, false, true},
		{"a^", "a~", true, false, false},
		{"#雑談", "#雑談", true, true, true},
		{"#ＡＢＣ", "#ａｂｃ", false, false, false}, // 全角の英字は別の文字
	} {
		if got := []bool{old.same(c.a, c.b), ascii.same(c.a, c.b), strict.same(c.a, c.b)}; !slices.Equal(got, []bool{c.old, c.ascii, c.strict}) {
			t.Errorf("%q と %q: got %v", c.a, c.b, got)
		}
	}
}

func TestParseModes(t *testing.T) {
	f := supports(t, ":s 005 me PREFIX=(qaohv)~&@%+ CHANMODES=beI,k,l,imnpst MODES=5 :are supported")
	if f.maxModes != 5 || f.prefixModes != "qaohv" {
		t.Errorf("読み違い: %+v", f)
	}
	for _, c := range []struct {
		params []string
		want   []modeChange
	}{
		{[]string{"+o", "kuro"}, []modeChange{{true, 'o', "kuro"}}},
		{[]string{"+tn-v", "kuro"}, []modeChange{{true, 't', ""}, {true, 'n', ""}, {false, 'v', "kuro"}}},
		{[]string{"+kl-b", "kagi", "50", "*!*@x"}, []modeChange{{true, 'k', "kagi"}, {true, 'l', "50"}, {false, 'b', "*!*@x"}}},
		{[]string{"-lk", "*"}, []modeChange{{false, 'l', ""}, {false, 'k', "*"}}}, // 外すときの l は値を伴わない
		{[]string{"+b"}, []modeChange{{true, 'b', ""}}},                           // 一覧の問い合わせ
		{nil, nil},
	} {
		if got := f.parseModes(c.params); !slices.Equal(got, c.want) {
			t.Errorf("%q: got %+v, want %+v", c.params, got, c.want)
		}
	}
}

func TestSymbols(t *testing.T) {
	f := supports(t, ":s 005 me PREFIX=(qaohv)~&@%+ :are supported")
	if s, n := f.splitSymbols("@+kuro"); s != "@+" || n != "kuro" {
		t.Errorf("got %q, %q", s, n)
	}
	if got := f.sortSymbols("+", '@', 0); got != "@+" {
		t.Errorf("足した結果が %q", got)
	}
	if got := f.sortSymbols("@+", 0, '@'); got != "+" {
		t.Errorf("外した結果が %q", got)
	}
}
