package store

import (
	"database/sql"
	"errors"
)

// PushSubscription は、端末の通知の登録。1 台に 1 つ。
type PushSubscription struct {
	Session  int64
	Endpoint string // 送り先の URL
	Key      []byte // 端末の公開鍵(p256dh)
	Auth     []byte // 端末と共有する秘密
	AppURL   string // 画面の URL。通知を押したときに開く先を作る
}

const pushColumns = "session, endpoint, p256dh, auth, app_url"

func (p *PushSubscription) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&p.Session, &p.Endpoint, &p.Key, &p.Auth, &p.AppURL)
}

// SavePush は、通知の登録を保存する。同じ端末か、同じ送り先の、前の登録と置き換える。
func (s *Store) SavePush(p PushSubscription) error {
	_, err := s.w.Exec("INSERT OR REPLACE INTO push_subscriptions ("+pushColumns+") VALUES (?, ?, ?, ?, ?)",
		p.Session, p.Endpoint, p.Key, p.Auth, p.AppURL)
	return err
}

// PushSubscriptions は、すべての端末の登録を返す。
func (s *Store) PushSubscriptions() ([]PushSubscription, error) {
	rows, err := s.r.Query("SELECT " + pushColumns + " FROM push_subscriptions ORDER BY session")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []PushSubscription
	for rows.Next() {
		var p PushSubscription
		if err := p.scan(rows); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// PushSubscription は、端末の登録を返す。なければ nil を返す。
func (s *Store) PushSubscription(session int64) (*PushSubscription, error) {
	var p PushSubscription
	err := p.scan(s.r.QueryRow("SELECT "+pushColumns+" FROM push_subscriptions WHERE session = ?", session))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

// DeletePush は、端末の登録を消す。
func (s *Store) DeletePush(session int64) error {
	_, err := s.w.Exec("DELETE FROM push_subscriptions WHERE session = ?", session)
	return err
}

// DeletePushEndpoint は、使えなくなった送り先の登録を消す。
func (s *Store) DeletePushEndpoint(endpoint string) error {
	_, err := s.w.Exec("DELETE FROM push_subscriptions WHERE endpoint = ?", endpoint)
	return err
}
