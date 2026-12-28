package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/chat"
	"github.com/maniax-jp/webirc/internal/store"
)

const (
	pageSize    = 100
	maxPageSize = 500
)

// number は、URL の数の指定を読む。なければ initial を返す。
func number(r *http.Request, name string, initial int64) (int64, error) {
	text := r.URL.Query().Get(name)
	if text == "" {
		return initial, nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, failure{http.StatusBadRequest, name + " が数ではありません"}
	}
	return n, nil
}

func limit(r *http.Request) (int, error) {
	n, err := number(r, "limit", pageSize)
	return int(min(max(n, 1), maxPageSize)), err
}

// Page は、会話の一部。
type Page struct {
	Messages []store.Message `json:"messages"` // 古い順
	Older    bool            `json:"older"`    // この前にもあるか(after で読んだときは調べない)
	Newer    bool            `json:"newer"`    // この後にもあるか(before で読んだときは調べない)
}

// messages は、会話の発言を返す。before(それより前)、after(それより後)、around(その前後)のどれかを指定する。
// どれもなければ、最新の分を返す。
func (s *Server) messages(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	conv, err := pathID(r)
	if err != nil {
		return err
	}
	size, err := limit(r)
	if err != nil {
		return err
	}
	page := Page{Messages: []store.Message{}}
	// 続きがあるかを知るために、1 件多く読む
	older := func(id int64, n int) error {
		list, err := s.store.Before(r.Context(), conv, id, n+1)
		if page.Older = len(list) > n; page.Older {
			list = list[1:]
		}
		page.Messages = append(list, page.Messages...)
		return err
	}
	newer := func(id int64, n int) error {
		list, err := s.store.After(r.Context(), conv, id, n+1)
		if page.Newer = len(list) > n; page.Newer {
			list = list[:n]
		}
		page.Messages = append(page.Messages, list...)
		return err
	}
	query := r.URL.Query()
	switch {
	case query.Has("around"):
		id, err := number(r, "around", 0)
		if err != nil {
			return err
		}
		if err := older(id+1, size/2+1); err != nil {
			return err
		}
		if err := newer(id, size/2); err != nil {
			return err
		}
	case query.Has("after"):
		id, err := number(r, "after", 0)
		if err != nil {
			return err
		}
		if err := newer(id, size); err != nil {
			return err
		}
	default:
		id, err := number(r, "before", store.Latest)
		if err != nil {
			return err
		}
		if err := older(id, size); err != nil {
			return err
		}
	}
	return ok(w, page)
}

func (s *Server) send(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	conv, err := pathID(r)
	if err != nil {
		return err
	}
	var speech chat.Speech
	if err := readBody(w, r, &speech); err != nil {
		return err
	}
	result, err := s.hub.Send(r.Context(), conv, speech)
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) read(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	conv, err := pathID(r)
	if err != nil {
		return err
	}
	var body struct {
		ID int64 `json:"id"`
	}
	if err := readBody(w, r, &body); err != nil {
		return err
	}
	if err := s.hub.MarkRead(conv, body.ID); err != nil {
		return err
	}
	return ok(w, struct{}{})
}

// readAll は、すべての会話を、指定した番号まで読んだことにする。画面に出ていなかった発言は、未読のまま残る。
func (s *Server) readAll(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	var body struct {
		ID int64 `json:"id"`
	}
	if err := readBody(w, r, &body); err != nil {
		return err
	}
	if err := s.hub.MarkAllRead(body.ID); err != nil {
		return err
	}
	return ok(w, struct{}{})
}

// conversations は、すべての会話の名前を返す。一覧に出ていない会話も、検索の対象に選べるようにする。
func (s *Server) conversations(w http.ResponseWriter, _ *http.Request, _ *store.Session) error {
	list, err := s.hub.All()
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"conversations": list})
}

// conversation は、会話の状態を返す。一覧に出ていない会話の、過去の発言を開くときに使う。
func (s *Server) conversation(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	conv, err := pathID(r)
	if err != nil {
		return err
	}
	c, err := s.hub.Find(conv)
	if err != nil {
		return err
	}
	return ok(w, c)
}

func (s *Server) members(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	conv, err := pathID(r)
	if err != nil {
		return err
	}
	list, err := s.hub.Members(conv)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"members": list})
}

// change は、トピックか通知の範囲を変える。
func (s *Server) change(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	conv, err := pathID(r)
	if err != nil {
		return err
	}
	var body struct {
		Topic  *string `json:"topic"`
		Notify *string `json:"notify"`
	}
	if err := readBody(w, r, &body); err != nil {
		return err
	}
	if body.Notify != nil {
		if err := s.hub.SetNotify(conv, *body.Notify); err != nil {
			return err
		}
	}
	if body.Topic != nil {
		if err := s.hub.SetTopic(r.Context(), conv, *body.Topic); err != nil {
			return err
		}
	}
	return ok(w, struct{}{})
}

// close は、チャンネルから退出するか、1 対 1 の会話を一覧から消す。
func (s *Server) close(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	conv, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.hub.Close(conv, ""); err != nil {
		return err
	}
	return ok(w, struct{}{})
}

// join は、チャンネルに参加するか、1 対 1 の会話を始める。
func (s *Server) join(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	var body struct {
		Network string `json:"network"`
		Name    string `json:"name"` // チャンネル名
		Key     string `json:"key"`
		Nick    string `json:"nick"` // 1 対 1 の相手
	}
	if err := readBody(w, r, &body); err != nil {
		return err
	}
	var id int64
	var err error
	if body.Nick != "" {
		id, err = s.hub.OpenQuery(r.Context(), body.Network, body.Nick)
	} else {
		id, err = s.hub.Join(r.Context(), body.Network, body.Name, body.Key)
	}
	if err != nil {
		return err
	}
	return ok(w, map[string]int64{"id": id})
}

// Found は、いくつかの会話から集めた発言。
type Found struct {
	Messages []store.Message       `json:"messages"` // 新しい順
	More     bool                  `json:"more"`
	Convs    map[int64]chat.Source `json:"convs"` // 発言のある会話。一覧に出ていないものも含む
}

// found は、limit より 1 件多く読んだ発言から、画面に返す形を作る。
func (s *Server) found(list []store.Message, limit int) (*Found, error) {
	f := &Found{Messages: list[:min(len(list), limit)], More: len(list) > limit}
	var err error
	f.Convs, err = s.hub.Sources(f.Messages)
	return f, err
}

func (s *Server) keywords(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	before, err := number(r, "before", store.Latest)
	if err != nil {
		return err
	}
	size, err := limit(r)
	if err != nil {
		return err
	}
	list, err := s.store.Highlights(r.Context(), before, size+1)
	if err != nil {
		return err
	}
	f, err := s.found(list, size)
	if err != nil {
		return err
	}
	return ok(w, f)
}

// search は、過去の発言を探す。conv は「1,2,3」のように並べられる。期間は UNIX 時刻(ミリ秒)で指定する。
func (s *Server) search(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	query := r.URL.Query()
	q := store.Query{Text: query.Get("q"), Nick: strings.TrimSpace(query.Get("nick"))}
	for id := range strings.SplitSeq(query.Get("conv"), ",") {
		if id == "" {
			continue
		}
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return failure{http.StatusBadRequest, "conv が数ではありません"}
		}
		q.Convs = append(q.Convs, n)
	}
	var err error
	if q.Before, err = number(r, "before", store.Latest); err != nil {
		return err
	}
	for name, at := range map[string]*time.Time{"from": &q.From, "to": &q.To} {
		if query.Get(name) == "" {
			continue
		}
		ms, err := number(r, name, 0)
		if err != nil {
			return err
		}
		*at = time.UnixMilli(ms)
	}
	size, err := limit(r)
	if err != nil {
		return err
	}
	q.Limit = size + 1
	list, err := s.store.Search(r.Context(), q)
	if err != nil {
		return err
	}
	f, err := s.found(list, size)
	if err != nil {
		return err
	}
	return ok(w, f)
}

// Unread は、1 つの会話の、まだ読んでいない発言。
type Unread struct {
	Conv     int64           `json:"conv"`
	Messages []store.Message `json:"messages"` // 古い順。多いときは新しいほうだけ
	Older    bool            `json:"older"`    // この前にも、読んでいない発言があるか
}

// unread は、未読のある会話ごとに、読んでいない発言を返す。
func (s *Server) unread(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	snapshot, err := s.hub.Snapshot()
	if err != nil {
		return err
	}
	list := []Unread{}
	for _, c := range snapshot.Conversations {
		if c.Unread == 0 {
			continue
		}
		messages, err := s.store.SpeechAfter(r.Context(), c.ID, c.ReadID, pageSize+1)
		if err != nil {
			return err
		}
		older := len(messages) > pageSize
		if older {
			messages = messages[1:]
		}
		list = append(list, Unread{Conv: c.ID, Messages: messages, Older: older})
	}
	return ok(w, map[string]any{"unread": list})
}

func (s *Server) settings(w http.ResponseWriter, _ *http.Request, _ *store.Session) error {
	snapshot, err := s.hub.Snapshot()
	if err != nil {
		return err
	}
	return ok(w, snapshot.Settings)
}

func (s *Server) changeSettings(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	var body chat.SettingsChange
	if err := readBody(w, r, &body); err != nil {
		return err
	}
	saved, err := s.hub.ChangeSettings(body)
	if err != nil {
		return err
	}
	return ok(w, saved)
}
