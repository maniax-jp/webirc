package chat

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// サーバから、引数の足りない行や、つじつまの合わない行がいくら届いても、止まらない。
func TestStrangeLines(t *testing.T) {
	prefixes := []string{"", ": ", ":Taro ", ":Taro!~taro@client.test ", ":kuro!~k@h ", ":irc.test ", ":@ ", ":!@ ", "@tag=1 :kuro!~k@h ", "@ "}
	commands := strings.Fields(`001 005 301 305 311 312 317 319 324 329 331 332 333 341 346 347 348 349 353 366 367 368 372 376 401 403
		404 421 422 431 432 433 437 438 441 442 461 464 465 471 473 475 477 482 ERROR INVITE JOIN KICK MODE NICK NOTICE PART PING PONG
		PRIVMSG QUIT TOPIC WALLOPS JOIN PART MODE NICK PRIVMSG XYZ join`)
	params := []string{"", "Taro", "Taro", "Taro", "kuro", "kuro", "#a", "#a", "#a", "#A", "#雑談", "#", "&", "+", "+a", "@#a", "@", "@Taro",
		"+o", "-o", "+ooo", "+bk", "-", "=", ":", ":Taro kuro", ":@Taro +kuro @", ":\x01ACTION", ":\x01ACTION \x01", ":\x01VERSION\x01", ":\x01", ":\x03",
		":\x0304,", ":https://", ":https://example.com/", "0", "-1", "999999999999999999999999", "PREFIX=(ov)@+", "PREFIX=", "PREFIX=()", "CHANTYPES=",
		"CHANMODES=,,,", "CHANMODES=", "MODES=", "MODES=0", "CASEMAPPING=", "NICKLEN=0", "NICKLEN=1", "a,b", "\xff\xfe", "\x1b$B", "\x1b$B!", ":\x1b(I"}
	for seed := range uint64(16) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			random := rand.New(rand.NewPCG(seed, 0))
			pick := func(list []string) string { return list[random.IntN(len(list))] }
			cfg := testConfig(networkConfig("main", "#a"))
			cfg.Auto.GiveOp, cfg.Auto.GiveOpWait, cfg.Auto.RegainOp, cfg.Auto.NewChannelMode = true, []int{0, 1}, true, "+sn"
			play(t, cfg, func(t *testing.T, w *world) {
				c := w.connect("main")
				go func() { // 送ってきたものは見ない
					for range c.During(1000 * time.Hour) {
					}
				}()
				for i := range 20000 {
					line := pick(prefixes) + pick(commands)
					for range random.IntN(5) {
						line += " " + pick(params)
					}
					c.Send(line)
					if i%100 == 0 {
						time.Sleep(time.Second)
					}
				}
				// 同じ接続のまま、ふつうの行を処理できる
				c.Send(":irc.test 005 Taro CASEMAPPING=ascii PREFIX=(ov)@+ CHANTYPES=# :are supported", ":kuro!~k@h PRIVMSG #last :最後")
				synctest.Wait()
				if last := w.conv("main", "#last"); last.Last == nil || last.Last.Body != "最後" {
					t.Errorf("最後の行を処理していない: %+v", last)
				}
				for _, c := range w.snapshot().Conversations {
					if c.Name == "" {
						t.Errorf("名前のない会話ができた: %+v", c)
					}
				}
			})
		})
	}
}
