// Package config は、設定ファイル(YAML)を読み込み、間違いを行番号つきで示す。
package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"

	"github.com/maniax-jp/webirc/internal/password"
)

// Config は、設定ファイルの全体。
type Config struct {
	Web      Web        `yaml:"web"`
	User     User       `yaml:"user"`
	Networks []*Network `yaml:"networks"`
	Auto     Auto       `yaml:"auto"`
	Log      Log        `yaml:"log"`
}

// Web は、画面を公開するための設定。
type Web struct {
	Listen   string `yaml:"listen"`
	BasePath string `yaml:"base_path"` // 前後に / を付けた形にそろえる
	AppName  string `yaml:"app_name"`

	PasswordHash    string `yaml:"password_hash"`
	PasswordHashEnv string `yaml:"password_hash_env"` // ハッシュを入れた環境変数の名前
}

// User は、IRC に名乗る名前。
type User struct {
	Nick string `yaml:"nick"`
	User string `yaml:"user"`
	Name string `yaml:"name"`
}

// Network は、つなぐ IRC ネットワーク。
type Network struct {
	Name        string   `yaml:"name"`
	Servers     []string `yaml:"servers"` // host:port の形にそろえる
	Encoding    string   `yaml:"encoding"`
	TLS         bool     `yaml:"tls"`
	TLSVerify   *bool    `yaml:"tls_verify"`
	Nick        string   `yaml:"nick"`
	PasswordEnv string   `yaml:"password_env"` // サーバパスワードを入れた環境変数の名前
	Channels    []string `yaml:"channels"`     // 「#名前」か「#名前 キー」

	SendInterval *int `yaml:"send_interval"` // 秒

	Password string `yaml:"-"`
}

// Auto は、自動処理の設定。
type Auto struct {
	NewChannelMode string `yaml:"new_channel_mode"`
	GiveOp         bool   `yaml:"give_op"`
	GiveOpWait     []int  `yaml:"give_op_wait"` // 秒
	RegainOp       bool   `yaml:"regain_op"`
	Title          Title  `yaml:"title"`
}

// Title は、URL のタイトルを投稿する機能の設定。
type Title struct {
	Enabled bool     `yaml:"enabled"`
	Exclude []string `yaml:"exclude"` // 「#チャンネル@ネットワーク」
}

// Log は、記録の設定。
type Log struct {
	Text bool `yaml:"text"`
}

// VerifyTLS は、サーバ証明書を検査するかを返す。
func (n *Network) VerifyTLS() bool { return n.TLSVerify == nil || *n.TLSVerify }

// SendEvery は、続けて送るときの間隔を返す。
func (n *Network) SendEvery() time.Duration {
	if n.SendInterval == nil {
		return 2 * time.Second
	}
	return time.Duration(*n.SendInterval) * time.Second
}

// Channel は、自動で参加するチャンネル。
type Channel struct {
	Name string
	Key  string
}

// AutoJoin は、自動で参加するチャンネルを、設定ファイルに書いた順に返す。
func (n *Network) AutoJoin() []Channel {
	list := make([]Channel, 0, len(n.Channels))
	for _, c := range n.Channels {
		name, key, _ := strings.Cut(c, " ")
		list = append(list, Channel{Name: name, Key: strings.TrimSpace(key)})
	}
	return list
}

// OpWait は、オペ権限を渡すまでに待つ時間の範囲を返す。
func (a *Auto) OpWait() (shortest, longest time.Duration) {
	return time.Duration(a.GiveOpWait[0]) * time.Second, time.Duration(a.GiveOpWait[1]) * time.Second
}

// 書かなかった項目の値。自動処理は、いまの tiarra と同じ動きを初期値にする。
func defaults() Config {
	return Config{
		Web:  Web{Listen: ":8080", BasePath: "/", AppName: "webirc"},
		Auto: Auto{NewChannelMode: "+sn", GiveOp: true, GiveOpWait: []int{2, 5}, RegainOp: true, Title: Title{Enabled: true}},
		Log:  Log{Text: true},
	}
}

// Problem は、設定ファイルの間違い。
type Problem struct {
	Line    int
	Message string
}

// Errors は、見つかった間違いの一覧。
type Errors []Problem

func (e Errors) Error() string {
	lines := make([]string, len(e))
	for i, p := range e {
		lines[i] = fmt.Sprintf("%d 行目: %s", p.Line, p.Message)
	}
	return strings.Join(lines, "\n")
}

// Load は、設定ファイルを読み込んで検査する。
func Load(path string) (*Config, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("設定ファイルを読めません: %w", err)
	}
	c, err := Parse(src, os.LookupEnv)
	if err != nil {
		return nil, fmt.Errorf("設定ファイル %s に間違いがあります\n%w", path, err)
	}
	return c, nil
}

// Parse は、設定ファイルの内容を読み取って検査する。getenv は環境変数を調べる関数。
func Parse(src []byte, getenv func(string) (string, bool)) (parsed *Config, err error) {
	defer func() {
		// 使っているライブラリは、書き方によっては異常終了する(値の代わりに「!」で始まる語だけを書いたときなど)。
		// 動いたまま読み直すこともあるので、ふつうの間違いとして扱う
		if recover() != nil {
			parsed, err = nil, Errors{{Line: 1, Message: "読み取れない書き方があります。書き方を見直してください"}}
		}
	}()
	c := defaults()
	file, err := decode(src, &c)
	if err != nil {
		return nil, Errors{decodeProblem(err)}
	}
	if isEmpty(file) {
		c = defaults() // 中身がないと初期値まで消えるので戻す。足りない項目は、この後の検査で示す
	}
	v := checker{file: file, getenv: getenv}
	v.check(&c)
	if len(v.problems) > 0 {
		slices.SortStableFunc(v.problems, func(a, b Problem) int { return cmp.Compare(a.Line, b.Line) })
		return nil, v.problems
	}
	return &c, nil
}

// decode は、YAML を読む。
func decode(src []byte, c *Config) (*ast.File, error) {
	err := yaml.NewDecoder(bytes.NewReader(src), yaml.Strict()).Decode(c)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return parser.ParseBytes(src, 0)
}

func isEmpty(file *ast.File) bool {
	for _, doc := range file.Docs {
		if doc.Body != nil && doc.Body.Type() != ast.NullType {
			return false
		}
	}
	return true
}

func decodeProblem(err error) Problem {
	var e yaml.Error
	if !errors.As(err, &e) {
		return Problem{Line: 1, Message: "YAML として読めません: " + err.Error()}
	}
	line := 1
	if t := e.GetToken(); t != nil && t.Position != nil {
		line = t.Position.Line
	}
	if _, ok := errors.AsType[*yaml.UnknownFieldError](err); ok {
		_, field, _ := strings.Cut(e.GetMessage(), "unknown field ")
		return Problem{Line: line, Message: "知らない項目です: " + strings.Trim(field, `"`)}
	}
	return Problem{Line: line, Message: "書き方が正しくありません: " + e.GetMessage()}
}

type checker struct {
	file     *ast.File
	getenv   func(string) (string, bool)
	problems Errors
}

// add は、path(例: $.networks[0].name)にある項目の間違いを記録する。
func (v *checker) add(path, format string, args ...any) {
	v.problems = append(v.problems, Problem{Line: v.line(path), Message: fmt.Sprintf(format, args...)})
}

// line は、項目がある行を返す。項目が書かれていなければ、それを含む項目の中身が始まる行を返す。
func (v *checker) line(path string) int {
	for path != "$" && path != "" {
		if p, err := yaml.PathString(path); err == nil {
			if node, err := p.FilterFile(v.file); err == nil && node != nil {
				if t := node.GetToken(); t != nil && t.Position != nil {
					return t.Position.Line
				}
			}
		}
		path = path[:max(strings.LastIndexAny(path, ".["), 0)]
	}
	return 1
}

var (
	basePathPattern = regexp.MustCompile(`^/([A-Za-z0-9._~-]+/)*$`)
	nickPattern     = regexp.MustCompile("^[A-Za-z\\[\\]\\\\`_^{|}][A-Za-z0-9\\[\\]\\\\`_^{|}-]*$")
	networkPattern  = regexp.MustCompile(`^[\p{L}\p{N}_.-]+$`)
	modePattern     = regexp.MustCompile(`^([+-][A-Za-z]+)+$`)
)

const missingQuote = "空の項目があります。# で始まる名前は \"#名前\" のように引用符で囲んでください(囲まないと # から後がコメントになります)"

// 名前の代わりに中身を書いてしまうこともあるので、書かれていた値は出さない。どこのことかは、行番号でわかる
const missingEnv = "ここに書いた名前の環境変数がありません(%s)"

func (v *checker) check(c *Config) {
	v.checkWeb(&c.Web)

	if c.User.Nick == "" {
		v.add("$.user.nick", "user.nick(IRC の nick)がありません")
	} else if !nickPattern.MatchString(c.User.Nick) {
		v.add("$.user.nick", "nick に使えない文字があります: %s", c.User.Nick)
	}
	c.User.User = cmp.Or(c.User.User, c.User.Nick)
	c.User.Name = cmp.Or(c.User.Name, c.User.Nick)
	if strings.ContainsAny(c.User.User, " \r\n\x00@") {
		v.add("$.user.user", "user.user に使えない文字があります: %q", c.User.User)
	}
	if strings.ContainsAny(c.User.Name, "\r\n\x00") {
		v.add("$.user.name", "user.name に改行は使えません")
	}

	if len(c.Networks) == 0 {
		v.add("$.networks", "networks(つなぐネットワーク)がありません")
	}
	names := map[string]bool{}
	for i, n := range c.Networks {
		path := fmt.Sprintf("$.networks[%d]", i)
		if n == nil {
			v.add(path, "空の項目があります")
			c.Networks[i] = &Network{}
			continue
		}
		v.checkNetwork(path, n, c.User.Nick)
		if n.Name != "" {
			if key := strings.ToLower(n.Name); names[key] {
				v.add(path+".name", "同じ名前のネットワークが 2 つあります: %s", n.Name)
			} else {
				names[key] = true
			}
		}
	}

	v.checkAuto(&c.Auto, names)
}

func (v *checker) checkWeb(w *Web) {
	if _, _, err := net.SplitHostPort(w.Listen); err != nil {
		v.add("$.web.listen", "web.listen は \":8080\" の形で書いてください: %s", w.Listen)
	}
	w.BasePath = "/" + strings.Trim(w.BasePath, "/") + "/"
	if w.BasePath == "//" {
		w.BasePath = "/"
	}
	if !basePathPattern.MatchString(w.BasePath) {
		v.add("$.web.base_path", "web.base_path に使えない文字があります: %s", w.BasePath)
	}
	if w.AppName == "" {
		v.add("$.web.app_name", "web.app_name が空です")
	}
	if w.PasswordHashEnv != "" {
		hash, ok := v.getenv(w.PasswordHashEnv)
		if !ok {
			v.add("$.web.password_hash_env", missingEnv, "パスワードのハッシュ")
			return
		}
		w.PasswordHash = strings.TrimSpace(hash)
	}
	const howto = "webirc hash-password で作れます"
	if w.PasswordHash == "" {
		v.add("$.web.password_hash", "web.password_hash(ログイン用パスワードのハッシュ)がありません。%s", howto)
	} else if password.Check(w.PasswordHash) != nil {
		// ハッシュも推測の手がかりになるので、書かれていた値は出さない
		v.add("$.web.password_hash", "web.password_hash の形が正しくありません。%s", howto)
	}
}

func (v *checker) checkNetwork(path string, n *Network, nick string) {
	if n.Name == "" {
		v.add(path+".name", "ネットワークの name(名前)がありません")
	} else if !networkPattern.MatchString(n.Name) {
		v.add(path+".name", "ネットワークの name に使えるのは、文字、数字、「_」「.」「-」だけです: %s", n.Name)
	}

	if len(n.Servers) == 0 {
		v.add(path+".servers", "servers(接続先)がありません")
	}
	port := 6667
	if n.TLS {
		port = 6697
	}
	for i, s := range n.Servers {
		address, err := serverAddress(s, port)
		if err != nil {
			v.add(fmt.Sprintf("%s.servers[%d]", path, i), "接続先は \"ホスト名:ポート番号\" の形で書いてください: %q", s)
			continue
		}
		n.Servers[i] = address
	}

	switch e := strings.ToLower(n.Encoding); e {
	case "":
		n.Encoding = "utf-8"
	case "utf-8", "iso-2022-jp":
		n.Encoding = e
	default:
		v.add(path+".encoding", "使えない文字コードです: %s(使えるのは utf-8 と iso-2022-jp)", n.Encoding)
	}

	if n.Nick == "" {
		n.Nick = nick
	} else if !nickPattern.MatchString(n.Nick) {
		v.add(path+".nick", "nick に使えない文字があります: %s", n.Nick)
	}

	if n.PasswordEnv != "" {
		value, ok := v.getenv(n.PasswordEnv)
		if !ok || value == "" {
			v.add(path+".password_env", missingEnv, n.Name+" のサーバパスワード")
		} else if strings.ContainsAny(value, "\r\n\x00") {
			v.add(path+".password_env", "環境変数 %s に改行が入っています", n.PasswordEnv)
		}
		n.Password = value
	}

	if n.SendInterval != nil && (*n.SendInterval < 0 || *n.SendInterval > 60) {
		v.add(path+".send_interval", "send_interval は 0 から 60 までの秒数で書いてください: %d", *n.SendInterval)
	}

	seen := map[string]bool{}
	for i, c := range n.Channels {
		at := fmt.Sprintf("%s.channels[%d]", path, i)
		name, key, _ := strings.Cut(c, " ") // キーは、誤りを知らせる文に出さない
		switch {
		case c == "":
			v.add(at, "%s", missingQuote)
		case name == "":
			v.add(at, "チャンネル名の前に空白があります")
		case !strings.ContainsAny(name[:1], "#&+!"):
			v.add(at, "チャンネル名は # などの記号で始めてください: %s", name)
		case strings.ContainsAny(c, ",\r\n\x00\a") || strings.Contains(strings.TrimSpace(key), " "):
			v.add(at, "チャンネル名かキーに、使えない文字があります: %q", name)
		case seen[strings.ToLower(name)]:
			v.add(at, "同じチャンネルが 2 回書かれています: %s", name)
		}
		seen[strings.ToLower(name)] = true
	}
}

func serverAddress(s string, defaultPort int) (string, error) {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		if strings.Contains(s, ":") && !strings.Contains(s, "::") || s == "" {
			return "", err
		}
		host, port = strings.Trim(s, "[]"), strconv.Itoa(defaultPort) // ポート番号を省いた場合
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(host, " /") {
		return "", errors.New("接続先の形が正しくない")
	}
	return net.JoinHostPort(host, port), nil
}

func (v *checker) checkAuto(a *Auto, networks map[string]bool) {
	if a.NewChannelMode != "" && !modePattern.MatchString(a.NewChannelMode) {
		v.add("$.auto.new_channel_mode", "auto.new_channel_mode は \"+sn\" の形で書いてください: %s", a.NewChannelMode)
	}
	if w := a.GiveOpWait; len(w) != 2 || w[0] < 0 || w[0] > w[1] || w[1] > 600 {
		v.add("$.auto.give_op_wait", "auto.give_op_wait は [2, 5] のように、短いほうと長いほうの秒数を書いてください")
	}
	for i, target := range a.Title.Exclude {
		at := fmt.Sprintf("$.auto.title.exclude[%d]", i)
		cut := strings.LastIndex(target, "@")
		switch {
		case target == "":
			v.add(at, "%s", missingQuote)
		case cut <= 0:
			v.add(at, "\"#チャンネル@ネットワーク\" の形で書いてください: %s", target)
		case !networks[strings.ToLower(target[cut+1:])]:
			v.add(at, "networks にないネットワークです: %s", target[cut+1:])
		}
	}
}
