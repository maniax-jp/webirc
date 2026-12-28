package config

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maniax-jp/webirc/internal/password"
)

var testHash = password.Hash("test")

func env(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := values[name]
		return v, ok
	}
}

// 間違いのない最小の設定。
func minimal() string {
	return `web:
  password_hash: "` + testHash + `"
user:
  nick: Taro
networks:
  - name: main
    servers: ["irc.example.com:6667"]
`
}

func TestMinimal(t *testing.T) {
	c, err := Parse([]byte(minimal()), env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Web.Listen != ":8080" || c.Web.BasePath != "/" || c.Web.AppName != "webirc" {
		t.Errorf("web の初期値が違う: %+v", c.Web)
	}
	if c.User.User != "Taro" || c.User.Name != "Taro" {
		t.Errorf("user の初期値が違う: %+v", c.User)
	}
	n := c.Networks[0]
	if n.Encoding != "utf-8" || n.Nick != "Taro" || !n.VerifyTLS() || n.Password != "" {
		t.Errorf("network の初期値が違う: %+v", n)
	}
	a := c.Auto
	if a.NewChannelMode != "+sn" || !a.GiveOp || !a.RegainOp || !a.Title.Enabled || !c.Log.Text {
		t.Errorf("auto と log の初期値が違う: %+v %+v", a, c.Log)
	}
	if shortest, longest := a.OpWait(); shortest != 2*time.Second || longest != 5*time.Second {
		t.Errorf("オペ権限を渡すまでの待ち時間が違う: %v %v", shortest, longest)
	}
}

func TestFull(t *testing.T) {
	src := `web:
  listen: "127.0.0.1:9000"
  base_path: /webirc
  app_name: 家の IRC
  password_hash_env: LOGIN_HASH
user:
  nick: Taro
  user: taro
  name: たろう
networks:
  - name: main
    servers: ["irc1.example.com:6667", "irc2.example.com", "[2001:db8::1]:6668"]
    channels: ["#雑談", "#秘密の部屋 aikotoba"]
  - name: sub
    servers: ["irc.example.net"]
    encoding: ISO-2022-JP
    tls: true
    tls_verify: false
    nick: Taro2
    password_env: SUB_PASSWORD
    send_interval: 0
auto:
  new_channel_mode: ""
  give_op: false
  give_op_wait: [0, 1]
  regain_op: false
  title:
    enabled: false
    exclude: ["#雑談@main"]
log:
  text: false
`
	c, err := Parse([]byte(src), env(map[string]string{"SUB_PASSWORD": "himitsu", "LOGIN_HASH": testHash + "\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Web.BasePath != "/webirc/" || c.Web.PasswordHash != testHash {
		t.Errorf("web が違う: %+v", c.Web)
	}
	main, sub := c.Networks[0], c.Networks[1]
	if want := []string{"irc1.example.com:6667", "irc2.example.com:6667", "[2001:db8::1]:6668"}; !slices.Equal(main.Servers, want) {
		t.Errorf("接続先が違う: %q", main.Servers)
	}
	if want := []Channel{{Name: "#雑談"}, {Name: "#秘密の部屋", Key: "aikotoba"}}; !slices.Equal(main.AutoJoin(), want) {
		t.Errorf("自動参加が違う: %+v", main.AutoJoin())
	}
	if sub.Servers[0] != "irc.example.net:6697" || sub.Encoding != "iso-2022-jp" || sub.VerifyTLS() || sub.Nick != "Taro2" || sub.Password != "himitsu" {
		t.Errorf("sub が違う: %+v", sub)
	}
	if main.SendEvery() != 2*time.Second || sub.SendEvery() != 0 {
		t.Errorf("送信の間隔が違う: %v, %v", main.SendEvery(), sub.SendEvery())
	}
	if a := c.Auto; a.NewChannelMode != "" || a.GiveOp || a.RegainOp || a.Title.Enabled || c.Log.Text {
		t.Errorf("止めた機能が止まっていない: %+v %+v", a, c.Log)
	}
}

// T102: 書き間違いは、行番号と理由を示す。
func TestMistakes(t *testing.T) {
	base := minimal() // 7 行。続きは 8 行目から
	for name, c := range map[string]struct {
		src  string
		line int
		want string
	}{
		"引用符のないチャンネル名":     {base + "    channels:\n      - \"#a\"\n      - #雑談\n", 10, "引用符"},
		"引用符のない除外チャンネル":    {base + "auto:\n  title:\n    exclude:\n      - #雑談@main\n", 11, "引用符"},
		"知らない項目":           {base + "    chanels: [\"#a\"]\n", 8, "知らない項目です: chanels"},
		"知らない項目(一番上)":      {base + "irc:\n  nick: a\n", 8, "知らない項目です: irc"},
		"同じ名前のネットワーク":      {base + "  - name: Main\n    servers: [\"b.example.com:6667\"]\n", 8, "同じ名前のネットワーク"},
		"使えない文字コード":        {base + "    encoding: shift_jis\n", 8, "使えない文字コードです: shift_jis"},
		"# のないチャンネル名":      {base + "    channels: [\"雑談\"]\n", 8, "# などの記号"},
		"同じチャンネル":          {base + "    channels:\n      - \"#Abc\"\n      - \"#abc\"\n", 10, "2 回"},
		"チャンネル名のカンマ":       {base + "    channels: [\"#a,#b\"]\n", 8, "使えない文字"},
		"送信の間隔":            {base + "    send_interval: -1\n", 8, "send_interval"},
		"環境変数がない":          {base + "    password_env: NOT_SET\n", 8, "環境変数がありません(main のサーバパスワード)"},
		"環境変数の名前の代わりに中身":   {base + "    password_env: my-secret-word\n", 8, "環境変数がありません"},
		"# のない名前とキー":       {base + "    channels: [\"雑談 my-secret-word\"]\n", 8, "# などの記号で始めてください: 雑談"},
		"キーの中の空白":          {base + "    channels: [\"#a my-secret-word b\"]\n", 8, "使えない文字があります: \"#a\""},
		"知らないネットワークを除外":    {base + "auto:\n  title:\n    exclude: [\"#a@sub\"]\n", 10, "networks にない"},
		"待ち時間が逆":           {base + "auto:\n  give_op_wait: [5, 2]\n", 9, "give_op_wait"},
		"モードの形":            {base + "auto:\n  new_channel_mode: sn\n", 9, "new_channel_mode"},
		"数字の場所に文字":         {base + "auto:\n  give_op_wait: [a, b]\n", 9, "書き方が正しくありません"},
		"YAML の書き間違い":      {base + "log: [\n", 8, "書き方が正しくありません"},
		"ライブラリが異常終了する書き方":  {base + "    channels: !a\n", 1, "読み取れない書き方"},
		"チャンネル名の前の空白":      {base + "    channels: [\" #a my-secret-word\"]\n", 8, "前に空白"},
		"空白だけのチャンネル名":      {base + "    channels: [\" \"]\n", 8, "前に空白"},
		"同じ項目が 2 回":        {base + "user:\n  nick: b\n", 8, "書き方が正しくありません"},
		"接続先のポート番号":        {strings.Replace(base, "example.com:6667", "example.com:abc", 1), 7, "ホスト名:ポート番号"},
		"接続先が空":            {strings.Replace(base, `["irc.example.com:6667"]`, "[]", 1), 7, "servers"},
		"nick に使えない文字":     {strings.Replace(base, "nick: Taro", "nick: 太郎", 1), 4, "nick に使えない文字"},
		"nick がない":         {strings.Replace(base, "nick: Taro", "name: Taro", 1), 4, "user.nick"},
		"ハッシュではなく平文のパスワード": {strings.Replace(base, testHash, "my-secret-word", 1), 2, "hash-password"},
		"ネットワークの名前に使えない文字": {strings.Replace(base, "name: main", "name: a@b", 1), 6, "name に使える"},
		"公開パスに使えない文字":      {strings.Replace(base, "web:\n", "web:\n  base_path: /a b/\n", 1), 2, "base_path"},
		"ネットワークが空の項目":      {base + "  -\n", 8, "空の項目"},
		"待ち受けの形":           {strings.Replace(base, "web:\n", "web:\n  listen: 8080\n", 1), 2, "web.listen"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(c.src), env(nil))
			problems, ok := err.(Errors)
			if !ok || len(problems) != 1 {
				t.Fatalf("間違いが 1 件にならない: %v", err)
			}
			if p := problems[0]; p.Line != c.line || !strings.Contains(p.Message, c.want) {
				t.Errorf("got %d 行目「%s」, want %d 行目「…%s…」", p.Line, p.Message, c.line, c.want)
			}
			if strings.Contains(err.Error(), "my-secret-word") {
				t.Error("秘密の値がエラーに出ている")
			}
		})
	}
}

func TestSeveralMistakes(t *testing.T) {
	_, err := Parse([]byte(""), env(nil))
	problems, _ := err.(Errors)
	if len(problems) != 3 {
		t.Errorf("空のファイルでは、足りない 3 項目をまとめて示す: %v", err)
	}
}

// 項目の見出しだけを書いたとき(中身をすべてコメントにしたときなど)は、書かなかったのと同じに扱う。
func TestEmptySections(t *testing.T) {
	for name, extra := range map[string]string{
		"auto が空":   "auto:\n  # give_op: true\n",
		"title が空":  "auto:\n  title:\n",
		"log が空":    "log:\n",
		"値が空":       "auto:\n  give_op:\n  new_channel_mode:\n  give_op_wait:\n  title:\n    enabled:\n    exclude:\nlog:\n  text:\n",
		"チルダで空を書いた": "auto: ~\nlog: null\n",
	} {
		t.Run(name, func(t *testing.T) {
			c, err := Parse([]byte(minimal()+extra), env(nil))
			if err != nil {
				t.Fatal(err)
			}
			a := c.Auto
			if a.NewChannelMode != "+sn" || !a.GiveOp || !a.RegainOp || !a.Title.Enabled || !c.Log.Text || len(a.GiveOpWait) != 2 {
				t.Errorf("初期値が消えている: %+v %+v", a, c.Log)
			}
		})
	}
}

func TestExampleFile(t *testing.T) {
	src, err := os.ReadFile("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// 見本のハッシュは説明用の文字なので、本物に置き換えて読む
	text := strings.Replace(string(src), "argon2id:ここに貼り付ける", testHash, 1)
	if _, err := Parse([]byte(text), env(nil)); err != nil {
		t.Errorf("設定の見本に間違いがある:\n%v", err)
	}
}
