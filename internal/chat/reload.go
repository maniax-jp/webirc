package chat

import (
	"slices"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/irc"
)

// 動いたまま、設定ファイルの変更を反映する

// wiring は、つなぎ方に関わる設定。変わったら、つなぎ直す。
type wiring struct {
	servers, nick, user, name, password string
	tls, verify                         bool
	charset                             irc.Charset
	interval                            time.Duration
}

func wiringOf(n *config.Network, u config.User) wiring {
	return wiring{
		servers: strings.Join(n.Servers, " "), nick: n.Nick, user: u.User, name: u.Name, password: n.Password,
		tls: n.TLS, verify: n.VerifyTLS(), charset: irc.ParseCharset(n.Encoding), interval: n.SendEvery(),
	}
}

// Reload は、読み直した設定を使い始める。つなぎ方が変わったネットワークだけをつなぎ直し、ほかの接続は切らない。
// 設定ファイルから消したチャンネルには、画面で退出するまで入ったままでいる。
func (h *Hub) Reload(cfg *config.Config) error {
	return h.do(func() {
		if cfg.Web != h.cfg.Web {
			h.tell("設定ファイルの web の変更は、webirc を起動し直すと反映されます")
		}
		h.reload(cfg)
	})
}

func (h *Hub) reload(cfg *config.Config) {
	old, before := h.cfg, h.networks
	h.cfg, h.networks = cfg, nil
	var added []*network
	for _, c := range cfg.Networks {
		i := slices.IndexFunc(before, func(n *network) bool { return n.cfg.Name == c.Name })
		if i < 0 {
			added = append(added, h.addNetwork(c))
			continue
		}
		n := before[i]
		h.networks = append(h.networks, n)
		rewired := wiringOf(n.cfg, old.User) != wiringOf(c, cfg.User)
		channels := n.cfg.AutoJoin()
		n.cfg = c
		if rewired {
			n.disconnect("設定を変えて、つなぎ直します", "つなぎ直します")
			n.nick, n.state, n.reason, n.retryAt = c.Nick, irc.Connecting, "", time.Time{}
			added = append(added, n)
			continue
		}
		for _, ch := range c.AutoJoin() {
			if !slices.Contains(channels, ch) {
				if old := n.find(ch.Name); old != nil {
					old.unwanted = false
				}
				n.client.Join(irc.Channel{Name: ch.Name, Key: ch.Key})
			}
		}
	}
	for _, n := range before {
		if !slices.Contains(h.networks, n) {
			n.disconnect("設定ファイルから消したので、切断します", farewell)
			for _, c := range n.conversations() {
				c.net = nil
			}
		}
	}
	if err := h.arrange(); err != nil {
		h.alert("会話を作れません", err)
	}
	for _, n := range added {
		n.start()
	}
	for s := range h.subs { // 画面は、つなぎ直して、新しい状態を受け取る
		h.unsubscribe(s)
	}
}

// disconnect は、いまの接続を終える。reason は記録に残し、farewell はほかの人に見える。
func (n *network) disconnect(reason, farewell string) {
	n.offline(reason)
	n.client.Quit(farewell)
}
