package chat

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/store"
)

// conversation は、チャンネルか 1 対 1 の会話。
type conversation struct {
	store.Conversation
	net   *network // 設定ファイルから消えたネットワークの会話では nil
	order int      // 設定ファイルに書いた順

	joined    bool
	entering  bool         // 参加してから、参加者の一覧がそろうまでの間
	leaving   bool         // 退出の操作をして、サーバの返事を待っている
	returning *irc.Channel // 退出の返事を待つ間に、また参加するように頼まれた。退出できたら入り直す
	unwanted  bool         // 参加していない間に閉じた。待っていた参加の返事が後から来たら、すぐに退出する
	problem   string       // 参加できない理由

	regain      *regain   // オペ権限を取り戻している途中
	regainAfter time.Time // これより前は、取り戻そうとしない

	topic   string
	topicBy string
	topicAt time.Time

	members map[string]*member // そろえた nick → 参加者
	names   map[string]*member // 参加者の一覧(353)を受け取っている途中
	spoke   map[string]int64   // 小文字の nick → 最後の発言の番号。nick の補完の順に使う

	unread    int
	highlight int
	last      *store.Message // 最後の発言。一覧に出す
}

// member は、チャンネルの参加者。
type member struct {
	nick    string
	symbols string // 権限の記号。強い順(例: @+)
}

func (c *conversation) isChannel() bool { return c.Kind == store.ChannelConv }

// listed は、画面の一覧に出すかを返す。
func (c *conversation) listed() bool {
	return c.net != nil && c.Open && c.Kind != store.ServerConv
}

func (c *conversation) member(nick string) *member {
	return c.members[c.net.features.fold(nick)]
}

func (c *conversation) addMember(nick, symbols string) {
	if c.members == nil {
		c.members = map[string]*member{}
	}
	c.members[c.net.features.fold(nick)] = &member{nick: nick, symbols: symbols}
}

func (c *conversation) removeMember(nick string) bool {
	key := c.net.features.fold(nick)
	_, ok := c.members[key]
	delete(c.members, key)
	return ok
}

// leave は、チャンネルにいない状態にする。
func (c *conversation) leave() {
	c.joined, c.entering, c.leaving, c.returning = false, false, false, nil
	c.members, c.names = nil, nil
	c.topic, c.topicBy, c.topicAt = "", "", time.Time{}
}

// Member は、画面に出す参加者。
type Member struct {
	Nick    string `json:"nick"`
	Symbols string `json:"symbols"` // 権限の記号(例: @)
	Spoke   int64  `json:"spoke"`   // 最後の発言の番号
}

// memberList は、参加者を、権限の強い順、名前の順に並べて返す。
func (c *conversation) memberList() []Member {
	list := make([]Member, 0, len(c.members))
	for _, m := range c.members {
		list = append(list, Member{Nick: m.nick, Symbols: m.symbols, Spoke: c.spoke[strings.ToLower(m.nick)]})
	}
	rank := func(m Member) int {
		if m.Symbols == "" {
			return len(c.net.features.prefixSymbols)
		}
		return strings.IndexByte(c.net.features.prefixSymbols, m.Symbols[0])
	}
	slices.SortFunc(list, func(a, b Member) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(strings.ToLower(a.Nick), strings.ToLower(b.Nick)))
	})
	return list
}

// Conversation は、画面に出す会話の状態。
type Conversation struct {
	ID        int64          `json:"id"`
	Network   string         `json:"network"`
	Name      string         `json:"name"`
	Kind      string         `json:"kind"` // channel、query、server
	Joined    bool           `json:"joined"`
	Problem   string         `json:"problem,omitempty"`
	Topic     string         `json:"topic,omitempty"`
	TopicBy   string         `json:"topicBy,omitempty"`
	TopicAt   int64          `json:"topicAt,omitempty"`
	Members   int            `json:"members"`
	Unread    int            `json:"unread"`
	Highlight int            `json:"highlight"`
	ReadID    int64          `json:"readId"`
	Notify    string         `json:"notify"` // all、keyword、none
	Order     int            `json:"order"`
	Last      *store.Message `json:"last,omitempty"`
}

var kindNames = map[store.ConvKind]string{
	store.ChannelConv: "channel", store.QueryConv: "query", store.ServerConv: "server",
}

func (c *conversation) view() Conversation {
	v := Conversation{
		ID: c.ID, Network: c.Network, Name: c.Name, Kind: kindNames[c.Kind],
		Joined: c.joined, Problem: c.problem, Topic: c.topic, TopicBy: c.topicBy, Members: len(c.members),
		Unread: c.unread, Highlight: c.highlight, ReadID: c.ReadID, Notify: c.notifyLevel(), Order: c.order, Last: c.last,
	}
	if !c.topicAt.IsZero() {
		v.TopicAt = c.topicAt.UnixMilli()
	}
	return v
}

// Find は、会話の状態を返す。一覧に出ていない会話も返す。
func (h *Hub) Find(id int64) (*Conversation, error) {
	var found *Conversation
	if err := h.do(func() {
		if c := h.convs[id]; c != nil {
			v := c.view()
			found = &v
		}
	}); err != nil {
		return nil, err
	}
	if found == nil {
		return nil, errNoConv
	}
	return found, nil
}

// Source は、発言がどの会話のものかを示す。
type Source struct {
	ID      int64  `json:"id"`
	Network string `json:"network"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
}

func (c *conversation) source() Source {
	return Source{ID: c.ID, Network: c.Network, Name: c.Name, Kind: kindNames[c.Kind]}
}

// All は、すべての会話を番号の順に返す。一覧に出ていないものも含む。
func (h *Hub) All() ([]Source, error) {
	list := []Source{}
	err := h.do(func() {
		for _, c := range h.convs {
			list = append(list, c.source())
		}
	})
	slices.SortFunc(list, func(a, b Source) int { return cmp.Compare(a.ID, b.ID) })
	return list, err
}

// Sources は、発言のあった会話を返す。一覧に出ていないものも含む。
func (h *Hub) Sources(list []store.Message) (map[int64]Source, error) {
	sources := map[int64]Source{}
	err := h.do(func() {
		for _, m := range list {
			if c := h.convs[m.Conv]; c != nil {
				sources[m.Conv] = c.source()
			}
		}
	})
	return sources, err
}

// 通知の範囲。
const (
	NotifyAll     = "all"
	NotifyKeyword = "keyword"
	NotifyNone    = "none"
)

func (c *conversation) notifyLevel() string {
	switch {
	case c.Notify != "":
		return c.Notify
	case c.Kind == store.QueryConv:
		return NotifyAll
	}
	return NotifyKeyword
}

// Network は、画面に出すネットワークの状態。
type Network struct {
	Name     string `json:"name"`
	Nick     string `json:"nick"`
	State    string `json:"state"` // connected、connecting、waiting
	Server   string `json:"server,omitempty"`
	Reason   string `json:"reason,omitempty"`   // つながらない理由
	RetryAt  int64  `json:"retryAt,omitempty"`  // 次につなぐ時刻(UNIX 時刻、ミリ秒)
	ServerID int64  `json:"serverId,omitempty"` // サーバからのお知らせの会話の番号
}

// Snapshot は、画面がつないだときに渡す、いまの状態。
type Snapshot struct {
	Networks      []Network      `json:"networks"`
	Conversations []Conversation `json:"conversations"`
	Settings      Settings       `json:"settings"`
	LastID        int64          `json:"lastId"`     // 最後の発言の番号
	Renumbered    int64          `json:"renumbered"` // 発言の番号が変わった時刻。変わったら、画面は、読み込んである発言を捨てる
	Release       string         `json:"release"`    // 動いている webirc の版
}

func (h *Hub) snapshot() Snapshot {
	s := Snapshot{
		Networks: []Network{}, Conversations: []Conversation{}, Settings: h.settings,
		LastID: h.store.LastID(), Renumbered: h.renumbered, Release: h.version,
	}
	for _, n := range h.networks {
		s.Networks = append(s.Networks, n.view())
	}
	for _, c := range h.convs {
		if c.listed() {
			s.Conversations = append(s.Conversations, c.view())
		}
	}
	slices.SortFunc(s.Conversations, func(a, b Conversation) int { return cmp.Compare(a.ID, b.ID) })
	return s
}

// messageExtra は、自分が送った発言にだけ付く情報。
type messageExtra struct {
	ClientID string `json:"clientId,omitempty"` // 画面が付けた送信の識別子
	Rest     string `json:"rest,omitempty"`     // まだ送っていない残り
}

// MessageEvent は、新しい発言を知らせる。
type MessageEvent struct {
	Message   store.Message `json:"message"`
	Unread    int           `json:"unread"` // その会話の未読の数
	Highlight int           `json:"highlight"`
	messageExtra
}

// update は、会話の状態が変わったことを知らせる。
func (h *Hub) update(c *conversation) {
	if c.listed() {
		h.broadcast("conversation", c.view())
	} else {
		h.broadcast("removed", map[string]int64{"id": c.ID})
	}
}

// membersChanged は、参加者が変わったことを知らせる。
func (h *Hub) membersChanged(c *conversation) {
	h.broadcast("members", map[string]int64{"id": c.ID, "members": int64(len(c.members))})
}
