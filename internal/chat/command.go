package chat

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/store"
)

// command は、「/」で始まる命令を実行する。line は「/」を除いた残り。
//
// 結果を待つ命令では waiter を返す。そのほかの命令では、サーバの返事を、打った会話に表示する。
func (h *Hub) command(c *conversation, line string, s Speech) (result SendResult, w *waiter, err error) {
	n := c.net
	name, rest := cutWord(line)
	name = strings.ToLower(name)
	usage := func(form string) error { return Problem("使い方: /" + name + " " + form) }
	// ask は、命令を送り、返事を c に表示する
	ask := func(command string, params ...string) error {
		return n.ask(c, irc.Line(command, params...))
	}

	speech := name == "me" || name == "msg" || name == "notice"
	if s.Check && !speech {
		return SendResult{Rest: s.Text}, nil, nil // 発言ではないので、実行したかどうかはわからない
	}
	if name == "part" { // つながっていなくても、一覧から消せる
		target, reason := c, rest
		if word, after := cutWord(rest); n.isChannelArg(word) {
			if target, reason = n.find(word), after; target == nil {
				return result, nil, errNoConv
			}
		}
		if target.Kind == store.ServerConv {
			return result, nil, usage("#チャンネル [ひとこと]")
		}
		h.close(target, reason)
		return result, nil, nil
	}
	if !n.online && !s.Check {
		return result, nil, errOffline
	}

	switch name {
	case "join":
		channel, key := cutWord(rest)
		if channel == "" {
			return result, nil, usage("#チャンネル [キー]")
		}
		w, err = n.startJoin(channel, key)

	case "nick":
		if rest == "" || strings.ContainsFunc(rest, unicode.IsSpace) {
			return result, nil, usage("新しいnick")
		}
		w, err = n.startNick(rest)

	case "topic":
		target := c
		if word, after := cutWord(rest); n.isChannelArg(word) && n.find(word) != nil {
			target, rest = n.find(word), after
		}
		if !target.isChannel() {
			return result, nil, usage("[#チャンネル] 新しいトピック")
		}
		if rest == "" {
			h.reply(c, "トピック: "+target.topic)
			return result, nil, nil
		}
		w, err = h.startTopic(target, rest)

	case "me":
		if rest == "" {
			return result, nil, usage("すること")
		}
		result, err = h.speak(c, store.Action, "/me ", []string{rest}, s)

	case "msg", "notice":
		who, text := cutWord(rest)
		if who == "" || text == "" && name == "notice" {
			return result, nil, usage("相手 本文")
		}
		target := n.find(who)
		switch {
		case s.Check && target == nil:
			return SendResult{Rest: s.Text}, nil, nil
		case s.Check:
		case !n.isChannelArg(who):
			if target, err = n.openQuery(who); err != nil {
				return result, nil, err
			}
		case target == nil:
			return result, nil, errNotJoined
		}
		if text != "" {
			kind := store.Privmsg
			if name == "notice" {
				kind = store.Notice
			}
			result, err = h.speak(target, kind, "/"+name+" "+who+" ", []string{text}, s)
		}
		if err == nil && len(result.Unsendable) == 0 && target != c {
			result.Open = target.ID
		}

	case "whois":
		if rest == "" && c.Kind == store.QueryConv {
			rest = c.Name
		}
		if rest == "" {
			return result, nil, usage("nick")
		}
		err = ask("WHOIS", strings.Fields(rest)...)

	case "kick":
		channel, args := c.channelArg(rest)
		nick, reason := cutWord(args)
		switch {
		case channel == "" || nick == "":
			err = usage("[#チャンネル] nick [理由]")
		case reason == "":
			err = ask("KICK", channel, nick)
		default:
			err = ask("KICK", channel, nick, reason)
		}

	case "invite":
		nick, channel := cutWord(rest)
		if channel == "" && c.isChannel() {
			channel = c.Name
		}
		if nick == "" || channel == "" {
			return result, nil, usage("nick [#チャンネル]")
		}
		err = ask("INVITE", nick, channel)

	case "mode":
		args := strings.Fields(rest)
		if len(args) == 0 || args[0][0] == '+' || args[0][0] == '-' {
			if !c.isChannel() {
				return result, nil, usage("対象 [変更]")
			}
			args = append([]string{c.Name}, args...)
		}
		err = ask("MODE", args...)

	case "away":
		if rest == "" {
			err = ask("AWAY")
		} else {
			err = ask("AWAY", rest)
		}

	case "raw":
		if rest == "" {
			return result, nil, usage("IRC の命令")
		}
		err = n.ask(c, rest)

	default:
		err = Problem("知らない命令です: /" + name + "(発言として送るときは「//」で始めてください)")
	}
	return result, w, err
}

// cutWord は、最初の語と、残りを返す。全角の空白でも区切る。
func cutWord(s string) (word, rest string) {
	s = strings.TrimSpace(s)
	if i := strings.IndexFunc(s, unicode.IsSpace); i >= 0 {
		return s[:i], strings.TrimSpace(s[i:])
	}
	return s, ""
}

// isChannelArg は、命令の引数がチャンネル名かを返す。「+」で始まるチャンネルもあるが、「+o」などのモードと
// 区別できないので、命令の引数では使えない。
func (n *network) isChannelArg(word string) bool {
	return n.features.isChannel(word) && word[0] != '+'
}

// channelArg は、先頭の語がチャンネル名なら、それと残りを返す。違えば、いまのチャンネルを対象にする。
func (c *conversation) channelArg(rest string) (channel, args string) {
	if word, after := cutWord(rest); c.net.isChannelArg(word) {
		return word, after
	}
	if c.isChannel() {
		return c.Name, rest
	}
	return "", rest
}

func (n *network) startNick(nick string) (*waiter, error) {
	if nick == n.nick {
		return nil, nil
	}
	if !n.client.ChangeNick(nick) {
		return nil, errOffline
	}
	return n.wait(func(m irc.Message) (bool, error) {
		switch m.Command {
		case "NICK":
			return n.isMe(m.Nick), nil
		case "431", "432", "433", "436", "437", "438", "447", "484":
			if !n.features.isChannel(m.Param(1)) {
				return true, Problem("nick を変えられません: " + problemText(m))
			}
		}
		return false, nil
	}, nil), nil
}

const maxReplies = 200 // 1 つの命令への返事を表示する行数

// ask は、命令を送り、しばらくの間に届いた返事を c に表示する。
func (n *network) ask(c *conversation, line string) error {
	if !n.client.Send(line, "") {
		return errOffline
	}
	n.replyTo, n.replyUntil, n.replies = c, time.Now().Add(replyWait), 0
	return nil
}

// ReplyEvent は、命令への返事を知らせる。保存はしない。
type ReplyEvent struct {
	Conv int64  `json:"conv"`
	Time int64  `json:"time"`
	Text string `json:"text"`
}

func (h *Hub) reply(c *conversation, text string) {
	h.broadcast("reply", ReplyEvent{Conv: c.ID, Time: time.Now().UnixMilli(), Text: text})
}

// onReply は、数字の返事と、そのほかの行を処理する。
func (n *network) onReply(m irc.Message, at time.Time) {
	number, err := strconv.Atoi(m.Command)
	if err != nil {
		if m.Command == "WALLOPS" {
			if c := n.notices(); c != nil {
				n.hub.add(c, store.Message{Kind: store.Notice, Nick: m.Nick, Body: m.Last()}, at)
			}
		}
		return
	}
	if isJoinFailure(m.Command) {
		n.joinFailed(m)
	}
	text := replyText(m)
	if text == "" {
		return
	}
	if n.replyTo != nil && at.Before(n.replyUntil) {
		n.replies++
		switch {
		case n.replies < maxReplies:
			n.hub.reply(n.replyTo, text)
		case n.replies == maxReplies:
			n.hub.reply(n.replyTo, "(返事が長いので、残りは省略しました)")
		}
		return
	}
	// 命令を打っていなくても、発言が届かなかった知らせなどは、その会話に出す
	if number >= 400 || m.Command == "301" {
		if c := n.find(m.Param(1)); c != nil {
			n.hub.reply(c, text)
			return
		}
	}
	n.hub.log.Debug("サーバの返事", "ネットワーク", n.cfg.Name, "番号", m.Command, "内容", text)
}

// joinFailed は、参加できなかった理由を会話に残す。
func (n *network) joinFailed(m irc.Message) {
	if c := n.find(m.Param(1)); c != nil && c.isChannel() && !c.joined {
		c.regain = nil
		c.problem = "参加できません: " + problemText(m)
		n.hub.update(c)
	}
}

func isJoinFailure(command string) bool {
	switch command {
	case "403", "405", "437", "471", "473", "474", "475", "476", "477", "479", "489":
		return true
	}
	return false
}

// よくある失敗の説明。ここにないものは、サーバの文をそのまま見せる。
var problemTexts = map[string]string{
	"401": "相手が見つかりません",
	"403": "チャンネルが見つかりません",
	"404": "このチャンネルでは発言できません",
	"405": "参加しているチャンネルが多すぎます",
	"421": "サーバの知らない命令です",
	"432": "使えない文字が含まれているか、長すぎます",
	"433": "その nick は使われています",
	"437": "いまは使えません。しばらく待ってください",
	"441": "相手がチャンネルにいません",
	"442": "このチャンネルに参加していません",
	"443": "すでに参加しています",
	"461": "引数が足りません",
	"471": "人数の上限に達しています",
	"473": "招待が必要です",
	"474": "参加を禁止されています",
	"475": "キーが違います",
	"476": "チャンネル名が正しくありません",
	"482": "オペ権限がありません",
}

func problemText(m irc.Message) string {
	if text, ok := problemTexts[m.Command]; ok {
		return text
	}
	return m.Last()
}

const timeFormat = "2006/01/02 15:04"

// replyText は、数字の返事を読みやすくする。見せる必要がなければ空にする。
func replyText(m irc.Message) string {
	switch m.Command {
	case "301":
		return m.Param(1) + " は離席中です: " + m.Last()
	case "305":
		return "離席中の表示をやめました"
	case "306":
		return "離席中と表示します"
	case "311":
		return fmt.Sprintf("%s は %s@%s(%s)", m.Param(1), m.Param(2), m.Param(3), m.Last())
	case "312":
		return fmt.Sprintf("接続先: %s(%s)", m.Param(2), m.Last())
	case "317":
		idle, err := strconv.Atoi(m.Param(2))
		if err != nil {
			break
		}
		text := "操作なし: " + spell(time.Duration(idle)*time.Second)
		if since, err := strconv.ParseInt(m.Param(3), 10, 64); err == nil {
			text += "、接続した時刻: " + time.Unix(since, 0).Format(timeFormat)
		}
		return text
	case "319":
		return "参加しているチャンネル: " + m.Last()
	case "324":
		return "モード: " + strings.Join(m.Params[min(2, len(m.Params)):], " ")
	case "329":
		if created, err := strconv.ParseInt(m.Param(2), 10, 64); err == nil {
			return "作られた時刻: " + time.Unix(created, 0).Format(timeFormat)
		}
	case "341":
		return m.Param(1) + " を " + m.Param(2) + " に招待しました"
	case "315", "318", "323", "347", "349", "366", "368", "376": // 一覧の終わり
		return ""
	}
	if len(m.Params) < 2 {
		return m.Last()
	}
	about := strings.Join(m.Params[1:len(m.Params)-1], " ") // 先頭は自分の nick
	text := problemText(m)
	if about == "" {
		return text
	}
	return about + ": " + text
}

// spell は、時間を「3 時間 5 分」のように書く。
func spell(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d 分", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 時間 %d 分", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d 日 %d 時間", int(d.Hours())/24, int(d.Hours())%24)
}
