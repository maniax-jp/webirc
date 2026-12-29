package chat

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/irc"
)

// Problem は、操作を受け付けられない理由。そのまま利用者に見せる。
type Problem string

func (p Problem) Error() string { return string(p) }

const (
	errOffline   = Problem("IRC につながっていません")
	errNoConv    = Problem("会話が見つかりません")
	errNotJoined = Problem("このチャンネルに参加していません")
	errNoAnswer  = Problem("サーバから返事がありません")
)

// answerWait は、操作の結果をサーバが返すまで待つ時間。
const answerWait = 15 * time.Second

// waiter は、操作の結果を待つ。
type waiter struct {
	// match は、届いた行がこの操作の結果かを調べる。失敗を知らせる行なら、その理由を返す。
	match func(m irc.Message) (done bool, err error)
	// success は、成功したときに、状態の書き換えが済んでから呼ぶ。
	success func()

	net    *network
	result chan error
	conv   int64 // 成功したときに開く会話
}

func (n *network) wait(match func(irc.Message) (bool, error), success func()) *waiter {
	w := &waiter{match: match, success: success, net: n, result: make(chan error, 1)}
	n.waiters = append(n.waiters, w)
	return w
}

// takeWaiter は、届いた行を待っていたものがあれば、取り出して返す。
func (n *network) takeWaiter(m irc.Message) (*waiter, error) {
	for i, w := range n.waiters {
		if done, err := w.match(m); done {
			n.waiters = slices.Delete(n.waiters, i, i+1)
			return w, err
		}
	}
	return nil, nil
}

func (w *waiter) finish(err error) {
	if err == nil && w.success != nil {
		w.success()
	}
	w.result <- err
}

// outcome は、操作の結果を待つ。Hub の処理の外で呼ぶ。
func (w *waiter) outcome(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, answerWait)
	defer cancel()
	select {
	case err := <-w.result:
		return err
	case <-w.net.hub.closed:
		return ErrClosed
	case <-ctx.Done():
		w.net.hub.post(func() {
			w.net.waiters = slices.DeleteFunc(w.net.waiters, func(x *waiter) bool { return x == w })
		})
		return errNoAnswer
	}
}

// operate は、操作 start を行い、結果を待つ。開く会話があれば、その番号を返す。
func (h *Hub) operate(ctx context.Context, start func() (*waiter, error)) (int64, error) {
	var (
		w   *waiter
		err error
	)
	if closed := h.do(func() { w, err = start() }); closed != nil {
		return 0, closed
	}
	if err != nil || w == nil {
		return 0, err
	}
	err = w.outcome(ctx)
	return w.conv, err
}

func (h *Hub) network(name string) (*network, error) {
	for _, n := range h.networks {
		if n.cfg.Name == name {
			return n, nil
		}
	}
	return nil, Problem("ネットワークが見つかりません: " + name)
}

// conversation は、操作の対象の会話を返す。
func (h *Hub) conversation(id int64) (*conversation, error) {
	if c := h.convs[id]; c != nil && c.net != nil {
		return c, nil
	}
	return nil, errNoConv
}

// with は、会話に対する、結果を待たない操作を行う。
func (h *Hub) with(id int64, f func(c *conversation) error) error {
	var err error
	if closed := h.do(func() {
		var c *conversation
		if c, err = h.conversation(id); err == nil {
			err = f(c)
		}
	}); closed != nil {
		return closed
	}
	return err
}

// Join は、チャンネルに参加し、その会話の番号を返す。失敗すると、サーバが知らせてきた理由を返す。
func (h *Hub) Join(ctx context.Context, network, name, key string) (int64, error) {
	return h.operate(ctx, func() (*waiter, error) {
		n, err := h.network(network)
		if err != nil {
			return nil, err
		}
		return n.startJoin(strings.TrimSpace(name), strings.TrimSpace(key))
	})
}

func (n *network) startJoin(name, key string) (*waiter, error) {
	if !n.online {
		return nil, errOffline
	}
	if !n.features.isChannel(name) || len(name) == 1 || strings.ContainsAny(name+key, " ,\r\n\x00\a") {
		return nil, Problem("チャンネル名は # で始めてください。空白とカンマは使えません")
	}
	c := n.find(name)
	if c != nil && c.joined && !c.leaving { // すでに参加しているので、待たずに終わる
		w := &waiter{net: n, result: make(chan error, 1), conv: c.ID}
		w.finish(nil)
		return w, nil
	}
	if key == "" { // 前に使ったキーで入り直す
		key = n.keyOf(name)
	}
	if c != nil {
		c.unwanted = false
	}
	if ch := (irc.Channel{Name: name, Key: key}); c != nil && c.leaving {
		c.returning = &ch
	} else {
		n.client.Join(ch)
	}
	var w *waiter
	w = n.wait(func(m irc.Message) (bool, error) {
		if m.Command == "JOIN" {
			return n.isMe(m.Nick) && n.features.same(m.Param(0), name), nil
		}
		if isJoinFailure(m.Command) && n.features.same(m.Param(1), name) {
			return true, Problem("参加できません: " + problemText(m))
		}
		return false, nil
	}, func() {
		if c := n.find(name); c != nil {
			c.AutoJoin, c.JoinKey = true, key
			n.hub.save(c)
			w.conv = c.ID
		}
	})
	return w, nil
}

// keyOf は、チャンネルに入るときに使うキーを返す。
func (n *network) keyOf(channel string) string {
	for _, ch := range n.cfg.AutoJoin() {
		if ch.Key != "" && n.features.same(ch.Name, channel) {
			return ch.Key
		}
	}
	if c := n.find(channel); c != nil {
		return c.JoinKey
	}
	return ""
}

// Close は、会話を一覧から消す。チャンネルなら退出する。
func (h *Hub) Close(id int64, reason string) error {
	return h.with(id, func(c *conversation) error {
		h.close(c, reason)
		return nil
	})
}

func (h *Hub) close(c *conversation, reason string) {
	c.unwanted, c.returning = !c.joined && c.net.online, nil
	if c.joined {
		params := []string{c.Name}
		if reason != "" {
			params = append(params, reason)
		}
		c.leaving = c.net.client.Send(irc.Line("PART", params...), "")
	}
	c.Open, c.AutoJoin, c.JoinKey, c.problem = false, false, "", ""
	h.save(c)
	h.update(c)
}

// OpenQuery は、1 対 1 の会話を開き、その番号を返す。
func (h *Hub) OpenQuery(ctx context.Context, network, nick string) (int64, error) {
	return h.operate(ctx, func() (*waiter, error) {
		n, err := h.network(network)
		if err != nil {
			return nil, err
		}
		c, err := n.openQuery(strings.TrimSpace(nick))
		if err != nil {
			return nil, err
		}
		w := &waiter{net: n, result: make(chan error, 1), conv: c.ID}
		w.finish(nil)
		return w, nil
	})
}

func (n *network) openQuery(nick string) (*conversation, error) {
	if nick == "" || n.features.isChannel(nick) || strings.ContainsAny(nick, " ,!@*?\r\n\x00") {
		return nil, Problem("nick の書き方が正しくありません: " + nick)
	}
	c := n.open(nick)
	if c == nil {
		return nil, Problem("会話を作れません")
	}
	if !c.Open {
		c.Open = true
		n.hub.save(c)
		n.hub.update(c)
	}
	return c, nil
}

// SetTopic は、トピックを変える。
func (h *Hub) SetTopic(ctx context.Context, id int64, topic string) error {
	_, err := h.operate(ctx, func() (*waiter, error) {
		c, err := h.conversation(id)
		if err != nil {
			return nil, err
		}
		return h.startTopic(c, topic)
	})
	return err
}

func (h *Hub) startTopic(c *conversation, topic string) (*waiter, error) {
	n := c.net
	if !c.joined {
		return nil, errNotJoined
	}
	if bad := n.charset().Unsendable(topic); len(bad) > 0 {
		return nil, Problem("このネットワークでは送れない文字があります: " + strings.Join(bad, " "))
	}
	if !n.client.Send(irc.Line("TOPIC", c.Name, topic), "") {
		return nil, errOffline
	}
	name := c.Name
	return n.wait(func(m irc.Message) (bool, error) {
		switch m.Command {
		case "TOPIC":
			return n.isMe(m.Nick) && n.features.same(m.Param(0), name), nil
		case "403", "442", "461", "477", "482":
			if n.features.same(m.Param(1), name) {
				return true, Problem("トピックを変えられません: " + problemText(m))
			}
		}
		return false, nil
	}, nil), nil
}

// SetNotify は、会話の通知の範囲を変える。空にすると初期値に戻る。
func (h *Hub) SetNotify(id int64, level string) error {
	switch level {
	case "", NotifyAll, NotifyKeyword, NotifyNone:
	default:
		return Problem("通知の範囲が正しくありません: " + level)
	}
	return h.with(id, func(c *conversation) error {
		c.Notify = level
		h.save(c)
		h.update(c)
		return nil
	})
}

// Members は、チャンネルの参加者を返す。
func (h *Hub) Members(id int64) ([]Member, error) {
	list := []Member{}
	err := h.with(id, func(c *conversation) error {
		list = c.memberList()
		return nil
	})
	return list, err
}

// MarkRead は、会話を message まで読んだことにする。すべての端末に伝わる。
func (h *Hub) MarkRead(id, message int64) error {
	return h.with(id, func(c *conversation) error {
		h.markRead(c, message)
		return nil
	})
}

func (h *Hub) markRead(c *conversation, message int64) {
	message = min(message, h.store.LastID())
	if message <= c.ReadID {
		return
	}
	c.ReadID = message
	var err error
	if c.unread, c.highlight, err = h.store.Unread(c.ID, c.Kind, message); err != nil {
		h.alert("未読の数を調べられません", err)
	}
	h.save(c)
	h.broadcast("read", ReadEvent{ID: c.ID, ReadID: c.ReadID, Unread: c.unread, Highlight: c.highlight})
}

// ReadEvent は、読んだ位置が変わったことを知らせる。
type ReadEvent struct {
	ID        int64 `json:"id"`
	ReadID    int64 `json:"readId"`
	Unread    int   `json:"unread"`
	Highlight int   `json:"highlight"`
}

// MarkAllRead は、すべての会話を message まで読んだことにする。
func (h *Hub) MarkAllRead(message int64) error {
	return h.do(func() {
		for _, c := range h.convs {
			if c.unread > 0 {
				h.markRead(c, message)
			}
		}
	})
}
