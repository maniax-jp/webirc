package web

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"

	"github.com/maniax-jp/webirc/internal/chat"
	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/irctest"
	"github.com/maniax-jp/webirc/internal/password"
	"github.com/maniax-jp/webirc/internal/push"
	"github.com/maniax-jp/webirc/internal/pushtest"
	"github.com/maniax-jp/webirc/internal/store"
)

const testPassword = "正しいパスワード"

var testHash = password.Hash(testPassword)

const (
	proxy = "172.18.0.1:40000" // コンテナから見た nginx
	base  = "/webirc/"
)

// site は、仮想の時計の中で動く webirc。
type site struct {
	t      *testing.T
	store  *store.Store
	hub    *chat.Hub
	server *Server
	irc    *irctest.Server
	push   *pushtest.Service
	conns  chan net.Conn
}

// Accept、Close、Addr は、net.Listener の決まり。
func (s *site) Accept() (net.Conn, error) {
	c, ok := <-s.conns
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}
func (s *site) Close() error   { return nil }
func (s *site) Addr() net.Addr { return &net.TCPAddr{} }

type addressed struct {
	net.Conn
	remote net.Addr
}

func (a addressed) RemoteAddr() net.Addr { return a.remote }

// play は、webirc を動かす。channels があれば、偽の IRC サーバにもつなぐ。
func play(t *testing.T, channels []string, test func(t *testing.T, s *site)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "webirc.db")
	synctest.Test(t, func(t *testing.T) {
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		s := &site{t: t, store: db, irc: irctest.NewServer(t), push: pushtest.NewService(), conns: make(chan net.Conn)}
		sender, err := push.New(db, &http.Client{Transport: s.push}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer sender.Close()
		cfg := &config.Config{
			Web:  config.Web{BasePath: base, AppName: `a<b"c`, PasswordHash: testHash},
			User: config.User{Nick: "Taro", User: "taro", Name: "たろう"},
		}
		if channels != nil {
			cfg.Networks = []*config.Network{{Name: "main", Servers: []string{"one:6667"}, Encoding: "utf-8", Nick: "Taro", Channels: channels}}
		}
		if s.hub, err = chat.New(chat.Options{Config: cfg, Store: db, Version: "test", Dial: s.irc.Dial}); err != nil {
			t.Fatal(err)
		}
		files := fstest.MapFS{
			"index.html":           {Data: []byte(`<meta content="%VERSION%"><title>%APP_NAME%</title>`)},
			"assets/app-1a.js":     {Data: []byte("console.log(1)")},
			"manifest.webmanifest": {Data: []byte(`{"id": "%BASE_PATH%", "name": "%APP_NAME%"}`)},
			"sw.js":                {Data: []byte("const version = '%VERSION%', files = JSON.parse('%FILES%')")},
			".gitkeep":             {},
		}
		if s.server, err = New(Options{Config: cfg.Web, Store: db, Hub: s.hub, Push: sender, Files: files}); err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { s.hub.Run(ctx); close(done) }()
		server := &http.Server{Handler: s.server.Handler()}
		go server.Serve(s)
		defer func() {
			stop()
			<-done
			close(s.conns)
			server.Close()
			synctest.Wait()
		}()
		test(t, s)
	})
}

// connect は、偽の IRC サーバで接続を受け付け、最初のチャンネルに Taro と kuro を入れる。
func (s *site) connect(channel string) *irctest.Conn {
	s.t.Helper()
	c := s.irc.Accept()
	c.Login("Taro")
	c.Next()
	c.Send(":Taro!~taro@client.test JOIN "+channel, ":irc.test 353 Taro = "+channel+" :@Taro kuro", ":irc.test 366 Taro "+channel+" :End")
	synctest.Wait()
	return c
}

// device は、webirc を使う端末。
type device struct {
	*site
	peer   string            // webirc に直接つないでくる相手
	header map[string]string // 要求に付けるヘッダー
	cookie string
}

func (s *site) device(address string) *device {
	return &device{site: s, peer: proxy, header: map[string]string{"X-Forwarded-For": address, "Sec-Fetch-Site": "same-origin"}}
}

// loggedIn は、ログインを済ませた端末を返す。
func (s *site) loggedIn() *device {
	s.t.Helper()
	d := s.device("192.0.2.1")
	if status := d.login(testPassword); status != 200 {
		s.t.Fatalf("ログインできない: %d", status)
	}
	return d
}

func (d *device) login(password string) int {
	d.t.Helper()
	return d.call("POST", "api/login", map[string]string{"password": password}, nil)
}

func (d *device) request(ctx context.Context, method, path string, body any) *http.Response {
	d.t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			d.t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	r, err := http.NewRequestWithContext(ctx, method, "http://webirc.test"+base+path, reader)
	if err != nil {
		d.t.Fatal(err)
	}
	for name, value := range d.header {
		r.Header.Set(name, value)
	}
	if d.cookie != "" {
		r.Header.Set("Cookie", d.cookie)
	}
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(context.Context, string, string) (net.Conn, error) {
		remote, err := net.ResolveTCPAddr("tcp", d.peer)
		if err != nil {
			return nil, err
		}
		client, server := net.Pipe()
		d.conns <- addressed{server, remote}
		return client, nil
	}}
	response, err := transport.RoundTrip(r)
	if err != nil {
		d.t.Fatal(err)
	}
	for _, c := range response.Cookies() {
		d.cookie = c.Name + "=" + c.Value
	}
	return response
}

// call は、API を呼び、応答を out に読み込む。
func (d *device) call(method, path string, body, out any) int {
	d.t.Helper()
	response := d.request(context.Background(), method, path, body)
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		d.t.Fatal(err)
	}
	if out != nil {
		if response.StatusCode != 200 {
			d.t.Fatalf("%s %s: %d %s", method, path, response.StatusCode, data)
		}
		if err := json.Unmarshal(data, out); err != nil {
			d.t.Fatalf("%s %s: %v: %s", method, path, err, data)
		}
	}
	return response.StatusCode
}

// problem は、失敗するはずの API を呼び、画面に見せる理由を返す。
func (d *device) problem(method, path string, body any) string {
	d.t.Helper()
	response := d.request(context.Background(), method, path, body)
	defer response.Body.Close()
	var out struct{ Error string }
	json.NewDecoder(response.Body).Decode(&out)
	return fmt.Sprintf("%d %s", response.StatusCode, out.Error)
}

type event struct {
	name string
	data string
	at   time.Time
}

func (e event) read(t *testing.T, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(e.data), out); err != nil {
		t.Fatalf("%s: %v", e.data, err)
	}
}

// feed は、更新の配信を受け取っている画面。
type feed struct {
	t      *testing.T
	events chan event
	close  context.CancelFunc
}

func (d *device) feed(after int64) *feed {
	d.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	response := d.request(ctx, "GET", fmt.Sprintf("api/events?after=%d", after), nil)
	if response.StatusCode != 200 {
		cancel()
		d.t.Fatalf("配信を受けられない: %d", response.StatusCode)
	}
	f := &feed{t: d.t, events: make(chan event, 10000), close: cancel}
	go func() {
		defer close(f.events)
		defer response.Body.Close()
		var e event
		lines := bufio.NewScanner(response.Body)
		lines.Buffer(nil, 10<<20)
		for lines.Scan() {
			name, value, _ := strings.Cut(lines.Text(), ": ")
			switch name {
			case "event":
				e.name = value
			case "data":
				e.data = value
			case "":
				if value == "" && e.name == "" {
					if lines.Text() == ": " {
						f.events <- event{name: "合図", at: time.Now()}
					}
					continue
				}
				e.at = time.Now()
				f.events <- e
				e = event{}
			}
		}
	}()
	return f
}

// next は、次の出来事が name であることを確かめる。
func (f *feed) next(name string) event {
	f.t.Helper()
	select {
	case e, ok := <-f.events:
		if !ok {
			f.t.Fatalf("%s を待っている間に配信が終わった", name)
		}
		if e.name != name {
			f.t.Fatalf("届いた出来事が %s(%s), want %s", e.name, e.data, name)
		}
		return e
	case <-time.After(time.Hour):
		f.t.Fatalf("%s が届かない", name)
		return event{}
	}
}

// find は、name の出来事が届くまで、ほかのものを読み飛ばす。
func (f *feed) find(name string) event {
	f.t.Helper()
	for {
		select {
		case e, ok := <-f.events:
			if !ok {
				f.t.Fatalf("%s を待っている間に配信が終わった", name)
			}
			if e.name == name {
				return e
			}
		case <-time.After(time.Hour):
			f.t.Fatalf("%s が届かない", name)
		}
	}
}

// ended は、配信が終わるのを待つ。
func (f *feed) ended() {
	f.t.Helper()
	for {
		select {
		case _, ok := <-f.events:
			if !ok {
				return
			}
		case <-time.After(time.Minute):
			f.t.Fatal("配信が終わらない")
		}
	}
}

// T92: 正しいパスワードのときだけ入れる。
func TestLogin(t *testing.T) {
	play(t, nil, func(t *testing.T, s *site) {
		d := s.device("192.0.2.1")
		for _, wrong := range []string{"", "違う", testPassword + " "} {
			if status := d.login(wrong); status != 401 || d.cookie != "" {
				t.Errorf("%q: %d, %q", wrong, status, d.cookie)
			}
		}
		d.header["User-Agent"] = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148"
		response := d.request(context.Background(), "POST", "api/login", map[string]string{"password": testPassword})
		response.Body.Close()
		got := response.Header.Get("Set-Cookie")
		_, attributes, _ := strings.Cut(got, "; ")
		if response.StatusCode != 200 || attributes != "Path=/webirc/; Max-Age=31536000; HttpOnly; Secure; SameSite=Lax" {
			t.Errorf("ログインの応答: %d %s", response.StatusCode, got)
		}
		if len(d.cookie) < len("webirc=")+26 {
			t.Errorf("鍵が短い: %s", d.cookie)
		}
		var list struct {
			Sessions []store.Session
			Current  int64
		}
		d.call("GET", "api/sessions", nil, &list)
		if len(list.Sessions) != 1 || list.Sessions[0].ID != list.Current || list.Sessions[0].Device != "iPhone" {
			t.Errorf("端末の一覧: %+v", list)
		}
		if status := d.call("POST", "api/login", "文字列", nil); status != 400 {
			t.Errorf("形の違う要求: %d", status)
		}
	})
}

// T93: ログインは、最後に使ってから 1 年続く。
func TestSessionLife(t *testing.T) {
	const day = 24 * time.Hour
	play(t, nil, func(t *testing.T, s *site) {
		d := s.loggedIn()
		for range 3 {
			time.Sleep(364 * day)
			if status := d.call("GET", "api/settings", nil, nil); status != 200 {
				t.Fatalf("364 日後: %d", status)
			}
		}
		time.Sleep(366 * day)
		if status := d.call("GET", "api/settings", nil, nil); status != 401 {
			t.Errorf("366 日後: %d", status)
		}
		other := s.loggedIn() // 次のログインのときに、古いものを消す
		if list, err := s.store.Sessions(context.Background()); err != nil || len(list) != 1 {
			t.Errorf("古いログインが残っている: %+v, %v", list, err)
		}
		other.cookie = "webirc=でたらめ"
		if status := other.call("GET", "api/settings", nil, nil); status != 401 {
			t.Errorf("でたらめな鍵: %d", status)
		}
	})
}

// T94: 失敗が続くと、その接続元だけ、しばらく受け付けない。
func TestLoginGuard(t *testing.T) {
	play(t, nil, func(t *testing.T, s *site) {
		inside := s.loggedIn()
		d := s.device("198.51.100.7")
		for i := range 5 {
			// 接続元を偽るヘッダーを付けても、nginx が後ろに足した本当の接続元で数える
			d.header["X-Forwarded-For"] = fmt.Sprintf("203.0.113.%d, 198.51.100.7", i)
			if status := d.login("違う"); status != 401 {
				t.Fatalf("%d 回目: %d", i+1, status)
			}
		}
		if got := d.problem("POST", "api/login", map[string]string{"password": testPassword}); got != "429 失敗が続いたため、ログインを止めています。10 分後にやり直してください" {
			t.Errorf("6 回目: %s", got)
		}
		if status := inside.call("GET", "api/settings", nil, nil); status != 200 {
			t.Errorf("ログイン済みの端末: %d", status)
		}
		if status := s.device("198.51.100.8").login(testPassword); status != 200 {
			t.Errorf("ほかの接続元: %d", status)
		}
		time.Sleep(10*time.Minute - time.Second)
		if status := d.login(testPassword); status != 429 {
			t.Errorf("10 分たつ前: %d", status)
		}
		time.Sleep(time.Second)
		if status := d.login(testPassword); status != 200 {
			t.Errorf("10 分後: %d", status)
		}

		// 途中で成功すれば、数え直す
		for range 3 {
			for range 4 {
				d.login("違う")
			}
			if status := d.login(testPassword); status != 200 {
				t.Errorf("4 回失敗した後: %d", status)
			}
		}

		// nginx が接続元を伝えてこないと、偽の接続元が毎回違って見える。それでも、いつかは止める
		blocked := 0
		for i := range 40 {
			if s.device(fmt.Sprintf("203.0.113.%d", i)).login("違う") == 429 {
				blocked++
			}
		}
		if blocked == 0 {
			t.Error("接続元を変えながらの総当たりを止めない")
		}
	})
}

// 失敗を数える単位。
func TestSources(t *testing.T) {
	for _, c := range []struct{ peer, forwarded, source string }{
		{proxy, "198.51.100.7", "198.51.100.7"},
		{proxy, "偽物, 203.0.113.1, 198.51.100.7", "198.51.100.7"},
		{proxy, "", "172.18.0.1"},
		{proxy, "壊れた値", "172.18.0.1"},
		{"203.0.113.9:5000", "198.51.100.7", "203.0.113.9"}, // 直接つないできた相手の言うことは信用しない
		{"[::1]:5000", "2001:db8:1:2:3:4:5:6", "2001:db8:1:2::/64"},
		{"127.0.0.1:5000", "::ffff:198.51.100.7", "198.51.100.7"},
	} {
		r := &http.Request{RemoteAddr: c.peer, Header: http.Header{}}
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if source, _ := sources(r); source != c.source {
			t.Errorf("%s(%s): got %s, want %s", c.peer, c.forwarded, source, c.source)
		}
	}
}

// T96: ログインしていなければ、ログインと動作確認のほかは、すべて拒む。
func TestLoginRequired(t *testing.T) {
	play(t, nil, func(t *testing.T, s *site) {
		d := s.device("192.0.2.1")
		var open []string
		for _, r := range s.server.routes() {
			method, path, _ := strings.Cut(r.pattern, " ")
			if r.public {
				open = append(open, r.pattern)
				continue
			}
			if got := d.problem(method, strings.ReplaceAll(path, "{id}", "1"), map[string]string{}); got != "401 ログインしてください" {
				t.Errorf("%s: %s", r.pattern, got)
			}
		}
		if !slices.Equal(open, []string{"GET healthz", "POST api/login"}) {
			t.Errorf("ログインなしで使えるもの: %q", open)
		}
	})
}

// T97: 別のサイトから送られた操作を拒む。
func TestCrossSite(t *testing.T) {
	play(t, nil, func(t *testing.T, s *site) {
		d := s.loggedIn()
		for name, header := range map[string]map[string]string{
			"別のサイト":        {"Sec-Fetch-Site": "cross-site"},
			"同じドメインの別のホスト": {"Sec-Fetch-Site": "same-site"},
			"古いブラウザ":       {"Origin": "https://evil.example"},
		} {
			d.header = header
			for _, r := range s.server.routes() {
				method, path, _ := strings.Cut(r.pattern, " ")
				if method == "GET" {
					continue
				}
				if status := d.call(method, strings.ReplaceAll(path, "{id}", "1"), map[string]string{}, nil); status != 403 {
					t.Errorf("%s、%s: %d", name, r.pattern, status)
				}
			}
		}
	})
}

// 画面の部品と、安全のための指定。
func TestFiles(t *testing.T) {
	play(t, nil, func(t *testing.T, s *site) {
		d := s.device("192.0.2.1")
		get := func(path string) (*http.Response, string) {
			r := d.request(context.Background(), "GET", path, nil)
			defer r.Body.Close()
			data, _ := io.ReadAll(r.Body)
			return r, string(data)
		}
		r, body := get("")
		version := s.server.files.version
		if body != `<meta content="`+version+`"><title>a&lt;b&#34;c</title>` || r.Header.Get("Cache-Control") != "no-cache" || r.Header.Get("Content-Type") != "text/html; charset=utf-8" {
			t.Errorf("index.html: %q %v", body, r.Header)
		}
		for name, want := range map[string]string{"Content-Security-Policy": "default-src 'none'", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer"} {
			if !strings.HasPrefix(r.Header.Get(name), want) {
				t.Errorf("%s: %q", name, r.Header.Get(name))
			}
		}
		if r, body := get("assets/app-1a.js"); body != "console.log(1)" || !strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
			t.Errorf("部品: %q %v", body, r.Header)
		}
		d.header["If-None-Match"] = r.Header.Get("ETag")
		if r, _ := get(""); r.StatusCode != 304 {
			t.Errorf("変わっていないとき: %d", r.StatusCode)
		}
		// T104: アプリの定義と、端末に置く部品の一覧
		delete(d.header, "If-None-Match")
		var manifest struct{ ID, Name string }
		r, body = get("manifest.webmanifest")
		if err := json.Unmarshal([]byte(body), &manifest); err != nil || manifest.ID != base || manifest.Name != `a<b"c` {
			t.Errorf("アプリの定義: %q, %v", body, err)
		}
		if got := r.Header.Get("Content-Type"); got != "application/manifest+json" {
			t.Errorf("アプリの定義の種類: %s", got)
		}
		want := "const version = '" + version + `', files = JSON.parse('["assets/app-1a.js","./","manifest.webmanifest"]')`
		if _, body := get("sw.js"); body != want {
			t.Errorf("Service Worker: %s, want %s", body, want)
		}
		renamed, err := loadFiles(fstest.MapFS{"index.html": {}}, config.Web{BasePath: base, AppName: "a"})
		if err != nil {
			t.Fatal(err)
		}
		if other, _ := loadFiles(fstest.MapFS{"index.html": {}}, config.Web{BasePath: base, AppName: "b"}); other.version == renamed.version {
			t.Error("名前を変えても、版が変わらない")
		}

		for _, path := range []string{"none", ".gitkeep", "assets/", "api/none"} {
			if r, _ := get(path); r.StatusCode != 404 {
				t.Errorf("%s: %d", path, r.StatusCode)
			}
		}
		if status := d.call("GET", "healthz", nil, nil); status != 200 {
			t.Errorf("動作確認: %d", status)
		}
		s.store.Close()
		if status := d.call("GET", "healthz", nil, nil); status != 503 {
			t.Errorf("データベースに書けないときの動作確認: %d", status)
		}
	})
}

// T40、T77: 発言を送ると、開いているすべての画面に届く。同じ識別子で送り直しても、1 回しか送らない。
func TestSendAndReceive(t *testing.T) {
	play(t, []string{"#a"}, func(t *testing.T, s *site) {
		c := s.connect("#a")
		one, two := s.loggedIn(), s.loggedIn()
		var state State
		first := one.feed(0)
		defer first.close()
		first.next("state").read(t, &state)
		first.next("gap")
		id := state.Conversations[0].ID
		if state.Stream == "" || state.Version == "" || state.Release != "test" || state.Networks[0].State != "connected" || state.Conversations[0].Members != 2 {
			t.Errorf("最初の状態: %+v", state)
		}
		second := two.feed(0)
		defer second.close()
		second.next("state")
		second.next("gap")

		path := fmt.Sprintf("api/conversations/%d/", id)
		body := map[string]string{"text": "こんにちは", "clientId": "x1"}
		var result chat.SendResult
		one.call("POST", path+"send", body, &result)
		c.Expect("PRIVMSG #a こんにちは")
		for _, f := range []*feed{first, second} {
			var m struct {
				Message  struct{ Body string }
				ClientID string
			}
			f.next("message").read(t, &m)
			if m.Message.Body != "こんにちは" || m.ClientID != "x1" {
				t.Errorf("届いた発言: %+v", m)
			}
			f.next("read")
		}
		if one.call("POST", path+"send", body, &result); !result.Done {
			t.Errorf("送り直しの返事: %+v", result)
		}
		c.Quiet(10 * time.Second)

		c.Send(":kuro!~k@h PRIVMSG #a :やあ")
		first.next("message")
		var page Page
		one.call("GET", path+"messages", nil, &page)
		if n := len(page.Messages); n != 3 || page.Older || page.Messages[n-1].Body != "やあ" {
			t.Errorf("発言の一覧: %+v", page)
		}
		one.call("POST", path+"read", map[string]int64{"id": page.Messages[2].ID}, nil)
		var read chat.ReadEvent
		second.next("message")
		second.next("read").read(t, &read)
		if read.ID != id || read.Unread != 0 || read.ReadID != page.Messages[2].ID {
			t.Errorf("ほかの端末への既読の知らせ: %+v", read)
		}

		for want, r := range map[string]struct {
			path string
			body any
		}{
			"400 発言が空です":        {path + "send", map[string]string{"text": " ", "clientId": "x2"}},
			"400 会話が見つかりません":    {"api/conversations/999/send", body},
			"400 番号が正しくありません":   {"api/conversations/a/send", body},
			"413 長すぎます":         {path + "send", map[string]string{"text": strings.Repeat("あ", 30000), "clientId": "x3"}},
			"400 要求の形が正しくありません": {path + "send", []int{1}},
		} {
			if got := one.problem("POST", r.path, r.body); got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		}
	})
}

// 切れていた間の発言を、つなぎ直したときに補う。
func TestResume(t *testing.T) {
	play(t, []string{"#a"}, func(t *testing.T, s *site) {
		c := s.connect("#a")
		d := s.loggedIn()
		say := func(from, to int) {
			for i := from; i <= to; i++ {
				c.Send(fmt.Sprintf(":kuro!~k@h PRIVMSG #a :%d", i))
			}
			synctest.Wait()
		}
		say(1, 5) // 1 番は参加の記録なので、発言 n の番号は n+1
		f := d.feed(3)
		f.next("state")
		var missed struct{ Messages []struct{ Body string } }
		f.next("missed").read(t, &missed)
		if len(missed.Messages) != 3 || missed.Messages[0].Body != "3" || missed.Messages[2].Body != "5" {
			t.Errorf("抜けていた分: %+v", missed)
		}
		say(6, 6)
		f.next("message")
		start := time.Now() // 何も起きなければ、20 秒ごとに合図が届く
		for i := range 5 {
			if e := f.next("合図"); e.at.Sub(start) > time.Duration(i+1)*20*time.Second {
				t.Errorf("%d 回目の合図が %v 後", i+1, e.at.Sub(start))
			}
		}
		f.close()

		say(7, 1006)
		f = d.feed(7) // ちょうど 1,000 件
		f.next("state")
		f.next("missed").read(t, &missed)
		if len(missed.Messages) != 1000 {
			t.Errorf("抜けていた分が %d 件", len(missed.Messages))
		}
		f.close()
		for _, after := range []int64{6, 99999} { // 1,001 件と、データベースより先の番号
			f = d.feed(after)
			f.next("state")
			f.next("gap")
			f.close()
		}
	})
}

// T95: 別の端末からログアウトさせると、すぐに使えなくなる。
func TestRemoteLogout(t *testing.T) {
	play(t, []string{"#a"}, func(t *testing.T, s *site) {
		c := s.connect("#a")
		pc, phone := s.loggedIn(), s.loggedIn()
		mine, lost := pc.feed(0), phone.feed(0)
		defer mine.close()
		var state struct{ Device int64 }
		lost.next("state").read(t, &state)
		if status := pc.call("DELETE", fmt.Sprintf("api/sessions/%d", state.Device), nil, nil); status != 200 {
			t.Fatal(status)
		}
		lost.ended()
		if status := phone.call("GET", "api/settings", nil, nil); status != 401 {
			t.Errorf("ログアウトさせた端末: %d", status)
		}
		c.Send(":kuro!~k@h PRIVMSG #a :やあ")
		mine.find("message")

		if status := pc.call("POST", "api/logout", nil, nil); status != 200 || pc.cookie != "webirc=" {
			t.Errorf("ログアウト: %d, %q", status, pc.cookie)
		}
		mine.ended()
	})
}

// T84 の土台: 「見ている」の報告。
func TestWatching(t *testing.T) {
	play(t, []string{"#a"}, func(t *testing.T, s *site) {
		s.connect("#a")
		d, other := s.loggedIn(), s.loggedIn()
		f := d.feed(0)
		var state struct{ Stream string }
		f.next("state").read(t, &state)
		report := func(by *device, conv int64) {
			by.call("POST", "api/presence", map[string]any{"stream": state.Stream, "conv": conv}, nil)
		}
		check := func(when string, want bool) {
			t.Helper()
			if got := s.server.watching(7); got != want {
				t.Errorf("%s: %v", when, got)
			}
		}
		check("報告の前", false)
		report(other, 7)
		check("ほかの端末のふりをした報告の後", false)
		report(d, 7)
		check("報告の後", true)
		if s.server.watching(8) {
			t.Error("見ていない会話を「見ている」とした")
		}
		time.Sleep(89 * time.Second)
		check("89 秒後", true)
		time.Sleep(time.Second)
		check("90 秒後", false)
		report(d, 7)
		report(d, 0)
		check("見るのをやめた後", false)
		report(d, 7)
		f.close()
		synctest.Wait()
		check("画面を閉じた後", false)
	})
}

// 発言をさかのぼる、途中から読む、横断して集める、探す。
func TestReading(t *testing.T) {
	play(t, []string{"#a", "#b"}, func(t *testing.T, s *site) {
		c := s.connect("#a")
		c.Send(":Taro!~taro@client.test JOIN #b")
		d := s.loggedIn()
		d.call("PATCH", "api/settings", chat.Settings{Keywords: []string{"たろう"}, Order: "recent"}, nil)
		d.call("PATCH", "api/settings", map[string]string{"order": "fixed"}, nil) // 書かなかった項目は、そのまま残る
		for i := range 20 {
			c.Send(fmt.Sprintf(":kuro!~k@h PRIVMSG #a :%d 番", i))
		}
		c.Send(":kuro!~k@h PRIVMSG #b :たろう、いる?", ":kuro!~k@h PRIVMSG #b :たろう?")
		synctest.Wait()
		var state State
		f := d.feed(0)
		f.next("state").read(t, &state)
		f.close()
		a, b := state.Conversations[0].ID, state.Conversations[1].ID
		if a > b {
			a, b = b, a
		}
		if state.Settings.Order != "fixed" || !slices.Equal(state.Settings.Keywords, []string{"たろう"}) {
			t.Errorf("設定: %+v", state.Settings)
		}
		// #a の番号は、1 が参加、3〜22 が発言
		for _, c := range []struct {
			query        string
			first, last  int64
			count        int
			older, newer bool
		}{
			{"", 1, 22, 21, false, false},
			{"?limit=5", 18, 22, 5, true, false},
			{"?limit=21", 1, 22, 21, false, false}, // ちょうど全部
			{"?before=18&limit=5", 13, 17, 5, true, false},
			{"?before=5&limit=5", 1, 4, 3, false, false},
			{"?after=17&limit=3", 18, 20, 3, false, true},
			{"?after=17&limit=5", 18, 22, 5, false, false},
			{"?around=10&limit=4", 8, 12, 5, true, true},
			{"?around=22&limit=4", 20, 22, 3, true, false},
		} {
			var page Page
			d.call("GET", fmt.Sprintf("api/conversations/%d/messages%s", a, c.query), nil, &page)
			if n := len(page.Messages); n != c.count || page.Messages[0].ID != c.first || page.Messages[n-1].ID != c.last || page.Older != c.older || page.Newer != c.newer {
				t.Errorf("%q: %d 件、%d〜%d, %v, %v", c.query, n, page.Messages[0].ID, page.Messages[n-1].ID, page.Older, page.Newer)
			}
		}
		for path, want := range map[string]struct {
			ids  []int64
			more bool
		}{
			"api/keywords":           {[]int64{24, 23}, false},
			"api/keywords?limit=1":   {[]int64{24}, true},
			"api/keywords?before=24": {[]int64{23}, false},
			"api/search?q=" + "1&limit=3" + fmt.Sprintf("&conv=%d,%d", a, b):            {[]int64{22, 21, 20}, true},
			"api/search?q=0&nick=KURO":                                                  {[]int64{13, 3}, false},
			"api/search?q=0&before=13":                                                  {[]int64{3}, false},
			fmt.Sprintf("api/search?q=0&to=%d", time.Now().Add(-time.Hour).UnixMilli()): {nil, false},
		} {
			var found Found
			d.call("GET", path, nil, &found)
			var ids []int64
			for _, m := range found.Messages {
				ids = append(ids, m.ID)
				if source := found.Convs[m.Conv]; source.Network != "main" || source.Kind != "channel" {
					t.Errorf("%s: 会話の情報がない: %+v", path, found.Convs)
				}
			}
			if !slices.Equal(ids, want.ids) || found.More != want.more {
				t.Errorf("%s: got %v, %v", path, ids, found.More)
			}
		}
		// 未読のまとめには、人の発言だけを、会話ごとに古い順で入れる
		unread := func() string {
			t.Helper()
			var got struct{ Unread []Unread }
			d.call("GET", "api/unread", nil, &got)
			var list []string
			for _, u := range got.Unread {
				n := len(u.Messages)
				list = append(list, fmt.Sprintf("%d: %d〜%d(%d 件)%v", u.Conv, u.Messages[0].ID, u.Messages[n-1].ID, n, u.Older))
			}
			return strings.Join(list, " / ")
		}
		if got, want := unread(), fmt.Sprintf("%d: 3〜22(20 件)false / %d: 23〜24(2 件)false", a, b); got != want {
			t.Errorf("未読のまとめ: %s", got)
		}
		d.call("POST", "api/read-all", map[string]int64{"id": 23}, nil)
		if got, want := unread(), fmt.Sprintf("%d: 24〜24(1 件)false", b); got != want {
			t.Errorf("途中まで既読にした後: %s", got)
		}
		for range 101 {
			c.Send(":kuro!~k@h PRIVMSG #a :たくさん", ":rin!~r@h JOIN #a", ":rin!~r@h PART #a")
		}
		synctest.Wait()
		if got, want := unread(), fmt.Sprintf("%d: 28〜325(100 件)true / %d: 24〜24(1 件)false", a, b); got != want {
			t.Errorf("多すぎる未読: %s", got)
		}
		d.call("POST", "api/read-all", map[string]int64{"id": 1000}, nil)
		if got := unread(); got != "" {
			t.Errorf("すべて既読にした後: %s", got)
		}
		for _, path := range []string{"api/search?conv=x", "api/search?from=x", "api/keywords?limit=x", fmt.Sprintf("api/conversations/%d/messages?around=x", a)} {
			if status := d.call("GET", path, nil, nil); status != 400 {
				t.Errorf("%s: %d", path, status)
			}
		}
	})
}

// 会話の操作。
func TestConversationAPI(t *testing.T) {
	play(t, []string{"#a"}, func(t *testing.T, s *site) {
		c := s.connect("#a")
		d := s.loggedIn()
		// 返事が要る操作は、偽のサーバに答えさせながら呼ぶ
		answered := func(line string, replies []string, call func()) {
			t.Helper()
			done := make(chan struct{})
			go func() { call(); close(done) }()
			c.Expect(line)
			c.Send(replies...)
			<-done
		}
		var joined struct{ ID int64 }
		answered("JOIN #b kagi", []string{":Taro!~taro@client.test JOIN #b"}, func() {
			d.call("POST", "api/join", map[string]string{"network": "main", "name": "#b", "key": "kagi"}, &joined)
		})
		path := fmt.Sprintf("api/conversations/%d", joined.ID)
		var list struct{ Members []chat.Member }
		if d.call("GET", path+"/members", nil, &list); len(list.Members) != 1 || list.Members[0].Nick != "Taro" {
			t.Errorf("参加者: %+v", list)
		}
		answered("TOPIC #b :新しい 話題", []string{":irc.test 482 Taro #b :You're not channel operator"}, func() {
			if got := d.problem("PATCH", path, map[string]string{"topic": "新しい 話題"}); got != "400 トピックを変えられません: オペ権限がありません" {
				t.Errorf("トピックの失敗: %s", got)
			}
		})
		if status := d.call("PATCH", path, map[string]string{"notify": "all"}, nil); status != 200 {
			t.Errorf("通知の範囲: %d", status)
		}
		if status := d.call("PATCH", path, map[string]string{"notify": "たまに"}, nil); status != 400 {
			t.Errorf("正しくない通知の範囲: %d", status)
		}
		var query struct{ ID int64 }
		d.call("POST", "api/join", map[string]string{"network": "main", "nick": "kuro"}, &query)
		snapshot, _ := s.hub.Snapshot()
		if len(snapshot.Conversations) != 3 || snapshot.Conversations[1].Notify != "all" || snapshot.Conversations[2].Kind != "query" {
			t.Errorf("会話: %+v", snapshot.Conversations)
		}
		d.call("DELETE", path, nil, nil)
		c.Expect("PART #b")
		// 一覧から消した会話も、番号がわかれば状態を読める
		var hidden chat.Conversation
		if status := d.call("GET", path, nil, &hidden); status != 200 || hidden.Name != "#b" || hidden.Kind != "channel" || hidden.Network != "main" {
			t.Errorf("一覧にない会話: %d %+v", status, hidden)
		}
		var all struct{ Conversations []chat.Source }
		d.call("GET", "api/conversations", nil, &all)
		if names := fmt.Sprint(all.Conversations); names != fmt.Sprintf("[{1 main #a channel} {%d main #b channel} {%d main kuro query}]", joined.ID, query.ID) {
			t.Errorf("すべての会話: %s", names)
		}
		if got := d.problem("GET", "api/conversations/999", nil); got != "400 会話が見つかりません" {
			t.Errorf("ない会話: %s", got)
		}
		if got := d.problem("POST", "api/join", map[string]string{"network": "none", "name": "#b"}); got != "400 ネットワークが見つかりません: none" {
			t.Errorf("ないネットワーク: %s", got)
		}
	})
}

func TestDeviceName(t *testing.T) {
	for agent, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1": "iPhone の Safari",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148":                           "iPhone",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36":                   "Mac の Chrome",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0":           "Windows の Edge",
		"curl/8.5.0": "不明な端末",
	} {
		if got := deviceName(agent); got != want {
			t.Errorf("%s: got %s", agent, got)
		}
	}
}
