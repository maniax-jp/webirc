package chat

import (
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/irc"
)

// 自動処理: 新しいチャンネルのモード、オペ権限を渡す、オペ権限を取り戻す

// canOp は、その記号の権限で、ほかの人にオペ権限を渡せるかを返す。
func (f *features) canOp(symbols string) bool {
	return symbols != "" && strings.IndexByte(f.prefixSymbols, symbols[0]) <= strings.IndexByte(f.prefixModes, 'o')
}

func (c *conversation) hasOp(nick string) bool {
	m := c.member(nick)
	return m != nil && c.net.features.canOp(m.symbols)
}

// alone は、チャンネルにいるのが自分だけかを返す。
func (c *conversation) alone() bool {
	return c.joined && !c.entering && len(c.members) == 1 && c.member(c.net.nick) != nil
}

// entered は、チャンネルに入り、参加者の一覧がそろったときに呼ぶ。
func (n *network) entered(c *conversation) {
	if r := c.regain; r != nil {
		c.regain = nil
		n.restore(c, r)
		return
	}
	modes := n.hub.cfg.Auto.NewChannelMode
	if modes != "" && c.alone() && c.hasOp(n.nick) { // 自分が作ったチャンネル
		n.client.Send(irc.Line("MODE", c.Name, modes), "")
	}
}

// after は、d がたってから、Hub の処理の中で f を実行する。
func (h *Hub) after(d time.Duration, f func()) *time.Timer {
	return time.AfterFunc(d, func() { h.post(f) })
}

// ---- 入ってきた人に、オペ権限を渡す ----

const (
	grantGather = 200 * time.Millisecond // 同時に入ってきた人をまとめるために待つ時間
	grantEvery  = time.Second
	grantAtOnce = 3
)

// grant は、オペ権限を渡す相手。
type grant struct {
	conv *conversation
	who  *member
}

// wanted は、いまも渡す必要があるかを返す。抜けた人は、入り直していても別の人とみなす。
func (g grant) wanted() bool {
	c := g.conv
	return c.joined && c.member(g.who.nick) == g.who && !c.net.features.canOp(g.who.symbols) && c.hasOp(c.net.nick)
}

// welcome は、入ってきた人に、少し待ってからオペ権限を渡す。
func (n *network) welcome(c *conversation, nick string) {
	auto := &n.hub.cfg.Auto
	if !auto.GiveOp || !c.hasOp(n.nick) {
		return
	}
	g := grant{c, c.member(nick)}
	shortest, longest := auto.OpWait()
	wait := shortest + time.Duration(rand.IntN(int((longest-shortest)/time.Second)+1))*time.Second
	n.hub.after(wait, func() {
		if !g.wanted() {
			return
		}
		n.grants = append(n.grants, g)
		if !n.granting {
			n.granting = true
			n.hub.after(grantGather, n.grantNext)
		}
	})
}

// grantNext は、待っている人に少しずつ渡す。分裂から戻ってきたときなど、大勢が同時に入ってきても、送りすぎない。
func (n *network) grantNext() {
	n.grants = slices.DeleteFunc(n.grants, func(g grant) bool { return !g.wanted() })
	if len(n.grants) == 0 {
		n.granting = false
		return
	}
	c, limit := n.grants[0].conv, min(grantAtOnce, n.features.maxModes)
	var nicks []string
	n.grants = slices.DeleteFunc(n.grants, func(g grant) bool {
		if g.conv != c || len(nicks) == limit {
			return false
		}
		nicks = append(nicks, g.who.nick)
		return true
	})
	n.client.Send(modeLine(c, 'o', nicks), "")
	n.hub.after(grantEvery, n.grantNext)
}

// modeLine は、同じ種類のモードを、値の数だけ付ける行を作る。
func modeLine(c *conversation, mode byte, values []string) string {
	params := append([]string{c.Name, "+" + strings.Repeat(string(mode), len(values))}, values...)
	return irc.Line("MODE", params...)
}

// ---- 権限のないまま一人になったとき、入り直してオペ権限を取り戻す ----

const (
	regainWait  = 10 * time.Second // チャンネルの状態を調べる時間の上限
	regainPause = 10 * time.Minute // 入り直しても権限が付かなかったときに、次に試すまでの間隔
)

// regain は、入り直す前に控えた、チャンネルの状態。
type regain struct {
	topic     string
	modes     []string          // MODE に渡す形(例: +ntl 10)
	lists     map[byte][]string // 禁止、例外、招待のリスト
	pending   []string          // まだ届いていない返事の番号。頼んだ順
	rejoining bool              // 控え終えて、入り直している
}

// lists は、控えるリスト。モードの文字と、中身を知らせる番号、終わりを知らせる番号。
var lists = []struct {
	mode      byte
	item, end string
}{{'b', "367", "368"}, {'e', "348", "349"}, {'I', "346", "347"}}

// powerless は、オペ権限のないまま一人でいるかを返す。「+」で始まるチャンネルには、オペ権限がない。
func (c *conversation) powerless() bool {
	return c.alone() && !c.hasOp(c.net.nick) && c.Name[0] != '+'
}

// left は、誰かが抜けたときに呼ぶ。
func (n *network) left(c *conversation) {
	if !n.hub.cfg.Auto.RegainOp || c.regain != nil || !c.powerless() || time.Now().Before(c.regainAfter) {
		return
	}
	r := &regain{topic: c.topic, lists: map[byte][]string{}, pending: []string{"324"}}
	c.regain = r
	n.client.Send(irc.Line("MODE", c.Name), "")
	for _, l := range lists {
		if strings.IndexByte(n.features.listModes, l.mode) >= 0 {
			r.pending = append(r.pending, l.end)
			n.client.Send(irc.Line("MODE", c.Name, "+"+string(l.mode)), "")
		}
	}
	n.hub.after(regainWait, func() {
		if c.regain == r && !r.rejoining { // 返事がそろわない。わかった分だけで進める
			n.rejoin(c, r)
		}
	})
}

// collect は、控えるために調べた結果の行なら、受け取って true を返す。
func (n *network) collect(m irc.Message) bool {
	switch m.Command {
	case "324", "346", "347", "348", "349", "367", "368", "482":
	default:
		return false
	}
	c := n.find(m.Param(1))
	if c == nil || c.regain == nil || c.regain.rejoining {
		return false
	}
	r := c.regain
	end := m.Command
	switch end {
	case "324":
		r.modes = m.Params[2:]
	case "482": // オペ権限がないと見られないリスト
		end = r.pending[0]
	}
	for _, l := range lists {
		if m.Command == l.item {
			r.lists[l.mode] = append(r.lists[l.mode], m.Param(2))
		}
	}
	r.pending = slices.DeleteFunc(r.pending, func(number string) bool { return number == end })
	if len(r.pending) == 0 {
		n.rejoin(c, r)
	}
	return true
}

// rejoin は、いったん抜ける。サーバが受け付けたら、onPart で入り直す。
func (n *network) rejoin(c *conversation, r *regain) {
	if !c.powerless() { // 調べている間に、人が入ってきたか、権限をもらった
		c.regain = nil
		return
	}
	n.hub.log.Info("オペ権限を取り戻すため、入り直す", "ネットワーク", n.cfg.Name, "チャンネル", c.Name)
	r.rejoining = true
	n.client.Send(irc.Line("PART", c.Name), "")
}

// restore は、入り直したチャンネルを、元の状態に戻す。
func (n *network) restore(c *conversation, r *regain) {
	if !c.hasOp(n.nick) {
		c.regainAfter = time.Now().Add(regainPause)
		return
	}
	if len(r.modes) > 0 && len(r.modes[0]) > 1 {
		n.client.Send(irc.Line("MODE", append([]string{c.Name}, r.modes...)...), "")
	}
	for _, l := range lists {
		for masks := range slices.Chunk(r.lists[l.mode], min(3, n.features.maxModes)) {
			n.client.Send(modeLine(c, l.mode, masks), "")
		}
	}
	if r.topic != "" {
		n.client.Send(irc.Line("TOPIC", c.Name, r.topic), "")
	}
}
