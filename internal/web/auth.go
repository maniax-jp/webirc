package web

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/maniax-jp/webirc/internal/password"
	"github.com/maniax-jp/webirc/internal/store"
)

const (
	cookieName   = "webirc"
	sessionLife  = 365 * 24 * time.Hour
	sessionTouch = time.Hour // 最後に使った時刻は、これより短い間隔では記録しない
)

var errLogin = failure{http.StatusUnauthorized, "ログインしてください"}

// authenticate は、Cookie の鍵からログイン中の端末を探す。使うたびに、期限を 1 年先へ延ばす。
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (*store.Session, error) {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return nil, errLogin
	}
	session, err := s.store.FindSession(r.Context(), digest(cookie.Value))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if session == nil || now.Sub(time.UnixMilli(session.Used)) >= sessionLife {
		return nil, errLogin
	}
	if now.Sub(time.UnixMilli(session.Used)) >= sessionTouch {
		if err := s.store.UseSession(session.ID, now); err != nil {
			s.log.Error("ログインの期限を延ばせない", "理由", err)
		}
		s.setCookie(w, cookie.Value, sessionLife)
	}
	return session, nil
}

// digest は、保存用に鍵をハッシュにする。鍵は推測できない乱数なので、速いハッシュでよい。
func digest(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// setCookie は、鍵を端末に覚えさせる。公開パスの下だけに送られるので、同じドメインの別の webirc とは混ざらない。
func (s *Server) setCookie(w http.ResponseWriter, token string, life time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: s.cfg.BasePath, MaxAge: int(life.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	var body struct {
		Password string `json:"password"`
	}
	if err := readBody(w, r, &body); err != nil {
		return err
	}
	source, peer := sources(r)
	matched, err := s.checkPassword(r, body.Password, source, peer)
	if err != nil {
		return err
	}
	if !matched {
		s.log.Warn("ログインに失敗", "接続元", source)
		return failure{http.StatusUnauthorized, "パスワードが違います"}
	}
	now := time.Now()
	if err := s.store.DeleteOldSessions(now.Add(-sessionLife)); err != nil {
		return err
	}
	token := rand.Text()
	session, err := s.store.AddSession(digest(token), deviceName(r.UserAgent()), now)
	if err != nil {
		return err
	}
	s.log.Info("ログイン", "端末", session.Device, "接続元", source)
	s.setCookie(w, token, sessionLife)
	return ok(w, session)
}

func (s *Server) checkPassword(r *http.Request, typed, source, peer string) (matched bool, err error) {
	select {
	case s.verify <- struct{}{}:
		defer func() { <-s.verify }()
	case <-r.Context().Done():
		return false, r.Context().Err()
	}
	// 順番を待っている間に制限がかかることもあるので、待った後で調べる
	if wait := s.guard.wait(source, peer, time.Now()); wait > 0 {
		return false, failure{http.StatusTooManyRequests,
			fmt.Sprintf("失敗が続いたため、ログインを止めています。%d 分後にやり直してください", int(math.Ceil(wait.Minutes())))}
	}
	if matched, err = password.Verify(s.cfg.PasswordHash, typed); err != nil {
		return false, err
	}
	if matched {
		s.guard.succeeded(source)
	} else {
		s.guard.failed(source, peer, time.Now())
	}
	return matched, nil
}

func (s *Server) logout(w http.ResponseWriter, _ *http.Request, session *store.Session) error {
	if err := s.endSession(session.ID); err != nil {
		return err
	}
	s.setCookie(w, "", -time.Second)
	return ok(w, struct{}{})
}

func (s *Server) endSession(id int64) error {
	if err := s.store.DeleteSession(id); err != nil {
		return err
	}
	s.closeStreams(id)
	return nil
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request, session *store.Session) error {
	list, err := s.store.Sessions(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"sessions": list, "current": session.ID})
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request, _ *store.Session) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := s.endSession(id); err != nil {
		return err
	}
	return ok(w, struct{}{})
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, failure{http.StatusBadRequest, "番号が正しくありません"}
	}
	return id, nil
}

// sources は、失敗を数えるための接続元を返す。source は利用者の端末、peer は直接つないできた相手(nginx など)。
//
// nginx が X-Forwarded-For に足すのは、いちばん後ろの 1 つだけ。その前は相手が書いた値なので信用しない。
// nginx を通らずに、インターネットから直接つないできた相手の X-Forwarded-For も信用しない。
func sources(r *http.Request) (source, peer string) {
	address, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr, r.RemoteAddr
	}
	direct := address.Addr().Unmap()
	peer = block(direct)
	if !direct.IsPrivate() && !direct.IsLoopback() {
		return peer, peer
	}
	forwarded := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	if last, err := netip.ParseAddr(strings.TrimSpace(forwarded[len(forwarded)-1])); err == nil {
		return block(last.Unmap()), peer
	}
	return peer, peer
}

// block は、数える単位を返す。IPv6 では、1 人が 1 つの /64 の中を自由に使えるので、まとめて数える。
func block(address netip.Addr) string {
	if address.Is4() {
		return address.String()
	}
	prefix, err := address.WithZone("").Prefix(64)
	if err != nil {
		return address.String()
	}
	return prefix.String()
}

const (
	failureLimit = 5  // 同じ接続元から続けて失敗できる回数
	peerLimit    = 30 // 接続元を偽られたときのために、直接の相手ごとにも、ゆるく制限する
	failureBlock = 10 * time.Minute
)

// guard は、パスワードの総当たりを防ぐ。
type guard struct {
	mu      sync.Mutex
	records map[string]*record
}

type record struct {
	count   int
	since   time.Time // 数え始めた時刻
	blocked time.Time // この時刻まで受け付けない
}

func newGuard() *guard { return &guard{records: map[string]*record{}} }

func peerKey(peer string) string { return "peer " + peer }

// wait は、ログインを試せるようになるまでの時間を返す。
func (g *guard) wait(source, peer string, now time.Time) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	var longest time.Duration
	for _, key := range []string{source, peerKey(peer)} {
		if r := g.records[key]; r != nil {
			longest = max(longest, r.blocked.Sub(now))
		}
	}
	return longest
}

func (g *guard) failed(source, peer string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key, r := range g.records { // 古い記録を捨てる
		if now.Sub(r.since) >= failureBlock && !now.Before(r.blocked) {
			delete(g.records, key)
		}
	}
	for key, limit := range map[string]int{source: failureLimit, peerKey(peer): peerLimit} {
		r := g.records[key]
		if r == nil {
			r = &record{since: now}
			g.records[key] = r
		}
		if r.count++; r.count >= limit {
			r.count, r.blocked = 0, now.Add(failureBlock)
		}
	}
}

func (g *guard) succeeded(source string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.records, source)
}

// deviceName は、User-Agent から、端末の一覧に出す名前を作る。
func deviceName(agent string) string {
	find := func(names ...[2]string) string {
		for _, n := range names {
			if strings.Contains(agent, n[0]) {
				return n[1]
			}
		}
		return ""
	}
	system := find([2]string{"iPhone", "iPhone"}, [2]string{"iPad", "iPad"}, [2]string{"Android", "Android"},
		[2]string{"Windows", "Windows"}, [2]string{"Macintosh", "Mac"}, [2]string{"Linux", "Linux"})
	browser := find([2]string{"Edg", "Edge"}, [2]string{"Firefox/", "Firefox"}, [2]string{"CriOS/", "Chrome"},
		[2]string{"Chrome/", "Chrome"}, [2]string{"Safari/", "Safari"})
	switch {
	case system == "" && browser == "":
		return "不明な端末"
	case system == "" || browser == "":
		return system + browser
	}
	return system + " の " + browser
}
