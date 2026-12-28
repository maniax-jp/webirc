package web

import (
	"crypto/ecdh"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"

	"github.com/maniax-jp/webirc/internal/chat"
	"github.com/maniax-jp/webirc/internal/store"
)

// pushKey は、端末が通知を登録するときに使う公開鍵を返す。
func (s *Server) pushKey(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	return ok(w, map[string]string{"key": s.push.PublicKey()})
}

// subscribe は、この端末の通知の登録を受け付ける。
func (s *Server) subscribe(w http.ResponseWriter, r *http.Request, session *store.Session) error {
	var body struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		URL string `json:"url"` // 画面を開いている URL
	}
	if err := readBody(w, r, &body); err != nil {
		return err
	}
	invalid := func(what string) error {
		return failure{http.StatusBadRequest, "通知の登録の" + what + "が正しくありません"}
	}
	if to, err := url.Parse(body.Endpoint); err != nil || to.Scheme != "https" || to.Host == "" {
		return invalid("送り先")
	}
	app, err := url.Parse(body.URL)
	if err != nil || app.Scheme != "https" && app.Scheme != "http" || app.Host == "" || app.Path != s.cfg.BasePath {
		return invalid("画面の URL")
	}
	key, err := decodeKey(body.Keys.P256dh)
	if err != nil {
		return invalid("鍵")
	}
	if _, err := ecdh.P256().NewPublicKey(key); err != nil {
		return invalid("鍵")
	}
	auth, err := decodeKey(body.Keys.Auth)
	if err != nil || len(auth) != 16 {
		return invalid("鍵")
	}
	err = s.store.SavePush(store.PushSubscription{
		Session: session.ID, Endpoint: body.Endpoint, Key: key, Auth: auth, AppURL: app.Scheme + "://" + app.Host + app.Path,
	})
	if err != nil {
		return err
	}
	return ok(w, struct{}{})
}

// decodeKey は、base64url を読む。末尾の「=」は、付ける端末と付けない端末がある。
func decodeKey(text string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(text, "="))
}

func (s *Server) unsubscribe(w http.ResponseWriter, _ *http.Request, session *store.Session) error {
	if err := s.store.DeletePush(session.ID); err != nil {
		return err
	}
	return ok(w, struct{}{})
}

// testPush は、この端末に試しに通知を送る。
func (s *Server) testPush(w http.ResponseWriter, r *http.Request, session *store.Session) error {
	badge, err := s.hub.Badge()
	if err != nil {
		return err
	}
	n := chat.Notification{Title: s.cfg.AppName, Body: "この端末に通知が届きます", Badge: badge}
	if err := s.push.Test(r.Context(), session.ID, n); err != nil {
		return err
	}
	return ok(w, struct{}{})
}
