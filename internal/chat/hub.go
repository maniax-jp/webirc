// Package chat は、会話、参加者、未読、キーワードの状態を持ち、IRC と画面の間を取り持つ。
//
// 状態を書き換えるのは Hub.Run の 1 本の処理だけ。IRC の受信も画面の操作も、ここに順番に渡す。
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/store"
	"github.com/maniax-jp/webirc/internal/textlog"
)

// Options は、Hub の作り方。
type Options struct {
	Config  *config.Config
	Store   *store.Store
	Version string
	Logger  *slog.Logger
	Dial    func(ctx context.Context, network, address string) (net.Conn, error) // 省くと普通につなぐ
	Title   func(ctx context.Context, url string) (string, error)                // ページのタイトルを調べる。省くと投稿しない
	Text    *textlog.Log                                                         // 日別のテキストログ。省くと書かない
}

// Hub は、すべての会話の状態を持つ。
type Hub struct {
	store   *store.Store
	log     *slog.Logger
	version string
	dial    func(ctx context.Context, network, address string) (net.Conn, error)
	title   func(ctx context.Context, url string) (string, error)
	text    *textlog.Log

	onNotify func(Notification)

	actions mailbox
	closed  chan struct{}  // Run が終わると閉じる
	clients sync.WaitGroup // 接続と、裏で調べているもの
	working context.Context
	stop    context.CancelFunc // 裏で調べているものをやめる

	// ここから下は、Run の処理の中だけで使う
	cfg        *config.Config
	networks   []*network
	convs      map[int64]*conversation
	subs       map[*Subscription]bool
	settings   Settings
	renumbered int64            // 発言の番号が変わった時刻
	sends      map[string]*send // 送っている途中の発言。画面が付けた識別子で引く
	titles     int              // 調べている途中か、投稿を待っているタイトルの数
	notices    int              // 自動処理で送った文の数。送るときの識別子に使う

	textFailed map[string]bool // テキストログを書けなかったところ
	unseen     []string        // 画面が 1 つもつながっていないときに起きた異常。次につないだ画面に見せる
}

// maxUnseen は、後で見せるために取っておく異常の数。
const maxUnseen = 10

// farewell は、終わるときに、ほかの人に見える言葉。
const farewell = "終了します"

// recentSpeech は、起動したときに、最近話した人を調べる発言の数。
const recentSpeech = 300

// ErrClosed は、終了の処理に入っていて、操作を受け付けられないことを示す。
var ErrClosed = errors.New("サーバを終了しています")

// New は、保存してある会話と設定を読み込んで、Hub を作る。
func New(o Options) (*Hub, error) {
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	h := &Hub{
		store: o.Store, log: o.Logger, version: o.Version, dial: o.Dial, title: o.Title, text: o.Text,
		actions: mailbox{ready: make(chan struct{}, 1)}, closed: make(chan struct{}),
		cfg: o.Config, convs: map[int64]*conversation{}, subs: map[*Subscription]bool{}, sends: map[string]*send{},
		textFailed: map[string]bool{},
	}
	h.working, h.stop = context.WithCancel(context.Background())
	if err := h.settings.load(h.store); err != nil {
		return nil, err
	}
	var err error
	if h.renumbered, err = h.store.Renumbered(); err != nil {
		return nil, err
	}
	saved, err := h.store.Conversations()
	if err != nil {
		return nil, err
	}
	for _, c := range saved {
		conv := &conversation{Conversation: c}
		if conv.last, err = h.store.LastSpeech(c.ID); err != nil {
			return nil, err
		}
		if conv.unread, conv.highlight, err = h.store.Unread(c.ID, c.Kind, c.ReadID); err != nil {
			return nil, err
		}
		if conv.spoke, err = h.store.Speakers(c.ID, recentSpeech); err != nil {
			return nil, err
		}
		h.convs[c.ID] = conv
	}
	for _, cfg := range o.Config.Networks {
		h.addNetwork(cfg)
	}
	return h, h.arrange()
}

// Run は、IRC につなぎ、ctx が終わるまで動く。終わるときは、すべてのネットワークに QUIT を送る。
func (h *Hub) Run(ctx context.Context) {
	defer close(h.closed)
	for _, n := range h.networks {
		n.start()
	}
	for ctx.Err() == nil {
		select {
		case <-h.actions.ready:
			h.actions.run()
		case <-ctx.Done():
		}
	}
	h.stop()
	for _, n := range h.networks {
		n.client.Quit(farewell)
	}
	done := make(chan struct{})
	go func() { h.clients.Wait(); close(done) }()
	for { // 接続が終わるまでの出来事も受け取る
		select {
		case <-h.actions.ready:
			h.actions.run()
		case <-done:
			h.actions.run()
			for s := range h.subs {
				h.unsubscribe(s)
			}
			return
		}
	}
}

// post は、f を順番に実行させる。終わるのは待たない。
func (h *Hub) post(f func()) { h.actions.add(f) }

// do は、f を順番に実行させ、終わるまで待つ。
func (h *Hub) do(f func()) error {
	done := make(chan struct{})
	h.post(func() { f(); close(done) })
	select {
	case <-done:
		return nil
	case <-h.closed:
		return ErrClosed
	}
}

// mailbox は、順番に実行する処理の列。溜まる数に上限はない。上限があると、保存に時間がかかったときに
// IRC の受け取りまで待たせることになり、読み取りが遅いとみなしたサーバに切られてしまう。
type mailbox struct {
	mu    sync.Mutex
	list  []func()
	ready chan struct{} // 溜まっていることを知らせる。容量は 1
}

func (q *mailbox) add(f func()) {
	q.mu.Lock()
	q.list = append(q.list, f)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// run は、溜まっている分を実行する。
func (q *mailbox) run() {
	q.mu.Lock()
	list := q.list
	q.list = nil
	q.mu.Unlock()
	for _, f := range list {
		f()
	}
}

func (h *Hub) addNetwork(cfg *config.Network) *network {
	n := &network{hub: h, cfg: cfg, nick: cfg.Nick, features: defaultFeatures(), state: irc.Waiting}
	h.networks = append(h.networks, n)
	for _, c := range h.convs {
		if c.Network == cfg.Name {
			c.net = n
		}
	}
	return n
}

// arrange は、設定ファイルのチャンネルの会話を用意し、並び順を振る。
func (h *Hub) arrange() error {
	for _, c := range h.convs {
		c.order = 1 << 30
	}
	order := 0
	for _, n := range h.networks {
		for _, ch := range n.cfg.AutoJoin() {
			c := n.find(ch.Name)
			if c == nil {
				var err error
				if c, err = h.create(n, store.ChannelConv, ch.Name); err != nil {
					return err
				}
			}
			c.order = order
			order++
		}
	}
	return nil
}

// create は、会話を作って保存する。
func (h *Hub) create(n *network, kind store.ConvKind, name string) (*conversation, error) {
	c := &conversation{
		Conversation: store.Conversation{Network: n.cfg.Name, Name: name, Kind: kind, Open: true},
		net:          n, order: 1 << 30,
	}
	if err := h.store.SaveConversation(&c.Conversation); err != nil {
		return nil, err
	}
	h.convs[c.ID] = c
	return c, nil
}

// save は、会話の情報を保存する。失敗しても動き続け、画面と記録で知らせる。
func (h *Hub) save(c *conversation) {
	if err := h.store.SaveConversation(&c.Conversation); err != nil {
		h.alert("会話の情報を保存できません", err)
	}
}

// alert は、利用者が知るべき異常を、記録と画面に出す。
func (h *Hub) alert(what string, err error) {
	h.log.Error(what, "理由", err)
	h.show(what + ": " + err.Error())
}

// Alert は、Hub の外で起きた異常を、記録と画面に出す。
func (h *Hub) Alert(what string, err error) { h.post(func() { h.alert(what, err) }) }

// tell は、異常ではないが、利用者が知っておくべきことを、記録と画面に出す。
func (h *Hub) tell(what string) {
	h.log.Warn(what)
	h.show(what)
}

func (h *Hub) show(text string) {
	if len(h.subs) > 0 {
		h.broadcast("alert", map[string]string{"text": text})
	} else if len(h.unseen) < maxUnseen && !slices.Contains(h.unseen, text) {
		h.unseen = append(h.unseen, text)
	}
}

// record は、発言や出来事を保存し、画面に知らせる。
func (h *Hub) record(c *conversation, m store.Message, at time.Time) *store.Message {
	m.Conv, m.Time = c.ID, at.UnixMilli()
	if m.Kind == store.Privmsg && !m.Self {
		m.Highlight = h.settings.matches(m.Body)
	}
	if err := h.store.AddMessage(&m); err != nil {
		h.alert("発言を保存できません", err)
		return nil
	}
	if store.CountsAsUnread(&m, c.Kind) {
		c.unread++
		if m.Highlight {
			c.highlight++
		}
	}
	if m.Kind.IsSpeech() {
		c.last = &m
		if c.spoke == nil {
			c.spoke = map[string]int64{}
		}
		c.spoke[strings.ToLower(m.Nick)] = m.ID
		if !c.Open && !c.leaving && !m.Self { // 閉じた 1 対 1 に、また届いた
			c.Open = true
			h.save(c)
		}
	}
	return &m
}

// announce は、保存した発言を画面に知らせる。
func (h *Hub) announce(c *conversation, m *store.Message, extra messageExtra) {
	if m != nil {
		h.broadcast("message", MessageEvent{Message: *m, Unread: c.unread, Highlight: c.highlight, messageExtra: extra})
	}
}

// add は、発言や出来事を保存して、画面に知らせる。
func (h *Hub) add(c *conversation, m store.Message, at time.Time) {
	opened := c.Open
	saved := h.record(c, m, at)
	if c.Open != opened {
		h.update(c)
	}
	h.announce(c, saved, messageExtra{})
	h.notify(c, saved)
}

// Event は、画面に知らせる出来事。Data は JSON。
type Event struct {
	Name string
	Data []byte
}

// Subscription は、出来事を受け取る口。使い終わったら Close を呼ぶ。
type Subscription struct {
	// Events は、受け取りが遅れすぎるか、Hub が終わると閉じる。
	Events chan Event

	hub *Hub
}

const subscriptionBuffer = 4096

// Subscribe は、いまの状態と、それより後の出来事を受け取る口を返す。
func (h *Hub) Subscribe() (*Subscription, Snapshot, error) {
	s := &Subscription{Events: make(chan Event, subscriptionBuffer), hub: h}
	var snapshot Snapshot
	err := h.do(func() {
		h.subs[s] = true
		snapshot = h.snapshot()
		for _, text := range h.unseen {
			h.show(text)
		}
		h.unseen = nil
	})
	return s, snapshot, err
}

// Snapshot は、いまの状態を返す。
func (h *Hub) Snapshot() (Snapshot, error) {
	var snapshot Snapshot
	err := h.do(func() { snapshot = h.snapshot() })
	return snapshot, err
}

// Close は、受け取りをやめる。
func (s *Subscription) Close() { s.hub.post(func() { s.hub.unsubscribe(s) }) }

func (h *Hub) unsubscribe(s *Subscription) {
	if h.subs[s] {
		delete(h.subs, s)
		close(s.Events)
	}
}

func (h *Hub) broadcast(name string, value any) {
	if len(h.subs) == 0 {
		return
	}
	data, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("%s を JSON にできない: %v", name, err)) // 型の作り方の間違いでだけ起きる
	}
	for s := range h.subs {
		select {
		case s.Events <- Event{name, data}:
		default:
			// 受け取りが止まった画面のために、ほかを待たせない。画面はつなぎ直して、抜けた分を取り直す
			h.unsubscribe(s)
		}
	}
}

// Settings は、画面で変える設定。
type Settings struct {
	Keywords  []string `json:"keywords"`
	Stopwords []string `json:"stopwords"`
	Order     string   `json:"order"` // 会話の並べ方。recent(未読・新着順)か fixed(設定ファイルの順)
}

const settingsName = "settings"

func (s *Settings) load(db *store.Store) error {
	*s = Settings{Order: "recent"}
	_, err := db.Setting(settingsName, s)
	s.clean()
	return err
}

// clean は、空の語と重複を除く。
func (s *Settings) clean() {
	tidy := func(words []string) []string {
		list := []string{}
		for _, w := range words {
			if w = strings.TrimSpace(w); w != "" && !slices.Contains(list, w) {
				list = append(list, w)
			}
		}
		return list
	}
	s.Keywords, s.Stopwords = tidy(s.Keywords), tidy(s.Stopwords)
	if s.Order != "fixed" {
		s.Order = "recent"
	}
}

// matches は、キーワードを含み、除外語を 1 つも含まない発言かを調べる。大文字と小文字は区別しない。
func (s *Settings) matches(body string) bool {
	body = strings.ToLower(irc.StripFormat(body))
	contains := func(word string) bool { return strings.Contains(body, strings.ToLower(word)) }
	return slices.ContainsFunc(s.Keywords, contains) && !slices.ContainsFunc(s.Stopwords, contains)
}

// SettingsChange は、画面で変える設定のうち、変える項目。nil の項目は変えない。
type SettingsChange struct {
	Keywords  *[]string `json:"keywords"`
	Stopwords *[]string `json:"stopwords"`
	Order     *string   `json:"order"`
}

// ChangeSettings は、画面で変える設定を変えて保存する。
func (h *Hub) ChangeSettings(change SettingsChange) (Settings, error) {
	var s Settings
	var err error
	if doErr := h.do(func() {
		s = h.settings
		if change.Keywords != nil {
			s.Keywords = *change.Keywords
		}
		if change.Stopwords != nil {
			s.Stopwords = *change.Stopwords
		}
		if change.Order != nil {
			s.Order = *change.Order
		}
		s.clean()
		if err = h.store.SaveSetting(settingsName, s); err == nil {
			h.settings = s
			h.broadcast("settings", s)
		}
	}); doErr != nil {
		return s, doErr
	}
	return s, err
}
