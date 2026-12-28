// Package title は、URL が指すページのタイトルを調べる。
package title

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	atOnce    = 2
	timeLimit = 10 * time.Second
	sizeLimit = 1 << 20
	redirects = 5
)

// 名乗るブラウザ。知らないプログラムを断るサイトがあるので、いまの tiarra と同じように、普通のブラウザの名前を使う。
const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36"

// Fetcher は、タイトルを調べる。
type Fetcher struct {
	client *http.Client
	slots  chan struct{}
}

// New は、Fetcher を作る。サーバの内部や LAN にはつながない。
func New() *Fetcher { return newFetcher(guarded(nil, reachable)) }

type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

func newFetcher(dial dialFunc) *Fetcher {
	return &Fetcher{
		slots: make(chan struct{}, atOnce),
		client: &http.Client{
			// 環境変数で指定されたプロキシは使わない。使うと、つなぐ相手を確かめられない
			Transport: &http.Transport{DialContext: dial, ForceAttemptHTTP2: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 256 << 10},
			CheckRedirect: func(_ *http.Request, via []*http.Request) error {
				if len(via) > redirects {
					return errors.New("転送が多すぎます")
				}
				return nil
			},
		},
	}
}

// Title は、link が指すページのタイトルを返す。タイトルがなければ空を返す。
func (f *Fetcher) Title(ctx context.Context, link string) (string, error) {
	u, err := url.Parse(link)
	if err != nil {
		return "", err
	}
	select {
	case f.slots <- struct{}{}:
		defer func() { <-f.slots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, timeLimit)
	defer cancel()
	var title string
	switch host := strings.ToLower(u.Hostname()); {
	case isX(host):
		title, err = f.x(ctx, link)
	case isYouTubeVideo(host, u):
		title, err = f.youTube(ctx, link)
	default:
		title, err = f.page(ctx, link)
	}
	if e, ok := errors.AsType[*url.Error](err); ok {
		err = e.Err // URL は発言の一部なので、記録に出ないようにする
	}
	return clean(title), err
}

func (f *Fetcher) get(ctx context.Context, link string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	request.Header.Set("Accept-Language", "ja,en;q=0.8")
	response, err := f.client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("サーバの返事: %s", response.Status)
	}
	return response, nil
}

// page は、普通のページのタイトルを返す。
func (f *Fetcher) page(ctx context.Context, link string) (string, error) {
	response, err := f.get(ctx, link)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	contentType := response.Header.Get("Content-Type")
	if contentType != "" && !strings.Contains(strings.ToLower(contentType), "html") {
		return "", nil
	}
	// タイトルが見つかるまで、少しずつ読む
	var body []byte
	rest := io.LimitReader(response.Body, sizeLimit)
	for size := int64(16 << 10); ; size *= 2 {
		more, err := io.ReadAll(io.LimitReader(rest, size))
		body = append(body, more...)
		end := err != nil || int64(len(more)) < size
		if contentType == "" && !strings.Contains(http.DetectContentType(body), "html") {
			return "", err
		}
		if end || bytes.Contains(bytes.ToLower(body), []byte("</title")) {
			if title := find(decode(body, contentType)); title != "" || end {
				return title, err
			}
		}
	}
}

var titleTag = regexp.MustCompile(`(?is)<title(?:\s[^<>]*)?>(.*?)</title\s*>`)

// strip は、コメントと、script、style、svg を除く。中に <title> があっても、ページのタイトルではない。
// わざと作られたページでも時間がかからないように、前から 1 回だけ調べる。
func strip(page string) string {
	lower := []byte(page) // 文字の位置が変わらないように、半角の英字だけを小文字にする
	for i, c := range lower {
		if 'A' <= c && c <= 'Z' {
			lower[i] = c + 'a' - 'A'
		}
	}
	missing := map[string]bool{} // この先にはもうないもの。何度も探さないように、覚えておく
	after := func(mark string, from int) int {
		if from < 0 || missing[mark] {
			return -1
		}
		i := bytes.Index(lower[from:], []byte(mark))
		if i < 0 {
			missing[mark] = true
			return -1
		}
		return from + i + len(mark)
	}
	var b strings.Builder
	kept := 0 // ここまでは、残すか除くかが決まった
	for at := after("<", 0); at >= 0; at = after("<", at) {
		end := -1
		switch rest := lower[at:]; {
		case bytes.HasPrefix(rest, []byte("!--")):
			end = after("-->", at+3)
		case isTag(rest, "script"):
			end = after(">", after("</script", at))
		case isTag(rest, "style"):
			end = after(">", after("</style", at))
		case isTag(rest, "svg"):
			end = after(">", after("</svg", at))
		}
		if end >= 0 {
			b.WriteString(page[kept : at-1])
			kept, at = end, end
		}
	}
	b.WriteString(page[kept:])
	return b.String()
}

// isTag は、「<」の後が、その名前のタグかを調べる。
func isTag(rest []byte, name string) bool {
	rest, ok := bytes.CutPrefix(rest, []byte(name))
	return ok && (len(rest) == 0 || bytes.IndexByte([]byte(" \t\r\n\f/>"), rest[0]) >= 0)
}

func find(page string) string {
	m := titleTag.FindStringSubmatch(strip(page))
	if m == nil {
		return ""
	}
	return html.UnescapeString(m[1])
}

// clean は、改行などの制御文字を空白に置き換え、続いた空白を 1 つにする。見えない文字は除く。
func clean(title string) string {
	const joiner = '\u200d' // 絵文字をつなぐ文字
	var b strings.Builder
	space := false
	for _, r := range title {
		if r != '　' && unicode.IsSpace(r) || unicode.IsControl(r) {
			space = true
			continue
		}
		if r != joiner && unicode.Is(unicode.Cf, r) {
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// ---- 専用の問い合わせ先を使うサイト ----

func (f *Fetcher) embed(ctx context.Context, service, link string, answer any) error {
	response, err := f.get(ctx, service+"?format=json&url="+url.QueryEscape(link))
	if err != nil {
		return err
	}
	defer response.Body.Close()
	return json.NewDecoder(io.LimitReader(response.Body, sizeLimit)).Decode(answer)
}

func isX(host string) bool {
	host = strings.TrimPrefix(strings.TrimPrefix(host, "www."), "mobile.")
	return host == "x.com" || host == "twitter.com"
}

var (
	anchor    = regexp.MustCompile(`(?is)<a\s[^>]*?href="([^"]*)"[^>]*>(.*?)</a>`)
	lineBreak = regexp.MustCompile(`(?i)<br\s*/?>`)
	anyTag    = regexp.MustCompile(`(?s)<[^>]*>`)
	xLink     = regexp.MustCompile(`^https?://(?:x|twitter)\.com(?:/|$)`)
)

// x は、X の投稿の本文と、投稿した人、日付を返す。
func (f *Fetcher) x(ctx context.Context, link string) (string, error) {
	var answer struct{ HTML string }
	if err := f.embed(ctx, "https://publish.x.com/oembed", link, &answer); err != nil {
		return "", err
	}
	text := strip(answer.HTML)
	text = anchor.ReplaceAllStringFunc(text, func(tag string) string {
		m := anchor.FindStringSubmatch(tag)
		if xLink.MatchString(m[1]) { // 投稿の日付、ハッシュタグ、相手の名前
			return m[2]
		}
		return m[1] + " " // 省略された見た目ではなく、開ける URL にする
	})
	text = anyTag.ReplaceAllString(lineBreak.ReplaceAllString(text, " "), "")
	return html.UnescapeString(text), nil
}

func isYouTubeVideo(host string, u *url.URL) bool {
	switch strings.TrimPrefix(strings.TrimPrefix(host, "www."), "m.") {
	case "youtu.be":
		return len(u.Path) > 1
	case "youtube.com", "music.youtube.com":
		return u.Path == "/watch" || strings.HasPrefix(u.Path, "/shorts/") || strings.HasPrefix(u.Path, "/live/")
	}
	return false
}

func (f *Fetcher) youTube(ctx context.Context, link string) (string, error) {
	var answer struct{ Title string }
	if err := f.embed(ctx, "https://www.youtube.com/oembed", link, &answer); err != nil || answer.Title == "" {
		return "", err
	}
	return answer.Title + " - YouTube", nil
}
