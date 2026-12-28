// Package push は、端末への通知(Web Push)を送る。
package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/maniax-jp/webirc/internal/chat"
	"github.com/maniax-jp/webirc/internal/store"
)

const (
	keyName      = "push_key" // 署名に使う鍵の、保存先の名前
	postWait     = 15 * time.Second
	keepFor      = 24 * time.Hour // 端末の電源が切れているとき、送り先に預かってもらう時間
	tokenLife    = 20 * time.Hour
	tokenRenewal = 12 * time.Hour // Apple は、署名を頻繁に作り直さないように求めている
	maxQueue     = 100
	maxRetryWait = 5 * time.Minute
)

// 一時的に送れなかったときに、やり直すまでの間隔。
var retryWaits = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}

// Sender は、通知を送る。
type Sender struct {
	store  *store.Store
	client *http.Client
	log    *slog.Logger
	key    *ecdsa.PrivateKey
	public string

	stop context.CancelFunc
	ctx  context.Context
	work sync.WaitGroup

	mu     sync.Mutex
	tokens map[string]token
	queues map[string]chan job // 送り先ごとの順番待ち。1 台が遅れても、ほかの端末は待たない
}

type token struct {
	text  string
	renew time.Time
}

type job struct {
	to   store.PushSubscription
	body []byte
}

// New は、Sender を作る。署名に使う鍵がなければ、作って保存する。
func New(db *store.Store, client *http.Client, log *slog.Logger) (*Sender, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Sender{store: db, client: client, log: log, tokens: map[string]token{}, queues: map[string]chan job{}}
	s.ctx, s.stop = context.WithCancel(context.Background())
	var saved []byte
	found, err := db.Setting(keyName, &saved)
	if err != nil {
		return nil, err
	}
	if !found {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		if saved, err = x509.MarshalPKCS8PrivateKey(key); err != nil {
			return nil, err
		}
		if err := db.SaveSetting(keyName, saved); err != nil {
			return nil, err
		}
	}
	key, err := x509.ParsePKCS8PrivateKey(saved)
	if err != nil {
		return nil, err
	}
	s.key = key.(*ecdsa.PrivateKey)
	public, err := s.key.PublicKey.ECDH()
	if err != nil {
		return nil, err
	}
	s.public = encode(public.Bytes())
	return s, nil
}

// PublicKey は、端末が通知を登録するときに使う公開鍵を返す。
func (s *Sender) PublicKey() string { return s.public }

// Close は、送っている途中のものをやめて終わる。
func (s *Sender) Close() {
	s.stop()
	s.work.Wait()
}

// Notify は、通知を登録したすべての端末に送る。送り終えるのは待たない。
func (s *Sender) Notify(n chat.Notification) {
	list, err := s.store.PushSubscriptions()
	if err != nil {
		s.log.Error("通知の登録を読めない", "理由", err)
		return
	}
	for _, to := range list {
		s.enqueue(job{to, payload(n, to.AppURL)})
	}
}

func (s *Sender) enqueue(j job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	queue := s.queues[j.to.Endpoint]
	if queue == nil {
		queue = make(chan job, maxQueue)
		s.queues[j.to.Endpoint] = queue
		s.work.Go(func() { s.serve(j.to.Endpoint, queue) })
	}
	select {
	case queue <- j:
	default:
		s.log.Warn("送れない通知が溜まったので、捨てる", "端末", j.to.Session)
	}
}

// serve は、1 つの送り先へ、順番に送る。
func (s *Sender) serve(endpoint string, queue chan job) {
	for {
		select {
		case <-s.ctx.Done():
			return
		case j := <-queue:
			if s.deliver(j) {
				continue
			}
			s.mu.Lock()
			delete(s.queues, endpoint)
			s.mu.Unlock()
			return
		}
	}
}

// deliver は、送れるまで、間をあけて 3 回までやり直す。送り先がなくなっていたら false を返す。
func (s *Sender) deliver(j job) bool {
	for i := 0; ; i++ {
		result := s.post(s.ctx, j)
		switch {
		case result.ok():
			return true
		case s.ctx.Err() != nil:
			return true
		case result.gone():
			s.log.Info("通知の送り先がなくなったので、登録を消す", "端末", j.to.Session)
			if err := s.store.DeletePushEndpoint(j.to.Endpoint); err != nil {
				s.log.Error("通知の登録を消せない", "理由", err)
			}
			return false
		case !result.temporary() || i == len(retryWaits):
			s.log.Error("通知を送れない", "端末", j.to.Session, "理由", result.reason)
			return true
		}
		select {
		case <-time.After(max(retryWaits[i], min(result.wait, maxRetryWait))):
		case <-s.ctx.Done():
			return true
		}
	}
}

// Test は、1 台に試しに送り、結果を返す。
func (s *Sender) Test(ctx context.Context, session int64, n chat.Notification) error {
	to, err := s.store.PushSubscription(session)
	if err != nil {
		return err
	}
	if to == nil {
		return chat.Problem("この端末は、通知を受け取る設定になっていません")
	}
	result := s.post(ctx, job{*to, payload(n, to.AppURL)})
	switch {
	case result.ok():
		return nil
	case result.gone():
		if err := s.store.DeletePushEndpoint(to.Endpoint); err != nil {
			return err
		}
		return chat.Problem("通知の登録が無効になっています。いったん切って、もう一度入れてください")
	}
	return chat.Problem("通知を送れませんでした: " + result.reason)
}

// result は、送り先の返事。
type result struct {
	status int // 届かなければ 0
	reason string
	wait   time.Duration // 待つように求められた時間
}

func (r result) ok() bool   { return r.status/100 == 2 }
func (r result) gone() bool { return r.status == http.StatusNotFound || r.status == http.StatusGone }
func (r result) temporary() bool {
	return r.status == 0 || r.status == http.StatusTooManyRequests || r.status >= 500
}

func (s *Sender) post(ctx context.Context, j job) result {
	ctx, cancel := context.WithTimeout(ctx, postWait)
	defer cancel()
	request, err := s.request(ctx, j)
	if err != nil {
		return result{status: http.StatusBadRequest, reason: err.Error()}
	}
	response, err := s.client.Do(request)
	if err != nil {
		if e, ok := errors.AsType[*url.Error](err); ok {
			err = e.Err // 送り先の URL は、知られると困るので、理由に含めない
		}
		return result{reason: err.Error()}
	}
	defer response.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(response.Body, 500))
	seconds, _ := strconv.Atoi(response.Header.Get("Retry-After"))
	return result{
		status: response.StatusCode, wait: time.Duration(seconds) * time.Second,
		reason: strings.TrimSpace(response.Status + " " + string(text)),
	}
}

func (s *Sender) request(ctx context.Context, j job) (*http.Request, error) {
	own, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	body, err := encrypt(j.body, j.to.Key, j.to.Auth, own, salt)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, j.to.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	token, err := s.token(request.URL, j.to.AppURL)
	if err != nil {
		return nil, err
	}
	for name, value := range map[string]string{
		"Authorization": "vapid t=" + token + ", k=" + s.public, "Content-Encoding": "aes128gcm",
		"Content-Type": "application/octet-stream", "TTL": fmt.Sprint(int(keepFor.Seconds())), "Urgency": "high",
	} {
		request.Header.Set(name, value)
	}
	return request, nil
}

// token は、送り先のホストに示す署名を返す。しばらくの間、同じものを使い回す。
func (s *Sender) token(endpoint *url.URL, subject string) (string, error) {
	audience := endpoint.Scheme + "://" + endpoint.Host
	s.mu.Lock()
	defer s.mu.Unlock()
	name, now := audience+" "+subject, time.Now()
	if t := s.tokens[name]; now.Before(t.renew) {
		return t.text, nil
	}
	text, err := sign(s.key, audience, subject, now.Add(tokenLife))
	if err != nil {
		return "", err
	}
	s.tokens[name] = token{text, now.Add(tokenRenewal)}
	return text, nil
}

// payload は、通知の本文を作る。iPhone は、この形なら、画面側のプログラムを動かさずに自分で表示する
// (宣言型の通知)。Chrome では、web/public/sw.js が同じものを読んで表示する。
//
// mutable は付けない。付けると、iPhone でも先に sw.js が動くが、その中で数字を変えようとすると、
// いつまでも終わらず、通知が出ない(Safari の不具合)。
func payload(n chat.Notification, appURL string) []byte {
	target := fmt.Sprintf("%s#/c/%d/%d", appURL, n.Conv, n.Message)
	if n.Conv == 0 {
		target = appURL
	}
	body, badge := []rune(n.Body), strconv.Itoa(n.Badge)
	for {
		text := string(body)
		if len(body) < len([]rune(n.Body)) {
			text += "…"
		}
		var data bytes.Buffer
		encoder := json.NewEncoder(&data)
		encoder.SetEscapeHTML(false)
		err := encoder.Encode(map[string]any{
			"web_push":  8030,
			"app_badge": badge,
			"notification": map[string]any{
				"title": n.Title, "body": text, "navigate": target, "lang": "ja",
				"tag": fmt.Sprintf("%d-%d", n.Conv, n.Message), "app_badge": badge, // iOS 18 は、こちらを読む
				"data": map[string]any{"navigate": target, "conv": n.Conv, "message": n.Message, "badge": n.Badge},
			},
		})
		over := data.Len() - maxPlain
		if err != nil || over <= 0 || len(body) == 0 {
			return data.Bytes()
		}
		body = body[:max(0, len(body)-max(1, over/6))] // JSON では、1 文字が最長で 6 バイトになる
	}
}
