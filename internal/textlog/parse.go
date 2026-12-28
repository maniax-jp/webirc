package textlog

import (
	"regexp"
	"strings"

	"github.com/maniax-jp/webirc/internal/store"
)

// entry は、ログの 1 行を読み取ったもの。
type entry struct {
	second  int    // 0 時からの秒
	channel string // チャンネル。1 対 1 と、行に書かれていないとき(改名と切断)は空
	network string // わからなければ空
	partner string // 1 対 1 の相手
	message store.Message
}

const (
	place = `(\S+)@([^\s@:<(]+)` // 「#名前@ネットワーク」
)

// 行の形。上から順に調べる。
var shapes = []struct {
	pattern *regexp.Regexp
	kind    store.Kind
	fields  string // かっこの中身。c: チャンネル、w: ネットワーク、p: 1 対 1 の相手、n: 人、t: 新しい nick やキックされた人、b: 本文
	self    bool
}{
	{regexp.MustCompile(`^<` + place + `:([^\s>]+)> (.*)$`), store.Privmsg, "cwnb", false},
	{regexp.MustCompile(`^\(` + place + `:([^\s)]+)\) (.*)$`), store.Notice, "cwnb", false},
	{regexp.MustCompile(`^>` + place + `:([^\s<]+)< (.*)$`), store.Privmsg, "cwnb", true},
	{regexp.MustCompile(`^\)` + place + `:([^\s(]+)\( (.*)$`), store.Notice, "cwnb", true},
	{regexp.MustCompile(`^-(\S+?)- (.*)$`), store.Privmsg, "pb", false},
	{regexp.MustCompile(`^=(\S+?)= (.*)$`), store.Notice, "pb", false},
	{regexp.MustCompile(`^>` + place + `< (.*)$`), store.Privmsg, "pwb", true},
	{regexp.MustCompile(`^\)` + place + `\( (.*)$`), store.Notice, "pwb", true},
	{regexp.MustCompile(`^\+ [@+]*(\S+) \((\S*)\) to ` + place + `$`), store.Join, "nbcw", false},
	{regexp.MustCompile(`^- (\S+) by (\S*) from ` + place + ` \((.*)\)$`), store.Kick, "tncwb", false},
	{regexp.MustCompile(`^- (\S+) from ` + place + `(?: \((.*)\))?$`), store.Part, "ncwb", false},
	{regexp.MustCompile(`^Topic of channel ` + place + ` by (\S*): (.*)$`), store.Topic, "cwnb", false},
	{regexp.MustCompile(`^Mode by (\S*): ` + place + ` (.*)$`), store.Mode, "ncwb", false},
	{regexp.MustCompile(`^Invited by (\S*): ` + place + `$`), store.Invite, "ncw", false},
	{regexp.MustCompile(`^My nick is changed \((\S+) -> (\S+)\)$`), store.Nick, "nt", true},
	{regexp.MustCompile(`^(\S+) -> (\S+)$`), store.Nick, "nt", false},
	{regexp.MustCompile(`^! (\S*) \((.*)\)$`), store.Quit, "nb", false},
}

// parse は、ログの 1 行を読み取る。読めなければ false を返す。
func parse(line string) (entry, bool) {
	second, line, ok := cutTime(line)
	if !ok {
		return entry{}, false
	}
	for _, s := range shapes {
		found := s.pattern.FindStringSubmatch(line)
		if found == nil {
			continue
		}
		e := entry{second: second, message: store.Message{Kind: s.kind, Self: s.self}}
		for i, field := range s.fields {
			value := found[i+1]
			switch field {
			case 'c':
				e.channel = value
			case 'w':
				e.network = value
			case 'p':
				e.partner = value
			case 'n':
				e.message.Nick = value
			case 't':
				e.message.Target = value
			case 'b':
				e.message.Body = value
			}
		}
		switch s.kind {
		case store.Join: // 「nick!user@host」から、user@host だけを残す
			_, e.message.Body, _ = strings.Cut(e.message.Body, "!")
		case store.Invite:
			e.message.Body = e.channel
		}
		return e, true
	}
	return entry{}, false
}

// cutTime は、行の始めの「21:12:05 」か「21:12 」を読む。
func cutTime(line string) (second int, rest string, ok bool) {
	clock, rest, ok := strings.Cut(line, " ")
	if !ok || len(clock) != 5 && len(clock) != 8 {
		return 0, "", false
	}
	for i, limit := 0, 24; i < len(clock); i, limit = i+3, 60 {
		tens, ones := clock[i]-'0', clock[i+1]-'0'
		n := int(tens)*10 + int(ones)
		if tens > 9 || ones > 9 || n >= limit || i > 0 && clock[i-1] != ':' {
			return 0, "", false
		}
		second = second*60 + n
	}
	if len(clock) == 5 {
		second *= 60
	}
	return second, rest, true
}
