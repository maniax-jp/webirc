package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Session は、ログイン中の端末。
type Session struct {
	ID      int64  `json:"id"`
	Device  string `json:"device"`
	Created int64  `json:"created"` // UNIX 時刻(ミリ秒)
	Used    int64  `json:"used"`    // 最後に使った時刻
}

const sessionColumns = "id, device, created, used"

func (s *Session) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&s.ID, &s.Device, &s.Created, &s.Used)
}

// AddSession は、ログインした端末を加える。token は、Cookie に入れた鍵のハッシュ。
func (s *Store) AddSession(token []byte, device string, now time.Time) (*Session, error) {
	session := &Session{Device: device, Created: now.UnixMilli(), Used: now.UnixMilli()}
	err := s.w.QueryRow("INSERT INTO sessions (token, device, created, used) VALUES (?, ?, ?, ?) RETURNING id",
		token, session.Device, session.Created, session.Used).Scan(&session.ID)
	return session, err
}

// FindSession は、鍵のハッシュから端末を探す。なければ nil を返す。
func (s *Store) FindSession(ctx context.Context, token []byte) (*Session, error) {
	var session Session
	err := session.scan(s.r.QueryRowContext(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE token = ?", token))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &session, err
}

// Sessions は、ログイン中の端末を、最近使った順に返す。
func (s *Store) Sessions(ctx context.Context) ([]Session, error) {
	rows, err := s.r.QueryContext(ctx, "SELECT "+sessionColumns+" FROM sessions ORDER BY used DESC, id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Session{}
	for rows.Next() {
		var session Session
		if err := session.scan(rows); err != nil {
			return nil, err
		}
		list = append(list, session)
	}
	return list, rows.Err()
}

// UseSession は、最後に使った時刻を記録する。
func (s *Store) UseSession(id int64, now time.Time) error {
	_, err := s.w.Exec("UPDATE sessions SET used = ? WHERE id = ?", now.UnixMilli(), id)
	return err
}

// DeleteSession は、端末をログアウトさせる。通知の登録も消える。
func (s *Store) DeleteSession(id int64) error {
	_, err := s.w.Exec("DELETE FROM sessions WHERE id = ?", id)
	return err
}

// DeleteOldSessions は、before より前に使ったきりの端末をログアウトさせる。
func (s *Store) DeleteOldSessions(before time.Time) error {
	_, err := s.w.Exec("DELETE FROM sessions WHERE used < ?", before.UnixMilli())
	return err
}
