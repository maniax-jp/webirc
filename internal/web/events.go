package web

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"time"

	"github.com/maniax-jp/webirc/internal/chat"
	"github.com/maniax-jp/webirc/internal/store"
)

const (
	keepAlive   = 20 * time.Second // 何も起きていないときに合図を送る間隔
	writeWait   = 30 * time.Second // これだけ書き込めなければ、相手がいなくなったとみなす
	watchLife   = 90 * time.Second // 「見ている」の報告が効く時間。画面は 60 秒ごとに送ってくる
	missedLimit = 1000             // 抜けていた発言が、これより多ければ、画面に最初から読み直させる
)

// stream は、更新を受け取っている 1 つの画面。
type stream struct {
	session int64
	cancel  context.CancelFunc

	watching int64 // いま見ている会話
	until    time.Time
}

// State は、つないだ画面に最初に送る状態。
type State struct {
	chat.Snapshot
	Stream  string `json:"stream"`  // 「見ている」の報告に使う番号
	Version string `json:"version"` // 画面の版。画面が古ければ、読み込み直す
	Device  int64  `json:"device"`  // この端末の番号
}

// events は、いまの状態、抜けていた発言、それからの出来事を、つながっている間ずっと送り続ける。
func (s *Server) events(w http.ResponseWriter, r *http.Request, session *store.Session) error {
	after, err := number(r, "after", 0)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	screen, snapshot, err := s.hub.Subscribe()
	if err != nil {
		return err
	}
	defer screen.Close()
	id := rand.Text()
	s.mu.Lock()
	s.streams[id] = &stream{session: session.ID, cancel: cancel}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.streams, id)
		s.mu.Unlock()
	}()

	// 登録より前にログアウトさせられていたら、ここで気づく
	if again, err := s.store.FindSession(ctx, digest(cookieValue(r))); err != nil || again == nil {
		return errLogin
	}

	var missed *[]store.Message // nil なら、画面に読み直させる
	if after > 0 && after <= snapshot.LastID {
		list, err := s.store.Since(ctx, after, snapshot.LastID, missedLimit+1)
		if err != nil {
			return err
		}
		if len(list) <= missedLimit {
			missed = &list
		}
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx に、ためずに流させる
	control := http.NewResponseController(w)
	write := func(text string) error {
		control.SetWriteDeadline(time.Now().Add(writeWait))
		if _, err := w.Write([]byte(text)); err != nil {
			return err
		}
		return control.Flush()
	}
	send := func(name string, value any) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return write("event: " + name + "\ndata: " + string(data) + "\n\n")
	}

	// ここから先の失敗は、相手がいなくなったということなので、知らせる先がない
	if send("state", State{Snapshot: snapshot, Stream: id, Version: s.files.version, Device: session.ID}) != nil {
		return nil
	}
	if missed != nil {
		if send("missed", map[string]any{"messages": *missed}) != nil {
			return nil
		}
	} else if send("gap", struct{}{}) != nil {
		return nil
	}
	timer := time.NewTicker(keepAlive)
	defer timer.Stop()
	for {
		var err error
		select {
		case e, open := <-screen.Events:
			if !open { // 受け取りが遅すぎたか、サーバが終わる
				return nil
			}
			err = write("event: " + e.Name + "\ndata: " + string(e.Data) + "\n\n")
		case <-timer.C:
			err = write(": \n\n")
		case <-ctx.Done():
			return nil
		}
		if err != nil {
			return nil
		}
	}
}

func cookieValue(r *http.Request) string {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// closeStreams は、ログアウトした端末への配信を止める。
func (s *Server) closeStreams(session int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, st := range s.streams {
		if st.session == session {
			st.cancel()
		}
	}
}

// presence は、画面がどの会話を見ているかの報告を受ける。画面は、会話が見えていて、
// 3 分以内に操作があった間だけ、その番号を送ってくる。見ていなければ 0 を送る。
func (s *Server) presence(w http.ResponseWriter, r *http.Request, session *store.Session) error {
	var body struct {
		Stream string `json:"stream"`
		Conv   int64  `json:"conv"`
	}
	if err := readBody(w, r, &body); err != nil {
		return err
	}
	s.mu.Lock()
	if st := s.streams[body.Stream]; st != nil && st.session == session.ID {
		st.watching, st.until = body.Conv, time.Now().Add(watchLife)
	}
	s.mu.Unlock()
	return ok(w, struct{}{})
}

// watching は、その会話を見ている画面があるかを返す。
func (s *Server) watching(conv int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, st := range s.streams {
		if st.watching == conv && now.Before(st.until) {
			return true
		}
	}
	return false
}
