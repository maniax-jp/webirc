package textlog

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/japanese"

	"github.com/maniax-jp/webirc/internal/store"
)

var networks = []Network{{"main", "Taro"}, {"sub", "Taro"}}

func open2(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "webirc.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// put は、「フォルダ/日付」ごとの中身を、ログのフォルダに書き出す。
func put(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		path := filepath.Join(dir, name+".txt")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// golden は、本物の tiarra が書いたログを返す。
func golden(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile("testdata/tiarra/log.txt")
	if err != nil {
		t.Fatal(err)
	}
	files, name := map[string]string{}, ""
	for line := range strings.Lines(string(data)) {
		if folder, ok := strings.CutPrefix(line, "==> "); ok {
			name = strings.TrimSuffix(folder, " <==\n") + "/2026.12.28"
			continue
		}
		files[name] += line
	}
	return files
}

func run(t *testing.T, dir string, db *store.Store) *Report {
	t.Helper()
	r, err := Import(dir, db, Options{Networks: networks})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type saved struct {
	conv store.Conversation
	list []store.Message
}

// all は、保存されている会話と発言を、「チャンネル@ネットワーク」ごとに返す。
func all(t *testing.T, db *store.Store) map[string]saved {
	t.Helper()
	conversations, err := db.Conversations()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]saved{}
	for _, c := range conversations {
		list, err := db.Before(t.Context(), c.ID, store.Latest, 1000)
		if err != nil {
			t.Fatal(err)
		}
		found[c.Name+"@"+c.Network] = saved{c, list}
	}
	return found
}

// line は、取り込んだ発言から、元のログの行を作り直す。
func line(c store.Conversation, m store.Message) string {
	place := c.Name + "@" + c.Network
	body, mark := m.Body, [2]string{"<", ">"}
	switch m.Kind {
	case store.Action:
		body = "\x01ACTION " + body + "\x01"
	case store.Notice:
		mark = [2]string{"(", ")"}
	}
	if c.Kind != store.ChannelConv {
		mark = map[store.Kind][2]string{store.Notice: {"=", "="}}[m.Kind]
		if m.Kind != store.Notice {
			mark = [2]string{"-", "-"}
		}
		place = m.Nick
	} else {
		place += ":" + m.Nick
	}
	if m.Self && m.Kind.IsSpeech() {
		if mark = [2]string{">", "<"}; m.Kind == store.Notice {
			mark = [2]string{")", "("}
		}
		if c.Kind == store.QueryConv {
			place = c.Name + "@" + c.Network
		}
	}
	channel := c.Name + "@" + c.Network
	text := map[store.Kind]string{
		store.Join:   "+ " + m.Nick + " (" + m.Nick + "!" + m.Body + ") to " + channel,
		store.Part:   "- " + m.Nick + " from " + channel + " (" + m.Body + ")",
		store.Quit:   "! " + m.Nick + " (" + m.Body + ")",
		store.Nick:   m.Nick + " -> " + m.Target,
		store.Mode:   "Mode by " + m.Nick + ": " + channel + " " + m.Body,
		store.Topic:  "Topic of channel " + channel + " by " + m.Nick + ": " + m.Body,
		store.Kick:   "- " + m.Target + " by " + m.Nick + " from " + channel + " (" + m.Body + ")",
		store.Invite: "Invited by " + m.Nick + ": " + channel,
	}[m.Kind]
	if m.Kind == store.Nick && m.Self {
		text = "My nick is changed (" + text + ")"
	}
	if m.Kind.IsSpeech() {
		text = mark[0] + place + mark[1] + " " + body
	}
	return time.UnixMilli(m.Time).Format("15:04:05") + " " + text + "\n"
}

// T48: 本物の tiarra のログを取り込むと、時刻も発言者も種類も、元のログを作り直せるほどそのまま残る。
func TestImport(t *testing.T) {
	db := open2(t)
	existing := store.Conversation{Network: "main", Name: "#雑談", Kind: store.ChannelConv, Open: true, Notify: "all"}
	if err := db.SaveConversation(&existing); err != nil {
		t.Fatal(err)
	}
	if at, err := db.Renumbered(); at != 0 || err != nil {
		t.Errorf("取り込む前の時刻: %d, %v", at, err)
	}
	files := golden(t)
	r := run(t, put(t, files), db)
	if at, err := db.Renumbered(); time.Since(time.UnixMilli(at)) > time.Minute || err != nil {
		t.Errorf("取り込んだ時刻: %d, %v", at, err)
	}
	if r.Unreadable.Count != 0 || r.Converted.Count != 0 || r.Recorded != 0 || len(r.Unknown) != 0 || r.Conversations != 12 {
		t.Errorf("結果: %+v", r)
	}

	got := map[string]string{}
	var private []store.Message
	convs := all(t, db)
	for name, s := range convs {
		if s.conv.Open != (s.conv.ID == existing.ID) {
			t.Errorf("%s が一覧に出ているか: %v", name, s.conv.Open)
		}
		if s.conv.Kind != store.ChannelConv {
			private = append(private, s.list...)
			continue
		}
		for _, m := range s.list {
			got[folder(name)+"/2026.12.28"] += line(s.conv, m)
		}
	}
	slices.SortFunc(private, func(a, b store.Message) int { return int(a.ID - b.ID) })
	for _, m := range private {
		for _, s := range convs {
			if s.conv.ID == m.Conv {
				got["priv/2026.12.28"] += line(s.conv, m)
			}
		}
	}
	for name, body := range files {
		var want []string
		for l := range strings.Lines(body) {
			if strings.Contains(l, "\x01") && !strings.Contains(l, "\x01ACTION") {
				continue // CTCP の要求と返事
			}
			l = strings.Replace(l, "+ nomask (nomask) to", "+ nomask (nomask!) to", 1)         // ユーザ名のない人
			l = strings.Replace(l, "- shiro from #雑談@main\n", "- shiro from #雑談@main ()\n", 1) // 退出の言葉がないのと空なのは、区別しない
			want = append(want, l)
		}
		if got[name] != strings.Join(want, "") {
			a, b := strings.SplitAfter(got[name], "\n"), want
			for i := range min(len(a), len(b)) {
				if a[i] != b[i] {
					t.Errorf("%s の %d 行目から違う\n got  %q\n want %q", name, i+1, a[i], b[i])
					break
				}
			}
			if len(a) != len(b)+1 {
				t.Errorf("%s: %d 行、want %d", name, len(a)-1, len(b))
			}
		}
	}

	// 番号は負で、チャンネルをまたいで時刻の順に並ぶ
	found, err := db.Search(t.Context(), store.Query{Text: "名前の試験", Before: store.Latest, Limit: 10})
	if err != nil || len(found) != 3 {
		t.Fatalf("検索: %+v, %v", found, err)
	}
	for i, m := range found {
		if m.ID >= 0 || i > 0 && (m.ID > found[i-1].ID || m.Time > found[i-1].Time) {
			t.Errorf("順番: %+v", found)
		}
	}
	if s := convs["#雑談@main"]; s.conv.Notify != "all" || s.list[0].Kind != store.Join || !s.list[0].Self {
		t.Errorf("前からある会話: %+v", s.conv)
	}
	if n, _, err := db.Unread(existing.ID, existing.Kind, 0); err != nil || n != 0 {
		t.Errorf("未読に数えた: %d, %v", n, err)
	}
}

// T49: 何度取り込んでも同じ結果になる。webirc が会話を記録し始めた後の行は入れない。
func TestImportAgain(t *testing.T) {
	db := open2(t)
	c := store.Conversation{Network: "main", Name: "#Test/A*B", Kind: store.ChannelConv, Open: true}
	if err := db.SaveConversation(&c); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 28, 12, 0, 1, 500e6, time.Local)
	live := store.Message{Conv: c.ID, Kind: store.Privmsg, Nick: "kuro", Body: "webirc が記録した分", Time: at.UnixMilli()}
	if err := db.AddMessage(&live); err != nil {
		t.Fatal(err)
	}
	dir := put(t, map[string]string{
		"#test=2fa=2ab@main/2026.12.27": "12:00:00 <#Test/A*B@main:kuro> 前の日\n",
		"#test=2fa=2ab@main/2026.12.28": "12:00:00 <#Test/A*B@main:kuro> 直前\n12:00:01 <#Test/A*B@main:kuro> 同じ秒\n12:00:02 <#Test/A*B@main:kuro> 後\n",
		"#other@main/2026.12.28":        "12:00:02 <#Other@main:kuro> 記録していなかったチャンネル\n",
		"priv/2026.12.29":               "12:00:02 -shiro- 記録していなかった相手\n",
	})
	var first map[string]saved
	for i := range 3 {
		if r := run(t, dir, db); r.Imported != 4 || r.Recorded != 2 {
			t.Errorf("%d 回目: %+v", i+1, r)
		}
		now := all(t, db)
		if i == 0 {
			first = now
		} else if fmt.Sprint(now) != fmt.Sprint(first) {
			t.Errorf("%d 回目で変わった\n%v\n%v", i+1, now, first)
		}
	}
	var bodies []string
	for _, m := range first["#Test/A*B@main"].list {
		bodies = append(bodies, m.Body)
	}
	if want := []string{"前の日", "直前", "webirc が記録した分"}; !slices.Equal(bodies, want) {
		t.Errorf("%q, want %q", bodies, want)
	}

	// 取り込みに失敗したら、前の結果が残る
	dir = put(t, map[string]string{"#other@main/2026.12.28": "12:00:02 <#Other@main:kuro> 書き換えた\n"})
	if err := os.MkdirAll(filepath.Join(dir, "#other@main", "2026.12.30.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(dir, db, Options{Networks: networks}); err == nil {
		t.Error("読めないファイルがあるのに成功した")
	}
	if now := all(t, db); fmt.Sprint(now) != fmt.Sprint(first) {
		t.Errorf("失敗した後に変わった: %v", now)
	}
}

// T48: tiarra と並べて動かしている間に、tiarra にだけ届いた 1 対 1 の発言も残る。
func TestImportPrivateWhileParallel(t *testing.T) {
	db := open2(t)
	c := store.Conversation{Network: "main", Name: "Kuro", Kind: store.QueryConv, Open: true}
	if err := db.SaveConversation(&c); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)
	if err := db.AddMessage(&store.Message{Conv: c.ID, Kind: store.Privmsg, Nick: "Kuro", Body: "webirc への話", Time: at.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	r := run(t, put(t, map[string]string{"priv/2026.12.28": "11:00:00 -kuro- 前の話\n13:00:00 -kuro- tiarra への話\n13:00:01 >kuro@main< 返事\n"}), db)
	var bodies []string
	for _, m := range all(t, db)["Kuro@main"].list {
		bodies = append(bodies, m.Body)
	}
	if want := []string{"前の話", "tiarra への話", "返事", "webirc への話"}; !slices.Equal(bodies, want) || r.Recorded != 0 {
		t.Errorf("%q, want %q(%+v)", bodies, want, r)
	}
}

// T50: 読めない行は数えて例を示し、残りを取り込む。UTF-8 でない行は、文字コードを見分けて読む。
func TestImportBroken(t *testing.T) {
	const said = "12:00:00 <#a@main:kuro> 日本語の発言\n"
	jis, _ := japanese.ISO2022JP.NewEncoder().String(said)
	sjis, _ := japanese.ShiftJIS.NewEncoder().String(said)
	euc, _ := japanese.EUCJP.NewEncoder().String(said)
	body := said + jis + sjis + "\n\r\n" + strings.ReplaceAll(said, "\n", "\r\n") +
		"壊れた行\n12:00:00\n25:00:00 <#a@main:kuro> 時刻がおかしい\n12:00:00 " + strings.Repeat("あ", 100) + "\n" +
		strings.Repeat("12:00:00 知らない形\n", 20) + "12:34 <#a@main:kuro> 秒がない"
	db := open2(t)
	r := run(t, put(t, map[string]string{"#a@main/2026.12.28": body, "#a@main/メモ": "関係のないファイル", "#a@main/2005.01.01": euc, "#x@old/2010.01.01": "00:00:00 ! kuro (bye)\n"}), db)
	if r.Imported != 7 || r.Unreadable.Count != 24 || r.Converted.Count != 3 || len(r.Unreadable.Examples) != 5 || r.Unknown["old"] != 1 {
		t.Errorf("結果: %+v", r)
	}
	if want := filepath.FromSlash("#a@main/2026.12.28.txt") + ":7: 壊れた行"; r.Unreadable.Examples[0] != want {
		t.Errorf("例: %q, want %q", r.Unreadable.Examples[0], want)
	}
	if want := "12:00:00 " + strings.Repeat("あ", 71) + "…"; !strings.HasSuffix(r.Unreadable.Examples[3], want) {
		t.Errorf("長い行の例: %q", r.Unreadable.Examples[3])
	}
	if want := filepath.FromSlash("#a@main/2005.01.01.txt") + ":1: " + strings.TrimSpace(said); r.Converted.Examples[0] != want {
		t.Errorf("読み替えた行の例: %q, want %q", r.Converted.Examples[0], want)
	}
	list := all(t, db)["#a@main"].list
	for _, m := range list[:5] {
		if m.Body != "日本語の発言" {
			t.Errorf("読み違えた: %q", m.Body)
		}
	}
	if m := list[5]; m.Body != "秒がない" || time.UnixMilli(m.Time).Format("15:04:05") != "12:34:00" {
		t.Errorf("秒のない行: %+v", m)
	}
	for _, empty := range []map[string]string{{}, {"#a@main/メモ": "x"}, {"2026.12.28": said}} {
		if _, err := Import(put(t, empty), db, Options{Networks: networks}); err == nil {
			t.Errorf("ログのないフォルダ %v を取り込めたことになった", empty)
		}
	}
}

// ログを書いた機械の時計が戻っていても、会話の中の順番は変えない。
func TestImportClock(t *testing.T) {
	db := open2(t)
	run(t, put(t, map[string]string{
		"#a@main/2026.12.28": "12:00:05 <#a@main:kuro> 一\n12:00:03 <#a@main:kuro> 二\n12:00:06 <#a@main:kuro> 四\n",
		"#b@main/2026.12.28": "12:00:04 <#b@main:kuro> 零\n12:00:05 <#b@main:kuro> 三\n",
	}), db)
	found, err := db.Search(t.Context(), store.Query{Before: store.Latest, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(found)
	order := ""
	for _, m := range found {
		order += m.Body + time.UnixMilli(m.Time).Format("05 ")
	}
	if want := "零04 一05 二03 三05 四06 "; order != want {
		t.Errorf("%s, want %s", order, want)
	}
}

func TestParse(t *testing.T) {
	for text, want := range map[string]string{
		"<#a@main:kuro> <#b@sub:shiro> 引用": "#a main  privmsg kuro   <#b@sub:shiro> 引用 false",
		"<#a@b@main:kuro> x":               "#a@b main  privmsg kuro   x false",
		"-foo-bar- a - b":                  "  foo-bar privmsg    a - b false",
		"- foo-bar from #a@main (- b)":     "#a main  part foo-bar   - b false",
		"- foo from #a@main":               "#a main  part foo    false",
		"- foo by bar from #a@main ()":     "#a main  kick bar foo   false",
		"+ @foo (foo!~u@h) to #a@main":     "#a main  join foo   ~u@h false",
		"+ foo (foo) to #a@main":           "#a main  join foo    false",
		"Mode by irc.test: #a@main +o x":   "#a main  mode irc.test   +o x false",
		"Mode by : #a@main +o x":           "#a main  mode    +o x false",
		"! foo (a (b) c)":                  "   quit foo   a (b) c false",
		"foo -> bar":                       "   nick foo bar   false",
		"My nick is changed (foo -> bar)":  "   nick foo bar   true",
		">foo@sub< x":                      " sub foo privmsg    x true",
		")foo@sub( x":                      " sub foo notice    x true",
		"=irc.test= *** x":                 "  irc.test notice    *** x false",
		"Invited by foo: #a@main":          "#a main  invite foo   #a false",
	} {
		e, ok := parse("23:59:59 " + text)
		m := e.message
		if got := fmt.Sprint(e.channel, " ", e.network, " ", e.partner, " ", m.Kind, " ", m.Nick, " ", m.Target, "  ", m.Body, " ", m.Self); !ok || strings.Join(strings.Fields(got), " ") != strings.Join(strings.Fields(want), " ") {
			t.Errorf("%s:\n got  %q\n want %q", text, got, want)
		}
		if e.second != 24*60*60-1 {
			t.Errorf("%s: %d 秒", text, e.second)
		}
	}
	for _, bad := range []string{"", "x", "12:00:00", "24:00:00 a -> b", "12:60:00 a -> b", "12:00:60 a -> b", "12-00-00 a -> b", "1:00:00 a -> b", "12:00:0 a -> b", "12:00:00 a", "aa:bb:cc a -> b"} {
		if _, ok := parse(bad); ok {
			t.Errorf("%q を読めたことになった", bad)
		}
	}
}

// 1 対 1 の相手のネットワークと、そのときの自分の nick を補う。
func TestImportPrivate(t *testing.T) {
	db := open2(t)
	run(t, put(t, map[string]string{
		"priv/2026.12.27":    "12:00:00 -rin- 話しかけられた\n12:00:01 -Hazuki- こんにちは\n12:00:02 =rin= お知らせ\n12:00:03 =irc.test= サーバから\n12:00:04 =Taro= 送り主なし\n",
		"priv/2026.12.28":    "12:00:00 >rin@sub< 返事\n12:00:05 >hazuki@main< 改名した後\n12:00:06 =jiro= 送り主なし\n",
		"#a@main/2026.12.28": "12:00:01 + Taro (Taro!~t@h) to #a@main\n12:00:02 My nick is changed (Taro -> Jiro)\n12:00:03 + Jiro (Jiro!~t@h) to #a@main\n12:00:04 + taro (taro!~t@h) to #a@main\n12:00:05 - jiro by kuro from #a@main (x)\n",
		"#a@sub/2026.12.28":  "12:00:09 Mode by Taro: #a@sub +s\n12:00:10 >#a@sub:Saburo< x\n12:00:11 Mode by saburo: #a@sub +s\n12:00:12 ! Saburo (x)\n",
	}), db)
	convs := all(t, db)
	for name, want := range map[string]string{
		"rin@sub":     "rin:話しかけられた:false rin:お知らせ:false Taro:返事:true",
		"Hazuki@main": "Hazuki:こんにちは:false Jiro:改名した後:true",
		"main@main":   "irc.test:サーバから:false Taro:送り主なし:false jiro:送り主なし:false",
		"#a@main":     "Taro:~t@h:true Taro::true Jiro:~t@h:true taro:~t@h:false kuro:x:true",
		"#a@sub":      "Taro:+s:true Saburo:x:true saburo:+s:true Saburo:x:false",
	} {
		var got []string
		for _, m := range convs[name].list {
			got = append(got, fmt.Sprintf("%s:%s:%v", m.Nick, m.Body, m.Self))
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s:\n got  %s\n want %s", name, strings.Join(got, " "), want)
		}
	}
	if len(convs) != 5 {
		t.Errorf("会話: %v", convs)
	}
}
