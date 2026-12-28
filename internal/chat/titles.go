package chat

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/store"
)

// 発言の中の URL のタイトルを調べて、チャンネルに投稿する

const (
	titlesPerSpeech = 3
	maxTitles       = 10               // これを超える分は調べない。URL を続けて貼られたときに、自分の発言が長く待たされないようにする
	titleWait       = 30 * time.Second // 発言からこれより遅れたら、投稿しない
)

// 区切り方は、画面(web/src/format.ts)と合わせる。
var urlPattern = regexp.MustCompile(`(?i)\bh?ttps?://[\w\-.~:/?#\[\]@!$&'()*+,;=%]+`)

// findURLs は、文の中の URL を返す。末尾の句読点と、対になっていない閉じかっこは含めない。
func findURLs(text string) []string {
	var found []string
	for _, s := range urlPattern.FindAllString(text, -1) {
		for {
			last := s[len(s)-1]
			unbalanced := last == ')' && strings.Count(s, ")") > strings.Count(s, "(") ||
				last == ']' && strings.Count(s, "]") > strings.Count(s, "[")
			if !unbalanced && !strings.ContainsRune(".,:;!?'*", rune(last)) {
				break
			}
			s = s[:len(s)-1]
		}
		scheme, rest, ok := strings.Cut(s, "://")
		if !ok || rest == "" || rest[0] == '/' {
			continue
		}
		scheme = strings.ToLower(scheme)
		if scheme[0] == 't' { // 「http」の h を省いた書き方
			scheme = "h" + scheme
		}
		found = append(found, scheme+"://"+rest)
	}
	return found
}

// hostOf は、記録に出してもよいところとして、URL のホストの名前だけを返す。
func hostOf(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return "(読めない URL)"
	}
	return u.Hostname()
}

// postTitles は、発言の中の URL のタイトルを裏で調べ、URL の順に投稿する。
func (h *Hub) postTitles(c *conversation, text string) {
	if h.title == nil || !h.cfg.Auto.Title.Enabled || !c.isChannel() || h.untitled(c) {
		return
	}
	urls := findURLs(irc.StripFormat(text))
	urls = urls[:min(len(urls), titlesPerSpeech, max(0, maxTitles-h.titles))]
	if len(urls) == 0 {
		return
	}
	h.titles += len(urls)
	ctx, cancel := context.WithTimeout(h.working, titleWait)
	titles := make([]chan string, len(urls))
	for i, link := range urls {
		titles[i] = make(chan string, 1)
		h.clients.Go(func() {
			title, err := h.title(ctx, link)
			if err != nil {
				h.log.Info("タイトルを調べられない", "ホスト", hostOf(link), "理由", err)
			}
			titles[i] <- title
		})
	}
	h.clients.Go(func() {
		defer cancel()
		for _, title := range titles {
			text := <-title
			h.post(func() {
				if text == "" || !h.notice(c, text) {
					h.titles--
				}
			})
		}
	})
}

// untitled は、タイトルを投稿しないように設定されたチャンネルかを返す。
func (h *Hub) untitled(c *conversation) bool {
	return slices.ContainsFunc(h.cfg.Auto.Title.Exclude, func(target string) bool {
		cut := strings.LastIndex(target, "@")
		return strings.EqualFold(target[cut+1:], c.Network) && c.net.features.same(target[:cut], c.Name)
	})
}

// notice は、タイトルを NOTICE で送る。送れない文字は置き換え、1 行に収まらない分は省く。
func (h *Hub) notice(c *conversation, text string) bool {
	if h.cannotSpeak(c) != nil {
		return false
	}
	charset := c.net.charset()
	text = charset.Approximate(text)
	if room := c.room(store.Notice); len(charset.Split(text, room)) > 1 {
		const more = "…"
		text = charset.Split(text, room-len(charset.Encode(more)))[0] + more
	}
	h.notices++
	key := fmt.Sprintf("auto/%d", h.notices) // 画面が付ける識別子には「/」が入らないので、重ならない
	return h.queue(key, &send{conv: c, kind: store.Notice, parts: []part{{text: text}}}) == nil
}
