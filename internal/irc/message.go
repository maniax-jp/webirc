// Package irc は、IRC サーバとの通信を受け持つ。行の分解と組み立て、文字コード、接続と再接続を行う。
// チャンネルや参加者の状態は持たない(internal/chat が持つ)。
package irc

import (
	"strings"
)

// Message は、IRC の 1 行を分解したもの。
type Message struct {
	Nick    string // 送り主。サーバから届いた行ではサーバ名が入る
	User    string
	Host    string
	Command string // 大文字にそろえる
	Params  []string
}

// Parse は、文字コードを変換した後の 1 行を分解する。命令のない行では false を返す。
func Parse(line string) (Message, bool) {
	var m Message
	line = strings.TrimRight(line, "\r\n")
	if strings.HasPrefix(line, "@") { // IRCv3 の付加情報は使わない
		_, line, _ = strings.Cut(line, " ")
		line = strings.TrimLeft(line, " ")
	}
	if strings.HasPrefix(line, ":") {
		var prefix string
		prefix, line, _ = strings.Cut(line[1:], " ")
		m.Nick, m.User, m.Host = splitPrefix(prefix)
	}
	for {
		line = strings.TrimLeft(line, " ")
		if line == "" {
			break
		}
		if m.Command != "" && line[0] == ':' {
			m.Params = append(m.Params, line[1:])
			break
		}
		word, rest, _ := strings.Cut(line, " ")
		if m.Command == "" {
			m.Command = strings.ToUpper(word)
		} else {
			m.Params = append(m.Params, word)
		}
		line = rest
	}
	return m, m.Command != ""
}

func splitPrefix(prefix string) (nick, user, host string) {
	nick, host, _ = strings.Cut(prefix, "@")
	nick, user, _ = strings.Cut(nick, "!")
	return nick, user, host
}

// Param は、i 番目(0 から数える)のパラメータを返す。なければ空の文字列を返す。
func (m Message) Param(i int) string {
	if i >= 0 && i < len(m.Params) {
		return m.Params[i]
	}
	return ""
}

// Last は、最後のパラメータを返す。発言の本文や、退出の言葉が入る。
func (m Message) Last() string {
	return m.Param(len(m.Params) - 1)
}

// Prefix は、送り主を「nick!user@host」の形で返す。
func (m Message) Prefix() string {
	s := m.Nick
	if m.User != "" {
		s += "!" + m.User
	}
	if m.Host != "" {
		s += "@" + m.Host
	}
	return s
}

// 改行などが混ざると、別の IRC 命令として解釈されてしまう。送る前に必ず空白へ置き換える。
var lineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\x00", " ")

// Line は、命令とパラメータから、送る 1 行を組み立てる(改行は付けない)。
// 最後のパラメータだけは空白を含んでよい。
func Line(command string, params ...string) string {
	var b strings.Builder
	b.WriteString(command)
	for i, p := range params {
		p = lineBreaks.Replace(p)
		b.WriteByte(' ')
		if i < len(params)-1 {
			b.WriteString(strings.ReplaceAll(p, " ", ""))
			continue
		}
		if p == "" || p[0] == ':' || strings.Contains(p, " ") {
			b.WriteByte(':')
		}
		b.WriteString(p)
	}
	return b.String()
}

// ParseISupport は、サーバが対応している機能の知らせ(005)を読む。値のない項目は空の文字列になる。
func ParseISupport(m Message) map[string]string {
	features := map[string]string{}
	for i, p := range m.Params {
		if i == 0 || i == len(m.Params)-1 && strings.Contains(p, " ") { // 先頭は自分の nick、最後は説明の文
			continue
		}
		name, value, _ := strings.Cut(p, "=")
		features[strings.ToUpper(name)] = value
	}
	return features
}
