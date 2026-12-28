package chat

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maniax-jp/webirc/internal/config"
	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/irctest"
)

const golden = "../textlog/testdata/tiarra/"

// logs は、書かれたテキストログを、フォルダごとにつなげて返す。
func (w *world) logs() map[string]string {
	w.t.Helper()
	synctest.Wait()
	files := map[string]string{}
	err := filepath.WalkDir(w.logDir(), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		files[filepath.Base(filepath.Dir(path))] += string(body)
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		w.t.Fatal(err)
	}
	return files
}

func (w *world) expectLogs(want map[string]string) {
	w.t.Helper()
	w.compareLogs(want, func(a, b string) bool { return a == b })
}

func (w *world) compareLogs(want map[string]string, same func(a, b string) bool) {
	w.t.Helper()
	got := w.logs()
	for folder := range got {
		if _, ok := want[folder]; !ok {
			w.t.Errorf("余計なログ %s:\n%s", folder, got[folder])
		}
	}
	for folder, body := range want {
		a, b := strings.Split(got[folder], "\n"), strings.Split(body, "\n")
		for i := range max(len(a), len(b)) {
			if i >= len(a) || i >= len(b) || !same(a[i], b[i]) {
				w.t.Errorf("%s の %d 行目から違う\n got  %q\n want %q", folder, i+1, a[i:min(i+3, len(a))], b[i:min(i+3, len(b))])
				break
			}
		}
	}
}

// recorded は、本物の tiarra とサーバの間で流れた 1 行。
type recorded struct {
	at      time.Time
	network string
	mark    string // 「<<」は tiarra が受け取った行、「>>」は送った行、「--」は接続と切断
	line    string // 文字コードは、流れたときのまま
}

func readRecord(t *testing.T, network string) []recorded {
	t.Helper()
	data, err := os.ReadFile(golden + network + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	var list []recorded
	for text := range strings.Lines(string(data)) {
		text = strings.TrimRight(text, "\n")
		at, err := time.ParseInLocation("15:04:05.000", text[:12], time.Local)
		if err != nil {
			t.Fatal(err)
		}
		at = time.Date(2000, 1, 1, at.Hour(), at.Minute(), at.Second(), at.Nanosecond(), time.Local)
		list = append(list, recorded{at, network, text[13:15], text[16:]})
	}
	return list
}

// readLogs は、本物の tiarra が書いたログを、フォルダごとに返す。
func readLogs(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile(golden + "log.txt")
	if err != nil {
		t.Fatal(err)
	}
	logs, folder := map[string]string{}, ""
	for line := range strings.Lines(string(data)) {
		if name, ok := strings.CutPrefix(line, "==> "); ok {
			folder = strings.TrimSuffix(name, " <==\n")
			continue
		}
		logs[folder] += line
	}
	return logs
}

// T45: 本物の tiarra が受け取った行と送った行を、同じ順番と時刻で流すと、同じログができる。
func TestTextLogLikeTiarra(t *testing.T) {
	record := append(readRecord(t, "main"), readRecord(t, "sub")...)
	slices.SortStableFunc(record, func(a, b recorded) int { return a.at.Compare(b.at) })
	main, sub := networkConfig("main", "#雑談", "#ゲームの話"), networkConfig("sub", "#避難所")
	sub.Encoding = "iso-2022-jp"
	cfg := testConfig(main, sub)
	cfg.Log.Text = true
	for _, n := range cfg.Networks {
		n.SendInterval = new(0)
	}
	path := filepath.Join(t.TempDir(), "webirc.db")
	synctest.Test(t, func(t *testing.T) {
		w := &world{t: t, cfg: cfg, path: path, servers: map[string]*irctest.Server{}}
		conns := map[string]*irctest.Conn{}
		for _, n := range cfg.Networks {
			w.servers[n.Servers[0]] = irctest.NewServer(t)
		}
		time.Sleep(time.Until(record[0].at.Add(-time.Second)))
		w.start()
		defer func() { w.stop() }()
		for i, r := range record {
			time.Sleep(time.Until(r.at))
			switch {
			case r.mark == "--" && r.line == "接続":
				// 切れた後につなぎ直すのは、webirc のほうが 1 秒遅い。参加する前なので、ログには影響しない
				conns[r.network] = w.servers[r.network+":6667"].Accept()
			case r.mark == "--":
				conns[r.network].Close()
			case r.mark == "<<":
				conns[r.network].Send(r.line)
			default:
				w.repeat(r, i)
			}
			synctest.Wait()
		}
		// 記録した機械の時計がときどき巻き戻ったのと、webirc のほうがつなぎ直すのが 1 秒遅いので、1 秒までの違いは許す
		w.compareLogs(readLogs(t), func(a, b string) bool {
			if a == "" || b == "" {
				return a == b
			}
			got, _ := time.Parse(time.TimeOnly, a[:8])
			want, err := time.Parse(time.TimeOnly, b[:8])
			return a[8:] == b[8:] && err == nil && got.Sub(want).Abs() <= time.Second
		})
	})
}

// repeat は、tiarra に送らせた発言を、webirc からも送る。
func (w *world) repeat(r recorded, i int) {
	w.t.Helper()
	line, home := r.line, "#雑談"
	if r.network == "sub" {
		line, home = irc.JIS.Decode([]byte(line)), "#避難所"
	}
	m, _ := irc.Parse(line)
	if m.Command != "PRIVMSG" && m.Command != "NOTICE" {
		return // 参加やモードの変更の結果は、サーバから届く行でわかる
	}
	to, text := m.Param(0), m.Param(1)
	if to[0] == '#' {
		home = to
	}
	if action, ok := strings.CutPrefix(text, actionStart); ok {
		text = "/me " + strings.TrimSuffix(action, actionEnd)
	} else if strings.HasPrefix(text, "\x01") {
		return // CTCP への自動の返事
	} else if m.Command == "NOTICE" || to[0] != '#' {
		text = cmp.Or(map[string]string{"NOTICE": "/notice "}[m.Command], "/msg ") + to + " " + text
	}
	if result, err := w.send(w.conv(r.network, home).ID, text, fmt.Sprintf("r%d", i)); err != nil || !result.Queued {
		w.t.Fatalf("%q を送れない: %+v, %v", text, result, err)
	}
}

// T45: tiarra では壊れていたか、本物では起こしにくいもの。
func TestTextLogOddLines(t *testing.T) {
	cfg := testConfig(networkConfig("main", "#a"))
	cfg.Log.Text = true
	play(t, cfg, func(t *testing.T, w *world) {
		c := w.connect("main")
		c.Send(
			":kuro!~k@h NOTICE @#a :権限のある人だけへ",
			":Taro MODE Taro :+i",
			":kuro!~k@h QUIT :Killed (oper (だめ))",
			":shiro!~s@h JOIN #a", ":shiro!~s@h JOIN #b", // 入っていないチャンネルの出入りは、普通は届かない
			":shiro!~s@h NICK midori",
			":irc.test 401 Taro nobody :No such nick",
		)
		now := time.Now().Format("15:04:05 ")
		w.expectLogs(map[string]string{
			"#a@main": now + "+ Taro (Taro!~taro@client.test) to #a@main\n" +
				now + "(#a@main:kuro) 権限のある人だけへ\n" +
				now + "! kuro (Killed (oper (だめ)))\n" +
				now + "+ shiro (shiro!~s@h) to #a@main\n" +
				now + "shiro -> midori\n",
			"#b@main": now + "+ shiro (shiro!~s@h) to #b@main\n",
		})
	})
}

// T47: ログを書けなくても、IRC と画面は動き続ける。知らせるのは、書けなくなったときの 1 回だけ。
func TestTextLogFailure(t *testing.T) {
	cfg := testConfig(networkConfig("main", "#a", "#b"))
	cfg.Log.Text = true
	play(t, cfg, func(t *testing.T, w *world) {
		c := w.connect("main")
		folder := filepath.Join(w.logDir(), "#a@main")
		if err := os.RemoveAll(folder); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(folder, nil, 0o644); err != nil { // 同じ名前のファイルがあるので、フォルダを作れない
			t.Fatal(err)
		}
		c.Send(":kuro!~k@h PRIVMSG #a :一", ":kuro!~k@h PRIVMSG #b :二", ":kuro!~k@h PRIVMSG #a :三")
		w.send(w.conv("main", "#a").ID, "四", "x1")
		c.Expect("PRIVMSG #a 四")
		w.expectHistory(w.conv("main", "#a").ID, "join Taro ~taro@client.test", "privmsg kuro 一", "privmsg kuro 三", "privmsg Taro 四")
		if alerts := events[map[string]string](w, "alert"); len(alerts) != 1 || !strings.HasPrefix(alerts[0]["text"], "テキストログを書けません: ") {
			t.Errorf("知らせ: %q", alerts)
		}
		if got := w.logs()["#b@main"]; !strings.HasSuffix(got, " 二\n") {
			t.Errorf("ほかのチャンネル: %q", got)
		}

		os.Remove(folder)
		c.Send(":kuro!~k@h PRIVMSG #a :五")
		if got := w.logs()["#a@main"]; got != time.Now().Format("15:04:05 ")+"<#a@main:kuro> 五\n" {
			t.Errorf("直った後: %q", got)
		}
		os.RemoveAll(folder)
		os.WriteFile(folder, nil, 0o644)
		c.Send(":kuro!~k@h PRIVMSG #a :六")
		synctest.Wait()
		if alerts := events[map[string]string](w, "alert"); len(alerts) != 1 {
			t.Errorf("また書けなくなったとき: %q", alerts)
		}
	})
}

// 設定で止めると、何も書かない。
func TestTextLogOff(t *testing.T) {
	play(t, &config.Config{User: config.User{Nick: "Taro", User: "taro"}, Networks: []*config.Network{networkConfig("main", "#a")}}, func(t *testing.T, w *world) {
		w.connect("main").Send(":kuro!~k@h PRIVMSG #a :一")
		w.expectLogs(nil)
	})
}
