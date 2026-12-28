package textlog

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding"

	"github.com/maniax-jp/webirc/internal/charset"
	"github.com/maniax-jp/webirc/internal/irc"
	"github.com/maniax-jp/webirc/internal/store"
)

// Options は、取り込み方の指定。
type Options struct {
	Networks []Network             // 設定ファイルにあるネットワーク
	Progress func(year, count int) // 1 年分を読み終えるたびに呼ぶ
}

// Network は、設定ファイルにあるネットワークの名前と、そこでの自分の nick。
type Network struct{ Name, Nick string }

// Report は、取り込んだ結果。
type Report struct {
	Imported      int            // 取り込んだ行
	First, Last   time.Time      // 取り込んだ最初と最後の行の時刻
	Conversations int            // 取り込んだ行のある会話
	Recorded      int            // webirc も記録しているので、取り込まなかった行
	Requests      int            // 画面に出さない CTCP の要求と返事なので、取り込まなかった行
	Converted     Lines          // UTF-8 ではなかったので、文字コードを見分けて読んだ行
	Unreadable    Lines          // 読めなかった行
	Unknown       map[string]int // 設定ファイルにないネットワークと、その行の数
}

// Lines は、行の数と、その例。
type Lines struct {
	Count    int
	Examples []string
}

const maxExamples = 5

func (l *Lines) add(file string, n int, text string) {
	l.Count++
	if len(l.Examples) < maxExamples {
		if r := []rune(text); len(r) > 80 {
			text = string(r[:80]) + "…"
		}
		l.Examples = append(l.Examples, fmt.Sprintf("%s:%d: %s", file, n, text))
	}
}

// Import は、dir にある tiarra のログを取り込む。前に取り込んだ分は、入れ直す。webirc が動いていないときに使う。
func Import(dir string, db *store.Store, o Options) (*Report, error) {
	days, most, err := list(dir)
	if err != nil {
		return nil, err
	}
	im := &importer{dir: dir, o: o, convs: map[string]*store.Conversation{}, used: map[int64]bool{}, nicks: map[string]string{}}
	im.report.Unknown = map[string]int{}
	for _, n := range o.Networks {
		im.nicks[n.Name] = n.Nick
	}
	if im.partners, err = partners(dir); err != nil {
		return nil, err
	}
	saved, err := db.Conversations()
	if err != nil {
		return nil, err
	}
	for _, c := range saved {
		im.convs[key(c.Kind, c.Network, c.Name)] = &c
	}
	if im.started, err = db.Started(); err != nil {
		return nil, err
	}
	err = db.Import(most, func(to *store.Importer) error {
		im.to = to
		count := 0
		for i, day := range days {
			if err := im.day(day); err != nil {
				return err
			}
			year := day.date.Year()
			if o.Progress != nil && (i+1 == len(days) || days[i+1].date.Year() != year) {
				o.Progress(year, im.report.Imported-count)
				count = im.report.Imported
			}
		}
		return nil
	})
	im.report.Conversations = len(im.used)
	return &im.report, err
}

// day は、同じ日のファイル。
type day struct {
	date  time.Time
	files []string // 「フォルダ/2026.12.28.txt」
}

// list は、ログのファイルを日付の順に返す。most は、行の数の上限。
func list(dir string) (days []day, most int64, err error) {
	folders, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	found := map[string]*day{}
	for _, folder := range folders {
		files, err := os.ReadDir(filepath.Join(dir, folder.Name()))
		if err != nil {
			continue // フォルダではない
		}
		for _, f := range files {
			date, err := dateOf(f.Name())
			if err != nil {
				continue
			}
			info, err := f.Info()
			if err != nil {
				return nil, 0, err
			}
			if found[f.Name()] == nil {
				found[f.Name()] = &day{date: date}
			}
			d := found[f.Name()]
			d.files = append(d.files, filepath.Join(folder.Name(), f.Name()))
			most += info.Size()/int64(len("00:00 x\n")) + 1
		}
	}
	if len(found) == 0 {
		return nil, 0, errors.New("ログが見つかりません。「#チャンネル@ネットワーク/2026.12.28.txt」のようなファイルのある、tiarra の log フォルダを指定してください")
	}
	for _, name := range sortedKeys(found) {
		days = append(days, *found[name])
	}
	return days, most, nil
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// dateOf は、ファイルの名前から日付を読む。
func dateOf(name string) (time.Time, error) {
	return time.ParseInLocation("2006.01.02.txt", name, time.Local)
}

// clock は、その日の 0 時から second 秒たった時刻を返す。
func clock(date time.Time, second int) time.Time {
	return time.Date(date.Year(), date.Month(), date.Day(), 0, 0, second, 0, time.Local)
}

// readLines は、ログのファイルを 1 行ずつ読む。converted は、UTF-8 ではなかったので、文字コードを見分けて読んだことを示す。
func readLines(path string, use func(n int, text string, converted bool)) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	old := legacy(data)
	n := 0
	for text := range strings.Lines(string(data)) {
		n++
		text = strings.TrimRight(text, "\r\n")
		switch {
		case text == "":
		case charset.IsJIS([]byte(text)):
			use(n, irc.JIS.Decode([]byte(text)), true)
		case !utf8.ValidString(text):
			use(n, charset.Decode(old, []byte(text)), true)
		default:
			use(n, text, false)
		}
	}
	return nil
}

// partners は、1 対 1 で自分から話しかけた相手が、どのネットワークにいたかを返す。
// 受け取った発言のログにはネットワークの名前がないので、これを手がかりにする。
func partners(dir string) (map[string]string, error) {
	files, err := filepath.Glob(filepath.Join(strings.NewReplacer(`\`, `\\`, "[", `\[`, "*", `\*`, "?", `\?`).Replace(dir), Private, "*.txt"))
	if err != nil {
		return nil, err
	}
	networks := map[string]string{}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(data)) {
			if e, ok := parse(strings.TrimRight(line, "\r\n")); ok && e.partner != "" && e.network != "" {
				networks[lower(e.partner)] = e.network
			}
		}
	}
	return networks, nil
}

type importer struct {
	dir      string
	o        Options
	to       *store.Importer
	convs    map[string]*store.Conversation
	started  map[int64]int64   // webirc が会話ごとに記録を始めた時刻
	partners map[string]string // 1 対 1 の相手がいたネットワーク
	nicks    map[string]string // ネットワークごとの、そのときの自分の nick
	used     map[int64]bool    // 取り込んだ行のある会話
	report   Report
}

func key(kind store.ConvKind, network, name string) string {
	return fmt.Sprint(kind, " ", network, " ", lower(name))
}

// lower は、半角の英字だけを小文字にする。フォルダの名前の付け方と同じ。
func lower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// day は、1 日分のファイルを、時刻の順に混ぜて取り込む。
func (im *importer) day(d day) error {
	type line struct {
		entry
		order  int // この行までで、いちばん遅い時刻。時計が戻っても、同じファイルの中の順番は変えない
		folder string
	}
	var lines []line
	for _, name := range d.files {
		order := 0
		if err := readLines(filepath.Join(im.dir, name), func(n int, text string, converted bool) {
			if converted {
				im.report.Converted.add(name, n, text)
			}
			e, ok := parse(text)
			if !ok {
				im.report.Unreadable.add(name, n, text)
				return
			}
			order = max(order, e.second)
			lines = append(lines, line{e, order, filepath.Dir(name)})
		}); err != nil {
			return err
		}
	}
	slices.SortStableFunc(lines, func(a, b line) int { return cmp.Compare(a.order, b.order) })
	for _, l := range lines {
		if err := im.add(l.entry, l.folder, clock(d.date, l.second)); err != nil {
			return err
		}
	}
	return nil
}

// legacy は、UTF-8 でも JIS でもない行の文字コードを、ファイルごとに推測する。1 行だけでは短すぎて、見分けられない。
func legacy(data []byte) encoding.Encoding {
	var odd []byte
	for line := range bytes.Lines(data) {
		if !utf8.Valid(line) && !charset.IsJIS(line) {
			odd = append(odd, line...)
		}
	}
	return charset.Guess(odd)
}

// add は、1 行を取り込む。
func (im *importer) add(e entry, folder string, at time.Time) error {
	m := e.message
	if action, ok := strings.CutPrefix(m.Body, "\x01ACTION "); ok && m.Kind == store.Privmsg {
		m.Kind, m.Body = store.Action, strings.TrimSuffix(action, "\x01")
	} else if m.Kind.IsSpeech() && strings.HasPrefix(m.Body, "\x01") {
		im.report.Requests++
		return nil
	}
	c, err := im.conversation(e, folder)
	if err != nil {
		return err
	}
	if m.Nick == "" && !m.Self {
		m.Nick = e.partner
	}
	im.identify(&m, c.Network)
	// 1 対 1 の発言は、並べて動かしている間、tiarra と webirc の別々の nick に届く。同じものはないので、すべて取り込む
	if start := im.started[c.ID]; c.Kind != store.QueryConv && start > 0 && at.UnixMilli() >= start-start%1000 {
		im.report.Recorded++
		return nil
	}
	m.Conv, m.Time = c.ID, at.UnixMilli()
	if err := im.to.AddMessage(&m); err != nil {
		return err
	}
	if im.report.Imported == 0 {
		im.report.First = at
	}
	im.report.Last = at
	im.report.Imported++
	im.used[c.ID] = true
	if !slices.ContainsFunc(im.o.Networks, func(n Network) bool { return n.Name == c.Network }) {
		im.report.Unknown[c.Network]++
	}
	return nil
}

// conversation は、行がどの会話のものかを返す。なければ、一覧に出ない会話として作る。
func (im *importer) conversation(e entry, folder string) (*store.Conversation, error) {
	kind, network, name := store.ChannelConv, e.network, e.channel
	switch {
	case e.partner != "":
		kind, name = store.QueryConv, e.partner
		if network == "" {
			network = im.partners[lower(name)]
		}
		if network == "" && len(im.o.Networks) > 0 {
			network = im.o.Networks[0].Name
		}
		// サーバの名前には「.」が入る。送り主のない知らせは、tiarra が自分の nick を書いている
		if strings.Contains(name, ".") || e.message.Kind == store.Notice && !e.message.Self && lower(name) == lower(im.nicks[network]) {
			kind, name = store.ServerConv, network
		}
	case name == "": // 改名と切断の行には、チャンネルが書かれていない
		name, network = unfolder(folder)
	}
	k := key(kind, network, name)
	if c := im.convs[k]; c != nil {
		return c, nil
	}
	c := &store.Conversation{Network: network, Name: name, Kind: kind}
	if err := im.to.AddConversation(c); err != nil {
		return nil, err
	}
	im.convs[k] = c
	return c, nil
}

// unfolder は、フォルダの名前から、チャンネルとネットワークを読み取る。
func unfolder(folder string) (channel, network string) {
	var b strings.Builder
	for i := 0; i < len(folder); i++ {
		var c byte
		if folder[i] == '=' && i+2 < len(folder) {
			if _, err := fmt.Sscanf(folder[i+1:i+3], "%02x", &c); err == nil {
				b.WriteByte(c)
				i += 2
				continue
			}
		}
		b.WriteByte(folder[i])
	}
	name := b.String()
	if cut := strings.LastIndex(name, "@"); cut >= 0 {
		return name[:cut], name[cut+1:]
	}
	return name, ""
}

// identify は、参加やモードの変更などが、自分のしたことかどうかを補う。
func (im *importer) identify(m *store.Message, network string) {
	me := im.nicks[network]
	switch {
	case m.Kind == store.Nick && m.Self:
		im.nicks[network] = m.Target
	case m.Self && m.Nick != "":
		im.nicks[network] = m.Nick
	case m.Self: // 1 対 1 で自分が話した行には、自分の nick が書かれていない
		m.Nick = me
	case m.Kind == store.Kick:
		m.Self = lower(m.Target) == lower(me)
	case !m.Kind.IsSpeech() && m.Kind != store.Quit:
		m.Self = lower(m.Nick) == lower(me)
	}
}
