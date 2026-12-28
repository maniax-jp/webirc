package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/store"
	"github.com/maniax-jp/webirc/internal/textlog"
)

// データを置くフォルダの中身
const (
	databaseName = "webirc.db"
	lockName     = "webirc.lock"
	healthName   = "webirc.health"
	textFolder   = "log"
)

// lock は、データのフォルダを使っている印。変数から消えると、ファイルが自動で閉じられて鍵も外れるので、終わるまで持っておく。
var lock *os.File

// openDatabase は、データベースを開く。ほかの webirc が同じデータを使っていれば、開かない。
func openDatabase(dataDir string) (*store.Store, error) {
	var err error
	if lock, err = os.OpenFile(filepath.Join(dataDir, lockName), os.O_CREATE|os.O_RDWR, 0o600); err != nil {
		return nil, fmt.Errorf("データのフォルダに書けません: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, errors.New("ほかの webirc が同じデータを使っています。止めてから、もう一度実行してください")
	}
	return store.Open(filepath.Join(dataDir, databaseName))
}

// importLogs は、tiarra のログを取り込み、結果を表示する。
func importLogs(configPath, dataDir string, args []string) error {
	if len(args) != 1 {
		return errors.New("tiarra の log フォルダを 1 つ指定してください")
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	db, err := openDatabase(dataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	o := textlog.Options{Progress: func(year, count int) { fmt.Printf("%d 年: %s 行\n", year, comma(count)) }}
	for _, n := range cfg.Networks {
		o.Networks = append(o.Networks, textlog.Network{Name: n.Name, Nick: n.Nick})
	}
	r, err := textlog.Import(args[0], db, o)
	if err != nil {
		return fmt.Errorf("取り込めませんでした。データベースは、元のままです: %w", err)
	}
	fmt.Print(summary(r))
	return nil
}

func summary(r *textlog.Report) string {
	text := fmt.Sprintf("取り込みました: %s 行、会話 %s 件", comma(r.Imported), comma(r.Conversations))
	if r.Imported > 0 {
		text += fmt.Sprintf("(%s 〜 %s)", r.First.Format("2006-01-02"), r.Last.Format("2006-01-02"))
	}
	text += "\n"
	for _, item := range []struct {
		textlog.Lines
		what string
	}{
		{textlog.Lines{Count: r.Recorded}, "行は、webirc が記録を始めた後なので、取り込みませんでした"},
		{textlog.Lines{Count: r.Requests}, "行は、画面に出さない CTCP の要求と返事なので、取り込みませんでした"},
		{r.Converted, "行は、UTF-8 ではなかったので、文字コードを見分けて読みました。例:"},
		{r.Unreadable, "行は、読めませんでした。例:"},
	} {
		if item.Count > 0 {
			text += comma(item.Count) + " " + item.what + "\n"
		}
		for _, example := range item.Examples {
			text += "    " + example + "\n"
		}
	}
	for _, network := range slices.Sorted(maps.Keys(r.Unknown)) {
		text += fmt.Sprintf("%s 行は、設定ファイルにないネットワーク「%s」のものです。検索で見つかります\n", comma(r.Unknown[network]), network)
	}
	return text
}

// comma は、数を 3 桁ごとに区切る。
func comma(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// backup は、データベースの写しを作る。
func backup(dataDir string, args []string) error {
	if len(args) != 1 {
		return errors.New("写しを書き出すファイルを 1 つ指定してください")
	}
	if err := store.Backup(filepath.Join(dataDir, databaseName), args[0]); err != nil {
		return err
	}
	info, err := os.Stat(args[0])
	if err != nil {
		return err
	}
	fmt.Printf("写しを作りました: %s(%.1f MB)\n", args[0], float64(info.Size())/1e6)
	return nil
}
