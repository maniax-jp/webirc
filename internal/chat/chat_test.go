package chat

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/irctest"
	"github.com/maniax-jp/webirc/internal/store"
	"github.com/maniax-jp/webirc/internal/textlog"
)

// world は、偽の IRC サーバにつないだ Hub。
type world struct {
	t       *testing.T
	cfg     *config.Config
	path    string
	servers map[string]*irctest.Server
	store   *store.Store
	hub     *Hub
	screen  *Subscription // 開いている画面
	title   func(ctx context.Context, url string) (string, error)
	stop    func()
}

func networkConfig(name string, channels ...string) *config.Network {
	return &config.Network{Name: name, Servers: []string{name + ":6667"}, Encoding: "utf-8", Nick: "Taro", Channels: channels}
}

func testConfig(networks ...*config.Network) *config.Config {
	return &config.Config{User: config.User{Nick: "Taro", User: "taro", Name: "たろう"}, Networks: networks}
}

// play は、仮想の時計の中で Hub を動かす。
func play(t *testing.T, cfg *config.Config, test func(t *testing.T, w *world)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "webirc.db")
	synctest.Test(t, func(t *testing.T) {
		w := &world{t: t, cfg: cfg, path: path, servers: map[string]*irctest.Server{}}
		for _, n := range cfg.Networks {
			w.servers[n.Servers[0]] = irctest.NewServer(t)
		}
		for _, name := range []string{"three", "other", "new"} { // 後から設定に足すネットワーク
			w.servers[name+":6667"] = irctest.NewServer(t)
		}
		w.start()
		defer func() { w.stop() }()
		test(t, w)
	})
}

func (w *world) logDir() string { return filepath.Join(filepath.Dir(w.path), "log") }

// start は、Hub を動かす。stop の後に呼ぶと、再起動したことになる。
func (w *world) start() {
	w.t.Helper()
	db, err := store.Open(w.path)
	if err != nil {
		w.t.Fatal(err)
	}
	hub, err := New(Options{
		Config: w.cfg, Store: db, Version: "test",
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return w.servers[address].Dial(ctx, network, address)
		},
		Title: func(ctx context.Context, url string) (string, error) { return w.title(ctx, url) },
		Text:  textlog.New(w.logDir()),
	})
	if err != nil {
		w.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { hub.Run(ctx); close(done) }()
	w.store, w.hub = db, hub
	if w.screen, _, err = hub.Subscribe(); err != nil {
		w.t.Fatal(err)
	}
	w.stop = func() {
		cancel()
		<-done
		db.Close()
		w.stop = func() {}
	}
}

// connect は、name への接続を受け付け、自動で参加するチャンネルに Taro と kuro を入れる。
func (w *world) connect(name string) *irctest.Conn {
	w.t.Helper()
	c := w.servers[name+":6667"].Accept()
	c.Login("Taro")
	for _, n := range w.cfg.Networks {
		if n.Name == name && len(n.Channels) > 0 {
			c.Next()
			for _, ch := range n.AutoJoin() {
				enter(c, ch.Name, "@Taro", "kuro")
			}
		}
	}
	synctest.Wait()
	return c
}

// enter は、Taro を channel に入れる。
func enter(c *irctest.Conn, channel string, names ...string) {
	c.Send(":Taro!~taro@client.test JOIN "+channel,
		":irc.test 353 Taro = "+channel+" :"+strings.Join(names, " "),
		":irc.test 366 Taro "+channel+" :End of NAMES list")
}

// conv は、会話の状態を返す。一覧に出ていなければ失敗させる。
func (w *world) conv(network, name string) Conversation {
	w.t.Helper()
	c, ok := w.find(network, name)
	if !ok {
		w.t.Fatalf("%s の %s が一覧にない", network, name)
	}
	return c
}

func (w *world) find(network, name string) (Conversation, bool) {
	for _, c := range w.snapshot().Conversations {
		if c.Network == network && c.Name == name {
			return c, true
		}
	}
	return Conversation{}, false
}

func (w *world) snapshot() Snapshot {
	w.t.Helper()
	synctest.Wait()
	snapshot, err := w.hub.Snapshot()
	if err != nil {
		w.t.Fatal(err)
	}
	return snapshot
}

// history は、会話の発言と出来事を「種類 nick 本文」の形で返す。
func (w *world) history(id int64) []string {
	w.t.Helper()
	synctest.Wait()
	list, err := w.store.Before(context.Background(), id, store.Latest, 1000)
	if err != nil {
		w.t.Fatal(err)
	}
	var lines []string
	for _, m := range list {
		line := m.Kind.String() + " " + m.Nick
		if m.Target != "" {
			line += ">" + m.Target
		}
		if m.Body != "" {
			line += " " + m.Body
		}
		lines = append(lines, line)
	}
	return lines
}

func (w *world) expectHistory(id int64, want ...string) {
	w.t.Helper()
	if got := w.history(id); !slices.Equal(got, want) {
		w.t.Errorf("記録が違う\n got %q\nwant %q", got, want)
	}
}

func (w *world) members(id int64) string {
	w.t.Helper()
	synctest.Wait()
	list, err := w.hub.Members(id)
	if err != nil {
		w.t.Fatal(err)
	}
	var names []string
	for _, m := range list {
		names = append(names, m.Symbols+m.Nick)
	}
	return strings.Join(names, " ")
}

// events は、画面に届いた name の出来事を、すべて T として読む。ほかの出来事は捨てる。
func events[T any](w *world, name string) []T {
	w.t.Helper()
	synctest.Wait()
	var list []T
	for {
		select {
		case e, ok := <-w.screen.Events:
			if !ok {
				w.t.Fatal("画面への配信が止まった")
			}
			if e.Name != name {
				continue
			}
			var v T
			if err := json.Unmarshal(e.Data, &v); err != nil {
				w.t.Fatal(err)
			}
			list = append(list, v)
		default:
			return list
		}
	}
}

func (w *world) send(id int64, text, clientID string) (SendResult, error) {
	return w.hub.Send(context.Background(), id, Speech{Text: text, ClientID: clientID})
}

// T1: 1 つのネットワークが切れても、ほかには影響しない。
func TestNetworksAreIndependent(t *testing.T) {
	cfg := testConfig(networkConfig("one", "#a"), networkConfig("two", "#b"), networkConfig("three", "#c"))
	play(t, cfg, func(t *testing.T, w *world) {
		one, two, three := w.connect("one"), w.connect("two"), w.connect("three")
		two.Close()
		synctest.Wait()
		one.Send(":kuro!~k@h PRIVMSG #a :一")
		three.Send(":kuro!~k@h PRIVMSG #c :三")
		s := w.snapshot()
		for i, want := range []string{"connected", "waiting", "connected"} {
			if s.Networks[i].State != want {
				t.Errorf("%s の状態が %s, want %s", s.Networks[i].Name, s.Networks[i].State, want)
			}
		}
		if s.Networks[1].Reason != "サーバから切断されました" || s.Networks[1].RetryAt != time.Now().Add(15*time.Second).UnixMilli() {
			t.Errorf("切れたときの状態: %+v", s.Networks[1])
		}
		a, b, c := w.conv("one", "#a"), w.conv("two", "#b"), w.conv("three", "#c")
		if a.Last.Body != "一" || c.Last.Body != "三" || !a.Joined || b.Joined || !c.Joined {
			t.Errorf("会話の状態: %+v %+v %+v", a, b, c)
		}
		w.expectHistory(b.ID, "join Taro ~taro@client.test", "disconnect Taro サーバから切断されました")

		w.connect("two")
		if n := len(w.servers["one:6667"].Dials()) + len(w.servers["three:6667"].Dials()); n != 2 {
			t.Errorf("切れていないネットワークにもつなぎ直した: %d 回", n)
		}
		if b = w.conv("two", "#b"); !b.Joined || b.Members != 2 {
			t.Errorf("つなぎ直した後の会話: %+v", b)
		}
	})
}

// T2: 同じ名前のチャンネルが、2 つのネットワークで混ざらない。
func TestSameChannelName(t *testing.T) {
	play(t, testConfig(networkConfig("one", "#a"), networkConfig("two", "#a")), func(t *testing.T, w *world) {
		one, two := w.connect("one"), w.connect("two")
		one.Send(":kuro!~k@h PRIVMSG #a :一", ":kuro!~k@h PART #a")
		two.Send(":hazuki!~h@h JOIN #a", ":hazuki!~h@h PRIVMSG #a :二")
		a, b := w.conv("one", "#a"), w.conv("two", "#a")
		if got := w.members(a.ID); got != "@Taro" {
			t.Errorf("one の参加者: %s", got)
		}
		if got := w.members(b.ID); got != "@Taro hazuki kuro" {
			t.Errorf("two の参加者: %s", got)
		}
		w.expectHistory(a.ID, "join Taro ~taro@client.test", "privmsg kuro 一", "part kuro")
		w.expectHistory(b.ID, "join Taro ~taro@client.test", "join hazuki ~h@h", "privmsg hazuki 二")
	})
}

// T17: サーバによる違いがあっても、チャンネルと nick を取り違えない。
func TestServerDifferences(t *testing.T) {
	play(t, testConfig(networkConfig("main")), func(t *testing.T, w *world) {
		c := w.servers["main:6667"].Accept()
		c.Next()
		c.Next()
		// 005 を送らないサーバ。昔からの決まりでは、[] と {} は同じ文字
		c.Send(":irc.test 001 Taro :Welcome", ":irc.test 422 Taro :No MOTD")
		enter(c, "#Room[1]", "@Taro", "+kuro[a]", "hazuki")
		c.Send(":KURO{A}!~k@h PRIVMSG #room{1} :やあ", ":Kuro{a}!~k@h PART #ROOM{1}")
		id := w.conv("main", "#Room[1]").ID
		w.expectHistory(id, "join Taro ~taro@client.test", "privmsg KURO{A} やあ", "part Kuro{a}")
		if got := w.members(id); got != "@Taro hazuki" {
			t.Errorf("参加者: %s", got)
		}
	})
	// 参加者が多いチャンネル。一覧は何行かに分かれて届く
	play(t, testConfig(networkConfig("main")), func(t *testing.T, w *world) {
		c := w.connect("main")
		c.Send(":Taro!~taro@client.test JOIN #big")
		var want []string
		for i := range 10 {
			var names []string
			for j := range 50 {
				nick := "n" + string(rune('a'+i)) + string(rune('a'+j%26)) + string(rune('a'+j/26))
				names = append(names, nick)
				want = append(want, nick)
			}
			c.Send(":irc.test 353 Taro = #big :" + strings.Join(names, " "))
		}
		c.Send(":irc.test 353 Taro = #big :+voice Taro ~@owner %half &admin!~a@h @op", ":irc.test 366 Taro #big :End")
		slices.Sort(want)
		got := w.members(w.conv("main", "#big").ID)
		if want := "~@owner &admin @op %half +voice " + strings.Join(want, " ") + " Taro"; got != want {
			t.Errorf("参加者が違う\n got %s\nwant %s", got, want)
		}
	})
}

// T40: 発言と出来事を、すべて保存して画面に出す。
func TestRecordsEverything(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		events[MessageEvent](w, "message")
		c.Send(
			":kuro!~k@h PRIVMSG #a :発言",
			":kuro!~k@h NOTICE #a :お知らせ",
			":kuro!~k@h PRIVMSG #a :\x01ACTION が踊る\x01",
			":kuro!~k@h PRIVMSG @#a :オペだけに",
			":hazuki!~h@h2 JOIN :#a",
			":hazuki!~h@h2 PART #a :またね",
			":hazuki!~h@h2 JOIN #a",
			":hazuki!~h@h2 NICK :haz",
			":haz!~h@h2 QUIT :Ping timeout",
			":Taro!~taro@client.test MODE #a +ov-n kuro kuro",
			":kuro!~k@h TOPIC #a :新しい話題",
			":kuro!~k@h INVITE Taro #a",
			":kuro!~k@h PRIVMSG #a :\x01VERSION\x01", // 画面には出さない
			":kuro!~k@h KICK #a Taro :おやすみ",
		)
		id := w.conv("main", "#a").ID
		want := []string{
			"join Taro ~taro@client.test", "privmsg kuro 発言", "notice kuro お知らせ", "action kuro が踊る", "privmsg kuro オペだけに",
			"join hazuki ~h@h2", "part hazuki またね", "join hazuki ~h@h2", "nick hazuki>haz", "quit haz Ping timeout",
			"mode Taro +ov-n kuro kuro", "topic kuro 新しい話題", "invite kuro #a", "kick kuro>Taro おやすみ",
		}
		w.expectHistory(id, want...)
		if got := events[MessageEvent](w, "message"); len(got) != len(want)-1 {
			t.Errorf("画面に %d 件届いた, want %d", len(got), len(want)-1)
		}
	})
}

// T66: 参加者の一覧が、その場で変わる。
func TestMembers(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		id := w.conv("main", "#a").ID
		for _, step := range []struct{ line, want string }{
			{":hazuki!~h@h JOIN #a", "@Taro hazuki kuro"},
			{":Taro!~t@h MODE #a +vo hazuki kuro", "@kuro @Taro +hazuki"},
			{":kuro!~k@h MODE #a +o-v hazuki hazuki", "@hazuki @kuro @Taro"},
			{":hazuki!~h@h NICK aoi", "@aoi @kuro @Taro"},
			{":kuro!~k@h QUIT :bye", "@aoi @Taro"},
			{":aoi!~h@h KICK #a aoi", "@Taro"},
		} {
			c.Send(step.line)
			if got := w.members(id); got != step.want {
				t.Errorf("%s: got %s, want %s", step.line, got, step.want)
			}
		}
		// 権限が外れたときは、残りの権限をサーバに聞き直す
		c.Send(":kuro!~k@h JOIN #a", ":Taro!~t@h MODE #a +o kuro", ":Taro!~t@h MODE #a -o kuro")
		c.Expect("NAMES #a")
		c.Send(":irc.test 353 Taro = #a :@Taro +kuro", ":irc.test 366 Taro #a :End")
		if got := w.members(id); got != "@Taro +kuro" {
			t.Errorf("聞き直した後: %s", got)
		}
	})
}

// T56: 未読に数えるのは、ほかの人の発言と NOTICE だけ。
func TestUnread(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a", "#b")), func(t *testing.T, w *world) {
		c := w.connect("main")
		if _, err := w.hub.ChangeSettings(SettingsChange{Keywords: &[]string{"たろう"}}); err != nil {
			t.Fatal(err)
		}
		c.Send(":kuro!~k@h PRIVMSG #a :一", ":kuro!~k@h NOTICE #a :二", ":kuro!~k@h PRIVMSG #a :たろう、三",
			":kuro!~k@h PRIVMSG #a :\x01ACTION 四\x01", ":hazuki!~h@h JOIN #a", ":kuro!~k@h TOPIC #a :五",
			":kuro!~k@h PRIVMSG #b :別")
		a, b := w.conv("main", "#a"), w.conv("main", "#b")
		if a.Unread != 3 || a.Highlight != 1 || b.Unread != 1 || b.Highlight != 0 {
			t.Errorf("未読が %d(%d)と %d(%d)", a.Unread, a.Highlight, b.Unread, b.Highlight)
		}

		// 途中まで読む
		first, _ := w.store.After(context.Background(), a.ID, a.ReadID, 2)
		events[ReadEvent](w, "read")
		w.hub.MarkRead(a.ID, first[1].ID)
		if got := events[ReadEvent](w, "read"); len(got) != 1 || got[0] != (ReadEvent{a.ID, first[1].ID, 2, 1}) {
			t.Errorf("画面への知らせ: %+v", got)
		}
		w.hub.MarkRead(a.ID, first[0].ID) // 前には戻らない
		if a = w.conv("main", "#a"); a.Unread != 2 || a.ReadID != first[1].ID {
			t.Errorf("途中まで読んだ後: %+v", a)
		}

		// 自分が話すと、そこまで読んだことになる
		if _, err := w.send(a.ID, "はい", "x"); err != nil {
			t.Fatal(err)
		}
		if a = w.conv("main", "#a"); a.Unread != 0 || a.Highlight != 0 {
			t.Errorf("話した後の未読: %+v", a)
		}
		c.Send(":kuro!~k@h PRIVMSG #a :六")
		synctest.Wait()

		// 再起動しても、未読は変わらない
		w.stop()
		w.start()
		if a, b := w.conv("main", "#a"), w.conv("main", "#b"); a.Unread != 1 || b.Unread != 1 || a.Last.Body != "六" {
			t.Errorf("再起動した後の未読: %+v %+v", a, b)
		}
		w.hub.MarkAllRead(store.Latest)
		if a, b := w.conv("main", "#a"), w.conv("main", "#b"); a.Unread != 0 || b.Unread != 0 {
			t.Errorf("すべて既読にした後の未読: %d, %d", a.Unread, b.Unread)
		}
	})
}

// T81: キーワードの判定。
func TestKeywords(t *testing.T) {
	s := Settings{Keywords: []string{"Aoi", " あおい ", ""}, Stopwords: []string{"aoitori", "しあおい"}}
	s.clean()
	for body, want := range map[string]bool{
		"aoi いる?":           true,
		"AOI":               true,
		"あおい、明日の集合は":        true,
		"\x02a\x02oi":       true, // 途中に飾りがあっても
		"しあおいの花":            false,
		"aoitori と aoi は別人": false,
		"関係のない発言":           false,
	} {
		if got := s.matches(body); got != want {
			t.Errorf("%q: got %v", body, got)
		}
	}
	if s := (Settings{}); s.matches("何か") {
		t.Error("キーワードがないのに一致した")
	}

	cfg := testConfig(networkConfig("main", "#a"))
	play(t, cfg, func(t *testing.T, w *world) {
		c := w.connect("main")
		w.hub.ChangeSettings(SettingsChange{Keywords: &[]string{"aoi"}})
		c.Send(":kuro!~k@h NOTICE #a :aoi", ":kuro!~k@h PRIVMSG #a :\x01ACTION aoi\x01", ":kuro!~k@h PRIVMSG #a :aoi さん")
		w.send(w.conv("main", "#a").ID, "aoi です", "x")
		synctest.Wait()
		list, err := w.store.Highlights(context.Background(), store.Latest, 10)
		if err != nil || len(list) != 1 || list[0].Body != "aoi さん" {
			t.Errorf("キーワードの一覧: %+v, %v", list, err)
		}
	})
}

// T24、T25: 画面から参加したチャンネルは、再起動しても戻る。退出したものと、キックされたものには戻らない。
func TestJoinAndPart(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		join := func(name, key, reply string) (int64, error) {
			t.Helper()
			var id int64
			var err error
			done := make(chan struct{})
			go func() { id, err = w.hub.Join(context.Background(), "main", name, key); close(done) }()
			c.Expect(strings.TrimSpace("JOIN " + name + " " + key))
			c.Send(reply)
			<-done
			return id, err
		}
		id, err := join("#b", "kagi", ":Taro!~taro@client.test JOIN #b")
		if err != nil || id != w.conv("main", "#b").ID {
			t.Fatal(id, err)
		}
		if _, err := join("#c", "", ":Taro!~taro@client.test JOIN #c"); err != nil {
			t.Fatal(err)
		}
		if _, err := join("#secret", "", ":irc.test 473 Taro #secret :Cannot join channel (+i)"); err == nil || err.Error() != "参加できません: 招待が必要です" {
			t.Errorf("参加できない理由: %v", err)
		}
		if _, ok := w.find("main", "#secret"); ok {
			t.Error("参加できなかったチャンネルが一覧に残った")
		}
		if again, err := w.hub.Join(context.Background(), "main", "#B", ""); err != nil || again != id {
			t.Errorf("参加済みのチャンネル: %d, %v", again, err)
		}
		if _, err := w.hub.Join(context.Background(), "main", "b", ""); err == nil {
			t.Error("# のない名前を受け付けた")
		}

		w.hub.Close(w.conv("main", "#c").ID, "")
		c.Expect("PART #c")
		c.Send(":kuro!~k@h PRIVMSG #c :行き違い", ":Taro!~taro@client.test PART #c")
		if _, ok := w.find("main", "#c"); ok {
			t.Error("退出したチャンネルが一覧に残った")
		}

		c.Send(":kuro!~k@h KICK #a Taro :荒らし")
		c.Quiet(10 * time.Minute)
		if a := w.conv("main", "#a"); a.Joined || a.Problem != "kuro にキックされました: 荒らし" {
			t.Errorf("キックされた後: %+v", a)
		}

		// 再起動。設定ファイルの #a と、画面から参加した #b(キー付き)に入る
		w.stop()
		w.start()
		c = w.servers["main:6667"].Accept()
		c.Login("Taro")
		c.Expect("JOIN #b,#a kagi")
		c.Send(":irc.test 475 Taro #b :Cannot join channel (+k)")
		if b := w.conv("main", "#b"); b.Problem != "参加できません: キーが違います" {
			t.Errorf("自動で参加できなかった理由: %+v", b)
		}
	})
}

// T25: 参加の返事を待つ間に閉じたチャンネルは、参加できたら、すぐに退出する。
func TestCloseWhileJoining(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.servers["main:6667"].Accept()
		c.Login("Taro")
		c.Expect("JOIN #a")
		w.hub.Close(w.conv("main", "#a").ID, "")
		c.Quiet(time.Second)
		enter(c, "#a", "@Taro", "kuro")
		c.Expect("PART #a")
		if _, ok := w.find("main", "#a"); ok {
			t.Error("閉じたチャンネルが、一覧に戻った")
		}
		c.Send(":Taro!~taro@client.test PART #a")
		c.Quiet(time.Second) // 退出できたことが、伝わるのを待つ

		// 改めて参加したときは、退出しない
		w.hub.Close(1, "")
		go w.hub.Join(context.Background(), "main", "#a", "")
		c.Expect("JOIN #a")
		enter(c, "#a", "@Taro", "kuro")
		c.Quiet(time.Minute)
		if a := w.conv("main", "#a"); !a.Joined {
			t.Errorf("参加し直した後: %+v", a)
		}

		// 返事が来る前に切れたら、つなぎ直したときは、設定ファイルのとおりに入る
		c.Send(":Taro!~taro@client.test PART #a")
		w.hub.Close(w.conv("main", "#a").ID, "")
		c.Close()
		c = w.connect("main")
		c.Quiet(time.Minute)
		if a := w.conv("main", "#a"); !a.Joined {
			t.Errorf("つなぎ直した後: %+v", a)
		}
	})
}

// T25: 退出の返事を待つ間に参加し直したら、退出できてから入り直す。
func TestJoinWhileLeaving(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		id := w.conv("main", "#a").ID
		w.hub.Close(id, "")
		c.Expect("PART #a")
		var got int64
		var err error
		done := make(chan struct{})
		go func() { got, err = w.hub.Join(context.Background(), "main", "#a", "kagi"); close(done) }()
		c.Quiet(time.Second) // 先に JOIN を送ると、サーバは無視する
		c.Send(":Taro!~taro@client.test PART #a")
		c.Expect("JOIN #a kagi")
		enter(c, "#a", "@Taro", "kuro")
		<-done
		if a := w.conv("main", "#a"); err != nil || got != id || !a.Joined {
			t.Errorf("入り直した後: %+v, %d, %v", a, got, err)
		}

		// 入り直すのを待つ間に、また閉じたら、入らない
		w.hub.Close(id, "")
		c.Expect("PART #a")
		go w.hub.Join(context.Background(), "main", "#a", "")
		c.Quiet(time.Second)
		w.hub.Close(id, "")
		c.Expect("PART #a")
		c.Send(":Taro!~taro@client.test PART #a", ":irc.test 442 Taro #a :You are not on that channel")
		c.Quiet(time.Minute)
		if _, ok := w.find("main", "#a"); ok {
			t.Error("閉じたチャンネルが、一覧に戻った")
		}
	})
}

// T63: 1 対 1 の会話。
func TestQuery(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		c.Send(":kuro!~k@h PRIVMSG Taro :内緒の話", ":kuro!~k@h PRIVMSG Taro :\x01ACTION がささやく\x01")
		q := w.conv("main", "kuro")
		if q.Kind != "query" || q.Unread != 2 || q.Notify != NotifyAll {
			t.Errorf("届いた後: %+v", q)
		}
		if _, err := w.send(q.ID, "はい", "1"); err != nil {
			t.Fatal(err)
		}
		c.Expect("PRIVMSG kuro はい")
		w.hub.Close(q.ID, "")
		if _, ok := w.find("main", "kuro"); ok {
			t.Error("閉じた会話が一覧に残った")
		}
		c.Quiet(time.Minute) // PART は送らない
		c.Send(":KURO!~k@h PRIVMSG Taro :もしもし", ":kuro!~k@h NICK shiro")
		again := w.conv("main", "shiro") // 相手が改名すると、会話の名前も変わる
		if again.ID != q.ID || again.Unread != 1 {
			t.Errorf("また届いた後: %+v", again)
		}
		// サーバからのお知らせは、会話の一覧に出さない
		before := len(w.snapshot().Conversations)
		c.Send(":irc.test NOTICE Taro :保守のお知らせ", "NOTICE AUTH :*** Looking up your hostname")
		s := w.snapshot()
		if len(s.Conversations) != before {
			t.Error("サーバからのお知らせが一覧に出た")
		}
		w.expectHistory(s.Networks[0].ServerID, "notice irc.test 保守のお知らせ", "notice  *** Looking up your hostname")
	})
}

// T16、T77、T78: 発言の送信。
func TestSend(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		id := w.conv("main", "#a").ID
		if _, err := w.send(id, "早すぎる", "0"); err != errOffline {
			t.Errorf("つながる前: %v", err)
		}
		c := w.connect("main")
		events[MessageEvent](w, "message")

		// 空行は送らない。同じ識別子で 3 回頼まれても、1 回しか送らない
		for range 3 {
			if r, err := w.send(id, "一\r\n\n  \n二\n三", "a"); err != nil || r.Done == r.Queued {
				t.Fatal(r, err)
			}
		}
		c.Expect("PRIVMSG #a 一", "PRIVMSG #a 二", "PRIVMSG #a 三")
		synctest.Wait()
		if r, err := w.send(id, "一\n二\n三", "a"); err != nil || !r.Done {
			t.Errorf("送り終えた発言の送り直し: %+v, %v", r, err)
		}
		c.Quiet(time.Minute)
		var rest []string
		for _, e := range events[MessageEvent](w, "message") {
			if e.ClientID != "a" || !e.Message.Self || e.Unread != 0 {
				t.Errorf("画面への知らせ: %+v", e)
			}
			rest = append(rest, e.Rest)
		}
		if !slices.Equal(rest, []string{"二\n三", "三", ""}) {
			t.Errorf("残りの知らせ: %q", rest)
		}
		for name, c := range map[string]struct{ text, id string }{
			"空":             {" \n ", "b"},
			"識別子なし":         {"x", ""},
			"識別子に / が入っている": {"x", "b/1"},
		} {
			if _, err := w.send(id, c.text, c.id); err == nil {
				t.Errorf("%s を受け付けた", name)
			}
		}
	})
}

// 送っている途中で切れたら、残りを知らせる。同じ識別子で送り直すと、残りだけを送る。
func TestSendInterrupted(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		id := w.conv("main", "#a").ID
		text := "1\n2\n3\n4\n5\n6\n7\n8"
		w.send(id, text, "a")
		for range 6 {
			c.Next()
		}
		c.Close()
		if got := events[FailedEvent](w, "failed"); len(got) != 1 || got[0] != (FailedEvent{"a", id, "7\n8"}) {
			t.Errorf("送れなかった知らせ: %+v", got)
		}
		if _, err := w.send(id, text, "a"); err != errOffline {
			t.Errorf("切れている間の送り直し: %v", err)
		}

		w.stop() // 再起動をはさんでも、残りだけを送る
		w.start()
		c = w.connect("main")
		if r, err := w.send(id, text, "a"); err != nil || r.Done {
			t.Fatal(r, err)
		}
		c.Expect("PRIVMSG #a 7", "PRIVMSG #a 8")
		synctest.Wait()
		if r, err := w.send(id, text, "a"); err != nil || !r.Done {
			t.Errorf("送り終えた後の送り直し: %+v, %v", r, err)
		}
		c.Quiet(time.Minute)
	})
}

// T77: 返事を受け取れなかった画面が、送らずに、送り終えたかだけを確かめる。
func TestSendCheck(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		id := w.conv("main", "#a").ID
		c.Send(":kuro!~k@h PRIVMSG Taro :もしもし")
		check := func(text, clientID string) SendResult {
			t.Helper()
			r, err := w.hub.Send(context.Background(), id, Speech{Text: text, ClientID: clientID, Check: true})
			if err != nil {
				t.Fatal(text, err)
			}
			return r
		}
		// 送る前は、残りを返すだけで、何も送らない
		before := len(w.snapshot().Conversations)
		for i, text := range []string{"一\n二", "//me と打つ", "/me が踊る", "/msg kuro やあ", "/notice #a 告知", "/msg shiro はじめまして", "/topic 新しい", "/raw X"} {
			if r := check(text, string(rune('a'+i))); r.Rest != text || r.Queued || r.Done {
				t.Errorf("送る前の %q: %+v", text, r)
			}
		}
		c.Quiet(time.Minute)
		if got := len(w.snapshot().Conversations); got != before {
			t.Errorf("確かめただけで会話が増えた: %d → %d", before, got)
		}

		for i, text := range []string{"一", "//me と打つ", "/me が踊る", "/msg kuro やあ", "/notice #a 告知"} {
			clientID := string(rune('a' + i))
			w.send(id, text, clientID)
			c.Next()
			synctest.Wait()
			if r := check(text, clientID); !r.Done {
				t.Errorf("送った後の %q: %+v", text, r)
			}
		}

		// 途中で切れたら、残りを、入力欄に戻せる形で返す。つながっていなくても確かめられる
		time.Sleep(time.Minute)
		long := strings.Repeat("長", 300)
		w.send(id, "1\n2\n3\n//4", "x")
		w.send(id, "/me "+long, "y")
		if r := check("/me "+long, "y"); !r.Queued {
			t.Errorf("送っている途中: %+v", r)
		}
		for range 5 {
			c.Next()
		}
		c.Close()
		synctest.Wait()
		if r := check("1\n2\n3\n//4", "x"); !r.Done {
			t.Errorf("切れる前に送り終えた発言: %+v", r)
		}
		if r := check("/me "+long, "y"); !strings.HasPrefix(r.Rest, "/me 長") || len(r.Rest) >= len(long) {
			t.Errorf("途中まで送った「/me」の残り: %+v", r)
		}
	})
}

// 長い発言は、相手に届くときの長さで分ける。JIS で送れない文字は、先に確かめる。
func TestSendLongAndUnsendable(t *testing.T) {
	jis := networkConfig("jis", "#a")
	jis.Encoding = "iso-2022-jp"
	play(t, testConfig(networkConfig("main", "#日本語のチャンネル"), jis), func(t *testing.T, w *world) {
		c := w.connect("main")
		id := w.conv("main", "#日本語のチャンネル").ID
		text := strings.Repeat("長い発言です。", 60)
		for i, command := range []string{"", "/me "} {
			if _, err := w.send(id, command+text, string(rune('a'+i))); err != nil {
				t.Fatal(err)
			}
			var joined strings.Builder
			for joined.Len() < len(text) {
				line := c.Next().Text
				if n := len(":Taro!~taro@client.test " + line + "\r\n"); n > 512 {
					t.Errorf("相手に届く行が %d バイト", n)
				}
				_, body, _ := strings.Cut(line, "ネル ")
				body = strings.TrimPrefix(strings.TrimPrefix(body, ":"), "\x01ACTION ")
				joined.WriteString(strings.TrimSuffix(body, "\x01"))
			}
			if joined.String() != text {
				t.Errorf("つなげても元に戻らない: %s", joined.String())
			}
		}

		c = w.connect("jis")
		id = w.conv("jis", "#a").ID
		r, err := w.send(id, "いいね♥ 👍👍", "x")
		if err != nil || !slices.Equal(r.Unsendable, []string{"♥", "👍"}) {
			t.Errorf("送れない文字: %+v, %v", r, err)
		}
		c.Quiet(time.Minute)
		if _, err := w.hub.Send(context.Background(), id, Speech{Text: "いいね♥", ClientID: "x", Replace: true}); err != nil {
			t.Fatal(err)
		}
		c.Next()
		if got := w.history(id); got[len(got)-1] != "privmsg Taro いいね〓" {
			t.Errorf("置き換えた発言の記録: %q", got)
		}
	})
}

// T60: 「/」で始まる命令。
func TestCommands(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		c.Send(":kuro!~k@h PRIVMSG Taro :やあ")
		channel, query := w.conv("main", "#a").ID, w.conv("main", "kuro").ID
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // 返事を待たない
		for i, step := range []struct {
			conv       int64
			text, want string
		}{
			{channel, "/join #b kagi", "JOIN #b kagi"},
			{channel, "/JOIN　#c", "JOIN #c"},
			{channel, "/nick Jiro", "NICK Jiro"},
			{channel, "/topic 新しい 話題", "TOPIC #a :新しい 話題"},
			{query, "/topic #a 話題", "TOPIC #a 話題"},
			{channel, "/topic #1 は番号です", "TOPIC #a :#1 は番号です"},
			{channel, "/me が 踊る", "PRIVMSG #a :\x01ACTION が 踊る\x01"},
			{channel, "/msg kuro 元気 ?", "PRIVMSG kuro :元気 ?"},
			{query, "/msg #a やあ", "PRIVMSG #a やあ"},
			{channel, "/notice kuro お知らせ", "NOTICE kuro お知らせ"},
			{channel, "/whois hazuki", "WHOIS hazuki"},
			{query, "/whois", "WHOIS kuro"},
			{channel, "/kick kuro 荒らし の ため", "KICK #a kuro :荒らし の ため"},
			{query, "/kick #a kuro", "KICK #a kuro"},
			{channel, "/mode +o-v kuro kuro", "MODE #a +o-v kuro kuro"},
			{channel, "/mode", "MODE #a"},
			{query, "/mode Taro +i", "MODE Taro +i"},
			{channel, "/invite hazuki", "INVITE hazuki #a"},
			{query, "/invite hazuki #a", "INVITE hazuki #a"},
			{channel, "/away 食事 中", "AWAY :食事 中"},
			{channel, "/away", "AWAY"},
			{channel, "/raw NAMES #x,#y", "NAMES #x,#y"},
			{channel, "//join は命令です", "PRIVMSG #a :/join は命令です"},
			{channel, "/part #a また 明日", "PART #a :また 明日"},
		} {
			_, err := w.hub.Send(ctx, step.conv, Speech{Text: step.text, ClientID: string(rune('a' + i))})
			if err != nil && err != errNoAnswer {
				t.Errorf("%s: %v", step.text, err)
			}
			c.Expect(step.want)
		}
		for i, text := range []string{
			"/unknown", "/", "/ ", "/join", "/join b", "/nick", "/nick a b", "/me", "/msg", "/msg #x やあ", "/notice kuro",
			"/invite", "/kick", "/raw", "/me 1 行目\n2 行目",
		} {
			if r, err := w.send(channel, text, string(rune('A'+i))); err == nil {
				t.Errorf("%q を受け付けた: %+v", text, r)
			}
		}
		if _, err := w.send(query, "/mode +o kuro", "Z"); err == nil {
			t.Error("1 対 1 の会話で、対象のないモードの変更を受け付けた")
		}
		c.Quiet(time.Minute)
	})
}

// 結果を待つ命令は、成功と失敗を返す。そのほかの返事は、打った会話に出す。
func TestCommandResults(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		id := w.conv("main", "#a").ID
		try := func(text, line string, replies ...string) (SendResult, error) {
			t.Helper()
			var r SendResult
			var err error
			done := make(chan struct{})
			go func() { r, err = w.send(id, text, text[1:4]+"-"+time.Now().Format("150405")); close(done) }()
			c.Expect(line)
			c.Send(replies...)
			<-done
			time.Sleep(time.Second)
			return r, err
		}
		if _, err := try("/nick kuro", "NICK kuro", ":irc.test 433 Taro kuro :Nickname already in use"); err == nil || err.Error() != "nick を変えられません: その nick は使われています" {
			t.Errorf("nick の失敗: %v", err)
		}
		if _, err := try("/nick Jiro", "NICK Jiro", ":Taro!~taro@client.test NICK :Jiro"); err != nil || w.snapshot().Networks[0].Nick != "Jiro" {
			t.Errorf("nick の変更: %v", err)
		}
		if _, err := try("/topic x", "TOPIC #a x", ":irc.test 482 Jiro #a :You are not channel operator"); err == nil || err.Error() != "トピックを変えられません: オペ権限がありません" {
			t.Errorf("トピックの失敗: %v", err)
		}
		if r, err := try("/topic 話題", "TOPIC #a 話題", ":Jiro!~taro@client.test TOPIC #a :話題"); err != nil || r.Queued || w.conv("main", "#a").Topic != "話題" {
			t.Errorf("トピックの変更: %v", err)
		}
		if r, err := try("/join #b", "JOIN #b", ":Jiro!~taro@client.test JOIN #b"); err != nil || r.Open != w.conv("main", "#b").ID {
			t.Errorf("参加: %+v, %v", r, err)
		}
		if r, err := try("/msg hazuki やあ", "PRIVMSG hazuki やあ", ":irc.test 401 Jiro hazuki :No such nick"); err != nil || r.Open != w.conv("main", "hazuki").ID {
			t.Errorf("1 対 1 の発言: %+v, %v", r, err)
		}
		if got := events[ReplyEvent](w, "reply"); len(got) != 1 || got[0].Conv != w.conv("main", "hazuki").ID || got[0].Text != "hazuki: 相手が見つかりません" {
			t.Errorf("届かなかった知らせ: %+v", got)
		}
		if _, err := try("/whois kuro", "WHOIS kuro",
			":irc.test 311 Jiro kuro ~k host.example * :くろ",
			":irc.test 319 Jiro kuro :@#a #x",
			":irc.test 317 Jiro kuro 3700 946684800 :seconds idle, signon time",
			":irc.test 318 Jiro kuro :End of WHOIS list"); err != nil {
			t.Error(err)
		}
		var texts []string
		for _, r := range events[ReplyEvent](w, "reply") {
			if r.Conv != id {
				t.Errorf("別の会話に返事が出た: %+v", r)
			}
			texts = append(texts, r.Text)
		}
		if want := []string{"kuro は ~k@host.example(くろ)", "参加しているチャンネル: @#a #x",
			"操作なし: 1 時間 1 分、接続した時刻: " + time.Unix(946684800, 0).Format(timeFormat)}; !slices.Equal(texts, want) {
			t.Errorf("whois の返事\n got %q\nwant %q", texts, want)
		}
		// 長すぎる返事は、途中でやめる
		var list []string
		for range 300 {
			list = append(list, ":irc.test 322 Jiro #x 3 :話題")
		}
		if _, err := try("/raw LIST", "LIST", list...); err != nil {
			t.Error(err)
		}
		if got := events[ReplyEvent](w, "reply"); len(got) != maxReplies || got[0].Text != "#x 3: 話題" || !strings.Contains(got[maxReplies-1].Text, "省略") {
			t.Errorf("長い返事が %d 行出た", len(got))
		}
		// しばらくたった後の知らせは、命令への返事とはみなさない
		time.Sleep(replyWait)
		c.Send(":irc.test 372 Jiro :- お知らせ")
		if got := events[ReplyEvent](w, "reply"); len(got) != 0 {
			t.Errorf("関係のない知らせが出た: %+v", got)
		}
	})
}

// 受け取りが止まった画面は切り離し、ほかの画面を待たせない。
func TestSlowScreen(t *testing.T) {
	play(t, testConfig(networkConfig("main", "#a")), func(t *testing.T, w *world) {
		c := w.connect("main")
		slow, _, _ := w.hub.Subscribe()
		for range subscriptionBuffer + 10 {
			c.Send(":kuro!~k@h PRIVMSG #a :連投")
			synctest.Wait()
			for len(w.screen.Events) > 0 {
				<-w.screen.Events
			}
		}
		n := 0
		for range slow.Events {
			n++
		}
		if n != subscriptionBuffer {
			t.Errorf("止まった画面に %d 件たまった", n)
		}
		slow.Close() // 切り離された後に閉じてもよい
		c.Send(":kuro!~k@h PRIVMSG #a :最後")
		if got := events[MessageEvent](w, "message"); len(got) != 1 {
			t.Errorf("ほかの画面に %d 件届いた", len(got))
		}
	})
}
