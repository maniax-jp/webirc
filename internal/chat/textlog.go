package chat

import (
	"fmt"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/store"
	"github.com/maniax-jp/webirc/internal/textlog"
)

// 日別のテキストログ。tiarra と同じ形で書く

// logReceived は、届いた行を書く。画面に出さないもの(CTCP の要求など)も残す。会話の状態を変える前に呼ぶ。
func (n *network) logReceived(m irc.Message, at time.Time) {
	if !n.hub.logging() {
		return
	}
	full := func(channel string) string { return channel + "@" + n.cfg.Name }
	write := func(channel, format string, args ...any) { n.hub.writeText(channel, fmt.Sprintf(format, args...), at) }
	target := n.features.withoutStatus(m.Param(0))
	c := full(target)
	switch m.Command {
	case "JOIN":
		write(c, "+ %s (%s) to %s", m.Nick, m.Prefix(), c)
	case "PART":
		if len(m.Params) > 1 {
			write(c, "- %s from %s (%s)", m.Nick, c, m.Param(1))
		} else {
			write(c, "- %s from %s", m.Nick, c)
		}
	case "KICK":
		write(c, "- %s by %s from %s (%s)", m.Param(1), m.Nick, c, m.Param(2))
	case "TOPIC":
		write(c, "Topic of channel %s by %s: %s", c, m.Nick, m.Param(1))
	case "INVITE":
		c = full(m.Param(1))
		write(c, "Invited by %s: %s", m.Nick, c)
	case "MODE":
		if n.features.isChannel(target) {
			write(c, "Mode by %s: %s %s", m.Nick, c, strings.Join(m.Params[1:], " "))
		}
	case "NICK", "QUIT":
		line := fmt.Sprintf("! %s (%s)", m.Nick, m.Param(0))
		if m.Command == "NICK" {
			line = m.Nick + " -> " + m.Param(0)
			if n.isMe(m.Nick) {
				line = "My nick is changed (" + line + ")"
			}
		}
		for _, c := range n.conversations() {
			if c.isChannel() && c.member(m.Nick) != nil {
				n.hub.writeText(full(c.Name), line, at)
			}
		}
	case "PRIVMSG", "NOTICE":
		nick := m.Nick
		if nick == "" { // 送り主のない知らせ
			nick = n.nick
		}
		mark := map[string][4]string{"PRIVMSG": {"<", ">", "-", "-"}, "NOTICE": {"(", ")", "=", "="}}[m.Command]
		if n.features.isChannel(target) {
			write(c, "%s%s:%s%s %s", mark[0], c, nick, mark[1], m.Param(1))
		} else {
			write(textlog.Private, "%s%s%s %s", mark[2], nick, mark[3], m.Param(1))
		}
	}
}

// logSent は、自分の発言を書く。
func (h *Hub) logSent(c *conversation, m store.Message, at time.Time) {
	if !h.logging() {
		return
	}
	before, after, text := ">", "<", m.Body
	switch m.Kind {
	case store.Notice:
		before, after = ")", "("
	case store.Action:
		text = actionStart + text + actionEnd
	}
	channel, to := textlog.Private, c.Name+"@"+c.Network
	if c.isChannel() {
		channel, to = to, to+":"+m.Nick
	}
	h.writeText(channel, before+to+after+" "+text, at)
}

func (h *Hub) logging() bool { return h.text != nil && h.cfg.Log.Text }

// writeText は、1 行を書く。書けなくても続ける。同じところで失敗し続けても、知らせるのは最初の 1 回だけ。
func (h *Hub) writeText(channel, line string, at time.Time) {
	err := h.text.Write(channel, line, at)
	if err != nil && !h.textFailed[channel] {
		h.alert("テキストログを書けません", err)
	}
	if err != nil {
		h.textFailed[channel] = true
	} else {
		delete(h.textFailed, channel)
	}
}
