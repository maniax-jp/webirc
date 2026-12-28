package textlog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/maniax-jp/webirc/internal/store"
)

// tolerance は、同じ行とみなす時刻のずれ。
const tolerance = 2 * time.Second

// settle は、比べる直前の、まだ片方にしか書かれていないかもしれない時間。
const settle = 10 * time.Second

// lookBack は、tiarra が名乗っている nick を調べるために、比べ始める日よりさかのぼる日数。
const lookBack = 30

// Comparison は、tiarra と webirc のログを比べた結果。
type Comparison struct {
	Channels []Difference
	Alone    []string // 片方にしかないチャンネル
	Left     []string // webirc が記録を始めてから、tiarra の記録がないチャンネル。tiarra を先に抜けさせたもの
}

// Difference は、1 つのチャンネルの違い。
type Difference struct {
	Channel  string    // フォルダの名前
	From, To time.Time // 比べた範囲
	Same     int       // どちらにもある行
	Titles   int       // tiarra が投稿したタイトル。tiarra は、自分の投稿を記録しない
	Missing  []string  // tiarra だけにある行
	Extra    []string  // webirc だけにある行
}

// record は、時刻の付いた 1 行。
type record struct {
	at   time.Time
	text string // 時刻を除いた行
	key  string // 同じ行かどうかを見分けるもの
	kind store.Kind
	nick string
	self bool
}

// Compare は、tiarra のログ theirs と、webirc のログ ours を比べる。webirc が記録を始めた時刻から後だけを見る。
// 2 つは別の nick で入っているので、自分の行か、ほかの人の行かの違いは無視する。1 対 1 は宛先が違うので、比べない。
func Compare(theirs, ours string, since, now time.Time) (*Comparison, error) {
	channels := map[string]int{} // 1: tiarra だけ、2: webirc だけ、3: 両方
	for i, dir := range []string{theirs, ours} {
		folders, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, f := range folders {
			if f.IsDir() && strings.Contains(f.Name(), "@") {
				channels[f.Name()] |= i + 1
			}
		}
	}
	result := &Comparison{}
	mine := map[string][]record{}
	first := now
	for _, name := range sortedKeys(channels) {
		if channels[name] != 3 {
			result.Alone = append(result.Alone, name)
			continue
		}
		list, err := records(filepath.Join(ours, name), since, now.Add(-settle))
		if err != nil {
			return nil, err
		}
		if len(list) > 0 {
			mine[name] = list
			if list[0].at.Before(first) {
				first = list[0].at
			}
		}
	}
	// tiarra が名乗っている nick は、自分が発言したチャンネルのログからしかわからないので、ネットワークごとにまとめて調べる
	names := map[string]map[string]bool{}
	for name, where := range channels {
		if where == 2 {
			continue
		}
		list, err := records(filepath.Join(theirs, name), first.AddDate(0, 0, -lookBack), now)
		if err != nil {
			return nil, err
		}
		_, network := unfolder(name)
		if names[network] == nil {
			names[network] = map[string]bool{}
		}
		for _, r := range list {
			if r.self {
				names[network][r.nick] = true
			}
		}
	}
	for _, name := range sortedKeys(mine) {
		his, err := records(filepath.Join(theirs, name), mine[name][0].at.Add(-tolerance), now.Add(-settle))
		if err != nil {
			return nil, err
		}
		if len(his) == 0 { // tiarra も入っていれば、webirc が入ったことだけは、必ず記録している
			result.Left = append(result.Left, name)
			continue
		}
		_, network := unfolder(name)
		result.Channels = append(result.Channels, difference(name, his, mine[name], names[network]))
	}
	if len(result.Channels) == 0 {
		return nil, errors.New("比べられるチャンネルがありません。tiarra の log フォルダを指定してください")
	}
	return result, nil
}

// records は、フォルダの中のログのうち、from から to までの行を読む。
func records(folder string, from, to time.Time) ([]record, error) {
	files, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var list []record
	for _, f := range files {
		date, err := dateOf(f.Name())
		if err != nil || date.AddDate(0, 0, 1).Before(from) || date.After(to) {
			continue
		}
		if err := readLines(filepath.Join(folder, f.Name()), func(_ int, text string, _ bool) {
			second, rest, ok := cutTime(text)
			if !ok {
				return
			}
			r := record{at: clock(date, second), text: rest, key: rest}
			if e, ok := parse(text); ok {
				m := e.message
				r.kind, r.nick, r.self = m.Kind, m.Nick, m.Self
				r.key = fmt.Sprintf("%d %q %q %q", m.Kind, m.Nick, m.Target, m.Body)
			}
			if !r.at.Before(from) && !r.at.After(to) {
				list = append(list, r)
			}
		}); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// difference は、1 つのチャンネルを比べる。names は、tiarra が名乗っている nick。
func difference(name string, theirs, ours []record, names map[string]bool) Difference {
	d := Difference{Channel: name, From: ours[0].at, To: ours[len(ours)-1].at}
	waiting := map[string][]int{}
	for i, r := range theirs {
		waiting[r.key] = append(waiting[r.key], i)
		if r.at.After(d.To) {
			d.To = r.at
		}
	}
	found := make([]bool, len(theirs))
	for _, r := range ours {
		same := slices.IndexFunc(waiting[r.key], func(i int) bool { return theirs[i].at.Sub(r.at).Abs() <= tolerance })
		if same >= 0 {
			found[waiting[r.key][same]] = true
			waiting[r.key] = slices.Delete(waiting[r.key], same, same+1)
			d.Same++
		} else if r.kind == store.Notice && !r.self && names[r.nick] {
			d.Titles++
		} else {
			d.Extra = append(d.Extra, r.String())
		}
	}
	for i, r := range theirs {
		if !found[i] && !r.at.Before(d.From) {
			d.Missing = append(d.Missing, r.String())
		}
	}
	return d
}

func (r record) String() string { return r.at.Format("2006-01-02 15:04:05 ") + r.text }
