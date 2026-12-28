package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Importer は、過去の発言をまとめて入れる。番号は負の数を、入れた順に振る。
type Importer struct {
	tx     *sql.Tx
	insert *sql.Stmt
	nextID int64
}

// Import は、前に取り込んだ発言を消してから、run の中で入れ直す。途中で失敗したら、元の状態に戻す。
// most は、入れる発言の数の上限。
func (s *Store) Import(most int64, run func(*Importer) error) error {
	tx, err := s.w.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM messages WHERE id < 0"); err != nil {
		return err
	}
	if err := run(&Importer{tx: tx, insert: tx.Stmt(s.insert), nextID: -most}); err != nil {
		return err
	}
	if err := renumber(tx); err != nil {
		return err
	}
	return tx.Commit()
}

const renumberedName = "renumbered"

// Renumbered は、同じ番号が前と別の発言を指すようになった時刻(UNIX 時刻のミリ秒)を返す。
// 画面は、この時刻が変わっていたら、端末に残してある発言を捨てる。まだなければ 0 を返す。
func (s *Store) Renumbered() (at int64, err error) {
	_, err = s.Setting(renumberedName, &at)
	return at, err
}

func renumber(db execer) error { return saveSetting(db, renumberedName, time.Now().UnixMilli()) }

// AddMessage は、発言を入れ、番号を m.ID に入れる。古い順に呼ぶ。
func (im *Importer) AddMessage(m *Message) error {
	if im.nextID >= 0 {
		return errors.New("取り込む発言が、見込みより多すぎます")
	}
	m.ID = im.nextID
	im.nextID++
	return addMessage(im.insert, m)
}

// AddConversation は、会話を作り、番号を c.ID に入れる。
func (im *Importer) AddConversation(c *Conversation) error { return addConversation(im.tx, c) }

// Started は、webirc が会話ごとに記録を始めた時刻(UNIX 時刻のミリ秒)を返す。取り込んだ発言は数えない。
func (s *Store) Started() (map[int64]int64, error) {
	rows, err := s.r.Query("SELECT conv, time FROM messages WHERE id IN (SELECT min(id) FROM messages WHERE id > 0 GROUP BY conv)")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	started := map[int64]int64{}
	for rows.Next() {
		var conv, at int64
		if err := rows.Scan(&conv, &at); err != nil {
			return nil, err
		}
		started[conv] = at
	}
	return started, rows.Err()
}

// Backup は、動いている webirc のデータベース path の写しを、target に作る。前の写しは、作り終えてから置き換える。
func Backup(path, target string) error {
	original, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("データベースが見つかりません: %w", err)
	}
	if old, err := os.Stat(target); err == nil && os.SameFile(original, old) {
		return errors.New("書き出す先が、いま使っているデータベースと同じです")
	}
	// 発言やログインの情報が入るので、ほかの利用者には読めないようにする
	f, err := os.CreateTemp(filepath.Dir(target), filepath.Base(target)+".*")
	if err != nil {
		return err
	}
	f.Close()
	defer os.Remove(f.Name()) // 名前を変えた後は、何も消さない
	db, err := sql.Open("sqlite", source(path))
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("VACUUM INTO ?", f.Name()); err != nil {
		return fmt.Errorf("写しを作れません: %w", err)
	}
	if err := markCopy(f.Name()); err != nil {
		return fmt.Errorf("写しに書けません: %w", err)
	}
	return os.Rename(f.Name(), target)
}

// markCopy は、写しから戻したときに、端末が発言を読み直すようにする。写した後に付けた番号を、別の発言に使うことになるため。
func markCopy(path string) error {
	db, err := sql.Open("sqlite", source(path))
	if err != nil {
		return err
	}
	return errors.Join(renumber(db), db.Close())
}
