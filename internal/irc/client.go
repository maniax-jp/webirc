package irc

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	answerWait     = 15 * time.Second // 接続先の候補 1 件を見切るまで
	registerWait   = 3 * time.Minute  // つながってから、名乗りが受け付けられるまで。ircd 2.11 は、接続元を調べ終えるまで、90 秒ほど待たせることがある
	motdWait       = 10 * time.Second // お知らせ(MOTD)の終わりを待つ
	writeWait      = 30 * time.Second
	quitWait       = 3 * time.Second
	pingAfter      = 90 * time.Second
	pongWait       = 60 * time.Second
	nickInterval   = 60 * time.Second
	stableAfter    = 5 * time.Minute // これ以上つながったら、再接続の間隔を最初に戻す
	sendBurst      = 5
	joinInterval   = time.Second
	joinsAtOnce    = 5
	ctcpInterval   = 3 * time.Second
	defaultNickLen = 30
	maxNickTries   = 30
	maxLineLen     = 16 * 1024
)

// 再接続の間隔。最後の値を繰り返す。
var retryWaits = []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}

// Config は、1 つのネットワークへのつなぎ方。
type Config struct {
	Servers   []string // host:port。順に試す。名前に複数のアドレスがあれば、それも 1 つずつ試す
	TLS       bool
	VerifyTLS bool
	Charset   Charset
	Nick      string
	User      string
	Name      string
	Password  string
	Version   string // CTCP VERSION への返事

	SendInterval time.Duration // 続けて送るときの間隔。sendBurst 件までは待たない

	RootCAs *x509.CertPool                                                       // 省くと、システムが信頼する発行元を使う
	Dial    func(ctx context.Context, network, address string) (net.Conn, error) // 省くと普通につなぐ
	Lookup  func(ctx context.Context, host string) ([]string, error)             // 名前のアドレスを引く。Dial も省くと普通に引き、Dial だけがあれば引かない
	Logger  *slog.Logger
}

// Channel は、参加するチャンネル。
type Channel struct {
	Name string
	Key  string
}

// Event は、Client から知らせる出来事。Status、Online、Offline、Received、Sent のどれか。
type Event any

// State は、接続の状況。
type State int

const (
	Waiting    State = iota // 再接続を待っている
	Connecting              // つないでいる
	Connected               // つながっている
)

type (
	// Status は、接続の状況が変わったことを知らせる。
	Status struct {
		State   State
		Server  string
		Reason  string    // うまくいかなかった理由
		RetryAt time.Time // Waiting のとき、次に試す時刻
	}
	// Online は、名乗りが済んで、話せるようになったことを知らせる。
	Online struct{ Nick string }
	// Offline は、話せる状態だった接続が切れたことを知らせる。Send で頼まれた行のうち、
	// これより前に Sent で知らせていないものは、送っていない。
	Offline struct{ Reason string }
	// Received は、サーバから 1 行届いたことを知らせる。
	Received struct {
		Message Message
		Time    time.Time
	}
	// Sent は、Send で頼まれた行を送ったことを知らせる。
	Sent struct {
		Ref  string
		Time time.Time
	}
)

type outgoing struct {
	line string
	ref  string
}

// Client は、1 つのネットワークとの接続を保つ。切れたら自動でつなぎ直す。
//
// 出来事は emit で順番に知らせる。emit は Run の中から呼ばれるので、emit の先から
// Client のメソッドを呼んでもよい(どのメソッドも待たされない)。
type Client struct {
	cfg  Config
	emit func(Event)
	log  *slog.Logger
	wake chan struct{}

	mu         sync.Mutex
	online     bool
	queue      []outgoing
	joins      []Channel
	manualNick string // 利用者が変えようとしている nick
	quit       bool
	quitReason string

	// ここから下は Run だけが使う
	wanted   string // 名乗りたい nick
	nickLen  int
	ctcpAt   time.Time
	accepted string // 前に受け付けてもらえたアドレス
}

// NewClient は、Client を作る。Run を呼ぶとつなぎ始める。
func NewClient(cfg Config, emit func(Event)) *Client {
	if cfg.Dial == nil {
		cfg.Dial = (&net.Dialer{}).DialContext
		if cfg.Lookup == nil {
			cfg.Lookup = net.DefaultResolver.LookupHost
		}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &Client{cfg: cfg, emit: emit, log: cfg.Logger, wake: make(chan struct{}, 1), wanted: cfg.Nick, nickLen: defaultNickLen}
}

// Send は、行を順番待ちに入れる。続けて送りすぎないように間隔をあけて送る。
// つながっていなければ、何もせずに false を返す。ref が空でなければ、送ったときに Sent で知らせる。
func (c *Client) Send(line, ref string) bool {
	return c.whenOnline(func() { c.queue = append(c.queue, outgoing{line, ref}) })
}

// Join は、チャンネルに参加する。多いときは分けて送る。
func (c *Client) Join(channels ...Channel) bool {
	return c.whenOnline(func() { c.joins = append(c.joins, channels...) })
}

// ChangeNick は、利用者の指示で nick を変える。成功すると、それが名乗りたい nick になる。
func (c *Client) ChangeNick(nick string) bool {
	return c.whenOnline(func() {
		c.manualNick = nick
		c.queue = append(c.queue, outgoing{line: Line("NICK", nick)})
	})
}

// Quit は、QUIT を送って接続を終える。Run が戻る。
func (c *Client) Quit(reason string) {
	c.mu.Lock()
	c.quit, c.quitReason = true, reason
	c.mu.Unlock()
	c.signal()
}

func (c *Client) whenOnline(add func()) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.online || c.quit {
		return false
	}
	add()
	c.signal()
	return true
}

func (c *Client) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Client) quitting() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.quit
}

// Run は、Quit が呼ばれるか ctx が終わるまで、接続を保つ。
func (c *Client) Run(ctx context.Context) {
	fails := 0
	for round := 0; !c.quitting(); round++ {
		lasted, reason := c.tryServers(ctx, round)
		if ctx.Err() != nil || c.quitting() {
			return
		}
		if lasted >= stableAfter {
			fails = 0
		}
		wait := retryWaits[min(fails, len(retryWaits)-1)]
		fails++
		c.log.Info("再接続を待つ", "秒", wait.Seconds(), "理由", reason)
		c.emit(Status{State: Waiting, Reason: reason, RetryAt: time.Now().Add(wait)})
		if !c.sleep(ctx, wait) {
			return
		}
	}
}

// sleep は、終わる指示があれば false を返す。
func (c *Client) sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for !c.quitting() {
		select {
		case <-timer.C:
			return true
		case <-c.wake:
		case <-ctx.Done():
			return false
		}
	}
	return false
}

// tryServers は、接続先の候補を順に試す。話せるようになったら、切れるまで戻らない。
func (c *Client) tryServers(ctx context.Context, round int) (lasted time.Duration, reason string) {
	reached := false // 1 つでも、サーバまで届いたか
	failed := func(log *slog.Logger, err error) {
		log.Warn("接続できない", "理由", describe(err))
		if !unreached(err) || !reached { // 届いた先で断られた理由があれば、届かなかった理由より優先して知らせる
			reason, reached = describe(err), !unreached(err)
		}
	}
	for _, server := range c.cfg.Servers {
		c.emit(Status{State: Connecting, Server: server})
		addresses, err := c.addresses(ctx, server)
		if ctx.Err() != nil || c.quitting() {
			return 0, ""
		}
		if err != nil {
			failed(c.log.With("接続先", server), err)
		}
		// 返事の遅いサーバもあるので、ほかに試す先がないときは長めに待つ
		patience := answerWait
		if len(c.cfg.Servers) == 1 && len(addresses) == 1 || round > 0 {
			patience = registerWait
		}
		for _, address := range addresses {
			log := c.log.With("接続先", server, "アドレス", address)
			log.Info("接続する")
			s, err := c.open(ctx, server, address, patience, log)
			if err == nil {
				err = s.run(ctx)
				c.closeSession(s, err)
				if s.online {
					c.accepted = address
					return time.Since(s.onlineAt), describe(err)
				}
			}
			if ctx.Err() != nil || c.quitting() {
				return 0, ""
			}
			failed(log, err)
		}
	}
	return 0, reason
}

// addresses は、接続先の名前を引いて、試す順に並べる。前に受け付けてもらえたアドレスがあれば、そこから試す。
// つながっても受け付けてくれないサーバがあるので、net.Dialer のように、つながった 1 つで決めてはいけない。
func (c *Client) addresses(ctx context.Context, server string) ([]string, error) {
	if c.cfg.Lookup == nil {
		return []string{server}, nil
	}
	host, port, err := net.SplitHostPort(server)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, answerWait)
	defer cancel()
	ips, err := c.cfg.Lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	list := make([]string, len(ips))
	for i, ip := range ips {
		list[i] = net.JoinHostPort(ip, port)
	}
	if i := slices.Index(list, c.accepted); i > 0 {
		list[0], list[i] = list[i], list[0]
	}
	return list, nil
}

func (c *Client) open(ctx context.Context, server, address string, patience time.Duration, log *slog.Logger) (*session, error) {
	dialCtx, cancel := context.WithTimeout(ctx, answerWait)
	defer cancel()
	conn, err := c.cfg.Dial(dialCtx, "tcp", address)
	if err != nil {
		return nil, err
	}
	if c.cfg.TLS {
		host, _, _ := net.SplitHostPort(server)
		secure := tls.Client(conn, &tls.Config{ServerName: host, InsecureSkipVerify: !c.cfg.VerifyTLS, RootCAs: c.cfg.RootCAs})
		if err := secure.HandshakeContext(dialCtx); err != nil {
			conn.Close()
			return nil, err
		}
		conn = secure
	}
	log.Info("受け付けを待つ")
	now := time.Now()
	return &session{
		c: c, conn: conn, server: server, log: log,
		lastReceived: now, answerBy: now.Add(patience), registerBy: now.Add(registerWait),
	}, nil
}

// closeSession は、接続を閉じる。送れなかった行は、つなぎ直した後には送らない。
func (c *Client) closeSession(s *session, err error) {
	s.conn.Close()
	c.mu.Lock()
	c.online, c.queue, c.joins, c.manualNick = false, nil, nil, ""
	c.mu.Unlock()
	if s.online {
		s.log.Info("切断", "理由", describe(err))
		c.emit(Offline{Reason: describe(err)})
	}
}

// session は、1 回の接続。
type session struct {
	c      *Client
	conn   net.Conn
	server string
	log    *slog.Logger

	nick     string // いまの nick(名乗りの途中では、試している nick)
	tries    int
	welcomed time.Time // 001 が届いた時刻
	online   bool
	onlineAt time.Time

	lastReceived time.Time
	answered     bool      // 何か 1 行でも届いたか
	answerBy     time.Time // それまでに何も届かなければ、あきらめる
	registerBy   time.Time
	pingedAt     time.Time // PING を送り、返事を待っている
	nickAt       time.Time // 次に nick を戻してみる時刻
	autoNick     bool      // 自動で送った NICK の返事を待っている
	sendAt       time.Time // 送信の間隔の計算に使う(GCRA)
	joinAt       time.Time
	quitBy       time.Time
	serverError  string // サーバが ERROR で知らせてきた理由
	notice       string // 受け付けを待つ間に、最後に届いた知らせ
}

var errQuit = errors.New("終了")

// problem は、そのまま利用者に見せる理由。
type problem string

func (p problem) Error() string { return string(p) }

func (s *session) run(ctx context.Context) error {
	lines := make(chan []byte)
	failed := make(chan error, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() { failed <- readLines(s.conn, lines, stop) }()

	s.nick = s.c.wanted
	if s.c.cfg.Password != "" {
		if err := s.write(Line("PASS", s.c.cfg.Password)); err != nil {
			return err
		}
	}
	if err := s.write(Line("NICK", s.nick)); err != nil {
		return err
	}
	if err := s.write(Line("USER", s.c.cfg.User, "0", "*", s.c.cfg.Name)); err != nil {
		return err
	}

	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		now := time.Now()
		next, err := s.tick(now)
		if err != nil {
			return err
		}
		timer.Reset(next.Sub(now))
		select {
		case line := <-lines:
			if err := s.receive(line); err != nil {
				return err
			}
		case err := <-failed:
			if !s.quitBy.IsZero() {
				return errQuit
			}
			if s.serverError != "" {
				return problem("サーバに切断されました: " + s.serverError)
			}
			return err
		case <-timer.C:
		case <-s.c.wake:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// readLines は、届いた行を 1 行ずつ渡す。長すぎる行は切り捨てる。
func readLines(conn net.Conn, lines chan<- []byte, stop <-chan struct{}) error {
	r := bufio.NewReaderSize(conn, maxLineLen)
	for {
		line, err := r.ReadSlice('\n')
		cut := errors.Is(err, bufio.ErrBufferFull)
		if err != nil && !cut {
			return err
		}
		if line = []byte(strings.TrimRight(string(line), "\r\n")); len(line) > 0 {
			select {
			case lines <- line:
			case <-stop:
				return nil
			}
		}
		for cut { // 残りを読み捨てる
			_, err := r.ReadSlice('\n')
			cut = errors.Is(err, bufio.ErrBufferFull)
			if err != nil && !cut {
				return err
			}
		}
	}
}

func (s *session) write(line string) error {
	s.conn.SetWriteDeadline(time.Now().Add(writeWait))
	_, err := s.conn.Write(append(s.c.cfg.Charset.Encode(line), "\r\n"...))
	return err
}

// tick は、時刻の来た処理を行い、次に処理が要る時刻を返す。
func (s *session) tick(now time.Time) (next time.Time, err error) {
	next = now.Add(time.Hour)
	// due は、at が来ていれば true を返す。まだなら、次の時刻の候補に入れる。
	due := func(at time.Time) bool {
		if !now.Before(at) {
			return true
		}
		if at.Before(next) {
			next = at
		}
		return false
	}

	c := s.c
	c.mu.Lock()
	quit, reason := c.quit, c.quitReason
	c.mu.Unlock()
	if quit {
		if s.quitBy.IsZero() {
			if err := s.write(Line("QUIT", reason)); err != nil {
				return next, errQuit
			}
			s.quitBy = now.Add(quitWait)
		}
		if due(s.quitBy) {
			return next, errQuit
		}
		return next, nil
	}

	if s.welcomed.IsZero() {
		if !s.answered && due(s.answerBy) {
			return next, problem("応答がありません")
		}
		if due(s.registerBy) {
			return next, problem("つながりましたが、受け付けてもらえません: " + s.notice)
		}
		return next, nil
	}
	if !s.online && due(s.welcomed.Add(motdWait)) {
		s.goOnline(now)
	}

	if s.pingedAt.IsZero() {
		if due(s.lastReceived.Add(pingAfter)) {
			if err := s.write(Line("PING", "webirc")); err != nil {
				return next, err
			}
			s.pingedAt = now
		}
	}
	if !s.pingedAt.IsZero() && due(s.pingedAt.Add(pongWait)) {
		return next, problem("応答がなくなりました")
	}
	if !s.online {
		return next, nil
	}

	if !SameNick(s.nick, c.wanted) && due(s.nickAt) {
		if err := s.regainNick(now); err != nil {
			return next, err
		}
		due(s.nickAt)
	}
	if err := s.flushJoins(now, due); err != nil {
		return next, err
	}
	return next, s.flushQueue(now, due)
}

func (s *session) flushJoins(now time.Time, due func(time.Time) bool) error {
	c := s.c
	c.mu.Lock()
	var batch []Channel
	if len(c.joins) > 0 && due(s.joinAt) {
		n := min(len(c.joins), joinsAtOnce)
		batch, c.joins = c.joins[:n], c.joins[n:]
		s.joinAt = now.Add(joinInterval)
		if len(c.joins) > 0 {
			due(s.joinAt)
		}
	}
	c.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	return s.write(joinLine(batch))
}

// joinLine は、キーのあるチャンネルを先に並べる(IRC の決まりで、キーは前から順に対応する)。
func joinLine(channels []Channel) string {
	var names, plain, keys []string
	for _, ch := range channels {
		if ch.Key != "" {
			names, keys = append(names, ch.Name), append(keys, ch.Key)
		} else {
			plain = append(plain, ch.Name)
		}
	}
	params := []string{strings.Join(append(names, plain...), ",")}
	if len(keys) > 0 {
		params = append(params, strings.Join(keys, ","))
	}
	return Line("JOIN", params...)
}

// flushQueue は、続けて 5 件まではすぐ送り、その後は間隔をあけて 1 件ずつ送る。
func (s *session) flushQueue(now time.Time, due func(time.Time) bool) error {
	c, interval := s.c, s.c.cfg.SendInterval
	for {
		c.mu.Lock()
		if len(c.queue) == 0 || !due(s.sendAt.Add(-(sendBurst-1)*interval)) {
			c.mu.Unlock()
			return nil
		}
		o := c.queue[0]
		c.mu.Unlock()

		// 書き込みに失敗したら、この行も「送れなかった」に含める。成功してから取り除く
		if err := s.write(o.line); err != nil {
			return err
		}
		c.mu.Lock()
		c.queue = c.queue[1:]
		c.mu.Unlock()
		if s.sendAt.Before(now) {
			s.sendAt = now
		}
		s.sendAt = s.sendAt.Add(interval)
		if o.ref != "" {
			c.emit(Sent{Ref: o.ref, Time: time.Now()})
		}
	}
}

func (s *session) goOnline(now time.Time) {
	s.online, s.onlineAt, s.nickAt = true, now, now.Add(nickInterval)
	s.c.mu.Lock()
	s.c.online = true
	s.c.mu.Unlock()
	s.log.Info("接続した", "nick", s.nick)
	s.c.emit(Status{State: Connected, Server: s.server})
	s.c.emit(Online{Nick: s.nick})
}

func (s *session) regainNick(now time.Time) error {
	s.autoNick = true
	s.nickAt = now.Add(nickInterval)
	return s.write(Line("NICK", s.c.wanted))
}

func (s *session) receive(raw []byte) error {
	now := time.Now()
	s.lastReceived, s.answered, s.pingedAt = now, true, time.Time{}
	m, ok := Parse(s.c.cfg.Charset.Decode(raw))
	if !ok {
		return nil
	}
	switch m.Command {
	case "PING":
		return s.write(Line("PONG", m.Params...))
	case "PONG":
		return nil
	case "ERROR": // この後に切られる
		s.serverError = m.Last()
		if s.welcomed.IsZero() && s.quitBy.IsZero() { // 断ってから、切るのを遅らせるサーバもある。待たずに理由を知らせる
			return problem("サーバに切断されました: " + s.serverError)
		}
		return nil
	}
	if s.welcomed.IsZero() {
		return s.register(m, now)
	}

	switch m.Command {
	case "005":
		if n, err := strconv.Atoi(ParseISupport(m)["NICKLEN"]); err == nil && n > 0 {
			s.c.nickLen = n
		}
	case "376", "422":
		if !s.online {
			s.goOnline(now)
		}
	case "432", "433", "436", "437", "438":
		if s.autoNick { // 自動で試しただけなので、使用中でも知らせない
			s.autoNick = false
			return nil
		}
		s.c.mu.Lock()
		s.c.manualNick = ""
		s.c.mu.Unlock()
	case "NICK":
		if err := s.nickChanged(m, now); err != nil {
			return err
		}
	case "QUIT":
		if SameNick(m.Nick, s.c.wanted) && !SameNick(m.Nick, s.nick) {
			if err := s.regainNick(now); err != nil {
				return err
			}
		}
	case "PRIVMSG":
		s.replyVersion(m, now)
	}
	s.c.emit(Received{Message: m, Time: now})
	return nil
}

func (s *session) nickChanged(m Message, now time.Time) error {
	c := s.c
	switch {
	case SameNick(m.Nick, s.nick):
		s.nick, s.autoNick = m.Param(0), false
		c.mu.Lock()
		if SameNick(c.manualNick, s.nick) {
			c.wanted, c.manualNick = s.nick, "" // 自分で変えた nick を、元に戻さない
		}
		c.mu.Unlock()
	case SameNick(m.Nick, c.wanted): // 名乗りたい nick の人が、別の nick に変えた
		return s.regainNick(now)
	}
	return nil
}

// register は、名乗りが受け付けられるまでの行を処理する。
func (s *session) register(m Message, now time.Time) error {
	c := s.c
	switch m.Command {
	case "001":
		s.welcomed, s.nick = now, m.Param(0)
		c.emit(Received{Message: m, Time: now})
	case "432", "433", "436", "437":
		if s.tries++; s.tries > maxNickTries {
			return problem("使える nick が見つかりません")
		}
		// サーバの上限で切り詰められていたら、その長さに合わせる
		if used := m.Param(1); m.Command == "433" && used != "" && len(used) < len(s.nick) && strings.HasPrefix(s.nick, used) {
			c.nickLen = len(used)
		} else if m.Command == "432" {
			c.nickLen = max(len(s.nick)-1, 1)
		}
		s.nick = nextNick(s.nick, c.nickLen)
		return s.write(Line("NICK", s.nick))
	case "464":
		return problem("サーバパスワードが違います")
	case "465":
		return problem("サーバに接続を禁止されています: " + m.Last())
	default:
		s.notice = m.Last()
		c.emit(Received{Message: m, Time: now})
	}
	return nil
}

// nextNick は、使用中だった nick の代わりを作る。末尾に _ を足し、長さの上限に届いたら後ろから _ に置き換える。
func nextNick(nick string, limit int) string {
	if len(nick) < limit {
		return nick + "_"
	}
	nick = nick[:limit]
	for i := len(nick) - 1; i > 0; i-- {
		if nick[i] != '_' {
			return nick[:i] + "_" + nick[i+1:]
		}
	}
	return nick[:len(nick)-1] + strconv.Itoa(rand.IntN(10))
}

// replyVersion は、CTCP VERSION に答える。続けて何度も聞かれても、3 秒に 1 回しか答えない。
func (s *session) replyVersion(m Message, now time.Time) {
	if !strings.EqualFold(strings.Trim(m.Last(), "\x01 "), "VERSION") || !strings.HasPrefix(m.Last(), "\x01") || m.Nick == "" {
		return
	}
	if now.Before(s.c.ctcpAt) {
		return
	}
	s.c.ctcpAt = now.Add(ctcpInterval)
	s.c.Send(Line("NOTICE", m.Nick, "\x01VERSION "+s.c.cfg.Version+"\x01"), "")
}

// SameNick は、nick が同じかを調べる(大文字と小文字は区別しない)。
func SameNick(a, b string) bool { return strings.EqualFold(a, b) }

// unreached は、サーバまで届かなかった失敗かどうか。
func unreached(err error) bool {
	var (
		dial *net.OpError
		dns  *net.DNSError
	)
	return errors.As(err, &dns) || errors.As(err, &dial) && dial.Op == "dial"
}

// describe は、切断や失敗の理由を、利用者に見せる言葉にする。
func describe(err error) string {
	if p, ok := errors.AsType[problem](err); ok {
		return string(p)
	}
	var (
		dns   *net.DNSError
		cert  *tls.CertificateVerificationError
		plain tls.RecordHeaderError
		slow  net.Error
	)
	switch {
	case err == nil, errors.Is(err, errQuit), errors.Is(err, context.Canceled):
		return ""
	case errors.As(err, &dns):
		return "ホスト名が見つかりません: " + dns.Name
	case errors.Is(err, syscall.ECONNREFUSED):
		return "接続を拒否されました"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "接続先に届きません"
	case errors.As(err, &cert):
		return "サーバの証明書を確認できません: " + certProblem(cert.Err)
	case errors.As(err, &plain):
		return "TLS に対応していないポートです"
	case errors.As(err, &slow) && slow.Timeout(), errors.Is(err, context.DeadlineExceeded):
		return "応答がありません"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrClosedPipe), errors.Is(err, syscall.ECONNRESET):
		return "サーバから切断されました"
	}
	return err.Error()
}

func certProblem(err error) string {
	var (
		unknown x509.UnknownAuthorityError
		name    x509.HostnameError
		invalid x509.CertificateInvalidError
	)
	switch {
	case errors.As(err, &unknown):
		return "発行元を信頼できません(自己署名なら tls_verify: false が必要です)"
	case errors.As(err, &name):
		return "ホスト名が証明書と一致しません"
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return "有効期限が切れています"
	}
	return fmt.Sprint(err)
}
