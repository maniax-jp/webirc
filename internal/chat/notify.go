package chat

import (
	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/store"
)

// Notification は、端末への通知の内容。
type Notification struct {
	Conv    int64
	Message int64
	Title   string
	Body    string
	Badge   int // アイコンに出す数字。読んでいない、キーワードと 1 対 1 の発言の数
}

// OnNotify は、知らせるように設定された発言が届いたときに呼ぶ処理を決める。Run の前に決めておく。
// f は、すぐに戻らなければならない。
func (h *Hub) OnNotify(f func(Notification)) { h.onNotify = f }

// notify は、知らせるように設定された発言なら、通知を頼む。
func (h *Hub) notify(c *conversation, m *store.Message) {
	if h.onNotify == nil || m == nil || m.Self || m.Kind != store.Privmsg && m.Kind != store.Action {
		return
	}
	level := c.notifyLevel()
	if level == NotifyNone || level == NotifyKeyword && !m.Highlight {
		return
	}
	n := Notification{Conv: c.ID, Message: m.ID, Title: c.Name, Body: irc.StripFormat(m.Body), Badge: h.badge()}
	if c.Network != h.networks[0].cfg.Name {
		n.Title += "(" + c.Network + ")"
	}
	switch {
	case m.Kind == store.Action:
		n.Body = "* " + m.Nick + " " + n.Body
	case c.isChannel():
		n.Body = m.Nick + ": " + n.Body
	}
	h.onNotify(n)
}

// Badge は、いまアイコンに出す数字を返す。
func (h *Hub) Badge() (n int, err error) {
	err = h.do(func() { n = h.badge() })
	return n, err
}

func (h *Hub) badge() int {
	sum := 0
	for _, c := range h.convs {
		switch {
		case !c.Open:
		case c.Kind == store.QueryConv:
			sum += c.unread
		default:
			sum += c.highlight
		}
	}
	return sum
}
