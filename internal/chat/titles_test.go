package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/irctest"
)

// titleConfig は、タイトルの投稿だけを使う設定。
func titleConfig(channels ...string) *config.Config {
	cfg := testConfig(networkConfig("main", channels...))
	cfg.Auto.Title.Enabled = true
	return cfg
}

// pages は、「http://site/秒数/題」の題を、その秒数だけ待って返す。題が「-」なら、タイトルのないページとする。
func pages(ctx context.Context, url string) (string, error) {
	var seconds int
	var title string
	if _, err := fmt.Sscanf(url, "http://site/%d/%s", &seconds, &title); err != nil {
		return "", errors.New("404")
	}
	select {
	case <-time.After(time.Duration(seconds) * time.Second):
		return strings.TrimSuffix(title, "-"), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// 画面のリンク(web/src/text.test.ts)と、同じものを URL とみなす。
func TestFindURLs(t *testing.T) {
	for text, want := range map[string][]string{
		"見て https://example.com/a?b=1#c です":        {"https://example.com/a?b=1#c"},
		"https://example.com/。":                    {"https://example.com/"},
		"https://example.com/a、次":                  {"https://example.com/a"},
		"(https://example.com/a)":                  {"https://example.com/a"},
		"https://ja.example.org/wiki/A_(B)":        {"https://ja.example.org/wiki/A_(B)"},
		"[https://example.com/a[1]]":               {"https://example.com/a[1]"},
		"https://example.com/aを見て":                 {"https://example.com/a"},
		"https://example.com/a.":                   {"https://example.com/a"},
		"「http://example.com」":                     {"http://example.com"},
		"ttp://example.com/a":                      {"http://example.com/a"},
		"ttps://example.com/a":                     {"https://example.com/a"},
		"HTTPS://EXAMPLE.COM/A":                    {"https://EXAMPLE.COM/A"},
		"http://a.example/ http://b.example/ http": {"http://a.example/", "http://b.example/"},
		"http://":              nil,
		"https:///a":           nil,
		"http://.,":            nil,
		"ftp://example.com/":   nil,
		"xhttp://example.com/": nil,
		"example.com":          nil,
	} {
		if got := findURLs(text); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
}

// T32: 1 つの発言につき 3 件まで、URL の順に投稿する。自分の発言にも投稿する。
func TestTitles(t *testing.T) {
	play(t, titleConfig("#a"), func(t *testing.T, w *world) {
		w.title = pages
		c := w.connect("main")
		start := time.Now()
		c.Send(":kuro!~k@h PRIVMSG #a :http://site/3/A と http://site/1/B と http://site/5/C と http://site/0/D")
		wantLines(t, "4 件", sent(c, start, time.Minute), "3.0 NOTICE #a A", "3.0 NOTICE #a B", "5.0 NOTICE #a C")

		start = time.Now()
		c.Send(":kuro!~k@h PRIVMSG #a :\x01ACTION は http://site/0/\x02bold\x02 を見た\x01")
		wantLines(t, "/me", sent(c, start, time.Minute), "0.0 NOTICE #a bold")
		id := w.conv("main", "#a").ID
		if got := w.conv("main", "#a"); got.Unread != 1 { // タイトルを投稿しても、読んだことにはならない
			t.Errorf("未読が %d 件", got.Unread)
		}

		start = time.Now()
		w.send(id, "見て http://site/1/mine\nこれも http://site/0/next", "x1")
		w.send(id, "/me は http://site/2/action を見た", "x2")
		wantLines(t, "自分の発言", sent(c, start, time.Minute),
			"0.0 PRIVMSG #a :見て http://site/1/mine", "0.0 PRIVMSG #a :これも http://site/0/next",
			"0.0 PRIVMSG #a :\x01ACTION は http://site/2/action を見た\x01",
			"1.0 NOTICE #a mine", "1.0 NOTICE #a next", "2.0 NOTICE #a action")
		w.expectHistory(id,
			"join Taro ~taro@client.test", "privmsg kuro http://site/3/A と http://site/1/B と http://site/5/C と http://site/0/D",
			"notice Taro A", "notice Taro B", "notice Taro C",
			"action kuro は http://site/0/\x02bold\x02 を見た", "notice Taro bold",
			"privmsg Taro 見て http://site/1/mine", "privmsg Taro これも http://site/0/next", "action Taro は http://site/2/action を見た",
			"notice Taro mine", "notice Taro next", "notice Taro action")
		if failed := events[FailedEvent](w, "failed"); len(failed) > 0 {
			t.Errorf("送れなかったことになった: %+v", failed)
		}
	})
}

// T31、T34: 投稿しない場合。
func TestNoTitle(t *testing.T) {
	const link = "http://site/0/title"
	exclude := func(cfg *config.Config) { cfg.Auto.Title.Exclude = []string{"#A[1]@MAIN", "#b@other"} }
	for name, c := range map[string]struct {
		change func(cfg *config.Config)
		line   string
		want   int
	}{
		"普通の発言":          {nil, ":kuro!~k@h PRIVMSG #a{1} :" + link, 1},
		"設定で止めた":         {func(cfg *config.Config) { cfg.Auto.Title.Enabled = false }, ":kuro!~k@h PRIVMSG #a{1} :" + link, 0},
		"対象外のチャンネル":      {exclude, ":kuro!~k@h PRIVMSG #a{1} :" + link, 0},
		"対象外のものと似たチャンネル": {exclude, ":kuro!~k@h PRIVMSG #b :" + link, 1},
		"NOTICE":  {nil, ":kuro!~k@h NOTICE #a{1} :" + link, 0},
		"1 対 1":   {nil, ":kuro!~k@h PRIVMSG Taro :" + link, 0},
		"タイトルがない": {nil, ":kuro!~k@h PRIVMSG #a{1} :http://site/0/-", 0},
		"取得できない":  {nil, ":kuro!~k@h PRIVMSG #a{1} :http://nowhere/", 0},
		"トピック":    {nil, ":kuro!~k@h TOPIC #a{1} :" + link, 0},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := titleConfig("#a{1}", "#b")
			if c.change != nil {
				c.change(cfg)
			}
			play(t, cfg, func(t *testing.T, w *world) {
				w.title = pages
				conn := w.connect("main")
				conn.Send(":irc.test 005 Taro CASEMAPPING=rfc1459 :are supported on this server", c.line) // [ と { を同じ文字とみなすサーバ
				if got := conn.During(time.Minute); len(got) != c.want {
					t.Errorf("%q", got)
				}
			})
		})
	}
	play(t, titleConfig("#a"), func(t *testing.T, w *world) {
		w.title = pages
		c := w.connect("main")
		id := w.conv("main", "#a").ID
		w.send(id, "/notice #a "+link, "x1")
		w.send(id, "/msg kuro "+link, "x2")
		wantLines(t, "自分の NOTICE と 1 対 1", sent(c, time.Now(), time.Minute), "0.0 NOTICE #a "+link, "0.0 PRIVMSG kuro "+link)
	})
}

// T37: 送れない文字、長いタイトル、改行。
func TestTitleText(t *testing.T) {
	cfg := titleConfig("#a")
	jis := networkConfig("jis", "#a")
	jis.Encoding = "iso-2022-jp"
	cfg.Networks = append(cfg.Networks, jis)
	play(t, cfg, func(t *testing.T, w *world) {
		long := strings.Repeat("長い題名、", 100)
		w.title = func(_ context.Context, url string) (string, error) {
			return map[string]string{
				"http://long/": long, "http://break/": "一\r\nQUIT :bye", "http://odd/": "題 – 名 ♥", "http://command/": ":QUIT",
			}[url], nil
		}
		utf8, jis := w.connect("main"), w.connect("jis")
		const say = ":kuro!~k@h PRIVMSG #a :http://break/ http://odd/ http://command/"
		utf8.Send(say)
		utf8.Expect("NOTICE #a :一 QUIT :bye", "NOTICE #a :題 – 名 ♥", "NOTICE #a ::QUIT")
		jis.Send(say)
		for _, line := range []string{"NOTICE #a :一 QUIT :bye", "NOTICE #a :題 - 名 〓", "NOTICE #a ::QUIT"} {
			jis.Expect(string(irc.JIS.Encode(line)))
		}

		for _, c := range []*irctest.Conn{utf8, jis} {
			c.Send(":kuro!~k@h PRIVMSG #a :http://long/")
		}
		for name, c := range map[string]string{"main": utf8.Next().Text, "jis": jis.Next().Text} {
			if n := len(":Taro!~taro@client.test " + c + "\r\n"); n > 512 || n < 480 {
				t.Errorf("%s: %d バイト", name, n)
			}
			body := w.history(w.conv(name, "#a").ID)
			if last := body[len(body)-1]; !strings.HasSuffix(last, "…") || !strings.HasPrefix("notice Taro "+long, strings.TrimSuffix(last, "…")) {
				t.Errorf("%s: %q", name, last)
			}
		}
		utf8.Quiet(time.Minute)
		jis.Quiet(time.Minute)
	})
}

// T38: 調べている間も、ほかの発言はすぐに届く。
func TestTitleDoesNotBlock(t *testing.T) {
	play(t, titleConfig("#a"), func(t *testing.T, w *world) {
		w.title = pages
		c := w.connect("main")
		id := w.conv("main", "#a").ID
		start := time.Now()
		c.Send(":kuro!~k@h PRIVMSG #a :http://site/9/late")
		time.Sleep(time.Second)
		c.Send(":kuro!~k@h PRIVMSG #a :次の話")
		w.send(id, "返事", "x1")
		c.Expect("PRIVMSG #a 返事")
		if got := w.history(id); time.Since(start) != time.Second || got[len(got)-2] != "privmsg kuro 次の話" {
			t.Errorf("%v 後: %q", time.Since(start), got)
		}
		wantLines(t, "遅れて投稿", sent(c, start, time.Minute), "9.0 NOTICE #a late")
	})
}

// 調べるのは一度に 10 件まで。終わったもの、やめたもの、切れて送れなかったものは、数から除く。
func TestTitleFlood(t *testing.T) {
	play(t, titleConfig("#a"), func(t *testing.T, w *world) {
		w.title = pages
		c := w.connect("main")
		flood := func(seconds int) {
			for range 6 {
				c.Send(fmt.Sprintf(":kuro!~k@h PRIVMSG #a :%s", strings.Repeat(fmt.Sprintf("http://site/%d/title ", seconds), 3)))
			}
		}
		expect := func(what string, want int) {
			t.Helper()
			if got := len(c.During(time.Minute)); got != want {
				t.Errorf("%s: %d 件, want %d", what, got, want)
			}
		}
		flood(1)
		expect("続けて貼られた", 10)
		flood(1)
		expect("終わった後", 10)
		flood(31)
		expect("30 秒でやめる", 0)
		flood(29)
		expect("やめた後", 10)

		flood(20)
		time.Sleep(time.Second)
		c.Close() // 調べている間に切れた
		c = w.connect("main")
		synctest.Wait()
		c.Send(":kuro!~k@h PART #a")
		expect("切れる前の分", 10) // つなぎ直していれば、投稿する
		c.Send(":Taro!~taro@client.test PART #a")
		time.Sleep(time.Second)
		enter(c, "#a", "@Taro", "kuro")
		flood(1)
		expect("つなぎ直した後", 10)

		flood(1)
		time.Sleep(1500 * time.Millisecond)
		c.Close() // 投稿を待っている間に切れた
		if n := len(c.During(time.Second)); n != 5 {
			t.Fatalf("切れる前に %d 件送った", n)
		}
		c = w.connect("main")
		flood(1)
		expect("投稿を待っている間に切れた後", 10)
		if failed := events[FailedEvent](w, "failed"); len(failed) > 0 {
			t.Errorf("自分の発言が送れなかったことになった: %+v", failed)
		}
	})
}
