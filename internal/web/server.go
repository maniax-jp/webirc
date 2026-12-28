// Package web は、画面の配信、ログイン、API、更新の配信を受け持つ。
package web

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/maniax-jp/webirc/internal/chat"
	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/push"
	"github.com/maniax-jp/webirc/internal/store"
)

// Options は、Server の作り方。
type Options struct {
	Config config.Web
	Store  *store.Store
	Hub    *chat.Hub
	Push   *push.Sender
	Files  fs.FS // ビルドした画面
	Logger *slog.Logger
}

// Server は、画面とのやり取りを受け持つ。
type Server struct {
	cfg    config.Web
	store  *store.Store
	hub    *chat.Hub
	push   *push.Sender
	log    *slog.Logger
	files  *files
	guard  *guard
	verify chan struct{} // パスワードの照合は 1 つずつ行う(1 回に 19 MB 使うため)

	mu      sync.Mutex
	streams map[string]*stream // 更新を受け取っている画面
}

// New は、Server を作る。
func New(o Options) (*Server, error) {
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	files, err := loadFiles(o.Files, o.Config)
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg: o.Config, store: o.Store, hub: o.Hub, push: o.Push, log: o.Logger, files: files,
		guard: newGuard(), verify: make(chan struct{}, 1), streams: map[string]*stream{},
	}
	s.hub.OnNotify(func(n chat.Notification) {
		if !s.watching(n.Conv) {
			s.push.Notify(n)
		}
	})
	return s, nil
}

// route は、API の 1 つ。public でなければ、ログインしていない相手を拒む。
type route struct {
	pattern string // 「GET api/events」の形。パスは公開パスからの相対
	handle  func(w http.ResponseWriter, r *http.Request, session *store.Session) error
	public  bool
}

func (s *Server) routes() []route {
	return []route{
		{"GET healthz", s.health, true},
		{"POST api/login", s.login, true},

		{"POST api/logout", s.logout, false},
		{"GET api/sessions", s.listSessions, false},
		{"DELETE api/sessions/{id}", s.deleteSession, false},

		{"GET api/events", s.events, false},
		{"POST api/presence", s.presence, false},

		{"GET api/conversations", s.conversations, false},
		{"GET api/conversations/{id}", s.conversation, false},
		{"GET api/conversations/{id}/messages", s.messages, false},
		{"POST api/conversations/{id}/send", s.send, false},
		{"POST api/conversations/{id}/read", s.read, false},
		{"GET api/conversations/{id}/members", s.members, false},
		{"PATCH api/conversations/{id}", s.change, false},
		{"DELETE api/conversations/{id}", s.close, false},
		{"POST api/join", s.join, false},
		{"POST api/read-all", s.readAll, false},

		{"GET api/keywords", s.keywords, false},
		{"GET api/unread", s.unread, false},
		{"GET api/search", s.search, false},

		{"GET api/settings", s.settings, false},
		{"PATCH api/settings", s.changeSettings, false},

		{"GET api/push/key", s.pushKey, false},
		{"PUT api/push/subscription", s.subscribe, false},
		{"DELETE api/push/subscription", s.unsubscribe, false},
		{"POST api/push/test", s.testPush, false},
	}
}

// Handler は、公開パスの下のすべての要求に答える。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, route := range s.routes() {
		method, path, _ := strings.Cut(route.pattern, " ")
		mux.HandleFunc(method+" "+s.cfg.BasePath+path, func(w http.ResponseWriter, r *http.Request) {
			var session *store.Session
			var err error
			if !route.public {
				session, err = s.authenticate(w, r)
			}
			if err == nil {
				err = route.handle(w, r, session)
			}
			if err != nil {
				s.fail(w, r, err)
			}
		})
	}
	mux.Handle("GET "+s.cfg.BasePath, http.StripPrefix(s.cfg.BasePath, s.files))
	var protection http.CrossOriginProtection // 別のサイトから送られた操作を拒む
	return secure(protection.Handler(mux))
}

// secure は、どの応答にも付ける安全のための指定を加える。
func secure(next http.Handler) http.Handler {
	const policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
		"manifest-src 'self'; worker-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", policy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("X-Robots-Tag", "noindex")
		next.ServeHTTP(w, r)
	})
}

// failure は、画面に返す誤り。
type failure struct {
	status  int
	message string
}

func (f failure) Error() string { return f.message }

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	f, ok := errors.AsType[failure](err)
	if !ok {
		var problem chat.Problem
		switch {
		case r.Context().Err() != nil: // 相手がいなくなった
			return
		case errors.As(err, &problem):
			f = failure{http.StatusBadRequest, string(problem)}
		case errors.Is(err, chat.ErrClosed):
			f = failure{http.StatusServiceUnavailable, err.Error()}
		default:
			s.log.Error("要求を処理できない", "要求", r.Method+" "+r.URL.Path, "理由", err)
			f = failure{http.StatusInternalServerError, "サーバの中で問題が起きました"}
		}
	}
	reply(w, f.status, map[string]string{"error": f.message})
}

func reply(w http.ResponseWriter, status int, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(data)
	return nil
}

func ok(w http.ResponseWriter, value any) error { return reply(w, http.StatusOK, value) }

const maxBody = 64 * 1024

// readBody は、要求の JSON を読む。
func readBody(w http.ResponseWriter, r *http.Request, value any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(value); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return failure{http.StatusRequestEntityTooLarge, "長すぎます"}
		}
		return failure{http.StatusBadRequest, "要求の形が正しくありません"}
	}
	return nil
}

// health は、動いているかを答える。データベースに書けなければ異常とみなす。
func (s *Server) health(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.store.Check(ctx); err != nil {
		s.log.Error("データベースに書き込めない", "理由", err)
		return failure{http.StatusServiceUnavailable, "データベースに書き込めません"}
	}
	return ok(w, map[string]string{"status": "ok"})
}
