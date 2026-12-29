package chat

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/store"
)

// network は、1 つの IRC ネットワークの状態。
type network struct {
	hub    *Hub
	cfg    *config.Network
	client *irc.Client
	done   chan struct{} // client が接続を終えると閉じる

	state   irc.State
	server  string
	reason  string
	retryAt time.Time

	online   bool
	nick     string
	mask     string // 自分の user@host。発言を分ける長さの計算に使う
	features features

	waiters    []*waiter     // 操作の結果を待っているもの
	replyTo    *conversation // 命令を打った会話。返事をここに出す
	replyUntil time.Time
	replies    int           // これまでに表示した返事の行数
	serverConv *conversation // サーバからのお知らせの会話

	grants   []grant // オペ権限を渡すのを待っている人
	granting bool    // 渡す処理が動いている
}

// replyWait は、命令を打ってから、その返事とみなす時間。
const replyWait = 30 * time.Second

func (n *network) charset() irc.Charset { return irc.ParseCharset(n.cfg.Encoding) }

// start は、つなぎ始める。前の接続が残っていれば、終わるのを待つ(先につなぐと、自分の nick が使われている)。
func (n *network) start() {
	h, previous, done := n.hub, n.done, make(chan struct{})
	var client *irc.Client
	client = irc.NewClient(irc.Config{
		Servers: slices.Clone(n.cfg.Servers), TLS: n.cfg.TLS, VerifyTLS: n.cfg.VerifyTLS(), Charset: n.charset(),
		Nick: n.cfg.Nick, User: h.cfg.User.User, Name: h.cfg.User.Name, Password: n.cfg.Password,
		Version: "webirc " + h.version, SendInterval: n.cfg.SendEvery(), Dial: h.dial, Logger: h.log.With("ネットワーク", n.cfg.Name),
	}, func(e irc.Event) {
		h.post(func() {
			if n.client == client && slices.Contains(h.networks, n) { // 終えた接続から、遅れて届くことがある
				n.handle(e)
			}
		})
	})
	n.client, n.done = client, done
	h.clients.Go(func() {
		defer close(done)
		if previous != nil {
			<-previous
		}
		client.Run(context.Background())
	})
}

func (n *network) view() Network {
	v := Network{Name: n.cfg.Name, Nick: n.nick, Server: n.server, Reason: n.reason}
	switch n.state {
	case irc.Connected:
		v.State = "connected"
	case irc.Connecting:
		v.State = "connecting"
	default:
		v.State = "waiting"
	}
	if !n.retryAt.IsZero() {
		v.RetryAt = n.retryAt.UnixMilli()
	}
	if n.serverConv != nil {
		v.ServerID = n.serverConv.ID
	}
	return v
}

func (n *network) updated() { n.hub.broadcast("network", n.view()) }

func (n *network) handle(e irc.Event) {
	switch e := e.(type) {
	case irc.Status:
		n.state, n.retryAt = e.State, e.RetryAt
		if e.Server != "" {
			n.server = e.Server
		}
		if e.Reason != "" || e.State == irc.Connected { // つなぎ直している間は、前に失敗した理由を残す
			n.reason = e.Reason
		}
		n.updated()
	case irc.Online:
		n.online, n.nick = true, e.Nick
		n.updated()
		n.joinSaved()
	case irc.Offline:
		n.offline(e.Reason)
	case irc.Received:
		n.receive(e.Message, e.Time)
	case irc.Sent:
		n.hub.sent(e.Ref, e.Time)
	}
}

// joinSaved は、設定ファイルのチャンネルと、画面から参加したチャンネルに入る。
func (n *network) joinSaved() {
	var channels []irc.Channel
	seen := map[string]bool{}
	add := func(name, key string) {
		if k := n.features.fold(name); !seen[k] {
			seen[k] = true
			channels = append(channels, irc.Channel{Name: name, Key: key})
		}
	}
	for _, ch := range n.cfg.AutoJoin() {
		add(ch.Name, ch.Key)
	}
	for _, c := range n.conversations() {
		if c.isChannel() && c.AutoJoin {
			add(c.Name, c.JoinKey)
		}
	}
	n.client.Join(channels...)
}

func (n *network) offline(reason string) {
	now := time.Now()
	n.online, n.mask, n.features, n.replyTo = false, "", defaultFeatures(), nil
	for _, w := range n.waiters {
		w.finish(errOffline)
	}
	n.waiters = nil
	n.hub.failSends(n)
	for _, c := range n.conversations() {
		c.regain, c.unwanted = nil, false
		if c.joined {
			c.leave()
			n.hub.add(c, store.Message{Kind: store.Disconnect, Nick: n.nick, Body: reason, Self: true}, now)
			n.hub.update(c)
		}
	}
}

// conversations は、このネットワークの会話を、番号の順に返す。
func (n *network) conversations() []*conversation {
	var list []*conversation
	for _, c := range n.hub.convs {
		if c.net == n {
			list = append(list, c)
		}
	}
	slices.SortFunc(list, func(a, b *conversation) int { return int(a.ID - b.ID) })
	return list
}

// find は、名前が name のチャンネルか 1 対 1 の会話を探す。
func (n *network) find(name string) *conversation {
	kind := store.QueryConv
	if n.features.isChannel(name) {
		kind = store.ChannelConv
	}
	for _, c := range n.hub.convs {
		if c.net == n && c.Kind == kind && n.features.same(c.Name, name) {
			return c
		}
	}
	return nil
}

// open は、会話を探し、なければ作る。名前がないか、失敗すると nil を返す。
func (n *network) open(name string) *conversation {
	if name == "" {
		return nil
	}
	if c := n.find(name); c != nil {
		return c
	}
	kind := store.QueryConv
	if n.features.isChannel(name) {
		kind = store.ChannelConv
	}
	c, err := n.hub.create(n, kind, name)
	if err != nil {
		n.hub.alert("会話を作れません", err)
		return nil
	}
	n.hub.update(c)
	return c
}

// notices は、サーバからのお知らせの会話を返す。
func (n *network) notices() *conversation {
	if n.serverConv == nil {
		for _, c := range n.hub.convs {
			if c.net == n && c.Kind == store.ServerConv {
				n.serverConv = c
			}
		}
	}
	if n.serverConv == nil {
		c, err := n.hub.create(n, store.ServerConv, n.cfg.Name)
		if err != nil {
			n.hub.alert("会話を作れません", err)
			return nil
		}
		n.serverConv = c
		n.updated()
	}
	return n.serverConv
}

func (n *network) isMe(nick string) bool { return n.features.same(nick, n.nick) }

func (n *network) receive(m irc.Message, at time.Time) {
	w, err := n.takeWaiter(m)
	if err != nil { // 失敗した理由は、操作した画面に返す
		if isJoinFailure(m.Command) {
			n.joinFailed(m)
		}
		w.finish(err)
		return
	}
	n.process(m, at)
	if w != nil {
		w.finish(nil)
	}
}

func (n *network) process(m irc.Message, at time.Time) {
	n.logReceived(m, at)
	if n.collect(m) {
		return
	}
	self := n.isMe(m.Nick)
	switch m.Command {
	case "001":
		n.nick, n.features = m.Param(0), defaultFeatures()
	case "005":
		n.features.update(m)
	case "JOIN":
		n.onJoin(m, self, at)
	case "PART":
		n.onPart(m, self, at)
	case "KICK":
		n.onKick(m, at)
	case "QUIT":
		n.onQuit(m, at)
	case "NICK":
		n.onNick(m, self, at)
	case "MODE":
		n.onMode(m, self, at)
	case "TOPIC":
		if c := n.find(m.Param(0)); c != nil {
			c.topic, c.topicBy, c.topicAt = m.Param(1), m.Nick, at
			n.hub.add(c, store.Message{Kind: store.Topic, Nick: m.Nick, Body: m.Param(1), Self: self}, at)
			n.hub.update(c)
		}
	case "INVITE":
		if !n.features.isChannel(m.Param(1)) {
			return
		}
		if c := n.open(m.Param(1)); c != nil {
			if !c.Open {
				c.Open = true
				n.hub.save(c)
				n.hub.update(c)
			}
			n.hub.add(c, store.Message{Kind: store.Invite, Nick: m.Nick, Body: m.Param(1)}, at)
		}
	case "PRIVMSG", "NOTICE":
		n.onMessage(m, self, at)
	case "331", "332": // トピックなし、トピック
		c := n.find(m.Param(1))
		if c == nil || !c.joined {
			n.onReply(m, at)
			return
		}
		c.topic = ""
		if m.Command == "332" {
			c.topic = m.Param(2)
		}
		n.hub.update(c)
	case "333": // トピックを決めた人と時刻
		if c := n.find(m.Param(1)); c != nil {
			c.topicBy, _, _ = strings.Cut(m.Param(2), "!")
			if sec, err := strconv.ParseInt(m.Param(3), 10, 64); err == nil {
				c.topicAt = time.Unix(sec, 0)
			}
			n.hub.update(c)
		}
	case "353": // 参加者の一覧
		c := n.find(m.Param(2))
		if c == nil || !c.joined {
			n.onReply(m, at)
			return
		}
		if c.names == nil {
			c.names = map[string]*member{}
		}
		for name := range strings.FieldsSeq(m.Param(3)) {
			symbols, nick := n.features.splitSymbols(name)
			nick, _, _ = strings.Cut(nick, "!")
			c.names[n.features.fold(nick)] = &member{nick: nick, symbols: symbols}
		}
	case "366": // 参加者の一覧の終わり
		if c := n.find(m.Param(1)); c != nil && c.names != nil {
			for key, m := range c.names { // 前からいる人は、同じ人として扱い続ける
				if old := c.members[key]; old != nil {
					*old = *m
					c.names[key] = old
				}
			}
			c.members, c.names = c.names, nil
			n.hub.membersChanged(c)
			if c.entering {
				c.entering = false
				n.entered(c)
			}
		}
	default:
		n.onReply(m, at)
	}
}

func (n *network) onJoin(m irc.Message, self bool, at time.Time) {
	name := m.Param(0)
	if !n.features.isChannel(name) {
		return
	}
	c := n.find(name)
	if self {
		n.mask = m.User + "@" + m.Host
		if c == nil {
			if c = n.open(name); c == nil {
				return
			}
		}
		c.leave()
		c.joined, c.entering, c.problem = true, true, ""
		c.Name = name // 大文字と小文字は、サーバでの書き方に合わせる
		if c.unwanted {
			n.hub.close(c, "")
		} else {
			c.Open = true
			n.hub.save(c)
		}
	}
	if c == nil {
		return
	}
	c.addMember(m.Nick, "")
	n.hub.add(c, store.Message{Kind: store.Join, Nick: m.Nick, Body: m.User + "@" + m.Host, Self: self}, at)
	n.hub.update(c)
	n.hub.membersChanged(c)
	if !self {
		n.welcome(c, m.Nick)
	}
}

func (n *network) onPart(m irc.Message, self bool, at time.Time) {
	c := n.find(m.Param(0))
	if c == nil {
		return
	}
	c.removeMember(m.Nick)
	if self {
		returning := c.returning
		c.leave()
		if r := c.regain; r != nil && r.rejoining {
			c.problem = "オペ権限を取り戻すために、入り直しています"
			n.client.Join(irc.Channel{Name: c.Name, Key: n.keyOf(c.Name)})
		} else {
			c.regain = nil
			if returning != nil {
				n.client.Join(*returning)
			}
		}
	}
	n.hub.add(c, store.Message{Kind: store.Part, Nick: m.Nick, Body: m.Param(1), Self: self}, at)
	if self {
		n.hub.update(c)
	}
	n.hub.membersChanged(c)
	n.left(c)
}

func (n *network) onKick(m irc.Message, at time.Time) {
	c := n.find(m.Param(0))
	if c == nil {
		return
	}
	target := m.Param(1)
	c.removeMember(target)
	kicked := n.isMe(target)
	if kicked {
		c.leave()
		c.regain = nil
		c.problem = m.Nick + " にキックされました"
		if m.Param(2) != "" {
			c.problem += ": " + m.Param(2)
		}
	}
	n.hub.add(c, store.Message{Kind: store.Kick, Nick: m.Nick, Target: target, Body: m.Param(2), Self: kicked}, at)
	if kicked {
		n.hub.update(c)
	}
	n.hub.membersChanged(c)
	n.left(c)
}

func (n *network) onQuit(m irc.Message, at time.Time) {
	for _, c := range n.conversations() {
		if c.removeMember(m.Nick) || c.Kind == store.QueryConv && c.Open && n.features.same(c.Name, m.Nick) {
			n.hub.add(c, store.Message{Kind: store.Quit, Nick: m.Nick, Body: m.Param(0)}, at)
			n.hub.membersChanged(c)
			n.left(c)
		}
	}
}

func (n *network) onNick(m irc.Message, self bool, at time.Time) {
	to := m.Param(0)
	if to == "" {
		return
	}
	if self {
		n.nick = to
		n.updated()
	}
	for _, c := range n.conversations() {
		partner := c.Kind == store.QueryConv && c.Open && n.features.same(c.Name, m.Nick)
		old := c.member(m.Nick)
		if old == nil && !partner {
			continue
		}
		if old != nil {
			c.removeMember(m.Nick)
			old.nick = to
			c.members[n.features.fold(to)] = old
			if id, ok := c.spoke[strings.ToLower(m.Nick)]; ok {
				c.spoke[strings.ToLower(to)] = id
			}
		}
		if partner && n.find(to) == nil { // 相手の改名に合わせて、会話の名前も変える
			c.Name = to
			n.hub.save(c)
		}
		n.hub.add(c, store.Message{Kind: store.Nick, Nick: m.Nick, Target: to, Body: "", Self: self}, at)
		if partner {
			n.hub.update(c)
		}
		n.hub.membersChanged(c)
	}
}

func (n *network) onMode(m irc.Message, self bool, at time.Time) {
	c := n.find(m.Param(0))
	if c == nil || !c.isChannel() { // 自分自身のモードは表示しない
		return
	}
	changed := false
	refresh := false
	for _, change := range n.features.parseModes(m.Params[1:]) {
		symbol := n.features.symbolOf(change.mode)
		if symbol == 0 {
			continue
		}
		who := c.member(change.arg)
		if who == nil {
			continue
		}
		changed = true
		if change.add {
			who.symbols = n.features.sortSymbols(who.symbols, symbol, 0)
		} else {
			who.symbols = n.features.sortSymbols(who.symbols, 0, symbol)
			// 多くのサーバは、一番強い権限しか教えてくれない。外れたときは、残りの権限を聞き直す
			refresh = refresh || who.symbols == ""
		}
	}
	n.hub.add(c, store.Message{Kind: store.Mode, Nick: m.Nick, Body: strings.Join(m.Params[1:], " "), Self: self}, at)
	if changed {
		n.hub.membersChanged(c)
	}
	if refresh {
		n.client.Send(irc.Line("NAMES", c.Name), "")
	}
}

func (n *network) onMessage(m irc.Message, self bool, at time.Time) {
	kind := store.Privmsg
	if m.Command == "NOTICE" {
		kind = store.Notice
	}
	body := m.Param(1)
	if strings.HasPrefix(body, "\x01") {
		command, arg, _ := strings.Cut(strings.Trim(body, "\x01"), " ")
		if !strings.EqualFold(command, "ACTION") || kind == store.Notice {
			return // VERSION などの要求と返事は、画面には出さない
		}
		kind, body = store.Action, arg
	}
	target := n.features.withoutStatus(m.Param(0))
	var c *conversation
	switch {
	case n.features.isChannel(target):
		c = n.open(target)
	case m.User == "" && m.Host == "": // サーバから
		c = n.notices()
	default:
		c = n.open(m.Nick)
	}
	if c == nil {
		return
	}
	n.hub.add(c, store.Message{Kind: kind, Nick: m.Nick, Body: body, Self: self}, at)
	if kind != store.Notice {
		n.hub.postTitles(c, body)
	}
}
