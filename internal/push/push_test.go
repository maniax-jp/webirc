package push

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/maniax-jp/webirc/internal/chat"
	"github.com/maniax-jp/webirc/internal/pushtest"
	"github.com/maniax-jp/webirc/internal/store"
)

func decode(t *testing.T, text string) []byte {
	t.Helper()
	data, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// T87: 規格(RFC 8291 の付録 A)に載っている例と、同じ結果になる。
func TestEncryptExample(t *testing.T) {
	own, err := ecdh.P256().NewPrivateKey(decode(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt([]byte("When I grow up, I want to be a watermelon"),
		decode(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		decode(t, "BTBZMqHH6r4Tts7J_aSIgg"), own, decode(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	const want = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_" +
		"yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if encode(got) != want {
		t.Errorf("got  %s\nwant %s", encode(got), want)
	}
}

const app = "https://irc.example.com/webirc/"

// world は、仮想の時計の中で動く Sender と、偽の送り先。
type world struct {
	*Sender
	t       *testing.T
	service *pushtest.Service
	session int64
}

func play(t *testing.T, test func(t *testing.T, w *world)) {
	path := filepath.Join(t.TempDir(), "webirc.db")
	synctest.Test(t, func(t *testing.T) {
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		w := &world{t: t, service: pushtest.NewService()}
		if w.Sender, err = New(db, &http.Client{Transport: w.service}, nil); err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		test(t, w)
	})
}

// phone は、通知を登録した端末を加える。
func (w *world) phone(endpoint string) *pushtest.Phone {
	w.t.Helper()
	session, err := w.store.AddSession([]byte(endpoint), "iPhone", time.Now())
	if err != nil {
		w.t.Fatal(err)
	}
	w.session = session.ID
	p := pushtest.NewPhone(endpoint)
	if err := w.store.SavePush(store.PushSubscription{Session: session.ID, Endpoint: endpoint, Key: p.Key(), Auth: p.Auth, AppURL: app}); err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *world) registered() int {
	w.t.Helper()
	list, err := w.store.PushSubscriptions()
	if err != nil {
		w.t.Fatal(err)
	}
	return len(list)
}

// T88: 届いた通知の内容と、送り主の署名。
func TestNotify(t *testing.T) {
	play(t, func(t *testing.T, w *world) {
		apple, google := w.phone("https://web.push.apple.com/Qabc"), w.phone("https://fcm.googleapis.com/fcm/send/x:y")
		n := chat.Notification{Conv: 12, Message: 345, Title: "#雑談", Body: `kuro: "たろう" <いる?>`, Badge: 3}
		w.Notify(n)
		tokens := map[string]string{}
		for range 2 {
			r := <-w.service.Requests
			phone := apple
			if r.URL.Host != "web.push.apple.com" {
				phone = google
			}
			p := phone.Open(t, r.Body)
			const target = app + "#/c/12/345"
			if p.WebPush != 8030 || p.Mutable || p.Notification.Title != n.Title || p.Notification.Body != n.Body || p.Notification.Navigate != target {
				t.Errorf("内容: %+v", p)
			}
			if d := p.Notification.Data; d.Navigate != target || d.Conv != 12 || d.Message != 345 || d.Badge != 3 {
				t.Errorf("画面側で使う内容: %+v", p.Notification)
			}
			if p.AppBadge != "3" || p.Notification.AppBadge != "3" || p.Notification.Tag != "12-345" {
				t.Errorf("iPhone が使う内容: %+v", p)
			}
			for name, want := range map[string]string{"Content-Encoding": "aes128gcm", "TTL": "86400", "Urgency": "high"} {
				if r.Header.Get(name) != want {
					t.Errorf("%s: %q", name, r.Header.Get(name))
				}
			}
			tokens[r.URL.Host] = checkToken(t, w.PublicKey(), "https://"+r.URL.Host, r.Header.Get("Authorization"))
		}
		if len(tokens) != 2 {
			t.Fatalf("届いた端末: %v", tokens)
		}

		// 署名は、1 時間以上使い回し、期限が切れる前に作り直す
		send := func() string {
			w.Notify(n)
			var token string
			for range 2 {
				if r := <-w.service.Requests; r.URL.Host == "web.push.apple.com" {
					token = checkToken(t, w.PublicKey(), "https://web.push.apple.com", r.Header.Get("Authorization"))
				}
			}
			return token
		}
		time.Sleep(11 * time.Hour)
		if send() != tokens["web.push.apple.com"] {
			t.Error("11 時間後に、署名を作り直した")
		}
		time.Sleep(2 * time.Hour)
		if send() == tokens["web.push.apple.com"] {
			t.Error("13 時間後も、同じ署名を使っている")
		}
	})
}

// checkToken は、署名を調べる。
func checkToken(t *testing.T, public, audience, header string) string {
	t.Helper()
	token, key, ok := strings.Cut(strings.TrimPrefix(header, "vapid t="), ", k=")
	parts := strings.Split(token, ".")
	if !ok || key != public || len(parts) != 3 {
		t.Fatalf("Authorization: %s", header)
	}
	verify, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), decode(t, key))
	if err != nil {
		t.Fatal(err)
	}
	sum, signature := sha256.Sum256([]byte(parts[0]+"."+parts[1])), decode(t, parts[2])
	if len(signature) != 64 || !ecdsa.Verify(verify, sum[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		t.Error("署名が正しくない")
	}
	var claims struct {
		Aud, Sub string
		Exp      int64
	}
	if err := json.Unmarshal(decode(t, parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	if left := time.Until(time.Unix(claims.Exp, 0)); claims.Aud != audience || claims.Sub != app || left <= 0 || left > 24*time.Hour {
		t.Errorf("署名の内容: %+v(残り %v)", claims, left)
	}
	return token
}

// 鍵は、次に起動したときも同じものを使う。変わると、登録した端末に届かなくなる。
func TestKeepKey(t *testing.T) {
	play(t, func(t *testing.T, w *world) {
		again, err := New(w.store, w.client, nil)
		if err != nil || again.PublicKey() != w.PublicKey() {
			t.Errorf("鍵が変わった: %v", err)
		}
	})
}

// T89: 送り先がなくなったら、登録を消す。一時的な失敗なら、間をあけてやり直す。
func TestFailures(t *testing.T) {
	const busy, gone, denied = "https://busy.example.com/1", "https://gone.example.com/1", "https://denied.example.com/1"
	for name, c := range map[string]struct {
		endpoint string
		answer   func(n int, r pushtest.Request) (int, http.Header)
		at       []int // 送った時刻(秒)
		left     int   // 残る登録
	}{
		"404":   {gone, func(int, pushtest.Request) (int, http.Header) { return 404, nil }, []int{0}, 0},
		"410":   {gone, func(int, pushtest.Request) (int, http.Header) { return 410, nil }, []int{0}, 0},
		"403":   {denied, func(int, pushtest.Request) (int, http.Header) { return 403, nil }, []int{0}, 1},
		"503":   {busy, func(int, pushtest.Request) (int, http.Header) { return 503, nil }, []int{0, 5, 35, 155}, 1},
		"応答しない": {busy, func(int, pushtest.Request) (int, http.Header) { return 0, nil }, []int{0, 20, 65, 200}, 1},
		"待つ時間の指定": {busy, func(n int, _ pushtest.Request) (int, http.Header) {
			return 429, http.Header{"Retry-After": {"60"}}
		}, []int{0, 60, 120, 240}, 1},
		"2 回目で送れる": {busy, func(n int, _ pushtest.Request) (int, http.Header) {
			return []int{429, 201}[n-1], nil
		}, []int{0, 5}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			play(t, func(t *testing.T, w *world) {
				w.service.Answer = c.answer
				w.phone(c.endpoint)
				start := time.Now()
				w.Notify(chat.Notification{Title: "a"})
				if time.Since(start) != 0 {
					t.Error("呼び出しを待たせた")
				}
				time.Sleep(time.Hour)
				synctest.Wait()
				var at []int
				for len(w.service.Requests) > 0 {
					at = append(at, int((<-w.service.Requests).At.Sub(start).Seconds()))
				}
				if fmt.Sprint(at) != fmt.Sprint(c.at) {
					t.Errorf("送った時刻: %v, want %v", at, c.at)
				}
				if got := w.registered(); got != c.left {
					t.Errorf("残った登録: %d, want %d", got, c.left)
				}
			})
		})
	}
}

// T89: 1 台への送信が進まなくても、ほかの端末には、すぐ届く。
func TestSlowDevice(t *testing.T) {
	play(t, func(t *testing.T, w *world) {
		w.service.Answer = func(_ int, r pushtest.Request) (int, http.Header) {
			if r.URL.Host == "slow.example.com" {
				return 0, nil
			}
			return 201, nil
		}
		w.phone("https://slow.example.com/1")
		fast := w.phone("https://fast.example.com/1")
		start := time.Now()
		for i := range 300 { // 進まない端末の分は、溜まりすぎたら捨てる
			w.Notify(chat.Notification{Title: fmt.Sprint(i)})
			synctest.Wait()
		}
		got := 0
		for len(w.service.Requests) > 0 {
			if r := <-w.service.Requests; r.URL.Host == "fast.example.com" {
				if title := fast.Open(t, r.Body).Notification.Title; title != fmt.Sprint(got) {
					t.Fatalf("%d 件目が %s", got, title)
				}
				got++
			}
		}
		if got != 300 || time.Since(start) != 0 {
			t.Errorf("%v の間に %d 件", time.Since(start), got)
		}
	})
}

// T90: 長すぎる発言は、途中まで送る。文字は途中で切れない。
func TestLongBody(t *testing.T) {
	for name, body := range map[string]string{
		"日本語": strings.Repeat("長い発言。", 1000), "絵文字": strings.Repeat("👨‍👩‍👧", 1000), "記号": strings.Repeat(`"\`, 3000), "制御文字": strings.Repeat("\x01", 3000),
	} {
		data := payload(chat.Notification{Conv: 1, Title: "#a", Body: body}, app)
		var p pushtest.Payload
		if err := json.Unmarshal(data, &p); err != nil || len(data) > maxPlain {
			t.Fatalf("%s: %d バイト、%v", name, len(data), err)
		}
		text, cut := strings.CutSuffix(p.Notification.Body, "…")
		if !cut || !strings.HasPrefix(body, text) || !utf8.ValidString(text) || len(data) < maxPlain-100 {
			t.Errorf("%s: %d バイト、…%q", name, len(data), text[max(0, len(text)-20):])
		}
	}
	if p := payload(chat.Notification{Conv: 1, Title: "#a", Body: "短い"}, app); !strings.Contains(string(p), `"短い"`) {
		t.Errorf("短い発言: %s", p)
	}
}

// 試しに送ると、結果がわかる。
func TestTest(t *testing.T) {
	play(t, func(t *testing.T, w *world) {
		status := 201
		w.service.Answer = func(int, pushtest.Request) (int, http.Header) { return status, nil }
		n := chat.Notification{Title: "webirc", Body: "届きます"}
		if err := w.Test(t.Context(), 1, n); err == nil {
			t.Error("登録していない端末に送れた")
		}
		phone := w.phone("https://web.push.apple.com/1")
		if err := w.Test(t.Context(), w.session, n); err != nil {
			t.Error(err)
		}
		if p := phone.Open(t, (<-w.service.Requests).Body); p.Notification.Body != "届きます" || p.Notification.Navigate != app {
			t.Errorf("内容: %+v", p)
		}
		for _, status = range []int{0, 403, 503, 410} { // 0 は、返事がない
			err := w.Test(t.Context(), w.session, n)
			if _, ok := err.(chat.Problem); !ok || strings.Contains(err.Error(), "push.apple.com") { // 送り先は、秘密にする
				t.Errorf("%d のときの理由: %v", status, err)
			}
		}
		if w.registered() != 0 {
			t.Error("410 のとき、登録が残った")
		}
	})
}
