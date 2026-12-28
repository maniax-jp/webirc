package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/store"
)

// Speech は、画面で打たれた文。
type Speech struct {
	Text     string `json:"text"`
	ClientID string `json:"clientId"` // 画面が発言ごとに付ける識別子
	Replace  bool   `json:"replace"`  // 送れない文字を「〓」に置き換える
	Check    bool   `json:"check"`    // 送らずに、前に送り終えたかだけを確かめる
}

// SendResult は、発言や命令を受け付けた結果。
type SendResult struct {
	Queued     bool     `json:"queued,omitempty"`     // 発言として受け付けた。送り終えると message の知らせが届く
	Unsendable []string `json:"unsendable,omitempty"` // このネットワークでは送れない文字。送っていないので、確認が要る
	Open       int64    `json:"open,omitempty"`       // 次に開く会話
	Done       bool     `json:"done,omitempty"`       // 同じ識別子の発言を、前に送り終えている
	Rest       string   `json:"rest,omitempty"`       // 確かめただけのとき、まだ送っていない分
}

// send は、送っている途中の発言。長い発言や複数行の発言は、いくつかの行に分けて送る。
type send struct {
	clientID string // 画面が付けた識別子。自動処理で送るものは空
	text     string // 元の文
	conv     *conversation
	kind     store.Kind
	command  string // 「/me 」など。普通の発言なら空
	parts    []part // まだ送っていない分
	done     int    // 送った行の数
}

type part struct {
	text    string
	newLine bool // 元の文で、この前に改行があったか
}

// rest は、まだ送っていない分を、入力欄に戻せる形で返す。
func (s *send) rest() string {
	var b strings.Builder
	for i, p := range s.parts {
		if p.newLine && i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(p.text)
	}
	text := b.String()
	if text == "" {
		return ""
	}
	if s.command == "" && text[0] == '/' {
		return "/" + text // 命令と間違えられないようにする
	}
	return s.command + text
}

const maxClientID = 64

// Send は、画面で打たれた文を送る。「/」で始まれば命令として扱う。
//
// 返事を受け取れなかった画面が、同じ文と識別子で送り直しても、まだ送っていない分だけを送る。
func (h *Hub) Send(ctx context.Context, id int64, s Speech) (SendResult, error) {
	if s.ClientID == "" || len(s.ClientID) > maxClientID || strings.Contains(s.ClientID, "/") {
		return SendResult{}, Problem("送信の識別子が正しくありません")
	}
	var result SendResult
	open, err := h.operate(ctx, func() (w *waiter, err error) {
		c, err := h.conversation(id)
		if err != nil {
			return nil, err
		}
		lines := cleanLines(s.Text)
		if len(lines) == 0 {
			return nil, Problem("発言が空です")
		}
		if escaped, ok := strings.CutPrefix(lines[0], "//"); ok {
			lines[0] = "/" + escaped
		} else if command, ok := strings.CutPrefix(lines[0], "/"); ok {
			if len(lines) > 1 {
				return nil, Problem("「/」で始まる命令は、1 行だけで送ってください(発言として送るときは「//」で始めてください)")
			}
			result, w, err = h.command(c, command, s)
			return w, err
		}
		result, err = h.speak(c, store.Privmsg, "", lines, s)
		return nil, err
	})
	if open != 0 {
		result.Open = open
	}
	return result, err
}

var unwanted = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x00", "", "\x01", "")

// cleanLines は、文を行に分け、空行を除く。
func cleanLines(text string) []string {
	var lines []string
	for line := range strings.SplitSeq(unwanted.Replace(text), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// speak は、発言を送る順番待ちに入れる。
func (h *Hub) speak(c *conversation, kind store.Kind, command string, lines []string, s Speech) (SendResult, error) {
	if h.sends[s.ClientID] != nil { // 送っている途中
		return SendResult{Queued: true}, nil
	}
	done, err := h.store.CountSent(s.ClientID)
	if err != nil {
		return SendResult{}, err
	}
	charset := c.net.charset()
	bad := charset.Unsendable(strings.Join(lines, ""))
	if len(bad) > 0 && s.Replace {
		for i := range lines {
			lines[i] = charset.ReplaceUnsendable(lines[i])
		}
		bad = nil
	}
	parts := c.split(kind, lines)
	if done >= len(parts) {
		return SendResult{Done: true}, nil
	}
	text := strings.Join(lines, "\n")
	pending := &send{clientID: s.ClientID, text: text, conv: c, kind: kind, command: command, parts: parts[done:], done: done}
	if s.Check {
		return SendResult{Rest: pending.rest()}, nil
	}
	if err := h.cannotSpeak(c); err != nil {
		return SendResult{}, err
	}
	if len(bad) > 0 {
		return SendResult{Unsendable: bad}, nil
	}
	if err := h.queue(s.ClientID, pending); err != nil {
		return SendResult{}, err
	}
	return SendResult{Queued: true}, nil
}

func (h *Hub) cannotSpeak(c *conversation) error {
	switch {
	case c.Kind == store.ServerConv:
		return Problem("ここには発言できません。「/」で始まる命令は使えます")
	case c.net == nil || !c.net.online: // 設定を読み直して、ネットワークがなくなることもある
		return errOffline
	case c.isChannel() && !c.joined:
		return errNotJoined
	}
	return nil
}

func (h *Hub) queue(key string, s *send) error {
	for i, p := range s.parts {
		if s.conv.net.client.Send(s.conv.line(s.kind, p.text), key) {
			continue
		}
		if i == 0 {
			return errOffline
		}
		break // ちょうど切れた。残りは、切断の知らせが届いたときに「送れなかった」にする
	}
	h.sends[key] = s
	return nil
}

const actionStart, actionEnd = "\x01ACTION ", "\x01"

func (c *conversation) line(kind store.Kind, text string) string {
	switch kind {
	case store.Action:
		return irc.Line("PRIVMSG", c.Name, actionStart+text+actionEnd)
	case store.Notice:
		return irc.Line("NOTICE", c.Name, text)
	}
	return irc.Line("PRIVMSG", c.Name, text)
}

const (
	maxLine     = 512 // IRC の 1 行の上限(改行を含む)
	unknownMask = 80  // 自分のホスト名がまだわからないときの見積もり
)

// room は、相手に届くときの行が 512 バイトに収まるように、本文に使える長さを返す。
func (c *conversation) room(kind store.Kind) int {
	n := c.net
	mask := len(n.mask)
	if mask == 0 {
		mask = unknownMask
	}
	// 「:nick!user@host PRIVMSG #a :」の長さ。送るまでの間に nick が元に戻ることもあるので、長いほうで計算する
	overhead := len(":!  :\r\n") + max(len(n.nick), len(n.cfg.Nick)) + mask + len("PRIVMSG") + len(n.charset().Encode(c.Name))
	if kind == store.Action {
		overhead += len(actionStart + actionEnd)
	}
	return maxLine - overhead
}

// split は、発言を、1 行で送れる長さに分ける。
func (c *conversation) split(kind store.Kind, lines []string) []part {
	var parts []part
	for _, line := range lines {
		for i, piece := range c.net.charset().Split(line, c.room(kind)) {
			parts = append(parts, part{text: piece, newLine: i == 0})
		}
	}
	return parts
}

// sent は、行を送り終えたときに、発言として保存する。
func (h *Hub) sent(key string, at time.Time) {
	s := h.sends[key]
	if s == nil {
		return
	}
	c := s.conv
	m := store.Message{Kind: s.kind, Nick: c.net.nick, Body: s.parts[0].text, Self: true, ClientID: s.clientID}
	if s.done > 0 {
		m.ClientID = fmt.Sprintf("%s/%d", s.clientID, s.done)
	}
	s.parts = s.parts[1:]
	s.done++
	if len(s.parts) == 0 {
		delete(h.sends, key)
	}
	h.logSent(c, m, at)
	if s.clientID == "" { // 自動処理の文。読んだことにはしない
		h.titles--
		h.add(c, m, at)
		return
	}
	if len(s.parts) == 0 && s.kind != store.Notice {
		h.postTitles(c, s.text) // 投稿は、この発言を保存した後になる
	}
	saved := h.record(c, m, at)
	extra := messageExtra{ClientID: s.clientID, Rest: s.rest()}
	if saved == nil { // 保存に失敗しても、送れたことは伝える(伝えないと、画面が送り直してしまう)
		h.broadcast("sent", extra)
		return
	}
	h.announce(c, saved, extra)
	h.markRead(c, saved.ID) // 自分が話した会話は、そこまで読んでいる
}

// failSends は、接続が切れて送れなかった発言を、画面に知らせる。
func (h *Hub) failSends(n *network) {
	for key, s := range h.sends {
		if s.conv.net == n {
			delete(h.sends, key)
			if s.clientID == "" {
				h.titles--
				continue
			}
			h.broadcast("failed", FailedEvent{ClientID: s.clientID, Conv: s.conv.ID, Rest: s.rest()})
		}
	}
}

// FailedEvent は、受け付けた発言を、送る前に接続が切れたことを知らせる。
type FailedEvent struct {
	ClientID string `json:"clientId"`
	Conv     int64  `json:"conv"`
	Rest     string `json:"rest"` // 送れなかった分
}
