// Package pushtest は、テストで使う、通知の送り先(Apple や Google の役)と、受け取る端末。
package pushtest

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// Phone は、通知を受け取る端末。
type Phone struct {
	Endpoint string
	Auth     []byte
	key      *ecdh.PrivateKey
}

// NewPhone は、送り先が endpoint の端末を作る。
func NewPhone(endpoint string) *Phone {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	return &Phone{Endpoint: endpoint, Auth: auth, key: key}
}

// Key は、端末の公開鍵を返す。
func (p *Phone) Key() []byte { return p.key.PublicKey().Bytes() }

// Subscription は、画面が webirc に送る登録の内容を返す。
func (p *Phone) Subscription(app string) map[string]any {
	encode := base64.RawURLEncoding.EncodeToString
	return map[string]any{
		"endpoint": p.Endpoint, "url": app, "keys": map[string]string{"p256dh": encode(p.Key()), "auth": encode(p.Auth)},
	}
}

// Request は、送り先に届いた 1 件。
type Request struct {
	*http.Request
	Body []byte
	At   time.Time
}

// Service は、通知の送り先。http.Client の Transport として使う。
type Service struct {
	Requests chan Request
	Answer   func(n int, r Request) (status int, header http.Header) // n 件目への返事。0 なら、応答しない。省くと 201

	mu    sync.Mutex
	count int
}

// NewService は、Service を作る。
func NewService() *Service { return &Service{Requests: make(chan Request, 1000)} }

// RoundTrip は、http.RoundTripper の決まり。
func (s *Service) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	request := Request{r, body, time.Now()}
	status, header := http.StatusCreated, http.Header{}
	if s.Answer != nil {
		s.mu.Lock()
		s.count++
		status, header = s.Answer(s.count, request)
		s.mu.Unlock()
	}
	s.Requests <- request
	if status == 0 {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: header, Body: io.NopCloser(strings.NewReader("理由")), Request: r}, nil
}

// Payload は、通知の本文。
type Payload struct {
	WebPush      int    `json:"web_push"`
	Mutable      bool   `json:"mutable"`
	AppBadge     string `json:"app_badge"`
	Notification struct {
		Title, Body, Navigate, Tag string
		AppBadge                   string `json:"app_badge"`
		Data                       struct {
			Navigate      string
			Conv, Message int64
			Badge         int
		}
	}
}

// Open は、届いた本文を復号して読む(RFC 8291 の、受け取る側の手順)。
func (p *Phone) Open(t *testing.T, body []byte) Payload {
	t.Helper()
	if len(body) > 4096 {
		t.Errorf("本文が大きすぎる: %d バイト", len(body))
	}
	must := func(data []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	salt, sender, sealed := body[:16], body[21:86], body[86:]
	public, err := ecdh.P256().NewPublicKey(sender)
	if err != nil {
		t.Fatal(err)
	}
	info := "WebPush: info\x00" + string(p.Key()) + string(sender)
	ikm := must(hkdf.Key(sha256.New, must(p.key.ECDH(public)), p.Auth, info, 32))
	key := must(hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16))
	nonce := must(hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12))
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	plain := must(gcm.Open(nil, nonce, sealed, nil))
	if plain[len(plain)-1] != 2 {
		t.Fatalf("本文の終わりの印がない: %x", plain)
	}
	var payload Payload
	if err := json.Unmarshal(plain[:len(plain)-1], &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}
