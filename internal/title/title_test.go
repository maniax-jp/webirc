package title

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
)

type pipes chan net.Conn

func (p pipes) Accept() (net.Conn, error) {
	c, ok := <-p
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}
func (p pipes) Close() error   { close(p); return nil }
func (p pipes) Addr() net.Addr { return &net.TCPAddr{} }

// internet は、どの相手につないでも handler が答える、偽のインターネット。
func internet(t *testing.T, handler http.HandlerFunc) *Fetcher {
	p := make(pipes)
	server := &http.Server{Handler: handler}
	go server.Serve(p)
	t.Cleanup(func() { server.Close() })
	return newFetcher(func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		p <- server
		return client, nil
	})
}

func want(t *testing.T, f *Fetcher, link, want string) {
	t.Helper()
	if got, err := f.Title(t.Context(), link); got != want || err != nil {
		t.Errorf("%s: %q, %v, want %q", link, got, err, want)
	}
}

// T33: どの文字コードのページも、文字化けしない。
func TestCharset(t *testing.T) {
	const title = "天気 — 「漢字」とカタカナ"
	charsets := map[string]encoding.Encoding{
		"UTF-8": encoding.Nop, "EUC-JP": japanese.EUCJP, "Shift_JIS": japanese.ShiftJIS, "ISO-2022-JP": japanese.ISO2022JP,
	}
	pages := map[string]struct{ header, head string }{
		"ヘッダー":       {"text/html; charset=%s", ""},
		"ヘッダー(引用符)":  {`text/html;charset="%s"`, ""},
		"中(古い書き方)":   {"text/html", `<META http-equiv="Content-Type" content="text/html; charset=%s">`},
		"中(新しい書き方)":  {"text/html", `<meta charset="%s">`},
		"示さない":       {"text/html", "<!-- %s -->"},
		"欧文と名乗る":     {"text/html; charset=ISO-8859-1", `<meta charset="%s">`},
		"欧文と名乗るだけ":   {"text/html; charset=ISO-8859-1", "<!-- %s -->"},
		"違う名前を名乗る":   {"text/html; charset=UTF-8", "<!-- %s -->"},
		"知らない名前を名乗る": {"text/html; charset=x-unknown", "<!-- %s -->"},
	}
	for name, page := range pages {
		for charset, e := range charsets {
			t.Run(name+"/"+charset, func(t *testing.T) {
				f := internet(t, func(w http.ResponseWriter, _ *http.Request) {
					header, head := page.header, page.head
					if strings.Contains(header, "%s") {
						header = fmt.Sprintf(header, charset)
					} else {
						head = fmt.Sprintf(head, charset)
					}
					w.Header().Set("Content-Type", header)
					body, err := e.NewEncoder().String("<html><head>" + head + "<title>" + strings.ReplaceAll(title, "—", "―") + "</title></head><body>本文です。</body></html>")
					if err != nil {
						t.Error(err)
					}
					io.WriteString(w, body)
				})
				want(t, f, "http://example.com/", strings.ReplaceAll(title, "—", "―"))
			})
		}
	}
	for name, c := range map[string]struct{ header, head, title, want string }{
		"欧文(ヘッダー)":  {"text/html; charset=ISO-8859-1", "", "Caf\xe9 \x96 cr\xe8me br\xfbl\xe9e", "Café – crème brûlée"},
		"欧文(中)":     {"text/html", `<meta charset="windows-1252">`, "Caf\xe9 \x96 cr\xe8me br\xfbl\xe9e", "Café – crème brûlée"},
		"韓国語(ヘッダー)": {"text/html; charset=euc-kr", "", "\xc7\xd1\xb1\xdb", "한글"},
		"韓国語(中)":    {"text/html", `<meta charset="euc-kr">`, "\xc7\xd1\xb1\xdb", "한글"},
	} {
		t.Run(name, func(t *testing.T) {
			f := internet(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", c.header)
				io.WriteString(w, c.head+"<title>"+c.title+"</title>")
			})
			want(t, f, "http://example.com/", c.want)
		})
	}
	t.Run("UTF-16", func(t *testing.T) {
		f := internet(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte{0xff, 0xfe})
			for _, r := range "<title>天気</title>" {
				w.Write([]byte{byte(r), byte(r >> 8)})
			}
		})
		want(t, f, "http://example.com/", "天気")
	})
}

// わざと作られたページでも、時間がかからない。
func TestHostile(t *testing.T) {
	for _, unit := range []string{"<svg><!---->", "<script </script ", "<style></style", "<!--<svg>", "<title>", "<svg><title></title>"} {
		start := time.Now()
		find(strings.Repeat(unit, sizeLimit/len(unit)))
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%q の繰り返しに %v かかった", unit, d)
		}
	}
}

// T34、T37: タイトルの取り出し方。
func TestPage(t *testing.T) {
	const html = "text/html; charset=utf-8"
	for name, c := range map[string]struct {
		contentType, body, want string
	}{
		"見えない部分がいくつも": {html, "<!-- a --><SVG viewBox='0'><style>x</style><title>図</title></SVG ><script\n>'<title>違う</title>'</script\n>" +
			"<svgs><title>題</title>", "題"},
		"閉じていない部分":   {html, "<!-- <svg> <script> <style> <title>題</title>", "題"},
		"飾りの付いたタグ":   {html, "<TITLE lang='ja'\n data-a='1'>題 &amp; &quot;名&quot; &#x3042;</TITLE >", `題 & "名" あ`},
		"最初のもの":      {html, "<title>一</title><title>二</title>", "一"},
		"図の中":        {html, "<svg><title>図の題</title></svg><title>題</title>", "題"},
		"プログラムの中":    {html, "<script>var a = '<title>違う</title>'</script><!-- <title>違う</title> --><title>題</title>", "題"},
		"改行と制御文字":    {html, "<title>\n  一\r\nQUIT :bye\t\x01\x03&#13;&#10;二&nbsp;&#8203;三　四\n</title>", "一 QUIT :bye 二 三　四"},
		"つないだ絵文字":    {html, "<title>👨\u200d👩\u200d👧</title>", "👨\u200d👩\u200d👧"},
		"XHTML":      {"application/xhtml+xml", "<title>題</title>", "題"},
		"種類を示さない":    {"", "<!DOCTYPE html><html><title>題</title>", "題"},
		"タイトルがない":    {html, "<h1>見出し</h1>", ""},
		"空のタイトル":     {html, "<title> \n</title>", ""},
		"閉じていない":     {html, "<title>題", ""},
		"画像":         {"image/png", "<title>題</title>", ""},
		"PDF":        {"application/pdf", "<title>題</title>", ""},
		"ただの文":       {"text/plain", "<title>題</title>", ""},
		"種類を示さない画像":  {"", "\x89PNG\r\n\x1a\n<title>題</title>", ""},
		"タイトルが遠くにある": {html, strings.Repeat("<meta name='a' content='あ'>\n", 10000) + "<title>題</title>", "題"},
	} {
		t.Run(name, func(t *testing.T) {
			f := internet(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header()["Content-Type"] = nil // 書かなければ、付けずに返す
				if c.contentType != "" {
					w.Header().Set("Content-Type", c.contentType)
				}
				io.WriteString(w, c.body)
			})
			want(t, f, "http://example.com/", c.want)
		})
	}
	for _, status := range []int{204, 403, 404, 500, 503} {
		f := internet(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", html)
			w.WriteHeader(status)
			if status != 204 {
				io.WriteString(w, "<title>誤り</title>")
			}
		})
		if got, err := f.Title(t.Context(), "http://example.com/"); got != "" || err == nil {
			t.Errorf("%d: %q, %v", status, got, err)
		}
	}
}

// T35: 時間、転送の回数、大きさに上限がある。
func TestLimits(t *testing.T) {
	play := func(name string, handler http.HandlerFunc, test func(t *testing.T, f *Fetcher)) {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { test(t, internet(t, handler)) })
		})
	}
	late := func(t *testing.T, f *Fetcher) {
		start := time.Now()
		if got, err := f.Title(t.Context(), "http://example.com/"); got != "" || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%q, %v", got, err)
		}
		if took := time.Since(start); took != 10*time.Second {
			t.Errorf("%v でやめた", took)
		}
	}
	wait := func(r *http.Request, d time.Duration) {
		select {
		case <-time.After(d):
		case <-r.Context().Done():
		}
	}
	play("返事が遅い", func(w http.ResponseWriter, r *http.Request) {
		wait(r, 11*time.Second)
		io.WriteString(w, "<!DOCTYPE html><title>題</title>")
	}, late)
	play("中身が遅い", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "<!DOCTYPE html>")
		w.(http.Flusher).Flush()
		wait(r, 11*time.Second)
		io.WriteString(w, "<title>題</title>")
	}, late)
	play("間に合う", func(w http.ResponseWriter, r *http.Request) {
		wait(r, 9*time.Second)
		io.WriteString(w, "<!DOCTYPE html><title>題</title>")
	}, func(t *testing.T, f *Fetcher) { want(t, f, "http://example.com/", "題") })

	var asked atomic.Int32
	play("転送", func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		var rest int
		fmt.Sscanf(r.URL.Path, "/%d", &rest)
		if rest > 0 {
			http.Redirect(w, r, fmt.Sprintf("http://site%d.example/%d", rest, rest-1), http.StatusFound)
			return
		}
		io.WriteString(w, "<!DOCTYPE html><title>題</title>")
	}, func(t *testing.T, f *Fetcher) {
		want(t, f, "http://example.com/5", "題")
		asked.Store(0)
		if got, err := f.Title(t.Context(), "http://example.com/6"); got != "" || err == nil || asked.Load() != 6 {
			t.Errorf("6 回の転送: %q, %v, %d 回の問い合わせ", got, err, asked.Load())
		}
	})

	var written atomic.Int64
	endless := func(first string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			written.Store(0)
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, first)
			for {
				n, err := w.Write([]byte(strings.Repeat("<p>本文</p>", 100)))
				written.Add(int64(n))
				if err != nil {
					return
				}
			}
		}
	}
	play("終わらないページ", endless(""), func(t *testing.T, f *Fetcher) {
		want(t, f, "http://example.com/", "")
		synctest.Wait()
		if n := written.Load(); n < 1<<20 || n > 1<<20+16<<10 {
			t.Errorf("%d バイト読んだ", n)
		}
	})
	play("始めにタイトルのある、終わらないページ", endless("<title>題</title>"), func(t *testing.T, f *Fetcher) {
		want(t, f, "http://example.com/", "題")
		synctest.Wait()
		if n := written.Load(); n > 32<<10 {
			t.Errorf("%d バイト読んだ", n)
		}
	})

	var now, most atomic.Int32
	play("同時に調べる数", func(w http.ResponseWriter, r *http.Request) {
		most.Store(max(most.Load(), now.Add(1)))
		wait(r, time.Second)
		now.Add(-1)
		io.WriteString(w, "<!DOCTYPE html><title>題</title>")
	}, func(t *testing.T, f *Fetcher) {
		start := time.Now()
		done := make(chan bool)
		for range 5 {
			go func() { want(t, f, "http://example.com/", "題"); done <- true }()
		}
		for range 5 {
			<-done
		}
		if took := time.Since(start); most.Load() != 2 || took != 3*time.Second {
			t.Errorf("同時に %d 件、%v かかった", most.Load(), took)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second/2)
		defer cancel()
		for range 3 {
			go func() { f.Title(ctx, "http://example.com/"); done <- true }()
		}
		for range 3 {
			<-done // 順番を待っている間にも、やめられる
		}
	})
}

// T36: サーバの内部や LAN にはつながない。
func TestGuard(t *testing.T) {
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("つながった: %s", r.URL)
		io.WriteString(w, "<!DOCTYPE html><title>内部</title>")
	}))
	defer inside.Close()
	for _, link := range []string{
		"http://127.0.0.1/", "http://localhost/", "http://0.0.0.0/", "http://[::1]/", "http://[::ffff:127.0.0.1]/", "http://2130706433/",
		"http://10.0.0.1/", "http://172.17.0.1/", "http://192.168.0.1/", "http://100.64.0.1/", "http://[fc00::1]/", "http://[fe80::1]/",
		"http://169.254.169.254/latest/meta-data/", "https://127.0.0.1/", inside.URL,
	} {
		start := time.Now()
		if got, err := New().Title(t.Context(), link); got != "" || err == nil {
			t.Errorf("%s: %q, %v", link, got, err)
		} else if !errors.Is(err, errInside) && link != "http://2130706433/" { // これは、名前として調べる環境もある
			t.Errorf("%s: %v", link, err)
		} else if strings.Contains(err.Error(), link) { // 発言の一部なので、記録に出さない
			t.Errorf("理由に URL が入っている: %v", err)
		} else if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s: つなごうとした(%v)", link, took)
		}
	}

	// 公開サイトから、内部への転送
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inside.URL+"/", http.StatusFound)
	}))
	defer outside.Close()
	guard := guarded(nil, func(to netip.AddrPort) bool { return public(to.Addr()) }) // ポートではなく、アドレスで止まることを確かめる
	f := newFetcher(func(ctx context.Context, network, address string) (net.Conn, error) {
		if address == "public.example:80" {
			return net.Dial("tcp", outside.Listener.Addr().String())
		}
		return guard(ctx, network, address)
	})
	if got, err := f.Title(t.Context(), "http://public.example/"); got != "" || !errors.Is(err, errInside) {
		t.Errorf("内部への転送: %q, %v", got, err)
	}
}

// T36: 調べるたびに違うアドレスを返す名前。確かめたアドレスと、つなぐアドレスは、いつも同じもの。
func TestGuardChangingName(t *testing.T) {
	answers := []string{"8.8.8.8", "127.0.0.1", "10.0.0.1"}
	var asked atomic.Int32
	dns, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer dns.Close()
	go func() {
		q := make([]byte, 512)
		for {
			n, from, err := dns.ReadFrom(q)
			if err != nil {
				return
			}
			a := netip.MustParseAddr(answers[(int(asked.Add(1))-1)%len(answers)]).As4()
			end := 12 // 質問の名前の終わり
			for q[end] != 0 {
				end += int(q[end]) + 1
			}
			reply := append([]byte{q[0], q[1], 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0}, q[12:min(n, end+5)]...)
			reply = append(reply, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4, a[0], a[1], a[2], a[3])
			dns.WriteTo(reply, from)
		}
	}()
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "udp", dns.LocalAddr().String())
	}}
	var tried []string
	dial := guarded(resolver, func(to netip.AddrPort) bool {
		tried = append(tried, fmt.Sprint(to, " ", reachable(to)))
		return false // 本当にはつながない
	})
	for range answers {
		if _, err := dial(t.Context(), "tcp4", "changing.example:80"); !errors.Is(err, errInside) {
			t.Error(err)
		}
	}
	if got, want := fmt.Sprint(tried), "[8.8.8.8:80 true 127.0.0.1:80 false 10.0.0.1:80 false]"; got != want || asked.Load() != 3 {
		t.Errorf("%s(調べた回数 %d), want %s", got, asked.Load(), want)
	}
}

func TestReachable(t *testing.T) {
	for address, want := range map[string]bool{
		"8.8.8.8:80": true, "8.8.8.8:443": true, "8.8.8.8:8080": false, "8.8.8.8:6667": false,
		"172.15.0.1:80": true, "172.16.0.1:80": false, "172.31.255.255:80": false, "172.32.0.1:80": true,
		"100.63.0.1:80": true, "100.127.0.1:80": false, "100.128.0.1:80": true,
		"192.0.2.1:80": false, "198.18.0.1:80": false, "198.51.100.1:80": false, "203.0.113.1:80": false,
		"224.0.0.1:80": false, "240.0.0.1:80": false, "255.255.255.255:80": false,
		"[2606:4700::1111]:443": true, "[2001:4860:4860::8888]:443": true,
		"[2001:db8::1]:80": false, "[2002:7f00:1::]:80": false, "[2001::1]:80": false, "[64:ff9b::7f00:1]:80": false,
		"[ff02::1]:80": false, "[fec0::1]:80": false, "[::]:80": false, "[::ffff:8.8.8.8]:80": true, "[::ffff:10.0.0.1]:80": false,
	} {
		if got := reachable(netip.MustParseAddrPort(address)); got != want {
			t.Errorf("%s: %v", address, got)
		}
	}
}

type roundTrip func(r *http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// T39: X と YouTube は、専用の問い合わせ先で調べる。
func TestSites(t *testing.T) {
	const tweet = `{"url":"https:\/\/x.com\/kuro\/status\/1","author_name":"くろ","html":"\u003Cblockquote class=\"twitter-tweet\"\u003E` +
		`\u003Cp lang=\"ja\" dir=\"ltr\"\u003Eおはよう &amp; おやすみ\u003Cbr\u003E\u003Cbr\u003E新しい記事です \u003Ca href=\"https:\/\/t.co\/abc\"\u003Eexample.com\/2026\/…\u003C\/a\u003E ` +
		`\u003Ca href=\"https:\/\/twitter.com\/hashtag\/%E7%8C%AB?src=hash&amp;ref_src=twsrc%5Etfw\"\u003E#猫\u003C\/a\u003E ` +
		`\u003Ca href=\"https:\/\/t.co\/pic\"\u003Epic.twitter.com\/pic\u003C\/a\u003E\u003C\/p\u003E` +
		`&mdash; くろ (@kuro) \u003Ca href=\"https:\/\/x.com\/kuro\/status\/1?ref_src=twsrc%5Etfw\"\u003EJanuary 1, 2026\u003C\/a\u003E\u003C\/blockquote\u003E\n` +
		`\u003Cscript async src=\"https:\/\/platform.x.com\/widgets.js\" charset=\"utf-8\"\u003E\u003C\/script\u003E\n\n"}`
	const text = "おはよう & おやすみ 新しい記事です https://t.co/abc #猫 https://t.co/pic — くろ (@kuro) January 1, 2026"
	const x, youTube = "https://publish.x.com/oembed", "https://www.youtube.com/oembed"
	for link, want := range map[string]struct{ service, title string }{
		"https://x.com/kuro/status/1":                    {x, text},
		"https://twitter.com/kuro/status/1?s=20":         {x, text},
		"http://www.twitter.com/kuro/status/1":           {x, text},
		"https://mobile.x.com/kuro/status/1":             {x, text},
		"https://X.com/kuro/status/1":                    {x, text},
		"https://www.youtube.com/watch?v=abc&t=10s":      {youTube, "題 & 名 - YouTube"},
		"https://youtube.com/watch?v=abc":                {youTube, "題 & 名 - YouTube"},
		"https://m.youtube.com/watch?v=abc":              {youTube, "題 & 名 - YouTube"},
		"https://music.youtube.com/watch?v=abc":          {youTube, "題 & 名 - YouTube"},
		"https://youtu.be/abc?si=x":                      {youTube, "題 & 名 - YouTube"},
		"https://www.youtube.com/shorts/abc":             {youTube, "題 & 名 - YouTube"},
		"https://www.youtube.com/live/abc":               {youTube, "題 & 名 - YouTube"},
		"https://www.youtube.com/@name":                  {"", "ページ"},
		"https://youtu.be/":                              {"", "ページ"},
		"https://netflix.com/title/1":                    {"", "ページ"},
		"https://x.com.example/kuro/status/1":            {"", "ページ"},
		"https://example.com/?u=https://x.com/kuro":      {"", "ページ"},
		"https://example.com/watch?v=https://youtu.be/a": {"", "ページ"},
	} {
		f := newFetcher(nil)
		f.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			service, query := r.URL.Scheme+"://"+r.URL.Host+r.URL.Path, r.URL.Query()
			body := "<!DOCTYPE html><title>ページ</title>"
			switch service {
			case x:
				body = tweet
			case youTube:
				body = `{"title":"題 & 名","type":"video"}`
			default:
				service, query = "", map[string][]string{"url": {r.URL.String()}}
			}
			if service != want.service || query.Get("url") != link {
				t.Errorf("%s: %s に %s を問い合わせた", link, service, query.Get("url"))
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		if got, err := f.Title(t.Context(), link); got != want.title || err != nil {
			t.Errorf("%s:\n got  %q, %v\n want %q", link, got, err, want.title)
		}
	}
	for _, answer := range []string{"", "{}", "<html>", `{"html":"","title":""}`} {
		f := newFetcher(nil)
		f.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer))}, nil
		})
		for _, link := range []string{"https://x.com/kuro/status/1", "https://youtu.be/abc"} {
			if got, _ := f.Title(t.Context(), link); got != "" {
				t.Errorf("%s の答えが %q: %q", link, answer, got)
			}
		}
	}
}
