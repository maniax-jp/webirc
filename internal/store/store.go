// Package store は、発言、会話、設定、ログイン中の端末を SQLite に保存し、読み出す。
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite" // SQLite のドライバ
)

// Store は、データベース。書き込みは 1 本の接続に限り、読み出しは並行して行う。
type Store struct {
	w, r   *sql.DB
	insert *sql.Stmt
	nextID int64
}

// 表の作り。変えるときは、後ろに足す(前の版のデータベースも読めるように、消したり直したりしない)。
var migrations = []string{`
CREATE TABLE conversations (
	id       INTEGER PRIMARY KEY,
	network  TEXT    NOT NULL,
	name     TEXT    NOT NULL,
	kind     INTEGER NOT NULL,
	open     INTEGER NOT NULL,             -- 一覧に出すか
	autojoin INTEGER NOT NULL DEFAULT 0,   -- 画面から参加し、退出していないか
	join_key TEXT    NOT NULL DEFAULT '',
	notify   TEXT    NOT NULL DEFAULT '',  -- 通知の範囲。空なら初期値
	read_id  INTEGER NOT NULL DEFAULT 0,   -- どこまで読んだか
	UNIQUE (network, kind, name)
);
CREATE TABLE messages (
	id        INTEGER PRIMARY KEY,         -- 古い順に増える。取り込んだ過去ログは負の番号にする
	conv      INTEGER NOT NULL,
	time      INTEGER NOT NULL,            -- UNIX 時刻(ミリ秒)
	kind      INTEGER NOT NULL,
	nick      TEXT    NOT NULL,
	target    TEXT    NOT NULL DEFAULT '', -- キックされた人など
	body      TEXT    NOT NULL,
	norm      TEXT,                        -- 検索用にそろえた本文。body と同じなら NULL
	self      INTEGER NOT NULL DEFAULT 0,
	highlight INTEGER NOT NULL DEFAULT 0,  -- キーワードに一致したか
	client_id TEXT                         -- 画面が付けた送信の識別子
);
CREATE INDEX messages_conv ON messages (conv, id);
CREATE INDEX messages_highlight ON messages (id) WHERE highlight = 1;
CREATE UNIQUE INDEX messages_client ON messages (client_id) WHERE client_id IS NOT NULL;
CREATE TABLE settings (
	name  TEXT PRIMARY KEY,
	value TEXT NOT NULL                    -- JSON
);
CREATE TABLE sessions (
	id      INTEGER PRIMARY KEY,
	token   BLOB    NOT NULL UNIQUE,       -- Cookie の鍵のハッシュ
	device  TEXT    NOT NULL,
	created INTEGER NOT NULL,
	used    INTEGER NOT NULL
);
CREATE TABLE push_subscriptions (
	session  INTEGER PRIMARY KEY REFERENCES sessions (id) ON DELETE CASCADE,
	endpoint TEXT NOT NULL UNIQUE,
	p256dh   BLOB NOT NULL,
	auth     BLOB NOT NULL,
	app_url  TEXT NOT NULL
);
`}

// Open は、データベースを開く。なければ作る。
func Open(path string) (*Store, error) {
	// 発言やログインの情報が入るので、ほかの利用者には読めないようにする
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("データベースを開けません: %w", err)
	}
	f.Close()
	// WAL にすると、書き込み中も読み出せる。プロセスが強制終了されても、書き終えた発言は失われない
	w, err := sql.Open("sqlite", source(path, "journal_mode(WAL)", "synchronous(NORMAL)"))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	s := &Store{w: w}
	if err := s.setup(); err != nil {
		s.Close()
		return nil, fmt.Errorf("データベース %s を開けません: %w", path, err)
	}
	if s.r, err = sql.Open("sqlite", source(path, "query_only(1)")); err != nil {
		s.Close()
		return nil, err
	}
	s.r.SetMaxOpenConns(4)
	return s, nil
}

func source(path string, pragmas ...string) string {
	q := url.Values{"_txlock": {"immediate"}, "_pragma": append(pragmas, "busy_timeout(10000)", "foreign_keys(1)")}
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + q.Encode()
}

func (s *Store) setup() error {
	var version int
	if err := s.w.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return errors.New("新しい版の webirc で作られたデータベースです")
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.w.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i] + fmt.Sprintf("PRAGMA user_version = %d;", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if err := s.w.QueryRow("SELECT max(coalesce(max(id), 0), 0) + 1 FROM messages").Scan(&s.nextID); err != nil {
		return err
	}
	var err error
	s.insert, err = s.w.Prepare(`INSERT INTO messages (id, conv, time, kind, nick, target, body, norm, self, highlight, client_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, nullif(?, ''))`)
	return err
}

// Close は、データベースを閉じる。
func (s *Store) Close() error {
	var errs []error
	if s.insert != nil {
		errs = append(errs, s.insert.Close())
	}
	if s.r != nil {
		errs = append(errs, s.r.Close())
	}
	return errors.Join(append(errs, s.w.Close())...)
}

// Check は、書き込めるかを確かめる。
func (s *Store) Check(ctx context.Context) error {
	_, err := s.w.ExecContext(ctx, `INSERT INTO settings (name, value) VALUES ('check', ?)
		ON CONFLICT (name) DO UPDATE SET value = excluded.value`, fmt.Sprint(time.Now().Unix()))
	return err
}

// Setting は、設定を読む。保存されていなければ false を返し、value は変えない。
func (s *Store) Setting(name string, value any) (bool, error) {
	var text string
	err := s.r.QueryRow("SELECT value FROM settings WHERE name = ?", name).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(text), value)
}

// SaveSetting は、設定を保存する。
func (s *Store) SaveSetting(name string, value any) error { return saveSetting(s.w, name, value) }

// execer は、データベースそのものか、途中の取引。
type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func saveSetting(db execer, name string, value any) error {
	text, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO settings (name, value) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET value = excluded.value`, name, string(text))
	return err
}

// ConvKind は、会話の種類。
type ConvKind int

const (
	ChannelConv ConvKind = iota + 1
	QueryConv            // 1 対 1
	ServerConv           // サーバからのお知らせ
)

// Conversation は、保存しておく会話の情報。
type Conversation struct {
	ID       int64
	Network  string
	Name     string
	Kind     ConvKind
	Open     bool
	AutoJoin bool
	JoinKey  string
	Notify   string
	ReadID   int64
}

// Conversations は、すべての会話を返す。
func (s *Store) Conversations() ([]Conversation, error) {
	rows, err := s.r.Query("SELECT id, network, name, kind, open, autojoin, join_key, notify, read_id FROM conversations ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Conversation
	for rows.Next() {
		var c Conversation
		if err := rows.Scan(&c.ID, &c.Network, &c.Name, &c.Kind, &c.Open, &c.AutoJoin, &c.JoinKey, &c.Notify, &c.ReadID); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// SaveConversation は、会話を保存する。ID が 0 なら新しく作り、ID を入れる。
func (s *Store) SaveConversation(c *Conversation) error {
	if c.ID == 0 {
		return addConversation(s.w, c)
	}
	_, err := s.w.Exec(`UPDATE conversations SET name = ?, open = ?, autojoin = ?, join_key = ?, notify = ?, read_id = ? WHERE id = ?`,
		c.Name, c.Open, c.AutoJoin, c.JoinKey, c.Notify, c.ReadID, c.ID)
	return err
}

func addConversation(db interface {
	QueryRow(query string, args ...any) *sql.Row
}, c *Conversation) error {
	return db.QueryRow(`INSERT INTO conversations (network, name, kind, open, autojoin, join_key, notify, read_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		c.Network, c.Name, c.Kind, c.Open, c.AutoJoin, c.JoinKey, c.Notify, c.ReadID).Scan(&c.ID)
}

// placeholders は、「?, ?, ?」を n 個分作る。
func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}
