package chat

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/irctest"
)

// autoConfig は、自動処理をすべて使う設定。
func autoConfig(channels ...string) *config.Config {
	cfg := testConfig(networkConfig("main", channels...))
	cfg.Auto = config.Auto{NewChannelMode: "+sn", GiveOp: true, GiveOpWait: []int{2, 5}, RegainOp: true}
	return cfg
}

// sent は、届いている行を、届くまでにかかった秒数を付けて返す。
func sent(c *irctest.Conn, start time.Time, wait time.Duration) []string {
	var list []string
	for _, line := range c.During(wait) {
		list = append(list, fmt.Sprintf("%.1f %s", line.At.Sub(start).Seconds(), line.Text))
	}
	return list
}

func wantLines(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got  %q\n want %q", what, got, want)
	}
}

// T26: 自分が作ったチャンネルにだけ、モードを付ける。
func TestNewChannelMode(t *testing.T) {
	play(t, autoConfig(), func(t *testing.T, w *world) {
		c := w.connect("main")
		start := time.Now()
		enter(c, "#new", "@Taro")
		wantLines(t, "作った", sent(c, start, time.Minute), "0.0 MODE #new +sn")
		c.Send(":irc.test 353 Taro = #new :@Taro", ":irc.test 366 Taro #new :End of NAMES list") // 参加者の一覧を読み直した
		enter(c, "#busy", "@kuro", "Taro")
		enter(c, "#empty", "Taro") // 一人だけでも、権限がなければ作ったとはいえない
		enter(c, "#both", "@Taro", "kuro")
		wantLines(t, "作っていない", sent(c, start, time.Minute))
	})
}

// T27: 入ってきた人に、2〜5 秒後にオペ権限を渡す。
func TestGiveOp(t *testing.T) {
	play(t, autoConfig("#a", "#b"), func(t *testing.T, w *world) {
		c := w.connect("main")
		waits := map[string]int{}
		for i := range 60 {
			start := time.Now()
			nick := fmt.Sprintf("guest%d", i)
			c.Send(fmt.Sprintf(":%s!~g@h JOIN #a", nick))
			got := sent(c, start, 10*time.Second)
			if len(got) != 1 || !strings.HasSuffix(got[0], " MODE #a +o "+nick) {
				t.Fatalf("入ってきた人への操作: %q", got)
			}
			waits[strings.Fields(got[0])[0]]++
		}
		if len(waits) != 4 || waits["2.2"] == 0 || waits["5.2"] == 0 { // 0.2 秒は、同時に入った人をまとめるための時間
			t.Errorf("待った時間: %v", waits)
		}

		start := time.Now()
		c.Send(
			":left!~g@h JOIN #a", ":left!~g@h PART #a", // すぐに抜けた
			":again!~g@h JOIN #a", ":again!~g@h QUIT :bye", ":again!~g@h JOIN #a", // 入り直した。渡すのは 1 回だけ
			":given!~g@h JOIN #a", ":kuro!~k@h MODE #a +o given", // ほかの人が先に渡した
			":voice!~g@h JOIN #a", ":kuro!~k@h MODE #a +v voice",
			":before!~g@h JOIN #a", ":before!~g@h NICK after",
			":irc.test 353 Taro = #a :@Taro kuro @given again +voice after", ":irc.test 366 Taro #a :End of NAMES list",
		)
		var nicks []string
		for _, line := range sent(c, start, time.Minute) {
			nicks = append(nicks, strings.Fields(line)[4:]...)
		}
		slices.Sort(nicks)
		wantLines(t, "渡した相手", nicks, "after", "again", "voice")

		c.Send(":kuro!~k@h MODE #a -o Taro", ":irc.test 353 Taro = #a :Taro @kuro", ":irc.test 366 Taro #a :End of NAMES list")
		c.Expect("NAMES #a") // 残りの権限を聞き直す
		start = time.Now()
		c.Send(":late!~g@h JOIN #a")
		wantLines(t, "自分に権限がない", sent(c, start, time.Minute))
		c.Send(":kuro!~k@h MODE #a +o Taro", ":soon!~g@h JOIN #a", ":kuro!~k@h MODE #a -o Taro")
		wantLines(t, "待つ間に権限を失った", sent(c, start, time.Minute), "60.0 NAMES #a")
	})
}

// T28: 大勢が同時に入ってきたら、3 人ずつ、1 秒おきに渡す。
func TestGiveOpGradually(t *testing.T) {
	cfg := autoConfig("#a", "#b")
	cfg.Auto.GiveOpWait = []int{2, 2}
	play(t, cfg, func(t *testing.T, w *world) {
		c := w.connect("main")
		c.Send(":irc.test 005 Taro MODES=5 :are supported on this server") // 1 行で 5 人まで変えられるサーバでも、3 人ずつ
		start := time.Now()
		for i := range 7 {
			c.Send(fmt.Sprintf(":g%d!~g@h JOIN #a", i))
		}
		time.Sleep(50 * time.Millisecond)
		c.Send(":x!~g@h JOIN #b", ":g5!~g@h PART #a")
		var got, nicks []string
		for _, line := range sent(c, start, time.Minute) {
			words := strings.Fields(line)
			got = append(got, strings.Join(words[:4], " "))
			nicks = append(nicks, words[4:]...)
		}
		wantLines(t, "渡した時刻と人数", got, "2.2 MODE #a +ooo", "3.2 MODE #a +ooo", "4.2 MODE #b +o")
		slices.Sort(nicks)
		wantLines(t, "渡した相手", nicks, "g0", "g1", "g2", "g3", "g4", "g6", "x")
	})
}

// alone は、#a に Taro だけが、オペ権限なしで残った状態にする。
func alone(c *irctest.Conn) {
	c.Send(":irc.test 332 Taro #a :前のトピック", ":kuro!~k@h MODE #a -o Taro")
	c.Expect("NAMES #a")
	c.Send(":irc.test 353 Taro = #a :Taro @kuro", ":irc.test 366 Taro #a :End of NAMES list", ":kuro!~k@h QUIT :bye")
	c.Expect("MODE #a", "MODE #a +b", "MODE #a +e", "MODE #a +I")
}

// T29: 権限のないまま一人になったら、入り直して、元の状態に戻す。
func TestRegainOp(t *testing.T) {
	play(t, autoConfig("#a kagi"), func(t *testing.T, w *world) {
		c := w.connect("main")
		alone(c)
		start := time.Now()
		c.Send(
			":irc.test 324 Taro #a +ntkl kagi 10",
			":irc.test 367 Taro #a b1!*@* kuro 1", ":irc.test 367 Taro #a b2!*@* kuro 1", ":irc.test 367 Taro #a b3!*@* kuro 1",
			":irc.test 367 Taro #a b4!*@* kuro 1", ":irc.test 368 Taro #a :End",
			":irc.test 482 Taro #a :You are not channel operator", // 例外のリストは、権限がないと見られないサーバ
			":irc.test 346 Taro #a i1!*@* kuro 1", ":irc.test 347 Taro #a :End",
		)
		wantLines(t, "返事がそろった", sent(c, start, 5*time.Second), "2.0 PART #a") // 6 行目なので、送る間隔の分だけ待つ
		c.Quiet(time.Minute)                                                  // 抜けたことを確かめてから、入り直す
		c.Send(":Taro!~taro@client.test PART #a")
		c.Expect("JOIN #a kagi")
		if got := w.conv("main", "#a").Problem; got != "オペ権限を取り戻すために、入り直しています" {
			t.Errorf("画面に出す説明: %q", got)
		}
		start = time.Now()
		enter(c, "#a", "@Taro")
		wantLines(t, "元に戻す", sent(c, start, time.Minute),
			"0.0 MODE #a +ntkl kagi 10", "0.0 MODE #a +bbb b1!*@* b2!*@* b3!*@*", "0.0 MODE #a +b b4!*@*", "0.0 MODE #a +I i1!*@*",
			"0.0 TOPIC #a 前のトピック")
		if conv := w.conv("main", "#a"); conv.Problem != "" || !conv.Joined {
			t.Errorf("入り直した後: %+v", conv)
		}
		// 調べた結果は、画面に出さない
		if replies := events[map[string]any](w, "reply"); len(replies) > 0 {
			t.Errorf("画面に出た返事: %v", replies)
		}
	})
}

// T29: 返事がそろわなければ、10 秒で進める。人がいれば、入り直さない。
func TestRegainOpCancel(t *testing.T) {
	play(t, autoConfig("#a"), func(t *testing.T, w *world) {
		c := w.connect("main")
		alone(c)
		start := time.Now()
		wantLines(t, "返事がない", sent(c, start, time.Minute), "10.0 PART #a")
		c.Send(":Taro!~taro@client.test PART #a")
		c.Expect("JOIN #a")
		c.Send(":irc.test 473 Taro #a :Cannot join channel (+i)") // 先にだれかが作り、招待制にしていた
		if got := w.conv("main", "#a").Problem; got != "参加できません: 招待が必要です" {
			t.Errorf("入れなかった理由: %q", got)
		}
		enter(c, "#a", "@Taro", "kuro") // 後から自分で入った。前の状態に戻す必要はない
		wantLines(t, "入れた後", sent(c, start, time.Minute))

		alone(c)
		c.Send(":shiro!~s@h JOIN #a", ":irc.test 324 Taro #a +nt", ":irc.test 368 Taro #a :End", ":irc.test 349 Taro #a :End", ":irc.test 347 Taro #a :End")
		wantLines(t, "人が入ってきた", sent(c, start, time.Minute))
	})
}

// T30: 入り直しても権限が付かなければ、10 分間は繰り返さない。
func TestRegainOpPause(t *testing.T) {
	play(t, autoConfig("#a"), func(t *testing.T, w *world) {
		c := w.connect("main")
		alone(c)
		c.Send(":irc.test 324 Taro #a +nt", ":irc.test 368 Taro #a :End", ":irc.test 349 Taro #a :End", ":irc.test 347 Taro #a :End")
		c.Expect("PART #a")
		c.Send(":Taro!~taro@client.test PART #a")
		c.Expect("JOIN #a")
		start := time.Now()
		enter(c, "#a", "Taro") // 権限が付かないサーバ
		visit := func() { c.Send(":kuro!~k@h JOIN #a", ":kuro!~k@h PART #a") }
		visit()
		wantLines(t, "直後", sent(c, start, 9*time.Minute))
		visit()
		wantLines(t, "9 分後", sent(c, start, 2*time.Minute))
		visit()
		if got := sent(c, start, time.Second); len(got) != 4 {
			t.Errorf("11 分後: %q", got)
		}
	})
}

// T31: 設定で止めたものだけが動かない。
func TestAutoOff(t *testing.T) {
	for name, c := range map[string]struct {
		change func(a *config.Auto)
		want   []bool // モード、渡す、取り戻す
	}{
		"すべて使う":     {func(*config.Auto) {}, []bool{true, true, true}},
		"モードを付けない":  {func(a *config.Auto) { a.NewChannelMode = "" }, []bool{false, true, true}},
		"権限を渡さない":   {func(a *config.Auto) { a.GiveOp = false }, []bool{true, false, true}},
		"権限を取り戻さない": {func(a *config.Auto) { a.RegainOp = false }, []bool{true, true, false}},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := autoConfig("#a")
			c.change(&cfg.Auto)
			play(t, cfg, func(t *testing.T, w *world) {
				conn := w.connect("main")
				start := time.Now()
				var got []bool
				enter(conn, "#new", "@Taro")
				got = append(got, len(sent(conn, start, time.Minute)) > 0)
				conn.Send(":shiro!~s@h JOIN #new")
				got = append(got, len(sent(conn, start, time.Minute)) > 0)
				enter(conn, "#old", "Taro", "kuro")
				conn.Send(":kuro!~k@h PART #old")
				got = append(got, len(sent(conn, start, time.Second)) > 0)
				if !slices.Equal(got, c.want) {
					t.Errorf("動いたもの: %v, want %v", got, c.want)
				}
				synctest.Wait()
			})
		})
	}
}
