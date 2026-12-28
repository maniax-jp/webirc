package web

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maniax-jp/webirc/internal/chat"
	"github.com/maniax-jp/webirc/internal/pushtest"
)

const app = "https://irc.example.com" + base

// register は、端末の通知を登録する。
func (d *device) register(endpoint string) *pushtest.Phone {
	d.t.Helper()
	p := pushtest.NewPhone(endpoint)
	if got := d.problem("PUT", "api/push/subscription", p.Subscription(app)); got != "200 " {
		d.t.Fatal("登録できない:", got)
	}
	return p
}

// pushed は、届いた通知を「題名|本文|数字」の形で返す。
func (s *site) pushed(p *pushtest.Phone) []string {
	s.t.Helper()
	synctest.Wait()
	list := []string{}
	for len(s.push.Requests) > 0 {
		if r := <-s.push.Requests; r.URL.String() == p.Endpoint {
			n := p.Open(s.t, r.Body).Notification
			list = append(list, fmt.Sprintf("%s|%s|%d", n.Title, n.Body, n.Data.Badge))
		}
	}
	return list
}

func expect(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got  %q\n want %q", what, got, want)
	}
}

// T82、T83: どの発言を知らせるか。
func TestPushRules(t *testing.T) {
	play(t, []string{"#a"}, func(t *testing.T, s *site) {
		c := s.connect("#a")
		d := s.loggedIn()
		phone := d.register("https://push.example.com/1")
		d.call("PATCH", "api/settings", map[string]any{"keywords": []string{"たろう"}, "stopwords": []string{"ももたろう"}, "order": "recent"}, nil)
		say := func(lines ...string) []string {
			c.Send(lines...)
			return s.pushed(phone)
		}

		expect(t, "キーワード", say(
			":kuro!~k@h PRIVMSG #a :\x02たろう\x02、いる?", ":kuro!~k@h PRIVMSG #a :関係ない話", ":kuro!~k@h PRIVMSG #a :ももたろう",
			":kuro!~k@h NOTICE #a :たろう", ":kuro!~k@h PRIVMSG #a :\x01ACTION たろうを探す\x01", ":kuro!~k@h JOIN #a",
		), "#a|kuro: たろう、いる?|1")
		// 1 対 1 は、除外語を含んでいても知らせる。NOTICE は知らせない
		expect(t, "1 対 1", say(
			":kuro!~k@h PRIVMSG Taro :ももたろうの話", ":kuro!~k@h NOTICE Taro :お知らせ", ":kuro!~k@h PRIVMSG Taro :\x01ACTION が手を振る\x01",
		), "kuro|ももたろうの話|2", "kuro|* kuro が手を振る|4")

		var state State
		f := d.feed(0)
		f.next("state").read(t, &state)
		f.close()
		ids := map[string]int64{}
		for _, conv := range state.Conversations {
			ids[conv.Name] = conv.ID
		}
		level := func(name, notify string) {
			t.Helper()
			if status := d.call("PATCH", fmt.Sprintf("api/conversations/%d", ids[name]), map[string]string{"notify": notify}, nil); status != 200 {
				t.Fatal(name, status)
			}
			d.call("POST", "api/read-all", map[string]int64{"id": 1000}, nil)
		}
		level("#a", "all")
		level("kuro", "keyword")
		expect(t, "範囲を変えた後", say(
			":kuro!~k@h PRIVMSG #a :関係ない話", ":kuro!~k@h NOTICE #a :告知", ":kuro!~k@h PRIVMSG Taro :やあ", ":kuro!~k@h PRIVMSG Taro :たろう?",
		), "#a|kuro: 関係ない話|0", "kuro|たろう?|2")
		level("#a", "none")
		level("kuro", "none")
		expect(t, "知らせない設定", say(":kuro!~k@h PRIVMSG #a :たろう", ":kuro!~k@h PRIVMSG Taro :たろう"))

		// 自分の発言は知らせない
		level("#a", "all")
		d.call("POST", fmt.Sprintf("api/conversations/%d/send", ids["#a"]), map[string]string{"text": "たろうです", "clientId": "x"}, nil)
		c.Next()
		expect(t, "自分の発言", s.pushed(phone))
		expect(t, "自分に送った発言", say(":Taro!~t@h PRIVMSG Taro :たろう"))
	})
}

// T83: 端末ごとに、受け取るかどうかを選べる。
func TestPushDevices(t *testing.T) {
	play(t, []string{"#a"}, func(t *testing.T, s *site) {
		c := s.connect("#a")
		one, two, three := s.loggedIn(), s.loggedIn(), s.loggedIn()
		first, second, third := one.register("https://push.example.com/1"), two.register("https://push.example.com/2"), three.register("https://push.example.com/3")
		say := func(want ...*pushtest.Phone) {
			t.Helper()
			c.Send(":kuro!~k@h PRIVMSG Taro :やあ")
			synctest.Wait()
			got := []string{}
			for len(s.push.Requests) > 0 {
				got = append(got, (<-s.push.Requests).URL.String())
			}
			slices.Sort(got)
			endpoints := []string{}
			for _, p := range want {
				endpoints = append(endpoints, p.Endpoint)
			}
			expect(t, "届いた端末", got, endpoints...)
		}
		say(first, second, third)
		one.call("DELETE", "api/push/subscription", nil, nil)
		say(second, third)
		two.call("POST", "api/logout", nil, nil) // ログアウトした端末には送らない
		say(third)
		again := three.register("https://push.example.com/4") // 登録し直すと、新しいほうだけに送る
		say(again)
		four := s.loggedIn() // ログインし直した同じ端末(送り先が同じ)には、1 回だけ送る
		say(four.register("https://push.example.com/4"))

		if got := one.problem("POST", "api/push/test", nil); got != "400 この端末は、通知を受け取る設定になっていません" {
			t.Errorf("登録していない端末への試し: %s", got)
		}
		if status := four.call("POST", "api/push/test", nil, nil); status != 200 || len(s.push.Requests) != 1 {
			t.Errorf("試し: %d、%d 件", status, len(s.push.Requests))
		}
	})
}

// T84: その会話を見ている画面があるときだけ、知らせない。
func TestPushWatching(t *testing.T) {
	play(t, []string{"#a"}, func(t *testing.T, s *site) {
		c := s.connect("#a")
		c.Send(":kuro!~k@h PRIVMSG Taro :はじめ")
		pc, phone := s.loggedIn(), s.loggedIn()
		registered := phone.register("https://push.example.com/1")
		var state State
		f := pc.feed(0)
		defer f.close()
		f.next("state").read(t, &state)
		query := state.Conversations[slices.IndexFunc(state.Conversations, func(c chat.Conversation) bool { return c.Name == "kuro" })].ID
		watch := func(conv int64) {
			t.Helper()
			if status := pc.call("POST", "api/presence", map[string]any{"stream": state.Stream, "conv": conv}, nil); status != 200 {
				t.Fatal(status)
			}
		}
		say := func(text string) []string {
			c.Send(":kuro!~k@h PRIVMSG Taro :" + text)
			return s.pushed(registered)
		}
		watch(query)
		expect(t, "見ている", say("一"))
		time.Sleep(80 * time.Second)
		expect(t, "80 秒後", say("二"))
		watch(query)
		watch(0) // 画面が隠れたか、3 分間操作がない
		expect(t, "見ていない", say("三"), "kuro|三|4")
		watch(query + 1000)
		expect(t, "別の会話を見ている", say("四"), "kuro|四|5")
		watch(query)
		time.Sleep(100 * time.Second) // 報告が途絶えた
		expect(t, "報告が途絶えた", say("五"), "kuro|五|6")
	})
}

func TestPushRegistration(t *testing.T) {
	play(t, nil, func(t *testing.T, s *site) {
		d := s.loggedIn()
		var key struct{ Key string }
		d.call("GET", "api/push/key", nil, &key)
		if len(key.Key) != 87 {
			t.Errorf("公開鍵: %q", key.Key)
		}
		for name, change := range map[string]func(map[string]any){
			"http の送り先":  func(m map[string]any) { m["endpoint"] = "http://push.example.com/1" },
			"送り先がない":     func(m map[string]any) { delete(m, "endpoint") },
			"壊れた鍵":       func(m map[string]any) { m["keys"].(map[string]string)["p256dh"] = strings.Repeat("A", 87) },
			"短い秘密":       func(m map[string]any) { m["keys"].(map[string]string)["auth"] = "AAAA" },
			"別のサイトの URL": func(m map[string]any) { m["url"] = "https://irc.example.com/other/" },
			"URL ではない":   func(m map[string]any) { m["url"] = "javascript:alert(1)" + base },
		} {
			body := pushtest.NewPhone("https://push.example.com/1").Subscription(app)
			change(body)
			if got := d.problem("PUT", "api/push/subscription", body); !strings.HasPrefix(got, "400 通知の登録の") {
				t.Errorf("%s: %s", name, got)
			}
		}
	})
}
