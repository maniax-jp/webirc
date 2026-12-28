package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/maniax-jp/webirc/internal/irc"
)

// Kind は、発言や出来事の種類。
type Kind int

const (
	Privmsg    Kind = iota + 1
	Notice          // NOTICE
	Action          // /me
	Join            // 参加
	Part            // 退出
	Quit            // 切断
	Nick            // 改名。Target に新しい nick が入る
	Mode            // モードの変更
	Topic           // トピックの変更
	Kick            // キック。Target にキックされた人が入る
	Invite          // 招待
	Disconnect      // 自分の接続が切れた
)

var kindNames = map[Kind]string{
	Privmsg: "privmsg", Notice: "notice", Action: "action", Join: "join", Part: "part", Quit: "quit",
	Nick: "nick", Mode: "mode", Topic: "topic", Kick: "kick", Invite: "invite", Disconnect: "disconnect",
}

func (k Kind) String() string { return kindNames[k] }

// MarshalText は、JSON に種類の名前を出す。
func (k Kind) MarshalText() ([]byte, error) { return []byte(k.String()), nil }

// UnmarshalText は、JSON に出した名前を読み戻す。
func (k *Kind) UnmarshalText(text []byte) error {
	for kind, name := range kindNames {
		if name == string(text) {
			*k = kind
			return nil
		}
	}
	return fmt.Errorf("知らない種類です: %s", text)
}

// IsSpeech は、人の発言(入退室などではない)かを返す。
func (k Kind) IsSpeech() bool { return k == Privmsg || k == Notice || k == Action }

const speechKinds = "(1, 2, 3)" // IsSpeech と合わせる

// Message は、1 件の発言か出来事。
type Message struct {
	ID        int64  `json:"id"`
	Conv      int64  `json:"conv"`
	Time      int64  `json:"time"` // UNIX 時刻(ミリ秒)
	Kind      Kind   `json:"kind"`
	Nick      string `json:"nick"`
	Target    string `json:"target,omitempty"`
	Body      string `json:"body"`
	Self      bool   `json:"self,omitempty"`
	Highlight bool   `json:"highlight,omitempty"`
	ClientID  string `json:"-"`
}

// Latest は、いちばん新しい発言から読むときに Before に渡す番号。
const Latest = math.MaxInt64

const messageColumns = "id, conv, time, kind, nick, target, body, self, highlight"

func readMessages(rows *sql.Rows, err error) ([]Message, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.Conv, &m.Time, &m.Kind, &m.Nick, &m.Target, &m.Body, &m.Self, &m.Highlight); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

// AddMessage は、発言を保存し、番号を m.ID に入れる。同時に 1 か所からだけ呼ぶ。
func (s *Store) AddMessage(m *Message) error {
	m.ID = s.nextID
	if err := addMessage(s.insert, m); err != nil {
		return err
	}
	s.nextID++
	return nil
}

func addMessage(insert *sql.Stmt, m *Message) error {
	_, err := insert.Exec(m.ID, m.Conv, m.Time, m.Kind, m.Nick, m.Target, m.Body, searchText(m.Body), m.Self, m.Highlight, m.ClientID)
	return err
}

// LastID は、最後に保存した発言の番号を返す。
func (s *Store) LastID() int64 { return s.nextID - 1 }

// Before は、会話の中で id より前の発言を、古い順に limit 件まで返す。
func (s *Store) Before(ctx context.Context, conv, id int64, limit int) ([]Message, error) {
	list, err := readMessages(s.r.QueryContext(ctx,
		"SELECT "+messageColumns+" FROM messages WHERE conv = ? AND id < ? ORDER BY id DESC LIMIT ?", conv, id, limit))
	slices.Reverse(list)
	return list, err
}

// After は、会話の中で id より後の発言を、古い順に limit 件まで返す。
func (s *Store) After(ctx context.Context, conv, id int64, limit int) ([]Message, error) {
	return readMessages(s.r.QueryContext(ctx,
		"SELECT "+messageColumns+" FROM messages WHERE conv = ? AND id > ? ORDER BY id LIMIT ?", conv, id, limit))
}

// Since は、すべての会話で id より後、last 以前の発言を、古い順に limit 件まで返す。
func (s *Store) Since(ctx context.Context, id, last int64, limit int) ([]Message, error) {
	return readMessages(s.r.QueryContext(ctx,
		"SELECT "+messageColumns+" FROM messages WHERE id > ? AND id <= ? ORDER BY id LIMIT ?", id, last, limit))
}

// LastSpeech は、会話の中で最後の発言を返す。なければ nil を返す。
func (s *Store) LastSpeech(conv int64) (*Message, error) {
	list, err := readMessages(s.r.Query(
		"SELECT "+messageColumns+" FROM messages WHERE conv = ? AND kind IN "+speechKinds+" ORDER BY id DESC LIMIT 1", conv))
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// Speakers は、会話の最近の発言 limit 件から、小文字の nick ごとに最後の発言の番号を返す。
func (s *Store) Speakers(conv int64, limit int) (map[string]int64, error) {
	rows, err := s.r.Query("SELECT nick, max(id) FROM (SELECT id, nick FROM messages WHERE conv = ? AND kind IN "+
		speechKinds+" ORDER BY id DESC LIMIT ?) GROUP BY nick", conv, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	speakers := map[string]int64{}
	for rows.Next() {
		var nick string
		var id int64
		if err := rows.Scan(&nick, &id); err != nil {
			return nil, err
		}
		nick = strings.ToLower(nick)
		speakers[nick] = max(speakers[nick], id)
	}
	return speakers, rows.Err()
}

// 未読に数える種類。現行の mobirc と同じで、チャンネルの /me は数えない。
const unreadChannel, unreadQuery = "(1, 2)", "(1, 2, 3)"

// CountsAsUnread は、発言を未読に数えるかを返す。
func CountsAsUnread(m *Message, conv ConvKind) bool {
	return !m.Self && (m.Kind == Privmsg || m.Kind == Notice || m.Kind == Action && conv == QueryConv)
}

// Unread は、会話の中で readID より後の、未読の数と、キーワードに一致した未読の数を返す。
func (s *Store) Unread(conv int64, kind ConvKind, readID int64) (unread, highlight int, err error) {
	kinds := unreadChannel
	if kind == QueryConv {
		kinds = unreadQuery
	}
	err = s.r.QueryRow("SELECT count(*), coalesce(sum(highlight), 0) FROM messages WHERE conv = ? AND id > ? AND self = 0 AND kind IN "+kinds,
		conv, readID).Scan(&unread, &highlight)
	return unread, highlight, err
}

// SpeechAfter は、会話の人の発言のうち、id より後のものを古い順に返す。多ければ、新しいほうの limit 件だけにする。
func (s *Store) SpeechAfter(ctx context.Context, conv, id int64, limit int) ([]Message, error) {
	list, err := readMessages(s.r.QueryContext(ctx, "SELECT "+messageColumns+" FROM messages WHERE conv = ? AND id > ? AND kind IN "+
		speechKinds+" ORDER BY id DESC LIMIT ?", conv, id, limit))
	slices.Reverse(list)
	return list, err
}

// Highlights は、キーワードに一致した発言を、id より前から新しい順に limit 件まで返す。
func (s *Store) Highlights(ctx context.Context, id int64, limit int) ([]Message, error) {
	return readMessages(s.r.QueryContext(ctx,
		"SELECT "+messageColumns+" FROM messages WHERE highlight = 1 AND id < ? ORDER BY id DESC LIMIT ?", id, limit))
}

// CountSent は、送信の識別子の付いた発言を、何行保存したかを返す。
// 1 つの発言を何行かに分けて送ったときは、2 行目から「識別子/1」のように番号が付いている。
func (s *Store) CountSent(clientID string) (int, error) {
	var n int
	err := s.r.QueryRow(`SELECT (SELECT count(*) FROM messages WHERE client_id = ?1)
		+ (SELECT count(*) FROM messages WHERE client_id > ?1 || '/' AND client_id < ?1 || '0')`, clientID).Scan(&n)
	return n, err
}

// Query は、検索の条件。
type Query struct {
	Text     string  // 空白で区切った語をすべて含む発言を探す
	Convs    []int64 // 空なら、すべての会話から探す
	Nick     string
	From, To time.Time // 期間。From 以降、To より前
	Before   int64     // この番号より前だけを探す(続きを読むとき)
	Limit    int
}

// Search は、条件に合う発言を新しい順に返す。索引は使わず、新しいほうから順に調べる。
func (s *Store) Search(ctx context.Context, q Query) ([]Message, error) {
	where := []string{"id < ?", "kind IN " + speechKinds}
	args := []any{q.Before}
	if len(q.Convs) > 0 {
		where = append(where, "conv IN ("+placeholders(len(q.Convs))+")")
		for _, c := range q.Convs {
			args = append(args, c)
		}
	}
	if q.Nick != "" {
		where = append(where, "nick = ? COLLATE NOCASE")
		args = append(args, q.Nick)
	}
	if !q.From.IsZero() {
		where = append(where, "time >= ?")
		args = append(args, q.From.UnixMilli())
	}
	if !q.To.IsZero() {
		where = append(where, "time < ?")
		args = append(args, q.To.UnixMilli())
	}
	for word := range strings.FieldsSeq(Normalize(q.Text)) {
		where = append(where, "instr(coalesce(norm, body), ?) > 0")
		args = append(args, word)
	}
	return readMessages(s.r.QueryContext(ctx, fmt.Sprintf("SELECT %s FROM messages WHERE %s ORDER BY id DESC LIMIT ?",
		messageColumns, strings.Join(where, " AND ")), append(args, q.Limit)...))
}

// 見た目がほとんど同じで、入力のしかたによって変わる文字をそろえる。
var sameLooks = strings.NewReplacer("〜", "~", "−", "-", "—", "-", "―", "-", "‐", "-", "–", "-")

// Normalize は、検索のために文をそろえる。飾りを除き、全角と半角、大文字と小文字の違いをなくす。
func Normalize(s string) string {
	return sameLooks.Replace(strings.ToLower(norm.NFKC.String(irc.StripFormat(s))))
}

// searchText は、検索用の本文を返す。元の本文と同じなら、場所を節約するために NULL にする。
func searchText(body string) any {
	if n := Normalize(body); n != body {
		return n
	}
	return nil
}
