package irc_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/irctest"
)

// fixture は、偽のサーバと、それにつなぐ Client。
type fixture struct {
	*irctest.Server
	client *irc.Client
	events chan irc.Event
	start  time.Time
	begin  func() // つなぎ始める
}

func baseConfig() irc.Config {
	return irc.Config{Servers: []string{"one:6667"}, Nick: "Taro", User: "taro", Name: "たろう", Version: "webirc", SendInterval: 2 * time.Second}
}

// bubble は、仮想の時計の中でテストを動かす。偽のサーバの準備ができたら f.begin を呼ぶ。
func bubble(t *testing.T, cfg irc.Config, test func(t *testing.T, f *fixture)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		f := &fixture{Server: irctest.NewServer(t), events: make(chan irc.Event, 10000), start: time.Now()}
		cfg.Dial = f.Dial
		f.client = irc.NewClient(cfg, func(e irc.Event) { f.events <- e })
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		begun := false
		f.begin = func() {
			begun = true
			go func() { f.client.Run(ctx); close(done) }()
		}
		defer func() {
			cancel()
			if begun {
				<-done
			}
		}()
		test(t, f)
	})
}

// wait は、条件に合う出来事が起きるまで待つ。
func wait[E any](t *testing.T, f *fixture) E {
	t.Helper()
	for {
		select {
		case e := <-f.events:
			if e, ok := e.(E); ok {
				return e
			}
		case <-time.After(time.Hour):
			var zero E
			t.Fatalf("%T が起きない", zero)
			return zero
		}
	}
}

func (f *fixture) dialTimes() []time.Duration {
	var list []time.Duration
	for _, d := range f.Dials() {
		list = append(list, d.At.Sub(f.start))
	}
	return list
}

// T4: 1 つ目の接続先がだめなら、次の接続先につなぐ。
func TestNextServer(t *testing.T) {
	cfg := baseConfig()
	cfg.Servers = []string{"one:6667", "two:6667"}
	t.Run("拒否", func(t *testing.T) {
		bubble(t, cfg, func(t *testing.T, f *fixture) {
			f.Refuse(func(address string) bool { return address == "one:6667" })
			f.begin()
			c := f.Accept()
			if c.Address != "two:6667" || time.Since(f.start) != 0 {
				t.Errorf("%s に %v 後につないだ", c.Address, time.Since(f.start))
			}
			c.Login("Taro")
			wait[irc.Online](t, f)
		})
	})
	t.Run("応答しない", func(t *testing.T) {
		bubble(t, cfg, func(t *testing.T, f *fixture) {
			f.begin()
			f.Accept().Closed() // 名乗りを受け取っても、何も返さない
			c := f.Accept()
			if c.Address != "two:6667" || time.Since(f.start) != 15*time.Second {
				t.Errorf("%s に %v 後につないだ", c.Address, time.Since(f.start))
			}
			c.Login("Taro")
			wait[irc.Online](t, f)
		})
	})
}

// T120: 1 つの名前に複数のアドレスがあれば、順に試す。つながっても受け付けてくれないサーバで、止まらない。
func TestAddresses(t *testing.T) {
	cfg := baseConfig()
	cfg.Lookup = func(_ context.Context, host string) ([]string, error) {
		if host != "one" {
			return nil, &net.DNSError{Name: host, IsNotFound: true}
		}
		return []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "2001:db8::4", "2001:db8::5"}, nil
	}
	refused := func(address string) bool { return address == "192.0.2.1:6667" || address == "[2001:db8::5]:6667" }
	addresses := func(f *fixture) (list []string) {
		for _, d := range f.Dials() {
			list = append(list, d.Address)
		}
		return list
	}
	t.Run("受け付けてもらえるまで試し、次は、そこから試す", func(t *testing.T) {
		bubble(t, cfg, func(t *testing.T, f *fixture) {
			f.Refuse(refused)
			f.begin()
			c := f.Accept() // 待たせた後に、理由を言わずに切る
			c.Send(":irc.test 020 * :Please wait while we process your connection.")
			time.Sleep(100 * time.Second)
			c.Close()
			f.Accept().Closed() // 何も言わない
			c = f.Accept()
			c.Login("Taro")
			wait[irc.Online](t, f)
			want := []string{"192.0.2.1:6667", "192.0.2.2:6667", "192.0.2.3:6667", "[2001:db8::4]:6667"}
			if got := addresses(f); !slices.Equal(got, want) || time.Since(f.start) != 115*time.Second {
				t.Errorf("%v 後に %q", time.Since(f.start), got)
			}
			c.Close()
			c = f.Accept()
			if c.Address != "[2001:db8::4]:6667" {
				t.Errorf("切れた後に試した先: %s", c.Address)
			}
			c.Login("Taro")
			wait[irc.Online](t, f)
		})
	})
	t.Run("どこにも入れなければ、サーバの断った理由を知らせる", func(t *testing.T) {
		cfg := cfg
		cfg.Servers = []string{"none:6667", "one:6667"}
		bubble(t, cfg, func(t *testing.T, f *fixture) {
			f.Refuse(func(address string) bool { return address != "192.0.2.3:6667" })
			f.begin()
			f.Accept().Send("ERROR :Closing Link: Taro (Too many host connections (global))")
			for {
				if s := wait[irc.Status](t, f); s.State == irc.Waiting {
					if want := "サーバに切断されました: Closing Link: Taro (Too many host connections (global))"; s.Reason != want {
						t.Errorf("理由: %q", s.Reason)
					}
					break
				}
			}
			if got := addresses(f); len(got) != 5 {
				t.Errorf("試した先: %q", got)
			}
		})
	})
	t.Run("名前を引けない", func(t *testing.T) {
		cfg := cfg
		cfg.Servers = []string{"none:6667"}
		bubble(t, cfg, func(t *testing.T, f *fixture) {
			f.begin()
			for {
				if s := wait[irc.Status](t, f); s.State == irc.Waiting {
					if s.Reason != "ホスト名が見つかりません: none" || len(f.Dials()) != 0 {
						t.Errorf("%q, %v", s.Reason, f.Dials())
					}
					return
				}
			}
		})
	})
}

// T119: 接続先が 1 つだけのときは、受け付けの遅いサーバを 3 分まで待つ。断られたら、すぐに理由を知らせる。
func TestSlowServer(t *testing.T) {
	const checking = ":irc.test 020 * :Please wait while we process your connection."
	try := func(name string, test func(t *testing.T, f *fixture, c *irctest.Conn), reason string, after time.Duration) {
		t.Run(name, func(t *testing.T) {
			bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
				f.begin()
				test(t, f, f.Accept())
				if reason == "" {
					wait[irc.Online](t, f)
					return
				}
				for {
					if s := wait[irc.Status](t, f); s.State == irc.Waiting {
						if s.Reason != reason || time.Since(f.start) != after {
							t.Errorf("%v 後に %q", time.Since(f.start), s.Reason)
						}
						return
					}
				}
			})
		})
	}
	try("接続元を調べ終えるまで待たせる", func(t *testing.T, _ *fixture, c *irctest.Conn) {
		c.Send(checking)
		time.Sleep(170 * time.Second)
		c.Login("Taro")
	}, "", 0)
	try("何も言わずに待たせる", func(t *testing.T, _ *fixture, c *irctest.Conn) {
		time.Sleep(170 * time.Second)
		c.Login("Taro")
	}, "", 0)
	try("いつまでも受け付けない", func(t *testing.T, _ *fixture, c *irctest.Conn) {
		c.Send(checking)
	}, "つながりましたが、受け付けてもらえません: Please wait while we process your connection.", 3*time.Minute)
	try("何も言わない", func(*testing.T, *fixture, *irctest.Conn) {}, "応答がありません", 3*time.Minute)
	try("理由を知らせて、すぐには切らない", func(t *testing.T, _ *fixture, c *irctest.Conn) {
		c.Send(checking)
		c.Send("ERROR :Closing Link: Taro[unknown@example.com] (Too many host connections (local))")
	}, "サーバに切断されました: Closing Link: Taro[unknown@example.com] (Too many host connections (local))", 0)
}

// T5: サーバ証明書の検査。
func TestTLS(t *testing.T) {
	cert, pool := selfSigned(t)
	for name, c := range map[string]struct {
		roots  *x509.CertPool
		verify bool
		online bool
	}{
		"正しい証明書":                  {pool, true, true},
		"自己署名":                    {nil, true, false},
		"自己署名で tls_verify: false": {nil, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			go func() {
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					go func() {
						defer conn.Close()
						fmt.Fprint(conn, ":irc.test 001 Taro :Welcome\r\n:irc.test 376 Taro :End\r\n")
						conn.Read(make([]byte, 1000))
						time.Sleep(100 * time.Millisecond)
					}()
				}
			}()
			cfg := baseConfig()
			cfg.TLS, cfg.VerifyTLS, cfg.RootCAs = true, c.verify, c.roots
			cfg.Servers = []string{listener.Addr().String()}
			events := make(chan irc.Event, 100)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go irc.NewClient(cfg, func(e irc.Event) { events <- e }).Run(ctx)
			for {
				select {
				case e := <-events:
					switch e := e.(type) {
					case irc.Online:
						if !c.online {
							t.Error("つながらないはずの証明書でつながった")
						}
						return
					case irc.Status:
						if e.State == irc.Waiting {
							if c.online || !strings.Contains(e.Reason, "証明書") {
								t.Errorf("つながらない: %s", e.Reason)
							}
							return
						}
					}
				case <-time.After(10 * time.Second):
					t.Fatal("何も起きない")
				}
			}
		})
	}
}

func selfSigned(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// T6: サーバパスワードは最初に送る。
func TestPassword(t *testing.T) {
	cfg := baseConfig()
	cfg.Password = "himitsu"
	bubble(t, cfg, func(t *testing.T, f *fixture) {
		f.begin()
		c := f.Accept()
		c.Expect("PASS himitsu", "NICK Taro", "USER taro 0 * たろう")
		c.Send(":irc.test 464 * :Password incorrect")
		c.Closed()
		if s := waitState(t, f, irc.Waiting); s.Reason != "サーバパスワードが違います" {
			t.Errorf("理由が違う: %q", s.Reason)
		}
	})
}

func waitState(t *testing.T, f *fixture, state irc.State) irc.Status {
	t.Helper()
	for {
		if s := wait[irc.Status](t, f); s.State == state {
			return s
		}
	}
}

// T7: 失敗が続くと間をあけ、5 分以上つながった後は最初に戻る。
func TestRetryInterval(t *testing.T) {
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		f.Refuse(func(string) bool { return true })
		f.begin()
		time.Sleep(20 * time.Minute)
		var want []time.Duration
		at := time.Duration(0)
		for _, wait := range []int{0, 15, 30, 60, 120, 300, 300, 300} {
			at += time.Duration(wait) * time.Second
			want = append(want, at)
		}
		if got := f.dialTimes(); !slices.Equal(got, want) {
			t.Errorf("接続を試みた時刻\n got %v\nwant %v", got, want)
		}

		// 短い接続では、間隔は戻らない
		f.Refuse(nil)
		c := f.Accept()
		c.Login("Taro")
		time.Sleep(time.Minute)
		c.Close()
		closed := time.Now()
		c = f.Accept()
		if got := time.Since(closed); got != 5*time.Minute {
			t.Errorf("1 分で切れた後の間隔が %v", got)
		}

		// 5 分以上つながると戻る
		c.Login("Taro")
		time.Sleep(6 * time.Minute)
		c.Close()
		closed = time.Now()
		f.Accept()
		if got := time.Since(closed); got != 15*time.Second {
			t.Errorf("6 分つながった後の間隔が %v", got)
		}
	})
}

// T8: 黙ったままの接続を切る。
func TestSilentServer(t *testing.T) {
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		f.KeepSilent()
		f.begin()
		c := f.Accept()
		c.Login("Taro")
		last := time.Now()
		ping := c.Next()
		if ping.Text != "PING webirc" || ping.At.Sub(last) != 90*time.Second {
			t.Errorf("%v 後に %q", ping.At.Sub(last), ping.Text)
		}
		c.Closed()
		if got := time.Since(last); got != 150*time.Second {
			t.Errorf("%v 後に切断した", got)
		}
		if e := wait[irc.Offline](t, f); e.Reason != "応答がなくなりました" {
			t.Errorf("理由が違う: %q", e.Reason)
		}
	})
	// 返事があれば切らない。サーバからの PING にも答える
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		f.begin()
		c := f.Accept()
		c.Login("Taro")
		c.Quiet(20 * time.Minute)
		c.Send("PING :irc.test")
		c.Expect("PONG irc.test")
	})
}

// T10: nick が使用中なら、別の nick で入る。
func TestNickInUse(t *testing.T) {
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		f.begin()
		c := f.Accept()
		c.Expect("NICK Taro", "USER taro 0 * たろう")
		c.Send(":irc.test 433 * Taro :Nickname already in use")
		c.Expect("NICK Taro_")
		c.Send(":irc.test 433 * Taro_ :Nickname already in use")
		c.Expect("NICK Taro__")
		c.Welcome("Taro__")
		if e := wait[irc.Online](t, f); e.Nick != "Taro__" {
			t.Errorf("nick が %q", e.Nick)
		}
	})
	// 5 文字までのサーバ。長すぎる nick を切り詰める場合と、断る場合がある
	for name, reply := range map[string]string{
		"切り詰める": ":irc.test 433 * Taro_ :Nickname already in use",
		"断る":    ":irc.test 432 * Taro__ :Nickname too long, max. 5 characters",
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
				f.begin()
				c := f.Accept()
				c.Expect("NICK Taro", "USER taro 0 * たろう")
				c.Send(":irc.test 433 * Taro :Nickname already in use")
				c.Expect("NICK Taro_")
				c.Send(":irc.test 433 * Taro_ :Nickname already in use")
				c.Expect("NICK Taro__")
				c.Send(reply)
				c.Expect("NICK Tar__")
			})
		})
	}
}

// T11: 元の nick が空いたら戻す。
func TestRegainNick(t *testing.T) {
	login := func(f *fixture) *irctest.Conn {
		f.begin()
		c := f.Accept()
		c.Expect("NICK Taro", "USER taro 0 * たろう")
		c.Send(":irc.test 433 * Taro :Nickname already in use")
		c.Expect("NICK Taro_")
		c.Welcome("Taro_")
		return c
	}
	t.Run("抜けたのが見えた", func(t *testing.T) {
		bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
			c := login(f)
			time.Sleep(5 * time.Second)
			c.Send(":Taro!x@y QUIT :おやすみ")
			at := time.Now()
			if line := c.Next(); line.Text != "NICK Taro" || line.At != at {
				t.Errorf("%v 後に %q", line.At.Sub(at), line.Text)
			}
			c.Send(":Taro_!~taro@client.test NICK :Taro")
			c.Quiet(5 * time.Minute)
		})
	})
	t.Run("別の nick に変えたのが見えた", func(t *testing.T) {
		bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
			c := login(f)
			c.Send(":Taro!x@y NICK :Jiro")
			c.Expect("NICK Taro")
		})
	})
	t.Run("見えないところで空いた", func(t *testing.T) {
		bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
			c := login(f)
			online := time.Now()
			for i := range 3 {
				line := c.Next()
				if want := time.Duration(i+1) * time.Minute; line.Text != "NICK Taro" || line.At.Sub(online) != want {
					t.Errorf("%v 後に %q, want %v", line.At.Sub(online), line.Text, want)
				}
				c.Send(":irc.test 433 Taro_ Taro :Nickname already in use")
			}
			synctest.Wait()
			for len(f.events) > 0 {
				if r, ok := (<-f.events).(irc.Received); ok && r.Message.Command == "433" {
					t.Error("自動で試した結果が、利用者に見える")
				}
			}
		})
	})
	t.Run("自分で変えたら戻さない", func(t *testing.T) {
		bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
			f.begin()
			c := f.Accept()
			c.Login("Taro")
			wait[irc.Online](t, f)
			f.client.ChangeNick("Taro_away")
			c.Expect("NICK Taro_away")
			c.Send(":Taro!~taro@client.test NICK :Taro_away")
			c.Quiet(10 * time.Minute)
			// つなぎ直しても、変えた nick を使う
			c.Close()
			f.Accept().Expect("NICK Taro_away")
		})
	})
	t.Run("自分で変えようとして失敗", func(t *testing.T) {
		bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
			f.begin()
			c := f.Accept()
			c.Login("Taro")
			wait[irc.Online](t, f)
			f.client.ChangeNick("Jiro")
			c.Expect("NICK Jiro")
			c.Send(":irc.test 433 Taro Jiro :Nickname already in use")
			for wait[irc.Received](t, f).Message.Command != "433" { // 失敗は利用者に知らせる
			}
			c.Quiet(10 * time.Minute)
		})
	})
}

// T12: 続けて 5 件まではすぐ送り、その後は 2 秒に 1 件。
func TestSendInterval(t *testing.T) {
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		f.begin()
		c := f.Accept()
		c.Login("Taro")
		wait[irc.Online](t, f)
		start := time.Now()
		for i := range 20 {
			if !f.client.Send(irc.Line("PRIVMSG", "#a", fmt.Sprint(i)), fmt.Sprint("ref", i)) {
				t.Fatal("送れない")
			}
		}
		for i := range 20 {
			line := c.Next()
			want := time.Duration(max(0, i-4)) * 2 * time.Second
			if line.Text != fmt.Sprint("PRIVMSG #a ", i) || line.At.Sub(start) != want {
				t.Errorf("%d 件目: %v 後に %q, want %v", i, line.At.Sub(start), line.Text, want)
			}
			if e := wait[irc.Sent](t, f); e.Ref != fmt.Sprint("ref", i) {
				t.Errorf("%d 件目の知らせが %q", i, e.Ref)
			}
		}
		// 10 秒休むと、また 5 件続けて送れる
		time.Sleep(10 * time.Second)
		start = time.Now()
		for range 6 {
			f.client.Send("PRIVMSG #a x", "")
		}
		for i := range 6 {
			if got, want := c.Next().At.Sub(start), time.Duration(max(0, i-4))*2*time.Second; got != want {
				t.Errorf("休んだ後の %d 件目が %v 後, want %v", i, got, want)
			}
		}
	})
}

// T13: 間隔を 0 にすると、続けて送る。
func TestNoSendInterval(t *testing.T) {
	cfg := baseConfig()
	cfg.SendInterval = 0
	bubble(t, cfg, func(t *testing.T, f *fixture) {
		f.begin()
		c := f.Accept()
		c.Login("Taro")
		wait[irc.Online](t, f)
		start := time.Now()
		for range 50 {
			f.client.Send("PRIVMSG #a x", "")
		}
		for i := range 50 {
			if got := c.Next().At.Sub(start); got != 0 {
				t.Fatalf("%d 件目が %v 後", i, got)
			}
		}
	})
}

// T13: 参加は 5 チャンネルずつ、1 秒おき。
func TestJoinInterval(t *testing.T) {
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		f.begin()
		c := f.Accept()
		c.Login("Taro")
		wait[irc.Online](t, f)
		start := time.Now()
		var channels []irc.Channel
		for i := range 12 {
			channels = append(channels, irc.Channel{Name: fmt.Sprint("#", i)})
		}
		channels[3].Key = "kagi"
		f.client.Join(channels...)
		for i, want := range []string{"JOIN #3,#0,#1,#2,#4 kagi", "JOIN #5,#6,#7,#8,#9", "JOIN #10,#11"} {
			if line := c.Next(); line.Text != want || line.At.Sub(start) != time.Duration(i)*time.Second {
				t.Errorf("%v 後に %q, want %q", line.At.Sub(start), line.Text, want)
			}
		}
	})
}

// T14: CTCP VERSION に答えるのは 3 秒に 1 回まで。NOTICE には答えない。
func TestVersion(t *testing.T) {
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		f.begin()
		c := f.Accept()
		c.Login("Taro")
		start := time.Now()
		go func() {
			for range 4 {
				c.Send(":hana!h@host PRIVMSG Taro :\x01VERSION\x01")
				time.Sleep(time.Second)
			}
			c.Send(":hana!h@host NOTICE Taro :\x01VERSION something\x01", ":hana!h@host PRIVMSG Taro :VERSION")
		}()
		for _, want := range []time.Duration{0, 3 * time.Second} {
			if line := c.Next(); line.Text != "NOTICE hana :\x01VERSION webirc\x01" && line.Text != "NOTICE hana \x01VERSION webirc\x01" || line.At.Sub(start) != want {
				t.Errorf("%v 後に %q, want %v", line.At.Sub(start), line.Text, want)
			}
		}
		c.Quiet(time.Minute)
	})
}

// T20: 壊れたバイト列や長すぎる行が届いても、接続は続く。
func TestBrokenLines(t *testing.T) {
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		f.begin()
		c := f.Accept()
		c.Login("Taro")
		wait[irc.Online](t, f)
		c.Send(":hana!h@host PRIVMSG #a :前\xff\xfe後", "", ":", ":hana!h@host PRIVMSG #a :"+strings.Repeat("x", 100000), ":hana!h@host PRIVMSG #a :次の発言")
		var got []string
		for len(got) < 3 {
			if m := wait[irc.Received](t, f).Message; m.Command == "PRIVMSG" {
				got = append(got, m.Last())
			}
		}
		if got[0] != "前�後" || len(got[1]) > 20000 || got[2] != "次の発言" {
			t.Errorf("got %q, 長さ %d, %q", got[0], len(got[1]), got[2])
		}
	})
}

// 接続が切れたら、順番待ちだった行は送らず、送ったとも知らせない。つながる前は受け付けない。
func TestUnsentLines(t *testing.T) {
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		if f.client.Send("PRIVMSG #a x", "早すぎる") {
			t.Error("つながる前に受け付けた")
		}
		f.begin()
		c := f.Accept()
		c.Login("Taro")
		wait[irc.Online](t, f)
		for i := range 8 {
			f.client.Send(fmt.Sprint("PRIVMSG #a ", i), fmt.Sprint(i))
		}
		for range 6 {
			c.Next()
		}
		c.Send("ERROR :Closing Link (試験)")
		c.Close()
		var sent []string
		for reason := ""; reason == ""; {
			switch e := (<-f.events).(type) {
			case irc.Sent:
				sent = append(sent, e.Ref)
			case irc.Offline:
				reason = e.Reason
				if reason != "サーバに切断されました: Closing Link (試験)" {
					t.Errorf("理由が違う: %q", reason)
				}
			}
		}
		if !slices.Equal(sent, []string{"0", "1", "2", "3", "4", "5"}) {
			t.Errorf("切れる前に送った行: %q", sent)
		}
		// つなぎ直した後に、前の発言を送らない
		c = f.Accept()
		c.Login("Taro")
		c.Quiet(time.Minute)
	})
}

// 終わるときは QUIT を送る。サーバが切らなくても 3 秒で終わる。
func TestQuit(t *testing.T) {
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		f.begin()
		c := f.Accept()
		c.Login("Taro")
		wait[irc.Online](t, f)
		start := time.Now()
		f.client.Quit("おやすみ\r\nJOIN #x")
		c.Expect("QUIT :おやすみ JOIN #x")
		c.Closed()
		if got := time.Since(start); got != 3*time.Second {
			t.Errorf("%v 後に終わった", got)
		}
	})
	// 再接続を待っている間でも、すぐに終わる
	bubble(t, baseConfig(), func(t *testing.T, f *fixture) {
		f.Refuse(func(string) bool { return true })
		f.begin()
		time.Sleep(time.Second)
		f.client.Quit("")
		time.Sleep(time.Hour)
		if len(f.Dials()) != 1 {
			t.Errorf("終わった後もつないでいる: %v", f.dialTimes())
		}
	})
}
