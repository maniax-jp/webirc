package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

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
		{textlog.Lines{Count: r.Recorded}, "行は、webirc も記録しているので、取り込みませんでした"},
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

// maxShown は、違いを表示する行の数。チャンネルごとに、それぞれの側で数える。
const maxShown = 20

// compareLogs は、tiarra と並べて動かしている間に、2 つのテキストログを比べる。違いがあれば、エラーを返す。
func compareLogs(dataDir string, args []string) error {
	var since time.Time
	switch len(args) {
	case 1:
	case 2:
		var err error
		if since, err = time.ParseInLocation(time.DateOnly, args[1], time.Local); err != nil {
			return fmt.Errorf("日付は 2027-01-04 のように書いてください: %s", args[1])
		}
	default:
		return errors.New("tiarra の log フォルダと、必要なら、比べ始める日(2027-01-04 など)を指定してください")
	}
	c, err := textlog.Compare(args[0], filepath.Join(dataDir, textFolder), since, time.Now())
	if err != nil {
		return err
	}
	text, count := differences(c)
	fmt.Print(text)
	if count > 0 {
		return fmt.Errorf("違いが %s 行あります", comma(count))
	}
	fmt.Println("違いはありませんでした")
	return nil
}

func differences(c *textlog.Comparison) (text string, count int) {
	for _, d := range c.Channels {
		text += fmt.Sprintf("%s: %s 行が同じ(%s 〜 %s)\n", d.Channel, comma(d.Same), d.From.Format(time.DateTime), d.To.Format(time.DateTime))
		if d.Titles > 0 {
			text += fmt.Sprintf("    tiarra が投稿したタイトル %s 行は、tiarra が記録しないので、除きました\n", comma(d.Titles))
		}
		for _, side := range []struct {
			name  string
			lines []string
		}{{"tiarra", d.Missing}, {"webirc", d.Extra}} {
			count += len(side.lines)
			for i, line := range side.lines {
				if i == maxShown {
					text += fmt.Sprintf("    %s だけ: ほかに %s 行\n", side.name, comma(len(side.lines)-maxShown))
					break
				}
				text += fmt.Sprintf("    %s だけ: %s\n", side.name, line)
			}
		}
	}
	if len(c.Alone) > 0 {
		text += "片方にしかないチャンネル: " + strings.Join(c.Alone, "、") + "\n"
	}
	if len(c.Left) > 0 {
		text += "tiarra の記録がないので、比べなかったチャンネル: " + strings.Join(c.Left, "、") + "\n"
	}
	return text + "1 対 1 の発言は、宛先の nick が違うので、比べていません\n", count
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
