package textlog

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// tiarra には Mani、webirc には Mani_ で入っている間のログ。
func TestCompare(t *testing.T) {
	theirs := put(t, map[string]string{
		"#雑談@main/2026.12.28": strings.Join([]string{
			"08:00:00 <#雑談@main:kuro> webirc を動かす前",
			"08:59:58 <#雑談@main:kuro> webirc が入る直前",
			"08:59:59 + Taro_ (Taro_!~t@h) to #雑談@main",
			"09:00:03 <#雑談@main:kuro> おはよう",
			">#雑談", // 書きかけの行
			"09:00:10 >#雑談@main:Taro< tiarra から話す",
			"09:00:20 <#雑談@main:Taro_> webirc から話す",
			"09:00:30 <#雑談@main:kuro> 同じ文", "09:00:30 <#雑談@main:kuro> 同じ文",
			"09:00:40 - kuro from #雑談@main",
			"09:01:00 <#雑談@main:shiro> 時刻が 3 秒ずれた",
			"09:02:00 <#雑談@main:shiro> webirc が取りこぼした",
			"09:03:00 My nick is changed (Taro -> Taro2)",
			"23:59:59 <#雑談@main:shiro> 日付の変わり目",
		}, "\n") + "\n",
		"#雑談@main/2026.12.29":     "00:00:05 <#雑談@main:shiro> まだ片方だけ\n",
		"#tiarra@main/2026.12.28": "10:00:00 <#tiarra@main:kuro> 話\n",
		// tiarra では何も話していないチャンネル。名乗っている nick は、ほかのチャンネルからわかる
		"#静か@main/2026.12.28": "10:00:00 <#静か@main:kuro> http://example.com/\n",
		// tiarra を先に抜けさせて、webirc に移したチャンネル
		"#移した@other/2026.12.28": "10:00:00 <#移した@other:kuro> tiarra がいた間の話\n",
		"priv/2026.12.28":       "10:00:00 -kuro- tiarra への話\n",
	})
	ours := put(t, map[string]string{
		"#雑談@main/2026.12.28": strings.Join([]string{
			"09:00:00 + Taro_ (Taro_!~t@h) to #雑談@main",
			"09:00:05 <#雑談@main:kuro> おはよう",
			"09:00:10 <#雑談@main:Taro> tiarra から話す",
			"09:00:12 (#雑談@main:Taro) tiarra が投稿したタイトル",
			"09:00:12 (#雑談@main:kuro) tiarra が取りこぼした",
			"09:00:20 >#雑談@main:Taro_< webirc から話す",
			"09:00:31 <#雑談@main:kuro> 同じ文",
			"09:00:40 - kuro from #雑談@main ()",
			"09:01:03 <#雑談@main:shiro> 時刻が 3 秒ずれた",
			"09:03:00 Taro -> Taro2",
		}, "\n") + "\n",
		"#雑談@main/2026.12.29":     "00:00:00 <#雑談@main:shiro> 日付の変わり目\n",
		"#webirc@main/2026.12.28": "10:00:00 <#webirc@main:kuro> 話\n",
		"#静か@main/2026.12.28":     "10:00:00 <#静か@main:kuro> http://example.com/\n10:00:01 (#静か@main:Taro) tiarra が投稿したタイトル\n",
		"#移した@other/2026.12.28":   "10:01:00 + Taro (Taro!~t@h) to #移した@other\n10:02:00 <#移した@other:kuro> webirc だけがいる間の話\n",
		"priv/2026.12.28":         "10:00:00 -kuro- webirc への話\n",
	})
	now := time.Date(2026, 12, 29, 0, 0, 14, 0, time.Local)
	c, err := Compare(theirs, ours, time.Time{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"#tiarra@main", "#webirc@main"}; !slices.Equal(c.Alone, want) {
		t.Errorf("片方だけ: %q", c.Alone)
	}
	if want := []string{"#移した@other"}; !slices.Equal(c.Left, want) {
		t.Errorf("tiarra の記録がない: %q", c.Left)
	}
	if len(c.Channels) != 2 {
		t.Fatalf("%+v", c.Channels)
	}
	if d := c.Channels[1]; d.Channel != "#静か@main" || d.Same != 1 || d.Titles != 1 || len(d.Extra) != 0 {
		t.Errorf("%+v", d)
	}
	d := c.Channels[0]
	if d.Channel != "#雑談@main" || d.Same != 8 || d.Titles != 1 {
		t.Errorf("%+v", d)
	}
	if from, to := d.From.Format(time.DateTime), d.To.Format(time.DateTime); from != "2026-12-28 09:00:00" || to != "2026-12-29 00:00:00" {
		t.Errorf("範囲: %s 〜 %s", from, to)
	}
	if want := []string{
		"2026-12-28 09:00:30 <#雑談@main:kuro> 同じ文",
		"2026-12-28 09:01:00 <#雑談@main:shiro> 時刻が 3 秒ずれた",
		"2026-12-28 09:02:00 <#雑談@main:shiro> webirc が取りこぼした",
	}; !slices.Equal(d.Missing, want) {
		t.Errorf("tiarra だけ: %q", d.Missing)
	}
	if want := []string{
		"2026-12-28 09:00:12 (#雑談@main:kuro) tiarra が取りこぼした",
		"2026-12-28 09:01:03 <#雑談@main:shiro> 時刻が 3 秒ずれた",
	}; !slices.Equal(d.Extra, want) {
		t.Errorf("webirc だけ: %q", d.Extra)
	}

	// 途中の日から比べる
	c, err = Compare(theirs, ours, time.Date(2026, 12, 29, 0, 0, 0, 0, time.Local), now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if d := c.Channels[0]; d.Same != 1 || len(d.Extra) != 0 || !slices.Equal(d.Missing, []string{"2026-12-29 00:00:05 <#雑談@main:shiro> まだ片方だけ"}) {
		t.Errorf("途中から: %+v", d)
	}

	for name, dirs := range map[string][2]string{
		"ないフォルダ": {filepath.Join(theirs, "x"), ours}, "ログではないフォルダ": {t.TempDir(), ours}, "webirc がまだ書いていない": {theirs, t.TempDir()},
	} {
		if _, err := Compare(dirs[0], dirs[1], time.Time{}, now); err == nil {
			t.Errorf("%s: 誤りにならない", name)
		}
	}
}

// 本物の tiarra のログは、同じものと比べれば、すべて一致する。
func TestCompareReal(t *testing.T) {
	data, err := os.ReadFile("testdata/tiarra/log.txt")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	lines := 0
	for part := range strings.SplitSeq(string(data), "==> ") {
		folder, body, ok := strings.Cut(part, " <==\n")
		if ok {
			files[folder+"/2026.12.28"] = body
			if folder != Private {
				lines += strings.Count(strings.TrimRight(body, "\n"), "\n") + 1
			}
		}
	}
	dir := put(t, files)
	c, err := Compare(dir, dir, time.Time{}, time.Now().AddDate(1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	same := 0
	for _, d := range c.Channels {
		same += d.Same
		if len(d.Missing)+len(d.Extra)+d.Titles > 0 {
			t.Errorf("%+v", d)
		}
	}
	if same == 0 || same != lines {
		t.Errorf("%d 行が同じ, want %d", same, lines)
	}
}
