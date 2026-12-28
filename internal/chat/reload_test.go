package chat

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maniax-jp/webirc/internal/config"
)

// reload は、変えた設定を読み直させる。
func (w *world) reload(change func(cfg *config.Config)) {
	w.t.Helper()
	cfg := *w.cfg
	cfg.Networks = nil
	for _, n := range w.cfg.Networks {
		clone := *n
		clone.Channels = slices.Clone(n.Channels)
		cfg.Networks = append(cfg.Networks, &clone)
	}
	change(&cfg)
	w.cfg = &cfg
	if err := w.hub.Reload(&cfg); err != nil {
		w.t.Fatal(err)
	}
	synctest.Wait()
}

// names は、一覧に出ている会話を、並び順に返す。
func (w *world) names() string {
	list := w.snapshot().Conversations
	slices.SortStableFunc(list, func(a, b Conversation) int { return a.Order - b.Order })
	var names []string
	for _, c := range list {
		names = append(names, c.Name+"@"+c.Network)
	}
	return strings.Join(names, " ")
}

// alerts は、読み直しで閉じられた画面に、閉じる前に届いた知らせを返す。その後、画面をつなぎ直す。
func (w *world) alerts() []string {
	w.t.Helper()
	var list []string
	for e := range w.screen.Events {
		if e.Name == "alert" {
			list = append(list, string(e.Data))
		}
	}
	w.screen, _, _ = w.hub.Subscribe()
	return list
}

func states(s Snapshot) string {
	var list []string
	for _, n := range s.Networks {
		list = append(list, n.Name+":"+n.Nick+":"+n.State)
	}
	return strings.Join(list, " ")
}

// T100: 変えたところだけに反映し、ほかの接続は切らない。
func TestReload(t *testing.T) {
	play(t, testConfig(networkConfig("one", "#a"), networkConfig("two", "#b")), func(t *testing.T, w *world) {
		one, two := w.connect("one"), w.connect("two")

		w.reload(func(*config.Config) {})
		one.Quiet(time.Minute)
		two.Quiet(time.Minute)

		// チャンネルの追加と並べ替え。画面には、つなぎ直して新しい状態を受け取らせる
		w.reload(func(cfg *config.Config) { cfg.Networks[0].Channels = []string{"#new kagi", "#a"} })
		one.Expect("JOIN #new kagi")
		enter(one, "#new", "@kuro", "Taro")
		if got := w.names(); got != "#new@one #a@one #b@two" {
			t.Errorf("並び順: %s", got)
		}
		w.alerts() // 閉じられているので、終わる

		// 消したチャンネルには、入ったままでいる
		w.reload(func(cfg *config.Config) { cfg.Networks[0].Channels = []string{"#a"} })
		one.Quiet(time.Minute)
		if !w.conv("one", "#new").Joined {
			t.Error("設定から消したチャンネルを抜けた")
		}

		// つなぎ方を変えたネットワークだけ、つなぎ直す
		w.reload(func(cfg *config.Config) { cfg.Networks[1].Nick = "Jiro" })
		if got := two.Closed(); len(got) != 1 || !strings.HasPrefix(got[0].Text, "QUIT ") {
			t.Errorf("前の接続: %q", got)
		}
		two = w.servers["two:6667"].Accept()
		two.Expect("NICK Jiro")
		two.Next()
		two.Welcome("Jiro")
		two.Expect("JOIN #b")
		one.Quiet(time.Minute)
		if got := states(w.snapshot()); got != "one:Taro:connected two:Jiro:connected" {
			t.Errorf("接続の状態: %s", got)
		}
		if got := w.history(w.conv("two", "#b").ID); got[len(got)-1] != "disconnect Taro 設定を変えて、つなぎ直します" {
			t.Errorf("記録: %q", got)
		}

		// ネットワークを入れ替える
		w.reload(func(cfg *config.Config) {
			cfg.Networks = []*config.Network{networkConfig("three", "#c"), cfg.Networks[1]}
		})
		if got := one.Closed(); len(got) != 1 || !strings.HasPrefix(got[0].Text, "QUIT ") {
			t.Errorf("消したネットワーク: %q", got)
		}
		w.connect("three").Send(":kuro!~k@h PRIVMSG #c :やあ")
		two.Quiet(time.Minute)
		if got := w.names(); got != "#c@three #b@two" {
			t.Errorf("一覧: %s", got)
		}
		if got := states(w.snapshot()); got != "three:Taro:connected two:Jiro:connected" {
			t.Errorf("接続の状態: %s", got)
		}

		// 戻すと、前の会話の続きになる
		w.reload(func(cfg *config.Config) { cfg.Networks = append(cfg.Networks, networkConfig("one", "#a")) })
		w.connect("one")
		if got := w.history(w.conv("one", "#a").ID); len(got) != 3 || got[1] != "disconnect Taro 設定ファイルから消したので、切断します" {
			t.Errorf("戻した会話: %q", got)
		}
	})
}

// 自動処理の設定は、すぐに効く。web の設定は、起動し直すまで効かないことを知らせる。
func TestReloadOthers(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		w.reload(func(cfg *config.Config) { cfg.Auto.NewChannelMode = "+sn" })
		enter(c, "#new", "@Taro")
		c.Expect("MODE #new +sn")
		if got := w.alerts(); len(got) > 0 {
			t.Errorf("知らせ: %q", got)
		}
		w.reload(func(cfg *config.Config) { cfg.Web.AppName = "別の名前" })
		if got := w.alerts(); len(got) != 1 || !strings.Contains(got[0], "起動し直す") {
			t.Errorf("web を変えたときの知らせ: %q", got)
		}
		c.Quiet(time.Minute)
	})
}

// 接続を試している間や、自動処理の途中で変えても、おかしくならない。
func TestReloadAnytime(t *testing.T) {
	cfg := autoConfig("#a")
	cfg.Auto.Title.Enabled = true
	play(t, cfg, func(t *testing.T, w *world) {
		w.title = pages
		c := w.connect("main")
		enter(c, "#b", "Taro", "kuro")
		enter(c, "#c", "@Taro")
		c.Send(":kuro!~k@h PRIVMSG #a :http://site/3/title", ":shiro!~s@h JOIN #a", ":kuro!~k@h PART #b", ":midori!~m@h JOIN #c")
		time.Sleep(2500 * time.Millisecond) // タイトルを調べている。権限を渡すのを待っている。入り直す準備をしている
		sending := make(chan error, 1)
		go func() {
			_, err := w.hub.Join(t.Context(), "main", "#d", "")
			sending <- err
		}()
		synctest.Wait()
		w.reload(func(cfg *config.Config) { cfg.Networks = []*config.Network{networkConfig("other", "#z")} })
		if err := <-sending; err != errOffline {
			t.Errorf("待っていた操作: %v", err)
		}
		c.Closed()
		other := w.connect("other")
		other.Quiet(10 * time.Minute)

		// 前の接続が終わらなくても、いつかはつなぎ直す。その間に、また変えてもよい
		w.reload(func(cfg *config.Config) { cfg.Networks[0].Nick = "Jiro" })
		w.reload(func(cfg *config.Config) { cfg.Networks[0].Nick = "Saburo" })
		start := time.Now()
		other = w.servers["other:6667"].Accept()
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%v たってからつないだ", took)
		}
		other.Expect("NICK Saburo")

		// つながらないとき
		w.servers["other:6667"].Refuse(func(string) bool { return true })
		other.Close()
		time.Sleep(time.Minute)
		w.reload(func(cfg *config.Config) { cfg.Networks[0].Servers = []string{"new:6667"} })
		if got := w.servers["new:6667"].Accept(); got == nil {
			t.Error("新しい接続先につながない")
		}
	})
}

// T101: 異常は、画面を開いていなければ、次に開いたときに見せる。
func TestAlertUnseen(t *testing.T) {
	play(t, testConfig(networkConfig("main")), func(t *testing.T, w *world) {
		w.hub.Alert("開いているとき", io.EOF)
		if got := events[map[string]string](w, "alert"); len(got) != 1 || got[0]["text"] != "開いているとき: EOF" {
			t.Errorf("開いているとき: %q", got)
		}
		w.screen.Close()
		w.hub.Alert("閉じているとき", io.EOF)
		w.hub.Alert("閉じているとき", io.EOF)
		for i := range 20 {
			w.hub.Alert(fmt.Sprint(i), io.EOF)
		}
		w.screen, _, _ = w.hub.Subscribe()
		if got := events[map[string]string](w, "alert"); len(got) != maxUnseen || got[0]["text"] != "閉じているとき: EOF" || got[1]["text"] != "0: EOF" {
			t.Errorf("次に開いたとき: %q", got)
		}
		w.screen.Close()
		w.screen, _, _ = w.hub.Subscribe()
		if got := events[map[string]string](w, "alert"); len(got) > 0 {
			t.Errorf("もう見たものを、また見せた: %q", got)
		}
	})
}

// 前の接続が終わるのを待ってから、つなぎ直す。その間に前の接続から届いたものは、使わない。
func TestReloadSlowQuit(t *testing.T) {
	play(t, testConfig(networkConfig("one", "#a"), networkConfig("two", "#b")), func(t *testing.T, w *world) {
		one, two := w.connect("one"), w.connect("two")
		w.reload(func(cfg *config.Config) { cfg.Networks[1].Nick = "Jiro" })
		if got := states(w.snapshot()); got != "one:Taro:connected two:Jiro:connecting" {
			t.Errorf("つなぎ直す前: %s", got)
		}
		two.Expect("QUIT つなぎ直します") // ほかの人には、事情を細かく見せない
		two.Send(":kuro!~k@h PRIVMSG #b :遅れて届いた", ":kuro!~k@h PRIVMSG Taro :遅れて届いた")
		time.Sleep(2 * time.Second)
		if got := len(w.servers["two:6667"].Dials()); got != 1 {
			t.Errorf("前の接続が終わる前に、つなぎ直した(%d 回目)", got)
		}
		two.Close()
		synctest.Wait()
		if got := len(w.servers["two:6667"].Dials()); got != 2 {
			t.Errorf("前の接続が終わったのに、つなぎ直さない(%d 回)", got)
		}
		two = w.servers["two:6667"].Accept()
		two.Login("Jiro")
		two.Expect("JOIN #b")

		w.reload(func(cfg *config.Config) { cfg.Networks = cfg.Networks[1:] })
		one.Expect("QUIT 終了します")
		one.Send(":kuro!~k@h PRIVMSG Taro :遅れて届いた", ":Taro!~t@h JOIN #late")
		one.Close()
		synctest.Wait()
		if got := w.names(); got != "#b@two" {
			t.Errorf("一覧: %s", got)
		}
		two.Quiet(time.Minute)
	})
}

// つなぎ直しが要る設定と、要らない設定。
func TestWiring(t *testing.T) {
	base := func() (config.Network, config.User) {
		return *networkConfig("main", "#a"), config.User{Nick: "Taro", User: "taro", Name: "太郎"}
	}
	yes, no, slow := true, false, 5
	needed := map[string]func(n *config.Network, u *config.User){
		"接続先":     func(n *config.Network, _ *config.User) { n.Servers = append(n.Servers, "spare:6667") },
		"TLS":     func(n *config.Network, _ *config.User) { n.TLS = true },
		"証明書の検査":  func(n *config.Network, _ *config.User) { n.TLSVerify = &no },
		"文字コード":   func(n *config.Network, _ *config.User) { n.Encoding = "iso-2022-jp" },
		"nick":    func(n *config.Network, _ *config.User) { n.Nick = "Jiro" },
		"パスワード":   func(n *config.Network, _ *config.User) { n.Password = "himitsu" },
		"送る間隔":    func(n *config.Network, _ *config.User) { n.SendInterval = &slow },
		"ユーザー名":   func(_ *config.Network, u *config.User) { u.User = "jiro" },
		"表示する名前":  func(_ *config.Network, u *config.User) { u.Name = "次郎" },
		"接続先の順番":  func(n *config.Network, _ *config.User) { n.Servers = []string{"spare:6667", n.Servers[0]} },
		"接続先のポート": func(n *config.Network, _ *config.User) { n.Servers = []string{"main:6668"} },
	}
	free := map[string]func(n *config.Network, u *config.User){
		"何もしない":       func(*config.Network, *config.User) {},
		"チャンネル":       func(n *config.Network, _ *config.User) { n.Channels = []string{"#b"} },
		"初期値を書いた":     func(n *config.Network, _ *config.User) { n.TLSVerify = &yes },
		"文字コードの別の書き方": func(n *config.Network, _ *config.User) { n.Encoding = "UTF-8" },
		"全体の nick":    func(_ *config.Network, u *config.User) { u.Nick = "Jiro" }, // ネットワークごとの nick に入っている
	}
	for want, cases := range map[bool]map[string]func(*config.Network, *config.User){true: needed, false: free} {
		for name, change := range cases {
			n, u := base()
			before := wiringOf(&n, u)
			change(&n, &u)
			if got := wiringOf(&n, u) != before; got != want {
				t.Errorf("%s: つなぎ直す = %v, want %v", name, got, want)
			}
		}
	}
}
