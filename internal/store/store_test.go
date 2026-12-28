package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "テスト 100%?#.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func add(t *testing.T, s *Store, m Message) Message {
	t.Helper()
	if m.Kind == 0 {
		m.Kind = Privmsg
	}
	if err := s.AddMessage(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

func bodies(list []Message) []string {
	var b []string
	for _, m := range list {
		b = append(b, m.Body)
	}
	return b
}

func TestMessages(t *testing.T) {
	s, ctx := open(t), context.Background()
	for i, body := range []string{"一", "二", "三", "四", "五"} {
		if m := add(t, s, Message{Conv: 1, Body: body}); m.ID != int64(i*2+1) {
			t.Fatalf("番号が %d", m.ID)
		}
		add(t, s, Message{Conv: 2, Body: "別の会話"})
	}
	for name, c := range map[string]struct {
		got  func() ([]Message, error)
		want []string
	}{
		"最新から":  {func() ([]Message, error) { return s.Before(ctx, 1, Latest, 2) }, []string{"四", "五"}},
		"続き":    {func() ([]Message, error) { return s.Before(ctx, 1, 7, 2) }, []string{"二", "三"}},
		"先頭まで":  {func() ([]Message, error) { return s.Before(ctx, 1, 3, 10) }, []string{"一"}},
		"後":     {func() ([]Message, error) { return s.After(ctx, 1, 3, 2) }, []string{"三", "四"}},
		"抜けた分":  {func() ([]Message, error) { return s.Since(ctx, 5, 8, 10) }, []string{"別の会話", "四", "別の会話"}},
		"存在しない": {func() ([]Message, error) { return s.Before(ctx, 9, Latest, 2) }, nil},
	} {
		got, err := c.got()
		if err != nil || !slices.Equal(bodies(got), c.want) {
			t.Errorf("%s: got %q, %v; want %q", name, bodies(got), err, c.want)
		}
	}
	if m, err := s.LastSpeech(1); err != nil || m == nil || m.Body != "五" {
		t.Errorf("最後の発言が %+v, %v", m, err)
	}
	if s.LastID() != 10 {
		t.Errorf("最後の番号が %d", s.LastID())
	}
}

func TestReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	add(t, s, Message{Conv: 1, Body: "最初の起動"})
	c := Conversation{Network: "main", Name: "#雑談", Kind: ChannelConv, Open: true}
	if err := s.SaveConversation(&c); err != nil || c.ID == 0 {
		t.Fatal(c, err)
	}
	c.AutoJoin, c.JoinKey, c.Notify, c.ReadID = true, "kagi", "all", 1
	if err := s.SaveConversation(&c); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSetting("keywords", []string{"たろう"}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if m := add(t, s, Message{Conv: 1, Body: "次の起動"}); m.ID != 2 {
		t.Errorf("番号が続いていない: %d", m.ID)
	}
	if list, err := s.Conversations(); err != nil || len(list) != 1 || list[0] != c {
		t.Errorf("会話が違う: %+v, %v", list, err)
	}
	var words []string
	if ok, err := s.Setting("keywords", &words); !ok || err != nil || !slices.Equal(words, []string{"たろう"}) {
		t.Errorf("設定が違う: %q, %v, %v", words, ok, err)
	}
	if ok, err := s.Setting("none", &words); ok || err != nil {
		t.Errorf("ない設定: %v, %v", ok, err)
	}
	if err := s.Check(context.Background()); err != nil {
		t.Error(err)
	}
}

// 取り込んだ過去ログ(負の番号)だけがあるときも、新しい発言は 1 から始まる。
func TestFirstIDAfterImport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.w.Exec("INSERT INTO messages (id, conv, time, kind, nick, body) VALUES (-5, 1, 0, 1, 'a', 'x')"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if m := add(t, s, Message{Conv: 1, Body: "新しい発言"}); m.ID != 1 {
		t.Errorf("番号が %d", m.ID)
	}
}

// 写しから戻すと、写した後の番号を、別の発言に使うことになる。端末に読み直させるための印が付く。
func TestBackup(t *testing.T) {
	dir := t.TempDir()
	path, target := filepath.Join(dir, "a.db"), filepath.Join(dir, "写し.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	add(t, s, Message{Conv: 1, Body: "写しの前"})
	for range 2 { // 2 回目は、前の写しを置き換える
		if err := Backup(path, target); err != nil {
			t.Fatal(err)
		}
	}
	add(t, s, Message{Conv: 1, Body: "写しの後"})
	if err := Backup(path, path); err == nil {
		t.Error("使っているデータベースに、上書きしようとした")
	}
	files, err := filepath.Glob(filepath.Join(dir, "写し*"))
	if err != nil || len(files) != 1 {
		t.Errorf("書きかけのファイルが残っている: %q, %v", files, err)
	}

	restored, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if id := restored.LastID(); id != 1 {
		t.Errorf("最後の番号が %d", id)
	}
	if at, err := restored.Renumbered(); time.Since(time.UnixMilli(at)) > time.Minute || err != nil {
		t.Errorf("写しに印がない: %d, %v", at, err)
	}
	if at, err := s.Renumbered(); at != 0 || err != nil {
		t.Errorf("使っているほうにも印が付いた: %d, %v", at, err)
	}
}

func TestUnread(t *testing.T) {
	s := open(t)
	for _, m := range []Message{
		{Kind: Privmsg}, {Kind: Privmsg, Highlight: true}, {Kind: Notice}, {Kind: Action},
		{Kind: Privmsg, Self: true}, {Kind: Join}, {Kind: Topic}, {Kind: Disconnect},
	} {
		m.Conv = 1
		saved := add(t, s, m)
		if got, want := CountsAsUnread(&saved, ChannelConv), !m.Self && (m.Kind == Privmsg || m.Kind == Notice); got != want {
			t.Errorf("%v を未読に数えるか: %v", m.Kind, got)
		}
	}
	for _, c := range []struct {
		kind              ConvKind
		read              int64
		unread, highlight int
	}{
		{ChannelConv, 0, 3, 1}, {ChannelConv, 2, 1, 0}, {ChannelConv, 8, 0, 0},
		{QueryConv, 0, 4, 1}, // 1 対 1 では /me も数える
	} {
		unread, highlight, err := s.Unread(1, c.kind, c.read)
		if err != nil || unread != c.unread || highlight != c.highlight {
			t.Errorf("%+v: got %d, %d, %v", c, unread, highlight, err)
		}
	}
}

func TestClientID(t *testing.T) {
	s := open(t)
	add(t, s, Message{Body: "a", ClientID: "x"})
	add(t, s, Message{Body: "識別子なし"})
	add(t, s, Message{Body: "識別子なし"})
	if err := s.AddMessage(&Message{Kind: Privmsg, Body: "b", ClientID: "x"}); err == nil {
		t.Error("同じ識別子で 2 回保存できた")
	}
	if m := add(t, s, Message{Body: "c", ClientID: "y"}); m.ID != 4 {
		t.Errorf("失敗した後の番号が %d", m.ID)
	}
	add(t, s, Message{Body: "d", ClientID: "y/1"})
	add(t, s, Message{Body: "e", ClientID: "y/10"})
	add(t, s, Message{Body: "f", ClientID: "y2"})
	for id, want := range map[string]int{"x": 1, "y": 3, "y2": 1, "z": 0} {
		if got, err := s.CountSent(id); got != want || err != nil {
			t.Errorf("CountSent(%q) = %d, %v", id, got, err)
		}
	}
}

// T43: 短い語、全角と半角、大文字と小文字、記号を含む語でも見つかる。
func TestSearch(t *testing.T) {
	s, ctx := open(t), context.Background()
	at := func(day int) int64 { return time.Date(2026, 12, day, 12, 0, 0, 0, time.Local).UnixMilli() }
	for _, m := range []Message{
		{Conv: 1, Nick: "hazuki", Time: at(1), Body: "ＷｅｂＩＲＣの ﾃｽﾄ をします"},
		{Conv: 1, Nick: "Kuro", Time: at(2), Body: "進捗は 100% です"},
		{Conv: 2, Nick: "kuro", Time: at(3), Body: "snake_case と snakeXcase"},
		{Conv: 2, Nick: "hazuki", Time: at(4), Body: "10〜20時 \x02大事\x02な話"},
		{Conv: 2, Nick: "hazuki", Time: at(4), Body: "がぎぐ", Kind: Action},
		{Conv: 1, Nick: "hazuki", Time: at(5), Body: "テストという名前", Kind: Join},
	} {
		add(t, s, m)
	}
	for name, c := range map[string]struct {
		q    Query
		want []int64
	}{
		"1 文字":         {Query{Text: "話"}, []int64{4}},
		"2 文字":         {Query{Text: "進捗"}, []int64{2}},
		"全角を半角で":       {Query{Text: "webirc"}, []int64{1}},
		"半角カナを全角で":     {Query{Text: "テスト"}, []int64{1}},
		"大文字":          {Query{Text: "SNAKE"}, []int64{3}},
		"%":            {Query{Text: "%"}, []int64{2}},
		"0%":           {Query{Text: "0%"}, []int64{2}},
		"_":            {Query{Text: "e_c"}, []int64{3}},
		"波線の違い":        {Query{Text: "10~20"}, []int64{4}},
		"全角の波線":        {Query{Text: "10～20"}, []int64{4}},
		"飾りをまたぐ":       {Query{Text: "大事な"}, []int64{4}},
		"分けて書いた濁点":     {Query{Text: "か\u3099き\u3099"}, []int64{5}},
		"2 語":          {Query{Text: "snake　case"}, []int64{3}},
		"片方だけ":         {Query{Text: "snake 進捗"}, nil},
		"新しい順":         {Query{Text: "の"}, []int64{1}},
		"会話で絞る":        {Query{Convs: []int64{2}, Text: "0"}, []int64{4}},
		"nick で絞る":     {Query{Nick: "KURO"}, []int64{3, 2}},
		"期間で絞る":        {Query{From: time.UnixMilli(at(2)), To: time.UnixMilli(at(4))}, []int64{3, 2}},
		"続き":           {Query{Nick: "hazuki", Before: 5}, []int64{4, 1}},
		"件数":           {Query{Limit: 2}, []int64{5, 4}},
		"入退室は探さない":     {Query{Text: "という名前"}, nil},
		"バックスラッシュと引用符": {Query{Text: `\'"`}, nil},
	} {
		if c.q.Before == 0 {
			c.q.Before = Latest
		}
		if c.q.Limit == 0 {
			c.q.Limit = 100
		}
		got, err := s.Search(ctx, c.q)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		var ids []int64
		for _, m := range got {
			ids = append(ids, m.ID)
		}
		if !slices.Equal(ids, c.want) {
			t.Errorf("%s: got %v, want %v", name, ids, c.want)
		}
	}
}

func TestMessageJSON(t *testing.T) {
	b, err := json.Marshal(Message{ID: 1, Conv: 2, Time: 3, Kind: Kick, Nick: "a", Target: "b", Body: "c", ClientID: "x"})
	if want := `{"id":1,"conv":2,"time":3,"kind":"kick","nick":"a","target":"b","body":"c"}`; err != nil || string(b) != want {
		t.Errorf("got %s, %v; want %s", b, err, want)
	}
}
